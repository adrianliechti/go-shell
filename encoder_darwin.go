package shell

/*
#cgo LDFLAGS: -framework CoreMedia -framework CoreVideo -framework VideoToolbox
#include "encoder_darwin.h"
*/
import "C"

import (
	"fmt"
	"runtime"
	"unsafe"
)

// vtEncoder encodes with a VideoToolbox session.
type vtEncoder struct {
	encoder unsafe.Pointer
	avcC    []byte
}

func platformCanEncode() bool { return true }

func newEncoder(o EncoderOptions) (encoderBackend, error) {
	c := C.ShellEncoding{profile: C.int(h264Profile(o.Codec)), width: C.int(o.Width), height: C.int(o.Height),
		timescale: C.int32_t(min(o.Timescale, 1<<31-1)), bitrate: C.int(o.Bitrate), framerate: C.double(o.Framerate)}
	if o.Constant {
		c.constant = 1
	}
	if o.LowLatency {
		c.lowLatency = 1
	}
	if o.FullRange {
		c.fullRange = 1
	}
	var status C.int
	p := C.ShellEncoderCreate(c, &status)
	if p == nil {
		return nil, fmt.Errorf("shell: no H.264 encoder: error %d", int(status))
	}
	return &vtEncoder{encoder: p}, nil
}

func (e *vtEncoder) encode(f MediaFrame, duration uint32, key bool) ([]MediaSample, error) {
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&f.Pix[0])
	var forced C.int
	if key {
		forced = 1
	}
	status := C.ShellEncoderEncode(e.encoder, (*C.uint8_t)(unsafe.Pointer(&f.Pix[0])), C.int(f.Stride), C.int64_t(f.PTS), C.uint32_t(duration), forced)
	return e.take(status)
}

func (e *vtEncoder) flush() ([]MediaSample, error) { return e.take(C.ShellEncoderFlush(e.encoder)) }

func (e *vtEncoder) take(status C.int) (samples []MediaSample, err error) {
	var p C.ShellPacket
	for C.ShellEncoderNext(e.encoder, &p) != 0 {
		if p.configSize > 0 {
			e.avcC = C.GoBytes(unsafe.Pointer(p.config), p.configSize)
		}
		samples = append(samples, MediaSample{Data: C.GoBytes(unsafe.Pointer(p.data), p.size),
			DTS: int64(p.pts), PTS: int64(p.pts), Sync: p.sync != 0})
	}
	if status != 0 {
		err = fmt.Errorf("shell: encoding failed: error %d", int(status))
	}
	return samples, err
}

func (e *vtEncoder) config() []byte { return e.avcC }
func (e *vtEncoder) close()         { C.ShellEncoderRelease(e.encoder) }
