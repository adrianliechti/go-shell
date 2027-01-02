package shell

import (
	"errors"
	"math"
	"unsafe"
)

var (
	iidCodecAPI             = mfGUID(0x901db4c7, 0x31ce, 0x41a2, 0x85, 0xdc, 0x8f, 0xa0, 0xbf, 0x41, 0xb8, 0xda)
	mftCategoryVideoEncoder = mfGUID(0xf79eac7d, 0xe545, 0x4387, 0xbd, 0xee, 0xd6, 0x47, 0xd7, 0xbd, 0xe4, 0x2a)

	mfMTAvgBitrate     = mfGUID(0x20332624, 0xfb0d, 0x4d9e, 0xbd, 0x0d, 0xcb, 0xf6, 0x78, 0x6c, 0x10, 0x2e)
	mfMTFrameRate      = mfGUID(0xc459a2e8, 0x3d2c, 0x4e44, 0xb1, 0x32, 0xfe, 0xe5, 0x15, 0x6c, 0x7b, 0xb0)
	mfMTPixelAspect    = mfGUID(0xc6376a1e, 0x8d0a, 0x4027, 0xbe, 0x45, 0x6d, 0x9a, 0x0a, 0xd3, 0x9b, 0xb6)
	mfMTVideoProfile   = mfGUID(0xad76a80b, 0x2d5c, 0x4e0b, 0xb3, 0x75, 0x64, 0xe5, 0x20, 0x13, 0x70, 0x36)
	mfMTNominalRange   = mfGUID(0xc21b8ee5, 0xb956, 0x4071, 0x8d, 0xaf, 0x32, 0x5e, 0xdf, 0x5c, 0xab, 0x11)
	mfMTSequenceHeader = mfGUID(0x3c036de7, 0x3ad0, 0x4c9e, 0x92, 0x16, 0xee, 0x6d, 0x6a, 0xc2, 0x1c, 0xb3)

	// ICodecAPI's properties
	codecRateControl   = mfGUID(0x1c0608e9, 0x370c, 0x4710, 0x8a, 0x58, 0xcb, 0x61, 0x81, 0xc4, 0x24, 0x23)
	codecMeanBitrate   = mfGUID(0xf7222374, 0x2144, 0x4815, 0xb5, 0x50, 0xa3, 0x7f, 0x8e, 0x12, 0xee, 0x52)
	codecBPictures     = mfGUID(0x8d390aac, 0xdc5c, 0x4200, 0xb5, 0x7f, 0x81, 0x4d, 0x04, 0xba, 0xba, 0xb2)
	codecGOPSize       = mfGUID(0x95f31b26, 0x95a4, 0x41aa, 0x93, 0x03, 0x24, 0x6a, 0x7f, 0xc6, 0xee, 0xf1)
	codecForceKeyFrame = mfGUID(0x398c1b98, 0x8353, 0x475a, 0x9e, 0xf2, 0x8f, 0x26, 0x5d, 0x26, 0x03, 0x45)
)

const (
	mftGetOutputCurrentType = 18
	codecAPISetValue        = 9
	vtBool                  = 11
	vtUI4                   = 19
)

// mftEncoder is an Encoder's Media Foundation transform.
type mftEncoder struct {
	*mfThread
	transform
	opts EncoderOptions
	api  *comObject // ICodecAPI
	avcC []byte
}

func platformCanEncode() bool {
	done, err := mfStart()
	if err != nil {
		return false
	}
	defer done()
	list := h264Encoders()
	for _, a := range list {
		release(a)
	}
	return len(list) > 0
}

func h264Encoders() []*comObject {
	input := mfTypeInfo{mfMediaTypeVideo, subtypeNV12}
	output := mfTypeInfo{mfMediaTypeVideo, mediaSubtype(fourCC("H264"))}
	return mfTransforms(mftCategoryVideoEncoder, mftSync|mftSort, &input, &output)
}

func newEncoder(o EncoderOptions) (encoderBackend, error) {
	thread, err := newMFThread()
	if err != nil {
		return nil, err
	}
	e := &mftEncoder{mfThread: thread, opts: o}
	e.do(func() { err = e.open() })
	if err != nil {
		thread.stop()
		return nil, err
	}
	return e, nil
}

// videoType makes a media type of the encoder's pictures, set with more
// attributes.
func (e *mftEncoder) videoType(subtype comGUID, set func(mt *comObject) error) (*comObject, error) {
	var mt *comObject
	if r, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt))); int32(r) < 0 {
		return nil, checkMF("MFCreateMediaType", r)
	}
	const progressive = 2
	rate := uint64(math.Round(e.opts.Framerate * 1000))
	nominal := uint32(2) // 16 to 235
	if e.opts.FullRange {
		nominal = 1
	}
	err := errors.Join(
		setGUID(mt, mfMTMajorType, mfMediaTypeVideo),
		setGUID(mt, mfMTSubtype, subtype),
		setUINT64(mt, mfMTFrameSize, uint64(e.opts.Width)<<32|uint64(e.opts.Height)),
		setUINT64(mt, mfMTFrameRate, rate<<32|1000),
		setUINT64(mt, mfMTPixelAspect, 1<<32|1),
		setUINT32(mt, mfMTInterlaceMode, progressive),
		setUINT32(mt, mfMTNominalRange, nominal),
		set(mt),
	)
	if err != nil {
		release(mt)
		return nil, err
	}
	return mt, nil
}

func (e *mftEncoder) open() error {
	output, err := e.videoType(mediaSubtype(fourCC("H264")), func(mt *comObject) error {
		return errors.Join(
			setUINT32(mt, mfMTAvgBitrate, uint32(e.opts.Bitrate)),
			setUINT32(mt, mfMTVideoProfile, uint32(h264Profile(e.opts.Codec))))
	})
	if err != nil {
		return err
	}
	defer release(output)
	input, err := e.videoType(subtypeNV12, func(*comObject) error { return nil })
	if err != nil {
		return err
	}
	defer release(input)
	e.mft, err = openTransform(h264Encoders(), func(mft *comObject) error {
		api := mft.query(&iidCodecAPI)
		set := func() {
			if api == nil {
				return
			}
			constant, average := uint64(0), uint64(2)
			mode := average
			if e.opts.Constant {
				mode = constant
			}
			setCodec(api, codecRateControl, vtUI4, mode)
			setCodec(api, codecMeanBitrate, vtUI4, uint64(e.opts.Bitrate))
			setCodec(api, codecBPictures, vtUI4, 0)
			setCodec(api, codecGOPSize, vtUI4, math.MaxInt32)
			if e.opts.LowLatency {
				setCodec(api, mfLowLatency, vtBool, 0xFFFF)
			}
		}
		set()
		err := checkMF("SetOutputType", mft.call(mftSetOutputType, 0, uintptr(unsafe.Pointer(output)), 0))
		if err == nil {
			err = checkMF("SetInputType", mft.call(mftSetInputType, 0, uintptr(unsafe.Pointer(input)), 0))
		}
		if err != nil {
			release(api)
			return err
		}
		e.api = api
		return nil
	})
	if err != nil {
		return err
	}
	if err := e.start(); err != nil {
		release(e.api)
		e.transform.close()
		return err
	}
	e.header()
	return nil
}

// setCodec sets a property of a codec. Not every one has each: what the
// encoder does without it is still right.
func setCodec(api *comObject, key comGUID, vt uint16, value uint64) bool {
	v := propVariant{vt: vt, val: value}
	return int32(api.call(codecAPISetValue, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&v)))) >= 0
}

// header reads the parameter sets of the transform's output type, which
// some encoders have only there.
func (e *mftEncoder) header() {
	var mt *comObject
	if int32(e.mft.call(mftGetOutputCurrentType, 0, uintptr(unsafe.Pointer(&mt)))) < 0 || mt == nil {
		return
	}
	defer release(mt)
	b := make([]byte, 1024)
	var n uint32
	if int32(mt.call(attrGetBlob, uintptr(unsafe.Pointer(&mfMTSequenceHeader)), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&n)))) < 0 {
		return
	}
	if _, config, _ := avcSample(b[:min(int(n), len(b))]); config != nil {
		e.avcC = config
	}
}

func (e *mftEncoder) encode(f MediaFrame, duration uint32, key bool) (samples []MediaSample, err error) {
	pix := f.Pix
	if f.Stride != f.Width {
		pix = make([]byte, f.Width*(f.Height+f.Height/2))
		for y := range f.Height + f.Height/2 {
			copy(pix[y*f.Width:][:f.Width], f.Pix[y*f.Stride:])
		}
	}
	e.do(func() {
		if key && e.api != nil {
			setCodec(e.api, codecForceKeyFrame, vtUI4, 1)
		}
		ts := e.opts.Timescale
		var in *comObject
		if in, err = newSample(pix[:f.Width*(f.Height+f.Height/2)], mfTime(f.PTS, ts), mfTime(int64(duration), ts), false, e.inputAlignment); err != nil {
			return
		}
		defer release(in)
		err = e.process(in, e.take(&samples))
	})
	return samples, err
}

func (e *mftEncoder) flush() (samples []MediaSample, err error) {
	e.do(func() { err = e.drain(e.take(&samples)) })
	return samples, err
}

func (e *mftEncoder) take(samples *[]MediaSample) func(*comObject) error {
	return func(s *comObject) error {
		var at int64
		s.call(sampleGetSampleTime, uintptr(unsafe.Pointer(&at)))
		out := MediaSample{PTS: mediaTime(at, e.opts.Timescale)}
		out.DTS = out.PTS
		err := contents(s, func(data []byte) error {
			var config []byte
			if out.Data, config, out.Sync = avcSample(data); config != nil {
				e.avcC = config
			}
			return nil
		})
		if err != nil {
			return err
		}
		if e.avcC == nil {
			e.header()
		}
		if len(out.Data) > 0 {
			*samples = append(*samples, out)
		}
		return nil
	}
}

func (e *mftEncoder) config() []byte { return e.avcC }

func (e *mftEncoder) close() {
	e.do(func() {
		release(e.api)
		e.transform.close()
	})
	e.stop()
}
