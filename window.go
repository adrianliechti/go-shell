package shell

import (
	"bytes"
	"errors"
	imagepng "image/png"
	"math"
	"sync"
	"sync/atomic"
)

// ErrWindowClosed is returned by Window methods once the window is destroyed.
var ErrWindowClosed = errors.New("shell: window is closed")

// Window is an open window of the running app, returned by [NewWindow].
//
// Its methods wait for the native event loop, so like NewWindow they must be
// called while Run is active and never from the main goroutine. The callbacks
// for focus, page and console events run on worker goroutines. OnOpenURLs
// runs on the UI thread, so start a goroutine there to call Window methods.
type Window struct {
	native   uintptr
	ctl      windowControl
	closed   atomic.Bool
	external bool // opened with WindowOptions.External
}

// windowControl is the platform's side of a Window. Every method runs the
// native work on the main thread and returns when it is done.
type windowControl interface {
	show() error
	showInactive() error
	hide() error
	close() error
	visible() bool
	bounds() (Rect, error)
	setBounds(Rect) error
	setClickThrough(bool) error
	setInteractiveRegions([]Rect) error
	setOverlayIcon(png []byte, description string) error
	navigate(address string) error
	showStatus(s pageStatus) error
}

// Rect describes a rectangle in screen coordinates, measured in Windows
// pixels or macOS points. The origin is the top-left of the primary display.
// A window on a display to its left has a negative X.
type Rect struct {
	X, Y          int
	Width, Height int
}

// Both native bridges take signed 32-bit coordinates. Check the far edges
// before addition so even a very large Go int cannot wrap into a valid one.
func (r Rect) validate() error {
	if r.Width <= 0 || r.Height <= 0 {
		return errors.New("shell: a rectangle needs a positive width and height")
	}
	if r.Width > math.MaxInt32 || r.Height > math.MaxInt32 ||
		r.X < math.MinInt32 || r.X > math.MaxInt32-r.Width ||
		r.Y < math.MinInt32 || r.Y > math.MaxInt32-r.Height {
		return errors.New("shell: rectangle exceeds the native coordinate range")
	}
	return nil
}

// Insets are margins in the same units as Rect.
type Insets struct {
	Top, Right, Bottom, Left int
}

// NewWindow opens an additional window and returns its handle. The zero
// [WindowOptions] opens the app's start page with the defaults from [Run].
// If provided, the renderer is attached before the page loads. Use
// OnPageEvent to learn when loading finishes.
//
// Call NewWindow from a handler or worker goroutine while Run is active.
// It waits for the native window to open. On failure it returns a nil
// window and an error.
func NewWindow(opts WindowOptions) (*Window, error) {
	if !desktopSupported {
		return nil, errors.ErrUnsupported
	}
	if !running.Load() {
		return nil, errWindowNotRunning
	}
	if err := opts.validate(); err != nil {
		return nil, err
	}
	if err := opts.Renderer.claim(); err != nil {
		return nil, err
	}

	w := &Window{external: opts.External}
	if err := requestWindow(&windowHooks{WindowOptions: opts, window: w}, false); err != nil {
		opts.Renderer.detach()
		return nil, err
	}
	return w, nil
}

// attach is called once, by the platform, before the window opens for the app.
func (w *Window) attach(native uintptr, ctl windowControl) {
	w.native = native
	w.ctl = ctl
}

// The zero value has no native window and behaves like a closed handle.
func (w *Window) isClosed() bool {
	return w == nil || w.ctl == nil || w.closed.Load()
}

// Handle returns the HWND on Windows or the NSWindow pointer on macOS.
// It returns zero after the window closes.
// The handle is borrowed and valid only until the window closes. AppKit
// operations on this pointer must run on the main thread.
func (w *Window) Handle() uintptr {
	if w.isClosed() {
		return 0
	}
	return w.native
}

// Show makes the window visible, restores it if it was minimized and brings it
// to the front. A window opened with NoActivate is shown without taking the
// focus, like ShowInactive.
func (w *Window) Show() error {
	if w.isClosed() {
		return ErrWindowClosed
	}

	return w.ctl.show()
}

// ShowInactive makes the window visible without activating it: the app the user
// is working in keeps the keyboard focus. A window opened Hidden is shown for
// the first time this way too.
func (w *Window) ShowInactive() error {
	if w.isClosed() {
		return ErrWindowClosed
	}

	return w.ctl.showInactive()
}

// Hide takes the window off the screen without closing it. Show brings it back
// with its page and state intact.
func (w *Window) Hide() error {
	if w.isClosed() {
		return ErrWindowClosed
	}

	return w.ctl.hide()
}

// Close destroys the window even when HideOnClose is set. Closing a window
// that is already closed does nothing.
func (w *Window) Close() error {
	if w.isClosed() {
		return nil
	}

	// Another close may have won while this request was queued.
	err := w.ctl.close()
	if err == ErrWindowClosed {
		return nil
	}
	return err
}

// Visible reports whether the window is on screen. A minimized window is still
// visible.
func (w *Window) Visible() bool {
	return !w.isClosed() && w.ctl.visible()
}

// Bounds returns the outer rectangle, frame included. A minimized or
// maximized window reports the rectangle it returns to.
func (w *Window) Bounds() (Rect, error) {
	if w.isClosed() {
		return Rect{}, ErrWindowClosed
	}

	return w.ctl.bounds()
}

// SetBounds moves and sizes the window without showing or activating it, also
// while it is hidden. A minimized or maximized window keeps that state and
// changes the rectangle it returns to. SetBounds is not limited by
// WindowOptions.KeepInWorkArea, which only applies when the user moves the
// window.
func (w *Window) SetBounds(r Rect) error {
	if w.isClosed() {
		return ErrWindowClosed
	}

	if err := r.validate(); err != nil {
		return err
	}

	return w.ctl.setBounds(r)
}

// SetClickThrough makes the window pass mouse input to whatever is behind it,
// so a transparent overlay does not block the app under it. The interactive
// regions (SetInteractiveRegions) are the exception: the window takes the mouse
// there, so its buttons work. Without regions the whole window is click-through.
//
// The shell follows the pointer to switch between the two, which takes up to
// about 16 ms: a click in the very first moment after the pointer enters a
// region can still go to the window behind. The state never changes while a
// mouse button is held, so a drag that leaves a region carries on.
func (w *Window) SetClickThrough(on bool) error {
	if w.isClosed() {
		return ErrWindowClosed
	}

	return w.ctl.setClickThrough(on)
}

// SetInteractiveRegions sets the parts of a click-through window that still take
// the mouse, relative to the window's top-left corner. Use Windows pixels
// (CSS pixels times devicePixelRatio) or macOS points. They replace the earlier
// regions and apply whenever the window is click-through, now or later.
func (w *Window) SetInteractiveRegions(regions []Rect) error {
	if w.isClosed() {
		return ErrWindowClosed
	}

	for _, r := range regions {
		if err := r.validate(); err != nil {
			return err
		}
	}

	return w.ctl.setInteractiveRegions(append([]Rect(nil), regions...))
}

// SetOverlayIcon adds a PNG badge to the window's taskbar button on Windows
// or the app's Dock tile on macOS. The description is for screen readers.
// An empty PNG clears the badge. SkipTaskbar windows cannot set one. Windows
// may return an error until the button appears. On macOS the most recent
// badge wins and its window owns it until cleared, replaced or closed.
func (w *Window) SetOverlayIcon(png []byte, description string) error {
	if w.isClosed() {
		return ErrWindowClosed
	}

	if len(png) > 0 {
		if _, err := imagepng.DecodeConfig(bytes.NewReader(png)); err != nil {
			return errors.New("shell: the overlay icon must be a PNG")
		}
	}

	return w.ctl.setOverlayIcon(append([]byte(nil), png...), description)
}

var errNotExternal = errors.New("shell: the window was not opened with External")

// Navigate loads a web app into an External window: an http or https address
// without credentials. From then on the window stays on that origin; links to
// other origins open in the default browser. Call it again to load another
// address, for another origin too.
func (w *Window) Navigate(address string) error {
	if w.isClosed() {
		return ErrWindowClosed
	}

	if !w.external {
		return errNotExternal
	}

	u, err := validateExternalURL(address)
	if err != nil {
		return err
	}

	return w.ctl.navigate(u.String())
}

// ShowLoading shows the loading page of an External window again, with a label
// for screen readers, for example while the web app restarts.
func (w *Window) ShowLoading(label string) error {
	return w.showStatus(pageStatus{heading: label})
}

// ShowError replaces the page of an External window with an error: a heading
// and a message, in the system theme. Use it when the web app
// cannot start.
func (w *Window) ShowError(heading, message string) error {
	return w.showStatus(pageStatus{heading: heading, message: message, failed: true})
}

func (w *Window) showStatus(s pageStatus) error {
	if w.isClosed() {
		return ErrWindowClosed
	}

	if !w.external {
		return errNotExternal
	}

	return w.ctl.showStatus(s)
}

// markClosed is called when the native window is gone.
func (w *Window) markClosed() {
	w.closed.Store(true)
}

// callbacks runs functions one at a time and in the order they were posted, on
// a goroutine of their own, so the event loop never waits for the app.
type callbacks struct {
	mu     sync.Mutex
	queue  []func()
	active bool
}

func (c *callbacks) post(fn func()) {
	c.mu.Lock()
	c.queue = append(c.queue, fn)
	start := !c.active
	c.active = true
	c.mu.Unlock()

	if start {
		go c.drain()
	}
}

func (c *callbacks) drain() {
	for {
		c.mu.Lock()

		if len(c.queue) == 0 {
			c.active = false
			c.mu.Unlock()
			return
		}

		fn := c.queue[0]
		c.queue[0] = nil // release captured values even when the queue stays idle
		c.queue = c.queue[1:]
		c.mu.Unlock()

		fn()
	}
}
