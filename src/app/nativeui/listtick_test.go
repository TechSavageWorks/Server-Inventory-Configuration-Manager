package nativeui

import "testing"

// The tick column of a FitCols list grows with the others, and keeps its
// width once a column was dragged.
func TestTickColumnGrows(t *testing.T) {
	l := NewList([]*ListColumn{{Key: "a", Title: "A"}, {Key: "b", Title: "B"}}, func() []string { return nil })
	l.Checks, l.FitCols = true, true
	l.sp = 1
	l.Bounds = Rect{W: 1000, H: 400}
	l.fits = []float64{100, 100}
	least := 15 + 2*l.padX()
	if w, want := l.checkW(), least*1000/(least+200); w < want-0.01 || w > want+0.01 {
		t.Fatal(w, want)
	}
	if l.tickX() != l.padX() {
		t.Fatal(l.tickX())
	}
	was := l.checkW()
	l.freeze()
	if w := l.checkW(); w < was-1 || w > was+1 {
		t.Fatal("the tick column jumps when a column is dragged", was, w)
	}
	l.sized, l.TickFixed = nil, true
	if l.checkW() != least {
		t.Fatal(l.checkW(), least)
	}
	l.FitCols = false
	if l.checkW() != ListCheckW {
		t.Fatal(l.checkW())
	}
}
