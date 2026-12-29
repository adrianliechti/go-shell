//go:build windows

package livetest

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	shell "github.com/adrianliechti/go-shell"
	"golang.org/x/sys/windows"
)

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	procIsWindow    = user32.NewProc("IsWindow")
	procSendMessage = user32.NewProc("SendMessageW")
)

const (
	wmActivate = 0x0006
	wmClose    = 0x0010
	waInactive = 0
	waActive   = 1
)

// TestMain runs the shell's event loop here, on the main goroutine, and the
// tests on another one, as an app would use it.
func TestMain(m *testing.M) {
	if mode := os.Getenv("GO_SHELL_LIVE_APP"); mode != "" {
		var err error
		switch mode {
		case "overlay":
			err = overlayApp()
		case "close-commands":
			err = closeCommandsApp()
		case "transport":
			err = transportApp()
		default:
			err = errors.New("unexpected live test mode")
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if code, ok := runAsSecondInstance(); ok {
		os.Exit(code)
	}

	ready := make(chan struct{})
	var once sync.Once

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(ready) })
		served.record(r.URL.RequestURI())

		switch r.URL.Path {
		case "/blue":
			fmt.Fprint(w, `<!doctype html><title>blue</title><body style="margin:0;background:#00f">`)
		case "/float":
			// Transparent, except for a red square in the top-left corner.
			fmt.Fprint(w, `<!doctype html><title>float</title><body style="margin:0;background:transparent"><div style="width:40px;height:40px;background:#f00"></div>`)
		default:
			fmt.Fprint(w, "<!doctype html><title>live</title><p>live")
		}
	})

	code := make(chan int, 1)

	go func() {
		select {
		case <-ready:
		case <-time.After(60 * time.Second):
			fmt.Fprintln(os.Stderr, "livetest: the first window never loaded; is the WebView2 runtime installed?")
			os.Exit(1)
		}

		code <- m.Run()
		shell.Quit()
	}()

	if err := shell.Run(shell.Options{Title: "livetest", Handler: handler, Width: 320, Height: 240, OnDisplaysChanged: func() { displayChanges.Add(1) }, Tray: trayOptions(), SingleInstance: instanceID, OnSecondInstance: secondArgs.add, AppUserModelID: appUserModelID, OnSystemEvent: systemLog.add, OnPageEvent: appPages.page, OnConsole: appPages.console}); err != nil {
		fmt.Fprintln(os.Stderr, "livetest:", err)
		os.Exit(1)
	}

	os.Exit(<-code)
}

func isWindow(hwnd uintptr) bool {
	v, _, _ := procIsWindow.Call(hwnd)
	return v != 0
}

func TestOverlayCloseCommands(t *testing.T) {
	runTestApp(t, "close-commands")
}

// Exercise the actual WebView2 bridge. The first command must close only its
// sender, leaving the original window alive until the last window closes both.
func closeCommandsApp() error {
	ready := make(chan struct{})
	var once sync.Once
	result := make(chan error, 1)
	go func() {
		<-ready
		closed := make(chan struct{})
		_, err := shell.NewWindow(shell.WindowOptions{
			Params:  map[string]string{"action": "close-window"},
			OnClose: func() { close(closed) },
		})
		if err == nil {
			<-closed
			_, err = shell.NewWindow(shell.WindowOptions{Params: map[string]string{"action": "close-all"}})
		}
		result <- err
		if err != nil {
			shell.Quit()
		}
	}()
	err := shell.Run(shell.Options{
		Title: "go-shell close test", Width: 480, Height: 300,
		TitleBar:      shell.TitleBarOptions{Overlay: true},
		CloseCommands: true,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if r.URL.Query().Get("action") == "" {
				once.Do(func() { close(ready) })
				fmt.Fprint(w, "<!doctype html><title>main</title>")
				return
			}
			fmt.Fprint(w, `<!doctype html><script>
				window.dispatchEvent(new CustomEvent('shell:command', {
					detail: new URLSearchParams(location.search).get('action')
				}))
			</script>`)
		}),
	})
	if err != nil {
		return err
	}
	select {
	case err := <-result:
		return err
	default:
		return errors.New("application closed before Close All")
	}
}

func send(hwnd uintptr, msg, wparam uintptr) {
	procSendMessage.Call(hwnd, msg, wparam, 0)
}

func TestNewWindowReturnsAWorkingHandle(t *testing.T) {
	w := create(t, shell.WindowOptions{})

	hwnd := w.Handle()
	if hwnd == 0 || !isWindow(hwnd) {
		t.Fatalf("Handle() = %#x is not a window", w.Handle())
	}

	if !w.Visible() {
		t.Fatal("a new window should be visible")
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if isWindow(hwnd) || w.Handle() != 0 {
		t.Fatal("the native window outlived Close")
	}

	if w.Visible() {
		t.Fatal("a closed window reports itself visible")
	}

	if err := w.Show(); !errors.Is(err, shell.ErrWindowClosed) {
		t.Fatalf("Show after Close = %v, want %v", err, shell.ErrWindowClosed)
	}

	if err := w.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestHideAndShow(t *testing.T) {
	w := create(t, shell.WindowOptions{})

	if err := w.Hide(); err != nil {
		t.Fatalf("Hide: %v", err)
	}

	if w.Visible() {
		t.Fatal("still visible after Hide")
	}

	if !isWindow(w.Handle()) {
		t.Fatal("Hide destroyed the window")
	}

	if err := w.Show(); err != nil {
		t.Fatalf("Show: %v", err)
	}

	if !w.Visible() {
		t.Fatal("not visible after Show")
	}
}

func TestOnCloseRunsOnceWhenTheWindowCloses(t *testing.T) {
	closed := make(chan struct{}, 2)
	w := create(t, shell.WindowOptions{OnClose: func() { closed <- struct{}{} }})

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("OnClose did not run")
	}

	select {
	case <-closed:
		t.Fatal("OnClose ran twice")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestHideOnCloseKeepsTheWindowUntilItIsClosedExplicitly(t *testing.T) {
	closed := make(chan struct{}, 1)
	w := create(t, shell.WindowOptions{HideOnClose: true, OnClose: func() { closed <- struct{}{} }})

	// What the close button sends.
	hwnd := w.Handle()
	send(hwnd, wmClose, 0)

	if !isWindow(w.Handle()) {
		t.Fatal("the window was destroyed instead of hidden")
	}

	if w.Visible() {
		t.Fatal("the window is still visible after the user closed it")
	}

	select {
	case <-closed:
		t.Fatal("OnClose ran although the window only hid")
	case <-time.After(100 * time.Millisecond):
	}

	if err := w.Show(); err != nil {
		t.Fatalf("Show after a hide-on-close: %v", err)
	}

	if !w.Visible() {
		t.Fatal("the window did not come back")
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	if isWindow(hwnd) || w.Handle() != 0 {
		t.Fatal("Close did not destroy a hide-on-close window")
	}

	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("OnClose did not run after the explicit Close")
	}
}

func TestOnFocusChangeReportsChangesInOrder(t *testing.T) {
	var mu sync.Mutex
	var seen []bool

	w := create(t, shell.WindowOptions{OnFocusChange: func(focused bool) {
		mu.Lock()
		seen = append(seen, focused)
		mu.Unlock()
	}})

	// The window may or may not already be active: start from a known state,
	// which reports nothing when it was inactive already.
	send(w.Handle(), wmActivate, waInactive)
	time.Sleep(200 * time.Millisecond)

	mu.Lock()
	seen = nil
	mu.Unlock()

	for _, state := range []uintptr{waActive, waActive, waInactive, waInactive, waActive, waInactive} {
		send(w.Handle(), wmActivate, state)
	}

	want := []bool{true, false, true, false}
	waitFor(t, "four focus changes", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seen) >= len(want)
	})

	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()

	if !slices.Equal(seen, want) {
		t.Fatalf("focus changes = %v, want %v (repeats are not changes)", seen, want)
	}
}
