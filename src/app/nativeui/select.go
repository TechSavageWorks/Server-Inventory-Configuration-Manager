package nativeui

import "math"

// Option is one choice of a Select.
type Option struct {
	Value string
	Text  string
	// Group is the <optgroup label> the option belongs to; consecutive
	// options with the same Group share one header in the open list.
	Group string
	// Disabled is <option disabled>: shown, not chosen.
	Disabled bool
}

// Select is a closed <select> that opens the app-colored list (.ntk-picker).
type Select struct {
	Node
	Options []Option
	Value   string
	Small   bool
	// Compact is the Text Editor options row's select: 26 px high, 6 px
	// radius, 11 px text at 6 px and a 12 px arrow (set FixedW for the width).
	Compact bool
	// Mono shows the chosen value in the monospace font (the subnet prefix).
	Mono bool
	// Height, when set, replaces the page's 28 px height
	// (the local network page's 31 px fields).
	Height float64
	// PageLook is the page's select with 9 px around its text and a 10x6
	// chevron 7 px from the right; Medium is the stage toolbar's 500 weight
	// (#asToolbar .as-inline select).
	PageLook bool
	Medium   bool
	// SolidOff keeps a disabled PageLook select's text full and grays its
	// box (#growDialog's select:disabled).
	SolidOff bool
	// FontSize replaces the 12 px text and Pad the 7 px left padding (the
	// Settings window's selects: the browser's own 4 px inset and a 22 px
	// arrow), so long choices keep more of their words.
	FontSize float64
	Pad      float64
	// Weight and Radius, when set, replace the normal weight and the 6 px
	// corners.
	Weight   int
	Radius   float64
	OnChange func(string)
	// TextOf, when set, gives a choice's text by its value each time it is
	// drawn (hours, which follow the clock chosen in Settings).
	TextOf func(value string) string
}

func (s *Select) say(o Option) string {
	if s.TextOf != nil {
		return s.TextOf(o.Value)
	}
	return o.Text
}

// NewSelect makes a select.
func NewSelect(options []Option, value string, onChange func(string)) *Select {
	s := &Select{Options: options, Value: value, OnChange: onChange}
	s.Focusable, s.Cursor = true, CursorHand
	return s
}

func (s *Select) text() string {
	for _, o := range s.Options {
		if o.Value == s.Value {
			return s.say(o)
		}
	}
	return ""
}

func (s *Select) font(x *Ctx) Font {
	if s.Mono {
		// #subnetPrefix{font-size:11px}, its only user.
		return x.Theme.MonoFont(11, WeightNormal)
	}
	if s.Small || s.Compact {
		return x.Theme.SansFont(11, WeightNormal)
	}
	if s.FontSize > 0 && s.Weight > 0 {
		return x.Theme.SansFont(s.FontSize, s.Weight)
	}
	if s.FontSize > 0 {
		return x.Theme.SansFont(s.FontSize, WeightNormal)
	}
	return x.Theme.SansFont(12, WeightNormal)
}

func (s *Select) Measure(x *Ctx, avail Size) Size {
	w := 0.0
	for _, o := range s.Options {
		w = math.Max(w, x.Measure(s.font(x), s.say(o)).W)
	}
	h := 28.0
	if s.Height > 0 {
		h = s.Height
	}
	if s.Compact {
		return Size{math.Ceil(w) + 6 + 20, 26}
	}
	if s.PageLook {
		return Size{math.Ceil(w) + 9 + 20 + 2, h}
	}
	if s.Pad > 0 {
		return Size{math.Ceil(w) + s.Pad + 22 + 2, h}
	}
	return Size{math.Ceil(w) + 7 + 22 + 2, h}
}

func (s *Select) Layout(_ *Ctx, r Rect) { s.Bounds = r }

func (s *Select) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	r := s.Bounds
	border := t.FieldLine
	if s.Compact {
		s.paintCompact(x, c)
		return
	}
	if s.PageLook {
		s.paintPage(x, c)
		return
	}
	rad := 6.0
	if s.Radius > 0 {
		rad = s.Radius
	}
	if x.Focused(s) {
		border = t.Accent
		putRing(c, x, focusMark{Rect{r.X - 2, r.Y - 2, r.W + 4, r.H + 4}, rad + 2, t.Accent})
	}
	c.FillRoundRect(r, rad, t.Input)
	c.StrokeRoundRect(r, rad, 1, border)
	f := s.font(x)
	col := t.FieldInk
	if s.Disabled {
		col = col.WithAlpha(0.7)
	}
	pad, arrow := 8.0, 22.0
	if s.Pad > 0 {
		pad, arrow = s.Pad, 22
	}
	TextCentered(c, f, col, r.X+pad, r, TextFits(c, f, s.text(), r.W-pad-arrow))
	PaintChevronDown(c, Rect{r.Right() - 7 - 10, r.Y + (r.H-6)/2, 10, 6}, t.Themed(Hex("#667085"), TwinText))
}

func (s *Select) paintCompact(x *Ctx, c Canvas) {
	t := x.Theme
	r := s.Bounds
	border := t.FieldLine
	if x.Focused(s) {
		border = t.Accent
	}
	c.FillRoundRect(r, 6, t.Input)
	c.StrokeRoundRect(r, 6, 1, border)
	f := s.font(x)
	col := t.FieldInk
	if s.Disabled {
		col = col.WithAlpha(0.7)
	}
	TextCentered(c, f, col, r.X+6, r, TextFits(c, f, s.text(), r.W-6-20))
	PaintChevronDown(c, Rect{r.Right() - 7 - 10, r.Y + (r.H-6)/2, 10, 6}, col)
}

func (s *Select) paintPage(x *Ctx, c Canvas) {
	t := x.Theme
	r := s.Bounds
	fill := t.Input
	if s.Disabled && s.SolidOff {
		fill = t.Themed(Hex("#f0f4fa"), TwinFill)
	}
	c.FillRoundRect(r, 6, fill)
	c.StrokeRoundRect(r, 6, 1, t.FieldLine)
	f := s.font(x)
	if s.Medium {
		f = t.SansFont(12, WeightMedium)
	}
	col := t.FieldInk
	if s.Disabled && s.SolidOff {
		col = t.Themed(Hex("#354866"), TwinText)
	} else if s.Disabled {
		col = col.WithAlpha(0.7)
	}
	TextCentered(c, f, col, r.X+10, r, TextFits(c, f, s.text(), r.W-10-21))
	PaintChevronDown(c, Rect{r.Right() - 8 - 10, r.Y + (r.H-6)/2, 10, 6}, t.Themed(Hex("#667085"), TwinText))
	if x.FocusVisible(s) {
		focusRing(c, x, r, 6)
	}
}

// PaintChevronDown draws the page's 10x6 select chevron (path M1 1l4 4 4-4,
// 1.5 px round stroke) scaled into r.
func PaintChevronDown(c Canvas, r Rect, col Color) {
	sx, sy := r.W/10, r.H/6
	c.StrokePath([][]Point{{{r.X + 1*sx, r.Y + 1*sy}, {r.X + 5*sx, r.Y + 5*sy}, {r.X + 9*sx, r.Y + 1*sy}}}, 1.5, col)
}

func (s *Select) open(x *Ctx) {
	items := make([]MenuItem, 0, len(s.Options))
	active, group := 0, ""
	for _, o := range s.Options {
		o := o
		if o.Group != group {
			group = o.Group
			if group != "" {
				items = append(items, MenuItem{Text: group, Header: true})
			}
		}
		if o.Value == s.Value {
			active = len(items)
		}
		items = append(items, MenuItem{Text: s.say(o), Checked: o.Value == s.Value, Disabled: o.Disabled, Action: func() { s.set(o.Value) }})
	}
	OpenMenu(x, s.Bounds, items, s.Bounds.W)
	if top := x.UI.top(); top != nil {
		if m, ok := top.Widget.(*Menu); ok {
			m.Active = active
		}
		prev := top.Dismiss
		top.Dismiss = func() { prev(); x.Focus(s) }
	}
}

func (s *Select) set(v string) {
	if v == s.Value {
		return
	}
	s.Value = v
	if s.OnChange != nil {
		s.OnChange(v)
	}
}

func (s *Select) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseDown:
		return true
	case MouseUp:
		if s.Bounds.Contains(e.Pos) {
			s.open(x)
		}
		return true
	case KeyDown:
		idx := -1
		for i, o := range s.Options {
			if o.Value == s.Value {
				idx = i
			}
		}
		switch e.Key {
		case KeyArrowDown:
			if e.Alt() {
				s.open(x)
			} else {
				for i := idx + 1; i < len(s.Options); i++ {
					if !s.Options[i].Disabled {
						s.set(s.Options[i].Value)
						break
					}
				}
			}
		case KeyArrowUp:
			for i := idx - 1; i >= 0; i-- {
				if !s.Options[i].Disabled {
					s.set(s.Options[i].Value)
					break
				}
			}
		case KeyEnter, KeySpace, KeyF4: // F4 opens, as Windows lists do
			s.open(x)
		default:
			return false
		}
		return true
	}
	return false
}

// Tab is one tab of a Tabs row.
type Tab struct {
	ID   string
	Text string
	Icon string
}

// Tabs is the .tabs row (.tab, .tab.active).
type Tabs struct {
	Node
	Items    []Tab
	Active   string
	OnSelect func(id string)
	rects    []Rect
}

// NewTabs makes a tab row.
func NewTabs(items []Tab, active string, onSelect func(string)) *Tabs {
	t := &Tabs{Items: items, Active: active, OnSelect: onSelect}
	t.Focusable = true
	return t
}

func (t *Tabs) tabW(x *Ctx, it Tab) float64 {
	f := x.Theme.SansFont(11, WeightBold)
	w := 22 + x.Measure(f, it.Text).W
	if it.Icon != "" {
		w += 22
	}
	return math.Ceil(w)
}

func (t *Tabs) Measure(x *Ctx, avail Size) Size {
	w := 0.0
	for _, it := range t.Items {
		w += t.tabW(x, it) + 3
	}
	return Size{w, 31 + 9 + 1}
}

func (t *Tabs) Layout(x *Ctx, r Rect) {
	t.Bounds = r
	t.rects = t.rects[:0]
	px, py := r.X, r.Y
	for _, it := range t.Items {
		w := t.tabW(x, it)
		if px > r.X && px+w > r.Right() {
			px, py = r.X, py+34
		}
		t.rects = append(t.rects, Rect{px, py, w, 31})
		px += w + 3
	}
}

func (t *Tabs) Paint(x *Ctx, c Canvas) {
	th := x.Theme
	c.FillRect(Rect{t.Bounds.X, t.Bounds.Bottom() - 1, t.Bounds.W, 1}, th.Border)
	for i, it := range t.Items {
		r := t.rects[i]
		active := it.ID == t.Active
		fg := th.Muted
		f := th.SansFont(11, WeightNormal)
		switch {
		case active:
			c.FillRoundRect(r, 6, th.AccentBg)
			fg, f = th.Accent, th.SansFont(11, WeightBold)
		case x.Hovered(t) && r.Contains(x.UI.pointer()):
			c.FillRoundRect(r, 6, th.Hover)
		}
		px := r.X + 11
		if it.Icon != "" {
			Icon(c, it.Icon, Rect{px, r.Y + 8, 15, 15}, fg)
			px += 22
		}
		TextCentered(c, f, fg, px, r, it.Text)
		if active && x.FocusVisible(t) {
			focusRing(c, x, r, 6)
		}
	}
}

func (t *Tabs) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		return true
	case MouseDown:
		for i, r := range t.rects {
			if r.Contains(e.Pos) {
				t.selectIdx(i)
				return true
			}
		}
		return true
	case KeyDown:
		idx := 0
		for i, it := range t.Items {
			if it.ID == t.Active {
				idx = i
			}
		}
		switch e.Key {
		case KeyArrowRight:
			t.selectIdx((idx + 1) % len(t.Items))
		case KeyArrowLeft:
			t.selectIdx((idx - 1 + len(t.Items)) % len(t.Items))
		default:
			return false
		}
		return true
	}
	return false
}

func (t *Tabs) selectIdx(i int) {
	if i < 0 || i >= len(t.Items) {
		return
	}
	t.Active = t.Items[i].ID
	if t.OnSelect != nil {
		t.OnSelect(t.Active)
	}
}

func onSize(small bool) float64 {
	if small {
		return 11
	}
	return 13
}
