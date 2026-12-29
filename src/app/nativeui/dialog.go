package nativeui

import "math"

// Dialog is .modal: a header with title and Close, a scrolling body and a
// footer of buttons, over the page's blurred backdrop.
type Dialog struct {
	Node
	Title string
	Body  Widget
	Foot  []Widget
	Wide  bool
	// Width, HeadH, TitleSize and PadX override the .modal look (540 or
	// 780 px wide, a 61 px header, a 16 px bold title, 20 px sides) for
	// dialogs with their own CSS, such as the color picker.
	Width, HeadH, TitleSize, PadX float64
	// BodyMaxH caps the body's height for a window this tall
	// (.ux-settings-dialog .modal-body: max-height:min(72vh,780px)).
	BodyMaxH func(winH float64) float64
	close    *IconButton
	body     *Scroll
	foot     *Box
	ov       *Overlay
	ui       *UI
	// OnClose runs when the dialog is dismissed (Escape, Close or a footer action that calls Close).
	OnClose func()
	// Top, when set, places the dialog that far from the window's top
	// instead of centering it (the command palette's clamp(34px,9vh,100px)).
	Top func(winH float64) float64
	// head holds widgets shown in the header before Close (.vss-head-actions).
	head      []Widget
	headRight float64
	// Plain leaves out the header with its line and Close: the body starts
	// with the dialog's own title (.upd-dialog-head).
	Plain bool
	// Look, when set, gives the window colors of its own (#dsDialog).
	Look func(Theme) Theme
	// Card gives the window the cards' surface and lines (var(--panel) and
	// var(--border), as #alMailSetup): gray in dark, not navy.
	Card bool
	// Mark is an icon on a soft tile before the title, and Radius the
	// window's corners where they aren't 14 px.
	Mark   string
	Radius float64
	// NoClose leaves out the × (the page's small dialogs close with Done or
	// Escape).
	NoClose bool
	// closeText replaces the × with a bordered "Close" button
	// (.ux-command-close); see UseCloseText.
	closeText *Button
	closeOver float64
}

// UseCloseText shows a text Close button in the header instead of the ×.
func (d *Dialog) UseCloseText(text string) {
	// .ux-command-close: 13 px text, padding 7px 11px (35 px high).
	b := NewButton(text, "", BtnSecondary, func() { d.Close() })
	b.Small, b.Height, b.PadX, b.FontSize, b.Weight = true, 35, 11, 13, WeightNormal
	was := d.closeText
	d.closeText = b
	for i, c := range d.Children {
		// Asked again (webDialog's own Close, then Cancel), the new one
		// takes the place of the first.
		if c == Widget(d.close) || was != nil && c == Widget(was) {
			d.Children[i] = b
		}
	}
}

// CloseTextButton is the header's text Close after UseCloseText, so a
// window can give it its own size (.shortcuts-head's 28 px button).
func (d *Dialog) CloseTextButton() *Button { return d.closeText }

// UsePlainClose draws the × without a box, size px square, over px into the
// header's right padding (.ds-action).
func (d *Dialog) UsePlainClose(size, over float64) {
	d.close.Plain, d.close.Size, d.close.IconSize = true, size, 18
	d.closeOver = over
}

// SetHeadActions puts buttons in the header, 8 px apart, before Close.
func (d *Dialog) SetHeadActions(ws ...Widget) {
	keep := d.Children[:0]
	for _, c := range d.Children {
		drop := false
		for _, h := range d.head {
			drop = drop || c == h
		}
		if !drop {
			keep = append(keep, c)
		}
	}
	d.head = ws
	d.Children = append(keep, ws...)
}

// NewDialog builds a dialog; call Show to open it.
func NewDialog(title string, body Widget, foot ...Widget) *Dialog {
	d := &Dialog{Title: title, Body: body, Foot: foot}
	d.close = NewIconButton("close", "Close", func() { d.Close() })
	d.close.Size, d.close.Radius = 34, 6
	d.body = NewScroll(&Box{Node: Node{Children: []Widget{body}}, Axis: AxisColumn, Style: Style{Padding: Uniform(20)}})
	// .modal-body keeps the default (15 px) scroll bar, without a gutter.
	d.body.BarW = 15
	d.foot = &Box{Node: Node{Children: append([]Widget{Spacer()}, foot...)}, Axis: AxisRow, Gap: 8, Align: AlignCenter, Style: Style{Padding: Sym(14, 20)}}
	d.Children = []Widget{d.close, d.body, d.foot}
	return d
}

// SetPadding replaces the body's and the footer's padding.
func (d *Dialog) SetPadding(body, foot Insets) {
	d.body.Content.(*Box).Style.Padding = body
	d.foot.Style.Padding = foot
}

// SetFootStart puts widgets before the footer's flexible space (a Reset
// button at the left, as .ntk-color-dialog footer has).
func (d *Dialog) SetFootStart(ws ...Widget) {
	d.foot.Children = append(append(append([]Widget(nil), ws...), Spacer()), d.Foot...)
}

func (d *Dialog) headH() float64 {
	if d.Plain {
		return 1
	}
	if d.HeadH > 0 {
		return d.HeadH
	}
	return dialogHeadH
}

func (d *Dialog) padX() float64 {
	if d.PadX > 0 {
		return d.PadX
	}
	return 20
}

func (d *Dialog) width() float64 {
	if d.Width > 0 {
		return d.Width
	}
	if d.Wide {
		return 780
	}
	return 540
}

// dialogHeadH is the modal's 1 px top border and .modal-head: 18 px
// padding around the 34 px Close (.iconbtn) and its 1 px bottom border.
const dialogHeadH = 72

func (d *Dialog) Measure(x *Ctx, avail Size) Size {
	ScaleText(d.body)
	w := math.Min(d.width(), avail.W)
	b := MeasureOf(x, d.body, Size{w - 2, math.Inf(1)})
	if d.BodyMaxH != nil && !math.IsInf(avail.H, 1) {
		b.H = math.Min(b.H, d.BodyMaxH(avail.H))
	}
	h := d.headH() + b.H
	if len(d.Foot) > 0 {
		h += 1 + MeasureOf(x, d.foot, Size{w - 2, math.Inf(1)}).H
	}
	return Size{w, h + 1}
}

func (d *Dialog) Layout(x *Ctx, r Rect) {
	d.Bounds = r
	d.close.Hidden = d.Plain || d.NoClose
	if d.closeText != nil {
		s := MeasureOf(x, d.closeText, Size{r.W, math.Inf(1)})
		d.closeText.Layout(x, Rect{r.Right() - d.padX() - s.W, r.Y + (d.headH()-s.H)/2, s.W, s.H})
	} else {
		cs := d.close.Size
		d.close.Layout(x, Rect{r.Right() - 1 - d.padX() - cs + d.closeOver, r.Y + 1 + (d.headH()-2-cs)/2, cs, cs})
	}
	// Header actions sit right to left before Close.
	right := r.Right() - d.padX()
	if d.closeText != nil {
		right = d.closeText.Bounds.X
	} else {
		right = d.close.Bounds.X
	}
	for i := len(d.head) - 1; i >= 0; i-- {
		h := d.head[i]
		if h.Base().Hidden {
			continue
		}
		s := MeasureOf(x, h, Size{r.W, math.Inf(1)})
		right -= 8 + s.W
		h.Layout(x, Rect{right, r.Y + (d.headH()-s.H)/2, s.W, s.H})
	}
	d.headRight = right
	footH := 0.0
	if len(d.Foot) > 0 {
		footH = MeasureOf(x, d.foot, Size{r.W - 2, math.Inf(1)}).H
		d.foot.Layout(x, Rect{r.X + 1, r.Bottom() - 1 - footH, r.W - 2, footH})
		footH++ // the footer's top border
	}
	d.foot.Hidden = len(d.Foot) == 0
	// The body and footer sit inside the modal's 1 px border.
	d.body.Layout(x, Rect{r.X + 1, r.Y + d.headH(), r.W - 2, r.H - d.headH() - footH - 1})
}

func (d *Dialog) Paint(x *Ctx, c Canvas) {
	rad := 14.0
	if d.Radius > 0 {
		rad = d.Radius
	}
	if d.Look != nil {
		was := x.Theme
		x.Theme = d.Look(was)
		defer func() { x.Theme = was }()
	}
	t := x.Theme
	r := d.Bounds
	BoxShadow(c, r, rad, 18, 50, Color{15, 23, 42, 71}) // 0 18px 50px rgba(15,23,42,.28)
	// .shortcuts-dialog: the window's own surface, navy in dark.
	fill, line := t.Page().Surface, t.Themed(Hex("#e3e8ef"), TwinFill)
	edge := t.Themed(Hex("#d6dde8"), TwinFill)
	if d.Card {
		fill, line = t.Surface, t.Themed(Hex("#dbe3ed"), TwinFill)
	}
	if d.Look != nil {
		fill, line = t.Surface, t.LineToken
	}
	c.FillRoundRect(r, rad, fill)
	c.StrokeRoundRect(r, rad, 1, edge)
	if !d.Plain {
		c.FillRect(Rect{r.X, r.Y + d.headH() - 1, r.W, 1}, line)
	}
	if !d.foot.Hidden {
		c.FillRect(Rect{r.X, d.foot.Bounds.Y - 1, r.W, 1}, line)
	}
	if !d.Plain {
		ts := 16.0
		if d.TitleSize > 0 {
			ts = d.TitleSize
		}
		f := t.SansFont(ts, WeightBold)
		tx := r.X + d.padX()
		if d.Mark != "" {
			m := Rect{X: tx, Y: r.Y + (d.headH()-36)/2, W: 36, H: 36}
			c.FillRoundRect(m, 11, t.PrimarySoft)
			Icon(c, d.Mark, m.Inset(Uniform(6.5)), t.Accent)
			tx += 46
		}
		TextCentered(c, f, t.Text, tx, Rect{r.X, r.Y, r.W, d.headH()}, TextFits(c, f, d.Title, d.titleW()))
	}
	c.PushClip(r)
	PaintChildren(x, c, &d.Node)
	c.PopClip()
}

func (d *Dialog) titleW() float64 {
	if len(d.head) > 0 && d.headRight > 0 {
		w := d.headRight - d.Bounds.X - d.padX() - 12
		if d.Mark != "" {
			w -= 46
		}
		return w
	}
	return d.Bounds.W - 90
}

func (d *Dialog) Event(_ *Ctx, e *Event) bool {
	// Clicks and the wheel stay in the window. A key its controls don't use
	// goes on, so Tab moves to the next one and Ctrl+Plus zooms.
	return e.Kind != KeyDown
}

// Show opens the dialog as a modal overlay.
func (d *Dialog) Show(x *Ctx) {
	d.ov = &Overlay{Widget: d, Modal: true, Dismiss: func() { d.Close() }}
	d.ov.Place = func(x *Ctx, win Rect) Rect {
		s := d.Measure(x, Size{win.W - 40, win.H})
		s.H = math.Min(s.H, win.H*0.9)
		y := math.Round((win.H - s.H) / 2)
		if d.Top != nil {
			y = math.Round(d.Top(win.H))
			s.H = math.Min(s.H, win.H-y-20)
		}
		return Rect{math.Round((win.W - s.W) / 2), y, s.W, s.H}
	}
	d.ui = x.UI
	x.UI.Open(d.ov)
}

// Close closes the dialog and calls OnClose once.
func (d *Dialog) Close() {
	if d.ov == nil {
		return
	}
	ov := d.ov
	d.ov = nil
	if d.ui != nil {
		d.ui.CloseOverlay(ov)
	}
	if d.OnClose != nil {
		d.OnClose()
	}
}

// Notice is .notice (info, warn and bad).
func Notice(icon, text string, tone Tone) *Box {
	l := &Label{Text: text, Size: 11, Wrap: true, Tone: tone}
	l.Grow = 1
	b := &Box{Node: Node{Children: []Widget{
		&Fixed{Node: Node{FixedW: 16, FixedH: 16}, PaintFn: func(x *Ctx, c Canvas, r Rect) { Icon(c, icon, r, tone.Color(x.Theme)) }},
		l,
	}}, Axis: AxisRow, Gap: 9, Align: AlignStart}
	b.StyleFn = func(x *Ctx) Style {
		t := x.Theme
		st := Style{Background: t.Panel2, Border: t.Border, BorderW: 1, Radius: 8, Padding: Sym(11, 13)}
		switch tone {
		case ToneWarn:
			st.Border = Mix(t.Warn, 0.3, t.Border)
			st.Background = Mix(t.Warn, 0.06, t.Panel)
		case ToneBad:
			st.Border = Mix(t.Bad, 0.25, t.Border)
		case ToneAccent:
			st.Background = t.AccentBg
		}
		return st
	}
	return b
}

// Panel is .panel with an optional .panel-head (title, sub-title, actions).
func Panel(title, sub string, actions []Widget, body Widget) *Box {
	p := &Box{Axis: AxisColumn}
	p.StyleFn = func(x *Ctx) Style {
		return Style{Background: x.Theme.Panel, Border: x.Theme.Border, BorderW: 1, Radius: x.Theme.Radius}
	}
	if title != "" {
		titles := VBox(3, Text(title, 16, WeightBold, ToneText))
		if sub != "" {
			titles.Children = append(titles.Children, Text(sub, 11, WeightNormal, ToneMuted))
		}
		titles.Grow = 1
		head := &Box{Node: Node{Children: append([]Widget{titles}, actions...)}, Axis: AxisRow, Gap: 12, Align: AlignCenter, Justify: AlignBetween}
		head.StyleFn = func(x *Ctx) Style {
			return Style{Padding: Sym(16, 18), Border: x.Theme.Line, BorderW: 1, BorderSides: Sides(false, false, true, false)}
		}
		p.Children = append(p.Children, head)
	}
	if body != nil {
		p.Children = append(p.Children, &Box{Node: Node{Children: []Widget{body}, Grow: 1}, Axis: AxisColumn, Style: Style{Padding: Uniform(18)}})
	}
	return p
}
