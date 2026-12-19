package shell

import (
	"errors"
	"strings"
	"sync"
)

// Video plays coded audio and video natively: the platform decodes its
// samples and presents them on the video's clock, the audio through the
// default output and the frames in a surface layer (Layer.Video). macOS
// decodes with VideoToolbox and AudioToolbox; elsewhere NewVideo returns
// errors.ErrUnsupported. Methods are safe to call from any goroutine and
// do not block on decoding.
type Video struct {
	renderer *Renderer
	mu       sync.Mutex
	backend  videoBackend // nil once closed
}

// MediaTrack is a track of a Video's samples.
type MediaTrack struct {
	// Video: a video track; else audio.
	Video bool
	// Codec is its RFC 6381 codecs parameter: "avc1.64001f",
	// "hvc1.1.6.L93.B0", "vp09.00.10.08", "av01.0.04M.08", "mp4a.40.2",
	// "mp3", "opus".
	Codec string
	// Config is its decoder configuration: the payload of its MP4 sample
	// entry's avcC, hvcC, vpcC (version and flags included) or av1C; for
	// AAC its ES_Descriptor (an esds payload after version and flags); for
	// Opus its identification header (OpusHead).
	Config []byte
	// Timescale is the units in a second of its samples' times.
	Timescale uint32
	// Width and Height are a video's picture size.
	Width, Height int
	// SampleRate and Channels are an audio track's.
	SampleRate float64
	Channels   int
}

// MediaSample is a coded sample of a track: a picture, or audio frames.
type MediaSample struct {
	Data []byte
	// DTS and PTS are its decoding and presentation times, Duration its
	// duration, in its track's Timescale.
	DTS, PTS int64
	Duration uint32
	// Sync: decoding can start at it (a key frame).
	Sync bool
	// Preroll: it is decoded, but neither shown nor heard.
	Preroll bool
}

// Playback is a Video's clock and volume.
type Playback struct {
	// Time is the position in seconds, Rate how fast it advances (0:
	// paused).
	Time, Rate float64
	Volume     float64 // 0 to 1
	Muted      bool
}

// VideoFit is how a video's frames fill a layer's bounds.
type VideoFit int

const (
	// FitContain scales the frames to fit, keeping their aspect ratio.
	FitContain VideoFit = iota
	// FitCover scales them to cover the bounds, keeping their aspect
	// ratio, and clips them.
	FitCover
	// FitFill stretches them to the bounds.
	FitFill
)

type videoBackend interface {
	enqueue(track int, samples []MediaSample)
	flush()
	reformat(track int, t MediaTrack)
	playback(Playback)
	close()
}

// ErrVideoClosed is returned for a Video closed by Close or by its window
// closing.
var ErrVideoClosed = errors.New("shell: video closed")

// Decodes reports whether this platform decodes a codec: an RFC 6381
// codecs parameter, or its first part ("avc1", "vp09", "mp4a.40.2").
func Decodes(codec string) bool {
	return platformDecodes(strings.TrimSpace(codec))
}

// NewVideo creates a video of tracks. Like NewSurface, it fails before
// the window opens, after it closes, or where native media is missing.
func (r *Renderer) NewVideo(tracks []MediaTrack) (*Video, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.setupErr != nil {
		return nil, r.setupErr
	}
	if r.device == nil {
		return nil, errNoRenderer
	}
	for _, t := range tracks {
		if t.Timescale == 0 {
			return nil, errors.New("shell: media track without timescale")
		}
	}
	b, err := r.device.newVideo(tracks, &r.mu)
	if err != nil {
		return nil, err
	}
	v := &Video{renderer: r, backend: b}
	if r.videos == nil {
		r.videos = make(map[*Video]struct{})
	}
	r.videos[v] = struct{}{}
	return v, nil
}

func (v *Video) do(fn func(videoBackend)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.backend != nil {
		fn(v.backend)
	}
}

// Enqueue gives the video samples of a track (an index of its tracks), in
// decoding order, ahead of its clock. Their data is copied.
func (v *Video) Enqueue(track int, samples []MediaSample) {
	v.do(func(b videoBackend) { b.enqueue(track, samples) })
}

// Flush drops the samples given, before those of a new position.
func (v *Video) Flush() { v.do(videoBackend.flush) }

// Reformat changes the format of a track's samples, from the next ones.
func (v *Video) Reformat(track int, t MediaTrack) {
	v.do(func(b videoBackend) { b.reformat(track, t) })
}

// SetPlayback sets the video's clock and volume.
func (v *Video) SetPlayback(p Playback) {
	v.do(func(b videoBackend) { b.playback(p) })
}

// Close stops the video and removes its frames from any surface. It is
// idempotent; the window closing closes it too.
func (v *Video) Close() {
	v.renderer.mu.Lock()
	defer v.renderer.mu.Unlock()
	v.close()
}

// close runs with the renderer's lock held.
func (v *Video) close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.backend == nil {
		return
	}
	delete(v.renderer.videos, v)
	v.backend.close()
	v.backend = nil
}

// current returns the video's backend, nil once closed.
func (v *Video) current() videoBackend {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.backend
}
