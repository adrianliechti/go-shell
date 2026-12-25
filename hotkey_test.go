package shell

import (
	"errors"
	"strings"
	"testing"
)

func TestParseAccelerator(t *testing.T) {
	tests := []struct {
		text string
		want accelerator
	}{
		{"Alt+Space", accelerator{alt: true, key: "Space"}},
		{"ctrl+shift+k", accelerator{ctrl: true, shift: true, key: "K"}},
		{"  Control + Alt + Delete ", accelerator{ctrl: true, alt: true, key: "Delete"}},
		{"Win+Shift+S", accelerator{win: true, shift: true, key: "S"}},
		{"Super+1", accelerator{win: true, key: "1"}},
		{"Cmd+Option+Esc", accelerator{win: true, alt: true, key: "Escape"}},
		{"F13", accelerator{key: "F13"}},
		{"f24", accelerator{key: "F24"}},
		{"Ctrl+F1", accelerator{ctrl: true, key: "F1"}},
		{"Ctrl+PgUp", accelerator{ctrl: true, key: "PageUp"}},
		{"Shift+Return", accelerator{shift: true, key: "Enter"}},
		{"Print", accelerator{key: "PrintScreen"}},
		{"Alt+Left", accelerator{alt: true, key: "Left"}},
		{"z", accelerator{key: "Z"}},
	}

	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			got, err := parseAccelerator(tt.text)
			if err != nil || got != tt.want {
				t.Fatalf("parseAccelerator(%q) = %+v, %v; want %+v", tt.text, got, err, tt.want)
			}
		})
	}
}

func TestParseAcceleratorRejects(t *testing.T) {
	tests := []struct {
		text string
		want string
	}{
		{"", "empty"},
		{"   ", "empty"},
		{"Ctrl+", "empty part"},
		{"+K", "empty part"},
		{"Ctrl++K", "empty part"},
		{"Ctrl+Alt", "only modifiers"},
		{"Ctrl+K+L", "more than one key"},
		{"Ctrl+Ctrl+K", "modifier twice"},
		{"Control+Ctrl+K", "modifier twice"},
		{"Ctrl+Banana", "unknown key"},
		{"Ctrl+F0", "unknown key"},
		{"Ctrl+F25", "unknown key"},
		{"Ctrl+F01", "unknown key"},
		{"Ctrl+Fx", "unknown key"},
		{"Ctrl+10", "unknown key"},
		{"Ctrl+-", "unknown key"},
	}

	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			if _, err := parseAccelerator(tt.text); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("parseAccelerator(%q) = %v, want an error mentioning %q", tt.text, err, tt.want)
			}
		})
	}
}

func TestEveryNamedKeyHasAUniqueSpelling(t *testing.T) {
	seen := map[string]string{}

	for canonical, aliases := range acceleratorKeys {
		for _, alias := range append([]string{strings.ToLower(canonical)}, aliases...) {
			if other, dup := seen[alias]; dup && other != canonical {
				t.Errorf("%q names both %s and %s", alias, other, canonical)
			}

			seen[alias] = canonical

			if got, ok := canonicalKey(alias); !ok || got != canonical {
				t.Errorf("canonicalKey(%q) = %q, %v; want %q", alias, got, ok, canonical)
			}
		}
	}

	for alias := range acceleratorModifiers {
		if _, isKey := canonicalKey(alias); isKey {
			t.Errorf("%q is both a modifier and a key", alias)
		}
	}
}

func TestRegisterHotkeyChecksBeforeItTouchesTheSystem(t *testing.T) {
	if !desktopSupported {
		if _, err := RegisterHotkey("Alt+Space", func() {}); !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("RegisterHotkey = %v, want %v", err, errors.ErrUnsupported)
		}

		return
	}

	if _, err := RegisterHotkey("Alt+Space", nil); err == nil || !strings.Contains(err.Error(), "function") {
		t.Errorf("a nil function: %v", err)
	}

	if _, err := RegisterHotkey("Alt+", func() {}); err == nil || !strings.Contains(err.Error(), "empty part") {
		t.Errorf("a malformed shortcut: %v", err)
	}

	if _, err := RegisterHotkey("Alt+Space", func() {}); !errors.Is(err, errWindowNotRunning) {
		t.Errorf("without Run: %v, want %v", err, errWindowNotRunning)
	}
}

func TestUnregisterIsSafeToRepeat(t *testing.T) {
	var none *Hotkey
	if err := none.Unregister(); err != nil {
		t.Fatalf("a nil Hotkey: %v", err)
	}

	h := &Hotkey{text: "Alt+Space"}
	if err := h.Unregister(); err != nil || h.String() != "Alt+Space" {
		t.Fatalf("an unregistered Hotkey: %v, %q", err, h.String())
	}
}
