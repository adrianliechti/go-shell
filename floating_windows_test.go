//go:build windows

package shell

import "testing"

func TestShouldRestoreForeground(t *testing.T) {
	const (
		other = 1 // the user's app
		self  = 2 // the window that just opened
		ours  = 3 // another window of this app
	)

	tests := []struct {
		name         string
		before, now  uintptr
		nowIsOurs    bool
		wantRestored bool
	}{
		{"the new window took the focus", other, self, true, true},
		{"another of our windows got it when the new one hid", other, ours, true, true},
		{"nothing moved", other, other, false, false},
		{"the user went to a third app meanwhile", other, 9, false, false},
		{"nothing was in front before", 0, self, true, false},
		{"the new window was already in front", self, self, true, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldRestoreForeground(tt.before, self, tt.now, tt.nowIsOurs); got != tt.wantRestored {
				t.Fatalf("shouldRestoreForeground = %v, want %v", got, tt.wantRestored)
			}
		})
	}
}

func TestFloatingWindowsAreNotWhereOrdinaryOnesTakeTheirPlace(t *testing.T) {
	normal := &shellWindow{}
	floating := &shellWindow{floating: true}
	aux := &shellWindow{auxiliary: true}

	// Only a floating window exists: a new ordinary window is the first one.
	app := winApp{windows: []*shellWindow{floating}, active: floating}
	if app.referenceWindow() != nil {
		t.Fatal("a floating window must not be the window others cascade from")
	}

	if app.showTarget() != nil {
		t.Fatal("ShowWindow must open a window instead of showing a floating one")
	}

	// It may still be the front window, which dialogs belong to.
	if app.frontWindow() != floating {
		t.Fatal("a floating window in front is still the front window")
	}

	app = winApp{windows: []*shellWindow{normal, floating}, active: floating}
	if app.referenceWindow() != normal || app.showTarget() != normal {
		t.Fatalf("with an ordinary window open the reference and target are it, got %v and %v", app.referenceWindow(), app.showTarget())
	}

	app = winApp{windows: []*shellWindow{floating, aux}, active: aux}
	if app.referenceWindow() != aux {
		t.Fatal("an auxiliary window is still an ordinary window to cascade from")
	}
}
