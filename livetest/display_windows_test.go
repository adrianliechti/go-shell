//go:build windows

package livetest

import (
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procFindWindowW = user32.NewProc("FindWindowW")

	// displayChanges counts Options.OnDisplaysChanged calls.
	displayChanges atomic.Int32
)

const (
	wmDisplayChange = 0x007E
	wmSettingChange = 0x001A
	spiSetWorkArea  = 0x002F
	spiSetWallpaper = 0x0014
)

// appWindow is the hidden window that receives the broadcasts a display change
// sends to every top-level window.
func appWindow(t *testing.T) uintptr {
	t.Helper()

	class, err := windows.UTF16PtrFromString("GoShellApp")
	if err != nil {
		t.Fatal(err)
	}

	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(class)), 0)
	if hwnd == 0 {
		t.Fatal("the app window was not found")
	}

	return hwnd
}

func waitForChanges(t *testing.T, want int32) {
	t.Helper()

	waitFor(t, "the display callback", func() bool { return displayChanges.Load() >= want })

	if got := displayChanges.Load(); got != want {
		t.Fatalf("OnDisplaysChanged ran %d times, want %d", got, want)
	}
}

func TestOnDisplaysChangedRunsForDisplayAndWorkAreaChanges(t *testing.T) {
	app := appWindow(t)
	base := displayChanges.Load()

	send(app, wmDisplayChange, 32)
	waitForChanges(t, base+1)

	// A settings change that has nothing to do with displays is not reported.
	send(app, wmSettingChange, spiSetWallpaper)
	time.Sleep(150 * time.Millisecond)

	if got := displayChanges.Load(); got != base+1 {
		t.Fatalf("a wallpaper change ran the callback: %d calls, want %d", got, base+1)
	}

	// Moving the taskbar changes the work area.
	send(app, wmSettingChange, spiSetWorkArea)
	waitForChanges(t, base+2)
}
