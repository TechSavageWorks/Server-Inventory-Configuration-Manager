package htmlview

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	ui "serverinventory/src/app/nativeui"
)

type boxKind byte

const (
	kBlock boxKind = iota
	kInline
	kFlex
	kGrid
	kTable
	kRowGroup
	kRow
	kColumns // column-width
	kSVG
	kImage
	kField
)

// Box is a laid out piece of the page. x and y are from the border box of
// the box that holds it, before any scrolling.
type Box struct {
	e                *Elem // nil for a box the page has no element for
	st               *Style
	host             *Elem // the element a ::before or ::after belongs to
	pseudo           string
	up               *Box
	stickyX, stickyY bool
	kind             boxKind
	kids             []*Box
	// abs are the absolutely placed boxes measured against this one, and
	// loose those that belong to a box further up.
	abs, loose []*Box

	x, y, w, h float64
	bor, pad   edges
	// dy moves the content down (a table cell's or a button's).
	dy float64
	// extW and extH are how far the content reaches, from the border box.
	extW, extH float64
	barX, barY bool
	// topM and botM are the margins, together with those of the first and
	// last child that touch them.
	topM, botM margin
	empty      bool // nothing of it takes room, so margins pass through
	base       float64
	nat        float64 // a cell's own height, before its row's
	root       bool    // starts a block of its own, whose margins stay inside

	// cache of the last layout and of the content's narrowest and widest.
	done     bool
	lw, lh   float64
	cbw      float64
	hasEnds  bool
	min, max float64

	items  []*item
	pieces []piece
	lines  []line
	marker string

	cols       []float64 // a table's column widths
	cmin, cmax []float64
	span       int
}

type margin struct{ p, n float64 }

func (m margin) with(o margin) margin { return margin{math.Max(m.p, o.p), math.Min(m.n, o.n)} }
func (m margin) v() float64           { return m.p + m.n }
func marginOf(v float64) margin {
	if v < 0 {
		return margin{0, v}
	}
	return margin{v, 0}
}

type itemKind byte

const (
	iText itemKind = iota
	iOpen
	iClose
	iBox
	iBreak
)

// item is a part of a paragraph: text, the start or end of an inline
// element, or a box that sits in the line.
type item struct {
	kind   itemKind
	e      *Elem // the text's element
	st     *Style
	text   string
	box    *Box
	ord    int
	pseudo string
}

// --- making the boxes ---

// boxOf is e's box, made again after a change. nil when it shows nothing.
func (d *Doc) boxOf(e *Elem) *Box {
	if e.box != nil {
		return e.box
	}
	st := d.styleOf(e)
	if st.Display == "none" {
		return nil
	}
	b := &Box{e: e, st: st, span: 1}
	e.box = b
	switch e.Tag {
	case "svg":
		b.kind = kSVG
		return b
	case "img":
		b.kind = kImage
		return b
	case "input", "select", "textarea":
		b.kind = kField
		d.fieldFor(e)
		return b
	}
	switch st.Display {
	case "flex", "inline-flex":
		b.kind = kFlex
	case "grid", "inline-grid":
		b.kind = kGrid
	case "table", "inline-table":
		b.kind = kTable
	case "table-row-group", "table-header-group", "table-footer-group":
		b.kind = kRowGroup
	case "table-row":
		b.kind = kRow
	default:
		if !st.ColumnW.isAuto() {
			b.kind = kColumns
		}
	}
	if n, err := strconv.Atoi(e.Attr["colspan"]); err == nil && n > 1 {
		b.span = n
	}
	if st.Display == "list-item" {
		switch st.ListStyle {
		case "", "disc":
			b.marker = "•"
		case "circle":
			b.marker = "◦"
		case "decimal":
			at, _ := e.place()
			b.marker = strconv.Itoa(at) + "."
		}
	}
	g := gather{d: d, b: b, each: b.kind != kBlock && b.kind != kColumns}
	g.element(e)
	g.flush()
	for _, k := range b.kids {
		b.loose = append(b.loose, k.loose...)
	}
	if st.Position != "static" || e.Parent == nil {
		b.abs, b.loose = b.loose, nil
		if e.Parent != nil {
			for i := 0; i < len(b.abs); i++ {
				if b.abs[i].st.Position == "fixed" {
					b.loose = append(b.loose, b.abs[i])
					b.abs = append(b.abs[:i:i], b.abs[i+1:]...)
					i--
				}
			}
		}
	}
	return b
}

// gather collects what an element holds into its box.
type gather struct {
	d    *Doc
	b    *Box
	each bool // a flex, grid or table: every child is a box of its own
	run  []*item
}

func (g *gather) flush() {
	run := g.run
	g.run = nil
	run = collapseSpace(run)
	if len(run) == 0 {
		return
	}
	seen := false
	for _, it := range run {
		if it.kind == iBox || it.kind == iBreak || it.kind == iText && (it.text != "" && (!allSpace(it.text) || keepsSpace(it.st.Space))) || it.kind == iOpen && (it.st.Pad != sides{} || it.st.Border != edges{}) {
			seen = true
		}
	}
	b := &Box{st: g.b.st, kind: kInline, items: run, root: true}
	if !seen {
		return
	}
	for _, it := range run {
		if it.box != nil {
			b.loose = append(b.loose, it.box.loose...)
		}
	}
	g.b.kids = append(g.b.kids, b)
}

func allSpace(s string) bool { return strings.TrimLeft(s, " \n\t\r\f") == "" }

func keepsSpace(ws string) bool { return ws == "pre" || ws == "pre-wrap" || ws == "break-spaces" }

func (g *gather) element(e *Elem) {
	g.pseudo(e, "before")
	if e.Tag == "summary" && g.d.styleOf(e).Display == "list-item" {
		if l := g.d.styleOf(e).ListStyle; strings.HasPrefix(l, "disclosure") {
			mark := "▸ "
			if e.Parent != nil && e.Parent.Open() {
				mark = "▾ "
			}
			g.run = append(g.run, &item{e: e, st: g.d.styleOf(e), text: mark})
		}
	}
	for _, k := range e.Kids {
		g.node(k)
	}
	g.pseudo(e, "after")
}

func (g *gather) node(k *Elem) {
	if k.Tag == "" {
		if g.each {
			if !allSpace(k.Text) {
				g.run = append(g.run, &item{e: k, st: g.d.styleOf(k.Parent), text: k.Text})
			}
			return
		}
		g.run = append(g.run, &item{e: k, st: g.d.styleOf(k.Parent), text: k.Text})
		return
	}
	st := g.d.styleOf(k)
	switch st.Display {
	case "none":
		return
	case "contents":
		g.element(k)
		return
	case "inline":
		if k.Tag == "br" {
			g.run = append(g.run, &item{kind: iBreak, e: k, st: st})
			return
		}
		if k.Tag == "wbr" {
			return
		}
		if !g.each && !g.holdsBlock(k) {
			g.run = append(g.run, &item{kind: iOpen, e: k, st: st})
			g.element(k)
			g.run = append(g.run, &item{kind: iClose, e: k, st: st})
			return
		}
	}
	b := g.d.boxOf(k)
	if b != nil {
		g.box(b)
	}
}

func (g *gather) holdsBlock(e *Elem) bool {
	for _, k := range e.Kids {
		if k.Tag != "" {
			switch d := g.d.styleOf(k).Display; d {
			case "block", "flex", "grid", "table", "list-item":
				if p := g.d.styleOf(k).Position; p != "absolute" && p != "fixed" {
					return true
				}
			}
		}
	}
	return false
}

func (g *gather) box(b *Box) {
	if b.st.Position == "absolute" || b.st.Position == "fixed" {
		b.root = true
		g.b.loose = append(g.b.loose, b)
		// What it could not place itself is placed further up too.
		g.b.loose = append(g.b.loose, b.loose...)
		b.loose = nil
		return
	}
	if g.each {
		g.flush()
		b.root = true
		g.b.kids = append(g.b.kids, b)
		return
	}
	switch b.st.Display {
	case "inline", "inline-block", "inline-flex", "inline-grid", "inline-table":
		b.root = true
		g.run = append(g.run, &item{kind: iBox, e: b.e, st: b.st, box: b})
		return
	}
	g.flush()
	b.root = b.root || b.kind != kBlock || b.st.OverX != "visible" || b.st.Display == "table-cell" || b.st.Display == "flow-root"
	g.b.kids = append(g.b.kids, b)
}

func (g *gather) pseudo(e *Elem, which string) {
	st := g.d.sheet.compute(e, g.d.styleOf(e), which)
	if st == nil || st.Content == "" || st.Content == "none" || st.Content == "normal" || st.Display == "none" {
		return
	}
	text := contentText(st.Content, e)
	if st.Display == "inline" && !g.each {
		if text != "" {
			g.run = append(g.run, &item{kind: iOpen, st: st, e: e, pseudo: which}, &item{e: e, st: st, text: text, pseudo: which}, &item{kind: iClose, st: st, e: e, pseudo: which})
		}
		return
	}
	b := &Box{st: st, host: e, pseudo: which, span: 1, root: true}
	if text != "" {
		b.kids = []*Box{{st: st, kind: kInline, root: true, host: e, pseudo: which, items: collapseSpace([]*item{{e: e, st: st, text: text, pseudo: which}})}}
	}
	g.box(b)
}

func contentText(v string, e *Elem) string {
	var b strings.Builder
	for _, f := range fieldsTop(v) {
		switch {
		case f[0] == '"' || f[0] == '\'':
			b.WriteString(unescapeCSS(strings.Trim(f, f[:1])))
		case strings.HasPrefix(f, "attr("):
			b.WriteString(e.Attr[strings.Trim(f[5:], "() ")])
		}
	}
	return b.String()
}

func unescapeCSS(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		j := i + 1
		for j < len(s) && j < i+7 && strings.IndexByte("0123456789abcdefABCDEF", s[j]) >= 0 {
			j++
		}
		if n, err := strconv.ParseInt(s[i+1:j], 16, 32); err == nil {
			b.WriteRune(rune(n))
			if j < len(s) && s[j] == ' ' {
				j++
			}
			i = j - 1
		}
	}
	return b.String()
}

// collapseSpace joins white space as white-space says.
func collapseSpace(run []*item) []*item {
	space := true // at the start of a paragraph spaces go
	var last *item
	for _, it := range run {
		switch it.kind {
		case iBox:
			space, last = false, nil
		case iBreak:
			if last != nil {
				last.text = strings.TrimRight(last.text, " ")
			}
			space, last = true, nil
		case iText:
			t := it.text
			switch it.st.Transform {
			case "uppercase":
				t = strings.ToUpper(t)
			case "lowercase":
				t = strings.ToLower(t)
			case "capitalize":
				t = strings.Title(t) //nolint:staticcheck // ASCII labels
			}
			if keepsSpace(it.st.Space) {
				it.text = strings.ReplaceAll(t, "\t", "        ")
				space, last = false, nil
				continue
			}
			var b strings.Builder
			for i := 0; i < len(t); i++ {
				c := t[i]
				if isSpace(c) {
					if c == '\n' && it.st.Space == "pre-line" {
						b.WriteByte('\n')
						space = true
					} else if !space {
						b.WriteByte(' ')
						space = true
					}
					continue
				}
				b.WriteByte(c)
				space = false
			}
			it.text = b.String()
			if it.text != "" {
				last = it
			}
		}
	}
	if last != nil {
		last.text = strings.TrimRight(last.text, " ")
	}
	return run
}

// --- lines of text ---

// piece is what a line is broken into: a word with the space after it, the
// edge of an inline element, or a box.
type piece struct {
	it       *item
	from, to int
	w, sp    float64
	brk      bool // a line may end after it
	nl       bool // and must
}

func (l *layout) measure(st *Style, s string) float64 {
	if s == "" {
		return 0
	}
	w := l.x.Measure(st.Font, s).W
	if st.Spacing != 0 {
		w += st.Spacing * float64(utf8.RuneCountInString(s))
	}
	return w
}

func (l *layout) cut(b *Box) {
	if b.pieces != nil {
		return
	}
	out := make([]piece, 0, len(b.items))
	for _, it := range b.items {
		wraps := it.st.Space != "nowrap" && it.st.Space != "pre"
		switch it.kind {
		case iOpen:
			out = append(out, piece{it: it, w: it.st.Margin.L.of(0) + it.st.Border.L + it.st.Pad.L.of(0)})
		case iClose:
			out = append(out, piece{it: it, w: it.st.Margin.R.of(0) + it.st.Border.R + it.st.Pad.R.of(0)})
		case iBreak:
			out = append(out, piece{it: it, nl: true, brk: true})
		case iBox:
			wraps = b.st.Space != "nowrap" && b.st.Space != "pre"
			for i := len(out) - 1; i >= 0 && wraps; i-- {
				if k := out[i].it.kind; k == iText || k == iBox {
					out[i].brk = true
					break
				}
			}
			out = append(out, piece{it: it, brk: wraps})
		case iText:
			t := it.text
			for i := 0; i < len(t); {
				if t[i] == '\n' {
					out = append(out, piece{it: it, from: i, to: i, nl: true, brk: true})
					i++
					continue
				}
				j := i
				for j < len(t) && t[j] != ' ' && t[j] != '\n' {
					c := t[j]
					j++
					if wraps && j < len(t) && j-i > 1 && (c == '-' || c == '?') && t[j] != ' ' && (isWordByte(t[j]) || c == '-' && t[j] != '-' && t[j] != ',' && t[j] != '.' && t[j] != ')') {
						break
					}
				}
				k := j
				for k < len(t) && t[k] == ' ' {
					k++
				}
				p := piece{it: it, from: i, to: j, w: l.measure(it.st, t[i:j]), brk: wraps && (k > j || k < len(t))}
				if k > j {
					p.sp = l.measure(it.st, t[j:k])
				}
				if !wraps && k < len(t) {
					// Text that never wraps stays in one piece.
					e := strings.IndexByte(t[i:], '\n')
					if e < 0 {
						e = len(t)
					} else {
						e += i
					}
					body := strings.TrimRight(t[i:e], " ")
					p.to, p.w, p.sp, p.brk = i+len(body), l.measure(it.st, body), 0, false
					if e > i+len(body) {
						p.sp = l.measure(it.st, t[i+len(body):e])
					}
					k = e
				}
				out = append(out, p)
				i = k
			}
		}
	}
	b.pieces = out
}

func isWordByte(c byte) bool { return isAlpha(c) || c >= '0' && c <= '9' || c >= 0x80 }

func breaksAnywhere(st *Style) bool {
	return st.Wrap == "anywhere" || st.Wrap == "break-word" || st.Break == "break-all" || st.Break == "break-word"
}

// line is a laid out line; frag a piece of it.
type line struct {
	y, h, base float64
	w          float64
	frags      []frag
}

type frag struct {
	it       *item
	from, to int
	x, y, w  float64 // y is the top of the text's own line, or the box's
	h        float64
	text     string
	open     bool // an inline element's own background and border
	first    bool
	last     bool
}

func (l *layout) inlineEnds(b *Box) (min, max float64) {
	l.cut(b)
	var chunk, line float64
	tail := 0.0
	for _, p := range b.pieces {
		w := p.w
		narrow := w
		if p.it.kind == iBox {
			mn, mx := l.outerEnds(p.it.box)
			w, narrow = mx, mn
		}
		if p.it.kind == iText && (p.it.st.Wrap == "anywhere" || p.it.st.Break == "break-all") && p.it.st.Space != "nowrap" && p.it.st.Space != "pre" {
			narrow = math.Min(w, p.it.st.Font.Size)
		}
		chunk += tail + narrow
		min = math.Max(min, chunk)
		tail = 0
		if p.nl {
			max = math.Max(max, line)
			line, chunk = 0, 0
			continue
		}
		line += w
		max = math.Max(max, line)
		line += p.sp
		if p.brk {
			chunk = 0
		} else {
			tail = p.sp
		}
	}
	return math.Ceil(min*64) / 64, math.Ceil(max*64) / 64
}

// inline breaks b's text into lines w wide and returns their height.
func (l *layout) inline(b *Box, w float64) float64 {
	l.cut(b)
	b.lines = b.lines[:0]
	var cur []frag
	x, end := 0.0, 0.0
	y := 0.0
	var open []*item
	newLine := func(more bool) {
		for i := len(open) - 1; i >= 0; i-- {
			cur = append(cur, frag{it: open[i], x: x, h: -1})
		}
		y += l.finish(b, cur, end, w, y)
		cur, x, end = nil, 0, 0
		if more {
			for _, it := range open {
				cur = append(cur, frag{it: it, x: 0, open: true})
			}
		}
	}
	filled := func() bool {
		for _, f := range cur {
			if f.it.kind == iText || f.it.kind == iBox {
				return true
			}
		}
		return false
	}
	ps := b.pieces
	for i := 0; i < len(ps); {
		// A chunk is what no line may end inside.
		j := i
		cw := 0.0
		tail := 0.0
		for j < len(ps) {
			p := ps[j]
			if p.it.kind == iBox {
				l.fit(p.it.box, w)
				m := p.it.box
				p.w = m.w + m.st.Margin.L.of(w) + m.st.Margin.R.of(w)
				ps[j].w = p.w
			}
			cw += tail + p.w
			tail = p.sp
			j++
			if p.brk {
				for j < len(ps) && ps[j].it.kind == iClose {
					cw += ps[j].w
					j++
				}
				break
			}
		}
		if x+cw > w+0.02 && filled() {
			newLine(true)
		}
		split := x+cw > w+0.02
		for ; i < j; i++ {
			p := ps[i]
			switch p.it.kind {
			case iOpen:
				open = append(open, p.it)
				cur = append(cur, frag{it: p.it, x: x + p.it.st.Margin.L.of(0), open: true, first: true})
				x += p.w
				continue
			case iClose:
				if len(open) > 0 {
					open = open[:len(open)-1]
				}
				x += p.w
				cur = append(cur, frag{it: p.it, x: x - p.it.st.Margin.R.of(0), h: -1, last: true})
				end = math.Max(end, x)
				continue
			case iBox:
				cur = append(cur, frag{it: p.it, x: x + p.it.box.st.Margin.L.of(w), w: p.it.box.w})
				x += p.w
				end = x
				continue
			case iBreak:
				if !filled() {
					cur = append(cur, frag{it: p.it, x: x})
				}
				newLine(true)
				continue
			}
			if p.nl {
				if !filled() {
					cur = append(cur, frag{it: p.it, x: x, from: p.from, to: p.from})
				}
				newLine(true)
				continue
			}
			from := p.from
			if split && breaksAnywhere(p.it.st) && p.it.st.Space != "nowrap" && p.it.st.Space != "pre" {
				for x+l.measure(p.it.st, p.it.text[from:p.to]) > w+0.02 {
					n := l.fits(p.it.st, p.it.text[from:p.to], w-x)
					if n == 0 {
						if x > 0 && filled() {
							newLine(true)
							continue
						}
						_, n = utf8.DecodeRuneInString(p.it.text[from:p.to])
					}
					if from+n >= p.to {
						break
					}
					tw := l.measure(p.it.st, p.it.text[from:from+n])
					cur = append(cur, frag{it: p.it, x: x, w: tw, from: from, to: from + n})
					end = x + tw
					from += n
					newLine(true)
				}
				p.w = l.measure(p.it.st, p.it.text[from:p.to])
			}
			// Words of one text side by side are drawn as one.
			if n := len(cur) - 1; n >= 0 && cur[n].it == p.it && cur[n].to <= from && cur[n].it.kind == iText {
				cur[n].to = p.to
				cur[n].w = x + p.w - cur[n].x
			} else {
				cur = append(cur, frag{it: p.it, x: x, w: p.w, from: from, to: p.to})
			}
			x += p.w
			end = x
			x += p.sp
		}
	}
	if filled() || len(cur) > 0 && len(b.lines) == 0 {
		newLine(false)
	}
	return y
}

// fits is how many bytes of s fit in w.
func (l *layout) fits(st *Style, s string, w float64) int {
	lo, hi := 0, utf8.RuneCountInString(s)
	at := func(n int) int {
		i := 0
		for ; n > 0; n-- {
			_, k := utf8.DecodeRuneInString(s[i:])
			i += k
		}
		return i
	}
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if l.measure(st, s[:at(mid)]) <= w+0.02 {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return at(lo)
}

// ascent is how far a font's baseline lies under the middle of its line, in
// parts of its size.
func ascent(f ui.Font) float64 {
	switch f.Family {
	case "Consolas":
		return .32
	case "Arial", "Times New Roman":
		return .347
	}
	return .414
}

func contentH(f ui.Font) float64 {
	switch f.Family {
	case "Consolas":
		return f.Size * 1.17
	case "Arial", "Times New Roman":
		return f.Size * 1.15
	}
	return f.Size * 1.33
}

// metrics are how far a font's text reaches above and below its baseline, in
// whole pixels as the browser takes them.
var metrics = func(f ui.Font) (up, down float64) {
	switch f.Family {
	case "Consolas":
		return math.Round(f.Size * .92), math.Round(f.Size * .25)
	case "Arial", "Times New Roman":
		return math.Round(f.Size * .905), math.Round(f.Size * .212)
	}
	return math.Round(f.Size * 1.079), math.Round(f.Size * .251)
}

// above is how much of a line lh tall is over the font's baseline.
func above(f ui.Font, lh float64) float64 {
	up, down := metrics(f)
	return up + math.Floor((lh-up-down)/2)
}

// finish places one line's pieces and returns the line's height.
func (l *layout) finish(b *Box, fs []frag, end, w, y float64) float64 {
	lh := b.st.lineHeight()
	top := above(b.st.Font, lh)
	bottom := lh - top
	shift := map[*item]float64{}
	var stack []*item
	rise := 0.0
	for i := range fs {
		f := &fs[i]
		st := f.it.st
		switch {
		case f.open:
			stack = append(stack, f.it)
			rise += vshift(st)
			shift[f.it] = rise
			h := st.lineHeight()
			up := above(st.Font, h)
			top, bottom = math.Max(top, up+rise), math.Max(bottom, h-up-rise)
			f.y = rise
		case f.h == -1:
			f.y = rise
			if n := len(stack); n > 0 {
				rise -= vshift(stack[n-1].st)
				stack = stack[:n-1]
			}
		case f.it.kind == iText || f.it.kind == iBreak:
			h := st.lineHeight()
			up := above(st.Font, h)
			top, bottom = math.Max(top, up+rise), math.Max(bottom, h-up-rise)
			f.y = rise
		case f.it.kind == iBox:
			k := f.it.box
			mt, mb := k.st.Margin.T.of(w), k.st.Margin.B.of(w)
			h := k.h + mt + mb
			up := h
			switch st.VAlign {
			case "middle":
				up = h/2 + b.st.Font.Size*.25
			case "top", "text-top":
				up = top
			case "bottom", "text-bottom":
				up = h - bottom
			default:
				if k.base > 0 && k.st.OverX == "visible" {
					up = mt + k.base
				}
				up += st.VShift
			}
			f.y = up + rise
			top, bottom = math.Max(top, up+rise), math.Max(bottom, h-up-rise)
		}
	}
	dx := 0.0
	switch b.st.Align {
	case "center", "-webkit-center":
		dx = math.Max(0, (w-end)/2)
	case "right", "end":
		dx = math.Max(0, w-end)
	}
	if unknown(w) {
		dx = 0
	}
	base := y + top
	for i := range fs {
		f := &fs[i]
		f.x += dx
		st := f.it.st
		switch {
		case f.open || f.h == -1:
			// The background of an inline element is as tall as its font.
			ch := contentH(st.Font)
			f.y = base - f.y - ascent(st.Font)*st.Font.Size - ch/2 - st.Pad.T.of(0) - st.Border.T
			if f.open {
				f.h = ch + st.Pad.T.of(0) + st.Pad.B.of(0) + st.Border.T + st.Border.B
			}
		case f.it.kind == iBox:
			f.it.box.x, f.it.box.y = f.x, base-f.y+f.it.box.st.Margin.T.of(w)
		default:
			// Canvas text is centered in a line 1.5 times its size.
			f.text = f.it.text[f.from:f.to]
			f.y = base - f.y - ascent(st.Font)*st.Font.Size - ui.LineHeight(st.Font)/2
			if b.st.Ellipsis && b.st.OverX != "visible" && f.x+f.w > w+0.5 {
				f.text = ui.TextFits(l.x.Host.Measurer(), st.Font, f.text, w-f.x)
				f.w = math.Max(0, w-f.x)
			}
		}
	}
	// An inline element's background runs from where it opens to where it
	// closes.
	var opens []int
	for i := range fs {
		if fs[i].open {
			opens = append(opens, i)
		} else if fs[i].h == -1 && len(opens) > 0 {
			o := opens[len(opens)-1]
			opens = opens[:len(opens)-1]
			fs[o].w, fs[o].last = fs[i].x-fs[o].x, fs[i].last
		}
	}
	b.lines = append(b.lines, line{y: y, h: top + bottom, base: base, w: end, frags: fs})
	return top + bottom
}

func vshift(st *Style) float64 {
	switch st.VAlign {
	case "super":
		return st.Font.Size * .33
	case "sub":
		return -st.Font.Size * .2
	}
	return st.VShift
}
