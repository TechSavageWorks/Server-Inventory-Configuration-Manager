package shell

import (
	"fmt"
	"math"
	"sort"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// spot is one clickable piece of a bar: it paints itself with draw and runs
// click on a left click or Enter / Space, with the hand cursor and keyboard
// focus the page's buttons have.
type spot struct {
	ui.Node
	draw  func(x *ui.Ctx, c ui.Canvas, s *spot)
	click func()
	// after runs once click has run, with the window's context (the content fade).
	after func(x *ui.Ctx)
	// mover, when set, lets tab at of its strip be moved.
	mover *ui.TabMover
	at    int
	// tipRight opens the tooltip at tipX, beside the left bar.
	tipRight bool
	tipX     float64
	// role and on are what a screen reader is told: a tab, and the open one.
	role ui.AccRole
	on   func() bool
}

func (s *spot) AccParts(*ui.Ctx) []ui.AccPart {
	if s.on == nil {
		return nil
	}
	return []ui.AccPart{{Role: s.role, Name: s.Label, Help: s.Tooltip, At: s.Bounds, Picked: s.on(), Disabled: s.Disabled}}
}

func (s *spot) activate(x *ui.Ctx) {
	if s.click != nil {
		s.click()
	}
	if s.after != nil {
		s.after(x)
	}
	x.Invalidate()
}

func newSpot(id, label string, draw func(*ui.Ctx, ui.Canvas, *spot), click func()) *spot {
	return &spot{Node: ui.Node{ID: id, Label: label, Tooltip: "", Focusable: true, Cursor: ui.CursorHand}, draw: draw, click: click}
}

// TipPoint puts a left-bar entry's tooltip beside the bar, level with the
// entry, so it never covers the entry below.
func (s *spot) TipPoint() ui.Point {
	if !s.tipRight {
		return ui.Point{X: -1, Y: -1}
	}
	return ui.Point{X: s.tipX + 8, Y: s.Bounds.Y + 4}
}

func (s *spot) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: s.Bounds.W, H: s.Bounds.H} }
func (s *spot) Layout(_ *ui.Ctx, r ui.Rect)      { s.Bounds = r }
func (s *spot) Paint(x *ui.Ctx, c ui.Canvas) {
	if s.draw != nil {
		s.draw(x, c, s)
	}
	if x.FocusVisible(s) {
		c.StrokeRoundRect(s.Bounds.Inset(ui.Insets{Top: -2, Right: -2, Bottom: -2, Left: -2}), 8, 2, x.Theme.Primary)
	}
}

func (s *spot) Event(x *ui.Ctx, e *ui.Event) bool {
	if s.mover.Event(x, e, s.at) {
		return true
	}
	switch {
	case e.Kind == ui.MouseDown && e.Button == ui.ButtonLeft:
		x.Invalidate()
		return true
	case e.Kind == ui.MouseUp && e.Button == ui.ButtonLeft && s.Bounds.Contains(e.Pos):
		s.activate(x)
		return true
	case e.Kind == ui.KeyDown && (e.Key == ui.KeyEnter || e.Key == ui.KeySpace):
		s.activate(x)
		return true
	case e.Kind == ui.MouseMove, e.Kind == ui.MouseLeave:
		x.Invalidate()
	}
	return false
}

// textY centers one line of f in r (the page's flex align-items: center).
func textY(c ui.Canvas, f ui.Font, r ui.Rect) float64 {
	return r.Y + (r.H-c.MeasureText(f, "Ag").H)/2
}

func ui12(weight int) ui.Font { return ui.Font{Family: "Segoe UI", Size: 12, Weight: weight} }

// ---- Top bar (#globalHeader) ----

type topBar struct {
	ui.Node
	f *Frame
	// tabsX is the first area tab's left edge, where a long title ends.
	tabsX float64
	// tabs are the area tabs' places in the order shown, and mover moves them.
	tabs  []*spot
	mover *ui.TabMover
}

// areas is Areas in the order the tabs were put in.
func (t *topBar) areas() []int {
	ids := make([]string, len(Areas))
	for i, a := range Areas {
		ids[i] = string(a.ID)
	}
	var saved []string
	if t.f.Do.TabOrder != nil {
		saved = t.f.Do.TabOrder()
	}
	return ui.SavedOrder(ids, saved)
}

func (t *topBar) movable() *ui.TabMover {
	if t.mover == nil && t.f.Do.MoveTabs != nil {
		t.mover = t.f.Do.MoveTabs(func() []string {
			ids := make([]string, len(t.tabs))
			for i, s := range t.tabs {
				ids[i] = strings.TrimPrefix(s.ID, "tab-")
			}
			return ids
		}, func() []ui.Rect {
			rs := make([]ui.Rect, len(t.tabs))
			for i, s := range t.tabs {
				rs[i] = s.Bounds
			}
			return rs
		})
	}
	return t.mover
}

func (t *topBar) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{} }

// Layout places the brand at the left, the area tabs centered in the window,
// and search, the fixes pill, the role chip and Settings at the right, with
// the page's 12 px padding and gaps.
func (t *topBar) Layout(x *ui.Ctx, r ui.Rect) {
	t.Bounds = r
	m := x.Host.Measurer()
	st := t.f.State
	var kids []ui.Widget

	// Area tabs: 22 px pills, padding 4px 8px, 500 11.5px, 4 px apart.
	tabFont := ui.Font{Family: "Segoe UI", Size: 11.5, Weight: 500}
	widths := make([]float64, len(Areas))
	total := 0.0
	for i, a := range Areas {
		widths[i] = m.MeasureText(tabFont, a.Label).W + 16
		total += widths[i]
	}
	total += float64(len(Areas)-1) * 4
	tx := r.X + (r.W-total)/2
	t.tabsX = tx
	t.tabs = nil
	for n, i := range t.areas() {
		n, a := n, Areas[i]
		s := newSpot("tab-"+string(a.ID), a.Label, func(x *ui.Ctx, c ui.Canvas, s *spot) {
			active := t.f.State.Area == a.ID
			bg, fg := ui.Transparent, x.Theme.Ink2
			switch {
			case active:
				bg, fg = x.Theme.PrimarySoft, x.Theme.OnPrimarySoft
			case x.Hovered(s):
				bg, fg = x.Theme.Surface3, x.Theme.Ink
			}
			c.FillRoundRect(s.Bounds, 6, bg)
			c.Text(tabFont, fg, s.Bounds.X+8, textY(c, tabFont, s.Bounds), a.Label)
			t.mover.Paint(x, c, n, s.Bounds, x.Theme.Surface)
		}, func() {
			if t.f.Do.SelectArea != nil {
				t.f.Do.SelectArea(a.ID)
			}
		})
		s.role, s.on = ui.AccTab, func() bool { return t.f.State.Area == a.ID }
		s.after = t.f.contentEntered
		s.mover, s.at = t.movable(), n
		t.tabs = append(t.tabs, s)
		if a.ID == AreaMigration {
			s.Tooltip = "Start and watch every migration and replication, and build hosts and domain controllers"
		}
		s.Layout(x, ui.Rect{X: tx, Y: r.Y + 10, W: widths[i], H: 22})
		kids = append(kids, s)
		tx += widths[i] + 4
	}

	// Right group, laid out from the right edge inwards.
	rx := r.Right() - 12
	settingsFont := ui12(500)
	sw := m.MeasureText(settingsFont, "Settings").W + 20 + 2
	settings := newSpot("settings", "Settings", func(x *ui.Ctx, c ui.Canvas, s *spot) {
		bg := x.Theme.Surface
		if x.Hovered(s) {
			bg = x.Theme.Surface3
		}
		c.FillRoundRect(s.Bounds, 6, bg)
		c.StrokeRoundRect(s.Bounds, 6, 1, x.Theme.LineToken)
		c.Text(settingsFont, x.Theme.Ink2, s.Bounds.X+11, textY(c, settingsFont, s.Bounds), "Settings")
	}, t.f.Do.OpenSettings)
	settings.Tooltip = "Application menu"
	rx -= sw
	settings.Layout(x, ui.Rect{X: rx, Y: r.Y + 7, W: sw, H: 26})
	kids = append(kids, settings)

	if st.Role != "" {
		roleFont := ui.Font{Family: "Segoe UI", Size: 10.5, Weight: 600}
		w := m.MeasureText(roleFont, st.Role).W + 20 + 13 + 2
		// On a window 960 px wide or less the chip is its dot alone.
		dotOnly := r.W <= 960
		if dotOnly {
			w = 23
		}
		rx -= 8 + w
		role := newSpot("role", st.Role, func(x *ui.Ctx, c ui.Canvas, s *spot) {
			bg, border, fg, dot, dot2 := roleChipColors(x, t.f.State.RoleTone)
			if t.f.State.RoleTone == "receive" && x.Hovered(s) {
				bg = ui.Hex("#e3ebfb")
				if x.Theme.Name == "dark" {
					bg = x.Theme.Surface3
				}
			}
			c.FillRoundRect(s.Bounds, s.Bounds.H/2, bg)
			c.StrokeRoundRect(s.Bounds, s.Bounds.H/2, 1, border)
			dr := ui.Rect{X: s.Bounds.X + 11, Y: s.Bounds.Y + 10.5, W: 7, H: 7}
			if dotOnly {
				dr.X = s.Bounds.X + 8
			}
			c.FillRoundRect(dr, 3.5, dot)
			if dot2 != dot {
				// .is-both: the dot is half blue, half amber.
				c.PushClip(ui.Rect{X: dr.X + 3.5, Y: dr.Y, W: 3.5, H: 7})
				c.FillRoundRect(dr, 3.5, dot2)
				c.PopClip()
			}
			if !dotOnly {
				c.Text(roleFont, fg, s.Bounds.X+24, textY(c, roleFont, s.Bounds), t.f.State.Role)
			}
		}, t.f.Do.OpenRole)
		role.Tooltip = st.RoleTitle
		role.Layout(x, ui.Rect{X: rx, Y: r.Y + 6, W: w, H: 28})
		kids = append(kids, role)
	}

	if st.Fixes > 0 {
		fixFont := ui12(600)
		label := fixesLabel(st.Fixes)
		w := m.MeasureText(fixFont, label).W + 20 + 13 + 2
		rx -= 8 + w
		fixes := newSpot("fixes", label, func(x *ui.Ctx, c ui.Canvas, s *spot) {
			bg, border, fg, dot := x.Theme.WarningSoft, ui.Hex("#e5c07b"), x.Theme.WarningInk, x.Theme.Warning
			if x.Theme.Name == "dark" {
				border = ui.Hex("#92400e")
			}
			c.FillRoundRect(s.Bounds, s.Bounds.H/2, bg)
			c.StrokeRoundRect(s.Bounds, s.Bounds.H/2, 1, border)
			c.FillRoundRect(ui.Rect{X: s.Bounds.X + 11, Y: s.Bounds.Y + 9.5, W: 7, H: 7}, 3.5, dot)
			c.Text(fixFont, fg, s.Bounds.X+24, textY(c, fixFont, s.Bounds), fixesLabel(t.f.State.Fixes))
		}, t.f.Do.OpenFixes)
		fixes.Tooltip = "Servers that need you, with the fix for each"
		fixes.Layout(x, ui.Rect{X: rx, Y: r.Y + 7, W: w, H: 26})
		kids = append(kids, fixes)
	}

	rx -= 12 + 32
	search := newSpot("search", "Search", func(x *ui.Ctx, c ui.Canvas, s *spot) {
		if x.Hovered(s) {
			c.FillRoundRect(s.Bounds, 6, x.Theme.Surface3)
		}
		ui.DrawIcon(c, ui.Icons["cmdPalette"], ui.Rect{X: s.Bounds.X + 8, Y: s.Bounds.Y + 6, W: 16, H: 16}, x.Theme.Ink2, 1.4)
	}, t.f.Do.OpenSearch)
	search.Tooltip = "Jump to any server, VM, plan, report, tool, or action (Ctrl+K)"
	search.Layout(x, ui.Rect{X: rx, Y: r.Y + 6, W: 32, H: 28})
	kids = append(kids, search)

	t.Children = leftToRight(kids)
}

func fixesLabel(n int) string {
	if n == 1 {
		return "1 fix"
	}
	return fmt.Sprintf("%d fixes", n)
}

func (t *topBar) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRect(t.Bounds, x.Theme.Surface)
	c.FillRect(ui.Rect{X: t.Bounds.X, Y: t.Bounds.Bottom() - 1, W: t.Bounds.W, H: 1}, x.Theme.LineToken)
	// Emblem (22 px) and the full product name, 600 13px.
	drawEmblem(c, ui.Rect{X: t.Bounds.X + 12, Y: t.Bounds.Y + 9, W: 22, H: 22})
	brand := ui.Font{Family: "Segoe UI", Size: 13, Weight: 600}
	name := "Server Inventory and Migration Manager"
	if t.tabsX > 0 {
		name = ui.TextFits(c, brand, name, t.tabsX-12-(t.Bounds.X+42))
	}
	c.Text(brand, x.Theme.Ink, t.Bounds.X+42, textY(c, brand, t.Bounds.Inset(ui.Insets{Bottom: 1})), name)
	ui.PaintChildren(x, c, &t.Node)
}

func (t *topBar) Event(*ui.Ctx, *ui.Event) bool { return false }

// drawEmblem draws the app icon (assets/icons/server-inventory.svg, a 512
// unit square) from its own shapes and colors.
func drawEmblem(c ui.Canvas, r ui.Rect) {
	k := r.W / 512
	box := func(x, y, w, h, rad float64, col string) {
		c.FillRoundRect(ui.Rect{X: r.X + x*k, Y: r.Y + y*k, W: w * k, H: h * k}, rad*k, ui.Hex(col))
	}
	disc := func(x, y, rad float64, col string) { box(x-rad, y-rad, 2*rad, 2*rad, rad, col) }
	box(48, 48, 352, 384, 44, "#132F4C")
	for i := 0.0; i < 3; i++ {
		y := 72 + 116*i
		box(72, y, 304, 96, 14, "#2563EB")
		box(100, y+34, 132, 28, 14, "#FFFFFF")
		disc(332, y+48, 14, "#FFFFFF")
	}
	disc(368, 376, 88, "#132F4C")
	disc(368, 376, 72, "#13B8A6")
	at := func(x, y float64) ui.Point { return ui.Point{X: r.X + x*k, Y: r.Y + y*k} }
	c.StrokePath([][]ui.Point{{at(334, 376), at(357, 399), at(405, 349)}}, 22*k, ui.Hex("#FFFFFF"))
}

// ---- Left bar (#discoveryNav, #migrationNav: .tool-nav.sd-rail) ----

type railBar struct {
	ui.Node
	f *Frame
}

func (b *railBar) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{} }

func (b *railBar) Layout(x *ui.Ctx, r ui.Rect) {
	b.Bounds = r
	b.Children = nil
	if r.W == 0 {
		return
	}
	open := b.f.State.RailOpen
	area := b.f.State.Area
	inner := r.W - 10 - 1 // 5 px each side, 1 px right border
	toggle := newSpot("rail-toggle", "Show tool names", func(x *ui.Ctx, c ui.Canvas, s *spot) {
		bg := x.Theme.Surface2
		if x.Hovered(s) {
			bg = x.Theme.Surface3
		}
		c.FillRoundRect(s.Bounds, 6, bg)
		c.StrokeRoundRect(s.Bounds, 6, 1, x.Theme.LineToken)
		f := ui12(600)
		glyph := "»"
		if b.f.State.RailOpen {
			glyph = "«"
		}
		w := c.MeasureText(f, glyph).W
		c.Text(f, x.Theme.Ink2, s.Bounds.X+(s.Bounds.W-w)/2, textY(c, f, s.Bounds), glyph)
	}, b.f.Do.ToggleRail)
	tw := 34.0
	tx := r.X + 5
	if open {
		tx = r.X + 5 + inner - tw
	}
	toggle.Layout(x, ui.Rect{X: tx, Y: r.Y + 7, W: tw, H: 24})
	b.Children = append(b.Children, toggle)

	y := r.Y + 37
	for gi, g := range Rails[area] {
		if open {
			if gi > 0 {
				y += 4
			}
			y += 22 // the group title row
		} else if gi > 0 {
			y += 2
		}
		for _, tool := range g.Tools {
			tool := tool
			h := 32.0
			s := newSpot("tool-"+tool.ID, tool.Label, func(x *ui.Ctx, c ui.Canvas, s *spot) {
				b.paintTool(x, c, s, tool)
			}, func() {
				if b.f.Do.SelectTool != nil {
					b.f.Do.SelectTool(area, tool.ID)
				}
			})
			if s.Tooltip = tool.Tip; s.Tooltip == "" && !open {
				s.Tooltip = tool.Label
			}
			s.role, s.on = ui.AccTab, func() bool { return b.f.State.Tool[area] == tool.ID }
			s.after = b.f.contentEntered
			s.tipRight, s.tipX = true, r.Right()
			s.Layout(x, ui.Rect{X: r.X + 5, Y: y, W: inner, H: h})
			b.Children = append(b.Children, s)
			y += h + 2
		}
	}
}

func (b *railBar) paintTool(x *ui.Ctx, c ui.Canvas, s *spot, tool Tool) {
	st := b.f.State
	active := st.Tool[st.Area] == tool.ID
	r := s.Bounds
	ink := x.Theme.Ink2
	iconCol := ui.Hex("#52647c")
	if x.Theme.Name == "dark" {
		iconCol = x.Theme.Ink2
	}
	switch {
	case tool.Primary && active:
		// .rail-primary.active: solid blue, open or not.
		bg := x.Theme.Primary
		if x.Hovered(s) {
			bg = x.Theme.PrimaryHover
		}
		c.FillRoundRect(r, 6, bg)
		ink, iconCol = x.Theme.OnPrimary, x.Theme.OnPrimary
	case tool.Primary:
		// .rail-primary:not(.active): a light blue entry when open, only a
		// blue icon when closed.
		dark := x.Theme.Name == "dark"
		pick := func(light, dk ui.Color) ui.Color {
			if dark {
				return dk
			}
			return light
		}
		iconCol = pick(ui.Hex("#2563eb"), ui.Hex("#93c5fd"))
		ink = pick(ui.Hex("#1d4ed8"), ui.Hex("#93c5fd"))
		if st.RailOpen {
			bg, line := pick(ui.Hex("#eff6ff"), x.Theme.PrimarySoft), pick(ui.Hex("#b9cdf2"), x.Theme.LineToken)
			if x.Hovered(s) {
				bg, line = pick(ui.Hex("#e3ebfb"), x.Theme.Surface3), x.Theme.Primary
			}
			c.FillRoundRect(r, 6, bg)
			c.StrokeRoundRect(r, 6, 1, line)
		} else if x.Hovered(s) {
			c.FillRoundRect(r, 6, x.Theme.Surface3)
		}
	case active:
		c.FillRoundRect(r, 6, x.Theme.PrimarySoft)
		ink, iconCol = x.Theme.OnPrimarySoft, x.Theme.Primary
		if x.Theme.Name == "dark" {
			iconCol = ui.Hex("#93c5fd") // blue on --primary-soft is unreadable in dark
		}
	case x.Hovered(s):
		c.FillRoundRect(r, 6, x.Theme.Surface3)
	}
	ui.DrawIcon(c, ui.Icons[tool.Icon], ui.Rect{X: r.X + 8, Y: r.Y + 7, W: 18, H: 18}, iconCol, 1.4)
	if !st.RailOpen {
		return
	}
	f := ui.Font{Family: "Segoe UI", Size: 13, Weight: 500}
	label := tool.Label
	if tool.Primary {
		label = "+ " + label
		f.Weight = 600
	}
	c.Text(f, ink, r.X+34, textY(c, f, r), label)
	if tool.Hint != "" {
		hf := ui.Font{Family: "Segoe UI", Size: 11, Weight: 400}
		w := c.MeasureText(hf, tool.Hint).W
		c.Text(hf, x.Theme.Ink2, r.Right()-8-w, textY(c, hf, r), tool.Hint)
	}
}

func (b *railBar) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRect(b.Bounds, x.Theme.Surface)
	c.FillRect(ui.Rect{X: b.Bounds.Right() - 1, Y: b.Bounds.Y, W: 1, H: b.Bounds.H}, x.Theme.LineToken)
	if b.f.State.RailOpen {
		y := b.Bounds.Y + 37
		f := ui.Font{Family: "Segoe UI", Size: 11, Weight: 650}
		for gi, g := range Rails[b.f.State.Area] {
			if gi > 0 {
				y += 4
			}
			c.Text(f, x.Theme.Ink2, b.Bounds.X+12, y+4, strings.ToUpper(g.Title))
			y += 22 + float64(len(g.Tools))*34
		}
	}
	ui.PaintChildren(x, c, &b.Node)
}

func (b *railBar) Event(*ui.Ctx, *ui.Event) bool { return false }

// ---- Status bar (.status-bar) ----

type statusBar struct {
	ui.Node
	f *Frame
	// act is the activity pill's place (the popover's anchor).
	act ui.Rect
	// texts are the plain words after the bell.
	texts []statusText
}

func (s *statusBar) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{} }

func (s *statusBar) Layout(x *ui.Ctx, r ui.Rect) {
	s.Bounds = r
	m := x.Host.Measurer()
	st := s.f.State
	f := ui.Font{Family: "Segoe UI", Size: 11, Weight: 400}
	s.Children = nil
	s.act = ui.Rect{}
	px := r.X + 12 + 7 + 5 + m.MeasureText(f, connectedText(st.Connected)).W + 8
	if st.Activity != "" {
		af := ui.Font{Family: "Segoe UI", Size: 11, Weight: 500}
		w := 8 + 5 + 6 + m.MeasureText(af, st.Activity).W + 6 + 6 + 8
		act := newSpot("activity", st.Activity, func(x *ui.Ctx, c ui.Canvas, sp *spot) {
			if x.Hovered(sp) {
				c.FillRoundRect(sp.Bounds, 4, x.Theme.Surface3)
			}
			dot := x.Theme.Success
			if s.f.State.Attention {
				dot = ui.Hex("#d08a14")
			}
			c.FillRoundRect(ui.Rect{X: sp.Bounds.X + 9, Y: sp.Bounds.Y + 7.5, W: 5, H: 5}, 2.5, dot)
			c.Text(af, x.Theme.Ink2, sp.Bounds.X+20, textY(c, af, sp.Bounds), s.f.State.Activity+"  ▾")
		}, s.f.Do.OpenActivity)
		act.Tooltip = "Active collections, copies, syncs, restores, and cutovers"
		act.Layout(x, ui.Rect{X: px, Y: r.Y + 3, W: w, H: 20})
		s.act = act.Bounds
		s.Children = append(s.Children, act)
		px += w + 6
	}
	bell := newSpot("alerts", "Alerts", func(x *ui.Ctx, c ui.Canvas, sp *spot) {
		if x.Hovered(sp) {
			c.FillRoundRect(sp.Bounds, 8, x.Theme.Surface3)
		}
		ui.DrawIcon(c, ui.Icons["bellAlerts"], ui.Rect{X: sp.Bounds.X + 4.5, Y: sp.Bounds.Y + 3.5, W: 13, H: 13}, x.Theme.Ink2, 1.4)
	}, s.f.Do.OpenAlerts)
	bell.Tooltip = st.BellTip
	if bell.Tooltip == "" {
		bell.Tooltip = "Open Alerts"
	}
	bell.Label = bell.Tooltip
	bell.Layout(x, ui.Rect{X: px, Y: r.Y + 3, W: 22, H: 20})
	s.Children = append(s.Children, bell)
	px += 22
	if st.Bell > 0 {
		px += bellBadgeW(m, st.Bell) + 1
	}
	px += 9

	// The computer, or that the application lacks administrator rights with
	// the way to get them, then the agents.
	s.texts = nil
	text := func(t string, font ui.Font, warn bool) {
		w := m.MeasureText(font, t).W
		s.texts = append(s.texts, statusText{t, font, warn, px})
		px += w + 8
	}
	semi := ui.Font{Family: "Segoe UI", Size: 11, Weight: 600}
	if st.NotAdmin {
		text("Not running as administrator", semi, true)
		up := statusLink("elevate", "Restart as administrator", semi, s.f.Do.Elevate)
		up.Tooltip = "Opens the application again with administrator rights. Windows asks you to allow it first."
		w := m.MeasureText(semi, up.Label).W + 4
		up.Layout(x, ui.Rect{X: px, Y: r.Y + 3, W: w, H: 20})
		s.Children = append(s.Children, up)
		px += w + 8
	} else if st.Computer != "" {
		text(st.Computer, f, false)
	}
	if st.Agents != "" {
		text(st.Agents, f, false)
	}

	// From the right: Keyboard shortcuts, Consoles and the theme.
	n := s.f.net
	netW := 0.0
	if n != nil && !n.Off {
		netW = n.Measure(x, ui.Size{}).W + 7
	}
	end := r.Right() - 12
	tf := f
	themeW := m.MeasureText(tf, themeLabel(st.Dark)).W + 12
	consW := 0.0
	if st.Consoles > 0 {
		consW = m.MeasureText(semi, consolesText(st.Consoles)).W + 18
	}
	// Shortcuts is in the app menu too, so it gives way when the bar is full.
	keysW := m.MeasureText(semi, "Keyboard shortcuts").W + 4
	if s.f.Do.OpenShortcuts != nil && end-keysW-8-themeW-consW-8-netW >= px {
		keys := statusLink("shortcuts", "Keyboard shortcuts", semi, s.f.Do.OpenShortcuts)
		keys.Layout(x, ui.Rect{X: end - keysW, Y: r.Y + 3, W: keysW, H: 20})
		s.Children = append(s.Children, keys)
		end -= keysW + 8
	}
	if consW > 0 {
		label := consolesText(st.Consoles)
		cons := newSpot("consoles", label, func(x *ui.Ctx, c ui.Canvas, sp *spot) {
			bg := ui.Hex("#1f5fbf")
			if x.Hovered(sp) {
				bg = ui.Hex("#174b99")
			}
			c.FillRoundRect(sp.Bounds, 9, bg)
			c.Text(semi, ui.Hex("#ffffff"), sp.Bounds.X+9, textY(c, semi, sp.Bounds), sp.Label)
		}, s.f.Do.OpenConsoles)
		cons.Tooltip = "Show the console window again. Open consoles keep running while it is hidden."
		cons.Layout(x, ui.Rect{X: end - consW, Y: r.Y + 4, W: consW, H: 18})
		s.Children = append(s.Children, cons)
		end -= consW + 8
	}
	label := themeLabel(st.Dark)
	theme := newSpot("theme", label, func(x *ui.Ctx, c ui.Canvas, sp *spot) {
		if x.Hovered(sp) {
			c.FillRoundRect(sp.Bounds, 9, x.Theme.Surface3)
		}
		c.Text(tf, x.Theme.Ink2, sp.Bounds.X+6, textY(c, tf, sp.Bounds), themeLabel(s.f.State.Dark))
	}, s.f.Do.ToggleTheme)
	theme.Tooltip = themeTip(st.Dark, st.ThemeSet)
	theme.Layout(x, ui.Rect{X: end - themeW, Y: r.Y + 4, W: themeW, H: 18})
	s.Children = append(s.Children, theme)
	if n != nil {
		// The page's pill is 26.6 px and hangs over the 24 px bar's edges;
		// here it keeps inside the bar, 1 px from its top line and bottom.
		w := n.Measure(x, ui.Size{}).W
		right := theme.Bounds.X - 7
		if w > right-px {
			w = right - px
		}
		n.Hidden = w < 160 || n.Off
		n.Layout(x, ui.Rect{X: right - w, Y: r.Y + 2, W: w, H: r.H - 3})
		s.Children = append(s.Children, n)
	}
	leftToRight(s.Children)
}

// leftToRight orders a bar's controls as they are seen, for the Tab key.
func leftToRight(kids []ui.Widget) []ui.Widget {
	sort.SliceStable(kids, func(i, j int) bool { return kids[i].Base().Bounds.X < kids[j].Base().Bounds.X })
	return kids
}

func connectedText(ok bool) string {
	if ok {
		return "Connected"
	}
	return "Not connected"
}

// themeTip is #statusTheme's title.
func themeTip(dark bool, set string) string {
	to, now := "dark", "light"
	if dark {
		to, now = "light", "dark"
	}
	tip := "Switch to " + to + " mode"
	if set != "light" && set != "dark" {
		tip += " (now " + now + ", as Windows is set)"
	}
	return tip
}

func themeLabel(dark bool) string {
	if dark {
		return "Theme: Dark"
	}
	return "Theme: Light"
}

func (s *statusBar) Paint(x *ui.Ctx, c ui.Canvas) {
	st := s.f.State
	c.FillRect(s.Bounds, x.Theme.Surface)
	c.FillRect(ui.Rect{X: s.Bounds.X, Y: s.Bounds.Y, W: s.Bounds.W, H: 1}, x.Theme.LineToken)
	f := ui.Font{Family: "Segoe UI", Size: 11, Weight: 400}
	dot := ui.Hex("#42c989")
	if !st.Connected {
		dot = x.Theme.Danger
	}
	c.FillRoundRect(ui.Rect{X: s.Bounds.X + 12, Y: s.Bounds.Y + 9, W: 7, H: 7}, 3.5, dot)
	c.Text(f, x.Theme.Ink2, s.Bounds.X+24, textY(c, f, s.Bounds), connectedText(st.Connected))
	ui.PaintChildren(x, c, &s.Node)
	for _, t := range s.texts {
		col := x.Theme.Ink2
		if t.warn {
			col = x.Theme.Themed(ui.Hex("#9a6700"), ui.TwinText)
		}
		c.Text(t.font, col, t.x, textY(c, t.font, s.Bounds), t.text)
	}
	if st.Bell > 0 {
		if bell := ui.Find(s, "alerts"); bell != nil {
			b, bg := bell.Base().Bounds, ui.Hex("#d08a14")
			if st.BellBad {
				bg = ui.Hex("#c2413a")
			}
			p := ui.Rect{X: b.Right(), Y: b.Y + 1.5, W: bellBadgeW(c, st.Bell), H: 17}
			c.FillRoundRect(p, 8.5, bg)
			t := bellText(st.Bell)
			c.Text(bellFont, ui.Hex("#ffffff"), p.X+(p.W-c.MeasureText(bellFont, t).W)/2, textY(c, bellFont, p), t)
		}
	}
}

// statusText is one plain word of the bar at x.
type statusText struct {
	text string
	font ui.Font
	warn bool
	x    float64
}

// statusLink is a .link-button in the bar.
func statusLink(id, label string, f ui.Font, do func()) *spot {
	return newSpot(id, label, func(x *ui.Ctx, c ui.Canvas, sp *spot) {
		col := ui.Hex("#1f5fbf")
		if x.Hovered(sp) {
			col = ui.Hex("#123f85")
		}
		col = x.Theme.Themed(col, ui.TwinText)
		y := textY(c, f, sp.Bounds)
		size := c.MeasureText(f, sp.Label)
		c.Text(f, col, sp.Bounds.X+2, y, sp.Label)
		c.FillRect(ui.Rect{X: sp.Bounds.X + 2, Y: y + size.H - 1, W: size.W, H: 1}, col)
	}, do)
}

func consolesText(n int) string { return fmt.Sprintf("Consoles (%d)", n) }

var bellFont = ui.Font{Family: "Consolas", Size: 10.5, Weight: 600}

func bellText(n int) string {
	if n > 99 {
		return "99+"
	}
	return fmt.Sprint(n)
}

func bellBadgeW(m interface {
	MeasureText(f ui.Font, s string) ui.Size
}, n int) float64 {
	return math.Max(17, m.MeasureText(bellFont, bellText(n)).W+10)
}

func (s *statusBar) Event(*ui.Ctx, *ui.Event) bool { return false }

// roleChipColors are .role-chip and its .is-* tones: fill, border, text
// and the dot (two colors for .is-both). The page gives console, idle and
// warn dark twins; send, both and the plain chip keep their light look.
func roleChipColors(x *ui.Ctx, tone string) (bg, border, fg, dot, dot2 ui.Color) {
	dark := x.Theme.Name == "dark"
	switch tone {
	case "send":
		bg, border, fg, dot = ui.Hex("#fff9ea"), ui.Hex("#f0cf8a"), ui.Hex("#8a5610"), ui.Hex("#d08a14")
	case "both":
		bg, border, fg, dot = ui.Hex("#f8f5ff"), ui.Hex("#d9cdf0"), ui.Hex("#4b3a78"), ui.Hex("#2563eb")
		return bg, border, fg, dot, ui.Hex("#d08a14")
	case "console":
		bg, border, fg, dot = ui.Hex("#f0f6ff"), ui.Hex("#bfd6f6"), ui.Hex("#1e4273"), ui.Hex("#2b78c5")
		if dark {
			bg, border, fg = ui.Hex("#17273e"), ui.Hex("#2d4c78"), ui.Hex("#b7d3fa")
		}
	case "idle":
		bg, border, fg, dot = ui.Hex("#f3f5f8"), ui.Hex("#d5dde8"), ui.Hex("#475569"), ui.Hex("#94a3b8")
		if dark {
			bg, border, fg = ui.Hex("#1d2430"), ui.Hex("#334155"), ui.Hex("#cbd5e1")
		}
	case "warn":
		bg, border, fg, dot = ui.Hex("#fff4d6"), ui.Hex("#e9c46a"), ui.Hex("#8a5610"), ui.Hex("#d08a14")
		if dark {
			bg, border, fg = ui.Hex("#3a2b10"), ui.Hex("#8a5c16"), ui.Hex("#fcd34d")
		}
	default:
		bg, border, fg, dot = ui.Hex("#eff6ff"), ui.Hex("#b9cdf2"), ui.Hex("#1d4ed8"), ui.Hex("#2563eb")
	}
	return bg, border, fg, dot, dot
}

// ActivityAnchor is where the status bar's activity pill sits (zero
// while it is hidden): the activity popover opens above it.
func (f *Frame) ActivityAnchor() ui.Rect {
	if f.status == nil {
		return ui.Rect{}
	}
	return f.status.act
}
