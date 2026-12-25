package shell

import "testing"

func TestNearestDisplayUsesTopLeftAndHalfOpenEdges(t *testing.T) {
	displays := []Display{
		{Bounds: Rect{Width: 100, Height: 200}, Primary: true},
		{Bounds: Rect{X: -100, Y: -30, Width: 100, Height: 100}},
		{Bounds: Rect{X: 100, Width: 200, Height: 200}},
	}
	for p, i := range map[Point]int{
		{0, 0}: 0, {-1, 0}: 1, {99, 199}: 0, {100, 0}: 2,
		{-300, -50}: 1, {8000, 500}: 2, {-1, 199}: 0,
	} {
		if got := nearestDisplay(p, displays); got != displays[i] {
			t.Errorf("at %v got %+v, want display %d", p, got, i)
		}
	}
}

func TestDisplayQueriesBeforeRun(t *testing.T) {
	displays, err := Displays()
	if err != nil || len(displays) == 0 {
		t.Fatalf("Displays = %v, %v", displays, err)
	}
	if d := displays[0]; !d.Primary || d.Bounds.X != 0 || d.Bounds.Y != 0 || d.Scale <= 0 {
		t.Fatalf("bad primary screen %+v", d)
	}
	p, err := CursorPosition()
	if err != nil {
		t.Fatal(err)
	}
	if d, err := DisplayAt(p); err != nil || d.WorkArea.Width <= 0 || d.WorkArea.Height <= 0 {
		t.Fatalf("DisplayAt(%v) = %+v, %v", p, d, err)
	}
}
