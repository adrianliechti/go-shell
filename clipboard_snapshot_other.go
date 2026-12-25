//go:build !darwin && !windows

package shell

import "errors"

func snapshotClipboard() (*ClipboardSnapshot, error) { return nil, errors.ErrUnsupported }

func restoreClipboard(*ClipboardSnapshot) error { return errors.ErrUnsupported }

func clipboardSequence() uint32 { return 0 }
