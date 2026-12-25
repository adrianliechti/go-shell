package shell

import "testing"

func TestMacHotkeyIgnoresRepeatsAndStaleIDs(t *testing.T) {
	darwinApp = &macApp{}
	defer func() { darwinApp = nil }()
	h := &darwinApp.hotkeys
	count := 0
	h.keys = map[int]*macHotkey{1: {fn: func() { count++ }}}
	shellHotkeyEvent(1, true)
	shellHotkeyEvent(1, true)
	shellHotkeyEvent(1, false)
	shellHotkeyEvent(1, true)
	delete(h.keys, 1)
	shellHotkeyEvent(1, true)
	done := make(chan struct{})
	h.events.post(func() { close(done) })
	<-done
	if count != 2 {
		t.Fatalf("got %d callbacks, want 2", count)
	}
}
