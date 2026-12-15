package main

// Logical Windows client pixels, before DPI scaling. Only the result grows;
// the density of the inputs and their target sizes don't change on large screens.
const (
	minW, minH = 660, 464
	moreH      = 190
	resultH    = 124
	rowH       = 28
	edge       = 12
	actionBand = 48
)

type calculatorLayout struct {
	left, width             int
	resultTop, resultHeight int
	panelTop                int
	compact                 bool
}

func fitCalculator(w, h int, expanded bool) calculatorLayout {
	l := calculatorLayout{
		left: edge, width: w - 2*edge,
		resultTop: 278, panelTop: h - edge,
		compact: expanded && h < minH+moreH,
	}
	if expanded {
		l.panelTop = h - moreH
	}
	if l.compact {
		l.resultTop -= 215
	}
	l.resultHeight = l.panelTop - l.resultTop - actionBand
	// The native minimum window size normally guarantees this. Preserve
	// drawable controls if Windows reports a transient smaller client area.
	if l.resultHeight < resultH {
		l.resultHeight = resultH
	}
	return l
}

func (l calculatorLayout) readoutTop() int {
	return l.resultTop + (l.resultHeight-resultH)/2
}

func (l calculatorLayout) actionTop() int {
	return l.resultTop + l.resultHeight + 9
}
