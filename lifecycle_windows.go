package shell

import (
	"fmt"
	"sync/atomic"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

// Slots in the stable WebView2 COM interfaces (IUnknown occupies 0..2).
const (
	coreGetSource                  = 4
	coreAddNavigationCompleted     = 15
	coreRemoveNavigationCompleted  = 16
	coreAddProcessFailed           = 25
	coreRemoveProcessFailed        = 26
	coreCallDevToolsProtocolMethod = 36
	coreGetDevToolsEventReceiver   = 42

	completedGetIsSuccess      = 3
	completedGetWebErrorStatus = 4
	processFailedGetKind       = 3
	receiverAddEvent           = 3
	receiverRemoveEvent        = 4
	// The parameters of a DevTools event are a string getter at slot 3, like the
	// address of a navigation: navigationURI reads both.
)

var (
	iidNavigationCompleted = comGUID{0xd33a35bf, 0x1c49, 0x4f98, [8]byte{0x93, 0xab, 0x00, 0x6e, 0x05, 0x33, 0xfe, 0x1c}}
	iidProcessFailed       = comGUID{0x79e0aea4, 0x990b, 0x42d9, [8]byte{0xaa, 0x1d, 0x0f, 0xcc, 0x2e, 0x5b, 0xc7, 0xf1}}
	iidDevToolsEvent       = comGUID{0xe2fda4be, 0x5456, 0x406c, [8]byte{0xa2, 0x61, 0x3d, 0x45, 0x21, 0x38, 0x36, 0x2c}}
)

// installLifecycle reports the page's events and console from the web view.
func installLifecycle(w webview2.WebView, onPage func(PageEvent), onConsole func(ConsoleMessage)) (func(), error) {
	core, err := webViewCore(w)
	if err != nil {
		return nil, err
	}

	stop, err := subscribeLifecycle(core, onPage, onConsole)
	if err != nil {
		core.call(comRelease)
		return nil, err
	}

	return func() {
		stop()
		core.call(comRelease)
	}, nil
}

// coreSource is the address the web view shows.
func coreSource(core *comObject) string {
	var raw *uint16
	if hr := core.call(coreGetSource, uintptr(unsafe.Pointer(&raw))); int32(hr) < 0 || raw == nil {
		return ""
	}

	return takeString(raw)
}

// subscribeLifecycle registers what is asked for: page events, console
// messages, or both. The callbacks must return at once: they run inside the
// web view's events.
func subscribeLifecycle(core *comObject, onPage func(PageEvent), onConsole func(ConsoleMessage)) (func(), error) {
	var stops []func()

	stopAll := func() {
		for i := len(stops) - 1; i >= 0; i-- {
			stops[i]()
		}
	}

	if onPage != nil {
		stop, err := subscribePageEvents(core, onPage)
		if err != nil {
			return nil, err
		}

		stops = append(stops, stop)
	}

	if onConsole != nil {
		stop, err := subscribeConsole(core, onConsole)
		if err != nil {
			stopAll()
			return nil, err
		}

		stops = append(stops, stop)
	}

	return stopAll, nil
}

func subscribePageEvents(core *comObject, onPage func(PageEvent)) (func(), error) {
	completed := newWebViewEventHandler(iidNavigationCompleted, func(args *comObject) uintptr {
		var success int32

		var status int32

		args.call(completedGetIsSuccess, uintptr(unsafe.Pointer(&success)))
		args.call(completedGetWebErrorStatus, uintptr(unsafe.Pointer(&status)))

		url := coreSource(core)
		if !isPageURL(url) {
			return 0
		}

		switch {
		case success != 0:
			onPage(PageEvent{Kind: PageLoaded, URL: url})
		case status != webErrorOperationCanceled: // the shell cancels what it sends to the browser
			onPage(PageEvent{Kind: PageLoadFailed, URL: url, Detail: webErrorStatusName(int(status))})
		}

		return 0
	})
	defer completed.release()

	failed := newWebViewEventHandler(iidProcessFailed, func(args *comObject) uintptr {
		var kind int32

		args.call(processFailedGetKind, uintptr(unsafe.Pointer(&kind)))

		if event, ok := pageEventForProcessFailure(int(kind), coreSource(core)); ok {
			onPage(event)
		}

		return 0
	})
	defer failed.release()

	var completedToken, failedToken int64

	if hr := core.call(coreAddNavigationCompleted, uintptr(unsafe.Pointer(completed)), uintptr(unsafe.Pointer(&completedToken))); int32(hr) < 0 {
		return nil, fmt.Errorf("subscribe NavigationCompleted: HRESULT %#x", uint32(hr))
	}

	if hr := core.call(coreAddProcessFailed, uintptr(unsafe.Pointer(failed)), uintptr(unsafe.Pointer(&failedToken))); int32(hr) < 0 {
		core.call(coreRemoveNavigationCompleted, uintptr(completedToken))
		return nil, fmt.Errorf("subscribe ProcessFailed: HRESULT %#x", uint32(hr))
	}

	return func() {
		core.call(coreRemoveProcessFailed, uintptr(failedToken))
		core.call(coreRemoveNavigationCompleted, uintptr(completedToken))
	}, nil
}

// subscribeConsole listens to the Chrome DevTools Protocol, which WebView2
// offers whether or not its developer tools are enabled.
func subscribeConsole(core *comObject, onConsole func(ConsoleMessage)) (func(), error) {
	var stops []func()

	stopAll := func() {
		for i := len(stops) - 1; i >= 0; i-- {
			stops[i]()
		}
	}

	for _, method := range []string{"Runtime.consoleAPICalled", "Runtime.exceptionThrown"} {
		stop, err := subscribeProtocolEvent(core, method, func(params string) {
			if msg, ok := parseConsoleEvent(method, []byte(params)); ok {
				onConsole(msg)
			}
		})
		if err != nil {
			stopAll()
			return nil, err
		}

		stops = append(stops, stop)
	}

	// The page sends nothing until the Runtime domain is enabled.
	if hr := core.call(coreCallDevToolsProtocolMethod, uintptr(unsafe.Pointer(utf16("Runtime.enable"))), uintptr(unsafe.Pointer(utf16("{}"))), 0); int32(hr) < 0 {
		stopAll()
		return nil, fmt.Errorf("enable the DevTools Runtime: HRESULT %#x", uint32(hr))
	}

	return stopAll, nil
}

func subscribeProtocolEvent(core *comObject, method string, onEvent func(params string)) (func(), error) {
	var receiver *comObject

	if hr := core.call(coreGetDevToolsEventReceiver, uintptr(unsafe.Pointer(utf16(method))), uintptr(unsafe.Pointer(&receiver))); int32(hr) < 0 || receiver == nil {
		return nil, fmt.Errorf("get the %s receiver: HRESULT %#x", method, uint32(hr))
	}

	handler := newWebViewEventHandler(iidDevToolsEvent, func(args *comObject) uintptr {
		if params, hr := navigationURI(args); int32(hr) >= 0 {
			onEvent(params)
		}

		return 0
	})
	defer handler.release()

	var token int64

	if hr := receiver.call(receiverAddEvent, uintptr(unsafe.Pointer(handler)), uintptr(unsafe.Pointer(&token))); int32(hr) < 0 {
		receiver.call(comRelease)
		return nil, fmt.Errorf("subscribe %s: HRESULT %#x", method, uint32(hr))
	}

	return func() {
		receiver.call(receiverRemoveEvent, uintptr(token))
		receiver.call(comRelease)
	}, nil
}

// boundedConsole hands console messages to post, but no more than the app has
// room for: past maxPendingConsole waiting messages a page's flood is dropped.
func boundedConsole(post func(func()), fn func(ConsoleMessage)) func(ConsoleMessage) {
	var pending atomic.Int32

	return func(m ConsoleMessage) {
		if pending.Add(1) > maxPendingConsole {
			pending.Add(-1)
			return
		}

		post(func() {
			defer pending.Add(-1)
			fn(m)
		})
	}
}

// takeString reads a string WebView2 allocated and frees it.
func takeString(raw *uint16) string {
	defer windows.CoTaskMemFree(unsafe.Pointer(raw))

	return windows.UTF16PtrToString(raw)
}
