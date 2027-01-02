package nativeui

import (
	"math"
	"strings"
)

// Warnings, errors, Check now and confirmations (rules 55 and 136): every
// message says what happened and what to do in plain words, with a button
// wherever the app can do the fix and the raw text under Details, which
// opens as a right-side drawer (rule 330); every wait has Check now; and a
// confirmation is a tick box, or the typed name when Help > Settings asks
// for typed confirmations (ConfirmStyle).

// UserMsg is the app's userMsg (usermsg.go): Say, Do, an optional Fix and
// the raw Details.
type UserMsg struct {
	Say     string
	Do      string
	Fix     string // the fix button's label; empty means no button
	Details string
}

var (
	msgSayInk = Hex("#8f1d14")
	msgDoInk  = Hex("#3b2420")
)

// MsgLine draws a UserMsg (the page's msgLine): the plain line in bold
// red, what to do, the fix button with its own result line, and Details.
type MsgLine struct {
	Box
	say, do, result *Label
	fix             *Button
	msg             UserMsg
	// OnFix runs the fix; done reports an error to show under the button,
	// or "" when it worked.
	OnFix func(done func(err string))
}

// NewMsgLine makes the line for m.
func NewMsgLine(m UserMsg) *MsgLine {
	l := &MsgLine{msg: m}
	l.say = &Label{Text: m.Say, Size: 11.48, Weight: WeightSemibold, Wrap: true}
	l.say.ColorFn = func(x *Ctx) Color { return x.Theme.Themed(msgSayInk, TwinText) }
	l.do = &Label{Text: m.Do, Size: 11.48, Wrap: true}
	l.do.ColorFn = func(x *Ctx) Color { return x.Theme.Themed(msgDoInk, TwinText) }
	l.do.Hidden = m.Do == ""
	l.result = &Label{Size: 11.48, Wrap: true}
	l.result.ColorFn = l.do.ColorFn
	l.result.Hidden = true
	l.fix = SecondaryButton(m.Fix, "", nil)
	l.fix.Hidden = m.Fix == ""
	l.fix.OnClick = func() {
		if l.OnFix == nil {
			return
		}
		l.fix.Disabled = true
		l.result.Hidden = true
		l.OnFix(func(err string) {
			l.fix.Disabled = false
			l.result.Text, l.result.Hidden = err, err == ""
		})
	}
	l.Axis, l.Gap, l.Align = AxisColumn, 4, AlignStart
	l.Children = []Widget{l.say, l.do, l.fix, l.result, &detailsLink{owner: l}}
	l.Children[4].Base().Hidden = m.Details == "" || m.Details == m.Say
	return l
}

// FixWidth is how wide the fix button wants to be, 0 without one.
func (l *MsgLine) FixWidth(x *Ctx) float64 {
	if l.fix.Hidden {
		return 0
	}
	return l.fix.Measure(x, Size{W: 1000, H: 1000}).W
}

// detailsLink is the "Details ›" link that opens the raw text in a fold
// drawer.
type detailsLink struct {
	Node
	owner *MsgLine
}

func detailsFont() Font { return Font{Family: "Segoe UI", Size: 10.5, Weight: WeightNormal} }

func (d *detailsLink) Measure(x *Ctx, _ Size) Size {
	return Size{x.Measure(detailsFont(), "Details ›").W, 15.2}
}
func (d *detailsLink) Layout(_ *Ctx, r Rect) { d.Bounds = r }
func (d *detailsLink) Paint(x *Ctx, c Canvas) {
	f := detailsFont()
	col := x.Theme.Primary
	TextCentered(c, f, col, d.Bounds.X, d.Bounds, "Details")
	g := Font{Family: "Segoe UI", Size: 10.5, Weight: WeightHeavy}
	c.Text(g, col, d.Bounds.X+c.MeasureText(f, "Details").W+6, d.Bounds.Y+(d.Bounds.H-c.MeasureText(g, "›").H)/2, "›")
}
func (d *detailsLink) Event(x *Ctx, e *Event) bool {
	if e.Kind == MouseUp && d.Bounds.Contains(e.Pos) {
		d.owner.OpenDetails(x)
		return true
	}
	return e.Kind == MouseDown
}

// OpenDetails shows the raw text in a fold drawer.
func (l *MsgLine) OpenDetails(x *Ctx) {
	pre := &Label{Text: l.msg.Details, Size: 10.5, Mono: true, Wrap: true}
	box := VBox(0, pre)
	box.StyleFn = func(x *Ctx) Style {
		return Style{Background: Color{127, 127, 127, 20}, Border: x.Theme.Themed(Hex("#dbe3ed"), TwinFill), BorderW: 1, Radius: 6, Padding: Uniform(4.2)}
	}
	d := NewDrawer("Details", box)
	d.Kind = DrawerFold
	d.Open(x)
}

// CheckNowButton is the page's checkNowButton: it asks again at once
// instead of waiting for the next try and changes nothing.
func CheckNowButton(onClick func()) *Button {
	b := SecondaryButton("Check now", "", onClick)
	b.Tooltip = "Asks again now instead of waiting for the next try. Changes nothing."
	return b
}

// ConfirmTick is a confirmation tick box (.cfm-tick, rule 55): a 15 px box
// and a bold line saying what the person agrees to. Gate the action's
// button on Checked.
type ConfirmTick struct {
	Node
	Text     string
	Checked  bool
	OnChange func(bool)
	lines    []string
	// Expected is the name the page's cfmBox asks for. When Help >
	// Settings sets typed confirmations (ConfirmStyle "typed"), the tick
	// box gives way to TypedLabel and a field, and Checked is true while
	// the field holds Expected, as cfmOk is.
	Expected   string
	TypedLabel string
	typed      *Box
	field      *TextField
	synced     bool
	// Auto is set while Settings' style confirms without a box.
	Auto bool
}

// ConfirmStyle is Help > Settings' confirmation style (ui.confirmStyle:
// tick, typed, prompt or none). The screens set it from each state read.
var ConfirmStyle = "tick"

// Typed is whether the tick box shows as the typed field now.
func (t *ConfirmTick) Typed() bool { return ConfirmStyle == "typed" && t.Expected != "" }

// TypedValue is what was typed (cfmVal for the typed style).
func (t *ConfirmTick) TypedValue() string {
	if t.field == nil {
		return ""
	}
	return strings.TrimSpace(t.field.Value)
}

// Value is what the confirmation sends: the typed text in the typed style,
// otherwise Expected while ticked (cfmVal).
func (t *ConfirmTick) Value() string {
	if t.Typed() {
		return t.TypedValue()
	}
	if t.Checked {
		return t.Expected
	}
	return ""
}

// sameConfirm is cfmSame: trimmed and case-insensitive.
func sameConfirm(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// syncTyped builds the field and keeps Checked to it.
func (t *ConfirmTick) syncTyped() {
	if !t.Typed() {
		t.Children, t.Focusable = nil, true
		return
	}
	if t.typed == nil {
		t.field = NewTextField("", func(v string) {
			on := sameConfirm(v, t.Expected)
			changed := on != t.Checked
			t.Checked, t.synced = on, on
			if changed && t.OnChange != nil {
				t.OnChange(on)
			}
		})
		t.field.Search, t.field.Height = false, 28
		// A screen that rebuilds its confirmation keeps it confirmed.
		if t.Checked {
			t.field.SetValue(t.Expected)
		}
		lbl := &Label{Text: "", Size: 12, Weight: WeightSemibold}
		t.typed = VBox(4, lbl, t.field)
	}
	l := t.TypedLabel
	if l == "" {
		l = "Type " + t.Expected + " to confirm"
	}
	t.typed.Children[0].(*Label).Text = l
	t.field.Disabled = t.Disabled
	// A tick taken away by the screen (after the action) clears the field.
	if t.synced && !t.Checked {
		t.field.SetValue("")
	}
	on := sameConfirm(t.TypedValue(), t.Expected)
	t.Checked, t.synced = on, on
	t.Children, t.Focusable = []Widget{t.typed}, false
}

// NewConfirmTick makes an unticked confirmation.
func NewConfirmTick(text string, onChange func(bool)) *ConfirmTick {
	t := &ConfirmTick{Text: text, OnChange: onChange}
	t.Focusable, t.Cursor, t.Label = true, CursorHand, text
	return t
}

func (t *ConfirmTick) font(x *Ctx) Font {
	return Font{Family: "Segoe UI", Size: x.FzSize(12.5, 10.5), Weight: WeightSemibold}
}

func (t *ConfirmTick) Measure(x *Ctx, avail Size) Size {
	t.syncTyped()
	if t.Typed() {
		return MeasureOf(x, t.typed, avail)
	}
	f := t.font(x)
	gap := 8 * x.Sp()
	w := avail.W
	if w <= 0 || w > 100000 {
		w = 100000
	}
	lines := wrapText(x, f, t.Text, w-15-gap)
	widest := 0.0
	for _, s := range lines {
		if mw := x.Measure(f, s).W; mw > widest {
			widest = mw
		}
	}
	// Rounded up, so a row giving it just this much never wraps the words.
	return Size{15 + gap + math.Floor(widest) + 1, math.Max(tickBottom, float64(len(lines))*f.Size*1.35)}
}

// tickBottom is where the 15 px box ends, 2 px below the control's top.
const tickBottom = 17.0

func (t *ConfirmTick) Layout(x *Ctx, r Rect) {
	t.Bounds = r
	if t.Typed() && t.typed != nil {
		t.typed.Layout(x, r)
		return
	}
	t.lines = wrapText(x, t.font(x), t.Text, r.W-15-8*x.Sp())
}

func (t *ConfirmTick) Paint(x *Ctx, c Canvas) {
	if t.Typed() && t.typed != nil {
		PaintChildren(x, c, &t.Node)
		return
	}
	f := t.font(x)
	r := t.Bounds
	PaintTickBox(x, c, Rect{r.X, r.Y + 2, 15, 15}, t.Checked, t.Disabled)
	tx := r.X + 15 + 8*x.Sp()
	lh := f.Size * 1.35
	ink := x.Theme.Themed(Hex("#23334b"), TwinText)
	for i, s := range t.lines {
		c.Text(f, ink, tx, r.Y+float64(i)*lh+(lh-c.MeasureText(f, "Ag").H)/2, s)
	}
	if x.FocusVisible(t) {
		focusRing(c, x, Rect{r.X, r.Y + 2, 15, 15}, 3)
	}
}

func (t *ConfirmTick) toggle() {
	t.Checked = !t.Checked
	if t.OnChange != nil {
		t.OnChange(t.Checked)
	}
}

func (t *ConfirmTick) Event(x *Ctx, e *Event) bool {
	if t.Typed() {
		return false
	}
	switch e.Kind {
	case MouseDown:
		return true
	case MouseUp:
		if t.Bounds.Contains(e.Pos) {
			t.toggle()
			x.Invalidate()
			return true
		}
	case KeyDown:
		if e.Key == KeySpace {
			t.toggle()
			x.Invalidate()
			return true
		}
	}
	return false
}

// KeyParts is the link.
func (d *detailsLink) KeyParts() []Rect { return []Rect{d.Bounds} }
