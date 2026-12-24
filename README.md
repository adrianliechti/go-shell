# go-shell

A minimal desktop shell for local web apps. Each native window hosts the
platform web view — WKWebView on macOS, WebView2 on Windows 11. No JavaScript
bridge, no framework; the hosted app talks to its backend over plain HTTP and
WebSocket. Links leaving the app's origin open in the default browser.

## Usage

```go
package main

import (
	"log"
	"net/http"

	shell "github.com/adrianliechti/go-shell"
)

func main() {
	var handler http.Handler // your app

	err := shell.Run(shell.Options{
		Title:   "App",
		Handler: handler, // served on a loopback listener; or set URL instead

		Width:  1280,
		Height: 800,
		OnShutdown: func() {
			// Stop background work and close child processes.
		},

		TitleBar: shell.TitleBarOptions{Overlay: true},
		FileMenu: []shell.MenuItem{
			{Title: "New File...", Command: "new-file", Key: "n"},
			{Title: "Save", Command: "save", Key: "s", Disabled: true},
		},
	})

	if err != nil {
		log.Fatal(err)
	}
}
```

`shell.Run` must be called from the main goroutine (the native event loop
runs on the main thread) and blocks until the last window closes.

`OnShutdown`, when set, runs exactly once after the user closes the last window
or quits the app and before `Run` returns. On macOS, the native event loop remains
responsive while the callback runs, so bounded backend cleanup does not make
the app appear hung while it is quitting.

The window is a complete little browser shell: native JavaScript dialogs
(`alert`/`confirm`/`prompt`), file pickers (`<input type="file">`), downloads
to the Downloads folder (server attachments as well as blob/`download`
anchors), page zoom, reload, and a menu bar / dark-mode aware chrome. Try it:

```
cd example && task run
```

The Go backend can open native dialogs on the active window. Call these
from a request handler or another goroutine while `Run` is active. The main
goroutine runs the window's event loop. Each call waits for the user. Only
one dialog can be open at a time.

```go
files, err := shell.PickFiles(shell.FilePickerOptions{
    Title: "Choose images", Multiple: true, Extensions: []string{"png", "jpg"},
})
folder, err := shell.PickFolder("Open Workspace")
path, err := shell.SaveFile(shell.SaveFileOptions{Title: "Export", Name: "report.csv"})
ok, err := shell.Confirm("Replace report?", "The previous report will be lost.")
err = shell.ShowMessage("Export", "Report saved.")
```

Cancellation returns no error and an empty selection or `false`.
`SaveFile` only chooses a destination. Your code writes the file.

### Clipboard

Use `WriteClipboard` and `ReadClipboard` from a worker goroutine while
`Run` is active. A single clipboard item can offer several representations.
The receiving app chooses the format it understands.

```go
err := shell.WriteClipboard(shell.ClipboardItem{
    "text/plain": []byte("Hello"),
    "text/html": []byte("<strong>Hello</strong>"),
    "application/x-myapp": []byte{1, 2, 3},
})
item, err := shell.ReadClipboard()
```

Use lowercase MIME types without parameters and UTF-8 text. Plain text,
HTML fragments, RTF (`text/rtf`) and PNG use native clipboard formats. Other
types round-trip between go-shell apps in one private format. Reading returns
the supported representations of the first item. The API is only available
to Go code. It does not grant clipboard permissions to the web view.

#### Borrowing the clipboard

An app that pastes text by putting it on the clipboard should leave the clipboard as it found it. `SnapshotClipboard` copies every format on it, those `ReadClipboard` does not know included: file lists, DIB images, formats other apps registered. `Restore` puts them back, in their order.

```go
keep, err := shell.SnapshotClipboard()
err = shell.WriteClipboard(shell.ClipboardItem{"text/plain": []byte(text)})
mine := shell.ClipboardSequence() // the number the system raised for that write

// ... send Ctrl+V, wait for the target to read it ...

if shell.ClipboardSequence() == mine { // nobody copied anything since
    err = keep.Restore()
}
```

`ClipboardSequence` rises whenever the clipboard changes, whoever changes it, so comparing it tells you whether the clipboard still holds what you wrote: restoring would otherwise discard what the user copied meanwhile. `Skipped` names the formats a snapshot could not copy, such as virtual files offered through a stream; a snapshot also leaves out clipboards above 256 MiB. A format that cannot be put back does not stop the others, and the error says how many failed. Windows only.

### Additional windows

Call `NewWindow` from a request handler to open another window at the app's
original address. Supplied parameters replace matching query keys and the page
can read them from `location.search`. The shell reserves `shell_token`.

```go
err := shell.NewWindow(map[string]string{"document": "notes.md"})
```

`NewWindow` returns when the native window opens, or returns an error if the
app is shutting down. All windows share the app's handler and session. Without
a tray (below) the app quits when the last window closes. On macOS each window
takes its page's `<title>` for the Window menu; on Windows windows are titled
`Title`, or `WindowOptions.Title` (see [Per-window options](#per-window-options)).

`OpenWindow` opens one with options: its own `Renderer` for
[native surfaces](#native-drawing-surfaces), attached before the page loads,
and `OnClose`, which runs on a goroutine of its own after the window closed.
Give each window an ID in its params so the handler can tell which renderer a
request belongs to.

```go
r := new(shell.Renderer)
renderers.Store("2", r)
err := shell.OpenWindow(shell.WindowOptions{
    Params:   map[string]string{"window": "2"},
    Renderer: r,
    OnClose:  func() { renderers.Delete("2") },
})
```

### Receiving browser links

To offer an app as a web browser, call `RunBrowser` on the main goroutine.
Use the same ID as in `appbundle`. Open the profile inside the callback so
registration and secondary Windows launches leave it alone.

```go
err := shell.RunBrowser(shell.BrowserOptions{
    ID: "com.example.browser", Name: "Example Browser",
    Description: "Browse the web with Example",
}, func(args []string) shell.Options {
    app := newBrowser(args)
    return shell.Options{
        Title: "Example Browser", Handler: app,
        OnOpenURLs: app.queueURLs, OnShutdown: app.close,
    }
})
```

`OnOpenURLs` runs on the native thread and can receive a batch before
the first page loads. Queue the addresses for the UI and return promptly.
Use `WindowOptions.OnOpenURLs` to route links to a particular window when
it is in front. The shell skips auxiliary windows. When none of the main
windows remain, the app callback can open one from a goroutine.

- On macOS, pass `-browser` to `appbundle` to advertise HTTP, HTTPS, HTML
  and XHTML in the signed bundle. Launch Services delivers the URLs.
- On Windows, run the installed executable with `--register-browser` after
  installation and `--unregister-browser` before removal. Both commands
  apply to the current user. Further launches forward links to the running
  instance for the same `BrowserOptions.Profile`.

The user chooses their default browser in system settings.

### Window handles

`CreateWindow` opens a window like `OpenWindow` and returns a `*Window` to
control it later. This is for apps that keep a window around, such as a
launcher that appears on a hotkey and disappears when it loses focus.

```go
// The first focus change arrives while the window opens, before CreateWindow
// returns, so the callback must cope with the handle not being stored yet.
var launcher atomic.Pointer[shell.Window]

w, err := shell.CreateWindow(shell.WindowOptions{
    HideOnClose: true, // the close button hides the window instead
    OnFocusChange: func(focused bool) {
        if w := launcher.Load(); w != nil && !focused {
            w.Hide()
        }
    },
})
launcher.Store(w)

w.Show()   // visible, restored if minimized, in front
w.Hide()   // off screen, page and state kept
w.Close()  // destroys it, also with HideOnClose
w.Visible()
w.Handle() // the HWND, for Win32 calls the shell does not wrap
```

With `HideOnClose` the app keeps running while the window exists, until
`Quit` or `Window.Close`. `OnFocusChange` callbacks run one at a time, in
order, on a goroutine of their own. Methods after the window closed return
`ErrWindowClosed`; `Close` is then a no-op. Window handles are available on
Windows. On macOS `CreateWindow` returns `errors.ErrUnsupported`, as do
`OpenWindow` with `HideOnClose` or `OnFocusChange`.

### Per-window options

A window can differ from the app's defaults in `Options`. Zero values keep
the default.

```go
shell.OpenWindow(shell.WindowOptions{
    Title:      "Settings",
    Path:       "/settings",             // instead of the start page
    Params:     map[string]string{"tab": "audio"},
    Width:      520, Height: 640,
    MinWidth:   400, MinHeight: 480,
    MaxWidth:   800, MaxHeight: 900,    // one axis alone is fine
    Fixed:      false,                  // true: no sizing frame or maximize
    Microphone: true,                   // only this window may capture audio
})
```

`Path` must be an absolute path on the app's origin (`/settings`, not a URL,
query or fragment; use `Params` for the query). A window that sets `Width` or
`Height` keeps that size when it opens next to another window instead of
taking that window's size. `Microphone` can add the permission to one window
while `Options.Microphone` stays off, but cannot take it away from a window
when the option is on. `Fixed` cannot be combined with `TitleBar.Overlay`.
Like window handles, these are available on Windows; elsewhere setting one
makes `OpenWindow` and `CreateWindow` return `errors.ErrUnsupported`.

### Window bounds

`Window.Bounds` and `Window.SetBounds` read and set the window's outer
rectangle in screen pixels. They are not scaled by the display's DPI and use
the virtual screen's origin, the top-left of the primary display, so a display
to its left has negative X. `SetBounds` also works while the window is hidden,
without showing it, and on a maximized or minimized window it changes the
rectangle the window returns to.

```go
r, _ := w.Bounds()
w.SetBounds(shell.Rect{X: r.X + 40, Y: r.Y, Width: r.Width, Height: r.Height})
```

Three options shape where a window may be:

```go
shell.CreateWindow(shell.WindowOptions{
    // Dragging cannot take the window off the work area (the display minus
    // the taskbar) of the display under the pointer. The insets are margins,
    // such as a transparent shadow, that may reach past the edge.
    KeepInWorkArea: true,
    WorkAreaInsets: shell.Insets{Top: 20, Right: 20, Bottom: 20, Left: 20},

    // The window that opens while no other is open restores its last
    // position and saves it when it closes; this turns that off.
    NoSavedPlacement: true,
})
```

`SetBounds` is not limited by `KeepInWorkArea`: it limits the user, not the
app. A window that sets `Width` or `Height` keeps that size when it cascades.

### Displays

`Displays` lists the connected monitors in the same screen pixels as
`Window.Bounds`, so a window and a display can be compared directly.
`DisplayAt` finds the display that holds a point, or the nearest one, and
`CursorPosition` is the pointer. They can be called from any goroutine.

```go
at, _ := shell.CursorPosition()
d, _ := shell.DisplayAt(at)

// Centered in the work area of the display under the pointer.
w.SetBounds(shell.Rect{
    X:      d.WorkArea.X + (d.WorkArea.Width-640)/2,
    Y:      d.WorkArea.Y + d.WorkArea.Height/5,
    Width:  640,
    Height: 400,
})
```

A `Display` has `Bounds`, `WorkArea` (without the taskbar), `Scale` (1.5 for
150%) and `Primary`. `Options.OnDisplaysChanged` runs when a display is
added, removed, rearranged or changes resolution, or when the taskbar changes
a work area; read the new layout with `Displays`. Windows only, like window
handles.

### Floating windows

A launcher, a status pill or an overlay is a window the app places itself and
that does not behave like a document window. These options build one:

```go
w, err := shell.CreateWindow(shell.WindowOptions{
    Path:        "/launcher",
    Hidden:      true,  // load the page now, show it on a hotkey
    Frameless:   true,  // no title bar or border: the page fills the window
    Transparent: true,  // transparent page pixels show what is behind
    AlwaysOnTop: true,
    SkipTaskbar: true,  // no taskbar button, not in Alt+Tab
    NoActivate:  true,  // clicking or showing never takes the keyboard focus
    Width:       640, Height: 400,
})

w.SetBounds(shell.Rect{X: 640, Y: 200, Width: 640, Height: 400})
w.ShowInactive() // visible, and the app the user is typing in keeps the focus
```

`Hidden` opens the window without showing it, but its page loads, so the first
`Show` or `ShowInactive` has nothing left to wait for. It needs `CreateWindow`:
`OpenWindow` returns no handle to show it with. `Show` activates a window
unless it was opened with `NoActivate`, which makes `Show` behave like
`ShowInactive`. Creating a window with `NoActivate` or `Hidden` gives the focus
back to where it was, if opening it moved the focus to one of the app's own
windows.

`Transparent` needs `Frameless` and a page whose background is transparent
(`background: transparent`); the window composites it with per-pixel alpha, so
the page draws its own shadow and rounded corners. A frameless window has no
frame to drag by and cannot be resized by the user; move it with `SetBounds`.
`Frameless` cannot be combined with `TitleBar.Overlay`.

A floating window is not placed like a document window: it does not cascade,
does not restore or save a position, is never the target of `ShowWindow` (the
tray's call), and a new document window does not open next to it. Like window
handles, these options are available on Windows.

#### Click-through

An overlay that must not block the app under it passes the mouse through
itself, except where it has controls of its own:

```go
w.SetInteractiveRegions([]shell.Rect{
    {X: 8, Y: 8, Width: 120, Height: 36},   // pixels of the window, 0,0 = its top-left
})
w.SetClickThrough(true)
```

Everything outside the regions is click-through, for windows of other apps too;
without regions the whole window is. A page's CSS pixels count as
`devicePixelRatio` pixels each, so measure its buttons with
`getBoundingClientRect()` and multiply. `SetInteractiveRegions` can follow the
page as its layout changes. Windows delivers no mouse messages to a
click-through window, so the shell follows the pointer instead and switches the
window at the edge of a region. That takes up to about 16 ms: a click in the very
first moment after the pointer enters a region can still reach the window behind.
While a mouse button is held nothing changes, so a drag that starts on a control
and leaves its region carries on, and one that starts outside belongs to the
window behind. This works together with `Transparent`.

### Context menus

`ShowContextMenu` opens a native context menu at the mouse pointer and waits
for the user, like Electron's `Menu.popup`. It returns the chosen item's
`Command`, or `""` when the user dismissed the menu. Call it from a handler
when the page reports a right-click, after its `contextmenu` listener let the
event through:

```go
command, err := shell.ShowContextMenu([]shell.MenuItem{
    {Title: "Open Link in New Window", Command: "open-window"},
    {Title: "Copy Link Address", Command: "copy-link"},
    {Separator: true},
    {Title: "Paste", Command: "paste", Disabled: true},
})
```

macOS shows an `NSMenu` in the appearance of the window under the pointer.
Windows shows a Win32 popup menu, which Windows 11 draws with rounded corners,
in the light or dark app theme. Items show their `Title`; `Key` and its
modifiers are ignored. Only one menu or dialog is open at a time.

`TitleBar.Overlay` lets the page draw where the title bar would be, so a tab
strip or toolbar can sit in the window chrome itself. Mark drag regions in CSS
while leaving interactive children unmarked:

```css
.titlebar { --shell-window-drag: drag; }
.titlebar button { --shell-window-drag: no-drag; }
```

Dragging a marked region moves the window and double-clicking it maximizes or
restores. On Windows, right-clicking it also opens the window's system menu.

The window controls retain their platform behaviour — on macOS the traffic
lights float over the content, in the middle of the title bar (macOS keeps
them there; a strip of about 40 points gets the taller title bar of an empty
compact toolbar, as Safari's compact tabs, so they sit in its middle), and on
Windows the shell draws minimize,
maximize/restore and close at the trailing edge, including the Windows 11 Snap
Layouts flyout. Because they sit inside the page's layout, the shell publishes
their measured bounds plus a small safety gutter as CSS custom properties on the
document element:

```css
.titlebar {
  height: var(--shell-titlebar-height, 40px);
  padding-left: var(--shell-titlebar-inset-left, 0px);
  padding-right: var(--shell-titlebar-inset-right, 0px);
}
```

On macOS the left inset is populated; on Windows the right inset is populated.
They update on resize, maximize/full-screen and scale/DPI changes;
`html[data-shell-window]` is `maximized` or `normal`, and
`html[data-window-chrome]` identifies `macos-overlay` or `windows-overlay`.
`TitleBar.Height` overrides the default platform strip height.

The same information is available without URL flags through the read-only
JavaScript host object, which is injected at document start:

```js
window.shell.platform                 // "macos" or "windows"
window.shell.titleBar.overlay         // true when content enters the title bar
window.shell.titleBar.height          // current height in CSS pixels
window.shell.titleBar.insets.left     // macOS controls + safety gutter
window.shell.titleBar.insets.right    // Windows controls + safety gutter
window.shell.titleBar.maximized

window.addEventListener("shell:titlebar-change", ({ detail }) => {
  layoutTitleBar(detail.insets);
});
```

The CSS properties and data attributes mirror this object for layouts that do
not need JavaScript.

`FileMenu` prepends application commands to the native File menu. A selection
dispatches a `shell:command` event in the page:

```js
window.addEventListener("shell:command", (event) => {
  if (event.detail === "save") saveCurrentDocument();
});

window.dispatchEvent(new CustomEvent("shell:command-state", {
  detail: { command: "save", enabled: hasUnsavedChanges },
}));
```

On macOS, `Key` uses Command as the primary modifier; `Shift`, `Alt`, and
`Control` add modifiers. `Disabled` sets the initial state; publish a
`shell:command-state` event when it changes. Use `{Separator: true}` to group
commands. Windows applications own their title-bar menu and keyboard commands;
the published insets let that UI avoid the native window controls.

The View menu's Actual Size, Zoom In and Zoom Out zoom the web view. An app
that zooms its content itself, such as a browser zooming the page it shows
but not its toolbar, sets `ZoomCommands`: the items then dispatch
`shell:command` events with `"actual-size"`, `"zoom-in"` and `"zoom-out"`.
On Windows the web view then leaves Ctrl with +, − or 0 and with the mouse
wheel to the page.

With `Handler`, the loopback listener is guarded by a per-run random token:
the window's first navigation exchanges it for an HttpOnly, SameSite=Strict
session cookie, and requests without it are rejected with 401. Other local
processes and web pages in browsers (CSRF, DNS rebinding) cannot reach the
handler — but this also means the app's URL is not usable in an outside
browser. With `URL`, protecting the server is the caller's responsibility.

### Menu bar and tray

`Tray` puts an icon in the macOS menu bar or the Windows notification area.
Clicking it toggles a popover: a web view of the app's address with
`Tray.Params` added to its query, so the handler can serve a menu page. The
popover stays loaded while hidden and opens instantly; its page sees
`visibilitychange` and can refresh then. It closes on a click elsewhere, on
Escape (unless the page handles the key with `preventDefault`), and when the
app opens or shows a window.

```go
err := shell.Run(shell.Options{
	Title:   "Example",
	Handler: mux,

	Tray: &shell.TrayOptions{
		Icon:   icon, // template PNG, 36x36
		Params: map[string]string{"tray": "1"},
		Width:  340,
		Height: 560,
	},
})
```

The icon is a template: only its alpha channel counts. macOS tints it for the
menu bar; Windows draws it white on a dark taskbar and black on a light one.
The popover is `Width` wide and as tall as the page's root element, up to
`Height`; a longer page scrolls. On macOS the menu material shows through a
transparent page background.

With a tray the app keeps running after its last window closes, and on macOS
its Dock icon shows only while a window is open. `Hidden` starts with the icon
alone. `ShowWindow(params)` brings the front window forward, restoring it if
minimized, or opens one with `params` when none is open. It skips windows
opened with `WindowOptions.Auxiliary`, so a chat or inspector can stay
open while the tray shows the main window. On macOS reopening the app
from the Dock or Finder does the same. `Quit` closes the windows, runs
`OnShutdown` and ends the app.

#### Click handler and native menu (Windows)

Instead of the popover, the tray can call into the app, and a right click can
open a native menu:

```go
Tray: &shell.TrayOptions{
        Icon:    icon,
        OnClick: func() { shell.ShowWindow(nil) }, // no popover is created
        Menu: []shell.MenuItem{
                {Title: "Settings", Command: "settings"},
                {Separator: true},
                {Title: "Quit", Command: "quit"},
        },
        OnMenuCommand: func(command string) {
                if command == "quit" {
                        shell.Quit()
                }
        },
},
```

`OnClick` and `OnMenuCommand` run on a goroutine of their own, in order, so
they may call `ShowWindow`, `Quit` and the other functions that must not run
on the main goroutine. Of a menu item only `Title`, `Command`, `Disabled` and
`Separator` count, and every item needs a `Title` and a `Command`: an empty
command means the user dismissed the menu. A right click on an icon without a
`Menu` does what a left click does. `SetTrayMenu` replaces the menu while the
app runs, for example to show or hide an item. These options are available on
Windows; on macOS they make `Run` return `errors.ErrUnsupported`.

### Global hotkeys

`RegisterHotkey` makes a shortcut work in every app, also while none of your
windows is focused:

```go
hk, err := shell.RegisterHotkey("Alt+Space", func() { toggleLauncher() })
if err != nil {
        // another app, or Windows itself, already uses it
}

defer hk.Unregister()
```

A shortcut is any of `Ctrl`, `Alt`, `Shift` and `Win` (also `Control`, `Option`,
`Super`, `Cmd`), then one key: a letter or digit, `F1` to `F24`, or a name such as
`Space`, `Enter`, `Tab`, `Esc`, `Delete`, `PageUp`, `Left` or `PrintScreen`. The
function runs on a goroutine of its own, one call at a time and in order, and
holding the keys down does not repeat it. Only one app can hold a shortcut: when
it is taken, `RegisterHotkey` returns an error and registers nothing. Windows
keeps some for itself, such as `Ctrl+Alt+Delete`. Like `NewWindow` it must be
called while `Run` is active and never from the main goroutine. Windows only.

### Single instance

An app that should run once per user, with a tray icon for example, names itself:

```go
err := shell.Run(shell.Options{
        Title:          "Example",
        Handler:        mux,
        SingleInstance: "com.example.app",
        OnSecondInstance: func(args []string) {
                // Another copy was started and turned away: args are its
                // os.Args[1:]. Show the app, or act on a command.
                shell.ShowWindow(nil)
        },
})

if errors.Is(err, shell.ErrAlreadyRunning) {
        return // the first copy has the arguments; this one just exits
}
```

The first copy holds a lock Windows releases when the process ends, however it
ends, and listens on a named pipe that only the same user can open and that
refuses remote clients. A later copy sends its arguments through the pipe, waits
for the first to confirm, and `Run` returns `ErrAlreadyRunning`. Each user
session has its own app: the lock and the pipe are per user and session.
`OnSecondInstance` runs on a goroutine of its own, one call at a time and in
order, after the first window is open, so a copy started during startup is not
lost. The arguments come from any process of the same user, so treat them as
untrusted input, and a message over 1 MiB is refused. Windows only.

### App identity and the taskbar badge

`AppUserModelID` names the app for the taskbar: the buttons of all its windows
group under it, and a pinned shortcut, toast notifications and jump lists find
it. Use the ID of the app's Start menu shortcut, in the form `Company.Product`:
at most 128 characters, no spaces. It is set before the first window exists.

```go
err := shell.Run(shell.Options{
	Title:          "Example",
	Handler:        mux,
	AppUserModelID: "Example.App",
})
```

A window can carry a small badge over its taskbar button, for a count, an alert
or a state. The badge is a PNG, drawn at the size of a small icon with its
colors kept, and the description is what a screen reader announces. An empty
PNG removes it.

```go
err := w.SetOverlayIcon(redDot, "3 unread")
err = w.SetOverlayIcon(nil, "") // clear
```

The window needs a taskbar button: not one opened with `SkipTaskbar`. The
taskbar may take a moment to know a window just shown, and answers with an
error until then. Windows only.

### System events

`OnSystemEvent` reports what happens to the machine around the app:

```go
err := shell.Run(shell.Options{
Title:   "Example",
Handler: mux,
OnSystemEvent: func(e shell.SystemEvent) {
switch e {
case shell.SystemThemeChanged:
dark := shell.DarkMode() // the Windows apps theme, read again
case shell.SessionConnected:
// A remote session reconnected: draw again what lived on the old display.
case shell.SystemResumed:
// Reconnect what the sleep broke.
}
},
})
```

The events are `SystemThemeChanged` (light or dark theme, accent color), `SessionLocked` and `SessionUnlocked`, `SessionConnected` and `SessionDisconnected` (the console or a remote client, for Remote Desktop and Windows 365 sessions, which come back with new display surfaces), and `SystemSuspending` and `SystemResumed`. A resume is reported once, whether or not the user was there to cause it. Calls run one at a time, in order, on a goroutine of their own. Windows only.

### External web apps

A tool that runs on its own local port, such as a CLI that serves a web UI, can open in a window of the app without becoming part of it. An `External` window is a plain browser: it has none of the app's bridge, title bar overlay or permissions, and its web profile is separate from the app's.

```go
w, err := shell.CreateWindow(shell.WindowOptions{
External: true,
Title:    "Prism",
Loading:  "Starting Prism", // read by screen readers
})
// The window shows a spinner while the tool starts.

if err := startTool(); err != nil {
w.ShowError("Unable to start Prism", err.Error())
} else {
w.Navigate("http://127.0.0.1:9000/")
}
```

The separate profile matters: cookies are not scoped by port, so in the app's own profile the session cookie of the app's loopback server would be sent to every other web app on `127.0.0.1`. The window stays on the origin of the address it loaded; a link to another origin, a redirect or a popup to one opens in the default browser, and a popup to the same origin loads in the window. `ShowLoading` and `ShowError` replace the page at any time, in the colors of the Windows theme. `Navigate` accepts only `http` and `https` addresses without credentials. An external window needs `CreateWindow`, and cannot be combined with `Path`, `Params`, `Renderer` or `Microphone`. Windows only.

### Page events and the console

`OnPageEvent` and `OnConsole` tell the Go side what happens inside a window's page, for logs and for recovering from a failure:

```go
err := shell.Run(shell.Options{
Title:   "Example",
Handler: mux,
OnPageEvent: func(e shell.PageEvent) {
switch e.Kind {
case shell.PageLoadFailed:
log.Printf("%s did not load: %s", e.URL, e.Detail)
case shell.PageCrashed:
// The renderer is gone: load the page again.
}
},
OnConsole: func(m shell.ConsoleMessage) {
log.Printf("[page][%s] %s (%s:%d)", m.Level, m.Text, m.Source, m.Line)
},
})
```

A page event is `PageLoaded`, `PageLoadFailed` (with the reason as WebView2 reports it, `Unknown` for a refused connection), `PageCrashed` (the renderer or the browser process of the web view exited) or `PageUnresponsive`. Only pages of the web are reported: not the shell's own status pages, and not a navigation the shell sends to the default browser. The console carries what the page logs with `console.*` and the exceptions it does not catch, each cut at 4 KiB; the text is the page's, so treat it as untrusted. At most 1000 messages wait for the callback: a page that logs in a loop cannot grow the app's memory. The handlers in `Options` apply to every window that sets no `OnPageEvent` or `OnConsole` in its `WindowOptions`; calls run one at a time and in order on a goroutine of their own. The console is read through the DevTools protocol, which WebView2 offers whether or not developer tools are enabled. Windows only.

## Native drawing surfaces

For a chart, video player, editor or other pixel content, pass a zero-value
`Renderer` to `Run` and create a surface once the initial window has opened.
Further windows get their own with `OpenWindow`.
The web view handles layout and input. Native layers display above it and
pass pointer events through to the HTML underneath. macOS uses Core Animation
and IOSurface. Windows uses DirectComposition and Direct3D 11. Videos
(below) play with AVFoundation on macOS and Media Foundation on Windows.

```go
var renderer shell.Renderer
// Give your handler access to renderer before starting the window.
err := shell.Run(shell.Options{Title: "Charts", Handler: mux, Renderer: &renderer})
```

For example, a handler can keep one surface for the lifetime of a chart.
This draws a bitmap, then moves and enlarges it without another upload.

```go
func showChart(r *shell.Renderer, img *image.RGBA, clip image.Rectangle) (*shell.Surface, error) {
    s, err := r.NewSurface()
    if err != nil {
        return nil, err
    }
    layer := shell.Layer{ID: 1, Bounds: img.Rect, Size: img.Rect.Size(), Updates: []*image.RGBA{img}}
    if err := s.Present(clip, []shell.Layer{layer}); err != nil {
        s.Close()
        return nil, err
    }
    layer.Bounds = image.Rect(8, 8, 8+2*img.Rect.Dx(), 8+2*img.Rect.Dy())
    layer.Updates = nil
    if err := s.Present(clip, []shell.Layer{layer}); err != nil {
        s.Close()
        return nil, err
    }
    return s, nil // call s.Close() when the chart is removed
}
```

- The clip rectangle uses device pixels from the top left of the web view.
  To align it with HTML, multiply the edges from `getBoundingClientRect()`
  by `devicePixelRatio` and round. Update it on layout or display changes.
  Layer bounds use the same units relative to the clip's top left.
- Each call describes all layers in paint order. IDs are local to the
  surface. Omit a layer to release it. To hide a surface and retain its
  images, present the same layers with an empty clip. Newer surfaces appear
  above older surfaces.
- Use premultiplied `image.RGBA` with a zero origin for the first upload or
  when the source size changes. Later updates can be subimages, including
  padded rows. Their rectangles select the pixels to replace. Go buffers
  can be reused when `Present` returns.
- A renderer belongs to one window at a time: the initial window, or the one
  `OpenWindow` opened with it. Its methods are safe to call from a handler or
  worker goroutine. If native setup fails, `NewSurface` returns an error and
  the web app continues running. A backend error from `Present` closes that
  surface. Closing the window releases all surfaces.

### Video

A `Video` plays coded audio and video natively: the platform decodes the
samples and presents them on the video's clock, the audio through the
default output and the frames in a surface layer. macOS decodes with
VideoToolbox and AudioToolbox (H.264, HEVC, and VP9 and AV1 where the Mac
decodes them in hardware; AAC, MP3, Opus). Windows plays them with Media
Foundation's Media Engine, which reads the samples from a media source the
shell implements and shows its swap chain through DirectComposition (H.264,
AAC and MP3 always; HEVC, VP9 and AV1 with their Store extensions; Opus).

```go
v, err := renderer.NewVideo([]shell.MediaTrack{
    {Video: true, Codec: "avc1.64001f", Config: avcC, Timescale: 90000, Width: 1280, Height: 720},
    {Codec: "mp4a.40.2", Config: esDescriptor, Timescale: 44100, SampleRate: 44100, Channels: 2},
})
v.Enqueue(0, samples) // coded samples in decoding order, a few seconds ahead
v.SetPlayback(shell.Playback{Time: 0, Rate: 1, Volume: 1})
// Show its frames among a surface's layers, in paint order:
s.Present(clip, []shell.Layer{background, {ID: 9, Bounds: box, Video: v, Fit: shell.FitContain}, controls})
```

- Tracks name their codec with RFC 6381 strings and carry their MP4
  decoder configuration (avcC, hvcC, vpcC, av1C; AAC's ES_Descriptor;
  Opus's OpusHead). `shell.Decodes(codec)` says what the platform decodes.
- Give samples ahead of the clock; `Flush` drops them before a seek's,
  `Reformat` changes a track's configuration (a stream's new quality).
  `SetPlayback` sets the position, rate (0 pauses), volume and mute; a
  running clock that agrees with it is left alone. (On Windows the video
  seeks where playback starts and after a `Flush`; between them its clock
  runs on its own.)
- A video shows in at most one layer of one surface; omit it to hide its
  frames. `Close` stops it, and closing the window closes all videos.

## Packaging

An app ships a single `appicon.png` (square, ideally 1024x1024) next to its
main package; everything platform-specific is generated from it at build time
by one tool, meant to be pinned as a
[tool dependency](https://go.dev/doc/modules/managing-dependencies#tools):

```
tool github.com/adrianliechti/go-shell/cmd/appbundle
```

```
go tool appbundle -name App -id com.example.app -description "..." -company "..." -copyright "..." -package ./app -version 1.2.3
```

- On macOS it builds and ad-hoc signs `App.app` for macOS 26 and later.
  Finder and the Dock render its layered icon from `Assets.car` using the
  system icon style. Use a transparent PNG to get automatic light and dark
  backgrounds. A full square or rounded square already supplies its own
  background and keeps its colors in both modes. Both kinds support the
  system tint. Windows uses the original PNG.
- `-minos` sets a later deployment target; it defaults to 26.0 and
  rejects earlier versions. The icon generator uses macOS's
  `compression_tool` and works with the Xcode command line tools alone.
- `-microphone "reason"` adds the macOS microphone usage description an app
  needs before it sets `Options.Microphone`; without it macOS denies capture.
- On Windows (or with `-os windows`) it builds `App.exe` (windowsgui): a
  resource object — icon (`RT_GROUP_ICON` `#1`, used by the window),
  per-monitor-v2 DPI manifest, version info — is generated next to the main
  package for the duration of the build and removed afterwards. Note that a
  plain `go build` without the tool yields an exe without icon or manifest.
