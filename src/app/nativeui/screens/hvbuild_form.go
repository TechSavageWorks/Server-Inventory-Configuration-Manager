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
	name := bodyText(label, 14, ui.WeightNormal, "#1b2333")
	head = ui.HBox(4.2, name)
	head.Align, head.Wrap, head.RowGap = ui.AlignCenter, true, 1.4
	if sug != nil {
		if t := h.tagFor(sug.o, sug.k); t != nil {
			head.Children = append(head.Children, t)
		}
		why = h.whyLine(sug.o, sug.k)
	}
	mine = func() {
		if sug == nil {
			return
		}
		hbMine(sug.o, sug.k)
		head.Children = []ui.Widget{head.Children[0], hbTag("Set by you", "#e9f6ee", "#17663a", "")}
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
	return hbField(head, f, why), f
}

// hbField is .vm-field: 8 px under what is above, the input 4 px under its
// name and the reason 2 px under that.
func hbField(head, input ui.Widget, why *ui.Label) *ui.Box {
	b := ui.VBox(4, head, input)
	b.Style.Padding.Top = 8
	if why != nil {
		why.Above = 2
		b.GapFn = func(*ui.Ctx, ui.Widget) float64 { return 4 }
		b.Children = append(b.Children, why)
	}
	return b
}

// hbBeside puts a button beside a field's input, inside the field.
func hbBeside(field *ui.Box, b ui.Widget) *ui.Box {
	field.Children[1] = ui.HBox(4.2, grow(field.Children[1]), b)
	return field
}

// hbNamed is hbField with a plain name.
func hbNamed(label string, input ui.Widget) *ui.Box {
	return hbField(bodyText(label, 14, ui.WeightNormal, "#1b2333"), input, nil)
}

// over sets a widget's own space above it in a section or card.
func over(px float64, w ui.Widget) ui.Widget {
	if px == 0 {
		px = -1
	}
	w.Base().Above = px
	return w
}

// hbGapOf is the page's margin over each kind of line in a section or card.
func hbGapOf(x *ui.Ctx, w ui.Widget) float64 {
	switch v := w.(type) {
	case *flexFields:
		return 0 // its fields bring their own
	case *ui.Label:
		switch {
		case v.Weight >= ui.WeightSemibold:
			return 10 * x.Sp() // .vm-subhead
		case v.Size <= 11:
			return 2 // .hb-why
		}
		return 4 * x.Sp() // .migrate-help
	case *ui.Checkbox:
		return 5.2 // a tick's line is a little higher than the page's
	case *ui.Box:
		if v.Axis == ui.AxisColumn && v.StyleFn == nil && v.Style.Padding.Top == 8 {
			return 0 // .vm-field
		}
	}
	return 8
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
	return hbField(head, s, why)
}

// check is hbCheck.
func (h *HvBuild) check(obj map[string]any, key, label string, change func()) *ui.Checkbox {
	cb := hbTick(label, hbBool(obj, key), nil)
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
		// A name on two lines pushes the others in its row down, so the
		// inputs line up.
		h, tall := 0.0, 0.0
		for _, c := range ws[:n] {
			tall = math.Max(tall, fieldHead(x, c, w))
		}
		for _, c := range ws[:n] {
			h = math.Max(h, tall-fieldHead(x, c, w)+ui.MeasureOf(x, c, ui.Size{W: w, H: math.Inf(1)}).H)
		}
		if lay {
			for i, c := range ws[:n] {
				ch := ui.MeasureOf(x, c, ui.Size{W: w, H: math.Inf(1)}).H
				c.Layout(x, ui.Rect{X: r.X + float64(i)*(w+gap), Y: y + tall - fieldHead(x, c, w), W: w, H: ch})
			}
		}
		y += h
		ws = ws[n:]
	}
	return y - r.Y
}

// fieldHead is the height of a field's name at width w.
func fieldHead(x *ui.Ctx, c ui.Widget, w float64) float64 {
	b, ok := c.(*ui.Box)
	if !ok || b.Axis != ui.AxisColumn || b.Style.Padding.Top != 8 || len(b.Children) < 2 {
		return 0
	}
	return ui.MeasureOf(x, b.Children[0], ui.Size{W: w, H: math.Inf(1)}).H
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
	b.GapFn = hbGapOf
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e3e8f0"), ui.TwinFill), Radius: 9, Padding: ui.Uniform(1 + 14*x.Sp())}
	}
	return b
}

func hbHead(title string, extra ...ui.Widget) *ui.Box {
	row := ui.HBox(4.2, bodyText(title, 14, ui.WeightBold, "#1b2333"))
	row.Align, row.Wrap = ui.AlignCenter, true
	row.Children = append(row.Children, extra...)
	row.Children = append(row.Children, ui.Spacer())
	return row
}

// hbList is the page's vm-findings list: one bullet per line, with a tone.
func hbBullets(items []string, tone ui.Tone) *ui.Box {
	b := ui.VBox(2.8)
	b.Above = 2.8
	for _, it := range items {
		b.Children = append(b.Children, vmFinding(hbSev(tone), it, ""))
	}
	return b
}

// hbSev is a tone's severity word in a .vm-findings list.
func hbSev(tone ui.Tone) string {
	return map[ui.Tone]string{ui.ToneBad: "blocker", ui.ToneWarn: "warning", ui.ToneGood: "good", ui.ToneMuted: "note"}[tone]
}

// hbTick is .vm-check: a 15 px box and its words in the page's own size.
func hbTick(text string, on bool, change func(bool)) *ui.Checkbox {
	cb := ui.NewCheckbox(text, on, change)
	cb.Side, cb.Gap, cb.Wrap = 15, 8, true
	cb.FontSize, cb.FzMin, cb.Weight, cb.ColorFn = 14, 10.5, ui.WeightNormal, alInk
	return cb
}

func hbLine(text string, tone ui.Tone) *ui.Label {
	l := ui.Text(text, 12.5, ui.WeightNormal, tone)
	l.Wrap = true
	return l
}

// hbSub is .vm-subhead.
func hbSub(text string) *ui.Label { return bodyText(text, 12.5, ui.WeightBold, "#1b2333") }

// hbWhy is .hb-why.
func hbWhy(text string) *ui.Label {
	l := dcWhy()
	l.Text = text
	return l
}

// hbStack is a plain block whose lines keep the page's own margins.
func hbStack(kids ...ui.Widget) *ui.Box {
	b := ui.VBox(8, kids...)
	b.GapFn = hbGapOf
	return b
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

// hbOptional is .hb-optional: a fold with 8 px around it.
func hbOptional(text string, fn func()) ui.Widget {
	b := ui.HBox(0, foldText(text, 14, true, "#1b2333", fn), ui.Spacer())
	b.Style.Padding = ui.Uniform(8)
	b.Above = -1
	return b
}

// hbFold is hbFoldLink with the fold's own size, weight and color.
func hbFold(text string, size float64, strong bool, ink string, fn func()) ui.Widget {
	return ui.HBox(0, foldText(text, size, strong, ink, fn), ui.Spacer())
}
