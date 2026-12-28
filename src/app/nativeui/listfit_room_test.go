package nativeui

import "testing"

// RoomFor is what the other columns leave, and a dragged width stands.
func TestRoomForOneColumn(t *testing.T) {
	x := &Ctx{Theme: Light}
	l := NewList([]*ListColumn{
		{Key: "a", Title: "Name", Text: func(string) string { return "Finance" }},
		{Key: "b", Title: "Progress", FitW: func(*Ctx, string) float64 { return 900 }, Paint: func(*Ctx, Canvas, string, Rect) {}},
	}, nil)
	l.Rows = func() []string { return []string{"r"} }
	l.FitCols = true
	l.Measure(x, Size{W: 600, H: 200})
	small := l.RoomFor(x, "b")
	l.Measure(x, Size{W: 900, H: 200})
	if big := l.RoomFor(x, "b"); small <= 0 || small >= 600 || big != small+300 {
		t.Fatalf("room %v, then %v", small, big)
	}
	l.sized = map[string]float64{l.colLabel(1): 250}
	l.Measure(x, Size{W: 900, H: 200})
	if got := l.RoomFor(x, "b"); got != 250-2*l.padX() {
		t.Fatalf("dragged %v", got)
	}
}
