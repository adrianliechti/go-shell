package shell

/*
#include "shell_darwin.h"
*/
import "C"

import (
	"cmp"
	"errors"
	"runtime/cgo"
	"unsafe"
)

// The first window and a window reopened from the Dock follow the same
// setup as NewWindow, including application-level page callbacks.
//
//export shellOpenAppWindow
func shellOpenAppWindow(initial C.bool) C.bool {
	hooks := &windowHooks{}
	if initial {
		hooks = initialWindow(darwinApp.opts)
	}
	return C.bool(openWindow(hooks, false) == nil)
}

// openWindow runs on the main thread. AppKit owns the handle once open.
func openWindow(hooks *windowHooks, show bool) error {
	app := darwinApp.opts
	address, err := hooks.address(app.URL)
	if err != nil {
		return err
	}
	if show && bool(C.ShellRaiseMainWindow()) {
		return nil
	}

	s, err := hooks.prepare(app)
	if err != nil {
		return err
	}
	var str cStrings
	defer str.free()
	in := s.WorkAreaInsets
	options := C.ShellWindowOptions{
		hooks: C.uintptr_t(cgo.NewHandle(hooks)), url: str.add(address), title: str.add(s.Title),
		background: C.uint32_t(s.background),
		width:      C.int(s.Width), height: C.int(s.Height),
		minWidth: C.int(s.MinWidth), minHeight: C.int(s.MinHeight),
		maxWidth: C.int(s.MaxWidth), maxHeight: C.int(s.MaxHeight),
		sized: C.bool(s.sized), ownTitle: C.bool(hooks.Title != ""),
		fixed: C.bool(s.Fixed), overlay: C.bool(s.overlay), microphone: C.bool(s.Microphone),
		auxiliary: C.bool(s.Auxiliary), hideOnClose: C.bool(s.HideOnClose),
		focusEvents: C.bool(s.OnFocusChange != nil), pageEvents: C.bool(s.OnPageEvent != nil),
		external:       C.bool(s.External),
		keepInWorkArea: C.bool(s.KeepInWorkArea), noSavedPlacement: C.bool(s.NoSavedPlacement),
		insets:   C.ShellInsets{C.int(in.Top), C.int(in.Right), C.int(in.Bottom), C.int(in.Left)},
		floating: C.bool(s.floating()), hidden: C.bool(s.Hidden), frameless: C.bool(s.Frameless),
		transparent: C.bool(s.Transparent), alwaysOnTop: C.bool(s.AlwaysOnTop),
		skipTaskbar: C.bool(s.SkipTaskbar), noActivate: C.bool(s.NoActivate),
	}
	if p := s.Position; p != nil {
		options.positioned, options.x, options.y = true, C.int(p.X), C.int(p.Y)
	}
	if s.OnConsole != nil {
		options.consoleScript = str.add(consoleScript)
	}
	if s.External {
		options.loading = str.add(statusPageHTML(darkMode(), pageStatus{heading: cmp.Or(s.Loading, "Loading")}))
	}

	handle := C.ShellOpenWindow(&options)
	if handle == 0 {
		cgo.Handle(options.hooks).Delete()
		return errors.New("shell: could not open window")
	}
	hooks.attach(uintptr(handle), func(w *Window) windowControl { return macControl{w} })
	return nil
}

//export shellFocusChanged
func shellFocusChanged(ctx C.uintptr_t, focused C.bool) {
	w := cgo.Handle(ctx).Value().(*windowHooks)
	w.focusChanged(bool(focused))
}

type macControl struct{ window *Window }

// Check again on the owning thread. The window may have closed between a
// call from the app and AppKit draining the queue. Never reuse a stale pointer.
func (c macControl) do(fn func(C.uintptr_t)) error {
	return runOnMain(func() error {
		if c.window.closed.Load() {
			return ErrWindowClosed
		}
		fn(C.uintptr_t(c.window.native))
		return nil
	})
}

func (c macControl) show() error {
	return c.do(func(w C.uintptr_t) { C.ShellWindowShow(w, true) })
}

func (c macControl) showInactive() error {
	return c.do(func(w C.uintptr_t) { C.ShellWindowShow(w, false) })
}

func (c macControl) hide() error {
	return c.do(func(w C.uintptr_t) { C.ShellWindowHide(w) })
}

func (c macControl) close() error {
	return c.do(func(w C.uintptr_t) { C.ShellWindowClose(w) })
}

func (c macControl) visible() bool {
	var visible bool
	_ = c.do(func(w C.uintptr_t) { visible = bool(C.ShellWindowVisible(w)) })
	return visible
}

func macFrame(r Rect) C.ShellFrame {
	return C.ShellFrame{C.int(r.X), C.int(r.Y), C.int(r.Width), C.int(r.Height)}
}

func fromMacFrame(f C.ShellFrame) Rect {
	return Rect{X: int(f.x), Y: int(f.y), Width: int(f.width), Height: int(f.height)}
}

func (c macControl) bounds() (Rect, error) {
	var r Rect
	err := c.do(func(w C.uintptr_t) { r = fromMacFrame(C.ShellWindowBounds(w)) })
	return r, err
}

func (c macControl) setBounds(r Rect) error {
	return c.do(func(w C.uintptr_t) { C.ShellWindowSetBounds(w, macFrame(r)) })
}

func (c macControl) setClickThrough(on bool) error {
	return c.do(func(w C.uintptr_t) { C.ShellWindowClickThrough(w, C.bool(on)) })
}

func (c macControl) setInteractiveRegions(regions []Rect) error {
	frames := make([]C.ShellFrame, len(regions))
	for i, r := range regions {
		frames[i] = macFrame(r)
	}
	return c.do(func(w C.uintptr_t) {
		C.ShellWindowRegions(w, unsafe.SliceData(frames), C.size_t(len(frames)))
	})
}

func (c macControl) setOverlayIcon(png []byte, description string) error {
	var ok C.bool
	err := c.do(func(w C.uintptr_t) {
		text := C.CString(description)
		defer C.free(unsafe.Pointer(text))
		ok = C.ShellWindowBadge(w, unsafe.Pointer(unsafe.SliceData(png)), C.size_t(len(png)), text)
	})
	if err == nil && !ok {
		return errors.New("shell: cannot set a Dock badge for this window")
	}
	return err
}

func (c macControl) navigate(address string) error {
	var ok C.bool
	err := c.do(func(w C.uintptr_t) {
		url := C.CString(address)
		defer C.free(unsafe.Pointer(url))
		ok = C.ShellWindowNavigate(w, url)
	})
	if err == nil && !ok {
		return errors.New("shell: WebKit could not load the address")
	}
	return err
}

func (c macControl) showStatus(status pageStatus) error {
	return c.do(func(w C.uintptr_t) {
		html := C.CString(statusPageHTML(darkMode(), status))
		defer C.free(unsafe.Pointer(html))
		C.ShellWindowStatus(w, html)
	})
}
