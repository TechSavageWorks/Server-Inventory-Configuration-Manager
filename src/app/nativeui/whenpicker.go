package nativeui

import (
	"math"
	"strconv"
	"time"
)

// WhenInput makes a TextField a date and time (input type=datetime-local):
// it can be typed, or picked from a calendar the button at its right end
// opens.
type WhenInput struct {
	// Parse reads what was typed; Format writes what was picked.
	Parse  func(string) (time.Time, bool)
	Format func(time.Time) string
	Now    func() time.Time
	// Hours24 lists the hours 00 to 23 without AM and PM.
	Hours24 func() bool
	// DateOnly is input type=date: a day without a time.
	DateOnly bool
}

// AsWhen gives f its calendar.
func (f *TextField) AsWhen(w WhenInput) *TextField {
	f.When, f.Trailing = &w, 24
	return f
}

func paintCalendar(c Canvas, r Rect, col Color) {
	b := Rect{r.X + 1, r.Y + 2, r.W - 2, r.H - 3}
	c.StrokeRoundRect(b, 2, 1.3, col)
	c.FillRect(Rect{b.X + 1, b.Y + 3, b.W - 2, 1.3}, col)
	for _, at := range []float64{0.3, 0.7} {
		c.FillRect(Rect{b.X + b.W*at - 0.6, r.Y, 1.3, 3.5}, col)
	}
}

const (
	whenPad   = 10.0
	whenCell  = 28.0
	whenRow   = 26.0
	whenHead  = 28.0
	whenNames = 20.0
	whenCol   = 40.0
	whenGap   = 12.0
	whenFoot  = 30.0
)

// whenPicker is the open calendar: the month's days, then lists of hours,
// minutes and AM/PM. Every pick is written into the field at once, as the
// browser's does; Enter, Escape or a press outside closes it.
type whenPicker struct {
	Node
	f     *TextField
	at    time.Time // what the field holds, or the time it would start from
	month time.Time // the first of the month shown
	// part is what the keyboard moves: 0 the days, 1 hours, 2 minutes, 3 AM/PM.
	part   int
	scroll [4]float64
	close  func()
	hover  Point
	// months shows the months of a year in place of the days; the month's
	// name opens and closes it, as in the browser's calendar.
	months bool
}

func openWhen(x *Ctx, f *TextField) {
	if f.Disabled || f.ReadOnly {
		return
	}
	p := &whenPicker{f: f}
	p.Focusable, p.Cursor = true, CursorHand
	p.Label = "Choose a date and time"
	if f.When.DateOnly {
		p.Label = "Choose a date"
	}
	t, ok := f.When.Parse(f.Value)
	if !ok {
		t = f.When.Now().Truncate(time.Minute)
	}
	p.at = t
	p.show(t)
	for i := range p.scroll {
		p.reveal(i, true)
	}
	o := &Overlay{Widget: p}
	p.close = func() { x.UI.CloseOverlay(o) }
	o.Dismiss = p.close
	o.Place = func(_ *Ctx, win Rect) Rect {
		s := p.size()
		r := Rect{f.Bounds.X, f.Bounds.Bottom() + 4, s.W, s.H}
		if r.Bottom() > win.H-8 && f.Bounds.Y-s.H-4 >= 8 {
			r.Y = f.Bounds.Y - s.H - 4
		}
		r.Y = math.Max(8, math.Min(r.Y, win.H-8-s.H))
		r.X = math.Max(8, math.Min(r.X, win.W-8-s.W))
		return r
	}
	x.UI.Open(o)
	x.UI.SetFocus(p)
}

func (p *whenPicker) h24() bool { return p.f.When.Hours24 != nil && p.f.When.Hours24() }

func (p *whenPicker) cols() int {
	if p.f.When.DateOnly {
		return 0
	}
	if p.h24() {
		return 2
	}
	return 3
}

func (p *whenPicker) size() Size {
	w := 2*whenPad + 7*whenCell
	if n := p.cols(); n > 0 {
		w += whenGap + float64(n)*whenCol
	}
	return Size{w, 2*whenPad + whenHead + whenNames + 6*whenRow + whenFoot}
}

func (p *whenPicker) show(t time.Time) {
	p.month = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
}

func (p *whenPicker) set(t time.Time) {
	p.at = t
	if t.Year() != p.month.Year() || t.Month() != p.month.Month() {
		p.show(t)
	}
	for i := 1; i <= p.cols(); i++ {
		p.reveal(i, false)
	}
	p.write(p.f.When.Format(t))
}

func (p *whenPicker) write(s string) {
	p.f.SetValue(s)
	if p.f.OnChange != nil {
		p.f.OnChange(s)
	}
}

// day0 is the Sunday the grid starts with.
func (p *whenPicker) day0() time.Time { return p.month.AddDate(0, 0, -int(p.month.Weekday())) }

func (p *whenPicker) onDay(d time.Time) {
	p.set(time.Date(d.Year(), d.Month(), d.Day(), p.at.Hour(), p.at.Minute(), 0, 0, p.at.Location()))
}

func (p *whenPicker) clock(h, m int) {
	p.set(time.Date(p.at.Year(), p.at.Month(), p.at.Day(), h, m, 0, 0, p.at.Location()))
}

// list is column i's words and which of them the time holds.
func (p *whenPicker) list(i int) (words []string, on int) {
	switch i {
	case 1:
		if p.h24() {
			for h := 0; h < 24; h++ {
				words = append(words, two(h))
			}
			return words, p.at.Hour()
		}
		for h := 1; h <= 12; h++ {
			words = append(words, two(h))
		}
		return words, (p.at.Hour() + 11) % 12
	case 2:
		for m := 0; m < 60; m++ {
			words = append(words, two(m))
		}
		return words, p.at.Minute()
	}
	return []string{"AM", "PM"}, p.at.Hour() / 12
}

func (p *whenPicker) pick(i, n int) {
	h := p.at.Hour()
	switch {
	case i == 1 && p.h24():
		p.clock(n, p.at.Minute())
	case i == 1:
		p.clock((n+1)%12+h/12*12, p.at.Minute())
	case i == 2:
		p.clock(h, n)
	case i == 3:
		p.clock(h%12+12*n, p.at.Minute())
	}
}

func two(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// viewH is how much of a time column shows.
func (p *whenPicker) viewH() float64 { return whenHead + whenNames + 6*whenRow }

func (p *whenPicker) clampScroll(i int) {
	w, _ := p.list(i)
	p.scroll[i] = clamp(p.scroll[i], 0, math.Max(0, float64(len(w))*whenRow-p.viewH()))
}

// reveal scrolls column i to the time it holds: to its top when the
// calendar opens, otherwise only as far as needed.
func (p *whenPicker) reveal(i int, top bool) {
	if i < 1 || i > p.cols() {
		return
	}
	_, on := p.list(i)
	y := float64(on) * whenRow
	if top || y < p.scroll[i] {
		p.scroll[i] = y
	} else if y+whenRow > p.scroll[i]+p.viewH() {
		p.scroll[i] = y + whenRow - p.viewH()
	}
	p.clampScroll(i)
}

func (p *whenPicker) Measure(*Ctx, Size) Size { return p.size() }
func (p *whenPicker) Layout(_ *Ctx, r Rect)   { p.Bounds = r }

func (p *whenPicker) colRect(i int) Rect {
	return Rect{p.Bounds.X + whenPad + 7*whenCell + whenGap + float64(i-1)*whenCol, p.Bounds.Y + whenPad, whenCol, p.viewH()}
}

func (p *whenPicker) dayRect(i int) Rect {
	return Rect{p.Bounds.X + whenPad + float64(i%7)*whenCell, p.Bounds.Y + whenPad + whenHead + whenNames + float64(i/7)*whenRow, whenCell, whenRow}
}

// buttons are the previous and next month, Clear and Today.
func (p *whenPicker) buttons() [4]Rect {
	b := p.Bounds
	right, foot := b.X+whenPad+7*whenCell, b.Bottom()-whenPad-22
	return [4]Rect{{right - 52, b.Y + whenPad, 26, 24}, {right - 26, b.Y + whenPad, 26, 24}, {b.X + whenPad, foot, 48, 22}, {right - 50, foot, 50, 22}}
}

// title is the month's name, which opens the months of the year.
func (p *whenPicker) title() Rect {
	return Rect{p.Bounds.X + whenPad, p.Bounds.Y + whenPad, 7*whenCell - 56, 24}
}

// monthRect is month i (0 to 11) in the year's grid of 4 by 3.
func (p *whenPicker) monthRect(i int) Rect {
	const w, h = 7 * whenCell / 4, 40.0
	return Rect{p.Bounds.X + whenPad + float64(i%4)*w, p.Bounds.Y + whenPad + whenHead + 8 + float64(i/4)*h, w, h}
}

// turn shows the month, or with the months open the year, d before or after.
func (p *whenPicker) turn(d int) {
	if p.months {
		d *= 12
	}
	p.month = p.month.AddDate(0, d, 0)
}

func sameDay(a, b time.Time) bool { return a.Year() == b.Year() && a.YearDay() == b.YearDay() }

func (p *whenPicker) Paint(x *Ctx, c Canvas) {
	t, r := x.Theme, p.Bounds
	BoxShadow(c, r, 9, 8, 24, Color{16, 24, 40, 36})
	c.FillRoundRect(r, 9, t.Panel)
	c.StrokeRoundRect(r, 9, 1, t.Border)
	norm, semi := t.SansFont(12, WeightNormal), t.SansFont(12, WeightSemibold)
	center := func(f Font, col Color, at Rect, s string) {
		TextCentered(c, f, col, at.X+(at.W-c.MeasureText(f, s).W)/2, at, s)
	}
	over := func(at Rect) bool { return x.Hovered(p) && at.Contains(p.hover) }
	chosen := func(at Rect, part int) {
		c.FillRoundRect(at.Inset(Uniform(1)), 5, t.Primary)
		if x.FocusVisible(p) && p.part == part {
			c.StrokeRoundRect(at.Inset(Uniform(-1)), 7, 1.5, t.Primary)
		}
	}
	head, name := p.title(), p.month.Format("January 2006")
	if p.months {
		name = p.month.Format("2006")
	}
	mark := head.X + 6 + c.MeasureText(semi, name).W + 7
	if hot := (Rect{head.X, head.Y, mark + 14 - head.X, head.H}); over(hot) {
		c.FillRoundRect(hot, 5, t.Hover)
	}
	TextCentered(c, semi, t.Text, head.X+6, head, name)
	my, up := head.Y+head.H/2-1, 1.0
	if p.months {
		my, up = my+3, -1
	}
	c.FillPath([][]Point{{{mark, my}, {mark + 8, my}, {mark + 4, my + 4*up}}}, t.Text)
	for i, b := range p.buttons() {
		if over(b) {
			c.FillRoundRect(b, 5, t.Hover)
		}
		switch i {
		case 0, 1:
			d := 1.0
			if i == 1 {
				d = -1
			}
			// An arrow up (before) and down (after), as in the browser.
			mx, my := b.X+b.W/2, b.Y+b.H/2
			c.StrokePath([][]Point{{{mx, my + 5*d}, {mx, my - 5*d}}, {{mx - 4, my - 1*d}, {mx, my - 5*d}, {mx + 4, my - 1*d}}}, 1.5, t.Text)
		case 2:
			center(semi, t.Primary, b, "Clear")
		case 3:
			center(semi, t.Primary, b, "Today")
		}
	}
	if p.months {
		p.paintMonths(x, c, norm, over)
	} else {
		p.paintDays(x, c, norm, over, chosen)
	}
	_, set := p.f.When.Parse(p.f.Value)
	for i := 1; i <= p.cols(); i++ {
		in := p.colRect(i)
		words, on := p.list(i)
		c.PushClip(in)
		for n, s := range words {
			at := Rect{in.X, in.Y + float64(n)*whenRow - p.scroll[i], in.W - 2, whenRow}
			if at.Bottom() < in.Y || at.Y > in.Bottom() {
				continue
			}
			col := t.Text
			if set && n == on {
				chosen(at, i)
				col = t.OnPrimary
			} else if over(at) {
				c.FillRoundRect(at.Inset(Uniform(1)), 5, t.Hover)
			}
			center(norm, col, at, s)
		}
		c.PopClip()
	}
}

func (p *whenPicker) paintMonths(x *Ctx, c Canvas, f Font, over func(Rect) bool) {
	t := x.Theme
	_, set := p.f.When.Parse(p.f.Value)
	for i := 0; i < 12; i++ {
		at, col := p.monthRect(i), t.Text
		pill := Rect{at.X + 2, at.Y + 6, at.W - 4, at.H - 12}
		m := time.Month(i + 1)
		switch {
		case set && p.at.Year() == p.month.Year() && p.at.Month() == m:
			c.FillRoundRect(pill, 5, t.Primary)
			col = t.OnPrimary
		case over(at):
			c.FillRoundRect(pill, 5, t.Hover)
		}
		s := m.String()[:3]
		TextCentered(c, f, col, at.X+(at.W-c.MeasureText(f, s).W)/2, at, s)
	}
}

func (p *whenPicker) paintDays(x *Ctx, c Canvas, norm Font, over func(Rect) bool, chosen func(Rect, int)) {
	t := x.Theme
	center := func(f Font, col Color, at Rect, s string) {
		TextCentered(c, f, col, at.X+(at.W-c.MeasureText(f, s).W)/2, at, s)
	}
	for i, s := range []string{"Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"} {
		at := p.dayRect(i)
		center(t.SansFont(10.5, WeightSemibold), t.Muted, Rect{at.X, at.Y - whenNames, at.W, whenNames}, s)
	}
	_, set := p.f.When.Parse(p.f.Value)
	today, d := p.f.When.Now(), p.day0()
	for i := 0; i < 42; i++ {
		at, col := p.dayRect(i), t.Text
		if d.Month() != p.month.Month() {
			col = t.Faint
		}
		switch {
		case set && sameDay(d, p.at):
			chosen(at, 0)
			col = t.OnPrimary
		case over(at):
			c.FillRoundRect(at.Inset(Uniform(1)), 5, t.Hover)
		}
		if sameDay(d, today) {
			c.StrokeRoundRect(at.Inset(Uniform(1.5)), 5, 1, t.Primary)
		}
		center(norm, col, at, strconv.Itoa(d.Day()))
		d = d.AddDate(0, 0, 1)
	}
}

func (p *whenPicker) press(x *Ctx, at Point) {
	if p.title().Contains(at) {
		p.months = !p.months
		return
	}
	for i, b := range p.buttons() {
		if !b.Contains(at) {
			continue
		}
		switch i {
		case 0, 1:
			p.turn(2*i - 1)
		case 2:
			p.write("")
			p.close()
		case 3:
			p.part, p.months = 0, false
			p.onDay(p.f.When.Now())
		}
		return
	}
	d := p.day0()
	for i := 0; i < 12 && p.months; i++ {
		if p.monthRect(i).Contains(at) {
			p.month, p.months = time.Date(p.month.Year(), time.Month(i+1), 1, 0, 0, 0, 0, p.month.Location()), false
			return
		}
	}
	for i := 0; i < 42 && !p.months; i++ {
		if p.dayRect(i).Contains(at) {
			p.part = 0
			p.onDay(d.AddDate(0, 0, i))
			if p.f.When.DateOnly {
				p.close()
			}
			return
		}
	}
	for i := 1; i <= p.cols(); i++ {
		if in := p.colRect(i); in.Contains(at) {
			words, _ := p.list(i)
			if n := int((at.Y - in.Y + p.scroll[i]) / whenRow); n < len(words) {
				p.part = i
				p.pick(i, n)
			}
			return
		}
	}
}

func (p *whenPicker) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove, MouseLeave:
		p.hover = e.Pos
		return true
	case MouseDown:
		return true
	case MouseUp:
		if e.Button == ButtonLeft {
			p.press(x, e.Pos)
		}
		return true
	case MouseWheel:
		if e.Ctrl() {
			return false // Ctrl+wheel zooms the window
		}
		for i := 1; i <= p.cols(); i++ {
			if p.colRect(i).Contains(e.Pos) {
				p.scroll[i] -= e.Wheel * whenRow
				p.clampScroll(i)
				return true
			}
		}
		d := -1
		if e.Wheel < 0 {
			d = 1
		}
		p.turn(d)
		return true
	case KeyDown:
		return p.key(e)
	}
	return false
}

func (p *whenPicker) key(e *Event) bool {
	step := func(days, items int) {
		p.months = false
		if p.part == 0 {
			p.onDay(p.at.AddDate(0, 0, days))
			return
		}
		if items != 0 {
			words, on := p.list(p.part)
			p.pick(p.part, (on+items+len(words))%len(words))
			return
		}
		p.part = clampInt(p.part+days, 0, p.cols())
	}
	switch e.Key {
	case KeyTab:
		n := p.cols() + 1
		if e.Shift() {
			p.part = (p.part + n - 1) % n
		} else {
			p.part = (p.part + 1) % n
		}
	case KeyArrowLeft:
		step(-1, 0)
	case KeyArrowRight:
		step(1, 0)
	case KeyArrowUp:
		step(-7, -1)
	case KeyArrowDown:
		step(7, 1)
	case KeyPageUp:
		p.set(monthOn(p.at, -1))
	case KeyPageDown:
		p.set(monthOn(p.at, 1))
	case KeyEnter, KeySpace:
		p.set(p.at)
		p.close()
	default:
		return false
	}
	return true
}

// monthOn is t's day d months on, the month's last day when it has no such day.
func monthOn(t time.Time, d int) time.Time {
	first := time.Date(t.Year(), t.Month(), 1, t.Hour(), t.Minute(), 0, 0, t.Location()).AddDate(0, d, 0)
	if last := first.AddDate(0, 1, -1).Day(); t.Day() > last {
		return first.AddDate(0, 0, last-1)
	}
	return first.AddDate(0, 0, t.Day()-1)
}
