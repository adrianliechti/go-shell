package shell

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32                = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
)

type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidFileOpenDialog = comGUID{0xdc1c5a9c, 0xe88a, 0x4dde, [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iidIFileOpenDialog  = comGUID{0xd57c7288, 0xd4ad, 0x4768, [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	clsidFileSaveDialog = comGUID{0xc0b4e2f3, 0xba21, 0x4773, [8]byte{0x8d, 0xba, 0x33, 0x5e, 0xc9, 0x46, 0xeb, 0x8b}}
	iidIFileSaveDialog  = comGUID{0x84bccd23, 0x5fde, 0x4cdb, [8]byte{0xae, 0xa4, 0xaf, 0x64, 0xb8, 0x3d, 0x78, 0xab}}
)

const (
	coinitApartmentThreaded = 0x2
	clsctxInprocServer      = 0x1

	fosOverwritePrompt  = 0x2
	fosNoChangeDir      = 0x8
	fosAllowMultiSelect = 0x200
	fosPathMustExist    = 0x800
	fosFileMustExist    = 0x1000
	fosPickFolders      = 0x20
	fosForceFileSystem  = 0x40

	sigdnFileSysPath = 0x80058000

	hrCancelled = 0x800704c7

	// IFileDialog, IFileOpenDialog, IShellItem and IShellItemArray slots.
	comSetFileTypes        = 4
	comSetFileName         = 15
	comSetDefaultExtension = 22
	comGetResults          = 27
	comGetCount            = 7
	comGetItemAt           = 8
	comRelease             = 2
	comShow                = 3
	comSetOptions          = 9
	comSetTitle            = 17
	comGetResult           = 20
	comGetDisplayName      = 5
)

// comObject is a COM interface pointer: its vtable, seen as an array long
// enough for the interfaces called (IMFMediaEngineEx has 80 methods).
type comObject struct {
	vtbl *[128]uintptr
}

//go:uintptrescapes
func (o *comObject) call(slot int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

// runDialog runs the modal loop on the UI thread, owned by the window in
// front; with no window open (only a tray) the dialog has no owner.
func runDialog[T any](fn func(uintptr) (T, error)) (T, error) {
	type result struct {
		value T
		err   error
	}
	ch := make(chan result, 1)
	queued := dispatchTask(task{
		run: func() {
			var owner uintptr
			if a := theApp; a != nil {
				if sw := a.frontWindow(); sw != nil {
					owner = sw.hwnd
				}
			}
			value, err := fn(owner)
			ch <- result{value, err}
		},
		cancel: func() {
			ch <- result{err: errWindowNotRunning}
		},
	})
	if !queued {
		var zero T
		return zero, errWindowNotRunning
	}
	r := <-ch
	return r.value, r.err
}

func messageDialog(title, message string, confirm bool) (bool, error) {
	return runDialog(func(owner uintptr) (bool, error) {
		flags := uintptr(0x40) // MB_ICONINFORMATION
		if confirm {
			flags |= 0x1 | 0x100 // MB_OKCANCEL | MB_DEFBUTTON2
		}
		r, _, err := procMessageBoxW.Call(owner, uintptr(unsafe.Pointer(utf16(message))), uintptr(unsafe.Pointer(utf16(title))), flags)
		if r == 0 {
			return false, err
		}
		return r == 1, nil // IDOK
	})
}

func openDialog(d fileDialog) ([]string, error) {
	return runDialog(d.show)
}

func (d fileDialog) show(owner uintptr) ([]string, error) {
	if hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded); int32(hr) < 0 {
		return nil, fmt.Errorf("shell: initialize dialog: %#x", hr)
	}
	defer procCoUninitialize.Call()

	class, iid := &clsidFileOpenDialog, &iidIFileOpenDialog
	flags := uintptr(fosForceFileSystem | fosNoChangeDir | fosPathMustExist)
	switch {
	case d.save:
		class, iid = &clsidFileSaveDialog, &iidIFileSaveDialog
		flags |= fosOverwritePrompt
	case d.folder:
		flags |= fosPickFolders
	default:
		flags |= fosFileMustExist
		if d.multiple {
			flags |= fosAllowMultiSelect
		}
	}

	var dialog *comObject
	if hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(class)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&dialog)),
	); int32(hr) < 0 {
		return nil, fmt.Errorf("shell: create file dialog: %#x", hr)
	}
	defer dialog.call(comRelease)

	if hr := dialog.call(comSetOptions, flags); int32(hr) < 0 {
		return nil, fmt.Errorf("shell: file dialog options: %#x", hr)
	}
	if d.title != "" {
		dialog.call(comSetTitle, uintptr(unsafe.Pointer(utf16(d.title))))
	}
	if d.name != "" {
		dialog.call(comSetFileName, uintptr(unsafe.Pointer(utf16(d.name))))
	}
	if len(d.extensions) != 0 {
		pattern := "*." + strings.Join(d.extensions, ";*.")
		filters := [...]struct{ name, spec *uint16 }{
			{utf16("Supported files"), utf16(pattern)},
			{utf16("All files"), utf16("*.*")},
		}
		if hr := dialog.call(comSetFileTypes, uintptr(len(filters)), uintptr(unsafe.Pointer(&filters[0]))); int32(hr) < 0 {
			return nil, fmt.Errorf("shell: file dialog filters: %#x", hr)
		}
		if d.save {
			dialog.call(comSetDefaultExtension, uintptr(unsafe.Pointer(utf16(d.extensions[0]))))
		}
	}

	if hr := dialog.call(comShow, owner); uint32(hr) == hrCancelled {
		return nil, nil
	} else if int32(hr) < 0 {
		return nil, fmt.Errorf("shell: show file dialog: %#x", hr)
	}

	if !d.multiple {
		path, err := shellItemPath(dialog, -1)
		if err != nil {
			return nil, err
		}
		return []string{path}, nil
	}

	var items *comObject
	if hr := dialog.call(comGetResults, uintptr(unsafe.Pointer(&items))); int32(hr) < 0 || items == nil {
		return nil, fmt.Errorf("shell: selected files: %#x", hr)
	}
	defer items.call(comRelease)
	var count uint32
	if hr := items.call(comGetCount, uintptr(unsafe.Pointer(&count))); int32(hr) < 0 {
		return nil, fmt.Errorf("shell: selected file count: %#x", hr)
	}
	paths := make([]string, 0, count)
	for i := range count {
		path, err := shellItemPath(items, int(i))
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// A negative index requests the single result of an IFileDialog.
// Otherwise obj is the IShellItemArray of a multiple selection.
func shellItemPath(obj *comObject, index int) (string, error) {
	var item *comObject
	var hr uintptr
	if index < 0 {
		hr = obj.call(comGetResult, uintptr(unsafe.Pointer(&item)))
	} else {
		hr = obj.call(comGetItemAt, uintptr(index), uintptr(unsafe.Pointer(&item)))
	}
	if int32(hr) < 0 || item == nil {
		return "", fmt.Errorf("shell: selected item: %#x", hr)
	}
	defer item.call(comRelease)
	var raw *uint16
	if hr := item.call(comGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&raw))); int32(hr) < 0 || raw == nil {
		return "", fmt.Errorf("shell: selected path: %#x", hr)
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(raw)))
	return windows.UTF16PtrToString(raw), nil
}
