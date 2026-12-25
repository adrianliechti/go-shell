package shell

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework UniformTypeIdentifiers
#include <stdbool.h>
#include <stdlib.h>
#include <stdint.h>

void ShellRun(const char *url, const char *title, int width, int height, int minWidth, int minHeight, int debug, int microphone, int titleBarOverlay, int titleBarHeight, const char *shellEnvironment, const char *fileMenu, uintptr_t shutdownContext, uintptr_t windowContext, const char *trayURL, const void *trayIcon, int trayIconLength, const char *trayTooltip, int trayWidth, int trayHeight, const char *trayEnvironment, int hidden, int zoomCommands, uintptr_t openContext);
void ShellPickPaths(const char *title, const char *name, const char *extensions, bool folder, bool multiple, bool save, uintptr_t ctx);
void ShellMessage(const char *title, const char *message, bool confirm, uintptr_t ctx);
void ShellScheduleNewWindows(void);
void ShellContextMenu(const char *items, uintptr_t ctx);
int ShellOpenWindow(const char *url, uintptr_t windowContext, bool auxiliary);
int ShellShowWindow(const char *url);
void ShellQuit(void);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"runtime/cgo"
	"strings"
	"sync"
	"unsafe"
)

type windowRequest struct {
	address string
	show    bool         // bring an open window to the front instead
	hooks   *windowHooks // the window's renderer and close callback
	result  chan error
}

// AppKit processes pending requests on the main thread. Shutdown takes any
// that are still queued so callers can finish even after the event loop stops.
var windowQueue struct {
	sync.Mutex
	startURL string
	pending  []windowRequest
}

// macApp belongs to the AppKit thread for the duration of Run.
type macApp struct {
	opts Options
}

var darwinApp *macApp

//export shellDidFinishLaunching
func shellDidFinishLaunching() {
	darwinApp.opts.single.ready()
}

func run(opts Options) error {
	darwinApp = &macApp{opts: opts}
	defer func() { darwinApp = nil }()

	url := C.CString(opts.URL)
	defer C.free(unsafe.Pointer(url))

	title := C.CString(opts.Title)
	defer C.free(unsafe.Pointer(title))

	debug := C.int(0)

	if opts.Debug {
		debug = 1
	}
	microphone := C.int(0)
	if opts.Microphone {
		microphone = 1
	}
	overlay := C.int(0)
	if opts.TitleBar.Overlay {
		overlay = 1
	}

	menuJSON, err := json.Marshal(opts.FileMenu)
	if err != nil {
		return err
	}
	menu := C.CString(string(menuJSON))
	defer C.free(unsafe.Pointer(menu))

	environment := C.CString(shellEnvironmentScript("macos", opts.TitleBar.Overlay))
	defer C.free(unsafe.Pointer(environment))

	var shutdownHandle cgo.Handle
	if opts.shutdown != nil {
		shutdownHandle = cgo.NewHandle(opts.shutdown)
		defer shutdownHandle.Delete()
	}

	windowQueue.Lock()
	windowQueue.startURL = opts.URL
	windowQueue.Unlock()
	defer shellDrainWindowRequests(1)

	var (
		trayURL, trayTooltip, trayEnvironment *C.char
		trayIcon                              unsafe.Pointer
		trayWidth, trayHeight                 int
	)
	if opts.Tray != nil {
		trayURL = C.CString(opts.trayURL)
		defer C.free(unsafe.Pointer(trayURL))

		tooltip := opts.Tray.Tooltip
		if tooltip == "" {
			tooltip = opts.Title
		}
		trayTooltip = C.CString(tooltip)
		defer C.free(unsafe.Pointer(trayTooltip))

		// The panel's page has no title bar to draw into.
		trayEnvironment = C.CString(shellEnvironmentScript("macos", false))
		defer C.free(unsafe.Pointer(trayEnvironment))

		trayIcon = C.CBytes(opts.Tray.Icon)
		defer C.free(trayIcon)

		trayWidth, trayHeight = opts.Tray.Width, opts.Tray.Height
	}
	hidden := C.int(0)
	if opts.Hidden {
		hidden = 1
	}
	zoomCommands := C.int(0)
	if opts.ZoomCommands {
		zoomCommands = 1
	}

	// The initial window's hooks go with it; Run releases the renderer of a
	// window that did not open.
	var hooks C.uintptr_t
	if !opts.Hidden {
		hooks = windowHandle(&windowHooks{renderer: opts.Renderer, onClose: opts.OnClose})
	}
	var openHandle cgo.Handle
	if opts.OnOpenURLs != nil {
		openHandle = cgo.NewHandle(opts.OnOpenURLs)
		defer openHandle.Delete()
	}

	C.ShellRun(
		url,
		title,
		C.int(opts.Width),
		C.int(opts.Height),
		C.int(opts.MinWidth),
		C.int(opts.MinHeight),
		debug,
		microphone,
		overlay,
		C.int(opts.TitleBar.Height),
		environment,
		menu,
		C.uintptr_t(shutdownHandle),
		hooks,
		trayURL,
		trayIcon,
		C.int(len(opts.Tray.icon())),
		trayTooltip,
		C.int(trayWidth),
		C.int(trayHeight),
		trayEnvironment,
		hidden,
		zoomCommands,
		C.uintptr_t(openHandle),
	)
	return nil
}

//export shellOpenURLs
func shellOpenURLs(app, window C.uintptr_t, data *C.char) {
	var urls []string
	if json.Unmarshal([]byte(C.GoString(data)), &urls) != nil || len(urls) == 0 {
		return
	}
	var hooks *windowHooks
	if window != 0 {
		hooks = cgo.Handle(window).Value().(*windowHooks)
	}
	hooks.openURLs(cgo.Handle(app).Value().(func([]string)), urls)
}

func newWindow(params map[string]string, hooks *windowHooks) error {
	result, err := enqueueWindow(params, false, hooks)
	if err != nil {
		return err
	}
	return <-result
}

func showWindow(params map[string]string) error {
	result, err := enqueueWindow(params, true, nil)
	if err != nil {
		return err
	}
	return <-result
}

func quit() {
	C.ShellQuit()
}

func enqueueWindow(params map[string]string, show bool, hooks *windowHooks) (<-chan error, error) {
	windowQueue.Lock()
	defer windowQueue.Unlock()
	if windowQueue.startURL == "" {
		return nil, errWindowNotRunning
	}

	address, err := windowURL(windowQueue.startURL, params)
	if err != nil {
		return nil, err
	}

	result := make(chan error, 1)
	windowQueue.pending = append(windowQueue.pending, windowRequest{address: address, show: show, hooks: hooks, result: result})
	if len(windowQueue.pending) == 1 {
		C.ShellScheduleNewWindows()
	}
	return result, nil
}

//export shellDrainWindowRequests
func shellDrainWindowRequests(stopping C.int) {
	windowQueue.Lock()
	if stopping != 0 {
		windowQueue.startURL = ""
	}
	requests := windowQueue.pending
	windowQueue.pending = nil
	windowQueue.Unlock()

	for _, request := range requests {
		if stopping != 0 {
			request.result <- errWindowNotRunning
			continue
		}
		request.result <- openWindow(request.address, request.show, request.hooks)
	}
}

func openWindow(address string, show bool, hooks *windowHooks) error {
	u := C.CString(address)
	defer C.free(unsafe.Pointer(u))
	var ok C.int
	if show {
		ok = C.ShellShowWindow(u)
	} else {
		// The window owns the handle from here; it deletes it as it closes.
		handle := windowHandle(hooks)
		ok = C.ShellOpenWindow(u, handle, C.bool(hooks != nil && hooks.auxiliary))
		if ok == 0 && handle != 0 {
			cgo.Handle(handle).Delete()
		}
	}
	if ok == 0 {
		return errors.New("shell: could not open window")
	}
	return nil
}

// windowHandle passes a window's hooks to AppKit: 0 for none.
// shellWindowClosed deletes it.
func windowHandle(hooks *windowHooks) C.uintptr_t {
	if hooks.empty() {
		return 0
	}
	return C.uintptr_t(cgo.NewHandle(hooks))
}

//export shellWindowClosed
func shellWindowClosed(ctx C.uintptr_t) {
	handle := cgo.Handle(ctx)
	handle.Value().(*windowHooks).closed()
	handle.Delete()
}

func contextMenu(items []MenuItem) (string, error) {
	data, err := json.Marshal(items)
	if err != nil {
		return "", err
	}
	definitions := C.CString(string(data))
	defer C.free(unsafe.Pointer(definitions))

	ch := make(chan string, 1)
	handle := cgo.NewHandle(ch)
	defer handle.Delete()
	C.ShellContextMenu(definitions, C.uintptr_t(handle))
	return <-ch, nil
}

//export shellContextMenuDone
func shellContextMenuDone(command *C.char, ctx C.uintptr_t) {
	var chosen string
	if command != nil {
		chosen = C.GoString(command)
	}
	cgo.Handle(ctx).Value().(chan string) <- chosen
}

func openDialog(d fileDialog) ([]string, error) {
	title := C.CString(d.title)
	name := C.CString(d.name)
	extensions := C.CString(strings.Join(d.extensions, ","))
	defer C.free(unsafe.Pointer(title))
	defer C.free(unsafe.Pointer(name))
	defer C.free(unsafe.Pointer(extensions))

	ch := make(chan string)
	handle := cgo.NewHandle(ch)
	defer handle.Delete()
	C.ShellPickPaths(title, name, extensions, C.bool(d.folder), C.bool(d.multiple), C.bool(d.save), C.uintptr_t(handle))
	var paths []string
	for path := range ch {
		paths = append(paths, path)
	}
	return paths, nil
}

func messageDialog(title, message string, confirm bool) (bool, error) {
	t := C.CString(title)
	m := C.CString(message)
	defer C.free(unsafe.Pointer(t))
	defer C.free(unsafe.Pointer(m))
	ch := make(chan bool, 1)
	handle := cgo.NewHandle(ch)
	defer handle.Delete()
	C.ShellMessage(t, m, C.bool(confirm), C.uintptr_t(handle))
	return <-ch, nil
}

//export shellShutdown
func shellShutdown(ctx C.uintptr_t) {
	if ctx == 0 {
		return
	}
	cgo.Handle(ctx).Value().(func())()
}

//export shellPickedPath
func shellPickedPath(path *C.char, ctx C.uintptr_t) {
	ch := cgo.Handle(ctx).Value().(chan string)
	if path == nil {
		close(ch)
		return
	}
	ch <- C.GoString(path)
}

//export shellMessageDone
func shellMessageDone(ok C.bool, ctx C.uintptr_t) {
	cgo.Handle(ctx).Value().(chan bool) <- bool(ok)
}
