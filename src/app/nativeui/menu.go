package nativeui

import (
	"math"
	"strings"
)

// MenuItem is one row of a menu or dropdown list.
type MenuItem struct {
	Text     string
	Icon     string
	Hint     string // shortcut or description at the right
	Checked  bool
	Disabled bool
	Divider  bool // a separator line instead of an item
	// Header is a group label (<optgroup label>): 10 px uppercase muted
	// text that cannot be chosen.
	Header bool
	// Sub is a second, muted mono line under Text (the entry menu's
	// .connection-destination); Title makes the item the menu's heading
	// (.context-heading: bold Text over muted Sub), which cannot be chosen.
	Sub    string
	Title  bool
	Action func()
	// Strong is the row's own fix in a right-click menu (.ctx-strong), and
	// Tip its tooltip: why it is off, or what it does.
	Strong bool
	Tip    string
	// Danger is drawn in red in a task menu (.dp-task-danger).
	Danger bool
	// Ticked marks an action of the ticked rows in a row's menu.
	Ticked bool
}

// menuItemH is an item's row height.
func menuItemH(it MenuItem) float64 {
	switch {
	case it.Divider:
		return 9
	case it.Header:
		return menuHeaderH
	case it.Title:
		return 44
	case it.Sub != "":
		return 46
	}
	return menuRowH
}

// Menu is a popup list (.ntk-picker, context and toolbar menus).
type Menu struct {
	Node
	Items       []MenuItem
	Active      int
	MinW        float64
	onClose     func()
	scroll      float64
	console     bool // Terminal context menu uses terminal-interaction.css sizing.
	atPointer   bool // Position inside the window at the pointer or keyboard anchor.
	choiceWidth float64
	choices     []menuChoiceRow
	row         bool // a row's right-click menu (.ctx-menu), sized by --fz and --sp.
	task        bool // the rest of a pane's tasks (.dp-task-menu).
	fz, sp      float64
	chosen      *MenuItem
	overlay     *Overlay
}

// Wrapped text for a fixed-width document choice. Measure and input hit-testing
// share its height, so long paths scroll and remain selectable.
type menuChoiceRow struct {
	title, detail []string
	height        float64
}

const menuRowH = 30

// menuHeaderH is an optgroup label row: 6 px above, 2 px below a 10 px line.
const menuHeaderH = 22

func (m *Menu) inset() float64 {
	if m.row {
		return 1 + 5*m.sp
	}
	if m.task {
		return 1 + math.Max(4, 4*m.sp)
	}
	if m.choiceWidth > 0 {
		return 6
	}
	if m.console {
		return 7 // border plus six pixels of padding
	}
	return 4
}

func (m *Menu) rowHeight(i int, it MenuItem) float64 {
	if i < len(m.choices) {
		return m.choices[i].height
	}
	if m.task {
		return m.taskRowH()
	}
	if m.row {
		switch {
		case it.Divider:
			return 1 + 8*m.sp
		case it.Header:
			return math.Max(10.5, 11*m.fz)*1.33 + 8*m.sp
		}
		return math.Max(16, m.rowText(WeightNormal).Size*1.33) + 12*m.sp
	}
	if m.console {
		switch {
		case it.Divider:
			return 11
		case it.Header:
			return 31
		default:
			return 34
		}
	}
	return menuItemH(it)
}

func (m *Menu) Measure(x *Ctx, available Size) Size {
	if m.row {
		return m.measureRow(x)
	}
	if m.task {
		return m.measureTask(x)
	}
	if m.choiceWidth > 0 {
		width := math.Min(m.choiceWidth, math.Max(1, available.W-16))
		textWidth := math.Max(1, width-2*m.inset()-16)
		m.choices = make([]menuChoiceRow, len(m.Items))
		height := 2 * m.inset()
		for i, item := range m.Items {
			row := &m.choices[i]
			if item.Divider {
				row.height = 9
			} else {
				weight := WeightNormal
				if item.Sub != "" {
					weight = WeightBold
				}
				row.title = wrapText(x, x.Theme.SansFont(11, weight), item.Text, textWidth)
				if item.Sub != "" {
					row.detail = wrapText(x, x.Theme.SansFont(10, WeightNormal), item.Sub, textWidth)
				}
				row.height = math.Max(28, 10+14*float64(len(row.title))+12*float64(len(row.detail))) + 2
			}
			height += row.height
		}
		return Size{W: width, H: height}
	}
	f := x.Theme.SansFont(12, WeightNormal)
	w := m.MinW
	h := 2 * m.inset()
	for i, it := range m.Items {
		h += m.rowHeight(i, it)
		if it.Divider {
			continue
		}
		if it.Header {
			if m.console {
				w = math.Max(w, math.Min(320, 30+x.Measure(x.Theme.SansFont(12, WeightSemibold), it.Text).W))
				continue
			}
			w = math.Max(w, 20+x.Measure(x.Theme.SansFont(10, WeightBold), strings.ToUpper(it.Text)).W+float64(len([]rune(it.Text)))*0.4)
			continue
		}
		iw := 24 + x.Measure(f, it.Text).W + 24
		if it.Sub != "" {
			iw = math.Max(iw, 24+x.Measure(x.Theme.MonoFont(10, WeightNormal), it.Sub).W+24)
		}
		if it.Icon != "" || it.Checked {
			iw += 24
		}
		if it.Hint != "" {
			iw += 24 + x.Measure(x.Theme.SansFont(11, WeightNormal), it.Hint).W
		}
		w = math.Max(w, iw)
	}
	return Size{math.Ceil(w), h}
}

func (m *Menu) Layout(_ *Ctx, r Rect) {
	m.Bounds = r
	m.scroll = clamp(m.scroll, 0, m.maxScroll())
}

func (m *Menu) maxScroll() float64 {
	height := 2 * m.inset()
	for i, item := range m.Items {
		height += m.rowHeight(i, item)
	}
	return math.Max(0, height-m.Bounds.H)
}

func (m *Menu) revealActive() {
	if m.Active < 0 || m.Active >= len(m.Items) {
		return
	}
	row := m.rows()[m.Active]
	top, bottom := m.Bounds.Y+m.inset(), m.Bounds.Bottom()-m.inset()
	if row.Y < top {
		m.scroll -= top - row.Y
	} else if row.Bottom() > bottom {
		m.scroll += row.Bottom() - bottom
	}
	m.scroll = clamp(m.scroll, 0, m.maxScroll())
}

func (m *Menu) rows() []Rect {
	out := make([]Rect, len(m.Items))
	inset := m.inset()
	y := m.Bounds.Y + inset - m.scroll
	for i, it := range m.Items {
		h := m.rowHeight(i, it)
		out[i] = Rect{m.Bounds.X + inset, y, m.Bounds.W - 2*inset, h}
		y += h
	}
	return out
}

func (m *Menu) Paint(x *Ctx, c Canvas) {
	if m.row {
		m.paintRow(x, c)
		return
	}
	if m.task {
		m.paintTask(x, c)
		return
	}
	t := x.Theme
	r := m.Bounds
	BoxShadow(c, r, 9, 8, 24, Color{16, 24, 40, 36}) // 0 8px 24px rgba(16,24,40,.14)
	c.FillRoundRect(r, 9, t.Panel)
	c.StrokeRoundRect(r, 9, 1, t.Border)
	c.PushClip(r.Inset(Uniform(1)))
	defer c.PopClip()
	f := t.SansFont(12, WeightNormal)
	hf := t.SansFont(11, WeightNormal)
	if m.console {
		hf = t.SansFont(10, WeightNormal)
	}
	for i, row := range m.rows() {
		it := m.Items[i]
		if it.Divider {
			c.FillRect(Rect{row.X + 4, row.Y + (row.H-1)/2, row.W - 8, 1}, t.Line)
			continue
		}
		if m.choiceWidth > 0 && i < len(m.choices) {
			choice := m.choices[i]
			weight, color := WeightNormal, t.Text
			if it.Title {
				color = t.Muted
			} else if it.Sub != "" {
				weight = WeightBold
			}
			if i == m.Active && !it.Disabled {
				button := row
				button.H -= 2
				c.FillRoundRect(button, 4, t.AccentBg)
				c.StrokeRoundRect(button.Inset(Uniform(0.5)), 4, 1, t.Accent)
			}
			y := row.Y + 5
			for _, line := range choice.title {
				c.Text(t.SansFont(11, weight), color, row.X+8, y, line)
				y += 14
			}
			for _, line := range choice.detail {
				c.Text(t.SansFont(10, WeightNormal), t.Muted, row.X+8, y, line)
				y += 12
			}
			continue
		}
		if it.Header {
			if m.console {
				c.Text(t.SansFont(12, WeightSemibold), t.Muted, row.X+8, row.Y+5, it.Text)
			} else {
				paintMenuHeader(c, t, row, it.Text)
			}
			continue
		}
		if it.Title {
			c.Text(t.SansFont(12, WeightBold), t.Text, row.X+10, row.Y+8, it.Text)
			c.Text(t.SansFont(10, WeightNormal), t.Muted, row.X+10, row.Y+26, it.Sub)
			continue
		}
		fg := t.Text
		if i == m.Active && !it.Disabled {
			if m.console {
				c.FillRoundRect(row, 5, t.AccentBg)
				c.StrokeRoundRect(row.Inset(Uniform(1)), 5, 2, t.Accent)
			} else {
				c.FillRoundRect(row, 6, t.Hover)
			}
		}
		if it.Disabled {
			fg = fg.WithAlpha(0.45)
		}
		px := row.X + 10
		iconY := row.Y + 7
		if m.console {
			iconY = row.Y + (row.H-16)/2
		}
		if it.Checked {
			Icon(c, "check", Rect{px, iconY, 16, 16}, t.Accent)
			px += 24
		} else if it.Icon != "" {
			Icon(c, it.Icon, Rect{px, iconY, 16, 16}, t.Muted)
			px += 24
		}
		if it.Sub != "" {
			c.Text(f, fg, px, row.Y+7, it.Text)
			sub := t.Muted
			if it.Disabled {
				sub = sub.WithAlpha(0.45)
			}
			c.Text(t.MonoFont(10, WeightNormal), sub, px, row.Y+25, it.Sub)
		} else {
			TextCentered(c, f, fg, px, row, it.Text)
		}
		if it.Hint != "" {
			hw := c.MeasureText(hf, it.Hint).W
			TextCentered(c, hf, t.Faint, row.Right()-10-hw, row, it.Hint)
		}
	}
}

func (m *Menu) indexAt(p Point) int {
	if !m.Bounds.Contains(p) {
		return -1
	}
	for i, r := range m.rows() {
		if r.Contains(p) && !m.Items[i].Divider && !m.Items[i].Header && !m.Items[i].Title {
			return i
		}
	}
	return -1
}

func (m *Menu) step(d int) {
	n := len(m.Items)
	for k := 0; k < n; k++ {
		m.Active = (m.Active + d + n) % n
		if it := m.Items[m.Active]; !it.Divider && !it.Header && !it.Title && !it.Disabled {
			return
		}
	}
}

func (m *Menu) choose(i int) {
	if i < 0 || i >= len(m.Items) || m.Items[i].Disabled || m.Items[i].Divider || m.Items[i].Header || m.Items[i].Title {
		return
	}
	m.chosen = &m.Items[i]
	if m.onClose != nil {
		m.onClose()
	}
	if m.Items[i].Action != nil {
		m.Items[i].Action()
	}
}

func (m *Menu) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		if i := m.indexAt(e.Pos); i >= 0 {
			m.Active = i
		}
		return true
	case MouseDown:
		return true
	case MouseUp:
		if i := m.indexAt(e.Pos); i >= 0 {
			m.choose(i)
		}
		return true
	case MouseWheel:
		if e.Ctrl() {
			return false // Ctrl+wheel zooms the window
		}
		m.scroll = clamp(m.scroll-e.Wheel*WheelLine, 0, m.maxScroll())
		m.Active = m.indexAt(e.Pos)
		return true
	case KeyDown:
		switch e.Key {
		case KeyArrowDown:
			m.step(1)
		case KeyArrowUp:
			m.step(-1)
		case KeyHome:
			m.Active = -1
			m.step(1)
		case KeyEnd:
			m.Active = len(m.Items)
			m.step(-1)
		case KeyEnter, KeySpace:
			m.choose(m.Active)
			return true
		default:
			return false
		}
		m.revealActive()
		return true
	}
	return false
}

// OpenMenu shows items below (or above, when there is no room) anchor.
func OpenMenu(x *Ctx, anchor Rect, items []MenuItem, minW float64) {
	openMenu(x, anchor, &Menu{Items: items, Active: -1, MinW: minW})
}

// OpenMenuAt opens a context menu at the pointer and focuses its first action.
func OpenMenuAt(x *Ctx, at Point, items []MenuItem, minW float64) {
	m := &Menu{Items: items, Active: -1, MinW: minW, atPointer: true}
	m.step(1)
	openMenu(x, Rect{X: at.X, Y: at.Y}, m)
}

// OpenChoiceMenu presents named choices with wrapped details at a fixed width.
func OpenChoiceMenu(x *Ctx, at Point, items []MenuItem, width float64) {
	m := &Menu{Items: items, Active: -1, choiceWidth: width, atPointer: true}
	m.step(1)
	openMenu(x, Rect{X: at.X, Y: at.Y}, m)
}

// OpenTerminalMenu displays the terminal's commands at the pointer or keyboard anchor.
func OpenTerminalMenu(x *Ctx, at Point, items []MenuItem) {
	m := &Menu{Items: items, Active: -1, MinW: 250, console: true}
	m.step(1)
	openMenu(x, Rect{X: at.X, Y: at.Y}, m)
}

func openMenu(x *Ctx, anchor Rect, m *Menu) {
	m.Focusable = true
	var o *Overlay
	o = &Overlay{Widget: m}
	close := func() { x.UI.CloseOverlay(o) }
	m.onClose, m.overlay = close, o
	o.Dismiss = close
	o.Place = func(x *Ctx, win Rect) Rect {
		if m.console && win.W <= 700 {
			m.MinW = 230
		} else if m.console {
			m.MinW = 250
		}
		s := m.Measure(x, Size{win.W, win.H})
		if m.console || m.atPointer {
			s.W = math.Min(s.W, math.Max(0, win.W-12))
			s.H = math.Min(s.H, math.Max(0, win.H-12))
			return Rect{clamp(anchor.X, 6, win.W-6-s.W), clamp(anchor.Y, 6, win.H-6-s.H), s.W, s.H}
		}
		s.W = math.Max(s.W, anchor.W)
		r := Rect{anchor.X, anchor.Bottom() + 4, s.W, s.H}
		if r.Bottom() > win.H-8 && anchor.Y-s.H-4 >= 8 {
			r.Y = anchor.Y - s.H - 4
		}
		if r.Bottom() > win.H-8 {
			r.H = math.Min(r.H, math.Max(0, win.H-16))
			r.Y = math.Max(8, win.H-8-r.H)
		}
		if m.task {
			r.X = math.Max(8, anchor.Right()-s.W)
		}
		if r.Right() > win.W-8 {
			r.X = math.Max(8, win.W-8-r.W)
		}
		return r
	}
	x.UI.Open(o)
	x.UI.SetFocus(m)
}

// paintMenuHeader draws an optgroup label (dropdowns.css: padding 6px 10px
// 2px, 10 px, weight 650, letter-spacing .04em, uppercase, muted).
func paintMenuHeader(c Canvas, t Theme, row Rect, text string) {
	f := t.SansFont(10, WeightBold)
	px := row.X + 10
	for _, r := range strings.ToUpper(text) {
		s := string(r)
		c.Text(f, t.Muted, px, row.Y+6, s)
		px += c.MeasureText(f, s).W + 0.4
	}
}
