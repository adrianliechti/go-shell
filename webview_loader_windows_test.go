package shell

import (
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Run the real STA message pump on a hidden Win32 window. The fake COM
// methods below can then complete on the same thread as a real controller.
func startWebViewTestApp(t *testing.T) *winApp {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	a := new(winApp)
	if err := a.start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.finish)
	return a
}

type testController struct {
	comObject
	core         *comObject
	refs, closed int
	hr           uintptr
}

var testControllerVtbl = [128]uintptr{
	1: windows.NewCallback(func(c *testController) uintptr {
		c.refs++
		return uintptr(c.refs)
	}),
	2: windows.NewCallback(func(c *testController) uintptr {
		c.refs--
		return uintptr(c.refs)
	}),
	24: windows.NewCallback(func(c *testController) uintptr {
		c.closed++
		return sOK
	}),
	25: windows.NewCallback(func(c *testController, out **comObject) uintptr {
		*out = addRef(c.core)
		return c.hr
	}),
}

func completeWebView(h *goObject, hr uintptr, result *comObject) uintptr {
	return (*comObject)(unsafe.Pointer(h)).call(3, hr, uintptr(unsafe.Pointer(result)))
}

// The methods exercised here have distinct slots, so one object can stand
// in for the environment, options and controller and count all references.
type testBackground struct {
	comObject
	legacy, unavailable     bool
	refs, closes            int
	early, late, atCreation uintptr
}

var testBackgroundVtbl = [128]uintptr{
	0: windows.NewCallback(func(b *testBackground, iid *comGUID, out **comObject) uintptr {
		switch *iid {
		case iidEnvironment10:
		case iidControllerOptions3:
			if b.legacy {
				return eNoInterface
			}
		case iidController2:
			if b.unavailable {
				return eNoInterface
			}
		default:
			return eNoInterface
		}
		*out = addRef(&b.comObject)
		return sOK
	}),
	1: windows.NewCallback(func(b *testBackground) uintptr { b.refs++; return uintptr(b.refs) }),
	2: windows.NewCallback(func(b *testBackground) uintptr { b.refs--; return uintptr(b.refs) }),
	3: windows.NewCallback(func(b *testBackground, hwnd uintptr, h *goObject) uintptr {
		return completeWebView(h, sOK, &b.comObject)
	}),
	10: windows.NewCallback(func(b *testBackground, color uintptr) uintptr { b.early = color; return sOK }),
	20: windows.NewCallback(func(b *testBackground, out **comObject) uintptr {
		*out = addRef(&b.comObject)
		return sOK
	}),
	21: windows.NewCallback(func(b *testBackground, hwnd uintptr, opts *testBackground, h *goObject) uintptr {
		b.atCreation = opts.early
		return completeWebView(h, sOK, &b.comObject)
	}),
	24: windows.NewCallback(func(b *testBackground) uintptr { b.closes++; return sOK }),
	27: windows.NewCallback(func(b *testBackground, color uintptr) uintptr { b.late = color; return sOK }),
}

func TestControllerBackground(t *testing.T) {
	const color = 0x563412ff
	for _, legacy := range []bool{false, true} {
		b := &testBackground{comObject: comObject{vtbl: &testBackgroundVtbl}, legacy: legacy}
		c, err := createWebViewController(&b.comObject, 1, color)
		if err != nil {
			t.Fatal(err)
		}
		release(c)
		if b.refs != 0 || (!legacy && (b.atCreation != color || b.late != 0)) || (legacy && b.late != color) {
			t.Errorf("unexpected controller setup: %+v", b)
		}
	}
	// Unsupported transparency must fail, never silently turn opaque.
	b := &testBackground{comObject: comObject{vtbl: &testBackgroundVtbl}, legacy: true, unavailable: true}
	if c, err := createWebViewController(&b.comObject, 1, 0); err == nil || c != nil || b.closes != 1 || b.refs != 0 {
		t.Fatalf("unsupported transparent controller = %p, %v; %+v", c, err, b)
	}
}

func TestWebViewControllerLifetime(t *testing.T) {
	startWebViewTestApp(t)
	before := webViewHandlerCount()
	core := &testController{comObject: comObject{vtbl: &testControllerVtbl}}
	controller := &testController{comObject: comObject{vtbl: &testControllerVtbl}, core: &core.comObject, refs: 1}
	sw := new(shellWindow)
	err := awaitWebView("create controller", iidControllerCompleted, &sw.controller, func(h *goObject) uintptr {
		goAddRef(h)
		dispatch(func() {
			defer goRelease(h)
			runtime.GC()
			completeWebView(h, sOK, &controller.comObject)
			release(&controller.comObject) // the callback's result was borrowed
		})
		return sOK
	})
	if err != nil || sw.controller != &controller.comObject || controller.refs != 1 {
		t.Fatalf("after completion: controller %p, refs %d, err %v", sw.controller, controller.refs, err)
	}
	sw.core, err = webViewCore(sw.controller)
	if err != nil || sw.core != &core.comObject || core.refs != 1 {
		t.Fatalf("get core: core %p, refs %d, err %v", sw.core, core.refs, err)
	}
	sw.closeWebView()
	sw.closeWebView()
	if controller.closed != 1 || controller.refs != 0 || core.refs != 0 || webViewHandlerCount() != before {
		t.Fatalf("close count %d, controller refs %d, core refs %d, handler delta %d", controller.closed, controller.refs, core.refs, webViewHandlerCount()-before)
	}
}

func TestWebViewStartupErrors(t *testing.T) {
	for _, tc := range []struct {
		name              string
		start, completion uintptr
		want              string
	}{
		{"failed to start", eFail, sOK, "0x80004005"},
		{"failed callback", sOK, ePointer, "0x80004003"},
		{"missing result", sOK, sOK, "no object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := webViewHandlerCount()
			var out *comObject
			err := awaitWebView("test", iidEnvironmentCompleted, &out, func(h *goObject) uintptr {
				if tc.start == sOK {
					completeWebView(h, tc.completion, nil)
				}
				return tc.start
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) || out != nil || webViewHandlerCount() != before {
				t.Fatalf("result %p, error %v, handler delta %d", out, err, webViewHandlerCount()-before)
			}
		})
	}
	c := &testController{comObject: comObject{vtbl: &testControllerVtbl}}
	for _, controller := range []*comObject{nil, &c.comObject} {
		if core, err := webViewCore(controller); err == nil || core != nil {
			t.Fatalf("unavailable controller returned %p, error %v", core, err)
		}
	}
	c.hr = eFail
	if _, err := webViewCore(&c.comObject); err == nil || !strings.Contains(err.Error(), "0x80004005") {
		t.Fatalf("lost get_CoreWebView2 HRESULT: %v", err)
	}
}

func TestWebViewCompletionAfterQuit(t *testing.T) {
	before := webViewHandlerCount()
	defer quitRequested.Store(quitRequested.Load())
	var late *goObject
	var out *comObject
	err := awaitWebView("test", iidControllerCompleted, &out, func(h *goObject) uintptr {
		goAddRef(h)
		late = h
		quitRequested.Store(true)
		return sOK
	})
	controller := &testController{comObject: comObject{vtbl: &testControllerVtbl}}
	completeWebView(late, sOK, &controller.comObject)
	goRelease(late)
	if !errors.Is(err, errWindowNotRunning) || out != nil || controller.refs != 0 || webViewHandlerCount() != before {
		t.Fatalf("late completion: result %p, refs %d, err %v", out, controller.refs, err)
	}
}

func TestQuitDuringInitialWindowStartup(t *testing.T) {
	defer quitRequested.Store(quitRequested.Load())
	a := startWebViewTestApp(t)
	original := getWebViewRuntime
	defer func() { getWebViewRuntime = original }()
	// Quit deterministically while the environment callback is pending.
	create := windows.NewCallback(func(_, _, _, _, _ uintptr) uintptr {
		quit()
		return sOK
	})
	getWebViewRuntime = func() (webViewRuntime, error) {
		return webViewRuntime{create: create}, nil
	}
	closed := make(chan struct{})
	a.opts = Options{
		Title: "go-shell startup test", Width: 320, Height: 240, URL: "http://127.0.0.1/",
		OnClose: func() { close(closed) },
	}
	if err := a.openInitialWindow(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Quit during startup did not run OnClose")
	}
}

func TestWebViewRuntimeRequiresLocalDirectory(t *testing.T) {
	for _, path := range []string{"", ".", "runtime", `C:runtime`, `\\server\runtime`} {
		if _, err := loadWebViewRuntime(path, 1); err == nil || !strings.Contains(err.Error(), "absolute local") {
			t.Errorf("loadWebViewRuntime(%q) = %v", path, err)
		}
	}
}
