package win32

import (
	"math"
	"testing"
)

func TestWheelLines(t *testing.T) {
	for n, want := range map[uint32]float64{0: 0, 1: 1, 3: 3, 10: 10, math.MaxUint32: wheelPageLines, 5000: 100} {
		if got := linesOfSetting(n); got != want {
			t.Errorf("%d: %v, want %v", n, got, want)
		}
	}
	if got := wheelLines(spiGetWheelScrollLines); got < 0 || got > 100 {
		t.Errorf("this computer's setting gives %v lines", got)
	}
}
