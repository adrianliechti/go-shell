# go-shell

A desktop shell for Go web apps. Each native window hosts WKWebView on
macOS or WebView2 on Windows 11. The page talks to its backend over HTTP and
WebSocket. Links leaving the app's origin open in the default browser.

The shell and its packaging tool use only the Go standard library and
`golang.org/x/` packages. Windows builds use pure Go. At run time they
load the installed [WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)
directly, so the app ships without a separate loader DLL.

The Windows host looks for the Evergreen runtime installed by Edge Update.
To use a fixed runtime, set `WEBVIEW2_BROWSER_EXECUTABLE_FOLDER` to its
absolute local directory. The host calls Microsoft's
[internal environment factory](https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/webview2-idl#createwebviewenvironmentwithoptionsinternal),
which may change in a future runtime release.

See the [desktop API](#desktop-api) for window controls, displays, overlays
and external pages. [Tray actions](#click-handler-and-native-menu) and
[system integration](#shortcuts-launches-and-system-events) work on both
platforms.

## Usage

```go
package main

import (
	"log"
	"net/http"

	shell "github.com/adrianliechti/go-shell"
)

func main() {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<!doctype html><title>App</title><h1>Hello</h1>"))
	})

	err := shell.Run(shell.Options{
		Title:   "App",
		Handler: handler, // served on a loopback listener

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
runs on the main thread). Use either `Handler` or an existing `URL`. By default,
`Run` returns when the last window closes. A tray keeps the app running
until it quits.

The window and web view use the native background while the page loads. If the
page has a known background, set `BackgroundColor` to the same `#RRGGBB`
value. Windows can then show the native window while WebView2 starts.
Without a color, Windows waits for the first page paint with a timeout.
The example matches its CSS `light-dark()` colors at launch.

```go
background := "#f5f5f7"
if shell.DarkMode() {
    background = "#1c1c1e"
}
err := shell.Run(shell.Options{Title: "Example", Handler: mux, BackgroundColor: background})
```

`WindowOptions.BackgroundColor` overrides the app color for an additional
window. Transparent windows stay clear. External windows use their own
background. A page can still paint any background with CSS.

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

`SnapshotClipboard()` copies native formats, including those outside
`ClipboardItem`. Inspect `Formats()` and `Skipped()` before replacing anything.
Snapshots keep up to 256 MiB. Some formats, such as streamed data, cannot be
copied. A snapshot of an empty clipboard restores an empty clipboard.

```go
func pasteText(text string, pasteAndWait func() error) error {
	saved, err := shell.SnapshotClipboard()
	if err != nil {
		return err
	}
	if len(saved.Skipped()) != 0 || saved.Sequence() != shell.ClipboardSequence() {
		return errors.New("clipboard changed or could not be fully saved")
	}
	if err := shell.WriteClipboard(shell.ClipboardItem{"text/plain": []byte(text)}); err != nil {
		return err
	}
	mine := shell.ClipboardSequence()
	err = pasteAndWait()
	if mine != 0 && shell.ClipboardSequence() == mine {
		err = errors.Join(err, saved.Restore())
	}
	return err
}
```

`Restore` replaces the clipboard unconditionally. Checking the sequence
helps avoid overwriting something the user copied in the meantime. The check
and restore are separate operations.

### Desktop API

The same Go API works on macOS and Windows 11. `Run` opens the initial window
by default. Use `NewWindow` to open another one, or `ShowWindow(params)` to
bring a main window forward and open one only if needed.

#### Additional windows

Call `shell.NewWindow(shell.WindowOptions{})` from a handler or worker
goroutine while `Run` is active to open the start page with the app defaults.
It returns a `*shell.Window` as soon as the native window opens. Use
`OnPageEvent` to learn when the page finishes loading.

```go
func openSettings() (*shell.Window, error) {
	return shell.NewWindow(shell.WindowOptions{
		Title: "Settings", Path: "/settings",
		Params: map[string]string{"tab": "audio"},
		Width:  560, Height: 400, MinWidth: 420,
		Auxiliary: true, HideOnClose: true,
	})
}
```

`Path` is an absolute path on the app's origin. `Params` replaces matching
query keys. The shell reserves `shell_token`. App windows share a session.
Each window can have its own `Renderer`, attached before navigation. Use
`OnClose` to release per-window resources. A window can add `Microphone`
permission to the app's defaults.

`Options.OnWindow` receives the handle of the initial window, with the methods
that `NewWindow` gives for others. `WindowOptions.Position` opens a window at a
place on the screen instead of next to the one in front.

For native setup, `Options.OnWindowCreated` receives the initial window's
borrowed NSWindow pointer or HWND as a `uintptr`. Set
`WindowOptions.OnWindowCreated` separately on additional windows. The
callback runs on the UI thread after the web view is attached and before
navigation. Return promptly, leave the window alive and start a goroutine
for any blocking shell calls.

Set `Options.HideOnClose` to keep the initial window and its page alive
when the user closes it. On macOS the Dock restores that window. On Windows
provide a way back, such as a tray action that calls `ShowWindow(nil)`.
Quitting the app still closes all windows.

- `Show`, `ShowInactive`, `Hide` and `Visible` control or inspect visibility.
  `OnFocusChange` reports keyboard focus. `HideOnClose` keeps the page alive
  when the user closes the window. Call `Show` to bring it back.
- `Close` destroys the window, even with `HideOnClose`. Repeated closes are
  safe. Other operations returning errors then report `ErrWindowClosed`.
  `Handle` borrows an HWND or NSWindow pointer until close. AppKit access
  must stay on the main thread.
- Set minimum or maximum dimensions independently, or use `Fixed` to
  disable resizing. `NoSavedPlacement` skips restoring and saving a frame.
  `Fixed` and `Frameless` each conflict with the app's title bar overlay.

#### Upgrading window calls

`NewWindow` now takes `WindowOptions` and returns a handle and an error.
Discard the handle with `_` if you only need the error. Use named fields
in `WindowOptions` and `TrayOptions` literals because both gained fields.

| Previous call | Replacement |
| --- | --- |
| `err := shell.NewWindow(params)` | `_, err := shell.NewWindow(shell.WindowOptions{Params: params})` |
| `err := shell.OpenWindow(opts)` | `_, err := shell.NewWindow(opts)` |

#### Placement and floating windows

`Bounds` and `SetBounds` use the **outer** window rectangle, including its
frame. They access the restored size when minimized or maximized. The origin
is the top-left of the primary display. Screens to the left have negative X.

| Measurement | Windows | macOS |
| --- | --- | --- |
| Initial width and height | Logical pixels | Points |
| `Rect`, `Point`, `Insets` and interactive regions | Screen pixels | Points |
| `Display.Scale` | Effective DPI divided by 96 | Backing scale, often 2 on Retina |

```go
func placeAtTopRight(w *shell.Window) error {
	p, err := shell.CursorPosition()
	if err != nil {
		return err
	}
	d, err := shell.DisplayAt(p)
	if err != nil {
		return err
	}
	r, err := w.Bounds()
	if err != nil {
		return err
	}
	r.X = d.WorkArea.X + d.WorkArea.Width - r.Width
	r.Y = d.WorkArea.Y
	return w.SetBounds(r)
}
```

`Displays()` returns the full layout. Refresh it in `Options.OnDisplaysChanged`.
`DisplayAt` chooses the nearest display in a gap. `KeepInWorkArea` constrains
user drags, allowing `WorkAreaInsets` such as a shadow past the edge.
Programmatic placement stays unrestricted.

Any of `Hidden`, `Frameless`, `Transparent`, `AlwaysOnTop`, `SkipTaskbar` or
`NoActivate` makes a window floating. It skips cascading, saved placement
and `ShowWindow`. Set `Hidden` to position the window before calling
`Show` or `ShowInactive`. `NoActivate` keeps keyboard focus with the current
app. `Transparent` requires `Frameless` and a transparent page background.

`SetClickThrough(true)` passes mouse input to the window underneath.
`SetInteractiveRegions([]shell.Rect{...})` keeps selected buttons clickable.
Measure from the window's top-left corner. Multiply CSS coordinates by
`devicePixelRatio` on Windows. Pointer tracking can take about 16 ms.

`SetOverlayIcon(png, description)` badges a Windows taskbar button or the
app's shared Dock tile. Pass nil to clear it. On macOS the latest window to
set a badge owns it until replaced, cleared or closed. `SkipTaskbar` disables
badges and skips the Windows taskbar and Alt+Tab or the macOS Window menu
and window cycling. The Dock and Command+Tab represent the whole app.
`Options.AppUserModelID` controls Windows taskbar grouping. macOS uses the
app's bundle identifier.

#### External content and diagnostics

Use a separate web profile to display another HTTP or HTTPS app, including
one on a different loopback port. The external page starts with a loading
screen and receives no shell commands, app session cookie or microphone grant.

```go
func openTool(address string) (*shell.Window, error) {
	w, err := shell.NewWindow(shell.WindowOptions{
		External: true, Loading: "Starting tool", Title: "Tool",
		OnPageEvent: func(e shell.PageEvent) {
			log.Printf("%s %s %s", e.Kind, e.URL, e.Detail)
		},
	})
	if err != nil {
		return nil, err
	}
	if err := w.Navigate(address); err != nil {
		w.Close()
		return nil, err
	}
	return w, nil
}
```

`Navigate` accepts URLs without credentials and selects the allowed origin.
Links to other web origins open in the default browser. `ShowLoading` and
`ShowError` display local status pages. `External` excludes `Path`, `Params`,
`Renderer` and `Microphone`. Windows uses a separate profile shared by external
windows. WebKit uses a temporary store per window.

`Options.OnPageEvent` reports `PageLoaded`, `PageLoadFailed`, `PageCrashed`
and `PageUnresponsive` for web pages. WebKit checks responsiveness on visible
pages. `OnConsole` receives logs and uncaught exceptions. Treat page output as
untrusted. The shell limits text to about 4 KiB and drops excess messages
after 1,000 are pending. Each handler can be overridden per window.
Focus, page and console callbacks run in order on a worker per window.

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
it is in front. The shell skips auxiliary and floating windows. When no main
windows remain, the app callback can open one from a goroutine.

- On macOS, pass `-browser` to `appbundle` to advertise HTTP, HTTPS, HTML
  and XHTML in the signed bundle. Launch Services delivers the URLs.
- On Windows, run the installed executable with `--register-browser` after
  installation and `--unregister-browser` before removal. Both commands
  apply to the current user. Further launches forward links to the running
  instance for the same `BrowserOptions.Profile`.

The user chooses their default browser in system settings.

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

An item can have an icon, from the ones that come with each platform: `Symbol`
is a name in [SF Symbols](https://developer.apple.com/sf-symbols/) on macOS and
`Glyph` a character of [Segoe Fluent Icons](https://learn.microsoft.com/windows/apps/design/style/segoe-fluent-icons-font)
on Windows. Windows 10 has Segoe MDL2 Assets instead, with most of the same
characters. Items of `FileMenu`, `AppMenu` and `Tray.Menu` take them as well.
macOS 27 hides most icons of menus, but shows those that an item has a `Symbol`
for:

```go
{Title: "Copy", Command: "copy", Symbol: "document.on.document", Glyph: "\uE8C8"},
```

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

On Windows the caption buttons start with the window's `BackgroundColor`.
When the page changes theme it can update the buttons in that window with
a `#RRGGBB` color. The shell picks a contrasting glyph color.

```js
window.dispatchEvent(new CustomEvent("shell:titlebar-background", { detail: "#e8e8e6" }));
```

On macOS, `AppMenu` puts commands above **Hide** in the application menu.
For example, `AppMenu: []shell.MenuItem{{Title: "Settings…", Command: "settings", Key: ","}}`
adds **Settings…** with ⌘,. `FileMenu` prepends commands to the native File
menu. Both menus dispatch a `shell:command` event in the active page.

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

Set `Options.CloseCommands` to add **Close All** after **Close Window** in
the macOS File menu. A Windows overlay title bar can then request either
action by dispatching a `shell:command` event with detail `"close-window"`
or `"close-all"`. These actions follow the native close button and honor
`HideOnClose`. **Close All** leaves floating and auxiliary windows alone.

The View menu's Actual Size, Zoom In and Zoom Out zoom the web view. An app
that zooms its content itself, such as a browser zooming the page it shows
but not its toolbar, sets `ZoomCommands`: the items then dispatch
`shell:command` events with `"actual-size"`, `"zoom-in"` and `"zoom-out"`.
On Windows the web view then leaves Ctrl with +, − or 0 and with the mouse
wheel to the page.

### Dragging files

Files dropped on the page arrive as `dataTransfer.files`. To let the user drag
a file out, to Finder or another app, name it in `dragstart`:

```js
row.addEventListener("dragstart", ({ dataTransfer }) => {
  dataTransfer.effectAllowed = "copy";
  dataTransfer.setData("application/x-shell-file", "/Users/me/report.pdf");
  dataTransfer.setData("DownloadURL", `application/octet-stream:report.pdf:${url}`);
});
```

On macOS the shell adds the file or folder at that absolute path to the drag.
Only the top-level page can name one. WebKit then treats the drag as a file
drag, also over the page itself: `types` is just `["Files"]` and `getData`
returns nothing, so keep in a variable what the page needs of its own drags.
It can also send `dragend` just before the `drop`, so do not clear that
variable, or remove the drop target, right away.
WebView2 ignores the path and handles `DownloadURL`, an absolute address of a
single file, as Chromium does.

Files that do not exist yet, such as an export, need `DragFiles` on macOS. The
page cancels its own drag and asks a handler to begin one:

```js
row.addEventListener("dragstart", (event) => {
  event.preventDefault();
  // WebKit empties the drag at the end of this event, so begin after it.
  setTimeout(() => fetch("/api/drag", { method: "POST" }));
});
```

```go
taken, err := shell.DragFiles(shell.DragOptions{
	Names: []string{"report.pdf"},
	Image: thumbnail, // PNG or JPEG, or nil for the icon of the file type
	Write: func(n int, path string) error { return exportReport(path) },
})
```

It returns when the user lets go of the mouse, with `true` if another app took
the files. That app then has them written where it wants them, which may take a
while. The button has to be down when the drag begins, so do slow work in
`Write`. Only apps that accept promised files take them, as Finder does. Windows
returns `errors.ErrUnsupported`.

For something that becomes a window where the user drops it, such as a tab, add
an `application/x-shell-tear-off` entry with any text. On macOS, `dragend` then
comes at once if nothing took the drag. Otherwise its image slides back to where
it began first. Open the window with `WindowOptions.Position`.

### Full screen

On macOS a page fills the screen with the standard `element.requestFullscreen()`,
also from a window that is full screen already. Esc ends it, so listen for
`fullscreenchange`. WebView2 makes the element only as large as the page.

### Local HTTP and WebSockets

With `Handler`, the shell listens on `127.0.0.1` on an OS-assigned TCP port.
Use ordinary same-origin `fetch`, multipart uploads and WebSockets. The
browser sends the session cookie automatically, including on a WebSocket
upgrade. Native window controls use WebKit or WebView2 messages.

Other local processes can connect to the port. Each launch generates a
random 256-bit token. A window's first navigation exchanges it for an
`HttpOnly`, `SameSite=Strict` session cookie and redirects to a clean URL.
Requests without valid credentials get `401`. An unexpected `Host` or
browser `Origin` gets `403`. When `Origin` is absent, the shell also
rejects requests marked as coming from another site or another port by
`Sec-Fetch-Site`.

Treat the app's page and its scripts as trusted. Cookies are shared across
ports on the same host, so avoid loading resources from untrusted services
on other `127.0.0.1` ports. Anyone with the session cookie can act as the
app. With `URL`, the supplied server handles its own access control.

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
marked `Auxiliary` or floating, so a chat or inspector can stay
open while the tray shows the main window. On macOS reopening the app
from the Dock or Finder does the same. `Quit` closes the windows, runs
`OnShutdown` and ends the app.

#### Click handler and native menu

Use `OnLeftClick` and `OnRightClick` to give each click its own action.
Keyboard activation uses `OnLeftClick`, and Control-click on macOS uses the
right-click action. A native `Menu` takes precedence on right click. For any
click without a specific handler, the shell calls `OnClick` if set or toggles
the popover by default. A handler can also call `ToggleTrayPopover()` directly.
For a custom left-click action and a right-click popover, set `OnLeftClick`
and leave `Menu`, `OnRightClick`, and `OnClick` unset.

```go
func tray(icon []byte) *shell.TrayOptions {
	return &shell.TrayOptions{
		Icon: icon,
		OnLeftClick: func() {
			if err := shell.ShowWindow(nil); err != nil {
				log.Print(err)
			}
		},
		Menu: []shell.MenuItem{{Title: "Quit", Command: "quit"}},
		OnMenuCommand: func(command string) {
			if command == "quit" {
				shell.Quit()
			}
		},
	}
}
```

`SetTrayMenu(items)` replaces the menu at runtime. Pass nil to clear it.
Provide `OnMenuCommand` at startup if you plan to add items. Each item needs
`Title` and `Command` or `Separator: true`. Use `Disabled` for unavailable items.

### Shortcuts, launches and system events

- `RegisterHotkey("Ctrl+Shift+K", fn)` returns a `*Hotkey` and an error.
  Register from a worker while `Run` is active. Handle conflicts with system
  or app shortcuts. Call `Unregister` to release the shortcut early. Holding a
  key fires once. `Win` maps to Command on macOS and `Alt` to Option. Windows
  supports F1–F24 and PrintScreen. macOS supports F1–F20.
- Set `Options.SingleInstance` to a stable name such as `"com.example.app"` to
  run once per user session. `OnSecondInstance` receives the second launch's
  arguments after startup. Treat these as untrusted. The second `Run` returns
  `shell.ErrAlreadyRunning` when the first copy acknowledges receipt. A wrapped
  error matching `errors.Is(err, shell.ErrAlreadyRunning)` means delivery
  failed. Log that error before exiting.
- `Options.OnSystemEvent` reports `SystemThemeChanged`, `SystemSuspending`,
  `SystemResumed`, `SessionLocked`, `SessionUnlocked`, `SessionConnected` and
  `SessionDisconnected`. Read the current appearance with `DarkMode()`.
  On macOS lock notifications are best effort, and connection events follow
  changes of the active user session.

These callbacks and tray actions run on worker goroutines. They can call
`ShowWindow` directly.

## Native drawing surfaces

For a chart, video player, editor or other pixel content, pass a zero-value
`Renderer` to `Run` and create a surface once the initial window has opened.
Pass a separate renderer to `NewWindow` for each additional window.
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
- A renderer belongs to one window at a time. Its methods are safe to call
  from a handler or worker goroutine. If native setup fails, `NewSurface`
  returns an error and the web app continues running. A backend error from
  `Present` closes that surface. Closing the window releases all surfaces.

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

A `Decoder` decodes to memory instead, for an app that wants the pixels or
the sound: NV12 pictures (P010 for 10 bits) and planar floats. It needs no
window.

```go
d, err := shell.NewDecoder(track, shell.DecoderOptions{LowLatency: true})
frames, err := d.Decode(sample) // none yet, or also those of samples before
frames, err = d.Flush()         // what it still holds; then a key frame
```

- It decodes what `shell.CanDecode(codec)` says: on macOS what a `Video`
  plays; on Windows H.264, AAC and MP3, and with their Store extensions
  HEVC, VP9 and AV1.
- Pictures come in the order they are shown when `Ordered` (Windows), else
  in the order they are decoded, which differs with B frames. `LowLatency`
  has Windows return each picture with its sample, for streams without them.

An `Encoder` makes H.264 of NV12 pictures, without B frames:

```go
e, err := shell.NewEncoder(shell.EncoderOptions{Codec: "avc1.42e01f", Width: 1280, Height: 720, Timescale: 90000})
samples, err := e.Encode(frame, false) // true: a key frame
track.Config = e.Config()              // its avcC, once there is a sample
```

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
- `-camera "reason"` adds the macOS usage description for native camera
  capture. The shell's web view still denies camera permission.
- On Windows (or with `-os windows`) it builds `App.exe` (windowsgui): a
  resource object — icon (`RT_GROUP_ICON` `#1`, used by the window),
  per-monitor-v2 DPI manifest, version info — is generated next to the main
  package for the duration of the build and removed afterwards. Note that a
  plain `go build` without the tool yields an exe without icon or manifest.

### Cross-compiling Windows apps on macOS

Run the packaging tool on the Mac and pass the Windows target to it.
Both amd64 and arm64 work without a Windows SDK or C cross-compiler.
From this repository's root, build the example with

```sh
CGO_ENABLED=0 go run ./cmd/appbundle -os windows -arch amd64 -name Example -package ./example -out ./example/build/amd64
CGO_ENABLED=0 go run ./cmd/appbundle -os windows -arch arm64 -name Example -package ./example -out ./example/build/arm64
GO_SHELL_WINDOWS_BUILDS="$PWD/example/build" go test -count=1 ./internal/winres
```

The last command checks the icon, manifest and version information inside
both executables without launching them.

For a plain executable, use `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o Example.exe ./example`.
The native macOS build still uses cgo and the Xcode command line tools.

## Testing

Run `go test ./...` for the standard suite. Windows includes real WebView2
tests in that command. Run them in a logged-in desktop session, such as
Remote Desktop. A noninteractive service session lacks the taskbar and
desktop composition that the tests exercise.

On macOS, enable the AppKit and WebKit tests with `shell_live`. The native
tests open temporary windows and register a shortcut. Use `-short` to skip
the deliberately unresponsive page.

```sh
go test -tags=shell_live -count=1 ./livetest
```

[CI](.github/workflows/ci.yml) builds, vets and tests on macOS, Windows
and Linux. macOS verifies the signed app bundle, cross-compiles both Windows
architectures and checks the module list. macOS and Windows run the native
suite. Linux runs the portable tests under the race detector and checks that
unsupported desktop features return the expected errors.
