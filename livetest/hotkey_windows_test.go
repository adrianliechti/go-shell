//go:build windows

package livetest

import (
	"errors"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	shell "github.com/adrianliechti/go-shell"
)

var (
	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey = user32.NewProc("UnregisterHotKey")
)

const (
	wmHotkey          = 0x0312
	modAltCtrlShift   = 0x0001 | 0x0002 | 0x0004
	modNoRepeat       = 0x4000
	vkF19             = 0x82 // VK_F1 is 0x70
	errHotkeyInUse    = syscall.Errno(1409)
	testHotkey        = "Ctrl+Alt+Shift+F19" // an unlikely shortcut: nothing else binds F19
	testHotkeyIDStart = 0x7000
)

// tryRegisterElsewhere is what another app does: register the same combination
// for a window of its own (here: none, the thread).
func tryRegisterElsewhere() error {
	ok, _, err := procRegisterHotKey.Call(0, testHotkeyIDStart, modAltCtrlShift|modNoRepeat, vkF19)
	if ok == 0 {
		return err
	}

	procUnregisterHotKey.Call(0, testHotkeyIDStart)
	return nil
}

// press delivers WM_HOTKEY as Windows does when the keys go down. The shell
// numbers its shortcuts from 1, and ignores ids it does not know, so trying a
// few reaches whichever one the test registered without synthesizing keystrokes
// that would reach the app the user is typing in.
func press(t *testing.T) {
	t.Helper()

	app := appWindow(t)
	for id := 1; id <= 16; id++ {
		procPostMessage.Call(app, wmHotkey, uintptr(id), 0)
	}
}

func TestHotkeyRunsItsFunctionAndGivesTheShortcutBackWhenUnregistered(t *testing.T) {
	var pressed atomic.Int32

	hk, err := shell.RegisterHotkey(testHotkey, func() { pressed.Add(1) })
	if err != nil {
		t.Skipf("the shortcut %s is taken on this machine: %v", testHotkey, err)
	}

	t.Cleanup(func() { hk.Unregister() })

	if hk.String() != testHotkey {
		t.Errorf("String = %q, want %q", hk.String(), testHotkey)
	}

	// Registered system-wide: another app cannot take it now.
	if err := tryRegisterElsewhere(); !errors.Is(err, errHotkeyInUse) {
		t.Fatalf("another registration of the shortcut = %v, want ERROR_HOTKEY_ALREADY_REGISTERED", err)
	}

	// The same shortcut twice through the API is an error that names it.
	if second, err := shell.RegisterHotkey(testHotkey, func() {}); err == nil {
		second.Unregister()
		t.Fatal("registering the shortcut twice succeeded")
	}

	press(t)
	waitFor(t, "the shortcut's function", func() bool { return pressed.Load() >= 1 })

	if got := pressed.Load(); got != 1 {
		t.Fatalf("the function ran %d times for one key press, want 1 (other ids are ignored)", got)
	}

	if err := hk.Unregister(); err != nil {
		t.Fatalf("Unregister: %v", err)
	}

	if err := tryRegisterElsewhere(); err != nil {
		t.Fatalf("the shortcut was not given back: %v", err)
	}

	press(t)
	time.Sleep(100 * time.Millisecond)

	if got := pressed.Load(); got != 1 {
		t.Fatalf("an unregistered shortcut still ran its function (%d calls)", got)
	}

	if err := hk.Unregister(); err != nil {
		t.Fatalf("a second Unregister: %v", err)
	}
}

func TestHotkeyCanBeRegisteredAgainAfterItWasUnregistered(t *testing.T) {
	for range 3 {
		hk, err := shell.RegisterHotkey(testHotkey, func() {})
		if err != nil {
			t.Skipf("the shortcut %s is taken on this machine: %v", testHotkey, err)
		}

		if err := hk.Unregister(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHotkeyReportsAMalformedShortcutAndOneWindowsKeepsForItself(t *testing.T) {
	if _, err := shell.RegisterHotkey("Ctrl+", func() {}); err == nil {
		t.Error("a malformed shortcut was accepted")
	}

	// Ctrl+Alt+Delete is reserved by Windows and cannot be registered.
	if hk, err := shell.RegisterHotkey("Ctrl+Alt+Delete", func() {}); err == nil {
		hk.Unregister()
		t.Error("Ctrl+Alt+Delete was registered")
	}
}
