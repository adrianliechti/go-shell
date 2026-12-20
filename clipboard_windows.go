package shell

import (
	"bytes"
	"errors"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	procOpenClipboard           = user32.NewProc("OpenClipboard")
	procCloseClipboard          = user32.NewProc("CloseClipboard")
	procEmptyClipboard          = user32.NewProc("EmptyClipboard")
	procGetClipboardData        = user32.NewProc("GetClipboardData")
	procSetClipboardData        = user32.NewProc("SetClipboardData")
	procClipboardAvailable      = user32.NewProc("IsClipboardFormatAvailable")
	procRegisterClipboardFormat = user32.NewProc("RegisterClipboardFormatW")
	clipKernel                  = syscall.NewLazyDLL("kernel32.dll")
	procGlobalAlloc             = clipKernel.NewProc("GlobalAlloc")
	procGlobalFree              = clipKernel.NewProc("GlobalFree")
	procGlobalSize              = clipKernel.NewProc("GlobalSize")
	procGlobalLock              = clipKernel.NewProc("GlobalLock")
	procGlobalUnlock            = clipKernel.NewProc("GlobalUnlock")
)

func clipboardFormats() ([clipCount]uintptr, error) {
	var formats [clipCount]uintptr
	formats[clipText] = 13 // CF_UNICODETEXT
	for i, name := range map[int]string{
		clipHTML: "HTML Format", clipRTF: "Rich Text Format", clipPNG: "PNG",
		clipCustom: "com.github.adrianliechti.go-shell.clipboard",
	} {
		id, _, err := procRegisterClipboardFormat.Call(uintptr(unsafe.Pointer(utf16(name))))
		if id == 0 {
			return formats, err
		}
		formats[i] = id
	}
	return formats, nil
}

// Keep the clipboard open on one thread, with a real window as owner: the
// hidden app window, which exists even while no window is open.
func withClipboard(fn func() error) error {
	owner := appWindow()
	if owner == 0 {
		return errWindowNotRunning
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, err := procOpenClipboard.Call(owner); r == 0 {
		return err
	}
	defer procCloseClipboard.Call()
	return fn()
}

func writeClipboard(data clipboardData) error {
	formats, err := clipboardFormats()
	if err != nil {
		return err
	}
	// Prepare every allocation before clearing the clipboard. Successful
	// SetClipboardData calls transfer ownership of those handles to Windows.
	var handles [clipCount]uintptr
	defer func() {
		for _, h := range handles {
			if h != 0 {
				procGlobalFree.Call(h)
			}
		}
	}()
	for i, b := range data {
		if b == nil {
			continue
		}
		b = windowsClipboardBytes(i, b)
		h, _, err := procGlobalAlloc.Call(0x42, uintptr(max(1, len(b)))) // GMEM_MOVEABLE | GMEM_ZEROINIT
		if h == 0 {
			return err
		}
		handles[i] = h
		p, _, err := procGlobalLock.Call(h)
		if p == 0 {
			return err
		}
		copy(unsafe.Slice((*byte)(unsafe.Pointer(p)), len(b)), b)
		procGlobalUnlock.Call(h)
	}
	return withClipboard(func() error {
		if r, _, err := procEmptyClipboard.Call(); r == 0 {
			return err
		}
		for i, h := range handles {
			if h == 0 {
				continue
			}
			if r, _, err := procSetClipboardData.Call(formats[i], h); r == 0 {
				return err
			}
			handles[i] = 0
		}
		return nil
	})
}

func readClipboard() (clipboardData, error) {
	var data clipboardData
	formats, err := clipboardFormats()
	if err != nil {
		return data, err
	}
	err = withClipboard(func() error {
		for i, format := range formats {
			if available, _, _ := procClipboardAvailable.Call(format); available == 0 {
				continue
			}
			h, _, err := procGetClipboardData.Call(format)
			if h == 0 {
				return err
			}
			size, _, _ := procGlobalSize.Call(h)
			if size == 0 || size > 1<<31-1 {
				return errors.New("shell: invalid clipboard data size")
			}
			p, _, err := procGlobalLock.Call(h)
			if p == 0 {
				return err
			}
			data[i] = bytes.Clone(unsafe.Slice((*byte)(unsafe.Pointer(p)), size))
			procGlobalUnlock.Call(h)
		}
		return nil
	})
	if err != nil {
		return clipboardData{}, err
	}
	for i, b := range data {
		if b != nil {
			data[i], err = fromWindowsClipboard(i, b)
			if err != nil {
				return clipboardData{}, err
			}
		}
	}
	return data, nil
}
