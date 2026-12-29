//go:build windows

package shell

import (
	"slices"
	"sync"
	"testing"
	"time"
)

// trayApp is an app with a tray whose menu is a fake that answers at once.
func trayApp(opts TrayOptions, answer string) (*winApp, *[]uintptr) {
	owners := new([]uintptr)
	a := &winApp{hwnd: 77, opts: Options{Tray: &opts}}
	a.tray = &trayIcon{app: a}
	a.trayMenu = opts.Menu
	a.chooseMenu = func(owner uintptr, items []MenuItem) string {
		*owners = append(*owners, owner)
		return answer
	}

	return a, owners
}

func TestRightClickOpensTheMenuAndReportsTheChosenCommand(t *testing.T) {
	var mu sync.Mutex
	var got []string

	menu := []MenuItem{{Title: "Settings", Command: "settings"}, {Separator: true}, {Title: "Quit", Command: "quit"}}
	a, owners := trayApp(TrayOptions{Menu: menu, OnMenuCommand: func(c string) {
		mu.Lock()
		got = append(got, c)
		mu.Unlock()
	}}, "quit")

	a.tray.event(0, wmContextMenu)

	if len(*owners) != 1 || (*owners)[0] != a.hwnd {
		t.Fatalf("the menu was owned by %v, want the app window %d", *owners, a.hwnd)
	}

	waitFor(t, "the command", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 1 })

	if got[0] != "quit" {
		t.Fatalf("command = %q, want %q", got[0], "quit")
	}
}

func TestDismissingTheMenuReportsNothing(t *testing.T) {
	called := make(chan string, 1)
	a, _ := trayApp(TrayOptions{Menu: []MenuItem{{Title: "A", Command: "a"}}, OnMenuCommand: func(c string) { called <- c }}, "")

	a.tray.event(0, wmContextMenu)

	select {
	case c := <-called:
		t.Fatalf("a dismissed menu reported %q", c)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestAClickWhileTheMenuIsOpenIsIgnored(t *testing.T) {
	a, owners := trayApp(TrayOptions{Menu: []MenuItem{{Title: "A", Command: "a"}}, OnMenuCommand: func(string) {}}, "")

	// The menu runs a modal loop that still delivers the icon's messages.
	a.chooseMenu = func(owner uintptr, items []MenuItem) string {
		*owners = append(*owners, owner)
		a.tray.event(0, wmContextMenu)
		return ""
	}

	a.tray.event(0, wmContextMenu)

	if len(*owners) != 1 {
		t.Fatalf("the menu opened %d times, want 1", len(*owners))
	}

	if a.menuOpen {
		t.Fatal("the menu is still marked open after it closed")
	}
}

func TestCommandsReachTheAppInTheOrderTheyWereChosen(t *testing.T) {
	var mu sync.Mutex
	var got []string

	answers := []string{"one", "two", "three"}
	a, _ := trayApp(TrayOptions{Menu: []MenuItem{{Title: "A", Command: "a"}}, OnMenuCommand: func(c string) {
		mu.Lock()
		got = append(got, c)
		mu.Unlock()
	}}, "")

	for _, answer := range answers {
		a.chooseMenu = func(uintptr, []MenuItem) string { return answer }
		a.tray.event(0, wmContextMenu)
	}

	waitFor(t, "all commands", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == len(answers) })

	if !slices.Equal(got, answers) {
		t.Fatalf("commands = %v, want %v", got, answers)
	}
}

func TestClickCallsOnClickInsteadOfThePopover(t *testing.T) {
	clicks := make(chan struct{}, 4)
	a, _ := trayApp(TrayOptions{OnClick: func() { clicks <- struct{}{} }}, "")

	for _, event := range []uintptr{ninSelect, ninKeySelect} {
		a.tray.event(0, event)
	}

	for range 2 {
		select {
		case <-clicks:
		case <-time.After(5 * time.Second):
			t.Fatal("OnClick did not run for a click and a keyboard selection")
		}
	}

	if a.popover != nil {
		t.Fatal("a tray with OnClick created a popover")
	}
}

func TestRightClickWithoutAMenuIsAClick(t *testing.T) {
	clicks := make(chan struct{}, 1)
	a, owners := trayApp(TrayOptions{OnClick: func() { clicks <- struct{}{} }}, "x")

	a.tray.event(0, wmContextMenu)

	select {
	case <-clicks:
	case <-time.After(5 * time.Second):
		t.Fatal("a right click without a menu did not click")
	}

	if len(*owners) != 0 {
		t.Fatal("a menu opened although the tray has none")
	}
}

func TestTrayClickHandlers(t *testing.T) {
	clicks := make(chan string, 3)
	a, owners := trayApp(TrayOptions{
		OnClick:      func() { clicks <- "fallback" },
		OnLeftClick:  func() { clicks <- "left" },
		OnRightClick: func() { clicks <- "right" },
	}, "")
	for _, event := range []uintptr{wmContextMenu, ninSelect, ninKeySelect} {
		a.tray.event(0, event)
	}

	for _, want := range []string{"right", "left", "left"} {
		select {
		case got := <-clicks:
			if got != want {
				t.Fatalf("handler = %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s handler did not run", want)
		}
	}

	if a.popoverPending {
		t.Fatal("a handled click requested the popover")
	}

	a.trayMenu = []MenuItem{{Title: "Settings", Command: "settings"}}
	a.tray.event(0, wmContextMenu)
	a.tray.event(0, ninSelect)
	if len(*owners) != 1 {
		t.Fatal("right click did not open the native menu")
	}
	select {
	case got := <-clicks:
		if got != "left" {
			t.Fatalf("menu click called the %q handler", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("left handler did not run after the menu closed")
	}
}

func TestTrayLeftHandlerKeepsTheDefaultRightAction(t *testing.T) {
	a, _ := trayApp(TrayOptions{OnLeftClick: func() {}}, "")
	a.tray.event(0, wmContextMenu)
	if !a.popoverPending {
		t.Fatal("right click did not request the popover")
	}
}

func TestNoMenuOnceTheAppIsStopping(t *testing.T) {
	a, owners := trayApp(TrayOptions{Menu: []MenuItem{{Title: "A", Command: "a"}}, OnMenuCommand: func(string) {}}, "a")
	a.stopping = true

	a.tray.event(0, wmContextMenu)

	if len(*owners) != 0 {
		t.Fatal("a menu opened while the app was stopping")
	}
}

func TestOtherTrayEventsDoNothing(t *testing.T) {
	a, owners := trayApp(TrayOptions{OnClick: func() { t.Error("OnClick ran") }, Menu: []MenuItem{{Title: "A", Command: "a"}}, OnMenuCommand: func(string) {}}, "a")

	for _, event := range []uintptr{0x0200 /* WM_MOUSEMOVE */, 0x0201 /* WM_LBUTTONDOWN */, 0x0405 /* NIN_POPUPOPEN */} {
		a.tray.event(0, event)
	}

	time.Sleep(50 * time.Millisecond)

	if len(*owners) != 0 {
		t.Fatal("an unrelated event opened the menu")
	}
}
