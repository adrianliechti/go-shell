//go:build windows

package shell

import (
	"errors"
	"fmt"
)

const windowHandles = true

// winControl is the Windows side of a Window.
type winControl struct {
	sw *shellWindow
}

func (c winControl) show() error {
	return runOnMain(func() error {
		if c.sw.closed {
			return ErrWindowClosed
		}

		c.sw.bringToFront()
		return nil
	})
}

func (c winControl) showInactive() error {
	return runOnMain(func() error {
		if c.sw.closed {
			return ErrWindowClosed
		}

		c.sw.present(false)
		return nil
	})
}

func (c winControl) hide() error {
	return runOnMain(func() error {
		if c.sw.closed {
			return ErrWindowClosed
		}

		procShowWindow.Call(c.sw.hwnd, swHide)
		return nil
	})
}

func (c winControl) close() error {
	return runOnMain(func() error {
		c.sw.close()
		return nil
	})
}

// visible asks Windows directly: IsWindowVisible is safe from any thread.
func (c winControl) visible() bool {
	if !isWindow(c.sw.hwnd) {
		return false
	}

	v, _, _ := procIsWindowVisible.Call(c.sw.hwnd)
	return v != 0
}

// bounds asks Windows directly, like visible.
func (c winControl) bounds() (Rect, error) {
	if !isWindow(c.sw.hwnd) {
		return Rect{}, ErrWindowClosed
	}

	r, ok := restoredRect(c.sw.hwnd)
	if !ok {
		return Rect{}, errors.New("shell: cannot read the window's bounds")
	}

	return Rect{X: int(r.Left), Y: int(r.Top), Width: int(r.Right - r.Left), Height: int(r.Bottom - r.Top)}, nil
}

func (c winControl) setBounds(b Rect) error {
	return runOnMain(func() error {
		if c.sw.closed {
			return ErrWindowClosed
		}

		r := rect{Left: int32(b.X), Top: int32(b.Y), Right: int32(b.X + b.Width), Bottom: int32(b.Y + b.Height)}

		// A window in another state moves through its placement, which does
		// not change that state.
		if isIconic(c.sw.hwnd) || isZoomed(c.sw.hwnd) {
			if !setRestoredRect(c.sw.hwnd, r) {
				return errors.New("shell: cannot set the window's bounds")
			}

			return nil
		}

		if ok, _, err := procSetWindowPos.Call(c.sw.hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(b.Width), uintptr(b.Height), swpNoZOrder|swpNoActivate); ok == 0 {
			return fmt.Errorf("shell: cannot set the window's bounds: %w", err)
		}

		return nil
	})
}

// runOnMain runs fn on the main thread and returns its result. It returns
// errWindowNotRunning when the app stops first.
func runOnMain(fn func() error) error {
	result := make(chan error, 1)

	queued := dispatchTask(task{
		run:    func() { result <- fn() },
		cancel: func() { result <- errWindowNotRunning },
	})

	if !queued {
		return errWindowNotRunning
	}

	return <-result
}
