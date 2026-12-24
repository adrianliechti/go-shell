//go:build windows

package shell

import (
	"slices"
	"sync"
	"testing"
	"time"
)

func TestVirtualKeys(t *testing.T) {
	tests := map[string]uint32{
		"A": 0x41, "Z": 0x5A, "0": 0x30, "9": 0x39,
		"F1": 0x70, "F12": 0x7B, "F13": 0x7C, "F24": 0x87,
		"Space": 0x20, "Enter": 0x0D, "Escape": 0x1B, "Left": 0x25, "Down": 0x28, "PrintScreen": 0x2C,
	}

	for key, want := range tests {
		if got, ok := virtualKey(key); !ok || got != want {
			t.Errorf("virtualKey(%q) = %#x, %v; want %#x", key, got, ok, want)
		}
	}

	if _, ok := virtualKey("Nonsense"); ok {
		t.Error("an unknown key has a key code")
	}
}

func TestEveryAcceleratorKeyHasAKeyCode(t *testing.T) {
	keys := []string{}
	for canonical := range acceleratorKeys {
		keys = append(keys, canonical)
	}

	for n := 1; n <= 24; n++ {
		keys = append(keys, "F"+string(rune('0'+n/10))+string(rune('0'+n%10)))
	}

	for _, key := range keys {
		parsed, err := parseAccelerator(key)
		if err != nil {
			continue // "F01" and the like are not valid spellings
		}

		if _, ok := virtualKey(parsed.key); !ok {
			t.Errorf("the key %q parses but has no key code", parsed.key)
		}
	}
}

func TestHotkeyModifiers(t *testing.T) {
	tests := []struct {
		acc  accelerator
		want uint32
	}{
		{accelerator{key: "K"}, modNoRepeat},
		{accelerator{alt: true, key: "Space"}, modNoRepeat | modAlt},
		{accelerator{ctrl: true, shift: true, key: "K"}, modNoRepeat | modControl | modShift},
		{accelerator{ctrl: true, alt: true, shift: true, win: true, key: "K"}, modNoRepeat | modControl | modAlt | modShift | modWin},
	}

	for _, tt := range tests {
		if got := tt.acc.hotkeyModifiers(); got != tt.want {
			t.Errorf("%+v: modifiers %#x, want %#x", tt.acc, got, tt.want)
		}
	}
}

func TestAPressedHotkeyRunsItsFunctionInOrderAndUnknownIDsAreIgnored(t *testing.T) {
	var mu sync.Mutex
	var got []string

	record := func(name string) func() {
		return func() {
			mu.Lock()
			got = append(got, name)
			mu.Unlock()
		}
	}

	a := &winApp{hotkeys: map[int]func(){1: record("one"), 2: record("two")}}

	for _, id := range []int{1, 99, 2, 1, 0, -3} {
		a.hotkey(id)
	}

	waitFor(t, "the callbacks", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 3 })
	time.Sleep(30 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()

	if want := []string{"one", "two", "one"}; !slices.Equal(got, want) {
		t.Fatalf("ran %v, want %v", got, want)
	}
}
