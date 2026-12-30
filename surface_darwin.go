package shell

/*
#cgo LDFLAGS: -framework QuartzCore -framework IOSurface -framework Accelerate
#include "surface_darwin.h"
*/
import "C"

import (
	"errors"
	"image"
	"runtime/cgo"
	"unsafe"
)

// shellAttachWindow installs the renderer and runs native setup before
// navigation. shellWindowClosed detaches the renderer.
//
//export shellAttachWindow
func shellAttachWindow(ctx, window C.uintptr_t, webView unsafe.Pointer) {
	hooks := cgo.Handle(ctx).Value().(*windowHooks)
	if r := hooks.Renderer; r != nil {
		r.attach(&caDevice{C.ShellOverlayCreate(webView)}, nil)
	}
	hooks.created(uintptr(window))
}

type caDevice struct{ overlay unsafe.Pointer }
type caSurface struct{ surface unsafe.Pointer }
type caImage struct {
	size   image.Point
	buffer unsafe.Pointer
}

func (d *caDevice) newSurface() (surfaceBackend, error) {
	return &caSurface{C.ShellSurfaceCreate(d.overlay)}, nil
}

func (d *caDevice) close()  { C.ShellOverlayRelease(d.overlay) }
func (s *caSurface) close() { C.ShellSurfaceRelease(s.surface) }

func (s *caSurface) newImage(size image.Point) (surfaceImage, error) {
	return &caImage{size: size}, nil
}

func caRect(r image.Rectangle) C.ShellRect {
	return C.ShellRect{C.int(r.Min.X), C.int(r.Min.Y), C.int(r.Dx()), C.int(r.Dy())}
}

func (s *caSurface) present(bounds image.Rectangle, order []layerPlacement) error {
	items := make([]C.ShellItem, len(order))
	for i, l := range order {
		items[i].bounds = caRect(l.bounds)
		if l.video != nil {
			items[i].video, items[i].fit = l.video.(*caVideo).video, C.int(l.fit)
		} else {
			items[i].buffer = l.pixels.(*caImage).buffer
		}
	}
	C.ShellSurfacePresent(s.surface, caRect(bounds), unsafe.SliceData(items), C.int(len(items)))
	return nil
}

func (p *caImage) update(patches []*image.RGBA) error {
	// Core Animation may still be displaying the previous IOSurface.
	// Start from its pixels only when the first patch is partial.
	var previous unsafe.Pointer
	if patches[0].Rect.Size() != p.size {
		previous = p.buffer
	}
	buffer := C.ShellBufferCreate(C.int(p.size.X), C.int(p.size.Y), previous)
	if buffer == nil {
		return errors.New("shell: could not allocate IOSurface")
	}
	p.close()
	p.buffer = buffer
	defer C.ShellBufferFinish(buffer)
	for _, patch := range patches {
		if C.ShellBufferWrite(buffer, caRect(patch.Rect), (*C.uint8_t)(&patch.Pix[0]), C.int(patch.Stride)) == 0 {
			return errors.New("shell: could not write IOSurface")
		}
	}
	return nil
}

func (p *caImage) close() {
	if p.buffer != nil {
		C.ShellBufferRelease(p.buffer)
		p.buffer = nil
	}
}
