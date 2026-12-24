package win32

import "testing"

// A saved or default frame larger than the screen shrinks to it and moves
// inside it; one that fits only moves back onto the screen.
func TestFitRect(t *testing.T) {
	work := rect{0, 0, 1024, 728}
	if got := fitRect(rect{78, 78, 1122, 866}, work); got != (rect{0, 0, 1024, 728}) {
		t.Fatalf("too big: %+v", got)
	}
	if got := fitRect(rect{900, 600, 1700, 1200}, work); got != (rect{224, 128, 1024, 728}) {
		t.Fatalf("off screen: %+v", got)
	}
	if got := fitRect(rect{-300, -50, 500, 550}, rect{-1280, 0, 0, 1024}); got != (rect{-800, 0, 0, 600}) {
		t.Fatalf("left monitor: %+v", got)
	}
}

// 800x600 at 150% is taller than a 1366x768 screen: the least size gives way.
func TestLeastTrackFitsTheScreen(t *testing.T) {
	if got := leastTrack(point{1216, 939}, rect{0, 0, 1366, 720}); got != (point{1216, 720}) {
		t.Fatalf("150%%: %+v", got)
	}
	if got := leastTrack(point{816, 639}, rect{0, 0, 1366, 728}); got != (point{816, 639}) {
		t.Fatalf("100%%: %+v", got)
	}
}
