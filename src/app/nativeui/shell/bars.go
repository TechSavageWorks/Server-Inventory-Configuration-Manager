package shell

import (
	"fmt"
	"math"
	"sort"
	"strconv"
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
	tabsX    float64
	noEmblem bool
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
			c.Text(tabFont, fg, s.Bounds.X+tabPad(s.Bounds.W, widths[i]), textY(c, tabFont, s.Bounds), tabText(c, tabFont, a.Label, s.Bounds.W, widths[i]))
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
		if rx-8-w-44-8-total < r.X+42 {
			// A window zoomed in far has room for the number alone.
			label = strconv.Itoa(st.Fixes)
			w = m.MeasureText(fixFont, label).W + 20 + 13 + 2
		}
		shown := label
		rx -= 8 + w
		fixes := newSpot("fixes", fixesLabel(st.Fixes), func(x *ui.Ctx, c ui.Canvas, s *spot) {
			bg, border, fg, dot := x.Theme.WarningSoft, ui.Hex("#e5c07b"), x.Theme.WarningInk, x.Theme.Warning
			if x.Theme.Name == "dark" {
				border = ui.DarkTwin(border, ui.TwinFill)
			}
			c.FillRoundRect(s.Bounds, s.Bounds.H/2, bg)
			c.StrokeRoundRect(s.Bounds, s.Bounds.H/2, 1, border)
			c.FillRoundRect(ui.Rect{X: s.Bounds.X + 11, Y: s.Bounds.Y + 9.5, W: 7, H: 7}, 3.5, dot)
			c.Text(fixFont, fg, s.Bounds.X+24, textY(c, fixFont, s.Bounds), shown)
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

	// Centered tabs that would reach the right group move left over the name,
	// and over the emblem when even that is not enough.
	t.noEmblem = false
	// A window zoomed in as far as it goes first drops search (Ctrl+K opens
	// it), then the role's dot, and shortens the tabs last.
	need := total + 8 + 4 + r.X
	drop := func(id string, room float64) {
		for i, k := range kids {
			if need > rx && k.Base().ID == id {
				kids = append(kids[:i], kids[i+1:]...)
				for _, o := range kids {
					if b := o.Base().Bounds; o.Base().ID == "fixes" && id == "role" {
						b.X += room
						o.Layout(x, b)
					}
				}
				rx += room
				return
			}
		}
	}
	drop("search", 44)
	drop("role", 8+23)
	if over := need - rx; over > 0 {
		// The longest give way first, so a short one keeps its letters.
		widths := make([]float64, len(t.tabs))
		for i, s := range t.tabs {
			widths[i] = s.Bounds.W
		}
		most := widest(widths, over)
		for _, s := range t.tabs {
			b := s.Bounds
			b.W = math.Min(b.W, most)
			if s.Tooltip == "" {
				s.Tooltip = s.Label
			}
			s.Layout(x, b)
		}
		total -= over
	}
	if by := t.tabsX + total + 8 - rx; by > 0 {
		t.tabsX = math.Max(r.X+4, t.tabsX-by)
		t.noEmblem = t.tabsX < r.X+42
		at := t.tabsX
		for _, s := range t.tabs {
			b := s.Bounds
			b.X = at
			s.Layout(x, b)
			at += b.W + 4
		}
	}
	t.Children = leftToRight(kids)
}

// tabPad is a tab's side padding: a shortened tab gives most of it to its
// letters.
func tabPad(w, full float64) float64 {
	if w < full {
		return 4
	}
	return 8
}

func tabText(c ui.Canvas, f ui.Font, label string, w, full float64) string {
	return ui.TextFits(c, f, label, w-2*tabPad(w, full)+1)
}

// widest is the most a tab may take so that together they take over less.
func widest(w []float64, over float64) float64 {
	sum := -over
	for _, v := range w {
		sum += v
	}
	w = append([]float64(nil), w...)
	sort.Float64s(w)
	for i, v := range w {
		if each := sum / float64(len(w)-i); v >= each {
			return math.Max(20, each)
		}
		sum -= v
	}
	return math.Inf(1)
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
	if t.noEmblem {
		ui.PaintChildren(x, c, &t.Node)
		return
	}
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

// railTitleH is a group's name in the open left bar.
const railTitleH = 24.3

type railBar struct {
	ui.Node
	f *Frame
}

func (b *railBar) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{} }

// lit reports whether tool shows as the open one: its own, or Jobs for a tool
// without an entry here (.sd-rail-parent), which is reached from a job row or
// from New migration.
func (b *railBar) lit(area Area, tool Tool) bool {
	at := b.f.State.Tool[area]
	if at == tool.ID {
		return true
	}
	if area != AreaMigration || tool.ID != "servers" || at == "" {
		return false
	}
	for _, g := range Rails[area] {
		for _, t := range g.Tools {
			if t.ID == at {
				return false
			}
		}
	}
	return true
}

func (b *railBar) Layout(x *ui.Ctx, r ui.Rect) {
	b.Bounds = r
	b.Children = nil
	if r.W == 0 {
		return
	}
	open := b.f.State.RailOpen
	area := b.f.State.Area
	side := (r.W - 34) / 2 // 5 px at 44 px, 3 px at the 40 px of a narrow window
	if open {
		side = 7
	}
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
	tx := r.X + side
	if open {
		toggle.Label = "Hide tool names"
		tx = r.Right() - side - tw
	}
	toggle.Tooltip = toggle.Label
	toggle.Layout(x, ui.Rect{X: tx, Y: r.Y + 7, W: tw, H: 24})
	b.Children = append(b.Children, toggle)

	y := r.Y + 37
	for _, g := range Rails[area] {
		h := 32.0
		if open {
			h = 30
			y += railTitleH
		}
		for _, tool := range g.Tools {
			tool := tool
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
			s.Layout(x, ui.Rect{X: r.X + side, Y: y, W: r.W - 2*side, H: h})
			b.Children = append(b.Children, s)
			y += h + 2
			if tool.Primary {
				y += 4
			}
		}
	}
}

func (b *railBar) paintTool(x *ui.Ctx, c ui.Canvas, s *spot, tool Tool) {
	st := b.f.State
	active := b.lit(st.Area, tool)
	own := st.Tool[st.Area] == tool.ID
	r := s.Bounds
	ink, weight := x.Theme.Ink, 500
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
		// .rail-primary:not(.active): a light blue entry, open or not.
		dark := x.Theme.Name == "dark"
		pick := func(light, dk ui.Color) ui.Color {
			if dark {
				return dk
			}
			return light
		}
		iconCol = pick(ui.Hex("#2563eb"), ui.Hex("#93c5fd"))
		ink = pick(ui.Hex("#1d4ed8"), ui.Hex("#93c5fd"))
		bg, line := pick(ui.Hex("#eff6ff"), x.Theme.PrimarySoft), pick(ui.Hex("#b9cdf2"), x.Theme.LineToken)
		if x.Hovered(s) {
			bg, line = pick(ui.Hex("#e3ebfb"), x.Theme.Surface3), x.Theme.Primary
		}
		c.FillRoundRect(r, 6, bg)
		c.StrokeRoundRect(r, 6, 1, line)
	case active:
		c.FillRoundRect(r, 6, x.Theme.PrimarySoft)
		ink, weight = x.Theme.OnPrimarySoft, 600
		if own {
			iconCol = x.Theme.Primary
			if x.Theme.Name == "dark" {
				iconCol = ui.Hex("#93c5fd") // blue on --primary-soft is unreadable in dark
			}
		}
	case x.Hovered(s):
		if st.RailOpen {
			c.FillRoundRect(r, 6, x.Theme.Surface2)
		} else {
			c.FillRoundRect(r, 6, x.Theme.Surface3)
		}
	}
	if !st.RailOpen {
		ui.DrawIcon(c, ui.Icons[tool.Icon], ui.Rect{X: r.X + 8, Y: r.Y + 7, W: 18, H: 18}, iconCol, 1.4)
		return
	}
	ui.DrawIcon(c, ui.Icons[tool.Icon], ui.Rect{X: r.X + 9, Y: r.Y + 7, W: 16, H: 16}, iconCol, 1.4)
	f := ui.Font{Family: "Segoe UI", Size: 12.5, Weight: weight}
	label := tool.Label
	if tool.Primary {
		label = "+ " + label
		f.Weight = 650
	}
	// .tool-name clips what doesn't fit; its badges share the room left.
	in := ui.Rect{X: r.X + 33, Y: r.Y, W: r.W - 42, H: r.H}
	// A state that is a little too long may go nearer the edge.
	c.PushClip(ui.Rect{X: in.X, Y: in.Y, W: in.W + 6, H: in.H})
	defer c.PopClip()
	c.Text(f, ink, in.X, textY(c, f, r), label)
	badges := st.Badges[tool.ID]
	if len(badges) == 0 {
		return
	}
	bf := ui.Font{Family: "Segoe UI", Size: 10.5, Weight: 500}
	free, ws := in.W-c.MeasureText(f, label).W, make([]float64, len(badges))
	for i, t := range badges {
		ws[i] = math.Max(18, c.MeasureText(bf, t).W+4)
		free -= ws[i]
	}
	// .tool-name's gap stays as long as the states fit with it.
	gap := math.Max(4.2, free/float64(len(badges)))
	if free+6 < 4.2*float64(len(badges)) {
		gap = math.Max(1.5, (free+6)/float64(len(badges)))
	}
	bx := in.X + c.MeasureText(f, label).W
	for i, t := range badges {
		bx += gap
		c.Text(bf, ui.Hex("#8a95a6"), bx+2, textY(c, bf, r), t)
		bx += ws[i]
	}
}

func (b *railBar) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRect(b.Bounds, x.Theme.Surface)
	c.FillRect(ui.Rect{X: b.Bounds.Right() - 1, Y: b.Bounds.Y, W: 1, H: b.Bounds.H}, x.Theme.LineToken)
	if b.f.State.RailOpen {
		y := b.Bounds.Y + 37
		f := ui.Font{Family: "Segoe UI", Size: 11, Weight: 600}
		for _, g := range Rails[b.f.State.Area] {
			c.Text(f, x.Theme.Ink2, b.Bounds.X+15, y+5, strings.ToUpper(g.Title))
			y += railTitleH + float64(len(g.Tools))*32
			if g.Tools[0].Primary {
				y += 4
			}
		}
	}
	ui.PaintChildren(x, c, &b.Node)
}

func (b *railBar) Event(*ui.Ctx, *ui.Event) bool { return false }

// railGrip is .sd-rail-grip beside the left bar: drag it to make the bar
// wider or to close it; a double click, Enter or Space shows or hides the
// names, Left and Right move it.
type railGrip struct {
	ui.Node
	f        *Frame
	dragging bool
	x0, w0   float64
}

func newRailGrip(f *Frame) *railGrip {
	g := &railGrip{f: f}
	g.ID, g.Label = "rail-grip", "Resize the tool list"
	g.Tooltip = "Drag to resize the tool list; double-click to show or hide tool names"
	g.Focusable, g.Cursor = true, ui.CursorResizeEW
	return g
}

func (g *railGrip) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{} }
func (g *railGrip) Layout(_ *ui.Ctx, r ui.Rect)      { g.Bounds = r }
func (g *railGrip) Paint(x *ui.Ctx, c ui.Canvas) {
	if x.Hovered(g) || g.dragging || x.FocusVisible(g) {
		b := g.Bounds
		c.FillRect(ui.Rect{X: b.X + math.Min(3, b.W-2), Y: b.Y + 12, W: 2, H: b.H - 24}, x.Theme.Primary)
	}
}

func (g *railGrip) Event(x *ui.Ctx, e *ui.Event) bool {
	st := g.f.State
	set := func(open bool, w float64) {
		if g.f.Do.SetRail != nil {
			g.f.Do.SetRail(open, w)
		}
		x.Invalidate()
	}
	w := g.f.railWidth()
	switch e.Kind {
	case ui.MouseDown:
		if e.Button != ui.ButtonLeft {
			return false
		}
		if e.Clicks == 2 {
			g.dragging = false
			set(!st.RailOpen, 0)
			return true
		}
		x.Capture(g)
		g.dragging, g.x0, g.w0 = true, e.Pos.X, w
		x.Invalidate()
		return true
	case ui.MouseMove:
		if g.dragging {
			if to := g.w0 + e.Pos.X - g.x0; to < 110 {
				if st.RailOpen {
					set(false, 0)
				}
			} else {
				set(true, RailW(to))
			}
		} else {
			x.Invalidate()
		}
		return g.dragging
	case ui.MouseUp:
		was := g.dragging
		g.dragging = false
		x.Invalidate()
		return was
	case ui.MouseLeave:
		x.Invalidate()
	case ui.KeyDown:
		switch e.Key {
		case ui.KeyArrowRight:
			if st.RailOpen {
				set(true, RailW(w+16))
			} else {
				set(true, 0)
			}
		case ui.KeyArrowLeft:
			if st.RailOpen && w-16 < 160 {
				set(false, 0)
			} else if st.RailOpen {
				set(true, RailW(w-16))
			}
		case ui.KeyEnter, ui.KeySpace:
			set(!st.RailOpen, 0)
		default:
			return false
		}
		return true
	}
	return false
}

// ---- Status bar (.status-bar) ----

type statusBar struct {
	ui.Node
	f *Frame
	// act is the activity pill's place (the popover's anchor).
	act ui.Rect
	// texts are the plain words after the bell.
	texts []statusText
	// link is Connected with its dot.
	link ui.Rect
}

// TipAt says what the connection dot and the computer's name mean
// (#statusConnection's and #elevationBadge's titles).
func (s *statusBar) TipAt(p ui.Point) string {
	if s.link.Contains(p) {
		return "This window is connected to the application running on this computer. If the application closes, this turns red."
	}
	for _, t := range s.texts {
		if t.tip != "" && p.X >= t.x && p.X < t.x+t.w {
			return t.tip
		}
	}
	return ""
}

func (s *statusBar) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{} }

func (s *statusBar) Layout(x *ui.Ctx, r ui.Rect) {
	s.Bounds = r
	m := x.Host.Measurer()
	st := s.f.State
	f := ui.Font{Family: "Segoe UI", Size: 11, Weight: 400}
	s.Children = nil
	s.link = ui.Rect{X: r.X + 12, Y: r.Y, W: 12 + m.MeasureText(f, connectedText(st.Connected)).W, H: r.H}
	s.act = ui.Rect{}
	px := r.X + 12 + 7 + 5 + m.MeasureText(f, connectedText(st.Connected)).W + 10.5
	if st.Activity != "" {
		af := ui.Font{Family: "Segoe UI", Size: 11, Weight: 500}
		w := 8 + 5 + 6 + m.MeasureText(af, st.Activity).W + 6 + 6 + 8
		// The bell keeps its place on a window zoomed in as far as it goes.
		full := w
		w = math.Max(30, math.Min(w, r.Right()-px-bellW-bellBadgeW(m, st.Bell)-2))
		act := newSpot("activity", st.Activity, func(x *ui.Ctx, c ui.Canvas, sp *spot) {
			if x.Hovered(sp) {
				c.FillRoundRect(sp.Bounds, 4, x.Theme.Surface3)
			}
			dot := x.Theme.Themed(ui.Hex("#2563eb"), ui.TwinFill)
			if s.f.State.Attention {
				dot = ui.Hex("#d08a14")
			}
			c.FillRoundRect(ui.Rect{X: sp.Bounds.X + 9, Y: sp.Bounds.Y + 7, W: 6, H: 6}, 3, dot)
			words := s.f.State.Activity + "  ▾"
			if w < full {
				words = ui.TextFits(c, af, words, w-22)
			}
			c.Text(af, x.Theme.Ink2, sp.Bounds.X+21, textY(c, af, sp.Bounds), words)
		}, s.f.Do.OpenActivity)
		act.Tooltip = "Active collections, copies, syncs, restores, and cutovers"
		act.Layout(x, ui.Rect{X: px, Y: r.Y + 3, W: w, H: 20})
		s.act = act.Bounds
		s.Children = append(s.Children, act)
		px += w + 0.5
	}
	bell := newSpot("alerts", "Alerts", func(x *ui.Ctx, c ui.Canvas, sp *spot) {
		if x.Hovered(sp) {
			c.FillRoundRect(ui.Rect{X: sp.Bounds.X, Y: sp.Bounds.Y, W: bellW, H: sp.Bounds.H}, 8, x.Theme.Surface3)
		}
		ui.DrawIcon(c, ui.Icons["bellAlerts"], ui.Rect{X: sp.Bounds.X + 4.5, Y: sp.Bounds.Y + 3.5, W: 13, H: 13}, x.Theme.Ink2, 1.4)
	}, s.f.Do.OpenAlerts)
	bell.Tooltip = st.BellTip
	if bell.Tooltip == "" {
		bell.Tooltip = "Open Alerts"
	}
	bell.Label = bell.Tooltip
	// Its number belongs to it and takes the click too.
	w := bellW
	if st.Bell > 0 {
		w += bellBadgeW(m, st.Bell)
	}
	bell.Layout(x, ui.Rect{X: px, Y: r.Y + 3, W: w, H: 20})
	s.Children = append(s.Children, bell)
	px += w + 9
	if st.Bell > 0 {
		px++
	}

	bellEnd := px

	// The computer, or that the application lacks administrator rights with
	// the way to get them, then the agents.
	s.texts = nil
	text := func(t string, font ui.Font, warn bool, tip string) {
		w := m.MeasureText(font, t).W
		s.texts = append(s.texts, statusText{t, font, warn, px, w, tip})
		px += w + 8
	}
	semi := ui.Font{Family: "Segoe UI", Size: 11, Weight: 600}
	if st.NotAdmin {
		text("Not running as administrator", semi, true, "Reading this server, restoring, moving file shares to this computer, receiving and sending disks, and boot and firewall changes need administrator rights. Choose Restart as administrator.")
		up := statusLink("elevate", "Restart as administrator", semi, s.f.Do.Elevate)
		up.Tooltip = "Opens the application again with administrator rights. Windows asks you to allow it first."
		w := m.MeasureText(semi, up.Label).W + 4
		up.Layout(x, ui.Rect{X: px, Y: r.Y + 3, W: w, H: 20})
		s.Children = append(s.Children, up)
		px += w + 8
	} else if st.Computer != "" {
		text(st.Computer, f, false, "The application runs with administrator rights on this computer.")
	}
	if st.Agents != "" {
		text(st.Agents, f, false, "")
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
	// Zoomed in far, the theme gives way: the application menu has it too.
	if theme.Bounds.X >= bellEnd {
		s.Children = append(s.Children, theme)
	} else {
		theme.Layout(x, ui.Rect{X: end, Y: r.Y + 4, H: 18})
	}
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
	// A full bar cuts its words before what stands at the right.
	for i := range s.texts {
		t := &s.texts[i]
		t.w = math.Max(0, math.Min(t.w, theme.Bounds.X-8-t.x))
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

// bellW is the bell alone, without its number.
const bellW = 22.0

func (s *statusBar) Paint(x *ui.Ctx, c ui.Canvas) {
	st := s.f.State
	c.FillRect(s.Bounds, x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill))
	c.FillRect(ui.Rect{X: s.Bounds.X, Y: s.Bounds.Y, W: s.Bounds.W, H: 1}, x.Theme.LineToken)
	f := ui.Font{Family: "Segoe UI", Size: 11, Weight: 400}
	dot := ui.Hex("#42c989")
	if !st.Connected {
		dot = x.Theme.Danger
	}
	c.FillRoundRect(ui.Rect{X: s.Bounds.X + 12, Y: s.Bounds.Y + 9, W: 7, H: 7}, 3.5, dot)
	quiet := x.Theme.Themed(ui.Hex("#475467"), ui.TwinText)
	c.Text(f, quiet, s.Bounds.X+24, textY(c, f, s.Bounds), connectedText(st.Connected))
	ui.PaintChildren(x, c, &s.Node)
	for _, t := range s.texts {
		col := quiet
		if t.warn {
			col = x.Theme.Themed(ui.Hex("#9a6700"), ui.TwinText)
		}
		c.Text(t.font, col, t.x, textY(c, t.font, s.Bounds), ui.TextFits(c, t.font, t.text, t.w))
	}
	if st.Bell > 0 {
		if bell := ui.Find(s, "alerts"); bell != nil {
			b, bg := bell.Base().Bounds, ui.Hex("#d08a14")
			if st.BellBad {
				bg = ui.Hex("#c2413a")
			}
			p := ui.Rect{X: b.X + bellW, Y: b.Y + 1.5, W: bellBadgeW(c, st.Bell), H: 17}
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
	x, w float64
	tip  string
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
// and the dot (two colors for .is-both). In dark all take their
// twins, which come after the page's own dark colors and so win.
func roleChipColors(x *ui.Ctx, tone string) (bg, border, fg, dot, dot2 ui.Color) {
	t := x.Theme
	fill := func(h string) ui.Color { return t.Themed(ui.Hex(h), ui.TwinFill) }
	text := func(h string) ui.Color { return t.Themed(ui.Hex(h), ui.TwinText) }
	switch tone {
	case "send":
		bg, border, fg, dot = fill("#fff9ea"), fill("#f0cf8a"), text("#8a5610"), ui.Hex("#d08a14")
	case "both":
		return fill("#f8f5ff"), fill("#d9cdf0"), text("#4b3a78"), fill("#2563eb"), fill("#d08a14")
	case "console":
		bg, border, fg, dot = fill("#f0f6ff"), fill("#bfd6f6"), text("#1e4273"), ui.Hex("#2b78c5")
	case "idle":
		bg, border, fg, dot = fill("#f3f5f8"), fill("#d5dde8"), text("#475569"), fill("#94a3b8")
	case "warn":
		bg, border, fg, dot = fill("#fff4d6"), fill("#e9c46a"), text("#8a5610"), ui.Hex("#d08a14")
	default:
		bg, border, fg, dot = fill("#eff6ff"), fill("#b9cdf2"), text("#1d4ed8"), ui.Hex("#2563eb")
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

func (s *spot) TakesOtherButtons() bool { return s.mover != nil }
