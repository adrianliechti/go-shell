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
// setup as OpenWindow, including application-level page callbacks.
//
//export shellOpenAppWindow
func shellOpenAppWindow(initial C.bool) C.bool {
	hooks := &windowHooks{}
	if initial {
		hooks.renderer = darwinApp.opts.Renderer
		hooks.onClose = darwinApp.opts.OnClose
	}
	return C.bool(openWindow(nil, hooks, false) == nil)
}

// openWindow runs on the main thread. AppKit owns the handle once open.
func openWindow(params map[string]string, hooks *windowHooks, show bool) error {
	app := darwinApp.opts
	address, err := windowAddress(app.URL, params, hooks)
	if err != nil {
		return err
	}
	if show && bool(C.ShellRaiseMainWindow()) {
		return nil
	}

	s, err := resolveSpec(app, hooks.spec)
	if err != nil {
		return err
	}
	hooks.preparePageHandlers(app)
	var str cStrings
	defer str.free()
	in := s.workAreaInsets
	options := C.ShellWindowOptions{
		hooks: windowHandle(hooks), url: str.add(address), title: str.add(s.title),
		width: C.int(s.width), height: C.int(s.height),
		minWidth: C.int(s.minWidth), minHeight: C.int(s.minHeight),
		maxWidth: C.int(s.maxWidth), maxHeight: C.int(s.maxHeight),
		sized: C.bool(s.sized), ownTitle: C.bool(hooks.spec.title != ""),
		fixed: C.bool(s.fixed), overlay: C.bool(s.overlay), microphone: C.bool(s.microphone),
		auxiliary: C.bool(hooks.auxiliary), hideOnClose: C.bool(hooks.hideOnClose),
		focusEvents: C.bool(hooks.onFocus != nil), pageEvents: C.bool(hooks.onPage != nil),
		external:       C.bool(s.external),
		keepInWorkArea: C.bool(s.keepInWorkArea), noSavedPlacement: C.bool(s.noSavedPlacement),
		insets:   C.ShellInsets{C.int(in.Top), C.int(in.Right), C.int(in.Bottom), C.int(in.Left)},
		floating: C.bool(s.floating()), hidden: C.bool(s.hidden), frameless: C.bool(s.frameless),
		transparent: C.bool(s.transparent), alwaysOnTop: C.bool(s.alwaysOnTop),
		skipTaskbar: C.bool(s.skipTaskbar), noActivate: C.bool(s.noActivate),
	}
	if hooks.onConsole != nil {
		options.consoleScript = str.add(consoleScript)
	}
	if s.external {
		options.loading = str.add(statusPageHTML(darkMode(), pageStatus{heading: cmp.Or(s.loading, "Loading")}))
	}

	handle := C.ShellOpenWindow(&options)
	if handle == 0 {
		if options.hooks != 0 {
			cgo.Handle(options.hooks).Delete()
		}
		return errors.New("shell: could not open window")
	}
	if w := hooks.window; w != nil {
		w.attach(uintptr(handle), macControl{w})
	}
	return nil
}

//export shellFocusChanged
func shellFocusChanged(ctx C.uintptr_t, focused C.bool) {
	w := cgo.Handle(ctx).Value().(*windowHooks)
	w.events.post(func() { w.onFocus(bool(focused)) })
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
	err := c.do(func(w C.uintptr_t) { C.ShellWindowClose(w) })
	if err == ErrWindowClosed {
		return nil
	}
	return err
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
