//go:build darwin && shell_live

package livetest

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	shell "github.com/adrianliechti/go-shell"
)

var (
	trayCommands   = make(chan string, 8)
	systemEvents   = make(chan shell.SystemEvent, 64)
	displayChanges = make(chan struct{}, 64)
	settings       = make(chan string, 1)
	menuCommands   = make(chan string, 2)
	secondLaunch   = make(chan []string, 1)
	instanceName   = fmt.Sprintf("go-shell.livetest.%d", os.Getpid())
)

// Run the real AppKit loop on the process's main thread. A hidden tray app
// keeps it alive between tests and provides a bootstrapped loopback session.
func TestMain(m *testing.M) {
	if id := os.Getenv("GO_SHELL_SECOND_LAUNCH"); id != "" {
		err := shell.Run(shell.Options{Title: "Second", URL: "http://127.0.0.1:1", SingleInstance: id})
		if err != shell.ErrAlreadyRunning {
			fmt.Fprintln(os.Stderr, "second launch:", err)
			os.Exit(1)
		}
		return
	}
	var icon bytes.Buffer
	if err := png.Encode(&icon, image.NewNRGBA(image.Rect(0, 0, 36, 36))); err != nil {
		panic(err)
	}
	if mode := os.Getenv("GO_SHELL_LIVE_APP"); mode != "" {
		var err error
		switch mode {
		case "overlay":
			err = overlayApp()
		case "transport":
			err = transportApp()
		case "click":
			err = clickOnlyApp(icon.Bytes())
		case "panel":
			err = panelApp()
		default:
			err = errors.New("unexpected live test mode")
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	ready := make(chan struct{})
	loaded := sync.OnceFunc(func() { close(ready) })
	code := make(chan int, 1)
	go func() {
		select {
		case <-ready:
		case <-time.After(30 * time.Second):
			fmt.Fprintln(os.Stderr, "WebKit did not load the tray page")
			os.Exit(1)
		}
		code <- m.Run()
		shell.Quit()
	}()

	err := shell.Run(shell.Options{
		Title: "go-shell live tests", Hidden: true,
		AppMenu: []shell.MenuItem{
			{Title: "Settings…", Command: "settings", Key: ","},
			{Title: "Disabled", Command: "disabled", Disabled: true},
		},
		FileMenu: []shell.MenuItem{
			{Title: "New Window", Command: "new-window", Symbol: "macwindow.badge.plus", Key: "n"},
			{Title: "Without Icon", Command: "without-icon", Symbol: "no.such.symbol"},
			{Separator: true},
		},
		CloseCommands: true,
		Tray: &shell.TrayOptions{
			Icon:          icon.Bytes(),
			Menu:          []shell.MenuItem{{Title: "Initial", Command: "initial"}},
			OnMenuCommand: func(command string) { trayCommands <- command },
		},
		OnPageEvent: appPages.page, OnConsole: appPages.console,
		OnSystemEvent:     func(e shell.SystemEvent) { systemEvents <- e },
		OnDisplaysChanged: func() { displayChanges <- struct{}{} },
		SingleInstance:    instanceName, OnSecondInstance: func(args []string) { secondLaunch <- args },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if r.URL.Path == "/favicon.ico" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			loaded()
			if r.URL.Path == "/menu" {
				fmt.Fprint(w, `<!doctype html><script>
					const report = command => fetch('/command?' + command)
					addEventListener('shell:command', e => report(e.detail))
					report('ready')
				</script>`)
				return
			}
			if r.URL.Path == "/command" {
				menuCommands <- r.URL.RawQuery
				return
			}
			if r.URL.Path == "/settings" {
				settings <- r.URL.RequestURI()
			}
			if r.URL.Path == "/drag" {
				fmt.Fprint(w, `<!doctype html><div draggable="true" style="position:fixed;inset:0;user-select:none">drag</div><script>
					const file = new URLSearchParams(location.search).get("file");
					addEventListener("dragstart", ({ dataTransfer }) => {
						dataTransfer.setData("text/plain", "row");
						if (file) dataTransfer.setData("application/x-shell-file", file);
						if (file === "tab") dataTransfer.setData("application/x-shell-tear-off", "1");
					}, true);
					addEventListener("mouseup", () => console.info("button is up"));
				</script>`)
				return
			}
			fmt.Fprint(w, `<!doctype html><title>live</title><script>console.info("loaded", location.pathname)</script>`)
		}),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "Run:", err)
		os.Exit(1)
	}
	os.Exit(<-code)
}

func TestWebViewBackground(t *testing.T) {
	w := create(t, shell.WindowOptions{Hidden: true, BackgroundColor: "#123456"})
	if !checkBackground(w.Handle()) {
		t.Fatal("window and WKWebView must share the configured background")
	}
}

func TestWindow(t *testing.T) {
	closed := make(chan struct{})
	w := create(t, shell.WindowOptions{
		Title: "Panel", Path: "/settings", Params: map[string]string{"tab": "audio"},
		Width: 360, Height: 220, Hidden: true, HideOnClose: true,
		Frameless: true, Transparent: true, AlwaysOnTop: true, NoActivate: true, SkipTaskbar: true,
		OnClose: func() { close(closed) },
	})
	if w.Handle() == 0 || w.Visible() {
		t.Fatalf("hidden window handle = %x, visible = %t", w.Handle(), w.Visible())
	}
	if got := receive(t, settings); got != "/settings?tab=audio" {
		t.Fatalf("settings request = %s", got)
	}
	r := shell.Rect{X: 100, Y: 150, Width: 320, Height: 180}
	if err := w.SetBounds(r); err != nil {
		t.Fatal(err)
	}
	if got, err := w.Bounds(); err != nil || got != r || w.Visible() {
		t.Fatalf("hidden bounds = %+v, %v, want %+v", got, err, r)
	}
	if err := w.SetInteractiveRegions([]shell.Rect{{Width: 30, Height: 30}}); err != nil {
		t.Fatal(err)
	}
	if err := w.SetClickThrough(true); err != nil {
		t.Fatal(err)
	}
	if err := w.ShowInactive(); err != nil || !w.Visible() {
		t.Fatalf("ShowInactive: %v, visible = %t", err, w.Visible())
	}
	if err := w.SetInteractiveRegions(nil); err != nil || !checkPanel(w.Handle()) {
		t.Fatalf("native panel configuration or click-through failed: %v", err)
	}
	if err := w.Hide(); err != nil || w.Visible() {
		t.Fatalf("Hide: %v, visible = %t", err, w.Visible())
	}
	if err := w.Show(); err != nil || !w.Visible() {
		t.Fatalf("Show: %v, visible = %t", err, w.Visible())
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	receive(t, closed)
	if w.Visible() || !errors.Is(w.Show(), shell.ErrWindowClosed) {
		t.Fatal("closed handle still works")
	}
}

func TestDragOutFile(t *testing.T) {
	interceptDrags()
	for _, test := range []struct{ file, want string }{
		{"/tmp/ü report.pdf", "file:///tmp/u%CC%88%20report.pdf"},
		{"relative.pdf", ""},
		{"", ""},
		{"tab", ""},
	} {
		loaded := make(chan shell.PageEvent, 1)
		w := create(t, shell.WindowOptions{
			Path: "/drag", Params: map[string]string{"file": test.file}, Width: 300, Height: 200,
			NoSavedPlacement: true, NoActivate: true, OnPageEvent: func(e shell.PageEvent) { loaded <- e },
		})
		if e := receive(t, loaded); e.Kind != shell.PageLoaded {
			t.Fatal(e)
		}
		dragMouse(w.Handle(), true, 50)
		x := 50
		waitFor(t, "the drag to begin", func() bool {
			x++
			dragMouse(w.Handle(), false, x)
			return dragged(false) == "row"
		})
		if test.want != "" {
			waitFor(t, "the dragged file", func() bool { return dragged(true) != "" })
		} else {
			time.Sleep(100 * time.Millisecond)
		}
		if got := dragged(true); got != test.want {
			t.Errorf("dragging %q put %q on the pasteboard, want %q", test.file, got, test.want)
		}
		if got, want := dragSlidesBack(), test.file != "tab"; got != want {
			t.Errorf("dragging %q slides back: %v, want %v", test.file, got, want)
		}
	}
}

func TestDragFiles(t *testing.T) {
	interceptDrags()
	holdButton(true)
	defer holdButton(false)
	loaded := make(chan shell.PageEvent, 1)
	said := make(chan shell.ConsoleMessage, 8)
	w := create(t, shell.WindowOptions{
		Path: "/drag", Width: 300, Height: 200, NoSavedPlacement: true, NoActivate: true,
		OnPageEvent: func(e shell.PageEvent) { loaded <- e },
		OnConsole:   func(m shell.ConsoleMessage) { said <- m },
	})
	if e := receive(t, loaded); e.Kind != shell.PageLoaded {
		t.Fatal(e)
	}
	opts := shell.DragOptions{
		Names: []string{"ü 1.jpg", "notes.go-shell-test", "gone.pdf"},
		Write: func(n int, path string) error {
			if n == 2 {
				return errors.New("no such report")
			}
			return os.WriteFile(path, []byte{byte('a' + n)}, 0o600)
		},
	}
	type result struct {
		taken bool
		err   error
	}
	drag := func() <-chan result {
		ended := make(chan result, 1)
		go func() {
			taken, err := shell.DragFiles(opts)
			ended <- result{taken, err}
		}()
		return ended
	}

	dragMouse(w.Handle(), true, 50)
	ended := drag()
	waitFor(t, "the drag to begin", dragBegan)
	folder := t.TempDir()
	lines := strings.Split(takeFiles(folder), "\n")
	if len(lines) != 3 || lines[0] != "ü 1.jpg public.jpeg" || !strings.HasPrefix(lines[1], "notes.go-shell-test ") || lines[2] != "no such report" {
		t.Errorf("took %q", lines)
	}
	for name, want := range map[string]string{"ü 1.jpg": "a", "notes.go-shell-test": "b"} {
		if got, err := os.ReadFile(filepath.Join(folder, name)); string(got) != want {
			t.Errorf("%s is %q, %v", name, got, err)
		}
	}
	if got := receive(t, ended); !got.taken || got.err != nil {
		t.Errorf("dropped, but got %+v", got)
	}
	if m := receive(t, said); m.Text != "button is up" {
		t.Errorf("the page heard %q", m.Text)
	}

	ended = drag()
	waitFor(t, "the next drag to begin", dragBegan)
	if _, err := shell.DragFiles(opts); err == nil {
		t.Error("began a second drag")
	}
	cancelDrag()
	if got := receive(t, ended); got.taken || got.err != nil {
		t.Errorf("canceled, but got %+v", got)
	}

	// The user was faster than the page.
	holdButton(false)
	if got := receive(t, drag()); got.taken || got.err != nil || dragBegan() {
		t.Errorf("released before, but got %+v", got)
	}
}

func TestSingleInstanceSecondProcess(t *testing.T) {
	args := []string{"--flag", "with space", "ü漢字"}
	child := exec.CommandContext(t.Context(), os.Args[0], args...)
	child.Env = append(os.Environ(), "GO_SHELL_SECOND_LAUNCH="+instanceName)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("second process: %v %s", err, out)
	}
	if got := receive(t, secondLaunch); !slices.Equal(got, args) {
		t.Fatalf("received %q, want %q", got, args)
	}
}

func TestDisplayAndWindowCoordinates(t *testing.T) {
	p, err := shell.CursorPosition()
	if err != nil {
		t.Fatal(err)
	}
	d, err := shell.DisplayAt(p)
	if err != nil {
		t.Fatal(err)
	}
	displays, err := shell.Displays()
	if err != nil || !slices.Contains(displays, d) || d.Scale <= 0 {
		t.Fatalf("display at %+v = %+v, displays = %+v, %v", p, d, displays, err)
	}
	w := create(t, shell.WindowOptions{Hidden: true, Width: 320, Height: 180})
	r := shell.Rect{X: d.WorkArea.X + 30, Y: d.WorkArea.Y + 30, Width: 350, Height: 250}
	if err := w.SetBounds(r); err != nil {
		t.Fatal(err)
	}
	if got, err := w.Bounds(); err != nil || got != r {
		t.Fatalf("Bounds = %+v, %v, want %+v", got, err, r)
	}
}

func TestNotifications(t *testing.T) {
	postNotifications()
	receive(t, displayChanges)
	for _, want := range []shell.SystemEvent{shell.SystemSuspending, shell.SystemResumed, shell.SessionDisconnected, shell.SessionConnected, shell.SystemThemeChanged} {
		got := receive(t, systemEvents)
		// Appearance changes may also be generated by AppKit on launch.
		for got == shell.SystemThemeChanged && want != got {
			got = receive(t, systemEvents)
		}
		if got != want {
			t.Fatalf("system event %v, want %v", got, want)
		}
	}
	_ = shell.DarkMode()
}

func TestAppMenu(t *testing.T) {
	w := create(t, shell.WindowOptions{Path: "/menu"})
	if receive(t, menuCommands) != "ready" || !performSettings(w.Handle()) {
		t.Fatal("application menu did not handle Command-comma")
	}
	if got := receive(t, menuCommands); got != "settings" {
		t.Fatalf("application menu dispatched %q", got)
	}
}

func TestWindowPosition(t *testing.T) {
	// Small enough to fit on any screen, where a restored one may not be.
	front := create(t, shell.WindowOptions{Width: 500, Height: 300, NoSavedPlacement: true})
	at := shell.Point{X: 140, Y: 130}
	w := create(t, shell.WindowOptions{Position: &at})
	want, err := front.Bounds()
	if err != nil {
		t.Fatal(err)
	}
	got, err := w.Bounds()
	if err != nil {
		t.Fatal(err)
	}
	want.X, want.Y = at.X, at.Y // in the size of the one in front
	if got != want {
		t.Fatalf("opened at %+v, want %+v", got, want)
	}
}

func TestMenuIcons(t *testing.T) {
	if !menuItemHasIcon("File", "New Window", true) {
		t.Error("an item with a symbol does not show an icon")
	}
	for _, item := range [][2]string{
		{"File", "Close Window"}, {"File", "Close All"},
		{"View", "Reload"}, {"View", "Actual Size"}, {"View", "Zoom In"}, {"View", "Zoom Out"},
	} {
		if !menuItemHasIcon(item[0], item[1], false) {
			t.Errorf("%s › %s has no icon", item[0], item[1])
		}
	}
	if menuItemHasIcon("File", "Without Icon", true) {
		t.Error("an item without a symbol has an icon")
	}
}

func TestFileMenuCloseCommands(t *testing.T) {
	first := create(t, shell.WindowOptions{})
	second := create(t, shell.WindowOptions{})
	if !performFileClose(second.Handle()) || second.Handle() != 0 || first.Handle() == 0 {
		t.Fatal("Close Window should close only the key window")
	}
	third := create(t, shell.WindowOptions{})
	hide := create(t, shell.WindowOptions{HideOnClose: true})
	aux := create(t, shell.WindowOptions{Auxiliary: true})
	if !performFileClose(0) {
		t.Fatal("File menu should end with a separator, Close Window, Close All")
	}
	if first.Handle() != 0 || third.Handle() != 0 {
		t.Fatal("Close All left an ordinary window open")
	}
	if hide.Handle() == 0 || hide.Visible() || aux.Handle() == 0 {
		t.Fatal("Close All should respect HideOnClose and leave auxiliary windows alone")
	}
}

func TestDockRestoresHiddenWindowWithoutTray(t *testing.T) {
	for _, hide := range []bool{false, true} {
		w := create(t, shell.WindowOptions{
			Hidden: true, HideOnClose: hide, NoActivate: true, SkipTaskbar: true,
			NoSavedPlacement: true, Width: 100, Height: 100,
		})
		handle := w.Handle()
		if reopenWithoutTray(handle) != hide || w.Visible() != hide {
			t.Fatalf("Dock reopen with HideOnClose=%t, visible=%t", hide, w.Visible())
		}
		if !hide {
			continue
		}
		userClose(handle)
		if w.Visible() || w.Handle() != handle {
			t.Fatal("user close did not keep the original window hidden")
		}
		if !reopenWithoutTray(handle) || !w.Visible() || w.Handle() != handle {
			t.Fatal("Dock reopen did not restore the original window")
		}
	}
}

func TestUserCloseHidesAndProgrammaticCloseDestroys(t *testing.T) {
	w := create(t, shell.WindowOptions{HideOnClose: true, Width: 360, Height: 220, NoSavedPlacement: true, NoActivate: true})
	userClose(w.Handle())
	if w.Visible() {
		t.Fatal("user close left the window on screen")
	}
	if err := w.Show(); err != nil || !w.Visible() {
		t.Fatalf("cannot reopen window after user close: %v", err)
	}
	if err := w.Close(); err != nil || !errors.Is(w.Show(), shell.ErrWindowClosed) {
		t.Fatalf("programmatic Close did not destroy the window: %v", err)
	}
}

func TestUnresponsivePageRecovers(t *testing.T) {
	if testing.Short() {
		t.Skip("exercises the WebKit response timeout")
	}
	// Only block this test page's script thread. The native UI and the test
	// process keep responding and the script finishes on its own.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><script>
			const until = performance.now() + 10500;
			while (performance.now() < until) {}
		</script>`)
	}))
	defer server.Close()
	events := make(chan shell.PageEvent, 8)
	w := create(t, shell.WindowOptions{
		External: true, Frameless: true, NoActivate: true, SkipTaskbar: true, Width: 16, Height: 16,
		OnPageEvent: func(e shell.PageEvent) { events <- e },
	})
	if err := w.SetClickThrough(true); err != nil {
		t.Fatal(err)
	}
	if err := w.Navigate(server.URL + "/slow"); err != nil {
		t.Fatal(err)
	}

	for _, kind := range []shell.PageEventKind{shell.PageUnresponsive, shell.PageLoaded} {
		select {
		case e := <-events:
			if e.Kind != kind || e.URL != server.URL+"/slow" {
				t.Fatalf("got %+v, want %s", e, kind)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("timed out waiting for %s", kind)
		}
	}
}

func TestRegisterAndReleaseShortcut(t *testing.T) {
	const shortcut = "Cmd+Ctrl+Option+Shift+K"
	for range 2 {
		key, err := shell.RegisterHotkey(shortcut, func() {})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { key.Unregister() })
		if key.String() != shortcut {
			t.Fatalf("shortcut = %q", key)
		}
		if duplicate, err := shell.RegisterHotkey(shortcut, func() {}); err == nil {
			duplicate.Unregister()
			t.Error("a second registration succeeded")
		}
		if err := key.Unregister(); err != nil {
			t.Fatal(err)
		}
		if err := key.Unregister(); err != nil {
			t.Fatal(err)
		}
	}
	if key, err := shell.RegisterHotkey("Cmd+F24", func() {}); err == nil {
		key.Unregister()
		t.Fatal("macOS accepted an unmapped key")
	}
}

func TestTrayCommands(t *testing.T) {
	initial := []shell.MenuItem{{Title: "Initial", Command: "initial"}}
	t.Cleanup(func() {
		if err := shell.SetTrayMenu(initial); err != nil {
			t.Error(err)
		}
	})
	if trayAction(false) != 1 || receive(t, trayCommands) != "initial" {
		t.Fatal("initial tray menu not installed")
	}
	if err := shell.SetTrayMenu([]shell.MenuItem{
		{Title: "Updated", Command: "updated"}, {Separator: true}, {Title: "Unavailable", Command: "disabled", Disabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	if trayAction(false) != 3 || receive(t, trayCommands) != "updated" {
		t.Fatal("tray menu not updated")
	}
	if err := shell.SetTrayMenu(nil); err != nil || trayAction(false) != 0 {
		t.Fatalf("failed to clear tray menu: %v", err)
	}
}

func TestClickOnlyTray(t *testing.T) { runTestApp(t, "click") }

func TestLastPassivePanelClosesApp(t *testing.T) { runTestApp(t, "panel") }

// With no tray, the last panel must keep Run alive and then let it finish,
// even though AppKit normally ignores panels when counting document windows.
func panelApp() error {
	result := make(chan error, 1)
	ready := make(chan struct{})
	loaded := sync.OnceFunc(func() { close(ready) })
	go func() {
		<-ready
		panel, err := shell.NewWindow(shell.WindowOptions{
			NoActivate: true, SkipTaskbar: true, Frameless: true, Width: 30, Height: 30,
		})
		if err == nil {
			closeInitialWindow()
			if !panel.Visible() {
				err = errors.New("closing the initial window also closed the panel")
			} else {
				err = panel.Close()
			}
		}
		result <- err
		if err != nil {
			shell.Quit()
		}
	}()
	err := shell.Run(shell.Options{
		Title: "go-shell panel test", Width: 320, Height: 180,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, "<!doctype html><title>go-shell live tests</title>")
		}),
		OnPageEvent: func(e shell.PageEvent) {
			if e.Kind == shell.PageLoaded {
				loaded()
			}
		},
	})
	if err != nil {
		return err
	}
	return <-result
}

// Exercise an initial window with app-level page events and a click-only
// status item in a separate process. AppKit owns the main thread.
func clickOnlyApp(icon []byte) error {
	result := make(chan error, 1)
	clicked := make(chan struct{}, 1)
	toggled := make(chan error, 1)
	trayLoaded := make(chan struct{}, 1)
	ready := make(chan struct{}, 1)
	go func() {
		defer shell.Quit()
		select {
		case <-ready:
		case <-time.After(20 * time.Second):
			result <- errors.New("initial page never ready")
			return
		}
		if err := shell.SetTrayMenu([]shell.MenuItem{{Title: "One", Command: "one"}}); err == nil {
			result <- errors.New("accepted menu without a callback")
			return
		}
		if trayAction(true) != 0 {
			result <- errors.New("click-only tray created a popover or menu")
			return
		}
		select {
		case <-clicked:
		case <-time.After(5 * time.Second):
			result <- errors.New("left click never arrived")
			return
		}
		rightClickTray()
		select {
		case err := <-toggled:
			if err != nil {
				result <- err
				return
			}
		case <-time.After(5 * time.Second):
			result <- errors.New("right click never arrived")
			return
		}
		select {
		case <-trayLoaded:
		case <-time.After(5 * time.Second):
			result <- errors.New("the tray popover page did not load")
			return
		}
		if !trayPopoverVisible() {
			result <- errors.New("the tray popover did not open")
			return
		}
		if err := shell.ToggleTrayPopover(); err != nil {
			result <- err
			return
		}
		if trayPopoverVisible() {
			result <- errors.New("the tray popover did not close")
			return
		}
		result <- nil
	}()
	err := shell.Run(shell.Options{
		Title: "go-shell click test", Width: 320, Height: 180,
		Tray: &shell.TrayOptions{
			Icon:         icon,
			Params:       map[string]string{"tray": "1"},
			OnClick:      func() { clicked <- struct{}{} },
			OnRightClick: func() { toggled <- shell.ToggleTrayPopover() },
		},
		OnPageEvent: func(e shell.PageEvent) {
			if e.Kind == shell.PageLoaded {
				ready <- struct{}{}
			}
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("tray") == "1" {
				trayLoaded <- struct{}{}
			}
			fmt.Fprint(w, "<!doctype html><title>go-shell live tests</title>")
		}),
	})
	if err != nil {
		return err
	}
	return <-result
}

func TestFocusCallbacks(t *testing.T) {
	changes := make(chan bool, 4)
	w := create(t, shell.WindowOptions{Hidden: true, OnFocusChange: func(focused bool) {
		changes <- focused
	}})
	focusNotifications(w.Handle())
	if !receive(t, changes) || receive(t, changes) {
		t.Fatal("expected a focus event followed by a blur")
	}
}

func TestDockBadge(t *testing.T) {
	var icon bytes.Buffer
	if err := png.Encode(&icon, image.NewNRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	panel := create(t, shell.WindowOptions{Hidden: true, SkipTaskbar: true})
	if err := panel.SetOverlayIcon(icon.Bytes(), "Unread"); err == nil {
		t.Fatal("SkipTaskbar window installed a Dock badge")
	}

	first := create(t, shell.WindowOptions{Hidden: true})
	second := create(t, shell.WindowOptions{Hidden: true})
	for _, w := range []*shell.Window{first, second} {
		if err := w.SetOverlayIcon(icon.Bytes(), "Unread"); err != nil || !badgeOwnedBy(w.Handle()) {
			t.Fatalf("failed to install Dock badge: %v", err)
		}
	}
	if err := first.Close(); err != nil || !badgeOwnedBy(second.Handle()) {
		t.Fatalf("closing first window lost second window's badge: %v", err)
	}
	if err := second.SetOverlayIcon(nil, ""); err != nil || !badgeOwnedBy(0) {
		t.Fatalf("failed to clear Dock badge: %v", err)
	}
	if err := second.SetOverlayIcon(icon.Bytes(), "Unread"); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil || !badgeOwnedBy(0) {
		t.Fatalf("badge outlived its owner: %v", err)
	}
}

func TestFixedTitleAndLimitsAfterPageLoad(t *testing.T) {
	events := make(chan shell.PageEvent, 4)
	w := create(t, shell.WindowOptions{
		Title: "Fixed title", Hidden: true, Fixed: true,
		Width: 400, Height: 300, MinWidth: 300, MinHeight: 200, MaxWidth: 600, MaxHeight: 450,
		OnPageEvent: func(e shell.PageEvent) { events <- e },
	})
	if e := receive(t, events); e.Kind != shell.PageLoaded {
		t.Fatalf("expected a loaded page, got %+v", e)
	}
	if !checkFixedWindow(w.Handle()) {
		t.Fatal("native window lost its explicit title, fixed style or size limits")
	}
}

func TestBoundsWhileZoomed(t *testing.T) {
	w := create(t, shell.WindowOptions{NoSavedPlacement: true, Width: 360, Height: 240})
	before, err := w.Bounds()
	if err != nil {
		t.Fatal(err)
	}
	if !zoomWindow(w.Handle()) {
		t.Fatal("AppKit did not zoom a resizable window")
	}
	if got, err := w.Bounds(); err != nil || got != before {
		t.Fatalf("zoomed Bounds = %+v, %v, want %+v", got, err, before)
	}
	after := before
	after.Width += 20
	if err := w.SetBounds(after); err != nil {
		t.Fatal(err)
	}
	if zoomWindow(w.Handle()) {
		t.Fatal("unzoom failed")
	}
	if got, err := w.Bounds(); err != nil || got != after {
		t.Fatalf("restored bounds = %+v, %v, want %+v", got, err, after)
	}
}
