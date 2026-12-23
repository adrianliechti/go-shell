package shell

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func (b BrowserOptions) setRegistered(register bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := b.updateRegistration(registry.CURRENT_USER, exe, register); err != nil {
		return fmt.Errorf("shell: browser registration: %w", err)
	}
	// SHCNE_ASSOCCHANGED: let Explorer update its cached associations.
	windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify").Call(0x08000000, 0, 0, 0)
	return nil
}

// The only shared key we touch is RegisteredApplications. The browser's
// own keys describe candidates. Windows owns the user's default choices.
func (b BrowserOptions) updateRegistration(root registry.Key, exe string, register bool) error {
	client := b.clientKey()
	current, err := registeredString(root, registeredApps, b.Name)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if err == nil && !strings.EqualFold(current, client+`\Capabilities`) {
		if !register {
			return nil
		}
		return fmt.Errorf("%q is already registered by another app", b.Name)
	}

	if register {
		for _, v := range b.registration(exe) {
			k, _, err := registry.CreateKey(root, v.key, registry.SET_VALUE)
			if err != nil {
				return err
			}
			err = k.SetStringValue(v.name, v.value)
			k.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}

	// An older copy may be removed after a new one has registered.
	command, err := registeredString(root, client+`\shell\open\command`, "")
	if errors.Is(err, registry.ErrNotExist) || err == nil && !strings.EqualFold(command, `"`+exe+`"`) {
		return nil
	}
	if err != nil {
		return err
	}
	k, err := registry.OpenKey(root, registeredApps, registry.SET_VALUE)
	if err == nil {
		err = k.DeleteValue(b.Name)
		k.Close()
	}
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	// Delete only our three private subtrees. Never remove the shared
	// RegisteredApplications, Classes or StartMenuInternet keys.
	deleteTree := windows.NewLazySystemDLL("advapi32.dll").NewProc("RegDeleteTreeW")
	for _, key := range []string{`Software\Classes\` + b.ID + ".URL", `Software\Classes\` + b.ID + ".HTML", client} {
		status, _, _ := deleteTree.Call(uintptr(root), uintptr(unsafe.Pointer(utf16(key))))
		if err := syscall.Errno(status); err != 0 && err != windows.ERROR_FILE_NOT_FOUND {
			return err
		}
	}
	return nil
}

func registeredString(root registry.Key, key, name string) (string, error) {
	k, err := registry.OpenKey(root, key, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()
	value, _, err := k.GetStringValue(name)
	return value, err
}
