package nativeui

import "math"

// MinScreenH is the least height a whole screen, or a tool pane that fills
// its drawer, is laid out in. A shorter window (1366x768 at 150%) scrolls it
// instead, so a details pane under a list still shows its values and tasks.
const MinScreenH = 440

// Scroll shows one child taller than itself with a thin scroll bar
// (scrollbar-width:thin; scrollbar-color:var(--border) transparent).
type Scroll struct {
	Node
	Content Widget
	Offset  float64
	// MaxH caps the measured height (max-height with overflow:auto).
	// Between, when set, gives the least and most height it measures, for
	// a window as tall as its content between the two.
	Between func(x *Ctx) (min, max float64)
	MaxH    float64
	// HoverBar draws the bar only while the pointer is over the area or the
	// bar is dragged (the sidebar's overlay scroll bar).
	HoverBar bool
	// Gutter keeps the scroll bar's width free whether or not the content
	// overflows (scrollbar-gutter:stable).
	Gutter bool
	// BarW is the bar's width: scrollBarW (scrollbar-width:thin) unless set
	// (15 for a page's default bar, as in .modal-body).
	BarW float64
	// MinH, when set, makes the area hold a whole screen: the content gets
	// the area's full height and scrolls only while that is under MinH.
	MinH    float64
	content Size
	// stale asks the next paint to place the content again (Reveal).
	stale bool
	toTop Widget // ShowTop's part, until the next layout
	drag  bool
	grab  float64
}

// NewScroll wraps content.
func NewScroll(content Widget) *Scroll {
	s := &Scroll{Content: content}
	s.Children = []Widget{content}
	s.Grow = 1
	return s
}

// scrollBarW is Chromium's scrollbar-width:thin bar (10 px), measured in
// the Classic page on Windows.
const scrollBarW = 10

func (s *Scroll) barW() float64 {
	if s.BarW > 0 {
		return s.BarW
	}
	return scrollBarW
}

func (s *Scroll) Measure(x *Ctx, avail Size) Size {
	w := avail.W
	if s.Gutter {
		w -= s.barW()
	}
	m := MeasureOf(x, s.Content, Size{w, math.Inf(1)})
	if s.Gutter {
		m.W += s.barW()
	}
	if s.MaxH > 0 && m.H > s.MaxH {
		m.H = s.MaxH
	}
	if s.Between != nil {
		lo, hi := s.Between(x)
		m.H = math.Max(lo, math.Min(hi, m.H))
	}
	return m
}

func (s *Scroll) Layout(x *Ctx, r Rect) {
	s.Bounds = r
	w := r.W
	if s.MinH > 0 {
		s.content = Size{w, math.Max(s.MinH, r.H)}
		if s.content.H > r.H {
			w -= s.barW()
		}
		s.Offset = clamp(s.Offset, 0, s.content.H-r.H)
		s.Content.Layout(x, Rect{r.X, r.Y - s.Offset, w, s.content.H})
		return
	}
	if s.Gutter {
		w -= s.barW()
	}
	s.content = MeasureOf(x, s.Content, Size{w, math.Inf(1)})
	if !s.Gutter && overflows(s.content.H, r.H) {
		w -= s.barW()
		s.content = MeasureOf(x, s.Content, Size{w, math.Inf(1)})
	}
	s.Offset = clamp(s.Offset, 0, math.Max(0, s.content.H-r.H))
	if !overflows(s.content.H, r.H) {
		s.Offset = 0
	}
	s.Content.Layout(x, Rect{r.X, r.Y - s.Offset, w, math.Max(s.content.H, r.H)})
	if top := s.toTop; top != nil {
		s.toTop = nil
		if at := clamp(s.Offset+top.Base().Bounds.Y-r.Y, 0, s.max()); at != s.Offset {
			s.Offset = at
			s.Content.Layout(x, Rect{r.X, r.Y - s.Offset, w, math.Max(s.content.H, r.H)})
		}
	}
}

// scrollBox is the area itself, also where a screen's own type holds it.
func (s *Scroll) scrollBox() *Scroll { return s }

// scroller is a Scroll or a type made of one.
type scroller interface{ scrollBox() *Scroll }

// ShowTop brings the top of w, a part of the content, to the top at the next
// layout (the page's scrollIntoView).
func (s *Scroll) ShowTop(w Widget) { s.toTop = w }

func (s *Scroll) max() float64 { return math.Max(0, s.content.H-s.Bounds.H) }

// overflows says whether content needs a scroll bar in view: a window as tall
// as its content must not show a full-length one over a rounding error.
func overflows(content, view float64) bool { return content > view+0.5 }

func (s *Scroll) thumb() Rect {
	r := s.Bounds
	if !overflows(s.content.H, r.H) {
		return Rect{}
	}
	h := math.Max(24, r.H*r.H/s.content.H)
	y := r.Y + (r.H-h)*s.Offset/s.max()
	tw := math.Min(s.barW()-2, 8)
	return Rect{r.Right() - (s.barW()+tw)/2, y, tw, h}
}

func (s *Scroll) Paint(x *Ctx, c Canvas) {
	if s.stale {
		s.stale = false
		s.Layout(x, s.Bounds)
	}
	c.PushClip(s.Bounds)
	if Visible(s.Content) {
		s.Content.Paint(x, c)
	}
	c.PopClip()
	if t := s.thumb(); !t.Empty() && (!s.HoverBar || s.drag || hoveredWithin(x, s)) {
		c.FillRoundRect(t, 3, x.Theme.ScrollThumb(s.drag || x.Hovered(s) && t.Contains(x.Pointer())))
	}
}

// ScrollThumb is a scroll bar's thumb: Chromium's own gray, light or dark,
// a step stronger under the pointer.
func (t *Theme) ScrollThumb(hot bool) Color {
	switch dark := t.IsDark(); {
	case dark && hot:
		return Hex("#7b7b7b")
	case dark:
		return Hex("#686868")
	case hot:
		return Hex("#a8a8a8")
	}
	return Hex("#c1c1c1")
}

// ScrollTo moves so that y (content coordinate) is visible.
func (s *Scroll) ScrollTo(x *Ctx, top, bottom float64) {
	if top < s.Offset {
		s.Offset = top
	} else if bottom > s.Offset+s.Bounds.H {
		s.Offset = bottom - s.Bounds.H
	}
	s.Layout(x, s.Bounds)
}

// Reveal moves the content as little as shows the lines from top to bottom
// (window coordinates); the next layout places it.
func (s *Scroll) Reveal(top, bottom float64) {
	d := 0.0
	if top < s.Bounds.Y {
		d = top - s.Bounds.Y
	} else if bottom > s.Bounds.Bottom() {
		d = bottom - s.Bounds.Bottom()
	}
	if d == 0 {
		return
	}
	s.Offset = clamp(s.Offset+d, 0, s.max())
	s.stale = true
}

func (s *Scroll) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseWheel:
		if e.Ctrl() {
			return false // Ctrl+wheel is the Interface size
		}
		if s.max() == 0 {
			return false
		}
		was := s.Offset
		s.Offset = clamp(s.Offset-e.Wheel*WheelLine, 0, s.max())
		if s.Offset == was {
			return false // at its end the area around it scrolls
		}
		s.Layout(x, s.Bounds)
		return true
	case MouseDown:
		t := s.thumb()
		if !t.Empty() && e.Pos.X >= s.Bounds.Right()-s.barW() {
			if t.Contains(e.Pos) {
				s.drag, s.grab = true, e.Pos.Y-t.Y
			} else {
				page := s.Bounds.H * 0.9
				if e.Pos.Y < t.Y {
					page = -page
				}
				s.Offset = clamp(s.Offset+page, 0, s.max())
				s.Layout(x, s.Bounds)
			}
			x.Capture(s)
			return true
		}
	case MouseMove:
		if s.drag {
			t := s.thumb()
			track := s.Bounds.H - t.H
			if track > 0 {
				s.Offset = clamp((e.Pos.Y-s.grab-s.Bounds.Y)/track*s.max(), 0, s.max())
				s.Layout(x, s.Bounds)
			}
			return true
		}
	case MouseUp:
		if s.drag {
			s.drag = false
			return true
		}
	}
	return false
}

// hoveredWithin reports the pointer over w or one of its descendants.
func hoveredWithin(x *Ctx, w Widget) bool {
	if x == nil || x.UI == nil {
		return false
	}
	return w.Base().Bounds.Contains(x.UI.pointer())
}
