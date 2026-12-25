package shell

import (
	"errors"
	"sync"
)

// NewWindow opens another window of the running app. The window loads the
// address the first one opened — Options.URL, or the Handler's root — with
// params added to its query. Supplied keys replace existing values. The shell
// reserves shell_token. NewWindow returns when the native window opens, or
// returns an error if the app is shutting down. Like PickFolder, it must be
// called while Run is active and never from the main goroutine.
func NewWindow(params map[string]string) error {
	return OpenWindow(WindowOptions{Params: params})
}

// WindowOptions configures an additional window opened with [OpenWindow] or [CreateWindow].
type WindowOptions struct {
	// Params are added to the query of the app's address, as NewWindow
	// adds them.
	Params map[string]string

	// Auxiliary keeps this window separate from the main windows of the
	// app. ShowWindow and OS link delivery skip auxiliary windows.
	// They still receive their own menu commands and dialogs as usual.
	Auxiliary bool

	// Renderer enables native surfaces above this window's web view, as
	// Options.Renderer does for the initial window. A Renderer serves one
	// open window at a time.
	Renderer *Renderer

	// OnOpenURLs overrides Options.OnOpenURLs when this window is chosen
	// to open a link. Set Options.OnOpenURLs to enable link delivery.
	OnOpenURLs func(urls []string)

	// OnClose runs on a goroutine of its own after the window closed, to
	// release what the app keeps for the window.
	OnClose func()

	// HideOnClose hides the window when the user closes it, instead of
	// destroying it; Window.Show brings it back with its page intact. The app
	// keeps running while such a window exists, until Quit or Window.Close.
	HideOnClose bool

	// OnFocusChange runs when the window gains or loses the keyboard focus,
	// in order, on a goroutine of its own.
	OnFocusChange func(focused bool)

	// The options below shape this window alone. Zero values keep the app's
	// defaults from Options.

	// Title replaces Options.Title in this window's title bar.
	Title string

	// Path opens this page of the app instead of its start page, an absolute
	// path such as "/settings". Params are added to its query.
	Path string

	// Width and Height replace Options.Width and Options.Height, in logical
	// pixels.
	Width, Height int

	// MinWidth and MinHeight replace Options.MinWidth and Options.MinHeight.
	// MaxWidth and MaxHeight limit how large the window can become; a limit
	// on one axis alone leaves the other at the system's largest window.
	MinWidth, MinHeight, MaxWidth, MaxHeight int

	// Fixed makes the window unresizable and removes its maximize button. It
	// cannot be combined with Options.TitleBar.Overlay.
	Fixed bool

	// Microphone lets pages in this window capture audio, as
	// Options.Microphone does for every window. It can add the permission,
	// not remove what Options grants.
	Microphone bool

	// KeepInWorkArea keeps the window inside the work area (the display minus
	// the taskbar, menu bar or Dock) under the pointer during a user drag.
	// WorkAreaInsets are margins of the window, such as a transparent shadow,
	// that may reach beyond the edge. Window.SetBounds is not limited.
	KeepInWorkArea bool
	WorkAreaInsets Insets

	// NoSavedPlacement stops this window from restoring and saving its
	// position, which the window that opens while no other is open does
	// by default.
	NoSavedPlacement bool

	// The options below make a floating window, such as a launcher or a status
	// pill. A floating window is placed by the app, with Window.SetBounds, and
	// does not take part in cascading, the saved placement, or ShowWindow.

	// Hidden opens the window without showing it, so a launcher can be
	// prepared in advance. Window.Show or ShowInactive shows it. It needs
	// CreateWindow, which returns the handle.
	Hidden bool

	// Frameless removes the title bar and border: the page fills the window.
	// It cannot be combined with Options.TitleBar.Overlay.
	Frameless bool

	// Transparent lets the transparent pixels of the page show what is behind
	// the window. It needs Frameless.
	Transparent bool

	// AlwaysOnTop keeps the window above ordinary windows.
	AlwaysOnTop bool

	// SkipTaskbar excludes this window from the taskbar and Alt+Tab on
	// Windows, or the Window menu and window cycling on macOS. The Dock
	// and Command+Tab represent the whole app on macOS.
	SkipTaskbar bool

	// NoActivate means the window never takes the keyboard focus from the app
	// the user is working in, not even when clicked. Show then shows it
	// without activating, like ShowInactive.
	NoActivate bool

	// External displays a separate web app with its own origin. It receives
	// no app bridge, title bar overlay, session cookie or microphone grant.
	// Windows keeps a separate profile for external windows. WebKit uses a
	// temporary store per window. Links to other web origins open in the
	// default browser. The window starts on a loading page. Use Window.Navigate
	// to load the web app or Window.ShowError to explain a startup failure.
	// External requires CreateWindow and excludes Path, Params, Renderer
	// and Microphone.
	External bool

	// Loading labels the loading page of an External window for screen readers.
	Loading string

	// OnPageEvent and OnConsole replace Options.OnPageEvent and Options.OnConsole
	// for this window.
	OnPageEvent func(PageEvent)
	OnConsole   func(ConsoleMessage)
}

// OpenWindow opens another window of the running app, like NewWindow, with
// its own renderer and close callback. The renderer is attached before the
// page loads, so the page's requests can create surfaces. OpenWindow must be
// called while Run is active and never from the main goroutine.
func OpenWindow(opts WindowOptions) error {
	return openWindowWithOptions(opts, nil)
}

func openWindowWithOptions(opts WindowOptions, handle *Window) error {
	if !running.Load() {
		return errWindowNotRunning
	}

	if err := opts.validate(); err != nil {
		return err
	}

	if !desktopSupported {
		return errors.ErrUnsupported
	}

	if opts.Hidden && handle == nil {
		return errors.New("shell: Hidden needs CreateWindow: OpenWindow returns no handle to show the window with")
	}

	if opts.External {
		if handle == nil {
			return errors.New("shell: External needs CreateWindow: OpenWindow returns no handle to load the web app with")
		}

		if len(opts.Params) != 0 || opts.Renderer != nil {
			return errors.New("shell: External cannot be combined with Params or Renderer, which belong to the app's own pages")
		}

		handle.external = true
	}

	w := &windowHooks{WindowOptions: opts, window: handle}
	if w.Renderer != nil {
		if err := w.Renderer.claim(); err != nil {
			return err
		}
	}

	// Either the window opened, and its hooks run when it closes, or it did
	// not, and the renderer is free again.
	if err := requestWindow(w, false); err != nil {
		if w.Renderer != nil {
			w.Renderer.detach()
		}

		return err
	}

	return nil
}

// windowHooks carries the options to the UI thread and owns the per-window
// state for callbacks. Native code retains it only when it needs a callback
// or the app requested a handle.
type windowHooks struct {
	WindowOptions
	window  *Window
	focused bool
	events  callbacks
	once    sync.Once
}

func initialWindow(opts Options) *windowHooks {
	return &windowHooks{WindowOptions: WindowOptions{Renderer: opts.Renderer, OnClose: opts.OnClose}}
}

// prepare runs once on the UI thread after building the address.
func (w *windowHooks) prepare(app Options) (windowSpec, error) {
	w.Params = nil // release the caller's map
	w.preparePageHandlers(app)
	return resolveSpec(app, w.WindowOptions)
}

func (w *windowHooks) focusChanged(focused bool) {
	if w == nil || w.OnFocusChange == nil || w.focused == focused {
		return
	}
	w.focused = focused
	w.events.post(func() { w.OnFocusChange(focused) })
}

func (w *windowHooks) empty() bool {
	return w == nil || (w.Renderer == nil && w.OnClose == nil && w.OnOpenURLs == nil &&
		w.OnFocusChange == nil && w.OnPageEvent == nil && w.OnConsole == nil &&
		w.window == nil && !w.HideOnClose)
}

// closed releases the window's renderer and runs its callback, once, when
// the window that opened with them closes.
func (w *windowHooks) closed() {
	if w == nil {
		return
	}

	w.once.Do(func() {
		if w.window != nil {
			w.window.markClosed()
		}

		if w.Renderer != nil {
			w.Renderer.detach()
		}

		if w.OnClose != nil {
			go w.OnClose()
		}
	})
}
