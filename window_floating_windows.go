//go:build windows

package shell

import (
	"fmt"
	"unsafe"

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
	wsOverlappedWindow = 0x00cf0000
	wsMaximizeBox      = 0x00010000
	wsExTopmost        = 0x00000008
	wsExNoActivate     = 0x08000000
	swShowNoActivate   = 4
	wmEraseBkgnd       = 0x0014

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

// Set all frame and taskbar styles before the first ShowWindow.
func windowStyles(spec windowSpec, popover bool) (style, exStyle uintptr) {
	if popover {
		return wsPopup | wsThickFrame | wsClipChildren, wsExToolWindow
	}
	style = wsOverlappedWindow | wsClipChildren
	if spec.Frameless {
		style = wsPopup | wsClipChildren
	} else if spec.Fixed {
		style &^= wsThickFrame | wsMaximizeBox
	}
	if spec.SkipTaskbar {
		exStyle |= wsExToolWindow
	}
	if spec.AlwaysOnTop {
		exStyle |= wsExTopmost
	}
	if spec.NoActivate {
		exStyle |= wsExNoActivate
	}
	return style, exStyle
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
func makeTransparent(controller *comObject, hwnd uintptr) error {
	const controllerPutBackgroundColor = 27
	iidController2 := comGUID{0xc979903e, 0xd4ca, 0x4228, [8]byte{0x92, 0xeb, 0x47, 0xee, 0x3f, 0xa9, 0x6e, 0xab}}
	var controller2 *comObject
	if hr := controller.call(0, uintptr(unsafe.Pointer(&iidController2)), uintptr(unsafe.Pointer(&controller2))); int32(hr) < 0 || controller2 == nil {
		return fmt.Errorf("get WebView2 controller 2: HRESULT %#x", uint32(hr))
	}
	defer release(controller2)
	// COREWEBVIEW2_COLOR is a four-byte ARGB value, passed by value.
	if hr := controller2.call(controllerPutBackgroundColor, 0); int32(hr) < 0 {
		return fmt.Errorf("set transparent WebView2 background: HRESULT %#x", uint32(hr))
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
