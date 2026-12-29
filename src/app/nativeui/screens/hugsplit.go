package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// hugSplit is a list over its details pane where the list is only as tall as
// its rows and the pane takes the rest (#dxBar, whose pane is flex:1): a
// long list gives way before the pane gets less than its own height.
type hugSplit struct {
	ui.Node
	list, pane ui.Widget
	// top is the space over the list; lh and ph are the two parts' own
	// heights when it was last measured.
	top, lh, ph float64
}

const hugGap = 8

// listWrap is a list in its .vm-table-wrap, a little under what is over it.
func listWrap(list *ui.List) *listBox {
	b := &listBox{Box: *ui.VBox(0, list), list: list}
	b.Grow = 1
	b.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Top: 8 * x.Sp()}} }
	return b
}

// listBox is listWrap's box.
type listBox struct {
	ui.Box
	list *ui.List
	pad  float64
}

func (b *listBox) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	b.pad = 8 * x.Sp()
	return b.Box.Measure(x, avail)
}

// ShrinkFloor keeps the list's header and a row or two on a short window;
// the card scrolls where even that doesn't fit.
func (b *listBox) ShrinkFloor(least bool) float64 {
	return b.pad + b.list.ShrinkFloor(least)
}

func newHugSplit(list, pane ui.Widget) *hugSplit {
	s := &hugSplit{list: list, pane: pane}
	s.Children = []ui.Widget{list, pane}
	s.Grow = 1
	return s
}

func (s *hugSplit) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	free := ui.Size{W: avail.W, H: math.Inf(1)}
	s.top, s.lh, s.ph = 8*x.Sp(), ui.MeasureOf(x, s.list, free).H, ui.MeasureOf(x, s.pane, free).H
	return ui.Size{W: avail.W, H: s.top + s.lh + hugGap + s.ph}
}

// ShrinkFloor is what the two keep in a short window.
func (s *hugSplit) ShrinkFloor(least bool) float64 {
	h := s.top + hugGap
	for i, own := range []float64{s.lh, s.ph} {
		if f, ok := s.Children[i].(interface{ ShrinkFloor(least bool) float64 }); ok {
			own = math.Min(own, f.ShrinkFloor(least)) // a pane with nothing to give up says so with infinity
		}
		h += own
	}
	return h
}

func (s *hugSplit) Layout(x *ui.Ctx, r ui.Rect) {
	s.Bounds = r
	r.Y, r.H = r.Y+8*x.Sp(), math.Max(0, r.H-8*x.Sp())
	free := ui.Size{W: r.W, H: math.Inf(1)}
	lh, ph := ui.MeasureOf(x, s.list, free).H, ui.MeasureOf(x, s.pane, free).H
	if room := r.H - hugGap - ph; lh > room {
		floor := 0.0
		if f, ok := s.list.(interface{ ShrinkFloor(least bool) float64 }); ok {
			floor = f.ShrinkFloor(false)
		}
		lh = math.Min(lh, math.Max(room, math.Min(floor, r.H-hugGap)))
	}
	s.list.Layout(x, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: math.Max(0, lh)})
	s.pane.Layout(x, ui.Rect{X: r.X, Y: r.Y + lh + hugGap, W: r.W, H: math.Max(0, r.H-lh-hugGap)})
}

// HeldPane is the details pane under the list.
func (s *hugSplit) HeldPane() *ui.DetailsPane {
	if h, ok := s.pane.(interface{ HeldPane() *ui.DetailsPane }); ok {
		return h.HeldPane()
	}
	return nil
}

func (s *hugSplit) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &s.Node) }
func (s *hugSplit) Event(*ui.Ctx, *ui.Event) bool { return false }
