//go:build !windows

package shell

import "errors"

func setTrayMenu([]MenuItem) error { return errors.ErrUnsupported }
