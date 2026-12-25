package shell

import (
	"errors"
	"fmt"
	"strings"
)

// accelerator is a keyboard shortcut as an app writes it: "Alt+Space",
// "Ctrl+Shift+K", "F13". Modifiers and the key are not case sensitive.
type accelerator struct {
	ctrl, alt, shift, win bool

	// key is the canonical name of the one key: "A".."Z", "0".."9", "F1".."F24",
	// or one of the names in acceleratorKeys.
	key string
}

// acceleratorKeys are the named keys, by canonical name, with the aliases that
// spell the same key.
var acceleratorKeys = map[string][]string{
	"Space":       {"space", "spacebar"},
	"Enter":       {"enter", "return"},
	"Tab":         {"tab"},
	"Escape":      {"escape", "esc"},
	"Backspace":   {"backspace"},
	"Delete":      {"delete", "del"},
	"Insert":      {"insert", "ins"},
	"Home":        {"home"},
	"End":         {"end"},
	"PageUp":      {"pageup", "pgup"},
	"PageDown":    {"pagedown", "pgdn"},
	"Up":          {"up"},
	"Down":        {"down"},
	"Left":        {"left"},
	"Right":       {"right"},
	"PrintScreen": {"printscreen", "prtsc", "print"},
}

var acceleratorModifiers = map[string]string{
	"ctrl": "ctrl", "control": "ctrl",
	"alt": "alt", "option": "alt",
	"shift": "shift",
	"win":   "win", "windows": "win", "super": "win", "meta": "win", "cmd": "win", "command": "win",
}

// parseAccelerator reads "Ctrl+Alt+K". Exactly one non-modifier key is
// required, and a modifier may appear once.
func parseAccelerator(text string) (accelerator, error) {
	var a accelerator

	if strings.TrimSpace(text) == "" {
		return a, errors.New("shell: the shortcut is empty")
	}

	for part := range strings.SplitSeq(text, "+") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" {
			return accelerator{}, fmt.Errorf("shell: the shortcut %q has an empty part", text)
		}

		if modifier, ok := acceleratorModifiers[name]; ok {
			var flag *bool

			switch modifier {
			case "ctrl":
				flag = &a.ctrl
			case "alt":
				flag = &a.alt
			case "shift":
				flag = &a.shift
			case "win":
				flag = &a.win
			}

			if *flag {
				return accelerator{}, fmt.Errorf("shell: the shortcut %q names a modifier twice", text)
			}

			*flag = true
			continue
		}

		key, ok := canonicalKey(name)
		if !ok {
			return accelerator{}, fmt.Errorf("shell: the shortcut %q has an unknown key %q", text, strings.TrimSpace(part))
		}

		if a.key != "" {
			return accelerator{}, fmt.Errorf("shell: the shortcut %q has more than one key", text)
		}

		a.key = key
	}

	if a.key == "" {
		return accelerator{}, fmt.Errorf("shell: the shortcut %q has only modifiers", text)
	}

	return a, nil
}

// canonicalKey maps a lower-case key name to its canonical form.
func canonicalKey(name string) (string, bool) {
	if len(name) == 1 && (name[0] >= 'a' && name[0] <= 'z' || name[0] >= '0' && name[0] <= '9') {
		return strings.ToUpper(name), true
	}

	if len(name) >= 2 && name[0] == 'f' {
		n := 0
		for _, c := range name[1:] {
			if c < '0' || c > '9' {
				return "", false
			}

			n = n*10 + int(c-'0')
		}

		if n >= 1 && n <= 24 && name[1] != '0' {
			return "F" + name[1:], true
		}

		return "", false
	}

	for canonical, aliases := range acceleratorKeys {
		for _, alias := range aliases {
			if alias == name {
				return canonical, true
			}
		}
	}

	return "", false
}

// Hotkey is a global keyboard shortcut registered with RegisterHotkey.
type Hotkey struct {
	text string
	id   int
}

// RegisterHotkey makes a shortcut work in every app, also while none of the
// app's windows is focused, and calls fn when it is pressed. The shortcut is
// written like "Alt+Space", "Ctrl+Shift+K" or "F13": any of Ctrl, Alt, Shift and
// Win, then one key. Holding the keys down does not repeat the call.
//
// fn runs on a goroutine of its own, one call at a time and in order. Only one
// app can hold a shortcut: when another already has it, or Windows keeps it for
// itself, RegisterHotkey returns an error and nothing is registered. Like
// NewWindow it must be called while Run is active and never from the main
// goroutine. Windows only.
func RegisterHotkey(shortcut string, fn func()) (*Hotkey, error) {
	if !windowHandles {
		return nil, errors.ErrUnsupported
	}

	if fn == nil {
		return nil, errors.New("shell: RegisterHotkey needs a function to call")
	}

	acc, err := parseAccelerator(shortcut)
	if err != nil {
		return nil, err
	}

	if !running.Load() {
		return nil, errWindowNotRunning
	}

	id, err := registerHotkey(acc, shortcut, fn)
	if err != nil {
		return nil, err
	}

	return &Hotkey{text: shortcut, id: id}, nil
}

// Unregister gives the shortcut back. Unregistering twice does nothing.
func (h *Hotkey) Unregister() error {
	if h == nil || h.id == 0 {
		return nil
	}

	id := h.id
	h.id = 0

	return unregisterHotkey(id)
}

// String is the shortcut as it was registered.
func (h *Hotkey) String() string {
	return h.text
}
