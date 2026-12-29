//go:build windows

package livetest

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	shell "github.com/adrianliechti/go-shell"
	"golang.org/x/sys/windows"
)

var (
	procPostMessage = user32.NewProc("PostMessageW")

	trayClicks   atomic.Int32
	trayCommands commandLog
	trayToggles  = make(chan error, 1)
)

type commandLog struct {
	mu   sync.Mutex
	list []string
}

func (l *commandLog) add(c string) {
	l.mu.Lock()
	l.list = append(l.list, c)
	l.mu.Unlock()
}

func (l *commandLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.list...)
}

const (
	wmTrayCallback = 0x8000 + 0x41 // the shell's callback message for its notification icon
	ninSelect      = 0x0400
	wmContextMenu  = 0x007B
	wmKeyDown      = 0x0100
	vkDown         = 0x28
	vkReturn       = 0x0D
	vkEscape       = 0x1B
	menuClass      = "#32768"
)

// trayOptions is the tray the live app runs with: a click handler and a menu.
func trayOptions() *shell.TrayOptions {
	icon := image.NewNRGBA(image.Rect(0, 0, 36, 36))
	for y := 8; y < 28; y++ {
		for x := 8; x < 28; x++ {
			icon.Set(x, y, color.NRGBA{A: 255})
		}
	}

	var buf bytes.Buffer
	png.Encode(&buf, icon)

	return &shell.TrayOptions{
		Icon:         buf.Bytes(),
		Params:       map[string]string{"tray": "1"},
		OnLeftClick:  func() { trayClicks.Add(1) },
		OnRightClick: func() { trayToggles <- shell.ToggleTrayPopover() },
		Menu: []shell.MenuItem{
			{Title: "First", Command: "first"},
			{Separator: true},
			{Title: "Second", Command: "second"},
		},
		OnMenuCommand: trayCommands.add,
	}
}

func menuWindow() uintptr {
	class, _ := windows.UTF16PtrFromString(menuClass)
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(class)), 0)
	return hwnd
}

func waitForMenu(t *testing.T, open bool) uintptr {
	t.Helper()

	var hwnd uintptr
	waitFor(t, "the menu state", func() bool {
		hwnd = menuWindow()
		return (hwnd != 0) == open
	})

	return hwnd
}

func TestTrayClickCallsOnLeftClick(t *testing.T) {
	app := appWindow(t)
	before := trayClicks.Load()

	// What Windows sends the app window for a left click on the icon.
	procPostMessage.Call(app, wmTrayCallback, 0, ninSelect)

	waitFor(t, "OnLeftClick", func() bool { return trayClicks.Load() == before+1 })
}

func TestTrayRightClickCanToggleThePopover(t *testing.T) {
	if err := shell.SetTrayMenu(nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := shell.SetTrayMenu(trayOptions().Menu); err != nil {
			t.Error(err)
		}
		if err := shell.ShowWindow(nil); err != nil {
			t.Error(err)
		}
	})

	procPostMessage.Call(appWindow(t), wmTrayCallback, 0, wmContextMenu)
	select {
	case err := <-trayToggles:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("OnRightClick did not toggle the popover")
	}
	waitFor(t, "the tray popover page", func() bool { return served.has("/?tray=1") })
}

func TestTrayRightClickOpensTheNativeMenuAndAKeyboardChoiceReportsItsCommand(t *testing.T) {
	app := appWindow(t)
	before := len(trayCommands.snapshot())

	procPostMessage.Call(app, wmTrayCallback, 0, wmContextMenu)
	menu := waitForMenu(t, true)

	// Down selects the first item, Return chooses it. The separator is skipped
	// by a second Down, which then reaches "Second".
	for _, key := range []uintptr{vkDown, vkDown, vkReturn} {
		procPostMessage.Call(menu, wmKeyDown, key, 0)
		time.Sleep(30 * time.Millisecond)
	}

	waitForMenu(t, false)
	waitFor(t, "the command", func() bool { return len(trayCommands.snapshot()) == before+1 })

	if got := trayCommands.snapshot()[before]; got != "second" {
		t.Fatalf("command = %q, want %q", got, "second")
	}
}

func TestTrayMenuDismissedWithEscapeReportsNothing(t *testing.T) {
	app := appWindow(t)
	before := len(trayCommands.snapshot())

	procPostMessage.Call(app, wmTrayCallback, 0, wmContextMenu)
	menu := waitForMenu(t, true)

	procPostMessage.Call(menu, wmKeyDown, vkEscape, 0)
	waitForMenu(t, false)

	time.Sleep(100 * time.Millisecond)

	if got := trayCommands.snapshot(); len(got) != before {
		t.Fatalf("a dismissed menu reported %v", got[before:])
	}
}

func TestSetTrayMenuReplacesTheMenu(t *testing.T) {
	app := appWindow(t)

	if err := shell.SetTrayMenu([]shell.MenuItem{{Title: "Only", Command: "only"}}); err != nil {
		t.Fatalf("SetTrayMenu: %v", err)
	}

	t.Cleanup(func() {
		shell.SetTrayMenu([]shell.MenuItem{{Title: "First", Command: "first"}, {Separator: true}, {Title: "Second", Command: "second"}})
	})

	before := len(trayCommands.snapshot())

	procPostMessage.Call(app, wmTrayCallback, 0, wmContextMenu)
	menu := waitForMenu(t, true)

	procPostMessage.Call(menu, wmKeyDown, vkDown, 0)
	time.Sleep(30 * time.Millisecond)
	procPostMessage.Call(menu, wmKeyDown, vkReturn, 0)

	waitFor(t, "the command", func() bool { return len(trayCommands.snapshot()) == before+1 })

	if got := trayCommands.snapshot()[before]; got != "only" {
		t.Fatalf("command = %q, want %q from the new menu", got, "only")
	}
}
