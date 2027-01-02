package nativeui

import "math"

// The rest of a details pane's tasks under its More button (.dp-task-menu):
// small rows with an icon each, what removes something in red, lined up with
// the button's right edge.

// OpenTaskMenu shows items under anchor.
func OpenTaskMenu(x *Ctx, anchor Rect, items []MenuItem) {
	m := &Menu{Items: items, Active: -1, task: true, fz: x.Fz(), sp: x.Sp()}
	m.MinW = 230 * m.fz
	openMenu(x, anchor, m)
}

func (m *Menu) taskFont() Font {
	return Font{Family: "Segoe UI", Size: math.Max(10.5, 12*m.fz), Weight: 500}
}

// taskRowH is a row with the 2 px under it.
func (m *Menu) taskRowH() float64 { return math.Ceil(m.taskFont().Size*1.45*2)/2 + 8 + 2 + 2 }

func (m *Menu) measureTask(x *Ctx) Size {
	w, h := m.MinW, 2*m.inset()-2
	for _, it := range m.Items {
		h += m.taskRowH()
		w = math.Max(w, 2*m.inset()+18+16+4+x.Measure(m.taskFont(), it.Text).W+1)
	}
	return Size{math.Ceil(w), h}
}

func (m *Menu) paintTask(x *Ctx, c Canvas) {
	t, r := x.Theme, m.Bounds
	BoxShadow(c, r, 8, 8, 24, Color{15, 23, 42, 46}) // 0 8px 24px rgba(15,23,42,.18)
	c.FillRoundRect(r, 8, t.Themed(Hex("#ffffff"), TwinFill))
	c.StrokeRoundRect(r, 8, 1, t.Themed(Hex("#cbd5e3"), TwinFill))
	f := m.taskFont()
	for i, row := range m.rows() {
		row.H -= 2
		it := m.Items[i]
		ink, icon := t.Themed(Hex("#283247"), TwinText), t.Themed(Hex("#52647c"), TwinText)
		if it.Danger {
			ink, icon = t.Themed(Hex("#9b2c22"), TwinText), t.Themed(Hex("#c2413a"), TwinText)
		}
		switch {
		case it.Disabled:
			ink, icon = ink.WithAlpha(0.45), icon.WithAlpha(0.45)
		case i == m.Active && it.Danger:
			c.FillRoundRect(row, 7, t.Themed(Hex("#fff4f3"), TwinFill))
			c.StrokeRoundRect(row, 7, 1, t.Themed(Hex("#f1b3ad"), TwinFill))
			ink = t.Themed(Hex("#b42318"), TwinText)
		case i == m.Active:
			c.FillRoundRect(row, 7, t.Themed(Hex("#ffffff"), TwinFill))
			c.StrokeRoundRect(row, 7, 1, t.Themed(Hex("#e4e8ef"), TwinFill))
			ink, icon = t.Themed(Hex("#101828"), TwinText), t.Themed(Hex("#2563eb"), TwinText)
		}
		if HasIcon(it.Icon) {
			Icon(c, it.Icon, Rect{row.X + 10, row.Y + (row.H-14)/2, 14, 14}, icon)
		}
		TextCentered(c, f, ink, row.X+9+16+4, row, it.Text)
	}
}
