//go:build windows

package shell

import (
	"errors"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")

	enumMonitorsOnce     sync.Once
	enumMonitorsCallback uintptr

	// enumMonitorsMu guards enumMonitors, which the callback fills while
	// EnumDisplayMonitors runs on the calling goroutine.
	enumMonitorsMu sync.Mutex
	enumMonitors   []uintptr
)

const monitorInfoPrimary = 1

func listDisplays() ([]Display, error) {
	enumMonitorsOnce.Do(func() {
		enumMonitorsCallback = windows.NewCallback(func(monitor, _, _, _ uintptr) uintptr {
			enumMonitors = append(enumMonitors, monitor)
			return 1
		})
	})

	enumMonitorsMu.Lock()
	enumMonitors = nil
	ok, _, err := procEnumDisplayMonitors.Call(0, 0, enumMonitorsCallback, 0)
	handles := enumMonitors
	enumMonitorsMu.Unlock()

	if ok == 0 {
		return nil, errors.New("shell: cannot list the displays: " + err.Error())
	}

	displays := make([]Display, 0, len(handles))
	for _, handle := range handles {
		if d, ok := displayOfMonitor(handle); ok {
			displays = append(displays, d)
		}
	}

	if len(displays) == 0 {
		return nil, errors.New("shell: no displays found")
	}

	return displays, nil
}

func cursorPoint() (Point, error) {
	p := cursorPosition()
	return Point{X: int(p.X), Y: int(p.Y)}, nil
}

func displayAt(p Point) (Display, error) {
	handle, _, _ := procMonitorFromPoint.Call(uintptr(uint64(uint32(int32(p.X)))|uint64(uint32(int32(p.Y)))<<32), monitorDefaultToNearest)

	if d, ok := displayOfMonitor(handle); ok {
		return d, nil
	}

	return Display{}, errors.New("shell: no display at that point")
}

func displayOfMonitor(handle uintptr) (Display, bool) {
	if handle == 0 {
		return Display{}, false
	}

	info := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	if ok, _, _ := procGetMonitorInfo.Call(handle, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return Display{}, false
	}

	return Display{
		Bounds:   rectOf(info.Monitor),
		WorkArea: rectOf(info.Work),
		Scale:    monitorScale(handle),
		Primary:  info.Flags&monitorInfoPrimary != 0,
	}, true
}

func rectOf(r rect) Rect {
	return Rect{X: int(r.Left), Y: int(r.Top), Width: int(r.Right - r.Left), Height: int(r.Bottom - r.Top)}
}

// monitorScale is the effective DPI of the monitor over 96.
func monitorScale(handle uintptr) float64 {
	if procGetDpiForMonitor.Find() == nil {
		var x, y uint32
		if hr, _, _ := procGetDpiForMonitor.Call(handle, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); int32(hr) >= 0 && x != 0 {
			return float64(x) / 96
		}
	}

	return 1
}
