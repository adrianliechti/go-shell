//go:build windows

package shell

import "fmt"

// titleBarInsets is the geometry a page has to keep clear for the window controls
// the shell draws itself, in CSS pixels. It reaches the page as CSS custom
// properties on the document element, so a layout can reserve room for them
// without knowing the platform.
type titleBarInsets struct {
	Height    int  `json:"height"`
	Left      int  `json:"left"`
	Right     int  `json:"right"`
	Maximized bool `json:"maximized"`
}

// titleBarPushScript is the same assignment for a document that is already
// loaded, evaluated whenever the insets change.
func titleBarPushScript(insets titleBarInsets) string {
	return fmt.Sprintf(
		`window.__shellApplyTitleBarInsets?.({height:%d,left:%d,right:%d,maximized:%t});`,
		insets.Height,
		insets.Left,
		insets.Right,
		insets.Maximized,
	)
}

// A fresh document requests the current insets via windowDragScript.
// Subsequent changes are pushed directly by the frame on the UI thread.
func (sw *shellWindow) installOverlay(background uint32) error {
	f, err := newFrame(sw.hwnd, sw.app.opts, darkMode(), func(next titleBarInsets) {
		sw.eval(titleBarPushScript(next))
	})
	if err != nil {
		return err
	}
	f.controls.setBackground(background)
	sw.cleanup = append(sw.cleanup, f.destroy)
	return nil
}
