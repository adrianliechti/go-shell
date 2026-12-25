//go:build windows

package shell

import "testing"

func TestClickThroughWanted(t *testing.T) {
	bounds := rect{Left: 100, Top: 200, Right: 500, Bottom: 450}
	button := []rect{{Left: 10, Top: 20, Right: 60, Bottom: 50}} // screen 110..160 x 220..250
	second := []rect{{Left: 10, Top: 20, Right: 60, Bottom: 50}, {Left: 300, Top: 100, Right: 350, Bottom: 150}}

	tests := []struct {
		name       string
		cursor     point
		regions    []rect
		buttonDown bool
		passing    bool
		want       bool
	}{
		{"outside every region", point{400, 400}, button, false, false, true},
		{"inside a region", point{120, 230}, button, false, true, false},
		{"inside the second region", point{410, 320}, second, false, true, false},
		{"the region's top-left pixel counts", point{110, 220}, button, false, true, false},
		{"its right and bottom edges do not", point{160, 250}, button, false, false, true},
		{"just left of the region", point{109, 230}, button, false, false, true},
		{"no regions: everything passes through", point{120, 230}, nil, false, false, true},
		{"over the window's own corner without regions", point{100, 200}, nil, false, false, true},
		{"a button held keeps passing through", point{120, 230}, button, true, true, true},
		{"a button held keeps the window interactive", point{400, 400}, button, true, false, false},
		{"far outside the window", point{-3000, 5000}, button, false, false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clickThroughWanted(tt.cursor, bounds, tt.regions, tt.buttonDown, tt.passing); got != tt.want {
				t.Fatalf("clickThroughWanted = %v, want %v", got, tt.want)
			}
		})
	}
}
