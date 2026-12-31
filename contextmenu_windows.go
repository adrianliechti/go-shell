//go:build windows

package shell

import (
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procCreatePopupMenu  = user32.NewProc("CreatePopupMenu")
	procAppendMenu       = user32.NewProc("AppendMenuW")
	procDestroyMenu      = user32.NewProc("DestroyMenu")
	procTrackPopupMenuEx = user32.NewProc("TrackPopupMenuEx")
)

const (
	mfString    = 0x0000
	mfGrayed    = 0x0001
	mfSeparator = 0x0800

	tpmNoNotify = 0x0080 // with tpmReturnCmd and tpmRightButton

	wmNull = 0x0000

	// uxtheme's PreferredAppMode
	appModeForceDark  = 2
	appModeForceLight = 3
)

func contextMenu(items []MenuItem) (string, error) {
	result := make(chan string, 1)

	if !dispatchTask(task{
		run:    func() { result <- theApp.showContextMenu(items) },
		cancel: func() { result <- "" },
	}) {
		return "", errWindowNotRunning
	}

	return <-result, nil
}

// showContextMenu tracks a popup menu at the pointer, owned by the window
// the user worked with last (the click activated it), and returns the
// chosen item's command. TrackPopupMenuEx runs a modal loop, which still
// dispatches the queue's window messages.
func (a *winApp) showContextMenu(items []MenuItem) string {
	if a.stopping {
		return ""
	}

	owner := a.hwnd
	if sw := a.frontWindow(); sw != nil {
		owner = sw.hwnd
	}

	return trackMenu(owner, items)
}

// trackMenu shows the items at the pointer, owned by owner, and returns the
// chosen item's command, or "" when the user dismissed the menu.
func trackMenu(owner uintptr, items []MenuItem) string {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return ""
	}

	var icons []uintptr

	defer func() {
		procDestroyMenu.Call(menu)

		for _, icon := range icons {
			procDeleteObject.Call(icon)
		}
	}()

	for i, item := range items {
		if item.Separator {
			procAppendMenu.Call(menu, mfSeparator, 0, 0)
			continue
		}

		flags := uintptr(mfString)
		if item.Disabled {
			flags |= mfGrayed
		}

		// IDs start at 1: TrackPopupMenuEx returns 0 for no choice.
		procAppendMenu.Call(menu, flags, uintptr(i+1), uintptr(unsafe.Pointer(utf16(menuLabel(item.Title)))))
	}

	themeMenus()

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))

	icons = setMenuIcons(menu, items, pt)

	// Without the owner in front the menu would stay open after a click
	// elsewhere; the null message lets it close at once (KB135788).
	procSetForegroundWindow.Call(owner)
	chosen, _, _ := procTrackPopupMenuEx.Call(menu, tpmReturnCmd|tpmRightButton|tpmNoNotify,
		uintptr(pt.X), uintptr(pt.Y), owner, 0)
	procPostMessage.Call(owner, wmNull, 0, 0)

	if chosen == 0 || int(chosen) > len(items) {
		return ""
	}

	return items[chosen-1].Command
}

// menuLabel keeps a title's ampersands, which would mark a mnemonic, and
// its tabs, which would start an accelerator column.
func menuLabel(title string) string {
	return strings.NewReplacer("&", "&&", "\t", " ").Replace(title)
}

var menuTheme struct {
	once                sync.Once
	setPreferredAppMode uintptr
	flushMenuThemes     uintptr
}

// themeMenus draws popup menus in the app theme the user chose, light or
// dark: Windows 11 rounds their corners itself, but only paints them dark
// for an app that asks. uxtheme exports the calls by ordinal only
// (SetPreferredAppMode 135 and FlushMenuThemes 136, stable since Windows 10
// 1903); Wails and other Win32 apps use them the same way.
func themeMenus() {
	menuTheme.once.Do(func() {
		module, err := windows.LoadLibrary("uxtheme.dll")
		if err != nil {
			return
		}

		menuTheme.setPreferredAppMode, _ = windows.GetProcAddressByOrdinal(module, 135)
		menuTheme.flushMenuThemes, _ = windows.GetProcAddressByOrdinal(module, 136)
	})

	if menuTheme.setPreferredAppMode == 0 || menuTheme.flushMenuThemes == 0 {
		return
	}

	mode := uintptr(appModeForceLight)
	if darkMode() {
		mode = appModeForceDark
	}

	syscall.SyscallN(menuTheme.setPreferredAppMode, mode)
	syscall.SyscallN(menuTheme.flushMenuThemes)
}
