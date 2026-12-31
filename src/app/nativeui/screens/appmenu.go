package screens

import (
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The app menu (#appMenuPop): the top bar's Settings button opens it, with
// File, View, Tools and Help as the page has them. Each entry acts on the
// native screens; an entry whose screen is not native yet is turned off
// with the reason as its tooltip.

// Screens answer the View entries that depend on what shows.
type (
	// ListRefresher is a screen F5 and Refresh this list read again (mbLoader).
	ListRefresher interface{ RefreshList() }
	// ScreenAbout is a screen whose About is not its card's toggle.
	ScreenAbout interface{ AboutScreen() bool }
)

func (j *Jobs) RefreshList()              { go j.load() }
func (r *Replicate) RefreshList()         { go r.load() }
func (d *DomainControllers) RefreshList() { go d.load() }
func (h *Hosts) RefreshList()             { go h.load() }
func (b *Backups) RefreshList()           { go b.load() }
func (f *ReplicateFolders) RefreshList()  { go f.load() }

func (c *Convert) AboutScreen() bool           { c.openAbout(); return true }
func (d *DomainControllers) AboutScreen() bool { d.openAbout(); return true }
func (h *HvBuild) AboutScreen() bool           { h.openAbout(); return true }
func (r *Replicate) AboutScreen() bool         { r.openAbout(); return true }
func (a *ReportsArea) AboutScreen() bool {
	if a.View != "generate" {
		return false
	}
	a.openGenAbout()
	return true
}

// AppMenu is what the menu acts on; the window fills it in.
type AppMenu struct {
	// Area is the top bar's area shown now ("discovery", "migration", "report").
	Area func() string
	// Screen is the screen shown now.
	Screen func() ui.Widget
	// Go shows an area and, when tool is not empty, one of its tools.
	Go func(area, tool string)
	// Reports shows the Reports area's Report Viewer.
	Reports *ReportsArea
	// Consoles holds the open VM consoles.
	Consoles func() *Consoles
	// Act holds the entries built elsewhere, by id (helpSettings,
	// helpCheckUpdates, helpShortcuts, helpSupport, helpAbout,
	// mbAlerts, mbRollback, mbGrow). A missing one is off.
	Act map[string]func()
	// DiskSize opens the calculator; defaults to OpenDiskSize.
	DiskSize func(x *ui.Ctx)
}

// AppMenuItem is one entry.
type AppMenuItem struct {
	ID, Text, Icon, Kbd string
	Radio, Checked      bool
	Disabled            bool
	Why                 string
	Action              func()
}

// AppMenuGroup is one section with its heading.
type AppMenuGroup struct {
	Title string
	Items []AppMenuItem
}

const notNativeYet = "This window does not have it yet; the web window still does."

// Groups is the menu as it stands now (appMenuSyncState).
func (m *AppMenu) Groups(x *ui.Ctx) []AppMenuGroup {
	area := ""
	if m.Area != nil {
		area = m.Area()
	}
	var screen ui.Widget
	if m.Screen != nil {
		screen = m.Screen()
	}
	act := func(id string) func() {
		if m.Act == nil {
			return nil
		}
		return m.Act[id]
	}
	item := func(id, text, icon string, fn func()) AppMenuItem {
		it := AppMenuItem{ID: id, Text: text, Icon: icon, Action: fn}
		if fn == nil {
			it.Disabled, it.Why = true, notNativeYet
		}
		return it
	}
	goTo := func(area, tool string) func() {
		if m.Go == nil {
			return nil
		}
		return func() { m.Go(area, tool) }
	}

	file := []AppMenuItem{
		item("mbNewMigration", "New migration…", "wizard", goTo("migration", "wizard")),
		item("mbReadHypervisor", "Read a virtualization platform…", "discover", goTo("discovery", "environment")),
		item("mbCollect", "Document this server…", "document", goTo("discovery", "server")),
		item("mbOpenReport", "Open a report…", "report", func() {
			if m.Go != nil {
				m.Go("report", "")
			}
			if m.Reports != nil {
				m.Reports.SetView("viewer")
			}
		}),
	}

	view := []AppMenuItem{}
	for _, v := range [][3]string{{"discovery", "Discovery", "Alt+1"}, {"migration", "Build & Move", "Alt+2"}, {"report", "Reports", "Alt+3"}} {
		it := item("mbView"+strings.ToUpper(v[0][:1])+v[0][1:], v[1], "", goTo(v[0], ""))
		it.Radio, it.Checked, it.Kbd = true, area == v[0], v[2]
		view = append(view, it)
	}
	det := AppMenuItem{ID: "mbDetails", Text: "Details pane", Icon: "details", Disabled: true,
		Why: "This screen has no details pane. Open a list such as Migration plans or Jobs first."}
	if p := shownPane(screen); p != nil {
		det.Disabled, det.Why = false, ""
		det.Text = "Hide details pane"
		if p.Hides() {
			det.Text = "Show details pane"
		}
		det.Action = func() { p.SetHide(!p.Hides()) }
	}
	ref := AppMenuItem{ID: "mbRefresh", Text: "Refresh this list", Icon: "refresh", Kbd: "F5", Disabled: true,
		Why: "This screen has no list to refresh. F5 reads the source again where a screen picks one."}
	if r := shownRefresh(screen); r != nil {
		ref.Disabled, ref.Why, ref.Action = false, "", r
	}
	about := AppMenuItem{ID: "mbAboutScreen", Text: "About this screen"}
	if a, ok := screen.(ScreenAbout); ok {
		about.Action = func() { a.AboutScreen() }
	} else if open := shownAbout(screen); open != nil {
		about.Action = open
	}
	view = append(view, det, ref, about)

	cons := AppMenuItem{ID: "mbConsoles", Text: "VM consoles", Icon: "console", Disabled: true,
		Why: "No console is open. Open one with a VM’s Console button or its right-click menu."}
	if m.Consoles != nil {
		if c := m.Consoles(); c != nil && c.Count() > 0 {
			cons.Disabled, cons.Why, cons.Action = false, "", c.Reopen
		}
	}
	ds := m.DiskSize
	if ds == nil {
		ds = func(x *ui.Ctx) { OpenDiskSize(x, nil) }
	}
	tools := []AppMenuItem{
		cons,
		item("mbAlerts", "Alerts…", "bell", act("mbAlerts")),
		item("mbRollback", "Roll back…", "history", act("mbRollback")),
		item("mbGrow", "Extend Windows drive…", "diskcopy", act("mbGrow")),
		item("mbDiskSize", "Disk size calculator…", "disksize", func() { ds(x) }),
	}
	help := []AppMenuItem{
		item("helpCheckUpdates", "Check for updates…", "update", act("helpCheckUpdates")),
		item("helpShortcuts", "Keyboard shortcuts", "keyboard", act("helpShortcuts")),
		item("helpSettings", "Settings…", "settings", act("helpSettings")),
		item("helpSupport", "Export support bundle…", "support", act("helpSupport")),
		item("helpAbout", "About", "about", act("helpAbout")),
	}
	help[1].Kbd = "?"
	return []AppMenuGroup{{"File", file}, {"View", view}, {"Tools", tools}, {"Help", help}}
}

// Open shows the menu under anchor, its right edge on anchor's
// (#appMenuPop: right-aligned to the Settings button, 4 px below it).
func (m *AppMenu) Open(x *ui.Ctx, anchor ui.Rect) func() {
	if x == nil || x.UI == nil {
		return func() {}
	}
	p := &appMenuPop{groups: m.Groups(x), active: -1}
	o := &ui.Overlay{Widget: p, Stage: true, Motion: ui.MotionMenu}
	closeFn := func() { x.UI.CloseOverlay(o) }
	p.close = closeFn
	o.Dismiss = closeFn
	o.Place = func(x *ui.Ctx, win ui.Rect) ui.Rect {
		h := math.Min(p.contentH(), 580)
		h = math.Min(h, win.H-anchor.Bottom()-8)
		w := 276.0
		left := math.Max(8, anchor.Right()-w)
		return ui.Rect{X: left, Y: anchor.Bottom() + 4.5, W: w, H: math.Max(120, h)}
	}
	x.UI.Open(o)
	x.Focus(p)
	return closeFn
}

// appMenuPop draws #appMenuPop: 6 px padding, 12 px radius, uppercase
// group headings (24.2 px), 26 px items (31 with a key), 7 px radius, a
// 14 px icon in a 16 px box, 9 px gap, and the key in a soft pill.
type appMenuPop struct {
	ui.Node
	groups []AppMenuGroup
	active int // index into flat()
	scroll float64
	keyed  bool // the keyboard is on the active entry, not only the pointer
	close  func()
}

type amRow struct {
	head  string
	sep   bool
	item  *AppMenuItem
	index int
	r     ui.Rect
}

func (p *appMenuPop) itemH(it *AppMenuItem) float64 {
	if it.Kbd != "" {
		return 31
	}
	return 26
}

func (p *appMenuPop) rows() []amRow {
	var out []amRow
	y := p.Bounds.Y + 7 - p.scroll
	w := p.Bounds.W - 14
	n := 0
	for gi := range p.groups {
		g := &p.groups[gi]
		if gi > 0 {
			out = append(out, amRow{sep: true, r: ui.Rect{X: p.Bounds.X + 11, Y: y + 5, W: w - 8, H: 1}})
			y += 11
		}
		out = append(out, amRow{head: g.Title, r: ui.Rect{X: p.Bounds.X + 7, Y: y, W: w, H: 24.2}})
		y += 24.2
		for ii := range g.Items {
			it := &g.Items[ii]
			h := p.itemH(it)
			out = append(out, amRow{item: it, index: n, r: ui.Rect{X: p.Bounds.X + 7, Y: y, W: w, H: h}})
			n++
			y += h
		}
	}
	return out
}

func (p *appMenuPop) contentH() float64 {
	h := 14.0
	for gi, g := range p.groups {
		if gi > 0 {
			h += 11
		}
		h += 24.2
		for ii := range g.Items {
			h += p.itemH(&g.Items[ii])
		}
	}
	return h
}

func (p *appMenuPop) Measure(_ *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: 276, H: math.Min(p.contentH(), avail.H)}
}

func (p *appMenuPop) Layout(_ *ui.Ctx, r ui.Rect) {
	p.Bounds = r
	p.scroll = math.Max(0, math.Min(p.scroll, p.contentH()-r.H))
}

func (p *appMenuPop) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	dark := t.Name == "dark"
	r := p.Bounds
	// box-shadow: 0 12px 30px rgba(16,24,40,.14), drawn as soft layers.
	for i, a := range []string{"#10182806", "#1018280a", "#1018280d"} {
		g := float64(3-i) * 4
		c.FillRoundRect(ui.Rect{X: r.X - g, Y: r.Y + 12 - g, W: r.W + 2*g, H: r.H + 2*g}, 12+g, ui.Hex(a))
	}
	bg, edge := ui.Hex("#ffffff"), ui.Hex("#d6dce5")
	headC, itemC, iconC, offC, hoverBg, hoverC := ui.Hex("#8a95a6"), ui.Hex("#283247"), ui.Hex("#3c5a87"), ui.Hex("#9aa6b6"), ui.Hex("#f8f9fb"), ui.Hex("#101828")
	sepC, kbdBg := ui.Hex("#eef1f5"), ui.Hex("#f6f8fb")
	if dark {
		bg, edge = t.Surface, t.LineToken
		headC, itemC, iconC, offC, hoverBg, hoverC = t.Muted, t.Ink2, t.Muted, t.Ink2.WithAlpha(0.5), t.Surface3, t.Ink
		sepC, kbdBg = t.LineToken, t.Surface2
	}
	c.FillRoundRect(r, 12, bg)
	c.StrokeRoundRect(r, 12, 1, edge)
	c.PushClip(r.Inset(ui.Uniform(1)))
	defer c.PopClip()
	// The ring stands on the entry, not round the whole menu.
	ringed := x.FocusVisible(p)
	hf := t.SansFont(10.5, 650)
	f := t.SansFont(11, 500)
	kf := t.SansFont(10.5, ui.WeightSemibold)
	for _, row := range p.rows() {
		if row.r.Bottom() < r.Y || row.r.Y > r.Bottom() {
			continue
		}
		switch {
		case row.sep:
			c.FillRect(row.r, sepC)
		case row.head != "":
			ui.TextSpaced(c, hf, headC, row.r.X+10, row.r.Y+6, strings.ToUpper(row.head), 0.63)
		default:
			it := row.item
			col := itemC
			if it.Disabled {
				col = offC
			} else if row.index == p.active {
				c.FillRoundRect(row.r, 7, hoverBg)
				col = hoverC
				if p.keyed && ringed {
					// button:focus-visible: the entry the arrow keys chose.
					ring := ui.Hex("#2563eb")
					if dark {
						ring = t.Primary
					}
					c.StrokeRoundRect(row.r.Inset(ui.Uniform(-1)), 9, 2, ring)
				}
			}
			ix := row.r.X + 10
			if it.Radio && it.Checked {
				dot := ui.Hex("#2563eb")
				if dark {
					dot = t.Primary
				}
				c.FillRoundRect(ui.Rect{X: ix, Y: row.r.Y + row.r.H/2 - 3, W: 6, H: 6}, 3, dot)
				ix += 6 - 3 + 9 // the dot, its margin-right: -3px, the gap
			}
			if it.Icon == "" {
				ix += 16 + 9 // .ctx-ico keeps its place
			} else {
				ic := iconC
				if it.Disabled {
					ic = offC
				}
				ui.Icon(c, it.Icon, ui.Rect{X: ix + 1, Y: row.r.Y + row.r.H/2 - 7, W: 14, H: 14}, ic)
				ix += 16 + 9
			}
			ui.TextCentered(c, f, col, ix, row.r, it.Text)
			if it.Kbd != "" {
				kw := c.MeasureText(kf, it.Kbd).W + 8.4
				kr := ui.Rect{X: row.r.Right() - 10 - kw, Y: row.r.Y + 5, W: kw, H: 21}
				c.FillRoundRect(kr, 5, kbdBg)
				ui.TextCentered(c, kf, headC, kr.X+4.2, kr, it.Kbd)
			}
		}
	}
	if max := p.contentH() - r.H; max > 0 {
		th := r.H * r.H / p.contentH()
		ty := r.Y + (r.H-th)*p.scroll/max
		c.FillRoundRect(ui.Rect{X: r.Right() - 6, Y: ty + 2, W: 4, H: th - 4}, 2, t.ScrollThumb(false))
	}
}

func (p *appMenuPop) at(pt ui.Point) int {
	for _, row := range p.rows() {
		if row.item != nil && row.r.Contains(pt) && pt.Y >= p.Bounds.Y && pt.Y <= p.Bounds.Bottom() {
			return row.index
		}
	}
	return -1
}

func (p *appMenuPop) item(i int) *AppMenuItem {
	for _, row := range p.rows() {
		if row.item != nil && row.index == i {
			return row.item
		}
	}
	return nil
}

func (p *appMenuPop) count() int {
	n := 0
	for _, g := range p.groups {
		n += len(g.Items)
	}
	return n
}

func (p *appMenuPop) step(d int) {
	n := p.count()
	for k := 0; k < n; k++ {
		p.active = (p.active + d + n) % n
		if it := p.item(p.active); it != nil && !it.Disabled {
			return
		}
	}
}

func (p *appMenuPop) choose(i int) {
	it := p.item(i)
	if it == nil || it.Disabled || it.Action == nil {
		return
	}
	if p.close != nil {
		p.close()
	}
	it.Action()
}

func (p *appMenuPop) reveal() {
	for _, row := range p.rows() {
		if row.item != nil && row.index == p.active {
			if row.r.Y < p.Bounds.Y+7 {
				p.scroll -= p.Bounds.Y + 7 - row.r.Y
			} else if row.r.Bottom() > p.Bounds.Bottom()-7 {
				p.scroll += row.r.Bottom() - (p.Bounds.Bottom() - 7)
			}
		}
	}
	p.scroll = math.Max(0, math.Min(p.scroll, p.contentH()-p.Bounds.H))
}

func (p *appMenuPop) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		if i := p.at(e.Pos); i != p.active {
			p.active, p.keyed = i, false
			if it := p.item(i); it != nil && it.Disabled {
				p.Tooltip = it.Why
			} else {
				p.Tooltip = ""
			}
			x.Invalidate()
		}
		return true
	case ui.MouseLeave:
		p.active = -1
		x.Invalidate()
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		p.choose(p.at(e.Pos))
		return true
	case ui.MouseWheel:
		if e.Ctrl() {
			return false // Ctrl+wheel zooms the window
		}
		p.scroll = math.Max(0, math.Min(p.scroll-e.Wheel*ui.WheelLine, p.contentH()-p.Bounds.H))
		p.active = p.at(e.Pos)
		x.Invalidate()
		return true
	case ui.KeyDown:
		switch e.Key {
		case ui.KeyTab:
			if e.Ctrl() {
				return false
			}
			if !p.keyed && !e.Shift() {
				// From the button that opened it, Tab goes to the first entry.
				p.active = -1
				p.step(1)
				break
			}
			// From an entry it closes the menu: Shift goes back to the
			// button, else on to what follows it.
			back := p.keyed && e.Shift()
			p.close()
			return back
		case ui.KeyArrowDown:
			p.step(1)
		case ui.KeyArrowUp:
			p.step(-1)
		case ui.KeyHome:
			p.active = -1
			p.step(1)
		case ui.KeyEnd:
			p.active = p.count()
			p.step(-1)
		case ui.KeyEnter, ui.KeySpace:
			p.choose(p.active)
			return true
		default:
			return false
		}
		p.keyed = true
		p.reveal()
		x.Invalidate()
		return true
	}
	return false
}

// Reopen shows the consoles window again (cnReopen).
func (c *Consoles) Reopen() {
	c.show()
	if s := c.current(); s.live() && c.win != nil {
		c.x.Focus(c.win.screen)
	}
}

// Shortcut is the menu's keys anywhere in the window: Alt+1, Alt+2 and
// Alt+3 show an area, F5 reads the shown list again (never reloads).
func (m *AppMenu) Shortcut(x *ui.Ctx, e *ui.Event) bool {
	if e.Kind != ui.KeyDown {
		return false
	}
	if e.Alt() && !e.Ctrl() && !e.Shift() && m.Go != nil {
		switch e.Key {
		case ui.Key('1'):
			m.Go("discovery", "")
			return true
		case ui.Key('2'):
			m.Go("migration", "")
			return true
		case ui.Key('3'):
			m.Go("report", "")
			return true
		}
	}
	// ? (Shift and the / key) shows Keyboard shortcuts, except while typing.
	if e.Key == ui.Key(0xBF) && e.Mods == ui.ModShift && m.Act["helpShortcuts"] != nil && !typingIn(x) {
		m.Act["helpShortcuts"]()
		return true
	}
	if e.Key == ui.KeyF5 && e.Mods == 0 && m.Screen != nil {
		if r := shownRefresh(m.Screen()); r != nil {
			r()
		}
		return true
	}
	return false
}

// typingIn reports whether a text field or box has the keyboard.
func typingIn(x *ui.Ctx) bool {
	if x == nil || x.UI == nil {
		return false
	}
	switch x.UI.Focus().(type) {
	case *ui.TextField, *ui.TextArea:
		return true
	}
	return false
}
