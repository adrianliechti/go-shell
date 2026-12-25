package shell

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	wtsapi32                             = windows.NewLazySystemDLL("wtsapi32.dll")
	procWTSRegisterSessionNotification   = wtsapi32.NewProc("WTSRegisterSessionNotification")
	procWTSUnRegisterSessionNotification = wtsapi32.NewProc("WTSUnRegisterSessionNotification")
)

const (
	wmPowerBroadcast   = 0x0218
	wmWTSSessionChange = 0x02B1

	pbtAPMSuspend         = 0x4
	pbtAPMResumeAutomatic = 0x12 // sent on every resume; PBT_APMRESUMESUSPEND only after user input

	wtsConsoleConnect    = 1
	wtsConsoleDisconnect = 2
	wtsRemoteConnect     = 3
	wtsRemoteDisconnect  = 4
	wtsSessionLock       = 7
	wtsSessionUnlock     = 8

	notifyForThisSession = 0
)

// systemEventFor maps a message of the app window to the event it stands for.
func systemEventFor(msg, wp, lp uintptr) (SystemEvent, bool) {
	switch msg {
	case wmSettingChange:
		// Only a change of colors names itself; an SPI_ action's lParam is not
		// a string.
		if wp == 0 && lp != 0 && windows.UTF16PtrToString((*uint16)(unsafe.Pointer(lp))) == "ImmersiveColorSet" {
			return SystemThemeChanged, true
		}

	case wmWTSSessionChange:
		switch wp {
		case wtsSessionLock:
			return SessionLocked, true
		case wtsSessionUnlock:
			return SessionUnlocked, true
		case wtsConsoleConnect, wtsRemoteConnect:
			return SessionConnected, true
		case wtsConsoleDisconnect, wtsRemoteDisconnect:
			return SessionDisconnected, true
		}

	case wmPowerBroadcast:
		switch wp {
		case pbtAPMSuspend:
			return SystemSuspending, true
		case pbtAPMResumeAutomatic:
			return SystemResumed, true
		}
	}

	return 0, false
}
