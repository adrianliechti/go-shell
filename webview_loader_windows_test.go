package shell

import (
	"errors"
	"runtime"
	"strings"
	"testing"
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

func TestWebViewRuntimeRequiresLocalDirectory(t *testing.T) {
	for _, path := range []string{"", ".", "runtime", `C:runtime`, `\\server\runtime`} {
		if _, err := loadWebViewRuntime(path, 1); err == nil || !strings.Contains(err.Error(), "absolute local") {
			t.Errorf("loadWebViewRuntime(%q) = %v", path, err)
		}
	}
}
