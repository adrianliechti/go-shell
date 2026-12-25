//go:build windows || (darwin && shell_live)

package livetest

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	shell "github.com/adrianliechti/go-shell"
)

type pageLog struct {
	mu       sync.Mutex
	events   []shell.PageEvent
	messages []shell.ConsoleMessage
}

func (l *pageLog) page(e shell.PageEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.events = append(l.events, e)
}

func (l *pageLog) console(m shell.ConsoleMessage) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.messages = append(l.messages, m)
}

func (l *pageLog) eventsFor(urlPrefix string) []shell.PageEvent {
	l.mu.Lock()
	defer l.mu.Unlock()

	var out []shell.PageEvent

	for _, e := range l.events {
		if strings.HasPrefix(e.URL, urlPrefix) {
			out = append(out, e)
		}
	}

	return out
}

func (l *pageLog) texts() []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	var out []string

	for _, m := range l.messages {
		out = append(out, m.Level.String()+": "+m.Text)
	}

	return out
}

// appPages receives the events of windows that set no handlers of their own:
// Options.OnPageEvent and Options.OnConsole in TestMain.
var appPages pageLog

func pageServer(t *testing.T) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>talker</title><body style="margin:0;background:#00f"><script>
console.log("hello", 42);
console.warn("careful");
console.error("bad");
setTimeout(function () { throw new Error("boom"); }, 0);
</script>`)
	}))
	t.Cleanup(server.Close)

	return server
}

// closedPort is an address where nothing listens.
func closedPort(t *testing.T) string {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr := ln.Addr().String()
	ln.Close()

	return "http://" + addr + "/"
}

func TestWindowReportsItsPageAndConsoleToItsOwnHandlers(t *testing.T) {
	server := pageServer(t)

	var own pageLog

	w := create(t, shell.WindowOptions{External: true, Hidden: true, OnPageEvent: own.page, OnConsole: own.console})

	// The loading page of the shell is not the app's page.
	time.Sleep(300 * time.Millisecond)

	if got := own.eventsFor(""); len(got) != 0 {
		t.Fatalf("the shell's own status page was reported: %+v", got)
	}

	if err := w.Navigate(server.URL + "/talk"); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "the page to load", func() bool { return len(own.eventsFor(server.URL)) > 0 })

	if got := own.eventsFor(server.URL); len(got) != 1 || got[0].Kind != shell.PageLoaded || got[0].URL != server.URL+"/talk" {
		t.Fatalf("events = %+v, want one PageLoaded for /talk", got)
	}

	waitFor(t, "the console messages", func() bool { return len(own.texts()) >= 4 })

	texts := own.texts()

	want := []string{"log: hello 42", "warning: careful", "error: bad"}
	if !slices.Equal(texts[:3], want) {
		t.Errorf("console = %q, want it to start with %q", texts, want)
	}

	if !strings.HasPrefix(texts[3], "error: Error: boom") {
		t.Errorf("the uncaught exception = %q, want an error: Error: boom", texts[3])
	}

	own.mu.Lock()

	source := own.messages[0].Source
	line := own.messages[0].Line

	own.mu.Unlock()

	if source != server.URL+"/talk" || line != 2 {
		t.Errorf("first message from %s line %d, want the page's line 2", source, line)
	}

	// Its own handlers replace the app's.
	if got := appPages.eventsFor(server.URL); len(got) != 0 {
		t.Errorf("the app's handler also got %+v", got)
	}
}

func TestWindowWithoutHandlersUsesTheAppsAndFailuresAreReported(t *testing.T) {
	server := pageServer(t)

	w := create(t, shell.WindowOptions{External: true, Hidden: true})

	if err := w.Navigate(server.URL + "/app-level"); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "the app's page handler", func() bool { return len(appPages.eventsFor(server.URL)) > 0 })

	waitFor(t, "the app's console handler", func() bool {
		return slices.Contains(appPages.texts(), "warning: careful")
	})

	dead := closedPort(t)

	if err := w.Navigate(dead); err != nil {
		t.Fatal(err)
	}

	waitFor(t, "the load failure", func() bool { return len(appPages.eventsFor(dead)) > 0 })

	got := appPages.eventsFor(dead)[0]
	if got.Kind != shell.PageLoadFailed || got.Detail == "" || got.Detail == "OperationCanceled" {
		t.Fatalf("event = %+v, want PageLoadFailed with a reason", got)
	}

	t.Logf("closed port: %+v", got)
}
