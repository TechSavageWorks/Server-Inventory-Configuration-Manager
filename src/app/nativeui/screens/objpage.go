package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// The parts the Directory view and Virtualization Platforms' inventory
// share: an object page's head (.vm-obj-head) and a read's findings.

// objHead is .vm-obj-head: the way back and the kind, the icon with the name
// and what can be done with it, its details and its tabs. The actions stand
// at the right of the name, and move as a block to a line of their own when
// they don't fit beside it.
type objHead struct {
	ui.Node
	back *vmBackW
	kind *ui.Label
	icon *dxKindIcon
	name *ui.Label
	// roles and acts may be nil.
	roles, acts, meta *ui.Box
	tabs              *dxStrip
}

func newObjHead(back *vmBackW, tabs *dxStrip) *objHead {
	h := &objHead{back: back, tabs: tabs, icon: &dxKindIcon{Size: 22}}
	h.kind = inked(ui.Text("", 11, ui.WeightBold, ui.ToneMuted), "#596b80")
	h.kind.FzMin, h.kind.LineHeight, h.kind.Upper, h.kind.Spacing = 10.5, 1.45, true, 0.42
	h.name = inked(ui.Text("", 18, ui.WeightBold, ui.ToneText), "#1b2942")
	h.name.FzMin, h.name.LineHeight, h.name.Wrap = 10.5, 1.45, true
	h.meta = ui.HBox(10)
	h.meta.Wrap, h.meta.Align = true, ui.AlignCenter
	return h
}

// with adds the roles beside the name and the actions at the right.
func (h *objHead) with(roles, acts *ui.Box) *objHead {
	h.roles, h.acts = roles, acts
	h.Children = []ui.Widget{h.back, h.kind, h.icon, h.name}
	for _, b := range []*ui.Box{roles, acts, h.meta} {
		if b != nil {
			h.Children = append(h.Children, b)
		}
	}
	h.Children = append(h.Children, h.tabs)
	return h
}

func (h *objHead) place(x *ui.Ctx, r ui.Rect, lay bool) float64 {
	sp := x.Sp()
	left, w := r.X+16*sp, r.W-32*sp
	y := r.Y + 8*sp
	put := func(k ui.Widget, at ui.Rect) {
		if lay {
			k.Layout(x, at)
		}
	}
	size := func(k ui.Widget, w float64) ui.Size { return ui.MeasureOf(x, k, ui.Size{W: w, H: math.Inf(1)}) }

	// The way back and the kind.
	line, px := 24*x.Fz(), left
	bs := ui.Size{}
	if !h.back.Hidden {
		bs = size(h.back, 0.6*w)
		line = math.Max(line, bs.H)
	}
	if !h.back.Hidden {
		put(h.back, ui.Rect{X: px, Y: y + (line-bs.H)/2, W: bs.W, H: bs.H})
		px += bs.W + 8*sp
	}
	ks := size(h.kind, w)
	put(h.kind, ui.Rect{X: px, Y: y + (line-ks.H)/2, W: ks.W + 1, H: ks.H})
	y += line + 2

	// The icon, the name, its roles, and the actions.
	gap := 8 * sp
	if h.acts != nil {
		h.acts.Gap, h.acts.RowGap = 6*sp, 6*sp
	}
	roles, acts := ui.Size{}, ui.Size{}
	if h.roles != nil && !h.roles.Hidden && len(h.roles.Children) > 0 {
		roles = size(h.roles, w)
		roles.W += gap
	}
	if h.acts != nil && !h.acts.Hidden && len(h.acts.Children) > 0 {
		acts = size(h.acts, math.Inf(1))
	}
	room := w - 22 - gap - roles.W
	ns := size(h.name, room)
	nw := math.Min(math.Ceil(ns.W)+1, room)
	beside := acts.W > 0 && 22+gap+nw+roles.W+gap+acts.W <= w
	line = math.Max(22, math.Max(ns.H, roles.H))
	if beside {
		line = math.Max(line, acts.H)
	}
	put(h.icon, ui.Rect{X: left, Y: y + (line-22)/2, W: 22, H: 22})
	put(h.name, ui.Rect{X: left + 22 + gap, Y: y + (line-ns.H)/2, W: nw, H: ns.H})
	if roles.W > 0 {
		put(h.roles, ui.Rect{X: left + 22 + gap + nw + gap, Y: y + (line-roles.H)/2, W: roles.W - gap, H: roles.H})
	}
	if beside {
		put(h.acts, ui.Rect{X: left + w - acts.W, Y: y + (line-acts.H)/2, W: acts.W, H: acts.H})
	}
	y += line
	if acts.W > 0 && !beside {
		aw := math.Min(acts.W, w)
		as := size(h.acts, aw)
		y += gap
		put(h.acts, ui.Rect{X: left + w - aw, Y: y, W: aw, H: as.H})
		y += as.H
	}

	h.meta.Gap, h.meta.RowGap = 10*sp, 6*sp
	y += 6*sp + 4
	if !h.meta.Hidden && len(h.meta.Children) > 0 {
		ms := size(h.meta, w)
		put(h.meta, ui.Rect{X: left, Y: y, W: w, H: ms.H})
		y += ms.H
	}
	ts := size(h.tabs, w)
	put(h.tabs, ui.Rect{X: left, Y: y + 8*sp, W: w, H: ts.H})
	return y + 8*sp + ts.H + 1 - r.Y
}

func (h *objHead) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: h.place(x, ui.Rect{W: avail.W}, false)}
}

func (h *objHead) Layout(x *ui.Ctx, r ui.Rect) {
	h.Bounds = r
	h.place(x, r, true)
}

func (h *objHead) Paint(x *ui.Ctx, c ui.Canvas) {
	r := h.Bounds
	c.FillRect(ui.Rect{X: r.X, Y: r.Bottom() - 1, W: r.W, H: 1}, x.Theme.Themed(ui.Hex("#e0e6ee"), ui.TwinFill))
	ui.PaintChildren(x, c, &h.Node)
}

func (h *objHead) Event(*ui.Ctx, *ui.Event) bool { return false }

// newBackPill is an empty way back that runs fn.
func newBackPill(fn func()) *vmBackW {
	b := &vmBackW{OnClick: fn}
	b.Focusable, b.Cursor = true, ui.CursorHand
	return b
}

// objBodyPad is .vm-obj-body's padding.
func objBodyPad(x *ui.Ctx) ui.Style {
	sp := x.Sp()
	return ui.Style{Padding: ui.Insets{Top: 12 * sp, Right: 16 * sp, Bottom: 16 * sp, Left: 16 * sp}}
}

// vmDetailPad is objBodyPad around a .vm-detail, which has a fill of its
// own in dark only.
func vmDetailPad(x *ui.Ctx) ui.Style {
	st := objBodyPad(x)
	if x.Theme.IsDark() {
		st.Content = x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill)
	}
	return st
}

// dxSevChip is a finding's severity.
func dxSevChip(severity string) *ui.Chip {
	switch severity {
	case "bad":
		return ui.NewChip("Needs attention", ui.ChipDanger)
	case "warn":
		return ui.NewChip("Review", ui.ChipWarning)
	}
	return ui.NewChip("Note", ui.ChipNeutral)
}

// findRow is .dx-find: the severity, what was found and its fix at the
// right, a line between it and the row above.
func findRow(first bool, chip *ui.Chip, text ui.Widget, fix *ui.Button) ui.Widget {
	line := ui.HBox(8, chip, text)
	line.Align = ui.AlignStart
	line.Grow, line.Shrink = 1, true
	row := ui.HBox(8, line)
	row.Align = ui.AlignCenter
	if fix != nil {
		fix.Height, fix.ExactHeight, fix.PadX = 28, true, 9
		if fix.Icon == "" {
			fix.Icon = ui.IconFor(fix.Text)
		}
		fix.IconSize, fix.Gap, fix.Pull = 14, 3.5, 2
		row.Children = append(row.Children, fix)
	}
	row.StyleFn = func(x *ui.Ctx) ui.Style {
		st := ui.Style{Padding: ui.Insets{Top: s2(x), Right: s3(x), Bottom: s2(x), Left: s3(x)}}
		if !first {
			st.BorderW, st.BorderSides = 1, ui.Sides(true, false, false, false)
			st.Border = x.Theme.Themed(ui.Hex("#e6ebf2"), ui.TwinFill)
		}
		return st
	}
	return row
}

// findList is .dx-finds: the rows in one white box.
func findList(rows ...ui.Widget) ui.Widget {
	b := ui.VBox(0, rows...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill)}
	}
	return b
}

// detailsLink is detailFold's closed summary: what it holds opens in a
// drawer at the right.
func detailsLink(fn func()) ui.Widget { return hbFold("Details", 12, false, "#2563eb", fn) }

// leadText is a bold lead and the text that follows it on the same line, in
// one ink.
func leadText(size float64, lead, text, ink string) ui.Widget {
	w := mvRich(lead, "", text, ink, nil)
	w.size = size
	return w
}
