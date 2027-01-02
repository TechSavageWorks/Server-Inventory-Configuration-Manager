package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// The parts Help > Settings, About and the update window share, measured
// on the page (.helper, .cfm-style, .vm-field, .about-actions, the
// .shortcuts-dialog head) at 1366x768.

// setHelp is .helper: 10.5 px, #596b80, wrapping.
func setHelp(text string) *ui.Label {
	l := ui.Text(text, 10.5, ui.WeightNormal, ui.ToneMuted)
	l.Wrap, l.LineHeight = true, 1.45
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#596b80"), ui.TwinText) }
	return l
}

// setStatus is a .helper status line that turns red on an error
// (.helper.error) and hides while empty.
type setStatus struct {
	*ui.Label
	bad bool
}

func newSetStatus() *setStatus {
	s := &setStatus{Label: setHelp("")}
	s.Label.ColorFn = func(x *ui.Ctx) ui.Color {
		if s.bad {
			return x.Theme.Bad
		}
		return x.Theme.Themed(ui.Hex("#596b80"), ui.TwinText)
	}
	s.Hidden = true
	return s
}

// Say shows text, in red when bad; empty text hides the line.
func (s *setStatus) Say(text string, bad bool) {
	s.Text, s.bad, s.Hidden = text, bad, text == ""
}

// setButton is the page's 28 px .primary-button / .secondary-button at
// 12 px (600 with 11 px sides, or 500 with 9 px sides).
func setButton(text string, primary bool, fn func()) *ui.Button {
	var b *ui.Button
	if primary {
		b = ui.PrimaryButton(text, fn)
		b.PadX, b.Weight = 11, ui.WeightSemibold
	} else {
		b = ui.SecondaryButton(text, "", fn)
		b.PadX, b.Weight = 9, 500
	}
	b.Height, b.ExactHeight, b.FontSize = 28, true, 12
	return b
}

// setActions is .about-actions: buttons 6 px apart, 7 px above.
func setActions(ws ...ui.Widget) *ui.Box {
	r := ui.HBox(6, append(ws, ui.Spacer())...)
	r.Align = ui.AlignCenter
	return r
}

// setInput is a 28 px .vm-field input at 12 px.
func setInput(placeholder string, onChange func(string)) *ui.TextField {
	f := ui.NewTextField(placeholder, onChange)
	f.Height, f.FontSize = 28, 12
	return f
}

// setSelect is a 28 px .vm-field select.
func setSelect(opts []ui.Option, value string, onChange func(string)) *ui.Select {
	s := ui.NewSelect(opts, value, onChange)
	// The Settings window's selects: 28 px, 12 px text from 5 px in, as
	// the page draws them (Find server roles keeps "Automatically, inside
	// running Windows…" rather than losing half of it).
	s.Height, s.FontSize, s.Pad = 28, 12, 5
	return s
}

// setField is .vm-field: its label (11.5 px, wrapping) over the control,
// 4 px apart. In a setGrid row the labels line up at the top and the
// controls at the bottom (justify-content:space-between).
func setField(label string, control ui.Widget) *ui.Box {
	l := ui.Text(label, 11.5, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	nameField(label, control)
	return ui.VBox(0, l, ui.Spacer(), &ui.Fixed{Node: ui.Node{FixedH: 4}}, control)
}

// setBelow adds the 8 px a .helper line or the buttons keep above them in
// a Settings section, and takes no room while w is hidden.
func setBelow(w ui.Widget) ui.Widget {
	b := &updGap{ui.VBox(0, w)}
	b.Style.Padding.Top = 8
	return b
}

// setGrid is .set-grid: rows of n equal columns, 8 px between rows and
// 10.5 px between columns, each row's controls on one line.
func setGrid(n int, fields ...ui.Widget) *ui.Box {
	var rows []ui.Widget
	for i := 0; i < len(fields); i += n {
		c := newEqualCols(n, 10.5)
		c.Stretch = true
		end := i + n
		if end > len(fields) {
			end = len(fields)
		}
		c.Children = append([]ui.Widget(nil), fields[i:end]...)
		rows = append(rows, c)
	}
	return ui.VBox(8, rows...)
}

// setCard is .cfm-style: a tick box with a bold line and a smaller
// explanation, the whole card a click target; ticked, its border turns
// blue (#2f6fb5) on #f2f7fd.
type setCard struct {
	ui.Node
	Title, Text string
	Checked     bool
	OnChange    func(bool)
	title, text *ui.Label
}

func newSetCard(title, text string, checked bool, onChange func(bool)) *setCard {
	c := &setCard{Title: title, Text: text, Checked: checked, OnChange: onChange}
	c.title = ui.Text(title, 11.5, ui.WeightBold, ui.ToneText)
	c.title.Wrap = true
	c.text = setHelp(text)
	c.text.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#5b6b80"), ui.TwinText) }
	c.Children = []ui.Widget{c.title, c.text}
	c.Focusable, c.Cursor, c.Label = true, ui.CursorHand, title
	return c
}

// card padding 5.6/7, box 13 px at 3/4 px margins, 10 px gap.
const setCardPadY, setCardPadX, setCardBox = 5.6, 7.0, 13.0

func (c *setCard) textX() float64 { return setCardPadX + 4 + setCardBox + 3 + 10 }

func (c *setCard) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := avail.W
	if math.IsInf(w, 1) {
		w = 640
	}
	tw := w - c.textX() - setCardPadX
	c.title.Text, c.text.Text = c.Title, c.Text
	h := ui.MeasureOf(x, c.title, ui.Size{W: tw, H: math.Inf(1)}).H
	if c.Text != "" {
		h += 2 + ui.MeasureOf(x, c.text, ui.Size{W: tw, H: math.Inf(1)}).H
	}
	return ui.Size{W: w, H: h + 2*setCardPadY + 2}
}

func (c *setCard) Layout(x *ui.Ctx, r ui.Rect) {
	c.Bounds = r
	tx := r.X + c.textX()
	tw := r.W - c.textX() - setCardPadX
	y := r.Y + 1 + setCardPadY
	th := ui.MeasureOf(x, c.title, ui.Size{W: tw, H: math.Inf(1)}).H
	c.title.Layout(x, ui.Rect{X: tx, Y: y, W: tw, H: th})
	c.text.Hidden = c.Text == ""
	if c.Text != "" {
		y += th + 2
		h := ui.MeasureOf(x, c.text, ui.Size{W: tw, H: math.Inf(1)}).H
		c.text.Layout(x, ui.Rect{X: tx, Y: y, W: tw, H: h})
	}
}

func (c *setCard) Paint(x *ui.Ctx, cv ui.Canvas) {
	t := x.Theme
	r := c.Bounds
	border, bg := t.Themed(ui.Hex("#d6dde8"), ui.TwinFill), ui.Transparent
	if c.Checked {
		border, bg = t.Themed(ui.Hex("#2f6fb5"), ui.TwinText), t.Themed(ui.Hex("#f2f7fd"), ui.TwinFill)
	} else if x.Hovered(c) && !c.Disabled {
		bg = t.Themed(ui.Hex("#f8fafc"), ui.TwinFill)
	}
	if bg.A > 0 {
		cv.FillRoundRect(r, 9, bg)
	}
	cv.StrokeRoundRect(r, 9, 1, border)
	box := ui.Rect{X: r.X + 1 + setCardPadX + 4, Y: r.Y + 1 + setCardPadY + 2.1, W: setCardBox, H: setCardBox}
	ui.PaintTickBox(x, cv, box, c.Checked, c.Disabled)
	if x.Focused(c) {
		cv.StrokeRoundRect(box.Inset(ui.Insets{Top: -2, Right: -2, Bottom: -2, Left: -2}), 4, 2, t.Primary)
	}
	ui.PaintChildren(x, cv, &c.Node)
}

func (c *setCard) Event(x *ui.Ctx, e *ui.Event) bool {
	if c.Disabled {
		return false
	}
	switch e.Kind {
	case ui.MouseDown:
		return e.Button == ui.ButtonLeft
	case ui.MouseUp:
		if e.Button == ui.ButtonLeft && c.Bounds.Contains(e.Pos) {
			c.toggle()
		}
		return true
	case ui.KeyDown:
		if e.Key == ui.KeySpace {
			c.toggle()
			return true
		}
	}
	return false
}

func (c *setCard) toggle() {
	c.Checked = !c.Checked
	if c.OnChange != nil {
		c.OnChange(c.Checked)
	}
}
