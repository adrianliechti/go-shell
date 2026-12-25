//go:build windows

package shell

import "testing"

func TestDisplaysDescribeTheConnectedMonitors(t *testing.T) {
	displays, err := Displays()
	if err != nil {
		t.Fatal(err)
	}

	if len(displays) == 0 {
		t.Fatal("no displays")
	}

	primaries := 0

	for i, d := range displays {
		if d.Bounds.Width <= 0 || d.Bounds.Height <= 0 {
			t.Errorf("display %d has bounds %+v", i, d.Bounds)
		}

		wa, b := d.WorkArea, d.Bounds
		if wa.X < b.X || wa.Y < b.Y || wa.X+wa.Width > b.X+b.Width || wa.Y+wa.Height > b.Y+b.Height {
			t.Errorf("display %d: work area %+v is not inside bounds %+v", i, wa, b)
		}

		if d.Scale < 1 {
			t.Errorf("display %d: scale %v is below 1", i, d.Scale)
		}

		if d.Primary {
			primaries++

			if b.X != 0 || b.Y != 0 {
				t.Errorf("the primary display starts at (%d,%d), want the origin of screen space", b.X, b.Y)
			}
		}
	}

	if primaries != 1 {
		t.Fatalf("%d primary displays, want 1", primaries)
	}
}

func TestDisplayAtFindsTheDisplayHoldingAPoint(t *testing.T) {
	displays, err := Displays()
	if err != nil {
		t.Fatal(err)
	}

	for i, d := range displays {
		center := Point{X: d.Bounds.X + d.Bounds.Width/2, Y: d.Bounds.Y + d.Bounds.Height/2}

		got, err := DisplayAt(center)
		if err != nil {
			t.Fatalf("display %d: %v", i, err)
		}

		if got != d {
			t.Errorf("display %d: DisplayAt(%+v) = %+v, want %+v", i, center, got, d)
		}
	}
}

func TestDisplayAtOutsideEveryDisplayFallsBackToTheNearest(t *testing.T) {
	displays, err := Displays()
	if err != nil {
		t.Fatal(err)
	}

	// Far to the right of the last display's right edge.
	var right Display
	for _, d := range displays {
		if d.Bounds.X+d.Bounds.Width > right.Bounds.X+right.Bounds.Width {
			right = d
		}
	}

	got, err := DisplayAt(Point{X: right.Bounds.X + right.Bounds.Width + 5000, Y: right.Bounds.Y + 10})
	if err != nil {
		t.Fatal(err)
	}

	if got != right {
		t.Fatalf("DisplayAt = %+v, want the nearest display %+v", got, right)
	}
}

func TestCursorPositionIsOnTheScreen(t *testing.T) {
	displays, err := Displays()
	if err != nil {
		t.Fatal(err)
	}

	p, err := CursorPosition()
	if err != nil {
		t.Fatal(err)
	}

	for _, d := range displays {
		b := d.Bounds
		if p.X >= b.X && p.X < b.X+b.Width && p.Y >= b.Y && p.Y < b.Y+b.Height {
			return
		}
	}

	t.Fatalf("the pointer at %+v is on none of %+v", p, displays)
}
