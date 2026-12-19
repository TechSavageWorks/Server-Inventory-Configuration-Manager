//go:build windows && simm_repl_lab

package continuousrepl

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Short, nonblocking samples can fall inside one Go timer tick on the
// Windows guests. Retain the actual counter delta and its boot frequency.
// The caller owns the start and stop reads. Only their difference is used.
func admissionClock(t *testing.T) (func() (int64, bool), int64) {
	t.Helper()
	lib := windows.NewLazySystemDLL("kernel32.dll")
	freq := lib.NewProc("QueryPerformanceFrequency")
	clock := lib.NewProc("QueryPerformanceCounter")
	requireOK(t, freq.Find())
	requireOK(t, clock.Find())
	var hz int64
	if ok, _, _ := freq.Call(uintptr(unsafe.Pointer(&hz))); ok == 0 || hz <= 0 {
		t.Fatal("unavailable performance counter frequency")
	}
	return func() (int64, bool) {
		var stamp int64
		ok, _, _ := clock.Call(uintptr(unsafe.Pointer(&stamp)))
		return stamp, ok != 0 && stamp >= 0
	}, hz
}
