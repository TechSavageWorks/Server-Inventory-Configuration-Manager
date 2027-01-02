package htmlview

import (
	"math"
	"strings"
	"time"
	"unicode"

	ui "serverinventory/src/app/nativeui"
)

// View is a report on the screen.
type View struct {
	ui.Node
	Doc *Doc
	// Report is the report's own program over the page: its navigation,
	// filters, sorting and copy buttons.
	Report Program
	// Print hears the report's print buttons.
	Print func()
	// Resized hears that the view has another size, once it is laid out.
	Resized func()
	// Matches are the marks of the last search, Current the one shown.
	Matches []*Elem
	Current int
	// Query is what was last searched for.
	Query string

	size    ui.Size
	told    ui.Size
	ctx     *ui.Ctx
	hits    []hit
	bars    []bar
	hover   []*Elem
	press   *Elem
	drag    *bar
	grab    float64
	texts   []textAt
	sel     [2]spot
	picking bool
	parts   []*Elem
	ring    *Elem
	ringAt  time.Time
	// laid counts the layouts, for tests.
	laid int
	// pending are a program's jobs for after the next layout.
	pending []func()
}

// Program is what a report's script does, ported.
type Program interface {
	// Key hears a key no field took; true means it was used.
	Key(e *ui.Event) bool
	// Over hears the element under the pointer change (nil when it leaves).
	Over(e *Elem)
}

// spot is a place in the page's text: the item's order and a byte in it.
type spot struct{ ord, off int }

type textAt struct {
	it  *item
	box *Box
}

// control is the toolkit's field an <input> or <select> is typed in.
type control struct {
	text *ui.TextField
	pick *ui.Select
}

func (c *control) widget() ui.Widget {
	if c.text != nil {
		return c.text
	}
	return c.pick
}

// NewView shows a page.
func NewView(d *Doc) *View {
	v := &View{Doc: d}
	v.Focusable, v.Label = true, "Report"
	return v
}

// Value and SetValue are what a field holds.
func (e *Elem) Value() string {
	e.doc.fieldFor(e)
	switch {
	case e.field == nil:
		return e.Attr["value"]
	case e.field.text != nil:
		return e.field.text.Value
	}
	return e.field.pick.Value
}

func (e *Elem) SetValue(s string) {
	e.doc.fieldFor(e)
	switch {
	case e.field == nil:
		e.Attr["value"] = s
	case e.field.text != nil:
		e.field.text.SetValue(s)
	default:
		e.field.pick.Value = s
	}
}

func (e *Elem) checkbox() bool { return e.Attr["type"] == "checkbox" || e.Attr["type"] == "radio" }

// fieldFor makes the control behind a field, once.
func (d *Doc) fieldFor(e *Elem) {
	if e.field != nil || e.checkbox() {
		return
	}
	label := e.Attr["aria-label"]
	if label == "" {
		label = e.Attr["placeholder"]
	}
	if label == "" && e.Parent != nil && e.Parent.Tag == "label" {
		label = collapse(e.Parent.TextContent())
	}
	if e.Tag == "select" {
		var opts []ui.Option
		val := ""
		for i, o := range e.All("option") {
			v, ok := o.Attr["value"]
			t := collapse(o.TextContent())
			if !ok {
				v = t
			}
			opts = append(opts, ui.Option{Value: v, Text: t})
			if i == 0 || o.hasAttr("selected") {
				val = v
			}
		}
		s := ui.NewSelect(opts, val, func(string) {
			if e.input != nil {
				e.input()
			}
		})
		s.PageLook, s.Label = true, label
		e.field = &control{pick: s}
		return
	}
	f := ui.NewTextField(e.Attr["placeholder"], func(string) {
		if e.input != nil {
			e.input()
		}
	})
	f.Bare, f.Label = true, label
	f.SetValue(e.Attr["value"])
	f.ReadOnly = e.hasAttr("readonly")
	f.Clear = e.Attr["type"] == "search"
	e.field = &control{text: f}
}

// --- layout ---

func (v *View) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (v *View) Layout(x *ui.Ctx, r ui.Rect) {
	v.Bounds, v.ctx = r, x
	v.fresh(x)
}

// light is the context a report is drawn in: its colors are its own, light
// also in the dark theme, as in the browser.
func light(x *ui.Ctx) *ui.Ctx {
	y := *x
	y.Theme = ui.Light
	y.Theme.Accent, y.Theme.Primary = x.Theme.Accent, x.Theme.Primary
	return &y
}

// fresh lays the page out again if it or its room changed.
func (v *View) fresh(x *ui.Ctx) {
	d := v.Doc
	size := ui.Size{W: v.Bounds.W, H: v.Bounds.H}
	if size.W <= 0 || size.H <= 0 {
		return
	}
	if size != v.size {
		v.size = size
		d.sheet.setView(size.W, size.H, d.sheet.containerW)
		d.sheet.shared = map[styleKey]*Style{}
		d.Root.restyle()
	}
	for i := 0; i < 4 && d.changed; i++ {
		d.changed = false
		l := &layout{x: x, d: d}
		b := d.boxOf(d.Root)
		l.size(b, size.W, size.H, size.W)
		v.laid++
		v.link(b)
		if l.container > 0 && l.container != d.sheet.containerW && d.sheet.setView(size.W, size.H, l.container) {
			d.sheet.shared = map[styleKey]*Style{}
			d.Root.restyle()
			continue
		}
		if v.Resized != nil && v.told != size {
			v.told = size
			v.Resized()
			if d.changed {
				continue
			}
		}
		run := v.pending
		v.pending = nil
		for _, fn := range run {
			fn()
		}
	}
}

// later runs fn once the page is laid out with the changes made so far.
func (v *View) later(fn func()) {
	if !v.Doc.changed && v.ctx != nil {
		fn()
		return
	}
	if v.ctx == nil || v.size.W <= 0 {
		v.pending = append(v.pending, fn)
		return
	}
	v.pending = append(v.pending, fn)
	v.fresh(v.ctx)
}

// link tells each box what holds it and numbers the text, for places on the
// page and for selecting.
func (v *View) link(b *Box) {
	old := v.texts
	v.texts = nil
	v.parts = nil
	var walk func(b, up *Box)
	walk = func(b, up *Box) {
		b.up = up
		b.stickyX, b.stickyY = false, false
		if b.kind != kInline && b.st.Position == "sticky" {
			b.stickyX, b.stickyY = !b.st.Left.isAuto(), !b.st.Top.isAuto()
		}
		if b.e != nil {
			mx, my := b.most()
			if b.scrolls() {
				b.e.scrollX, b.e.scrollY = math.Max(0, math.Min(mx, b.e.scrollX)), math.Max(0, math.Min(my, b.e.scrollY))
			}
			if b.e.pressable() {
				v.parts = append(v.parts, b.e)
			}
		}
		for _, it := range b.items {
			switch it.kind {
			case iText:
				if it.st.Select && it.pseudo == "" {
					it.ord = len(v.texts)
					v.texts = append(v.texts, textAt{it, b})
				} else {
					it.ord = -1
				}
			case iOpen:
				if it.pseudo == "" {
					it.e.inline = b
					if it.e.pressable() {
						v.parts = append(v.parts, it.e)
					}
				}
			case iBox:
				walk(it.box, b)
				b.stickyX, b.stickyY = b.stickyX || it.box.stickyX, b.stickyY || it.box.stickyY
			}
		}
		for _, k := range b.kids {
			walk(k, b)
			if !b.scrolls() {
				b.stickyX, b.stickyY = b.stickyX || k.stickyX, b.stickyY || k.stickyY
			}
		}
		for _, k := range b.abs {
			walk(k, b)
		}
	}
	walk(b, nil)
	if v.sel[0] != v.sel[1] {
		// A selection stays only on the same text.
		lo, hi := v.order()
		if hi.ord >= len(old) || hi.ord >= len(v.texts) || old[lo.ord].it != v.texts[lo.ord].it || old[hi.ord].it != v.texts[hi.ord].it {
			v.sel = [2]spot{}
		}
	}
}

func (e *Elem) pressable() bool {
	if e.Disabled() {
		return false
	}
	switch e.Tag {
	case "button", "summary":
		return true
	case "a":
		return e.hasAttr("href")
	case "input":
		return e.checkbox()
	}
	return e.click != nil && e.hasAttr("tabindex")
}

// Rect is where e shows on the screen; ok is false when it doesn't.
func (v *View) Rect(e *Elem) (r ui.Rect, ok bool) {
	b := e.box
	if b == nil && e.inline != nil && e.Tag != "" {
		b = e.inline
		found := false
		for _, ln := range b.lines {
			for _, f := range ln.frags {
				if f.open && f.it.e == e && f.it.pseudo == "" {
					q := ui.Rect{X: f.x, Y: ln.y, W: math.Max(f.w, 1), H: ln.h}
					if !found {
						r, found = q, true
					} else {
						r = r.Union(q)
					}
				}
			}
		}
		if !found {
			return r, false
		}
	} else if b == nil {
		return r, false
	} else {
		r = ui.Rect{W: b.w, H: b.h}
	}
	root := v.Doc.Root.box
	for {
		r = r.Offset(b.x, b.y)
		up := b.up
		if up == nil {
			return r.Offset(v.Bounds.X, v.Bounds.Y), b == root
		}
		r = r.Offset(0, up.dy)
		if up.e != nil && up.scrolls() {
			r = r.Offset(-up.e.scrollX, -up.e.scrollY)
		}
		b = up
	}
}

// Shown reports whether e takes part in the layout.
func (v *View) Shown(e *Elem) bool { _, ok := v.Rect(e); return ok }

// scroller is the nearest box round b that scrolls.
func scroller(b *Box) *Box {
	for b = b.up; b != nil; b = b.up {
		if b.e != nil && b.scrolls() && b.st.OverY != "hidden" {
			return b
		}
	}
	return nil
}

// ScrollTo moves every area round e so it shows: at its top (start), in the
// middle (center) or just inside (nearest).
func (v *View) ScrollTo(e *Elem, where string) {
	v.later(func() {
		b := e.box
		if b == nil {
			b = e.inline
		}
		if b == nil {
			return
		}
		margin := 0.0
		if st := e.style; st != nil {
			margin = st.ScrollMargin
		}
		if e.box == nil && b.e != nil && b.scrolls() {
			b = &Box{up: b, st: b.st}
		}
		for s := scroller(b); s != nil; s = scroller(s) {
			r, ok := v.Rect(e)
			q, ok2 := v.Rect(s.e)
			if !ok || !ok2 {
				return
			}
			q = q.Inset(ui.Insets{Top: s.bor.T, Left: s.bor.L, Right: s.bor.R + barW*boolF(s.barY), Bottom: s.bor.B + barW*boolF(s.barX)})
			dy := 0.0
			switch {
			case where == "center":
				dy = r.Y + r.H/2 - q.Y - q.H/2
			case where == "start":
				dy = r.Y - margin - q.Y
			case r.Y < q.Y:
				dy = r.Y - q.Y
			case r.Bottom() > q.Bottom():
				dy = math.Min(r.Bottom()-q.Bottom(), r.Y-q.Y)
			}
			dx := 0.0
			if r.X < q.X {
				dx = r.X - q.X
			} else if r.Right() > q.Right() {
				dx = math.Min(r.Right()-q.Right(), r.X-q.X)
			}
			v.scrollBy(s, dx, dy)
		}
	})
}

// scrollBy scrolls a box; false when it was at its end.
func (v *View) scrollBy(b *Box, dx, dy float64) bool {
	if b == nil {
		return false
	}
	mx, my := b.most()
	if b.st.OverX == "hidden" {
		mx = 0
	}
	if b.st.OverY == "hidden" {
		my = 0
	}
	x, y := math.Max(0, math.Min(mx, b.e.scrollX+dx)), math.Max(0, math.Min(my, b.e.scrollY+dy))
	if x == b.e.scrollX && y == b.e.scrollY {
		return false
	}
	b.e.scrollX, b.e.scrollY = x, y
	if fn := v.Doc.onScroll[b.e]; fn != nil {
		fn()
	}
	if v.ctx != nil {
		v.ctx.Invalidate()
	}
	return true
}

// SetScroll scrolls e's box to y.
func (v *View) SetScroll(e *Elem, y float64) {
	v.later(func() {
		if e.box != nil {
			v.scrollBy(e.box, 0, y-e.scrollY)
		}
	})
}

// --- painting ---

func (v *View) Paint(x *ui.Ctx, c ui.Canvas) {
	v.ctx = x
	v.fresh(x)
	b := v.Doc.Root.box
	if b == nil {
		return
	}
	for _, k := range v.Children {
		k.Base().Hidden = true
	}
	v.Children = v.Children[:0]
	p := &painter{x: light(x), c: c, v: v, sel: v.sel}
	if v.sel[0] != v.sel[1] {
		p.sel[0], p.sel[1] = v.order()
	}
	p.paintRoot(b, v.Bounds)
	v.hits, v.bars = p.hits, p.bars
	v.paintRing(x, c)
}

// after runs fn later on the window's thread.
func (v *View) after(d time.Duration, fn func()) {
	if v.ctx == nil || v.ctx.Host == nil {
		return
	}
	x := v.ctx
	x.Host.After(d, func() {
		fn()
		x.Invalidate()
	})
}

// flash rings the place a link went to for a moment (.flash).
func (v *View) flash(e *Elem) {
	if v.ctx == nil || !ui.Motion.Allowed() {
		return
	}
	v.ring, v.ringAt = e, time.Now()
	v.ctx.Invalidate()
}

const ringTime = 1600 * time.Millisecond

func (v *View) paintRing(x *ui.Ctx, c ui.Canvas) {
	if v.ring == nil {
		return
	}
	t := float64(time.Since(v.ringAt)) / float64(ringTime)
	r, ok := v.Rect(v.ring)
	if t >= 1 || !ok {
		v.ring = nil
		return
	}
	rad := 0.0
	if st := v.ring.style; st != nil {
		rad = st.Radius[0].of(r.W)
	}
	c.PushClip(v.Bounds)
	c.StrokeRoundRect(r.Inset(ui.Uniform(-3)), rad+3, 3, ui.Color{R: 0x25, G: 0x63, B: 0xeb, A: uint8(255 * .55 * (1 - t) * (1 - t))})
	c.PopClip()
	v.after(30*time.Millisecond, func() {})
}

// field paints an <input> or <select>: its box is the page's, what is typed
// in it the toolkit's.
func (p *painter) field(b *Box, r ui.Rect, fr frame) {
	e := b.e
	if e.checkbox() {
		on := e.hasAttr("checked")
		box := ui.Rect{X: r.X, Y: r.Y, W: 13, H: 13}
		rad := 2.5
		if e.Attr["type"] == "radio" {
			rad = 6.5
		}
		if on {
			p.c.FillRoundRect(box, rad, ui.Hex("#0075ff"))
			if rad > 5 {
				p.c.FillRoundRect(box.Inset(ui.Uniform(3)), 3.5, ui.Hex("#fff"))
			} else {
				p.c.StrokePath([][]ui.Point{{{X: box.X + 3, Y: box.Y + 6.8}, {X: box.X + 5.5, Y: box.Y + 9.3}, {X: box.X + 10.2, Y: box.Y + 3.9}}}, 1.8, ui.Hex("#fff"))
			}
		} else {
			p.c.FillRoundRect(box, rad, ui.Hex("#fff"))
			p.c.StrokeRoundRect(box, rad, 1, ui.Hex("#767676"))
		}
		return
	}
	p.v.Doc.fieldFor(e)
	w := e.field.widget()
	in := r.Inset(ui.Insets{Top: b.bor.T, Right: b.bor.R + b.pad.R, Bottom: b.bor.B, Left: b.bor.L + b.pad.L})
	if f := e.field.text; f != nil {
		f.FontSize, f.Weight, f.Height = b.st.Font.Size, b.st.Font.Weight, in.H
		if f.Clear {
			in.W += b.pad.R - 2
		}
	} else {
		in = r
		e.field.pick.FontSize, e.field.pick.Height = b.st.Font.Size, r.H
	}
	w.Base().Bounds = in
	w.Base().Hidden = false
	w.Base().Disabled = e.Disabled()
	p.v.Children = append(p.v.Children, w)
	if fo := p.x.Focused(w); fo != e.focus {
		e.focus = fo
		p.v.refresh(e)
	}
	w.Paint(p.x, p.c)
	if !fr.clip.Contains(ui.Point{X: in.X + in.W/2, Y: in.Y + in.H/2}) {
		w.Base().Hidden = true
	}
}

// --- the pointer over the page ---

// under is the painted place at p, the topmost first.
func (v *View) under(p ui.Point) *hit {
	if !v.Bounds.Contains(p) {
		return nil
	}
	for i := len(v.hits) - 1; i >= 0; i-- {
		if v.hits[i].r.Contains(p) {
			return &v.hits[i]
		}
	}
	return nil
}

func (v *View) elemAt(p ui.Point) *Elem {
	if h := v.under(p); h != nil {
		return h.e
	}
	return nil
}

func (v *View) setHover(e *Elem) {
	var chain []*Elem
	for k := e; k != nil; k = k.Parent {
		chain = append(chain, k)
	}
	was := v.hover
	if len(was) > 0 && len(chain) > 0 && was[0] == chain[0] || len(was) == 0 && len(chain) == 0 {
		return
	}
	v.hover = chain
	in := map[*Elem]bool{}
	for _, k := range chain {
		in[k] = true
	}
	var flips []*Elem
	for _, k := range was {
		if !in[k] && k.hover {
			k.hover = false
			flips = append(flips, k)
		}
	}
	for _, k := range chain {
		if !k.hover {
			k.hover = true
			flips = append(flips, k)
		}
	}
	for _, k := range flips {
		if k.attached() && v.Doc.sheet.hoverable(k) {
			v.refresh(k)
		}
	}
	if v.Report != nil {
		v.Report.Over(e)
	}
}

// refresh gives e and what it holds their styles again. When nothing moves
// the page keeps its layout.
func (v *View) refresh(e *Elem) {
	if e.style == nil {
		return
	}
	d := v.Doc
	moved := false
	var walk func(k *Elem)
	walk = func(k *Elem) {
		if k.Tag == "" || k.style == nil {
			return
		}
		var up *Style
		if k.Parent != nil {
			up = k.Parent.style
		}
		st := d.sheet.compute(k, up, "")
		if st != k.style && st.moves(k.style) {
			moved = true
		}
		k.style = st
		for _, c := range k.Kids {
			walk(c)
		}
	}
	walk(e)
	at := e
	for at != nil && at.box == nil {
		at = at.Parent
	}
	if at == nil {
		return
	}
	var boxes func(b *Box)
	boxes = func(b *Box) {
		switch {
		case b.pseudo != "":
			if st := d.sheet.compute(b.host, b.host.style, b.pseudo); st != nil {
				moved = moved || st.moves(b.st)
				b.st = st
			}
		case b.e != nil:
			b.st = b.e.style
		case b.up != nil:
			b.st = b.up.st
		}
		for _, it := range b.items {
			st := it.st
			switch {
			case it.pseudo != "":
				if st = d.sheet.compute(it.e, it.e.style, it.pseudo); st == nil {
					st = it.st
				}
				moved = moved || st != it.st && st.moves(it.st)
			case it.kind == iBox:
				boxes(it.box)
				st = it.box.st
			case it.elem() != nil:
				st = it.elem().style
			}
			if st != nil {
				it.st = st
			}
		}
		for _, k := range b.kids {
			boxes(k)
		}
		for _, k := range b.abs {
			boxes(k)
		}
	}
	boxes(at.box)
	if moved {
		e.restyle()
	}
	if v.ctx != nil {
		v.ctx.Invalidate()
	}
}

// --- events ---

func (v *View) Event(x *ui.Ctx, e *ui.Event) bool {
	v.ctx = x
	switch e.Kind {
	case ui.MouseMove:
		return v.move(x, e)
	case ui.MouseLeave:
		v.setHover(nil)
		return true
	case ui.MouseDown:
		if e.Button == ui.ButtonLeft || e.Button == 0 {
			return v.down(x, e)
		}
	case ui.MouseUp:
		return v.up(x, e)
	case ui.MouseWheel:
		if e.Ctrl() {
			return false
		}
		return v.wheel(e)
	case ui.KeyDown:
		return v.key(x, e)
	}
	return false
}

func (v *View) move(x *ui.Ctx, e *ui.Event) bool {
	if v.drag != nil {
		v.dragBar(e.Pos)
		return true
	}
	if v.picking {
		if s, ok := v.spotAt(e.Pos); ok {
			v.sel[1] = s
			x.Invalidate()
		}
		return true
	}
	h := v.under(e.Pos)
	v.Cursor = ui.CursorArrow
	for _, b := range v.bars {
		if b.track.Contains(e.Pos) {
			v.setHover(nil)
			x.Invalidate()
			return true
		}
	}
	if h == nil {
		v.setHover(nil)
		return true
	}
	v.setHover(h.e)
	st := v.Doc.styleOf(h.e)
	switch {
	case st.Cursor == "pointer":
		v.Cursor = ui.CursorHand
		if h.e.Closest("[disabled]") != nil {
			v.Cursor = ui.CursorArrow
		}
	case h.text != nil && h.text.ord >= 0 && h.e.Closest("button,summary") == nil:
		v.Cursor = ui.CursorText
	}
	return true
}

func (v *View) down(x *ui.Ctx, e *ui.Event) bool {
	x.Capture(v)
	for i := len(v.bars) - 1; i >= 0; i-- {
		b := v.bars[i]
		if !b.track.Contains(e.Pos) {
			continue
		}
		if b.thumb.Contains(e.Pos) {
			v.drag, v.grab = &b, e.Pos.Y-b.thumb.Y
			if !b.down {
				v.grab = e.Pos.X - b.thumb.X
			}
			return true
		}
		if b.down {
			v.scrollBy(b.b, 0, b.track.H*.9*sign(e.Pos.Y-b.thumb.Y))
		} else {
			v.scrollBy(b.b, b.track.W*.9*sign(e.Pos.X-b.thumb.X), 0)
		}
		return true
	}
	at := v.elemAt(e.Pos)
	v.press = at
	if at == nil {
		return true
	}
	if at.Closest("button,summary,a[href],label") != nil {
		return true
	}
	s, ok := v.spotAt(e.Pos)
	switch {
	case !ok:
		v.sel = [2]spot{}
	case e.Shift():
		v.sel[1] = s
		v.picking = true
	case e.Clicks >= 3:
		v.sel = [2]spot{{s.ord, 0}, {s.ord, len(v.texts[s.ord].it.text)}}
	case e.Clicks == 2:
		v.sel = v.word(s)
	default:
		v.sel = [2]spot{s, s}
		v.picking = true
	}
	return true
}

func sign(f float64) float64 {
	if f < 0 {
		return -1
	}
	return 1
}

func (v *View) dragBar(p ui.Point) {
	b := v.drag
	if b.down {
		if room := b.track.H - b.thumb.H - 4; room > 0 {
			v.scrollBy(b.b, 0, (p.Y-v.grab-2-b.track.Y)/room*b.most-b.b.e.scrollY)
		}
		return
	}
	if room := b.track.W - b.thumb.W - 4; room > 0 {
		v.scrollBy(b.b, (p.X-v.grab-2-b.track.X)/room*b.most-b.b.e.scrollX, 0)
	}
}

func (v *View) up(x *ui.Ctx, e *ui.Event) bool {
	if v.drag != nil {
		v.drag = nil
		return true
	}
	picked := v.picking && v.sel[0] != v.sel[1]
	v.picking = false
	at := v.elemAt(e.Pos)
	from := v.press
	v.press = nil
	if at == nil || from == nil || picked {
		return true
	}
	// A press and its release on one control click it.
	target := at
	for k := from; k != nil; k = k.Parent {
		if at.within(k) {
			target = k
			if from == at {
				target = at
			}
			break
		}
	}
	v.Click(target)
	return true
}

func (e *Elem) within(k *Elem) bool {
	for ; e != nil; e = e.Parent {
		if e == k {
			return true
		}
	}
	return false
}

// Click presses e, as its own click() does: every listener from it upward
// hears it, until a control takes it.
func (v *View) Click(e *Elem) {
	d := v.Doc
	for k := e; k != nil; k = k.Parent {
		if k.Disabled() && k.Tag != "" {
			return
		}
		if k.click != nil {
			k.click(k)
			break
		}
		switch k.Tag {
		case "summary":
			if k.Parent != nil && k.Parent.Tag == "details" {
				k.Parent.SetOpen(!k.Parent.Open())
			}
		case "label":
			f := k.One("input,select,textarea")
			if id := k.Attr["for"]; id != "" {
				f = d.ByID(id)
			}
			if f != nil {
				if f.checkbox() {
					f.check()
				} else if f.field != nil && v.ctx != nil {
					v.ctx.Focus(f.field.widget())
				}
			}
		case "input":
			if k.checkbox() {
				k.check()
			}
		case "a":
			if h := k.Attr["href"]; strings.HasPrefix(h, "#") {
				v.follow(strings.TrimPrefix(h, "#"))
			}
		case "button":
		default:
			continue
		}
		break
	}
	if v.ctx != nil {
		v.ctx.Invalidate()
	}
}

// follower is a program that opens the page's own links.
type follower interface{ Follow(id string) }

// Follow opens a place the page's links name, by its id or an anchor's name;
// false when the page has none.
func (v *View) Follow(id string) bool {
	if e := v.Doc.ByID(id); e == nil && v.Doc.named(id) == nil {
		return false
	}
	v.follow(id)
	return true
}

func (v *View) follow(id string) {
	if f, ok := v.Report.(follower); ok {
		f.Follow(id)
		return
	}
	e := v.Doc.ByID(id)
	if e == nil {
		e = v.Doc.named(id)
	}
	if e != nil {
		openParents(e)
		v.ScrollTo(e, "start")
	}
}

func (e *Elem) check() {
	if e.Attr["type"] == "radio" {
		for _, o := range e.doc.Root.All("input[type=radio]") {
			if o.Attr["name"] == e.Attr["name"] {
				o.Unset("checked")
			}
		}
		e.Set("checked", "")
	} else {
		e.flag("checked", !e.hasAttr("checked"))
	}
	if e.doc.sheet.marks {
		e.doc.Root.restyle()
	}
	if e.input != nil {
		e.input()
	}
}

func openParents(e *Elem) {
	for ; e != nil; e = e.Parent {
		if e.Tag == "details" {
			e.SetOpen(true)
		}
	}
}

func (v *View) wheel(e *ui.Event) bool {
	h := v.under(e.Pos)
	if h == nil {
		return false
	}
	b := h.box
	for k := h.e; b == nil && k != nil; k = k.Parent {
		b = k.box
	}
	d := -e.Wheel * ui.WheelLine
	for ; b != nil; b = b.up {
		if b.e == nil || !b.scrolls() {
			continue
		}
		if e.Shift() {
			if v.scrollBy(b, d, 0) {
				return true
			}
		} else if v.scrollBy(b, 0, d) {
			return true
		}
	}
	return false
}

// main is the scrolling area the keyboard moves: the biggest one.
func (v *View) main() *Box {
	var best *Box
	var walk func(b *Box)
	walk = func(b *Box) {
		if b.e != nil && b.scrolls() {
			if _, my := b.most(); my > 0 && (best == nil || b.w*b.h > best.w*best.h) {
				best = b
			}
			return
		}
		for _, k := range b.kids {
			walk(k)
		}
	}
	if v.Doc.Root.box != nil {
		walk(v.Doc.Root.box)
	}
	return best
}

func (v *View) key(x *ui.Ctx, e *ui.Event) bool {
	if e.Ctrl() && !e.Alt() {
		switch e.Key {
		case ui.KeyC, ui.KeyInsert:
			if s := v.Selected(); s != "" && x.Host != nil {
				x.Host.SetClipboardText(s)
				return true
			}
			return false
		case ui.KeyA:
			if len(v.texts) > 0 {
				last := len(v.texts) - 1
				v.sel = [2]spot{{0, 0}, {last, len(v.texts[last].it.text)}}
				x.Invalidate()
				return true
			}
		}
		return false
	}
	if v.Report != nil && v.Report.Key(e) {
		x.Invalidate()
		return true
	}
	if e.Alt() || e.Ctrl() {
		return false
	}
	b := v.main()
	if b == nil {
		return false
	}
	page := (b.h - barW) * .9
	switch e.Key {
	case ui.KeyArrowDown:
		return v.scrollBy(b, 0, 40)
	case ui.KeyArrowUp:
		return v.scrollBy(b, 0, -40)
	case ui.KeyPageDown, ui.KeySpace:
		if e.Shift() {
			page = -page
		}
		return v.scrollBy(b, 0, page)
	case ui.KeyPageUp:
		return v.scrollBy(b, 0, -page)
	case ui.KeyHome:
		return v.scrollBy(b, 0, -1e9)
	case ui.KeyEnd:
		return v.scrollBy(b, 0, 1e9)
	case ui.KeyEscape:
		if v.sel[0] != v.sel[1] {
			v.sel = [2]spot{}
			x.Invalidate()
			return true
		}
	}
	return false
}

// KeyParts are the page's buttons and links, for Tab.
func (v *View) KeyParts() []ui.Rect {
	out := make([]ui.Rect, 0, len(v.parts))
	for _, e := range v.parts {
		if r, ok := v.Rect(e); ok {
			out = append(out, r)
		}
	}
	return out
}

// ShowPart scrolls to the button the keyboard is on.
func (v *View) ShowPart(_ *ui.Ctx, r ui.Rect) {
	for _, e := range v.parts {
		if q, ok := v.Rect(e); ok && q == r {
			v.ScrollTo(e, "nearest")
			return
		}
	}
}

// TipAt is the title of what is under the pointer.
func (v *View) TipAt(p ui.Point) string {
	for e := v.elemAt(p); e != nil; e = e.Parent {
		if t := e.Attr["title"]; t != "" {
			return t
		}
	}
	return ""
}

// --- selecting text ---

func (v *View) order() (lo, hi spot) {
	lo, hi = v.sel[0], v.sel[1]
	if hi.ord < lo.ord || hi.ord == lo.ord && hi.off < lo.off {
		lo, hi = hi, lo
	}
	return
}

// picked is the part of a painted piece of text that is selected.
func (p *painter) picked(f *frag) (from, to int, ok bool) {
	lo, hi := p.sel[0], p.sel[1]
	o := f.it.ord
	if lo == hi || o < 0 || o < lo.ord || o > hi.ord {
		return
	}
	from, to = f.from, f.to
	if o == lo.ord && lo.off > from {
		from = lo.off
	}
	if o == hi.ord && hi.off < to {
		to = hi.off
	}
	return from, to, from < to
}

// spotAt is the place in the text nearest to p.
func (v *View) spotAt(p ui.Point) (spot, bool) {
	var best *hit
	near := math.Inf(1)
	for i := range v.hits {
		h := &v.hits[i]
		if h.text == nil || h.text.ord < 0 || h.r.Empty() {
			continue
		}
		dx := math.Max(0, math.Max(h.r.X-p.X, p.X-h.r.Right()))
		dy := math.Max(0, math.Max(h.r.Y-p.Y, p.Y-h.r.Bottom()))
		if d := dy*1000 + dx; d <= near {
			best, near = h, d
		}
	}
	if best == nil {
		return spot{}, false
	}
	st, s := best.text.st, best.text.text[best.f.from:best.f.to]
	at, x := best.f.from, best.f.x
	for i, r := range s {
		w := v.ctx.Measure(st.Font, s[:i+len(string(r))]).W + st.Spacing*float64(i+1)
		half := v.ctx.Measure(st.Font, s[:i]).W + st.Spacing*float64(i)
		if p.X < x+(w+half)/2 {
			break
		}
		at = best.f.from + i + len(string(r))
	}
	return spot{best.text.ord, at}, true
}

func (v *View) word(s spot) [2]spot {
	t := v.texts[s.ord].it.text
	is := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.' || r == '-'
	}
	lo, hi := s.off, s.off
	for lo > 0 && is(rune(t[lo-1])) {
		lo--
	}
	for hi < len(t) && is(rune(t[hi])) {
		hi++
	}
	return [2]spot{{s.ord, lo}, {s.ord, hi}}
}

// Selected is the selected text: a tab between cells and a new line between
// blocks.
func (v *View) Selected() string {
	lo, hi := v.order()
	if lo == hi || hi.ord >= len(v.texts) {
		return ""
	}
	var b strings.Builder
	for o := lo.ord; o <= hi.ord; o++ {
		t := v.texts[o]
		s := t.it.text
		if o == hi.ord && hi.off <= len(s) {
			s = s[:hi.off]
		}
		if o == lo.ord && lo.off <= len(s) {
			s = s[lo.off:]
		}
		if o > lo.ord && v.texts[o-1].box != t.box {
			if r := t.box.row(); r != nil && r == v.texts[o-1].box.row() {
				b.WriteByte('\t')
			} else {
				b.WriteString("\r\n")
			}
		}
		b.WriteString(s)
	}
	return b.String()
}

func (b *Box) row() *Box {
	for ; b != nil; b = b.up {
		if b.kind == kRow {
			return b
		}
	}
	return nil
}

// ScrollTop is how far down e is scrolled.
func (e *Elem) ScrollTop() float64 { return e.scrollY }
