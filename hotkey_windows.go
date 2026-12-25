//go:build windows

package shell

import (
	"errors"
	"fmt"
	"syscall"
)

var (
	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey = user32.NewProc("UnregisterHotKey")
)

const (
	wmHotkey = 0x0312

	modAlt      = 0x0001
	modControl  = 0x0002
	modShift    = 0x0004
	modWin      = 0x0008
	modNoRepeat = 0x4000

	errorHotkeyAlreadyRegistered = 1409

	// Application hotkey ids run from 0x0000 to 0xBFFF; 0 is not used so that a
	// zero Hotkey means "unregistered".
	maxHotkeyID = 0xBFFF
)

// virtualKeys maps the canonical key names to Windows virtual-key codes.
var virtualKeys = map[string]uint32{
	"Space": 0x20, "Enter": 0x0D, "Tab": 0x09, "Escape": 0x1B, "Backspace": 0x08,
	"Delete": 0x2E, "Insert": 0x2D, "Home": 0x24, "End": 0x23,
	"PageUp": 0x21, "PageDown": 0x22,
	"Left": 0x25, "Up": 0x26, "Right": 0x27, "Down": 0x28,
	"PrintScreen": 0x2C,
}

// virtualKey is the Windows virtual-key code of a canonical key name.
func virtualKey(key string) (uint32, bool) {
	if len(key) == 1 {
		// Letters and digits are their own character codes.
		return uint32(key[0]), true
	}

	if key[0] == 'F' {
		var n uint32
		for _, c := range key[1:] {
			n = n*10 + uint32(c-'0')
		}

		return 0x70 + n - 1, true // VK_F1 is 0x70
	}

	vk, ok := virtualKeys[key]
	return vk, ok
}

// hotkeyModifiers are the RegisterHotKey modifier flags of an accelerator.
func (a accelerator) hotkeyModifiers() uint32 {
	mods := uint32(modNoRepeat)

	if a.ctrl {
		mods |= modControl
	}

	if a.alt {
		mods |= modAlt
	}

	if a.shift {
		mods |= modShift
	}

	if a.win {
		mods |= modWin
	}

	return mods
}

// registerHotkey registers the shortcut with the app window as its target and
// returns its id.
func registerHotkey(acc accelerator, shortcut string, fn func()) (int, error) {
	vk, ok := virtualKey(acc.key)
	if !ok {
		return 0, fmt.Errorf("shell: the key %q has no Windows key code", acc.key)
	}

	var id int

	err := runOnMain(func() error {
		a := theApp
		if a == nil || a.stopping {
			return errWindowNotRunning
		}

		if a.hotkeys == nil {
			a.hotkeys = map[int]func(){}
		}

		next := 0
		for candidate := 1; candidate <= maxHotkeyID; candidate++ {
			if _, used := a.hotkeys[candidate]; !used {
				next = candidate
				break
			}
		}

		if next == 0 {
			return errors.New("shell: too many shortcuts are registered")
		}

		if ok, _, callErr := procRegisterHotKey.Call(a.hwnd, uintptr(next), uintptr(acc.hotkeyModifiers()), uintptr(vk)); ok == 0 {
			if errno, isErrno := callErr.(syscall.Errno); isErrno && errno == errorHotkeyAlreadyRegistered {
				return fmt.Errorf("shell: the shortcut %q is already in use by another app or by Windows", shortcut)
			}

			return fmt.Errorf("shell: cannot register the shortcut %q: %w", shortcut, callErr)
		}

		a.hotkeys[next] = fn
		id = next

		return nil
	})

	return id, err
}

func unregisterHotkey(id int) error {
	return runOnMain(func() error {
		a := theApp
		if a == nil {
			return nil
		}

		if _, ok := a.hotkeys[id]; !ok {
			return nil
		}

		delete(a.hotkeys, id)
		procUnregisterHotKey.Call(a.hwnd, uintptr(id))

		return nil
	})
}

// hotkey runs the function of a pressed shortcut. An id the shell does not know,
// for example one that was just unregistered, is ignored.
func (a *winApp) hotkey(id int) {
	if fn, ok := a.hotkeys[id]; ok {
		a.hotkeyEvents.post(fn)
	}
}
