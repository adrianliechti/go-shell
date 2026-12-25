package shell

import (
	"errors"
	"math"
	"testing"
)

// fakeControl is the part of windowControl these tests do not look at.
type fakeControl struct{}

func (fakeControl) show() error         { return nil }
func (fakeControl) showInactive() error { return nil }
func (fakeControl) hide() error         { return nil }
func (fakeControl) close() error        { return nil }
func (fakeControl) visible() bool       { return true }

func (fakeControl) setClickThrough(bool) error          { return nil }
func (fakeControl) setInteractiveRegions([]Rect) error  { return nil }
func (fakeControl) setOverlayIcon([]byte, string) error { return nil }
func (fakeControl) navigate(string) error               { return nil }
func (fakeControl) showStatus(pageStatus) error         { return nil }

func TestBoundsForwardToThePlatform(t *testing.T) {
	ctl := &boundsControl{rect: Rect{X: 1, Y: 2, Width: 30, Height: 40}}
	w := new(Window)
	w.attach(7, ctl)

	got, err := w.Bounds()
	if err != nil || got != ctl.rect {
		t.Fatalf("Bounds = %+v, %v; want %+v", got, err, ctl.rect)
	}

	want := Rect{X: -5, Y: 10, Width: 300, Height: 200}
	if err := w.SetBounds(want); err != nil {
		t.Fatalf("SetBounds: %v", err)
	}

	if len(ctl.set) != 1 || ctl.set[0] != want {
		t.Fatalf("platform received %+v, want [%+v]", ctl.set, want)
	}
}

func TestSetBoundsRefusesAnEmptyRectangleBeforeTheyReachThePlatform(t *testing.T) {
	ctl := &boundsControl{}
	w := new(Window)
	w.attach(7, ctl)

	for _, r := range []Rect{{}, {Width: 10}, {Height: 10}, {Width: -1, Height: 10}} {
		if err := w.SetBounds(r); err == nil {
			t.Errorf("SetBounds(%+v) succeeded", r)
		}
	}

	if len(ctl.set) != 0 {
		t.Fatalf("invalid rectangles reached the platform: %+v", ctl.set)
	}
}

func TestBoundsOfAClosedWindow(t *testing.T) {
	w := new(Window)
	w.attach(7, &boundsControl{})
	w.markClosed()

	if _, err := w.Bounds(); !errors.Is(err, ErrWindowClosed) {
		t.Fatalf("Bounds = %v, want %v", err, ErrWindowClosed)
	}

	if err := w.SetBounds(Rect{Width: 1, Height: 1}); !errors.Is(err, ErrWindowClosed) {
		t.Fatalf("SetBounds = %v, want %v", err, ErrWindowClosed)
	}
}

func TestPlacementAndWorkAreaOptionsAreWindowSpecs(t *testing.T) {
	opts := WindowOptions{KeepInWorkArea: true, WorkAreaInsets: Insets{Top: 1, Right: 2, Bottom: 3, Left: 4}, NoSavedPlacement: true}
	resolved, err := resolveSpec(Options{}, opts)
	if err != nil {
		t.Fatal(err)
	}

	if !resolved.KeepInWorkArea || resolved.WorkAreaInsets != opts.WorkAreaInsets || !resolved.NoSavedPlacement {
		t.Fatalf("resolveSpec dropped an option: %+v", resolved)
	}

	if err := (WindowOptions{WorkAreaInsets: Insets{Left: -1}}).validate(); err == nil {
		t.Fatal("a negative inset passed validation")
	}
}

// boundsControl is a windowControl that records the rectangles it is given.
type boundsControl struct {
	fakeControl
	rect Rect
	set  []Rect
}

func (c *boundsControl) bounds() (Rect, error) { return c.rect, nil }

func (c *boundsControl) setBounds(r Rect) error {
	c.set = append(c.set, r)
	return nil
}

func TestWindowRejectsNativeCoordinateOverflow(t *testing.T) {
	w := new(Window)
	w.attach(1, &boundsControl{})
	for _, r := range []Rect{
		{X: math.MaxInt32, Width: 1, Height: 1},
		{Y: math.MaxInt32 - 1, Width: 1, Height: 2},
		{X: math.MaxInt, Width: math.MaxInt, Height: 1},
	} {
		if w.SetBounds(r) == nil || w.SetInteractiveRegions([]Rect{r}) == nil {
			t.Errorf("accepted an overflowing rectangle %+v", r)
		}
	}
	if math.MaxInt > math.MaxInt32 {
		if err := (WindowOptions{Width: math.MaxInt}).validate(); err == nil {
			t.Error("accepted a width outside the native range")
		}
	}
}
