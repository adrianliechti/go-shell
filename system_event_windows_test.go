//go:build windows

package shell

import (
	"testing"
	"unsafe"
)

func TestSystemEventForMessages(t *testing.T) {
	colors := utf16("ImmersiveColorSet")
	environment := utf16("Environment")

	for _, tc := range []struct {
		name         string
		msg, wp, lp  uintptr
		want         SystemEvent
		wantRecorded bool
	}{
		{"colors changed", wmSettingChange, 0, uintptr(unsafe.Pointer(colors)), SystemThemeChanged, true},
		{"another setting", wmSettingChange, 0, uintptr(unsafe.Pointer(environment)), 0, false},
		{"setting without a name", wmSettingChange, 0, 0, 0, false},
		{"work area action", wmSettingChange, spiSetWorkArea, 0, 0, false},
		{"lock", wmWTSSessionChange, wtsSessionLock, 0, SessionLocked, true},
		{"unlock", wmWTSSessionChange, wtsSessionUnlock, 0, SessionUnlocked, true},
		{"console connect", wmWTSSessionChange, wtsConsoleConnect, 0, SessionConnected, true},
		{"remote connect", wmWTSSessionChange, wtsRemoteConnect, 0, SessionConnected, true},
		{"console disconnect", wmWTSSessionChange, wtsConsoleDisconnect, 0, SessionDisconnected, true},
		{"remote disconnect", wmWTSSessionChange, wtsRemoteDisconnect, 0, SessionDisconnected, true},
		{"logon is not reported", wmWTSSessionChange, 5, 0, 0, false},
		{"remote control is not reported", wmWTSSessionChange, 9, 0, 0, false},
		{"suspend", wmPowerBroadcast, pbtAPMSuspend, 0, SystemSuspending, true},
		{"automatic resume", wmPowerBroadcast, pbtAPMResumeAutomatic, 0, SystemResumed, true},
		{"resume after input repeats the automatic one", wmPowerBroadcast, 0x7, 0, 0, false},
		{"battery status", wmPowerBroadcast, 0xA, 0, 0, false},
		{"unrelated message", wmDisplayChange, wtsSessionLock, 0, 0, false},
	} {
		got, ok := systemEventFor(tc.msg, tc.wp, tc.lp)
		if ok != tc.wantRecorded || got != tc.want {
			t.Errorf("%s: systemEventFor = %v, %v; want %v, %v", tc.name, got, ok, tc.want, tc.wantRecorded)
		}
	}
}
