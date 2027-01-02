package screens

import (
	"context"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Saved defaults (the page's profileBar, migration_profiles.go and
// /api/profiles): a named set of folders, network map, sync interval,
// bandwidth and options that fills New migration and New plan. It never
// starts anything.

// ProfileOptions is migrationProfileOptions.
type ProfileOptions struct {
	KeepMAC          bool `json:"keepMac"`
	StartVMs         bool `json:"startVms"`
	Cluster          bool `json:"cluster"`
	Quiesce          bool `json:"quiesce"`
	EjectMedia       bool `json:"ejectMedia"`
	DisconnectSource bool `json:"disconnectSource"`
	FixUp            bool `json:"fixUp"`
	// FixUpOffline is nil in profiles saved before 3.6.111: on (rule 590).
	FixUpOffline *bool `json:"fixUpOffline,omitempty"`
	NewIdentity  bool  `json:"newIdentity"`
	KeepIdentity bool  `json:"keepIdentity"`
	KeepTimeSync bool  `json:"keepTimeSync"`
	TrustRoleCBT bool  `json:"trustRoleCBT"`
	SkipRoleGate bool  `json:"skipRoleGate"`
	// Missing in profiles saved before 3.6.113: the old VM is renamed at once.
	KeepSourceName   bool `json:"keepSourceName"`
	RenameAfterHours int  `json:"renameAfterHours"`
}

// offline is the fix-up without an account: on unless it was turned off.
func (o ProfileOptions) offline() bool { return o.FixUpOffline == nil || *o.FixUpOffline }

// NetMap is vmNetworkMap.
type NetMap struct {
	Source     string `json:"source"`
	SourceVLAN string `json:"sourceVlan"`
	TargetName string `json:"targetName"`
	TargetVLAN string `json:"targetVlan"`
	// NotConnected is the choice Not connected (rule 568): an empty name
	// alone means that nothing was chosen.
	NotConnected bool `json:"notConnected,omitempty"`
}

// Profile is migrationProfile.
type Profile struct {
	Name        string         `json:"name"`
	Notes       string         `json:"notes,omitempty"`
	CopyRoot    string         `json:"copyRoot"`
	VMFolder    string         `json:"vmFolder"`
	TestSwitch  string         `json:"testSwitch"`
	SyncMinutes int            `json:"syncMinutes"`
	Concurrency int            `json:"concurrency"`
	Throttle    PlanThrottle   `json:"throttle"`
	Options     ProfileOptions `json:"options"`
	NetworkMap  []NetMap       `json:"networkMap"`
}

// ProfileSummary is profileSummary.
func ProfileSummary(p Profile) string {
	var bits []string
	if p.CopyRoot != "" {
		bits = append(bits, "copies in "+p.CopyRoot)
	}
	bits = append(bits, "sync every "+mpDuration(float64(p.SyncMinutes*60)))
	bits = append(bits, strconv.Itoa(p.Concurrency)+" at once")
	t := p.Throttle
	if t.BusinessMbps != 0 || t.LimitMbps != 0 {
		b := "bandwidth "
		if t.BusinessMbps != 0 {
			b += strconv.Itoa(t.BusinessMbps) + " Mbps " + strconv.Itoa(t.BusinessStart) + ":00 to " + strconv.Itoa(t.BusinessEnd) + ":00"
		}
		if t.LimitMbps != 0 {
			if t.BusinessMbps != 0 {
				b += ", "
			}
			b += strconv.Itoa(t.LimitMbps) + " Mbps otherwise"
		}
		bits = append(bits, b)
	}
	if n := len(p.NetworkMap); n > 0 {
		bits = append(bits, plural(n, "network")+" mapped")
	}
	return strings.Join(bits, " · ")
}

// profileStore is the page's profiles list, read once (profilesLoad).
type profileStore struct {
	list  []Profile
	asked bool
	bars  []*ProfileBar
}

// profileKeep is what a bar shows between redraws (profileKeep[id]).
type profileKeep struct {
	pick, name, msg string
	err             bool
}

// ProfileBar is the Saved defaults bar.
type ProfileBar struct {
	ui.Box
	api      API
	post     func(func())
	x        func() *ui.Ctx
	store    *profileStore
	keep     *profileKeep
	current  func() Profile
	use      func(Profile)
	relayout func()

	sel    *ui.Select
	useB   *ui.Button
	del    *ui.LinkButton
	exp    *ui.LinkButton
	imp    *ui.LinkButton
	name   *ui.TextField
	save   *ui.Button
	note   *ui.Label
	status *ui.Label
}

// NewProfileBar makes the bar. current gives the settings shown now as a
// profile (without a name); use fills the screen from one.
func NewProfileBar(api API, post func(func()), x func() *ui.Ctx, store *profileStore, keep *profileKeep, current func() Profile, use func(Profile), relayout func()) *ProfileBar {
	if post == nil {
		post = func(f func()) { f() }
	}
	b := &ProfileBar{api: api, post: post, x: x, store: store, keep: keep, current: current, use: use, relayout: relayout}
	b.Axis, b.Gap = ui.AxisColumn, 6
	store.bars = append(store.bars, b)
	if !store.asked {
		store.asked = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var out struct {
				Profiles []Profile `json:"profiles"`
			}
			err := api.Get(ctx, "/api/profiles", &out)
			post(func() {
				if err == nil {
					store.list = out.Profiles
				}
				for _, bar := range store.bars {
					bar.build()
				}
				if relayout != nil {
					relayout()
				}
			})
		}()
	}
	b.build()
	return b
}

func (b *ProfileBar) chosen() *Profile {
	for i := range b.store.list {
		if b.store.list[i].Name == b.sel.Value {
			return &b.store.list[i]
		}
	}
	return nil
}

func (b *ProfileBar) say(msg string, isErr bool) {
	b.keep.msg, b.keep.err = msg, isErr
	b.status.Text, b.status.Hidden = msg, msg == ""
	b.status.Tone = ui.ToneMuted
	if isErr {
		b.status.Tone = ui.ToneBad
	}
	if b.relayout != nil {
		b.relayout()
	}
}

func (b *ProfileBar) sync() {
	p := b.chosen()
	b.useB.Disabled, b.del.Disabled, b.exp.Disabled = p == nil, p == nil, p == nil
	b.note.Text, b.note.Hidden = "", p == nil
	if p != nil {
		b.note.Text = ProfileSummary(*p) + "."
	}
}

// redraw rebuilds every bar from the list (the page replaces the bar).
func (b *ProfileBar) redraw() {
	for _, bar := range b.store.bars {
		bar.build()
	}
	if b.relayout != nil {
		b.relayout()
	}
}

func (b *ProfileBar) build() {
	list := b.store.list
	first := "None saved yet"
	if len(list) > 0 {
		first = "Choose saved defaults…"
	}
	opts := []ui.Option{{Value: "", Text: first}}
	for _, p := range list {
		opts = append(opts, ui.Option{Value: p.Name, Text: p.Name})
	}
	pick := ""
	for _, p := range list {
		if p.Name == b.keep.pick {
			pick = p.Name
		}
	}
	b.sel = pageSelect(opts, pick)
	b.sel.Label = "Saved defaults"
	b.sel.FixedW = 280
	b.sel.OnChange = func(v string) {
		b.keep.pick = v
		b.sync()
		b.say("", false)
	}
	b.useB = ui.SecondaryButton("Use these defaults", "", func() {
		p := b.chosen()
		if p == nil {
			return
		}
		b.keep.pick, b.keep.msg, b.keep.err = p.Name, "Filled in from "+p.Name+". Change anything before you go on.", false
		b.use(*p)
		b.redraw()
	})
	b.del = ui.NewLinkButton("Delete", func() { b.askDelete() })
	b.exp = ui.NewLinkButton("Save to a file…", func() { b.export() })
	b.exp.Tooltip = "Save these defaults as a template file to use on another computer. No password or account is in it."
	b.imp = ui.NewLinkButton("Open a template…", func() { b.importFile() })
	b.imp.Tooltip = "Add defaults saved as a template file on another computer."
	b.del.MinH, b.exp.MinH, b.imp.MinH = 28, 28, 28
	b.name = ui.NewTextField("For example: Main site", func(v string) { b.keep.name = v })
	b.name.SetValue(b.keep.name)
	b.name.Height, b.name.FixedW = 28, 280
	b.save = ui.SecondaryButton("Save as defaults", "", func() { b.saveNow() })
	row := ui.HBox(8,
		pageField("Saved defaults", b.sel), b.useB, b.del, b.exp, b.imp,
		pageField("Save what is set here as", b.name), b.save)
	row.Align, row.Wrap, row.RowGap = ui.AlignEnd, true, 8
	b.note = formHelp("")
	b.status = ui.Text(b.keep.msg, 12, ui.WeightNormal, ui.ToneMuted)
	b.status.Wrap, b.status.Hidden = true, b.keep.msg == ""
	if b.keep.err {
		b.status.Tone = ui.ToneBad
	}
	b.status.Label = "status"
	b.Children = []ui.Widget{row, b.note, b.status}
	b.sync()
}

func (b *ProfileBar) call(body map[string]any, done func(out profileAnswer, err error)) {
	api, post := b.api, b.post
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var out profileAnswer
		err := api.Post(ctx, "/api/profiles", body, &out)
		post(func() { done(out, err) })
	}()
}

// profileAnswer is the /api/profiles answer.
type profileAnswer struct {
	Profiles  []Profile `json:"profiles"`
	Path      string    `json:"path"`
	Imported  string    `json:"imported"`
	Cancelled bool      `json:"cancelled"`
}

func (b *ProfileBar) saveNow() {
	n := strings.TrimSpace(b.name.Value)
	if n == "" {
		b.say("Name the defaults, for example the site or the job.", true)
		if x := b.x(); x != nil {
			x.Focus(b.name)
		}
		return
	}
	prof := b.current()
	prof.Name = n
	b.call(map[string]any{"action": "save", "profile": prof}, func(out profileAnswer, err error) {
		if err != nil {
			b.say(err.Error(), true)
			return
		}
		b.store.list = out.Profiles
		b.keep.pick, b.keep.name, b.keep.msg, b.keep.err = n, "", "Saved as "+n+". No password or account is saved.", false
		b.redraw()
	})
}

func (b *ProfileBar) export() {
	p := b.chosen()
	if p == nil {
		return
	}
	b.exp.Disabled = true
	name := p.Name
	b.call(map[string]any{"action": "export", "name": name}, func(out profileAnswer, err error) {
		b.exp.Disabled = false
		if err != nil {
			b.say(err.Error(), true)
			return
		}
		if out.Cancelled {
			return
		}
		b.say("Saved "+name+" as "+out.Path+". Open it with Open a template… on the other computer.", false)
	})
}

func (b *ProfileBar) importFile() {
	b.imp.Disabled = true
	b.call(map[string]any{"action": "import"}, func(out profileAnswer, err error) {
		b.imp.Disabled = false
		if err != nil {
			b.say(err.Error(), true)
			return
		}
		if out.Cancelled {
			return
		}
		b.store.list = out.Profiles
		b.keep.pick, b.keep.msg, b.keep.err = out.Imported, "Added "+out.Imported+" from "+out.Path+". Choose Use these defaults to fill the form.", false
		b.redraw()
	})
}

// askDelete is the page's Delete saved defaults question (cfmAsk).
func (b *ProfileBar) askDelete() {
	p := b.chosen()
	x := b.x()
	if p == nil || x == nil {
		return
	}
	name := p.Name
	cfmAsk(x, "Delete saved defaults", []string{"The saved defaults " + name + " are deleted. Plans already made from them do not change.", cfmNames([]string{name})}, "Delete", func() {
		b.call(map[string]any{"action": "delete", "name": name}, func(out profileAnswer, err error) {
			if err != nil {
				b.say(err.Error(), true)
				return
			}
			b.store.list = out.Profiles
			b.keep.pick, b.keep.msg, b.keep.err = "", "Deleted "+name+".", false
			b.redraw()
		})
	})
}

// ---- New plan ----

// profileFrom is profileFromSettings over the plan form's settings.
func profileFrom(s map[string]any, netmap []NetMap) Profile {
	bl := func(k string) bool { v, _ := s[k].(bool); return v }
	in := func(v any) int {
		switch n := v.(type) {
		case int:
			return n
		case float64:
			return int(n)
		}
		return 0
	}
	str := func(k string) string { v, _ := s[k].(string); return v }
	p := Profile{CopyRoot: str("copyRoot"), VMFolder: str("vmFolder"), TestSwitch: str("testSwitch"), SyncMinutes: in(s["syncMinutes"]), Concurrency: in(s["concurrency"]), NetworkMap: netmap}
	if p.SyncMinutes == 0 {
		p.SyncMinutes = 60
	}
	if p.Concurrency == 0 {
		p.Concurrency = 2
	}
	if t, ok := s["throttle"].(map[string]any); ok {
		p.Throttle = PlanThrottle{BusinessMbps: in(t["businessMbps"]), LimitMbps: in(t["limitMbps"]), BusinessStart: in(t["businessStart"]), BusinessEnd: in(t["businessEnd"])}
	}
	offline := s["fixUpOffline"] != false
	p.Options = ProfileOptions{KeepMAC: bl("keepMac"), StartVMs: bl("startVms"), Cluster: bl("cluster"), Quiesce: bl("quiesce"), EjectMedia: bl("ejectMedia"), DisconnectSource: bl("disconnectSource"), FixUp: bl("fixUp"), FixUpOffline: &offline, NewIdentity: bl("newIdentity"), KeepIdentity: bl("keepIdentity") && !bl("newIdentity"), KeepTimeSync: bl("keepTimeSync"), TrustRoleCBT: bl("trustRoleCBT"), SkipRoleGate: bl("skipRoleGate"), KeepSourceName: bl("keepSourceName")}
	if !p.Options.KeepSourceName {
		p.Options.RenameAfterHours = in(s["renameAfterHours"])
	}
	if p.NetworkMap == nil {
		p.NetworkMap = []NetMap{}
	}
	return p
}

// planNetmap is mpNetmapFromPlan: the plan's networks as the form shows
// them, or the Plan and runbook network map for a new plan.
func (f *PlanForm) planNetmap() []NetMap {
	out := []NetMap{}
	nets := f.netsNow()
	if f.edit == nil {
		if f.pick == nil || f.pick.inv == nil || f.pick.inv.Plan == nil {
			return out
		}
		nets = f.pick.inv.Plan.Networks
	}
	for _, n := range nets {
		if n.TargetName != "" || n.TargetVLAN != "" || n.NotConnected {
			out = append(out, n)
		}
	}
	return out
}

// profileNow is the form's settings as a profile (without a name).
func (f *PlanForm) profileNow() Profile {
	s, _, _ := f.Settings()
	return profileFrom(s, f.planNetmap())
}

// useProfile is mpUseProfile: the form is filled again from the profile,
// as mpFillForm fills it, keeping the plan's name.
func (f *PlanForm) useProfile(p Profile) {
	o := p.Options
	set := func(sel *ui.Select, v string) {
		for _, op := range sel.Options {
			if op.Value == v {
				sel.Value = v
				return
			}
		}
	}
	f.startMode.Value = "now"
	f.startAt.SetValue("")
	if f.startMode.OnChange != nil {
		f.startMode.OnChange("now")
	}
	sync := p.SyncMinutes
	if sync == 0 {
		sync = 60
	}
	set(f.sync, strconv.Itoa(sync))
	conc := p.Concurrency
	if conc == 0 {
		conc = 2
	}
	set(f.conc, strconv.Itoa(conc))
	f.points.Value = ""
	f.biz.SetValue(strconv.Itoa(p.Throttle.BusinessMbps))
	f.off.SetValue(strconv.Itoa(p.Throttle.LimitMbps))
	set(f.bizStart, strconv.Itoa(p.Throttle.BusinessStart))
	set(f.bizEnd, strconv.Itoa(p.Throttle.BusinessEnd))
	f.waves = nil
	f.waveRows.Children = nil
	// Defaults without a folder say nothing about it (rule 602).
	if p.CopyRoot != "" {
		f.copyRoot.SetValue(p.CopyRoot)
	}
	if p.VMFolder != "" {
		f.vmFolder.SetValue(p.VMFolder)
	}
	f.testSwitch.Value = ""
	set(f.testSwitch, p.TestSwitch)
	f.keepMac.Checked = o.KeepMAC
	f.keepIdentity.Checked = o.KeepIdentity && !o.NewIdentity
	f.timeSyncOff.Checked = !o.KeepTimeSync
	f.roleFullRead.Checked = !o.TrustRoleCBT
	f.roleGate.Checked = !o.SkipRoleGate
	f.startVMs.Checked = o.StartVMs
	f.cluster.Checked = o.Cluster
	f.quiesce.Checked = o.Quiesce
	f.disconnect.Checked = o.DisconnectSource
	f.markSource.Checked = !o.KeepSourceName
	f.renameAfter.Options, f.renameAfter.Value = renameOptions(f.renameAfter.Options, o.RenameAfterHours)
	f.renameAfter.Disabled = o.KeepSourceName
	f.eject.Checked = o.EjectMedia
	f.fixUp.Checked, f.fixUpOffline.Checked = o.FixUp, o.offline()
	f.fixUpOffline.Disabled = !o.FixUp
	f.globalNote.Text = f.globalText()
	if f.pick != nil {
		f.pick.render()
	}
}
