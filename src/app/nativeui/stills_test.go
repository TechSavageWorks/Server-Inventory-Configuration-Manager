package nativeui

import (
	"math"
	"testing"
	"time"
)

// pixCanvas draws plain rectangles into real pixels: text as its line box in
// the font's color, translucent text mixed with one pixel as Windows does.
type pixCanvas struct {
	rec
	w, h  int
	pix   []uint32
	fills int
	clip  []Rect
	alpha []float64
	deaf  bool
}

func newPixCanvas(w, h int) *pixCanvas { return &pixCanvas{w: w, h: h, pix: make([]uint32, w*h)} }

func (c *pixCanvas) Pixels() ([]uint32, int, int, float64) { return c.pix, c.w, c.h, 1 }
func (c *pixCanvas) Deaf(on bool)                          { c.deaf = on }
func (c *pixCanvas) PushClip(r Rect) {
	if n := len(c.clip); n > 0 {
		r = r.Intersect(c.clip[n-1])
	}
	c.clip = append(c.clip, r)
}
func (c *pixCanvas) PopClip() { c.clip = c.clip[:len(c.clip)-1] }
func (c *pixCanvas) PushOpacity(a float64) {
	if n := len(c.alpha); n > 0 {
		a *= c.alpha[n-1]
	}
	c.alpha = append(c.alpha, a)
}
func (c *pixCanvas) PopOpacity() { c.alpha = c.alpha[:len(c.alpha)-1] }
func (c *pixCanvas) dim(col Color) Color {
	if n := len(c.alpha); n > 0 {
		col.A = uint8(float64(col.A)*c.alpha[n-1] + 0.5)
	}
	return col
}

// each runs fn for the pixels of r inside the clip.
func (c *pixCanvas) each(r Rect, fn func(x, y int, p *uint32)) {
	round := func(v float64) int { return int(math.Round(v)) }
	x0, y0, x1, y1 := round(r.X), round(r.Y), round(r.Right()), round(r.Bottom())
	in := Rect{0, 0, float64(c.w), float64(c.h)}
	if n := len(c.clip); n > 0 {
		in = in.Intersect(c.clip[n-1])
	}
	x0, y0 = max(x0, int(math.Floor(in.X))), max(y0, int(math.Floor(in.Y)))
	x1, y1 = min(x1, int(math.Ceil(in.Right()))), min(y1, int(math.Ceil(in.Bottom())))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			fn(x, y, &c.pix[y*c.w+x])
		}
	}
}
func (c *pixCanvas) FillRect(r Rect, col Color) {
	c.fills++
	col = c.dim(col)
	v := 0xff000000 | uint32(col.R)<<16 | uint32(col.G)<<8 | uint32(col.B)
	c.each(r, func(_, _ int, p *uint32) { *p = mixPixel(*p, v, (uint32(col.A)*257+128)>>8) })
}
func (c *pixCanvas) FillRoundRect(r Rect, _ float64, col Color) { c.FillRect(r, col) }
func (c *pixCanvas) StrokeRoundRect(r Rect, _, w float64, col Color) {
	c.FillRect(Rect{r.X, r.Y, r.W, w}, col)
	c.FillRect(Rect{r.X, r.Bottom() - w, r.W, w}, col)
}
func (c *pixCanvas) Text(f Font, col Color, x, y float64, s string) {
	c.TextSpaced(f, col, x, y, s, 0)
}
func (c *pixCanvas) TextSpaced(f Font, col Color, x, y float64, s string, _ float64) {
	m := c.MeasureText(f, s)
	if col = c.dim(col); col.A < 255 {
		at := clampInt(int(y+m.H/2), 0, c.h-1)*c.w + clampInt(int(x), 0, c.w-1)
		v := mixPixel(c.pix[at], 0xff000000|uint32(col.R)<<16|uint32(col.G)<<8|uint32(col.B), (uint32(col.A)*257+128)>>8)
		c.each(Rect{x, y, m.W, m.H}, func(_, _ int, p *uint32) { *p = v })
		return
	}
	c.FillRect(Rect{x, y, m.W, m.H}, col)
}
func (c *pixCanvas) DrawImage(r Rect, im *Image, _ bool) {
	c.each(r, func(x, y int, p *uint32) {
		i := (y%im.H*im.W + x%im.W) * 4
		*p = 0xff000000 | uint32(im.Pix[i])<<16 | uint32(im.Pix[i+1])<<8 | uint32(im.Pix[i+2])
	})
}

// slab is a one-color control that counts its layouts and paints.
type slab struct {
	Node
	col             Color
	layouts, paints int
	slow            func()
}

func (s *slab) Measure(*Ctx, Size) Size { return Size{s.FixedW, s.FixedH} }
func (s *slab) Event(*Ctx, *Event) bool { return false }
func (s *slab) Layout(_ *Ctx, r Rect)   { s.Bounds = r; s.layouts++ }
func (s *slab) Paint(_ *Ctx, c Canvas) {
	s.paints++
	if s.slow != nil {
		s.slow()
	}
	c.FillRect(s.Bounds, s.col)
}

func TestAnAnimationMovesPicturesInsteadOfDrawingAgain(t *testing.T) {
	saved := Motion
	defer func() { Motion = saved }()
	Motion = &MotionPolicy{Setting: "auto"}
	at := time.Unix(1000, 0)
	h := &motionHost{host: host{c: &rec{}}}
	u := NewUI(Light, h, &Fixed{Node: Node{FixedW: 10, FixedH: 10}})
	u.Resize(Size{400, 100})
	c := newPixCanvas(400, 100)
	u.Frame(c, true)
	page := c.pix[50*400+10]

	// Drawing the drawer takes longer than its whole animation.
	red := &slab{col: Color{200, 0, 0, 255}, slow: func() { at = at.Add(300 * time.Millisecond) }}
	u.Open(&Overlay{Widget: red, Motion: MotionDrawer, Modal: true, Place: func(*Ctx, Rect) Rect { return Rect{300, 0, 100, 100} }})
	tr := u.Overlays()[0].enter
	tr.now = func() time.Time { return at }
	tr.start = at
	step := func(d time.Duration, changed bool) uint32 {
		at = at.Add(d)
		q := h.queued
		h.queued = nil
		for _, f := range q {
			f()
		}
		u.Frame(c, changed)
		return c.pix[50*400+350]
	}
	u.Frame(c, true)
	if got := c.pix[50*400+390]; got == page || got == 0xffc80000 {
		t.Fatalf("the first frame shows a first step, got %08x on %08x", got, page)
	}
	paints, layouts := red.paints, red.layouts
	seen := map[uint32]bool{}
	for i := 0; i < 10; i++ {
		seen[step(16*time.Millisecond, i == 4)] = true
	}
	if len(seen) < 7 {
		t.Fatalf("the drawer must come in steps, saw %d", len(seen))
	}
	if red.paints != paints || red.layouts != layouts {
		t.Fatalf("a slow window draws nothing again before the end: %d paints, %d layouts more", red.paints-paints, red.layouts-layouts)
	}
	step(30*time.Millisecond, false)
	if got := step(0, false); !tr.done || got != 0xffc80000 || u.still != nil {
		t.Fatalf("the end shows the drawer itself: %08x done=%v", got, tr.done)
	}
	if red.Bounds.X != 300 {
		t.Fatalf("drawer at %v", red.Bounds.X)
	}
	if len(Motion.runs) != 1 || Motion.runs[0] {
		t.Fatalf("making the first picture is no stutter: %v", Motion.runs)
	}
}

// A drawer opens over the picture on screen: of the page only what changed
// with the click is drawn, and a hint over it goes.
func TestAPanelOpensOverThePictureOnScreen(t *testing.T) {
	saved := Motion
	defer func() { Motion = saved }()
	Motion = &MotionPolicy{Setting: "on"}
	for _, hint := range []string{"", "What this does"} {
		h := &motionHost{host: host{c: &rec{}}}
		page := &slab{col: Color{0, 90, 0, 255}, Node: Node{FixedW: 400, FixedH: 100}}
		u := NewUI(Light, h, page)
		u.Resize(Size{400, 100})
		c := newPixCanvas(400, 100)
		u.tooltip = hint
		u.Frame(c, true)
		if hint == "" {
			page.col = Color{0, 0, 90, 255} // changes with the same click
		}
		u.Open(&Overlay{Widget: &slab{col: Color{200, 0, 0, 255}}, Motion: MotionDrawer, Modal: true, Place: func(*Ctx, Rect) Rect { return Rect{300, 0, 100, 100} }})
		tr := u.Overlays()[0].enter
		at := tr.start
		tr.now = func() time.Time { return at }
		c.fills = 0
		u.Frame(c, true)
		if c.fills > 12 {
			t.Fatalf("%d rectangles drawn for a drawer over the page", c.fills)
		}
		at = at.Add(300 * time.Millisecond)
		for _, f := range h.queued {
			f()
		}
		u.Frame(c, false)
		// The end is the whole window drawn, as without animations.
		plain := newPixCanvas(400, 100)
		u.Frame(plain, true)
		for i := range plain.pix {
			if c.pix[i] != plain.pix[i] {
				t.Fatalf("the end differs at %d: %08x, %08x", i, c.pix[i], plain.pix[i])
			}
		}
	}
}

func TestADrawerSlidesInBetweenItsPictures(t *testing.T) {
	tr := &Transition{Kind: MotionDrawer}
	at := time.Unix(1000, 0)
	tr.start, tr.now = at, func() time.Time { return at.Add(20 * time.Millisecond) }
	const w = 200
	s := &stills{t: tr, w: w, h: 1, without: make([]uint32, w), with: make([]uint32, w), at: Rect{100, 0, 100, 1}}
	for x := 0; x < w; x++ {
		s.without[x], s.with[x] = 0xffffffff, 0xffffffff
		if x >= 100 {
			s.with[x] = 0xff000000
		}
	}
	pix := make([]uint32, w)
	s.mix(pix, 1)
	dx := int(tr.Offset().X + 0.5)
	if dx < 2 || pix[100+dx-1] != 0xffffffff || pix[100+dx] == 0xffffffff {
		t.Fatalf("the drawer's edge stands %d px from its place: %08x %08x", dx, pix[100+dx-1], pix[100+dx])
	}
}

func TestARoundingErrorShowsNoScrollBar(t *testing.T) {
	x := &NewUI(Light, &host{c: &rec{}}, &Fixed{}).Ctx
	s := NewScroll(&Fixed{Node: Node{FixedW: 50, FixedH: 420.0000001}})
	s.Layout(x, Rect{0, 0, 100, 420})
	if !s.thumb().Empty() {
		t.Fatal("a bar over nothing to scroll")
	}
	s.Layout(x, Rect{0, 0, 100, 400})
	if s.thumb().Empty() {
		t.Fatal("no bar over hidden content")
	}
}
