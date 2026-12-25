//go:build windows

package livetest

import (
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	shell "github.com/adrianliechti/go-shell"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	wmPowerBroadcast   = 0x0218
	wmWTSSessionChange = 0x02B1
)

var (
	wtsapi32                             = windows.NewLazySystemDLL("wtsapi32.dll")
	procWTSRegisterSessionNotification   = wtsapi32.NewProc("WTSRegisterSessionNotification")
	procWTSUnRegisterSessionNotification = wtsapi32.NewProc("WTSUnRegisterSessionNotification")
)

// systemLog records Options.OnSystemEvent calls.
var systemLog eventLog

type eventLog struct {
	mu  sync.Mutex
	got []shell.SystemEvent
}

func (l *eventLog) add(e shell.SystemEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.got = append(l.got, e)
}

func (l *eventLog) all() []shell.SystemEvent {
	l.mu.Lock()
	defer l.mu.Unlock()

	return slices.Clone(l.got)
}

// post sends a message to the app window and returns its answer.
func post(t *testing.T, msg, wp, lp uintptr) uintptr {
	t.Helper()

	r, _, _ := procSendMessage.Call(appWindow(t), msg, wp, lp)

	return r
}

// expect waits for the events after the first n recorded, and for nothing more.
func expect(t *testing.T, n int, want ...shell.SystemEvent) {
	t.Helper()

	waitFor(t, "the system events", func() bool { return len(systemLog.all()) >= n+len(want) })
	time.Sleep(100 * time.Millisecond) // an extra, unwanted call would arrive now

	if got := systemLog.all()[n:]; !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestSessionAndPowerEventsAreReportedInOrder(t *testing.T) {
	n := len(systemLog.all())

	post(t, wmWTSSessionChange, 7, 1)  // WTS_SESSION_LOCK
	post(t, wmWTSSessionChange, 8, 1)  // WTS_SESSION_UNLOCK
	post(t, wmWTSSessionChange, 4, 1)  // WTS_REMOTE_DISCONNECT
	post(t, wmWTSSessionChange, 3, 1)  // WTS_REMOTE_CONNECT
	post(t, wmWTSSessionChange, 5, 1)  // WTS_SESSION_LOGON: not reported
	post(t, wmPowerBroadcast, 0x4, 0)  // PBT_APMSUSPEND
	post(t, wmPowerBroadcast, 0x12, 0) // PBT_APMRESUMEAUTOMATIC
	post(t, wmPowerBroadcast, 0x7, 0)  // PBT_APMRESUMESUSPEND: the same wake-up

	expect(t, n,
		shell.SessionLocked, shell.SessionUnlocked, shell.SessionDisconnected, shell.SessionConnected,
		shell.SystemSuspending, shell.SystemResumed,
	)
}

func TestPowerBroadcastIsAnsweredTrue(t *testing.T) {
	n := len(systemLog.all())

	if r := post(t, wmPowerBroadcast, 0x4, 0); r != 1 {
		t.Fatalf("WM_POWERBROADCAST answered %d, want TRUE", r)
	}

	expect(t, n, shell.SystemSuspending)
}

func TestThemeChangeIsReportedForTheColorSetOnly(t *testing.T) {
	n := len(systemLog.all())

	colors, _ := syscall.UTF16PtrFromString("ImmersiveColorSet")
	other, _ := syscall.UTF16PtrFromString("Environment")

	post(t, wmSettingChange, 0, uintptr(unsafe.Pointer(other)))
	post(t, wmSettingChange, 0, uintptr(unsafe.Pointer(colors)))
	post(t, wmSettingChange, 0, 0)

	expect(t, n, shell.SystemThemeChanged)
}

func TestDarkModeFollowsTheAppsSetting(t *testing.T) {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		t.Skipf("no theme setting: %v", err)
	}

	defer key.Close()

	light, _, err := key.GetIntegerValue("AppsUseLightTheme")
	if err != nil {
		t.Skipf("no AppsUseLightTheme: %v", err)
	}

	if got := shell.DarkMode(); got != (light == 0) {
		t.Fatalf("DarkMode = %v with AppsUseLightTheme = %d", got, light)
	}
}

// The app asked for session notifications for its window, and for no other:
// unregistering succeeds only for a window that was registered.
func TestTheAppWindowWatchesSessionChanges(t *testing.T) {
	other := create(t, shell.WindowOptions{Title: "never registered", Path: "/", Hidden: true})

	hwnd := other.Handle()
	if hwnd == 0 {
		t.Fatal("the window has no handle")
	}

	if r, _, _ := procWTSUnRegisterSessionNotification.Call(hwnd); r != 0 {
		t.Fatal("a window that never registered could unregister; the check proves nothing")
	}

	app := appWindow(t)

	r, _, err := procWTSUnRegisterSessionNotification.Call(app)
	if r == 0 {
		t.Fatalf("the app window was not watching session changes: %v", err)
	}

	// Give it back, so the other tests and the next run see the app as it was.
	if r, _, err := procWTSRegisterSessionNotification.Call(app, 0); r == 0 {
		t.Fatalf("registering again: %v", err)
	}
}
