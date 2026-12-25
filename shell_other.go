//go:build !darwin && !windows

package shell

import "errors"

func run(Options) error {
	return errors.ErrUnsupported
}

func openDialog(fileDialog) ([]string, error) {
	return nil, errors.ErrUnsupported
}

func messageDialog(string, string, bool) (bool, error) {
	return false, errors.ErrUnsupported
}

func newWindow(map[string]string, *windowHooks) error {
	return errors.ErrUnsupported
}

func contextMenu([]MenuItem) (string, error) {
	return "", errors.ErrUnsupported
}

func showWindow(map[string]string) error {
	return errors.ErrUnsupported
}

func quit() {}

func writeClipboard(clipboardData) error { return errors.ErrUnsupported }

func readClipboard() (clipboardData, error) { return clipboardData{}, errors.ErrUnsupported }

func claimInstance(string, []string, func([]string)) (func(), error) {
	return nil, errors.ErrUnsupported
}

func registerHotkey(accelerator, string, func()) (int, error) { return 0, errors.ErrUnsupported }
func unregisterHotkey(int) error                              { return errors.ErrUnsupported }
