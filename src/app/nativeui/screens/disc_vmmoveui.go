package screens

import (
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The pieces of Move VMs' Move tab that the page styles for it alone
// (.vm-prepare, .vm-check, .vm-field, .vm-runs-on, .vm-target-step,
// .vm-move-progress, .vm-bulk-bar), with the page's window-scaled text and
// spacing.

// mvColor is a page color in both themes.
func mvColor(hex string) func(*ui.Ctx) ui.Color {
	c := ui.Hex(hex)
	return func(x *ui.Ctx) ui.Color { return x.Theme.Themed(c, ui.TwinText) }
}

// mvTopW is a top margin over w: Sp scales with the page's --sp, Px does
// not. A hidden w takes no room, so a status can come and go.
type mvTopW struct {
	ui.Node
	sp, px float64
}

func mvTop(sp float64, w ui.Widget) ui.Widget {
	return &mvTopW{Node: ui.Node{Children: []ui.Widget{w}}, sp: sp}
}

func mvTopPx(px float64, w ui.Widget) ui.Widget {
	return &mvTopW{Node: ui.Node{Children: []ui.Widget{w}}, px: px}
}

func (t *mvTopW) at(x *ui.Ctx) float64 { return t.px + t.sp*x.Sp() }

func (t *mvTopW) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	w := t.Children[0]
	if w.Base().Hidden {
		return ui.Size{}
	}
	s := ui.MeasureOf(x, w, a)
	if s.H == 0 {
		return ui.Size{W: s.W}
	}
	s.H += t.at(x)
	return s
}

func (t *mvTopW) Layout(x *ui.Ctx, r ui.Rect) {
	t.Bounds = r
	if t.Children[0].Base().Hidden || r.H == 0 {
		return
	}
	m := t.at(x)
	r.Y, r.H = r.Y+m, r.H-m
	t.Children[0].Layout(x, r)
}

func (t *mvTopW) Paint(x *ui.Ctx, c ui.Canvas) {
	if t.Bounds.H > 0 {
		ui.PaintChildren(x, c, &t.Node)
	}
}
func (t *mvTopW) Event(*ui.Ctx, *ui.Event) bool { return false }

// mvText is wrapped text of the tab in the page color.
func mvText(s, hex string, weight int) *ui.Label {
	l := vmText(s, 12, weight, ui.ToneText)
	l.Wrap, l.Shrink = true, true
	l.ColorFn = mvColor(hex)
	return l
}

// mvHelp is .migrate-help, mvNote .vm-note and mvDetail .migrate-detail.
func mvHelp(s string) ui.Widget { return mvTop(4, mvText(s, "#52647c", ui.WeightNormal)) }
func mvNote(s string) *ui.Label { return mvText(s, "#596b80", ui.WeightNormal) }

func mvDetail(s, tone string) *ui.Label {
	l := mvText(s, "#6a7a8e", ui.WeightNormal)
	mvDetailTone(l, tone)
	return l
}

// mvDetailTone would color a .migrate-detail by tone; the page has no rule
// for .good or .warning on it, so every one of them is the same gray.
func mvDetailTone(l *ui.Label, _ string) { l.ColorFn = mvColor("#6a7a8e") }

func mvStrong(s string) *ui.Label { return mvText(s, "#1b2942", ui.WeightBold) }

// mvSection is .vm-prepare: a rule above, then its parts.
func mvSection(kids ...ui.Widget) *ui.Box {
	b := ui.VBox(0, discKids(kids...)...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e3e8f0"), ui.TwinFill), BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 8 * x.Sp()}}
	}
	return b
}

// mvLeft keeps w at its own width at the left of its row.
func mvLeft(ws ...ui.Widget) ui.Widget {
	b := ui.HBox(4, ws...)
	b.Wrap, b.RowGap, b.Align = true, 4, ui.AlignStart
	return b
}

// mvRow is .vm-move-actions in the page (Connect, Read again and Forget).
func mvRow(ws ...ui.Widget) ui.Widget {
	b := ui.HBox(8, ws...)
	b.Wrap, b.RowGap, b.Align = true, 8, ui.AlignCenter
	return mvTop(10, b)
}

// mvCheck is .vm-check.
func mvCheck(text string, on bool, change func(bool)) *ui.Checkbox {
	cb := ui.NewCheckbox(text, on, change)
	cb.Side, cb.Gap, cb.Height, cb.Wrap = 15, 8, 17, true
	cb.FontSize, cb.FzMin, cb.Weight, cb.ColorFn = 12, 10.5, ui.WeightNormal, mvColor("#334156")
	return cb
}

// mvRichW is a bold lead-in, text that wraps with it and a control that
// follows the last word, as inline content does on the page.
type mvRichW struct {
	ui.Node
	lead, text       string
	leadHex, textHex string
	leadGap          float64
	size             float64 // 0 is 12
	words            []richWord
	tailX, tailY     float64
	tailW, tailH     float64
	// src holds text that changes; the widget reads it as it is laid out.
	src *ui.Label
}

func mvRich(lead, leadHex, text, textHex string, tail ui.Widget) *mvRichW {
	r := &mvRichW{lead: lead, leadHex: leadHex, text: text, textHex: textHex}
	if tail != nil {
		r.Children = []ui.Widget{tail}
	}
	return r
}

func (r *mvRichW) fonts(x *ui.Ctx) (ui.Font, ui.Font) {
	s := x.FzSize(12, 10.5)
	if r.size > 0 {
		s = x.FzSize(r.size, 10.5)
	}
	return x.Theme.SansFont(s, ui.WeightBold), x.Theme.SansFont(s, ui.WeightNormal)
}

func (r *mvRichW) flow(x *ui.Ctx, w float64) float64 {
	b, n := r.fonts(x)
	if r.src != nil {
		r.text = r.src.Text
	}
	r.words = r.words[:0]
	for _, t := range strings.Fields(r.lead) {
		r.words = append(r.words, richWord{s: t, bold: true})
	}
	bold := false
	for _, t := range strings.Fields(r.text) {
		// **words** in the text are bold too.
		if strings.HasPrefix(t, "**") {
			bold, t = true, t[2:]
		}
		// A closing ** may have punctuation after it, which stays with its word.
		at := strings.Index(t, "**")
		if at >= 0 {
			t = t[:at] + t[at+2:]
		}
		r.words = append(r.words, richWord{s: t, bold: bold})
		if at >= 0 {
			bold = false
		}
	}
	lh, space := math.Ceil(n.Size*1.45), x.Measure(n, " ").W
	cx, cy := 0.0, 0.0
	for i := range r.words {
		f := n
		if r.words[i].bold {
			f = b
		}
		ww := x.Measure(f, r.words[i].s).W
		if i > 0 && strings.HasPrefix(r.words[i].s, ":") {
			cx -= space // the colon belongs to the word before it
		} else if cx > 0 && cx+ww > w {
			cx, cy = 0, cy+lh
		}
		r.words[i].x, r.words[i].y = cx, cy
		cx += ww + space
	}
	h := cy
	if len(r.words) > 0 {
		h += lh
	}
	if len(r.Children) > 0 && !r.Children[0].Base().Hidden {
		ts := ui.MeasureOf(x, r.Children[0], ui.Size{W: w})
		if cx > 0 && cx+ts.W > w {
			cx, cy = 0, h+8*x.Sp()
		} else if ts.H > lh {
			// A control taller than the line pushes its line down.
			down := (ts.H - lh) / 2
			for i := range r.words {
				if r.words[i].y == cy {
					r.words[i].y += down
				}
			}
		}
		r.tailX, r.tailY, r.tailW, r.tailH = cx, cy, ts.W, ts.H
		h = math.Max(h, cy+ts.H)
	}
	return h
}

func (r *mvRichW) Measure(x *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: r.flow(x, a.W)} }
func (r *mvRichW) Layout(x *ui.Ctx, rc ui.Rect) {
	r.Bounds = rc
	r.flow(x, rc.W)
	if len(r.Children) > 0 {
		r.Children[0].Layout(x, ui.Rect{X: rc.X + r.tailX, Y: rc.Y + r.tailY, W: r.tailW, H: r.tailH})
	}
}
func (r *mvRichW) Paint(x *ui.Ctx, c ui.Canvas) {
	b, n := r.fonts(x)
	tc := mvColor(r.textHex)(x)
	lc := tc
	if r.leadHex != "" {
		lc = mvColor(r.leadHex)(x)
	}
	lh := math.Ceil(n.Size * 1.45)
	for _, w := range r.words {
		f, col := n, tc
		if w.bold {
			f, col = b, lc
		}
		ui.TextCentered(c, f, col, r.Bounds.X+w.x, ui.Rect{X: r.Bounds.X, Y: r.Bounds.Y + w.y, W: r.Bounds.W, H: lh}, w.s)
	}
	ui.PaintChildren(x, c, &r.Node)
}
func (r *mvRichW) Event(*ui.Ctx, *ui.Event) bool { return false }

// mvRunsOn is .vm-runs-on: the accent bar, the bold lead and the rest.
func mvRunsOn(lead, text string, warn bool) ui.Widget {
	b := ui.VBox(0, mvRich(lead, "#1b2942", text, "#334156", nil))
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		bar, bg := "#2563eb", "#f2f6fd"
		if warn {
			bar, bg = "#b45309", "#fff7ed"
		}
		return ui.Style{Background: x.Theme.Themed(ui.Hex(bg), ui.TwinFill), Border: x.Theme.Themed(ui.Hex(bar), ui.TwinText), BorderW: 3, BorderSides: ui.Sides(false, false, false, true),
			Padding: ui.Insets{Top: 6 * x.Sp(), Right: 10 * x.Sp(), Bottom: 6 * x.Sp(), Left: 3 + 7*x.Sp()}}
	}
	out := ui.VBox(0, b)
	out.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Bottom: 8 * x.Sp()}} }
	return out
}

// mvPill is .vm-step-where and .tool-tag: a small rounded tag.
type mvPill struct {
	ui.Node
	text, bg, line, ink string
	weight              int
}

func (p *mvPill) font(x *ui.Ctx) ui.Font { return x.Theme.SansFont(x.FzSize(11, 10.5), p.weight) }
func (p *mvPill) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	f := p.font(x)
	return ui.Size{W: math.Ceil(x.Measure(f, p.text).W + 12*x.Sp()), H: math.Ceil(f.Size * 1.45)}
}
func (p *mvPill) Layout(_ *ui.Ctx, r ui.Rect) { p.Bounds = r }
func (p *mvPill) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRoundRect(p.Bounds, p.Bounds.H/2, x.Theme.Themed(ui.Hex(p.bg), ui.TwinFill))
	if p.line != "" {
		c.StrokeRoundRect(p.Bounds, p.Bounds.H/2, 1, x.Theme.Themed(ui.Hex(p.line), ui.TwinFill))
	}
	ui.TextCentered(c, p.font(x), x.Theme.Themed(ui.Hex(p.ink), ui.TwinText), p.Bounds.X+6*x.Sp(), p.Bounds, p.text)
}
func (p *mvPill) Event(*ui.Ctx, *ui.Event) bool { return false }

// mvStep is vmTargetStep: a numbered step, where it happens and its help.
func mvStep(title, help, where string, kids ...ui.Widget) *ui.Box {
	t := mvStrong(title)
	t.Wrap = false
	head := ui.HBox(4, t)
	head.Wrap, head.RowGap = true, 2
	if where != "" {
		head.Children = append(head.Children, &mvPill{text: where, bg: "#e6eefb", ink: "#1d4ed8", weight: ui.WeightBold})
	}
	b := ui.VBox(0, mvTop(10, head))
	if help != "" {
		b.Children = append(b.Children, mvHelp(help))
	}
	b.Children = append(b.Children, discKids(kids...)...)
	return b
}

// mvField is .vm-field: the label over its input, with the input's Browse
// button beside it and what went wrong with the browsing under it.
func mvField(label string, input ui.Widget, browse *ui.Button, note *ui.Label) ui.Widget {
	n := input.Base()
	n.Grow, n.MaxW = 1, 520
	row := ui.HBox(4, input)
	if browse != nil {
		row.Children = append(row.Children, browse)
	}
	row.Align = ui.AlignCenter
	kids := []ui.Widget{mvText(label, "#334156", ui.WeightNormal), row}
	if note != nil {
		kids = append(kids, note)
	}
	return mvTopPx(8, ui.VBox(4, kids...))
}

// mvPick is a small button of a wrapping row (.vm-storage-pick and
// .vm-hvr-where's choices): selected, or short of room.
type mvPick struct {
	ui.Node
	text      string
	on, short bool
	fn        func()
}

func newMvPick(text string, fn func()) *mvPick {
	p := &mvPick{text: text, fn: fn}
	p.Focusable, p.Cursor, p.Label = true, ui.CursorHand, text
	return p
}

// mvStorage is one .vm-storage-pick button.
func mvStorage(text string, short bool, fn func()) ui.Widget {
	p := newMvPick(text, fn)
	p.short = short
	if short {
		p.Tooltip = "Not enough free space for this VM"
	}
	return p
}

func (p *mvPick) font(x *ui.Ctx) ui.Font {
	w := ui.WeightMedium
	if p.on {
		w = ui.WeightBold
	}
	return x.Theme.SansFont(12, w)
}

const mvPickPad = 9

func (p *mvPick) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	f := p.font(x)
	s := ui.Size{W: math.Ceil(x.Measure(f, p.text).W + 2*mvPickPad + 2), H: 28}
	if a.W > 0 && s.W > a.W {
		lines := len(ui.WrapText(x, f, p.text, a.W-2*mvPickPad-2))
		s.W = a.W
		s.H += float64(lines-1) * math.Ceil(f.Size*1.45)
	}
	return s
}

func (p *mvPick) Layout(_ *ui.Ctx, r ui.Rect) { p.Bounds = r }

func (p *mvPick) Paint(x *ui.Ctx, c ui.Canvas) {
	fill, line, ink := ui.Hex("#ffffff"), ui.Hex("#d0d7e2"), ui.Hex("#101828")
	if x.Hovered(p) {
		fill = ui.Hex("#f2f6fc")
	}
	if p.short {
		line, ink = ui.Hex("#d9a33b"), ui.Hex("#7a5410")
	}
	if p.on {
		fill, line, ink = ui.Hex("#e8f0fd"), ui.Hex("#2f6fd6"), ui.Hex("#1b3d7a")
	}
	r, th := p.Bounds, x.Theme
	c.FillRoundRect(r, 6, th.Themed(fill, ui.TwinFill))
	c.StrokeRoundRect(r, 6, 1, th.Themed(line, ui.TwinFill))
	f := p.font(x)
	lines := ui.WrapText(x, f, p.text, r.W-2*mvPickPad-1)
	lh := math.Ceil(f.Size * 1.45)
	y := r.Y + (r.H-lh*float64(len(lines)))/2
	for _, l := range lines {
		ui.TextCentered(c, f, th.Themed(ink, ui.TwinText), r.X+(r.W-x.Measure(f, l).W)/2, ui.Rect{X: r.X, Y: y, W: r.W, H: lh}, l)
		y += lh
	}
	if x.FocusVisible(p) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-2)), 7, 2, th.Primary)
	}
}

func (p *mvPick) Event(x *ui.Ctx, e *ui.Event) bool {
	if (e.Kind == ui.MouseUp && e.Button == ui.ButtonLeft && p.Bounds.Contains(e.Pos)) || (e.Kind == ui.KeyDown && (e.Key == ui.KeyEnter || e.Key == ui.KeySpace)) {
		if p.fn != nil {
			p.fn()
		}
		return true
	}
	return false
}

// mvPicks is a wrapping row of them, 6 px apart (.vm-hvr-where).
func mvPicks(ws ...ui.Widget) ui.Widget {
	b := &mvPicksW{Box: *ui.HBox(0, ws...)}
	b.Wrap, b.Align = true, ui.AlignStart
	return mvTop(6, b)
}

// mvVolumes are the storage picks (.vm-storage-picks): each has the page's
// 8 px margin over it as well.
func mvVolumes(ws ...ui.Widget) ui.Widget {
	b := &mvPicksW{Box: *ui.HBox(0, ws...), over: 8}
	b.Wrap, b.Align = true, ui.AlignStart
	return mvTop(14, b)
}

type mvPicksW struct {
	ui.Box
	over float64
}

func (m *mvPicksW) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	m.Gap, m.RowGap = 6*x.Sp(), (6+m.over)*x.Sp()
	return m.Box.Measure(x, a)
}

// mvCheckNote is a check with a second span beside it ("Not offered: …"):
// the two share the row by the length of their text, as flex items shrink.
type mvCheckNote struct {
	ui.Node
	cb   *ui.Checkbox
	note *ui.Label
}

func newMvCheckNote(cb *ui.Checkbox, note string) *mvCheckNote {
	n := &mvCheckNote{cb: cb, note: mvNote(note)}
	n.Children = []ui.Widget{cb, n.note}
	return n
}

func (n *mvCheckNote) split(x *ui.Ctx, w float64) (float64, float64) {
	f := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
	a, b := x.Measure(f, n.cb.Text).W, x.Measure(f, n.note.Text).W
	room := w - 23 - 8
	if a+b > room {
		a = room * a / (a + b)
	}
	return 23 + a, math.Max(0, room-a)
}

func (n *mvCheckNote) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	l, r := n.split(x, a.W)
	return ui.Size{W: a.W, H: math.Max(ui.MeasureOf(x, n.cb, ui.Size{W: l}).H, ui.MeasureOf(x, n.note, ui.Size{W: r}).H)}
}

func (n *mvCheckNote) Layout(x *ui.Ctx, rc ui.Rect) {
	n.Bounds = rc
	l, r := n.split(x, rc.W)
	n.cb.Layout(x, ui.Rect{X: rc.X, Y: rc.Y, W: l, H: ui.MeasureOf(x, n.cb, ui.Size{W: l}).H})
	n.note.Layout(x, ui.Rect{X: rc.X + l + 8, Y: rc.Y, W: r, H: ui.MeasureOf(x, n.note, ui.Size{W: r}).H})
}
func (n *mvCheckNote) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &n.Node) }
func (n *mvCheckNote) Event(*ui.Ctx, *ui.Event) bool { return false }

// mvBar is a progress bar: h high, Pct filled, or a third of it while no
// figure has arrived (Wait).
type mvBar struct {
	ui.Node
	Pct    float64
	H      float64
	Verify bool
	Wait   bool
	Flat   bool
}

func (b *mvBar) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: b.H} }
func (b *mvBar) Layout(_ *ui.Ctx, r ui.Rect)          { b.Bounds = r }
func (b *mvBar) Event(*ui.Ctx, *ui.Event) bool        { return false }
func (b *mvBar) Paint(x *ui.Ctx, c ui.Canvas) {
	r, rad := b.Bounds, b.H/2
	track, fill := ui.Hex("#e8eef8"), ui.Hex("#3265e3")
	if b.Flat {
		track, fill = ui.Hex("#e3e9f2"), ui.Hex("#2563eb")
	}
	if b.Verify {
		fill = ui.Hex("#0f7f74")
	}
	c.FillRoundRect(r, rad, x.Theme.Themed(track, ui.TwinFill))
	p := math.Max(0, math.Min(100, b.Pct))
	if b.Wait {
		p = 30
	}
	if p > 0 {
		c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y, W: math.Max(b.H, r.W*p/100), H: r.H}, rad, fill)
	}
}

// mvFrame is a rounded box (.vm-move-progress, .xfer-card, .vm-fixup,
// .vm-bulk-panel and .vm-finder): its border and fill, pad v and h scaled.
func mvFrame(line, fill string, padV, padH, gap float64, kids ...ui.Widget) *ui.Box {
	b := ui.VBox(gap, discKids(kids...)...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex(line), ui.TwinFill), Background: x.Theme.Themed(ui.Hex(fill), ui.TwinFill),
			Padding: ui.Insets{Top: padV * x.Sp(), Right: padH * x.Sp(), Bottom: padV * x.Sp(), Left: padH * x.Sp()}}
	}
	return b
}

// mvFz scales the text of shared parts drawn in this tab with the window,
// as everything in the page's Move VMs card does.
func mvFz(w ui.Widget) {
	if l, ok := w.(*ui.Label); ok {
		if l.FzMin == 0 && l.Size <= 13 {
			l.Size, l.FzMin = 12, 10.5
			if l.Weight == ui.WeightSemibold {
				l.Weight, l.ColorFn = ui.WeightNormal, mvColor("#334156")
			}
		}
		return
	}
	if cb, ok := w.(*ui.Checkbox); ok {
		if cb.FzMin == 0 {
			cb.FontSize, cb.FzMin, cb.Weight = 12, 10.5, ui.WeightNormal
			cb.ColorFn = mvColor("#334156")
		}
		return
	}
	for _, k := range w.Base().Children {
		if k != nil {
			mvFz(k)
		}
	}
}

// mvHead is a card's head: the name at the left, its state at the right.
func mvHead(title string, chip ui.Widget) ui.Widget {
	l := mvStrong(title)
	l.Tooltip = title
	h := ui.HBox(8, grow(l), chip)
	h.Align = ui.AlignCenter
	return h
}

// mvFind is one li of a list in the tab ("" is the plain color).
func mvFind(tone, text string, extra ...ui.Widget) ui.Widget {
	return vmFinding(tone, text, "", extra...)
}

// mvRoute is one of a step's choices (.vm-hvr-route): a radio mark, the bold
// name and what it means.
type mvRoute struct {
	ui.Node
	on   bool
	text *mvRichW
	pick func()
}

func newMvRoute(name, help string, on bool, pick func()) *mvRoute {
	r := &mvRoute{on: on, pick: pick, text: mvRich(name+".", "#334156", help, "#334156", nil)}
	r.Focusable, r.Cursor, r.Label = true, ui.CursorHand, name
	return r
}

func (r *mvRoute) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	s := r.text.Measure(x, ui.Size{W: a.W - 23})
	return ui.Size{W: a.W, H: math.Max(17, s.H)}
}

func (r *mvRoute) Layout(x *ui.Ctx, rc ui.Rect) {
	r.Bounds = rc
	r.text.Layout(x, ui.Rect{X: rc.X + 23, Y: rc.Y, W: rc.W - 23, H: rc.H})
}

func (r *mvRoute) Paint(x *ui.Ctx, c ui.Canvas) {
	t, b := x.Theme, r.Bounds
	dot := ui.Rect{X: b.X, Y: b.Y + 2, W: 13, H: 13}
	ui.PaintRadio(x, c, dot, r.on, false)
	r.text.Paint(x, c)
	if x.FocusVisible(r) {
		c.StrokeRoundRect(b.Inset(ui.Uniform(-2)), 6, 2, t.Accent.WithAlpha(0.5))
	}
}

func (r *mvRoute) Event(x *ui.Ctx, e *ui.Event) bool {
	if (e.Kind == ui.MouseUp && e.Button == ui.ButtonLeft && r.Bounds.Contains(e.Pos)) || (e.Kind == ui.KeyDown && (e.Key == ui.KeyEnter || e.Key == ui.KeySpace)) {
		if !r.on {
			r.pick()
		}
		return true
	}
	return false
}
