package shell

import (
	"errors"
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
	native uintptr
	ctl    windowControl
	closed atomic.Bool
}

// windowControl is the platform's side of a Window. Every method runs the
// native work on the main thread and returns when it is done.
type windowControl interface {
	show() error
	hide() error
	close() error
	visible() bool
	bounds() (Rect, error)
	setBounds(Rect) error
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
// to the front.
func (w *Window) Show() error {
	if w.closed.Load() {
		return ErrWindowClosed
	}

	return w.ctl.show()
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
		c.queue = c.queue[1:]
		c.mu.Unlock()

		fn()
	}
}
