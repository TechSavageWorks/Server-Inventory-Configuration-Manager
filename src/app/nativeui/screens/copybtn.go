package screens

import (
	"math"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// dxCopyBtn is copyButton: a 20 px icon button that copies Text and says
// Copied for a moment.
type dxCopyBtn struct {
	ui.Node
	Text   string
	at     time.Time
	failed bool
}

// copySays is how long the button says Copied.
const copySays = 1600 * time.Millisecond

func newDxCopy(text, what string) *dxCopyBtn {
	b := &dxCopyBtn{Text: text}
	b.FixedW, b.FixedH = 20, 20
	b.Focusable, b.Cursor = true, ui.CursorHand
	if what == "" {
		what = "this"
	}
	b.Tooltip, b.Label = "Copy "+what, "Copy "+what
	return b
}

func (b *dxCopyBtn) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 20, H: 20} }
func (b *dxCopyBtn) Layout(_ *ui.Ctx, r ui.Rect)      { b.Bounds = r }

func (b *dxCopyBtn) Paint(x *ui.Ctx, c ui.Canvas) {
	th := x.Theme
	r := b.Bounds
	ink := th.Themed(ui.Hex("#5b6b82"), ui.TwinText)
	said := time.Since(b.at) < copySays
	switch {
	case said && !b.failed:
		c.FillRoundRect(r, 4, th.Themed(ui.Hex("#eef8f1"), ui.TwinFill))
		c.StrokeRoundRect(r, 4, 1, th.Themed(ui.Hex("#b9dcc6"), ui.TwinFill))
		ink = th.Themed(ui.Hex("#1f7a44"), ui.TwinText)
	case x.Hovered(b) || x.FocusVisible(b):
		c.FillRoundRect(r, 4, th.Themed(ui.Hex("#eef3fa"), ui.TwinFill))
		c.StrokeRoundRect(r, 4, 1, th.Themed(ui.Hex("#c9d6e8"), ui.TwinFill))
		ink = th.Themed(ui.Hex("#1765c5"), ui.TwinText)
	}
	ui.Icon(c, "copy", ui.Rect{X: r.X + 3.5, Y: r.Y + 3.5, W: 13, H: 13}, ink)
	if !said {
		return
	}
	word, fill := "Copied", ui.Hex("#1f7a44")
	if b.failed {
		word, fill = "Select it and press Ctrl+C", ui.Hex("#9a3412")
	}
	f := th.SansFont(11, ui.WeightNormal)
	w := c.MeasureText(f, word).W + 12
	at := ui.Rect{X: r.Right() + 4, Y: r.Y + 1, W: w, H: 18}
	if at.Right() > x.WindowSize().W {
		at.X = r.X - 4 - w
	}
	c.FillRoundRect(at, 9, fill)
	ui.TextCentered(c, f, ui.Hex("#ffffff"), at.X+6, at, word)
}

func (b *dxCopyBtn) copy(x *ui.Ctx) {
	b.failed = x == nil || x.Host == nil || !x.Host.SetClipboardText(b.Text)
	b.at = time.Now()
	if x == nil || x.Host == nil {
		return
	}
	x.Invalidate()
	time.AfterFunc(copySays+20*time.Millisecond, x.Host.Invalidate)
}

func (b *dxCopyBtn) Event(x *ui.Ctx, e *ui.Event) bool {
	click := e.Kind == ui.MouseUp && e.Button == ui.ButtonLeft && b.Bounds.Contains(e.Pos) ||
		e.Kind == ui.KeyDown && (e.Key == ui.KeyEnter || e.Key == ui.KeySpace)
	if e.Kind == ui.MouseDown || e.Kind == ui.MouseMove || e.Kind == ui.MouseLeave {
		x.Invalidate()
		return e.Kind == ui.MouseDown
	}
	if !click {
		return false
	}
	b.copy(x)
	return true
}

// copyAfterW is a value whose copy button follows its last word, or starts
// a line of its own when there is no room for it there.
type copyAfterW struct {
	ui.Node
	v *ui.Label
	b *dxCopyBtn
}

// copyAfter is a value with its copy button behind it.
func copyAfter(v *ui.Label, text, what string) ui.Widget {
	v.Wrap = true
	w := &copyAfterW{v: v, b: newDxCopy(text, what)}
	w.Shrink = true
	w.Children = []ui.Widget{v, w.b}
	return w
}

// place finds the button's spot and the size of it all at width w.
func (a *copyAfterW) place(x *ui.Ctx, w float64) (at ui.Point, textY float64, size ui.Size) {
	end, n, lh := a.v.LastLine(x, w)
	if n < 1 {
		n = 1
	}
	side := a.b.FixedH
	gap := math.Max(4, 4*x.Sp())
	tw := ui.MeasureOf(x, a.v, ui.Size{W: w, H: math.Inf(1)}).W
	if end+gap+side > w+0.5 {
		h := lh * float64(n)
		return ui.Point{X: gap, Y: h}, 0, ui.Size{W: math.Max(tw, gap+side), H: h + side}
	}
	top := lh * float64(n-1)
	line := math.Max(lh, side)
	if n <= 1 {
		textY = (line - lh) / 2
	}
	return ui.Point{X: end + gap, Y: top + (line-side)/2}, textY, ui.Size{W: math.Max(tw, end+gap+side), H: top + line}
}

func (a *copyAfterW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	_, _, s := a.place(x, avail.W)
	return s
}

func (a *copyAfterW) Layout(x *ui.Ctx, r ui.Rect) {
	a.Bounds = r
	at, ty, _ := a.place(x, r.W)
	h := ui.MeasureOf(x, a.v, ui.Size{W: r.W, H: math.Inf(1)}).H
	a.v.Layout(x, ui.Rect{X: r.X, Y: r.Y + ty, W: r.W, H: h})
	a.b.Layout(x, ui.Rect{X: r.X + at.X, Y: r.Y + at.Y, W: a.b.FixedW, H: a.b.FixedH})
}

func (a *copyAfterW) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &a.Node) }
func (a *copyAfterW) Event(*ui.Ctx, *ui.Event) bool { return false }

// defRow is one term of a defGrid and what stands beside it.
type defRow struct{ Term, Value ui.Widget }

// defGrid is a dl of two columns: the terms as wide as the widest one, the
// values in the rest.
type defGrid struct {
	ui.Node
	Gap, RowGap float64
	Center      bool
}

func newDefGrid(gap, rowGap float64, rows ...defRow) *defGrid {
	g := &defGrid{Gap: gap, RowGap: rowGap}
	for _, r := range rows {
		g.Children = append(g.Children, r.Term, r.Value)
	}
	return g
}

func (g *defGrid) place(x *ui.Ctx, r ui.Rect, lay bool) float64 {
	tw := 0.0
	for i := 0; i < len(g.Children); i += 2 {
		tw = math.Max(tw, ui.MeasureOf(x, g.Children[i], ui.Size{W: math.Inf(1), H: math.Inf(1)}).W)
	}
	tw = math.Min(math.Ceil(tw), r.W/2)
	vw := math.Max(1, r.W-tw-g.Gap)
	y := r.Y
	for i := 0; i+1 < len(g.Children); i += 2 {
		t, v := g.Children[i], g.Children[i+1]
		th := ui.MeasureOf(x, t, ui.Size{W: tw, H: math.Inf(1)}).H
		vh := ui.MeasureOf(x, v, ui.Size{W: vw, H: math.Inf(1)}).H
		h := math.Max(th, vh)
		if i > 0 {
			y += g.RowGap
		}
		if lay {
			ty, vy := y, y
			if g.Center {
				ty, vy = y+(h-th)/2, y+(h-vh)/2
			}
			t.Layout(x, ui.Rect{X: r.X, Y: ty, W: tw, H: th})
			v.Layout(x, ui.Rect{X: r.X + tw + g.Gap, Y: vy, W: vw, H: vh})
		}
		y += h
	}
	return y - r.Y
}

func (g *defGrid) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := avail.W
	if math.IsInf(w, 1) {
		w = 480
	}
	return ui.Size{W: w, H: g.place(x, ui.Rect{W: w}, false)}
}

func (g *defGrid) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	g.place(x, r, true)
}

func (g *defGrid) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *defGrid) Event(*ui.Ctx, *ui.Event) bool { return false }
