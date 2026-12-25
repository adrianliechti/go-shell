package shell

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestConsoleCallsJoinTheirArguments(t *testing.T) {
	msg, ok := parseConsoleEvent("Runtime.consoleAPICalled", []byte(`{
		"type": "warning",
		"args": [
			{"type": "string", "value": "disk"},
			{"type": "number", "value": 42, "description": "42"},
			{"type": "boolean", "value": true},
			{"type": "object", "subtype": "null", "value": null},
			{"type": "undefined"},
			{"type": "number", "unserializableValue": "NaN", "description": "NaN"},
			{"type": "object", "className": "Object", "description": "Object", "objectId": "1"}
		],
		"stackTrace": {"callFrames": [{"url": "http://127.0.0.1:9000/app.js", "lineNumber": 11, "columnNumber": 3}]}
	}`))
	if !ok {
		t.Fatal("not a message")
	}

	if msg.Level != ConsoleWarning {
		t.Errorf("level = %v", msg.Level)
	}

	if want := "disk 42 true null undefined NaN Object"; msg.Text != want {
		t.Errorf("text = %q, want %q", msg.Text, want)
	}

	if msg.Source != "http://127.0.0.1:9000/app.js" || msg.Line != 12 {
		t.Errorf("source = %q:%d, want the script's line 12 (DevTools counts from 0)", msg.Source, msg.Line)
	}
}

func TestConsoleLevels(t *testing.T) {
	for typ, want := range map[string]ConsoleLevel{
		"log": ConsoleLog, "debug": ConsoleDebug, "info": ConsoleInfo, "warning": ConsoleWarning,
		"error": ConsoleError, "assert": ConsoleError, "dir": ConsoleLog, "table": ConsoleLog,
	} {
		msg, ok := parseConsoleEvent("Runtime.consoleAPICalled", []byte(`{"type":"`+typ+`","args":[{"type":"string","value":"x"}]}`))
		if !ok || msg.Level != want {
			t.Errorf("type %q = %v, %v; want %v", typ, msg.Level, ok, want)
		}
	}
}

func TestConsoleCallsWithoutArgumentsAreNotMessages(t *testing.T) {
	for _, params := range []string{`{"type":"clear","args":[]}`, `{"type":"log"}`, `not json`, ``} {
		if _, ok := parseConsoleEvent("Runtime.consoleAPICalled", []byte(params)); ok {
			t.Errorf("%q is a message", params)
		}
	}

	if _, ok := parseConsoleEvent("Runtime.somethingElse", []byte(`{"type":"log","args":[{"type":"string","value":"x"}]}`)); ok {
		t.Error("an event that is not a console event was reported")
	}
}

func TestUncaughtExceptionsAreErrorMessages(t *testing.T) {
	msg, ok := parseConsoleEvent("Runtime.exceptionThrown", []byte(`{
		"timestamp": 1,
		"exceptionDetails": {
			"exceptionId": 1, "text": "Uncaught", "lineNumber": 4, "columnNumber": 9,
			"url": "http://127.0.0.1:9000/app.js",
			"exception": {"type": "object", "subtype": "error", "className": "Error", "description": "Error: boom\n    at run (app.js:5:9)"}
		}
	}`))
	if !ok || msg.Level != ConsoleError || !strings.HasPrefix(msg.Text, "Error: boom") || msg.Line != 5 || msg.Source != "http://127.0.0.1:9000/app.js" {
		t.Fatalf("exception = %+v, %v", msg, ok)
	}

	plain, ok := parseConsoleEvent("Runtime.exceptionThrown", []byte(`{"exceptionDetails":{"text":"Uncaught (in promise)","lineNumber":0}}`))
	if !ok || plain.Text != "Uncaught (in promise)" || plain.Line != 1 {
		t.Fatalf("exception without an object = %+v, %v", plain, ok)
	}

	if _, ok := parseConsoleEvent("Runtime.exceptionThrown", []byte(`{"exceptionDetails":{}}`)); ok {
		t.Error("an exception with no text is a message")
	}
}

func TestConsoleTextIsBounded(t *testing.T) {
	huge := strings.Repeat("é", maxConsoleText) // two bytes each

	msg, ok := parseConsoleEvent("Runtime.consoleAPICalled", []byte(`{"type":"log","args":[{"type":"string","value":"`+huge+`"}]}`))
	if !ok {
		t.Fatal("not a message")
	}

	if len(msg.Text) > maxConsoleText+len("…") {
		t.Fatalf("text is %d bytes", len(msg.Text))
	}

	if !strings.HasSuffix(msg.Text, "é…") {
		t.Fatalf("the text was cut inside a character or not marked: ends %q", msg.Text[len(msg.Text)-6:])
	}
}

func TestPageEventsForProcessFailures(t *testing.T) {
	for kind, want := range map[int]PageEventKind{0: PageCrashed, 1: PageCrashed, 3: PageCrashed, 2: PageUnresponsive} {
		event, ok := pageEventForProcessFailure(kind, "http://127.0.0.1:9000/")
		if !ok || event.Kind != want || event.URL != "http://127.0.0.1:9000/" || event.Detail == "" {
			t.Errorf("kind %d = %+v, %v; want %v", kind, event, ok, want)
		}
	}

	for _, kind := range []int{4, 5, 6, 7, 8, 9, 42, -1} {
		if _, ok := pageEventForProcessFailure(kind, ""); ok {
			t.Errorf("a failure of kind %d, which WebView2 recovers from, was reported", kind)
		}
	}
}

func TestOnlyPagesOfTheWebAreReported(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://127.0.0.1:9000/": true, "https://example.com/x": true,
		"about:blank": false, "data:text/html,x": false, "": false, "edge://crash": false, "file:///C:/x": false,
	} {
		if got := isPageURL(raw); got != want {
			t.Errorf("isPageURL(%q) = %v", raw, got)
		}
	}
}

func TestWebErrorNames(t *testing.T) {
	for status, want := range map[int]string{0: "Unknown", 6: "ServerUnreachable", 12: "CannotConnect", 13: "HostNameNotResolved", 14: "OperationCanceled", 99: "Status99"} {
		if got := webErrorStatusName(status); got != want {
			t.Errorf("name of %d = %q, want %q", status, got, want)
		}
	}
}

func TestKindAndLevelNames(t *testing.T) {
	if PageLoaded.String() != "PageLoaded" || PageCrashed.String() != "PageCrashed" || PageEventKind(9).String() != "PageEventKind(9)" {
		t.Error("page event names")
	}

	if ConsoleError.String() != "error" || ConsoleLevel(9).String() != "ConsoleLevel(9)" {
		t.Error("console level names")
	}
}

func TestWindowOverridesOnlyItsOwnPageHandlers(t *testing.T) {
	got := make(chan string, 3)
	app := Options{
		OnPageEvent: func(PageEvent) { got <- "app page" },
		OnConsole:   func(ConsoleMessage) { got <- "app console" },
	}
	for _, tc := range []struct {
		window        WindowOptions
		page, console string
	}{
		{WindowOptions{}, "app page", "app console"},
		{WindowOptions{OnPageEvent: func(PageEvent) { got <- "own page" }}, "own page", "app console"},
		{WindowOptions{OnConsole: func(ConsoleMessage) { got <- "own console" }}, "app page", "own console"},
	} {
		w := &windowHooks{WindowOptions: tc.window}
		w.preparePageHandlers(app)
		if w.empty() || w.OnPageEvent == nil || w.OnConsole == nil {
			t.Fatal("missing page handlers")
		}
		w.OnPageEvent(PageEvent{Kind: PageLoaded, URL: "https://example.org/"})
		w.OnConsole(ConsoleMessage{})
		for _, want := range []string{tc.page, tc.console} {
			select {
			case v := <-got:
				if v != want {
					t.Fatalf("got %s, want %s", v, want)
				}
			case <-time.After(time.Second):
				t.Fatalf("missing %s", want)
			}
		}
	}
}

func TestPageOptionsAreUnsupportedWithoutWindowHandles(t *testing.T) {
	if desktopSupported {
		t.Skip("this platform supports them")
	}

	for name, opts := range map[string]Options{
		"OnPageEvent": {Title: "App", URL: "http://127.0.0.1:1", OnPageEvent: func(PageEvent) {}},
		"OnConsole":   {Title: "App", URL: "http://127.0.0.1:1", OnConsole: func(ConsoleMessage) {}},
	} {
		if err := Run(opts); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("Run with %s = %v, want ErrUnsupported", name, err)
		}
	}
}

func TestPageCallbacksHideBootstrapCredentialsAndIgnoreStatusPages(t *testing.T) {
	events := make(chan PageEvent, 2)
	console := make(chan ConsoleMessage, 1)
	w := &windowHooks{}
	w.preparePageHandlers(Options{
		OnPageEvent: func(e PageEvent) { events <- e },
		OnConsole:   func(m ConsoleMessage) { console <- m },
	})
	const raw = "http://127.0.0.1/app?shell_token=private&tab=1"
	const want = "http://127.0.0.1/app?tab=1"
	w.OnPageEvent(PageEvent{Kind: PageLoaded, URL: "about:blank"})
	w.OnPageEvent(PageEvent{Kind: PageLoadFailed, URL: raw})
	w.OnConsole(ConsoleMessage{Text: "message", Source: raw})
	if e := <-events; e.URL != want || e.Kind != PageLoadFailed {
		t.Errorf("got page event %+v", e)
	}
	if m := <-console; m.Source != want {
		t.Errorf("got source %q", m.Source)
	}
}
