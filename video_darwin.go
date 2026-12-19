package shell

/*
#cgo LDFLAGS: -framework AVFoundation -framework CoreMedia -framework VideoToolbox
#include <stdlib.h>
#include "video_darwin.h"
*/
import "C"

import (
	"runtime"
	"sync"
	"unsafe"
)

type caVideo struct{ video unsafe.Pointer }

func platformDecodes(codec string) bool {
	c := C.CString(codec)
	defer C.free(unsafe.Pointer(c))
	return C.ShellDecodes(c) != 0
}

// cTracks converts tracks for the call; free releases them after it.
func cTracks(tracks []MediaTrack, pin *runtime.Pinner) (ct []C.ShellTrack, free func()) {
	ct = make([]C.ShellTrack, len(tracks))
	var strs []*C.char
	for i, t := range tracks {
		c := &ct[i]
		if t.Video {
			c.video = 1
		}
		c.codec = C.CString(t.Codec)
		strs = append(strs, c.codec)
		if len(t.Config) > 0 {
			pin.Pin(&t.Config[0])
			c.config, c.configSize = (*C.uint8_t)(unsafe.Pointer(&t.Config[0])), C.int(len(t.Config))
		}
		c.timescale = C.uint32_t(t.Timescale)
		c.width, c.height = C.int(t.Width), C.int(t.Height)
		c.sampleRate, c.channels = C.double(t.SampleRate), C.int(t.Channels)
	}
	return ct, func() {
		for _, s := range strs {
			C.free(unsafe.Pointer(s))
		}
	}
}

func (d *caDevice) newVideo(tracks []MediaTrack, _ sync.Locker) (videoBackend, error) {
	var pin runtime.Pinner
	defer pin.Unpin()
	ct, free := cTracks(tracks, &pin)
	defer free()
	var first *C.ShellTrack
	if len(ct) > 0 {
		first = &ct[0]
		pin.Pin(first)
	}
	return &caVideo{C.ShellVideoCreate(first, C.int(len(ct)))}, nil
}

func (v *caVideo) enqueue(track int, samples []MediaSample) {
	if len(samples) == 0 {
		return
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	cs := make([]C.ShellSample, len(samples))
	for i, s := range samples {
		c := &cs[i]
		if len(s.Data) > 0 {
			pin.Pin(&s.Data[0])
			c.data, c.size = (*C.uint8_t)(unsafe.Pointer(&s.Data[0])), C.int(len(s.Data))
		}
		c.dts, c.pts, c.duration = C.int64_t(s.DTS), C.int64_t(s.PTS), C.uint32_t(s.Duration)
		if s.Sync {
			c.sync = 1
		}
		if s.Preroll {
			c.preroll = 1
		}
	}
	pin.Pin(&cs[0])
	C.ShellVideoEnqueue(v.video, C.int(track), &cs[0], C.int(len(cs)))
}

func (v *caVideo) flush() { C.ShellVideoFlush(v.video) }

func (v *caVideo) reformat(track int, t MediaTrack) {
	var pin runtime.Pinner
	defer pin.Unpin()
	ct, free := cTracks([]MediaTrack{t}, &pin)
	defer free()
	C.ShellVideoReformat(v.video, C.int(track), ct[0])
}

func (v *caVideo) playback(p Playback) {
	muted := 0
	if p.Muted {
		muted = 1
	}
	C.ShellVideoPlayback(v.video, C.double(p.Time), C.double(p.Rate), C.double(p.Volume), C.int(muted))
}

func (v *caVideo) close() { C.ShellVideoRelease(v.video) }
