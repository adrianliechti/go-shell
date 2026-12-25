package shell

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// PageEventKind says what happened to the page in a window.
type PageEventKind int

const (
	// PageLoaded: a page finished loading.
	PageLoaded PageEventKind = iota + 1

	// PageLoadFailed: a page could not be loaded: the server is down, the
	// connection broke, or the certificate is wrong. Detail names the reason.
	// A navigation the shell sends to the browser instead is not a failure.
	PageLoadFailed

	// PageCrashed: the process that renders the page exited. The window shows
	// nothing useful until the app loads a page again.
	PageCrashed

	// PageUnresponsive indicates a page that stopped responding and may
	// recover. On macOS the shell checks visible pages with a timed script.
	PageUnresponsive
)

func (k PageEventKind) String() string {
	switch k {
	case PageLoaded:
		return "PageLoaded"
	case PageLoadFailed:
		return "PageLoadFailed"
	case PageCrashed:
		return "PageCrashed"
	case PageUnresponsive:
		return "PageUnresponsive"
	}

	return fmt.Sprintf("PageEventKind(%d)", int(k))
}

// PageEvent is reported by Options.OnPageEvent and WindowOptions.OnPageEvent.
type PageEvent struct {
	Kind PageEventKind

	// URL is the address of the page, for pages of the web: http and https.
	URL string

	// Detail describes a failure or a process exit. Load failures use
	// WebView2 status names or localized WebKit error messages.
	Detail string
}

// ConsoleLevel is the severity of a console message.
type ConsoleLevel int

const (
	ConsoleDebug ConsoleLevel = iota + 1
	ConsoleLog
	ConsoleInfo
	ConsoleWarning
	ConsoleError
)

func (l ConsoleLevel) String() string {
	switch l {
	case ConsoleDebug:
		return "debug"
	case ConsoleLog:
		return "log"
	case ConsoleInfo:
		return "info"
	case ConsoleWarning:
		return "warning"
	case ConsoleError:
		return "error"
	}

	return fmt.Sprintf("ConsoleLevel(%d)", int(l))
}

// ConsoleMessage is something a page wrote to its console, or an exception it
// did not catch. The page controls it: treat the text as untrusted input.
type ConsoleMessage struct {
	Level ConsoleLevel

	// Text is the arguments of the call, joined by spaces, cut at 4 KiB.
	Text string

	// Source is the address of the script and Line the line, counted from 1,
	// where the message came from; empty and 0 when unknown.
	Source string
	Line   int
}

const (
	maxConsoleText = 4096

	// maxPendingConsole bounds the messages waiting for the app's callback: a
	// page that logs in a loop cannot use the app's memory.
	maxPendingConsole = 1000
)

var webErrorStatusNames = [...]string{
	"Unknown", "CertificateCommonNameIsIncorrect", "CertificateExpired", "ClientCertificateContainsErrors",
	"CertificateRevoked", "CertificateIsInvalid", "ServerUnreachable", "Timeout", "ErrorHttpInvalidServerResponse",
	"ConnectionAborted", "ConnectionReset", "Disconnected", "CannotConnect", "HostNameNotResolved",
	"OperationCanceled", "RedirectFailed", "UnexpectedError", "ValidAuthenticationCredentialsRequired",
	"ValidProxyAuthenticationRequired",
}

const webErrorOperationCanceled = 14

func webErrorStatusName(status int) string {
	if status >= 0 && status < len(webErrorStatusNames) {
		return webErrorStatusNames[status]
	}

	return fmt.Sprintf("Status%d", status)
}

// isPageURL is true for the pages of the web. The status pages the shell shows
// and about:blank are not the app's pages.
func isPageURL(raw string) bool {
	return strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")
}

func truncateText(s string) string {
	if len(s) <= maxConsoleText {
		return s
	}

	s = s[:maxConsoleText]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}

	return s + "…"
}

type remoteObject struct {
	Type                string          `json:"type"`
	Subtype             string          `json:"subtype"`
	Value               json.RawMessage `json:"value"`
	UnserializableValue string          `json:"unserializableValue"`
	Description         string          `json:"description"`
}

func (o remoteObject) text() string {
	switch {
	case o.UnserializableValue != "":
		return o.UnserializableValue
	case o.Type == "undefined":
		return "undefined"
	case len(o.Value) != 0:
		if o.Value[0] == '"' {
			var s string
			if json.Unmarshal(o.Value, &s) == nil {
				return s
			}
		}

		return string(o.Value) // numbers, booleans, null
	case o.Description != "":
		return o.Description
	}

	return o.Type
}

type callFrame struct {
	URL        string `json:"url"`
	LineNumber int    `json:"lineNumber"`
}

type stackTrace struct {
	CallFrames []callFrame `json:"callFrames"`
}

// parseConsoleEvent reads a Chrome DevTools Protocol event: Runtime.consoleAPICalled
// or Runtime.exceptionThrown. It reports false for what is not a message.
func parseConsoleEvent(method string, params []byte) (ConsoleMessage, bool) {
	switch method {
	case "Runtime.consoleAPICalled":
		var p struct {
			Type       string         `json:"type"`
			Args       []remoteObject `json:"args"`
			StackTrace *stackTrace    `json:"stackTrace"`
		}

		if json.Unmarshal(params, &p) != nil || len(p.Args) == 0 {
			return ConsoleMessage{}, false
		}

		texts := make([]string, len(p.Args))
		for i, a := range p.Args {
			texts[i] = a.text()
		}

		msg := ConsoleMessage{Level: consoleLevel(p.Type), Text: truncateText(strings.Join(texts, " "))}

		if p.StackTrace != nil && len(p.StackTrace.CallFrames) != 0 {
			frame := p.StackTrace.CallFrames[0]
			msg.Source, msg.Line = frame.URL, frame.LineNumber+1
		}

		return msg, true

	case "Runtime.exceptionThrown":
		var p struct {
			ExceptionDetails struct {
				Text       string        `json:"text"`
				LineNumber int           `json:"lineNumber"`
				URL        string        `json:"url"`
				Exception  *remoteObject `json:"exception"`
			} `json:"exceptionDetails"`
		}

		if json.Unmarshal(params, &p) != nil {
			return ConsoleMessage{}, false
		}

		d := p.ExceptionDetails

		text := d.Text
		if d.Exception != nil && d.Exception.Description != "" {
			text = d.Exception.Description
		}

		if text == "" {
			return ConsoleMessage{}, false
		}

		return ConsoleMessage{Level: ConsoleError, Text: truncateText(text), Source: d.URL, Line: d.LineNumber + 1}, true
	}

	return ConsoleMessage{}, false
}

func consoleLevel(t string) ConsoleLevel {
	switch t {
	case "debug":
		return ConsoleDebug
	case "info":
		return ConsoleInfo
	case "warning", "warn":
		return ConsoleWarning
	case "error", "assert":
		return ConsoleError
	}

	return ConsoleLog
}

var processFailedDetails = map[int]string{
	0: "the browser process exited",
	1: "the renderer process exited",
	2: "the renderer process stopped responding",
	3: "the renderer process of a frame exited",
}

// pageEventForProcessFailure maps a WebView2 process failure to an event. Failures
// of helper processes, which WebView2 restarts by itself, are not reported.
func pageEventForProcessFailure(kind int, url string) (PageEvent, bool) {
	detail, ok := processFailedDetails[kind]
	if !ok {
		return PageEvent{}, false
	}

	if kind == 2 {
		return PageEvent{Kind: PageUnresponsive, URL: url, Detail: detail}, true
	}

	return PageEvent{Kind: PageCrashed, URL: url, Detail: detail}, true
}

// preparePageHandlers serializes page and console events for each window.
// Platforms call these wrappers on the UI thread before returning to the web view.
func (w *windowHooks) preparePageHandlers(app Options) {
	page, console := w.OnPageEvent, w.OnConsole
	if page == nil {
		page = app.OnPageEvent
	}
	if console == nil {
		console = app.OnConsole
	}
	if page != nil {
		w.OnPageEvent = func(event PageEvent) {
			if !isPageURL(event.URL) {
				return
			}
			event.URL = publicPageURL(event.URL)
			w.events.post(func() { page(event) })
		}
	}
	if console != nil {
		w.OnConsole = boundedConsole(w.events.post, console)
	}
}

// The first request to a Handler can fail before the server removes its
// per-run token. Do not include that credential in diagnostics.
func publicPageURL(raw string) string {
	if !strings.Contains(raw, tokenParam) {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	q := u.Query()
	if !q.Has(tokenParam) {
		return raw
	}
	q.Del(tokenParam)
	u.RawQuery = q.Encode()
	return u.String()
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

		m.Text = truncateText(m.Text)
		m.Source = truncateText(publicPageURL(m.Source))
		post(func() {
			defer pending.Add(-1)
			fn(m)
		})
	}
}
