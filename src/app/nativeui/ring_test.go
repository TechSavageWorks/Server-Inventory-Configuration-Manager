package nativeui

import "testing"

// A ring stays whole at the edge of a scrolling box and never reaches what
// stands past an edge its control is scrolled out of (tools lab, point 353).
func TestRingEndsWhereItsControlIsScrolledOut(t *testing.T) {
	box := Rect{0, 0, 100, 100}
	if got := ringClip(box, Rect{0, 70, 100, 30}, 5); got != (Rect{-5, -5, 110, 110}) {
		t.Error("whole at the edge:", got)
	}
	if got := ringClip(box, Rect{0, 90, 100, 30}, 5); got.Bottom() != 100 {
		t.Error("half out at the bottom:", got)
	}
	if got := ringClip(box, Rect{0, 101, 100, 30}, 5); got.Bottom() != 100 {
		t.Error("out at the bottom:", got)
	}
	if got := ringClip(box, Rect{0, -31, 100, 30}, 5); got.Y != 0 {
		t.Error("out at the top:", got)
	}
}
