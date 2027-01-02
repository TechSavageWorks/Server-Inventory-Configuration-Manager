package screens

import (
	"fmt"
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// ---- Connection tabs (renderVmConnTabs): one row per platform, a tab per
// open connection in the order opened with its counts and a close button,
// then an Add tab. The tab shown owns the inventory below; switching reads
// nothing.

type vmConnGroup struct{ kind, label, add, addWhy string }

var vmConnGroups = []vmConnGroup{
	{"vsphere", "VMware", "Add vCenter or ESXi", "Read a vCenter Server or ESXi host"},
	{"hyperv", "Hyper-V", "Add a Hyper-V host", "Read a Hyper-V host or cluster"},
	{"kvm", "KVM platforms", "Add Proxmox, KVM, Nutanix or HyperCore", "Read a Proxmox VE cluster, a KVM host, Nutanix Prism Central or a Scale HyperCore cluster"},
}

type vmConnSpot struct {
	r, close ui.Rect
	server   string
	add      string
	sel      bool
	disabled bool
	closeOff bool
	tip      string
	closeTip string
	c        jv
}

type vmConnTabs struct {
	ui.Node
	s      *VmPlatforms
	conns  []jv
	rows   []ui.Rect
	spots  []vmConnSpot
	hover  int
	hoverX bool
	// movers move the tabs of each group (tmMovable, conn:<kind>).
	movers map[string]*ui.TabMover
	// pressed is the spot the mouse button went down on (-1 none).
	pressed int
}

// slots are the spots of kind's connection tabs, in the order shown.
func (t *vmConnTabs) slots(kind string) []int {
	var out []int
	for i, sp := range t.spots {
		if sp.add == "" && sp.c.s("kind") == kind {
			out = append(out, i)
		}
	}
	return out
}

// mover is the mover of the tab at spot i and the tab's place in its group.
func (t *vmConnTabs) mover(i int) (*ui.TabMover, int) {
	if i < 0 || i >= len(t.spots) || t.spots[i].add != "" || t.s.Places == nil {
		return nil, -1
	}
	kind := t.spots[i].c.s("kind")
	m := t.movers[kind]
	if m == nil {
		m = t.s.Places.TabMover("conn:"+kind, func() []string {
			var ids []string
			for _, k := range t.slots(kind) {
				ids = append(ids, t.spots[k].server)
			}
			return ids
		}, func() []ui.Rect {
			var rs []ui.Rect
			for _, k := range t.slots(kind) {
				sp := t.spots[k]
				rs = append(rs, ui.Rect{X: sp.r.X, Y: sp.r.Y, W: sp.r.W + sp.close.W, H: sp.r.H})
			}
			return rs
		})
		if t.movers == nil {
			t.movers = map[string]*ui.TabMover{}
		}
		t.movers[kind] = m
	}
	for n, k := range t.slots(kind) {
		if k == i {
			return m, n
		}
	}
	return nil, -1
}

// ordered is kind's connections in the order their tabs were put in.
func (t *vmConnTabs) ordered(kind string) []jv {
	var cs []jv
	var ids []string
	for _, c := range t.conns {
		if c.s("kind") == kind {
			cs, ids = append(cs, c), append(ids, c.s("server"))
		}
	}
	if t.s.Places == nil {
		return cs
	}
	out := make([]jv, 0, len(cs))
	for _, i := range ui.SavedOrder(ids, t.s.Places.Order("conn:"+kind)) {
		out = append(out, cs[i])
	}
	return out
}

func newVmConnTabs(s *VmPlatforms) *vmConnTabs {
	t := &vmConnTabs{s: s, hover: -1, pressed: -1}
	t.Focusable, t.Label = true, "Open connections"
	return t
}

func (t *vmConnTabs) sync(conns []jv) {
	t.conns = conns
	t.Hidden = len(conns) == 0
}

func (t *vmConnTabs) fz(x *ui.Ctx) float64 { return x.Fz() }

// rowH is a group's height: a tab is two lines, an Add tab's name may wrap
// in its 168 px.
func (t *vmConnTabs) rowH(x *ui.Ctx, g vmConnGroup) float64 {
	lines := ui.WrapText(x, t.nameFont(x), g.add, t.addTextW(x))
	// .vm-conn-strip's 2 px top, the tab's border and 5*sp padding, the
	// name's lines and the sub line (line-height 1.45).
	h := 2 + 2 + 10*x.Sp() + float64(len(lines)+1)*t.lineH(x)
	if h < 42 {
		h = 42
	}
	return h
}

// labelW is a group's label column: 92 px, or its words and the 8 px after.
func (t *vmConnTabs) labelW(x *ui.Ctx, g vmConnGroup) float64 {
	f := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightSemibold)
	return math.Max(92*t.fz(x), x.Measure(f, g.label).W+8*x.Sp())
}

func (t *vmConnTabs) nameFont(x *ui.Ctx) ui.Font {
	return x.Theme.SansFont(x.FzSize(13, 10.5), ui.WeightSemibold)
}

func (t *vmConnTabs) lineH(x *ui.Ctx) float64 { return x.FzSize(13, 10.5) * 1.45 }

// addTextW is the add tab's text width: 168*fz less its padding, border,
// the plus and the gap.
func (t *vmConnTabs) addTextW(x *ui.Ctx) float64 {
	return 168*t.fz(x) - 2 - 20*x.Sp() - 10 - 8*x.Sp()
}

func (t *vmConnTabs) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := 0.0
	for i, g := range vmConnGroups {
		if i > 0 {
			h += 4 * x.Sp()
		}
		h += t.rowH(x, g)
	}
	return ui.Size{W: avail.W, H: h}
}

func (t *vmConnTabs) busy() bool {
	return t.s.running() || t.s.switching || t.s.closing != ""
}

func (t *vmConnTabs) Layout(x *ui.Ctx, r ui.Rect) {
	t.Bounds = r
	t.rows, t.spots = t.rows[:0], t.spots[:0]
	fz := t.fz(x)
	y := r.Y
	busy := t.busy()
	for _, g := range vmConnGroups {
		h := t.rowH(x, g)
		row := ui.Rect{X: r.X, Y: y, W: r.W, H: h}
		t.rows = append(t.rows, row)
		at := r.X + t.labelW(x, g)
		for _, c := range t.ordered(g.kind) {
			sel := c.b("active") && t.s.addKind == ""
			tw := 236 * fz
			sp := vmConnSpot{r: ui.Rect{X: at, Y: y + 2, W: tw, H: h - 2}, close: ui.Rect{X: at + tw, Y: y + 2, W: 26, H: h - 2}, server: c.s("server"), sel: sel, c: c}
			sp.disabled = busy && !sel
			plan := vmConnPlanBusy(t.s.st, c.s("server"))
			sp.closeOff = plan != "" || busy && (sel || t.s.closing != "")
			sp.tip = c.s("server") + " (" + vmConnKindText(c) + ")"
			if w := t.s.m.when(c.s("collectedAt")); w != "" {
				sp.tip += ", read " + w
			}
			if !c.b("active") {
				sp.tip += ". Show it: already read, so nothing is read again"
				if g.kind == "vsphere" && c.b("signedIn") {
					sp.tip += " and the sign-in stays held"
				}
			}
			sp.tip += "."
			if sp.disabled {
				sp.tip = "Another step is running. Switching waits until it ends."
			}
			sp.closeTip = "Close this tab. The reports stay in its folder; read it again to open it."
			if plan != "" {
				sp.closeTip = plan
			} else if sp.closeOff {
				sp.closeTip = "Another step is running. Closing waits until it ends."
			}
			t.spots = append(t.spots, sp)
			at += tw + 26 + 6
		}
		asel := t.s.addKind == g.kind
		sp := vmConnSpot{r: ui.Rect{X: at, Y: y + 2, W: 168 * fz, H: h - 3}, add: g.kind, sel: asel, disabled: busy && !asel}
		sp.tip = g.addWhy + " in a tab of its own. Every tab open stays open, so nothing is read again."
		if sp.disabled {
			sp.tip = "Another step is running. Adding waits until it ends."
		}
		t.spots = append(t.spots, sp)
		y += h + 4*x.Sp()
	}
}

// vmConnKindText is vmConnKindText.
func vmConnKindText(c jv) string {
	switch {
	case c.s("kind") == "kvm":
		if c.s("serverType") != "" {
			return c.s("serverType")
		}
		return "KVM"
	case c.s("kind") == "hyperv":
		return "Hyper-V"
	case strings.Contains(c.s("serverType"), "ESX"):
		return "ESXi"
	case c.s("kind") == "vsphere":
		return "vCenter"
	}
	return ""
}

// vmConnPlanBusy is vmConnPlanBusy: a migration plan copying with server.
func vmConnPlanBusy(v jv, server string) string {
	plan := v.o("planCopy")
	if plan == nil || server == "" {
		return ""
	}
	for _, x := range plan.sa("servers") {
		if strings.EqualFold(x, server) {
			return "A migration plan copies with this session. Its tab can be closed when this copy round ends."
		}
	}
	return ""
}

func (t *vmConnTabs) Paint(x *ui.Ctx, c ui.Canvas) {
	th := x.Theme
	fz := t.fz(x)
	lf := th.SansFont(x.FzSize(12, 10.5), ui.WeightSemibold)
	sm := th.SansFont(x.FzSize(11, 10.5), ui.WeightNormal)
	nf := th.SansFont(x.FzSize(13, 10.5), ui.WeightSemibold)
	kf := th.SansFont(x.FzSize(11.5, 10.5), ui.WeightMedium)
	subf := th.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal)
	bold := th.SansFont(x.FzSize(11.5, 10.5), ui.WeightBold)
	line := th.Themed(ui.Hex("#d3dce8"), ui.TwinFill)
	muted := th.Themed(ui.Hex("#6b7c91"), ui.TwinText)
	for i, g := range vmConnGroups {
		row := t.rows[i]
		c.FillRect(ui.Rect{X: row.X, Y: row.Bottom() - 1, W: row.W, H: 1}, line)
		n := 0
		for _, cn := range t.conns {
			if cn.s("kind") == g.kind {
				n++
			}
		}
		sub := "none open"
		if n > 0 {
			sub = vmPlural(n, "connection")
		}
		cy := row.Y + (row.H-4)/2
		c.Text(lf, th.Themed(ui.Hex("#3d5170"), ui.TwinText), row.X, cy-15, g.label)
		c.Text(sm, muted, row.X, cy+1, sub)
	}
	c.PushClip(ui.Rect{X: t.Bounds.X + 92*fz, Y: t.Bounds.Y, W: t.Bounds.W - 92*fz, H: t.Bounds.H})
	for i, sp := range t.spots {
		r := sp.r
		hov := i == t.hover && !sp.disabled
		if sp.add != "" {
			// Dashed, no fill (.vm-conn-add).
			col, note, dash := th.Themed(ui.Hex("#2f5e9e"), ui.TwinText), th.Themed(ui.Hex("#5a6d86"), ui.TwinText), th.Themed(ui.Hex("#b9c6d8"), ui.TwinFill)
			if sp.disabled {
				// button:disabled, .5
				col, note, dash = col.WithAlpha(0.5), note.WithAlpha(0.5), dash.WithAlpha(0.5)
			}
			if sp.sel {
				// The chosen add tab is a solid tab joined to the read
				// sections below it, like a selected connection tab.
				col = th.Themed(ui.Hex("#16263d"), ui.TwinText)
				white := th.Themed(ui.Hex("#ffffff"), ui.TwinFill)
				c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H + 8}, 8, white)
				c.StrokeRoundRect(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H + 8}, 8, 1, line)
				c.FillRect(ui.Rect{X: r.X - 1, Y: r.Bottom(), W: r.W + 2, H: 9}, white)
			} else {
				// In dark the page fills it like the other tabs.
				if hov || th.IsDark() {
					c.FillRoundRect(r, 8, th.Themed(ui.Hex("#f2f5f9"), ui.TwinFill))
				}
				vmDashRect(c, r, dash)
			}
			pf := th.SansFont(18*fz, ui.WeightSemibold)
			ui.TextCentered(c, pf, col, r.X+1+10*x.Sp(), r, "+")
			g := vmConnGroups[0]
			for _, gg := range vmConnGroups {
				if gg.kind == sp.add {
					g = gg
				}
			}
			tx := r.X + 1 + 10*x.Sp() + 10 + 8*x.Sp()
			lh := t.lineH(x)
			lines := ui.WrapText(x, nf, g.add, t.addTextW(x))
			y := r.Y + 1 + 5*x.Sp()
			for _, l := range lines {
				ui.TextCentered(c, nf, col, tx, ui.Rect{X: tx, Y: y, W: t.addTextW(x), H: lh}, l)
				y += lh
			}
			sub := "Opens beside the others"
			for _, cn := range t.conns {
				if cn.s("kind") == sp.add {
					sub = "Opens in a new tab"
				}
			}
			ui.TextCentered(c, subf, note, tx, ui.Rect{X: tx, Y: y, W: t.addTextW(x), H: lh}, ui.TextFits(c, subf, sub, t.addTextW(x)))
			continue
		}
		fill := th.Themed(ui.Hex("#f2f5f9"), ui.TwinFill)
		if sp.sel {
			fill = th.Themed(ui.Hex("#ffffff"), ui.TwinFill)
		} else if hov {
			fill = th.Themed(ui.Hex("#e9eef5"), ui.TwinFill)
		}
		whole := ui.Rect{X: r.X, Y: r.Y, W: r.W + sp.close.W, H: r.H}
		c.FillRoundRect(ui.Rect{X: whole.X, Y: whole.Y, W: whole.W, H: whole.H + 8}, 8, fill)
		c.StrokeRoundRect(ui.Rect{X: whole.X, Y: whole.Y, W: whole.W, H: whole.H + 8}, 8, 1, line)
		// The selected tab joins the content below (border-bottom-color:#fff).
		c.FillRect(ui.Rect{X: whole.X - 1, Y: whole.Bottom(), W: whole.W + 2, H: 9}, th.Themed(ui.Hex("#ffffff"), ui.TwinFill))
		if sp.sel {
			c.FillRect(ui.Rect{X: whole.X + 1, Y: whole.Bottom() - 1, W: whole.W - 2, H: 1}, fill)
		} else {
			c.FillRect(ui.Rect{X: whole.X, Y: whole.Bottom() - 1, W: whole.W, H: 1}, line)
		}
		ink := th.Themed(ui.Hex("#3d5170"), ui.TwinText)
		if sp.sel {
			ink = th.Themed(ui.Hex("#16263d"), ui.TwinText)
		}
		ui.Icon(c, "vm:root", ui.Rect{X: r.X + 1 + 10*x.Sp(), Y: r.Y + (r.H-16)/2, W: 16, H: 16}, ink)
		tx := r.X + 1 + 10*x.Sp() + 16 + 8*x.Sp()
		lh := t.lineH(x)
		ty := r.Y + 1 + 5*x.Sp()
		maxW := r.Right() - 4 - tx
		name := ui.TextFits(c, nf, sp.server, maxW)
		ui.TextCentered(c, nf, ink, tx, ui.Rect{X: tx, Y: ty, W: maxW, H: lh}, name)
		at := tx + c.MeasureText(nf, name).W + 6*x.Sp()
		if at < r.Right()-20 {
			ui.TextCentered(c, kf, muted, at, ui.Rect{X: at, Y: ty, W: r.Right() - 4 - at, H: lh}, ui.TextFits(c, kf, vmConnKindText(sp.c)+" ·", r.Right()-4-at))
		}
		t.paintSub(x, c, sp, tx, ty+lh, r.Right()-4, subf, bold)
		// The close button.
		cr := sp.close
		xcol := muted
		if sp.sel {
			xcol = th.Themed(ui.Hex("#16263d"), ui.TwinText)
		}
		if sp.closeOff {
			xcol = th.Faint
		} else if i == t.hover && t.hoverX {
			c.FillRoundRect(cr.Inset(ui.Uniform(3)), 4, th.Themed(ui.Hex("#e3e9f2"), ui.TwinFill))
			xcol = th.Themed(ui.Hex("#b3261e"), ui.TwinText)
		}
		ui.TextCentered(c, th.SansFont(16, ui.WeightNormal), xcol, cr.X+(cr.W-c.MeasureText(th.SansFont(16, ui.WeightNormal), "×").W)/2, cr, "×")
		if x.FocusVisible(t) && sp.sel {
			c.StrokeRoundRect(whole.Inset(ui.Uniform(1)), 7, 2, th.Primary)
		}
		if m, n := t.mover(i); m != nil {
			m.Paint(x, c, n, whole, fill)
		}
	}
	c.PopClip()
}

// paintSub draws "4 hosts · 16 VMs · 6 ready · 6 review · 2 blocked".
func (t *vmConnTabs) paintSub(x *ui.Ctx, c ui.Canvas, sp vmConnSpot, ax, y, right float64, f, bold ui.Font) {
	th := x.Theme
	muted := th.Themed(ui.Hex("#5a6d86"), ui.TwinText)
	cn := sp.c
	v := t.s.st
	reading := ""
	if v.b("running") {
		switch v.s("action") {
		case "connect":
			reading = "vsphere"
		case "hyperv":
			reading = "hyperv"
		case "kvmread":
			reading = "kvm"
		}
	}
	type bit struct {
		text string
		col  ui.Color
		b    bool
	}
	var bits []bit
	if cn.b("active") && reading == cn.s("kind") {
		bits = append(bits, bit{"Reading…", th.Themed(ui.Hex("#2f6fd6"), ui.TwinText), true})
	} else {
		word := func(n int, one, many string) string {
			if n == 1 {
				return one
			}
			return many
		}
		add := func(n int, w string, col ui.Color, colored bool) {
			if len(bits) > 0 {
				bits = append(bits, bit{" · ", muted, false})
			}
			cc := muted
			if colored {
				cc = col
			}
			bits = append(bits, bit{formatCount(n), cc, true}, bit{" " + w, muted, false})
		}
		add(cn.i("hosts"), word(cn.i("hosts"), "host", "hosts"), muted, false)
		add(cn.i("vms"), word(cn.i("vms"), "VM", "VMs"), muted, false)
		if cn.i("vms") > 0 {
			add(cn.i("ready"), "ready", th.Themed(ui.Hex("#1d7a45"), ui.TwinText), true)
			if cn.i("review") > 0 {
				add(cn.i("review"), "review", th.Themed(ui.Hex("#9a6200"), ui.TwinText), true)
			}
			if cn.i("blocked") > 0 {
				add(cn.i("blocked"), "blocked", th.Themed(ui.Hex("#b42318"), ui.TwinText), true)
			}
		}
		if vmConnPlanBusy(v, cn.s("server")) != "" {
			bits = append(bits, bit{" · ", muted, false}, bit{"plan copying", th.Themed(ui.Hex("#2f6fd6"), ui.TwinText), false})
		} else if cn.s("kind") == "vsphere" && !cn.b("signedIn") {
			bits = append(bits, bit{" · not signed in", muted, false})
		}
	}
	at := ax
	for _, b := range bits {
		ff := f
		if b.b {
			ff = bold
		}
		w := c.MeasureText(ff, b.text).W
		if at+w > right {
			ui.TextCentered(c, ff, b.col, at, ui.Rect{X: at, Y: y, W: right - at, H: t.lineH(x)}, ui.TextFits(c, ff, b.text, right-at))
			return
		}
		ui.TextCentered(c, ff, b.col, at, ui.Rect{X: at, Y: y, W: right - at, H: t.lineH(x)}, b.text)
		at += w
	}
}

func vmDashRect(c ui.Canvas, r ui.Rect, col ui.Color) {
	dash := func(x0, y0, x1, y1 float64) {
		if y0 == y1 {
			for x := x0; x < x1; x += 6 {
				w := 3.0
				if x+w > x1 {
					w = x1 - x
				}
				c.FillRect(ui.Rect{X: x, Y: y0, W: w, H: 1}, col)
			}
			return
		}
		for y := y0; y < y1; y += 6 {
			h := 3.0
			if y+h > y1 {
				h = y1 - y
			}
			c.FillRect(ui.Rect{X: x0, Y: y, W: 1, H: h}, col)
		}
	}
	dash(r.X+6, r.Y, r.Right()-6, r.Y)
	dash(r.X, r.Y+6, r.X, r.Bottom())
	dash(r.Right()-1, r.Y+6, r.Right()-1, r.Bottom())
}

func (t *vmConnTabs) at(p ui.Point) (int, bool) {
	for i, sp := range t.spots {
		if sp.add == "" && sp.close.Contains(p) {
			return i, true
		}
		if sp.r.Contains(p) {
			return i, false
		}
	}
	return -1, false
}

func (t *vmConnTabs) Event(x *ui.Ctx, e *ui.Event) bool {
	if t.moveEvent(x, e) {
		return true
	}
	switch e.Kind {
	case ui.MouseMove:
		i, cx := t.at(e.Pos)
		if i != t.hover || cx != t.hoverX {
			t.hover, t.hoverX = i, cx
			t.Tooltip, t.Cursor = "", 0
			if i >= 0 {
				sp := t.spots[i]
				if cx {
					t.Tooltip = sp.closeTip
				} else {
					t.Tooltip = sp.tip
				}
				if !(cx && sp.closeOff) && !(!cx && sp.disabled) {
					t.Cursor = ui.CursorHand
				}
			}
			x.Invalidate()
		}
	case ui.MouseUp:
		i, cx := t.at(e.Pos)
		if i < 0 {
			return false
		}
		sp := t.spots[i]
		if cx {
			if !sp.closeOff {
				t.s.closeConn(sp.server)
			}
		} else if !sp.disabled {
			t.s.chooseConn(sp)
		}
		return true
	case ui.KeyDown:
		cur := -1
		for i, sp := range t.spots {
			if sp.sel {
				cur = i
			}
		}
		switch e.Key {
		case ui.KeyArrowRight, ui.KeyArrowLeft:
			d := 1
			if e.Key == ui.KeyArrowLeft {
				d = -1
			}
			for j := cur + d; j >= 0 && j < len(t.spots); j += d {
				if !t.spots[j].disabled {
					t.s.chooseConn(t.spots[j])
					return true
				}
			}
			return true
		}
	}
	return false
}

// moveEvent hands e to the mover of the tab it is for: the one pressed
// while the button is down, the one under the pointer or, for a key, the
// selected one.
func (t *vmConnTabs) moveEvent(x *ui.Ctx, e *ui.Event) bool {
	i := -1
	switch e.Kind {
	case ui.MouseDown:
		var cx bool
		i, cx = t.at(e.Pos)
		t.pressed = i
		if cx && e.Button == ui.ButtonLeft {
			t.pressed = -1
			return false
		}
	case ui.MouseMove, ui.MouseUp:
		i = t.pressed
		if e.Kind == ui.MouseUp {
			t.pressed = -1
		}
	case ui.KeyDown:
		for k, sp := range t.spots {
			if sp.sel {
				i = k
			}
		}
	}
	m, n := t.mover(i)
	return m.Event(x, e, n)
}

// chooseConn is vmConnTabChoose.
func (s *VmPlatforms) chooseConn(sp vmConnSpot) {
	conns := s.connList()
	if sp.add != "" {
		var active jv
		for _, c := range conns {
			if c.b("active") {
				active = c
			}
		}
		if s.addKind == sp.add {
			s.addKind = ""
		} else {
			s.addKind = sp.add
		}
		s.addFrom = ""
		if active != nil {
			s.addFrom = active.s("server")
		}
		if s.addKind != "" {
			// The fields start empty when they still name a server already
			// open, so the new tab is not a read of an open one.
			open := func(f *ui.TextField) bool {
				k := vmHostKey(f.Value)
				if k == "" {
					return false
				}
				for _, c := range conns {
					if c.s("kind") == sp.add && vmHostKey(c.s("server")) == k {
						return true
					}
				}
				return false
			}
			r := s.read
			switch sp.add {
			case "vsphere":
				if open(r.vcServer) {
					r.vcServer.SetValue("")
					r.vcPass.SetValue("")
				}
			case "hyperv":
				if open(r.hvHost) {
					r.hvHost.SetValue("")
					r.hvPass.SetValue("")
				}
			case "kvm":
				if open(r.kvHost) {
					r.kvHost.SetValue("")
					r.kvPass.SetValue("")
				}
			}
		}
		s.render()
		if s.addKind != "" && s.ctx != nil {
			f := s.read.vcServer
			if sp.add == "hyperv" {
				f = s.read.hvHost
			} else if sp.add == "kvm" {
				f = s.read.kvHost
			}
			s.ctx.Focus(f)
		}
		s.relayout()
		return
	}
	s.addKind = ""
	for _, c := range conns {
		if c.s("server") == sp.server && !c.b("active") {
			s.switchConn(sp.server)
			return
		}
	}
	s.render()
	s.relayout()
}

// vmHostKey is vmHostKey: a host name without scheme, port or domain.
func vmHostKey(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if i := strings.Index(n, "://"); i >= 0 {
		n = n[i+3:]
	}
	if i := strings.IndexAny(n, "/?#"); i >= 0 {
		n = n[:i]
	}
	if i := strings.LastIndex(n, ":"); i >= 0 && !strings.Contains(n[i+1:], ".") {
		n = n[:i]
	}
	if n == "" {
		return ""
	}
	digits := true
	for _, r := range n {
		if !(r >= '0' && r <= '9' || r == '.') {
			digits = false
		}
	}
	if digits {
		return n
	}
	return strings.Split(n, ".")[0]
}

// switchConn is vmSwitchConn: shows another open connection.
func (s *VmPlatforms) switchConn(server string) {
	if s.switching {
		return
	}
	s.switching = true
	s.render()
	s.postRaw("/api/vmware/switch", map[string]any{"server": server}, func(err error, d jv) {
		s.switching = false
		if err != nil {
			discSay(s.errLine, err.Error())
			return
		}
		if s.st != nil {
			if d.has("serial") {
				s.st["inventorySerial"] = d.n("serial")
			}
			for _, c := range s.st.a("connections") {
				c["active"] = c.s("server") == server
			}
		}
		s.loadInventory(d.n("serial"))
	})
}

// closeConn is vmConnClose.
func (s *VmPlatforms) closeConn(server string) {
	if s.closing != "" {
		return
	}
	var c jv
	for _, x := range s.connList() {
		if x.s("server") == server {
			c = x
		}
	}
	if c == nil {
		return
	}
	s.closing = server
	s.render()
	s.postRaw("/api/vmware/reset", map[string]any{"server": server, "tab": true}, func(err error, d jv) {
		s.closing = ""
		if err != nil {
			discSay(s.errLine, err.Error())
			return
		}
		if s.st != nil {
			var keep []any
			for _, x := range s.st.a("connections") {
				if x.s("server") != server {
					keep = append(keep, map[string]any(x))
				}
			}
			s.st["connections"] = keep
			if d.has("serial") {
				s.st["inventorySerial"] = d.n("serial")
			}
		}
		if c.b("active") {
			s.afterForget(false)
		}
	})
}

// afterForget is vmAfterForget: the shown connection is gone.
func (s *VmPlatforms) afterForget(clear bool) {
	if clear {
		s.read.vcServer.SetValue("")
		s.read.vcUser.SetValue("")
		s.read.vcPass.SetValue("")
	}
	if s.st != nil {
		s.st["server"], s.st["account"], s.st["summary"], s.st["certificate"], s.st["message"], s.st["status"] = "", "", nil, nil, "", "idle"
	}
	s.setInventory(nil, nil, nil)
	if s.st != nil && s.st.n("inventorySerial") != 0 && len(s.st.a("connections")) > 0 {
		s.loadInventory(s.st.n("inventorySerial"))
	}
}

// postRaw posts without the busy guard (tab switches and closes).
func (s *VmPlatforms) postRaw(path string, body map[string]any, done func(err error, d jv)) {
	go func() {
		var raw []byte
		err := discPost(s.api, path, body, &raw)
		s.onUI(func() {
			d := jvParse(raw)
			if d == nil {
				d = jv{}
			}
			done(err, d)
			s.render()
			s.relayout()
		})
	}()
}

// ---- The read sections (#vmReadPanels).

type vmReadUI struct {
	s   *VmPlatforms
	box *ui.Box

	vc, hv, kv                  *ui.Box
	vcTitle, hvTitle, kvTitle   *ui.Label
	vcServer, vcUser, vcPass    *ui.TextField
	vcRead, vcOpen, vcForget    *ui.Button
	vcRemember                  *ui.Checkbox
	vcStatus                    *ui.Label
	cert                        *ui.Box
	certTitle, certReason       *ui.Label
	certFacts                   *ui.Box
	certTrust                   *ui.Button
	hvHost, hvUser, hvPass      *ui.TextField
	hvAll                       *ui.Checkbox
	hvSign                      *installSignIn
	hvRead                      *ui.Button
	hvStatus                    *ui.Label
	kvPlat                      *ui.Select
	kvHost, kvUser, kvPass      *ui.TextField
	kvShare, kvShareU, kvShareP *ui.TextField
	kvShareRow                  *ui.Box
	kvRead                      *ui.Button
	kvStatus                    *ui.Label
	kvTrust                     *ui.Box
	kvTrustTitle, kvTrustText   *ui.Label
	kvTrustPrint                *ui.Label
	kvTrustBtn                  *ui.Button
	out                         *ui.TextField
	outShown                    string
	outStatus                   *ui.Label
	tidyText                    *ui.Label
	tidyBtn                     *ui.Button
	tidyRow                     *ui.Box
	tidyFound                   bool
	kind                        string
}

// vmSection is .migrate-section: a white box with a title and help.
func vmReadSection(title *ui.Label, kids ...ui.Widget) *ui.Box {
	// Help paragraphs follow the title and each other closely
	// (.migrate-help's 3 px).
	head := ui.VBox(3, title)
	for len(kids) > 0 {
		l, ok := kids[0].(*ui.Label)
		if !ok || l.Text == "" {
			break
		}
		head.Children, kids = append(head.Children, l), kids[1:]
	}
	b := ui.VBox(8, append([]ui.Widget{head}, kids...)...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Padding: ui.Uniform(10)}
	}
	return b
}

func vmField(ph string, max int) *ui.TextField {
	f := ui.NewTextField(ph, nil)
	// .migrate-row input: flex 1 1 220px, at most 360 px, 28 px high.
	f.Height, f.Grow, f.MaxW = 28, 1, 360
	return f
}

func vmRow(kids ...ui.Widget) *ui.Box {
	r := ui.HBox(8, kids...)
	r.Align = ui.AlignCenter
	return r
}

func newVmReadUI(s *VmPlatforms) *vmReadUI {
	r := &vmReadUI{s: s}
	sync := func(string) { r.sync() }

	r.vcTitle = vmText("Read a vCenter or ESXi host", 13, ui.WeightBold, ui.ToneText)
	r.vcServer = vmField("vCenter or ESXi host, for example vc01.example.com", 260)
	r.vcServer.OnChange = sync
	r.vcUser = vmField("User, for example readonly@vsphere.local", 256)
	r.vcUser.OnChange = sync
	r.vcPass = vmField("Password", 256)
	r.vcPass.Password = true
	r.vcRead = ui.PrimaryButton("Read inventory", func() { s.connectVmware("") })
	r.vcPass.OnEnter = func() { s.connectVmware("") }
	r.vcRemember = ui.NewCheckbox("Remember this sign-in on this computer (encrypted by Windows for your account, never in plain text). Help, Settings turns it off and forgets it.", false, nil)
	r.vcRemember.ColorFn = tickInk("#3b4a61")
	r.vcOpen = ui.SecondaryButton("Open a saved inventory…", "", func() {
		s.postTo("/api/vmware/open-inventory", map[string]any{}, r.vcStatus, nil)
	})
	r.vcForget = ui.SecondaryButton("Forget", "", func() {
		s.postTo("/api/vmware/reset", map[string]any{}, r.vcStatus, func(err error, d jv) {
			if err != nil {
				return
			}
			if s.st != nil {
				shown := s.st.s("server")
				var keep []any
				for _, x := range s.st.a("connections") {
					if !x.b("active") && x.s("server") != shown {
						keep = append(keep, map[string]any(x))
					}
				}
				s.st["connections"] = keep
				if d.has("serial") {
					s.st["inventorySerial"] = d.n("serial")
				}
			}
			s.afterForget(true)
			if s.ctx != nil {
				s.ctx.Focus(r.vcServer)
			}
		})
	})
	r.vcStatus = vmHelp("")
	r.certTitle = vmText("", 12.5, ui.WeightBold, ui.ToneBad)
	r.certTitle.Wrap = true
	r.certReason = vmHelp("")
	r.certFacts = ui.VBox(2)
	r.certTrust = ui.SecondaryButton("Trust this certificate and read", "", func() {
		if c := s.st.o("certificate"); c != nil {
			s.connectVmware(c.s("thumbprint"))
		}
	})
	r.cert = ui.VBox(6, r.certTitle, r.certReason, r.certFacts,
		vmHelp("Compare the thumbprint with the one shown on the server's console or by your administrator before trusting it. It is then trusted for this server on this computer until the certificate changes or you choose Forget."),
		vmRow(r.certTrust, ui.Spacer()))
	r.cert.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#f1b3ad"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#fff4f3"), ui.TwinFill), Padding: ui.Uniform(10)}
	}
	r.cert.Hidden = true
	r.vc = vmReadSection(r.vcTitle,
		vmHelp("Use a read-only account. The password is kept in memory until you close the application or choose Forget. Saved only when Remember this sign-in is ticked: then Windows keeps it encrypted for your account on this computer, and it is used again after a restart or an update."),
		vmHelp("vCenter and ESXi sign in with their own accounts (vCenter Single Sign-On, or the host's root account), so your Windows sign-in cannot be passed through. A domain account works when vCenter has the domain as an identity source: type it as user@domain with its password."),
		vmRow(grow(r.vcServer)), vmRow(grow(r.vcUser), grow(r.vcPass), r.vcRead), r.vcRemember, vmRow(r.vcOpen, r.vcForget, ui.Spacer()), r.vcStatus, r.cert)

	r.hvTitle = vmText("Or read a Hyper-V host", 13, ui.WeightBold, ui.ToneText)
	r.hvHost = vmField("Hyper-V host, for example hv01.example.com (empty: this computer)", 253)
	r.hvUser = vmField(`Account, for example EXAMPLE\admin`, 256)
	r.hvPass = vmField("Password", 256)
	r.hvPass.Password = true
	r.hvPass.OnEnter = func() { s.readHyperV() }
	account := vmRow(grow(r.hvUser), grow(r.hvPass))
	r.hvSign = &installSignIn{key: "vmHv", user: r.hvUser, pass: r.hvPass, userF: account, passF: ui.VBox(0), nearby: true, relayout: s.relayout}
	r.hvSign.build()
	r.hvAll = ui.NewCheckbox("Read every node of its cluster with this sign-in, when the host is a cluster member or the cluster's own name or address", true, nil)
	r.hvAll.ColorFn = tickInk("#3b4a61")
	r.hvRead = ui.PrimaryButton("Read Hyper-V host", func() { s.readHyperV() })
	r.hvStatus = vmHelp("")
	r.hv = vmReadSection(r.hvTitle,
		vmHelp("Leave the host empty to read this computer. Your current sign-in is used unless you choose a different account, which is used only for this read and never saved. Nothing on the host is changed by reading it; to move a VM, select it and use Move VMs in Build & Move."),
		vmRow(grow(r.hvHost)), r.hvSign.box, account, r.hvAll, vmRow(r.hvRead, ui.Spacer()), r.hvStatus)

	r.kvTitle = vmText("Or read Proxmox VE, KVM, Nutanix or HyperCore", 13, ui.WeightBold, ui.ToneText)
	r.kvPlat = ui.NewSelect([]ui.Option{{Value: "proxmox", Text: "Proxmox VE"}, {Value: "kvm", Text: "KVM host (libvirt)"}, {Value: "nutanix", Text: "Nutanix AHV (Prism Central)"}, {Value: "hypercore", Text: "Scale Computing HyperCore"}}, "proxmox", func(string) { r.kvmSync(); s.relayout() })
	r.kvPlat.Height, r.kvPlat.FixedW = 28, 220
	r.kvHost = vmField("Proxmox node, for example pve1.example.com", 253)
	r.kvHost.OnChange = sync
	r.kvUser = vmField("Account, for example root (or one with sudo)", 64)
	r.kvUser.OnChange = sync
	r.kvPass = vmField("Password", 256)
	r.kvPass.Password = true
	r.kvPass.OnEnter = func() { s.readKVM(false) }
	r.kvRead = ui.PrimaryButton("Read", func() { s.readKVM(false) })
	r.kvShare = vmField(`Export share HyperCore writes to, for example \\nas01\exports`, 260)
	r.kvShareU = vmField(`Share account, for example EXAMPLE\svc-export`, 128)
	r.kvShareP = vmField("Share password", 256)
	r.kvShareP.Password = true
	r.kvShareRow = vmRow(grow(r.kvShare), grow(r.kvShareU), grow(r.kvShareP))
	r.kvShareRow.Hidden = true
	r.kvStatus = vmHelp("")
	r.kvTrustTitle = vmText("", 12.5, ui.WeightBold, ui.ToneBad)
	r.kvTrustTitle.Wrap = true
	r.kvTrustText = vmHelp("")
	r.kvTrustPrint = vmText("", 12, ui.WeightNormal, ui.ToneText)
	r.kvTrustPrint.Wrap = true
	r.kvTrustBtn = ui.SecondaryButton("Trust it and read", "", func() { s.readKVM(true) })
	r.kvTrust = ui.VBox(6, r.kvTrustTitle, r.kvTrustText, r.kvTrustPrint, vmRow(r.kvTrustBtn, ui.Spacer()))
	r.kvTrust.StyleFn = r.cert.StyleFn
	r.kvTrust.Hidden = true
	r.kv = vmReadSection(r.kvTitle,
		vmHelp("Proxmox VE and KVM hosts are read over SSH with their own tools (pvesh, virsh); Nutanix Prism Central and HyperCore over their APIs. VMs on all four are copied without an agent: HyperCore exports them to an SMB share you give below. The account is kept in memory until you close the tab or the application, and never saved. Nothing is changed by reading."),
		vmRow(r.kvPlat, grow(r.kvHost)), vmRow(grow(r.kvUser), grow(r.kvPass), r.kvRead), r.kvShareRow, r.kvTrust, r.kvStatus)

	r.out = vmField(`C:\Reports`, 260)
	r.out.MaxW = 646
	r.out.OnEnter = func() { r.saveRoot() }
	r.out.OnChange = func(string) {
		if s.ctx != nil && s.ctx.UI != nil && s.ctx.UI.Focus() != ui.Widget(r.out) {
			r.saveRoot() // filled by Browse
		}
	}
	browse := PathBrowse(s.api, func(fn func()) { s.onUI(fn) }, r.out, nil, PathPick{Title: "Choose the folder for everything this application writes. Each server's discovery read gets a folder inside it.", Start: func() string { return r.outShown }})
	r.outStatus = vmHelp("")
	r.tidyText = vmText("", 12, ui.WeightNormal, ui.ToneText)
	r.tidyText.ColorFn = func(x *ui.Ctx) ui.Color {
		if r.tidyFound {
			return x.Theme.Themed(ui.Hex("#8a5a00"), ui.TwinText)
		}
		return x.Theme.Muted
	}
	r.tidyText.Wrap, r.tidyText.Shrink = true, true
	r.tidyBtn = ui.SecondaryButton("Move earlier output here…", "", func() {
		if s.OpenTidy != nil {
			s.OpenTidy()
			return
		}
		s.openOutputTidy()
	})
	r.tidyRow = vmRow(grow(r.tidyText), r.tidyBtn)
	save := vmReadSection(vmText("Save discovery reports in", 13, ui.WeightBold, ui.ToneText),
		vmHelp("The one folder for everything this application writes: each server's discovery read in a folder of its own (such as VMware_vc01, with its readiness and discovery reports), migration and verification reports, support bundles and the packages read in Servers. It is also in Help > Settings."),
		vmRow(grow(r.out), browse), r.outStatus, r.tidyRow)

	r.box = ui.VBox(8, &readPair{r: r}, save)
	r.box.Style.Padding.Top = 8
	r.setTidy(-1, "")
	r.kvmSync()
	return r
}

// setKind is the panels' data-kind: one section, or all three offered.
func (r *vmReadUI) setKind(kind string) {
	r.kind = kind
	r.vc.Hidden = kind != "" && kind != "vsphere"
	r.hv.Hidden = kind != "" && kind != "hyperv"
	r.kv.Hidden = kind != "" && kind != "kvm"
	if kind == "hyperv" {
		r.hvTitle.Text = "Read a Hyper-V host"
	} else {
		r.hvTitle.Text = "Or read a Hyper-V host"
	}
	if kind == "kvm" {
		r.kvTitle.Text = "Read Proxmox VE, KVM, Nutanix or HyperCore"
	} else {
		r.kvTitle.Text = "Or read Proxmox VE, KVM, Nutanix or HyperCore"
	}
}

// kvmSync is vmKvmSync.
func (r *vmReadUI) kvmSync() {
	p := r.kvPlat.Value
	ssh := p == "proxmox" || p == "kvm"
	r.kvHost.Placeholder = map[string]string{"nutanix": "Prism Central, for example pc.example.com", "hypercore": "HyperCore cluster, for example hc3.example.com", "kvm": "KVM host, for example kvm01.example.com"}[p]
	if r.kvHost.Placeholder == "" {
		r.kvHost.Placeholder = "Proxmox node, for example pve1.example.com"
	}
	r.kvUser.Placeholder = "Account, for example admin"
	if ssh {
		r.kvUser.Placeholder = "Account, for example root (or one with sudo)"
	}
	r.kvShareRow.Hidden = p != "hypercore"
}

func (r *vmReadUI) setRoot(root string) {
	if r.outShown == "" || r.out.Value == r.outShown {
		r.out.SetValue(root)
	}
	r.outShown = root
}

func (r *vmReadUI) setTidy(n int, places string) {
	r.tidyBtn.Disabled, r.tidyBtn.Tooltip = n <= 0, ""
	switch {
	case n < 0:
		r.tidyText.Text = "Looking for earlier output…"
	case n == 0:
		r.tidyText.Text, r.tidyBtn.Tooltip = "No earlier output outside this folder.", "Nothing to move."
	default:
		r.tidyText.Text = fmt.Sprintf("%d earlier item%s this application wrote %s.", n, plural1(n), places)
	}
	r.tidyFound = n > 0
}

// tidyFailed says that earlier output could not be looked for, unless an
// earlier look already answered.
func (r *vmReadUI) tidyFailed() {
	if r.tidyText.Text == "Looking for earlier output…" {
		r.tidyText.Text = "Could not look for earlier output."
	}
}

// readPair is .vm-read-pair: the three read sections under each other, or
// in two columns in a window at least 1600 px wide while all are offered.
type readPair struct {
	ui.Node
	r *vmReadUI
}

func (p *readPair) place(x *ui.Ctx, r ui.Rect, lay bool) float64 {
	p.Children = p.Children[:0]
	for _, s := range []*ui.Box{p.r.vc, p.r.hv, p.r.kv} {
		if !s.Hidden {
			p.Children = append(p.Children, s)
		}
	}
	cols, w := 1, r.W
	if x.ViewW() >= 1600 && p.r.kind == "" {
		cols, w = 2, (r.W-12)/2
	}
	y, row := r.Y, 0.0
	for i, s := range p.Children {
		if c := i % cols; c == 0 && i > 0 {
			y, row = y+row+8, 0
		}
		h := ui.MeasureOf(x, s, ui.Size{W: w, H: math.Inf(1)}).H
		if lay {
			s.Layout(x, ui.Rect{X: r.X + float64(i%cols)*(w+12), Y: y, W: w, H: h})
		}
		row = math.Max(row, h)
	}
	return y + row - r.Y
}

func (p *readPair) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: p.place(x, ui.Rect{W: avail.W}, false)}
}
func (p *readPair) Layout(x *ui.Ctx, r ui.Rect)   { p.Bounds = r; p.place(x, r, true) }
func (p *readPair) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &p.Node) }
func (p *readPair) Event(*ui.Ctx, *ui.Event) bool { return false }

// saveRoot is outputRootSave.
func (r *vmReadUI) saveRoot() {
	v := strings.TrimSpace(r.out.Value)
	if v == "" || v == r.outShown {
		return
	}
	r.outStatus.Tone = ui.ToneMuted
	discSay(r.outStatus, "Checking the folder…")
	s := r.s
	s.postRaw("/api/output-root", map[string]any{"outputRoot": v}, func(err error, d jv) {
		if err != nil {
			r.outStatus.Tone = ui.ToneBad
			discSay(r.outStatus, err.Error())
			return
		}
		root := d.s("outputRoot")
		if root == "" {
			root = v
		}
		r.outShown = root
		r.out.SetValue(root)
		s.outRoot = root
		r.outStatus.Tone = ui.ToneMuted
		if d.s("warning") != "" {
			discSay(r.outStatus, "Everything will be saved in "+root+", but the choice could not be saved for next time.")
		} else {
			discSay(r.outStatus, "Saved. New output goes to "+root+".")
		}
		go s.loadTidy()
	})
}

// sync is syncVmButtons for the read sections.
func (r *vmReadUI) sync() {
	s := r.s
	v := s.st
	running := v.b("running")
	busy := s.busy || running
	for _, f := range []*ui.TextField{r.vcServer, r.vcUser, r.vcPass, r.hvHost, r.hvUser, r.hvPass, r.kvHost, r.kvUser, r.kvPass, r.kvShare, r.kvShareU, r.kvShareP} {
		f.Disabled = running
	}
	r.kvPlat.Disabled = running
	r.hvSign.cur.Disabled, r.hvSign.oth.Disabled = running, running
	r.vcRead.Disabled = busy || strings.TrimSpace(r.vcServer.Value) == "" || strings.TrimSpace(r.vcUser.Value) == ""
	r.hvRead.Disabled = busy
	r.kvRead.Disabled = busy || strings.TrimSpace(r.kvHost.Value) == "" || strings.TrimSpace(r.kvUser.Value) == ""
	r.kvTrustBtn.Disabled = busy
	r.vcOpen.Disabled = busy
	r.certTrust.Disabled = busy
	r.vcForget.Hidden = v.s("server") == "" && v.o("summary") == nil
	plan := vmConnPlanBusy(v, v.s("server"))
	r.vcForget.Disabled = busy || plan != ""
	r.vcForget.Tooltip = "Close the connection shown and forget the trust in its certificate. Other tabs stay open."
	if plan != "" {
		r.vcForget.Tooltip = plan
	}
	// Remember: on in Help > Settings shows ticked and fixed.
	on := v.o("remember").b("enabled")
	if on {
		r.vcRemember.Checked = true
	} else if r.vcRemember.Disabled {
		r.vcRemember.Checked = false
	}
	r.vcRemember.Disabled = on
	r.vcPass.Placeholder = "Password"
	if s.rememberedFor(strings.TrimSpace(r.vcServer.Value), strings.TrimSpace(r.vcUser.Value)) {
		r.vcPass.Placeholder = "Password (remembered)"
	}
	// The certificate to trust (renderVmCertificate).
	c := v.o("certificate")
	r.cert.Hidden = c == nil || running
	if c != nil {
		if c.b("mismatch") {
			r.certTitle.Text = "The certificate changed since it was trusted. Do not continue unless you expected this."
		} else {
			r.certTitle.Text = "Windows does not trust this server's certificate."
		}
		discSay(r.certReason, c.s("reason"))
		r.certFacts.Children = nil
		for _, kv := range [][2]string{{"Issued to", c.s("subject")}, {"Issued by", c.s("issuer")}, {"Expires", c.s("notAfter")}, {"SHA-256", c.s("thumbprint")}} {
			r.certFacts.Children = append(r.certFacts.Children, vmKv([]vmKV{kvs(kv[0], kv[1])}))
		}
	}
}

// rememberedFor is vmRememberedFor: a saved sign-in for server and user.
func (s *VmPlatforms) rememberedFor(server, user string) bool {
	r := s.st.o("remember")
	if !r.b("enabled") || server == "" || user == "" {
		return false
	}
	for _, e := range r.a("entries") {
		if e.s("kind") == "" && strings.EqualFold(e.s("server"), server) && strings.EqualFold(e.s("user"), user) {
			return true
		}
	}
	return false
}

// connectVmware is connectVmware.
func (s *VmPlatforms) connectVmware(thumbprint string) {
	r := s.read
	if s.busy || s.running() {
		return
	}
	server, user, pass := strings.TrimSpace(r.vcServer.Value), strings.TrimSpace(r.vcUser.Value), r.vcPass.Value
	bad := func(t string, f *ui.TextField) {
		r.vcStatus.Tone = ui.ToneBad
		discSay(r.vcStatus, t)
		if s.ctx != nil {
			s.ctx.Focus(f)
		}
		s.relayout()
	}
	if server == "" {
		bad("Type the vCenter or ESXi host name.", r.vcServer)
		return
	}
	if user == "" {
		bad("Type a user name, for example readonly@vsphere.local or root.", r.vcUser)
		return
	}
	v := s.st
	held := false
	for _, c := range v.a("connections") {
		if c.s("kind") == "vsphere" && c.b("signedIn") && strings.EqualFold(c.s("account"), user) && vmHostKey(c.s("server")) == vmHostKey(server) {
			held = true
		}
	}
	if !held && len(v.a("connections")) == 0 && strings.EqualFold(v.s("account"), user) && strings.EqualFold(v.s("server"), server) {
		held = true
	}
	if pass == "" && !held && !s.rememberedFor(server, user) {
		bad("Type the password for "+user+".", r.vcPass)
		return
	}
	body := map[string]any{"server": server, "user": user, "password": pass}
	if thumbprint != "" {
		body["thumbprint"] = thumbprint
	}
	if r.vcRemember.Checked && !r.vcRemember.Disabled {
		body["remember"] = true
	}
	s.postTo("/api/vmware/connect", body, r.vcStatus, func(err error, _ jv) {
		if err == nil {
			r.vcPass.SetValue("")
			s.markRunning("connect", "connecting", "Connecting to "+server+" as "+user+".")
		}
	})
}

// readHyperV is readHyperV.
func (s *VmPlatforms) readHyperV() {
	r := s.read
	if s.busy || s.running() {
		return
	}
	host, user, pass := strings.TrimSpace(r.hvHost.Value), strings.TrimSpace(r.hvUser.Value), r.hvPass.Value
	if user != "" && pass == "" {
		r.hvStatus.Tone = ui.ToneBad
		discSay(r.hvStatus, "Type the password for "+user+", or choose your current sign-in.")
		if s.ctx != nil {
			s.ctx.Focus(r.hvPass)
		}
		s.relayout()
		return
	}
	label := host
	if label == "" {
		label = "this computer"
	}
	s.postTo("/api/vmware/hyperv", map[string]any{"host": host, "user": user, "password": pass, "onlyThisHost": !r.hvAll.Checked}, r.hvStatus, func(err error, _ jv) {
		if err == nil {
			r.hvPass.SetValue("")
			s.markRunning("hyperv", "connecting", "Reading Hyper-V host "+label+".")
		}
	})
}

// readKVM is readKVM: an SSH host key or certificate seen for the first
// time is shown to trust first.
func (s *VmPlatforms) readKVM(trust bool) {
	r := s.read
	if s.busy || s.running() {
		return
	}
	body := map[string]any{"platform": r.kvPlat.Value, "host": strings.TrimSpace(r.kvHost.Value), "user": strings.TrimSpace(r.kvUser.Value), "password": r.kvPass.Value}
	if r.kvPlat.Value == "hypercore" && strings.TrimSpace(r.kvShare.Value) != "" {
		body["exportShare"], body["exportUser"], body["exportPassword"] = strings.TrimSpace(r.kvShare.Value), strings.TrimSpace(r.kvShareU.Value), r.kvShareP.Value
	}
	host := body["host"].(string)
	if trust && s.kvmPending["host"] == host {
		if k := s.kvmPending["hostKey"]; k != "" {
			body["hostKey"] = k
		}
		if t := s.kvmPending["thumbprint"]; t != "" {
			body["thumbprint"] = t
		}
	}
	if host == "" || body["user"] == "" {
		r.kvStatus.Tone = ui.ToneBad
		discSay(r.kvStatus, "Type the host and the account.")
		s.relayout()
		return
	}
	r.kvTrust.Hidden = true
	label := ""
	for _, o := range r.kvPlat.Options {
		if o.Value == r.kvPlat.Value {
			label = o.Text
		}
	}
	s.postTo("/api/vmware/kvmsource", body, r.kvStatus, func(err error, d jv) {
		if err != nil && (d.s("hostKey") != "" || d.o("certificate") != nil) {
			s.kvmPending = map[string]string{"host": host, "hostKey": d.s("hostKey"), "thumbprint": d.o("certificate").s("thumbprint")}
			switch {
			case d.s("hostKey") != "" && d.b("changed"):
				r.kvTrustTitle.Text = "The SSH host key of " + host + " changed"
			case d.s("hostKey") != "":
				r.kvTrustTitle.Text = "Trust the SSH host key of " + host + "?"
			default:
				r.kvTrustTitle.Text = "Trust the certificate of " + host + "?"
			}
			t := "Compare this SHA-256 thumbprint with the certificate the platform shows before trusting it."
			if d.s("hostKey") != "" {
				t = "Compare this fingerprint with the one the host shows (ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub on its console) before trusting it."
			}
			if d.b("changed") {
				t += " A changed key can mean the host was rebuilt, or that something is in the way."
			}
			discSay(r.kvTrustText, t)
			r.kvTrustPrint.Text = d.s("hostKey")
			if r.kvTrustPrint.Text == "" {
				r.kvTrustPrint.Text = d.o("certificate").s("thumbprint")
			}
			r.kvTrust.Hidden = false
			discSay(r.kvStatus, "")
			return
		}
		if err == nil {
			r.kvPass.SetValue("")
			r.kvShareP.SetValue("")
			s.kvmPending = map[string]string{}
			s.markRunning("kvmread", "connecting", "Reading "+label+" at "+host+".")
		}
	})
}

// vmHelp is .migrate-help in this tool: the page's help text, sized with
// the window, and hidden while empty.
func vmHelp(s string) *ui.Label {
	l := discHelp(s)
	l.FzMin = 10.5
	l.Size = 12
	l.Hidden = s == ""
	return l
}

func (t *vmConnTabs) TakesOtherButtons() bool { return true }
