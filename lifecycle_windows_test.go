//go:build windows

package shell

import (
	"runtime"
	"sync"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// An in-process fake of the parts of ICoreWebView2 the lifecycle events use,
// like testNavigationCore does for navigation.
type testLifecycleCore struct {
	comObject
	source                  string
	completed, failed       *webViewEventHandler
	receivers               map[string]*testReceiver
	enabled                 []string
	failFailedAdd, failRecv bool
}

type testReceiver struct {
	comObject
	handler  *webViewEventHandler
	released bool
}

var testLifecycleCoreVtbl = [128]uintptr{
	4: windows.NewCallback(func(c *testLifecycleCore, out **uint16) uintptr {
		encoded, _ := windows.UTF16PtrFromString(c.source)
		hr, _, _ := testSHStrDup.Call(uintptr(unsafe.Pointer(encoded)), uintptr(unsafe.Pointer(out)))
		return hr
	}),
	15: windows.NewCallback(func(c *testLifecycleCore, h *webViewEventHandler, token *int64) uintptr {
		(*comObject)(unsafe.Pointer(h)).call(1)
		c.completed = h
		*token = 15
		return 0
	}),
	16: windows.NewCallback(func(c *testLifecycleCore, token uintptr) uintptr {
		if token != 15 || c.completed == nil {
			return 0x80070057
		}
		(*comObject)(unsafe.Pointer(c.completed)).call(2)
		c.completed = nil
		return 0
	}),
	25: windows.NewCallback(func(c *testLifecycleCore, h *webViewEventHandler, token *int64) uintptr {
		if c.failFailedAdd {
			return 0x80004005
		}
		(*comObject)(unsafe.Pointer(h)).call(1)
		c.failed = h
		*token = 25
		return 0
	}),
	26: windows.NewCallback(func(c *testLifecycleCore, token uintptr) uintptr {
		if token != 25 || c.failed == nil {
			return 0x80070057
		}
		(*comObject)(unsafe.Pointer(c.failed)).call(2)
		c.failed = nil
		return 0
	}),
	36: windows.NewCallback(func(c *testLifecycleCore, method, params *uint16, handler uintptr) uintptr {
		c.enabled = append(c.enabled, windows.UTF16PtrToString(method)+" "+windows.UTF16PtrToString(params))
		return 0
	}),
	42: windows.NewCallback(func(c *testLifecycleCore, name *uint16, out **testReceiver) uintptr {
		if c.failRecv {
			return 0x80004005
		}
		r := &testReceiver{comObject: comObject{vtbl: &testReceiverVtbl}}
		c.receivers[windows.UTF16PtrToString(name)] = r
		*out = r
		return 0
	}),
}

var testReceiverVtbl = [128]uintptr{
	2: windows.NewCallback(func(r *testReceiver) uintptr { r.released = true; return 0 }),
	3: windows.NewCallback(func(r *testReceiver, h *webViewEventHandler, token *int64) uintptr {
		(*comObject)(unsafe.Pointer(h)).call(1)
		r.handler = h
		*token = 3
		return 0
	}),
	4: windows.NewCallback(func(r *testReceiver, token uintptr) uintptr {
		if token != 3 || r.handler == nil {
			return 0x80070057
		}
		(*comObject)(unsafe.Pointer(r.handler)).call(2)
		r.handler = nil
		return 0
	}),
}

type testCompletedArgs struct {
	comObject
	success, status int32
}

var testCompletedArgsVtbl = [128]uintptr{
	3: windows.NewCallback(func(a *testCompletedArgs, out *int32) uintptr { *out = a.success; return 0 }),
	4: windows.NewCallback(func(a *testCompletedArgs, out *int32) uintptr { *out = a.status; return 0 }),
}

type testFailedArgs struct {
	comObject
	kind int32
}

var testFailedArgsVtbl = [128]uintptr{
	3: windows.NewCallback(func(a *testFailedArgs, out *int32) uintptr { *out = a.kind; return 0 }),
}

func newTestLifecycleCore(source string) *testLifecycleCore {
	return &testLifecycleCore{comObject: comObject{vtbl: &testLifecycleCoreVtbl}, source: source, receivers: map[string]*testReceiver{}}
}

func invokeHandler(h *webViewEventHandler, core, args unsafe.Pointer) uintptr {
	runtime.GC() // COM's references must keep the Go handlers alive.

	return (*comObject)(unsafe.Pointer(h)).call(3, uintptr(core), uintptr(args))
}

type lifecycleLog struct {
	mu       sync.Mutex
	pages    []PageEvent
	messages []ConsoleMessage
}

func (l *lifecycleLog) page(e PageEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.pages = append(l.pages, e)
}

func (l *lifecycleLog) console(m ConsoleMessage) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.messages = append(l.messages, m)
}

func TestLifecycleReportsPageLoadsAndFailures(t *testing.T) {
	core := newTestLifecycleCore("http://127.0.0.1:9000/app")

	var log lifecycleLog

	stop, err := subscribeLifecycle(&core.comObject, log.page, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(stop)

	if len(core.receivers) != 0 || len(core.enabled) != 0 {
		t.Fatal("the console was subscribed although only page events were asked for")
	}

	complete := func(source string, success, status int32) {
		core.source = source
		args := &testCompletedArgs{comObject: comObject{vtbl: &testCompletedArgsVtbl}, success: success, status: status}

		if hr := invokeHandler(core.completed, unsafe.Pointer(core), unsafe.Pointer(args)); hr != 0 {
			t.Fatalf("Invoke: HRESULT %#x", hr)
		}
	}

	complete("http://127.0.0.1:9000/app", 1, 0)
	complete("data:text/html;charset=utf-8,x", 1, 0) // a status page of the shell
	complete("about:blank", 1, 0)
	complete("http://127.0.0.1:9000/down", 0, 12) // cannot connect
	complete("https://example.com/", 0, 14)       // canceled: sent to the browser instead
	complete("http://127.0.0.1:9000/expired", 0, 2)

	want := []PageEvent{
		{Kind: PageLoaded, URL: "http://127.0.0.1:9000/app"},
		{Kind: PageLoadFailed, URL: "http://127.0.0.1:9000/down", Detail: "CannotConnect"},
		{Kind: PageLoadFailed, URL: "http://127.0.0.1:9000/expired", Detail: "CertificateExpired"},
	}

	if len(log.pages) != len(want) {
		t.Fatalf("events = %+v, want %+v", log.pages, want)
	}

	for i := range want {
		if log.pages[i] != want[i] {
			t.Errorf("event %d = %+v, want %+v", i, log.pages[i], want[i])
		}
	}
}

func TestLifecycleReportsCrashesAndHangs(t *testing.T) {
	core := newTestLifecycleCore("http://127.0.0.1:9000/app")

	var log lifecycleLog

	stop, err := subscribeLifecycle(&core.comObject, log.page, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(stop)

	for _, kind := range []int32{1, 2, 6, 0, 3, 9} { // renderer, hung, GPU, browser, frame, unknown
		args := &testFailedArgs{comObject: comObject{vtbl: &testFailedArgsVtbl}, kind: kind}

		if hr := invokeHandler(core.failed, unsafe.Pointer(core), unsafe.Pointer(args)); hr != 0 {
			t.Fatalf("Invoke: HRESULT %#x", hr)
		}
	}

	kinds := make([]PageEventKind, len(log.pages))
	for i, e := range log.pages {
		kinds[i] = e.Kind

		if e.URL != "http://127.0.0.1:9000/app" || e.Detail == "" {
			t.Errorf("event %d = %+v", i, e)
		}
	}

	want := []PageEventKind{PageCrashed, PageUnresponsive, PageCrashed, PageCrashed}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}

	for i := range want {
		if kinds[i] != want[i] {
			t.Errorf("kinds = %v, want %v", kinds, want)
			break
		}
	}
}

func TestLifecycleReportsTheConsole(t *testing.T) {
	core := newTestLifecycleCore("http://127.0.0.1:9000/app")

	var log lifecycleLog

	stop, err := subscribeLifecycle(&core.comObject, nil, log.console)
	if err != nil {
		t.Fatal(err)
	}

	if core.completed != nil || core.failed != nil {
		t.Fatal("page events were subscribed although only the console was asked for")
	}

	if len(core.enabled) != 1 || core.enabled[0] != "Runtime.enable {}" {
		t.Fatalf("DevTools calls = %q, want the Runtime domain enabled", core.enabled)
	}

	send := func(method, params string) {
		r := core.receivers[method]
		if r == nil || r.handler == nil {
			t.Fatalf("no handler for %s", method)
		}

		args := &testNavigationArgs{comObject: comObject{vtbl: &testNavigationArgsVtbl}, uri: params}
		if hr := invokeHandler(r.handler, unsafe.Pointer(r), unsafe.Pointer(args)); hr != 0 {
			t.Fatalf("Invoke: HRESULT %#x", hr)
		}
	}

	send("Runtime.consoleAPICalled", `{"type":"error","args":[{"type":"string","value":"bad"},{"type":"number","value":7}]}`)
	send("Runtime.exceptionThrown", `{"exceptionDetails":{"text":"Uncaught","exception":{"type":"object","description":"Error: boom"},"url":"http://x/a.js","lineNumber":2}}`)
	send("Runtime.consoleAPICalled", `{"type":"clear","args":[]}`) // not a message

	if len(log.messages) != 2 {
		t.Fatalf("messages = %+v", log.messages)
	}

	if m := log.messages[0]; m.Level != ConsoleError || m.Text != "bad 7" {
		t.Errorf("first message = %+v", m)
	}

	if m := log.messages[1]; m.Level != ConsoleError || m.Text != "Error: boom" || m.Source != "http://x/a.js" || m.Line != 3 {
		t.Errorf("second message = %+v", m)
	}

	stop()

	for name, r := range core.receivers {
		if r.handler != nil || !r.released {
			t.Errorf("%s: the handler was not removed and the receiver released", name)
		}
	}
}

func TestLifecycleStopRemovesEverything(t *testing.T) {
	webViewEventsMu.Lock()
	before := len(webViewEvents)
	webViewEventsMu.Unlock()

	core := newTestLifecycleCore("")

	stop, err := subscribeLifecycle(&core.comObject, func(PageEvent) {}, func(ConsoleMessage) {})
	if err != nil {
		t.Fatal(err)
	}

	stop()

	if core.completed != nil || core.failed != nil {
		t.Fatal("native page handlers were not removed")
	}

	webViewEventsMu.Lock()
	after := len(webViewEvents)
	webViewEventsMu.Unlock()

	if after != before {
		t.Fatalf("Go handler roots leaked: before %d, after %d", before, after)
	}
}

func TestLifecycleSetupFailuresUndoWhatWasDone(t *testing.T) {
	for name, set := range map[string]func(*testLifecycleCore){
		"process failed": func(c *testLifecycleCore) { c.failFailedAdd = true },
		"receiver":       func(c *testLifecycleCore) { c.failRecv = true },
	} {
		t.Run(name, func(t *testing.T) {
			webViewEventsMu.Lock()
			before := len(webViewEvents)
			webViewEventsMu.Unlock()

			core := newTestLifecycleCore("")
			set(core)

			if stop, err := subscribeLifecycle(&core.comObject, func(PageEvent) {}, func(ConsoleMessage) {}); err == nil {
				stop()
				t.Fatal("setup succeeded")
			}

			if core.completed != nil || core.failed != nil {
				t.Fatal("native page handlers were left registered")
			}

			for n, r := range core.receivers {
				if r.handler != nil {
					t.Errorf("handler of %s left registered", n)
				}
			}

			webViewEventsMu.Lock()
			after := len(webViewEvents)
			webViewEventsMu.Unlock()

			if after != before {
				t.Fatalf("Go handler roots leaked: before %d, after %d", before, after)
			}
		})
	}
}

func TestAFloodOfConsoleMessagesIsBounded(t *testing.T) {
	var (
		mu     sync.Mutex
		queued []func()
		ran    int
	)

	post := func(f func()) {
		mu.Lock()
		defer mu.Unlock()

		queued = append(queued, f)
	}

	handle := boundedConsole(post, func(ConsoleMessage) { ran++ })

	for range 5 * maxPendingConsole {
		handle(ConsoleMessage{Text: "spam"})
	}

	if len(queued) != maxPendingConsole {
		t.Fatalf("%d messages queued, want at most %d", len(queued), maxPendingConsole)
	}

	// Once the app has caught up, messages are accepted again.
	for _, f := range queued {
		f()
	}

	handle(ConsoleMessage{Text: "later"})

	if ran != maxPendingConsole || len(queued) != maxPendingConsole+1 {
		t.Fatalf("ran %d, queued %d after the backlog drained", ran, len(queued))
	}
}
