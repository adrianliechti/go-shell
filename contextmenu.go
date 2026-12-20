package shell

import "errors"

// ShowContextMenu opens a native context menu at the mouse pointer and waits
// until the user picks an item or dismisses the menu. It returns the chosen
// item's Command, or "" when the menu was dismissed.
//
// The menu is the platform's own: an NSMenu on macOS, in the appearance of
// the window beneath the pointer, and a Win32 popup menu on Windows, in the
// light or dark app theme. Disabled items show but cannot be chosen;
// Separator items divide groups. Key and its modifiers are ignored: a
// context menu shows no key equivalents.
//
// Call it as Electron calls Menu.popup: when the page reports a right-click,
// off the main goroutine while Run is active. Only one menu or dialog is open
// at a time.
func ShowContextMenu(items []MenuItem) (string, error) {
	if err := validateContextMenu(items); err != nil {
		return "", err
	}

	if err := beginDialog(); err != nil {
		return "", err
	}

	defer dialogMu.Unlock()
	return contextMenu(items)
}

func validateContextMenu(items []MenuItem) error {
	if len(items) == 0 {
		return errors.New("shell: a context menu needs items")
	}

	for _, item := range items {
		if !item.Separator && (item.Title == "" || item.Command == "") {
			return errors.New("shell: a context menu item needs a Title and a Command")
		}
	}

	return nil
}
