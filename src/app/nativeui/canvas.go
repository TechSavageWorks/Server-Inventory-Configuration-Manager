package nativeui

import "math"

// Canvas is what controls paint on. Coordinates are device-independent
// pixels; the backend applies the DPI scale. Every method must be safe to
// call with empty rectangles and strings.
type Canvas interface {
	// FillRect fills r with c (alpha blended).
	FillRect(r Rect, c Color)
	// FillRoundRect fills r with corner radius rad, antialiased.
	FillRoundRect(r Rect, rad float64, c Color)
	// StrokeRoundRect draws a border of width w just inside r, as CSS borders are.
	StrokeRoundRect(r Rect, rad, w float64, c Color)
	// Line draws a straight line of width w.
	Line(a, b Point, w float64, c Color)
	// StrokePath strokes polylines with round caps and joins, antialiased.
	StrokePath(lines [][]Point, w float64, c Color)
	// FillPath fills closed polylines (non-zero rule), antialiased.
	FillPath(lines [][]Point, c Color)
	// Text draws s with its top-left at x, y (top of the line box) with ClearType.
	Text(f Font, c Color, x, y float64, s string)
	// MeasureText returns the advance width of s and the font's line height.
	MeasureText(f Font, s string) Size
	// PushClip limits drawing to r intersected with the current clip.
	PushClip(r Rect)
	PopClip()
}

// SpacedTexter is a canvas that draws a whole string with extra space after
// every character (CSS letter-spacing) in one pass.
type SpacedTexter interface {
	TextSpaced(f Font, c Color, x, y float64, s string, spacing float64)
}

// TextSpaced draws s with spacing px after each character: in one pass
// where the canvas can, so the glyphs keep the string's own placement, else
// character by character.
func TextSpaced(c Canvas, f Font, col Color, x, y float64, s string, spacing float64) {
	if st, ok := c.(SpacedTexter); ok {
		st.TextSpaced(f, col, x, y, s, spacing)
		return
	}
	for _, r := range s {
		ch := string(r)
		c.Text(f, col, x, y, ch)
		x += c.MeasureText(f, ch).W + spacing
	}
}

// TextFits cuts s with an ellipsis so it fits in w, as text-overflow:ellipsis does.
func TextFits(c Canvas, f Font, s string, w float64) string {
	if w <= 0 || s == "" {
		return ""
	}
	s = LocalText(s)
	w += 0.01 // a width worked out from the text itself can round below it
	if c.MeasureText(f, s).W <= w {
		return s
	}
	r := []rune(s)
	lo, hi := 0, len(r)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if c.MeasureText(f, string(r[:mid])+"…").W <= w {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return ""
	}
	short := string(r[:lo]) + "…"
	hearCut(c, short, s)
	return short
}

// TextCentered draws s vertically centered in r at x.
func TextCentered(c Canvas, f Font, col Color, x float64, r Rect, s string) {
	h := c.MeasureText(f, s).H
	c.Text(f, col, x, r.Y+(r.H-h)/2, s)
}

// Layered is an optional Canvas feature: drawing between PushOpacity and
// PopOpacity is faded by a (0..1, nested pushes multiply), as CSS opacity on
// a panel (the Find window's Transparency). Each shape is faded on its own,
// so overlapping shapes inside show through one another slightly.
type Layered interface {
	PushOpacity(a float64)
	PopOpacity()
}

// WithOpacity paints fn faded by a where the canvas supports it, else as is.
func WithOpacity(c Canvas, a float64, fn func()) {
	l, ok := c.(Layered)
	if !ok || a >= 1 {
		fn()
		return
	}
	l.PushOpacity(a)
	defer l.PopOpacity()
	fn()
}

// Image is a picture held as 32-bit BGRA rows (Windows' own DIB order, so
// the window draws it without converting), W*4 bytes per row.
type Image struct {
	W, H int
	Pix  []byte
}

// NewImage makes a black w×h picture.
func NewImage(w, h int) *Image {
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	im := &Image{W: w, H: h, Pix: make([]byte, w*h*4)}
	for i := 3; i < len(im.Pix); i += 4 {
		im.Pix[i] = 0xff
	}
	return im
}

// ImageDrawer is an optional Canvas feature: DrawImage paints im scaled into
// r. smooth picks bilinear scaling; off keeps every pixel sharp (1:1 views).
type ImageDrawer interface {
	DrawImage(r Rect, im *Image, smooth bool)
}

// DrawImage paints im into r where the canvas can, else a dark placeholder
// (previews), so the layout still shows where the picture goes.
func DrawImage(c Canvas, r Rect, im *Image, smooth bool) {
	if im == nil || im.W == 0 || im.H == 0 || r.Empty() {
		return
	}
	if d, ok := c.(ImageDrawer); ok {
		d.DrawImage(r, im, smooth)
		return
	}
	c.FillRect(r, Hex("#000000"))
}

// BoxShadow draws CSS box-shadow: 0 dy blur col under r: rings from
// blur/2 inside the offset box to blur/2 outside it, each a little more
// of the color, so the shadow ramps up across the blur from either side of
// the edge and has no flat band.
func BoxShadow(c Canvas, r Rect, radius, dy, blur float64, col Color) {
	n := int(math.Max(4, math.Min(10, blur/5)))
	base := float64(col.A) / 255
	a := base / float64(n)
	solid := Color{col.R, col.G, col.B, 255}
	for i := n - 1; i >= 0; i-- {
		g := -blur/2 + blur*(float64(i)+0.5)/float64(n)
		w, h := r.W+2*g, r.H+2*g
		if w <= 0 || h <= 0 {
			continue
		}
		c.FillRoundRect(Rect{r.X - g, r.Y + dy - g, w, h}, math.Max(0, radius+g), solid.WithAlpha(a))
	}
}
