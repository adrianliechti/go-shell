package shell

import (
	"errors"
	"image"
	"sync"
	"testing"
)

type testDevice struct{ closed bool }
type testSurface struct {
	bounds image.Rectangle
	layers []layerPlacement
	fail   error
	closed bool
}
type testImage struct {
	patches []image.Rectangle
	closed  bool
}

func (d *testDevice) newSurface() (surfaceBackend, error) { return new(testSurface), nil }
func (d *testDevice) newVideo(t []MediaTrack, _ sync.Locker) (videoBackend, error) {
	return &testVideo{tracks: t}, nil
}
func (d *testDevice) close()                                      { d.closed = true }
func (s *testSurface) newImage(image.Point) (surfaceImage, error) { return new(testImage), nil }
func (s *testSurface) present(bounds image.Rectangle, layers []layerPlacement) error {
	s.bounds, s.layers = bounds, layers
	return s.fail
}
func (s *testSurface) close() { s.closed = true }
func (p *testImage) update(patches []*image.RGBA) error {
	for _, patch := range patches {
		p.patches = append(p.patches, patch.Rect)
	}
	return nil
}
func (p *testImage) close() { p.closed = true }

func TestSurface(t *testing.T) {
	var r Renderer
	if _, err := r.NewSurface(); err == nil {
		t.Fatal("surface before window opened")
	}
	d := new(testDevice)
	r.attach(d, nil)
	t.Cleanup(r.detach)
	s, err := r.NewSurface()
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.NewSurface()
	if err != nil {
		t.Fatal(err)
	}
	b := s.backend.(*testSurface)
	clip := image.Rect(30, 40, 80, 90)
	present := func(bounds image.Rectangle, layers ...Layer) {
		t.Helper()
		if err := s.Present(bounds, layers); err != nil {
			t.Fatal(err)
		}
		if b.bounds != bounds || len(b.layers) != len(layers) {
			t.Fatal("wrong bounds or layer count")
		}
	}
	p := image.NewRGBA(image.Rect(0, 0, 6, 4))
	a := Layer{ID: 1, Bounds: p.Rect, Size: p.Rect.Size(), Updates: []*image.RGBA{p}}
	c := Layer{ID: 2, Bounds: p.Rect, Updates: []*image.RGBA{p}}
	present(clip, a, c)
	if err := second.Present(clip, []Layer{a}); err != nil {
		t.Fatal(err)
	}
	first := b.layers[0].pixels.(*testImage)
	last := b.layers[1].pixels.(*testImage)
	other := second.backend.(*testSurface).layers[0].pixels.(*testImage)
	if first == other {
		t.Fatal("two surfaces share an image ID")
	}

	a.Bounds = image.Rect(-4, 3, 32, 52)
	a.Updates = nil
	c.Updates = []*image.RGBA{p.SubImage(image.Rect(1, 1, 3, 4)).(*image.RGBA), image.NewRGBA(image.Rect(5, 2, 6, 3))}
	present(clip, c, a)
	if b.layers[0].pixels != last || b.layers[1].pixels != first || b.layers[1].bounds != a.Bounds ||
		len(first.patches) != 1 || len(last.patches) != 3 || last.patches[1] != c.Updates[0].Rect {
		t.Fatal("move, scale, reorder or patch failed")
	}
	present(image.Rectangle{}, a)
	if first.closed || !last.closed || other.closed {
		t.Fatal("incorrect lifetime after hide and drop")
	}
	present(clip, a)
	s.Close()
	s.Close()
	if !b.closed || !first.closed || other.closed {
		t.Fatal("surface leaked or closed a sibling")
	}
	if err := s.Present(clip, nil); !errors.Is(err, ErrSurfaceClosed) {
		t.Fatal(err)
	}
	r.detach()
	if !other.closed || !d.closed {
		t.Fatal("window teardown leaked resources")
	}
}

func TestSurfaceValidationAndFailure(t *testing.T) {
	var r Renderer
	r.attach(new(testDevice), nil)
	defer r.detach()
	s, _ := r.NewSurface()
	b := s.backend.(*testSurface)
	p := image.NewRGBA(image.Rect(0, 0, 4, 3))
	a := Layer{Bounds: p.Rect, Updates: []*image.RGBA{p}}
	for _, layers := range [][]Layer{
		{a, a},
		{{Bounds: p.Rect}},
		{{Bounds: p.Rect, Updates: []*image.RGBA{nil}}},
		{{Bounds: p.Rect, Updates: []*image.RGBA{{Rect: p.Rect, Stride: 16, Pix: make([]byte, 47)}}}},
		{{Bounds: p.Rect, Updates: []*image.RGBA{{Rect: p.Rect, Stride: 15, Pix: p.Pix}}}},
		{{Bounds: p.Rect, Updates: []*image.RGBA{image.NewRGBA(image.Rect(1, 1, 3, 3))}}},
		{a, {ID: 1, Bounds: image.Rect(0, 0, 1, 1), Updates: a.Updates}},
	} {
		if err := s.Present(p.Rect, layers); err == nil || b.closed || b.layers != nil {
			t.Fatalf("bad input reached backend: %+v", layers)
		}
	}
	if err := s.Present(p.Rect, []Layer{a}); err != nil {
		t.Fatal(err)
	}
	old := b.layers[0].pixels.(*testImage)
	if err := s.Present(p.Rect, []Layer{{Bounds: image.Rect(0, 0, 2, 2)}}); err == nil || old.closed {
		t.Fatal("resize without full replacement")
	}
	b.fail = errors.New("lost device")
	if err := s.Present(p.Rect, []Layer{a}); err != b.fail || !b.closed || !old.closed {
		t.Fatal("failed backend should release all resources")
	}
}
