#include "textflag.h"

// SyscallN invokes this on the system stack with the COM object in
// R0, the method address in R1 and the IEEE 754 bits in R2.
// The first floating-point argument goes in D0 on Windows ARM64.
TEXT callDouble<>(SB),NOSPLIT|NOFRAME,$0-0
	FMOVD R2, F0
	JMP (R1)

TEXT ·callDoubleAddr(SB),NOSPLIT,$0-8
	MOVD $callDouble<>(SB), R0
	MOVD R0, ret+0(FP)
	RET

// Each entry passes the offset of its corresponding Go callback in R9.
// All Media Foundation callbacks here take at most eight integer/pointer
// arguments, so no stack arguments need to move.
#define SLOT(n) MOVD $((16+n)*8), R9; B invokeMedia<>(SB)

TEXT mediaCallbacks<>(SB),NOSPLIT|NOFRAME,$0-0
	SLOT(0)
	SLOT(1)
	SLOT(2)
	SLOT(3)
	SLOT(4)
	SLOT(5)
	SLOT(6)
	SLOT(7)
	SLOT(8)
	SLOT(9)
	SLOT(10)
	SLOT(11)
	SLOT(12)
	SLOT(13)
	SLOT(14)
	SLOT(15)

// Windows requires preservation of D8-D15. Go's windows/arm64 callback
// entry saves the integer registers but can clobber these registers.
// Keep the frame record inside our stack allocation. The callback uses
// the word immediately below the incoming SP for its last argument.
TEXT invokeMedia<>(SB),NOSPLIT|NOFRAME,$0-0
	STP.W (R29, R30), -80(RSP)
	MOVD RSP, R29
	MOVD (R0), R8
	MOVD (R8)(R9), R8
	FSTPD (F8, F9), 16(RSP)
	FSTPD (F10, F11), 32(RSP)
	FSTPD (F12, F13), 48(RSP)
	FSTPD (F14, F15), 64(RSP)
	CALL (R8)
	FLDPD 16(RSP), (F8, F9)
	FLDPD 32(RSP), (F10, F11)
	FLDPD 48(RSP), (F12, F13)
	FLDPD 64(RSP), (F14, F15)
	LDP.P 80(RSP), (R29, R30)
	RET

TEXT ·mediaCallbacksAddr(SB),NOSPLIT,$0-8
	MOVD $mediaCallbacks<>(SB), R0
	MOVD R0, ret+0(FP)
	RET
