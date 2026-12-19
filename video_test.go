package shell

import (
	"errors"
	"image"
	"testing"
)

type testVideo struct {
	tracks    []MediaTrack
	samples   map[int]int
	flushes   int
	playbacks []Playback
	closed    bool
}

func (v *testVideo) enqueue(track int, samples []MediaSample) {
	if v.samples == nil {
		v.samples = map[int]int{}
	}
	v.samples[track] += len(samples)
}
func (v *testVideo) flush()                           { v.flushes++ }
func (v *testVideo) reformat(track int, t MediaTrack) { v.tracks[track] = t }
func (v *testVideo) playback(p Playback)              { v.playbacks = append(v.playbacks, p) }
func (v *testVideo) close()                           { v.closed = true }

func TestVideo(t *testing.T) {
	var r Renderer
	tracks := []MediaTrack{{Video: true, Codec: "avc1.64001f", Timescale: 90000}, {Codec: "mp4a.40.2", Timescale: 44100}}
	if _, err := r.NewVideo(tracks); err == nil {
		t.Fatal("video before window opened")
	}
	r.attach(new(testDevice), nil)
	if _, err := r.NewVideo([]MediaTrack{{Codec: "avc1"}}); err == nil {
		t.Fatal("track without timescale")
	}
	v, err := r.NewVideo(tracks)
	if err != nil {
		t.Fatal(err)
	}
	b := v.backend.(*testVideo)
	v.Enqueue(0, []MediaSample{{Data: []byte{1}, Sync: true}, {Data: []byte{2}}})
	v.Flush()
	v.Reformat(1, MediaTrack{Codec: "opus", Timescale: 48000})
	v.SetPlayback(Playback{Time: 1, Rate: 1, Volume: 0.5})
	if b.samples[0] != 2 || b.flushes != 1 || b.tracks[1].Codec != "opus" || len(b.playbacks) != 1 {
		t.Fatalf("calls did not reach the backend: %+v", b)
	}

	s, _ := r.NewSurface()
	sb := s.backend.(*testSurface)
	p := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img := Layer{ID: 1, Bounds: p.Rect, Updates: []*image.RGBA{p}}
	vid := Layer{ID: 2, Bounds: image.Rect(1, 1, 9, 6), Video: v, Fit: FitCover}
	if err := s.Present(image.Rect(0, 0, 10, 10), []Layer{img, vid}); err != nil {
		t.Fatal(err)
	}
	if len(sb.layers) != 2 || sb.layers[1].video != b || sb.layers[1].fit != FitCover || sb.layers[1].bounds != vid.Bounds || sb.layers[0].pixels == nil {
		t.Fatalf("placements: %+v", sb.layers)
	}
	// An image's ID can become a video's: the image is released.
	old := sb.layers[0].pixels.(*testImage)
	if err := s.Present(image.Rect(0, 0, 10, 10), []Layer{{ID: 1, Bounds: vid.Bounds, Video: v}}); err != nil || !old.closed {
		t.Fatalf("image kept: %v", err)
	}

	other := new(Renderer)
	other.attach(new(testDevice), nil)
	defer other.detach()
	foreign, _ := other.NewVideo(tracks)
	for _, layers := range [][]Layer{
		{{ID: 1, Bounds: vid.Bounds, Video: v, Updates: img.Updates}},
		{{ID: 1, Bounds: vid.Bounds, Video: v, Size: image.Pt(2, 2)}},
		{{ID: 1, Video: v}},
		{{ID: 1, Bounds: vid.Bounds, Video: v}, {ID: 2, Bounds: vid.Bounds, Video: v}},
		{{ID: 1, Bounds: vid.Bounds, Video: foreign}},
		{{ID: 1, Bounds: vid.Bounds, Video: v, Fit: 7}},
	} {
		if err := s.Present(image.Rect(0, 0, 10, 10), layers); err == nil || sb.closed {
			t.Fatalf("bad video layer reached the backend: %+v", layers)
		}
	}

	// A closed video shows nothing and takes no more calls.
	v.Close()
	v.Close()
	v.Enqueue(0, []MediaSample{{Data: []byte{3}}})
	if !b.closed || b.samples[0] != 2 {
		t.Fatal("closed video still playing")
	}
	if err := s.Present(image.Rect(0, 0, 10, 10), []Layer{img, vid}); err != nil || len(sb.layers) != 1 {
		t.Fatalf("closed video presented: %v %+v", err, sb.layers)
	}
	// The window closing closes the videos still open.
	w, _ := r.NewVideo(tracks)
	wb := w.backend.(*testVideo)
	r.detach()
	if !wb.closed || w.current() != nil {
		t.Fatal("window teardown leaked a video")
	}
	if _, err := r.NewVideo(tracks); !errors.Is(err, errNoRenderer) {
		t.Fatal(err)
	}
}
