package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// rpDiskRow is .rp-disk-row: a disk's tick and words at the left (1.4 parts)
// and where it goes at the right (1 part), each line's cells standing on the
// same base; one column in a window of 900 px or less.
type rpDiskRow struct {
	ui.Node
	at []ui.Rect
}

func (r *rpDiskRow) place(x *ui.Ctx, w float64) float64 {
	const gapX, gapY, pad = 8.4, 2.8, 4.2
	cols := []float64{(w - gapX) * 1.4 / 2.4, (w - gapX) / 2.4}
	if x.UI != nil && x.UI.WindowSize().W <= 900 {
		cols = []float64{w}
	}
	r.at = r.at[:0]
	y := pad
	for i := 0; i < len(r.Children); i += len(cols) {
		line := r.Children[i:]
		if len(line) > len(cols) {
			line = line[:len(cols)]
		}
		h := 0.0
		var hs []float64
		for c, k := range line {
			kh := ui.MeasureOf(x, k, ui.Size{W: cols[c], H: math.Inf(1)}).H
			hs, h = append(hs, kh), math.Max(h, kh)
		}
		left := 0.0
		for c := range line {
			r.at = append(r.at, ui.Rect{X: left, Y: y + h - hs[c], W: cols[c], H: hs[c]})
			left += cols[c] + gapX
		}
		y += h + gapY
	}
	return y - gapY + pad + 1
}

func (r *rpDiskRow) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: r.place(x, avail.W)}
}

func (r *rpDiskRow) Layout(x *ui.Ctx, b ui.Rect) {
	r.Bounds = b
	r.place(x, b.W)
	for i, k := range r.Children {
		c := r.at[i]
		k.Layout(x, ui.Rect{X: b.X + c.X, Y: b.Y + c.Y, W: c.W, H: c.H})
	}
}

func (r *rpDiskRow) Event(*ui.Ctx, *ui.Event) bool { return false }

func (r *rpDiskRow) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRect(ui.Rect{X: r.Bounds.X, Y: r.Bounds.Bottom() - 1, W: r.Bounds.W, H: 1}, x.Theme.Themed(ui.Hex("#eef2f7"), ui.TwinFill))
	ui.PaintChildren(x, c, &r.Node)
}
