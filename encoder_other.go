//go:build !darwin && !windows

package shell

import "errors"

func platformCanEncode() bool { return false }

func newEncoder(EncoderOptions) (encoderBackend, error) { return nil, errors.ErrUnsupported }
