package nativeui

import (
	"math/rand"
	"testing"
	"time"
)

// scene paints random marks that change a little from frame to frame.
type scene struct {
	Node
	parts []func(Canvas)
}

func (s *scene) Measure(*Ctx, Size) Size { return Size{} }
func (s *scene) Event(*Ctx, *Event) bool { return false }
func (s *scene) Layout(_ *Ctx, r Rect)   { s.Bounds = r }
func (s *scene) Paint(_ *Ctx, c Canvas) {
	for _, f := range s.parts {
		f(c)
	}
}

func randomPart(r *rand.Rand) func(Canvas) {
	at := Rect{r.Float64()*220 - 10, r.Float64()*120 - 10, r.Float64() * 90, r.Float64() * 40}
	col := Color{uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256)), 255}
	if r.Intn(3) == 0 {
		col.A = uint8(r.Intn(256))
	}
	var draw func(Canvas)
	switch r.Intn(5) {
	case 0:
		draw = func(c Canvas) { c.FillRect(at, col) }
	case 1:
		draw = func(c Canvas) { c.StrokeRoundRect(at, 4, 1, col) }
	case 2, 3:
		text := "Copy round 1234567"[:1+r.Intn(17)]
		draw = func(c Canvas) { c.Text(Font{Size: 10 + float64(r.Intn(1)), Weight: 400}, col, at.X, at.Y, text) }
	default:
		im := &Image{W: 2, H: 2, Pix: make([]byte, 16)}
		r.Read(im.Pix)
		draw = func(c Canvas) { DrawImage(c, at, im, false) }
	}
	if r.Intn(3) == 0 {
		in, clip := draw, Rect{r.Float64() * 150, r.Float64() * 60, r.Float64() * 100, r.Float64() * 60}
		draw = func(c Canvas) { c.PushClip(clip); in(c); c.PopClip() }
	}
	if r.Intn(4) == 0 {
		in, a := draw, r.Float64()
		draw = func(c Canvas) { WithOpacity(c, a, func() { in(c) }) }
	}
	return draw
}

// Whatever changes, the picture is the one a full drawing makes, and every
// pixel that changed lies in the parts Frame names.
func TestDrawingOnlyWhatChangedGivesTheSamePicture(t *testing.T) {
	saved := Motion
	defer func() { Motion = saved }()
	Motion = &MotionPolicy{Setting: "off"}
	for seed := int64(0); seed < 300; seed++ {
		r := rand.New(rand.NewSource(seed))
		page := &scene{}
		for i := 0; i < 25; i++ {
			page.parts = append(page.parts, randomPart(r))
		}
		u := NewUI(Light, &host{c: &rec{}}, page)
		u.Resize(Size{200, 100})
		c := newPixCanvas(200, 100)
		for n := 0; n < 25; n++ {
			was := append([]uint32(nil), c.pix...)
			parts := u.Frame(c, true)
			plain := newPixCanvas(200, 100)
			full := NewUI(Light, &host{c: &rec{}}, page)
			full.Resize(Size{200, 100})
			full.overlays = u.overlays
			full.Frame(plain, true)
			for i := range plain.pix {
				x, y := i%200, i/200
				if c.pix[i] != plain.pix[i] {
					t.Fatalf("seed %d, frame %d: %d,%d is %08x, drawn in full %08x", seed, n, x, y, c.pix[i], plain.pix[i])
				}
				if c.pix[i] != was[i] {
					named := false
					for _, p := range parts {
						named = named || p.Contains(Point{float64(x) + 0.5, float64(y) + 0.5})
					}
					if !named {
						t.Fatalf("seed %d, frame %d: %d,%d changed outside %v", seed, n, x, y, parts)
					}
				}
			}
			switch k := r.Intn(len(page.parts)); r.Intn(6) {
			case 0:
				page.parts = append(page.parts[:k], page.parts[k+1:]...)
			case 1:
				page.parts = append(page.parts[:k], append([]func(Canvas){randomPart(r)}, page.parts[k:]...)...)
			case 2:
				u.Open(&Overlay{Widget: &scene{parts: []func(Canvas){randomPart(r), randomPart(r)}}, Modal: r.Intn(2) == 0, Place: func(*Ctx, Rect) Rect { return Rect{60, 20, 90, 60} }})
			case 3:
				if len(u.overlays) > 0 {
					u.CloseOverlay(u.overlays[len(u.overlays)-1])
				}
			default:
				page.parts[k] = randomPart(r)
			}
		}
	}
}

func TestNothingIsDrawnWhenNothingChanged(t *testing.T) {
	im := &Image{W: 2, H: 2, Pix: make([]byte, 16)}
	page := &scene{parts: []func(Canvas){
		func(c Canvas) { c.FillRect(Rect{0, 0, 200, 100}, Color{1, 2, 3, 255}) },
		func(c Canvas) { DrawImage(c, Rect{20, 20, 30, 30}, im, false) },
	}}
	u := NewUI(Light, &host{c: &rec{}}, page)
	u.Resize(Size{200, 100})
	c := newPixCanvas(200, 100)
	if parts := u.Frame(c, true); len(parts) != 1 || parts[0] != (Rect{0, 0, 200, 100}) {
		t.Fatalf("the first picture is a whole one: %v", parts)
	}
	c.fills = 0
	if parts := u.Frame(c, true); len(parts) != 0 || c.fills != 0 {
		t.Fatalf("drew %d rectangles in %v", c.fills, parts)
	}
	im.Pix[0] = 200 // a console writes into its picture
	if parts := u.Frame(c, true); len(parts) != 1 || parts[0].W > 40 || c.pix[20*200+20] != 0xffc80000 {
		t.Fatalf("the new picture shows in %v: %08x", parts, c.pix[20*200+20])
	}
	u.Forget()
	if parts := u.Frame(c, true); len(parts) != 1 || parts[0].W != 200 {
		t.Fatalf("after Forget all is drawn: %v", parts)
	}
}

// One long pause must not use up the whole slide.
func TestAStallDoesNotEatTheAnimation(t *testing.T) {
	h := &motionHost{host: host{c: &rec{}}}
	saved := Motion
	defer func() { Motion = saved }()
	Motion = &MotionPolicy{Setting: "on"}
	tr := StartTransition(h, MotionDrawer)
	at := tr.start
	tr.now = func() time.Time { return at }
	tr.shown()
	at = at.Add(500 * time.Millisecond)
	h.queued[0]()
	if tr.done || at.Sub(tr.start) > longestStep+firstStep {
		t.Fatalf("done %v, %v on the way", tr.done, at.Sub(tr.start))
	}
}
