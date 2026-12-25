//go:build windows

package shell

import (
	"fmt"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

var (
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowLongPtr         = user32.NewProc("GetWindowLongPtrW")
	procCreateRectRgn            = gdi32.NewProc("CreateRectRgn")
	procEnableBlurBehind         = dwmapi.NewProc("DwmEnableBlurBehindWindow")
)

const (
	wsExAppWindow    = 0x00040000
	wsExTopmost      = 0x00000008
	wsExNoActivate   = 0x08000000
	swShowNoActivate = 4
	wmEraseBkgnd     = 0x0014

	dwmBbEnable     = 0x1
	dwmBbBlurRegion = 0x2
)

// dwmBlurBehind is DWM_BLURBEHIND.
type dwmBlurBehind struct {
	Flags                 uint32
	Enable                int32
	Region                uintptr
	TransitionOnMaximized int32
}

func windowLongPtr(hwnd, index uintptr) uintptr {
	v, _, _ := procGetWindowLongPtr.Call(hwnd, index)
	return v
}

// makeFloating turns a freshly created web view window into the kind the
// options ask for. The window is cloaked, so the user sees none of the steps.
// foreground is the window that had the focus before this one was created.
func (a *winApp) makeFloating(sw *shellWindow, spec resolvedSpec, foreground uintptr) error {
	hwnd := sw.hwnd

	sw.floating = true
	sw.noActivate = spec.noActivate
	sw.skipTaskbar = spec.skipTaskbar
	sw.transparent = spec.transparent

	// The taskbar only notices a change of style on a hidden window.
	procShowWindow.Call(hwnd, swHide)

	style := windowLongPtr(hwnd, gwlStyle)
	if spec.frameless {
		style = wsPopup | wsClipChildren
	}

	exStyle := windowLongPtr(hwnd, gwlExStyle)
	if spec.skipTaskbar {
		exStyle = exStyle&^wsExAppWindow | wsExToolWindow
	}

	if spec.alwaysOnTop {
		exStyle |= wsExTopmost
	}

	if spec.noActivate {
		exStyle |= wsExNoActivate
	}

	procSetWindowLongPtr.Call(hwnd, gwlStyle, style)
	procSetWindowLongPtr.Call(hwnd, gwlExStyle, exStyle)

	// Without its frame the window is as large as the page: the size the frame
	// added to go-webview2's window has to go.
	if spec.frameless {
		procSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(scaleForDPI(spec.width)), uintptr(scaleForDPI(spec.height)), swpNoMove|swpNoZOrder|swpNoActivate|swpFrameChanged)
	} else {
		procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
	}

	if spec.alwaysOnTop {
		procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}

	if spec.transparent {
		if err := makeTransparent(sw.chromium, hwnd); err != nil {
			return fmt.Errorf("shell: make the window transparent: %w", err)
		}
	}

	if spec.hidden {
		// Like the tray's popover: the window stays hidden, and the web view
		// is told so, until the first Show.
		sw.deferred = true
		sw.reveal.close()
		setWebViewVisible(sw.chromium, false)
	} else {
		cmd := uintptr(swShow)
		if spec.noActivate {
			cmd = swShowNoActivate
		}

		procShowWindow.Call(hwnd, cmd)
	}

	// Creating the window may have taken the focus from the app the user was
	// working in, and hiding or restyling it hands the focus to another of this
	// app's windows. A window that must not do that gives the focus back, but
	// only if it is still with this app: the user may have moved on.
	if spec.noActivate || spec.hidden {
		current, _, _ := procGetForegroundWindow.Call()
		if shouldRestoreForeground(foreground, hwnd, current, ownsWindow(current)) {
			procSetForegroundWindow.Call(foreground)
		}
	}

	return nil
}

// shouldRestoreForeground decides whether a window that must not take the focus
// gives it back: it was somewhere else (before) when the window (self) opened,
// has moved since, and moved to one of this app's own windows. If the user went
// to another app meanwhile, that choice stands.
func shouldRestoreForeground(before, self, now uintptr, nowIsOurs bool) bool {
	return before != 0 && before != self && now != before && nowIsOurs
}

// ownsWindow reports whether hwnd belongs to this process.
func ownsWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}

	var pid uint32
	procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))

	return pid == windows.GetCurrentProcessId()
}

// makeTransparent lets the page's transparent pixels show the desktop: the
// web view paints no background, and DWM composites the window with alpha.
func makeTransparent(chromium *edge.Chromium, hwnd uintptr) error {
	controller := chromium.GetController()
	if controller == nil {
		return fmt.Errorf("the web view has no controller yet")
	}

	controller2 := controller.GetICoreWebView2Controller2()
	if controller2 == nil {
		return fmt.Errorf("the WebView2 runtime does not support a transparent background")
	}

	if err := controller2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{}); err != nil {
		return err
	}

	// An empty blur region turns on per-pixel alpha without blurring anything.
	region, _, _ := procCreateRectRgn.Call(0, 0, ^uintptr(0), ^uintptr(0))
	defer procDeleteObject.Call(region)

	bb := dwmBlurBehind{Flags: dwmBbEnable | dwmBbBlurRegion, Enable: 1, Region: region}
	if hr, _, _ := procEnableBlurBehind.Call(hwnd, uintptr(unsafe.Pointer(&bb))); int32(hr) < 0 {
		return fmt.Errorf("DwmEnableBlurBehindWindow: HRESULT %#x", uint32(hr))
	}

	return nil
}
