package win32

import (
	"math"
	"unsafe"
)

const (
	spiGetWheelScrollLines = 0x0068
	spiGetWheelScrollChars = 0x006C
	wheelPageLines         = 15
)

var pSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")

// wheelLines is how many lines one notch of the wheel scrolls: the setting
// in Windows' mouse options (3 unless the user changed it), as in Edge.
// "One screen at a time" counts as wheelPageLines.
func wheelLines(setting uintptr) float64 {
	n := uint32(3)
	if r, _, _ := pSystemParametersInfoW.Call(setting, 0, uintptr(unsafe.Pointer(&n)), 0); r == 0 {
		return 3
	}
	return linesOfSetting(n)
}

func linesOfSetting(n uint32) float64 {
	if n == math.MaxUint32 {
		return wheelPageLines
	}
	return math.Min(float64(n), 100)
}
