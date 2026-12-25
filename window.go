package shell

import (
	"bytes"
	"errors"
	imagepng "image/png"
	"sync"
	"sync/atomic"
)

// ErrWindowClosed is returned by Window methods once the window is destroyed.
var ErrWindowClosed = errors.New("shell: window is closed")

// Window is an open window of the running app, returned by CreateWindow.
//
// Its methods wait for the native event loop, so like NewWindow they must be
// called while Run is active and never from the main goroutine. The callbacks
// in WindowOptions run on a goroutine of their own, where calling them is fine.
//
// Window handles are available on Windows. Elsewhere CreateWindow returns
// errors.ErrUnsupported.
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

// Rect is a rectangle in screen pixels: the unit Windows positions windows in,
// with the origin at the top-left of the primary display, so a window on a
// display left of it has a negative X. It is not scaled by the display's DPI.
type Rect struct {
	X, Y          int
	Width, Height int
}

// Insets are margins in screen pixels.
type Insets struct {
	Top, Right, Bottom, Left int
}

// CreateWindow opens another window of the running app, like OpenWindow, and
// returns a handle to it. It returns when the native window opens.
func CreateWindow(opts WindowOptions) (*Window, error) {
	if !windowHandles {
		return nil, errors.ErrUnsupported
	}

	w := new(Window)

	if err := openWindowWithOptions(opts, w); err != nil {
		return nil, err
	}

	return w, nil
}

// attach is called once, by the platform, before the window opens for the app.
func (w *Window) attach(native uintptr, ctl windowControl) {
	w.native = native
	w.ctl = ctl
}

// Handle is the native window: the HWND on Windows. It stays the same for the
// life of the window and is only valid until the window closes.
func (w *Window) Handle() uintptr {
	return w.native
}

// Show makes the window visible, restores it if it was minimized and brings it
// to the front. A window opened with NoActivate is shown without taking the
// focus, like ShowInactive.
func (w *Window) Show() error {
	if w.closed.Load() {
		return ErrWindowClosed
	}

	return w.ctl.show()
}

// ShowInactive makes the window visible without activating it: the app the user
// is working in keeps the keyboard focus. A window opened Hidden is shown for
// the first time this way too.
func (w *Window) ShowInactive() error {
	if w.closed.Load() {
		return ErrWindowClosed
	}

	return w.ctl.showInactive()
}

// Hide takes the window off the screen without closing it. Show brings it back
// with its page and state intact.
func (w *Window) Hide() error {
	if w.closed.Load() {
		return ErrWindowClosed
	}

	return w.ctl.hide()
}

// Close destroys the window even when HideOnClose is set. Closing a window
// that is already closed does nothing.
func (w *Window) Close() error {
	if w.closed.Load() {
		return nil
	}

	return w.ctl.close()
}

// Visible reports whether the window is on screen. A minimized window is still
// visible.
func (w *Window) Visible() bool {
	return !w.closed.Load() && w.ctl.visible()
}

// Bounds is the window's outer rectangle, frame included, as Windows reports
// it. A minimized or maximized window reports the rectangle it returns to.
func (w *Window) Bounds() (Rect, error) {
	if w.closed.Load() {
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
	if w.closed.Load() {
		return ErrWindowClosed
	}

	if r.Width <= 0 || r.Height <= 0 {
		return errors.New("shell: bounds need a positive width and height")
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
	if w.closed.Load() {
		return ErrWindowClosed
	}

	return w.ctl.setClickThrough(on)
}

// SetInteractiveRegions sets the parts of a click-through window that still take
// the mouse, in pixels of the window: its top-left corner is 0,0, and a page's
// CSS pixels count as devicePixelRatio pixels each. They replace the earlier
// regions and apply whenever the window is click-through, now or later.
func (w *Window) SetInteractiveRegions(regions []Rect) error {
	if w.closed.Load() {
		return ErrWindowClosed
	}

	for _, r := range regions {
		if r.Width <= 0 || r.Height <= 0 {
			return errors.New("shell: an interactive region needs a positive width and height")
		}
	}

	return w.ctl.setInteractiveRegions(append([]Rect(nil), regions...))
}

// SetOverlayIcon puts a small badge, a PNG, over the window's taskbar button,
// for a count, an alert or a state. The description is what a screen reader
// announces. An empty png removes the badge. The window needs a taskbar button:
// not one opened with SkipTaskbar, and not before the taskbar has seen it, in
// which case the error says so. Windows only.
func (w *Window) SetOverlayIcon(png []byte, description string) error {
	if w.closed.Load() {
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
	if w.closed.Load() {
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
// and a message, in the colors of the Windows theme. Use it when the web app
// cannot start.
func (w *Window) ShowError(heading, message string) error {
	return w.showStatus(pageStatus{heading: heading, message: message, failed: true})
}

func (w *Window) showStatus(s pageStatus) error {
	if w.closed.Load() {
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
