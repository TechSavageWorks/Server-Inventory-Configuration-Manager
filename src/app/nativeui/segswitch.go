package nativeui

import "math"

// SegSwitch is the segmented switch of a stage toolbar (#tabServers
// .sd-view-switch, Jobs | Servers): a 28 px box with a line-strong border
// and 6 px radius; buttons 26 px high with 10 px sides, 500 12 px ink-2, and
// the active one primary-soft with 600 on-primary-soft text.
type SegSwitch struct {
	Node
	Items  []string
	Active int
	OnPick func(i int)
	// Off lists items that are shown but can't be picked (a disabled
	// radio), with OffTip as their tooltip.
	Off    map[int]bool
	OffTip string
	// Tips are each item's own tooltip (the page's title per button).
	Tips []string
	// Solid fills the picked item in blue (the page's .dx-mode).
	Solid bool
	// Tight takes less room in a window up to 1100 px wide (.sd-view-switch).
	Tight bool
	rects []Rect
	hover int
	press int
}

// NewSegSwitch makes a switch with the first item active.
func NewSegSwitch(items []string, onPick func(int)) *SegSwitch {
	s := &SegSwitch{Items: items, OnPick: onPick, hover: -1, press: -1}
	s.Focusable, s.Cursor = true, CursorHand
	return s
}

// look is item i's font, the space beside its words and the button height.
func (s *SegSwitch) look(x *Ctx, i int) (f Font, pad, h float64) {
	if s.Solid {
		return x.Theme.SansFont(x.FzSize(13, 10.5), WeightNormal), 14 * x.Sp(), 12*x.Sp() + math.Ceil(1.45*x.FzSize(13, 10.5))
	}
	size, pad := 12.0, 10.0
	if w := x.WindowSize().W; s.Tight && w > 0 && w <= 1100 {
		size, pad = 11.5, 5
	}
	f = x.Theme.SansFont(size, WeightMedium)
	if i == s.Active {
		f.Weight = WeightSemibold
	}
	return f, pad, 26
}

func (s *SegSwitch) itemW(x *Ctx, i int) float64 {
	f, pad, _ := s.look(x, i)
	return math.Ceil(x.Measure(f, s.Items[i]).W) + 2*pad
}

func (s *SegSwitch) Measure(x *Ctx, _ Size) Size {
	w := 2.0
	for i := range s.Items {
		w += s.itemW(x, i)
		if i > 0 {
			w++
		}
	}
	_, _, h := s.look(x, 0)
	return Size{w, h + 2}
}

func (s *SegSwitch) Layout(x *Ctx, r Rect) {
	s.Bounds = r
	s.rects = s.rects[:0]
	px := r.X + 1
	for i := range s.Items {
		if i > 0 {
			px++
		}
		w := s.itemW(x, i)
		s.rects = append(s.rects, Rect{px, r.Y + 1, w, r.H - 2})
		px += w
	}
}

func (s *SegSwitch) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	r := s.Bounds
	rad := 6.0
	if s.Solid {
		rad = 8 // .dx-modes
	}
	c.FillRoundRect(r, rad, t.Surface)
	c.PushClip(r)
	for i, it := range s.Items {
		if i >= len(s.rects) {
			break
		}
		b := s.rects[i]
		f, pad, _ := s.look(x, i)
		col := t.Ink2
		if s.Solid {
			col = t.Themed(Hex("#334156"), TwinText)
		}
		if i == s.Active {
			fill := t.PrimarySoft
			col = t.OnPrimarySoft
			if s.Solid {
				fill = Hex("#1d4ed8")
				col = Hex("#ffffff")
			}
			// The whole shape, cut to this part: the ends stay round.
			c.PushClip(b)
			c.FillRoundRect(r, rad, fill)
			c.PopClip()
		} else if s.Off[i] {
			col = col.WithAlpha(0.45)
		} else if i == s.hover {
			col = t.Ink
		}
		if i > 0 {
			c.FillRect(Rect{b.X - 1, r.Y, 1, r.H}, t.LineStrong)
		}
		TextCentered(c, f, col, b.X+pad, b, it)
	}
	c.PopClip()
	c.StrokeRoundRect(r, rad, 1, t.LineStrong)
	if x.FocusVisible(s) {
		focusRing(c, x, r, rad)
	}
}

func (s *SegSwitch) at(p Point) int {
	for i, r := range s.rects {
		if r.Contains(p) {
			return i
		}
	}
	return -1
}

// Pick makes item i active and calls OnPick when it changed.
func (s *SegSwitch) Pick(i int) {
	if i < 0 || i >= len(s.Items) || i == s.Active || s.Off[i] {
		return
	}
	s.Active = i
	if s.OnPick != nil {
		s.OnPick(i)
	}
}

func (s *SegSwitch) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		if h := s.at(e.Pos); h != s.hover {
			s.hover = h
			s.Tooltip = ""
			if h >= 0 && h < len(s.Tips) {
				s.Tooltip = s.Tips[h]
			}
			if s.Off[h] {
				s.Tooltip = s.OffTip
			}
			x.Invalidate()
		}
	case MouseLeave:
		s.hover = -1
		x.Invalidate()
	case MouseDown:
		if e.Button == ButtonLeft {
			s.press = s.at(e.Pos)
			return s.press >= 0
		}
	case MouseUp:
		p := s.press
		s.press = -1
		if p >= 0 && p == s.at(e.Pos) {
			s.Pick(p)
			s.relayout(x)
			return true
		}
	case KeyDown:
		switch e.Key {
		case KeyArrowRight:
			s.Pick(s.Active + 1)
		case KeyArrowLeft:
			s.Pick(s.Active - 1)
		default:
			return false
		}
		s.relayout(x)
		return true
	}
	return false
}

// relayout lays the window out again: the active item's bolder text makes
// the switch a little wider, as on the page.
func (s *SegSwitch) relayout(x *Ctx) {
	if x.UI != nil {
		x.UI.Layout()
	} else {
		s.Layout(x, s.Bounds)
	}
	x.Invalidate()
}
