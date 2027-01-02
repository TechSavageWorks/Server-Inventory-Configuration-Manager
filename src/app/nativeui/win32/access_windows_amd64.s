#include "textflag.h"

// The one call of UI Automation the window answers that passes floating
// point numbers (ElementProviderFromPoint) brings them in X1 and X2, where a
// Go callback can't see them: move their bits to the second and third
// integer registers and go on to the callback.
// func pointEntry()
TEXT ·pointEntry(SB), NOSPLIT|NOFRAME, $0-0
	MOVQ X1, DX
	MOVQ X2, R8
	MOVQ ·pointCallback(SB), AX
	JMP  AX

// func pointEntryPC() uintptr
TEXT ·pointEntryPC(SB), NOSPLIT, $0-8
	LEAQ ·pointEntry(SB), AX
	MOVQ AX, ret+0(FP)
	RET
