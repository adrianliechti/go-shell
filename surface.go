package shell

import (
	"errors"
	"fmt"
	"image"
	"sync"
)

// Renderer connects native drawing surfaces to one window: the initial
// window of Run (Options.Renderer) or one that NewWindow opens
// (WindowOptions.Renderer). Pass a pointer to a zero value. It serves one
// open window at a time; once that window closes, it can serve another.
// Methods are safe to call from any goroutine. A Renderer must not be
// copied after first use.
type Renderer struct {
	mu       sync.Mutex
	device   renderDevice
	setupErr error
	surfaces map[*Surface]struct{}
	videos   map[*Video]struct{}
	claimed  bool // a window has it, or is opening with it
}

// Surface is a clipped group of image and video layers above the web
// view. Input still goes to the web view. Later surfaces appear above
// earlier ones.
type Surface struct {
	renderer *Renderer
	backend  surfaceBackend
	images   map[uint64]retainedImage
}

// Layer places one premultiplied RGBA image in a surface, or a video's
// frames (Video).
type Layer struct {
	// ID identifies the retained image within this surface.
	ID uint64
	// Bounds is the destination relative to the surface's top left, in
	// device pixels. The image is scaled to fit this rectangle.
	Bounds image.Rectangle
	// Size is the source image size. Zero defaults to Bounds.Size().
	Size image.Point
	// Updates replace pixels in order. Each image's Rect is its position
	// in the source bitmap. A new or resized image needs a full first
	// update starting at (0,0). Omit Updates to reuse the previous pixels.
	Updates []*image.RGBA
	// Video, when set, shows the video's current frame in Bounds, fitted
	// by Fit, instead of an image (no Size or Updates). A video shows in
	// one layer of one surface at a time.
	Video *Video
	Fit   VideoFit
}

type renderDevice interface {
	newSurface() (surfaceBackend, error)
	// newVideo makes a video's backend; lock is the renderer's, for its
	// later work on the device.
	newVideo(tracks []MediaTrack, lock sync.Locker) (videoBackend, error)
	close()
}

type surfaceBackend interface {
	newImage(image.Point) (surfaceImage, error)
	present(image.Rectangle, []layerPlacement) error
	close()
}

type surfaceImage interface {
	update([]*image.RGBA) error
	close()
}

type retainedImage struct {
	size   image.Point
	pixels surfaceImage
}

// A placement shows pixels, or a video's frames.
type layerPlacement struct {
	bounds image.Rectangle
	pixels surfaceImage
	video  videoBackend
	fit    VideoFit
}

var errNoRenderer = errors.New("shell: native renderer unavailable")

// ErrSurfaceClosed is returned by Present after the surface or its window closes.
var ErrSurfaceClosed = errors.New("shell: surface closed")

var errRendererInUse = errors.New("shell: the renderer belongs to another window")

// claim reserves r for a window that is opening. Both claim and detach
// accept nil for windows without native surfaces.
func (r *Renderer) claim() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.claimed {
		return errRendererInUse
	}
	r.claimed = true
	return nil
}

func (r *Renderer) attach(d renderDevice, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setupErr = err
	if err != nil {
		return
	}
	r.device = d
	r.surfaces = make(map[*Surface]struct{})
}

func (r *Renderer) detach() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for s := range r.surfaces {
		s.close()
	}
	for v := range r.videos {
		v.close()
	}
	r.setupErr = nil
	r.claimed = false
	if r.device != nil {
		r.device.close()
		r.device = nil
	}
}

// NewSurface creates a transparent surface. It returns an error before
// the window opens, after it closes, or if native setup failed.
func (r *Renderer) NewSurface() (*Surface, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.setupErr != nil {
		return nil, r.setupErr
	}
	if r.device == nil {
		return nil, errNoRenderer
	}
	b, err := r.device.newSurface()
	if err != nil {
		return nil, err
	}
	s := &Surface{renderer: r, backend: b, images: make(map[uint64]retainedImage)}
	r.surfaces[s] = struct{}{}
	return s, nil
}

// Present draws the complete layer list from back to front. Bounds is
// the clip rectangle in device pixels from the web view's top left.
// Empty bounds hide the surface. Omitted IDs release their images.
// Update data is borrowed only until Present returns. A backend error
// closes the surface because the retained images may be incomplete.
func (s *Surface) Present(bounds image.Rectangle, layers []Layer) error {
	s.renderer.mu.Lock()
	defer s.renderer.mu.Unlock()
	if s.backend == nil {
		return ErrSurfaceClosed
	}
	if !validRect(bounds) {
		return errors.New("shell: invalid surface bounds")
	}
	next := make(map[uint64]retainedImage, len(layers))
	ids := make(map[uint64]bool, len(layers))
	videos := make(map[*Video]bool)
	for _, l := range layers {
		if ids[l.ID] {
			return fmt.Errorf("shell: duplicate layer %d", l.ID)
		}
		ids[l.ID] = true
		if l.Video != nil {
			if l.Size != (image.Point{}) || len(l.Updates) > 0 || !validRect(l.Bounds) || l.Bounds.Empty() {
				return fmt.Errorf("shell: invalid video layer %d", l.ID)
			}
			if l.Video.renderer != s.renderer || videos[l.Video] {
				return fmt.Errorf("shell: video layer %d shows a video of another renderer, or one shown twice", l.ID)
			}
			if l.Fit < FitContain || l.Fit > FitFill {
				return fmt.Errorf("shell: invalid video layer %d fit", l.ID)
			}
			videos[l.Video] = true
			continue
		}
		size := l.Size
		if size == (image.Point{}) {
			size = l.Bounds.Size()
		}
		img := s.images[l.ID]
		if img.size != size {
			img = retainedImage{size: size}
		}
		full := image.Rectangle{Max: size}
		if !validRect(l.Bounds) || l.Bounds.Empty() || !validRect(full) || full.Empty() {
			return fmt.Errorf("shell: invalid layer %d bounds", l.ID)
		}
		for _, p := range l.Updates {
			if !validPatch(p, full) {
				return fmt.Errorf("shell: invalid layer %d patch", l.ID)
			}
		}
		if img.pixels == nil && (len(l.Updates) == 0 || l.Updates[0].Rect != full) {
			return fmt.Errorf("shell: layer %d requires a full image", l.ID)
		}
		next[l.ID] = img
	}

	for id, old := range s.images {
		if next[id].pixels == nil {
			old.pixels.close()
		}
	}
	s.images = next
	order := make([]layerPlacement, 0, len(layers))
	for _, l := range layers {
		if l.Video != nil {
			// (a closed video shows nothing)
			if b := l.Video.current(); b != nil {
				order = append(order, layerPlacement{bounds: l.Bounds, video: b, fit: l.Fit})
			}
			continue
		}
		img := next[l.ID]
		if img.pixels == nil {
			pixels, err := s.backend.newImage(img.size)
			if err != nil {
				s.close()
				return err
			}
			img.pixels = pixels
			next[l.ID] = img
		}
		if len(l.Updates) > 0 {
			if err := img.pixels.update(l.Updates); err != nil {
				s.close()
				return err
			}
		}
		order = append(order, layerPlacement{bounds: l.Bounds, pixels: img.pixels})
	}
	if err := s.backend.present(bounds, order); err != nil {
		s.close()
		return err
	}
	return nil
}

// Check the last addressed row without overflowing a multiplication.
// A subimage can have padding between rows but none after the final row.
func validPatch(p *image.RGBA, full image.Rectangle) bool {
	if p == nil || p.Rect.Empty() || !p.Rect.In(full) {
		return false
	}
	row := 4 * p.Rect.Dx()
	return p.Stride >= row && p.Stride <= 1<<31-1 && len(p.Pix) >= row &&
		p.Rect.Dy()-1 <= (len(p.Pix)-row)/p.Stride
}

// Both native APIs use 32-bit coordinates. Check before subtracting or
// computing byte counts so malformed rectangles cannot wrap in native code.
func validRect(r image.Rectangle) bool {
	const limit = 1<<29 - 1
	return r.Min.X >= -limit && r.Min.Y >= -limit && r.Max.X <= limit && r.Max.Y <= limit &&
		r.Min.X <= r.Max.X && r.Min.Y <= r.Max.Y
}

// Close removes the surface and releases its images. It is idempotent.
// Run also closes any remaining surfaces on window teardown.
func (s *Surface) Close() {
	s.renderer.mu.Lock()
	defer s.renderer.mu.Unlock()
	s.close()
}

func (s *Surface) close() {
	if s.backend == nil {
		return
	}
	delete(s.renderer.surfaces, s)
	for _, img := range s.images {
		if img.pixels != nil {
			img.pixels.close()
		}
	}
	s.images = nil
	s.backend.close()
	s.backend = nil
}
