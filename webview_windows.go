package shell

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"
)

// ICoreWebView2Controller and ICoreWebView2 slots from WebView2.h.
const (
	controllerPutIsVisible = 4
	controllerPutBounds    = 6
	controllerMoveFocus    = 12
	controllerNotifyMove   = 23
	controllerClose        = 24
	controllerGetCore      = 25

	coreGetSettings      = 3
	coreNavigate         = 5
	coreNavigateToString = 6
	coreAddScript        = 27
	coreExecuteScript    = 29
)

func webViewCore(controller *comObject) (*comObject, error) {
	if controller == nil {
		return nil, errors.New("WebView2 controller is not initialized")
	}
	var core *comObject
	hr := controller.call(controllerGetCore, uintptr(unsafe.Pointer(&core)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("get WebView2: HRESULT %#x", uint32(hr))
	}
	if core == nil {
		return nil, errors.New("WebView2 controller returned no web view")
	}
	return core, nil // get_CoreWebView2 returns an owned reference.
}

// Release both owned interfaces after removing the window's subscriptions.
// Close stops the renderer even if the process lives on with only a tray.
func (sw *shellWindow) closeWebView() {
	controller, core := sw.controller, sw.core
	sw.core, sw.controller = nil, nil
	if controller != nil {
		controller.call(controllerClose)
	}
	release(core)
	release(controller)
}

func (sw *shellWindow) resizeWebView() {
	r := clientRect(sw.hwnd)
	// put_Bounds takes RECT by value. A 16-byte struct travels in two
	// registers on ARM64 and by reference on x64.
	if runtime.GOARCH == "arm64" {
		words := *(*[2]uintptr)(unsafe.Pointer(&r))
		sw.controller.call(controllerPutBounds, words[0], words[1])
	} else {
		sw.controller.call(controllerPutBounds, uintptr(unsafe.Pointer(&r)))
	}
}

func (sw *shellWindow) setWebViewVisible(visible bool) {
	if sw.controller != nil {
		sw.controller.call(controllerPutIsVisible, boolArg(visible))
	}
}

func (sw *shellWindow) focusWebView() {
	if sw.controller != nil && !sw.noActivate {
		sw.controller.call(controllerMoveFocus, 0) // PROGRAMMATIC
	}
}

func (sw *shellWindow) navigate(slot int, content string) error {
	if sw.closed {
		return ErrWindowClosed
	}
	p := utf16(content)
	if p == nil {
		return fmt.Errorf("shell: invalid WebView2 navigation string")
	}
	if hr := sw.core.call(slot, uintptr(unsafe.Pointer(p))); int32(hr) < 0 {
		return fmt.Errorf("shell: navigate WebView2: HRESULT %#x", uint32(hr))
	}
	return nil
}

func (sw *shellWindow) eval(script string) {
	if sw.core != nil && !sw.closed {
		sw.core.call(coreExecuteScript, uintptr(unsafe.Pointer(utf16(script))), 0)
	}
}

// Install a single document-start script and wait for registration before
// navigating. This also guarantees the environment exists for inline scripts
// in the very first page.
func (sw *shellWindow) installScript(script string) error {
	return awaitWebView("install document script", iidScriptCompleted, nil, func(h *goObject) uintptr {
		return sw.core.call(coreAddScript, uintptr(unsafe.Pointer(utf16(script))), uintptr(unsafe.Pointer(h)))
	})
}

func (sw *shellWindow) configureWebView(spec windowSpec) error {
	core, err := webViewCore(sw.controller)
	if err != nil {
		return err
	}
	sw.core = core
	if err := configureWebSettings(core, spec.External, sw.app.opts); err != nil {
		return err
	}

	base := sw.app.base
	if spec.External {
		base = nil // no trusted origin, deny all permission requests
	}
	stop, err := subscribePermissions(core, base, spec.Microphone)
	if err != nil {
		return err
	}
	sw.cleanup = append(sw.cleanup, stop)

	navigate := func(raw string) { _ = sw.navigate(coreNavigate, raw) }
	if spec.External {
		stop, err = subscribeNavigationAllowing(core, sw.external.allow, dispatch, navigate, func(raw string) {
			if u, err := validateExternalURL(raw); err == nil {
				openExternalURL(u.String())
			}
		})
	} else {
		stop, err = subscribeNavigation(core, base, dispatch, navigate, openExternalURL)
	}
	if err != nil {
		return err
	}
	sw.cleanup = append(sw.cleanup, stop)

	if spec.OnPageEvent != nil || spec.OnConsole != nil {
		stop, err = subscribeLifecycle(core, spec.OnPageEvent, spec.OnConsole)
		if err != nil {
			return err
		}
		sw.cleanup = append(sw.cleanup, stop)
	}

	if spec.External {
		// A native event reveals the status page. External content never
		// receives a document script or a message handler.
		stop, err = subscribeWebViewEvent(core, coreAddNavigationCompleted, iidNavigationCompleted, "NavigationCompleted", func(*comObject) uintptr {
			sw.reveal()
			return sOK
		})
	} else {
		stop, err = subscribeWebMessages(core, base, sw.handleWebMessage)
	}
	if err != nil {
		return err
	}
	sw.cleanup = append(sw.cleanup, stop)
	if spec.External {
		return nil
	}
	return sw.installScript(sw.windowScript(spec.overlay))
}

// COM setters report failure through HRESULT, independently of GetLastError.
func configureWebSettings(core *comObject, external bool, opts Options) error {
	const (
		settingsPutIsWebMessageEnabled           = 6
		settingsPutAreDevToolsEnabled            = 12
		settingsPutAreDefaultContextMenusEnabled = 14
		settingsPutAreHostObjectsAllowed         = 16
		settingsPutIsZoomControlEnabled          = 18
	)
	var settings *comObject
	if hr := core.call(coreGetSettings, uintptr(unsafe.Pointer(&settings))); int32(hr) < 0 || settings == nil {
		return fmt.Errorf("get WebView2 settings: HRESULT %#x", uint32(hr))
	}
	defer release(settings)
	put := func(slot int, enabled bool, name string) error {
		if hr := settings.call(slot, boolArg(enabled)); int32(hr) < 0 {
			return fmt.Errorf("configure WebView2 %s: HRESULT %#x", name, uint32(hr))
		}
		return nil
	}
	if err := put(settingsPutAreDevToolsEnabled, opts.Debug, "developer tools"); err != nil {
		return err
	}
	if err := put(settingsPutAreDefaultContextMenusEnabled, opts.Debug, "context menus"); err != nil {
		return err
	}
	if external {
		if err := put(settingsPutIsWebMessageEnabled, false, "web messages"); err != nil {
			return err
		}
		return put(settingsPutAreHostObjectsAllowed, false, "host objects")
	}
	if opts.ZoomCommands {
		return put(settingsPutIsZoomControlEnabled, false, "zoom")
	}
	return nil
}
