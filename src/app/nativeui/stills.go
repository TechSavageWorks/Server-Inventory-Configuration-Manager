package nativeui

import (
	"math"
	"time"
)

// Opening animations from two still pictures. A browser moves and fades a
// panel it has already drawn; laying out and drawing the whole window for
// every frame takes longer than an animation lasts on a virtual server
// without a graphics card (630 ms with one or two steps, Server 2022 with 4
// processors). So the window is drawn twice when an animation starts, without
// the panel and with it, and every frame mixes those two pictures. A drawer
// or window over the page needs only itself drawn: the page under it is the
// picture the window shows already.

// Pixeled is an optional Canvas feature: the picture drawn so far as rows of
// 0xAARRGGBB, w×h device pixels at scale. The slice is the live picture.
type Pixeled interface {
	Pixels() (pix []uint32, w, h int, scale float64)
}

// frameHost is an optional Host feature: a repaint for the next frame of an
// animation, which changed nothing else.
type frameHost interface {
	InvalidateFrame()
	// AfterFrame is After for the next frame: running it changes nothing else.
	AfterFrame(d time.Duration, fn func()) (cancel func())
}

// stillsQuick is how long drawing the pictures may take for a change during
// the animation to show at once; a slower window shows it when it ends.
const stillsQuick = 25 * time.Millisecond

type stills struct {
	t        *Transition
	without  []uint32
	with     []uint32
	w, h     int
	cost     time.Duration
	made     time.Time // when the pictures were ready
	changed  bool      // something changed since
	at       Rect      // the overlay's place, empty for a panel's content
	backdrop Color
	// old and marks are what without and with were made of.
	old, marks []mark
	// box is where a step can differ from without, in device pixels.
	x0, y0, x1, y1 int
}

// shadowRoom is how far a moving panel's shadow reaches.
const shadowRoom = 32

// measure finds box.
func (s *stills) measure(scale float64) {
	s.x0, s.y0, s.x1, s.y1 = s.w, s.h, 0, 0
	for y := 0; y < s.h; y++ {
		a, b := s.without[y*s.w:(y+1)*s.w], s.with[y*s.w:(y+1)*s.w]
		from := 0
		for from < s.w && a[from] == b[from] {
			from++
		}
		if from == s.w {
			continue
		}
		to := s.w
		for a[to-1] == b[to-1] {
			to--
		}
		s.x0, s.x1, s.y0, s.y1 = min(s.x0, from), max(s.x1, to), min(s.y0, y), y+1
	}
	if o := s.t.Kind.offset(); s.at.W > 0 && o != (Point{}) {
		r := s.at.grown(shadowRoom + math.Max(math.Abs(o.X), math.Abs(o.Y)))
		px := func(v float64) int { return int(math.Round(v * scale)) }
		s.x0, s.y0 = max(0, min(s.x0, px(r.X))), max(0, min(s.y0, px(r.Y)))
		s.x1, s.y1 = min(s.w, max(s.x1, px(r.Right()))), min(s.h, max(s.y1, px(r.Bottom())))
	}
}

// seen is box as a part of the window.
func (s *stills) seen(scale float64) Rect {
	if s.x1 <= s.x0 || s.y1 <= s.y0 {
		return Rect{}
	}
	return Rect{float64(s.x0) / scale, float64(s.y0) / scale, float64(s.x1-s.x0) / scale, float64(s.y1-s.y0) / scale}
}

// Entering says that an opening animation has frames to show yet.
func (u *UI) Entering() bool {
	for _, t := range u.entering {
		if !t.done {
			return true
		}
	}
	return false
}

// started notes an opening animation, so Frame can draw it from stills.
func (u *UI) started(t *Transition) {
	if t != nil {
		u.entering = append(u.entering, t)
	}
}

// running is the newest opening animation still going. Older ones end: two
// at once (a tool and a drawer over it) show as one.
func (u *UI) running() *Transition {
	var last *Transition
	for _, t := range u.entering {
		if t.done {
			continue
		}
		if last != nil {
			last.Cancel()
		}
		last = t
	}
	u.entering = u.entering[:0]
	if last != nil {
		u.entering = append(u.entering, last)
	}
	return last
}

// Frame lays out and draws the window on c, or only the next step of an
// opening animation. changed says that something else than an animation asked
// for this repaint. It returns the parts of the window that look different
// now: only those are drawn when c keeps its picture (repaint.go).
func (u *UI) Frame(c Canvas, changed bool) []Rect {
	win := Rect{0, 0, u.size.W, u.size.H}
	t := u.running()
	p, ok := c.(Retained)
	if !ok {
		u.Forget()
		u.Layout()
		u.draw(c)
		return []Rect{win}
	}
	pix, w, h, scale := p.Pixels()
	if len(pix) == 0 {
		return nil
	}
	if at := (pictureAt{&pix[0], w, h, scale}); at != u.at {
		u.Forget()
		u.at = at
	}
	u.Cost = FrameCost{}
	from := time.Now()
	lap := func(d *time.Duration) {
		now := time.Now()
		*d += now.Sub(from)
		from = now
	}
	s := u.still
	if t == nil {
		var out []Rect
		if s != nil {
			// The panel stands: the picture with it is the one to go on from.
			copy(pix, s.with)
			u.still, u.marks = nil, s.marks
			out = append(out, s.seen(scale))
		}
		lap(&u.Cost.Draw)
		u.Layout()
		lap(&u.Cost.Layout)
		if n := len(u.overlays); n > u.shown && u.overlays[n-1].Modal && u.marks != nil {
			// What changed on the page comes first, so that the window over it
			// can go on that picture.
			u.leaveOut = u.overlays[n-1]
			u.note(p)
			u.leaveOut = nil
			out = append(out, u.bring(p)...)
		}
		u.shown = len(u.overlays)
		u.note(p)
		lap(&u.Cost.Note)
		out = append(out, u.bring(p)...)
		lap(&u.Cost.Draw)
		u.Cost.Steps = len(u.marks)
		return out
	}
	fits := s != nil && s.t == t
	if fits {
		s.changed = s.changed || changed
	}
	// Drawn again for a change, the pictures leave most of the time to the
	// animation's own frames.
	if !fits || s.changed && s.cost < stillsQuick && t.now().Sub(s.made) >= 3*s.cost {
		begin := t.now()
		out := []Rect{}
		switch {
		case s == nil:
			s = &stills{}
		case s.t == t:
			copy(pix, s.without)
			u.marks = append(u.marks[:0], s.old...)
			out = append(out, s.seen(scale))
		default: // another one that ran
			copy(pix, s.with)
			u.marks = append(u.marks[:0], s.marks...)
			out = append(out, s.seen(scale))
		}
		s.t, s.w, s.h = t, w, h
		u.Layout()
		lap(&u.Cost.Layout)
		t.held = heldOut
		u.note(p)
		lap(&u.Cost.Note)
		out = append(out, u.bring(p)...)
		s.without, s.old = append(s.without[:0], pix...), append(s.old[:0], u.marks...)
		lap(&u.Cost.Draw)
		t.held = heldIn
		u.note(p)
		lap(&u.Cost.Note)
		u.bring(p)
		s.with, s.marks = append(s.with[:0], pix...), append(s.marks[:0], u.marks...)
		t.held = heldNo
		u.shown = len(u.overlays)
		s.at, s.backdrop = Rect{}, Color{}
		for _, o := range u.overlays {
			if o.enter == t {
				s.at = o.Widget.Base().Bounds
				if o.Modal {
					s.backdrop = u.backdropOf(o)
				}
			}
		}
		s.measure(scale)
		s.made = t.now()
		s.cost, s.changed = s.made.Sub(begin), false
		u.still = s
		t.shown()
		s.mix(pix, scale)
		lap(&u.Cost.Draw)
		u.Cost.Steps = len(s.marks)
		return append(out, s.seen(scale))
	}
	s.mix(pix, scale)
	lap(&u.Cost.Draw)
	return []Rect{s.seen(scale)}
}

// pictureAt tells one canvas's picture from another's.
type pictureAt struct {
	pix   *uint32
	w, h  int
	scale float64
}

// FrameCost is where the time of the last Frame went.
type FrameCost struct {
	Layout, Note, Draw time.Duration
	Steps              int
}

// Animating says that the last frame was a step of an opening animation.
func (u *UI) Animating() bool { return u.still != nil }

func (u *UI) draw(c Canvas) {
	if h := hearing(c); h != nil {
		h.Reset()
	}
	u.Paint(c)
}

func (u *UI) backdropOf(o *Overlay) Color {
	if o.Backdrop.A > 0 {
		return o.Backdrop
	}
	return u.Ctx.Theme.Backdrop
}

// mix draws the animation's step on pix.
func (s *stills) mix(pix []uint32, scale float64) {
	f := uint32(math.Round(s.t.Opacity() * 256))
	for y := s.y0; y < s.y1; y++ {
		from, to := y*s.w+s.x0, y*s.w+s.x1
		was, out := s.without[from:to], pix[from:to]
		for i, b := range s.with[from:to] {
			if a := was[i]; a == b {
				out[i] = b
			} else {
				out[i] = mixPixel(a, b, f)
			}
		}
	}
	off := s.t.Offset()
	dx, dy := int(math.Round(off.X*scale)), int(math.Round(off.Y*scale))
	if s.at.W <= 0 || dx == 0 && dy == 0 {
		return
	}
	// The overlay is drawn dx, dy from its place, with the shadow around it.
	px := func(v float64) int { return int(math.Round(v * scale)) }
	x0, y0, x1, y1 := px(s.at.X), px(s.at.Y), px(s.at.Right()), px(s.at.Bottom())
	m := px(shadowRoom)
	under := uint32(s.backdrop.A)*0x01000000 | uint32(s.backdrop.R)<<16 | uint32(s.backdrop.G)<<8 | uint32(s.backdrop.B)
	dim := func(v uint32) uint32 {
		if s.backdrop.A == 0 {
			return v
		}
		return mixPixel(v, under|0xff000000, (uint32(s.backdrop.A)*257+128)>>8)
	}
	for y := clampInt(y0-m, 0, s.h); y < clampInt(y1+m, 0, s.h); y++ {
		for x := clampInt(x0-m, 0, s.w); x < clampInt(x1+m, 0, s.w); x++ {
			i := y*s.w + x
			a := s.without[i]
			sx, sy := x-dx, y-dy
			switch {
			case sx < 0 || sy < 0 || sx >= s.w || sy >= s.h:
				pix[i] = mixPixel(a, dim(a), f)
			case sx >= x0 && sx < x1 && sy >= y0 && sy < y1:
				pix[i] = mixPixel(mixPixel(a, dim(a), f), s.with[sy*s.w+sx], f)
			default:
				j := sy*s.w + sx
				pix[i] = mixPixel(a, shade(dim(a), dim(s.without[j]), s.with[j]), f)
			}
		}
	}
}

// mixPixel is a on f=0 and b on f=256.
func mixPixel(a, b, f uint32) uint32 {
	g := 256 - f
	rb := ((a&0x00ff00ff)*g + (b&0x00ff00ff)*f) >> 8 & 0x00ff00ff
	ag := (a>>8&0x00ff00ff)*g + (b>>8&0x00ff00ff)*f
	return rb | ag&0xff00ff00
}

// shade gives v the change between was and is (a shadow drawn elsewhere).
func shade(v, was, is uint32) uint32 {
	if was == is {
		return v
	}
	out := v & 0xff000000
	for k := 0; k < 24; k += 8 {
		n := int(v>>k&255) + int(is>>k&255) - int(was>>k&255)
		out |= uint32(clampInt(n, 0, 255)) << k
	}
	return out
}
