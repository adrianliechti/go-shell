package shell

import (
	"errors"
	"testing"
)

// clickThroughControl records what the platform is asked to do.
type clickThroughControl struct {
	fakeControl
	on      []bool
	regions [][]Rect
}

func (c *clickThroughControl) bounds() (Rect, error) { return Rect{}, nil }
func (c *clickThroughControl) setBounds(Rect) error  { return nil }

func (c *clickThroughControl) setClickThrough(on bool) error {
	c.on = append(c.on, on)
	return nil
}

func (c *clickThroughControl) setInteractiveRegions(r []Rect) error {
	c.regions = append(c.regions, r)
	return nil
}

func TestClickThroughCallsReachThePlatform(t *testing.T) {
	ctl := &clickThroughControl{}
	w := new(Window)
	w.attach(1, ctl)

	if err := w.SetClickThrough(true); err != nil {
		t.Fatal(err)
	}

	regions := []Rect{{X: 1, Y: 2, Width: 30, Height: 40}, {X: 100, Y: 0, Width: 5, Height: 5}}
	if err := w.SetInteractiveRegions(regions); err != nil {
		t.Fatal(err)
	}

	if len(ctl.on) != 1 || !ctl.on[0] {
		t.Fatalf("SetClickThrough reached the platform as %v", ctl.on)
	}

	if len(ctl.regions) != 1 || len(ctl.regions[0]) != 2 || ctl.regions[0][0] != regions[0] {
		t.Fatalf("regions reached the platform as %+v", ctl.regions)
	}

	// The platform keeps the slice, so the caller changing its own must not matter.
	regions[0].Width = 999
	if ctl.regions[0][0].Width != 30 {
		t.Fatal("the platform shares the caller's slice")
	}
}

func TestInteractiveRegionsNeedAPositiveSize(t *testing.T) {
	ctl := &clickThroughControl{}
	w := new(Window)
	w.attach(1, ctl)

	for _, r := range []Rect{{}, {Width: 5}, {Height: 5}, {Width: -1, Height: 5}} {
		if err := w.SetInteractiveRegions([]Rect{{Width: 10, Height: 10}, r}); err == nil {
			t.Errorf("a region %+v passed validation", r)
		}
	}

	if len(ctl.regions) != 0 {
		t.Fatalf("an invalid list reached the platform: %+v", ctl.regions)
	}

	if err := w.SetInteractiveRegions(nil); err != nil {
		t.Fatalf("an empty list clears the regions: %v", err)
	}
}

func TestClickThroughOnAClosedWindow(t *testing.T) {
	w := new(Window)
	w.attach(1, &clickThroughControl{})
	w.markClosed()

	if err := w.SetClickThrough(true); !errors.Is(err, ErrWindowClosed) {
		t.Errorf("SetClickThrough = %v, want %v", err, ErrWindowClosed)
	}

	if err := w.SetInteractiveRegions(nil); !errors.Is(err, ErrWindowClosed) {
		t.Errorf("SetInteractiveRegions = %v, want %v", err, ErrWindowClosed)
	}
}
