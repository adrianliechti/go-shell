//go:build windows

package shell

import (
	"errors"
	"fmt"
)

// Resolve the HWND on the owning thread. This keeps a closed handle from
// retaining the web view or accidentally targeting a recycled HWND.
type winControl struct{ window *Window }

func (c winControl) do(fn func(*shellWindow) error) error {
	return runOnMain(func() error {
		sw := lookupShellWindow(c.window.native)
		if sw == nil || sw.closed || sw.hooks == nil || sw.hooks.window != c.window {
			return ErrWindowClosed
		}
		return fn(sw)
	})
}

func (c winControl) show() error {
	return c.do(func(sw *shellWindow) error {
		sw.bringToFront()
		return nil
	})
}

func (c winControl) showInactive() error {
	return c.do(func(sw *shellWindow) error {
		sw.present(false)
		return nil
	})
}

func (c winControl) hide() error {
	return c.do(func(sw *shellWindow) error {
		procShowWindow.Call(sw.hwnd, swHide)
		return nil
	})
}

func (c winControl) close() error {
	return c.do(func(sw *shellWindow) error {
		sw.close()
		return nil
	})
}

func (c winControl) visible() bool {
	var visible bool
	_ = c.do(func(sw *shellWindow) error {
		v, _, _ := procIsWindowVisible.Call(sw.hwnd)
		visible = v != 0
		return nil
	})
	return visible
}

func (c winControl) bounds() (Rect, error) {
	var bounds Rect
	err := c.do(func(sw *shellWindow) error {
		r, ok := restoredRect(sw.hwnd)
		if !ok {
			return errors.New("shell: cannot read the window's bounds")
		}
		bounds = Rect{X: int(r.Left), Y: int(r.Top), Width: int(r.Right - r.Left), Height: int(r.Bottom - r.Top)}
		return nil
	})
	return bounds, err
}

func (c winControl) setBounds(b Rect) error {
	return c.do(func(sw *shellWindow) error {
		r := rect{Left: int32(b.X), Top: int32(b.Y), Right: int32(b.X + b.Width), Bottom: int32(b.Y + b.Height)}

		// A window in another state moves through its placement, which does
		// not change that state.
		if isIconic(sw.hwnd) || isZoomed(sw.hwnd) {
			if !setRestoredRect(sw.hwnd, r) {
				return errors.New("shell: cannot set the window's bounds")
			}

			return nil
		}

		if ok, _, err := procSetWindowPos.Call(sw.hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(b.Width), uintptr(b.Height), swpNoZOrder|swpNoActivate); ok == 0 {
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
