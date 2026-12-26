//go:build !arm64

package shell

import "math"

func (o *comObject) callDouble(slot int, v float64) uintptr {
	return o.call(slot, uintptr(math.Float64bits(v)))
}

func callbackTable(callbacks []uintptr) *uintptr { return &callbacks[0] }
