package nativeui

import "math"

// Axis is a Box's main direction.
type Axis int

const (
	AxisRow Axis = iota
	AxisColumn
)

// Align is cross-axis (align-items) or main-axis (justify-content) placement.
type Align int

const (
	AlignStretch Align = iota
	AlignStart
	AlignCenter
	AlignEnd
	AlignBetween // justify-content: space-between
)

// Style is the box decoration a CSS rule gives an element.
type Style struct {
	Background Color
	// GradTo, when set, makes the background a CSS linear-gradient of Deg
	// degrees from Background to GradTo.
	GradTo  Color
	Deg     float64
	Border  Color
	BorderW float64
	Radius  float64
	// BorderSides draws only some sides (top, right, bottom, left) when set.
	BorderSides *[4]bool
	// Dashed draws the border in dashes.
	Dashed  bool
	Padding Insets
	// Content, when set, fills the part inside the padding.
	Content Color
}

// Paint draws the style into r.
func (s Style) Paint(c Canvas, r Rect) {
	if s.GradTo.A > 0 {
		FillGradient(c, r, s.Radius, s.Radius, s.Radius, s.Radius, s.Deg, s.Background, s.GradTo)
	} else if s.Background.A > 0 {
		if s.Radius > 0 {
			c.FillRoundRect(r, s.Radius, s.Background)
		} else {
			c.FillRect(r, s.Background)
		}
	}
	if s.Content.A > 0 {
		c.FillRect(r.Inset(s.Padding), s.Content)
	}
	if s.Border.A == 0 || s.BorderW <= 0 {
		return
	}
	if s.Dashed {
		strokeDashedRound(c, r, s.Radius, s.Border)
		return
	}
	if s.BorderSides == nil {
		c.StrokeRoundRect(r, s.Radius, s.BorderW, s.Border)
		return
	}
	b, w := *s.BorderSides, s.BorderW
	if b[0] {
		c.FillRect(Rect{r.X, r.Y, r.W, w}, s.Border)
	}
	if b[1] {
		c.FillRect(Rect{r.Right() - w, r.Y, w, r.H}, s.Border)
	}
	if b[2] {
		c.FillRect(Rect{r.X, r.Bottom() - w, r.W, w}, s.Border)
	}
	if b[3] {
		c.FillRect(Rect{r.X, r.Y, w, r.H}, s.Border)
	}
}

// Sides returns a BorderSides value.
func Sides(top, right, bottom, left bool) *[4]bool { return &[4]bool{top, right, bottom, left} }

// Box is a flex container (display:flex with gap), the building block of every page.
type Box struct {
	Node
	// Bleed is how far children may draw past the edges, for an outline
	// around one of them.
	Bleed float64
	Axis  Axis
	Gap   float64
	// GapFn, when set on a column, is the space over each child but the
	// first, in place of Gap (CSS margin-top per kind of child).
	GapFn   func(x *Ctx, w Widget) float64
	Align   Align // align-items
	Justify Align // justify-content (AlignStart, AlignCenter, AlignEnd, AlignBetween)
	Wrap    bool
	// SpaceOver leaves a wrapping row's spacers out in a window up to this
	// wide, so what follows them starts at the left (margin-left: 0).
	SpaceOver float64
	// RowGap, when set, is the gap between wrapped lines (CSS row-gap);
	// Gap stays the gap between items on a line.
	RowGap float64
	Style  Style
	// StyleFn, when set, picks the style at paint time (for theme-dependent boxes).
	StyleFn func(x *Ctx) Style
	// OnClick makes the whole box a click target.
	OnClick func()
	// LeftFrom is the first child beside a details pane docked right; nil
	// means the first that grows (the list). Those before it stay above.
	LeftFrom Widget
	// beside marks one of the two columns made for a pane docked right.
	beside bool
}

// HBox and VBox make rows and columns.
func HBox(gap float64, children ...Widget) *Box {
	return &Box{Node: Node{Children: children}, Axis: AxisRow, Gap: gap, Align: AlignCenter}
}
func VBox(gap float64, children ...Widget) *Box {
	return &Box{Node: Node{Children: children}, Axis: AxisColumn, Gap: gap}
}

func (b *Box) style(x *Ctx) Style {
	if b.StyleFn != nil {
		return b.StyleFn(x)
	}
	return b.Style
}

func (b *Box) main(s Size) float64 {
	if b.Axis == AxisRow {
		return s.W
	}
	return s.H
}
func (b *Box) cross(s Size) float64 {
	if b.Axis == AxisRow {
		return s.H
	}
	return s.W
}

// gapOver is the space before a child that isn't the first.
func (b *Box) gapOver(x *Ctx, c Widget) float64 {
	if b.GapFn != nil && b.Axis == AxisColumn {
		if own := c.Base().Above; own != 0 {
			return math.Max(0, own)
		}
		return b.GapFn(x, c)
	}
	return b.Gap
}

func (b *Box) visible() []Widget {
	out := make([]Widget, 0, len(b.Children))
	for _, c := range b.Children {
		if Visible(c) {
			out = append(out, c)
		}
	}
	return out
}

func (b *Box) Measure(x *Ctx, avail Size) Size {
	st := b.style(x)
	pad := st.Padding
	in := Size{avail.W - pad.Left - pad.Right, avail.H - pad.Top - pad.Bottom}
	kids := b.visible()
	var mainSum, crossMax float64
	if b.Wrap && b.Axis == AxisRow && !math.IsInf(in.W, 1) {
		lines := b.wrapLines(x, kids, in.W)
		widest, total := 0.0, 0.0
		for i, l := range lines {
			widest = math.Max(widest, l.used)
			total += l.h
			if i > 0 {
				total += b.rowGap()
			}
		}
		return Size{widest + pad.Left + pad.Right, total + pad.Top + pad.Bottom}
	}
	for i, c := range kids {
		s := MeasureOf(x, c, in)
		mainSum += b.main(s)
		if i > 0 {
			mainSum += b.gapOver(x, c)
		}
		crossMax = math.Max(crossMax, b.cross(s))
	}
	if b.Axis == AxisRow {
		// Heights come from the widths the row will really give its
		// children, as Layout does: a wrapping label measured alone at the
		// full width would report fewer lines than it shows beside others.
		if !math.IsInf(in.W, 1) && in.W > 0 {
			sizes, mains := b.rowMains(x, kids, in)
			crossMax = 0
			for i, c := range kids {
				crossMax = math.Max(crossMax, b.rowHeight(x, c, sizes[i], mains[i], in.H))
			}
		}
		return Size{mainSum + pad.Left + pad.Right, crossMax + pad.Top + pad.Bottom}
	}
	return Size{crossMax + pad.Left + pad.Right, mainSum + pad.Top + pad.Bottom}
}

// wraps reports whether w gets taller when it is narrower (a wrapping label,
// or a column or wrapping row holding one), so a row may shrink it as CSS's
// flex-shrink does instead of letting it run past the row's end.
func wraps(w Widget) bool {
	if n := w.Base(); n.FixedW > 0 || n.MinW > 0 {
		return false // a set width (or minimum) is kept, as flex-shrink:0 does
	}
	switch v := w.(type) {
	case *Label:
		return v.Wrap
	case *Box:
		for _, c := range v.Children {
			if Visible(c) && wraps(c) {
				return true
			}
		}
	}
	return false
}

func shrinks(w Widget) bool { b := w.Base(); return b.Grow > 0 || b.Shrink || wraps(w) }

// rowMains measures a row's children at their natural widths and returns the
// width each one gets in a row in.W wide (grow share added, overflow taken
// from shrinkable children in proportion).
func (b *Box) rowMains(x *Ctx, kids []Widget, in Size) ([]Size, []float64) {
	sizes := make([]Size, len(kids))
	mains := make([]float64, len(kids))
	total, grow := 0.0, 0.0
	for i, c := range kids {
		sizes[i] = MeasureOf(x, c, Size{math.Inf(1), in.H})
		if math.IsInf(sizes[i].W, 0) || math.IsNaN(sizes[i].W) {
			sizes[i].W = 0
		}
		if math.IsInf(sizes[i].H, 0) || math.IsNaN(sizes[i].H) {
			sizes[i].H = 0
		}
		mains[i] = sizes[i].W
		total += sizes[i].W
		grow += c.Base().Grow
	}
	total += b.Gap * float64(len(kids)-1)
	space := in.W - total
	if space < 0 {
		var shrinkable float64
		for i, c := range kids {
			if shrinks(c) {
				shrinkable += mains[i]
			}
		}
		if shrinkable > 0 {
			f := math.Max(0, 1+space/shrinkable)
			for i, c := range kids {
				if shrinks(c) {
					mains[i] *= f
				}
			}
		}
	} else if grow > 0 {
		for i, c := range kids {
			mains[i] += space * c.Base().Grow / grow
			if mx := c.Base().MaxW; mx > 0 && b.Axis == AxisRow && mains[i] > mx {
				mains[i] = mx // flex growth stops at max-width
			}
		}
	}
	return sizes, mains
}

// rowHeight is a row child's height at the width it gets.
func (b *Box) rowHeight(x *Ctx, c Widget, natural Size, w, availH float64) float64 {
	if math.Abs(w-natural.W) < 0.5 {
		return natural.H
	}
	h := MeasureOf(x, c, Size{w, availH}).H
	if math.IsInf(h, 0) || math.IsNaN(h) {
		return natural.H
	}
	return h
}

func (b *Box) Layout(x *Ctx, r Rect) {
	b.Bounds = r
	st := b.style(x)
	in := r.Inset(st.Padding)
	kids := b.visible()
	if len(kids) == 0 {
		return
	}
	if p := b.sizedPane(); p != nil && b.Axis == AxisColumn && !b.beside {
		p.page.room = Size{in.W, r.H}
		p.page.short = x.UI != nil && x.UI.size.H < 700
		if p.dockedRight(x) {
			b.layoutBeside(x, in, p)
			return
		}
	}
	if b.Wrap && b.Axis == AxisRow {
		b.layoutWrap(x, in, kids)
		return
	}
	sizes := make([]Size, len(kids))
	total, grow := 0.0, 0.0
	avail := Size{in.W, in.H}
	if b.Axis == AxisRow {
		avail.W = math.Inf(1)
	} else {
		avail.H = math.Inf(1)
	}
	for i, c := range kids {
		sizes[i] = MeasureOf(x, c, avail)
		// A child that fills whatever it is given reports an infinite size
		// along the free axis: it takes no space until the grow share.
		if math.IsInf(sizes[i].W, 0) || math.IsNaN(sizes[i].W) {
			sizes[i].W = 0
		}
		if math.IsInf(sizes[i].H, 0) || math.IsNaN(sizes[i].H) {
			sizes[i].H = 0
		}
		total += b.main(sizes[i])
		grow += c.Base().Grow
	}
	natural := append([]Size(nil), sizes...)
	for _, c := range kids[1:] {
		total += b.gapOver(x, c)
	}
	space := b.main(Size{in.W, in.H}) - total
	// Shrink: take overflow from Grow/Shrink children first, in proportion.
	if space < 0 && b.Axis == AxisColumn {
		// A column gives way from its growing children first (the list
		// over a details pane), then from those that may shrink, so the
		// fixed lines under them (a count, a selection bar) stay whole.
		grows := func(c Widget) bool { return c.Base().Grow > 0 }
		gives := func(c Widget) bool { return c.Base().Grow == 0 && c.Base().Shrink }
		for step, pick := range []func(c Widget) bool{grows, gives, grows, gives} {
			// A child may keep a floor (a list keeps a few rows, a details
			// pane its first lines). When the floors alone don't fit, the
			// last two steps go down to the least each can show.
			floor := make([]float64, len(kids))
			var shrinkable float64
			for i, c := range kids {
				if pick(c) {
					if fl, ok := c.(interface{ ShrinkFloor(least bool) float64 }); ok {
						floor[i] = math.Min(sizes[i].H, fl.ShrinkFloor(step > 1))
					}
					shrinkable += sizes[i].H - floor[i]
				}
			}
			if shrinkable <= 0 || space >= 0 {
				continue
			}
			f := math.Max(0, 1+space/shrinkable)
			for i, c := range kids {
				if pick(c) {
					sizes[i].H = floor[i] + (sizes[i].H-floor[i])*f
				}
			}
			space = math.Min(0, space+shrinkable)
		}
		space = 0
	} else if space < 0 {
		var shrinkable float64
		for i, c := range kids {
			if c.Base().Grow > 0 || c.Base().Shrink || (b.Axis == AxisRow && wraps(c)) {
				shrinkable += b.main(sizes[i])
			}
		}
		if shrinkable > 0 {
			f := math.Max(0, 1+space/shrinkable)
			for i, c := range kids {
				if c.Base().Grow > 0 || c.Base().Shrink || (b.Axis == AxisRow && wraps(c)) {
					sizes[i].W *= f
				}
			}
			space = 0
		}
	}
	pos := b.main(Size{in.X, in.Y})
	between := 0.0
	if grow == 0 && space > 0 {
		switch b.Justify {
		case AlignCenter:
			pos += space / 2
		case AlignEnd:
			pos += space
		case AlignBetween:
			if len(kids) > 1 {
				between = space / float64(len(kids)-1)
			}
		}
	}
	crossSize := b.cross(Size{in.W, in.H})
	crossStart := b.cross(Size{in.X, in.Y})
	for i, c := range kids {
		if i > 0 {
			pos += b.gapOver(x, c) + between
		}
		m := b.main(sizes[i])
		if grow > 0 && space > 0 {
			m += space * c.Base().Grow / grow
			if mx := c.Base().MaxW; mx > 0 && b.Axis == AxisRow && m > mx {
				m = mx // flex growth stops at max-width
			}
		}
		cs := b.cross(sizes[i])
		if b.Axis == AxisRow {
			cs = b.rowHeight(x, c, natural[i], m, in.H)
		}
		co := crossStart
		align := b.Align
		if own := c.Base().AlignSelf; own != AlignStretch {
			align = own
		}
		switch align {
		case AlignStretch:
			cs = crossSize
		case AlignCenter:
			co += (crossSize - cs) / 2
		case AlignEnd:
			co += crossSize - cs
		}
		if cs > crossSize {
			cs = crossSize
		}
		var cr Rect
		if b.Axis == AxisRow {
			cr = Rect{pos, co, m, cs}
		} else {
			cr = Rect{co, pos, cs, m}
		}
		c.Layout(x, cr)
		pos += m
	}
}

// leastH is the height a column can't go under without cutting its parts
// off: its fixed parts whole, and those that give way at their floor. It is
// 0 where nothing says (no part with a floor, or a pane beside the list).
func (b *Box) leastH(x *Ctx, w float64, least bool) float64 {
	kids := b.visible()
	if len(kids) == 0 {
		return 0
	}
	if p := b.sizedPane(); p != nil && p.dockedRight(x) {
		return 0
	}
	pad := b.style(x).Padding
	in := Size{w - pad.Left - pad.Right, math.Inf(1)}
	h, floors := pad.Top+pad.Bottom, false
	for i, c := range kids {
		if i > 0 {
			h += b.gapOver(x, c)
		}
		m := MeasureOf(x, c, in).H
		if math.IsInf(m, 0) || math.IsNaN(m) {
			m = 0
		}
		if c.Base().Grow > 0 || c.Base().Shrink {
			fl, ok := c.(interface{ ShrinkFloor(least bool) float64 })
			if !ok {
				continue
			}
			floors = true
			if f := fl.ShrinkFloor(least); m > 0 {
				m = math.Min(m, f)
			} else if !math.IsInf(f, 0) {
				m = f
			}
		}
		h += m
	}
	if !floors {
		return 0
	}
	return h
}

func (b *Box) rowGap() float64 {
	if b.RowGap > 0 {
		return b.RowGap
	}
	return b.Gap
}

type wrapItem struct {
	w      Widget
	s      Size
	spacer bool
}

type wrapLine struct {
	items   []wrapItem
	used, h float64
}

// wrapLines breaks kids into flex-wrap lines of width w. A Spacer stays with
// the item after it and later takes the rest of its line, as a following
// item's margin-left:auto does.
func (b *Box) wrapLines(x *Ctx, kids []Widget, w float64) []wrapLine {
	if b.SpaceOver > 0 && x.ViewW() <= b.SpaceOver {
		all := kids
		kids = nil
		for _, c := range all {
			if _, sp := c.(*spacer); !sp {
				kids = append(kids, c)
			}
		}
	}
	var lines []wrapLine
	cur := wrapLine{}
	add := func(it wrapItem) {
		if len(cur.items) > 0 && !it.spacer && !cur.items[len(cur.items)-1].spacer {
			cur.used += b.Gap
		}
		cur.items = append(cur.items, it)
		cur.used += it.s.W
		cur.h = math.Max(cur.h, it.s.H)
	}
	next := func() {
		b.growHeights(x, &cur, w)
		lines = append(lines, cur)
		cur = wrapLine{}
	}
	items := make([]wrapItem, len(kids))
	for i, c := range kids {
		_, sp := c.(*spacer)
		items[i] = wrapItem{w: c, spacer: sp}
		if !sp {
			s := MeasureOf(x, c, Size{w, math.Inf(1)})
			if wrapGrows(c) {
				s.W = c.Base().MinW
			}
			s.W = math.Min(s.W, w)
			items[i].s = s
		}
	}
	for i, it := range items {
		need := it.s.W
		if it.spacer && i+1 < len(items) {
			need = items[i+1].s.W
		}
		if len(cur.items) > 0 && cur.used+b.Gap+need > w {
			next()
		}
		add(it)
	}
	if len(cur.items) > 0 {
		next()
	}
	return lines
}

// growHeights measures wrapping text that takes a share of the line again at
// the width it gets there: at the whole line's width it has fewer lines.
func (b *Box) growHeights(x *Ctx, l *wrapLine, w float64) {
	grow := 0.0
	for _, it := range l.items {
		if it.spacer {
			return
		}
		if wrapGrows(it.w) {
			grow += it.w.Base().Grow
		}
	}
	free := math.Max(0, w-l.used)
	for i, it := range l.items {
		if t, ok := it.w.(*Label); ok && t.Wrap && wrapGrows(t) {
			l.items[i].s.H = MeasureOf(x, t, Size{it.s.W + free*t.Grow/grow, math.Inf(1)}).H
		}
	}
	l.h = 0
	for _, it := range l.items {
		l.h = math.Max(l.h, it.s.H)
	}
}

// wrapGrows says c takes a share of its line's spare room (flex: 1 1 with a
// min-width, which is what it needs to stay on the line).
func wrapGrows(c Widget) bool { return c.Base().Grow > 0 && c.Base().MinW > 0 }

func (b *Box) layoutWrap(x *Ctx, in Rect, kids []Widget) {
	py := in.Y
	for _, l := range b.wrapLines(x, kids, in.W) {
		spacers, grow := 0, 0.0
		for _, it := range l.items {
			if it.spacer {
				spacers++
			} else if wrapGrows(it.w) {
				grow += it.w.Base().Grow
			}
		}
		if free := in.W - l.used; spacers == 0 && grow > 0 && free > 0 {
			for i, it := range l.items {
				if wrapGrows(it.w) {
					give := free * it.w.Base().Grow / grow
					if mx := it.w.Base().MaxW; mx > 0 {
						give = math.Min(give, math.Max(0, mx-it.s.W)) // max-width
					}
					l.items[i].s.W += give
					l.used += give
				}
			}
		}
		px := in.X
		if free := in.W - l.used; spacers == 0 && free > 0 {
			switch b.Justify {
			case AlignCenter:
				px += free / 2
			case AlignEnd:
				px += free
			}
		}
		for i, it := range l.items {
			if i > 0 && !it.spacer && !l.items[i-1].spacer {
				px += b.Gap
			}
			s := it.s
			if it.spacer {
				s.W = math.Max(0, in.W-l.used) / float64(spacers)
			}
			y := py
			switch b.Align {
			case AlignCenter:
				y += (l.h - s.H) / 2
			case AlignEnd:
				y += l.h - s.H
			}
			it.w.Layout(x, Rect{px, y, s.W, s.H})
			px += s.W
		}
		py += l.h + b.rowGap()
	}
}

func (b *Box) Paint(x *Ctx, c Canvas) {
	st := b.style(x)
	st.Paint(c, b.Bounds)
	c.PushClip(b.Bounds.Inset(Uniform(-b.Bleed)))
	PaintChildren(x, c, &b.Node)
	c.PopClip()
}

func (b *Box) Event(x *Ctx, e *Event) bool {
	if b.OnClick != nil && e.Kind == MouseUp && e.Button == ButtonLeft && b.Bounds.Contains(e.Pos) {
		b.OnClick()
		return true
	}
	return b.OnClick != nil && e.Kind == MouseDown
}

// Spacer grows to fill the remaining space in a Box.
func Spacer() Widget { return &spacer{Node: Node{Grow: 1}} }

type spacer struct{ Node }

func (s *spacer) Measure(*Ctx, Size) Size { return Size{} }
func (s *spacer) Layout(_ *Ctx, r Rect)   { s.Bounds = r }
func (s *spacer) Paint(*Ctx, Canvas)      {}
func (s *spacer) Event(*Ctx, *Event) bool { return false }

// Fixed is a widget of a fixed size that paints with a function (separators, swatches).
type Fixed struct {
	Node
	PaintFn func(x *Ctx, c Canvas, r Rect)
}

func (f *Fixed) Measure(*Ctx, Size) Size { return Size{f.FixedW, f.FixedH} }
func (f *Fixed) Layout(_ *Ctx, r Rect)   { f.Bounds = r }
func (f *Fixed) Paint(x *Ctx, c Canvas) {
	if f.PaintFn != nil {
		f.PaintFn(x, c, f.Bounds)
	}
}
func (f *Fixed) Event(*Ctx, *Event) bool { return false }
