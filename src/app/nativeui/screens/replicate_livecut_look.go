package screens

import (
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The looks of the live cutover's timeline (.lc-tl, .lc-stage, .lc-drive,
// .cf-pause) in the job's details pane.

// lcCard is a bordered part of the timeline: pad inside a 1 px border.
func lcCard(b *ui.Box, fill, line string, padX float64) *ui.Box {
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex(fill), ui.TwinFill), Border: x.Theme.Themed(ui.Hex(line), ui.TwinFill), BorderW: 1, Radius: 8,
			Padding: ui.Insets{Top: 9, Right: padX + 1, Bottom: 9, Left: padX + 1}}
	}
	return b
}

// lcLine is a line of the timeline's text that doesn't wrap.
func lcLine(s string, size float64, weight int, ink string) *ui.Label {
	l := bodyText(s, size, weight, ink)
	l.Wrap = false
	return l
}

// lcNote is .vm-note, and lcBad the same in red (.xfer-error).
func lcNote(s string) *ui.Label { return bodyText(s, 12, ui.WeightNormal, "#596b80") }
func lcBad(s string) *ui.Label  { return bodyText(s, 12, ui.WeightNormal, "#a33b3b") }

// lcChecks is a .vm-findings list: a mark, a colored word and what it says.
type lcChecks struct {
	ui.Node
	rows     []lcCheckRow
	numbered bool
}

type lcCheckRow struct{ word, ink, text string }

const lcChecksInset = 13

func (l *lcChecks) add(state, word, text string) {
	ink := map[string]string{"ok": "#1f6a3a", "fail": "#9b2c22", "run": "#1f4fa3"}[state]
	if ink == "" {
		ink = "#334156"
	}
	l.rows = append(l.rows, lcCheckRow{word, ink, text})
}

func (l *lcChecks) font(x *ui.Ctx) ui.Font {
	return x.Theme.SansFont(math.Max(10.5, 12*x.Fz()), ui.WeightNormal)
}

// lines wraps a row's text round its word, which stands on the first line.
func (l *lcChecks) lines(x *ui.Ctx, r lcCheckRow, w float64) []string {
	return ui.WrapText(x, l.font(x), r.word+" "+r.text, w)
}

func (l *lcChecks) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h, lh := 0.0, l.lineH(x)
	for _, r := range l.rows {
		h += float64(len(l.lines(x, r, avail.W-lcChecksInset)))*lh + 2.8
	}
	return ui.Size{W: avail.W, H: h + 2.8}
}

func (l *lcChecks) lineH(x *ui.Ctx) float64           { return math.Max(10.5, 12*x.Fz()) * 1.45 }
func (l *lcChecks) Layout(_ *ui.Ctx, r ui.Rect)       { l.Bounds = r }
func (l *lcChecks) Event(_ *ui.Ctx, _ *ui.Event) bool { return false }

func (l *lcChecks) Paint(x *ui.Ctx, c ui.Canvas) {
	f, lh, y := l.font(x), l.lineH(x), l.Bounds.Y+2.8
	ink := x.Theme.Themed(ui.Hex("#334156"), ui.TwinText)
	left := l.Bounds.X + lcChecksInset
	for i, r := range l.rows {
		first := ui.Rect{X: l.Bounds.X, Y: y, W: l.Bounds.W, H: lh}
		if l.numbered {
			n := itoa(i+1) + "."
			ui.TextCentered(c, f, ink, left-c.MeasureText(f, n).W-4, first, n)
		} else {
			c.FillRoundRect(ui.Rect{X: l.Bounds.X + 2.5, Y: y + lh/2 - 1.5, W: 4, H: 4}, 2, ink)
		}
		for j, t := range l.lines(x, r, l.Bounds.W-lcChecksInset) {
			line := ui.Rect{X: left, Y: y, W: l.Bounds.W - lcChecksInset, H: lh}
			if j == 0 && strings.HasPrefix(t, r.word) {
				ui.TextCentered(c, f, x.Theme.Themed(ui.Hex(r.ink), ui.TwinText), left, line, r.word)
				ui.TextCentered(c, f, ink, left+c.MeasureText(f, r.word+" ").W, line, strings.TrimSpace(t[len(r.word):]))
			} else {
				ui.TextCentered(c, f, ink, left, line, t)
			}
			y += lh
		}
		y += 2.8
	}
}

// lcFacts is .lc-drive-facts: names as wide as the widest, then values.
type lcFacts struct {
	ui.Node
	rows [][2]string
}

func (l *lcFacts) font(x *ui.Ctx) ui.Font {
	return x.Theme.SansFont(math.Max(10.5, 12*x.Fz()), ui.WeightNormal)
}

func (l *lcFacts) nameW(x *ui.Ctx) float64 {
	w := 0.0
	for _, r := range l.rows {
		w = math.Max(w, x.Measure(l.font(x), r[0]).W)
	}
	return w + 8
}

func (l *lcFacts) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h, nw, lh := -2.0, l.nameW(x), math.Max(10.5, 12*x.Fz())*1.45
	for _, r := range l.rows {
		h += float64(len(ui.WrapText(x, l.font(x), r[1], math.Max(40, avail.W-nw))))*lh + 2
	}
	return ui.Size{W: avail.W, H: math.Max(0, h)}
}

func (l *lcFacts) Layout(_ *ui.Ctx, r ui.Rect)       { l.Bounds = r }
func (l *lcFacts) Event(_ *ui.Ctx, _ *ui.Event) bool { return false }

func (l *lcFacts) Paint(x *ui.Ctx, c ui.Canvas) {
	f, nw, lh, y := l.font(x), l.nameW(x), math.Max(10.5, 12*x.Fz())*1.45, l.Bounds.Y
	name, value := x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText), x.Theme.Themed(ui.Hex("#1b2942"), ui.TwinText)
	for _, r := range l.rows {
		ui.TextCentered(c, f, name, l.Bounds.X, ui.Rect{X: l.Bounds.X, Y: y, W: nw, H: lh}, r[0])
		for _, t := range ui.WrapText(x, f, r[1], math.Max(40, l.Bounds.W-nw)) {
			ui.TextCentered(c, f, value, l.Bounds.X+nw, ui.Rect{X: l.Bounds.X + nw, Y: y, W: l.Bounds.W - nw, H: lh}, t)
			y += lh
		}
		y += 2
	}
}

// lcPill is one step of the timeline (.wz-stepper-button): a numbered disc,
// the step's name and its state under it.
type lcPill struct {
	ui.Node
	num, name, sum string
	look           lcPillLook
	dashed         bool
}

type lcPillLook struct{ fill, line, text, numFill, numText, sum string }

func (p *lcPill) font(x *ui.Ctx, weight int) ui.Font {
	return x.Theme.SansFont(math.Max(10.5, 12*x.Fz()), weight)
}

func (p *lcPill) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	w := math.Max(x.Measure(p.font(x, ui.WeightSemibold), p.name).W, x.Measure(p.font(x, ui.WeightMedium), p.sum).W)
	return ui.Size{W: 7*x.Sp() + 1 + 20 + 7*x.Sp() + w + 12*x.Sp() + 1, H: math.Max(30, 40*x.Fz())}
}

func (p *lcPill) Layout(_ *ui.Ctx, r ui.Rect)       { p.Bounds = r }
func (p *lcPill) Event(_ *ui.Ctx, _ *ui.Event) bool { return false }

func (p *lcPill) Paint(x *ui.Ctx, c ui.Canvas) {
	r, k := p.Bounds, p.look
	ui.Style{Background: x.Theme.Themed(ui.Hex(k.fill), ui.TwinFill), Border: x.Theme.Themed(ui.Hex(k.line), ui.TwinFill), BorderW: 1, Radius: r.H / 2, Dashed: p.dashed}.Paint(c, r)
	d := ui.Rect{X: r.X + 1 + 7*x.Sp(), Y: r.Y + (r.H-20)/2, W: 20, H: 20}
	lcDisc(x, c, d, p.num, p.font(x, ui.WeightSemibold), k.numFill, k.numText)
	at, lh := d.Right()+7*x.Sp(), math.Max(10.5, 12*x.Fz())*1.15
	top := ui.Rect{X: at, Y: r.Y + r.H/2 - lh, W: r.Right() - at, H: lh}
	ui.TextCentered(c, p.font(x, ui.WeightSemibold), x.Theme.Themed(ui.Hex(k.text), ui.TwinText), at, top, p.name)
	top.Y += lh
	ui.TextCentered(c, p.font(x, ui.WeightMedium), x.Theme.Themed(ui.Hex(k.sum), ui.TwinText), at, top, p.sum)
}

// lcDisc is the round number, tick or mark of a step or a part.
func lcDisc(x *ui.Ctx, c ui.Canvas, d ui.Rect, mark string, f ui.Font, fill, ink string) {
	bg, fg := ui.Hex(fill), ui.Hex(ink)
	if ink != "#ffffff" {
		bg, fg = x.Theme.Themed(bg, ui.TwinFill), x.Theme.Themed(fg, ui.TwinText)
	}
	c.FillRoundRect(d, d.H/2, bg)
	ui.TextCentered(c, f, fg, d.X+(d.W-c.MeasureText(f, mark).W)/2, d, mark)
}

// lcSubItem is .lc-sub-item: one part of the running step.
type lcSubItem struct {
	ui.Node
	mark, text, state string
}

var lcSubLooks = map[string][5]string{ // border, fill, text, disc, mark
	"done":      {"#a7d8b8", "#f2fbf5", "#1f6a3a", "#1d8a52", "#ffffff"},
	"running":   {"#2563eb", "#eef4ff", "#1f4f9d", "#2563eb", "#ffffff"},
	"skipped":   {"#dbe3ed", "#f6f8fb", "#52647c", "#e6ebf2", "#41526a"},
	"failed":    {"#e8c36a", "#fff8e6", "#7a4b00", "#a15c00", "#ffffff"},
	"needs-you": {"#e8c36a", "#fff8e6", "#7a4b00", "#a15c00", "#ffffff"},
	"":          {"#dbe3ed", "#f5f8fd", "#41526a", "#e6ebf2", "#41526a"},
}

func (p *lcSubItem) font(x *ui.Ctx) ui.Font {
	w := ui.WeightNormal
	if p.state == "running" {
		w = ui.WeightSemibold
	}
	return x.Theme.SansFont(math.Max(10.5, 11*x.Fz()), w)
}

func (p *lcSubItem) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	return ui.Size{W: 3 + 18 + 4 + x.Measure(p.font(x), p.text).W + 9, H: 22}
}
func (p *lcSubItem) Layout(_ *ui.Ctx, r ui.Rect)       { p.Bounds = r }
func (p *lcSubItem) Event(_ *ui.Ctx, _ *ui.Event) bool { return false }
func (p *lcSubItem) Paint(x *ui.Ctx, c ui.Canvas) {
	k, ok := lcSubLooks[p.state]
	if !ok {
		k = lcSubLooks[""]
	}
	r := p.Bounds
	ui.Style{Background: x.Theme.Themed(ui.Hex(k[1]), ui.TwinFill), Border: x.Theme.Themed(ui.Hex(k[0]), ui.TwinFill), BorderW: 1, Radius: 11, Dashed: p.state == "skipped"}.Paint(c, r)
	lcDisc(x, c, ui.Rect{X: r.X + 3, Y: r.Y + 2, W: 18, H: 18}, p.mark, p.font(x), k[3], k[4])
	ui.TextCentered(c, p.font(x), x.Theme.Themed(ui.Hex(k[2]), ui.TwinText), r.X+25, r, p.text)
}

// lcSubRow is .lc-sub: the parts in a row that wraps.
func lcSubRow(items []ui.Widget) *ui.Box {
	row := ui.HBox(6, items...)
	row.Wrap, row.RowGap = true, 4
	return row
}

// chipLink is a chip that opens something (.lc-warn-chip).
type chipLink struct {
	ui.Node
	chip ui.Widget
	open func()
}

func newChipLink(text, tone string, open func()) *chipLink {
	b := &chipLink{chip: newBadge(text, tone), open: open}
	b.Cursor, b.Label = ui.CursorHand, text
	b.Children = []ui.Widget{b.chip}
	return b
}

func (b *chipLink) Measure(x *ui.Ctx, a ui.Size) ui.Size { return ui.MeasureOf(x, b.chip, a) }
func (b *chipLink) Layout(x *ui.Ctx, r ui.Rect)          { b.Bounds = r; b.chip.Layout(x, r) }
func (b *chipLink) Paint(x *ui.Ctx, c ui.Canvas)         { ui.PaintChildren(x, c, &b.Node) }
func (b *chipLink) KeyParts() []ui.Rect                  { return []ui.Rect{b.Bounds} }
func (b *chipLink) Event(_ *ui.Ctx, e *ui.Event) bool {
	if e.Kind == ui.MouseDown {
		b.open()
		return true
	}
	return false
}

// newFindingBox is .cf-finding: a lined box with a 3 px bar at its left, red
// for what must be fixed and brown for what can be accepted.
func newFindingBox(body *ui.Box, blocking bool) ui.Widget {
	bar := "#a15c00"
	if blocking {
		bar = "#c2413a"
	}
	in := ui.VBox(0, body)
	in.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Border: x.Theme.Themed(ui.Hex(bar), ui.TwinText), BorderW: 3, BorderSides: ui.Sides(false, false, false, true), Padding: ui.Insets{Top: 7, Right: 9, Bottom: 7, Left: 11}}
	}
	out := ui.VBox(0, in)
	out.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), BorderW: 1, Radius: 4}
	}
	return out
}

// paneIcons gives the buttons in a details pane the icon their words have
// (uiIconizeAll).
func paneIcons(w ui.Widget) {
	ui.Walk(w, func(c ui.Widget) bool {
		if b, ok := c.(*ui.Button); ok && b.Icon == "" {
			b.WordIcon()
		}
		return true
	})
}
