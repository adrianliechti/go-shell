package shell

import (
	"errors"
	"strings"
	"sync"
)

// Decoder decodes coded pictures or audio to memory, where a Video plays
// them. macOS decodes with VideoToolbox and AudioToolbox, Windows with
// Media Foundation's transforms; elsewhere NewDecoder returns
// errors.ErrUnsupported. It needs no window. Its methods are safe to call
// from any goroutine, and block while the platform decodes.
type Decoder struct {
	mu      sync.Mutex
	backend decoderBackend // nil once closed
}

// DecoderOptions are how a Decoder decodes its track.
type DecoderOptions struct {
	// LowLatency returns every picture with its sample. It is for streams
	// whose pictures are shown in the order they are decoded (without B
	// frames, as live ones are).
	LowLatency bool
	// FullRange: the stream's samples use the full range of their values,
	// as its headers say. Its frames then do too.
	FullRange bool
}

// MediaFrame is a decoded picture, or decoded audio.
type MediaFrame struct {
	// PTS is its sample's, in the track's Timescale.
	PTS int64
	// Width and Height are a picture's size. Pix is its pixels, NV12: rows
	// of Y, Stride bytes apart, then rows of interleaved U and V, half as
	// many. With a Depth of 10, samples are 16 bits wide, little-endian,
	// their value in the high bits (P010).
	Width, Height, Stride int
	Depth                 int
	Pix                   []byte
	// SampleRate, Channels and Samples are audio's: planar, each channel's
	// samples after those of the one before.
	SampleRate float64
	Channels   int
	Samples    []float32
}

type decoderBackend interface {
	decode(MediaSample) ([]MediaFrame, error)
	flush() ([]MediaFrame, error)
	ordered() bool
	close()
}

// ErrDecoderClosed is returned by a Decoder after Close.
var ErrDecoderClosed = errors.New("shell: decoder closed")

// CanDecode reports whether NewDecoder decodes a codec: an RFC 6381 codecs
// parameter, or its first part. It may differ from Decodes, which is about
// what a Video plays.
func CanDecode(codec string) bool {
	return platformCanDecode(strings.TrimSpace(codec))
}

// NewDecoder opens a decoder of a track.
func NewDecoder(t MediaTrack, o DecoderOptions) (*Decoder, error) {
	if t.Timescale == 0 {
		return nil, errors.New("shell: media track without timescale")
	}
	if t.Video && (t.Width <= 0 || t.Height <= 0) {
		return nil, errors.New("shell: video track without a size")
	}
	b, err := newDecoder(t, o)
	if err != nil {
		return nil, err
	}
	return &Decoder{backend: b}, nil
}

// Decode decodes a sample; the first, and the next after a Flush, must be
// Sync. It returns the frames that are ready: none, or those of samples
// before it too. Preroll samples have none.
func (d *Decoder) Decode(s MediaSample) ([]MediaFrame, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.backend == nil {
		return nil, ErrDecoderClosed
	}
	if len(s.Data) == 0 {
		return nil, nil
	}
	return d.backend.decode(s)
}

// Flush returns the frames the decoder still holds.
func (d *Decoder) Flush() ([]MediaFrame, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.backend == nil {
		return nil, ErrDecoderClosed
	}
	return d.backend.flush()
}

// Ordered reports whether pictures come in the order they are shown.
// Otherwise they come in the order they are decoded, which differs in
// streams with B frames.
func (d *Decoder) Ordered() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.backend != nil && d.backend.ordered()
}

// Close releases the decoder. It is idempotent.
func (d *Decoder) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.backend != nil {
		d.backend.close()
		d.backend = nil
	}
}

// configDepth is the bits of a video track's samples, as its decoder
// configuration says: 8, 10 or 12.
func configDepth(codec string, config []byte) int {
	switch {
	case strings.HasPrefix(codec, "hvc1") || strings.HasPrefix(codec, "hev1"):
		if len(config) >= 23 {
			return 8 + int(config[17]&7)
		}
	case strings.HasPrefix(codec, "vp09"):
		if len(config) >= 7 {
			return int(config[6] >> 4)
		}
	case strings.HasPrefix(codec, "av01"):
		if len(config) >= 4 && config[2]&0x40 != 0 {
			if config[2]&0x20 != 0 {
				return 12
			}
			return 10
		}
	}
	return 8
}

// opusFrames is how many frames, at 48 kHz, an Opus packet decodes to
// (RFC 6716 section 3.1); 0 for a bad one.
func opusFrames(p []byte) int {
	if len(p) == 0 {
		return 0
	}
	var n int
	switch config := p[0] >> 3; {
	case config < 12: // SILK: 10, 20, 40, 60 ms
		n = []int{480, 960, 1920, 2880}[config&3]
	case config < 16: // hybrid: 10, 20 ms
		n = []int{480, 960}[config&1]
	default: // CELT: 2.5, 5, 10, 20 ms
		n = 120 << (config & 3)
	}
	switch p[0] & 3 {
	case 0:
	case 3:
		if len(p) < 2 {
			return 0
		}
		n *= int(p[1] & 0x3F)
	default:
		n *= 2
	}
	if n > 5760 {
		return 0
	}
	return n
}
