package nativeui

import "math"

// LinkButton is the page's .link-button: underlined 600 text in the link
// blue (#1f5fbf, #123f85 on hover) with no box, for Show all and the like.
type LinkButton struct {
	Node
	Text    string
	OnClick func()
	// Fold is a page's <summary>, whose words open in a drawer (rule 330):
	// plain text with a small arrow after it.
	Fold bool
	// Opened is a fold shown in place whose words follow under it: the page
	// drops the arrow then.
	Opened bool
	// Strong is a fold in semibold (.vm-options' summary).
	Strong bool
	// Quiet, when set, gives the words their color (.upd-quiet).
	Quiet func(x *Ctx) Color
	// Flush starts the words at the left edge (padding-left:0).
	Flush bool
	// Ink and InkSize are a fold's words where its section has a color and
	// size of its own; the arrow stays blue.
	Ink     Color
	InkSize float64
	// Size, when set, is the text size, with no room around the words.
	Size float64
	// Plain keeps a link of its own Size in the weight of the words round it
	// (.err-toggle).
	Plain bool
	// Bare is a semibold link without its line (a <summary> with badges
	// of its own after the words).
	Bare bool
}

// NewLinkButton makes a link-styled button.
func NewLinkButton(text string, onClick func()) *LinkButton {
	b := &LinkButton{Text: text, OnClick: onClick, Fold: text == "Details"}
	b.Focusable, b.Cursor, b.Label = true, CursorHand, text
	return b
}

func (b *LinkButton) font(x *Ctx) Font {
	if b.Plain {
		return x.Theme.SansFont(b.Size, WeightNormal)
	}
	if b.Size > 0 {
		return x.Theme.SansFont(b.Size, WeightSemibold)
	}
	if b.Fold && b.InkSize > 0 {
		w := WeightNormal
		if b.Strong {
			w = WeightSemibold
		}
		return x.Theme.SansFont(x.FzSize(b.InkSize, 10.5), w)
	}
	if b.Fold && !b.Strong {
		return x.Theme.SansFont(x.FzSize(12, 10.5), WeightNormal)
	}
	return x.Theme.SansFont(x.FzSize(12, 10.5), WeightSemibold)
}

func (b *LinkButton) Measure(x *Ctx, _ Size) Size {
	m := x.Measure(b.font(x), b.Text)
	if b.Fold && b.Opened {
		return m
	}
	if b.Fold {
		return Size{m.W + 6 + x.Measure(x.Theme.SansFont(b.font(x).Size, WeightBold), "›").W, m.H}
	}
	if b.Size > 0 {
		return m
	}
	if b.Flush {
		return Size{m.W + 4*x.Sp(), m.H + 4}
	}
	return Size{m.W + 8*x.Sp(), m.H + 4}
}

func (b *LinkButton) Layout(_ *Ctx, r Rect) { b.Bounds = r }

func (b *LinkButton) Paint(x *Ctx, c Canvas) {
	col := Hex("#1f5fbf")
	if x.Hovered(b) {
		col = Hex("#123f85")
	}
	col = x.Theme.Themed(col, TwinText)
	if b.Quiet != nil && !x.Hovered(b) {
		col = b.Quiet(x)
	}
	if b.Disabled {
		col = col.WithAlpha(0.45)
	}
	f := b.font(x)
	if b.Fold {
		arrow := x.Theme.Themed(Hex("#2563eb"), TwinText)
		if b.Ink.A > 0 {
			col = x.Theme.Themed(b.Ink, TwinText)
		}
		if b.Disabled {
			col, arrow = col.WithAlpha(0.45), arrow.WithAlpha(0.45)
		}
		TextCentered(c, f, col, b.Bounds.X, b.Bounds, b.Text)
		af := x.Theme.SansFont(f.Size, WeightBold)
		if !b.Opened {
			TextCentered(c, af, arrow, b.Bounds.X+c.MeasureText(f, b.Text).W+6, b.Bounds, "›")
		}
		if x.FocusVisible(b) {
			// The ring stands clear of the words and the arrow.
			putRing(c, x, focusMark{b.Bounds.Inset(Insets{Top: -2, Right: -4, Bottom: -2, Left: -4}), 5, x.Theme.Themed(Hex("#2563eb"), TwinText)})
		}
		return
	}
	tx := b.Bounds.X
	if !b.Flush && !b.Plain && !b.Bare {
		tx += 4 * x.Sp()
	}
	TextCentered(c, f, col, tx, b.Bounds, b.Text)
	w := c.MeasureText(f, b.Text).W
	if !b.Bare {
		y := b.Bounds.Y + b.Bounds.H/2 + f.Size*0.62
		c.FillRect(Rect{tx, y, w, 1}, col)
	}
	if x.FocusVisible(b) {
		c.StrokeRoundRect(b.Bounds, 5, 2, x.Theme.Themed(Hex("#2563eb"), TwinText))
	}
}

// PaintLink draws a list cell's link-button at x: its text, cut to w, in the
// link blue and underlined. It returns the width drawn.
func PaintLink(x *Ctx, c Canvas, f Font, at float64, row Rect, s string, w float64) float64 {
	s = TextFits(c, f, s, w)
	col := x.Theme.Themed(Hex("#1f5fbf"), TwinText)
	TextCentered(c, f, col, at, row, s)
	tw := c.MeasureText(f, s).W
	c.FillRect(Rect{at, math.Round(row.Y + row.H/2 + f.Size*0.62), tw, 1}, col)
	return tw
}

func (b *LinkButton) Event(x *Ctx, e *Event) bool {
	if b.Disabled {
		return false
	}
	switch e.Kind {
	case MouseDown:
		return true
	case MouseUp:
		if b.Bounds.Contains(e.Pos) && b.OnClick != nil {
			b.OnClick()
		}
		return true
	case KeyDown:
		if (e.Key == KeyEnter || e.Key == KeySpace) && b.OnClick != nil {
			b.OnClick()
			return true
		}
	}
	return false
}
