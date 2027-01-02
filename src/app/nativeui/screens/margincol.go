package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// marginCol stacks blocks that each bring their own space over them, as
// margins do on the page: a number is that space (times --sp), a widget is a
// block. What is hidden, or a box with nothing in it, takes no room.
type marginCol struct {
	ui.Node
	over []float64
	// fixed is the space over each block that does not scale (fixedPx).
	fixed []float64
	// Before, when set, runs before the blocks are measured.
	Before func(x *ui.Ctx)
}

// fixedPx is a part of newMarginCol: space that stays the same in every
// window, as var(--s2) does (max(8px, 8*--sp)).
type fixedPx float64

func newMarginCol(parts ...any) *marginCol {
	c, n, f := &marginCol{}, 0.0, 0.0
	for _, p := range parts {
		switch p := p.(type) {
		case int:
			n = float64(p)
		case float64:
			n = p
		case fixedPx:
			f = float64(p)
		case ui.Widget:
			c.Children, c.over, c.fixed = append(c.Children, p), append(c.over, n), append(c.fixed, f)
			n, f = 0, 0
		}
	}
	return c
}

func blank(w ui.Widget) bool {
	if w.Base().Hidden {
		return true
	}
	if l, ok := w.(*ui.Label); ok {
		return l.Text == "" // .migrate-inline-status:empty
	}
	b, ok := w.(*ui.Box)
	return ok && len(b.Children) == 0
}

func (c *marginCol) place(x *ui.Ctx, r ui.Rect, lay bool) (h, w float64) {
	if c.Before != nil {
		c.Before(x)
	}
	for i, k := range c.Children {
		if blank(k) {
			if lay {
				k.Layout(x, ui.Rect{X: r.X, Y: r.Y + h})
			}
			continue
		}
		s := ui.MeasureOf(x, k, ui.Size{W: r.W, H: math.Inf(1)})
		h += c.over[i]*x.Sp() + c.fixed[i]
		if lay {
			k.Layout(x, ui.Rect{X: r.X, Y: r.Y + h, W: r.W, H: s.H})
		}
		h, w = h+s.H, math.Max(w, s.W)
	}
	return h, w
}

func (c *marginCol) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h, w := c.place(x, ui.Rect{W: avail.W}, false)
	if !math.IsInf(avail.W, 1) {
		w = avail.W
	}
	return ui.Size{W: w, H: h}
}

func (c *marginCol) Layout(x *ui.Ctx, r ui.Rect) {
	c.Bounds = r
	c.place(x, r, true)
}

func (c *marginCol) Paint(x *ui.Ctx, cv ui.Canvas) { ui.PaintChildren(x, cv, &c.Node) }
func (c *marginCol) Event(*ui.Ctx, *ui.Event) bool { return false }

// marginCard is .migrate-card with its blocks spaced by their own margins.
func marginCard(title string, parts ...any) *ui.Box {
	h := bodyText(title, 13, ui.WeightBold, "#1b2942")
	h.Wrap = true
	return migrateCard(ui.VBox(0, newMarginCol(append([]any{h}, parts...)...)))
}

// cardGrid is .migrate-cards in two columns, one on a narrow window, the
// cards of a row equally tall.
type cardGrid struct{ ui.Node }

func (g *cardGrid) place(x *ui.Ctx, r ui.Rect, lay bool) float64 {
	gap, n := math.Max(6, 10*x.Sp()), 2
	if x.UI != nil && x.UI.WindowSize().W <= 900 {
		n = 1
	}
	w, y := (r.W-gap*float64(n-1))/float64(n), 0.0
	for i := 0; i < len(g.Children); i += n {
		h := 0.0
		for j := i; j < i+n && j < len(g.Children); j++ {
			h = math.Max(h, ui.MeasureOf(x, g.Children[j], ui.Size{W: w, H: math.Inf(1)}).H)
		}
		if i > 0 {
			y += gap
		}
		for j := i; lay && j < i+n && j < len(g.Children); j++ {
			g.Children[j].Layout(x, ui.Rect{X: r.X + float64(j-i)*(w+gap), Y: r.Y + y, W: w, H: h})
		}
		y += h
	}
	return y
}

func (g *cardGrid) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: g.place(x, ui.Rect{W: avail.W}, false)}
}

func (g *cardGrid) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	g.place(x, r, true)
}

func (g *cardGrid) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *cardGrid) Event(*ui.Ctx, *ui.Event) bool { return false }

// cardPair is .rp-target-pane-grid: two cards side by side, one over the
// other on a narrow window; the second brings the space every card after a
// card has over it.
type cardPair struct{ ui.Node }

func (g *cardPair) place(x *ui.Ctx, r ui.Rect, lay bool) float64 {
	gap, over := 12*x.Sp(), math.Max(8, 12*x.Sp())
	side := x.UI == nil || x.UI.WindowSize().W > 760
	w, y, h := r.W, 0.0, 0.0
	if side {
		w = (r.W - gap) / 2
	}
	for i, k := range g.Children {
		px := r.X
		if i > 0 && side {
			px, y = r.X+w+gap, over
		} else if i > 0 {
			y += gap + over
		}
		kh := ui.MeasureOf(x, k, ui.Size{W: w, H: math.Inf(1)}).H
		if lay {
			k.Layout(x, ui.Rect{X: px, Y: r.Y + y, W: w, H: kh})
		}
		if !side {
			y += kh
		}
		h = math.Max(h, y)
		if side {
			h = math.Max(h, y+kh)
		}
	}
	return h
}

func (g *cardPair) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: g.place(x, ui.Rect{W: avail.W}, false)}
}

func (g *cardPair) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	g.place(x, r, true)
}

func (g *cardPair) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *cardPair) Event(*ui.Ctx, *ui.Event) bool { return false }
