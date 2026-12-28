package htmlview

import (
	"math"
	"sort"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// barW is a scroll bar's width: Chromium's own on Windows.
const barW = 15

type layout struct {
	x *ui.Ctx
	d *Doc
	// container is the width the page's @container rules go by, 0 when it
	// has none.
	container float64
}

func (b *Box) inner() float64 {
	w := b.w - b.bor.w() - b.pad.w()
	if b.barY {
		w -= barW
	}
	return math.Max(0, w)
}

func (b *Box) edgesFor(cbw float64) {
	if unknown(cbw) {
		cbw = 0
	}
	p := b.st.Pad
	b.bor = b.st.Border
	b.pad = edges{p.T.of(cbw), p.R.of(cbw), p.B.of(cbw), p.L.of(cbw)}
	if b.kind == kInline {
		b.bor, b.pad = edges{}, edges{}
	}
}

func (b *Box) margins(cbw float64) edges {
	if b.kind == kInline || b.st.Display == "table-cell" || b.kind == kRow || b.kind == kRowGroup {
		return edges{}
	}
	m := b.st.Margin
	return edges{m.T.of(cbw), m.R.of(cbw), m.B.of(cbw), m.L.of(cbw)}
}

// setW is a set width or height as a border box; ok is false when it is
// left to the content.
func (b *Box) setSize(l Len, base, edge float64) (float64, bool) {
	if l.isAuto() || b.kind == kInline || l.hasPct() && unknown(base) {
		return 0, false
	}
	v := l.of(base)
	if !b.st.BorderBox {
		v += edge
	}
	return math.Max(v, edge), true
}

func (b *Box) clampW(w, cbw float64) float64 {
	if v, ok := b.setSize(b.st.MaxW, cbw, b.bor.w()+b.pad.w()); ok {
		w = math.Min(w, v)
	}
	if v, ok := b.setSize(b.st.MinW, cbw, b.bor.w()+b.pad.w()); ok {
		w = math.Max(w, v)
	}
	return math.Max(w, b.bor.w()+b.pad.w())
}

func (b *Box) clampH(h, cbh float64) float64 {
	if v, ok := b.setSize(b.st.MaxH, cbh, b.bor.h()+b.pad.h()); ok {
		h = math.Min(h, v)
	}
	if v, ok := b.setSize(b.st.MinH, cbh, b.bor.h()+b.pad.h()); ok {
		h = math.Max(h, v)
	}
	return math.Max(h, b.bor.h()+b.pad.h())
}

// ends is the narrowest and the widest a box's content makes it.
func (l *layout) ends(b *Box) (min, max float64) {
	if b.hasEnds {
		return b.min, b.max
	}
	b.edgesFor(0)
	edge := b.bor.w() + b.pad.w()
	if w, ok := b.setSize(b.st.W, none, edge); ok {
		min, max = w, w
	} else {
		switch b.kind {
		case kInline:
			min, max = l.inlineEnds(b)
		case kFlex:
			gap := b.st.ColGap.of(0)
			col := strings.HasPrefix(b.st.FlexDir, "column")
			for i, k := range b.kids {
				mn, mx := l.outerEnds(k)
				if !col && !k.st.Basis.isAuto() && !k.st.Basis.hasPct() && k.kind != kInline {
					mx = math.Max(mn, math.Max(mx, k.st.Basis.Px))
				}
				if col {
					min, max = math.Max(min, mn), math.Max(max, mx)
					continue
				}
				if i > 0 {
					max += gap
					if b.st.FlexWrap == "nowrap" {
						min += gap
					}
				}
				max += mx
				if b.st.FlexWrap == "nowrap" {
					min += mn
				} else {
					min = math.Max(min, mn)
				}
			}
		case kGrid:
			min, max = l.gridEnds(b)
		case kTable:
			l.tableEnds(b)
			for i := range b.cmin {
				min += b.cmin[i]
				max += b.cmax[i]
			}
			s := l.spacing(b) * float64(len(b.cmin)+1)
			min, max = min+s, max+s
		case kSVG, kImage, kField:
			w, _ := l.natural(b)
			min, max = w, w
		default:
			for _, k := range b.kids {
				mn, mx := l.outerEnds(k)
				min, max = math.Max(min, mn), math.Max(max, mx)
			}
		}
		if b.kind != kSVG && b.kind != kImage && b.kind != kField {
			min, max = min+edge, max+edge
		}
		if b.st.W.hasPct() && (b.kind == kField || b.st.OverX != "visible") {
			min = edge
		}
	}
	min, max = b.clampW(min, none), b.clampW(max, none)
	b.min, b.max, b.hasEnds = min, max, true
	return min, max
}

func (l *layout) outerEnds(b *Box) (min, max float64) {
	min, max = l.ends(b)
	m := b.margins(0)
	return min + m.w(), max + m.w()
}

// fit gives an inline or floating box the width its content asks for, up to
// what there is.
func (l *layout) fit(b *Box, avail float64) {
	b.edgesFor(avail)
	m := b.margins(avail)
	w, ok := b.setSize(b.st.W, avail, b.bor.w()+b.pad.w())
	if !ok {
		mn, mx := l.ends(b)
		w = math.Min(mx, math.Max(mn, avail-m.w()))
		if b.st.W.Kind == lenMax {
			w = mx
		}
	}
	h, okH := b.setSize(b.st.H, none, b.bor.h()+b.pad.h())
	if !okH {
		h = none
	}
	l.size(b, b.clampW(w, avail), h, avail)
}

// size lays b out in a border box w wide, and h high unless that is left to
// the content.
func (l *layout) size(b *Box, w, h, cbw float64) {
	if b.done && b.lw == w && (b.lh == h || unknown(b.lh) && unknown(h)) && b.cbw == cbw {
		return
	}
	b.done, b.lw, b.lh, b.cbw = true, w, h, cbw
	b.edgesFor(cbw)
	b.w, b.barX, b.barY, b.dy, b.base = w, b.st.OverX == "scroll", b.st.OverY == "scroll", 0, 0
	m := b.margins(cbw)
	b.topM, b.botM = marginOf(m.T), marginOf(m.B)
	edge := b.bor.h() + b.pad.h()
	if unknown(h) && b.kind == kField {
		_, h = l.natural(b)
	}
	if b.kind == kSVG || b.kind == kImage {
		if unknown(h) {
			nw, nh := l.natural(b)
			h = nh
			if nw > 0 && w != nw {
				h = nh * w / nw
			}
		}
		b.h, b.extW, b.extH = h, w, h
		return
	}
	for {
		ch := none
		if !unknown(h) {
			ch = math.Max(0, h-edge)
			if b.barX {
				ch = math.Max(0, ch-barW)
			}
		} else if b.st.MaxH.Kind == lenSet && b.st.MaxH.Fn == nil && b.st.OverY != "visible" && b.kind == kFlex {
			ch = none
		}
		got := l.content(b, b.inner(), ch)
		full := got + edge
		if b.barX {
			full += barW
		}
		if unknown(h) {
			b.h = b.clampH(full, none)
		} else {
			b.h = h
		}
		b.extent()
		again := false
		if b.scrolls() {
			view := b.h - b.bor.h()
			if b.barX {
				view -= barW
			}
			if !b.barY && b.st.OverY != "hidden" && b.extH-b.bor.T > view+0.5 {
				b.barY, again = true, true
			}
			wide := b.w - b.bor.w()
			if b.barY {
				wide -= barW
			}
			if !b.barX && !again && b.st.OverX != "hidden" && b.extW-b.bor.L > wide+0.5 {
				b.barX, again = true, true
			}
		}
		if !again {
			break
		}
	}
	if b.e != nil && b.e.Tag == "button" {
		// A button's content sits in the middle of it.
		if in := b.contentH(); !unknown(h) || b.h > in {
			b.dy = math.Max(0, (b.h-edge-in)/2)
		}
	}
	if b.st.Container {
		l.container = b.inner()
	}
	b.nat = b.h
	l.places(b)
	if b.base == 0 {
		b.base = b.baseline()
	}
}

func (b *Box) scrolls() bool { return b.st.OverX != "visible" && b.kind != kInline }

// contentH is how tall what is in the box is.
func (b *Box) contentH() float64 {
	h := 0.0
	for _, k := range b.kids {
		h = math.Max(h, k.y+k.h-b.bor.T-b.pad.T)
	}
	return h
}

// extent works out how far the content reaches.
func (b *Box) extent() {
	b.extW, b.extH = b.w-b.bor.R, b.h-b.bor.B
	if b.barY {
		b.extW -= barW
	}
	if b.barX {
		b.extH -= barW
	}
	if b.kind == kInline {
		b.extW, b.extH = 0, b.h
		for _, ln := range b.lines {
			b.extW = math.Max(b.extW, ln.w)
		}
		return
	}
	if b.scrolls() {
		b.extH = b.bor.T
	}
	for _, k := range b.kids {
		r, d := k.x+k.w, k.y+k.h
		if !k.scrolls() {
			r, d = math.Max(r, k.x+k.extW), math.Max(d, k.y+k.extH)
		}
		if b.scrolls() {
			r += b.pad.R * boolF(k.kind != kTable)
			d += b.pad.B + math.Max(0, k.botM.v())*boolF(b.kind == kBlock)
		}
		b.extW, b.extH = math.Max(b.extW, r), math.Max(b.extH, d)
	}
}

func boolF(on bool) float64 {
	if on {
		return 1
	}
	return 0
}

// baseline is the first line's, from the top of the box.
func (b *Box) baseline() float64 {
	if b.kind == kInline {
		if len(b.lines) > 0 {
			return b.lines[0].base
		}
		return 0
	}
	if b.kind == kField {
		return (b.h-b.st.lineHeight())/2 + above(b.st.Font, b.st.lineHeight())
	}
	for _, k := range b.kids {
		if v := k.baseline(); v > 0 {
			return k.y + v + b.dy
		}
	}
	return 0
}

// places puts the absolutely placed boxes that belong to b.
func (l *layout) places(b *Box) {
	for _, k := range b.abs {
		w, h := b.w-b.bor.w(), b.h-b.bor.h()
		k.edgesFor(w)
		m := k.margins(w)
		st := k.st
		kw, ok := k.setSize(st.W, w, k.bor.w()+k.pad.w())
		if !ok {
			if !st.Left.isAuto() && !st.Right.isAuto() {
				kw = w - st.Left.of(w) - st.Right.of(w) - m.w()
			} else {
				mn, mx := l.ends(k)
				room := w - m.w()
				if !st.Left.isAuto() {
					room -= st.Left.of(w)
				}
				if !st.Right.isAuto() {
					room -= st.Right.of(w)
				}
				kw = math.Min(mx, math.Max(mn, room))
			}
		}
		kh, okH := k.setSize(st.H, h, k.bor.h()+k.pad.h())
		if !okH {
			kh = none
			if !st.Top.isAuto() && !st.Bottom.isAuto() {
				kh = h - st.Top.of(h) - st.Bottom.of(h) - m.h()
			}
		}
		l.size(k, k.clampW(kw, w), kh, w)
		k.x, k.y = b.bor.L+m.L, b.bor.T+m.T
		if !st.Left.isAuto() {
			k.x += st.Left.of(w)
		} else if !st.Right.isAuto() {
			k.x = b.bor.L + w - st.Right.of(w) - m.R - k.w
		}
		if !st.Top.isAuto() {
			k.y += st.Top.of(h)
		} else if !st.Bottom.isAuto() {
			k.y = b.bor.T + h - st.Bottom.of(h) - m.B - k.h
		}
	}
}

// content lays out what b holds and returns its height.
func (l *layout) content(b *Box, w, h float64) float64 {
	switch b.kind {
	case kInline:
		return l.inline(b, w)
	case kFlex:
		if strings.HasPrefix(b.st.FlexDir, "column") {
			return l.flexCol(b, w, h)
		}
		return l.flexRow(b, w, h)
	case kGrid:
		return l.grid(b, w, h)
	case kTable:
		return l.table(b, w)
	case kColumns:
		return l.columns(b, w)
	case kField:
		return 0
	}
	return l.block(b, w, h)
}

func (l *layout) block(b *Box, w, h float64) float64 {
	joinTop := !b.root && b.bor.T+b.pad.T == 0
	joinBottom := !b.root && b.bor.B+b.pad.B == 0 && unknown(h)
	x0, y0 := b.bor.L+b.pad.L, b.bor.T+b.pad.T
	y := 0.0
	var pend margin
	top := true
	for _, k := range b.kids {
		l.blockChild(k, w, h)
		m := k.margins(w)
		k.x = x0 + m.L
		if k.st.Margin.L.isAuto() || k.st.Margin.R.isAuto() {
			if free := w - k.w - m.w(); free > 0 && k.kind != kInline {
				switch {
				case k.st.Margin.L.isAuto() && k.st.Margin.R.isAuto():
					k.x += free / 2
				case k.st.Margin.L.isAuto():
					k.x += free
				}
			}
		}
		gap := pend.with(k.topM)
		if k.empty {
			pend = gap.with(k.botM)
			k.y = y0 + y
			continue
		}
		if top && joinTop {
			b.topM = b.topM.with(gap)
		} else {
			y += gap.v()
		}
		k.y = y0 + y
		y += k.h
		pend, top = k.botM, false
	}
	b.empty = false
	if joinTop && joinBottom && top && b.st.H.isAuto() && b.st.MinH.isAuto() {
		b.empty = true
		b.topM = b.topM.with(pend)
		return 0
	}
	if joinBottom {
		b.botM = b.botM.with(pend)
	} else {
		y += pend.v()
	}
	return math.Max(0, y)
}

// blockChild sizes a box that sits in a column of blocks.
func (l *layout) blockChild(k *Box, w, h float64) {
	k.edgesFor(w)
	m := k.margins(w)
	kw, ok := k.setSize(k.st.W, w, k.bor.w()+k.pad.w())
	if !ok {
		kw = w - m.w()
		if k.kind == kTable || k.st.W.Kind == lenFit || k.st.W.Kind == lenMax || k.e != nil && k.e.Tag == "button" || k.kind == kSVG || k.kind == kImage || k.kind == kField {
			mn, mx := l.ends(k)
			kw = math.Min(mx, math.Max(mn, kw))
		}
	}
	kh, okH := k.setSize(k.st.H, h, k.bor.h()+k.pad.h())
	if !okH {
		kh = none
	} else {
		kh = k.clampH(kh, h)
	}
	l.size(k, k.clampW(kw, w), kh, w)
}

// columns is a list set in newspaper columns.
func (l *layout) columns(b *Box, w float64) float64 {
	gap := b.st.Font.Size
	if b.st.ColGap != (Len{}) {
		gap = b.st.ColGap.of(w)
	}
	n := int(math.Max(1, math.Floor((w+gap)/(b.st.ColumnW.of(w)+gap))))
	cw := (w - gap*float64(n-1)) / float64(n)
	total, most := 0.0, 0.0
	for _, k := range b.kids {
		l.blockChild(k, cw, none)
		total += k.h
		most = math.Max(most, k.h)
	}
	place := func(limit float64) (cols int, high float64) {
		y := 0.0
		for _, k := range b.kids {
			if y > 0 && y+k.h > limit+0.01 {
				cols++
				y = 0
			}
			k.x, k.y = b.bor.L+b.pad.L+float64(cols)*(cw+gap), b.bor.T+b.pad.T+y
			y += k.h
			high = math.Max(high, y)
		}
		return cols + 1, high
	}
	lo, hi := math.Max(most, total/float64(n)), total
	for i := 0; i < 24 && hi-lo > 0.25; i++ {
		if c, _ := place((lo + hi) / 2); c <= n {
			hi = (lo + hi) / 2
		} else {
			lo = (lo + hi) / 2
		}
	}
	_, high := place(hi)
	return high
}

// --- flex ---

type flexItem struct {
	b                *Box
	m                edges
	base, min, max   float64
	size             float64
	frozen           bool
	autoL, autoR     bool
	outer            float64
	alignTo          string
	grow, shrinkable float64
}

func (l *layout) flexItems(b *Box, w float64) []*flexItem {
	out := make([]*flexItem, 0, len(b.kids))
	for _, k := range b.kids {
		k.edgesFor(w)
		it := &flexItem{b: k, m: k.margins(w), max: none, grow: k.st.Grow, shrinkable: k.st.Shrink, alignTo: b.st.AlignItems}
		if k.kind == kInline {
			it.grow, it.shrinkable = 0, 1
		} else {
			if k.st.AlignSelf != "auto" {
				it.alignTo = k.st.AlignSelf
			}
			it.autoL, it.autoR = k.st.Margin.L.isAuto(), k.st.Margin.R.isAuto()
		}
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool { return order(out[i].b) < order(out[j].b) })
	return out
}

func order(b *Box) int {
	if b.kind == kInline {
		return 0
	}
	return b.st.Order
}

func resolveFlex(items []*flexItem, room float64) {
	hyp := 0.0
	for _, it := range items {
		it.size = math.Max(it.min, math.Min(it.max, it.base))
		hyp += it.size
		it.frozen = false
	}
	grow := hyp < room
	for _, it := range items {
		if grow && (it.grow == 0 || it.base > it.size) || !grow && (it.shrinkable == 0 || it.base < it.size) {
			it.frozen = true
		}
	}
	for {
		free, sum, n := room, 0.0, 0
		for _, it := range items {
			if it.frozen {
				free -= it.size
				continue
			}
			free -= it.base
			n++
			if grow {
				sum += it.grow
			} else {
				sum += it.shrinkable * it.base
			}
		}
		if n == 0 {
			return
		}
		if grow && sum < 1 {
			free *= sum
		}
		over := 0.0
		for _, it := range items {
			if it.frozen {
				continue
			}
			v := it.base
			if sum > 0 {
				if grow {
					v += free * it.grow / sum
				} else {
					v += free * it.shrinkable * it.base / sum
				}
			}
			it.size = math.Max(it.min, math.Min(it.max, v))
			it.outer = it.size - v
			over += it.outer
		}
		for _, it := range items {
			if !it.frozen && (math.Abs(over) < 1e-6 || over > 0 && it.outer > 0 || over < 0 && it.outer < 0) {
				it.frozen = true
			}
		}
	}
}

func (l *layout) flexRow(b *Box, w, h float64) float64 {
	items := l.flexItems(b, w)
	gap := b.st.ColGap.of(w)
	for _, it := range items {
		k := it.b
		edge := k.bor.w() + k.pad.w()
		mn, mx := l.ends(k)
		base, ok := k.setSize(k.st.Basis, w, edge)
		if !ok {
			base, ok = k.setSize(k.st.W, w, edge)
		}
		if !ok {
			base = mx
		}
		it.base = base
		if v, ok := k.setSize(k.st.MaxW, w, edge); ok {
			it.max = v
		}
		if v, ok := k.setSize(k.st.MinW, w, edge); ok {
			it.min = v
		} else if !k.scrolls() {
			it.min = mn
			if v, ok := k.setSize(k.st.W, w, edge); ok {
				it.min = math.Min(mn, v)
			}
			it.min = math.Min(it.min, it.max)
		} else {
			it.min = edge
		}
	}
	var rows [][]*flexItem
	if b.st.FlexWrap == "nowrap" {
		rows = [][]*flexItem{items}
	} else {
		var row []*flexItem
		used := 0.0
		for _, it := range items {
			o := math.Max(it.min, math.Min(it.max, it.base)) + it.m.w()
			if len(row) > 0 && used+gap+o > w+0.02 {
				rows = append(rows, row)
				row, used = nil, 0
			}
			if len(row) > 0 {
				used += gap
			}
			used += o
			row = append(row, it)
		}
		rows = append(rows, row)
	}
	x0, y0 := b.bor.L+b.pad.L, b.bor.T+b.pad.T
	highs, ups := make([]float64, len(rows)), make([]float64, len(rows))
	rowGap := b.st.RowGap.of(0)
	all := rowGap * float64(len(rows)-1)
	for ri, row := range rows {
		room := w - gap*float64(len(row)-1)
		for _, it := range row {
			room -= it.m.w()
		}
		resolveFlex(row, room)
		high, up, down := 0.0, 0.0, 0.0
		for _, it := range row {
			k := it.b
			kh, ok := k.setSize(k.st.H, h, k.bor.h()+k.pad.h())
			if !ok {
				kh = none
			}
			l.size(k, it.size, kh, w)
			high = math.Max(high, k.h+it.m.h())
			if it.alignTo == "baseline" {
				bl := k.base
				if bl == 0 {
					bl = k.h
				}
				up = math.Max(up, it.m.T+bl)
				down = math.Max(down, k.h-bl+it.m.B)
			}
		}
		high = math.Max(high, up+down)
		if len(rows) == 1 && b.st.FlexWrap == "nowrap" || len(rows) == 1 {
			if !unknown(h) {
				high = h
			} else if v, ok := b.setSize(b.st.MinH, none, b.bor.h()+b.pad.h()); ok {
				high = math.Max(high, v-b.bor.h()-b.pad.h())
			}
		}
		highs[ri], ups[ri] = high, up
		all += high
	}
	// Several lines share the height that is left (align-content: stretch).
	if len(rows) > 1 && !unknown(h) && h > all {
		for i := range highs {
			highs[i] += (h - all) / float64(len(rows))
		}
	}
	y := 0.0
	for ri, row := range rows {
		if ri > 0 {
			y += rowGap
		}
		high, up := highs[ri], ups[ri]
		used, autos := gap*float64(len(row)-1), 0
		for _, it := range row {
			used += it.size + it.m.w()
			autos += int(boolF(it.autoL) + boolF(it.autoR))
		}
		x, step, each := spread(b.st.Justify, w-used, len(row), autos)
		for i, it := range row {
			k := it.b
			if i > 0 {
				x += gap + step
			}
			if it.autoL {
				x += each
			}
			free := high - k.h - it.m.h()
			dy := 0.0
			switch it.alignTo {
			case "center":
				dy = free / 2
			case "end", "flex-end":
				dy = free
			case "baseline":
				bl := k.base
				if bl == 0 {
					bl = k.h
				}
				dy = up - it.m.T - bl
			case "normal", "stretch":
				if free > 0.001 || !unknown(h) && free < -0.001 {
					if _, ok := k.setSize(k.st.H, h, 0); !ok && k.kind != kInline {
						l.size(k, it.size, k.clampH(high-it.m.h(), h), w)
					}
				}
			}
			k.x, k.y = x0+x+it.m.L, y0+y+it.m.T+dy
			x += it.size + it.m.w()
			if it.autoR {
				x += each
			}
		}
		y += high
	}
	return y
}

// spread places n things along a line with free room left: where the first
// starts, the extra between two, and what each auto margin takes.
func spread(how string, free float64, n, autos int) (start, step, each float64) {
	if autos > 0 {
		return 0, 0, math.Max(0, free) / float64(autos)
	}
	switch how {
	case "center":
		return free / 2, 0, 0
	case "end", "flex-end", "right":
		return free, 0, 0
	case "space-between":
		if n > 1 && free > 0 {
			return 0, free / float64(n-1), 0
		}
	case "space-around":
		if free > 0 {
			return free / float64(2*n), free / float64(n), 0
		}
	case "space-evenly":
		if free > 0 {
			return free / float64(n+1), free / float64(n+1), 0
		}
	}
	return 0, 0, 0
}

func (l *layout) flexCol(b *Box, w, h float64) float64 {
	items := l.flexItems(b, w)
	gap := b.st.RowGap.of(0)
	for _, it := range items {
		k := it.b
		edge := k.bor.h() + k.pad.h()
		kw, ok := k.setSize(k.st.W, w, k.bor.w()+k.pad.w())
		if !ok {
			kw = w - it.m.w()
			if it.alignTo != "normal" && it.alignTo != "stretch" || it.autoL || it.autoR {
				mn, mx := l.ends(k)
				kw = math.Min(mx, math.Max(mn, kw))
			}
		}
		kw = k.clampW(kw, w)
		l.size(k, kw, none, w)
		base, ok := k.setSize(k.st.Basis, h, edge)
		if !ok {
			base, ok = k.setSize(k.st.H, h, edge)
		}
		if !ok {
			base = k.h
		}
		it.base = base
		if v, ok := k.setSize(k.st.MaxH, h, edge); ok {
			it.max = v
		}
		if v, ok := k.setSize(k.st.MinH, h, edge); ok {
			it.min = v
		} else if !k.scrolls() {
			it.min = math.Min(k.h, it.max)
			if v, ok := k.setSize(k.st.H, h, edge); ok {
				it.min = math.Min(it.min, v)
			}
		} else {
			it.min = edge
		}
	}
	room := h
	fixed := 0.0
	for i, it := range items {
		if i > 0 {
			fixed += gap
		}
		fixed += it.m.h()
	}
	if unknown(h) {
		room = 0
		for _, it := range items {
			room += math.Max(it.min, math.Min(it.max, it.base))
		}
	} else {
		room -= fixed
	}
	resolveFlex(items, room)
	used := fixed
	for _, it := range items {
		used += it.size
	}
	high := used
	if !unknown(h) {
		high = h
	}
	y, step, _ := spread(b.st.Justify, high-used, len(items), 0)
	for i, it := range items {
		k := it.b
		if i > 0 {
			y += gap + step
		}
		if math.Abs(k.h-it.size) > 0.001 {
			l.size(k, k.w, it.size, w)
		}
		free := w - k.w - it.m.w()
		x := 0.0
		switch {
		case it.autoL && it.autoR || it.alignTo == "center":
			x = free / 2
		case it.autoL || it.alignTo == "end" || it.alignTo == "flex-end":
			x = free
		}
		k.x, k.y = b.bor.L+b.pad.L+it.m.L+x, b.bor.T+b.pad.T+y+it.m.T
		y += it.size + it.m.h()
	}
	return high
}

// --- grid ---

type track struct{ min, max Len }

// tracks reads grid-template-columns or -rows for w room.
func (l *layout) tracks(b *Box, v string, w, gap float64, items int) []track {
	a := applier{s: l.d.sheet, st: b.st}
	var one func(f string) []track
	one = func(f string) []track {
		if strings.HasPrefix(f, "repeat(") {
			in := f[7 : len(f)-1]
			i := scanTo(in, ",")
			if i < 0 {
				return nil
			}
			var set []track
			for _, g := range fieldsTop(in[i+1:]) {
				set = append(set, one(g)...)
			}
			count := strings.TrimSpace(in[:i])
			n, err := strconv.Atoi(count)
			if err != nil {
				n = 1
				if !unknown(w) && len(set) > 0 {
					need := 0.0
					for _, t := range set {
						m := t.min
						if m.isAuto() {
							m = t.max
						}
						need += m.of(w) + gap
					}
					n = int(math.Max(1, math.Floor((w+gap)/need+1e-6)))
				} else if items > 0 {
					n = items
				}
				if count == "auto-fit" && items > 0 && n*len(set) > items {
					n = (items + len(set) - 1) / len(set)
				}
			}
			var out []track
			for ; n > 0; n-- {
				out = append(out, set...)
			}
			return out
		}
		if strings.HasPrefix(f, "minmax(") {
			p := splitTop(f[7:len(f)-1], ',')
			if len(p) != 2 {
				return nil
			}
			mn, _ := a.length(p[0])
			mx, _ := a.length(p[1])
			return []track{{mn, mx}}
		}
		n, ok := a.length(f)
		if !ok {
			return nil
		}
		if n.Kind == lenFr {
			return []track{{auto, n}}
		}
		return []track{{n, n}}
	}
	var out []track
	if v == "" || v == "none" {
		return nil
	}
	for _, f := range fieldsTop(v) {
		out = append(out, one(f)...)
	}
	return out
}

type cell struct {
	b          *Box
	c, r       int
	cs, rs     int
	setC, setR bool
}

// line reads grid-column or grid-row: the first track, and how many.
func gridLine(v string, n int) (at, span int, set bool) {
	at, span = 0, 1
	if v == "" || v == "auto" {
		return
	}
	p := strings.Split(v, "/")
	num := func(s string) (int, bool) {
		i, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			return 0, false
		}
		if i < 0 {
			return n + 1 + i, true
		}
		return i - 1, true
	}
	if s := strings.TrimSpace(p[0]); strings.HasPrefix(s, "span") {
		span, _ = strconv.Atoi(strings.TrimSpace(s[4:]))
		return 0, int(math.Max(1, float64(span))), false
	}
	at, set = num(p[0])
	if len(p) > 1 {
		s := strings.TrimSpace(p[1])
		if strings.HasPrefix(s, "span") {
			span, _ = strconv.Atoi(strings.TrimSpace(s[4:]))
		} else if e, ok := num(s); ok {
			span = e - at
		}
	}
	if span < 1 {
		span = 1
	}
	return
}

func gridCells(b *Box, cols, rows int) (cells []*cell, nc, nr int) {
	nc, nr = cols, rows
	taken := map[[2]int]bool{}
	fits := func(c *cell) bool {
		for i := 0; i < c.rs; i++ {
			for j := 0; j < c.cs; j++ {
				if taken[[2]int{c.r + i, c.c + j}] {
					return false
				}
			}
		}
		return true
	}
	kids := append([]*Box(nil), b.kids...)
	sort.SliceStable(kids, func(i, j int) bool { return order(kids[i]) < order(kids[j]) })
	byCol := strings.HasPrefix(b.st.AutoFlow, "column")
	put := func(c *cell) {
		for i := 0; i < c.rs; i++ {
			for j := 0; j < c.cs; j++ {
				taken[[2]int{c.r + i, c.c + j}] = true
			}
		}
		nc = int(math.Max(float64(nc), float64(c.c+c.cs)))
		nr = int(math.Max(float64(nr), float64(c.r+c.rs)))
	}
	for _, k := range kids {
		c := &cell{b: k, cs: 1, rs: 1}
		if k.kind != kInline {
			c.c, c.cs, c.setC = gridLine(k.st.GridCol, cols)
			c.r, c.rs, c.setR = gridLine(k.st.GridRow, rows)
			if c.cs > cols && cols > 0 {
				c.cs = cols
			}
		}
		cells = append(cells, c)
		if c.setC && c.setR {
			put(c)
		}
	}
	cr, cc := 0, 0
	for _, c := range cells {
		if c.setC && c.setR {
			continue
		}
		switch {
		case c.setC && !byCol:
			for c.r = cr; !fits(c); c.r++ {
			}
			cr = c.r
		case c.setR && !byCol:
			for c.c = 0; !fits(c); c.c++ {
			}
		case byCol:
			lim := int(math.Max(1, float64(rows)))
			c.r, c.c = cr, cc
			for c.r+c.rs > lim || !fits(c) {
				c.r++
				if c.r+c.rs > lim {
					c.r = 0
					c.c++
				}
			}
			cr, cc = c.r, c.c
		default:
			lim := int(math.Max(1, float64(cols)))
			c.r, c.c = cr, cc
			for c.c+c.cs > lim || !fits(c) {
				c.c++
				if c.c+c.cs > lim {
					c.c = 0
					c.r++
				}
			}
			cr, cc = c.r, c.c
		}
		put(c)
	}
	return cells, nc, nr
}

// sizeTracks shares room out among tracks; small and large are what their
// content asks for at least and at most.
func sizeTracks(ts []track, small, large []float64, room, gap float64) []float64 {
	n := len(ts)
	base, limit := make([]float64, n), make([]float64, n)
	total, frs := gap*math.Max(0, float64(n-1)), 0.0
	for i, t := range ts {
		switch t.min.Kind {
		case lenMax:
			base[i] = large[i]
		case lenSet:
			base[i] = t.min.of(room)
			if t.min.hasPct() && unknown(room) {
				base[i] = small[i]
			}
		default:
			base[i] = small[i]
		}
		switch t.max.Kind {
		case lenFr:
			limit[i] = base[i]
			frs += t.max.Px
		case lenSet:
			limit[i] = math.Max(base[i], t.max.of(room))
			if t.max.hasPct() && unknown(room) {
				limit[i] = math.Max(base[i], large[i])
			}
		case lenMin:
			limit[i] = math.Max(base[i], small[i])
		default:
			limit[i] = math.Max(base[i], large[i])
		}
		total += base[i]
	}
	if unknown(room) {
		per := 0.0
		for i, t := range ts {
			if t.max.Kind == lenFr {
				per = math.Max(per, math.Max(base[i], large[i])/math.Max(1, t.max.Px))
			}
		}
		for i, t := range ts {
			base[i] = limit[i]
			if t.max.Kind == lenFr {
				base[i] = math.Max(base[i], per*t.max.Px)
			}
		}
		return base
	}
	free := room - total
	for free > 0.001 {
		open := 0
		for i := range ts {
			if limit[i] > base[i]+0.0005 {
				open++
			}
		}
		if open == 0 {
			break
		}
		each := free / float64(open)
		for i := range ts {
			if d := limit[i] - base[i]; d > 0.0005 {
				d = math.Min(d, each)
				base[i] += d
				free -= d
			}
		}
	}
	if frs > 0 {
		out := map[int]bool{}
		for {
			left, sum := room-gap*math.Max(0, float64(n-1)), 0.0
			for i, t := range ts {
				if t.max.Kind == lenFr && !out[i] {
					sum += t.max.Px
				} else {
					left -= base[i]
				}
			}
			if sum == 0 {
				break
			}
			per, again := math.Max(0, left)/math.Max(1, sum), false
			for i, t := range ts {
				if t.max.Kind == lenFr && !out[i] && per*t.max.Px < base[i]-0.001 {
					out[i], again = true, true
				}
			}
			if again {
				continue
			}
			for i, t := range ts {
				if t.max.Kind == lenFr && !out[i] {
					base[i] = per * t.max.Px
				}
			}
			break
		}
		return base
	}
	if free > 0.001 {
		autos := 0
		for _, t := range ts {
			if t.max.Kind == lenAuto {
				autos++
			}
		}
		for i, t := range ts {
			if t.max.Kind == lenAuto {
				base[i] += free / float64(autos)
			}
		}
	}
	return base
}

func (l *layout) gridCols(b *Box, w float64) (cells []*cell, widths []float64, rows int) {
	gap := b.st.ColGap.of(w)
	ts := l.tracks(b, b.st.Cols, w, gap, len(b.kids))
	if len(ts) == 0 && !strings.HasPrefix(b.st.AutoFlow, "column") {
		ts = []track{{auto, auto}}
	}
	rt := l.tracks(b, b.st.Rows, none, 0, 0)
	cells, nc, nr := gridCells(b, len(ts), len(rt))
	for len(ts) < nc {
		ts = append(ts, track{auto, auto})
	}
	small, large := make([]float64, nc), make([]float64, nc)
	for _, c := range cells {
		if c.cs != 1 {
			continue
		}
		mn, mx := l.outerEnds(c.b)
		if c.b.scrolls() {
			mn = 0
		}
		small[c.c], large[c.c] = math.Max(small[c.c], mn), math.Max(large[c.c], mx)
	}
	return cells, sizeTracks(ts, small, large, w, gap), nr
}

func (l *layout) gridEnds(b *Box) (min, max float64) {
	gap := b.st.ColGap.of(0)
	_, ws, _ := l.gridCols(b, none)
	for i, v := range ws {
		if i > 0 {
			max += gap
		}
		max += v
	}
	_, ws, _ = l.gridCols(b, 0)
	for i, v := range ws {
		if i > 0 {
			min += gap
		}
		min += v
	}
	return math.Min(min, max), max
}

func (l *layout) grid(b *Box, w, h float64) float64 {
	cells, ws, nr := l.gridCols(b, w)
	gapC, gapR := b.st.ColGap.of(w), b.st.RowGap.of(0)
	x0 := make([]float64, len(ws)+1)
	for i, v := range ws {
		x0[i+1] = x0[i] + v + gapC
	}
	rt := l.tracks(b, b.st.Rows, h, gapR, 0)
	for len(rt) < nr {
		rt = append(rt, track{auto, auto})
	}
	small, large := make([]float64, nr), make([]float64, nr)
	for _, c := range cells {
		k := c.b
		cw := x0[c.c+c.cs] - gapC - x0[c.c]
		k.edgesFor(cw)
		m := k.margins(cw)
		kw, ok := k.setSize(k.st.W, cw, k.bor.w()+k.pad.w())
		if !ok {
			kw = cw - m.w()
			if j := b.st.JustifyItems; j != "normal" && j != "stretch" && k.kind != kInline {
				mn, mx := l.ends(k)
				kw = math.Min(mx, math.Max(mn, kw))
			}
		}
		kh, ok := k.setSize(k.st.H, none, k.bor.h()+k.pad.h())
		if !ok {
			kh = none
		}
		l.size(k, k.clampW(kw, cw), kh, cw)
		if c.rs == 1 {
			v := k.h + m.h()
			large[c.r] = math.Max(large[c.r], v)
			if !k.scrolls() {
				small[c.r] = math.Max(small[c.r], v)
			}
		}
	}
	for _, c := range cells {
		if c.rs > 1 {
			have := gapR * float64(c.rs-1)
			for i := 0; i < c.rs; i++ {
				have += large[c.r+i]
			}
			if d := c.b.h - have; d > 0 {
				large[c.r+c.rs-1] += d
				small[c.r+c.rs-1] += d
			}
		}
	}
	hs := sizeTracks(rt, small, large, h, gapR)
	y0 := make([]float64, nr+1)
	for i, v := range hs {
		if i < nr {
			y0[i+1] = y0[i] + v + gapR
		}
	}
	for _, c := range cells {
		k := c.b
		cw, ch := x0[c.c+c.cs]-gapC-x0[c.c], y0[c.r+c.rs]-gapR-y0[c.r]
		m := k.margins(cw)
		how := b.st.AlignItems
		if k.kind != kInline && k.st.AlignSelf != "auto" {
			how = k.st.AlignSelf
		}
		dy, dx := 0.0, 0.0
		switch how {
		case "normal", "stretch":
			if _, ok := k.setSize(k.st.H, none, 0); !ok && k.kind != kInline && math.Abs(ch-m.h()-k.h) > 0.001 {
				l.size(k, k.w, k.clampH(ch-m.h(), ch), cw)
			}
		case "center":
			dy = (ch - m.h() - k.h) / 2
		case "end", "flex-end":
			dy = ch - m.h() - k.h
		}
		switch b.st.JustifyItems {
		case "center":
			dx = (cw - m.w() - k.w) / 2
		case "end":
			dx = cw - m.w() - k.w
		}
		if k.kind == kInline && b.st.JustifyItems == "center" && len(k.lines) > 0 {
			dx = 0
			mn := 0.0
			for _, ln := range k.lines {
				mn = math.Max(mn, ln.w)
			}
			dx = (cw - mn) / 2
		}
		k.x, k.y = b.bor.L+b.pad.L+x0[c.c]+m.L+dx, b.bor.T+b.pad.T+y0[c.r]+m.T+dy
	}
	if nr == 0 {
		return 0
	}
	return y0[nr] - gapR
}

// --- tables ---

func (l *layout) spacing(b *Box) float64 {
	if b.st.Collapse {
		return 0
	}
	return b.st.BSpace
}

// rows are a table's rows in the order they show.
func rowsOf(b *Box) []*Box {
	var out []*Box
	for _, pass := range []string{"table-header-group", "", "table-footer-group"} {
		for _, g := range b.kids {
			d := g.st.Display
			if g.kind == kRow && pass == "" {
				out = append(out, g)
			}
			if g.kind == kRowGroup && (d == pass || pass == "" && d == "table-row-group") {
				for _, r := range g.kids {
					if r.kind == kRow {
						out = append(out, r)
					}
				}
			}
		}
	}
	return out
}

func (l *layout) tableEnds(b *Box) {
	if b.cmin != nil {
		return
	}
	rows := rowsOf(b)
	n := 0
	for _, r := range rows {
		c := 0
		for _, k := range r.kids {
			c += k.spanOf()
		}
		if c > n {
			n = c
		}
	}
	b.cmin, b.cmax = make([]float64, n), make([]float64, n)
	for _, r := range rows {
		c := 0
		for _, k := range r.kids {
			s := k.spanOf()
			if s == 1 {
				mn, mx := l.ends(k)
				b.cmin[c], b.cmax[c] = math.Max(b.cmin[c], mn), math.Max(b.cmax[c], mx)
			}
			c += s
		}
	}
	for _, r := range rows {
		c := 0
		for _, k := range r.kids {
			s := k.spanOf()
			if s > 1 {
				mn, mx := l.ends(k)
				var hn, hx float64
				for i := c; i < c+s; i++ {
					hn, hx = hn+b.cmin[i], hx+b.cmax[i]
				}
				for i := c; i < c+s; i++ {
					b.cmin[i] += math.Max(0, mn-hn) / float64(s)
					b.cmax[i] += math.Max(0, mx-hx) / float64(s)
				}
			}
			c += s
		}
	}
	for i := range b.cmax {
		b.cmax[i] = math.Max(b.cmax[i], b.cmin[i])
	}
}

func (b *Box) spanOf() int {
	if b.span < 1 {
		return 1
	}
	return b.span
}

// colWidths shares w out among a table's columns, as browsers do: every
// column has its least width; then those with a share of the table grow to it,
// then those with a set width, then the others to what their text needs, and
// what is left goes to the others.
func (l *layout) colWidths(b *Box, w float64) []float64 {
	n := len(b.cmin)
	pct, set := make([]float64, n), make([]float64, n)
	a := applier{s: l.d.sheet, st: b.st}
	if b.e != nil {
		if g := b.e.first("colgroup"); g != nil {
			for i, c := range g.children("col") {
				for _, d := range parseDecls(c.Attr["style"]) {
					if v, ok := a.length(d.val); ok && d.prop == "width" && i < n {
						if v.Pct > 0 {
							pct[i] = v.Pct
						} else if !v.isAuto() {
							set[i] = v.Px
						}
					}
				}
			}
		}
	}
	rows := rowsOf(b)
	if b.st.TableFixed && len(rows) > 1 {
		rows = rows[:1]
	}
	for _, r := range rows {
		c := 0
		for _, k := range r.kids {
			if s := k.spanOf(); s == 1 && c < n {
				if k.st.W.Pct > 0 {
					pct[c] = math.Max(pct[c], k.st.W.Pct)
				} else if v, ok := k.setSize(k.st.W, none, k.st.Border.w()+k.st.Pad.L.of(0)+k.st.Pad.R.of(0)); ok {
					set[c] = math.Max(set[c], v)
				}
			}
			c += k.spanOf()
		}
	}
	if b.st.TableFixed {
		return fixedCols(pct, set, w)
	}
	out := append([]float64(nil), b.cmin...)
	left := w
	for _, v := range out {
		left -= v
	}
	shares := 100.0
	for i := range pct {
		pct[i] = math.Min(pct[i], shares)
		shares -= pct[i]
	}
	// grow takes one kind of column from its least width toward to.
	grow := func(is func(int) bool, to func(int) float64) {
		want := 0.0
		for i := range out {
			if is(i) {
				want += math.Max(0, to(i)-out[i])
			}
		}
		if want <= 0 || left <= 0 {
			return
		}
		f := math.Min(1, left/want)
		for i := range out {
			if is(i) {
				out[i] += f * math.Max(0, to(i)-out[i])
			}
		}
		left -= f * want
	}
	shared := func(i int) bool { return pct[i] > 0 }
	fixed := func(i int) bool { return pct[i] == 0 && set[i] > 0 }
	auto := func(i int) bool { return pct[i] == 0 && set[i] == 0 }
	grow(shared, func(i int) float64 { return pct[i] * w / 100 })
	grow(fixed, func(i int) float64 { return set[i] })
	grow(auto, func(i int) float64 { return b.cmax[i] })
	for _, is := range []func(int) bool{auto, fixed, shared} {
		sum, by := 0.0, out
		for i := range out {
			if is(i) {
				if sum += out[i]; shared(i) {
					by = pct
				}
			}
		}
		if left <= 0.01 || sum <= 0 {
			continue
		}
		sum = 0
		for i := range by {
			if is(i) {
				sum += by[i]
			}
		}
		add := make([]float64, n)
		for i := range out {
			if is(i) {
				add[i] = left * by[i] / sum
			}
		}
		for i := range out {
			out[i] += add[i]
		}
		break
	}
	return out
}

// fixedCols is table-layout: fixed: the first row's widths, and the rest
// shared evenly whatever the cells hold.
func fixedCols(pct, set []float64, w float64) []float64 {
	out := make([]float64, len(pct))
	left, free := w, 0
	for i := range out {
		if pct[i] > 0 {
			out[i] = pct[i] * w / 100
		} else if out[i] = set[i]; set[i] == 0 {
			free++
		}
		left -= out[i]
	}
	for i := range out {
		switch {
		case free > 0 && pct[i] == 0 && set[i] == 0:
			out[i] = math.Max(0, left) / float64(free)
		case free == 0 && left > 0 && w > left:
			out[i] *= w / (w - left)
		}
	}
	return out
}

func (l *layout) table(b *Box, w float64) float64 {
	l.tableEnds(b)
	s := l.spacing(b)
	n := len(b.cmin)
	b.cols = l.colWidths(b, w-s*float64(n+1))
	xs := make([]float64, n+1)
	xs[0] = s
	total := s
	for i, c := range b.cols {
		xs[i+1] = xs[i] + c + s
		total += c + s
	}
	if total > w+0.01 {
		b.w += total - w
		w = total
	}
	y := s
	place := func(r *Box) {
		r.w = w
		high := 0.0
		c := 0
		for _, k := range r.kids {
			e := c + k.spanOf()
			if e > n {
				e = n
			}
			kw := xs[e] - s - xs[c]
			k.edgesFor(kw)
			l.size(k, kw, none, kw)
			k.h = k.nat
			k.x, k.y = xs[c], 0
			high = math.Max(high, k.h)
			c = e
		}
		if v, ok := r.setSize(r.st.H, none, 0); ok {
			high = math.Max(high, v)
		}
		for _, k := range r.kids {
			if v, ok := k.setSize(k.st.H, none, k.bor.h()+k.pad.h()); ok {
				high = math.Max(high, v)
			}
		}
		for _, k := range r.kids {
			k.dy = 0
			switch k.st.VAlign {
			case "middle":
				k.dy = (high - k.h) / 2
			case "bottom":
				k.dy = high - k.h
			}
			// The cell fills its row; its own size stays known.
			k.h = high
		}
		r.h = high
	}
	for _, pass := range []string{"table-header-group", "", "table-footer-group"} {
		for _, g := range b.kids {
			switch {
			case g.kind == kRow && pass == "":
				place(g)
				g.x, g.y = b.bor.L+b.pad.L, b.bor.T+b.pad.T+y
				y += g.h + s
			case g.kind == kRowGroup && (g.st.Display == pass || pass == "" && g.st.Display == "table-row-group"):
				g.x, g.y, g.w = b.bor.L+b.pad.L, b.bor.T+b.pad.T+y, w
				gy := 0.0
				for _, r := range g.kids {
					if r.kind != kRow {
						continue
					}
					place(r)
					r.x, r.y = 0, gy
					gy += r.h + s
				}
				g.h = math.Max(0, gy-s)
				g.extW, g.extH = w, g.h
				y += gy
			case pass == "" && g.kind != kRow && g.kind != kRowGroup:
				l.blockChild(g, w, none) // a caption
				g.x, g.y = 0, y
				y += g.h
			}
		}
	}
	return y
}
