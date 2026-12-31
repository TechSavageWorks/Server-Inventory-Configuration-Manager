package screens

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Settings is Help > Settings (#settingsDialog, openSettings): a 900 px
// window with the categories down the left (.set-nav) and the chosen
// category's panel beside them (.set-pane), each panel saving through the
// same /api/ routes the page posts to.
type Settings struct {
	api  API
	post func(func())
	x    *ui.Ctx
	o    SettingsOpts

	win    *setWin
	ov     *ui.Overlay
	tab    string
	state  *SetState
	stop   chan struct{}
	closed bool

	panels map[string]*setPanel

	// General.
	gen       map[string]*ui.Select
	genHint   map[string]*ui.Label
	genStatus *setStatus
	// Storage & Output.
	outRoot   *ui.TextField
	outStatus *setStatus
	outBusy   bool
	outShown  string
	tidyText  *ui.Label
	tidyBtn   *ui.Button
	tidy      *outTidyView
	tidyFound bool
	// The other panels (settings_panels.go).
	pg   *pgPanel
	pt   *ptPanel
	vc   *vcPanel
	vddk *vddkPanel
	auto *autoPanel
	upd  *updPage
}

// SettingsOpts are what the window does outside itself.
type SettingsOpts struct {
	// Applied runs after General saved, with the settings now in force, so
	// the native window follows them (confirmations, animations, theme).
	Applied func(SetUI)
	// OpenAlerts opens Alerts (Open Alerts… at the foot of the list).
	OpenAlerts func()
	// StrictChanged runs after Stricter security was turned on or off, so
	// the targets are asked at once what they need now (rule 381).
	StrictChanged func()
	// Updates is the app's updater, for the Updates category.
	Updates *Updater
}

// SetUI is the state's ui (uiSettings).
type SetUI struct {
	ConfirmStyle string `json:"confirmStyle"`
	TimeFormat   string `json:"timeFormat,omitempty"`
	Theme        string `json:"theme"`
	NoRoleDetect bool   `json:"noRoleDetect,omitempty"`
	Motion       string `json:"motion,omitempty"`
	// StrictSecurity turns on the protections that need extra setup
	// (rule 372); off unless chosen.
	StrictSecurity bool `json:"strictSecurity,omitempty"`
	// Window is "" (this window) or "browser", the earlier interface.
	Window string `json:"window,omitempty"`
}

// SetState is the part of GET /api/state the window reads.
type SetState struct {
	Running           bool      `json:"running"`
	DefaultOutputRoot string    `json:"defaultOutputRoot"`
	UI                SetUI     `json:"ui"`
	Production        *PgView   `json:"production"`
	RecoveryPoints    *PtPolicy `json:"recoveryPoints"`
	VMware            struct {
		PlanCopy Truthy `json:"planCopy"` // the plans copying now
	} `json:"vmware"`
	Update     *UpdateState `json:"update"`
	MotionHost struct {
		Low    bool   `json:"low"`
		Reason string `json:"reason"`
	} `json:"motionHost"`
}

// setHint is setHintFor: Automatic animations also say whether they run
// here now, and why not.
func setHint(key, value string) string {
	t := setHints[key][value]
	if key == "motion" && value == "" {
		if why := motionWhyOff(); why != "" {
			t += " Off here now: " + why
		} else {
			t += " On here now."
		}
	}
	return t
}

// motionWhyOff is uiMoWhyOff: why Automatic leaves animations off here.
func motionWhyOff() string {
	if ui.Motion.HostReason != "" {
		return ui.Motion.HostReason
	}
	return ui.Motion.Slow
}

// setTabs are the categories in the page's order, with their icons.
var setTabs = []struct{ id, label, icon, title, desc string }{
	{"general", "General", "setGeneral", "General", "Confirmation prompts, time display, theme appearance, animations, automatic role detection, and stricter security."},
	{"storage", "Storage & Output", "setStorage", "Storage & Output", "Choose where discovery reads, reports, support bundles, and local inventory packages are saved."},
	{"production", "Copy Protection & Bandwidth", "setBandwidth", "Copy Protection & Bandwidth", "Free-space safety floors, concurrent copy caps, and scheduled network throughput limits."},
	{"recovery", "Recovery Points", "setRecovery", "Recovery Points", "Point-in-time block retention on copies and pre-start Hyper-V VM safety checkpoints."},
	{"security", "Sign-ins & Security", "setSecurity", "Sign-ins & Security", "Encrypted per-user sign-in storage (Windows DPAPI) for unattended plans and fix-ups."},
	{"vddk", "VMware VDDK", "setVddk", "VMware VDDK", "Direct ESXi changed-block streaming (NBDSSL, port 902) for faster copies of running VMware VMs."},
	{"automation", "Automation", "setAutomation", "Automation", "Local and network HTTPS REST API listener, API keys, and the MigrationManager PowerShell module."},
	{"updates", "Updates", "setUpdates", "Updates", "See what's new, download and install new versions when you choose."},
}

// setHints are the page's setHints: one line under each General choice.
var setHints = map[string]map[string]string{
	"confirmStyle": {
		"tick":   `An "I understand" box beside the button says what will happen. Tick it, then press the button.`,
		"prompt": "Pressing the button opens a dialog that says what will happen, with Continue and Cancel.",
		"typed":  "Type the VM, server, plan or job name, or the number of servers.",
		"none":   "Actions run as soon as you press their button. Only for a test lab.",
	},
	"timeFormat": {
		"12": "Every time in lists, details, logs and reports, in this computer's time zone.",
		"24": "The same times on a 24-hour clock.",
	},
	"theme": {
		"":      "Light or dark, as Windows is set. It changes when Windows does.",
		"light": "Dark text on light backgrounds.",
		"dark":  "Light text on dark backgrounds, easier on the eyes in a dark room.",
	},
	"roleDetect": {
		"on":  "Reads over PowerShell remoting, once a day per VM, which roles Windows runs (SQL Server, domain controller, DNS, DHCP, IIS, file and print sharing and more), so badges show what is real. Read only.",
		"off": "Roles are read only by Detect roles again and the SQL Server and DC checks.",
	},
	"strictSecurity": {
		"off": "Pairings work on every console you use, and nothing has to be set up again.",
		"on":  "Only one console per agent, a separate key for each target server, and scheduled tasks picked one by one from a protected package. Existing targets and second consoles must be set up again.",
	},
	"motion": {
		"":    "Drawers, windows and tabs open with a short, gentle animation, except on slower computers and over Remote Desktop.",
		"on":  "Always animate, also over Remote Desktop and on slower computers.",
		"off": "Everything opens at once, without animation.",
	},
	"window": {
		"":        "The application opens in this Windows window. No browser is needed.",
		"browser": "The application opens in a browser window, as earlier versions did, the next time you start it. Nothing else changes, and you can change it back there.",
	},
}

var setGeneralRows = []struct {
	key, name string
	opts      []ui.Option
}{
	{"confirmStyle", "Before an action changes a server, VM, plan or job", []ui.Option{{Value: "tick", Text: "Tick a box (recommended)"}, {Value: "prompt", Text: "Ask in a dialog"}, {Value: "typed", Text: "Type the name"}, {Value: "none", Text: "Don't ask"}}},
	{"timeFormat", "Show times as", []ui.Option{{Value: "12", Text: "12-hour (11:45 PM)"}, {Value: "24", Text: "24-hour (23:45)"}}},
	{"theme", "Appearance", []ui.Option{{Value: "", Text: "Follow Windows"}, {Value: "light", Text: "Light"}, {Value: "dark", Text: "Dark"}}},
	{"motion", "Animations", []ui.Option{{Value: "", Text: "Automatic"}, {Value: "on", Text: "On"}, {Value: "off", Text: "Off"}}},
	{"roleDetect", "Find server roles", []ui.Option{{Value: "on", Text: "Automatically, inside running Windows VMs"}, {Value: "off", Text: "Only when I ask"}}},
	{"strictSecurity", "Stricter security", []ui.Option{{Value: "off", Text: "Off (recommended)"}, {Value: "on", Text: "On, with extra steps"}}},
	{"window", "Open the application in", []ui.Option{{Value: "", Text: "Windows app (recommended)"}, {Value: "browser", Text: "Browser window, as before"}}},
}

// OpenSettings opens the window on tab ("" is General), as openSettings
// does from Help > Settings, the production banner's Change and the
// update bar.
func OpenSettings(x *ui.Ctx, api API, post func(func()), tab string, o SettingsOpts) *Settings {
	if x == nil {
		return nil
	}
	if post == nil {
		post = func(f func()) { f() }
	}
	s := &Settings{api: api, post: post, x: x, o: o, panels: map[string]*setPanel{}, gen: map[string]*ui.Select{}, genHint: map[string]*ui.Label{}}
	s.build()
	if tab == "" || s.panels[tab] == nil {
		tab = "general"
	}
	s.show(tab)
	s.ov = &ui.Overlay{Widget: s.win, Modal: true, Motion: ui.MotionWindow, Dismiss: s.Close}
	s.ov.Place = func(x *ui.Ctx, win ui.Rect) ui.Rect {
		w := math.Min(900, win.W-32)
		h := s.win.Measure(x, ui.Size{W: w, H: win.H - 90}).H
		return ui.Rect{X: math.Round(win.X + (win.W-w)/2), Y: math.Round(win.Y + (win.H-h)/2), W: w, H: h}
	}
	x.UI.Open(s.ov)
	x.Focus(s.win.close)
	s.Start()
	return s
}

// Close closes the window; an output folder typed and not yet saved is
// saved first, as the field's change event does on the page.
func (s *Settings) Close() {
	if s.closed {
		return
	}
	s.saveOutRoot()
	s.closed = true
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
	}
	if s.upd != nil && s.o.Updates != nil {
		s.o.Updates.unwatch(s.upd)
	}
	if s.x != nil && s.x.UI != nil && s.ov != nil {
		s.x.UI.CloseOverlay(s.ov)
	}
}

// Tab is the category shown.
func (s *Settings) Tab() string { return s.tab }

// Show changes the category.
func (s *Settings) Show(tab string) {
	if s.panels[tab] != nil {
		s.saveOutRoot()
		s.show(tab)
		s.relayout()
	}
}

func (s *Settings) show(tab string) {
	s.tab = tab
	for id, p := range s.panels {
		p.Hidden = id != tab
	}
	s.win.pane.Offset = 0
}

func (s *Settings) relayout() {
	if s.x != nil && s.x.UI != nil {
		s.x.UI.Layout()
		s.x.Invalidate()
	}
}

// Start reads the state now and every 5 seconds while the window is open
// (the page renders the settings from every state poll).
func (s *Settings) Start() {
	if s.stop != nil {
		return
	}
	stop := make(chan struct{})
	s.stop = stop
	go func() {
		s.load()
		s.loadExtras()
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				s.load()
			}
		}
	}()
}

func (s *Settings) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var st SetState
	err := s.api.Get(ctx, "/api/state", &st)
	s.post(func() {
		if s.closed || err != nil {
			return
		}
		first := s.state == nil
		s.state = &st
		if st.MotionHost.Low {
			reason := st.MotionHost.Reason
			if reason == "" {
				reason = "This computer is slower."
			}
			ui.Motion.HostReason = reason
		}
		if first {
			s.fillGeneral()
			s.outShown = st.DefaultOutputRoot
			s.outRoot.SetValue(st.DefaultOutputRoot)
			s.pg.fill(st.Production.settings())
			s.pt.fill(st.RecoveryPoints)
		} else if !s.pg.dirty {
			s.pg.fill(st.Production.settings())
		}
		s.renderStorage()
		s.pg.renderHolds(st.Production)
		if st.Update != nil && s.o.Updates != nil {
			s.o.Updates.Set(st.Update, st.Running, bool(st.VMware.PlanCopy))
		}
		s.relayout()
	})
}

// loadExtras is openSettings' other reads: earlier output, remembered
// sign-ins, the automation listener and the VDDK folder.
func (s *Settings) loadExtras() {
	s.tidyLoad()
	s.vc.load()
	s.auto.load()
	s.vddk.load()
}

// get and postJSON run a request off the UI thread and come back on it.
func (s *Settings) get(path string, then func(raw json.RawMessage, err error)) {
	api := s.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out json.RawMessage
		err := api.Get(ctx, path, &out)
		s.post(func() {
			if !s.closed {
				then(out, err)
				s.relayout()
			}
		})
	}()
}

func (s *Settings) postJSON(path string, body any, then func(raw json.RawMessage, err error)) {
	api := s.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out json.RawMessage
		err := api.Post(ctx, path, body, &out)
		s.post(func() {
			if !s.closed {
				then(out, err)
				s.relayout()
			}
		})
	}()
}

func (s *Settings) build() {
	s.pg = newPgPanel(s)
	s.pt = newPtPanel(s)
	s.vc = newVcPanel(s)
	s.vddk = newVddkPanel(s)
	s.auto = newAutoPanel(s)
	if s.o.Updates != nil {
		s.upd = newUpdPage(s.o.Updates, s.Close)
	}
	bodies := map[string]ui.Widget{
		"general":    s.buildGeneral(),
		"storage":    s.buildStorage(),
		"production": s.pg.box,
		"recovery":   s.pt.box,
		"security":   s.vc.box,
		"vddk":       s.vddk.box,
		"automation": s.auto.box,
	}
	if s.upd != nil {
		bodies["updates"] = s.upd.box
	}
	var panels []ui.Widget
	var tabs []setNavItem
	for _, t := range setTabs {
		b := bodies[t.id]
		if b == nil {
			continue
		}
		p := newSetPanel(t.title, t.desc, b)
		s.panels[t.id] = p
		panels = append(panels, p)
		tabs = append(tabs, setNavItem{id: t.id, label: t.label, icon: t.icon})
	}
	s.win = newSetWin(s, tabs, panels)
}

// buildGeneral is #generalSettings: one row per choice (.set-row) and the
// status line under them.
func (s *Settings) buildGeneral() ui.Widget {
	var rows []ui.Widget
	peers := &[]*setRow{}
	for i, r := range setGeneralRows {
		key := r.key
		sel := setSelect(r.opts, s.genValue(key, nil), nil)
		sel.OnChange = func(v string) { s.saveGeneral(key, v) }
		hint := ui.Text("", 10.5, ui.WeightNormal, ui.ToneMuted)
		hint.Wrap, hint.LineHeight = true, 1.45
		hint.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#5b6b80"), ui.TwinText) }
		sel.Label = r.name
		s.gen[key], s.genHint[key] = sel, hint
		row := &setRow{name: r.name, hint: hint, ctl: sel, last: i == len(setGeneralRows)-1, peers: peers}
		*peers = append(*peers, row)
		rows = append(rows, row)
	}
	s.genStatus = newSetStatus()
	s.genStatus.Say("Saved for your Windows account on this computer.", false)
	s.fillGeneral()
	return ui.VBox(0, append(rows, &ui.Fixed{Node: ui.Node{FixedH: 4}}, s.genStatus)...)
}

// genValue is setValues: the value each General choice shows.
func (s *Settings) genValue(key string, u *SetUI) string {
	if u == nil {
		if s.state != nil {
			u = &s.state.UI
		} else {
			u = &SetUI{}
		}
	}
	switch key {
	case "confirmStyle":
		if u.ConfirmStyle == "" {
			return "tick"
		}
		return u.ConfirmStyle
	case "timeFormat":
		if u.TimeFormat == "24" {
			return "24"
		}
		return "12"
	case "theme":
		return u.Theme
	case "roleDetect":
		if u.NoRoleDetect {
			return "off"
		}
		return "on"
	case "strictSecurity":
		if u.StrictSecurity {
			return "on"
		}
		return "off"
	case "motion":
		return u.Motion
	case "window":
		return u.Window
	}
	return ""
}

func (s *Settings) fillGeneral() {
	for key, sel := range s.gen {
		sel.Value = s.genValue(key, nil)
		s.genHint[key].Text = setHint(key, sel.Value)
	}
}

// saveGeneral posts one General choice; a refused save puts the choice
// back and says why.
func (s *Settings) saveGeneral(key, value string) {
	before := s.genValue(key, nil)
	s.genHint[key].Text = setHint(key, value)
	body := map[string]any{key: value}
	if key == "roleDetect" {
		body = map[string]any{"noRoleDetect": value == "off"}
	}
	if key == "strictSecurity" {
		body[key] = value == "on"
	}
	s.postJSON("/api/ui-settings", body, func(raw json.RawMessage, err error) {
		if err != nil {
			s.genStatus.Say(err.Error(), true)
			s.gen[key].Value = before
			s.genHint[key].Text = setHint(key, before)
			return
		}
		var out struct {
			UI *SetUI `json:"ui"`
		}
		_ = readJSON(raw, &out)
		if s.state == nil {
			s.state = &SetState{}
		}
		if out.UI != nil {
			s.state.UI = *out.UI
		} else {
			switch key {
			case "confirmStyle":
				s.state.UI.ConfirmStyle = value
			case "timeFormat":
				s.state.UI.TimeFormat = value
			case "theme":
				s.state.UI.Theme = value
			case "roleDetect":
				s.state.UI.NoRoleDetect = value == "off"
			case "strictSecurity":
				s.state.UI.StrictSecurity = value == "on"
			case "motion":
				s.state.UI.Motion = value
			case "window":
				s.state.UI.Window = value
			}
		}
		name := optText(s.gen[key].Options, value)
		switch key {
		case "timeFormat":
			s.genStatus.Say("Saved. Times now show as "+clockOf(time.Now(), false)+".", false)
		case "roleDetect":
			s.genStatus.Say("Saved. Server roles: "+name+".", false)
		case "strictSecurity":
			s.genStatus.Say("Saved. Stricter security: "+map[bool]string{true: "On", false: "Off"}[value == "on"]+".", false)
			if s.o.StrictChanged != nil {
				s.o.StrictChanged()
			}
		case "theme":
			s.genStatus.Say("Saved. Appearance: "+name+".", false)
		case "motion":
			s.genStatus.Say("Saved. Animations: "+name+".", false)
		case "window":
			s.genStatus.Say("Saved. It opens that way the next time you start the application.", false)
		default:
			s.genStatus.Say("Saved. Confirmations now: "+name+".", false)
		}
		ApplyUISettings(s.state.UI)
		s.genHint[key].Text = setHint(key, value)
		if s.o.Applied != nil {
			s.o.Applied(s.state.UI)
		}
	})
}

// strictSecurity is strictOn: Stricter security in Help > Settings (rule 372).
var strictSecurity bool

// ApplyUISettings makes the native screens follow Help > Settings: the
// confirmation style and whether windows and drawers animate.
func ApplyUISettings(u SetUI) {
	strictSecurity = u.StrictSecurity
	noteConfirmStyle(u.ConfirmStyle)
	switch u.Motion {
	case "on", "off":
		ui.Motion.Setting = u.Motion
	default:
		ui.Motion.Setting = "auto"
	}
}

func optText(opts []ui.Option, v string) string {
	for _, o := range opts {
		if o.Value == v {
			return o.Text
		}
	}
	return v
}

// buildStorage is #storageSettings: the one output folder, with Browse,
// and earlier output that can be moved into it.
func (s *Settings) buildStorage() ui.Widget {
	s.outStatus = newSetStatus()
	s.outRoot = setInput(`C:\Reports`, nil)
	s.outRoot.Label = "Save everything in"
	s.outRoot.OnChange = func(v string) {
		if s.x != nil && s.x.UI != nil && s.x.UI.Focus() != ui.Widget(s.outRoot) {
			s.saveOutRoot() // filled by Browse
		}
	}
	s.outRoot.OnEnter = s.saveOutRoot
	browse := PathBrowse(s.api, s.post, s.outRoot, nil, PathPick{Title: "Choose the folder for everything this application writes.", Start: func() string { return s.outShown }})
	browse.Height, browse.ExactHeight, browse.FontSize, browse.PadX, browse.Weight = 28, true, 12, 9, 500
	name := ui.Text("Save everything in", 11.5, ui.WeightSemibold, ui.ToneText)
	name.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText) }
	hint := ui.Text("Discovery reads, migration and verification reports, support bundles and the packages read in Servers, each in a folder of its own inside it.", 10.5, ui.WeightNormal, ui.ToneMuted)
	hint.Wrap, hint.LineHeight = true, 1.45
	hint.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#5b6b80"), ui.TwinText) }
	field := ui.HBox(6, s.outRoot, browse)
	field.Align = ui.AlignCenter
	s.outRoot.FixedW = 314
	s.tidyText = ui.Text("Looking for earlier output…", 10.5, ui.WeightNormal, ui.ToneMuted)
	s.tidyText.Wrap, s.tidyText.LineHeight = true, 1.45
	s.tidyText.ColorFn = func(x *ui.Ctx) ui.Color {
		if s.tidyFound {
			return x.Theme.Themed(ui.Hex("#8a5300"), ui.TwinText)
		}
		return x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText)
	}
	s.tidyText.Grow, s.tidyText.Shrink = 1, true
	s.tidyBtn = setButton("Move earlier output here…", false, s.openTidy)
	s.tidyBtn.Disabled = true
	tidy := ui.HBox(8, s.tidyText, s.tidyBtn)
	tidy.Align = ui.AlignCenter
	tidy.FixedW = 388
	col := ui.VBox(2, name, hint, &ui.Fixed{Node: ui.Node{FixedH: 0}}, field, s.outStatus, ui.HBox(0, tidy, ui.Spacer()))
	col.Style.Padding = ui.Insets{Top: 4, Bottom: 4}
	return col
}

// saveOutRoot is outputRootSave: a changed folder is checked and saved.
func (s *Settings) saveOutRoot() {
	if s.outRoot == nil || s.outBusy {
		return
	}
	v := strings.TrimSpace(s.outRoot.Value)
	if v == "" {
		s.outRoot.SetValue(s.outShown)
		return
	}
	if v == s.outShown || s.closed {
		return
	}
	s.outBusy = true
	s.outRoot.Disabled = true
	s.outStatus.Say("Checking the folder...", false)
	s.postJSON("/api/output-root", map[string]any{"outputRoot": v}, func(raw json.RawMessage, err error) {
		s.outBusy = false
		s.outRoot.Disabled = s.state != nil && s.state.Running
		if err != nil {
			s.outRoot.Invalid = true
			s.outStatus.Say(err.Error(), true)
			return
		}
		var out struct {
			OutputRoot string `json:"outputRoot"`
			Saved      *bool  `json:"saved"`
		}
		_ = readJSON(raw, &out)
		s.outRoot.Invalid = false
		s.outShown = out.OutputRoot
		s.outRoot.SetValue(out.OutputRoot)
		if s.state != nil {
			s.state.DefaultOutputRoot = out.OutputRoot
		}
		if out.Saved != nil && !*out.Saved {
			s.outStatus.Say("Everything will be saved in "+out.OutputRoot+", but the choice could not be saved for next time.", true)
		} else {
			s.outStatus.Say("Saved. New output goes to "+out.OutputRoot+".", false)
		}
		s.tidyLoad()
	})
}

// renderStorage follows the state: a running collection keeps the folder.
func (s *Settings) renderStorage() {
	if s.state == nil || s.outBusy {
		return
	}
	root := s.state.DefaultOutputRoot
	focused := s.x != nil && s.x.UI != nil && s.x.UI.Focus() == ui.Widget(s.outRoot)
	if root != s.outShown && !focused {
		s.outShown = root
		s.outRoot.SetValue(root)
	}
	s.outRoot.Disabled = s.state.Running
	s.outRoot.Tooltip = ""
	if s.state.Running {
		s.outRoot.Tooltip = "Available when the collection of this server finishes."
	}
}

// setPanel is .set-panel: the title, the description under it, a line,
// then the category's controls.
type setPanel struct {
	*ui.Box
}

func newSetPanel(title, desc string, body ui.Widget) *setPanel {
	t := ui.Text(title, 13.5, 650, ui.ToneText)
	t.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#101828"), ui.TwinText) }
	d := ui.Text(desc, 11, ui.WeightNormal, ui.ToneMuted)
	d.Wrap = true
	d.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText) }
	head := ui.VBox(2, t, d)
	head.Style.Padding = ui.Insets{Bottom: 8}
	head.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Padding: ui.Insets{Bottom: 8}, Border: x.Theme.Themed(ui.Hex("#eef1f5"), ui.TwinFill), BorderW: 1, BorderSides: ui.Sides(false, false, true, false)}
	}
	return &setPanel{Box: ui.VBox(3, head, body)}
}

// setRow is .set-row: the name and its hint on the left, the 250 px select
// on the right across both lines, a line under every row but the last.
type setRow struct {
	ui.Node
	name string
	hint *ui.Label
	ctl  ui.Widget
	last bool
	lbl  *ui.Label
	// peers are the rows whose selects share one width, so the column's
	// left edge stays straight when one choice needs more than 250 px.
	peers *[]*setRow
}

const setRowCtlW, setRowGap = 250.0, 10.0

func (r *setRow) label() *ui.Label {
	if r.lbl == nil {
		r.lbl = ui.Text(r.name, 11.5, ui.WeightSemibold, ui.ToneText)
		r.lbl.Wrap = true
		r.lbl.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText) }
		r.Children = []ui.Widget{r.lbl, r.hint, r.ctl}
	}
	return r.lbl
}

func (r *setRow) leftW(x *ui.Ctx, w float64) float64 { return math.Max(80, w-r.ctlW(x, w)-setRowGap) }

// ctlW is the select's 250 px, widened up to half the row when its
// longest choice (or a peer row's) would not fit, so a choice is never
// cut ("Automatically, inside running Windows VMs") and the selects keep
// one left edge.
func (r *setRow) ctlW(x *ui.Ctx, w float64) float64 {
	need := ui.MeasureOf(x, r.ctl, ui.Size{W: math.Inf(1), H: 28}).W
	if r.peers != nil {
		for _, p := range *r.peers {
			need = math.Max(need, ui.MeasureOf(x, p.ctl, ui.Size{W: math.Inf(1), H: 28}).W)
		}
	}
	return math.Max(setRowCtlW, math.Min(math.Ceil(need), math.Floor(0.5*w)))
}

func (r *setRow) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	lw := r.leftW(x, avail.W)
	h := ui.MeasureOf(x, r.label(), ui.Size{W: lw, H: math.Inf(1)}).H
	if r.hint.Text != "" {
		h += 2 + ui.MeasureOf(x, r.hint, ui.Size{W: lw, H: math.Inf(1)}).H
	}
	return ui.Size{W: avail.W, H: math.Max(h, 28) + 9}
}

func (r *setRow) Layout(x *ui.Ctx, rc ui.Rect) {
	r.Bounds = rc
	lw := r.leftW(x, rc.W)
	lh := ui.MeasureOf(x, r.label(), ui.Size{W: lw, H: math.Inf(1)}).H
	hh := 0.0
	if r.hint.Text != "" {
		hh = 2 + ui.MeasureOf(x, r.hint, ui.Size{W: lw, H: math.Inf(1)}).H
	}
	y := rc.Y + 4 + math.Max(0, (rc.H-9-lh-hh)/2)
	r.lbl.Layout(x, ui.Rect{X: rc.X, Y: y, W: lw, H: lh})
	r.hint.Hidden = r.hint.Text == ""
	r.hint.Layout(x, ui.Rect{X: rc.X, Y: y + lh + 2, W: lw, H: math.Max(0, hh-2)})
	cw := r.ctlW(x, rc.W)
	r.ctl.Layout(x, ui.Rect{X: rc.Right() - cw, Y: rc.Y + 4 + math.Round((rc.H-9-28)/2), W: cw, H: 28})
}

func (r *setRow) Paint(x *ui.Ctx, c ui.Canvas) {
	if !r.last {
		c.FillRect(ui.Rect{X: r.Bounds.X, Y: r.Bounds.Bottom() - 1, W: r.Bounds.W, H: 1}, x.Theme.Themed(ui.Hex("#e3e8ef"), ui.TwinFill))
	}
	ui.PaintChildren(x, c, &r.Node)
}

func (r *setRow) Event(*ui.Ctx, *ui.Event) bool { return false }
