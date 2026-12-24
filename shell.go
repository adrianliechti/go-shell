// Package shell opens a native desktop window hosting the platform web view
// (WKWebView on macOS, WebView2 on Windows 11) — a minimal shell for local
// web apps.
//
// It is intentionally small: a window — more of them with NewWindow or
// OpenWindow — with narrowly scoped events for native shell commands, window
// dragging and context menus (ShowContextMenu). The
// hosted app otherwise talks to its backend over HTTP and WebSocket. Links
// leaving the app's origin open in the default browser.
//
// Serve an http.Handler in a window:
//
//	shell.Run(shell.Options{Title: "App", Handler: mux})
//
// or point the window at an already-running URL:
//
//	shell.Run(shell.Options{Title: "App", URL: "http://127.0.0.1:8080"})
package shell

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

func init() {
	// The Cocoa / Win32 event loop must run on the process' main thread.
	runtime.LockOSThread()
}

type Options struct {
	Title string

	// URL is loaded in the window. Mutually exclusive with Handler.
	URL string

	// Handler is served on an ephemeral loopback listener and loaded in the
	// window; it lives as long as the app.
	Handler http.Handler

	// Renderer enables native RGBA surfaces above the initial web view.
	// Leave nil for a web-only window. Further windows get their own with
	// OpenWindow.
	Renderer *Renderer

	// OnOpenURLs receives HTTP, HTTPS and local HTML file URLs opened by
	// the OS, including at launch. An empty slice asks for a window. The
	// shell raises a non-auxiliary window and uses its OnOpenURLs callback
	// if set, otherwise this one. It also calls this one if no main window
	// is left. Calls are on the main thread, in order. Queue the URLs and
	// return promptly. Start a goroutine to call OpenWindow or a dialog.
	OnOpenURLs func(urls []string)

	// OnClose runs on its own goroutine when the initial window closes,
	// even if other windows keep the app running.
	OnClose func()

	// OnShutdown runs once when the user closes the last window or quits the
	// app, before Run returns. On macOS the native event loop remains
	// responsive while the callback runs.
	OnShutdown func()

	// Window size in logical pixels; defaults to 1280x800.
	Width  int
	Height int

	// Minimum window size; unset means the platform default.
	MinWidth  int
	MinHeight int

	// Debug enables the web inspector (macOS) / devtools (Windows).
	Debug bool

	// Microphone lets pages from the app's own origin capture audio with
	// getUserMedia. Without it, and for cameras and other origins, media
	// capture is denied. macOS bundles also need a usage description, which
	// appbundle adds with -microphone.
	Microphone bool

	// TitleBar controls native title-bar presentation. Overlay mode lets web
	// content occupy the title-bar area and enables regions marked with the CSS
	// custom property "--shell-window-drag: drag" to move the window. The window
	// controls stay native; the space to reserve for them is published to the
	// page through window.shell and as CSS custom properties on the document
	// element.
	TitleBar TitleBarOptions

	// FileMenu adds application commands to the native File menu. Selecting
	// one dispatches a "shell:command" CustomEvent on window whose detail is
	// the item's Command. Key is a macOS key equivalent with Command implied.
	// FileMenu is native on macOS; Windows applications should place equivalent
	// commands in their web title bar.
	FileMenu []MenuItem

	// ZoomCommands is for an app that zooms its content itself. The View
	// menu's Actual Size, Zoom In and Zoom Out dispatch "shell:command"
	// events on window, with detail "actual-size", "zoom-in" and
	// "zoom-out", rather than zoom the web view. On Windows the web view
	// does not zoom by itself: the page gets Ctrl with +, - or 0 and Ctrl
	// with the mouse wheel.
	ZoomCommands bool

	// Tray adds an icon to the macOS menu bar or the Windows notification
	// area that opens a popover with one of the app's pages. With a tray the
	// app keeps running after its last window closes, until the user quits it
	// or the app calls Quit.
	Tray *TrayOptions

	// Hidden starts the app without a window, only its tray icon; ShowWindow
	// or NewWindow opens one later. It requires Tray and cannot be combined
	// with Renderer, which belongs to the initial window.
	Hidden bool

	// OnDisplaysChanged runs when a display is added, removed, rearranged or
	// changes its resolution, or when the taskbar changes a work area. Read
	// the new layout with Displays. It runs one call at a time on a goroutine
	// of its own. Windows only: elsewhere Run returns errors.ErrUnsupported.
	OnDisplaysChanged func()

	// OnSystemEvent runs when the theme changes, the session is locked,
	// unlocked, connected or disconnected, or the machine suspends or resumes.
	// Calls run one at a time, in order, on a goroutine of their own. Windows
	// only: elsewhere Run returns errors.ErrUnsupported.
	OnSystemEvent func(SystemEvent)

	// OnPageEvent reports what happens to the page of a window: loaded, failed
	// to load, crashed, unresponsive. OnConsole receives what pages write to their
	// console and the exceptions they do not catch; the text is the page's, so
	// treat it as untrusted. Both apply to every window that sets no handler of
	// its own in WindowOptions, run one call at a time and in order on a goroutine
	// of their own, and are Windows only: elsewhere Run returns
	// errors.ErrUnsupported.
	OnPageEvent func(PageEvent)
	OnConsole   func(ConsoleMessage)

	// SingleInstance makes the app run once per user session. It is a name for
	// the app, such as "com.example.app". A second copy started while the first
	// runs sends its command-line arguments to the first, and Run returns
	// ErrAlreadyRunning in the second copy, which should then exit. Windows only:
	// elsewhere Run returns errors.ErrUnsupported.
	SingleInstance string

	// OnSecondInstance receives the arguments (os.Args[1:]) of each copy that
	// was started and turned away. It runs on a goroutine of its own, one call at
	// a time and in order, once the first window is open, so it may call
	// ShowWindow. It is for the app's own use of the arguments: they come from any
	// process of the same user, so treat them as untrusted input.
	OnSecondInstance func(args []string)

	// AppUserModelID names the app for the taskbar: the buttons of its windows
	// group under it, and a pinned shortcut, notifications and jump lists find
	// it. Use the ID of the app's Start menu shortcut, in the form
	// "Company.Product": at most 128 characters, no spaces. Windows only.
	AppUserModelID string

	shutdown func()

	// trayURL is the popover's address: the start address with Tray.Params.
	trayURL string

	// instance is the Windows activation target reserved by RunBrowser.
	instance string
}

func (opts *Options) prepareShutdown() {
	if opts.OnShutdown == nil {
		return
	}

	callback := opts.OnShutdown
	var once sync.Once
	opts.shutdown = func() {
		once.Do(callback)
	}
}

// Run opens the window and blocks until the last window is closed (or the app
// is quit), then returns so deferred cleanup can run. It must be called from
// the main goroutine.
func Run(opts Options) error {
	if opts.Title == "" {
		return errors.New("shell: Title is required")
	}

	if opts.Width <= 0 {
		opts.Width = 1280
	}

	if opts.Height <= 0 {
		opts.Height = 800
	}

	if opts.Tray != nil {
		tray := *opts.Tray // validate fills defaults; keep the caller's copy
		opts.Tray = &tray
	}

	if err := opts.Tray.validate(); err != nil {
		return err
	}

	if opts.Hidden && opts.Tray == nil {
		return errors.New("shell: Hidden requires Tray")
	}

	if opts.OnDisplaysChanged != nil && !windowHandles {
		return errors.ErrUnsupported
	}

	if opts.OnSystemEvent != nil && !windowHandles {
		return errors.ErrUnsupported
	}

	if (opts.OnPageEvent != nil || opts.OnConsole != nil) && !windowHandles {
		return errors.ErrUnsupported
	}

	if opts.AppUserModelID != "" {
		if !windowHandles {
			return errors.ErrUnsupported
		}

		if err := validateAppUserModelID(opts.AppUserModelID); err != nil {
			return err
		}
	}

	if opts.SingleInstance != "" || opts.OnSecondInstance != nil {
		if !windowHandles {
			return errors.ErrUnsupported
		}

		if opts.SingleInstance == "" {
			return errors.New("shell: OnSecondInstance needs SingleInstance")
		}

		if len(opts.SingleInstance) > 200 {
			return errors.New("shell: SingleInstance is longer than 200 characters")
		}

		release, err := acquireSingleInstance(opts.SingleInstance, os.Args[1:], opts.OnSecondInstance)
		if err != nil {
			return err
		}

		defer release()
	}

	if opts.Hidden && opts.Renderer != nil {
		return errors.New("shell: Renderer requires the initial window, which Hidden omits")
	}

	if opts.Renderer != nil {
		if err := opts.Renderer.claim(); err != nil {
			return err
		}

		// The initial window releases it when it closes; this covers a window
		// that never opened.
		defer opts.Renderer.detach()
	}

	var serveErr chan error

	switch {
	case opts.Handler != nil && opts.URL != "":
		return errors.New("shell: URL and Handler are mutually exclusive")

	case opts.Handler != nil:
		ln, err := net.Listen("tcp", "127.0.0.1:0")

		if err != nil {
			return err
		}

		defer ln.Close()

		// The loopback port is reachable by every process on the machine and,
		// via CSRF or DNS rebinding, by web pages in local browsers — and the
		// handler may expose privileged APIs. Each window exchanges the
		// per-run token for a session cookie on its first navigation.
		secret, err := token()

		if err != nil {
			return err
		}

		serveErr = make(chan error, 1)

		go func() {
			serveErr <- http.Serve(ln, protect(secret, opts.Handler))
		}()

		opts.URL = fmt.Sprintf("http://127.0.0.1:%d/?%s=%s", ln.Addr().(*net.TCPAddr).Port, tokenParam, secret)

	case opts.URL == "":
		return errors.New("shell: URL or Handler is required")
	}

	if opts.Tray != nil {
		trayURL, err := windowURL(opts.URL, opts.Tray.Params)

		if err != nil {
			return err
		}

		opts.trayURL = trayURL
	}

	opts.prepareShutdown()
	running.Store(true)
	err := run(opts)
	running.Store(false)
	if opts.shutdown != nil {
		opts.shutdown()
	}

	if err != nil {
		return err
	}

	// Surface a server that died while the window was open — the UI would
	// have appeared dead with no hint why.
	if serveErr != nil {
		select {
		case err := <-serveErr:
			return fmt.Errorf("shell: server failed: %w", err)
		default:
		}
	}

	return nil
}

var running atomic.Bool

var errWindowNotRunning = errors.New("shell: window is not running")

// tokenParam carries the per-run token on a window's first navigation.
const tokenParam = "shell_token"

// NewWindow opens another window of the running app. The window loads the
// address the first one opened — Options.URL, or the Handler's root — with
// params added to its query. Supplied keys replace existing values. The shell
// reserves shell_token. NewWindow returns when the native window opens, or
// returns an error if the app is shutting down. Like PickFolder, it must be
// called while Run is active and never from the main goroutine.
func NewWindow(params map[string]string) error {
	return OpenWindow(WindowOptions{Params: params})
}

// WindowOptions configures a window that OpenWindow opens.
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
	// Windows only: elsewhere OpenWindow and CreateWindow return
	// errors.ErrUnsupported.
	HideOnClose bool

	// OnFocusChange runs when the window gains or loses the keyboard focus,
	// in order, on a goroutine of its own. Windows only, like HideOnClose.
	OnFocusChange func(focused bool)

	// The options below shape this window alone. Zero values keep the app's
	// (Options). They are Windows only, like HideOnClose: elsewhere OpenWindow
	// and CreateWindow return errors.ErrUnsupported when one is set.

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
	// the taskbar) of the display under the pointer while the user drags it.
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

	// SkipTaskbar keeps the window out of the taskbar and Alt+Tab.
	SkipTaskbar bool

	// NoActivate means the window never takes the keyboard focus from the app
	// the user is working in, not even when clicked. Show then shows it
	// without activating, like ShowInactive.
	NoActivate bool

	// External makes the window a plain browser for another web app, such as a
	// tool that runs on its own local port, rather than a page of this app. It
	// has none of the app's bridge, title bar overlay or permissions; its web
	// profile is separate, so the app's session cookie never reaches the other
	// app; links to other origins open in the default browser. It starts on a
	// loading page; Window.Navigate loads the web app, or Window.ShowError says
	// why it cannot. It needs CreateWindow, and cannot be combined with Path,
	// Params, Renderer or Microphone.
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

	spec := specOf(opts)
	if err := spec.validate(); err != nil {
		return err
	}

	if (opts.HideOnClose || opts.OnFocusChange != nil || opts.OnPageEvent != nil || opts.OnConsole != nil || spec != (windowSpec{})) && !windowHandles {
		return errors.ErrUnsupported
	}

	if spec.hidden && handle == nil {
		return errors.New("shell: Hidden needs CreateWindow: OpenWindow returns no handle to show the window with")
	}

	if spec.external {
		if handle == nil {
			return errors.New("shell: External needs CreateWindow: OpenWindow returns no handle to load the web app with")
		}

		if len(opts.Params) != 0 || opts.Renderer != nil {
			return errors.New("shell: External cannot be combined with Params or Renderer, which belong to the app's own pages")
		}

		handle.external = true
	}

	w := &windowHooks{renderer: opts.Renderer, onClose: opts.OnClose, onOpenURLs: opts.OnOpenURLs, auxiliary: opts.Auxiliary, hideOnClose: opts.HideOnClose, onFocus: opts.OnFocusChange, onPage: opts.OnPageEvent, onConsole: opts.OnConsole, window: handle, spec: spec}
	if w.renderer != nil {
		if err := w.renderer.claim(); err != nil {
			return err
		}
	}

	// Either the window opened, and its hooks run when it closes, or it did
	// not, and the renderer is free again.
	if err := newWindow(opts.Params, w); err != nil {
		if w.renderer != nil {
			w.renderer.detach()
		}

		return err
	}

	return nil
}

// windowHooks is what the Go side keeps of an open window.
type windowHooks struct {
	renderer    *Renderer
	onClose     func()
	onOpenURLs  func([]string)
	auxiliary   bool
	hideOnClose bool
	onFocus     func(focused bool)
	onPage      func(PageEvent)
	onConsole   func(ConsoleMessage)
	spec        windowSpec
	window      *Window // set by CreateWindow
	events      callbacks
	once        sync.Once
}

func (w *windowHooks) empty() bool {
	return w == nil || (w.renderer == nil && w.onClose == nil && w.onOpenURLs == nil && w.onFocus == nil && w.onPage == nil && w.onConsole == nil && w.window == nil && !w.hideOnClose && w.spec == windowSpec{})
}

// pageHandlers are the callbacks for the page of a window: its own, or the
// app's.
func (w *windowHooks) pageHandlers(app Options) (func(PageEvent), func(ConsoleMessage)) {
	page, console := app.OnPageEvent, app.OnConsole

	if w != nil {
		if w.onPage != nil {
			page = w.onPage
		}

		if w.onConsole != nil {
			console = w.onConsole
		}
	}

	return page, console
}

// windowSpec is the window's own options; the zero spec without hooks.
func (w *windowHooks) windowSpec() windowSpec {
	if w == nil {
		return windowSpec{}
	}

	return w.spec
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

		if w.renderer != nil {
			w.renderer.detach()
		}

		if w.onClose != nil {
			go w.onClose()
		}
	})
}

// windowURL adds params to the query of the start address.
func windowURL(start string, params map[string]string) (string, error) {
	if len(params) == 0 {
		return start, nil
	}
	if _, reserved := params[tokenParam]; reserved {
		return "", fmt.Errorf("shell: %s is reserved", tokenParam)
	}

	u, err := url.Parse(start)

	if err != nil {
		return "", err
	}

	// Keep existing fields verbatim, including values with literal semicolons
	// and repeated keys. Decode only the keys we need to compare.
	var fields []string
	if u.RawQuery != "" {
		for field := range strings.SplitSeq(u.RawQuery, "&") {
			rawKey, _, _ := strings.Cut(field, "=")
			key, err := url.QueryUnescape(rawKey)
			if _, replaced := params[key]; err != nil || !replaced {
				fields = append(fields, field)
			}
		}
	}

	added := url.Values{}
	for key, value := range params {
		added.Set(key, value)
	}

	u.RawQuery = strings.Join(append(fields, added.Encode()), "&")
	return u.String(), nil
}

func token() (string, error) {
	b := make([]byte, 32)

	if _, err := rand.Read(b); err != nil {
		return "", err
	}

	return hex.EncodeToString(b), nil
}

// protect only lets requests through that carry the session cookie. A request
// presenting the token (the window's initial navigation) is redirected to the
// same URL without it — so it never lingers in the address bar or history —
// with the cookie set. HttpOnly keeps it from scripts; SameSite=Strict keeps
// browsers from attaching it to cross-site requests.
func protect(secret string, next http.Handler) http.Handler {
	// Cookie identity does not include the port, so shared WebView profiles
	// need a per-run name. Hashing keeps the bearer token out of the name.
	cookieName := fmt.Sprintf("shell_session_%x", sha256.Sum256([]byte(secret)))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Additional windows may already have the cookie on their first request.
		if query := r.URL.Query(); equal(query.Get(tokenParam), secret) {
			http.SetCookie(w, &http.Cookie{
				Name:  cookieName,
				Value: secret,

				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})

			query.Del(tokenParam)

			target := *r.URL
			target.RawQuery = query.Encode()

			http.Redirect(w, r, target.String(), http.StatusSeeOther)
			return
		}

		if cookie, err := r.Cookie(cookieName); err == nil && equal(cookie.Value, secret) {
			next.ServeHTTP(w, r)
			return
		}

		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	})
}

func equal(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
