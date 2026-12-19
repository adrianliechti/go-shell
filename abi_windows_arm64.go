package shell

import (
	"math"
	"syscall"
	"unsafe"
)

func callDoubleAddr() uintptr
func mediaCallbacksAddr() uintptr

// The Windows ARM64 syscall bridge supplies integer arguments only.
func (o *comObject) callDouble(slot int, v float64) uintptr {
	r, _, _ := syscall.SyscallN(callDoubleAddr(), uintptr(unsafe.Pointer(o)), o.vtbl[slot], uintptr(math.Float64bits(v)))
	return r
}

// Each COM slot points at a two-instruction entry in mediaCallbacks.
// Its Go callback lives at the same index in the second half of the
// table. The Go object keeps the whole allocation live.
func mediaVtable(callbacks []uintptr) *uintptr {
	const slots = 16 // keep in sync with mediaCallbacks
	if len(callbacks) > slots {
		panic("shell: too many Media Foundation methods")
	}
	table := new([2 * slots]uintptr)
	base := mediaCallbacksAddr()
	for i, callback := range callbacks {
		table[i] = base + uintptr(i)*8
		table[slots+i] = callback
	}
	return &table[0]
}
