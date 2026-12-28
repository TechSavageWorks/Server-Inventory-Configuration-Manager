package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// joinedList is a list whose rows share one rounded frame with a thin line
// between them (.migrate-shares, .migrate-run and .restore-run-list).
type joinedList struct {
	ui.Node
	// PadX and PadY are each row's padding, times --sp.
	PadX, PadY float64
	// Lit says which rows are drawn as selected.
	Lit func(i int) bool
}

func newJoinedList(padX, padY float64) *joinedList { return &joinedList{PadX: padX, PadY: padY} }

// Measure is the rows under each other, with 1 px for the frame and lines.
func (l *joinedList) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	px, py := l.PadX*x.Sp(), l.PadY*x.Sp()
	h := 1.0
	for _, c := range l.Children {
		h += ui.MeasureOf(x, c, ui.Size{W: avail.W - 2 - 2*px, H: math.Inf(1)}).H + 2*py + 1
	}
	return ui.Size{W: avail.W, H: h}
}

func (l *joinedList) Layout(x *ui.Ctx, r ui.Rect) {
	l.Bounds = r
	px, py := l.PadX*x.Sp(), l.PadY*x.Sp()
	y := r.Y + 1
	for _, c := range l.Children {
		h := ui.MeasureOf(x, c, ui.Size{W: r.W - 2 - 2*px, H: math.Inf(1)}).H
		c.Layout(x, ui.Rect{X: r.X + 1 + px, Y: y + py, W: r.W - 2 - 2*px, H: h})
		y += h + 2*py + 1
	}
}

func (l *joinedList) Paint(x *ui.Ctx, c ui.Canvas) {
	r := l.Bounds
	line, lit := x.Theme.Themed(ui.Hex("#edf1f6"), ui.TwinFill), x.Theme.Themed(ui.Hex("#f7faff"), ui.TwinFill)
	py := l.PadY * x.Sp()
	for i, k := range l.Children {
		b := k.Base().Bounds
		row := ui.Rect{X: r.X, Y: b.Y - py, W: r.W, H: b.H + 2*py}
		if l.Lit != nil && l.Lit(i) {
			first, last := i == 0, i == len(l.Children)-1
			c.PushClip(row)
			round := row
			if !first {
				round.Y, round.H = round.Y-9, round.H+9
			}
			if !last {
				round.H += 9
			}
			c.FillRoundRect(round, 9, lit)
			c.PopClip()
		}
		if i > 0 {
			c.FillRect(ui.Rect{X: r.X + 1, Y: row.Y - 1, W: r.W - 2, H: 1}, line)
		}
	}
	ui.PaintChildren(x, c, &l.Node)
	c.StrokeRoundRect(r, 9, 1, x.Theme.Themed(ui.Hex("#e0e6ee"), ui.TwinFill))
}

func (l *joinedList) Event(*ui.Ctx, *ui.Event) bool { return false }
