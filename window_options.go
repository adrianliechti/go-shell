package shell

import "sync"

// WindowOptions configures an additional window opened by [NewWindow].
type WindowOptions struct {
	// Params supplies query parameters for the app's start address. Matching
	// keys replace existing values. The shell reserves shell_token.
	Params map[string]string

	// Auxiliary keeps this window separate from the main windows of the
	// app. ShowWindow and OS link delivery skip auxiliary windows.
	// They still receive their own menu commands and dialogs as usual.
	Auxiliary bool

	// Renderer enables native surfaces above this window's web view, as
	// Options.Renderer does for the initial window. A Renderer serves one
	// open window at a time.
	Renderer *Renderer

	// OnWindowCreated is the native setup callback for this window, as
	// Options.OnWindowCreated is for the initial one.
	OnWindowCreated func(handle uintptr)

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

	// BackgroundColor overrides Options.BackgroundColor for this window.
	// Transparent windows always have a clear background. External windows
	// do not inherit the app's color.
	BackgroundColor string

	// Path opens this page of the app instead of its start page, an absolute
	// path such as "/settings". Params are added to its query.
	Path string

	// Width and Height replace Options.Width and Options.Height, in logical
	// pixels.
	Width, Height int

	// Position is where the window's top-left corner goes, in the screen
	// coordinates of Window.Bounds, instead of next to the window in front.
	// The window neither restores nor saves its position then.
	Position *Point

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

	// Hidden creates the window without showing it. Use [Window.Show] or
	// [Window.ShowInactive] when it is ready.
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
	// External excludes Path, Params, Renderer and Microphone.
	External bool

	// Loading labels the loading page of an External window for screen readers.
	Loading string

	// OnPageEvent and OnConsole replace Options.OnPageEvent and Options.OnConsole
	// for this window.
	OnPageEvent func(PageEvent)
	OnConsole   func(ConsoleMessage)
}

// windowHooks holds the options and callback state for one native window.
// Only NewWindow and Options.OnWindow give a *Window to the app.
type windowHooks struct {
	WindowOptions
	window *Window
	// onWindow is Options.OnWindow, for the initial window alone.
	onWindow func(*Window)
	focused  bool
	events   callbacks
	once     sync.Once
}

func initialWindow(opts Options) *windowHooks {
	hooks := &windowHooks{WindowOptions: WindowOptions{
		Renderer: opts.Renderer, OnWindowCreated: opts.OnWindowCreated, OnClose: opts.OnClose,
		HideOnClose: opts.HideOnClose,
	}}
	if opts.OnWindow != nil {
		hooks.window, hooks.onWindow = &Window{}, opts.OnWindow
	}
	return hooks
}

// attach completes the handle of the window, if anybody has or wants it.
func (w *windowHooks) attach(native uintptr, control func(*Window) windowControl) {
	if w.window == nil {
		return
	}
	w.window.attach(native, control(w.window))
	if w.onWindow != nil {
		go w.onWindow(w.window)
	}
}

func (w *windowHooks) created(handle uintptr) {
	if created := w.OnWindowCreated; created != nil {
		w.OnWindowCreated = nil
		created(handle)
	}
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

		w.Renderer.detach()

		if w.OnClose != nil {
			go w.OnClose()
		}
	})
}
