//go:build windows

package shell

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/pkg/edge"
)

// Slots in ICoreWebView2Controller (IUnknown occupies 0..2).
const (
	controllerPutIsVisible = 4
	controllerClose        = 24
)

// webViewChromium is the only adapter to go-webview2's private browser field.
// The pinned wrapper exposes neither its Chromium instance nor navigation
// events. Check the field and concrete type before accessing it, so an
// incompatible dependency update returns an error instead of interpreting an
// unknown layout.
func webViewChromium(w webview2.WebView) (*edge.Chromium, error) {
	v := reflect.ValueOf(w)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil, errors.New("unsupported WebView2 wrapper")
	}
	browser := v.Elem().FieldByName("browser")
	if !browser.IsValid() || browser.Kind() != reflect.Interface || browser.IsNil() {
		return nil, errors.New("WebView2 wrapper has no browser")
	}
	browser = browser.Elem()
	if browser.Type() != reflect.TypeFor[*edge.Chromium]() || browser.IsNil() {
		return nil, errors.New("unsupported WebView2 browser")
	}
	return (*edge.Chromium)(browser.UnsafePointer()), nil
}

// webViewDispatchQueue returns a function that takes the work go-webview2's
// Dispatch queued for w, including the replies to the page's bound functions.
// go-webview2 runs that work from its own message loop, which serves a single
// web view; the shell runs one loop for all of its windows and drains every
// web view's queue itself. Like webViewChromium, it checks the private fields'
// types before touching them.
func webViewDispatchQueue(w webview2.WebView) (func() []func(), error) {
	v := reflect.ValueOf(w)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil, errors.New("unsupported WebView2 wrapper")
	}
	m := v.Elem().FieldByName("m")
	q := v.Elem().FieldByName("dispatchq")
	if !m.IsValid() || m.Type() != reflect.TypeFor[sync.Mutex]() ||
		!q.IsValid() || q.Type() != reflect.TypeFor[[]func()]() {
		return nil, errors.New("unsupported WebView2 dispatch queue")
	}
	mu := (*sync.Mutex)(unsafe.Pointer(m.UnsafeAddr()))
	queue := (*[]func())(unsafe.Pointer(q.UnsafeAddr()))
	return func() []func() {
		mu.Lock()
		defer mu.Unlock()
		pending := *queue
		*queue = nil
		return pending
	}, nil
}

// controllerObject is the WebView2 controller as a plain COM object, for the
// methods go-webview2 does not wrap.
func controllerObject(c *edge.Chromium) *comObject {
	if c == nil {
		return nil
	}
	controller := c.GetController()
	if controller == nil {
		return nil
	}
	return (*comObject)(unsafe.Pointer(controller))
}

// setWebViewVisible tells WebView2 whether its host is on screen: a hidden
// web view reports document.visibilityState "hidden" and saves power.
func setWebViewVisible(c *edge.Chromium, visible bool) {
	if controller := controllerObject(c); controller != nil {
		value := uintptr(0)
		if visible {
			value = 1
		}
		controller.call(controllerPutIsVisible, value)
	}
}

// closeWebView shuts the web view down, releasing its renderer. Without it a
// closed window's page would live on in the browser process until the app
// exits, which with a tray may be much later.
func closeWebView(c *edge.Chromium) {
	if controller := controllerObject(c); controller != nil {
		controller.call(controllerClose)
	}
}

// configureWebView holds one reference to the core until all of the window's
// subscriptions have been removed. The caller tears them down on any error.
func (sw *shellWindow) configureWebView(spec windowSpec, hooks *windowHooks) error {
	core, err := webViewCore(sw.view)
	if err != nil {
		return err
	}
	sw.cleanup = append(sw.cleanup, func() { core.call(comRelease) })
	if spec.External || sw.app.opts.ZoomCommands {
		if err := configureWebSettings(core, spec.External); err != nil {
			return err
		}
	}

	var stop func()
	if spec.External {
		// Override the wrapper's default clipboard grant. An external site
		// never gets an app binding, even for the initial window reveal.
		sw.chromium.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny)
		reveal := sw.reveal
		sw.chromium.NavigationCompletedCallback = func(*edge.ICoreWebView2, *edge.ICoreWebView2NavigationCompletedEventArgs) {
			reveal.reveal()
		}
		stop, err = subscribeNavigationAllowing(core, sw.external.allow, dispatch, sw.view.Navigate, func(raw string) {
			if u, err := validateExternalURL(raw); err == nil {
				openExternalURL(u.String())
			}
		})
	} else {
		stop, err = subscribePermissions(core, sw.app.base, spec.Microphone)
		if err != nil {
			return err
		}
		sw.cleanup = append(sw.cleanup, stop)
		stop, err = subscribeNavigation(core, sw.app.base, dispatch, sw.view.Navigate, openExternalURL)
	}
	if err != nil {
		return err
	}
	sw.cleanup = append(sw.cleanup, stop)

	if hooks != nil && (hooks.OnPageEvent != nil || hooks.OnConsole != nil) {
		stop, err = subscribeLifecycle(core, hooks.OnPageEvent, hooks.OnConsole)
		if err != nil {
			return err
		}
		sw.cleanup = append(sw.cleanup, stop)
	}
	return nil
}

// Use HRESULTs for settings, as for the event subscriptions. The wrapper
// checks GetLastError, which COM setters do not have to update.
func configureWebSettings(core *comObject, external bool) error {
	const (
		coreGetSettings                  = 3
		settingsPutIsWebMessageEnabled   = 6
		settingsPutAreHostObjectsAllowed = 16
		settingsPutIsZoomControlEnabled  = 18
	)
	var settings *comObject
	if hr := core.call(coreGetSettings, uintptr(unsafe.Pointer(&settings))); int32(hr) < 0 || settings == nil {
		return fmt.Errorf("get WebView2 settings: HRESULT %#x", uint32(hr))
	}
	defer settings.call(comRelease)
	if external {
		if hr := settings.call(settingsPutIsWebMessageEnabled, 0); int32(hr) < 0 {
			return fmt.Errorf("disable web messages: HRESULT %#x", uint32(hr))
		}
		if hr := settings.call(settingsPutAreHostObjectsAllowed, 0); int32(hr) < 0 {
			return fmt.Errorf("disable host objects: HRESULT %#x", uint32(hr))
		}
	} else if hr := settings.call(settingsPutIsZoomControlEnabled, 0); int32(hr) < 0 {
		return fmt.Errorf("disable browser zoom: HRESULT %#x", uint32(hr))
	}
	return nil
}
