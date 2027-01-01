package shell

import (
	"errors"
	"fmt"
	"image"
	"unsafe"
)

// Media Foundation transforms (MFTs, mftransform.idl): the codecs behind a
// Decoder and an Encoder. Each runs on a thread of its own, as COM has it.

var (
	iidMFTransform = mfGUID(0xbf94c121, 0x5b05, 0x4e6f, 0x80, 0x00, 0xba, 0x59, 0x89, 0x61, 0x41, 0x4d)

	mfLowLatency         = mfGUID(0x9c27891a, 0xed7a, 0x40e1, 0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee)
	mfMTDefaultStride    = mfGUID(0x644b4e48, 0x1e02, 0x4516, 0xb0, 0xeb, 0xc0, 0x1c, 0xa9, 0xd4, 0x9a, 0xc6)
	mfMTDisplayAperture  = mfGUID(0xd7388766, 0x18fe, 0x48c6, 0xa1, 0x77, 0xee, 0x89, 0x48, 0x67, 0xc8, 0xc4)
	mfMTAudioBits        = mfGUID(0xf2deb57f, 0x40fa, 0x4764, 0xaa, 0x33, 0xed, 0x4f, 0x2d, 0x1f, 0xf6, 0x69)
	mfMTAudioBlockAlign  = mfGUID(0x322de230, 0x9eeb, 0x43bd, 0xab, 0x7a, 0xff, 0x41, 0x22, 0x51, 0x54, 0x1d)
	mfMTAudioBytesPerSec = mfGUID(0x1aab75c8, 0xcfef, 0x451c, 0xab, 0x95, 0xac, 0x03, 0x4b, 0x8e, 0x17, 0x31)

	subtypeNV12  = mediaSubtype(fourCC("NV12"))
	subtypeP010  = mediaSubtype(fourCC("P010"))
	subtypePCM   = mediaSubtype(1)
	subtypeFloat = mediaSubtype(3)
)

const (
	// IMFAttributes
	attrGetUINT32      = 7
	attrGetUINT64      = 8
	attrGetGUID        = 10
	attrGetBlob        = 15
	attrDeleteAllItems = 20
	// IMFActivate
	activateObject = 33
	// IMFTransform
	mftGetOutputStreamInfo    = 7
	mftGetAttributes          = 8
	mftGetOutputAvailableType = 14
	mftSetInputType           = 15
	mftSetOutputType          = 16
	mftProcessMessage         = 23
	mftProcessInput           = 24
	mftProcessOutput          = 25
	// IMFSample
	sampleGetSampleTime = 35
	sampleGetBuffer     = 41 // ConvertToContiguousBuffer
)

const (
	mftMessageFlush       = 0
	mftMessageDrain       = 1
	mftMessageBegin       = 0x10000000
	mftMessageEnd         = 0x10000001
	mftMessageEndOfStream = 0x10000002
	mftMessageStart       = 0x10000003
	mftProvidesSamples    = 0x100 | 0x200 // provides, or can
	mfENotAccepting       = 0xc00d36b5
	mfEStreamChange       = 0xc00d6d61
	mfENeedMoreInput      = 0xc00d6d72
)

// mfThread runs calls in order on a thread of its own, in COM's
// multithreaded apartment.
type mfThread struct{ calls chan func() }

func newMFThread() (*mfThread, error) {
	t := &mfThread{calls: make(chan func())}
	started := make(chan error)
	go func() {
		done, err := mfStart()
		started <- err
		if err != nil {
			return
		}
		defer done()
		for call := range t.calls {
			call()
		}
	}()
	if err := <-started; err != nil {
		return nil, err
	}
	return t, nil
}

// do runs fn and waits for it.
func (t *mfThread) do(fn func()) {
	done := make(chan struct{})
	t.calls <- func() {
		defer close(done)
		fn()
	}
	<-done
}

func (t *mfThread) stop() { close(t.calls) }

// transform is an MFT with one input and one output.
type transform struct {
	mft     *comObject
	info    struct{ flags, size, alignment uint32 } // its output's
	started bool
	// spare is a sample for its output, and room its buffer; nil when the
	// transform provides them.
	spare, room *comObject
	onChange    func() error // takes a new output type
}

// openTransform activates the first transform of a list that set takes, and
// releases the list.
func openTransform(list []*comObject, set func(mft *comObject) error) (*comObject, error) {
	err := errors.ErrUnsupported
	var found *comObject
	for _, a := range list {
		if found == nil {
			var mft *comObject
			if e := checkMF("ActivateObject", a.call(activateObject, uintptr(unsafe.Pointer(&iidMFTransform)), uintptr(unsafe.Pointer(&mft)))); e != nil {
				err = e
			} else if e := set(mft); e != nil {
				release(mft)
				err = e
			} else {
				found = mft
			}
		}
		release(a)
	}
	if found == nil {
		return nil, err
	}
	return found, nil
}

func (t *transform) message(m uint32) { t.mft.call(mftProcessMessage, uintptr(m), 0) }

// start begins streaming, once the types are set.
func (t *transform) start() error {
	t.info.flags = 0
	if err := checkMF("GetOutputStreamInfo", t.mft.call(mftGetOutputStreamInfo, 0, uintptr(unsafe.Pointer(&t.info)))); err != nil {
		return err
	}
	t.dropSpare()
	if t.info.flags&mftProvidesSamples == 0 {
		s, b, err := emptySample(int(t.info.size))
		if err != nil {
			return err
		}
		t.spare, t.room = s, b
	}
	if !t.started {
		t.started = true
		t.message(mftMessageBegin)
		t.message(mftMessageStart)
	}
	return nil
}

func (t *transform) dropSpare() {
	release(t.spare)
	release(t.room)
	t.spare, t.room = nil, nil
}

func (t *transform) close() {
	if t.started {
		t.message(mftMessageFlush)
		t.message(mftMessageEnd)
	}
	t.dropSpare()
	release(t.mft)
}

// process gives the transform a sample, and take the samples it makes.
func (t *transform) process(s *comObject, take func(*comObject) error) error {
	for range 2 {
		hr := t.mft.call(mftProcessInput, 0, uintptr(unsafe.Pointer(s)), 0)
		if uint32(hr) != mfENotAccepting {
			if err := checkMF("ProcessInput", hr); err != nil {
				return err
			}
			return t.collect(take)
		}
		if err := t.collect(take); err != nil { // (its output is full)
			return err
		}
	}
	return errors.New("shell: the codec takes no more input")
}

// drain has the transform finish the samples it holds.
func (t *transform) drain(take func(*comObject) error) error {
	t.message(mftMessageEndOfStream)
	t.message(mftMessageDrain)
	err := t.collect(take)
	t.message(mftMessageFlush)
	t.message(mftMessageStart)
	return err
}

// collect takes the transform's output until it needs more input.
func (t *transform) collect(take func(*comObject) error) error {
	for changes := 0; ; {
		// MFT_OUTPUT_DATA_BUFFER
		var out struct {
			stream uint32
			sample *comObject
			status uint32
			events *comObject
		}
		if t.spare != nil {
			t.spare.call(attrDeleteAllItems)
			t.room.call(bufferSetCurrentLength, 0)
			out.sample = addRef(t.spare)
		}
		var status uint32
		hr := t.mft.call(mftProcessOutput, 0, 1, uintptr(unsafe.Pointer(&out)), uintptr(unsafe.Pointer(&status)))
		release(out.events)
		var err error
		switch {
		case uint32(hr) == mfENeedMoreInput:
			release(out.sample)
			return nil
		case uint32(hr) == mfEStreamChange:
			if changes++; changes > 8 || t.onChange == nil {
				err = errors.New("shell: the codec changes its format without end")
			} else if err = t.onChange(); err == nil {
				err = t.start()
			}
		case int32(hr) < 0:
			err = checkMF("ProcessOutput", hr)
		case out.sample != nil:
			err = take(out.sample)
		}
		release(out.sample)
		if err != nil {
			return err
		}
	}
}

// outputTypes calls try with each type the transform can make, until it
// returns true.
func outputTypes(mft *comObject, try func(mt *comObject, subtype comGUID) bool) {
	for i := range 64 {
		var mt *comObject
		if int32(mft.call(mftGetOutputAvailableType, 0, uintptr(i), uintptr(unsafe.Pointer(&mt)))) < 0 || mt == nil {
			return
		}
		var subtype comGUID
		mt.call(attrGetGUID, uintptr(unsafe.Pointer(&mfMTSubtype)), uintptr(unsafe.Pointer(&subtype)))
		ok := try(mt, subtype)
		release(mt)
		if ok {
			return
		}
	}
}

func getUINT32(o *comObject, key comGUID) (v uint32, ok bool) {
	hr := o.call(attrGetUINT32, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&v)))
	return v, int32(hr) >= 0
}

func getUINT64(o *comObject, key comGUID) (v uint64, ok bool) {
	hr := o.call(attrGetUINT64, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&v)))
	return v, int32(hr) >= 0
}

// pictureType is an NV12 or P010 media type.
type pictureType struct {
	width, height, stride int // of what the buffers hold
	bytes                 int // per sample
	crop                  image.Rectangle
}

func readPictureType(mt *comObject, subtype comGUID) (p pictureType, err error) {
	size, _ := getUINT64(mt, mfMTFrameSize)
	p.width, p.height, p.bytes = int(size>>32), int(uint32(size)), 1
	if p.width <= 0 || p.height <= 0 || p.width > 1<<15 || p.height > 1<<15 {
		return p, fmt.Errorf("shell: bad picture size %d×%d", p.width, p.height)
	}
	if subtype == subtypeP010 {
		p.bytes = 2
	}
	p.stride = (p.width + 1) / 2 * 2 * p.bytes
	if v, ok := getUINT32(mt, mfMTDefaultStride); ok && int(int32(v)) > p.stride {
		p.stride = int(int32(v))
	}
	p.crop = image.Rect(0, 0, p.width, p.height)
	// MFVideoArea: two offsets of a fraction and a value, and a size.
	var area struct {
		xFraction uint16
		x         int16
		yFraction uint16
		y         int16
		w, h      int32
	}
	var n uint32
	if int32(mt.call(attrGetBlob, uintptr(unsafe.Pointer(&mfMTDisplayAperture)), uintptr(unsafe.Pointer(&area)), unsafe.Sizeof(area), uintptr(unsafe.Pointer(&n)))) >= 0 {
		// (chroma is subsampled: an odd offset can't be told from the even one before)
		at := image.Pt(int(area.x)&^1, int(area.y)&^1)
		if r := (image.Rectangle{Min: at, Max: at.Add(image.Pt(int(area.w), int(area.h)))}).Intersect(p.crop); !r.Empty() {
			p.crop = r
		}
	}
	return p, nil
}

// contents calls read with a sample's data. A picture's is without any
// padding the buffer has beyond its type's stride: Lock copies it if so.
func contents(s *comObject, read func(data []byte) error) error {
	var b *comObject
	if err := checkMF("ConvertToContiguousBuffer", s.call(sampleGetBuffer, uintptr(unsafe.Pointer(&b)))); err != nil {
		return err
	}
	defer release(b)
	var p *byte
	var size uint32
	if err := checkMF("Lock", b.call(bufferLock, uintptr(unsafe.Pointer(&p)), 0, uintptr(unsafe.Pointer(&size)))); err != nil {
		return err
	}
	defer b.call(bufferUnlock)
	return read(unsafe.Slice(p, size))
}

// pixels copies the part of a picture that is shown.
func (t pictureType) pixels(s *comObject) (f MediaFrame, err error) {
	err = contents(s, func(data []byte) error {
		w, h := t.crop.Dx(), t.crop.Dy()
		row := (w + 1) / 2 * 2 * t.bytes
		f = MediaFrame{Width: w, Height: h, Stride: row, Depth: 8, Pix: make([]byte, row*(h+(h+1)/2))}
		if t.bytes == 2 {
			f.Depth = 10
		}
		stride := t.stride
		rows := t.height + (t.height+1)/2
		if len(data) < stride*(rows-1)+row {
			return fmt.Errorf("shell: %d bytes for a picture of %d×%d", len(data), t.width, t.height)
		}
		left := t.crop.Min.X * t.bytes
		for y := range h {
			copy(f.Pix[y*row:][:row], data[(t.crop.Min.Y+y)*stride+left:])
		}
		for y := range (h + 1) / 2 {
			copy(f.Pix[(h+y)*row:][:row], data[(t.height+t.crop.Min.Y/2+y)*stride+left:])
		}
		return nil
	})
	return f, err
}
