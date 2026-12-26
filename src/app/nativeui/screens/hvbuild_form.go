package screens

import (
	"math"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The plan editor's fields (hbInput, hbSelect, hbCheck, hbSugParts): each
// writes straight into the plan object, marks a Suggested value Set by you
// as it changes, and shows the suggestion's reason under it.

type hbSug struct {
	o map[string]any
	k string
}

type hbOpt struct {
	max         int
	placeholder string
	password    bool
	list        bool
	number      bool
	ipMask      bool
	noTouch     bool
	sug         *hbSug
	width       float64
	// input runs on every change with the raw text; change runs once the
	// field loses focus (a redraw of the editor that waits for it).
	input  func(string)
	change func(string)
}

// tagFor is hbTag: Suggested (with its reason as the tooltip) or Set by you.
func (h *HvBuild) tagFor(o map[string]any, k string) ui.Widget {
	if hbIsSug(o, k) {
		text := "Suggested"
		if strings.HasPrefix(k, "ip:") || strings.HasPrefix(k, "cluster.addresses") {
			text = "Suggested: check it is free"
		}
		return hbTag(text, "#e6eefb", "#1d4ed8", h.whys.get(o, k))
	}
	if hbIsMine(o, k) {
		return hbTag("Set by you", "#e9f6ee", "#17663a", "")
	}
	return nil
}

// whyLine is hbWhyLine.
func (h *HvBuild) whyLine(o map[string]any, k string) *ui.Label {
	if !hbIsSug(o, k) {
		return nil
	}
	r := h.whys.get(o, k)
	if r == "" {
		return nil
	}
	l := dcWhy()
	l.Text = r
	return l
}

// sugParts is hbSugParts: the label row with its tag, a mine() that turns
// the tag into Set by you in place, and the reason line.
func (h *HvBuild) sugParts(label string, sug *hbSug) (head *ui.Box, mine func(), why *ui.Label) {
	head = ui.HBox(6, dcLabel(label))
	head.Align = ui.AlignCenter
	if sug != nil {
		if t := h.tagFor(sug.o, sug.k); t != nil {
			head.Children = append(head.Children, t)
		}
		why = h.whyLine(sug.o, sug.k)
	}
	head.Children = append(head.Children, ui.Spacer())
	mine = func() {
		if sug == nil {
			return
		}
		hbMine(sug.o, sug.k)
		head.Children = []ui.Widget{head.Children[0], hbTag("Set by you", "#e9f6ee", "#17663a", ""), ui.Spacer()}
		if why != nil {
			why.Hidden = true
		}
	}
	return
}

// input is hbInput.
func (h *HvBuild) input(obj map[string]any, key, label string, o hbOpt) ui.Widget {
	w, _ := h.inputF(obj, key, label, o)
	return w
}

// inputF is input with its field, for a Browse… button beside it.
func (h *HvBuild) inputF(obj map[string]any, key, label string, o hbOpt) (*ui.Box, *ui.TextField) {
	f := formInput(o.placeholder, o.width)
	f.Password = o.password
	val := ""
	switch {
	case o.list:
		val = strings.Join(hbStrs(obj, key), ", ")
	default:
		val = hbStr(obj, key)
	}
	if o.ipMask {
		if x := IPMaskParse(val); x != nil {
			val = x.Text
		}
	}
	f.SetValue(val)
	head, mine, why := h.sugParts(label, o.sug)
	max := o.max
	if max == 0 {
		max = 260
	}
	f.OnChange = func(raw string) {
		if r := []rune(raw); len(r) > max {
			raw = string(r[:max])
			f.SetValue(raw)
		}
		switch {
		case o.list:
			var l []any
			for _, x := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' }) {
				l = append(l, x)
			}
			if l == nil {
				l = []any{}
			}
			obj[key] = l
		case o.number:
			n, _ := strconv.Atoi(strings.TrimSpace(raw))
			obj[key] = float64(n)
		case o.ipMask:
			if x := IPMaskParse(raw); x != nil {
				obj[key] = x.CIDR
			} else {
				obj[key] = raw
			}
		default:
			obj[key] = raw
		}
		mine()
		if !o.noTouch {
			h.touch()
		}
		if o.input != nil {
			o.input(raw)
		}
		if o.change != nil {
			h.changeLater(f, func() { o.change(f.Value) })
		}
	}
	box := ui.VBox(4, head, f)
	if why != nil {
		box.Children = append(box.Children, why)
	}
	return box, f
}

// sel is hbSelect.
func (h *HvBuild) sel(obj map[string]any, key, label string, choices [][2]string, o hbOpt) ui.Widget {
	var opts []ui.Option
	for _, c := range choices {
		opts = append(opts, ui.Option{Value: c[0], Text: c[1]})
	}
	val := hbStr(obj, key)
	if b, ok := obj[key].(bool); ok {
		val = strconv.FormatBool(b)
	}
	head, mine, why := h.sugParts(label, o.sug)
	s := ui.NewSelect(opts, val, nil)
	s.PageLook = true
	s.OnChange = func(v string) {
		if o.number {
			n, _ := strconv.Atoi(v)
			obj[key] = float64(n)
		} else {
			obj[key] = v
		}
		mine()
		if !o.noTouch {
			h.touch()
		}
		if o.change != nil {
			o.change(v)
		}
	}
	box := ui.VBox(4, head, s)
	if why != nil {
		box.Children = append(box.Children, why)
	}
	return box
}

// check is hbCheck.
func (h *HvBuild) check(obj map[string]any, key, label string, change func()) *ui.Checkbox {
	cb := ui.NewCheckbox(label, hbBool(obj, key), nil)
	cb.OnChange = func(on bool) {
		obj[key] = on
		h.touch()
		if change != nil {
			change()
		}
	}
	return cb
}

// hbGrid is the page's .hb-grid: fields side by side, each 200 to 340 px
// wide, on as many lines as they need.
func hbGrid(ws ...ui.Widget) ui.Widget {
	g := &flexFields{}
	g.Children = ws
	return g
}

// flexFields is display:flex;flex-wrap:wrap with fields of flex:1 1 200px
// and max-width:340px, lined up at the top.
type flexFields struct{ ui.Node }

func (g *flexFields) place(x *ui.Ctx, r ui.Rect, lay bool) float64 {
	gap, rowGap := 12*x.Sp(), 4*x.Sp()
	var ws []ui.Widget
	for _, c := range g.Children {
		if !c.Base().Hidden {
			ws = append(ws, c)
		}
	}
	y := r.Y
	for len(ws) > 0 {
		n := int((r.W + gap) / (200 + gap))
		if n < 1 {
			n = 1
		}
		if n > len(ws) {
			n = len(ws)
		}
		w := math.Min(340, (r.W-gap*float64(n-1))/float64(n))
		if y > r.Y {
			y += rowGap
		}
		h := 0.0
		for _, c := range ws[:n] {
			h = math.Max(h, ui.MeasureOf(x, c, ui.Size{W: w, H: math.Inf(1)}).H)
		}
		if lay {
			for i, c := range ws[:n] {
				ch := ui.MeasureOf(x, c, ui.Size{W: w, H: math.Inf(1)}).H
				c.Layout(x, ui.Rect{X: r.X + float64(i)*(w+gap), Y: y, W: w, H: ch})
			}
		}
		y += h
		ws = ws[n:]
	}
	return y - r.Y
}

func (g *flexFields) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: g.place(x, ui.Rect{W: avail.W}, false)}
}
func (g *flexFields) Layout(x *ui.Ctx, r ui.Rect)   { g.Bounds = r; g.place(x, r, true) }
func (g *flexFields) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *flexFields) Event(*ui.Ctx, *ui.Event) bool { return false }

// hbCard is the page's hb-card: a bordered box with a head line.
func hbCard(head ui.Widget, kids ...ui.Widget) *ui.Box {
	b := ui.VBox(8, append([]ui.Widget{head}, kids...)...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e3e8f0"), ui.TwinFill), Radius: 9, Padding: ui.Uniform(1 + 14*x.Sp())}
	}
	return b
}

func hbHead(title string, extra ...ui.Widget) *ui.Box {
	row := ui.HBox(8, ui.Text(title, 12.5, ui.WeightBold, ui.ToneText))
	row.Align, row.Wrap = ui.AlignCenter, true
	row.Children = append(row.Children, extra...)
	row.Children = append(row.Children, ui.Spacer())
	return row
}

// hbList is the page's vm-findings list: one bullet per line, with a tone.
func hbBullets(items []string, tone ui.Tone) *ui.Box {
	b := ui.VBox(3)
	for _, it := range items {
		l := ui.Text("•  "+it, 12.5, ui.WeightNormal, tone)
		l.Wrap = true
		b.Children = append(b.Children, l)
	}
	return b
}

func hbLine(text string, tone ui.Tone) *ui.Label {
	l := ui.Text(text, 12.5, ui.WeightNormal, tone)
	l.Wrap = true
	return l
}

func hbWarnLine(text string) *ui.Label {
	l := dcWhy()
	l.Text, l.Tone = text, ui.ToneWarn
	return l
}

// touch is hbTouch: the plan changed here; the live parts redraw.
func (h *HvBuild) touch() {
	h.dirty = true
	for _, fn := range h.live {
		fn()
	}
	if h.showAll || h.page == 5 {
		h.reviewPlan()
	}
	h.syncChrome()
	h.relayout()
}

// livePart is hbLivePart.
func (h *HvBuild) livePart(fn func()) {
	h.live = append(h.live, fn)
	fn()
}

// changeLater is the page's change event with hbRenderSoon: the editor is
// drawn again once the field no longer has the keyboard (checked at each
// state read), so typing is never interrupted.
func (h *HvBuild) changeLater(f *ui.TextField, fn func()) {
	h.pendingField, h.pendingChange = f, fn
}

func (h *HvBuild) runPendingChange() {
	if h.pendingChange == nil || h.ctx == nil {
		return
	}
	if h.pendingField != nil && h.ctx.Focused(h.pendingField) {
		return
	}
	fn := h.pendingChange
	h.pendingField, h.pendingChange = nil, nil
	fn()
}

// renderSoon is hbRenderSoon.
func (h *HvBuild) renderSoon() {
	h.renderEditor()
	h.relayout()
}

// openFold opens one of the page's folds as a right-side drawer (rule 330).
func (h *HvBuild) openFold(title string, body ui.Widget, width float64) {
	if h.ctx == nil {
		return
	}
	d := ui.NewDrawer(title, ui.NewScroll(body))
	d.Kind = ui.DrawerFold
	if width > 0 {
		d.Width = width
	}
	h.foldClose = d.Open(h.ctx)
}

func hbFoldLink(text string, fn func()) ui.Widget {
	return hbFold(text, 14, true, "#1b2333", fn)
}

// hbFold is hbFoldLink with the fold's own size, weight and color.
func hbFold(text string, size float64, strong bool, ink string, fn func()) ui.Widget {
	return ui.HBox(0, foldText(text, size, strong, ink, fn), ui.Spacer())
}
