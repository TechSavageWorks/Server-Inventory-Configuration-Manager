package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// Parts every form tool of the page shares.

// logRow is a tool's <summary> for its log (.migrate-log-block): a small
// button that opens the log's drawer (rule 330).
func logRow(text string, open func()) *ui.Box {
	b := ui.SecondaryButton(text, "lines", open)
	b.Height, b.ExactHeight, b.BodyInk, b.PageFill = 24, true, true, true
	return ui.HBox(0, b, ui.Spacer())
}

// foldLink is .vm-options' summary: words that open a drawer.
func foldLink(text string, open func()) *ui.LinkButton {
	b := ui.NewLinkButton(text, open)
	b.Fold, b.Strong = true, true
	return b
}

// foldText is a <summary> with its section's own size, weight and color,
// and the blue › after it.
func foldText(text string, size float64, strong bool, ink string, open func()) *ui.LinkButton {
	b := ui.NewLinkButton(text, open)
	b.Fold, b.Strong, b.InkSize, b.Ink = true, strong, size, ui.Hex(ink)
	return b
}

// boldFold is foldText for the summaries the page sets in 650 or 700.
func boldFold(text string, size float64, ink string, open func()) *ui.LinkButton {
	b := foldText(text, size, true, ink, open)
	b.InkWeight = ui.WeightBold
	return b
}

// stepBar is .wz-stepper-bar: the step pills over a thin line.
func stepBar(s *ui.Stepper) *ui.Box {
	b := ui.VBox(0, s)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#eef1f5"), ui.TwinFill), BorderSides: ui.Sides(false, false, true, false), Padding: ui.Insets{Bottom: 9}}
	}
	return b
}

// wizardFoot is .wz-foot: Back, the view button, why and Next under a line.
func wizardFoot(back, view *ui.Button, why *ui.Label, next *ui.Button) *ui.Box {
	row := ui.HBox(8, back, view, grow(why), next)
	row.Align = ui.AlignCenter
	line := ui.VBox(0, row)
	line.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Line, BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 8}}
	}
	foot := ui.VBox(0, line)
	foot.Style.Padding.Top = 8
	return foot
}

// wizardCard is .migrate-card.wz-card-host around a tool's guided steps.
func wizardCard(kids ...ui.Widget) *ui.Box { return cardLook(ui.VBox(8, kids...)) }

// cardLook gives b the look of a tool's .migrate-card.
func cardLook(b *ui.Box) *ui.Box {
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Radius: 10, Padding: ui.Uniform(11)}
	}
	return b
}

// stepHead is h5.mp-heading with what follows right under it.
func stepHead(title *ui.Label, under ui.Widget) *ui.Box {
	b := ui.VBox(0, title, under)
	b.Style.Padding.Top = 2.8
	return b
}

// upTo keeps w no wider than px, as an input's max-width does; more follows
// it in the same row.
func upTo(px float64, w ui.Widget, more ...ui.Widget) *ui.Box {
	w.Base().MaxW = px
	r := ui.HBox(4.2, append([]ui.Widget{grow(w)}, more...)...)
	r.Align = ui.AlignCenter
	return r
}

// boxField is a .vm-field whose input stops at 520 px.
func boxField(label string, w ui.Widget) ui.Widget { return cardField(label, upTo(520, w)) }

// richHelp is .migrate-help with **bold** words in it.
func richHelp(text string) *mvRichW { return mvRich("", "", text, "#52647c", nil) }

// runsOn is .vm-runs-on: a strip with a blue rail that says where the tool
// runs, its lead in bold and the rest after it.
func runsOn(lead string, rest *ui.Label) *ui.Box {
	l := mvRich(lead, "#1b2942", "", "#334156", nil)
	l.src = rest
	b := &railBox{}
	b.Children = []ui.Widget{grow(l)}
	r := ui.VBox(0, b)
	return r
}

type railBox struct{ ui.Box }

func (b *railBox) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	b.pad(x)
	return b.Box.Measure(x, avail)
}

func (b *railBox) Layout(x *ui.Ctx, r ui.Rect) {
	b.pad(x)
	b.Box.Layout(x, r)
}

func (b *railBox) pad(x *ui.Ctx) {
	sp := x.Sp()
	b.Style.Padding = ui.Insets{Top: 6 * sp, Right: 10 * sp, Bottom: 6 * sp, Left: 3 + 10*sp}
}

func (b *railBox) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRoundRect(b.Bounds, 4, x.Theme.Themed(ui.Hex("#f2f6fd"), ui.TwinFill))
	c.FillRect(ui.Rect{X: b.Bounds.X, Y: b.Bounds.Y, W: 3, H: b.Bounds.H}, x.Theme.Themed(ui.Hex("#2563eb"), ui.TwinText))
	ui.PaintChildren(x, c, &b.Node)
}

// foldRow is a <details class="cv-fix">: a bordered row with a bold name, a
// short line that can change and ›, which opens a drawer (rule 330).
type foldRow struct {
	ui.Node
	Title  string
	Sum    *ui.Label
	OnOpen func()
}

func newFoldRow(title string, sum *ui.Label, open func()) *foldRow {
	f := &foldRow{Title: title, Sum: sum, OnOpen: open}
	f.Focusable, f.Cursor, f.Label = true, ui.CursorHand, title
	return f
}

func (f *foldRow) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: math.Ceil(2 + 20*x.Sp() + x.FzSize(13, 10.5)*1.45)}
}

func (f *foldRow) Layout(_ *ui.Ctx, r ui.Rect) { f.Bounds = r }

func (f *foldRow) Paint(x *ui.Ctx, c ui.Canvas) {
	r, t := f.Bounds, x.Theme
	line := ui.Hex("#dbe3ed")
	if x.Hovered(f) {
		line = ui.Hex("#9db8e6")
	}
	c.FillRoundRect(r, 9, t.Themed(ui.Hex("#fbfcfe"), ui.TwinFill))
	c.StrokeRoundRect(r, 9, 1, t.Themed(line, ui.TwinFill))
	b := t.SansFont(x.FzSize(13, 10.5), ui.WeightBold)
	s := t.SansFont(x.FzSize(12, 10.5), ui.WeightBold)
	cx := r.X + 1 + 12*x.Sp()
	ui.TextCentered(c, b, t.Themed(ui.Hex("#1b2942"), ui.TwinText), cx, r, f.Title)
	cx += x.Measure(b, f.Title).W + x.Measure(b, " ").W
	if f.Sum != nil && f.Sum.Text != "" {
		ui.TextCentered(c, s, t.Themed(ui.Hex("#596b80"), ui.TwinText), cx, r, f.Sum.Text)
		cx += x.Measure(s, f.Sum.Text).W
	}
	ui.TextCentered(c, b, t.Themed(ui.Hex("#2563eb"), ui.TwinText), cx+6, r, "›")
	if x.FocusVisible(f) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-2)), 10, 2, t.Accent.WithAlpha(0.5))
	}
}

func (f *foldRow) Event(_ *ui.Ctx, e *ui.Event) bool {
	switch {
	case e.Kind == ui.MouseDown && e.Button == ui.ButtonLeft:
		return true
	case e.Kind == ui.MouseUp && e.Button == ui.ButtonLeft && f.Bounds.Contains(e.Pos),
		e.Kind == ui.KeyDown && (e.Key == ui.KeyEnter || e.Key == ui.KeySpace):
		if f.OnOpen != nil {
			f.OnOpen()
		}
		return true
	}
	return false
}

// planTitle is .sq-plan-head: a plan's name with its line beside it, under it
// where there is no room.
func planTitle(name string, sub *ui.Label) *ui.Box {
	b := ui.HBox(8, bodyText(name, 12, ui.WeightBold, "#52647c"), hugText(sub))
	b.Align, b.Wrap, b.RowGap = ui.AlignCenter, true, 2.8
	return b
}

// hugText is a text as wide as its words, so what follows stands right
// after it; it wraps only where the row has no room.
func hugText(l *ui.Label) *ui.Label {
	l.Shrink = true
	return l
}

// under8 is a field 8 px under the row's top (.vm-field's margin).
func under8(w ui.Widget) ui.Widget {
	b := ui.VBox(0, w)
	b.Style.Padding.Top = 8
	return b
}

// fadeBox is .locked: what is in it fades while it can't be used.
type fadeBox struct {
	ui.Node
	on func() bool
	// free, when set, still takes clicks while the rest is faded.
	free ui.Widget
}

func (f *fadeBox) Measure(x *ui.Ctx, a ui.Size) ui.Size { return ui.MeasureOf(x, f.Children[0], a) }
func (f *fadeBox) Layout(x *ui.Ctx, r ui.Rect) {
	f.Bounds = r
	f.Children[0].Layout(x, r)
}
func (f *fadeBox) Paint(x *ui.Ctx, c ui.Canvas) {
	a := 1.0
	if f.on() {
		a = 0.64
	}
	ui.WithOpacity(c, a, func() { ui.PaintChildren(x, c, &f.Node) })
}
func (f *fadeBox) Event(*ui.Ctx, *ui.Event) bool { return false }

// ViewRect is empty while it is faded: nothing in it takes a click
// (pointer-events: none), and the wheel still scrolls what holds it.
func (f *fadeBox) ViewRect() ui.Rect {
	if f.on() {
		if f.free != nil && !f.free.Base().Hidden {
			return f.free.Base().Bounds
		}
		return ui.Rect{}
	}
	return f.Bounds
}

// scrollBody is a tool whose card scrolls as a whole over its details pane:
// the list is as tall as its rows, and its header stays at the top while
// they pass under it.
func scrollBody(gap float64, list *ui.List, kids ...ui.Widget) *ui.Scroll {
	s := ui.NewScroll(ui.VBox(gap, kids...))
	list.Grow, list.Pin = 0, s
	return s
}

// detailText is .migrate-detail: a quiet line, a warning's too.
func detailText(s string) *ui.Label { return bodyText(s, 11, ui.WeightNormal, "#6a7a8e") }

// numbered is an ordered list: each number stands left of its step, whose
// other lines start under its first.
func numbered(gap float64, steps ...*ui.Label) ui.Widget {
	b := ui.VBox(gap)
	for i, l := range steps {
		l.Wrap = true
		n := *l
		n.Text, n.Wrap, n.FixedW = itoa(i+1)+".", false, 14
		row := ui.HBox(0, &n, grow(l))
		row.Align = ui.AlignStart
		b.Children = append(b.Children, row)
	}
	return b
}

// partHead is .rb-heading: the name of a part of the screen, a little apart
// from what is over it.
func partHead(s string) ui.Widget {
	b := ui.VBox(0, bodyText(s, 14, ui.WeightBold, "#23334b"))
	b.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Top: 8 * x.Sp()}} }
	return b
}

// linedBox is a white box with the page's thin border and rad px corners.
func linedBox(rad float64, pad ui.Insets, kids ...ui.Widget) *ui.Box {
	b := ui.VBox(0, kids...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Radius: rad, Padding: pad}
	}
	return b
}

// widthCap lays its child out no wider than Max, and measures as the child
// does, so fields beside each other share a row as they would without it.
type widthCap struct {
	ui.Node
	Max float64
}

func capWide(px float64, w ui.Widget) *widthCap {
	c := &widthCap{Max: px}
	c.Children = []ui.Widget{w}
	return c
}

func (c *widthCap) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	avail.W = math.Min(avail.W, c.Max)
	return ui.MeasureOf(x, c.Children[0], avail)
}

func (c *widthCap) Layout(x *ui.Ctx, r ui.Rect) {
	c.Bounds = r
	r.W = math.Min(r.W, c.Max)
	c.Children[0].Layout(x, r)
}

func (c *widthCap) Paint(x *ui.Ctx, cv ui.Canvas) { ui.PaintChildren(x, cv, &c.Node) }
func (c *widthCap) Event(*ui.Ctx, *ui.Event) bool { return false }

// wizardStepH is .sr-body .wz-step: at least 260 px, and room for the
// window's head, steps and buttons at most.
func wizardStepH(x *ui.Ctx) (float64, float64) {
	h := 768.0
	if ws := x.WindowSize(); ws.H > 0 {
		h = ws.H
	}
	return 260, math.Max(260, h-290)
}

// wizardWindow gives d .sr-dialog's look: a wizard's window.
func wizardWindow(d *ui.Dialog) {
	d.Width, d.HeadH, d.TitleSize, d.PadX = 960, 48.6, 13.12, 12.6
	d.SetPadding(ui.Insets{Top: 8.4, Right: 12.6, Bottom: 9.8, Left: 12.6}, ui.Insets{})
	headClose(d)
}

// headClose is .shortcuts-head's Close: an ordinary 28 px button.
func headClose(d *ui.Dialog) {
	d.UseCloseText("Close")
	b := d.CloseTextButton()
	b.Height, b.ExactHeight, b.PadX, b.FontSize, b.Weight = 28, true, 9, 12, 500
}

// below puts w px under what is above it, where a page's margins differ
// from its box's gap. It hides with w.
func below(px float64, w ui.Widget) *ui.Box {
	b := ui.VBox(0, w)
	b.Style.Padding.Top = px
	return b
}

// fieldsBox is a box whose fields have a look of their own.
type fieldsBox struct {
	ui.Box
	look *ui.FieldLook
}

func (b *fieldsBox) Paint(x *ui.Ctx, c ui.Canvas) { b.Box.Paint(x.WithFields(b.look), c) }
