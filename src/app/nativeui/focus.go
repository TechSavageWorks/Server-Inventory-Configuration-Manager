package nativeui

import (
	"math"
	"reflect"
)

// keepFocus finds the focused control again after its screen made it anew:
// many parts, the window's bars included, build their controls on every
// layout or poll. It must be the same kind of control under the same name;
// with several, the nearest one.
func (u *UI) keepFocus() {
	old := u.focus
	if old == nil || contains(u.Root, old) {
		return
	}
	for _, o := range u.overlays {
		if contains(o.Widget, old) {
			return
		}
	}
	name := focusName(old)
	if name == "" {
		return
	}
	roots := []Widget{u.Root}
	for _, o := range u.overlays {
		roots = append(roots, o.Widget)
	}
	var best Widget
	near, at := math.Inf(1), old.Base().Bounds
	for _, r := range roots {
		for _, w := range focusables(r) {
			if reflect.TypeOf(w) != reflect.TypeOf(old) || focusName(w) != name {
				continue
			}
			b := w.Base().Bounds
			if d := math.Abs(b.X-at.X) + math.Abs(b.Y-at.Y); d < near {
				best, near = w, d
			}
		}
	}
	if best != nil {
		u.SetFocus(best)
	}
}

func focusName(w Widget) string {
	b := w.Base()
	if b.ID != "" {
		return "#" + b.ID
	}
	switch v := w.(type) {
	case *Button:
		return v.Text + "|" + b.Label
	case *LinkButton:
		return v.Text + "|" + b.Label
	case *Checkbox:
		return v.Text + "|" + b.Label
	}
	return b.Label
}

// focusMark is a focus ring to draw.
type focusMark struct {
	r     Rect
	rad   float64
	color Color
}

// putRing leaves a focused control's ring for after its layer is drawn, so
// its neighbors and the boxes around it never cut it off.
func putRing(c Canvas, x *Ctx, m focusMark) {
	if x.UI == nil || !x.UI.painting {
		c.StrokeRoundRect(m.r, m.rad, 2, m.color)
		return
	}
	x.UI.ring = &m
}

// paintLayer draws a layer, then its focus ring; only what scrolls cuts
// the ring off.
func (u *UI) paintLayer(x *Ctx, c Canvas, layer Widget) {
	u.painting, u.ring = true, nil
	layer.Paint(x, c)
	m := u.ring
	u.painting, u.ring = false, nil
	if m == nil {
		return
	}
	clip := Rect{0, 0, u.size.W, u.size.H}
	for w := Parent(layer, u.focus); w != nil; w = Parent(layer, w) {
		switch w.(type) {
		case *Scroll, *HScroll:
			clip = clip.Intersect(w.Base().Bounds.Inset(Uniform(-5)))
		}
	}
	c.PushClip(clip)
	c.StrokeRoundRect(m.r, m.rad, 2, m.color)
	c.PopClip()
}
