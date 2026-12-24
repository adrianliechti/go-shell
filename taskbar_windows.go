//go:build windows

package shell

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// App identity and the taskbar button.

var (
	procSetCurrentProcessExplicitAppUserModelID = shell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	procGetCurrentProcessExplicitAppUserModelID = shell32.NewProc("GetCurrentProcessExplicitAppUserModelID")
	clsidTaskbarList                            = comGUID{0x56FDF344, 0xFD6D, 0x11d0, [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}
	iidTaskbarList3                             = comGUID{0xEA1AFB91, 0x9E28, 0x4B86, [8]byte{0x90, 0xE9, 0x9E, 0x9F, 0x8A, 0x5E, 0xEF, 0xAF}}
)

const (
	// ITaskbarList and ITaskbarList3 slots.
	taskbarHrInit         = 3
	taskbarSetOverlayIcon = 18
)

// setAppUserModelID names the app for the taskbar: buttons of its windows group
// under it, and a pinned shortcut and toasts find it. It has to run before the
// first window is created.
func setAppUserModelID(id string) error {
	hr, _, _ := procSetCurrentProcessExplicitAppUserModelID.Call(uintptr(unsafe.Pointer(utf16(id))))
	if int32(hr) < 0 {
		return fmt.Errorf("shell: cannot set the app user model ID: HRESULT %#x", uint32(hr))
	}

	return nil
}

// currentAppUserModelID is what the process currently uses, or "" for none.
func currentAppUserModelID() string {
	var out *uint16

	hr, _, _ := procGetCurrentProcessExplicitAppUserModelID.Call(uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 || out == nil {
		return ""
	}

	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(out)))

	return windows.UTF16PtrToString(out)
}

// setOverlayIcon puts a small badge over the window's taskbar button, or clears
// it when png is empty. Main thread only.
func (sw *shellWindow) setOverlayIcon(png []byte, description string) error {
	if hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded); int32(hr) < 0 {
		return fmt.Errorf("shell: initialize COM: HRESULT %#x", uint32(hr))
	}

	defer procCoUninitialize.Call()

	var list *comObject
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidTaskbarList)), 0, clsctxInprocServer, uintptr(unsafe.Pointer(&iidTaskbarList3)), uintptr(unsafe.Pointer(&list))); int32(hr) < 0 || list == nil {
		return fmt.Errorf("shell: the taskbar is not available: HRESULT %#x", uint32(hr))
	}

	defer list.call(comRelease)

	if hr := list.call(taskbarHrInit); int32(hr) < 0 {
		return fmt.Errorf("shell: cannot initialize the taskbar: HRESULT %#x", uint32(hr))
	}

	var icon, text uintptr

	if len(png) > 0 {
		dpi, _, _ := procGetDpiForSystem.Call()
		if dpi == 0 {
			dpi = 96
		}

		size, _, _ := procGetSystemMetricsDPI.Call(smCxSmIcon, dpi)
		if size == 0 {
			size = 16
		}

		var err error

		icon, err = colorIconFromPNG(png, int(size))
		if err != nil {
			return fmt.Errorf("shell: overlay icon: %w", err)
		}

		// The taskbar keeps its own copy.
		defer procDestroyIcon.Call(icon)
	}

	if description != "" {
		text = uintptr(unsafe.Pointer(utf16(description)))
	}

	if hr := list.call(taskbarSetOverlayIcon, sw.hwnd, icon, text); int32(hr) < 0 {
		return fmt.Errorf("shell: the taskbar refused the overlay icon (does the window have a taskbar button?): HRESULT %#x", uint32(hr))
	}

	return nil
}

func (c winControl) setOverlayIcon(png []byte, description string) error {
	return runOnMain(func() error {
		if c.sw.closed {
			return ErrWindowClosed
		}

		if len(png) > 0 && c.sw.skipTaskbar {
			return errors.New("shell: a window opened with SkipTaskbar has no taskbar button to badge")
		}

		return c.sw.setOverlayIcon(png, description)
	})
}
