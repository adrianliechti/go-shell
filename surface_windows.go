package shell

import (
	"fmt"
	"image"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	createD3D            = windows.NewLazySystemDLL("d3d11.dll").NewProc("D3D11CreateDevice")
	createDComp          = windows.NewLazySystemDLL("dcomp.dll").NewProc("DCompositionCreateDevice")
	iidDXGIDevice        = comGUID{0x54ec77fa, 0x1377, 0x44e6, [8]byte{0x8c, 0x32, 0x88, 0xfd, 0x5f, 0x44, 0xc8, 0x4c}}
	iidCompositionDevice = comGUID{0xc37ea93a, 0xe7aa, 0x450d, [8]byte{0xb1, 0x6f, 0x97, 0x46, 0xcb, 0x04, 0x07, 0xf3}}
	iidDXGISurface       = comGUID{0xcafcb56c, 0x6ac3, 0x4889, [8]byte{0xbf, 0x47, 0x9e, 0x23, 0xbb, 0xd2, 0x60, 0xec}}
	iidTexture2D         = comGUID{0x6f15aaf2, 0xd208, 0x4e89, [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
)

// Vtable slots from dcomp.h and d3d11.h. Use the matrix/rectangle overloads
// of SetTransform and SetClip so the arguments are pointers on both ABIs.
const (
	dcCommit                 = 3
	dcCreateTargetForHwnd    = 6
	dcCreateVisual           = 7
	dcCreateSurface          = 8
	targetSetRoot            = 3
	visualTransform          = 8
	visualClip               = 14
	visualSetContent         = 15
	visualAdd                = 16
	visualRemove             = 17
	visualRemoveAll          = 18
	surfaceBeginDraw         = 3
	surfaceEndDraw           = 4
	contextUpdateSubresource = 48
)

// Renderer.mu serializes all immediate-context access and commits, including
// BeginDraw/EndDraw pairs across different surfaces on the same device.
type dcDevice struct {
	context, device, target, root *comObject
}

type dcSurface struct {
	d        *dcDevice
	root     *comObject
	children []dcChild
}

// DirectComposition can reuse the address of a released visual immediately
// when a layer is resized. Keep the Go owner in the comparison so a new
// visual at the same address still replaces its predecessor in the tree.
type dcChild struct {
	visual *comObject
	owner  any // *dcImage or *mfVideo
}

type dcImage struct {
	d               *dcDevice
	surface, visual *comObject
	size            image.Point
}

func checkGraphics(hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("shell: DirectComposition error %#08x", uint32(hr))
	}
	return nil
}

func newDCDevice(hwnd uintptr) (*dcDevice, error) {
	if err := createD3D.Find(); err != nil {
		return nil, err
	}
	if err := createDComp.Find(); err != nil {
		return nil, err
	}
	d := new(dcDevice)
	if err := d.init(hwnd); err != nil {
		d.close()
		return nil, err
	}
	return d, nil
}

func (d *dcDevice) init(hwnd uintptr) error {
	const (
		hardware    = 1
		warp        = 5
		bgraSupport = 0x20
		sdkVersion  = 7
	)
	var gpu *comObject
	for _, driver := range []uintptr{hardware, warp} {
		hr, _, _ := createD3D.Call(0, driver, 0, bgraSupport, 0, 0, sdkVersion, uintptr(unsafe.Pointer(&gpu)), 0, uintptr(unsafe.Pointer(&d.context)))
		if int32(hr) >= 0 {
			break
		}
		if driver == warp {
			return checkGraphics(hr)
		}
	}
	defer gpu.call(comRelease)
	var dxgi *comObject
	if err := checkGraphics(gpu.call(0, uintptr(unsafe.Pointer(&iidDXGIDevice)), uintptr(unsafe.Pointer(&dxgi)))); err != nil {
		return err
	}
	defer dxgi.call(comRelease)
	hr, _, _ := createDComp.Call(uintptr(unsafe.Pointer(dxgi)), uintptr(unsafe.Pointer(&iidCompositionDevice)), uintptr(unsafe.Pointer(&d.device)))
	if err := checkGraphics(hr); err != nil {
		return err
	}

	// Topmost places the visual tree above the WebView2 child HWND. No
	// additional input window is created.
	if err := checkGraphics(d.device.call(dcCreateTargetForHwnd, hwnd, 1, uintptr(unsafe.Pointer(&d.target)))); err != nil {
		return err
	}
	if err := checkGraphics(d.device.call(dcCreateVisual, uintptr(unsafe.Pointer(&d.root)))); err != nil {
		return err
	}
	return checkGraphics(d.target.call(targetSetRoot, uintptr(unsafe.Pointer(d.root))))
}

func (d *dcDevice) close() {
	for _, o := range []*comObject{d.root, d.target, d.device, d.context} {
		if o != nil {
			o.call(comRelease)
		}
	}
}

func (d *dcDevice) newSurface() (surfaceBackend, error) {
	s := &dcSurface{d: d}
	if err := checkGraphics(d.device.call(dcCreateVisual, uintptr(unsafe.Pointer(&s.root)))); err != nil {
		return nil, err
	}
	// FALSE with a null reference inserts above all existing siblings.
	if err := checkGraphics(d.root.call(visualAdd, uintptr(unsafe.Pointer(s.root)), 0, 0)); err != nil {
		s.root.call(comRelease)
		return nil, err
	}
	return s, nil
}

func (s *dcSurface) close() {
	s.d.root.call(visualRemove, uintptr(unsafe.Pointer(s.root)))
	s.root.call(comRelease)
	s.d.device.call(dcCommit)
}

func (s *dcSurface) newImage(size image.Point) (surfaceImage, error) {
	const rgba8Unorm, premultiplied = 28, 1
	p := &dcImage{d: s.d, size: size}
	if err := checkGraphics(s.d.device.call(dcCreateSurface, uintptr(size.X), uintptr(size.Y), rgba8Unorm, premultiplied, uintptr(unsafe.Pointer(&p.surface)))); err != nil {
		return nil, err
	}
	if err := checkGraphics(s.d.device.call(dcCreateVisual, uintptr(unsafe.Pointer(&p.visual)))); err != nil {
		p.surface.call(comRelease)
		return nil, err
	}
	if err := checkGraphics(p.visual.call(visualSetContent, uintptr(unsafe.Pointer(p.surface)))); err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

func (p *dcImage) close() {
	p.visual.call(comRelease)
	p.surface.call(comRelease)
}

func (p *dcImage) update(patches []*image.RGBA) error {
	for _, patch := range patches {
		r := patch.Rect
		area := rect{int32(r.Min.X), int32(r.Min.Y), int32(r.Max.X), int32(r.Max.Y)}
		var offset point
		var dst *comObject
		if err := checkGraphics(p.surface.call(surfaceBeginDraw, uintptr(unsafe.Pointer(&area)), uintptr(unsafe.Pointer(&iidDXGISurface)), uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&offset)))); err != nil {
			return err
		}
		var texture *comObject
		err := checkGraphics(dst.call(0, uintptr(unsafe.Pointer(&iidTexture2D)), uintptr(unsafe.Pointer(&texture))))
		if err == nil {
			// DirectComposition may atlas the update at a different origin.
			x, y := uint32(offset.X), uint32(offset.Y)
			box := [6]uint32{x, y, 0, x + uint32(r.Dx()), y + uint32(r.Dy()), 1}
			p.d.context.call(contextUpdateSubresource, uintptr(unsafe.Pointer(texture)), 0, uintptr(unsafe.Pointer(&box)), uintptr(unsafe.Pointer(&patch.Pix[0])), uintptr(patch.Stride), 0)
			texture.call(comRelease)
		}
		dst.call(comRelease)
		end := checkGraphics(p.surface.call(surfaceEndDraw))
		if err != nil {
			return err
		}
		if end != nil {
			return end
		}
	}
	return nil
}

func (s *dcSurface) present(bounds image.Rectangle, order []layerPlacement) error {
	if bounds.Empty() {
		order = nil
	}
	clip := [4]float32{float32(bounds.Min.X), float32(bounds.Min.Y), float32(bounds.Max.X), float32(bounds.Max.Y)}
	if err := checkGraphics(s.root.call(visualClip, uintptr(unsafe.Pointer(&clip)))); err != nil {
		return err
	}
	children := make([]dcChild, 0, len(order))
	for _, l := range order {
		if l.video != nil {
			if v := l.video.(*mfVideo).place(s.root, l.bounds.Add(bounds.Min), l.fit); v != nil {
				children = append(children, dcChild{v, l.video})
			}
			continue
		}
		p := l.pixels.(*dcImage)
		children = append(children, dcChild{p.visual, p})
		r := l.bounds.Add(bounds.Min)
		matrix := [6]float32{float32(r.Dx()) / float32(p.size.X), 0, 0, float32(r.Dy()) / float32(p.size.Y), float32(r.Min.X), float32(r.Min.Y)}
		if err := checkGraphics(p.visual.call(visualTransform, uintptr(unsafe.Pointer(&matrix)))); err != nil {
			return err
		}
	}
	if !slices.Equal(s.children, children) {
		if err := checkGraphics(s.root.call(visualRemoveAll)); err != nil {
			return err
		}
		for _, child := range children {
			if err := checkGraphics(s.root.call(visualAdd, uintptr(unsafe.Pointer(child.visual)), 0, 0)); err != nil {
				return err
			}
		}
		s.children = children
	}
	return checkGraphics(s.d.device.call(dcCommit))
}
