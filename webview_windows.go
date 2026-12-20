//go:build windows

package shell

import (
	"errors"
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
