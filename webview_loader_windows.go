package shell

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// WebView2's runtime exports the environment factory used by the SDK
// loader. Resolve it in the installed runtime itself so a Go executable
// needs no WebView2Loader.dll alongside it. Keep the module loaded for the
// process lifetime, including while asynchronous callbacks are outstanding.
// https://learn.microsoft.com/microsoft-edge/webview2/reference/win32/webview2-idl#createwebviewenvironmentwithoptionsinternal
type webViewRuntime struct {
	create uintptr
	kind   uintptr // 0 = Evergreen, 1 = fixed version
}

var getWebViewRuntime = sync.OnceValues(findWebViewRuntime)

func findWebViewRuntime() (webViewRuntime, error) {
	if dir := os.Getenv("WEBVIEW2_BROWSER_EXECUTABLE_FOLDER"); dir != "" {
		return loadWebViewRuntime(dir, 1)
	}

	// Edge Update registers the versioned runtime directory in the 32-bit
	// registry view. Prefer the machine installation. An elevated process
	// must not load code from a per-user registry entry.
	const state = `SOFTWARE\Microsoft\EdgeUpdate\ClientState\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	var failures []error
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		if root == registry.CURRENT_USER && windows.GetCurrentProcessToken().IsElevated() {
			break
		}
		key, err := registry.OpenKey(root, state, registry.QUERY_VALUE|registry.WOW64_32KEY)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		dir, _, err := key.GetStringValue("EBWebView")
		key.Close()
		if err != nil {
			failures = append(failures, err)
			continue
		}
		r, err := loadWebViewRuntime(dir, 0)
		if err == nil {
			return r, nil
		}
		failures = append(failures, err)
	}
	return webViewRuntime{}, errors.Join(failures...)
}

func loadWebViewRuntime(dir string, kind uintptr) (webViewRuntime, error) {
	if !filepath.IsAbs(dir) || len(filepath.VolumeName(dir)) != 2 {
		return webViewRuntime{}, fmt.Errorf("expected an absolute local WebView2 runtime path, got %q", dir)
	}
	arch := runtime.GOARCH
	switch arch {
	case "amd64":
		arch = "x64"
	case "arm64":
	default:
		return webViewRuntime{}, fmt.Errorf("unsupported WebView2 architecture %q", arch)
	}
	path := filepath.Join(dir, "EBWebView", arch, "EmbeddedBrowserWebView.dll")
	dll, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return webViewRuntime{}, fmt.Errorf("load %s: %w", path, err)
	}
	const factory = "CreateWebViewEnvironmentWithOptionsInternal"
	create, err := windows.GetProcAddress(dll, factory)
	if err != nil {
		windows.FreeLibrary(dll)
		return webViewRuntime{}, fmt.Errorf("resolve %s: %w", factory, err)
	}
	return webViewRuntime{create: create, kind: kind}, nil
}

var (
	iidEnvironmentCompleted = comGUID{0x4e8a3389, 0xc9d8, 0x4bd2, [8]byte{0xb6, 0xb5, 0x12, 0x4f, 0xee, 0x6c, 0xc1, 0x4d}}
	iidControllerCompleted  = comGUID{0x6c4819f3, 0xc9b7, 0x4260, [8]byte{0x81, 0x27, 0xc9, 0xf5, 0xbd, 0xe7, 0xf6, 0x8c}}
	iidScriptCompleted      = comGUID{0xb99369f3, 0x9b11, 0x47b5, [8]byte{0xbc, 0x6f, 0x8e, 0x78, 0x95, 0xfc, 0xea, 0x17}}
	iidEnvironment10        = comGUID{0xee0eb9df, 0x6f12, 0x46ce, [8]byte{0xb5, 0x3f, 0x3f, 0x47, 0xb9, 0xc9, 0x28, 0xe0}}
	iidControllerOptions3   = comGUID{0xb32b191a, 0x8998, 0x57ca, [8]byte{0xb7, 0xcb, 0xe0, 0x46, 0x17, 0xe4, 0xce, 0x4a}}
	iidController2          = comGUID{0xc979903e, 0xd4ca, 0x4228, [8]byte{0x92, 0xeb, 0x47, 0xee, 0x3f, 0xa9, 0x6e, 0xab}}
)

func (a *winApp) webViewEnvironment(external bool) (*comObject, error) {
	env := &a.environment
	if external {
		env = &a.externalEnvironment
	}
	if *env != nil {
		return *env, nil
	}
	r, err := getWebViewRuntime()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errNoWebView2, err)
	}
	folder, err := windows.UTF16PtrFromString(a.profilePath(external))
	if err != nil {
		return nil, err
	}
	err = awaitWebView("create environment", iidEnvironmentCompleted, env, func(h *goObject) uintptr {
		// Allow reuse of the browser already serving this user data folder.
		hr, _, _ := syscall.SyscallN(r.create, 1, r.kind, uintptr(unsafe.Pointer(folder)), 0, uintptr(unsafe.Pointer(h)))
		return hr
	})
	return *env, err
}

// Pass the background at creation. Setting Controller2.DefaultBackgroundColor
// after the callback can leave a white frame in the compositor.
func controllerOptions(env10 *comObject, color uintptr) *comObject {
	const (
		environmentCreateOptions = 20
		optionsPutBackground     = 10
	)
	var options *comObject
	if hr := env10.call(environmentCreateOptions, uintptr(unsafe.Pointer(&options))); int32(hr) < 0 || options == nil {
		return nil
	}
	options3 := options.query(&iidControllerOptions3)
	defer release(options3)
	if options3 == nil || int32(options3.call(optionsPutBackground, color)) < 0 {
		release(options)
		return nil
	}
	return options
}

func createWebViewController(env *comObject, hwnd, color uintptr) (*comObject, error) {
	const (
		environmentCreateController  = 3
		environmentCreateWithOptions = 21
		controllerPutBackground      = 27
	)
	env10 := env.query(&iidEnvironment10)
	defer release(env10)
	var options *comObject
	if env10 != nil {
		options = controllerOptions(env10, color)
		defer release(options)
	}
	var controller *comObject
	err := awaitWebView("create controller", iidControllerCompleted, &controller, func(h *goObject) uintptr {
		if options != nil {
			return env10.call(environmentCreateWithOptions, hwnd, uintptr(unsafe.Pointer(options)), uintptr(unsafe.Pointer(h)))
		}
		return env.call(environmentCreateController, hwnd, uintptr(unsafe.Pointer(h)))
	})
	if err != nil || options != nil {
		return controller, err
	}
	// Older runtimes can still set the color before navigation. An opaque
	// window can use the browser default if even Controller2 is missing.
	c := controller.query(&iidController2)
	defer release(c)
	applied := c != nil && int32(c.call(controllerPutBackground, color)) >= 0
	if !applied && color == 0 {
		controller.call(controllerClose)
		release(controller)
		return nil, errors.New("WebView2 cannot set a transparent background")
	}
	return controller, nil
}

// Completion handlers receive an HRESULT and a borrowed result. Retain
// interface pointers before Invoke returns. For script registration the
// result is a script ID, which the shell never needs.
type webViewCompletion struct {
	out  **comObject
	done bool
	hr   uintptr
}

var webViewCompletedVtbl = vtable(func(h *goObject, hr uintptr, result *comObject) uintptr {
	c := h.impl.(*webViewCompletion)
	if c.done {
		return sOK
	}
	c.done, c.hr = true, hr
	if int32(hr) >= 0 && c.out != nil {
		*c.out = addRef(result)
	}
	// GetMessage can deliver a sent message without returning to our loop.
	// Post WM_NULL to make sure the waiting thread gets a turn.
	procPostMessage.Call(0, 0, 0, 0)
	return sOK
})

// WebView2 invokes completions on the calling STA. Keep pumping its messages
// while waiting, before starting the next operation or navigating.
func awaitWebView(op string, iid comGUID, out **comObject, start func(*goObject) uintptr) error {
	c := &webViewCompletion{out: out}
	h := newGoObject(webViewCompletedVtbl, c, iid)
	defer goRelease(h)
	defer func() { c.done = true }() // ignore late completion after shutdown

	hr := start(h)
	if int32(hr) >= 0 {
		for !c.done {
			if quitRequested.Load() {
				return errWindowNotRunning
			}
			if err := pumpMessage(); err != nil {
				return err
			}
		}
		hr = c.hr
	}
	if int32(hr) < 0 {
		return fmt.Errorf("WebView2 %s: HRESULT %#x", op, uint32(hr))
	}
	if out != nil && *out == nil {
		return fmt.Errorf("WebView2 %s returned no object", op)
	}
	return nil
}
