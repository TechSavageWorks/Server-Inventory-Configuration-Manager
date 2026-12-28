package htmlview

import (
	"math"
	"sort"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// frame is where a box is painted: what shows, the scrolling area sticky
// boxes hold to, and the box they stay inside.
type frame struct {
	clip, view, limit ui.Rect
	round             *corners
}

// corners is a scrolling or cut-off box with round corners: what it holds is
// cut to them.
type corners struct {
	r              ui.Rect
	tl, tr, br, bl float64
}

// outline is the box's edge as a polygon.
func (k corners) outline() []ui.Point {
	var out []ui.Point
	arc := func(x, y, rad, from float64) {
		if rad <= 0 {
			out = append(out, ui.Point{X: x, Y: y})
			return
		}
		for i := 0; i <= 8; i++ {
			a := (from + float64(i)/8) * math.Pi / 2
			out = append(out, ui.Point{X: x + rad*math.Cos(a), Y: y + rad*math.Sin(a)})
		}
	}
	r := k.r
	arc(r.X+k.tl, r.Y+k.tl, k.tl, 2)
	arc(r.Right()-k.tr, r.Y+k.tr, k.tr, 3)
	arc(r.Right()-k.br, r.Bottom()-k.br, k.br, 0)
	arc(r.X+k.bl, r.Bottom()-k.bl, k.bl, 1)
	return out
}

// touches reports whether r reaches into a corner.
func (k corners) touches(r ui.Rect) bool {
	b := k.r
	left, right, top, bottom := r.X < b.X+math.Max(k.tl, k.bl), r.Right() > b.Right()-math.Max(k.tr, k.br), r.Y < b.Y+math.Max(k.tl, k.tr), r.Bottom() > b.Bottom()-math.Max(k.bl, k.br)
	return (left || right) && (top || bottom)
}

// cut keeps the part of a convex polygon inside r.
func cut(pts []ui.Point, r ui.Rect) []ui.Point {
	in := [4]func(ui.Point) float64{
		func(p ui.Point) float64 { return p.X - r.X }, func(p ui.Point) float64 { return r.Right() - p.X },
		func(p ui.Point) float64 { return p.Y - r.Y }, func(p ui.Point) float64 { return r.Bottom() - p.Y }}
	for _, d := range in {
		var out []ui.Point
		for i, b := range pts {
			a := pts[(i+len(pts)-1)%len(pts)]
			da, db := d(a), d(b)
			if da*db < 0 {
				t := da / (da - db)
				out = append(out, ui.Point{X: a.X + (b.X-a.X)*t, Y: a.Y + (b.Y-a.Y)*t})
			}
			if db >= 0 {
				out = append(out, b)
			}
		}
		pts = out
	}
	return pts
}

// flat fills a box with square corners, cut to the round box round it.
func (p *painter) flat(r ui.Rect, col ui.Color) {
	if p.round == nil || !p.round.touches(r) {
		p.c.FillRect(r, col)
		return
	}
	if pts := cut(p.round.outline(), r); len(pts) > 2 {
		p.c.FillPath([][]ui.Point{pts}, col)
	}
}

// hit is a painted place the pointer can be over.
type hit struct {
	r    ui.Rect
	e    *Elem
	box  *Box
	text *item
	f    frag
}

// bar is a painted scroll bar.
type bar struct {
	b            *Box
	down         bool
	track, thumb ui.Rect
	most         float64
}

type later struct {
	b      *Box
	px, py float64
	fr     frame
}

type painter struct {
	x    *ui.Ctx
	c    ui.Canvas
	v    *View
	hits []hit
	bars []bar
	sel  [2]spot
	// round is the round box what is painted now is cut to.
	round *corners
}

func (p *painter) paintRoot(b *Box, r ui.Rect) {
	fr := frame{clip: r, view: r, limit: r}
	p.c.PushClip(r)
	bg := b.st.Bg
	if bg.A == 0 {
		// The body's background covers the page.
		for _, k := range b.kids {
			if k.e != nil && k.e.Tag == "body" {
				bg = k.st.Bg
			}
		}
	}
	if bg.A == 0 {
		bg = ui.Hex("#fff")
	}
	p.c.FillRect(r, bg)
	p.context(b, r.X, r.Y, fr)
	p.c.PopClip()
}

// context paints a box and all it holds, with the placed boxes over the
// rest in their order.
func (p *painter) context(b *Box, px, py float64, fr frame) {
	var on []later
	p.box(b, px, py, fr, &on)
	p.over(on)
}

func (p *painter) over(on []later) {
	sort.SliceStable(on, func(i, j int) bool { return on[i].b.st.Z < on[j].b.st.Z })
	for _, l := range on {
		p.c.PushClip(l.fr.clip)
		p.context(l.b, l.px, l.py, l.fr)
		p.c.PopClip()
	}
}

func placed(b *Box) bool {
	return b.kind != kInline && b.st.Position != "static"
}

func (p *painter) kid(k *Box, x, y float64, fr frame, on *[]later) {
	if placed(k) {
		*on = append(*on, later{k, x, y, fr})
		return
	}
	p.box(k, x, y, fr, on)
}

// at is where a box shows, once it holds to its scrolling area.
func (b *Box) at(px, py float64, fr frame) (x, y float64) {
	x, y = px+b.x, py+b.y
	if b.kind == kInline {
		return
	}
	switch b.st.Position {
	case "sticky":
		if !b.st.Top.isAuto() {
			y = math.Max(y, math.Min(fr.view.Y+b.st.Top.of(fr.view.H), fr.limit.Bottom()-b.h))
		}
		if !b.st.Left.isAuto() {
			x = math.Max(x, math.Min(fr.view.X+b.st.Left.of(fr.view.W), fr.limit.Right()-b.w))
		}
	case "relative":
		if !b.st.Top.isAuto() {
			y += b.st.Top.of(0)
		} else if !b.st.Bottom.isAuto() {
			y -= b.st.Bottom.of(0)
		}
		if !b.st.Left.isAuto() {
			x += b.st.Left.of(0)
		} else if !b.st.Right.isAuto() {
			x -= b.st.Right.of(0)
		}
	}
	if t := b.st.Turn; strings.HasPrefix(t, "translate") {
		var v []float64
		for _, f := range splitTop(t[strings.IndexByte(t, '(')+1:len(t)-1], ',') {
			n, _ := strconv.ParseFloat(strings.TrimSuffix(f, "px"), 64)
			if strings.HasSuffix(f, "%") {
				n, _ = strconv.ParseFloat(strings.TrimSuffix(f, "%"), 64)
				n *= b.h / 100
			}
			v = append(v, n)
		}
		if strings.HasPrefix(t, "translatey") && len(v) > 0 {
			y += v[0]
		} else if len(v) > 0 {
			x += v[0]
			if len(v) > 1 {
				y += v[1]
			}
		}
	}
	return
}

func (p *painter) box(b *Box, px, py float64, fr frame, on *[]later) {
	x, y := b.at(px, py, fr)
	r := ui.Rect{X: x, Y: y, W: b.w, H: b.h}
	reach := ui.Rect{X: x - 24, Y: y - 24, W: math.Max(b.w, b.extW) + 48, H: math.Max(b.h, b.extH) + 48}
	if b.scrolls() {
		reach = r.Inset(ui.Uniform(-24))
	}
	if !b.stickyY && (reach.Bottom() < fr.clip.Y || reach.Y > fr.clip.Bottom()) || !b.stickyX && (reach.Right() < fr.clip.X || reach.X > fr.clip.Right()) {
		return
	}
	if b.kind == kInline {
		p.lines(b, x, y, fr, on)
		return
	}
	paint := func() { p.whole(b, x, y, r, fr, on) }
	if b.st.Opacity < 1 {
		ui.WithOpacity(p.c, b.st.Opacity, paint)
		return
	}
	paint()
}

func (p *painter) whole(b *Box, x, y float64, r ui.Rect, fr frame, on *[]later) {
	p.round = fr.round
	if b.st.Visible {
		st := b.st
		if st.Shadow != "" && st.Collapse && (b.kind == kRow || b.kind == kRowGroup || st.Display == "table-cell") {
			// The cells of a table with joined borders have no shadow.
			bare := *st
			bare.Shadow = ""
			st = &bare
		}
		p.decorate(st, r, true, true)
		if b.e != nil || b.host != nil {
			e := b.e
			if e == nil {
				e = b.host
			}
			p.hits = append(p.hits, hit{r: r.Intersect(fr.clip), e: e, box: b})
		}
	}
	switch b.kind {
	case kSVG:
		p.svg(b, r)
		return
	case kImage:
		p.image(b, r)
		return
	case kField:
		p.field(b, r, fr)
		return
	}
	if b.marker != "" && b.st.Visible {
		p.bullet(b, x, y)
	}
	in := fr
	if b.kind != kRow && b.kind != kRowGroup {
		in.limit = r.Inset(ui.Insets{Top: b.bor.T, Right: b.bor.R, Bottom: b.bor.B, Left: b.bor.L})
	}
	ox, oy := x, y+b.dy
	if b.scrolls() {
		view := r.Inset(ui.Insets{Top: b.bor.T, Right: b.bor.R, Bottom: b.bor.B, Left: b.bor.L})
		whole := view
		if b.barY {
			view.W -= barW
		}
		if b.barX {
			view.H -= barW
		}
		in.clip = view.Intersect(fr.clip)
		in.view = view
		if tl, tr, br, bl := b.st.radii(r); tl+tr+br+bl > 0 {
			less := func(v, a, b float64) float64 { return math.Max(0, v-math.Max(a, b)) }
			in.round = &corners{whole, less(tl, b.bor.T, b.bor.L), less(tr, b.bor.T, b.bor.R), less(br, b.bor.B, b.bor.R), less(bl, b.bor.B, b.bor.L)}
		}
		if in.clip.Empty() {
			return
		}
		if b.e != nil {
			ox, oy = ox-b.e.scrollX, oy-b.e.scrollY
		}
		in.limit = ui.Rect{X: ox, Y: oy, W: math.Max(b.extW, b.w), H: math.Max(b.extH, b.h)}
		var inner []later
		p.c.PushClip(in.clip)
		p.kids(b, ox, oy, in, &inner)
		p.over(inner)
		p.c.PopClip()
		p.scrollBars(b, view, whole)
		return
	}
	p.kids(b, ox, oy, in, on)
}

func (p *painter) kids(b *Box, x, y float64, fr frame, on *[]later) {
	for _, k := range b.kids {
		p.kid(k, x, y, fr, on)
	}
	for _, k := range b.abs {
		*on = append(*on, later{k, x, y - b.dy, fr})
	}
}

func (p *painter) scrollBars(b *Box, view, whole ui.Rect) {
	if b.e == nil {
		return
	}
	draw := func(down bool, track ui.Rect, size, most, off float64) {
		p.c.FillRect(track, ui.Hex("#fafafa"))
		long := track.H
		if !down {
			long = track.W
		}
		n := math.Max(20, long*long/size)
		at := 0.0
		if most > 0 {
			at = (long - n) * off / most
		}
		th := ui.Rect{X: track.X + 4, Y: track.Y + at + 2, W: track.W - 8, H: n - 4}
		if !down {
			th = ui.Rect{X: track.X + at + 2, Y: track.Y + 4, W: n - 4, H: track.H - 8}
		}
		if most > 0 {
			hot := p.v.drag != nil && p.v.drag.b.e == b.e && p.v.drag.down == down || track.Contains(p.x.Pointer()) && p.x.Hovered(p.v)
			t := ui.Light
			p.c.FillRoundRect(th, 3.5, t.ScrollThumb(hot))
		}
		p.bars = append(p.bars, bar{b: b, down: down, track: track, thumb: th, most: most})
	}
	mx, my := b.most()
	if b.barY {
		draw(true, ui.Rect{X: view.Right(), Y: view.Y, W: barW, H: view.H}, view.H+my, my, b.e.scrollY)
	}
	if b.barX {
		draw(false, ui.Rect{X: view.X, Y: view.Bottom(), W: view.W, H: barW}, view.W+mx, mx, b.e.scrollX)
	}
	if b.barX && b.barY {
		p.c.FillRect(ui.Rect{X: view.Right(), Y: view.Bottom(), W: barW, H: barW}, ui.Hex("#fafafa"))
	}
}

// most is how far a box can scroll.
func (b *Box) most() (x, y float64) {
	w, h := b.w-b.bor.w(), b.h-b.bor.h()
	if b.barY {
		w -= barW
	}
	if b.barX {
		h -= barW
	}
	return math.Max(0, math.Round(b.extW-b.bor.L-w)), math.Max(0, math.Round(b.extH-b.bor.T-h))
}

func (p *painter) bullet(b *Box, x, y float64) {
	base := b.baseline()
	if base == 0 {
		return
	}
	f := b.st.Font
	top := y + base - ascent(f)*f.Size - ui.LineHeight(f)/2
	if b.marker == "•" || b.marker == "◦" {
		d := f.Size * .36
		r := ui.Rect{X: x - f.Size*.6 - d, Y: y + base - f.Size*.36 - d/2, W: d, H: d}
		if b.marker == "•" {
			p.c.FillRoundRect(r, d/2, b.st.Color)
		} else {
			p.c.StrokeRoundRect(r, d/2, 1, b.st.Color)
		}
		return
	}
	w := p.c.MeasureText(f, b.marker).W
	p.c.Text(f, b.st.Color, x-w-f.Size*.3, top, b.marker)
}

func (p *painter) lines(b *Box, x, y float64, fr frame, on *[]later) {
	i := sort.Search(len(b.lines), func(i int) bool { return y+b.lines[i].y+b.lines[i].h > fr.clip.Y-24 })
	for ; i < len(b.lines); i++ {
		ln := &b.lines[i]
		if y+ln.y > fr.clip.Bottom()+24 {
			break
		}
		for j := range ln.frags {
			f := &ln.frags[j]
			st := f.it.style()
			r := ui.Rect{X: x + f.x, Y: y + f.y, W: f.w, H: f.h}
			switch {
			case f.open:
				if st.Visible {
					p.decorate(st, r, f.first, f.last)
				}
				p.hits = append(p.hits, hit{r: r.Intersect(fr.clip), e: f.it.e})
			case f.h == -1:
			case f.it.kind == iBox:
				p.kid(f.it.box, x, y, fr, on)
			case f.it.kind == iText && f.text != "":
				r.H = ui.LineHeight(st.Font)
				if r.X > fr.clip.Right() || r.Right() < fr.clip.X || !st.Visible {
					continue
				}
				p.text(f, st, r, ui.Rect{X: r.X, Y: y + ln.y, W: f.w, H: ln.h})
				p.hits = append(p.hits, hit{r: ui.Rect{X: r.X, Y: y + ln.y, W: f.w, H: ln.h}.Intersect(fr.clip), e: f.it.elem(), text: f.it, f: *f, box: b})
				p.hits[len(p.hits)-1].f.x = r.X
			}
		}
	}
}

// elem is the element text belongs to.
func (it *item) elem() *Elem {
	if it.e != nil && it.e.Tag == "" {
		return it.e.Parent
	}
	return it.e
}

func (it *item) style() *Style { return it.st }

func (p *painter) text(f *frag, st *Style, r, row ui.Rect) {
	if lo, hi, ok := p.picked(f); ok {
		a := p.c.MeasureText(st.Font, f.it.text[f.from:lo]).W + st.Spacing*float64(lo-f.from)
		w := p.c.MeasureText(st.Font, f.it.text[f.from:hi]).W + st.Spacing*float64(hi-f.from)
		if hi == f.to {
			w = math.Max(w, f.w)
		}
		p.c.FillRect(ui.Rect{X: r.X + a, Y: row.Y, W: w - a, H: row.H}, ui.Mix(ui.Light.Accent, 0.35, ui.Transparent))
	}
	text := f.text
	if strings.HasPrefix(st.Turn, "rotate(90") {
		// A tree's arrow turned to point down.
		text = strings.NewReplacer("▶", "▼", "▸", "▾", "›", "⌄").Replace(text)
	}
	col := st.Color
	if st.Spacing != 0 {
		ui.TextSpaced(p.c, st.Font, col, r.X, r.Y, text, st.Spacing)
	} else {
		p.c.Text(st.Font, col, r.X, r.Y, text)
	}
	mid := r.Y + r.H/2
	if st.Under {
		p.c.FillRect(ui.Rect{X: r.X, Y: math.Round(mid + ascent(st.Font)*st.Font.Size + st.Font.Size*.12), W: f.w, H: math.Max(1, math.Round(st.Font.Size/14))}, col)
	}
	if st.Strike {
		p.c.FillRect(ui.Rect{X: r.X, Y: math.Round(mid + st.Font.Size*.12), W: f.w, H: 1}, col)
	}
}

// --- backgrounds, borders and shadows ---

func (st *Style) radii(r ui.Rect) (tl, tr, br, bl float64) {
	most := math.Min(r.W, r.H)
	v := [4]float64{}
	k := 1.0
	for i, l := range st.Radius {
		v[i] = l.of(most)
	}
	for _, s := range [][3]float64{{v[0], v[1], r.W}, {v[2], v[3], r.W}, {v[0], v[3], r.H}, {v[1], v[2], r.H}} {
		if s[0]+s[1] > s[2] && s[2] > 0 {
			k = math.Min(k, s[2]/(s[0]+s[1]))
		}
	}
	return v[0] * k, v[1] * k, v[2] * k, v[3] * k
}

// decorate paints a box's shadow, background, border and outline. first and
// last say whether an inline element's left and right edges are here.
func (p *painter) decorate(st *Style, r ui.Rect, first, last bool) {
	c := p.c
	// Boxes start and end on whole pixels, so that neighbors meet.
	x0, y0 := math.Round(r.X), math.Round(r.Y)
	r = ui.Rect{X: x0, Y: y0, W: math.Round(r.Right()) - x0, H: math.Round(r.Bottom()) - y0}
	bor := st.Border
	if !first {
		bor.L = 0
	}
	if !last {
		bor.R = 0
	}
	tl, tr, br, bl := st.radii(r)
	even := tl == tr && tr == br && br == bl
	if st.Shadow != "" {
		p.shadow(st, r, tl, false)
	}
	bg := st.Bg
	if st.Bright != 1 {
		bg = bg.Brightness(st.Bright)
	}
	fill := func(r ui.Rect, tl, tr, br, bl float64, col ui.Color) {
		switch {
		case col.A == 0 || r.Empty():
		case tl+tr+br+bl == 0:
			p.flat(r, col)
		case tl == tr && tr == br && br == bl:
			c.FillRoundRect(r, tl, col)
		default:
			ui.FillStops(c, r, tl, tr, br, bl, 0, []ui.GradientStop{{Color: col}})
		}
	}
	turned := strings.HasPrefix(st.Turn, "rotate(")
	b4 := [4]float64{bor.T, bor.R, bor.B, bor.L}
	any := false
	same, solid := true, true
	for i := range b4 {
		if b4[i] > 0 && st.BC[i].A > 0 {
			any = true
		}
		same = same && b4[i] == b4[0] && st.BC[i] == st.BC[0]
		solid = solid && (st.BS[i] == "solid" || b4[i] == 0)
	}
	if turned || any && (r.W <= bor.w()+0.01 || r.H <= bor.h()+0.01) {
		p.pointed(st, r, b4)
		return
	}
	switch {
	case !any:
		fill(r, tl, tr, br, bl, bg)
	case same && even:
		fill(r, tl, tr, br, bl, bg)
		if st.BS[0] == "dashed" || st.BS[0] == "dotted" {
			p.dashes(r, tl, b4[0], st.BC[0], st.BS[0] == "dotted")
		} else {
			c.StrokeRoundRect(r, tl, b4[0], st.BC[0])
		}
	case tl+tr+br+bl == 0 || !solid:
		fill(r, 0, 0, 0, 0, bg)
		p.edges(r, b4, st)
	default:
		// Borders of several widths or colors round a corner: each side's
		// own color, with the inside over them.
		in := r.Inset(ui.Insets{Top: bor.T, Right: bor.R, Bottom: bor.B, Left: bor.L})
		if bg.A < 255 {
			fill(r, tl, tr, br, bl, bg)
			p.edges(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H}, b4, st)
			break
		}
		for _, i := range []int{0, 2, 1, 3} {
			if b4[i] == 0 {
				continue
			}
			strip := [4]ui.Rect{{X: r.X, Y: r.Y, W: r.W, H: r.H / 2}, {X: r.X + r.W/2, Y: r.Y, W: r.W / 2, H: r.H}, {X: r.X, Y: r.Y + r.H/2, W: r.W, H: r.H / 2}, {X: r.X, Y: r.Y, W: b4[3] + 3, H: r.H}}[i]
			if i == 1 {
				strip = ui.Rect{X: r.Right() - b4[1] - 3, Y: r.Y, W: b4[1] + 3, H: r.H}
			}
			c.PushClip(strip)
			fill(r, tl, tr, br, bl, st.BC[i])
			c.PopClip()
		}
		less := func(v float64, a, b float64) float64 { return math.Max(0, v-math.Max(a, b)) }
		fill(in, less(tl, bor.T, bor.L), less(tr, bor.T, bor.R), less(br, bor.B, bor.R), less(bl, bor.B, bor.L), bg)
	}
	if st.BgImage != "" {
		p.gradients(st, r.Inset(ui.Insets{Top: bor.T, Right: bor.R, Bottom: bor.B, Left: bor.L}), tl)
	}
	if st.Shadow != "" {
		p.shadow(st, r, tl, true)
	}
	if st.Outline > 0 && st.OutlineColor.A > 0 {
		g := st.Outline + st.OutlineOff
		c.StrokeRoundRect(r.Inset(ui.Uniform(-g)), math.Max(0, tl+g*boolF(tl > 0)), st.Outline, st.OutlineColor)
	}
}

func (p *painter) edges(r ui.Rect, w [4]float64, st *Style) {
	sides := [4]ui.Rect{{X: r.X, Y: r.Y, W: r.W, H: w[0]}, {X: r.Right() - w[1], Y: r.Y, W: w[1], H: r.H}, {X: r.X, Y: r.Bottom() - w[2], W: r.W, H: w[2]}, {X: r.X, Y: r.Y, W: w[3], H: r.H}}
	for i, s := range sides {
		if w[i] == 0 || st.BC[i].A == 0 {
			continue
		}
		if st.BS[i] == "dashed" || st.BS[i] == "dotted" {
			step := math.Max(3, w[i]*3)
			if st.BS[i] == "dotted" {
				step = math.Max(1, w[i])
			}
			for at := 0.0; i%2 == 0 && at < s.W || i%2 == 1 && at < s.H; at += 2 * step {
				if i%2 == 0 {
					p.c.FillRect(ui.Rect{X: s.X + at, Y: s.Y, W: math.Min(step, s.W-at), H: s.H}, st.BC[i])
				} else {
					p.c.FillRect(ui.Rect{X: s.X, Y: s.Y + at, W: s.W, H: math.Min(step, s.H-at)}, st.BC[i])
				}
			}
			continue
		}
		p.c.FillRect(s, st.BC[i])
	}
}

// dashes draws a dashed border round a box with round corners.
func (p *painter) dashes(r ui.Rect, rad, w float64, col ui.Color, dots bool) {
	step := math.Max(3, w*3)
	if dots {
		step = math.Max(1, w)
	}
	m := r.Inset(ui.Uniform(w / 2))
	rad = math.Max(0, rad-w/2)
	for at := m.X + rad; at < m.Right()-rad; at += 2 * step {
		e := math.Min(at+step, m.Right()-rad)
		p.c.Line(ui.Point{X: at, Y: m.Y}, ui.Point{X: e, Y: m.Y}, w, col)
		p.c.Line(ui.Point{X: at, Y: m.Bottom()}, ui.Point{X: e, Y: m.Bottom()}, w, col)
	}
	for at := m.Y + rad; at < m.Bottom()-rad; at += 2 * step {
		e := math.Min(at+step, m.Bottom()-rad)
		p.c.Line(ui.Point{X: m.X, Y: at}, ui.Point{X: m.X, Y: e}, w, col)
		p.c.Line(ui.Point{X: m.Right(), Y: at}, ui.Point{X: m.Right(), Y: e}, w, col)
	}
	if rad > 0 {
		for i, k := range [4]ui.Point{{X: m.X + rad, Y: m.Y + rad}, {X: m.Right() - rad, Y: m.Y + rad}, {X: m.Right() - rad, Y: m.Bottom() - rad}, {X: m.X + rad, Y: m.Bottom() - rad}} {
			n := math.Max(1, math.Round(rad*math.Pi/2/(2*step)))
			for j := 0.0; j < n; j++ {
				var arc []ui.Point
				for s := 0.0; s <= 3; s++ {
					a := math.Pi + float64(i)*math.Pi/2 + (j+0.25+s/6)/n*math.Pi/2
					arc = append(arc, ui.Point{X: k.X + rad*math.Cos(a), Y: k.Y + rad*math.Sin(a)})
				}
				p.c.StrokePath([][]ui.Point{arc}, w, col)
			}
		}
	}
}

// pointed draws a box made only of borders, or turned: the small arrows.
func (p *painter) pointed(st *Style, r ui.Rect, w [4]float64) {
	in := ui.Rect{X: r.X + w[3], Y: r.Y + w[0], W: math.Max(0, r.W-w[1]-w[3]), H: math.Max(0, r.H-w[0]-w[2])}
	sin, cos := 0.0, 1.0
	if strings.HasPrefix(st.Turn, "rotate(") {
		a := strings.TrimSuffix(strings.Trim(st.Turn[7:], "()"), "deg")
		deg, _ := strconv.ParseFloat(a, 64)
		sin, cos = math.Sincos(deg * math.Pi / 180)
	}
	mx, my := r.X+r.W/2, r.Y+r.H/2
	turn := func(ps ...ui.Point) [][]ui.Point {
		for i, q := range ps {
			dx, dy := q.X-mx, q.Y-my
			ps[i] = ui.Point{X: mx + dx*cos - dy*sin, Y: my + dx*sin + dy*cos}
		}
		return [][]ui.Point{ps}
	}
	o := [4]ui.Point{{X: r.X, Y: r.Y}, {X: r.Right(), Y: r.Y}, {X: r.Right(), Y: r.Bottom()}, {X: r.X, Y: r.Bottom()}}
	n := [4]ui.Point{{X: in.X, Y: in.Y}, {X: in.Right(), Y: in.Y}, {X: in.Right(), Y: in.Bottom()}, {X: in.X, Y: in.Bottom()}}
	if st.Bg.A > 0 {
		p.c.FillPath(turn(o[0], o[1], o[2], o[3]), st.Bg)
	}
	for i := range w {
		if w[i] > 0 && st.BC[i].A > 0 {
			j := (i + 1) % 4
			p.c.FillPath(turn(o[i], o[j], n[j], n[i]), st.BC[i])
		}
	}
}

func (p *painter) shadow(st *Style, r ui.Rect, rad float64, inset bool) {
	a := applier{s: p.v.Doc.sheet, st: st}
	for _, one := range splitTop(st.Shadow, ',') {
		var v []float64
		col, in := st.Color, false
		for _, f := range fieldsTop(one) {
			if strings.EqualFold(f, "inset") {
				in = true
			} else if l, ok := a.length(f); ok && !l.isAuto() {
				v = append(v, l.Px)
			} else if c, ok := a.color(f); ok {
				col = c
			}
		}
		for len(v) < 4 {
			v = append(v, 0)
		}
		if in != inset || col.A == 0 {
			continue
		}
		if in {
			if v[2] == 0 {
				p.crescent(st, r, v[0], v[1], col)
			}
			continue
		}
		o := r.Offset(v[0], 0).Inset(ui.Uniform(-v[3]))
		if v[2] == 0 {
			p.c.FillRoundRect(o.Offset(0, v[1]), rad+v[3]*boolF(rad > 0), col)
			continue
		}
		ui.BoxShadow(p.c, o, rad, v[1], v[2], col)
	}
}

// crescent fills the strip an inset shadow without blur leaves along one
// side: the box less the same box moved by the shadow's offset.
func (p *painter) crescent(st *Style, r ui.Rect, dx, dy float64, col ui.Color) {
	tl, tr, br, bl := st.radii(r)
	rad := math.Max(math.Max(tl, tr), math.Max(br, bl))
	strip := r
	switch {
	case dx > 0:
		strip.W = dx + rad
	case dx < 0:
		strip.X, strip.W = r.Right()+dx-rad, rad-dx
	case dy > 0:
		strip.H = dy + rad
	case dy < 0:
		strip.Y, strip.H = r.Bottom()+dy-rad, rad-dy
	default:
		return
	}
	k := corners{r, tl, tr, br, bl}
	box := cut(k.outline(), strip)
	k.r = r.Offset(dx, dy)
	hole := cut(k.outline(), strip)
	for i, j := 0, len(hole)-1; i < j; i, j = i+1, j-1 {
		hole[i], hole[j] = hole[j], hole[i]
	}
	p.c.FillPath([][]ui.Point{box, hole}, col)
}

// gradients paints background-image, the last layer first.
func (p *painter) gradients(st *Style, r ui.Rect, rad float64) {
	layers := splitTop(st.BgImage, ',')
	a := applier{s: p.v.Doc.sheet, st: st}
	for i := len(layers) - 1; i >= 0; i-- {
		v := layers[i]
		open := strings.IndexByte(v, '(')
		if open < 0 {
			continue
		}
		kind, args := strings.ToLower(v[:open]), splitTop(v[open+1:len(v)-1], ',')
		deg := 180.0
		var stops []ui.GradientStop
		set := []bool{}
		for j, s := range args {
			f := fieldsTop(s)
			col, ok := a.color(f[0])
			if !ok {
				if j == 0 && strings.HasSuffix(f[0], "deg") {
					deg, _ = strconv.ParseFloat(strings.TrimSuffix(f[0], "deg"), 64)
				} else if j == 0 && f[0] == "to" && len(f) > 1 {
					deg = map[string]float64{"top": 0, "right": 90, "bottom": 180, "left": 270}[f[1]]
				}
				continue
			}
			g := ui.GradientStop{Color: col}
			has := false
			if len(f) > 1 {
				if l, ok := a.length(f[1]); ok {
					g.At, has = l.Pct/100, true
				}
			}
			stops, set = append(stops, g), append(set, has)
		}
		if len(stops) == 0 {
			continue
		}
		n := len(stops)
		if !set[n-1] {
			stops[n-1].At = 1
		}
		for j := 1; j < n; j++ {
			if !set[j] && j < n-1 {
				stops[j].At = float64(j) / float64(n-1)
			}
			stops[j].At = math.Max(stops[j].At, stops[j-1].At)
		}
		switch kind {
		case "linear-gradient":
			ui.FillStops(p.c, r, rad, rad, rad, rad, deg, stops)
		case "radial-gradient":
			// A disc of the first color, as the health ring uses it.
			at := stops[0].At
			if n > 1 {
				at = (stops[0].At + stops[1].At) / 2
			}
			d := math.Min(r.W, r.H) * at
			p.c.FillRoundRect(ui.Rect{X: r.X + (r.W-d)/2, Y: r.Y + (r.H-d)/2, W: d, H: d}, d/2, stops[0].Color)
		case "conic-gradient":
			p.pie(r, stops)
		}
	}
}

// pie draws a conic gradient of flat parts round a circle.
func (p *painter) pie(r ui.Rect, stops []ui.GradientStop) {
	mx, my, rad := r.X+r.W/2, r.Y+r.H/2, math.Min(r.W, r.H)/2
	p.c.FillRoundRect(ui.Rect{X: mx - rad, Y: my - rad, W: 2 * rad, H: 2 * rad}, rad, stops[len(stops)-1].Color)
	from := 0.0
	for i, s := range stops[:len(stops)-1] {
		to := s.At
		if stops[i+1].Color == s.Color {
			to = stops[i+1].At
		}
		if to <= from {
			continue
		}
		if to >= 1 {
			p.c.FillRoundRect(ui.Rect{X: mx - rad, Y: my - rad, W: 2 * rad, H: 2 * rad}, rad, s.Color)
			return
		}
		poly := []ui.Point{{X: mx, Y: my}}
		n := math.Ceil((to-from)*96) + 1
		for k := 0.0; k <= n; k++ {
			sin, cos := math.Sincos(2 * math.Pi * (from + (to-from)*k/n))
			poly = append(poly, ui.Point{X: mx + rad*sin, Y: my - rad*cos})
		}
		p.c.FillPath([][]ui.Point{poly}, s.Color)
		from = to
	}
}
