package nativeui

import "math"

// TipCarder is a control that shows a small card (.simm-tip) instead of a
// line of text while the pointer rests on one of its parts, or while it
// has the keyboard's focus. TipCard gives the card for the point and the
// part it belongs to; nil shows none.
type TipCarder interface {
	TipCard(p Point) (card Widget, part Rect)
}

// tipCardW is the card's width with its line.
const tipCardW = 324.0

// syncTipCard shows the card of the part of w under p, or takes the one
// that shows away.
func (u *UI) syncTipCard(w Widget, p Point) {
	var card Widget
	var part Rect
	if tc, ok := w.(TipCarder); ok && !w.Base().Disabled {
		card, part = tc.TipCard(p)
	}
	if card == nil && u.tipCard == nil || card != nil && u.tipCard != nil && part == u.tipCardAt {
		return
	}
	u.tipCard, u.tipCardAt = card, part
	u.Ctx.Invalidate()
}

// paintTipCard draws the card over everything: above its part when it
// fits there, else under it (simmTipPosition).
func (u *UI) paintTipCard(x *Ctx, c Canvas, win Rect) {
	card, part := u.tipCard, u.tipCardAt
	if card == nil && u.keyboard && u.focus != nil {
		if tc, ok := u.focus.(TipCarder); ok {
			b := u.focus.Base().Bounds
			card, part = tc.TipCard(Point{b.X + b.W/2, b.Y + b.H/2})
		}
	}
	if card == nil {
		return
	}
	const pad, gap = 12.0, 8.0
	w := math.Min(tipCardW, win.W-24)
	h := math.Ceil(MeasureOf(x, card, Size{w - 28, math.Inf(1)}).H + 24)
	left := math.Max(win.X+pad, math.Min(part.X+part.W/2-w/2, win.Right()-pad-w))
	top := part.Y - h - gap
	if top < win.Y+pad {
		top = part.Bottom() + gap
	}
	if top+h > win.Bottom()-pad {
		top = math.Max(win.Y+pad, win.Bottom()-pad-h)
	}
	r := Rect{math.Round(left), math.Round(top), w, h}
	BoxShadow(c, r, 10, 14, 32, Color{16, 24, 40, 36})
	BoxShadow(c, r, 10, 2, 6, Color{16, 24, 40, 15})
	c.FillRoundRect(r, 10, x.Theme.Themed(Hex("#ffffff"), TwinFill))
	c.StrokeRoundRect(r, 10, 1, x.Theme.Themed(Hex("#d6dce5"), TwinFill))
	card.Layout(x, Rect{r.X + 14, r.Y + 12, r.W - 28, r.H - 24})
	card.Paint(x, c)
}

// InfoDot is .rp-tile-info: a small round button with an i that shows its
// card while the pointer or the keyboard's focus is on it.
type InfoDot struct {
	Node
	Card func() Widget
}

// NewInfoDot makes the button; label is what a screen reader says.
func NewInfoDot(label string, card func() Widget) *InfoDot {
	d := &InfoDot{Card: card}
	d.Focusable, d.Label = true, label
	return d
}

func (d *InfoDot) TipCard(p Point) (Widget, Rect) {
	if d.Card == nil || !d.Bounds.Contains(p) {
		return nil, Rect{}
	}
	return d.Card(), d.Bounds
}

func (d *InfoDot) Measure(*Ctx, Size) Size { return Size{15, 15} }
func (d *InfoDot) Layout(_ *Ctx, r Rect)   { d.Bounds = r }
func (d *InfoDot) Event(*Ctx, *Event) bool { return false }

func (d *InfoDot) Paint(x *Ctx, c Canvas) {
	fill, line, ink := Hex("#f6f8fc"), Hex("#d6dce5"), Hex("#52647c")
	if x.Hovered(d) || x.FocusVisible(d) {
		fill, line, ink = Hex("#edf3fe"), Hex("#93b4f5"), Hex("#1d4ed8")
	}
	r := Rect{d.Bounds.X, d.Bounds.Y + (d.Bounds.H-15)/2, 15, 15}
	c.FillRoundRect(r, 7.5, x.Theme.Themed(fill, TwinFill))
	c.StrokeRoundRect(r, 7.5, 1, x.Theme.Themed(line, TwinFill))
	InfoMark(c, Rect{r.X + 2.5, r.Y + 2.5, 10, 10}, x.Theme.Themed(ink, TwinText))
}

// InfoMark is simmInfoSvg: a circled i on a 16-unit box.
func InfoMark(c Canvas, r Rect, ink Color) {
	k := r.W / 16
	c.StrokeRoundRect(Rect{r.X + 1.5*k, r.Y + 1.5*k, 13 * k, 13 * k}, 6.5*k, 1.4*k, ink)
	w := 1.6 * k
	c.FillRoundRect(Rect{r.X + 8*k - w/2, r.Y + 7.2*k - w/2, w, 3.6*k + w}, w/2, ink)
	c.FillRoundRect(Rect{r.X + 8*k - w/2, r.Y + 4.9*k - w/2, w, 0.2*k + w}, w/2, ink)
}
