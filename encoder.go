package shell

import (
	"bytes"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
)

// Encoder encodes pictures as H.264, with VideoToolbox on macOS and Media
// Foundation on Windows; elsewhere NewEncoder returns
// errors.ErrUnsupported. Its methods are safe to call from any goroutine,
// and block while the platform encodes.
type Encoder struct {
	mu      sync.Mutex
	opts    EncoderOptions
	backend encoderBackend // nil once closed
}

// EncoderOptions are what an Encoder makes.
type EncoderOptions struct {
	// Codec is an RFC 6381 codecs parameter ("avc1.42e01f"): its profile
	// is baseline, main or high.
	Codec string
	// Width and Height are the pictures' size, both even.
	Width, Height int
	// Timescale is the units in a second of the pictures' times.
	Timescale uint32
	// Bitrate is in bits a second, 0 for one that suits the size.
	// Constant keeps to it at each moment rather than over time.
	Bitrate  int
	Constant bool
	// Framerate is how many pictures a second to expect, 0 for 30.
	Framerate float64
	// LowLatency prefers speed to quality.
	LowLatency bool
	// FullRange: the pictures' samples use the full range of their values.
	FullRange bool
}

type encoderBackend interface {
	encode(f MediaFrame, duration uint32, key bool) ([]MediaSample, error)
	flush() ([]MediaSample, error)
	config() []byte
	close()
}

// ErrEncoderClosed is returned by an Encoder after Close.
var ErrEncoderClosed = errors.New("shell: encoder closed")

// h264Profile returns the profile_idc of an H.264 codecs parameter, as an
// encoder can make it: 66, 77 or 100; 0 for another.
func h264Profile(codec string) int {
	if !strings.HasPrefix(codec, "avc1.") && !strings.HasPrefix(codec, "avc3.") || len(codec) != 11 {
		return 0
	}
	v, err := strconv.ParseUint(codec[5:], 16, 32)
	if err != nil {
		return 0
	}
	switch p := int(v >> 16); p {
	case 66, 77, 100:
		return p
	}
	return 0
}

// CanEncode reports whether NewEncoder encodes a codec, such as
// "avc1.42e01f".
func CanEncode(codec string) bool {
	codec = strings.TrimSpace(codec)
	return h264Profile(codec) != 0 && platformCanEncode()
}

// NewEncoder opens an encoder.
func NewEncoder(o EncoderOptions) (*Encoder, error) {
	o.Codec = strings.TrimSpace(o.Codec)
	if h264Profile(o.Codec) == 0 {
		return nil, errors.ErrUnsupported
	}
	if o.Width <= 0 || o.Height <= 0 || o.Width%2 != 0 || o.Height%2 != 0 || o.Width > 8192 || o.Height > 8192 {
		return nil, errors.New("shell: bad picture size to encode")
	}
	if o.Timescale == 0 {
		return nil, errors.New("shell: encoder without timescale")
	}
	if !(o.Framerate > 0 && o.Framerate <= 1000) {
		o.Framerate = 30
	}
	if o.Bitrate <= 0 { // (a tenth of a bit a pixel)
		o.Bitrate = max(int(float64(o.Width*o.Height)*o.Framerate/10), 100_000)
	}
	o.Bitrate = min(o.Bitrate, 1<<30)
	b, err := newEncoder(o)
	if err != nil {
		return nil, err
	}
	return &Encoder{opts: o, backend: b}, nil
}

// Encode encodes a picture of the encoder's size: NV12, with a Depth of 8.
// key makes it a key frame; the first is one too, and only the encoder
// decides on others. It returns the samples that are ready, in decoding
// order, which is also the order they are shown in: H.264 NAL units after
// their 4-byte lengths.
func (e *Encoder) Encode(f MediaFrame, key bool) ([]MediaSample, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.backend == nil {
		return nil, ErrEncoderClosed
	}
	// The last UV row need not end in padding. Check before multiplying.
	if f.Width != e.opts.Width || f.Height != e.opts.Height || f.Depth != 8 ||
		f.Stride < f.Width || f.Stride > math.MaxInt32 || len(f.Pix) < f.Width ||
		f.Height+f.Height/2-1 > (len(f.Pix)-f.Width)/f.Stride {
		return nil, errors.New("shell: not a picture of the encoder's size")
	}
	duration := uint32(min(max(float64(e.opts.Timescale)/e.opts.Framerate, 1), math.MaxUint32))
	return e.backend.encode(f, duration, key)
}

// Flush returns the samples of pictures the encoder still holds.
func (e *Encoder) Flush() ([]MediaSample, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.backend == nil {
		return nil, ErrEncoderClosed
	}
	return e.backend.flush()
}

// Config returns the decoder configuration (an avcC) of the samples
// returned: nil before the first.
func (e *Encoder) Config() []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.backend == nil {
		return nil
	}
	return bytes.Clone(e.backend.config())
}

// Close releases the encoder. It is idempotent.
func (e *Encoder) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.backend != nil {
		e.backend.close()
		e.backend = nil
	}
}
