//go:build windows

package shell

import (
	"math"
	"testing"
)

func TestClampToWorkArea(t *testing.T) {
	work := rect{0, 0, 1920, 1040}

	tests := []struct {
		name   string
		r      rect
		insets Insets
		want   rect
	}{
		{"already inside", rect{100, 100, 500, 400}, Insets{}, rect{100, 100, 500, 400}},
		{"past the right edge", rect{1800, 100, 2200, 400}, Insets{}, rect{1520, 100, 1920, 400}},
		{"past the bottom edge", rect{100, 900, 500, 1200}, Insets{}, rect{100, 740, 500, 1040}},
		{"past the left edge", rect{-300, 100, 100, 400}, Insets{}, rect{0, 100, 400, 400}},
		{"above the top edge", rect{100, -50, 500, 250}, Insets{}, rect{100, 0, 500, 300}},
		{"past a corner", rect{1900, 1000, 2300, 1300}, Insets{}, rect{1520, 740, 1920, 1040}},
		{"a shadow margin may reach the right edge", rect{1800, 100, 2200, 400}, Insets{Right: 20}, rect{1540, 100, 1940, 400}},
		{"a shadow margin may reach the top left", rect{-300, -300, 100, 0}, Insets{Top: 20, Left: 20}, rect{-20, -20, 380, 280}},
		{"larger than the area keeps its top left", rect{500, 500, 2700, 1800}, Insets{}, rect{0, 0, 2200, 1300}},
		{"on a display to the left", rect{-1800, 100, -1400, 400}, Insets{}, rect{0, 100, 400, 400}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clampToWorkArea(tt.r, work, tt.insets); got != tt.want {
				t.Fatalf("clampToWorkArea = %+v, want %+v", got, tt.want)
			}

			if w, h := tt.want.Right-tt.want.Left, tt.want.Bottom-tt.want.Top; w != tt.r.Right-tt.r.Left || h != tt.r.Bottom-tt.r.Top {
				t.Fatal("test case changes the size: clamping must only move")
			}
		})
	}
}

func TestClampToWorkAreaOnASecondDisplay(t *testing.T) {
	// A display to the left of the primary one has negative coordinates.
	work := rect{-1920, 0, 0, 1040}

	if got, want := clampToWorkArea(rect{-100, 100, 300, 400}, work, Insets{}), (rect{-400, 100, 0, 400}); got != want {
		t.Fatalf("clampToWorkArea = %+v, want %+v", got, want)
	}
}

func TestLargeInsetsDoNotWrapTheWorkArea(t *testing.T) {
	r := rect{100, 100, 500, 400}
	if got := clampToWorkArea(r, rect{0, 0, 1920, 1040}, Insets{Right: math.MaxInt32, Bottom: math.MaxInt32}); got != r {
		t.Fatalf("large margins moved a window inside the work area: %+v", got)
	}
}
