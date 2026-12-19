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

func newWindow(map[string]string) error {
	return errors.ErrUnsupported
}

func writeClipboard(clipboardData) error { return errors.ErrUnsupported }

func readClipboard() (clipboardData, error) { return clipboardData{}, errors.ErrUnsupported }
