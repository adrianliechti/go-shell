//go:build windows

package shell

import "testing"

func TestPlacementFor(t *testing.T) {
	tests := []struct {
		name             string
		hasFront         bool
		noSavedPlacement bool
		floating         bool
		want             newWindowPlacement
	}{
		{"the first window restores its saved position", false, false, false, placeRestore},
		{"the first window may opt out of that", false, true, false, placeDefault},
		{"a later window cascades", true, false, false, placeCascade},
		// A window that opted out of the saved placement must still cascade
		// when another window is open: there is a front window to cascade from.
		{"a later window that opted out still cascades", true, true, false, placeCascade},
		{"a floating window is placed by the app, first", false, false, true, placeDefault},
		{"a floating window is placed by the app, later", true, false, true, placeDefault},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := placementFor(tt.hasFront, tt.noSavedPlacement, tt.floating); got != tt.want {
				t.Fatalf("placementFor = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOnlyACascadingWindowNeedsAFrontWindow(t *testing.T) {
	// The caller dereferences the front window exactly when it is told to
	// cascade, so no input without a front window may ask for that.
	for _, noSaved := range []bool{false, true} {
		for _, floating := range []bool{false, true} {
			if placementFor(false, noSaved, floating) == placeCascade {
				t.Fatalf("noSavedPlacement=%v floating=%v: asked to cascade without a front window", noSaved, floating)
			}
		}
	}
}
