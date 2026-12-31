// Package shell hosts Go web apps in WKWebView on macOS and WebView2 on
// Windows 11. A page talks to its backend over HTTP and WebSocket. Links
// leaving the app's origin open in the default browser.
//
// Call [Run] on the main goroutine with a handler or an existing URL.
//
//	shell.Run(shell.Options{Title: "App", Handler: mux})
//	shell.Run(shell.Options{Title: "App", URL: "http://127.0.0.1:8080"})
//
// Use [NewWindow] from a worker goroutine to open another window or
// [ShowWindow] to bring an existing main window forward. [TrayOptions]
// keeps the app running between windows.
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
	"time"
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
	// NewWindow.
	Renderer *Renderer

	// OnWindowCreated runs on the UI thread once for the initial window,
	// after its web view is attached and before the first navigation. The
	// borrowed handle is an NSWindow pointer or HWND, as in Window.Handle.
	// Use it for brief native setup. Do not destroy the window or call
	// blocking shell functions here. Hidden has no initial window.
	OnWindowCreated func(handle uintptr)

	// OnWindow receives the handle of the initial window, as NewWindow
	// returns it for further ones. It runs once, on a goroutine of its own.
	// Hidden has no initial window.
	OnWindow func(w *Window)

	// OnOpenURLs receives HTTP, HTTPS and local HTML file URLs opened by
	// the OS, including at launch. An empty slice asks for a window. The
	// shell raises a non-auxiliary window and uses its OnOpenURLs callback
	// if set, otherwise this one. It also calls this one if no main window
	// is left. Calls are on the main thread, in order. Queue the URLs and
	// return promptly. Start a goroutine to call NewWindow or a dialog.
	OnOpenURLs func(urls []string)

	// OnClose runs on its own goroutine when the initial window closes,
	// even if other windows keep the app running.
	OnClose func()

	// HideOnClose keeps the initial window alive when the user closes it.
	// ShowWindow or reopening from the macOS Dock restores the same page.
	// Provide a way to show the window on Windows, such as a tray action.
	// Additional windows have their own WindowOptions.HideOnClose.
	HideOnClose bool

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

	// BackgroundColor fills the native window and the web view before the
	// page paints and behind transparent content. Set it to the page's
	// background in #RRGGBB form or leave it empty for the native default.
	BackgroundColor string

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

	// AppMenu prepends commands such as Settings to the macOS application
	// menu, above Hide. Items use the same events and shortcuts as FileMenu.
	AppMenu []MenuItem

	// FileMenu adds application commands to the native File menu. Selecting
	// one dispatches a "shell:command" CustomEvent on window whose detail is
	// the item's Command. Key is a macOS key equivalent with Command implied.
	// FileMenu is native on macOS; Windows applications should place equivalent
	// commands in their web title bar.
	FileMenu []MenuItem

	// CloseCommands adds Close All after Close Window in the macOS File
	// menu. On Windows, an overlay title bar can dispatch "shell:command"
	// with detail "close-window" or "close-all" to request a native close.
	// Close All skips auxiliary and floating windows and respects HideOnClose.
	CloseCommands bool

	// ZoomCommands is for an app that zooms its content itself. The View
	// menu's Actual Size, Zoom In and Zoom Out dispatch "shell:command"
	// events on window, with detail "actual-size", "zoom-in" and
	// "zoom-out", rather than zoom the web view. On Windows the web view
	// does not zoom by itself: the page gets Ctrl with +, - or 0 and Ctrl
	// with the mouse wheel.
	ZoomCommands bool

	// Tray adds an icon to the macOS menu bar or Windows notification area.
	// Click actions can open a popover, show a menu, or call a handler. With a
	// tray the app keeps running after its last window closes, until the user
	// quits it or the app calls Quit.
	Tray *TrayOptions

	// Hidden starts the app without a window, only its tray icon; ShowWindow
	// or NewWindow opens one later. It requires Tray and cannot be combined
	// with Renderer, which belongs to the initial window.
	Hidden bool

	// OnDisplaysChanged runs when a display is added, removed, rearranged or
	// changes its resolution or work area. Read the new layout with Displays.
	// Calls run one at a time on a goroutine of their own.
	OnDisplaysChanged func()

	// OnSystemEvent runs when the theme changes, the session is locked,
	// unlocked, connected or disconnected, or the machine suspends or resumes.
	// Calls run one at a time, in order, on a goroutine of their own. On
	// macOS lock notifications are best effort and session changes refer
	// to the active user session.
	OnSystemEvent func(SystemEvent)

	// OnPageEvent reports what happens to the page of a window: loaded, failed
	// to load, crashed, unresponsive. OnConsole receives what pages write to their
	// console and the exceptions they do not catch; the text is the page's, so
	// treat it as untrusted. Both apply to every window that sets no handler of
	// its own in WindowOptions, run one call at a time and in order on a goroutine
	// of their own per window.
	OnPageEvent func(PageEvent)
	OnConsole   func(ConsoleMessage)

	// SingleInstance makes the app run once per user session. It is a name for
	// the app, such as "com.example.app". A second copy started while the first
	// runs sends its command-line arguments to the first, and Run returns
	// ErrAlreadyRunning in the second copy, which should then exit.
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
	// "Company.Product" with at most 128 characters and no spaces. macOS
	// validates this option but uses the bundle identifier for app identity.
	AppUserModelID string

	shutdown func()

	// trayURL is the popover's address: the start address with Tray.Params.
	trayURL string

	// instance is the Windows activation target reserved by RunBrowser.
	instance string
	single   *singleInstance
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
	if _, err := parseBackground(opts.BackgroundColor); err != nil {
		return err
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

	if !desktopSupported && (opts.HideOnClose || opts.OnWindowCreated != nil || opts.OnWindow != nil || opts.OnDisplaysChanged != nil || opts.OnSystemEvent != nil ||
		opts.OnPageEvent != nil || opts.OnConsole != nil || opts.AppUserModelID != "") {
		return errors.ErrUnsupported
	}

	if opts.AppUserModelID != "" {
		if err := validateAppUserModelID(opts.AppUserModelID); err != nil {
			return err
		}
	}

	if opts.SingleInstance != "" || opts.OnSecondInstance != nil {
		if opts.SingleInstance == "" {
			return errors.New("shell: OnSecondInstance needs SingleInstance")
		}

		if len(opts.SingleInstance) > 200 {
			return errors.New("shell: SingleInstance is longer than 200 characters")
		}

		single, err := acquireSingleInstance(opts.SingleInstance, os.Args[1:], opts.OnSecondInstance)
		if err != nil {
			return err
		}

		opts.single = single
		defer single.close()
	}

	if opts.Hidden && opts.Renderer != nil {
		return errors.New("shell: Renderer requires the initial window, which Hidden omits")
	}

	if err := opts.Renderer.claim(); err != nil {
		return err
	}
	// Cover errors before the initial window can take ownership.
	defer opts.Renderer.detach()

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

		host := ln.Addr().String()
		server := &http.Server{
			Handler:           protect(host, secret, opts.Handler),
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       time.Minute,
		}
		defer server.Close()
		serveErr = make(chan error, 1)
		go func() { serveErr <- server.Serve(ln) }()

		opts.URL = fmt.Sprintf("http://%s/?%s=%s", host, tokenParam, secret)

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

const desktopSupported = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

var running atomic.Bool

var errWindowNotRunning = errors.New("shell: window is not running")

// tokenParam carries the per-run token on a window's first navigation.
const tokenParam = "shell_token"

func token() (string, error) {
	b := make([]byte, 32)

	if _, err := rand.Read(b); err != nil {
		return "", err
	}

	return hex.EncodeToString(b), nil
}

// The cookie is the credential. Additionally check the listener's actual
// authority and the browser's origin, even for bootstrap and WebSocket
// requests. Two ports on 127.0.0.1 are same-site but have different origins.
func matchesListener(r *http.Request, host string) bool {
	if r.Host != host {
		return false
	}
	if origins := r.Header.Values("Origin"); len(origins) != 0 {
		return len(origins) == 1 && origins[0] == "http://"+host
	}
	// Navigations and some GETs omit Origin. Check Fetch Metadata when
	// available. "none" is the web view's own initial navigation.
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "none", "same-origin":
		return true
	}
	return false
}

// protect exchanges the token on the initial navigation for a session cookie
// and redirects the window to a clean URL. Only authenticated requests reach
// the app's handler.
func protect(host, secret string, next http.Handler) http.Handler {
	// Cookie identity does not include the port, so shared WebView profiles
	// need a per-run name. Hashing keeps the bearer token out of the name.
	cookieName := fmt.Sprintf("shell_session_%x", sha256.Sum256([]byte(secret)))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !matchesListener(r, host) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}

		// Additional windows may already have the cookie on their first request.
		var query url.Values
		if r.Method == http.MethodGet && strings.Contains(r.URL.RawQuery, tokenParam+"=") {
			query = r.URL.Query()
		}
		if equal(query.Get(tokenParam), secret) {
			target := r.URL.EscapedPath()
			if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") {
				http.Error(w, "Invalid window path", http.StatusBadRequest)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			http.SetCookie(w, &http.Cookie{
				Name:  cookieName,
				Value: secret,

				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})

			query.Del(tokenParam)
			if len(query) > 0 {
				target += "?" + query.Encode()
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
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
