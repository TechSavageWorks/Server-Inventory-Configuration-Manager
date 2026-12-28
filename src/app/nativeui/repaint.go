package nativeui

import (
	"hash/maphash"
	"math"
	"math/bits"
)

// Drawing only what changed. Any news (a job's state every few seconds, a
// timer, the pointer over a row) asks for a repaint of the window, and drawing
// all of it takes over 100 ms on a server without a graphics card. So the
// window is laid out and painted into a list of drawing steps first, which
// costs little. The list is compared with the one before, and only the places
// where the two differ are drawn on the picture the window shows already.

// Retained is a Canvas whose picture stays from one repaint to the next, so a
// part of it can be drawn again.
type Retained interface {
	Canvas
	Pixeled
	Layered
	SpacedTexter
	ImageDrawer
	// Deaf stops noting text for a screen reader while steps are drawn:
	// recording them noted it.
	Deaf(on bool)
}

type stepKind uint8

const (
	stepFill stepKind = iota
	stepRound
	stepStroke
	stepLine
	stepPath
	stepArea
	stepText
	stepImage
)

// step is one drawing call with the clip and opacity it was made under.
type step struct {
	kind    stepKind
	smooth  bool
	col     Color
	r       Rect // a Line is from r.X, r.Y to r.W, r.H
	a, b    float64
	alpha   float64
	clip    Rect
	clipped bool
	lines   [][]Point
	font    Font
	text    string
	image   *Image
	bounds  Rect // everything it can touch
	hash    uint64
}

// mark is what is left of a step once it is drawn.
type mark struct {
	hash   uint64
	bounds Rect
}

// recorder is the Canvas that notes the steps.
type recorder struct {
	Retained
	steps []step
	clips []Rect
	alpha []float64
	pad   float64 // how far rounding to device pixels can reach
}

func (c *recorder) reset(real Retained) {
	for i := range c.steps {
		c.steps[i] = step{} // let the pictures and texts go
	}
	c.Retained, c.steps, c.clips, c.alpha = real, c.steps[:0], c.clips[:0], c.alpha[:0]
	_, _, _, scale := real.Pixels()
	c.pad = padAt(scale)
}

func padAt(scale float64) float64 { return math.Max(2, 2/scale) }

// Hearing lets the painters note text for a screen reader.
func (c *recorder) Hearing() *Hearing { return hearing(c.Retained) }

func (c *recorder) PushClip(r Rect) {
	if n := len(c.clips); n > 0 {
		r = r.Intersect(c.clips[n-1])
	}
	c.clips = append(c.clips, r)
}

func (c *recorder) PopClip() {
	if n := len(c.clips); n > 0 {
		c.clips = c.clips[:n-1]
	}
}

func (c *recorder) PushOpacity(a float64) {
	a = math.Max(0, math.Min(1, a))
	if n := len(c.alpha); n > 0 {
		a *= c.alpha[n-1]
	}
	c.alpha = append(c.alpha, a)
}

func (c *recorder) PopOpacity() {
	if n := len(c.alpha); n > 0 {
		c.alpha = c.alpha[:n-1]
	}
}

func (c *recorder) FillRect(r Rect, col Color) { c.add(step{kind: stepFill, r: r, col: col}, r) }
func (c *recorder) FillRoundRect(r Rect, rad float64, col Color) {
	c.add(step{kind: stepRound, r: r, a: rad, col: col}, r)
}
func (c *recorder) StrokeRoundRect(r Rect, rad, w float64, col Color) {
	c.add(step{kind: stepStroke, r: r, a: rad, b: w, col: col}, r)
}
func (c *recorder) Line(a, b Point, w float64, col Color) {
	c.add(step{kind: stepLine, r: Rect{a.X, a.Y, b.X, b.Y}, a: w, col: col}, around([][]Point{{a, b}}, w))
}
func (c *recorder) StrokePath(l [][]Point, w float64, col Color) {
	c.add(step{kind: stepPath, lines: l, a: w, col: col}, around(l, w))
}
func (c *recorder) FillPath(l [][]Point, col Color) {
	c.add(step{kind: stepArea, lines: l, col: col}, around(l, 0))
}
func (c *recorder) Text(f Font, col Color, x, y float64, s string) { c.TextSpaced(f, col, x, y, s, 0) }
func (c *recorder) TextSpaced(f Font, col Color, x, y float64, s string, spacing float64) {
	if s == "" {
		return
	}
	m := c.MeasureText(f, s)
	box := Rect{x, y, m.W + math.Max(0, spacing)*float64(len(s)), m.H}
	if h := c.Hearing(); h != nil {
		seen := box
		if n := len(c.clips); n > 0 {
			seen = box.Intersect(c.clips[n-1])
		}
		h.Text(s, box, seen)
	}
	// Slanted and wide letters reach out of their line box.
	out := math.Ceil(f.Size / 2)
	c.add(step{kind: stepText, font: f, text: s, r: box, a: spacing, col: col}, Rect{box.X - out, box.Y - out, box.W + 2*out, box.H + 2*out})
}
func (c *recorder) DrawImage(r Rect, im *Image, smooth bool) {
	c.add(step{kind: stepImage, r: r, image: im, smooth: smooth}, r)
}

// around is the box of lines drawn w wide.
func around(l [][]Point, w float64) Rect {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, line := range l {
		for _, p := range line {
			x0, y0, x1, y1 = math.Min(x0, p.X), math.Min(y0, p.Y), math.Max(x1, p.X), math.Max(y1, p.Y)
		}
	}
	if x1 < x0 {
		return Rect{}
	}
	return Rect{x0 - w, y0 - w, x1 - x0 + 2*w, y1 - y0 + 2*w}
}

// add notes a step that draws inside box; one outside the clip draws nothing.
func (c *recorder) add(s step, box Rect) {
	if s.col.A == 0 && s.kind != stepImage {
		return
	}
	s.alpha = 1
	if n := len(c.alpha); n > 0 {
		if s.alpha = c.alpha[n-1]; s.alpha == 0 {
			return
		}
	}
	// Edges go to whole device pixels, one at most.
	s.bounds = box.grown(c.pad)
	if n := len(c.clips); n > 0 {
		s.clip, s.clipped = c.clips[n-1], true
		if s.clip.W <= 0 || s.clip.H <= 0 {
			return
		}
		s.bounds = s.bounds.Intersect(s.clip.grown(c.pad / 2))
		if s.bounds.W <= 0 || s.bounds.H <= 0 {
			return
		}
	}
	s.hash = s.sum()
	c.steps = append(c.steps, s)
}

var stepSeed = maphash.MakeSeed()

func (s *step) sum() uint64 {
	h := uint64(s.kind) + 1
	mix := func(v uint64) { h = bits.RotateLeft64(h^v, 29) * 0x9e3779b97f4a7c15 }
	num := func(v ...float64) {
		for _, f := range v {
			mix(math.Float64bits(f))
		}
	}
	mix(uint64(s.col.R) | uint64(s.col.G)<<8 | uint64(s.col.B)<<16 | uint64(s.col.A)<<24)
	num(s.r.X, s.r.Y, s.r.W, s.r.H, s.a, s.b, s.alpha)
	if s.clipped {
		num(s.clip.X, s.clip.Y, s.clip.W, s.clip.H)
	}
	for _, l := range s.lines {
		mix(uint64(len(l)))
		for _, p := range l {
			num(p.X, p.Y)
		}
	}
	if s.kind == stepText {
		mix(maphash.String(stepSeed, s.text))
		mix(maphash.String(stepSeed, s.font.Family))
		num(s.font.Size, s.font.Stretch)
		mix(uint64(s.font.Weight))
		if s.font.Italic {
			mix(1)
		}
	}
	if s.kind == stepImage {
		// A console writes into the picture it has, so what it holds counts.
		mix(uint64(s.image.W)<<32 | uint64(s.image.H))
		mix(maphash.Bytes(stepSeed, s.image.Pix))
		if s.smooth {
			mix(1)
		}
	}
	return h ^ h>>31
}

// draw makes the step on c, inside part.
func (s *step) draw(c Retained, part Rect) {
	if s.clipped {
		part = part.Intersect(s.clip)
	}
	if part.W <= 0 || part.H <= 0 {
		return
	}
	c.PushClip(part)
	defer c.PopClip()
	if s.alpha < 1 {
		c.PushOpacity(s.alpha)
		defer c.PopOpacity()
	}
	switch s.kind {
	case stepFill:
		c.FillRect(s.r, s.col)
	case stepRound:
		c.FillRoundRect(s.r, s.a, s.col)
	case stepStroke:
		c.StrokeRoundRect(s.r, s.a, s.b, s.col)
	case stepLine:
		c.Line(Point{s.r.X, s.r.Y}, Point{s.r.W, s.r.H}, s.a, s.col)
	case stepPath:
		c.StrokePath(s.lines, s.a, s.col)
	case stepArea:
		c.FillPath(s.lines, s.col)
	case stepText:
		c.TextSpaced(s.font, s.col, s.r.X, s.r.Y, s.text, s.a)
	case stepImage:
		c.DrawImage(s.r, s.image, s.smooth)
	}
}

// seeThrough says that the step's color depends on what lies under its start:
// translucent text is mixed with that one pixel.
func (s *step) seeThrough() bool { return s.kind == stepText && (s.col.A < 255 || s.alpha < 1) }

// needs is where see-through text looks and draws. Clipped text can look at a
// pixel outside its clip.
func (s *step) needs() Rect {
	return s.bounds.Union(Rect{s.r.X - 2, s.r.Y + s.r.H/2 - 2, 4, 4})
}

// changedParts are the places where the picture made of old differs from the
// one of steps. The steps left out are the same and come in the same order in
// both, so every other place looks the same.
func changedParts(old []mark, steps []step) []Rect {
	var parts []Rect
	i, j, n, m := 0, 0, len(old), len(steps)
	for n > 0 && m > 0 && old[n-1].hash == steps[m-1].hash {
		n, m = n-1, m-1
	}
	places := map[uint64][]int{} // where each step of old stands
	if i < n && j < m {
		for k := i; k < n; k++ {
			places[old[k].hash] = append(places[old[k].hash], k)
		}
	}
	for i < n && j < m {
		if old[i].hash == steps[j].hash {
			i, j = i+1, j+1
			continue
		}
		// The nearest place where both go on alike.
		best, bi, bj := math.MaxInt, n, m
		for k := j; k < m && k-j < best; k++ {
			for _, at := range places[steps[k].hash] {
				if at >= i {
					if d := at - i + k - j; d < best {
						best, bi, bj = d, at, k
					}
					break
				}
			}
		}
		for ; i < bi; i++ {
			parts = append(parts, old[i].bounds)
		}
		for ; j < bj; j++ {
			parts = append(parts, steps[j].bounds)
		}
	}
	for ; i < n; i++ {
		parts = append(parts, old[i].bounds)
	}
	for ; j < m; j++ {
		parts = append(parts, steps[j].bounds)
	}
	return joined(parts)
}

func area(r Rect) float64 { return math.Max(0, r.W) * math.Max(0, r.H) }

// joined puts parts together that touch or lie close, for a few drawings of
// their own instead of many.
func joined(parts []Rect) []Rect {
	const most = 6
	var out []Rect
	for _, p := range parts {
		if p.W <= 0 || p.H <= 0 {
			continue
		}
		for again := true; again; {
			again = false
			for k, o := range out {
				if u := o.Union(p); area(u) <= area(o)+area(p)+4000 {
					out = append(out[:k], out[k+1:]...)
					p, again = u, true
					break
				}
			}
		}
		out = append(out, p)
		if len(out) > most {
			// The two whose union adds least become one.
			bi, bj, best := 0, 1, math.Inf(1)
			for a := range out {
				for b := a + 1; b < len(out); b++ {
					if v := area(out[a].Union(out[b])) - area(out[a]) - area(out[b]); v < best {
						bi, bj, best = a, b, v
					}
				}
			}
			u := out[bi].Union(out[bj])
			out = append(out[:bj], out[bj+1:]...)
			out[bi] = u
		}
	}
	return out
}

// repaint draws the parts of steps on c's picture and returns the parts as
// they were drawn.
func repaint(c Retained, steps []step, parts []Rect, win Rect) []Rect {
	c.Deaf(true)
	defer c.Deaf(false)
	_, _, _, scale := c.Pixels()
	var out []Rect
	for _, p := range parts {
		for grown := true; grown; {
			grown = false
			for i := range steps {
				s := &steps[i]
				if !s.seeThrough() || !meets(s.needs(), p) {
					continue
				}
				if all := s.needs().Intersect(win); all.W > 0 && all.H > 0 && !holds(p, all) {
					p, grown = p.Union(all), true
				}
			}
		}
		// On whole device pixels, so its edge cuts nothing in two.
		x0, y0 := math.Floor(p.X*scale), math.Floor(p.Y*scale)
		x1, y1 := math.Ceil(p.Right()*scale), math.Ceil(p.Bottom()*scale)
		p = Rect{x0 / scale, y0 / scale, (x1 - x0) / scale, (y1 - y0) / scale}.Intersect(win)
		if p.W <= 0 || p.H <= 0 {
			continue
		}
		near := p.grown(padAt(scale))
		for i := range steps {
			if meets(steps[i].bounds, near) {
				steps[i].draw(c, p)
			}
		}
		out = append(out, p)
	}
	return out
}

func (r Rect) grown(by float64) Rect { return Rect{r.X - by, r.Y - by, r.W + 2*by, r.H + 2*by} }

func meets(a, b Rect) bool {
	return a.X < b.Right() && b.X < a.Right() && a.Y < b.Bottom() && b.Y < a.Bottom()
}

func holds(a, b Rect) bool {
	return b.X >= a.X && b.Y >= a.Y && b.Right() <= a.Right()+1e-6 && b.Bottom() <= a.Bottom()+1e-6
}

func marksOf(into []mark, steps []step) []mark {
	for i := range steps {
		into = append(into, mark{steps[i].hash, steps[i].bounds})
	}
	return into
}

// base is a whole picture and what it was made of.
type base struct {
	pix   []uint32 // a copy, nil for the canvas's own
	marks []mark
}

// follows says that steps only add to what old drew.
func follows(old []mark, steps []step) bool {
	if len(old) == 0 || len(steps) < len(old) {
		return false
	}
	for i := range old {
		if old[i].hash != steps[i].hash {
			return false
		}
	}
	return true
}

func areaOf(parts []Rect) (sum float64) {
	for _, p := range parts {
		sum += area(p)
	}
	return sum
}

// bring makes c's picture, drawn from u.marks, the one of the recorded steps,
// and returns the parts that changed.
func (u *UI) bring(c Retained) []Rect {
	win := Rect{0, 0, u.size.W, u.size.H}
	pix, _, _, _ := c.Pixels()
	steps := u.notes.steps
	var out []Rect
	switch {
	case u.marks == nil:
		u.under = base{}
		out = repaint(c, steps, []Rect{win}, win)
	case follows(u.marks, steps):
		// Something opened over the picture: only that is drawn.
		more := steps[len(u.marks):]
		var parts []Rect
		for i := range more {
			parts = append(parts, more[i].bounds.Intersect(win))
		}
		parts = joined(parts)
		if len(more) > 0 && areaOf(parts) > area(win)/4 {
			// Closing it shows this picture again.
			u.under.pix = append(u.under.pix[:0], pix...)
			u.under.marks = append(u.under.marks[:0], u.marks...)
		}
		c.Deaf(true)
		for i := range more {
			more[i].draw(c, win)
		}
		c.Deaf(false)
		out = parts
	default:
		parts := changedParts(u.marks, steps)
		if areaOf(parts) > area(win)/4 && len(u.under.pix) == len(pix) && len(pix) > 0 {
			if back := changedParts(u.under.marks, steps); areaOf(back) < areaOf(parts) {
				copy(pix, u.under.pix)
				repaint(c, steps, back, win)
				u.under = base{}
				out = []Rect{win}
				break
			}
		}
		out = repaint(c, steps, parts, win)
	}
	c.Pixels() // finishes drawing
	u.marks = marksOf(u.marks[:0], steps)
	return out
}

// note paints the window into u.notes.
func (u *UI) note(c Retained) {
	u.notes.reset(c)
	u.draw(&u.notes)
}

// Forget makes the next repaint draw everything: the canvas is a new one, or
// Windows changed how it draws.
func (u *UI) Forget() { u.marks, u.under, u.still = nil, base{}, nil }
