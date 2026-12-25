package shell

import (
	"errors"
	"testing"
)

func TestSystemEventNames(t *testing.T) {
	for event, want := range map[SystemEvent]string{
		SystemThemeChanged:  "SystemThemeChanged",
		SessionLocked:       "SessionLocked",
		SessionUnlocked:     "SessionUnlocked",
		SessionConnected:    "SessionConnected",
		SessionDisconnected: "SessionDisconnected",
		SystemSuspending:    "SystemSuspending",
		SystemResumed:       "SystemResumed",
		SystemEvent(99):     "SystemEvent(99)",
	} {
		if got := event.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", int(event), got, want)
		}
	}
}

func TestSystemEventsAreDistinct(t *testing.T) {
	seen := map[SystemEvent]bool{}

	for _, e := range []SystemEvent{SystemThemeChanged, SessionLocked, SessionUnlocked, SessionConnected, SessionDisconnected, SystemSuspending, SystemResumed} {
		if e == 0 || seen[e] {
			t.Fatalf("event %v is zero or repeated", e)
		}

		seen[e] = true
	}
}

func TestOnSystemEventIsUnsupportedWithoutWindowHandles(t *testing.T) {
	if desktopSupported {
		t.Skip("this platform supports it")
	}

	err := Run(Options{Title: "App", URL: "http://127.0.0.1:1", OnSystemEvent: func(SystemEvent) {}})
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("Run with OnSystemEvent = %v, want %v", err, errors.ErrUnsupported)
	}
}

func TestDarkModeIsFalseWithoutAThemeSetting(t *testing.T) {
	if desktopSupported {
		t.Skip("reads the user's setting")
	}

	if DarkMode() {
		t.Fatal("DarkMode on a platform without the setting")
	}
}
