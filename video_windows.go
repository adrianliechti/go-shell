package shell

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
)

// Windows video: Media Foundation's Media Engine plays a Video. It reads
// the samples given from a media source implemented here (mfSource, one
// mfStream per track), decodes them (hardware decoders through a Direct3D
// 11 device of its own), keeps audio and video in sync on its clock and
// plays the audio. Its frames go to a swap chain of its own, which a
// DirectComposition visual shows where a surface places the video.

func platformDecodes(codec string) bool {
	c, ok := mfCodecOf(codec)
	return ok && mfDecodes(c)
}

// mediaDevice is the Direct3D device and Media Engine factory videos share.
type mediaDevice struct {
	device  *comObject // ID3D11Device, video support, multithread protected
	manager *comObject // IMFDXGIDeviceManager
	factory *comObject // IMFMediaEngineClassFactory
}

var theMediaDevice = sync.OnceValues(func() (*mediaDevice, error) {
	if err := mfStart(); err != nil {
		return nil, err
	}
	if err := procMFCreateDXGIDeviceManager.Find(); err != nil {
		return nil, err
	}
	m := new(mediaDevice)
	const (
		hardware     = 1
		warp         = 5
		bgraSupport  = 0x20
		videoSupport = 0x800
		sdkVersion   = 7
	)
	var context *comObject
	for _, driver := range []uintptr{hardware, warp} {
		hr, _, _ := createD3D.Call(0, driver, 0, bgraSupport|videoSupport, 0, 0, sdkVersion,
			uintptr(unsafe.Pointer(&m.device)), 0, uintptr(unsafe.Pointer(&context)))
		if int32(hr) >= 0 {
			break
		}
		if driver == warp {
			return nil, checkGraphics(hr)
		}
	}
	release(context)
	var mt *comObject
	if m.device.call(0, uintptr(unsafe.Pointer(&iidD3D10Multithread)), uintptr(unsafe.Pointer(&mt))) == sOK {
		mt.call(multithreadSetProtected, 1)
		release(mt)
	}
	var token uint32
	if r, _, _ := procMFCreateDXGIDeviceManager.Call(uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&m.manager))); int32(r) < 0 {
		return nil, checkMF("MFCreateDXGIDeviceManager", r)
	}
	if err := checkMF("ResetDevice", m.manager.call(dxgiManagerResetDevice, uintptr(unsafe.Pointer(m.device)), uintptr(token))); err != nil {
		return nil, err
	}
	const inprocServer = 1
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidMediaEngineClassFactory)), 0, inprocServer,
		uintptr(unsafe.Pointer(&iidMediaEngineClassFactory)), uintptr(unsafe.Pointer(&m.factory)))
	if err := checkMF("CoCreateInstance(MFMediaEngineClassFactory)", r); err != nil {
		return nil, err
	}
	return m, nil
})

var mfVideoSeq atomic.Int64

// mfVideo is a Video's Media Engine.
type mfVideo struct {
	d           *dcDevice // nil: frames aren't shown (tests)
	lock        sync.Locker
	frameServer bool // (tests) no swap chain: frames through TransferVideoFrame

	engine *comObject // IMFMediaEngineEx
	notify *goObject
	ext    *goObject
	source *mfSource

	mu      sync.Mutex
	err     atomic.Value // error: the engine's, once failed
	width   int          // the video's size, once known
	height  int
	started bool
	seek    bool // the next playback seeks (after a flush)
	rate    float64
	volume  float64
	muted   bool
	closed  bool
	resized bool       // the swap chain has the video's size
	outer   *comObject // DirectComposition visuals: clip, then the fitted frames
	inner   *comObject
	content *comObject // the swap chain's surface
	parent  *comObject // the surface visual holding outer
}

func (d *dcDevice) newVideo(tracks []MediaTrack, lock sync.Locker) (videoBackend, error) {
	return newMFVideo(d, tracks, lock, false)
}

func newMFVideo(d *dcDevice, tracks []MediaTrack, lock sync.Locker, frameServer bool) (*mfVideo, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	m, err := theMediaDevice()
	if err != nil {
		return nil, err
	}
	v := &mfVideo{d: d, lock: lock, frameServer: frameServer, rate: -1, volume: -1}
	if v.source, err = newMFSource(tracks); err != nil {
		return nil, err
	}
	v.notify = newGoObject(notifyVtbl, v, iidMediaEngineNotify)
	v.ext = newGoObject(extensionVtbl, v, iidMediaEngineExtension)
	var attrs *comObject
	if r, _, _ := procMFCreateAttributes.Call(uintptr(unsafe.Pointer(&attrs)), 4); int32(r) < 0 {
		v.close()
		return nil, checkMF("MFCreateAttributes", r)
	}
	defer release(attrs)
	const bgra = 87 // DXGI_FORMAT_B8G8R8A8_UNORM
	for _, err := range []error{
		setUnknown(attrs, mfMediaEngineCallback, unsafe.Pointer(v.notify)),
		setUnknown(attrs, mfMediaEngineExtension, unsafe.Pointer(v.ext)),
		setUnknown(attrs, mfMediaEngineDXGIManager, unsafe.Pointer(m.manager)),
		setUINT32(attrs, mfMediaEngineVideoOutputFormat, bgra),
	} {
		if err != nil {
			v.close()
			return nil, err
		}
	}
	var engine *comObject
	if err := checkMF("CreateInstance", m.factory.call(factoryCreateInstance, 0, uintptr(unsafe.Pointer(attrs)), uintptr(unsafe.Pointer(&engine)))); err != nil {
		v.close()
		return nil, err
	}
	err = checkMF("IMFMediaEngineEx", engine.call(0, uintptr(unsafe.Pointer(&iidMediaEngineEx)), uintptr(unsafe.Pointer(&v.engine))))
	release(engine)
	if err != nil {
		v.close()
		return nil, err
	}
	if !frameServer {
		if err := checkMF("EnableWindowlessSwapchainMode", v.engine.call(engineEnableWindowlessSwap, 1)); err != nil {
			v.close()
			return nil, err
		}
	}
	if d != nil {
		if err := checkGraphics(d.device.call(dcCreateVisual, uintptr(unsafe.Pointer(&v.outer)))); err != nil {
			v.close()
			return nil, err
		}
		if err := checkGraphics(d.device.call(dcCreateVisual, uintptr(unsafe.Pointer(&v.inner)))); err != nil {
			v.close()
			return nil, err
		}
		v.outer.call(visualAdd, uintptr(unsafe.Pointer(v.inner)), 0, 0)
	}
	url := bstr(fmt.Sprintf("go-shell-video://%d", mfVideoSeq.Add(1)))
	err = checkMF("SetSource", v.engine.call(engineSetSource, url))
	procSysFreeString.Call(url)
	if err != nil {
		v.close()
		return nil, err
	}
	return v, nil
}

func (v *mfVideo) enqueue(track int, samples []MediaSample) {
	if s := v.source.stream(track); s != nil {
		s.enqueue(samples)
	}
}

func (v *mfVideo) flush() {
	for _, s := range v.source.streams {
		if s != nil {
			s.flush()
		}
	}
	v.mu.Lock()
	v.seek = true
	v.mu.Unlock()
}

func (v *mfVideo) reformat(track int, t MediaTrack) {
	if s := v.source.stream(track); s != nil {
		s.reformat(t)
	}
}

// playback drives the engine's clock with the caller's: it seeks where
// playback starts and after a flush (a seek), and plays at the rate.
// Between seeks both clocks run on their own.
func (v *mfVideo) playback(p Playback) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return
	}
	e := v.engine
	if p.Volume != v.volume {
		e.call(engineSetVolume, uintptr(math.Float64bits(p.Volume)))
		v.volume = p.Volume
	}
	if p.Muted != v.muted {
		e.call(engineSetMuted, boolArg(p.Muted))
		v.muted = p.Muted
	}
	if !v.started || v.seek {
		e.call(engineSetCurrentTime, uintptr(math.Float64bits(p.Time)))
		v.started, v.seek = true, false
	}
	paused := e.call(engineIsPaused) != 0
	if p.Rate == 0 {
		if !paused {
			e.call(enginePause)
		}
		return
	}
	if p.Rate != v.rate {
		e.call(engineSetPlaybackRate, uintptr(math.Float64bits(p.Rate)))
		v.rate = p.Rate
	}
	if paused {
		e.call(enginePlay)
	}
}

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// close runs with the renderer's lock held (or before the video exists).
func (v *mfVideo) close() {
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return
	}
	v.closed = true
	engine := v.engine
	v.engine = nil
	v.mu.Unlock()
	if engine != nil {
		engine.call(engineShutdown)
		release(engine)
	}
	if v.source != nil {
		v.source.shutdown()
	}
	for _, o := range []*goObject{v.notify, v.ext} {
		if o != nil {
			goRelease(o)
		}
	}
	if v.parent != nil && v.outer != nil {
		v.parent.call(visualRemove, uintptr(unsafe.Pointer(v.outer)))
		v.d.device.call(dcCommit)
	}
	for _, o := range []*comObject{v.content, v.inner, v.outer} {
		release(o)
	}
	v.content, v.inner, v.outer, v.parent = nil, nil, nil, nil
}

// event is the Media Engine's notification (IMFMediaEngineNotify).
func (v *mfVideo) event(event uint32, param1 uintptr, param2 uint32) {
	switch event {
	case engineEventError:
		v.err.Store(fmt.Errorf("shell: video error %d (%#08x)", param1, param2))
	case engineEventLoadedMetadata, engineEventFormatChange, engineEventFirstFrameReady:
		// (not on the engine's thread: it calls back into the engine and
		// takes the renderer's lock)
		go v.showFrames()
	}
}

// showFrames gives the swap chain the video's size and shows it, once
// both are known.
func (v *mfVideo) showFrames() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	v.lock.Lock()
	defer v.lock.Unlock()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return
	}
	var w, h uint32
	if v.engine.call(engineHasVideo) == 0 || v.engine.call(engineGetNativeVideoSize, uintptr(unsafe.Pointer(&w)), uintptr(unsafe.Pointer(&h))) != sOK || w == 0 || h == 0 {
		return
	}
	if int(w) != v.width || int(h) != v.height {
		v.width, v.height, v.resized = int(w), int(h), false
	}
	if v.frameServer || v.d == nil {
		return
	}
	if !v.resized {
		dst := rect{0, 0, int32(w), int32(h)}
		if v.engine.call(engineUpdateVideoStream, 0, uintptr(unsafe.Pointer(&dst)), 0) == sOK {
			v.resized = true
		}
	}
	if v.content == nil {
		var handle uintptr
		if v.engine.call(engineGetVideoSwapchainHandle, uintptr(unsafe.Pointer(&handle))) != sOK || handle == 0 {
			return
		}
		if checkGraphics(v.d.device.call(dcCreateSurfaceFromHandle, handle, uintptr(unsafe.Pointer(&v.content)))) != nil {
			v.content = nil
			return
		}
		v.inner.call(visualSetContent, uintptr(unsafe.Pointer(v.content)))
	}
	v.d.device.call(dcCommit)
}

// place fits the video's frames in r (window pixels), clipped to it,
// under parent; it returns the visual to add there.
func (v *mfVideo) place(parent *comObject, r image.Rectangle, fit VideoFit) *comObject {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || v.outer == nil {
		return nil
	}
	v.parent = parent
	clip := [4]float32{float32(r.Min.X), float32(r.Min.Y), float32(r.Max.X), float32(r.Max.Y)}
	v.outer.call(visualClip, uintptr(unsafe.Pointer(&clip)))
	w, h := float64(v.width), float64(v.height)
	if w <= 0 || h <= 0 {
		w, h = float64(r.Dx()), float64(r.Dy())
	}
	sx, sy := float64(r.Dx())/w, float64(r.Dy())/h
	switch fit {
	case FitContain:
		sx = min(sx, sy)
		sy = sx
	case FitCover:
		sx = max(sx, sy)
		sy = sx
	}
	tx := float64(r.Min.X) + (float64(r.Dx())-w*sx)/2
	ty := float64(r.Min.Y) + (float64(r.Dy())-h*sy)/2
	m := [6]float32{float32(sx), 0, 0, float32(sy), float32(tx), float32(ty)}
	v.inner.call(visualTransform, uintptr(unsafe.Pointer(&m)))
	return v.outer
}

// --- the engine's callbacks

var notifyVtbl = vtable(
	func(o *goObject, event uint32, param1 uintptr, param2 uint32) uintptr { // EventNotify
		o.impl.(*mfVideo).event(event, param1, param2)
		return sOK
	},
)

// The extension gives the engine its source for the video's URL.
var extensionVtbl = vtable(
	func(o *goObject, audioOnly uintptr, mime uintptr, answer *uint32) uintptr { // CanPlayType
		if answer != nil {
			*answer = 0 // (MIME types aren't used: the source is the extension's)
		}
		return sOK
	},
	func(o *goObject, url, byteStream uintptr, typ uint32, cancel *uintptr, callback *comObject, state uintptr) uintptr { // BeginCreateObject
		if cancel != nil {
			*cancel = 0
		}
		v := o.impl.(*mfVideo)
		const mediaSource = 0
		if typ != mediaSource || v.source == nil || callback == nil {
			return mfEUnexpected
		}
		var result *comObject
		if r, _, _ := procMFCreateAsyncResult.Call(uintptr(unsafe.Pointer(v.source.obj)), uintptr(unsafe.Pointer(callback)), state, uintptr(unsafe.Pointer(&result))); int32(r) < 0 {
			return r
		}
		result.call(asyncSetStatus, sOK)
		callback.call(asyncCallbackInvoke, uintptr(unsafe.Pointer(result)))
		release(result)
		return sOK
	},
	func(o *goObject, cookie uintptr) uintptr { return eNotImpl }, // CancelObjectCreation
	func(o *goObject, result *comObject, out *uintptr) uintptr { // EndCreateObject
		if result == nil || out == nil {
			return ePointer
		}
		return result.call(asyncGetObject, uintptr(unsafe.Pointer(out)))
	},
)

// --- the media source

// mfSource is the media source of a video's tracks (IMFMediaSource).
type mfSource struct {
	obj     *goObject
	queue   *comObject // IMFMediaEventQueue
	pd      *comObject // IMFPresentationDescriptor
	streams []*mfStream

	mu      sync.Mutex
	started bool
	shut    bool
}

func newEventQueue() (*comObject, error) {
	var q *comObject
	r, _, _ := procMFCreateEventQueue.Call(uintptr(unsafe.Pointer(&q)))
	return q, checkMF("MFCreateEventQueue", r)
}

func newMFSource(tracks []MediaTrack) (*mfSource, error) {
	s := &mfSource{streams: make([]*mfStream, len(tracks))}
	s.obj = newGoObject(sourceVtbl, s, iidMediaSource, iidMediaEventGenerator)
	var err error
	if s.queue, err = newEventQueue(); err != nil {
		s.shutdown()
		return nil, err
	}
	var sds []*comObject
	for i, t := range tracks {
		st, err := newMFStream(s, uint32(i), t)
		if err != nil {
			continue // (a track the platform doesn't decode: not played)
		}
		s.streams[i] = st
		sds = append(sds, st.sd)
	}
	if len(sds) == 0 {
		s.shutdown()
		return nil, fmt.Errorf("shell: no track of the video decodes")
	}
	r, _, _ := procMFCreatePresentationDescriptor.Call(uintptr(len(sds)), uintptr(unsafe.Pointer(&sds[0])), uintptr(unsafe.Pointer(&s.pd)))
	if err := checkMF("MFCreatePresentationDescriptor", r); err != nil {
		s.shutdown()
		return nil, err
	}
	for i := range sds {
		s.pd.call(pdSelectStream, uintptr(i))
	}
	return s, nil
}

func (s *mfSource) stream(track int) *mfStream {
	if track < 0 || track >= len(s.streams) {
		return nil
	}
	return s.streams[track]
}

func (s *mfSource) shutdown() {
	s.mu.Lock()
	if s.shut {
		s.mu.Unlock()
		return
	}
	s.shut = true
	s.mu.Unlock()
	for _, st := range s.streams {
		if st != nil {
			st.shutdown()
		}
	}
	if s.queue != nil {
		s.queue.call(queueShutdown)
		release(s.queue)
	}
	release(s.pd)
	goRelease(s.obj)
}

func queueValue(q *comObject, met uint32, value *propVariant) uintptr {
	return q.call(queueQueueEventParamVar, uintptr(met), uintptr(unsafe.Pointer(&guidNull)), sOK, uintptr(unsafe.Pointer(value)))
}

func queueUnknown(q *comObject, met uint32, unk unsafe.Pointer) uintptr {
	return q.call(queueQueueEventParamUnk, uintptr(met), uintptr(unsafe.Pointer(&guidNull)), sOK, uintptr(unk))
}

// The event generator's methods, which sources and streams share: their
// event queue's.
func generatorMethods(queue func(*goObject) *comObject) []any {
	return []any{
		func(o *goObject, flags uint32, event uintptr) uintptr { // GetEvent
			if q := queue(o); q != nil {
				return q.call(queueGetEvent, uintptr(flags), event)
			}
			return mfEShutdown
		},
		func(o *goObject, callback, state uintptr) uintptr { // BeginGetEvent
			if q := queue(o); q != nil {
				return q.call(queueBeginGetEvent, callback, state)
			}
			return mfEShutdown
		},
		func(o *goObject, result, event uintptr) uintptr { // EndGetEvent
			if q := queue(o); q != nil {
				return q.call(queueEndGetEvent, result, event)
			}
			return mfEShutdown
		},
		func(o *goObject, met uint32, guid, status, value uintptr) uintptr { // QueueEvent
			if q := queue(o); q != nil {
				return q.call(queueQueueEventParamVar, uintptr(met), guid, status, value)
			}
			return mfEShutdown
		},
	}
}

func sourceQueue(o *goObject) *comObject {
	s := o.impl.(*mfSource)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shut {
		return nil
	}
	return s.queue
}

var sourceVtbl = vtable(append(generatorMethods(sourceQueue),
	func(o *goObject, flags *uint32) uintptr { // GetCharacteristics
		const canSeek, canPause = 0x2, 0x4
		*flags = canSeek | canPause
		return sOK
	},
	func(o *goObject, out uintptr) uintptr { // CreatePresentationDescriptor
		s := o.impl.(*mfSource)
		if sourceQueue(o) == nil {
			return mfEShutdown
		}
		return s.pd.call(pdClone, out)
	},
	func(o *goObject, pd, timeFormat uintptr, start *propVariant) uintptr { // Start
		return o.impl.(*mfSource).start(start)
	},
	func(o *goObject) uintptr { // Stop
		return o.impl.(*mfSource).each(meStreamStopped, meSourceStopped)
	},
	func(o *goObject) uintptr { // Pause
		return o.impl.(*mfSource).each(meStreamPaused, meSourcePaused)
	},
	func(o *goObject) uintptr { // Shutdown
		o.impl.(*mfSource).shutdown()
		return sOK
	},
)...)

// start starts the streams (from a position: a seek), then the source.
func (s *mfSource) start(start *propVariant) uintptr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shut {
		return mfEShutdown
	}
	pos := propVariant{vt: vtEmpty}
	seek := start != nil && start.vt == vtI8
	if seek {
		pos = propVariant{vt: vtI8, val: start.val}
	}
	for _, st := range s.streams {
		if st == nil {
			continue
		}
		met := uint32(meNewStream)
		if s.started {
			met = meUpdatedStream
		}
		queueUnknown(s.queue, met, unsafe.Pointer(st.obj))
		st.started(seek && s.started, &pos)
	}
	met := uint32(meSourceStarted)
	if seek && s.started {
		met = meSourceSeeked
	}
	s.started = true
	return queueValue(s.queue, met, &pos)
}

// each queues a stream event on every stream, then a source event (stop,
// pause).
func (s *mfSource) each(streamEvent, sourceEvent uint32) uintptr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shut {
		return mfEShutdown
	}
	empty := propVariant{vt: vtEmpty}
	for _, st := range s.streams {
		if st != nil {
			st.event(streamEvent, streamEvent == meStreamStopped)
		}
	}
	return queueValue(s.queue, sourceEvent, &empty)
}

// --- a stream

// mfStream is a track's stream (IMFMediaStream): it gives the samples
// given to it as the engine asks for them.
type mfStream struct {
	obj    *goObject
	source *mfSource
	queue  *comObject
	sd     *comObject // IMFStreamDescriptor

	mu         sync.Mutex
	track      MediaTrack
	prefix     []byte // Annex B parameter sets before a key frame
	lengthSize int
	annexB     bool
	samples    []mfPending
	requests   []*comObject // their tokens (nil: none)
	newType    *comObject   // a media type for the next sample
	gap        bool         // the next sample follows a flush
	shut       bool
}

type mfPending struct {
	data           []byte
	time, duration int64
	key            bool
}

func newMFStream(s *mfSource, id uint32, t MediaTrack) (*mfStream, error) {
	mt, err := newMediaType(t)
	if err != nil {
		return nil, err
	}
	defer release(mt)
	st := &mfStream{source: s}
	st.setTrack(t)
	if st.queue, err = newEventQueue(); err != nil {
		return nil, err
	}
	r, _, _ := procMFCreateStreamDescriptor.Call(uintptr(id), 1, uintptr(unsafe.Pointer(&mt)), uintptr(unsafe.Pointer(&st.sd)))
	if err := checkMF("MFCreateStreamDescriptor", r); err != nil {
		st.queue.call(queueShutdown)
		release(st.queue)
		return nil, err
	}
	var handler *comObject
	if st.sd.call(sdGetMediaTypeHandler, uintptr(unsafe.Pointer(&handler))) == sOK {
		handler.call(handlerSetCurrentType, uintptr(unsafe.Pointer(mt)))
		release(handler)
	}
	st.obj = newGoObject(streamVtbl, st, iidMediaStream, iidMediaEventGenerator)
	return st, nil
}

func (st *mfStream) setTrack(t MediaTrack) {
	c, _ := mfCodecOf(t.Codec)
	st.track, st.annexB = t, c.annexB
	if c.annexB {
		st.prefix, st.lengthSize = parameterSets(t.Codec, t.Config)
	}
}

func streamQueue(o *goObject) *comObject {
	st := o.impl.(*mfStream)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.shut {
		return nil
	}
	return st.queue
}

var streamVtbl = vtable(append(generatorMethods(streamQueue),
	func(o *goObject, out **goObject) uintptr { // GetMediaSource
		st := o.impl.(*mfStream)
		goAddRef(st.source.obj)
		*out = st.source.obj
		return sOK
	},
	func(o *goObject, out **comObject) uintptr { // GetStreamDescriptor
		*out = addRef(o.impl.(*mfStream).sd)
		return sOK
	},
	func(o *goObject, token *comObject) uintptr { // RequestSample
		return o.impl.(*mfStream).request(token)
	},
)...)

func (st *mfStream) started(seek bool, pos *propVariant) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.shut {
		return
	}
	met := uint32(meStreamStarted)
	if seek {
		met = meStreamSeeked
	}
	queueValue(st.queue, met, pos)
}

func (st *mfStream) event(met uint32, dropRequests bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.shut {
		return
	}
	if dropRequests {
		for _, t := range st.requests {
			release(t)
		}
		st.requests = nil
	}
	empty := propVariant{vt: vtEmpty}
	queueValue(st.queue, met, &empty)
}

func (st *mfStream) request(token *comObject) uintptr {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.shut {
		return mfEShutdown
	}
	st.requests = append(st.requests, addRef(token))
	st.deliver()
	return sOK
}

// deliver answers the requests with the samples there are.
func (st *mfStream) deliver() {
	for len(st.requests) > 0 && len(st.samples) > 0 {
		if st.newType != nil {
			queueUnknown(st.queue, meStreamFormatChanged, unsafe.Pointer(st.newType))
			release(st.newType)
			st.newType = nil
		}
		p := st.samples[0]
		st.samples = st.samples[1:]
		token := st.requests[0]
		st.requests = st.requests[1:]
		s, err := newSample(p.data, p.time, p.duration, p.key)
		if err == nil {
			if st.gap {
				setUINT32(s, mfSampleDiscontinuity, 1)
				st.gap = false
			}
			if token != nil {
				setUnknown(s, mfSampleToken, unsafe.Pointer(token))
			}
			queueUnknown(st.queue, meMediaSample, unsafe.Pointer(s))
			release(s)
		}
		release(token)
	}
}

func (st *mfStream) enqueue(samples []MediaSample) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.shut {
		return
	}
	for _, s := range samples {
		if s.Preroll && !st.track.Video {
			continue // (audio before the position: not heard)
		}
		data := s.Data
		if st.annexB {
			var prefix []byte
			if s.Sync {
				prefix = st.prefix
			}
			data = toAnnexB(s.Data, st.lengthSize, prefix)
		} else {
			data = append([]byte(nil), data...)
		}
		st.samples = append(st.samples, mfPending{data, mfTime(s.PTS, st.track.Timescale), mfTime(int64(s.Duration), st.track.Timescale), s.Sync})
	}
	st.deliver()
}

func (st *mfStream) flush() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.samples = nil
	st.gap = true
}

func (st *mfStream) reformat(t MediaTrack) {
	mt, err := newMediaType(t)
	if err != nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.shut {
		release(mt)
		return
	}
	release(st.newType)
	st.newType = mt
	st.setTrack(t)
}

func (st *mfStream) shutdown() {
	st.mu.Lock()
	if st.shut {
		st.mu.Unlock()
		return
	}
	st.shut = true
	for _, t := range st.requests {
		release(t)
	}
	st.requests, st.samples = nil, nil
	release(st.newType)
	st.newType = nil
	st.mu.Unlock()
	st.queue.call(queueShutdown)
	release(st.queue)
	release(st.sd)
	goRelease(st.obj)
}
