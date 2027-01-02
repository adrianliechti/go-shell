package shell

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"unsafe"
)

// mftDecoder is a Decoder's Media Foundation transform.
type mftDecoder struct {
	*mfThread
	transform
	track  MediaTrack
	codec  mfCodec
	inTime bool // pictures come as they are decoded
	// sets are the parameter sets to go before key frames, in Annex B.
	sets       []byte
	lengthSize int
	hidden     map[int64]bool // the times of preroll samples
	// what it makes
	picture  pictureType
	rate     uint32
	channels int
	float    bool
}

func platformCanDecode(codec string) bool {
	c, ok := mfCodecOf(codec)
	return ok && mfDecodes(c, mftSync)
}

func newDecoder(t MediaTrack, o DecoderOptions) (decoderBackend, error) {
	c, ok := mfCodecOf(t.Codec)
	if !ok || c.video != t.Video {
		return nil, errors.ErrUnsupported
	}
	thread, err := newMFThread()
	if err != nil {
		return nil, err
	}
	d := &mftDecoder{mfThread: thread, track: t, codec: c, inTime: o.LowLatency, hidden: map[int64]bool{}}
	d.track.Config = append([]byte(nil), t.Config...)
	if c.annexB {
		d.sets, d.lengthSize = parameterSets(t.Codec, t.Config)
	}
	d.onChange = d.chooseType
	d.do(func() { err = d.open() })
	if err != nil {
		thread.stop()
		return nil, err
	}
	return d, nil
}

func (d *mftDecoder) open() error {
	mt, err := newMediaType(d.track)
	if err != nil {
		return err
	}
	defer release(mt)
	category := mftCategoryAudioDecoder
	if d.codec.video {
		category = mftCategoryVideoDecoder
	}
	input := mfType(d.codec)
	d.mft, err = openTransform(mfTransforms(category, mftSync|mftSort, &input, nil), func(mft *comObject) error {
		if d.inTime {
			var attrs *comObject
			if int32(mft.call(mftGetAttributes, uintptr(unsafe.Pointer(&attrs)))) >= 0 && attrs != nil {
				setUINT32(attrs, mfLowLatency, 1)
				release(attrs)
			}
		}
		if err := checkMF("SetInputType", mft.call(mftSetInputType, 0, uintptr(unsafe.Pointer(mt)), 0)); err != nil {
			return err
		}
		d.mft = mft
		return d.chooseType()
	})
	if err != nil {
		return err
	}
	if err := d.start(); err != nil {
		d.transform.close()
		return err
	}
	return nil
}

// chooseType has the transform make NV12 or P010 pictures, whichever it
// prefers, or audio as floats, or else as 16-bit integers.
func (d *mftDecoder) chooseType() error {
	err := fmt.Errorf("shell: no output of the %s decoder is known", d.track.Codec)
	set := func(mt *comObject) bool {
		if e := checkMF("SetOutputType", d.mft.call(mftSetOutputType, 0, uintptr(unsafe.Pointer(mt)), 0)); e != nil {
			err = e
			return false
		}
		err = nil
		return true
	}
	if d.codec.video {
		outputTypes(d.mft, func(mt *comObject, subtype comGUID) bool {
			if subtype != subtypeNV12 && subtype != subtypeP010 {
				return false
			}
			p, e := readPictureType(mt, subtype)
			if e != nil {
				err = e
				return false
			}
			d.picture = p
			return set(mt)
		})
		return err
	}
	for _, want := range []comGUID{subtypeFloat, subtypePCM} {
		for _, same := range []bool{true, false} { // (as many channels, or a mix of them)
			outputTypes(d.mft, func(mt *comObject, subtype comGUID) bool {
				rate, _ := getUINT32(mt, mfMTAudioSamplesPerSec)
				channels, _ := getUINT32(mt, mfMTAudioNumChannels)
				bits, _ := getUINT32(mt, mfMTAudioBits)
				if subtype != want || want == subtypePCM && bits != 16 || rate == 0 || channels == 0 || same && int(channels) != d.track.Channels {
					return false
				}
				d.rate, d.channels, d.float = rate, int(channels), want == subtypeFloat
				return set(mt)
			})
			if err == nil {
				return nil
			}
		}
	}
	return err
}

func (d *mftDecoder) decode(s MediaSample) (frames []MediaFrame, err error) {
	data := s.Data
	if d.codec.annexB {
		var sets []byte
		if s.Sync {
			sets = d.sets
		}
		data = toAnnexB(data, d.lengthSize, sets)
	}
	d.do(func() {
		at := mfTime(s.PTS, d.track.Timescale)
		var in *comObject
		if in, err = newSample(data, at, mfTime(int64(s.Duration), d.track.Timescale), s.Sync, d.inputAlignment); err != nil {
			return
		}
		defer release(in)
		if s.Preroll {
			d.hidden[at] = true
		}
		err = d.process(in, d.take(&frames))
	})
	return frames, err
}

func (d *mftDecoder) flush() (frames []MediaFrame, err error) {
	d.do(func() {
		err = d.drain(d.take(&frames))
		clear(d.hidden)
	})
	return frames, err
}

// take returns what adds the transform's samples to frames.
func (d *mftDecoder) take(frames *[]MediaFrame) func(*comObject) error {
	return func(s *comObject) error {
		var at int64
		s.call(sampleGetSampleTime, uintptr(unsafe.Pointer(&at)))
		if d.hidden[at] {
			delete(d.hidden, at)
			return nil
		}
		f, err := d.frame(s)
		if err != nil {
			return err
		}
		f.PTS = mediaTime(at, d.track.Timescale)
		if d.codec.video || len(f.Samples) > 0 {
			*frames = append(*frames, f)
		}
		return nil
	}
}

func (d *mftDecoder) frame(s *comObject) (f MediaFrame, err error) {
	err = contents(s, func(data []byte) error {
		if d.codec.video {
			var err error
			f, err = d.picture.pixels(data)
			return err
		}
		size := 2
		if d.float {
			size = 4
		}
		n := len(data) / size / d.channels
		f = MediaFrame{SampleRate: float64(d.rate), Channels: d.channels, Samples: make([]float32, n*d.channels)}
		for i := range n {
			for c := range d.channels {
				p := data[(i*d.channels+c)*size:]
				if d.float {
					f.Samples[c*n+i] = math.Float32frombits(binary.LittleEndian.Uint32(p))
				} else {
					f.Samples[c*n+i] = float32(int16(binary.LittleEndian.Uint16(p))) / 32768
				}
			}
		}
		return nil
	})
	return f, err
}

func (d *mftDecoder) ordered() bool { return !d.inTime }

func (d *mftDecoder) close() {
	d.do(d.transform.close)
	d.stop()
}
