package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// viewBox is a list in its own frame inside a window (#svcList): as tall as
// 42% of the window, 118 to 410 px, whatever it holds, scrolling by itself.
type viewBox struct{ ui.Box }

func newViewBox(list ui.Widget) *viewBox {
	b := &viewBox{}
	b.Children = []ui.Widget{ui.NewScroll(list)}
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Line, Padding: ui.Uniform(1)}
	}
	return b
}

func (b *viewBox) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := 410.0
	if x.UI != nil {
		h = math.Max(118, math.Min(410, x.UI.WindowSize().H*0.42))
	}
	return ui.Size{W: avail.W, H: h}
}

// capBox scrolls by itself once its content is taller than a share of the
// window (max-height in vh).
type capBox struct {
	ui.Box
	list  ui.Widget
	share float64
}

func newCapBox(share float64, list ui.Widget) *capBox {
	b := &capBox{list: list, share: share}
	b.Children = []ui.Widget{ui.NewScroll(list)}
	return b
}

func (b *capBox) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := b.list.Measure(x, ui.Size{W: avail.W, H: 1e6}).H
	if x.UI != nil {
		h = math.Min(h, x.UI.WindowSize().H*b.share)
	}
	return ui.Size{W: avail.W, H: h}
}
