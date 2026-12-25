//go:build !windows

package shell

import "errors"

const windowHandles = false

func setTrayMenu([]MenuItem) error { return errors.ErrUnsupported }

func registerHotkey(accelerator, string, func()) (int, error) { return 0, errors.ErrUnsupported }
func unregisterHotkey(int) error                              { return errors.ErrUnsupported }

func acquireSingleInstance(string, []string, func([]string)) (func(), error) {
	return nil, errors.ErrUnsupported
}
