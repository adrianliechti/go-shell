package shell

import "strconv"

// SystemEvent is something that happened to the machine or the user's session,
// which an app often has to react to: a lock screen hides what it shows, a
// reconnected remote session has new display surfaces, and a resumed machine
// has stale connections.
type SystemEvent int

const (
	// SystemThemeChanged: the user changed the colors of Windows, between the
	// light and dark theme or the accent color. Read DarkMode for the result.
	SystemThemeChanged SystemEvent = iota + 1

	// SessionLocked and SessionUnlocked: the workstation was locked or unlocked.
	SessionLocked
	SessionUnlocked

	// SessionConnected: the session was connected to the console or, remote,
	// to a client again, by a reconnect or a switch of user. Windows 365 and
	// Remote Desktop sessions give new display surfaces now, so what drew on
	// the old ones has to be drawn again.
	SessionConnected

	// SessionDisconnected: the session lost its console or remote client but
	// keeps running.
	SessionDisconnected

	// SystemSuspending: the machine is about to sleep or hibernate.
	SystemSuspending

	// SystemResumed: the machine woke up. Sent whether or not the user was
	// there to wake it.
	SystemResumed
)

func (e SystemEvent) String() string {
	switch e {
	case SystemThemeChanged:
		return "SystemThemeChanged"
	case SessionLocked:
		return "SessionLocked"
	case SessionUnlocked:
		return "SessionUnlocked"
	case SessionConnected:
		return "SessionConnected"
	case SessionDisconnected:
		return "SessionDisconnected"
	case SystemSuspending:
		return "SystemSuspending"
	case SystemResumed:
		return "SystemResumed"
	}

	return "SystemEvent(" + strconv.Itoa(int(e)) + ")"
}

// DarkMode reports whether Windows apps are set to the dark theme, the setting
// a window should follow. It is false where there is no such setting. Read it
// again after SystemThemeChanged.
func DarkMode() bool { return darkMode() }
