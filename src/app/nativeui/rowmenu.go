package nativeui

import (
	"math"
	"strings"
)

// The right-click menu of a row (.ctx-menu, ctxOpen): the row's own actions
// with an icon each, the fix in bold, section headings, and a tooltip saying
// why an action is off.

const (
	rowMenuMinW = 230
	rowMenuMaxW = 380
)

// isMenuKey is the keyboard's menu key or Shift+F10.
func isMenuKey(e *Event) bool {
	return !e.Ctrl() && !e.Alt() && (e.Key == KeyApps || e.Key == KeyF10 && e.Shift())
}

// OpenRowMenu opens items at the pointer. closed, when set, gets the chosen
// item (nil when the menu was dismissed) before its action runs. It reports
// whether there was anything to show.
func OpenRowMenu(x *Ctx, at Point, items []MenuItem, closed func(chosen *MenuItem)) bool {
	items = tidyMenu(items)
	if len(items) == 0 {
		return false
	}
	m := &Menu{Items: items, Active: -1, MinW: rowMenuMinW, atPointer: true, row: true, fz: x.Fz(), sp: x.Sp()}
	m.step(1)
	openMenu(x, Rect{X: at.X, Y: at.Y}, m)
	if closed != nil {
		shut := m.onClose
		m.overlay.Dismiss = func() { shut(); closed(nil) }
		m.onClose = func() { shut(); closed(m.chosen) }
	}
	return true
}

// tidyMenu drops doubled separators, headings with nothing under them and
// whatever is left at the ends, and gives every action an icon.
func tidyMenu(items []MenuItem) []MenuItem {
	var out []MenuItem
	for _, it := range items {
		if it.Divider && (len(out) == 0 || out[len(out)-1].Divider) {
			continue
		}
		if it.Icon == "" && !it.Divider && !it.Header {
			it.Icon = IconFor(it.Text)
		}
		out = append(out, it)
	}
	for len(out) > 0 && (out[len(out)-1].Divider || out[len(out)-1].Header) {
		out = out[:len(out)-1]
	}
	return out
}

// CopyNotice puts text on the clipboard and says so (ctxCopy).
func CopyNotice(x *Ctx, text, what string) {
	ok := x.Host != nil && x.Host.SetClipboardText(text)
	if x.UI == nil || x.UI.Notice == nil {
		return
	}
	if ok {
		x.UI.Notice(what+" copied.", false)
		return
	}
	x.UI.Notice("It could not be copied. Select the text and press Ctrl+C.", true)
}

// OpenCopyRow is the menu of a row with no actions of its own (ctxPlainRow).
func OpenCopyRow(x *Ctx, at Point, text string) {
	if text != "" {
		OpenRowMenu(x, at, CopyRowItems(x, text), nil)
	}
}

// CopyRowItems end every plain row's menu: a separator and Copy row.
func CopyRowItems(x *Ctx, text string) []MenuItem {
	return []MenuItem{{Divider: true}, {Text: "Copy row", Icon: "copy", Action: func() { CopyNotice(x, text, "Row") }}}
}

func joinCells(cells []string) string {
	var out []string
	for _, c := range cells {
		if c = strings.Join(strings.Fields(c), " "); c != "" {
			out = append(out, c)
		}
	}
	return strings.Join(out, "\t")
}

func (m *Menu) rowText(weight int) Font {
	return Font{Family: "Segoe UI", Size: math.Max(10.5, 13*m.fz), Weight: weight}
}

func (m *Menu) rowHead() Font {
	return Font{Family: "Segoe UI", Size: math.Max(10.5, 11*m.fz), Weight: WeightBold}
}

func rowItemWeight(it MenuItem) int {
	if it.Strong && !it.Disabled {
		return WeightBold
	}
	return WeightNormal
}

func (m *Menu) measureRow(x *Ctx) Size {
	w, h := m.MinW, 2*m.inset()
	for _, it := range m.Items {
		h += m.rowHeight(len(m.choices), it)
		switch {
		case it.Divider:
		case it.Header:
			s := strings.ToUpper(it.Text)
			f := m.rowHead()
			w = math.Max(w, 2*m.inset()+22*m.sp+x.Measure(f, s).W+float64(len([]rune(s)))*0.03*f.Size)
		default:
			w = math.Max(w, 2*m.inset()+22*m.sp+16+8+x.Measure(m.rowText(rowItemWeight(it)), it.Text).W+1)
		}
	}
	return Size{math.Ceil(math.Min(w, rowMenuMaxW)), h}
}

func (m *Menu) paintRow(x *Ctx, c Canvas) {
	t, r := x.Theme, m.Bounds
	BoxShadow(c, r, 9, 10, 28, Color{15, 23, 42, 61}) // 0 10px 28px rgba(15,23,42,.24)
	c.FillRoundRect(r, 9, t.Themed(Hex("#ffffff"), TwinFill))
	c.StrokeRoundRect(r, 9, 1, t.Themed(Hex("#cfd8e4"), TwinFill))
	c.PushClip(r.Inset(Uniform(1)))
	defer c.PopClip()
	for i, row := range m.rows() {
		it := m.Items[i]
		px := row.X + 11*m.sp
		switch {
		case it.Divider:
			c.FillRect(Rect{row.X + 6*m.sp, row.Y + 4*m.sp, row.W - 12*m.sp, 1}, t.Themed(Hex("#e3e8ef"), TwinFill))
			continue
		case it.Header:
			f := m.rowHead()
			TextSpaced(c, f, t.Themed(Hex("#6b7a90"), TwinText), px, row.Y+6*m.sp, strings.ToUpper(it.Text), 0.03*f.Size)
			continue
		}
		ink, icon := t.Themed(Hex("#1b2942"), TwinText), t.Themed(Hex("#3c5a87"), TwinText)
		if it.Disabled {
			ink, icon = t.Themed(Hex("#9aa6b6"), TwinText), t.Themed(Hex("#b8c2cf"), TwinText)
		} else if i == m.Active {
			c.FillRoundRect(row, 6, t.Themed(Hex("#eaf1fc"), TwinFill))
		}
		if HasIcon(it.Icon) {
			DrawIcon(c, Icons[it.Icon], Rect{px, row.Y + (row.H-16)/2, 16, 16}, icon, IconStroke)
		}
		px += 16 + 8
		f := m.rowText(rowItemWeight(it))
		TextCentered(c, f, ink, px, row, TextFits(c, f, it.Text, row.Right()-11*m.sp-px+1))
	}
}

// TipAt is the item's tooltip.
func (m *Menu) TipAt(p Point) string {
	if !m.row {
		return ""
	}
	if i := m.indexAt(p); i >= 0 {
		return m.Items[i].Tip
	}
	return ""
}
