package shell

import (
	"errors"
	"strings"
	"testing"
)

func validTray(t *testing.T) TrayOptions {
	t.Helper()
	return TrayOptions{Icon: testIcon(t)}
}

func TestTrayMenuItemsNeedATitleAndACommand(t *testing.T) {
	if !desktopSupported {
		t.Skip("native tray menus require macOS or Windows")
	}

	for name, items := range map[string][]MenuItem{
		"no title":   {{Command: "a"}},
		"no command": {{Title: "A"}},
		"second bad": {{Title: "A", Command: "a"}, {Title: "B"}},
	} {
		tray := validTray(t)
		tray.Menu = items
		tray.OnMenuCommand = func(string) {}

		if err := tray.validate(); err == nil || !strings.Contains(err.Error(), "needs a Title and a Command") {
			t.Errorf("%s: validate = %v", name, err)
		}
	}

	tray := validTray(t)
	tray.Menu = []MenuItem{{Title: "A", Command: "a"}, {Separator: true}, {Title: "Off", Command: "off", Disabled: true}}
	tray.OnMenuCommand = func(string) {}

	if err := tray.validate(); err != nil {
		t.Fatalf("a menu with a separator and a disabled item is valid: %v", err)
	}
}

func TestTrayMenuNeedsAReceiver(t *testing.T) {
	if !desktopSupported {
		t.Skip("native tray menus require macOS or Windows")
	}

	tray := validTray(t)
	tray.Menu = []MenuItem{{Title: "A", Command: "a"}}

	if err := tray.validate(); err == nil || !strings.Contains(err.Error(), "OnMenuCommand") {
		t.Fatalf("validate = %v, want an error naming OnMenuCommand", err)
	}
}

func TestTrayCallbacksAreUnsupportedWhereThereIsNoNativeTray(t *testing.T) {
	if desktopSupported {
		t.Skip("supported here")
	}

	for name, tray := range map[string]TrayOptions{
		"OnClick":       {Icon: testIcon(t), OnClick: func() {}},
		"OnLeftClick":   {Icon: testIcon(t), OnLeftClick: func() {}},
		"OnRightClick":  {Icon: testIcon(t), OnRightClick: func() {}},
		"Menu":          {Icon: testIcon(t), Menu: []MenuItem{{Title: "A", Command: "a"}}, OnMenuCommand: func(string) {}},
		"OnMenuCommand": {Icon: testIcon(t), OnMenuCommand: func(string) {}},
	} {
		if err := tray.validate(); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%s: validate = %v, want %v", name, err, errors.ErrUnsupported)
		}
	}

	if err := SetTrayMenu(nil); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("SetTrayMenu = %v, want %v", err, errors.ErrUnsupported)
	}
	if err := ToggleTrayPopover(); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("ToggleTrayPopover = %v, want %v", err, errors.ErrUnsupported)
	}
}

func TestToggleTrayPopoverNeedsTheShellRunning(t *testing.T) {
	if !desktopSupported {
		t.Skip("native tray requires macOS or Windows")
	}
	if err := ToggleTrayPopover(); !errors.Is(err, errWindowNotRunning) {
		t.Fatalf("ToggleTrayPopover = %v, want %v", err, errWindowNotRunning)
	}
}

func TestSetTrayMenuNeedsTheShellRunning(t *testing.T) {
	if !desktopSupported {
		t.Skip("native tray menus require macOS or Windows")
	}

	if err := SetTrayMenu([]MenuItem{{Title: "A", Command: "a"}}); !errors.Is(err, errWindowNotRunning) {
		t.Fatalf("SetTrayMenu = %v, want %v", err, errWindowNotRunning)
	}

	running.Store(true)
	defer running.Store(false)

	if err := SetTrayMenu([]MenuItem{{Title: "A"}}); err == nil || !strings.Contains(err.Error(), "needs a Title and a Command") {
		t.Fatalf("SetTrayMenu with a bad item = %v", err)
	}
}
