package shell

import (
	"image"
	"runtime"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// These run Media Foundation for real: the Media Engine reading the
// video's samples from its source, decoding them, and showing them.

// Apps may probe codecs before Run creates WebView2 on this thread.
func TestDecodesBeforeWebView(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	Decodes("avc1.4d400a")
	Decodes("mp4a.40.2")
	if hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded); int32(hr) < 0 {
		t.Fatalf("initializing WebView2's COM apartment after Decodes: %#08x", uint32(hr))
	}
	defer procCoUninitialize.Call()
	// A probe in an existing apartment must leave its caller's COM
	// initialization intact too.
	Decodes("avc1.4d400a")
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	if int32(hr) >= 0 {
		defer procCoUninitialize.Call()
	}
	if hr != 1 { // S_FALSE: already initialized
		t.Errorf("Decodes disturbed the caller's COM apartment: %#08x", uint32(hr))
	}
}

func TestMediaFoundationDecodes(t *testing.T) {
	if !Decodes("avc1.4d400a") || !Decodes("mp4a.40.2") {
		t.Fatal("no H.264 or AAC decoder")
	}
	if Decodes("theora") {
		t.Error("decodes a codec Media Foundation has no type for")
	}
}

// d3dTexture is a BGRA texture of the media device.
func d3dTexture(t *testing.T, w, h int, staging bool) *comObject {
	t.Helper()
	desc := struct {
		Width, Height, MipLevels, ArraySize, Format uint32
		SampleCount, SampleQuality                  uint32
		Usage, BindFlags, CPUAccessFlags, MiscFlags uint32
	}{Width: uint32(w), Height: uint32(h), MipLevels: 1, ArraySize: 1, Format: 87, SampleCount: 1}
	if staging {
		desc.Usage, desc.CPUAccessFlags = 3, 0x20000 // staging, read
	} else {
		desc.BindFlags = 0x20 | 0x8 // render target, shader resource
	}
	m, err := theMediaDevice()
	if err != nil {
		t.Fatal(err)
	}
	var tex *comObject
	if err := checkGraphics(m.device.call(5, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&tex)))); err != nil {
		t.Fatal(err)
	}
	return tex
}

// TestVideoFrames decodes the test clip with the engine in frame server
// mode, and reads its frames back: red.
func TestVideoFrames(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	track, samples := testTrack(t)
	var mu sync.Mutex
	v, err := newMFVideo(nil, []MediaTrack{track}, &mu, true)
	if err != nil {
		t.Fatal(err)
	}
	defer v.close()
	v.enqueue(0, samples)
	v.playback(Playback{Time: 0, Rate: 1, Volume: 0})

	const w, h = 64, 48
	target, staging := d3dTexture(t, w, h, false), d3dTexture(t, w, h, true)
	defer release(target)
	defer release(staging)
	m, _ := theMediaDevice()
	var context *comObject
	m.device.call(40, uintptr(unsafe.Pointer(&context)))
	defer release(context)

	deadline := time.Now().Add(15 * time.Second)
	frames := 0
	var firstPTS, lastPTS int64
	var pixel [4]byte
	for time.Now().Before(deadline) && frames < 3 {
		if e, _ := v.err.Load().(error); e != nil {
			t.Fatal(e)
		}
		var pts int64
		v.mu.Lock()
		hr := v.engine.call(engineOnVideoStreamTick, uintptr(unsafe.Pointer(&pts)))
		if hr != sOK {
			v.mu.Unlock()
			time.Sleep(10 * time.Millisecond)
			continue
		}
		dst := rect{0, 0, w, h}
		border := [4]byte{0, 0, 0, 255}
		hr = v.engine.call(engineTransferVideoFrame, uintptr(unsafe.Pointer(target)), 0, uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&border)))
		v.mu.Unlock()
		if err := checkMF("TransferVideoFrame", hr); err != nil {
			t.Fatal(err)
		}
		context.call(47, uintptr(unsafe.Pointer(staging)), uintptr(unsafe.Pointer(target)))
		var mapped struct {
			data            unsafe.Pointer
			rowPitch, depth uint32
		}
		if err := checkGraphics(context.call(14, uintptr(unsafe.Pointer(staging)), 0, 1, 0, uintptr(unsafe.Pointer(&mapped)))); err != nil {
			t.Fatal(err)
		}
		row := unsafe.Slice((*byte)(mapped.data), int(mapped.rowPitch)*h)
		copy(pixel[:], row[int(mapped.rowPitch)*h/2+w/2*4:])
		context.call(15, uintptr(unsafe.Pointer(staging)), 0)
		if frames == 0 {
			firstPTS = pts
		}
		lastPTS = pts
		frames++
	}
	if frames < 2 || lastPTS <= firstPTS {
		t.Fatalf("video did not advance: %d frames, PTS %d to %d (ready state %d)", frames, firstPTS, lastPTS, v.engine.call(engineGetReadyState))
	}
	// BGRA: red, give or take the encoding.
	if b, g, r := pixel[0], pixel[1], pixel[2]; r < 200 || g > 60 || b > 60 {
		t.Fatalf("frame pixel BGRA %v, want red", pixel)
	}
	if v.width != w || v.height != h {
		time.Sleep(100 * time.Millisecond) // (the size comes with an event)
	}
	t.Logf("%d frames, pixel %v, size %dx%d", frames, pixel, v.width, v.height)
}

// TestVideoSurface shows a video in a surface: the engine's swap chain
// becomes the content of its visual.
func TestVideoSurface(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 100, 100, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer procDestroyWindow.Call(hwnd)
	d, err := newDCDevice(hwnd)
	if err != nil {
		t.Fatal(err)
	}
	var r Renderer
	r.attach(d, nil)
	defer r.detach()
	track, samples := testTrack(t)
	v, err := r.NewVideo([]MediaTrack{track})
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.NewSurface()
	if err != nil {
		t.Fatal(err)
	}
	v.Enqueue(0, samples)
	v.SetPlayback(Playback{Time: 0, Rate: 1})
	layer := Layer{ID: 1, Bounds: image.Rect(0, 0, 80, 60), Video: v, Fit: FitContain}
	if err := s.Present(image.Rect(0, 0, 100, 100), []Layer{layer}); err != nil {
		t.Fatal(err)
	}
	mv := v.current().(*mfVideo)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if e, _ := mv.err.Load().(error); e != nil {
			t.Fatal(e)
		}
		mv.mu.Lock()
		shown := mv.content != nil
		mv.mu.Unlock()
		if shown {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mv.mu.Lock()
	shown, w, h := mv.content != nil, mv.width, mv.height
	mv.mu.Unlock()
	if !shown || w != 64 || h != 48 {
		t.Fatalf("swap chain shown %v, video %dx%d", shown, w, h)
	}
	// Presented again, the video moves; closed, it leaves the surface.
	layer.Bounds = image.Rect(10, 10, 74, 58)
	if err := s.Present(image.Rect(0, 0, 100, 100), []Layer{layer}); err != nil {
		t.Fatal(err)
	}
	v.Close()
	if err := s.Present(image.Rect(0, 0, 100, 100), []Layer{layer}); err != nil {
		t.Fatal(err)
	}
}
