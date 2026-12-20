package shell

import (
	"bytes"
	"errors"
	"image/png"
)

// TrayOptions configures the tray icon: an item in the macOS menu bar or an
// icon in the Windows notification area. Clicking it opens a popover anchored
// to the icon that shows one of the app's pages, the start address with Params
// added to its query. The popover's page stays loaded while it is hidden, so it
// opens instantly; it closes when the user clicks elsewhere, presses Escape, or
// the app opens or shows a window.
type TrayOptions struct {
	// Icon is a PNG template: only its alpha channel counts. macOS tints it to
	// match the menu bar; Windows draws it white on a dark taskbar and black
	// on a light one, at the notification area's icon size. Draw it on a
	// transparent background at 36x36 pixels (18 points at 2x).
	Icon []byte

	// Tooltip shows when the pointer rests on the icon; defaults to Title.
	Tooltip string

	// Params are added to the start address for the popover's page, as with
	// NewWindow, so the page can tell it is the popover.
	Params map[string]string

	// Popover width and maximum height in logical pixels; defaults to
	// 360x480. Like a menu, the popover takes its page's height up to Height:
	// the height of the root element's box, so a page that wants the full
	// Height sets html { height: 100% }. Longer pages scroll.
	Width  int
	Height int
}

func (t *TrayOptions) icon() []byte {
	if t == nil {
		return nil
	}
	return t.Icon
}

func (t *TrayOptions) validate() error {
	if t == nil {
		return nil
	}

	if len(t.Icon) == 0 {
		return errors.New("shell: Tray.Icon is required")
	}

	if _, err := png.DecodeConfig(bytes.NewReader(t.Icon)); err != nil {
		return errors.New("shell: Tray.Icon must be a PNG")
	}

	if t.Width <= 0 {
		t.Width = 360
	}

	if t.Height <= 0 {
		t.Height = 480
	}

	return nil
}

// ShowWindow brings a non-auxiliary window to the front, or opens one at
// the start address with params added to its query when none is open. It
// closes the tray popover. Params only apply to a window it opens; to change what an
// open window shows, tell its page over the app's own connection. Like
// NewWindow it must be called while Run is active and never from the main
// goroutine.
func ShowWindow(params map[string]string) error {
	if !running.Load() {
		return errWindowNotRunning
	}

	return showWindow(params)
}

// Quit ends the app as if the user had quit it: the windows close, OnShutdown
// runs and Run returns. It returns immediately and does nothing when Run is not
// active.
func Quit() {
	if !running.Load() {
		return
	}

	quit()
}
