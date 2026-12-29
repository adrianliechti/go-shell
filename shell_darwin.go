package shell

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework UniformTypeIdentifiers
#include "shell_darwin.h"
*/
import "C"

import (
	"cmp"
	"encoding/json"
	"errors"
	"runtime/cgo"
	"strings"
	"sync"
	"unsafe"
)

type mainRequest struct {
	run    func() error
	result chan error
}

// The queue belongs to AppKit. Closing it on shutdown unblocks every caller
// even when the event loop stops before the next dispatch.
var mainQueue struct {
	sync.Mutex
	open    bool
	pending []mainRequest
}

// macApp belongs to the AppKit thread for the duration of Run.
type macApp struct {
	opts          Options
	hotkeys       macHotkeys
	displayEvents callbacks
	systemEvents  callbacks
	trayEvents    callbacks
}

var darwinApp *macApp

//export shellDidFinishLaunching
func shellDidFinishLaunching() {
	darwinApp.opts.single.ready()
}

// cStrings owns the temporary C strings in an options struct. AppKit copies
// any values it needs to retain before the call returns.
type cStrings []*C.char

func (s *cStrings) add(value string) *C.char {
	p := C.CString(value)
	*s = append(*s, p)
	return p
}

func (s *cStrings) free() {
	for _, p := range *s {
		C.free(unsafe.Pointer(p))
	}
}

func run(opts Options) error {
	darwinApp = &macApp{opts: opts}
	defer func() { darwinApp = nil }()
	defer darwinApp.hotkeys.close()

	appMenu, err := json.Marshal(opts.AppMenu)
	if err != nil {
		return err
	}
	fileMenu, err := json.Marshal(opts.FileMenu)
	if err != nil {
		return err
	}
	var str cStrings
	defer str.free()
	config := C.ShellAppOptions{
		url: str.add(opts.URL), title: str.add(opts.Title),
		appMenu: str.add(string(appMenu)), fileMenu: str.add(string(fileMenu)),
		environment:    str.add(shellEnvironmentScript("macos", opts.TitleBar.Overlay)),
		titleBarHeight: C.int(opts.TitleBar.Height),
		debug:          C.bool(opts.Debug), hidden: C.bool(opts.Hidden),
		zoomCommands: C.bool(opts.ZoomCommands), microphone: C.bool(opts.Microphone),
		closeCommands: C.bool(opts.CloseCommands),
		systemEvents:  C.bool(opts.OnSystemEvent != nil),
	}
	if opts.shutdown != nil {
		handle := cgo.NewHandle(opts.shutdown)
		defer handle.Delete()
		config.shutdownContext = C.uintptr_t(handle)
	}
	if opts.OnOpenURLs != nil {
		handle := cgo.NewHandle(opts.OnOpenURLs)
		defer handle.Delete()
		config.openContext = C.uintptr_t(handle)
	}
	if t := opts.Tray; t != nil {
		config.trayURL = str.add(opts.trayURL)
		config.trayTooltip = str.add(cmp.Or(t.Tooltip, opts.Title))
		config.trayEnvironment = str.add(shellEnvironmentScript("macos", false))
		config.trayIcon = C.CBytes(t.Icon)
		defer C.free(config.trayIcon)
		config.trayIconLength = C.size_t(len(t.Icon))
		config.trayWidth, config.trayHeight = C.int(t.Width), C.int(t.Height)
		config.preloadTrayPopover = C.bool(t.preloadPopover())
		items, err := json.Marshal(t.Menu)
		if err != nil {
			return err
		}
		config.trayMenu = str.add(string(items))
	}

	mainQueue.Lock()
	mainQueue.open = true
	mainQueue.Unlock()
	defer shellDrainMain(1)

	if !C.ShellRun(&config) {
		return errors.New("shell: could not start the macOS app")
	}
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

func requestWindow(hooks *windowHooks, show bool) error {
	return runOnMain(func() error { return openWindow(hooks, show) })
}

func quit() {
	C.ShellQuit()
}

func runOnMain(fn func() error) error {
	result, err := enqueueMain(fn)
	if err != nil {
		return err
	}
	return <-result
}

func enqueueMain(fn func() error) (<-chan error, error) {
	mainQueue.Lock()
	defer mainQueue.Unlock()
	if !mainQueue.open {
		return nil, errWindowNotRunning
	}
	result := make(chan error, 1)
	mainQueue.pending = append(mainQueue.pending, mainRequest{run: fn, result: result})
	if len(mainQueue.pending) == 1 {
		C.ShellScheduleMain()
	}
	return result, nil
}

//export shellDrainMain
func shellDrainMain(stopping C.int) {
	mainQueue.Lock()
	if stopping != 0 {
		mainQueue.open = false
	}
	requests := mainQueue.pending
	mainQueue.pending = nil
	mainQueue.Unlock()

	for _, r := range requests {
		if stopping != 0 {
			r.result <- errWindowNotRunning
		} else {
			r.result <- r.run()
		}
	}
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

//export shellDisplaysChanged
func shellDisplaysChanged() {
	if fn := darwinApp.opts.OnDisplaysChanged; fn != nil {
		darwinApp.displayEvents.post(fn)
	}
}

func setTrayMenu(items []MenuItem) error {
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	return runOnMain(func() error {
		if err := darwinApp.opts.Tray.checkMenuReceiver(items); err != nil {
			return err
		}
		menu := C.CString(string(data))
		defer C.free(unsafe.Pointer(menu))
		C.ShellSetTrayMenu(menu)
		return nil
	})
}

func toggleTrayPopover() error {
	return runOnMain(func() error {
		if darwinApp.opts.Tray == nil {
			return errNoTray
		}
		if !C.ShellToggleTrayPopover() {
			return errWindowNotRunning
		}
		return nil
	})
}

//export shellTrayClick
func shellTrayClick(right C.bool) C.bool {
	if fn := darwinApp.opts.Tray.clickHandler(bool(right)); fn != nil {
		darwinApp.trayEvents.post(fn)
		return true
	}
	return false
}

//export shellTrayCommand
func shellTrayCommand(value *C.char) {
	if fn := darwinApp.opts.Tray.OnMenuCommand; fn != nil {
		command := C.GoString(value)
		darwinApp.trayEvents.post(func() { fn(command) })
	}
}
