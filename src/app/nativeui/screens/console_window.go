package screens

import (
	"image"
	"math"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The console window's look is the page's .cn-dialog: a dark window over
// the whole app, whatever the app's theme.
var (
	cnBg       = ui.Hex("#0f172a")
	cnHeadBg   = ui.Hex("#111c33")
	cnHeadLine = ui.Hex("#24324d")
	cnBarBg    = ui.Hex("#0b1426")
	cnBarLine  = ui.Hex("#1f2b44")
	cnBtnBg    = ui.Hex("#16233f")
	cnBtnLine  = ui.Hex("#2c3b59")
	cnHoverBg  = ui.Hex("#1e3a8a")
	cnHoverLn  = ui.Hex("#3b82f6")
	cnOnBg     = ui.Hex("#2563eb")
	cnOnLine   = ui.Hex("#60a5fa")
	cnText     = ui.Hex("#e2e8f0")
	cnSoft     = ui.Hex("#cbd5e1")
	cnMuted    = ui.Hex("#94a3b8")
	cnWhite    = ui.Hex("#ffffff")
	cnScreenBg = ui.Hex("#020617")
	cnErrText  = ui.Hex("#fca5a5")
	cnOKText   = ui.Hex("#86efac")
)

func cnFont(x *ui.Ctx, size float64, weight int) ui.Font {
	return x.Theme.SansFont(x.FzSize(size, 10.5), weight)
}

// cnBtn is a toolbar button (.cn-bar button): dark, pressed state for
// toggles, the blue primary look for Ctrl+Alt+Del and Type into the VM.
type cnBtn struct {
	ui.Node
	Text    string
	Primary bool
	Badge   string
	On      func() bool
	OnClick func()
	size    float64
}

func newCnBtn(text string, fn func()) *cnBtn {
	b := &cnBtn{Text: text, OnClick: fn, size: 12.5}
	b.Focusable, b.Cursor, b.Label = true, ui.CursorHand, text
	return b
}

func (b *cnBtn) font(x *ui.Ctx) ui.Font {
	w := ui.WeightNormal
	if b.Primary {
		w = ui.WeightSemibold
	}
	return cnFont(x, b.size, w)
}

func (b *cnBtn) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	m := x.Measure(b.font(x), b.Text)
	w := m.W + 18*x.Sp() + 2
	if b.Badge != "" {
		w += x.Measure(cnFont(x, 10.5, ui.WeightSemibold), b.Badge).W + 12
	}
	return ui.Size{W: math.Ceil(w), H: math.Ceil(m.H + 10*x.Sp() + 2)}
}

func (b *cnBtn) Layout(_ *ui.Ctx, r ui.Rect) { b.Bounds = r }

func (b *cnBtn) Paint(x *ui.Ctx, c ui.Canvas) {
	ui.WithOpacity(c, map[bool]float64{true: 0.45, false: 1}[b.Disabled], func() {
		fill, line, ink := cnBtnBg, cnBtnLine, cnText
		on := b.On != nil && b.On()
		switch {
		case on:
			fill, line, ink = cnOnBg, cnOnLine, cnWhite
		case b.Primary:
			fill, line, ink = cnOnBg, cnHoverLn, cnWhite
		case !b.Disabled && x.Hovered(b):
			fill, line = cnHoverBg, cnHoverLn
		}
		c.FillRoundRect(b.Bounds, 7, fill)
		c.StrokeRoundRect(b.Bounds, 7, 1, line)
		f := b.font(x)
		tx := b.Bounds.X + 9*x.Sp() + 1
		ui.TextCentered(c, f, ink, tx, b.Bounds, b.Text)
		if b.Badge != "" {
			bf := cnFont(x, 10.5, ui.WeightSemibold)
			bw := x.Measure(bf, b.Badge).W + 8
			bx := tx + c.MeasureText(f, b.Text).W + 4
			br := ui.Rect{X: bx, Y: b.Bounds.Y + (b.Bounds.H-16)/2, W: bw, H: 16}
			c.FillRoundRect(br, 8, ui.Hex("#f59e0b"))
			ui.TextCentered(c, bf, ui.Hex("#111827"), bx+4, br, b.Badge)
		}
		if x.FocusVisible(b) {
			c.StrokeRoundRect(b.Bounds.Inset(ui.Uniform(-2)), 9, 2, cnOnLine)
		}
	})
}

func (b *cnBtn) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		if b.Bounds.Contains(e.Pos) && b.OnClick != nil {
			b.OnClick()
		}
		return true
	case ui.KeyDown:
		if (e.Key == ui.KeyEnter || e.Key == ui.KeySpace) && b.OnClick != nil {
			b.OnClick()
			return true
		}
	}
	return false
}

// cnSep is .cn-sep: a 1 px divider between toolbar groups.
type cnSep struct{ ui.Node }

func (s *cnSep) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 5, H: 24} }
func (s *cnSep) Layout(_ *ui.Ctx, r ui.Rect)      { s.Bounds = r }
func (s *cnSep) Paint(_ *ui.Ctx, c ui.Canvas) {
	c.FillRect(ui.Rect{X: s.Bounds.X + 2, Y: s.Bounds.Y, W: 1, H: s.Bounds.H}, cnHeadLine)
}
func (s *cnSep) Event(*ui.Ctx, *ui.Event) bool { return false }

// cnTab is one open console's tab (.cn-tab): state dot, name, platform, close.
type cnTab struct {
	ui.Node
	at int // its place among the tabs shown
	c  *Consoles
	s  *cnSession
}

func (t *cnTab) parts(x *ui.Ctx) (name, chip ui.Font, nw, cw float64) {
	name, chip = cnFont(x, 12.5, ui.WeightNormal), cnFont(x, 11, ui.WeightNormal)
	return name, chip, x.Measure(name, t.title()).W, x.Measure(chip, cnPlatformName(t.s.target.Platform)).W
}

func (t *cnTab) title() string {
	if t.s.target.Name != "" {
		return t.s.target.Name
	}
	return t.s.target.ID
}

func (t *cnTab) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	f, _, nw, cw := t.parts(x)
	return ui.Size{W: math.Ceil(16*x.Sp() + 8 + 6 + nw + 6 + cw + 6 + 14 + 2), H: math.Ceil(x.Measure(f, "Ag").H + 8*x.Sp() + 2)}
}

func (t *cnTab) Layout(x *ui.Ctx, r ui.Rect) {
	t.Bounds = r
	for _, w := range t.Children {
		w.Layout(x, t.closeRect())
	}
}

// cnTabClose is .cn-tab-close, a Tab stop of its own. The tab draws it and
// takes the mouse.
type cnTabClose struct {
	ui.Node
	t *cnTab
}

func newCnTabClose(t *cnTab) *cnTabClose {
	b := &cnTabClose{t: t}
	b.ID, b.Focusable, b.Cursor = t.ID+"-close", true, ui.CursorHand
	b.Label = "Close the console of " + t.title()
	return b
}

func (b *cnTabClose) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 16, H: 16} }
func (b *cnTabClose) Layout(_ *ui.Ctx, r ui.Rect)      { b.Bounds = r }

func (b *cnTabClose) Paint(x *ui.Ctx, c ui.Canvas) {
	if x.FocusVisible(b) {
		c.FillRoundRect(b.Bounds, 4, ui.Hex("#ffffff").WithAlpha(0.15))
		c.StrokeRoundRect(b.Bounds.Inset(ui.Uniform(-1)), 5, 2, cnOnLine)
	}
}

func (b *cnTabClose) Event(_ *ui.Ctx, e *ui.Event) bool {
	if e.Kind == ui.KeyDown && (e.Key == ui.KeyEnter || e.Key == ui.KeySpace) {
		b.t.c.closeSession(b.t.s)
		return true
	}
	return false
}

func (t *cnTab) closeRect() ui.Rect {
	return ui.Rect{X: t.Bounds.Right() - 8 - 16, Y: t.Bounds.Y + (t.Bounds.H-16)/2, W: 16, H: 16}
}

func (t *cnTab) Paint(x *ui.Ctx, c ui.Canvas) {
	sel := t.s.key == t.c.active
	fill, line, ink := cnBtnBg, cnBtnLine, cnSoft
	if sel {
		fill, line, ink = cnHoverBg, cnHoverLn, cnWhite
	}
	c.FillRoundRect(t.Bounds, 8, fill)
	c.StrokeRoundRect(t.Bounds, 8, 1, line)
	dot := ui.Hex("#22c55e")
	switch {
	case t.s.pending:
		dot = ui.Hex("#f59e0b")
	case t.s.err != "" || (t.s.view != nil && t.s.view.Status == "failed"):
		dot = ui.Hex("#ef4444")
	case !t.s.live():
		dot = ui.Hex("#94a3b8")
	}
	f, cf, _, _ := t.parts(x)
	nw := c.MeasureText(f, t.title()).W
	px := t.Bounds.X + 8*x.Sp() + 1
	c.FillRoundRect(ui.Rect{X: px, Y: t.Bounds.Y + (t.Bounds.H-8)/2, W: 8, H: 8}, 4, dot)
	px += 14
	ui.TextCentered(c, f, ink, px, t.Bounds, t.title())
	px += nw + 7
	ui.TextCentered(c, cf, ink.WithAlpha(0.8), px, t.Bounds, cnPlatformName(t.s.target.Platform))
	cr := t.closeRect()
	if x.PointerWithin(t, x.Pointer()) && cr.Contains(x.Pointer()) {
		c.FillRoundRect(cr, 4, ui.Hex("#ffffff").WithAlpha(0.15))
	}
	ui.TextCentered(c, cnFont(x, 14, ui.WeightNormal), ink, cr.X+3, cr, "×")
	if x.FocusVisible(t) {
		c.StrokeRoundRect(t.Bounds.Inset(ui.Uniform(-2)), 10, 2, cnOnLine)
	}
	ui.PaintChildren(x, c, &t.Node)
	t.c.mover().Paint(x, c, t.at, t.Bounds, cnHeadBg)
}

func (t *cnTab) Event(x *ui.Ctx, e *ui.Event) bool {
	onClose := e.Kind == ui.MouseDown && e.Button == ui.ButtonLeft && t.closeRect().Contains(e.Pos)
	if !onClose && t.c.mover().Event(x, e, t.at) {
		return true
	}
	switch e.Kind {
	case ui.MouseDown:
		return true
	case ui.MouseMove:
		x.Invalidate()
		return false
	case ui.MouseUp:
		if !t.Bounds.Contains(e.Pos) {
			return true
		}
		if t.closeRect().Inset(ui.Uniform(-3)).Contains(e.Pos) {
			t.c.closeSession(t.s)
			return true
		}
		t.c.active = t.s.key
		t.c.render()
		t.c.focusScreen()
		return true
	case ui.KeyDown:
		if e.Key == ui.KeyEnter || e.Key == ui.KeySpace {
			t.c.active = t.s.key
			t.c.render()
			return true
		}
		if e.Key == ui.KeyDelete {
			t.c.closeSession(t.s)
			return true
		}
	}
	return false
}

// darkScope lays out and paints its child with the dark theme, so the side
// panel's fields, tick boxes and lists match the dark window (.cn-side).
type darkScope struct {
	ui.Node
	child ui.Widget
}

func newDarkScope(w ui.Widget) *darkScope {
	d := &darkScope{child: w}
	d.Children = []ui.Widget{w}
	return d
}

func (d *darkScope) with(x *ui.Ctx, fn func()) {
	was := x.Theme
	x.Theme = ui.Dark
	fn()
	x.Theme = was
}

func (d *darkScope) Measure(x *ui.Ctx, avail ui.Size) (s ui.Size) {
	d.with(x, func() { s = ui.MeasureOf(x, d.child, avail) })
	return
}

func (d *darkScope) Layout(x *ui.Ctx, r ui.Rect) {
	d.Bounds = r
	d.with(x, func() { d.child.Layout(x, r) })
}

func (d *darkScope) Paint(x *ui.Ctx, c ui.Canvas) {
	d.with(x, func() { d.child.Paint(x, c) })
}

func (d *darkScope) Event(x *ui.Ctx, e *ui.Event) (ok bool) {
	return false
}

// cnWindow is the console window.
type cnWindow struct {
	full bool // the main window covers the screen for the console
	ui.Box
	c      *Consoles
	tabs   *ui.Box
	hide   *cnBtn
	bar    *ui.Box
	cad    *cnBtn
	keys   *cnBtn
	ctrl   *cnBtn
	alt    *cnBtn
	win    *cnBtn
	pasteB *cnBtn
	clipB  *cnBtn
	filesB *cnBtn
	fitB   *cnBtn
	fullB  *cnBtn
	infoB  *cnBtn
	native *ui.Box
	screen *cnScreen
	side   *ui.Box
	sideIn *darkScope
	status *ui.Box
	paste  *cnPastePanel
	clip   *cnClipPanel
	files  *cnFilesPanel
	sideOf string // panel|session the side panel was built for
}

func newCnWindow(c *Consoles) *cnWindow {
	w := &cnWindow{c: c}
	w.Axis = ui.AxisColumn
	w.Style = ui.Style{Background: cnBg}
	title := ui.Text("VM consoles", 15, ui.WeightSemibold, ui.ToneText)
	title.ColorFn = func(*ui.Ctx) ui.Color { return ui.Hex("#f8fafc") }
	w.tabs = ui.HBox(4)
	w.tabs.Align = ui.AlignCenter
	w.tabs.Grow, w.tabs.Shrink = 1, true
	w.hide = newCnBtn("Hide", c.Hide)
	w.hide.Tooltip = "Hide this window. Open consoles keep running; the Consoles button brings it back."
	head := ui.HBox(8, title, w.tabs, w.hide)
	head.Align = ui.AlignCenter
	head.Style = ui.Style{Background: cnHeadBg, Border: cnHeadLine, BorderW: 1, BorderSides: ui.Sides(false, false, true, false), Padding: ui.Insets{Top: 6, Right: 10, Bottom: 6, Left: 10}}

	w.cad = newCnBtn("Ctrl+Alt+Del", func() { c.sendKeys("ctrlaltdel") })
	w.cad.Primary = true
	w.cad.Tooltip = "Send Ctrl+Alt+Del to the VM (Windows keeps it for itself)"
	w.keys = newCnBtn("Keys ▾", nil)
	w.keys.Tooltip = "Key combinations Windows keeps for itself"
	w.keys.OnClick = func() { w.openKeys() }
	sticky := func(text, tip string, get func() *bool) *cnBtn {
		b := newCnBtn(text, func() {
			p := get()
			*p = !*p
			c.render()
			c.focusScreen()
		})
		b.On = func() bool { return *get() }
		b.Tooltip = tip
		return b
	}
	w.ctrl = sticky("Ctrl", "Hold Ctrl for the next key you press", func() *bool { return &c.sticky.ctrl })
	w.alt = sticky("Alt", "Hold Alt for the next key you press", func() *bool { return &c.sticky.alt })
	w.win = sticky("Win", "Hold the Windows key for the next key you press", func() *bool { return &c.sticky.win })
	panel := func(text, name, tip string) *cnBtn {
		b := newCnBtn(text, func() {
			if c.panel == name {
				c.panel = ""
			} else {
				c.panel = name
			}
			c.render()
		})
		b.On = func() bool { return c.panel == name }
		b.Tooltip = tip
		return b
	}
	w.pasteB = panel("Paste as typing", "paste", "Type text into the VM as keystrokes. Works on sign-in screens and in BIOS, setup and recovery screens.")
	w.clipB = panel("Copy out", "clip", "Copy text out of the VM: from the screen, from a file in the VM, or from the VM's clipboard where the platform passes it on")
	w.filesB = panel("Files", "files", "Copy a file into or out of the VM")
	w.infoB = panel("What works here", "info", "What this console can do for this VM, and why")
	w.fitB = newCnBtn("Fit to window", func() { c.fit = !c.fit; c.render() })
	w.fitB.On = func() bool { return c.fit }
	w.fitB.Tooltip = "Fit the screen in the window, or show it at its actual size"
	w.fullB = newCnBtn("Full screen", func() { w.toggleFull() })
	w.fullB.Tooltip = "Use the whole screen for the console"
	w.native = ui.HBox(6)
	w.native.Align = ui.AlignCenter
	w.bar = ui.HBox(6, w.cad, w.keys, w.ctrl, w.alt, w.win, &cnSep{}, w.pasteB, w.clipB, w.filesB, &cnSep{}, w.fitB, w.fullB, w.native, &cnSep{}, w.infoB)
	w.bar.Align, w.bar.Wrap, w.bar.RowGap = ui.AlignCenter, true, 6
	w.bar.Style = ui.Style{Background: cnBarBg, Border: cnBarLine, BorderW: 1, BorderSides: ui.Sides(false, false, true, false), Padding: ui.Insets{Top: 6, Right: 10, Bottom: 6, Left: 10}}

	w.screen = newCnScreen(c)
	w.screen.Grow, w.screen.Shrink = 1, true
	w.side = ui.VBox(6)
	w.side.Style = ui.Style{Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}
	w.sideIn = newDarkScope(ui.NewScroll(w.side))
	w.sideIn.Grow = 1
	sideWrap := ui.VBox(0, w.sideIn)
	sideWrap.StyleFn = func(*ui.Ctx) ui.Style {
		return ui.Style{Background: cnBarBg, Border: cnBarLine, BorderW: 1, BorderSides: ui.Sides(false, false, false, true)}
	}
	sideWrap.FixedW = 320
	sideWrap.Hidden = true
	main := ui.HBox(0, w.screen, sideWrap)
	main.Grow, main.Shrink = 1, true
	main.Align = ui.AlignStretch

	w.status = ui.HBox(14)
	w.status.Align, w.status.Wrap = ui.AlignCenter, true
	w.status.Style = ui.Style{Background: cnHeadBg, Border: cnHeadLine, BorderW: 1, BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 5, Right: 12, Bottom: 5, Left: 12}}
	w.Children = []ui.Widget{head, w.bar, main, w.status}
	return w
}

func (w *cnWindow) sideBox() *ui.Box { return w.Children[2].Base().Children[1].(*ui.Box) }

// The picture takes the keys that belong to the VM itself (cnScreen.Event); one
// from the bars goes on, so Tab moves there.
func (w *cnWindow) Event(_ *ui.Ctx, e *ui.Event) bool { return e.Kind != ui.KeyDown }

func (w *cnWindow) Layout(x *ui.Ctx, r ui.Rect) {
	if r.W < 1000 {
		w.sideBox().FixedW = 260
	} else {
		w.sideBox().FixedW = math.Max(260, math.Min(380, r.W*0.26))
	}
	w.Box.Layout(x, r)
}

func (w *cnWindow) toggleFull() {
	c := w.c
	if c.x == nil {
		return
	}
	w.switchFull()
	c.render()
	c.focusScreen()
}

// switchFull switches full screen and names the button for the way back.
func (w *cnWindow) switchFull() {
	fs, ok := w.c.x.Host.(interface{ ToggleFullScreen() bool })
	if !ok {
		return
	}
	w.full = fs.ToggleFullScreen()
	w.fullB.Text = "Full screen"
	if w.full {
		w.fullB.Text = "Leave full screen"
	}
}

func (w *cnWindow) openKeys() {
	c := w.c
	if c.x == nil {
		return
	}
	items := make([]ui.MenuItem, 0, len(cnSpecialKeys))
	for _, k := range cnSpecialKeys {
		combo := k[0]
		items = append(items, ui.MenuItem{Text: k[1], Hint: k[2], Action: func() { c.sendKeys(combo) }})
	}
	ui.OpenMenu(c.x, w.keys.Bounds, items, 300)
}

// render updates everything from the consoles' state (cnRender).
func (w *cnWindow) render() {
	c := w.c
	s := c.current()
	live := s.live()
	// tabs
	w.tabs.Children = w.tabs.Children[:0]
	for n, have := range c.ordered() {
		t := &cnTab{c: c, s: have, at: n}
		t.ID = "cn-tab-" + have.key
		t.Focusable, t.Cursor = true, ui.CursorHand
		t.Tooltip = "Close the console of " + t.title() + " with its ×"
		t.Children = []ui.Widget{newCnTabClose(t)}
		w.tabs.Children = append(w.tabs.Children, t)
	}
	w.renderSide()
	// bar
	var caps ConsoleCaps
	if live {
		caps = s.view.Caps
	}
	for _, b := range []*cnBtn{w.cad, w.keys, w.ctrl, w.alt, w.win, w.pasteB, w.clipB, w.filesB, w.infoB} {
		b.Disabled = !live
	}
	w.clipB.Badge = ""
	if s != nil && s.clipUnread {
		w.clipB.Badge = "new"
	}
	w.filesB.Tooltip = "Copy a file into or out of the VM"
	if live {
		if caps.FilesTo || caps.FilesFrom {
			w.filesB.Tooltip = "Copy a file into or out of the VM: " + caps.FilesHow
		} else if caps.FilesWhy != "" {
			w.filesB.Tooltip = caps.FilesWhy
		} else {
			w.filesB.Tooltip = "This console cannot copy files."
		}
	}
	if c.fit {
		w.fitB.Text = "Fit to window"
	} else {
		w.fitB.Text = "Actual size"
	}
	w.native.Children = w.native.Children[:0]
	names := map[string][2]string{
		"vmrc":      {"VMware Remote Console", "Open this VM in VMware Remote Console (if installed): its own window, with VMware's keyboard and device options."},
		"vmconnect": {"Virtual Machine Connection", "Open Hyper-V's own Virtual Machine Connection for this VM (needs the Hyper-V management tools on this computer)."},
		"enhanced":  {"Enhanced session", "Open the VM in Remote Desktop over Hyper-V's VM connection (port 2179): copy and paste both ways and this computer's drives inside the VM. Needs Windows signed in with enhanced session allowed on the host."},
	}
	for _, kind := range caps.Native {
		n, ok := names[kind]
		if !ok {
			continue
		}
		kind := kind
		b := newCnBtn(n[0], func() { c.nativeOpen(kind) })
		b.Tooltip = n[1]
		w.native.Children = append(w.native.Children, b)
	}
	w.native.Hidden = len(w.native.Children) == 0
	w.screen.render()
	w.renderStatus()
	if c.x != nil && c.x.UI != nil {
		c.x.UI.Layout()
	}
	c.invalidate()
}

// renderStatus is cnRenderStatus.
func (w *cnWindow) renderStatus() {
	w.status.Children = w.status.Children[:0]
	s := w.c.current()
	part := func(label, value string, col ui.Color) {
		row := ui.HBox(4)
		row.Align = ui.AlignCenter
		if label != "" {
			l := ui.Text(label, 12, ui.WeightSemibold, ui.ToneText)
			l.ColorFn = func(*ui.Ctx) ui.Color { return cnText }
			row.Children = append(row.Children, l)
		}
		v := ui.Text(value, 12, ui.WeightNormal, ui.ToneText)
		v.ColorFn = func(*ui.Ctx) ui.Color { return col }
		row.Children = append(row.Children, v)
		w.status.Children = append(w.status.Children, row)
	}
	if s == nil {
		part("", " ", cnSoft)
		return
	}
	name := s.target.Name
	if name == "" {
		name = s.target.ID
	}
	part("", name+" on "+cnPlatformName(s.target.Platform), cnSoft)
	if v := s.view; v != nil {
		part("Through", v.Where, cnSoft)
		pic := "live"
		if v.Status == "failed" || v.Status == "closed" {
			pic = "ended"
		} else if v.Caps.Display == "snapshots" {
			pic = ""
			if v.Caps.Fallback != "" {
				pic = "snapshots, the live console did not open (see What works here)"
			}
			if v.Caps.Rate != "" {
				if v.Caps.Fallback != "" {
					pic += "; "
				}
				pic += strings.SplitN(v.Caps.Rate, ";", 2)[0]
			} else if v.Caps.Fallback == "" {
				pic = "refreshed a few times a second"
			}
		}
		part("Picture", pic, cnSoft)
		if s.fb != nil {
			part("Screen", strconv.Itoa(s.fb.W)+" × "+strconv.Itoa(s.fb.H), cnSoft)
		}
		if v.Typing {
			if s.pasteNote != "" {
				part("", s.pasteNote+"…", cnSoft)
			} else {
				part("", "Typing into the VM…", cnSoft)
			}
		}
	}
	if s.nativeNote != "" {
		part("", s.nativeNote, cnSoft)
	}
	if s.lastError != "" {
		part("", s.lastError, cnErrText)
	}
	if s.view != nil && s.view.Message != "" && s.view.Status == "connected" {
		part("", s.view.Message, cnSoft)
	}
}

// renderSide is cnRenderSide: the open panel for the current console.
func (w *cnWindow) renderSide() {
	c := w.c
	s := c.current()
	live := s.live()
	wrap := w.sideBox()
	wrap.Hidden = c.panel == "" || !live
	if wrap.Hidden {
		w.side.Children = nil
		w.sideOf = ""
		w.paste, w.clip, w.files = nil, nil, nil
		return
	}
	key := c.panel + "|" + s.key
	if w.sideOf == key && c.panel != "info" {
		w.updateSide(s)
		return
	}
	w.sideOf = key
	w.paste, w.clip, w.files = nil, nil, nil
	closeB := newCnBtn("Close", func() { c.panel = ""; c.render(); c.focusScreen() })
	head := func(title string) ui.Widget {
		t := ui.Text(title, 14, ui.WeightSemibold, ui.ToneText)
		t.ColorFn = func(*ui.Ctx) ui.Color { return cnWhite }
		h := ui.HBox(8, grow(t), closeB)
		h.Align = ui.AlignCenter
		return h
	}
	switch c.panel {
	case "paste":
		w.paste = newCnPastePanel(c, s)
		w.side.Children = []ui.Widget{head("Paste as typing"), w.paste}
	case "clip":
		s.clipUnread = false
		w.clip = newCnClipPanel(c, s)
		w.side.Children = []ui.Widget{head("Copy out of the VM"), w.clip}
	case "files":
		w.files = newCnFilesPanel(c, s)
		w.side.Children = []ui.Widget{head("Files"), w.files}
	case "info":
		w.side.Children = []ui.Widget{head("What works here"), cnInfoPanel(s)}
	}
	w.updateSide(s)
}

func (w *cnWindow) updateSide(s *cnSession) {
	if w.paste != nil {
		w.paste.update(s)
	}
	if w.clip != nil {
		w.clip.update(s)
	}
	if w.files != nil {
		w.files.update(s)
	}
}

// cnNote is .cn-note: muted 12.5 px wrapped text, red or green for results.
func cnNote(text string, col ui.Color) *ui.Label {
	l := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	l.ColorFn = func(*ui.Ctx) ui.Color { return col }
	return l
}

func cnLabel(text string) *ui.Label {
	l := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	l.ColorFn = func(*ui.Ctx) ui.Color { return cnSoft }
	return l
}

// cnInfoPanel is What works here.
func cnInfoPanel(s *cnSession) ui.Widget {
	caps := s.view.Caps
	where := s.view.Where
	if where == "" {
		where = cnPlatformName(s.target.Platform)
	}
	box := ui.VBox(8, cnNote("This console runs on this computer and connects to "+where+". Nothing is installed in the VM.", cnMuted))
	cap := func(state, title, text string) {
		mark := map[string]string{"yes": "✓", "no": "✗", "part": "◑"}[state]
		col := map[string]ui.Color{"yes": cnOKText, "no": cnErrText, "part": ui.Hex("#fcd34d")}[state]
		m := ui.Text(mark, 13, ui.WeightBold, ui.ToneText)
		m.ColorFn = func(*ui.Ctx) ui.Color { return col }
		m.FixedW = 16
		m.Label = map[string]string{"yes": "Works", "no": "Not available", "part": "Partly"}[state]
		t := ui.Text(title, 12.5, ui.WeightSemibold, ui.ToneText)
		t.ColorFn = func(*ui.Ctx) ui.Color { return cnText }
		col2 := ui.VBox(1, t)
		if text != "" {
			col2.Children = append(col2.Children, cnNote(text, cnSoft))
		}
		row := ui.HBox(6, m, grow(col2))
		row.Align = ui.AlignStart
		box.Children = append(box.Children, row)
	}
	yes := func(b bool, alt string) string {
		if b {
			return "yes"
		}
		return alt
	}
	or := func(b bool, a, z string) string {
		if b {
			return a
		}
		return z
	}
	if caps.Fallback != "" {
		cap("no", "Live picture", caps.Fallback)
	}
	screen := "Live, from the platform's own console stream."
	if caps.Display == "snapshots" {
		screen = "Snapshots from Hyper-V's own screen interface"
		if caps.Rate != "" {
			screen += " (" + caps.Rate + ")"
		} else {
			screen += ", a few times a second"
		}
		screen += ". Works before the VM has a network."
	}
	cap("yes", "Screen", screen)
	kb := "Ctrl+Alt+Del, Windows key combinations and sticky Ctrl, Alt and Win from the toolbar."
	if caps.KeyboardNote != "" {
		kb += " " + caps.KeyboardNote
	}
	cap("yes", "Keyboard and special keys", kb)
	cap(yes(caps.Mouse, "no"), "Mouse", or(caps.Mouse, "Click, drag and scroll on the screen.", caps.MouseWhy))
	cap(yes(caps.TypeText, "no"), "Paste as typing", or(caps.TypeText, "Types text one key at a time: works on sign-in screens.", caps.TypeWhy))
	cap(yes(caps.ClipToGuest, "part"), "Clipboard into the VM", or(caps.ClipToGuest, "Also as the console's clipboard.", "Through Paste as typing."))
	cap(yes(caps.ClipFrom, "part"), "Clipboard out of the VM", caps.ClipFromWhy)
	cap(yes(caps.FilesTo, "no"), "Files into the VM", or(caps.FilesTo, caps.FilesHow, caps.FilesWhy))
	cap(yes(caps.FilesFrom, "no"), "Files out of the VM", or(caps.FilesFrom, caps.FilesHow, caps.FilesWhy))
	if caps.EnhancedWhy != "" {
		cap("no", "Enhanced session", caps.EnhancedWhy)
	}
	if len(caps.Native) > 0 {
		names := map[string]string{"vmrc": "VMware Remote Console", "vmconnect": "Virtual Machine Connection", "enhanced": "Enhanced session"}
		var list []string
		for _, k := range caps.Native {
			if n := names[k]; n != "" {
				list = append(list, n)
			} else {
				list = append(list, k)
			}
		}
		cap("yes", "Platform's own console", "Also opens in its own window from the toolbar: "+strings.Join(list, ", ")+".")
	}
	for _, n := range caps.Notes {
		box.Children = append(box.Children, cnNote(n, cnMuted))
	}
	return box
}

// ---- the screen ----

// cnScreen shows the VM's screen (.cn-screen and its canvas), takes the
// keyboard and mouse for the VM, and shows the opening, error and closed
// boxes over it (.cn-overlay) and the click-to-type hint (.cn-hint).
type cnScreen struct {
	ui.Node
	c       *Consoles
	pic     ui.Rect // where the picture is drawn
	scroll  ui.Point
	box     *ui.Box // the overlay box, when shown
	drag    int     // 1 dragging the horizontal scroll bar, 2 vertical
	dragAt  ui.Point
	dragOff ui.Point
}

func newCnScreen(c *Consoles) *cnScreen {
	s := &cnScreen{c: c}
	s.Focusable = true
	s.Label = "Screen of the VM. Click it to type into the VM."
	return s
}

// render rebuilds the overlay box (cnRenderScreen).
func (sc *cnScreen) render() {
	c := sc.c
	s := c.current()
	sc.box = nil
	sc.Children = nil
	show := s == nil || s.pending || s.err != "" || (s.view != nil && s.view.Status != "connected")
	if !show {
		return
	}
	title, text, more, details := "", "", "", ""
	var actions []ui.Widget
	action := func(label string, primary bool, fn func()) {
		b := newCnBtn(label, fn)
		b.Primary = primary
		b.size = 13
		actions = append(actions, b)
	}
	switch {
	case s == nil:
		title, text = "No console is open", "Open a console from a VM's page, a migration plan, Jobs or Start VMs from copies."
	case s.pending:
		title = "Opening the console of " + cnFirst(s.target.Name, s.target.ID)
		text = "Connecting to " + cnPlatformName(s.target.Platform)
		if s.target.Host != "" {
			text += " on " + s.target.Host
		}
		text += "."
	case s.err != "":
		title = "The console could not open"
		m := msgParts(s.err)
		text, more, details = m.Say, m.Do, m.Details
		if host := s.target.Host; host != "" {
			text, more = strings.Replace(text, "that server", host, 1), strings.Replace(more, "that server", host, 1)
		}
		action("Try again", true, func() { c.Open(c.x, s.target) })
		if s.needSignIn != "" {
			label := "Connect to " + cnPlatformName(s.needSignIn)
			if s.needSignIn == "vmware" {
				label = "Sign in to vCenter or ESXi"
			}
			if c.OpenDiscovery != nil {
				action(label, false, func() { c.Hide(); c.OpenDiscovery() })
			}
		}
		action("Close", false, func() { c.closeSession(s) })
	default:
		title = "The console is closed"
		if s.view.Status == "failed" {
			title = "The console connection ended"
		}
		text = s.view.Message
		action("Open again", true, func() { c.Open(c.x, s.target) })
		action("Close", false, func() { c.closeSession(s) })
	}
	h := ui.Text(title, 16, ui.WeightSemibold, ui.ToneText)
	h.Wrap = true
	h.ColorFn = func(*ui.Ctx) ui.Color { return cnWhite }
	box := ui.VBox(6, h)
	box.Align = ui.AlignCenter
	for _, t := range []string{text, more} {
		if t == "" && t != text {
			continue
		}
		p := ui.Text(t, 13.5, ui.WeightNormal, ui.ToneText)
		p.Wrap = true
		p.ColorFn = func(*ui.Ctx) ui.Color { return cnText }
		box.Children = append(box.Children, p)
	}
	if details != "" && details != text {
		b := newCnBtn("Details", func() { openDetails(c.x, title, details) })
		b.size = 12
		box.Children = append(box.Children, b)
	}
	if len(actions) > 0 {
		row := ui.HBox(8, actions...)
		row.Justify, row.Wrap = ui.AlignCenter, true
		box.Children = append(box.Children, ui.VBox(0, row))
		box.Children[len(box.Children)-1].Base().Grow = 0
	}
	box.Style = ui.Style{Background: ui.Hex("#0f172a").WithAlpha(0.92), Border: ui.Hex("#334766"), BorderW: 1, Radius: 12, Padding: ui.Insets{Top: 16, Right: 20, Bottom: 16, Left: 20}}
	box.MaxW = 620
	sc.box = box
	sc.Children = []ui.Widget{box}
}

func cnFirst(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (sc *cnScreen) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 200, H: 200} }

func (sc *cnScreen) Layout(x *ui.Ctx, r ui.Rect) {
	sc.Bounds = r
	sc.place()
	if sc.box != nil {
		w := math.Min(620, r.W-40)
		s := ui.MeasureOf(x, sc.box, ui.Size{W: w, H: r.H})
		sc.box.Layout(x, ui.Rect{X: math.Round(r.X + (r.W-s.W)/2), Y: math.Round(r.Y + (r.H-s.H)/2), W: s.W, H: s.H})
	}
}

// place works out where the picture goes: fitted (never larger than its
// own size, as max-width:100% is) and centered, or at its actual size from
// the top left with scroll bars.
func (sc *cnScreen) place() {
	r := sc.Bounds
	s := sc.c.current()
	if s == nil || s.fb == nil || s.fb.W == 0 {
		sc.pic = ui.Rect{}
		return
	}
	fw, fh := float64(s.fb.W), float64(s.fb.H)
	if sc.c.fit {
		k := math.Min(1, math.Min(r.W/fw, r.H/fh))
		w, h := math.Floor(fw*k), math.Floor(fh*k)
		sc.pic = ui.Rect{X: math.Round(r.X + (r.W-w)/2), Y: math.Round(r.Y + (r.H-h)/2), W: w, H: h}
		sc.scroll = ui.Point{}
		return
	}
	sc.scroll.X = math.Max(0, math.Min(sc.scroll.X, fw-r.W))
	sc.scroll.Y = math.Max(0, math.Min(sc.scroll.Y, fh-r.H))
	x0, y0 := r.X, r.Y
	if fw < r.W {
		x0 = r.X
	}
	sc.pic = ui.Rect{X: x0 - sc.scroll.X, Y: y0 - sc.scroll.Y, W: fw, H: fh}
}

const cnBarW = 10

func (sc *cnScreen) hbar() (track, thumb ui.Rect, ok bool) {
	r := sc.Bounds
	if sc.c.fit || sc.pic.W <= r.W {
		return
	}
	track = ui.Rect{X: r.X, Y: r.Bottom() - cnBarW, W: r.W, H: cnBarW}
	k := r.W / sc.pic.W
	thumb = ui.Rect{X: r.X + sc.scroll.X*k, Y: track.Y + 2, W: math.Max(24, r.W*k), H: cnBarW - 4}
	return track, thumb, true
}

func (sc *cnScreen) vbar() (track, thumb ui.Rect, ok bool) {
	r := sc.Bounds
	if sc.c.fit || sc.pic.H <= r.H {
		return
	}
	track = ui.Rect{X: r.Right() - cnBarW, Y: r.Y, W: cnBarW, H: r.H}
	k := r.H / sc.pic.H
	thumb = ui.Rect{X: track.X + 2, Y: r.Y + sc.scroll.Y*k, W: cnBarW - 4, H: math.Max(24, r.H*k)}
	return track, thumb, true
}

func (sc *cnScreen) Paint(x *ui.Ctx, c ui.Canvas) {
	r := sc.Bounds
	c.FillRect(r, cnScreenBg)
	s := sc.c.current()
	sc.place()
	c.PushClip(r)
	if s != nil && s.fb != nil && !sc.pic.Empty() {
		ring, rw := ui.Hex("#1e293b"), 1.0
		if x.Focused(sc) {
			ring, rw = cnHoverLn, 2
		}
		c.FillRect(sc.pic.Inset(ui.Uniform(-rw)), ring)
		ui.DrawImage(c, sc.pic, s.fb, true)
		if s.selecting && s.selFrom != nil {
			a, b := sc.toWindow(*s.selFrom), sc.toWindow(s.selTo)
			sel := ui.Rect{X: math.Min(a.X, b.X), Y: math.Min(a.Y, b.Y), W: math.Abs(b.X - a.X), H: math.Abs(b.Y - a.Y)}
			c.FillRect(sel, ui.Hex("#38bdf8").WithAlpha(0.15))
			c.StrokeRoundRect(sel, 0, 2, ui.Hex("#38bdf8"))
		}
	} else if s != nil && s.live() {
		c.FillRect(ui.Rect{X: r.X + (r.W-640)/2, Y: r.Y + (r.H-480)/2, W: 640, H: 480}, ui.Hex("#000000"))
	}
	if tr, th, ok := sc.hbar(); ok {
		c.FillRect(tr, ui.Hex("#0b1220"))
		c.FillRoundRect(th, 3, ui.Hex("#334766"))
	}
	if tr, th, ok := sc.vbar(); ok {
		c.FillRect(tr, ui.Hex("#0b1220"))
		c.FillRoundRect(th, 3, ui.Hex("#334766"))
	}
	if sc.box != nil {
		sc.box.Paint(x, c)
	} else if s.live() && !x.Focused(sc) {
		f := cnFont(x, 12, ui.WeightNormal)
		hint := "Click the screen to type into the VM. Keys go to the VM while it has focus. Ctrl+V types your clipboard into the VM; Ctrl+Shift+V sends a plain Ctrl+V."
		m := x.Measure(f, hint)
		w := math.Min(m.W+24, r.W-20)
		hr := ui.Rect{X: math.Round(r.X + (r.W-w)/2), Y: r.Bottom() - 10 - m.H - 8, W: w, H: m.H + 8}
		c.FillRoundRect(hr, hr.H/2, ui.Hex("#0f172a").WithAlpha(0.88))
		c.StrokeRoundRect(hr, hr.H/2, 1, ui.Hex("#334766"))
		c.PushClip(hr.Inset(ui.Uniform(4)))
		c.Text(f, cnSoft, hr.X+12, hr.Y+4, hint)
		c.PopClip()
	}
	c.PopClip()
}

func (sc *cnScreen) toWindow(p ui.Point) ui.Point {
	s := sc.c.current()
	if s == nil || s.fb == nil || s.fb.W == 0 {
		return ui.Point{}
	}
	return ui.Point{X: sc.pic.X + p.X*sc.pic.W/float64(s.fb.W), Y: sc.pic.Y + p.Y*sc.pic.H/float64(s.fb.H)}
}

// point maps a window position to a pixel of the VM's screen (cnPoint).
func (sc *cnScreen) point(p ui.Point) (int, int, bool) {
	s := sc.c.current()
	if s == nil || s.fb == nil || sc.pic.W <= 0 || sc.pic.H <= 0 {
		return 0, 0, false
	}
	x := int(math.Floor((p.X - sc.pic.X) * float64(s.fb.W) / sc.pic.W))
	y := int(math.Floor((p.Y - sc.pic.Y) * float64(s.fb.H) / sc.pic.H))
	return cnClamp(x, 0, s.fb.W-1), cnClamp(y, 0, s.fb.H-1), true
}

func cnClamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func cnButtonBit(b int) byte {
	switch b {
	case ui.ButtonLeft:
		return 1
	case ui.ButtonMiddle:
		return 2
	case ui.ButtonRight:
		return 4
	}
	return 0
}

func (sc *cnScreen) Event(x *ui.Ctx, e *ui.Event) bool {
	c := sc.c
	s := c.current()
	if e.Kind == ui.MouseMove {
		// Over the picture the pointer is the VM's own.
		sc.CursorPic = nil
		if s != nil && s.live() && sc.box == nil && sc.pic.Contains(e.Pos) {
			sc.CursorPic = s.cursor
		}
	}
	if sc.box != nil && (e.Kind == ui.MouseDown || e.Kind == ui.MouseUp || e.Kind == ui.MouseMove) {
		return false
	}
	switch e.Kind {
	case ui.FocusOut:
		if s != nil {
			c.releaseAll(s)
		}
		x.Invalidate()
		return false
	case ui.FocusIn:
		x.Invalidate()
		return false
	case ui.KeyDown, ui.KeyUp:
		if s == nil {
			return false
		}
		if !s.live() {
			return e.Key != ui.KeyEscape && e.Key != ui.KeyTab
		}
		c.key(s, e)
		return true
	case ui.Char:
		return s.live()
	case ui.MouseDown:
		x.Focus(sc)
		x.Capture(sc)
		if tr, th, ok := sc.hbar(); ok && tr.Contains(e.Pos) {
			sc.drag, sc.dragAt, sc.dragOff = 1, e.Pos, sc.scroll
			if !th.Contains(e.Pos) {
				sc.scroll.X = (e.Pos.X - tr.X) * sc.pic.W / tr.W
				sc.dragOff = sc.scroll
			}
			x.Invalidate()
			return true
		}
		if tr, th, ok := sc.vbar(); ok && tr.Contains(e.Pos) {
			sc.drag, sc.dragAt, sc.dragOff = 2, e.Pos, sc.scroll
			if !th.Contains(e.Pos) {
				sc.scroll.Y = (e.Pos.Y - tr.Y) * sc.pic.H / tr.H
				sc.dragOff = sc.scroll
			}
			x.Invalidate()
			return true
		}
		if sc.selectMouse(s, e, "down") {
			return true
		}
		if s != nil {
			s.buttons |= cnButtonBit(e.Button)
		}
		sc.pointer(s, e, true)
		return true
	case ui.MouseUp:
		if sc.drag != 0 {
			sc.drag = 0
			return true
		}
		if sc.selectMouse(s, e, "up") {
			return true
		}
		if s != nil {
			s.buttons &^= cnButtonBit(e.Button)
		}
		sc.pointer(s, e, true)
		return true
	case ui.MouseMove:
		switch sc.drag {
		case 1:
			sc.scroll.X = sc.dragOff.X + (e.Pos.X-sc.dragAt.X)*sc.pic.W/sc.Bounds.W
			x.Invalidate()
			return true
		case 2:
			sc.scroll.Y = sc.dragOff.Y + (e.Pos.Y-sc.dragAt.Y)*sc.pic.H/sc.Bounds.H
			x.Invalidate()
			return true
		}
		if sc.selectMouse(s, e, "move") {
			return true
		}
		sc.pointer(s, e, false)
		return true
	case ui.MouseWheel:
		if !s.live() || !s.view.Caps.Mouse || e.Wheel == 0 {
			return true
		}
		px, py, ok := sc.point(e.Pos)
		if !ok {
			return true
		}
		dir := byte(16)
		if e.Wheel > 0 {
			dir = 8
		}
		c.queue(s, cnEvent{T: "p", X: px, Y: py, B: s.buttons | dir})
		c.queue(s, cnEvent{T: "p", X: px, Y: py, B: s.buttons})
		return true
	}
	return false
}

// pointer sends the pointer (cnPointer): moves at most every 30 ms unless
// the buttons changed.
func (sc *cnScreen) pointer(s *cnSession, e *ui.Event, force bool) {
	if !s.live() || !s.view.Caps.Mouse {
		return
	}
	px, py, ok := sc.point(e.Pos)
	if !ok {
		return
	}
	now := sc.c.Now()
	if !force && now.Sub(s.lastMove) < 30_000_000 {
		return
	}
	s.lastMove, s.lastX, s.lastY = now, px, py
	sc.c.queue(s, cnEvent{T: "p", X: px, Y: py, B: s.buttons})
}

// selectMouse chooses an area of the screen to read text from (cnSelectMouse).
func (sc *cnScreen) selectMouse(s *cnSession, e *ui.Event, kind string) bool {
	if s == nil || !s.selecting {
		return false
	}
	px, py, ok := sc.point(e.Pos)
	if !ok {
		return true
	}
	p := ui.Point{X: float64(px), Y: float64(py)}
	if kind == "down" {
		s.selFrom = &p
	}
	if s.selFrom == nil {
		return true
	}
	s.selTo = p
	if kind == "up" {
		a := *s.selFrom
		s.selecting, s.selFrom = false, nil
		r := image.Rect(int(math.Min(a.X, p.X)), int(math.Min(a.Y, p.Y)), int(math.Max(a.X, p.X)), int(math.Max(a.Y, p.Y)))
		sc.c.ocr(s, r)
	}
	sc.c.invalidate()
	return true
}

func (t *cnTab) TakesOtherButtons() bool { return true }

// The VM gets every button.
func (sc *cnScreen) TakesOtherButtons() bool { return true }
