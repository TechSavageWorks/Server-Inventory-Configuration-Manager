package main

import "testing"

func TestCalculatorFillsAvailableClientArea(t *testing.T) {
	for _, test := range []struct {
		name              string
		w, h              int
		expanded, compact bool
	}{
		{"minimum", minW, minH, false, false},
		{"large", 1382, 930, false, false},
		{"maximized", 2560, 1440, false, false},
		{"expanded on short display", minW, minH, true, true},
		{"expanded minimum", minW, minH + moreH, true, false},
		{"expanded large", 1382, 930, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			l := fitCalculator(test.w, test.h, test.expanded)
			if l.left != edge || test.w-l.left-l.width != edge {
				t.Fatalf("large side gutters: %+v", l)
			}
			if l.compact != test.compact {
				t.Fatalf("incorrect field visibility: %+v", l)
			}
			if end := l.actionTop() + 34; end > l.panelTop || l.panelTop-end > 5 {
				t.Fatalf("actions don't meet the bottom region: end=%d layout=%+v", end, l)
			}
			if l.readoutTop() < l.resultTop || l.readoutTop()+resultH > l.actionTop()-9 {
				t.Fatalf("readout doesn't fit its result panel: %+v", l)
			}
			if test.expanded && test.h-l.panelTop != moreH {
				t.Fatalf("comparison or explanation clipped: %+v", l)
			}
		})
	}
}
