//go:build !darwin && !windows

package shell

import "errors"

func platformCanDecode(string) bool { return false }

func newDecoder(MediaTrack, DecoderOptions) (decoderBackend, error) {
	return nil, errors.ErrUnsupported
}
