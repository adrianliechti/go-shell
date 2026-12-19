package shell

import (
	"image"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Exercise the real COM interfaces on a hidden window. In particular, a
// cross-build cannot validate the vtable slots or the BeginDraw interface.
func TestDirectCompositionSurface(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, err := windows.UTF16PtrFromString("STATIC")
	if err != nil {
		t.Fatal(err)
	}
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
	s, err := r.NewSurface()
	if err != nil {
		t.Fatal(err)
	}
	p := image.NewRGBA(image.Rect(0, 0, 25, 18))
	l := Layer{Bounds: image.Rect(-3, 0, 47, 36), Size: p.Rect.Size(), Updates: []*image.RGBA{p}}
	bounds := image.Rect(10, 10, 80, 70)
	if err := s.Present(bounds, []Layer{l}); err != nil {
		t.Fatal(err)
	}
	l.Updates = []*image.RGBA{p.SubImage(image.Rect(2, 3, 18, 10)).(*image.RGBA)}
	if err := s.Present(bounds, []Layer{l}); err != nil {
		t.Fatal(err)
	}
	l.Updates = nil
	if err := s.Present(image.Rectangle{}, []Layer{l}); err != nil {
		t.Fatal(err)
	}
}
