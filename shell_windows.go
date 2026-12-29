package shell

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

var (
	user32                 = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW        = user32.NewProc("MessageBoxW")
	procGetDpiForSystem    = user32.NewProc("GetDpiForSystem")
	procGetWindowPlacement = user32.NewProc("GetWindowPlacement")
	procSetWindowPlacement = user32.NewProc("SetWindowPlacement")
	procMonitorFromRect    = user32.NewProc("MonitorFromRect")
	dwmapi                 = syscall.NewLazyDLL("dwmapi.dll")
	procSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
	uxtheme                = syscall.NewLazyDLL("uxtheme.dll")
	procSetWindowTheme     = uxtheme.NewProc("SetWindowTheme")
)

const (
	mbIconError = 0x10

	dwmwaUseImmersiveDarkMode = 20

	swShowNormal    = 1
	swShowMaximized = 3
)

var errNoWebView2 = errors.New("failed to create a WebView2 window (is the WebView2 runtime installed?)")

func run(opts Options) error {
	// The WebView2 environment and every controller live in this apartment.
	if hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded); int32(hr) < 0 {
		return fmt.Errorf("shell: initialize Windows COM: HRESULT %#x", uint32(hr))
	}
	defer procCoUninitialize.Call()

	if opts.AppUserModelID != "" {
		if err := setAppUserModelID(opts.AppUserModelID); err != nil {
			return err
		}
	}

	base, err := url.Parse(opts.URL)
	if err != nil {
		return fmt.Errorf("shell: invalid URL: %w", err)
	}

	a := &winApp{opts: opts, base: base}

	// Keep the WebView2 profile out of the install directory.
	if dir, err := os.UserCacheDir(); err == nil {
		a.dataPath = filepath.Join(dir, opts.Title)
	}

	if err := a.start(); err != nil {
		return err
	}

	defer a.finish()

	if opts.Tray != nil {
		if err := a.startTray(); err != nil {
			return err
		}
	}

	if !opts.Hidden {
		if err := a.openInitialWindow(); err != nil {
			return err
		}
	}

	// Give the visible page a head start over the hidden tray browser.
	if opts.Tray != nil && (opts.Tray.OnClick == nil || opts.Tray.PopoverOnRightClick) && !quitRequested.Load() {
		if err := a.openPopover(); err != nil && !errors.Is(err, errWindowNotRunning) {
			return err
		}
	}
	if quitRequested.Load() {
		return nil
	}

	opts.single.ready()
	a.loop()
	return nil
}

func (a *winApp) openInitialWindow() error {
	hooks := initialWindow(a.opts)
	_, err := a.openWindow(a.opts.URL, hooks)
	// A close or Quit while WebView2 is starting is a normal shutdown.
	// The window hasn't taken ownership of its callbacks yet.
	if errors.Is(err, ErrWindowClosed) || errors.Is(err, errWindowNotRunning) {
		hooks.closed()
		return nil
	}
	return err
}

func openExternalURL(rawURL string) {
	// Not restricted to http(s): mirrors the macOS shell's NSWorkspace
	// openURL, which hands any scheme (mailto:, etc.) to its registered
	// handler rather than silently dropping it.
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}

func scaleForDPI(v int) int {
	dpi, _, _ := procGetDpiForSystem.Call()

	if dpi == 0 {
		return v
	}

	return int(float64(v) * float64(dpi) / 96.0)
}

// applyDarkTitleBar opts the main window into dark native chrome when Windows
// runs in dark mode. DarkMode_Explorer is best-effort but may also influence
// native UI owned by the window, including its system menu.
func applyDarkTitleBar(hwnd uintptr) {
	if !darkMode() {
		return
	}

	enabled := int32(1)
	procSetWindowAttribute.Call(hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&enabled)), unsafe.Sizeof(enabled))
	procSetWindowTheme.Call(hwnd, uintptr(unsafe.Pointer(utf16("DarkMode_Explorer"))), 0)
}

// darkMode reports whether Windows apps are set to the dark theme.
func darkMode() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)

	if err != nil {
		return false
	}

	defer key.Close()

	light, _, err := key.GetIntegerValue("AppsUseLightTheme")

	return err == nil && light == 0
}

// lightTaskbar reports whether the taskbar uses the light theme (Windows 11's
// default); without the setting it is dark, as on Windows 10.
func lightTaskbar() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)

	if err != nil {
		return false
	}

	defer key.Close()

	light, _, err := key.GetIntegerValue("SystemUsesLightTheme")

	return err == nil && light != 0
}

// Placement persisted for the first window; see placementTracker.

type windowRect struct {
	Left, Top, Right, Bottom int32
}

type windowPoint struct {
	X, Y int32
}

type windowPlacement struct {
	Length         uint32
	Flags          uint32
	ShowCmd        uint32
	MinPosition    windowPoint
	MaxPosition    windowPoint
	NormalPosition windowRect
}

type placement struct {
	Left      int32 `json:"left"`
	Top       int32 `json:"top"`
	Right     int32 `json:"right"`
	Bottom    int32 `json:"bottom"`
	Maximized bool  `json:"maximized"`
}

func restorePlacement(hwnd uintptr, path string) {
	data, err := os.ReadFile(path)

	if err != nil {
		return
	}

	var p placement

	if err := json.Unmarshal(data, &p); err != nil {
		return
	}

	rect := windowRect{p.Left, p.Top, p.Right, p.Bottom}

	// Skip if the saved area is on no connected monitor (unplugged display).
	if monitor, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&rect)), 0); monitor == 0 {
		return
	}

	wp := windowPlacement{
		Length:         uint32(unsafe.Sizeof(windowPlacement{})),
		ShowCmd:        swShowNormal,
		NormalPosition: rect,
	}

	if p.Maximized {
		wp.ShowCmd = swShowMaximized
	}

	procSetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp)))
}

func savePlacement(path string, p *placement) {
	data, err := json.Marshal(p)

	if err != nil {
		return
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}

	os.WriteFile(path, data, 0o644)
}

func fatalDialog(title, message string) {
	t, err := syscall.UTF16PtrFromString(title)

	if err != nil {
		return
	}

	m, err := syscall.UTF16PtrFromString(message)

	if err != nil {
		return
	}

	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbIconError)
}
