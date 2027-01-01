package shell

/*
#cgo LDFLAGS: -framework AVFoundation -framework CoreMedia -framework CoreVideo -framework VideoToolbox
#include <stdlib.h>
#include "decoder_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unsafe"
)

// vtDecoder decodes with VideoToolbox or AudioToolbox, in decoding order.
type vtDecoder struct {
	decoder unsafe.Pointer
	opus    bool
}

func platformCanDecode(codec string) bool {
	c := C.CString(codec)
	defer C.free(unsafe.Pointer(c))
	return C.ShellCanDecode(c) != 0
}

func newDecoder(t MediaTrack, o DecoderOptions) (decoderBackend, error) {
	if !platformCanDecode(t.Codec) {
		return nil, errors.ErrUnsupported
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	ct, free := cTracks([]MediaTrack{t}, &pin)
	defer free()
	flag := func(b bool) C.int {
		if b {
			return 1
		}
		return 0
	}
	var status C.int
	p := C.ShellDecoderCreate(ct[0], C.int(configDepth(t.Codec, t.Config)), flag(o.LowLatency), flag(o.FullRange), &status)
	if p == nil {
		return nil, fmt.Errorf("shell: no decoder for %q: error %d", t.Codec, int(status))
	}
	return &vtDecoder{decoder: p, opus: strings.EqualFold(t.Codec, "opus")}, nil
}

func (d *vtDecoder) decode(s MediaSample) ([]MediaFrame, error) {
	frames := 0
	if d.opus {
		if frames = opusFrames(s.Data); frames == 0 {
			return nil, errors.New("shell: bad Opus packet")
		}
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&s.Data[0])
	c := C.ShellSample{data: (*C.uint8_t)(unsafe.Pointer(&s.Data[0])), size: C.int(len(s.Data)),
		dts: C.int64_t(s.DTS), pts: C.int64_t(s.PTS), duration: C.uint32_t(s.Duration)}
	if s.Sync {
		c.sync = 1
	}
	if s.Preroll {
		c.preroll = 1
	}
	var f C.ShellDecoded
	if status := C.ShellDecoderDecode(d.decoder, c, C.int(frames), &f); status != 0 {
		return nil, fmt.Errorf("shell: decoding failed: error %d", int(status))
	}
	if f.ref == nil {
		return nil, nil
	}
	if f.channels > 0 {
		out := MediaFrame{PTS: s.PTS, SampleRate: float64(f.sampleRate), Channels: int(f.channels),
			Samples: make([]float32, int(f.channels)*int(f.frames))}
		C.ShellDecodedTake(f, unsafe.Pointer(&out.Samples[0]))
		return []MediaFrame{out}, nil
	}
	out := MediaFrame{PTS: s.PTS, Width: int(f.width), Height: int(f.height), Stride: int(f.stride), Depth: 8}
	if f.wide != 0 {
		out.Depth = 10
	}
	out.Pix = make([]byte, out.Stride*(out.Height+(out.Height+1)/2))
	C.ShellDecodedTake(f, unsafe.Pointer(&out.Pix[0]))
	return []MediaFrame{out}, nil
}

func (d *vtDecoder) flush() ([]MediaFrame, error) {
	C.ShellDecoderFlush(d.decoder)
	return nil, nil
}

func (d *vtDecoder) ordered() bool { return false }
func (d *vtDecoder) close()        { C.ShellDecoderRelease(d.decoder) }
