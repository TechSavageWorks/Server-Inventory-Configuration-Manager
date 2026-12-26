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
}

const hugGap = 8

// listWrap is a list in its .vm-table-wrap, a little under what is over it.
func listWrap(list *ui.List) *ui.Box {
	b := ui.VBox(0, list)
	b.Grow = 1
	b.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Top: 8 * x.Sp()}} }
	return b
}

func newHugSplit(list, pane ui.Widget) *hugSplit {
	s := &hugSplit{list: list, pane: pane}
	s.Children = []ui.Widget{list, pane}
	s.Grow = 1
	return s
}

func (s *hugSplit) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	free := ui.Size{W: avail.W, H: math.Inf(1)}
	return ui.Size{W: avail.W, H: ui.MeasureOf(x, s.list, free).H + hugGap + ui.MeasureOf(x, s.pane, free).H}
}

// ShrinkFloor is what the two keep in a short window.
func (s *hugSplit) ShrinkFloor(least bool) float64 {
	h := float64(hugGap)
	for _, w := range s.Children {
		if f, ok := w.(interface{ ShrinkFloor(least bool) float64 }); ok {
			h += f.ShrinkFloor(least)
		}
	}
	return h
}

func (s *hugSplit) Layout(x *ui.Ctx, r ui.Rect) {
	s.Bounds = r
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
