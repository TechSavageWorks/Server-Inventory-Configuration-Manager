//go:build windows

package win32

import (
	"math"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"unsafe"

	"serverinventory/src/app/nativeui"
)

type fontKey struct {
	f     nativeui.Font
	scale float64
}

type gdiFont struct {
	h      uintptr
	height int32
	// big is the same face at designEm pixels: its advances are the font's
	// own (unhinted) widths, which Chrome lays text out with. adv caches
	// them per UTF-16 unit, in device pixels at this font's size; a unit
	// the face has no glyph for is noGlyph.
	big uintptr
	adv map[uint16]float64
	px  float64 // device pixels per design unit
	// hint caches the hinted whole-pixel advances of h, the widths GDI
	// draws each glyph's ink for.
	hint map[uint16]int32
}

// designEm is the pixel size of the measuring font: the em of Segoe UI and
// Consolas, so GDI's widths are the fonts' design units.
const designEm = 2048

const noGlyph = -1

// canvas draws into a 32-bit top-down DIB: GDI+ for shapes, GDI for text.
// Coordinates arrive in DIPs and are multiplied by scale.
type canvas struct {
	scale float64
	dc    uintptr // memory DC holding the DIB (or a measuring DC)
	g     uintptr // GDI+ graphics on dc while painting, 0 otherwise
	bits  unsafe.Pointer
	w, h  int32
	clips []rect
	fonts map[fontKey]*gdiFont
	alpha []float64 // PushOpacity stack; the top is the product
	crisp bool      // antialiasing is off (smooth)
	// hear notes the text drawn while a screen reader is there.
	hear *nativeui.Hearing
	deaf bool
	// sizes are the texts measured: a layout asks for the same ones again.
	sizes map[sizeKey]nativeui.Size
	// inks and under are for light text (textink_windows.go).
	inks  map[nativeui.Color]*[256]uint8
	under []uint32
}

type sizeKey struct {
	f nativeui.Font
	s string
}

// Deaf implements nativeui.Retained.
func (c *canvas) Deaf(on bool) { c.deaf = on }

// Hearing is what listens to the text drawn (nil: nobody).
func (c *canvas) Hearing() *nativeui.Hearing { return c.hear }

// note tells hear of a text about to be drawn.
func (c *canvas) note(f nativeui.Font, x, y float64, s string, spacing float64) {
	m := c.MeasureText(f, s)
	r := nativeui.Rect{X: x, Y: y, W: m.W + spacing*float64(len([]rune(s))), H: m.H}
	seen := r
	if n := len(c.clips); n > 0 {
		k := c.clips[n-1]
		seen = r.Intersect(nativeui.Rect{X: float64(k.Left) / c.scale, Y: float64(k.Top) / c.scale, W: float64(k.Right-k.Left) / c.scale, H: float64(k.Bottom-k.Top) / c.scale})
	}
	c.hear.Text(s, r, seen)
}

// Pixels implements nativeui.Pixeled.
func (c *canvas) Pixels() ([]uint32, int, int, float64) {
	if c.g != 0 {
		call(pGdipFlush, c.g, 1) // FlushIntentionSync
	}
	call(pGdiFlush)
	return unsafe.Slice((*uint32)(c.bits), int(c.w)*int(c.h)), int(c.w), int(c.h), c.scale
}

// PushOpacity and PopOpacity implement nativeui.Layered.
func (c *canvas) PushOpacity(a float64) {
	top := 1.0
	if n := len(c.alpha); n > 0 {
		top = c.alpha[n-1]
	}
	c.alpha = append(c.alpha, top*math.Max(0, math.Min(1, a)))
}

func (c *canvas) PopOpacity() {
	if n := len(c.alpha); n > 0 {
		c.alpha = c.alpha[:n-1]
	}
}

// fade applies the opacity stack to a color.
func (c *canvas) fade(col nativeui.Color) nativeui.Color {
	if n := len(c.alpha); n > 0 && c.alpha[n-1] < 1 {
		col.A = uint8(math.Round(float64(col.A) * c.alpha[n-1]))
	}
	return col
}

func newCanvas(scale float64) *canvas {
	return &canvas{scale: scale, fonts: map[fontKey]*gdiFont{}}
}

func (c *canvas) setScale(s float64) {
	if s == c.scale {
		return
	}
	c.scale = s
	c.dropFonts()
}

func (c *canvas) dropFonts() {
	c.sizes = nil
	for k, f := range c.fonts {
		call(pDeleteObject, f.h)
		if f.big != 0 {
			call(pDeleteObject, f.big)
		}
		delete(c.fonts, k)
	}
}

func argbRaw(col nativeui.Color) uintptr {
	return uintptr(uint32(col.A)<<24 | uint32(col.R)<<16 | uint32(col.G)<<8 | uint32(col.B))
}

func (c *canvas) d(v float64) float64 { return v * c.scale }

// begin starts GDI+ drawing on the canvas's DC.
func (c *canvas) begin() {
	call(pGdipCreateFromHDC, c.dc, uintptr(unsafe.Pointer(&c.g)))
	call(pGdipSetSmoothingMode, c.g, smoothingAntiAlias)
	c.crisp = false
	call(pGdipSetPixelOffsetMode, c.g, pixelOffsetHalf)
	c.clips = c.clips[:0]
	c.alpha = c.alpha[:0]
}

// smooth switches GDI+ antialiasing on for curves and lines, or off for
// rectangles already snapped to device pixels. Antialiased rectangle fills
// cost most of a repaint on Server 2025 (about 65% of a drawer frame) and
// draw the same pixels as plain ones once the edges are on whole pixels.
func (c *canvas) smooth(on bool) {
	if c.crisp == !on {
		return
	}
	c.crisp = !on
	mode := uintptr(smoothingAntiAlias)
	if !on {
		mode = smoothingNone
	}
	call(pGdipSetSmoothingMode, c.g, mode)
}

func (c *canvas) end() {
	if c.g != 0 {
		call(pGdipDeleteGraphics, c.g)
		c.g = 0
	}
}

func (c *canvas) brush(col nativeui.Color, fn func(b uintptr)) {
	var b uintptr
	if call(pGdipCreateSolidFill, argbRaw(c.fade(col)), uintptr(unsafe.Pointer(&b))) != 0 || b == 0 {
		return
	}
	fn(b)
	call(pGdipDeleteBrush, b)
}

func (c *canvas) FillRect(r nativeui.Rect, col nativeui.Color) {
	if c.g == 0 || col.A == 0 || r.Empty() {
		return
	}
	// Snap to device pixels so edges stay crisp, as the browser does for boxes.
	x0, y0 := math.Round(c.d(r.X)), math.Round(c.d(r.Y))
	x1, y1 := math.Round(c.d(r.Right())), math.Round(c.d(r.Bottom()))
	if x1 <= x0 {
		x1 = x0 + 1
	}
	if y1 <= y0 {
		y1 = y0 + 1
	}
	c.brush(col, func(b uintptr) {
		c.smooth(false)
		call(pGdipFillRectangle, c.g, b, f32(x0), f32(y0), f32(x1-x0), f32(y1-y0))
	})
}

// roundPath builds a rounded rectangle path in device pixels.
func (c *canvas) roundPath(x, y, w, h, rad float64) uintptr {
	var p uintptr
	if call(pGdipCreatePath, 1, uintptr(unsafe.Pointer(&p))) != 0 {
		return 0
	}
	rad = math.Min(rad, math.Min(w, h)/2)
	if rad <= 0.5 {
		pts := []pointF{{float32(x), float32(y)}, {float32(x + w), float32(y)}, {float32(x + w), float32(y + h)}, {float32(x), float32(y + h)}}
		call(pGdipAddPathLine2, p, uintptr(unsafe.Pointer(&pts[0])), 4)
	} else {
		d := rad * 2
		call(pGdipAddPathArc, p, f32(x), f32(y), f32(d), f32(d), f32(180), f32(90))
		call(pGdipAddPathArc, p, f32(x+w-d), f32(y), f32(d), f32(d), f32(270), f32(90))
		call(pGdipAddPathArc, p, f32(x+w-d), f32(y+h-d), f32(d), f32(d), f32(0), f32(90))
		call(pGdipAddPathArc, p, f32(x), f32(y+h-d), f32(d), f32(d), f32(90), f32(90))
	}
	call(pGdipClosePathFigure, p)
	return p
}

func (c *canvas) FillRoundRect(r nativeui.Rect, rad float64, col nativeui.Color) {
	if c.g == 0 || col.A == 0 || r.Empty() {
		return
	}
	if rad <= 0 {
		c.FillRect(r, col)
		return
	}
	x, y := math.Round(c.d(r.X)), math.Round(c.d(r.Y))
	p := c.roundPath(x, y, math.Round(c.d(r.Right()))-x, math.Round(c.d(r.Bottom()))-y, c.d(rad))
	if p == 0 {
		return
	}
	c.brush(col, func(b uintptr) { c.smooth(true); call(pGdipFillPath, c.g, b, p) })
	call(pGdipDeletePath, p)
}

func (c *canvas) pen(col nativeui.Color, w float64, round bool, fn func(p uintptr)) {
	var p uintptr
	if call(pGdipCreatePen1, argbRaw(c.fade(col)), f32(w), unitPixel, uintptr(unsafe.Pointer(&p))) != 0 || p == 0 {
		return
	}
	if round {
		call(pGdipSetPenLineCap197819, p, lineCapRound, lineCapRound, 0)
		call(pGdipSetPenLineJoin, p, lineJoinRound)
	}
	fn(p)
	call(pGdipDeletePen, p)
}

func (c *canvas) StrokeRoundRect(r nativeui.Rect, rad, w float64, col nativeui.Color) {
	if c.g == 0 || col.A == 0 || r.Empty() || w <= 0 {
		return
	}
	dw := math.Max(1, math.Round(c.d(w)))
	x, y := math.Round(c.d(r.X)), math.Round(c.d(r.Y))
	rw, rh := math.Round(c.d(r.Right()))-x, math.Round(c.d(r.Bottom()))-y
	if rad <= 0 {
		// Four filled edges: exact pixels, no antialiased seams.
		c.brush(col, func(b uintptr) {
			c.smooth(false)
			call(pGdipFillRectangle, c.g, b, f32(x), f32(y), f32(rw), f32(dw))
			call(pGdipFillRectangle, c.g, b, f32(x), f32(y+rh-dw), f32(rw), f32(dw))
			call(pGdipFillRectangle, c.g, b, f32(x), f32(y+dw), f32(dw), f32(rh-2*dw))
			call(pGdipFillRectangle, c.g, b, f32(x+rw-dw), f32(y+dw), f32(dw), f32(rh-2*dw))
		})
		return
	}
	p := c.roundPath(x+dw/2, y+dw/2, rw-dw, rh-dw, math.Max(0, c.d(rad)-dw/2))
	if p == 0 {
		return
	}
	c.pen(col, dw, false, func(pen uintptr) { c.smooth(true); call(pGdipDrawPath, c.g, pen, p) })
	call(pGdipDeletePath, p)
}

func (c *canvas) Line(a, b nativeui.Point, w float64, col nativeui.Color) {
	if a.X == b.X || a.Y == b.Y {
		// Axis-aligned lines are rectangles, so they stay sharp.
		r := nativeui.Rect{X: math.Min(a.X, b.X), Y: math.Min(a.Y, b.Y), W: math.Abs(b.X - a.X), H: math.Abs(b.Y - a.Y)}
		if r.W == 0 {
			r.X -= w / 2
			r.W = w
		} else {
			r.Y -= w / 2
			r.H = w
		}
		c.FillRect(r, col)
		return
	}
	c.StrokePath([][]nativeui.Point{{a, b}}, w, col)
}

func (c *canvas) path(lines [][]nativeui.Point, close bool) uintptr {
	var p uintptr
	if call(pGdipCreatePath, 1, uintptr(unsafe.Pointer(&p))) != 0 {
		return 0
	}
	for _, l := range lines {
		if len(l) < 2 {
			continue
		}
		pts := make([]pointF, len(l))
		for i, q := range l {
			pts[i] = pointF{float32(c.d(q.X)), float32(c.d(q.Y))}
		}
		call(pGdipStartPathFigure, p)
		call(pGdipAddPathLine2, p, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
		if close {
			call(pGdipClosePathFigure, p)
		}
	}
	return p
}

func (c *canvas) StrokePath(lines [][]nativeui.Point, w float64, col nativeui.Color) {
	if c.g == 0 || col.A == 0 || w <= 0 {
		return
	}
	p := c.path(lines, false)
	if p == 0 {
		return
	}
	c.pen(col, c.d(w), true, func(pen uintptr) { c.smooth(true); call(pGdipDrawPath, c.g, pen, p) })
	call(pGdipDeletePath, p)
}

func (c *canvas) FillPath(lines [][]nativeui.Point, col nativeui.Color) {
	if c.g == 0 || col.A == 0 {
		return
	}
	p := c.path(lines, true)
	if p == 0 {
		return
	}
	c.brush(col, func(b uintptr) { c.smooth(true); call(pGdipFillPath, c.g, b, p) })
	call(pGdipDeletePath, p)
}

func (c *canvas) font(f nativeui.Font) *gdiFont {
	k := fontKey{f, c.scale}
	if g, ok := c.fonts[k]; ok {
		return g
	}
	italic := uintptr(0)
	if f.Italic {
		italic = 1
	}
	face, weight := gdiFace(f.Family, f.Weight)
	width := int32(0)
	if st := f.WidthScale(); st != 1 && c.dc != 0 {
		// CreateFontW's nWidth is the average character width: the normal
		// font's, scaled.
		plain := f
		plain.Stretch = 0
		base := c.font(plain)
		if base.h != 0 {
			old := call(pSelectObject, c.dc, base.h)
			var tm textMetric
			call(pGetTextMetricsW, c.dc, uintptr(unsafe.Pointer(&tm)))
			call(pSelectObject, c.dc, old)
			width = int32(math.Max(1, math.Round(float64(tm.AveCharWidth)*st)))
		}
	}
	create := func(px int32, width int32, face string, weight int) uintptr {
		return call(pCreateFontW, uintptr(px), uintptr(width), 0, 0, uintptr(weight), italic, 0, 0,
			1 /* DEFAULT_CHARSET */, 0, 0, clearTypeQuality, 0, uintptr(unsafe.Pointer(u16(face))))
	}
	if face != f.Family && !c.hasFace(create(-designEm, 0, face, weight), face) {
		// A Windows without the separate weight (Segoe UI Semibold, Black):
		// the family's own regular or bold, as Chrome falls back.
		face = f.Family
		if weight >= 600 {
			weight = 700
		} else {
			weight = 400
		}
	}
	h := create(int32(-math.Round(f.Size*c.scale)), width, face, weight)
	g := &gdiFont{h: h, big: create(-designEm, 0, face, weight), px: f.Size * c.scale / designEm * f.WidthScale()}
	dc := c.dc
	if dc != 0 && h != 0 {
		old := call(pSelectObject, dc, h)
		var tm textMetric
		call(pGetTextMetricsW, dc, uintptr(unsafe.Pointer(&tm)))
		call(pSelectObject, dc, old)
		g.height = tm.Height
	}
	if g.height == 0 {
		g.height = int32(math.Round(f.Size * c.scale * 1.33))
	}
	c.fonts[k] = g
	return g
}

func (c *canvas) MeasureText(f nativeui.Font, s string) nativeui.Size {
	if len(s) > 200 {
		return c.measure(f, s)
	}
	k := sizeKey{f, s}
	m, ok := c.sizes[k]
	if !ok {
		if c.sizes == nil || len(c.sizes) > 20000 {
			c.sizes = map[sizeKey]nativeui.Size{}
		}
		if m = c.measure(f, s); c.dc != 0 {
			c.sizes[k] = m
		}
	}
	return m
}

func (c *canvas) measure(f nativeui.Font, s string) nativeui.Size {
	h := nativeui.LineHeight(f)
	if s == "" || c.dc == 0 {
		return nativeui.Size{W: 0, H: h}
	}
	g := c.font(f)
	u := syscall.StringToUTF16(s)
	u = u[:len(u)-1]
	if len(u) == 0 {
		return nativeui.Size{W: 0, H: h}
	}
	if steps, ok := c.steps(c.dc, g, u, 0); ok {
		w := int32(0)
		for _, a := range steps {
			w += a
		}
		return nativeui.Size{W: float64(w) / c.scale, H: h}
	}
	old := call(pSelectObject, c.dc, g.h)
	var sz struct{ CX, CY int32 }
	call(pGetTextExtentPoint32W, c.dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), uintptr(unsafe.Pointer(&sz)))
	call(pSelectObject, c.dc, old)
	return nativeui.Size{W: float64(sz.CX) / c.scale, H: h}
}

// gdiFace is the GDI face and weight Chrome's font matching picks for a CSS
// family and weight. DirectWrite lists Segoe UI's Light, Semilight,
// Semibold and Black as weights of one family; GDI names them as families
// of their own, and asked for "Segoe UI" at 600 it draws Bold (or a
// synthesized bold), which made every 600 label heavier and wider than the
// page's. Other families have a regular and a bold face: CSS picks bold
// above 500.
func gdiFace(family string, weight int) (string, int) {
	if weight == 0 {
		weight = nativeui.WeightNormal
	}
	if !strings.EqualFold(family, "Segoe UI") {
		if weight > 500 {
			return family, 700
		}
		return family, 400
	}
	switch {
	case weight < 350:
		return "Segoe UI Light", 300
	case weight < 400:
		return "Segoe UI Semilight", 350
	case weight < 500:
		return "Segoe UI", 400
	case weight <= 600: // Edge draws 500 in Semibold too (measured on Windows)
		return "Segoe UI Semibold", 600
	case weight <= 700:
		return "Segoe UI", 700
	default:
		return "Segoe UI Black", 900
	}
}

// hasFace reports whether GDI gave font h the face asked for (not a
// substitute), and deletes h.
func (c *canvas) hasFace(h uintptr, face string) bool {
	if h == 0 {
		return false
	}
	defer call(pDeleteObject, h)
	dc := c.dc
	if dc == 0 {
		if dc = call(pCreateCompatibleDC, 0); dc == 0 {
			return true
		}
		defer call(pDeleteDC, dc)
	}
	old := call(pSelectObject, dc, h)
	defer call(pSelectObject, dc, old)
	buf := make([]uint16, 64)
	n := call(pGetTextFaceW, dc, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	if n == 0 {
		return true
	}
	return strings.EqualFold(syscall.UTF16ToString(buf), face)
}

// advances are the device-pixel advances of u at the font's natural
// (design) widths, as Chrome lays text out, instead of GDI's hinted whole
// pixels, which made labels wider and unevenly spaced. ok is false when a
// unit has no glyph in the face (font linking draws it from another font)
// or is half of a surrogate pair: then GDI's own layout is used.
func (c *canvas) advances(dc uintptr, g *gdiFont, u []uint16) ([]float64, bool) {
	if g.big == 0 || dc == 0 {
		return nil, false
	}
	out := make([]float64, len(u))
	var missing []uint16
	for i, ch := range u {
		if ch >= 0xD800 && ch <= 0xDFFF {
			return nil, false
		}
		a, ok := g.adv[ch]
		if !ok {
			missing = append(missing, ch)
			continue
		}
		if a == noGlyph {
			return nil, false
		}
		out[i] = a
	}
	if len(missing) > 0 {
		if g.adv == nil {
			g.adv = map[uint16]float64{}
		}
		old := call(pSelectObject, dc, g.big)
		idx := make([]uint16, len(missing))
		call(pGetGlyphIndicesW, dc, uintptr(unsafe.Pointer(&missing[0])), uintptr(len(missing)), uintptr(unsafe.Pointer(&idx[0])), 1 /* GGI_MARK_NONEXISTING_GLYPHS */)
		for i, ch := range missing {
			if idx[i] == 0xFFFF {
				g.adv[ch] = noGlyph
				continue
			}
			var w int32
			if call(pGetCharWidth32W, dc, uintptr(ch), uintptr(ch), uintptr(unsafe.Pointer(&w))) == 0 {
				g.adv[ch] = noGlyph
				continue
			}
			g.adv[ch] = float64(w) * g.px
		}
		call(pSelectObject, dc, old)
		return c.advances(dc, g, u)
	}
	return out, true
}

// hinted is the whole-pixel advance GDI gives ch in the drawing font.
func (c *canvas) hinted(dc uintptr, g *gdiFont, ch uint16) int32 {
	if w, ok := g.hint[ch]; ok {
		return w
	}
	if g.hint == nil {
		g.hint = map[uint16]int32{}
	}
	old := call(pSelectObject, dc, g.h)
	var w int32
	call(pGetCharWidth32W, dc, uintptr(ch), uintptr(ch), uintptr(unsafe.Pointer(&w)))
	call(pSelectObject, dc, old)
	g.hint[ch] = w
	return w
}

// steps are the device-pixel advances text is drawn and measured with.
// Glyph positions rounded from the natural (unhinted) widths alone put
// GDI's hinted glyphs 1 px too close or too far apart at random, which
// read as "Howfar" and "y ou" on a real screen. So each glyph starts
// from its hinted width (what its ink needs), and the line is then
// brought to the natural length the page lays out: pixels are taken
// first from the glyphs hinting widened most (never more than one each,
// never from a space), and pixels are added first to spaces (up to two
// each), then to the glyphs hinting narrowed most. A space never ends
// up narrower than its hinted width.
func (c *canvas) steps(dc uintptr, g *gdiFont, u []uint16, spacing float64) ([]int32, bool) {
	adv, ok := c.advances(dc, g, u)
	if !ok {
		return nil, false
	}
	n := len(u)
	out := make([]int32, n)
	nat := 0.0
	sum := int32(0)
	for i, ch := range u {
		h := c.hinted(dc, g, ch)
		if h <= 0 {
			h = int32(math.Round(adv[i]))
		}
		out[i] = h
		sum += h
		nat += adv[i]
	}
	sp := c.d(spacing)
	if sp != 0 {
		// Letter-spacing: the natural positions plus spacing, rounded once.
		pos, prev := 0.0, 0.0
		for i := range out {
			pos += adv[i] + sp
			r := math.Round(pos)
			out[i] = int32(math.Max(float64(out[i]-1), r-prev))
			prev += float64(out[i])
		}
		return out, true
	}
	diff := int32(math.Round(nat)) - sum
	isSpace := func(ch uint16) bool { return ch == ' ' || ch == 0xA0 }
	// Glyph order for adjusting: by how far hinting moved them.
	order := make([]int, 0, n)
	for i := range u {
		order = append(order, i)
	}
	byGap := func(sign float64) {
		sort.SliceStable(order, func(a, b int) bool {
			ga := (float64(out[order[a]]) - adv[order[a]]) * sign
			gb := (float64(out[order[b]]) - adv[order[b]]) * sign
			return ga > gb
		})
	}
	if diff < 0 {
		byGap(1)
		for _, i := range order {
			if diff == 0 {
				break
			}
			if isSpace(u[i]) || out[i] <= 1 || float64(out[i]) <= adv[i] {
				continue
			}
			out[i]--
			diff++
		}
		return out, true
	}
	for round := 0; round < 2 && diff > 0; round++ {
		for i, ch := range u {
			if diff == 0 {
				break
			}
			if isSpace(ch) {
				out[i]++
				diff--
			}
		}
	}
	if diff > 0 {
		byGap(-1)
		for _, i := range order {
			if diff == 0 {
				break
			}
			if isSpace(u[i]) {
				continue
			}
			out[i]++
			diff--
		}
	}
	return out, true
}

// pixel reads the back buffer, for blending translucent text over what is there.
func (c *canvas) pixel(x, y int32) nativeui.Color {
	if c.bits == nil || x < 0 || y < 0 || x >= c.w || y >= c.h {
		return nativeui.Color{A: 255}
	}
	v := *(*uint32)(unsafe.Add(c.bits, 4*(int(y)*int(c.w)+int(x))))
	return nativeui.Color{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}

func (c *canvas) Text(f nativeui.Font, col nativeui.Color, x, y float64, s string) {
	c.TextSpaced(f, col, x, y, s, 0)
}

// TextSpaced draws s in one ExtTextOut call with spacing px added to every
// glyph's advance (CSS letter-spacing), the positions rounded once along
// the string.
func (c *canvas) TextSpaced(f nativeui.Font, orig nativeui.Color, x, y float64, s string, spacing float64) {
	col := c.fade(orig)
	if c.g == 0 || col.A == 0 || s == "" {
		return
	}
	u := syscall.StringToUTF16(s)
	u = u[:len(u)-1]
	if len(u) == 0 {
		return
	}
	if h := c.hear; h != nil && !c.deaf {
		c.note(f, x, y, s, spacing)
		c.hear = nil // the pieces below are the same text
		defer func() { c.hear = h }()
	}
	g := c.font(f)
	if _, ok := c.advances(c.dc, g, u); spacing != 0 && !ok {
		// GDI's own layout for this string: draw it character by character.
		for _, r := range s {
			ch := string(r)
			c.TextSpaced(f, orig, x, y, ch, 0)
			x += c.MeasureText(f, ch).W + spacing
		}
		return
	}
	var hdc uintptr
	if call(pGdipGetDC, c.g, uintptr(unsafe.Pointer(&hdc))) != 0 || hdc == 0 {
		return
	}
	defer call(pGdipReleaseDC, c.g, hdc)
	saved := call(pSaveDC, hdc)
	defer call(pRestoreDC, hdc, saved)
	if n := len(c.clips); n > 0 {
		r := c.clips[n-1]
		call(pIntersectClipRect, hdc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom))
	}
	lineH := c.d(nativeui.LineHeight(f))
	dx := int32(math.Round(c.d(x)))
	dy := int32(math.Round(c.d(y) + (lineH-float64(g.height))/2))
	if col.A < 255 {
		// GDI text is opaque: mix the color with the pixel behind the text.
		col = col.Over(c.pixel(dx, dy+g.height/2))
	}
	call(pSelectObject, hdc, g.h)
	call(pSetBkMode, hdc, transparentBk)
	call(pSetTextColor, hdc, uintptr(uint32(col.R)|uint32(col.G)<<8|uint32(col.B)<<16))
	var lpDx uintptr
	if steps, ok := c.steps(hdc, g, u, spacing); ok {
		lpDx = uintptr(unsafe.Pointer(&steps[0]))
		defer runtime.KeepAlive(steps)
	}
	ink := c.inkTable(col)
	var in rect
	if ink != nil {
		// Glyphs can lean out of their width a little.
		wide := int32(math.Ceil(c.d(c.MeasureText(f, s).W + spacing*float64(len(u)))))
		in = c.behind(rect{dx - g.height/2, dy, dx + wide + g.height/2, dy + g.height})
	}
	call(pExtTextOutW, hdc, uintptr(dx), uintptr(dy), 0, 0, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)), lpDx)
	if ink != nil {
		c.thicken(in, col, ink)
	}
}

func (c *canvas) PushClip(r nativeui.Rect) {
	d := rect{int32(math.Floor(c.d(r.X))), int32(math.Floor(c.d(r.Y))), int32(math.Ceil(c.d(r.Right()))), int32(math.Ceil(c.d(r.Bottom())))}
	if n := len(c.clips); n > 0 {
		t := c.clips[n-1]
		d.Left, d.Top = max(d.Left, t.Left), max(d.Top, t.Top)
		d.Right, d.Bottom = min(d.Right, t.Right), min(d.Bottom, t.Bottom)
	}
	if d.Right < d.Left {
		d.Right = d.Left
	}
	if d.Bottom < d.Top {
		d.Bottom = d.Top
	}
	c.clips = append(c.clips, d)
	c.applyClip()
}

func (c *canvas) PopClip() {
	if n := len(c.clips); n > 0 {
		c.clips = c.clips[:n-1]
	}
	c.applyClip()
}

func (c *canvas) applyClip() {
	if c.g == 0 {
		return
	}
	n := len(c.clips)
	if n == 0 {
		call(pGdipResetClip, c.g)
		return
	}
	r := c.clips[n-1]
	call(pGdipSetClipRect, c.g, f32(float64(r.Left)), f32(float64(r.Top)), f32(float64(r.Right-r.Left)), f32(float64(r.Bottom-r.Top)), combineReplace)
}
