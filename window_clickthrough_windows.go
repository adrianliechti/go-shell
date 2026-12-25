//go:build windows

package shell

// Click-through, as the shell does it for a floating window.
//
// A window that is layered and transparent (WS_EX_LAYERED | WS_EX_TRANSPARENT)
// is skipped by the mouse's hit test, also for windows of other processes, which
// WM_NCHITTEST's HTTRANSPARENT cannot do. But such a window gets no mouse
// messages either, so it cannot tell that the pointer has reached one of its
// buttons. A timer therefore follows the pointer and switches WS_EX_TRANSPARENT
// off while it is over an interactive region and on again when it leaves.

var (
	procSetTimer                   = user32.NewProc("SetTimer")
	procKillTimer                  = user32.NewProc("KillTimer")
	procSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	procGetAsyncKeyState           = user32.NewProc("GetAsyncKeyState")
)

const (
	wsExLayered     = 0x00080000
	wsExTransparent = 0x00000020
	lwaAlpha        = 0x2
	wmTimer         = 0x0113
	wmShowWindow    = 0x0018

	clickThroughTimerID = 0x5C71
	clickThroughTick    = 16 // milliseconds; Windows rounds timers up to its own resolution

	vkLButton = 0x01
	vkRButton = 0x02
	vkMButton = 0x04
)

// clickThroughWanted reports whether a click-through window should pass the
// mouse through right now. regions are in window pixels, bounds is the window
// on screen. While a button is down nothing changes: a gesture that started in
// a region must not lose its window halfway, and one that started outside it
// belongs to the window behind.
func clickThroughWanted(cursor point, bounds rect, regions []rect, buttonDown, passing bool) bool {
	if buttonDown {
		return passing
	}

	x, y := cursor.X-bounds.Left, cursor.Y-bounds.Top

	for _, r := range regions {
		if x >= r.Left && x < r.Right && y >= r.Top && y < r.Bottom {
			return false
		}
	}

	return true
}

func mouseButtonDown() bool {
	for _, vk := range []uintptr{vkLButton, vkRButton, vkMButton} {
		// The high bit is set while the key is down.
		if state, _, _ := procGetAsyncKeyState.Call(vk); state&0x8000 != 0 {
			return true
		}
	}

	return false
}

// setClickThrough switches click-through on or off. Main thread only.
func (sw *shellWindow) setClickThrough(on bool) {
	if on == sw.clickThrough {
		return
	}

	sw.clickThrough = on

	if on {
		ex := windowLongPtr(sw.hwnd, gwlExStyle)
		if ex&wsExLayered == 0 {
			sw.addedLayered = true
			procSetWindowLongPtr.Call(sw.hwnd, gwlExStyle, ex|wsExLayered)
			// A layered window shows nothing until it says how opaque it is.
			procSetLayeredWindowAttributes.Call(sw.hwnd, 0, 255, lwaAlpha)
		}

		visible, _, _ := procIsWindowVisible.Call(sw.hwnd)
		sw.trackMouse(visible != 0)
		return
	}

	procKillTimer.Call(sw.hwnd, clickThroughTimerID)

	ex := windowLongPtr(sw.hwnd, gwlExStyle) &^ wsExTransparent
	if sw.addedLayered {
		ex &^= wsExLayered
		sw.addedLayered = false
	}

	procSetWindowLongPtr.Call(sw.hwnd, gwlExStyle, ex)
	sw.passing = false
}

// setInteractiveRegions replaces the regions. Main thread only.
func (sw *shellWindow) setInteractiveRegions(regions []Rect) {
	sw.interactive = sw.interactive[:0]

	for _, r := range regions {
		sw.interactive = append(sw.interactive, rect{Left: int32(r.X), Top: int32(r.Y), Right: int32(r.X + r.Width), Bottom: int32(r.Y + r.Height)})
	}

	if sw.clickThrough {
		visible, _, _ := procIsWindowVisible.Call(sw.hwnd)
		sw.trackMouse(visible != 0)
	}
}

// Only windows with a mix of interactive and passive areas need to poll.
// A window that is entirely click-through just needs the style set once.
func (sw *shellWindow) trackMouse(visible bool) {
	procKillTimer.Call(sw.hwnd, clickThroughTimerID)
	if len(sw.interactive) == 0 {
		sw.passMouse(true)
	} else if visible {
		procSetTimer.Call(sw.hwnd, clickThroughTimerID, clickThroughTick, 0)
		sw.updateClickThrough()
	}
}

// updateClickThrough follows the pointer. Main thread only.
func (sw *shellWindow) updateClickThrough() {
	if !sw.clickThrough || sw.closed {
		return
	}

	bounds, ok := currentRect(sw.hwnd)
	if !ok {
		return
	}

	sw.passMouse(clickThroughWanted(cursorPosition(), bounds, sw.interactive, mouseButtonDown(), sw.passing))
}

func (sw *shellWindow) passMouse(want bool) {
	if want == sw.passing {
		return
	}

	sw.passing = want

	ex := windowLongPtr(sw.hwnd, gwlExStyle)
	if want {
		ex |= wsExTransparent
	} else {
		ex &^= wsExTransparent
	}

	procSetWindowLongPtr.Call(sw.hwnd, gwlExStyle, ex)
}

func (c winControl) setClickThrough(on bool) error {
	return c.do(func(sw *shellWindow) error {
		sw.setClickThrough(on)
		return nil
	})
}

func (c winControl) setInteractiveRegions(regions []Rect) error {
	return c.do(func(sw *shellWindow) error {
		sw.setInteractiveRegions(regions)
		return nil
	})
}
