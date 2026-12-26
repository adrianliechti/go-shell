package shell

import (
	"fmt"
	"unsafe"
)

// Slots in the stable WebView2 COM interfaces (IUnknown occupies 0..2).
const (
	coreGetSource                  = 4
	coreAddNavigationCompleted     = 15
	coreAddProcessFailed           = 25
	coreCallDevToolsProtocolMethod = 36
	coreGetDevToolsEventReceiver   = 42

	webErrorOperationCanceled = 14

	completedGetIsSuccess      = 3
	completedGetWebErrorStatus = 4
	processFailedGetKind       = 3
	receiverAddEvent           = 3
	devToolsGetParams          = 3
)

var (
	iidNavigationCompleted = comGUID{0xd33a35bf, 0x1c49, 0x4f98, [8]byte{0x93, 0xab, 0x00, 0x6e, 0x05, 0x33, 0xfe, 0x1c}}
	iidProcessFailed       = comGUID{0x79e0aea4, 0x990b, 0x42d9, [8]byte{0xaa, 0x1d, 0x0f, 0xcc, 0x2e, 0x5b, 0xc7, 0xf1}}
	iidDevToolsEvent       = comGUID{0xe2fda4be, 0x5456, 0x406c, [8]byte{0xa2, 0x61, 0x3d, 0x45, 0x21, 0x38, 0x36, 0x2c}}
)

// coreSource is the address the web view shows.
func coreSource(core *comObject) string {
	source, _ := webViewString(core, coreGetSource)
	return source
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
	stopCompleted, err := subscribeWebViewEvent(core, coreAddNavigationCompleted, iidNavigationCompleted, "NavigationCompleted", func(args *comObject) uintptr {
		var success, status int32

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
	if err != nil {
		return nil, err
	}

	stopFailed, err := subscribeWebViewEvent(core, coreAddProcessFailed, iidProcessFailed, "ProcessFailed", func(args *comObject) uintptr {
		var kind int32

		args.call(processFailedGetKind, uintptr(unsafe.Pointer(&kind)))

		if event, ok := pageEventForProcessFailure(int(kind), coreSource(core)); ok {
			onPage(event)
		}

		return 0
	})
	if err != nil {
		stopCompleted()
		return nil, err
	}
	return func() {
		stopFailed()
		stopCompleted()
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

	stop, err := subscribeWebViewEvent(receiver, receiverAddEvent, iidDevToolsEvent, method, func(args *comObject) uintptr {
		if params, hr := webViewString(args, devToolsGetParams); int32(hr) >= 0 {
			onEvent(params)
		}

		return 0
	})
	if err != nil {
		release(receiver)
		return nil, err
	}

	return func() {
		stop()
		release(receiver)
	}, nil
}
