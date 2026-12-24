//go:build windows

package shell

import (
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Windows shell runs its own message loop, like the macOS one runs
// NSApplication: go-webview2's loop belongs to a single web view and ends the
// app when any of its windows is destroyed, which suits neither several
// windows nor a tray that outlives them.
//
// Everything native happens on the main thread. Other goroutines hand work to
// it through a queue that a hidden app window drains when it receives
// wmShellWake. Posting to a window rather than to the thread matters: modal
// loops (message boxes, file dialogs, a window being dragged) dispatch window
// messages but drop thread messages.

var (
	procGetMessage        = user32.NewProc("GetMessageW")
	procTranslateMessage  = user32.NewProc("TranslateMessage")
	procDispatchMessage   = user32.NewProc("DispatchMessageW")
	procIsDialogMessage   = user32.NewProc("IsDialogMessageW")
	procGetAncestor       = user32.NewProc("GetAncestor")
	procRegisterWindowMsg = user32.NewProc("RegisterWindowMessageW")

	appWindowProcCallback uintptr
	appWindowClassOnce    sync.Once
	appWindowClassErr     error
)

const (
	wmDestroy       = 0x0002
	wmActivate      = 0x0006
	wmClose         = 0x0010
	wmContextMenu   = 0x007B
	wmDisplayChange = 0x007E
	spiSetWorkArea  = 0x002F // wParam of the WM_SETTINGCHANGE that follows a taskbar move
	wmNCDestroy     = 0x0082
	wmApp           = 0x8000 // go-webview2's Dispatch posts it to the thread
	wmShellWake     = wmApp + 0x40
	wmTrayCallback  = wmApp + 0x41
	waInactive      = 0
	gaRoot          = 2
	wsPopup         = 0x80000000
	wsExToolWindow  = 0x00000080
	appWindowClass  = "GoShellApp"
)

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	Private uint32
}

// task is queued work for the main thread. cancel, if set, runs instead when
// the app stops before the task did, so a waiting caller is released.
type task struct {
	run    func()
	cancel func()
}

type windowRequest struct {
	address string
	show    bool
	hooks   *windowHooks // the window's renderer and close callback
	result  chan error
}

// mainQueue is the hand-off to the main thread. hwnd is the app window while
// the loop runs and 0 otherwise.
var mainQueue struct {
	sync.Mutex
	hwnd     uintptr
	startURL string
	tasks    []task
	requests []windowRequest
}

// quitRequested ends the message loop at its next turn.
var quitRequested atomic.Bool

// theApp is the running app. Only the main thread touches it.
var theApp *winApp

type winApp struct {
	opts     Options
	base     *url.URL
	dataPath string

	// hwnd is a hidden top-level window: the queue's and the tray icon's
	// target, and the clipboard's owner. It is not message-only because those
	// do not receive the broadcast that announces a restarted taskbar.
	hwnd uintptr

	windows []*shellWindow // open windows in opening order, without the popover
	active  *shellWindow   // the last activated window

	popover *popover
	tray    *trayIcon

	created  int // web views created, to explain a missing runtime only once
	creating int // window creations in progress; window requests wait for them
	stopping bool

	displayEvents callbacks // Options.OnDisplaysChanged, in order, off the main thread
	systemEvents  callbacks // Options.OnSystemEvent, likewise

	// The tray's native menu and the app's reactions to it, in order and off the
	// main thread.
	trayMenu   []MenuItem
	trayEvents callbacks
	menuOpen   bool

	// chooseMenu shows a menu and returns the chosen command; trackMenu unless a
	// test replaces it.
	chooseMenu func(owner uintptr, items []MenuItem) string

	// Global shortcuts by id, and the app's reactions to them, in order and off
	// the main thread.
	hotkeys      map[int]func()
	hotkeyEvents callbacks
}

func moduleHandle() uintptr {
	var h windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &h)
	return uintptr(h)
}

// dispatch runs fn on the main thread. Work queued after the app stopped is
// dropped.
func dispatch(fn func()) {
	dispatchTask(task{run: fn})
}

func dispatchTask(t task) bool {
	mainQueue.Lock()
	hwnd := mainQueue.hwnd
	if hwnd != 0 {
		mainQueue.tasks = append(mainQueue.tasks, t)
	}
	mainQueue.Unlock()

	if hwnd == 0 {
		return false
	}

	procPostMessage.Call(hwnd, wmShellWake, 0, 0)
	return true
}

// appWindow is the hidden app window, the clipboard's owner; 0 when the app
// is not running.
func appWindow() uintptr {
	mainQueue.Lock()
	defer mainQueue.Unlock()
	return mainQueue.hwnd
}

func newWindow(params map[string]string, hooks *windowHooks) error {
	return requestWindow(params, false, hooks)
}

func showWindow(params map[string]string) error {
	return requestWindow(params, true, nil)
}

func requestWindow(params map[string]string, show bool, hooks *windowHooks) error {
	mainQueue.Lock()
	hwnd := mainQueue.hwnd
	if hwnd == 0 {
		mainQueue.Unlock()
		return errWindowNotRunning
	}

	address, err := windowURL(mainQueue.startURL, params)
	if err == nil && hooks != nil {
		address, err = withPath(address, hooks.spec.path)
	}

	if err != nil {
		mainQueue.Unlock()
		return err
	}

	result := make(chan error, 1)
	mainQueue.requests = append(mainQueue.requests, windowRequest{address: address, show: show, hooks: hooks, result: result})
	mainQueue.Unlock()

	procPostMessage.Call(hwnd, wmShellWake, 0, 0)
	return <-result
}

func quit() {
	quitRequested.Store(true)

	if hwnd := appWindow(); hwnd != 0 {
		procPostMessage.Call(hwnd, wmShellWake, 0, 0)
	}
}

// start creates the app window and opens the queue.
func (a *winApp) start() error {
	appWindowClassOnce.Do(func() {
		appWindowProcCallback = windows.NewCallback(appWindowProc)
		class := wndClassEx{
			CbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
			LpfnWndProc:   appWindowProcCallback,
			HInstance:     moduleHandle(),
			LpszClassName: utf16(appWindowClass),
		}
		if atom, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
			appWindowClassErr = err
		}
	})
	if appWindowClassErr != nil {
		return fmt.Errorf("shell: register app window: %w", appWindowClassErr)
	}

	title := a.opts.Title
	if a.opts.instance != "" {
		title = a.opts.instance
	}
	hwnd, _, err := procCreateWindowEx.Call(
		wsExToolWindow,
		uintptr(unsafe.Pointer(utf16(appWindowClass))),
		uintptr(unsafe.Pointer(utf16(title))),
		wsPopup,
		0, 0, 0, 0,
		0, 0, moduleHandle(), 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("shell: create app window: %w", err)
	}

	if a.opts.OnSystemEvent != nil {
		if r, _, err := procWTSRegisterSessionNotification.Call(hwnd, notifyForThisSession); r == 0 {
			procDestroyWindow.Call(hwnd)
			return fmt.Errorf("shell: watch session changes: %w", err)
		}
	}

	a.hwnd = hwnd
	theApp = a
	quitRequested.Store(false)

	mainQueue.Lock()
	mainQueue.hwnd = hwnd
	mainQueue.startURL = a.opts.URL
	mainQueue.tasks = nil
	mainQueue.requests = nil
	mainQueue.Unlock()

	return nil
}

// loop runs until the app quits: on request, or when the last window closes
// and there is no tray to keep it running.
func (a *winApp) loop() {
	var m winMsg

	for !a.done() {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)

		switch int32(r) {
		case -1:
			return
		case 0:
			// WM_QUIT. The shell does not post it; ending the loop is decided
			// by done alone.
			continue
		}

		if m.Hwnd == 0 {
			if m.Message == wmApp {
				a.drainWebViews()
			}
			continue
		}

		// As go-webview2's own loop does, so keyboard handling is unchanged.
		root, _, _ := procGetAncestor.Call(m.Hwnd, gaRoot)
		if handled, _, _ := procIsDialogMessage.Call(root, uintptr(unsafe.Pointer(&m))); handled != 0 {
			continue
		}

		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (a *winApp) done() bool {
	return quitRequested.Load() || (len(a.windows) == 0 && a.opts.Tray == nil)
}

// drain runs the queued work. Window requests wait while a window is being
// created: creating one runs a nested message loop until WebView2 is ready,
// and another creation must not start inside it.
func (a *winApp) drain() {
	for {
		mainQueue.Lock()
		tasks := mainQueue.tasks
		mainQueue.tasks = nil
		var requests []windowRequest
		if a.creating == 0 {
			requests = mainQueue.requests
			mainQueue.requests = nil
		}
		mainQueue.Unlock()

		if len(tasks) == 0 && len(requests) == 0 {
			break
		}

		for _, t := range tasks {
			t.run()
		}

		for _, r := range requests {
			r.result <- a.handleRequest(r)
		}
	}

	a.drainWebViews()
}

// drainWebViews runs what go-webview2 queued for each web view.
func (a *winApp) drainWebViews() {
	views := append([]*shellWindow(nil), a.windows...)
	if a.popover != nil {
		views = append(views, a.popover.window)
	}

	for _, sw := range views {
		if sw.closed {
			continue
		}
		for _, fn := range sw.takeDispatched() {
			fn()
		}
	}
}

// wakeForRequests resumes window requests that waited for a creation.
func (a *winApp) wakeForRequests() {
	mainQueue.Lock()
	pending := len(mainQueue.requests) > 0
	hwnd := mainQueue.hwnd
	mainQueue.Unlock()

	if pending && hwnd != 0 {
		procPostMessage.Call(hwnd, wmShellWake, 0, 0)
	}
}

func (a *winApp) handleRequest(r windowRequest) error {
	if a.stopping || quitRequested.Load() {
		return errWindowNotRunning
	}

	a.hidePopover()

	if r.show {
		if sw := a.showTarget(); sw != nil {
			sw.bringToFront()
			return nil
		}
	}

	_, err := a.openWindow(r.address, r.hooks)
	return err
}

// showTarget skips auxiliary windows for ShowWindow and OS links. They still
// receive commands and dialogs when in front. Floating windows are shown by
// the app that placed them.
func (a *winApp) showTarget() *shellWindow {
	if sw := a.frontWindow(); sw != nil && !sw.closed && !sw.auxiliary && !sw.floating {
		return sw
	}
	for i := len(a.windows) - 1; i >= 0; i-- {
		if sw := a.windows[i]; !sw.closed && !sw.auxiliary && !sw.floating {
			return sw
		}
	}
	return nil
}

// referenceWindow is the window a new ordinary window is placed relative to:
// the one in front, or the newest, never a floating one, which sits wherever
// the app put it.
func (a *winApp) referenceWindow() *shellWindow {
	if sw := a.frontWindow(); sw != nil && !sw.closed && !sw.floating {
		return sw
	}
	for i := len(a.windows) - 1; i >= 0; i-- {
		if sw := a.windows[i]; !sw.closed && !sw.floating {
			return sw
		}
	}
	return nil
}

// frontWindow is the window the user worked with last, or the newest one.
func (a *winApp) frontWindow() *shellWindow {
	if a.active != nil && !a.active.closed {
		return a.active
	}

	if n := len(a.windows); n > 0 {
		return a.windows[n-1]
	}

	return nil
}

// finish closes everything once the loop has ended and releases whoever still
// waits on the queue.
func (a *winApp) finish() {
	a.stopping = true

	mainQueue.Lock()
	tasks := mainQueue.tasks
	requests := mainQueue.requests
	mainQueue.hwnd = 0
	mainQueue.startURL = ""
	mainQueue.tasks = nil
	mainQueue.requests = nil
	mainQueue.Unlock()

	for _, t := range tasks {
		if t.cancel != nil {
			t.cancel()
		}
	}

	for _, r := range requests {
		r.result <- errWindowNotRunning
	}

	if a.tray != nil {
		a.tray.remove()
	}

	for _, sw := range append([]*shellWindow(nil), a.windows...) {
		sw.close()
	}

	if a.popover != nil {
		a.popover.window.close()
	}

	if a.opts.OnSystemEvent != nil {
		procWTSUnRegisterSessionNotification.Call(a.hwnd)
	}

	procDestroyWindow.Call(a.hwnd)
	theApp = nil
}

func appWindowProc(hwnd, msg, wp, lp uintptr) uintptr {
	if a := theApp; a != nil && hwnd == a.hwnd {
		if a.opts.OnDisplaysChanged != nil && (msg == wmDisplayChange || (msg == wmSettingChange && wp == spiSetWorkArea)) {
			a.displayEvents.post(a.opts.OnDisplaysChanged)
		}

		if msg == wmHotkey {
			a.hotkey(int(wp))
			return 0
		}

		if handle := a.opts.OnSystemEvent; handle != nil {
			if event, ok := systemEventFor(msg, wp, lp); ok {
				a.systemEvents.post(func() { handle(event) })

				if msg == wmPowerBroadcast {
					return 1 // TRUE: the broadcast is granted
				}
			}
		}

		switch {
		case msg == wmCopyData && a.opts.instance != "":
			return a.receiveBrowserURLs((*copyData)(unsafe.Pointer(lp)))

		case msg == wmShellWake:
			a.drain()
			return 0

		case msg == wmTrayCallback && a.tray != nil:
			a.tray.event(wp, lp)
			return 0

		case a.tray != nil && msg == uintptr(a.tray.taskbarCreated) && msg != 0:
			// Explorer restarted, or the taskbar was recreated for a DPI change.
			a.tray.add()
			return 0

		case (msg == wmDisplayChange || msg == wmSettingChange) && a.tray != nil:
			// A new resolution, or a theme switch that recolors the icon.
			a.tray.refresh()
		}
	}

	r, _, _ := procDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}
