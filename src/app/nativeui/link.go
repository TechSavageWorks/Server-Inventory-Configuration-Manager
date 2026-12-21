package nativeui

// LinkButton is the page's .link-button: underlined 600 text in the link
// blue (#1f5fbf, #123f85 on hover) with no box, for Show all and the like.
type LinkButton struct {
	Node
	Text    string
	OnClick func()
}

// NewLinkButton makes a link-styled button.
func NewLinkButton(text string, onClick func()) *LinkButton {
	b := &LinkButton{Text: text, OnClick: onClick}
	b.Focusable, b.Cursor, b.Label = true, CursorHand, text
	return b
}

func (b *LinkButton) font(x *Ctx) Font { return x.Theme.SansFont(x.FzSize(12, 10.5), WeightSemibold) }

func (b *LinkButton) Measure(x *Ctx, _ Size) Size {
	m := x.Measure(b.font(x), b.Text)
	return Size{m.W + 8*x.Sp(), m.H + 4}
}

func (b *LinkButton) Layout(_ *Ctx, r Rect) { b.Bounds = r }

func (b *LinkButton) Paint(x *Ctx, c Canvas) {
	col := Hex("#1f5fbf")
	if x.Hovered(b) {
		col = Hex("#123f85")
	}
	col = x.Theme.Themed(col, TwinText)
	f := b.font(x)
	tx := b.Bounds.X + 4*x.Sp()
	TextCentered(c, f, col, tx, b.Bounds, b.Text)
	w := c.MeasureText(f, b.Text).W
	y := b.Bounds.Y + b.Bounds.H/2 + f.Size*0.62
	c.FillRect(Rect{tx, y, w, 1}, col)
	if x.FocusVisible(b) {
		c.StrokeRoundRect(b.Bounds, 5, 2, x.Theme.Themed(Hex("#2563eb"), TwinText))
	}
}

func (b *LinkButton) Event(x *Ctx, e *Event) bool {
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
