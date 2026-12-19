package shell

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Media Foundation for the Windows video backend: its functions, GUIDs
// and vtable slots (mfobjects.idl, mfidl.idl, mfmediaengine.idl), and COM
// objects implemented in Go.

var (
	mfplat                             = windows.NewLazySystemDLL("mfplat.dll")
	procMFStartup                      = mfplat.NewProc("MFStartup")
	procMFCreateAttributes             = mfplat.NewProc("MFCreateAttributes")
	procMFCreateMediaType              = mfplat.NewProc("MFCreateMediaType")
	procMFCreateEventQueue             = mfplat.NewProc("MFCreateEventQueue")
	procMFCreateStreamDescriptor       = mfplat.NewProc("MFCreateStreamDescriptor")
	procMFCreatePresentationDescriptor = mfplat.NewProc("MFCreatePresentationDescriptor")
	procMFCreateSample                 = mfplat.NewProc("MFCreateSample")
	procMFCreateMemoryBuffer           = mfplat.NewProc("MFCreateMemoryBuffer")
	procMFCreateAsyncResult            = mfplat.NewProc("MFCreateAsyncResult")
	procMFCreateDXGIDeviceManager      = mfplat.NewProc("MFCreateDXGIDeviceManager")
	procMFTEnumEx                      = mfplat.NewProc("MFTEnumEx")
	oleaut32                           = windows.NewLazySystemDLL("oleaut32.dll")
	procSysAllocString                 = oleaut32.NewProc("SysAllocString")
	procSysFreeString                  = oleaut32.NewProc("SysFreeString")
)

func mfGUID(d1 uint32, d2, d3 uint16, d4 ...byte) comGUID {
	g := comGUID{Data1: d1, Data2: d2, Data3: d3}
	copy(g.Data4[:], d4)
	return g
}

// mediaSubtype is a FOURCC's or wave format tag's media subtype GUID.
func mediaSubtype(code uint32) comGUID {
	return mfGUID(code, 0x0000, 0x0010, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71)
}

var (
	clsidMediaEngineClassFactory = mfGUID(0xb44392da, 0x499b, 0x446b, 0xa4, 0xcb, 0x00, 0x5f, 0xea, 0xd0, 0xe6, 0xd5)
	iidMediaEngineClassFactory   = mfGUID(0x4d645ace, 0x26aa, 0x4688, 0x9b, 0xe1, 0xdf, 0x35, 0x16, 0x99, 0x0b, 0x93)
	iidMediaEngineEx             = mfGUID(0x83015ead, 0xb1e6, 0x40d0, 0xa9, 0x8a, 0x37, 0x14, 0x5f, 0xfe, 0x1a, 0xd1)
	iidMediaEngineNotify         = mfGUID(0xfee7c112, 0xe776, 0x42b5, 0x9b, 0xbf, 0x00, 0x48, 0x52, 0x4e, 0x2b, 0xd5)
	iidMediaEngineExtension      = mfGUID(0x2f69d622, 0x20b5, 0x41e9, 0xaf, 0xdf, 0x89, 0xce, 0xd1, 0xdd, 0xa0, 0x4e)
	iidMediaSource               = mfGUID(0x279a808d, 0xaec7, 0x40c8, 0x9c, 0x6b, 0xa6, 0xb4, 0x92, 0xc7, 0x8a, 0x66)
	iidMediaStream               = mfGUID(0xd182108f, 0x4ec6, 0x443f, 0xaa, 0x42, 0xa7, 0x11, 0x06, 0xec, 0x82, 0x5f)
	iidMediaEventGenerator       = mfGUID(0x2cd0bd52, 0xbcd5, 0x4b89, 0xb6, 0x2c, 0xea, 0xdc, 0x0c, 0x03, 0x1e, 0x7d)
	iidD3D10Multithread          = mfGUID(0x9b7e4e00, 0x342c, 0x4106, 0xa1, 0x9f, 0x4f, 0x27, 0x04, 0xf6, 0x89, 0xf0)

	mfMediaEngineCallback          = mfGUID(0xc60381b8, 0x83a4, 0x41f8, 0xa3, 0xd0, 0xde, 0x05, 0x07, 0x68, 0x49, 0xa9)
	mfMediaEngineDXGIManager       = mfGUID(0x065702da, 0x1094, 0x486d, 0x86, 0x17, 0xee, 0x7c, 0xc4, 0xee, 0x46, 0x48)
	mfMediaEngineExtension         = mfGUID(0x3109fd46, 0x060d, 0x4b62, 0x8d, 0xcf, 0xfa, 0xff, 0x81, 0x13, 0x18, 0xd2)
	mfMediaEngineVideoOutputFormat = mfGUID(0x5066893c, 0x8cf9, 0x42bc, 0x8b, 0x8a, 0x47, 0x22, 0x12, 0xe5, 0x27, 0x26)

	mfMTMajorType           = mfGUID(0x48eba18e, 0xf8c9, 0x4687, 0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f)
	mfMTSubtype             = mfGUID(0xf7e34c9a, 0x42e8, 0x4714, 0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5)
	mfMTFrameSize           = mfGUID(0x1652c33d, 0xd6b2, 0x4012, 0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d)
	mfMTInterlaceMode       = mfGUID(0xe2724bb8, 0xe676, 0x4806, 0xb4, 0xb2, 0xa8, 0xd6, 0xef, 0xb4, 0x4c, 0xcd)
	mfMTAudioSamplesPerSec  = mfGUID(0x5faeeae7, 0x0290, 0x4c31, 0x9e, 0x8a, 0xc5, 0x34, 0xf6, 0x8d, 0x9d, 0xba)
	mfMTAudioNumChannels    = mfGUID(0x37e48bf5, 0x645e, 0x4c5b, 0x89, 0xde, 0xad, 0xa9, 0xe2, 0x9b, 0x69, 0x6a)
	mfMTUserData            = mfGUID(0xb6bc765f, 0x4c3b, 0x40a4, 0xbd, 0x51, 0x25, 0x35, 0xb6, 0x6f, 0xe0, 0x9d)
	mfMTAACPayloadType      = mfGUID(0xbfbabe79, 0x7434, 0x4d1c, 0x94, 0xf0, 0x72, 0xa3, 0xb9, 0xe1, 0x71, 0x88)
	mfMediaTypeVideo        = mfGUID(0x73646976, 0x0000, 0x0010, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71)
	mfMediaTypeAudio        = mfGUID(0x73647561, 0x0000, 0x0010, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71)
	mfSampleCleanPoint      = mfGUID(0x9cdf01d8, 0xa0f0, 0x43ba, 0xb0, 0x77, 0xea, 0xa0, 0x6c, 0xbd, 0x72, 0x8a)
	mfSampleDiscontinuity   = mfGUID(0x9cdf01d9, 0xa0f0, 0x43ba, 0xb0, 0x77, 0xea, 0xa0, 0x6c, 0xbd, 0x72, 0x8a)
	mfSampleToken           = mfGUID(0x8294da66, 0xf328, 0x4805, 0xb5, 0x51, 0x00, 0xde, 0xb4, 0xc5, 0x7a, 0x61)
	mftCategoryVideoDecoder = mfGUID(0xd6c02d4b, 0x6833, 0x45b4, 0x97, 0x1a, 0x05, 0xa4, 0xb0, 0x4b, 0xab, 0x91)
	mftCategoryAudioDecoder = mfGUID(0x9ea73fb4, 0xef7a, 0x4559, 0x8d, 0x5d, 0x71, 0x9d, 0x8f, 0x04, 0x26, 0xc7)
	guidNull                = comGUID{}
)

// Vtable slots.
const (
	// IMFAttributes (and the interfaces deriving from it)
	attrSetUINT32  = 21
	attrSetUINT64  = 22
	attrSetGUID    = 24
	attrSetBlob    = 26
	attrSetUnknown = 27
	// IMFMediaEventQueue
	queueGetEvent           = 3
	queueBeginGetEvent      = 4
	queueEndGetEvent        = 5
	queueQueueEventParamVar = 7
	queueQueueEventParamUnk = 8
	queueShutdown           = 9
	// IMFStreamDescriptor, IMFPresentationDescriptor, IMFMediaTypeHandler
	sdGetMediaTypeHandler = 34
	pdSelectStream        = 35
	pdClone               = 37
	handlerSetCurrentType = 6
	// IMFSample, IMFMediaBuffer
	sampleSetSampleTime     = 36
	sampleSetSampleDuration = 38
	sampleAddBuffer         = 42
	bufferLock              = 3
	bufferUnlock            = 4
	bufferSetCurrentLength  = 6
	// IMFAsyncResult, IMFAsyncCallback
	asyncSetStatus      = 5
	asyncGetObject      = 6
	asyncCallbackInvoke = 4
	// IMFDXGIDeviceManager, ID3D10Multithread
	dxgiManagerResetDevice  = 7
	multithreadSetProtected = 5
	// IMFMediaEngineClassFactory
	factoryCreateInstance = 3
	// IMFMediaEngine and IMFMediaEngineEx
	engineGetError                = 3
	engineSetSource               = 6
	engineGetReadyState           = 14
	engineSetCurrentTime          = 17
	engineIsPaused                = 20
	engineSetPlaybackRate         = 24
	enginePlay                    = 32
	enginePause                   = 33
	engineSetMuted                = 35
	engineSetVolume               = 37
	engineHasVideo                = 38
	engineGetNativeVideoSize      = 40
	engineShutdown                = 42
	engineTransferVideoFrame      = 43
	engineOnVideoStreamTick       = 44
	engineUpdateVideoStream       = 47
	engineEnableWindowlessSwap    = 71
	engineGetVideoSwapchainHandle = 72
	// IDCompositionDevice
	dcCreateSurfaceFromHandle = 10
)

// Media event types (MediaEventType) and media engine events.
const (
	meSourceStarted       = 201
	meStreamStarted       = 202
	meSourceSeeked        = 203
	meStreamSeeked        = 204
	meNewStream           = 205
	meUpdatedStream       = 206
	meSourceStopped       = 207
	meStreamStopped       = 208
	meSourcePaused        = 209
	meStreamPaused        = 210
	meMediaSample         = 213
	meStreamFormatChanged = 216

	engineEventLoadedMetadata  = 10
	engineEventLoadedData      = 11
	engineEventPlaying         = 13
	engineEventError           = 5
	engineEventFormatChange    = 1000
	engineEventFirstFrameReady = 1009
)

const (
	sOK           = 0
	eNoInterface  = 0x80004002
	ePointer      = 0x80004003
	eFail         = 0x80004005
	eNotImpl      = 0x80004001
	mfEUnexpected = 0xc00d36bb
	mfEShutdown   = 0xc00d3e85
	mfEInvalidReq = 0xc00d36b2
	vtEmpty       = 0
	vtI8          = 20
	vtUnknown     = 13
)

// propVariant is a PROPVARIANT (64-bit layout).
type propVariant struct {
	vt        uint16
	_, _, _   uint16
	val, val2 uint64
}

func checkMF(what string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("shell: %s: Media Foundation error %#08x", what, uint32(hr))
	}
	return nil
}

func release(o *comObject) {
	if o != nil {
		o.call(comRelease)
	}
}

func addRef(o *comObject) *comObject {
	if o != nil {
		o.call(1)
	}
	return o
}

// mfStart starts Media Foundation once, and COM on the calling thread
// (multithreaded), which the caller keeps locked.
var mfStartup = sync.OnceValue(func() error {
	if err := procMFStartup.Find(); err != nil {
		return err
	}
	const version, full = 0x00020070, 0
	r, _, _ := procMFStartup.Call(version, full)
	return checkMF("MFStartup", r)
})

func mfStart() error {
	const multithreaded = 0
	procCoInitializeEx.Call(0, multithreaded) // (S_FALSE: already)
	return mfStartup()
}

// setAttr sets an attribute of an IMFAttributes (or a media type, a
// sample...).
func setUINT32(o *comObject, key comGUID, v uint32) error {
	return checkMF("SetUINT32", o.call(attrSetUINT32, uintptr(unsafe.Pointer(&key)), uintptr(v)))
}

func setUINT64(o *comObject, key comGUID, v uint64) error {
	return checkMF("SetUINT64", o.call(attrSetUINT64, uintptr(unsafe.Pointer(&key)), uintptr(v)))
}

func setGUID(o *comObject, key, v comGUID) error {
	return checkMF("SetGUID", o.call(attrSetGUID, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&v))))
}

func setBlob(o *comObject, key comGUID, b []byte) error {
	if len(b) == 0 {
		return nil
	}
	return checkMF("SetBlob", o.call(attrSetBlob, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b))))
}

func setUnknown(o *comObject, key comGUID, v unsafe.Pointer) error {
	return checkMF("SetUnknown", o.call(attrSetUnknown, uintptr(unsafe.Pointer(&key)), uintptr(v)))
}

func bstr(s string) uintptr {
	p, _ := windows.UTF16PtrFromString(s)
	r, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(p)))
	return r
}

// newMediaType makes a track's media type.
func newMediaType(t MediaTrack) (*comObject, error) {
	c, ok := mfCodecOf(t.Codec)
	if !ok {
		return nil, fmt.Errorf("shell: no Media Foundation type for %q", t.Codec)
	}
	var mt *comObject
	if r, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt))); int32(r) < 0 {
		return nil, checkMF("MFCreateMediaType", r)
	}
	err := func() error {
		if c.video {
			if err := setGUID(mt, mfMTMajorType, mfMediaTypeVideo); err != nil {
				return err
			}
			if err := setGUID(mt, mfMTSubtype, mediaSubtype(c.subtype)); err != nil {
				return err
			}
			if t.Width > 0 && t.Height > 0 {
				if err := setUINT64(mt, mfMTFrameSize, uint64(t.Width)<<32|uint64(t.Height)); err != nil {
					return err
				}
			}
			const progressive = 2
			return setUINT32(mt, mfMTInterlaceMode, progressive)
		}
		if err := setGUID(mt, mfMTMajorType, mfMediaTypeAudio); err != nil {
			return err
		}
		if err := setGUID(mt, mfMTSubtype, mediaSubtype(c.subtype)); err != nil {
			return err
		}
		rate := uint32(t.SampleRate)
		if c.subtype == 0x704F {
			rate = 48000
		}
		if rate > 0 {
			if err := setUINT32(mt, mfMTAudioSamplesPerSec, rate); err != nil {
				return err
			}
		}
		if t.Channels > 0 {
			if err := setUINT32(mt, mfMTAudioNumChannels, uint32(t.Channels)); err != nil {
				return err
			}
		}
		switch c.subtype {
		case 0x1610: // AAC: raw, with its AudioSpecificConfig
			if err := setUINT32(mt, mfMTAACPayloadType, 0); err != nil {
				return err
			}
			return setBlob(mt, mfMTUserData, aacUserData(audioSpecificConfig(t.Config)))
		case 0x704F: // Opus: its identification header
			return setBlob(mt, mfMTUserData, t.Config)
		}
		return nil
	}()
	if err != nil {
		release(mt)
		return nil, err
	}
	return mt, nil
}

// newSample makes a sample of data at a time and duration (100 ns).
func newSample(data []byte, time, duration int64, key bool) (*comObject, error) {
	var s, b *comObject
	if r, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&s))); int32(r) < 0 {
		return nil, checkMF("MFCreateSample", r)
	}
	if r, _, _ := procMFCreateMemoryBuffer.Call(uintptr(max(len(data), 1)), uintptr(unsafe.Pointer(&b))); int32(r) < 0 {
		release(s)
		return nil, checkMF("MFCreateMemoryBuffer", r)
	}
	defer release(b)
	var p *byte
	if err := checkMF("Lock", b.call(bufferLock, uintptr(unsafe.Pointer(&p)), 0, 0)); err != nil {
		release(s)
		return nil, err
	}
	copy(unsafe.Slice(p, len(data)), data)
	b.call(bufferUnlock)
	b.call(bufferSetCurrentLength, uintptr(len(data)))
	s.call(sampleAddBuffer, uintptr(unsafe.Pointer(b)))
	s.call(sampleSetSampleTime, uintptr(time))
	if duration > 0 {
		s.call(sampleSetSampleDuration, uintptr(duration))
	}
	if key {
		setUINT32(s, mfSampleCleanPoint, 1)
	}
	return s, nil
}

// decodes reports whether a decoder (an MFT) of a subtype is installed.
func mfDecodes(c mfCodec) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if mfStart() != nil || procMFTEnumEx.Find() != nil {
		return false
	}
	category, major := mftCategoryAudioDecoder, mfMediaTypeAudio
	if c.video {
		category, major = mftCategoryVideoDecoder, mfMediaTypeVideo
	}
	input := struct{ major, subtype comGUID }{major, mediaSubtype(c.subtype)}
	const flags = 0x1 | 0x2 | 0x4 | 0x40 // sync, async, hardware, sort and filter
	var list *uintptr
	var count uint32
	var r uintptr
	if runtime.GOARCH == "arm64" {
		// MFTEnumEx takes guidCategory by value. Windows ARM64 passes
		// a 16-byte GUID in x0 and x1, shifting the other arguments.
		words := *(*[2]uintptr)(unsafe.Pointer(&category))
		r, _, _ = procMFTEnumEx.Call(words[0], words[1], flags, uintptr(unsafe.Pointer(&input)), 0,
			uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&count)))
	} else {
		r, _, _ = procMFTEnumEx.Call(uintptr(unsafe.Pointer(&category)), flags, uintptr(unsafe.Pointer(&input)), 0,
			uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&count)))
	}
	if int32(r) < 0 || list == nil {
		return false
	}
	for _, a := range unsafe.Slice(list, count) {
		release((*comObject)(unsafe.Pointer(a)))
	}
	procCoTaskMemFree.Call(uintptr(unsafe.Pointer(list)))
	return count > 0
}

// --- COM objects implemented in Go

// goObject is a COM object implemented in Go. Its first word is its
// vtable, whose callbacks receive the object as their first argument.
// COM references are invisible to the Go GC: objects stay rooted (live)
// while referenced.
type goObject struct {
	vtbl *uintptr
	refs atomic.Int32
	iids []comGUID
	impl any
}

var (
	goObjectsMu sync.Mutex
	goObjects   = map[*goObject]struct{}{}
)

func newGoObject(vtbl *uintptr, impl any, iids ...comGUID) *goObject {
	o := &goObject{vtbl: vtbl, iids: iids, impl: impl}
	o.refs.Store(1)
	goObjectsMu.Lock()
	goObjects[o] = struct{}{}
	goObjectsMu.Unlock()
	return o
}

// com is the object as a COM pointer.
func (o *goObject) com() *comObject { return (*comObject)(unsafe.Pointer(o)) }

func goQueryInterface(o *goObject, iid *comGUID, out *unsafe.Pointer) uintptr {
	if out == nil {
		return ePointer
	}
	*out = nil
	if iid == nil {
		return eNoInterface
	}
	ok := *iid == iidIUnknown
	for _, i := range o.iids {
		ok = ok || *iid == i
	}
	if !ok {
		return eNoInterface
	}
	o.refs.Add(1)
	*out = unsafe.Pointer(o)
	return sOK
}

func goAddRef(o *goObject) uintptr { return uintptr(o.refs.Add(1)) }

func goRelease(o *goObject) uintptr {
	refs := o.refs.Add(-1)
	if refs == 0 {
		goObjectsMu.Lock()
		delete(goObjects, o)
		goObjectsMu.Unlock()
	}
	return uintptr(max(refs, 0))
}

// vtable builds a vtable: IUnknown's methods, then methods.
func vtable(methods ...any) *uintptr {
	t := make([]uintptr, 3+len(methods))
	t[0] = windows.NewCallback(goQueryInterface)
	t[1] = windows.NewCallback(goAddRef)
	t[2] = windows.NewCallback(goRelease)
	for i, m := range methods {
		t[3+i] = windows.NewCallback(m)
	}
	return mediaVtable(t)
}

var errNoMediaFoundation = errors.New("shell: Media Foundation unavailable")
