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

func (s *SegSwitch) itemW(x *Ctx, i int) float64 {
	f := x.Theme.SansFont(12, WeightMedium)
	if i == s.Active {
		f.Weight = WeightSemibold
	}
	return math.Ceil(x.Measure(f, s.Items[i]).W) + 20
}

func (s *SegSwitch) Measure(x *Ctx, _ Size) Size {
	w := 2.0
	for i := range s.Items {
		w += s.itemW(x, i)
		if i > 0 {
			w++
		}
	}
	return Size{w, 28}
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
		s.rects = append(s.rects, Rect{px, r.Y + 1, w, 26})
		px += w
	}
}

func (s *SegSwitch) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	r := s.Bounds
	c.FillRoundRect(r, 6, t.Surface)
	c.PushClip(r)
	for i, it := range s.Items {
		if i >= len(s.rects) {
			break
		}
		b := s.rects[i]
		f := t.SansFont(12, WeightMedium)
		col := t.Ink2
		if i == s.Active {
			c.FillRect(b, t.PrimarySoft)
			f.Weight, col = WeightSemibold, t.OnPrimarySoft
			if s.Solid {
				c.FillRect(b, Hex("#1d4ed8"))
				f.Weight, col = WeightMedium, Hex("#ffffff")
			}
		} else if s.Off[i] {
			col = col.WithAlpha(0.45)
		} else if i == s.hover {
			col = t.Ink
		}
		if i > 0 {
			c.FillRect(Rect{b.X - 1, r.Y, 1, r.H}, t.LineStrong)
		}
		TextCentered(c, f, col, b.X+10, b, it)
	}
	c.PopClip()
	c.StrokeRoundRect(r, 6, 1, t.LineStrong)
	if x.FocusVisible(s) {
		focusRing(c, x, r, 6)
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
