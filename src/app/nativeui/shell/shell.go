// Package shell is the native main window's frame: the 40 px top bar, the
// left bar of the current area, the content area and the 24 px status bar,
// drawn to the Stage design (rule 323, docs/design/stage-design-standards.md)
// with the sizes the web window measures at 1366x768 (docs/NATIVE_UI.md).
//
// The frame owns no data. The app fills it through State and the callbacks,
// from the same /api/ answers the page reads.
package shell

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// Area is one of the top bar's areas (the page's #globalTabs).
type Area string

const (
	AreaDiscovery Area = "discovery"
	AreaMigration Area = "migration"
	AreaReport    Area = "report"
)

// Areas lists the top bar's areas in the page's order and wording.
var Areas = []struct {
	ID    Area
	Label string
}{
	{AreaDiscovery, "Discovery"},
	{AreaMigration, "Build & Move"},
	{AreaReport, "Reports"},
}

// Tool is one left bar entry (the page's .tool-item).
type Tool struct {
	ID    string // data-tool
	Label string
	Icon  string // a uiIconPaths name
	// Primary draws the entry as the page's filled "+ New migration" button.
	Primary bool
	// Tip is the entry's tooltip (the page's .tool-item title, its
	// description), shown with the bar open or closed.
	Tip string
}

// ToolGroup is a titled run of tools (the page's .tool-group).
type ToolGroup struct {
	Title string
	Tools []Tool
}

// Rails holds each area's left bar groups, as the page's #discoveryNav and
// #migrationNav show them. Reports has no left bar.
var Rails = map[Area][]ToolGroup{
	AreaDiscovery: {
		{Title: "Servers", Tools: []Tool{
			{ID: "server", Label: "Servers", Icon: "document", Tip: "Inventory and configuration of this server or other Windows servers, one, several or all at once: HTML, Word and a restore package."},
			{ID: "directory", Label: "Directory and Exchange", Icon: "directory", Tip: "Read Active Directory, Exchange Server and Exchange Online: domain controllers, replication, policies, mailboxes and licenses."},
		}},
		{Title: "Hosts", Tools: []Tool{
			{ID: "environment", Label: "Virtualization Platforms", Icon: "discover", Tip: "Read VMware, Hyper-V, Scale HyperCore, Proxmox VE, KVM and Nutanix inventories."},
			{ID: "hosts", Label: "Discovered systems", Icon: "archive", Tip: "Every host, cluster, server and domain server found so far, kept after it is removed."},
		}},
	},
	AreaMigration: {
		{Title: "Move", Tools: []Tool{
			{ID: "wizard", Label: "New migration", Icon: "wizard", Primary: true, Tip: "Pick what you are moving, where it goes and when, on one set of screens. Start it and watch it here, or follow the steps for any other way."},
			{ID: "servers", Label: "Jobs", Icon: "servers", Tip: "Every migration and replication job, grouped by plan, with live status. Replicate servers and Move VMs open from a job row or from New migration. Test and cut over a plan wave by wave."},
		}},
		{Title: "Build", Tools: []Tool{
			{ID: "hvbuild", Label: "Build Hyper-V hosts", Icon: "build", Tip: "Build a standalone Windows host, create a failover cluster or add a node to one."},
			{ID: "dcmove", Label: "Domain controllers", Icon: "domain", Tip: "Replace a DC (promote a new one, move the FSMO roles, demote the old one), add a DC to a domain, or create a new forest, with checks before every change."},
			{ID: "convert", Label: "Convert disk images", Icon: "convert", Tip: "VMDK, VHD(X), qcow2, raw: convert, fix up drivers, send to a host, P2V."},
		}},
	},
}

// State is what the frame shows. The app changes it and calls Invalidate.
type State struct {
	Area Area
	// Tool is the selected left bar entry per area.
	Tool map[Area]string
	// ThemeSet is Settings' Appearance choice: "light", "dark" or "" when
	// the window follows Windows (the theme button's tooltip says so).
	ThemeSet string
	// RailOpen shows the left bar with labels (220 px) instead of icons (44 px).
	RailOpen bool
	// RailWidth is how wide the open left bar was dragged; 0 is 220 px.
	RailWidth float64
	// Badges are the short states after a tool's name in the open left bar
	// (1 failed, 2 copying, Running), by tool ID.
	Badges map[string][]string
	// Fixes is the top bar's "N fix(es)" count; 0 hides the pill.
	Fixes int
	// Role is the role chip's text ("HV01 · Admin console"); RoleTitle is
	// its tooltip and RoleTone its look: send, receive, both, console, idle
	// or warn (syncRoleChipTone).
	Role      string
	RoleTitle string
	RoleTone  string
	// Connected, Activity and Computer fill the status bar's left side.
	Connected bool
	Activity  string
	Attention bool
	Computer  string
	Agents    string
	// NotAdmin says the application runs without administrator rights: the
	// status bar says so and offers Restart as administrator.
	NotAdmin bool
	// Consoles is how many VM consoles are open behind the window; 0 hides
	// the button.
	Consoles int
	// Bell is the bell's problem count, BellBad when a channel fails and
	// not only warns, and BellTip its tooltip.
	Bell    int
	BellBad bool
	BellTip string
	Dark    bool
}

// Callbacks are what the frame's controls do.
type Callbacks struct {
	SelectArea func(Area)
	// TabOrder is the order the area tabs were put in (nil: Areas'), and
	// MoveTabs makes them movable: it makes the strip's mover.
	TabOrder   func() []string
	MoveTabs   func(ids func() []string, rects func() []ui.Rect) *ui.TabMover
	SelectTool func(Area, string)
	ToggleRail func()
	// SetRail opens or closes the left bar; w is its new width, 0 to keep it.
	SetRail      func(open bool, w float64)
	OpenSearch   func()
	OpenFixes    func()
	OpenRole     func()
	OpenSettings func()
	OpenActivity func()
	OpenAlerts   func()
	ToggleTheme  func()
	Elevate      func()
	OpenConsoles func()
	// OpenShortcuts shows the keyboard shortcuts.
	OpenShortcuts func()
}

// Frame is the main window's root widget.
type Frame struct {
	ui.Node
	State   *State
	Do      Callbacks
	Content ui.Widget

	top    *topBar
	rail   *railBar
	grip   *railGrip
	status *statusBar
	enter  *ui.Enter
	body   *ui.Scroll
	net    *ui.NetNow
	banner ui.Widget
	// notice is the strip over the migration tools (SetNotice).
	notice ui.Widget
}

// SetBanner puts the update bar (#updateBanner) above the top bar: while
// it shows, it takes its own height and 6 px under it, and everything
// below moves down, as the page's bar does.
func (f *Frame) SetBanner(b ui.Widget) {
	if f.banner != nil {
		for i, c := range f.Children {
			if c == f.banner {
				f.Children = append(f.Children[:i], f.Children[i+1:]...)
				break
			}
		}
	}
	f.banner = b
	if b != nil {
		f.Children = append(f.Children, b)
	}
}

// SetNotice puts a strip over the migration tools (#pgBanner); it takes
// room only while it is visible.
func (f *Frame) SetNotice(n ui.Widget) {
	f.notice = n
	f.Children = append(f.Children, n)
}

// noticeH is the room the strip over the migration tools takes now.
func (f *Frame) noticeH(x *ui.Ctx, w float64) float64 {
	if f.notice == nil || f.State.Area != AreaMigration || !ui.Visible(f.notice) {
		return 0
	}
	return ui.MeasureOf(x, f.notice, ui.Size{W: w - 16, H: 1e6}).H + 8
}

// bannerH is the room the update bar takes now.
func (f *Frame) bannerH(x *ui.Ctx, w float64) float64 {
	if f.banner == nil || !ui.Visible(f.banner) {
		return 0
	}
	return ui.MeasureOf(x, f.banner, ui.Size{W: w, H: 1e6}).H + 6
}

// SpotRect is where a top bar control is now ("settings", "role",
// "fixes", "search", "tab-<area>"), for a menu that opens under it.
func (f *Frame) SpotRect(id string) (ui.Rect, bool) {
	if f.top == nil {
		return ui.Rect{}, false
	}
	for _, c := range f.top.Children {
		if s, ok := c.(*spot); ok && s.ID == id {
			return s.Bounds, true
		}
	}
	return ui.Rect{}, false
}

// contentEntered fades the content in after a tab or tool switch (rule 356).
func (f *Frame) contentEntered(x *ui.Ctx) {
	if f.enter != nil {
		f.enter.Show(x)
	}
}

// SetContent replaces the screen inside the frame and fades it in (rule 356).
func (f *Frame) SetContent(x *ui.Ctx, content ui.Widget) {
	f.Content = content
	if f.enter == nil {
		f.enter = ui.NewEnter(content)
		f.body = newBody(f.enter)
		f.Children = append(f.Children, f.body)
		return
	}
	f.body.Offset = 0
	f.enter.SetChild(x, content)
}

// Body is the area the screens show in; nil before the first one.
func (f *Frame) Body() ui.Widget {
	if f.body == nil {
		return nil
	}
	return f.body
}

// SetNet puts the Network now widget in the status bar, right-aligned
// before the theme switch, 7 px from it (.status-end gap).
func (f *Frame) SetNet(n *ui.NetNow) {
	f.net = n
	if n != nil {
		n.Bar = true
	}
}

func newBody(content ui.Widget) *ui.Scroll {
	s := ui.NewScroll(content)
	s.MinH = ui.MinScreenH
	return s
}

func New(st *State, do Callbacks, content ui.Widget) *Frame {
	f := &Frame{State: st, Do: do, Content: content}
	f.top = &topBar{f: f}
	f.rail = &railBar{f: f}
	f.status = &statusBar{f: f}
	f.grip = newRailGrip(f)
	f.Children = []ui.Widget{f.top, f.rail, f.status}
	if content != nil {
		f.enter = ui.NewEnter(content)
		f.body = newBody(f.enter)
		f.Children = append(f.Children, f.body)
	}
	f.Children = append(f.Children, f.grip) // over the screens' margin
	return f
}

// Sizes the page measures (docs/NATIVE_UI.md).
const (
	TopBarHeight    = 40
	StatusBarHeight = 24
	RailClosedWidth = 44
	RailOpenWidth   = 220
)

func (f *Frame) railWidth() float64 {
	if len(Rails[f.State.Area]) == 0 {
		return 0
	}
	if f.State.RailOpen {
		w := f.State.RailWidth
		if w == 0 {
			w = RailOpenWidth
		}
		if f.Bounds.W > 0 {
			w = math.Min(w, f.Bounds.W*.45) // max-width: 45vw
		}
		return w
	}
	if f.Bounds.W > 0 && f.Bounds.W <= 900 {
		return 40
	}
	return RailClosedWidth
}

// RailW is sdRailWidth: the widths the open left bar can have.
func RailW(w float64) float64 { return math.Max(160, math.Min(360, math.Round(w))) }

func (f *Frame) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (f *Frame) Layout(x *ui.Ctx, r ui.Rect) {
	f.Bounds = r
	bh := f.bannerH(x, r.W)
	if x.UI != nil {
		x.UI.TopInset = bh
	}
	if bh > 0 {
		f.banner.Layout(x, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: bh - 6})
		r.Y += bh
		r.H -= bh
	}
	f.top.Layout(x, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: TopBarHeight})
	f.status.Layout(x, ui.Rect{X: r.X, Y: r.Bottom() - StatusBarHeight, W: r.W, H: StatusBarHeight})
	rw := f.railWidth()
	mid := ui.Rect{X: r.X, Y: r.Y + TopBarHeight, W: r.W, H: r.H - TopBarHeight - StatusBarHeight}
	f.rail.Hidden = rw == 0
	f.rail.Layout(x, ui.Rect{X: mid.X, Y: mid.Y, W: rw, H: mid.H})
	f.grip.Hidden = rw == 0
	grip := 3.0
	if f.State.RailOpen {
		grip = 8
	}
	f.grip.Layout(x, ui.Rect{X: mid.X + rw, Y: mid.Y, W: grip, H: mid.H})
	if rw > 0 {
		rw += grip - 3 // the screens' own margin holds the closed bar's 3 px
	}
	nh := f.noticeH(x, mid.W-rw)
	if f.notice != nil {
		// Without room it lays out empty, so nothing of it takes a click.
		h := nh - 8
		if nh == 0 {
			h = 0
		}
		f.notice.Layout(x, ui.Rect{X: mid.X + rw + 8, Y: mid.Y + 8, W: mid.W - rw - 16, H: h})
	}
	if f.enter != nil {
		f.body.Layout(x, ui.Rect{X: mid.X + rw, Y: mid.Y + nh, W: mid.W - rw, H: mid.H - nh})
	}
}

func (f *Frame) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRect(f.Bounds, x.Theme.BgToken)
	for _, ch := range f.Children {
		if !ui.Visible(ch) || ch == f.notice && f.State.Area != AreaMigration {
			continue
		}
		cx := x
		if ch == f.banner || ch == f.notice || ch == ui.Widget(f.body) && !stageLook(f.Content) {
			cx = x.Classic()
		}
		ch.Paint(cx, c)
	}
}

// stageLook reports a screen the page draws in the Stage tokens (Jobs).
func stageLook(w ui.Widget) bool {
	s, ok := w.(interface{ StageLook() bool })
	return ok && s.StageLook()
}

func (f *Frame) Event(*ui.Ctx, *ui.Event) bool { return false }
