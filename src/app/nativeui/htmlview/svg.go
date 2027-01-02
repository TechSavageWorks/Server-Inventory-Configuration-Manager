package htmlview

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"  // a report's logo
	_ "image/jpeg" // a report's logo
	_ "image/png"  // a report's logo
	"math"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

func num(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(s), "px"), 64)
	return v
}

// natural is the size a picture or a field has of its own.
func (l *layout) natural(b *Box) (w, h float64) {
	st := b.st
	switch b.kind {
	case kSVG:
		w, h = num(b.e.Attr["width"]), num(b.e.Attr["height"])
		vb := viewBox(b.e)
		if w == 0 && h == 0 {
			w, h = 300, 150
			if vb.W > 0 {
				h = 300 * vb.H / vb.W
			}
		} else if h == 0 {
			h = w
		}
	case kImage:
		im := b.e.picture()
		if im != nil {
			w, h = float64(im.W), float64(im.H)
		}
		k := 1.0
		if v, ok := b.setSize(st.MaxW, none, 0); ok && w*k > v && w > 0 {
			k = v / w
		}
		if v, ok := b.setSize(st.MaxH, none, 0); ok && h*k > v && h > 0 {
			k = v / h
		}
		w, h = w*k, h*k
	case kField:
		h = st.lineHeight() + b.bor.h() + b.pad.h()
		switch b.e.Tag {
		case "select":
			for _, o := range b.e.All("option") {
				w = math.Max(w, l.measure(st, collapse(o.TextContent())))
			}
			w += 22 + b.bor.w() + b.pad.w()
			return w, h
		case "textarea":
			return 180 + b.bor.w(), 3*st.lineHeight() + b.bor.h() + b.pad.h()
		}
		size := num(b.e.Attr["size"])
		if size == 0 {
			size = 20
		}
		return size*st.Font.Size*.5 + b.bor.w() + b.pad.w(), h
	}
	if v, ok := b.setSize(st.W, none, 0); ok {
		if w > 0 && st.H.isAuto() {
			h = h * v / w
		}
		w = v
	}
	if v, ok := b.setSize(st.H, none, 0); ok {
		h = v
	}
	return w, h
}

func viewBox(e *Elem) ui.Rect {
	f := strings.FieldsFunc(e.Attr["viewbox"], func(r rune) bool { return r == ' ' || r == ',' })
	if len(f) != 4 {
		return ui.Rect{}
	}
	return ui.Rect{X: num(f[0]), Y: num(f[1]), W: num(f[2]), H: num(f[3])}
}

// svg draws an inline drawing: the shapes the reports' icons are made of.
func (p *painter) svg(b *Box, r ui.Rect) {
	r = r.Inset(ui.Insets{Top: b.bor.T + b.pad.T, Right: b.bor.R + b.pad.R, Bottom: b.bor.B + b.pad.B, Left: b.bor.L + b.pad.L})
	if r.Empty() {
		return
	}
	p.shapes(b.e, viewBox(b.e), r, nil)
}

func (p *painter) shapes(e *Elem, vb, r ui.Rect, from *Style) {
	if vb.W <= 0 || vb.H <= 0 {
		vb = ui.Rect{W: r.W, H: r.H}
	}
	k := math.Min(r.W/vb.W, r.H/vb.H)
	ox, oy := r.X+(r.W-vb.W*k)/2-vb.X*k, r.Y+(r.H-vb.H*k)/2-vb.Y*k
	at := func(ls [][]ui.Point) [][]ui.Point {
		for _, l := range ls {
			for i := range l {
				l[i] = ui.Point{X: ox + l[i].X*k, Y: oy + l[i].Y*k}
			}
		}
		return ls
	}
	d := p.v.Doc
	for _, s := range e.Kids {
		if s.Tag == "" {
			continue
		}
		st := d.styleOf(s)
		if from != nil {
			// A shape shown through <use> takes the paint of where it is
			// used, unless it has its own.
			own := *from
			if _, ok := s.Attr["fill"]; ok {
				own.Fill = st.Fill
			}
			if _, ok := s.Attr["stroke"]; ok {
				own.Stroke = st.Stroke
			}
			st = &own
		}
		var ls [][]ui.Point
		n := func(key string) float64 { return num(s.Attr[key]) }
		switch s.Tag {
		case "g", "a":
			p.shapes(s, vb, r, from)
			continue
		case "use":
			id := s.Attr["href"]
			if id == "" {
				id = s.Attr["xlink:href"]
			}
			if t := d.ByID(strings.TrimPrefix(id, "#")); t != nil && t != s {
				box := viewBox(t)
				p.shapes(t, box, r, st)
			}
			continue
		case "path":
			ls, _ = ui.ParsePath(s.Attr["d"])
		case "rect":
			ls = [][]ui.Point{roundRect(n("x"), n("y"), n("width"), n("height"), n("rx"))}
		case "circle":
			ls = [][]ui.Point{oval(n("cx"), n("cy"), n("r"), n("r"))}
		case "ellipse":
			ls = [][]ui.Point{oval(n("cx"), n("cy"), n("rx"), n("ry"))}
		case "line":
			ls = [][]ui.Point{{{X: n("x1"), Y: n("y1")}, {X: n("x2"), Y: n("y2")}}}
		case "polyline", "polygon":
			f := strings.FieldsFunc(s.Attr["points"], func(r rune) bool { return r == ' ' || r == ',' })
			var l []ui.Point
			for i := 0; i+1 < len(f); i += 2 {
				l = append(l, ui.Point{X: num(f[i]), Y: num(f[i+1])})
			}
			if s.Tag == "polygon" && len(l) > 0 {
				l = append(l, l[0])
			}
			ls = [][]ui.Point{l}
		default:
			continue
		}
		ls = at(ls)
		if st.Fill.A > 0 && s.Tag != "line" {
			p.c.FillPath(ls, st.Fill)
		}
		if st.Stroke.A > 0 && st.StrokeW > 0 {
			p.c.StrokePath(ls, st.StrokeW*k, st.Stroke)
		}
	}
}

func roundRect(x, y, w, h, r float64) []ui.Point {
	if r <= 0 {
		return []ui.Point{{X: x, Y: y}, {X: x + w, Y: y}, {X: x + w, Y: y + h}, {X: x, Y: y + h}, {X: x, Y: y}}
	}
	r = math.Min(r, math.Min(w, h)/2)
	var out []ui.Point
	for i, c := range [4]ui.Point{{X: x + r, Y: y + r}, {X: x + w - r, Y: y + r}, {X: x + w - r, Y: y + h - r}, {X: x + r, Y: y + h - r}} {
		for k := 0.0; k <= 6; k++ {
			sin, cos := math.Sincos(math.Pi + float64(i)*math.Pi/2 + k*math.Pi/12)
			out = append(out, ui.Point{X: c.X + r*cos, Y: c.Y + r*sin})
		}
	}
	return append(out, out[0])
}

func oval(cx, cy, rx, ry float64) []ui.Point {
	var out []ui.Point
	for i := 0.0; i <= 32; i++ {
		sin, cos := math.Sincos(i / 32 * 2 * math.Pi)
		out = append(out, ui.Point{X: cx + rx*cos, Y: cy + ry*sin})
	}
	return out
}

// picture reads an <img>'s own data; a picture from anywhere else is never
// fetched.
func (e *Elem) picture() *ui.Image {
	if e.pic != nil || e.badPic {
		return e.pic
	}
	e.badPic = true
	src := e.Attr["src"]
	i := strings.Index(src, ";base64,")
	if !strings.HasPrefix(src, "data:image/") || i < 0 {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(src[i+8:]))
	if err != nil {
		return nil
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(raw)); err != nil || cfg.Width > 8000 || cfg.Height > 8000 {
		return nil
	}
	im, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	b := im.Bounds()
	out := ui.NewImage(b.Dx(), b.Dy())
	for y := 0; y < out.H; y++ {
		for x := 0; x < out.W; x++ {
			// Colors are already multiplied by their alpha; the rest is the
			// white a report is drawn on.
			r, g, bl, a := im.At(b.Min.X+x, b.Min.Y+y).RGBA()
			rest := 0xffff - a
			o := 4 * (y*out.W + x)
			out.Pix[o], out.Pix[o+1], out.Pix[o+2], out.Pix[o+3] = byte((bl+rest)>>8), byte((g+rest)>>8), byte((r+rest)>>8), 0xff
		}
	}
	e.pic, e.badPic = out, false
	return out
}

func (p *painter) image(b *Box, r ui.Rect) {
	in := r.Inset(ui.Insets{Top: b.bor.T + b.pad.T, Right: b.bor.R + b.pad.R, Bottom: b.bor.B + b.pad.B, Left: b.bor.L + b.pad.L})
	if im := b.e.picture(); im != nil && !in.Empty() {
		ui.DrawImage(p.c, in, im, true)
	}
}
