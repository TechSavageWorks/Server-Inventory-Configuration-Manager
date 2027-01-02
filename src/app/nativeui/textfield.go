package nativeui

import (
	"math"
	"strings"
	"time"
	"unicode"
)

// TextField is a one-line input (input with the page's border, radius 7,
// padding 9px 11px, accent border and ring on focus).
type TextField struct {
	Node
	Value       string
	Placeholder string
	Mono        bool
	Password    bool
	ReadOnly    bool
	// FontSize defaults to 12 (the page's input font).
	FontSize float64
	// Weight replaces the normal weight (a window's one large number).
	Weight int
	// FzMin scales FontSize with the window as the page's
	// max(FzMin px, calc(FontSize*var(--fz))) does; 0 keeps it fixed.
	FzMin float64
	// Height overrides the default 28 px (the target bar's 40 px field).
	Height float64
	// Clear shows the in-field Clear button while there is text (input-clear.js).
	Clear bool
	// Compact is the Text Editor's small field (the Find window's inputs):
	// 27 px high, 6 px padding and radius, an accent border on focus and
	// no focus ring.
	Compact bool
	// Trailing keeps room at the right for a control drawn over the field
	// (a combobox's Show all choices button).
	Trailing float64
	// Choices adds an in-field dropdown. The text stays editable even when discovery finds no choices.
	Choices []Option
	// When makes it a date and time with a calendar (AsWhen).
	When *WhenInput
	// Invalid draws the border in the bad color (aria-invalid=true).
	Invalid bool
	// Pad overrides the 7 px side padding (the color picker's 7 px).
	Pad float64
	// Search is the stage toolbar's search box (#asToolbar
	// input[type=search]): 28 px, 6 px radius, surface fill, line-strong
	// border, 500 12 px text from 26 px, and the page's 13 px magnifier at 8 px.
	Search bool
	// Bare draws only the text, caret and placeholder: no fill, border,
	// focus ring or side padding (the command palette's .cmd-input).
	Bare     bool
	OnChange func(string)
	// Typed also hears what is typed or picked, beside OnChange.
	Typed   func(string)
	OnEnter func()
	// OnPaste sees pasted text first; returning true keeps it out of the
	// field (vmAcceptReceiverPaste fills several fields from one paste).
	OnPaste func(string) bool

	runes  []rune
	caret  int
	anchor int
	scroll float64
	undo   []fieldState
	redo   []fieldState
	blink  bool
	cancel func()
	drag   bool
}

type fieldState struct {
	text   string
	caret  int
	anchor int
}

// NewTextField makes a field.
func NewTextField(placeholder string, onChange func(string)) *TextField {
	f := &TextField{Placeholder: placeholder, OnChange: onChange}
	f.Focusable, f.Cursor, f.Label = true, CursorText, placeholder
	return f
}

// SetValue replaces the text without calling OnChange.
// It also forgets the undo history, so text replaced or cleared this way
// (a secret after use) cannot come back with Ctrl+Z.
func (f *TextField) SetValue(s string) {
	if f.Value == s && string(f.runes) == s {
		if s == "" || f.Password {
			f.undo, f.redo = nil, nil // a secret stays forgotten
		}
		return // a refresh with the same text keeps the selection, as in a browser
	}
	f.Value = s
	f.runes = []rune(s)
	f.caret, f.anchor = len(f.runes), len(f.runes)
	f.undo, f.redo = nil, nil
}

func (f *TextField) sync() {
	if string(f.runes) != f.Value {
		f.runes = []rune(f.Value)
		if f.caret > len(f.runes) {
			f.caret = len(f.runes)
		}
		if f.anchor > len(f.runes) {
			f.anchor = len(f.runes)
		}
	}
}

func (f *TextField) font(x *Ctx) Font {
	if f.Search {
		return x.Theme.SansFont(12, WeightMedium)
	}
	size := f.FontSize
	if size == 0 {
		size = 12
	}
	if f.FzMin > 0 {
		size = x.FzSize(size, f.FzMin)
	}
	if f.Mono {
		return x.Theme.MonoFont(size, WeightNormal)
	}
	if f.Weight > 0 {
		return x.Theme.SansFont(size, f.Weight)
	}
	return x.Theme.SansFont(size, WeightNormal)
}

func (f *TextField) height() float64 {
	if f.Search {
		return 28
	}
	if f.Height > 0 {
		return f.Height
	}
	if f.Compact {
		return 27
	}
	return 28
}

func (f *TextField) Measure(x *Ctx, avail Size) Size {
	w := 160.0
	if !math.IsInf(avail.W, 1) && avail.W > 0 {
		w = avail.W
	}
	return Size{w, f.height()}
}

func (f *TextField) Layout(_ *Ctx, r Rect) { f.Bounds = r }

func (f *TextField) shown() []rune {
	if f.Password {
		return []rune(strings.Repeat("•", len(f.runes)))
	}
	return f.runes
}

func (f *TextField) inner() Rect {
	pad := 7.0
	if f.Compact {
		pad = 6
	}
	if f.Pad > 0 {
		pad = f.Pad
	}
	if f.Bare {
		pad = 0
	}
	r := f.Bounds.Inset(Sym(0, pad))
	if f.Search {
		r = f.Bounds.Inset(Insets{Left: 27, Right: 9})
	}
	r.W -= f.Trailing
	if f.Clear && len(f.runes) > 0 {
		r.W -= 24
	}
	return r
}

// clearRect is input-clear.js's button: 22 px, 3 px from the right edge
// (and from any button inside the field).
func (f *TextField) clearRect() Rect {
	return Rect{f.Bounds.Right() - 25 - f.Trailing, f.Bounds.Y + (f.Bounds.H-22)/2, 22, 22}
}

func (f *TextField) Paint(x *Ctx, c Canvas) {
	f.sync()
	t := x.Theme
	r := f.Bounds
	focused := x.Focused(f)
	border := t.FieldLine
	rad := 6.0
	if focused {
		border = t.Accent
		if !f.Compact && !f.Bare {
			// outline: 2px solid var(--primary), outside the border.
			putRing(c, x, focusMark{Rect{r.X - 2, r.Y - 2, r.W + 4, r.H + 4}, rad + 2, t.Accent})
		}
	}
	if f.Invalid {
		border = t.Bad
	}
	fill, faint := t.Input, t.Placeholder
	if f.Search {
		rad = 6
		if !focused && !f.Invalid {
			border = t.FieldLine
		}
		if focused {
			border = t.Primary
		}
	}
	if f.Bare {
		faint = t.Themed(Hex("#8a95a6"), TwinText)
	} else {
		c.FillRoundRect(r, rad, fill)
		c.StrokeRoundRect(r, rad, 1, border)
	}
	if f.Search {
		PaintSearchGlass(c, Rect{r.X + 8, r.Y + (r.H-13)/2, 13, 13}, t.Themed(Hex("#475467"), TwinText))
	}
	if f.Choices != nil {
		PaintChevronDown(c, Rect{X: r.Right() - 7 - 10, Y: r.Y + (r.H-6)/2, W: 10, H: 6}, t.Themed(Hex("#667085"), TwinText))
	}
	if f.When != nil {
		col := t.Themed(Hex("#475467"), TwinText)
		if f.Disabled {
			col = col.WithAlpha(0.45)
		}
		paintCalendar(c, Rect{r.Right() - 7 - 14, r.Y + (r.H-14)/2, 14, 14}, col)
	}
	fnt := f.font(x)
	in := f.inner()
	ty := r.Y + (r.H-c.MeasureText(fnt, "Ag").H)/2
	c.PushClip(in)
	defer c.PopClip()
	if len(f.runes) == 0 {
		if f.Placeholder != "" {
			c.Text(fnt, faint, in.X, ty, TextFits(c, fnt, f.Placeholder, in.W))
		}
	} else {
		s := f.shown()
		// An input that is not focused shows its text from the start, as
		// a browser's does.
		if focused {
			f.keepCaretVisible(c, fnt, in)
		} else {
			f.scroll = 0
		}
		if lo, hi := f.sel(); hi > lo && focused {
			x0 := in.X - f.scroll + c.MeasureText(fnt, string(s[:lo])).W
			x1 := in.X - f.scroll + c.MeasureText(fnt, string(s[:hi])).W
			c.FillRect(Rect{x0, ty, x1 - x0, c.MeasureText(fnt, "Ag").H}, Mix(t.Accent, 0.35, Transparent))
		}
		// A disabled input keeps its ink: the page gives it a color.
		c.Text(fnt, t.FieldInk, in.X-f.scroll, ty, string(s))
	}
	if focused && !f.blink && !f.ReadOnly {
		cx := in.X - f.scroll + c.MeasureText(fnt, string(f.shown()[:f.caret])).W
		c.FillRect(Rect{math.Round(cx), ty, 1, c.MeasureText(fnt, "Ag").H}, t.FieldInk)
	}
	if f.Clear && len(f.runes) > 0 {
		c.PopClip()
		cr := f.clearRect()
		paintClear(x, c, cr, x.Hovered(f) && cr.Contains(x.Pointer()))
		c.PushClip(in)
	}
}

// PaintSearchGlass draws the page's search magnifier (16-unit box: circle
// at 7,7 r 4.5 and a line from 10.5,10.5 to 14,14, 1.75 stroke) into r.
func PaintSearchGlass(c Canvas, r Rect, col Color) {
	k := r.W / 16
	var ring []Point
	for i := 0; i <= 32; i++ {
		a := float64(i) / 32 * 2 * math.Pi
		ring = append(ring, Point{r.X + (7+4.5*math.Cos(a))*k, r.Y + (7+4.5*math.Sin(a))*k})
	}
	c.StrokePath([][]Point{ring, {{r.X + 10.5*k, r.Y + 10.5*k}, {r.X + 14*k, r.Y + 14*k}}}, 1.75*k, col)
}

func (f *TextField) keepCaretVisible(c Canvas, fnt Font, in Rect) {
	cx := c.MeasureText(fnt, string(f.shown()[:f.caret])).W
	if cx-f.scroll > in.W-2 {
		f.scroll = cx - in.W + 2
	}
	if cx-f.scroll < 0 {
		f.scroll = cx
	}
	total := c.MeasureText(fnt, string(f.shown())).W
	if total-f.scroll < in.W-2 {
		f.scroll = math.Max(0, total-in.W+2)
	}
}

func (f *TextField) sel() (int, int) {
	if f.caret < f.anchor {
		return f.caret, f.anchor
	}
	return f.anchor, f.caret
}

// Selected returns the selected text.
func (f *TextField) Selected() string {
	lo, hi := f.sel()
	return string(f.runes[lo:hi])
}

func (f *TextField) indexAt(x *Ctx, px float64) int {
	in := f.inner()
	fnt := f.font(x)
	s := f.shown()
	target := px - in.X + f.scroll
	best, bestD := 0, math.Inf(1)
	for i := 0; i <= len(s); i++ {
		d := math.Abs(x.Measure(fnt, string(s[:i])).W - target)
		if d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

func (f *TextField) push() {
	if f.Password {
		// A password field keeps no copies of what was typed.
		f.undo, f.redo = nil, nil
		return
	}
	f.undo = append(f.undo, fieldState{string(f.runes), f.caret, f.anchor})
	if len(f.undo) > 100 {
		f.undo = f.undo[1:]
	}
	f.redo = nil
}

func (f *TextField) changed() {
	f.Value = string(f.runes)
	if f.OnChange != nil {
		f.OnChange(f.Value)
	}
	if f.Typed != nil {
		f.Typed(f.Value)
	}
}

func (f *TextField) insert(s string) {
	if f.ReadOnly {
		return
	}
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
	f.push()
	lo, hi := f.sel()
	ins := []rune(s)
	out := make([]rune, 0, len(f.runes)-(hi-lo)+len(ins))
	out = append(out, f.runes[:lo]...)
	out = append(out, ins...)
	out = append(out, f.runes[hi:]...)
	f.runes = out
	f.caret = lo + len(ins)
	f.anchor = f.caret
	f.changed()
}

func (f *TextField) restartBlink(x *Ctx) {
	f.blink = false
	if f.cancel != nil {
		f.cancel()
	}
	if x.Host == nil {
		return
	}
	var tick func()
	tick = func() {
		if !x.Focused(f) {
			f.blink = false
			return
		}
		f.blink = !f.blink
		x.Invalidate()
		f.cancel = x.Host.After(530*time.Millisecond, tick)
	}
	f.cancel = x.Host.After(530*time.Millisecond, tick)
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

func (f *TextField) wordLeft(i int) int {
	for i > 0 && !isWord(f.runes[i-1]) {
		i--
	}
	for i > 0 && isWord(f.runes[i-1]) {
		i--
	}
	return i
}

func (f *TextField) wordRight(i int) int {
	n := len(f.runes)
	for i < n && !isWord(f.runes[i]) {
		i++
	}
	for i < n && isWord(f.runes[i]) {
		i++
	}
	return i
}

func (f *TextField) Event(x *Ctx, e *Event) bool {
	f.sync()
	switch e.Kind {
	case FocusIn:
		f.restartBlink(x)
		return true
	case FocusOut:
		if f.cancel != nil {
			f.cancel()
			f.cancel = nil
		}
		f.anchor = f.caret
		return true
	case MouseDown:
		if e.Button != ButtonLeft {
			if e.Button == ButtonRight {
				f.editMenu(x, e.Pos)
			}
			return true
		}
		if f.Choices != nil && e.Pos.X >= f.Bounds.Right()-f.Trailing {
			f.openChoices(x)
			return true
		}
		if f.When != nil && e.Pos.X >= f.Bounds.Right()-f.Trailing {
			openWhen(x, f)
			return true
		}
		if f.Clear && len(f.runes) > 0 && f.clearRect().Contains(e.Pos) {
			f.caret, f.anchor = 0, len(f.runes)
			f.insert("")
			return true
		}
		i := f.indexAt(x, e.Pos.X)
		switch {
		case e.Clicks >= 3:
			f.anchor, f.caret = 0, len(f.runes)
		case e.Clicks == 2:
			f.anchor, f.caret = f.wordLeft(i), f.wordRight(i)
		case e.Shift():
			f.caret = i
		default:
			f.caret, f.anchor = i, i
		}
		f.drag = e.Clicks < 2
		f.restartBlink(x)
		return true
	case MouseMove:
		if f.drag && x.Pressed(f) {
			f.caret = f.indexAt(x, e.Pos.X)
		}
		return true
	case MouseUp:
		f.drag = false
		return true
	case Char:
		if e.Rune >= 0x20 && e.Rune != 0x7f && !e.Ctrl() {
			f.insert(string(e.Rune))
			f.restartBlink(x)
			return true
		}
		return false
	case KeyDown:
		if f.Choices != nil && e.Key == KeyArrowDown {
			f.openChoices(x)
			return true
		}
		if f.When != nil && (e.Key == KeyF4 || e.Key == KeyArrowDown && e.Alt()) {
			openWhen(x, f)
			return true
		}
		return f.key(x, e)
	}
	return false
}

func (f *TextField) openChoices(x *Ctx) {
	if len(f.Choices) == 0 {
		return
	}
	var items []MenuItem
	for _, op := range f.Choices {
		items = append(items, MenuItem{Text: op.Text, Checked: strings.EqualFold(op.Value, f.Value), Action: func() {
			f.SetValue(op.Value)
			if f.OnChange != nil {
				f.OnChange(op.Value)
			}
			if f.Typed != nil {
				f.Typed(op.Value)
			}
			x.Focus(f)
		}})
	}
	OpenMenu(x, f.Bounds, items, f.Bounds.W)
}

func (f *TextField) key(x *Ctx, e *Event) bool {
	move := func(i int) {
		f.caret = clampInt(i, 0, len(f.runes))
		if !e.Shift() {
			f.anchor = f.caret
		}
		f.restartBlink(x)
	}
	lo, hi := f.sel()
	switch e.Key {
	case KeyArrowLeft:
		if !e.Shift() && hi > lo {
			move(lo)
		} else if e.Ctrl() {
			move(f.wordLeft(f.caret))
		} else {
			move(f.caret - 1)
		}
	case KeyArrowRight:
		if !e.Shift() && hi > lo {
			move(hi)
		} else if e.Ctrl() {
			move(f.wordRight(f.caret))
		} else {
			move(f.caret + 1)
		}
	case KeyHome:
		move(0)
	case KeyEnd:
		move(len(f.runes))
	case KeyBack:
		if hi == lo {
			if f.caret == 0 {
				return true
			}
			if e.Ctrl() {
				f.anchor = f.wordLeft(f.caret)
			} else {
				f.anchor = f.caret - 1
			}
		}
		f.insert("")
	case KeyDelete:
		if hi == lo {
			if f.caret == len(f.runes) {
				return true
			}
			if e.Ctrl() {
				f.anchor = f.wordRight(f.caret)
			} else {
				f.anchor = f.caret + 1
			}
		}
		f.insert("")
	case KeyEnter:
		if f.OnEnter != nil {
			f.OnEnter()
			return true
		}
		return false
	case KeyA:
		if !e.Ctrl() {
			return false
		}
		f.anchor, f.caret = 0, len(f.runes)
	case KeyC, KeyX:
		if !e.Ctrl() {
			return false
		}
		if hi > lo && !f.Password && x.Host != nil {
			x.Host.SetClipboardText(f.Selected())
			if e.Key == KeyX {
				f.insert("")
			}
		}
	case KeyV:
		if !e.Ctrl() {
			return false
		}
		if x.Host != nil {
			if s, ok := x.Host.ClipboardText(); ok && (f.OnPaste == nil || !f.OnPaste(s)) {
				f.insert(s)
			}
		}
	case KeyZ, KeyY:
		if !e.Ctrl() {
			return false
		}
		from, to := &f.undo, &f.redo
		if e.Key == KeyY || e.Shift() {
			from, to = &f.redo, &f.undo
		}
		if len(*from) == 0 {
			return true
		}
		st := (*from)[len(*from)-1]
		*from = (*from)[:len(*from)-1]
		*to = append(*to, fieldState{string(f.runes), f.caret, f.anchor})
		f.runes, f.caret, f.anchor = []rune(st.text), st.caret, st.anchor
		f.changed()
	default:
		return false
	}
	return true
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Field is .field: a small label above a control, with an optional hint.
func Field(label string, control Widget, hint string) *Box {
	l := Text(label, 11, WeightMedium, ToneMuted)
	b := VBox(6, l, control)
	if hint != "" {
		b.Children = append(b.Children, Text(hint, 10, WeightNormal, ToneFaint))
	}
	return b
}

// SelectAll selects the whole text (a field opened with its last value).
func (f *TextField) SelectAll() {
	f.sync()
	f.anchor, f.caret = 0, len(f.runes)
}

// Caret is the caret's position in characters.
func (f *TextField) Caret() int {
	f.sync()
	return f.caret
}

// Insert replaces the selection with s as if it were typed (one undo step,
// OnChange called), leaving the caret back characters before its end.
func (f *TextField) Insert(s string, back int) {
	f.sync()
	f.insert(s)
	f.caret = max(0, f.caret-back)
	f.anchor = f.caret
}
