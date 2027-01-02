package screens

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// CopiesFailover is Build & Move > Start VMs from copies (#vmViewFailover):
// the receiving Hyper-V host's copies, the form that starts a test or
// production VM from them, the VMs started so far and, below, Make the
// target server the moved server (boot from a copy).
type CopiesFailover struct {
	ui.Node
	api      API
	Post     func(func())
	Relayout func()
	Now      func() time.Time
	// Jobs gives the consoles, Roll back slots and the replication jobs.
	Jobs *Jobs
	// OpenTool opens another tool (Prepare and fix up, Replicate servers).
	OpenTool func(tool string)

	ctx  *ui.Ctx
	stop chan struct{}
	// loadErr says that the status line is the error of a read (rule 723).
	loadErr bool

	target    string
	st        *FvState
	inv       *FvInventory
	rp        *RpFull
	clustered bool
	busy      bool
	touched   bool
	// bootSeen is the boot disk whose firmware filled the form.
	bootSeen string
	// without confirms a start without withoutFor, disks of the same server.
	without    *ui.Checkbox
	withoutFor string
	lastSeen   string
	filledFor  string
	netFilled  string
	planFor    string
	rows       []JobRow
	plans      []PlanFormPlan
	lastEnded  string
	lastFv     time.Time
	chosen     map[string]bool
	moreKey    string

	targetSel          *ui.Select
	folder             *ui.Label
	refresh            *ui.Button
	copiesBox          *ui.Box
	form               *ui.Box
	testMode, prodMode *radioOpt
	// head and log are the parts every VMware tool shares.
	head      *vmToolHead
	log       *vmToolLog
	source    *ui.Label
	name      *ui.TextField
	gen       *ui.Select
	genWarn   ui.Widget
	genText   *ui.Label
	cpus      *ui.TextField
	memory    *ui.TextField
	uefiRow   *ui.Box
	secure    *ui.Select
	tpm       *ui.Checkbox
	netLabel  *ui.Label
	sw        *ui.Select
	vlan      *ui.TextField
	moreNets  *ui.Box
	moreSw    []*ui.Select
	moreVlan  []*ui.TextField
	netSource *ui.Label
	netWarn   *ui.Box
	netText   *ui.Label
	join      *ui.Checkbox
	adapters  *ui.TextField
	cluster   *ui.Checkbox
	sizeWarn  ui.Widget
	sizeText  *ui.Label
	sourceOff *ui.Checkbox
	startVM   *ui.Checkbox
	tick      *ui.ConfirmTick
	// autoTicked is the page's data-auto: the tick was filled in for a test.
	autoTicked bool
	startBtn   *ui.Button
	why        *ui.Label
	status     *ui.Label
	running    *ui.Box
	runList    *ui.Box
	next       *ui.Box

	bh *bootHere
}

// NewCopiesFailover builds the tool.
func NewCopiesFailover(api API) *CopiesFailover {
	f := &CopiesFailover{api: api, Now: time.Now, chosen: map[string]bool{}}
	f.build()
	return f
}

func (f *CopiesFailover) onUI(fn func()) {
	if f.Post != nil {
		f.Post(fn)
	} else {
		fn()
	}
}

func (f *CopiesFailover) relayout() {
	if f.Relayout != nil {
		f.Relayout()
	} else if f.ctx != nil && f.ctx.UI != nil {
		f.ctx.UI.Layout()
		f.ctx.Invalidate()
	}
}

// fvWarn is the page's vm-note fv-warn: a caution line.
func fvWarn() (ui.Widget, *ui.Label) {
	l := ui.Text("", 12, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	nb := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 6, Right: 10, Bottom: 6, Left: 10}}
	nb.Children = []ui.Widget{l}
	nb.Hidden = true
	return nb, l
}

func (f *CopiesFailover) build() {
	f.targetSel = fvSelect([]ui.Option{{Value: "", Text: "This computer"}}, "", func(v string) { f.setTarget(v) })
	bar := ui.HBox(0, listField("Manage target server", f.targetSel), ui.Spacer())

	f.folder = formHelp("")
	f.refresh = ui.SecondaryButton("Refresh now", "", func() {
		f.say("", false)
		f.load(true, false)
		if f.bh != nil {
			f.bh.load()
		}
	})
	f.refresh.Tooltip = "The list refreshes by itself every few seconds"
	folderRow := ui.HBox(10, grow(f.folder), f.refresh)
	folderRow.Align = ui.AlignCenter
	f.copiesBox = ui.VBox(0)

	f.testMode = &radioOpt{Text: "Test failover (differencing disks)", Quiet: true, On: true, OnPick: func() { f.pickMode(false) }}
	f.prodMode = &radioOpt{Text: "Production, after cutover", Quiet: true, OnPick: func() { f.pickMode(true) }}
	f.source = bodyText("", 12, ui.WeightNormal, "#1f6a3a")
	f.source.Hidden = true
	f.name = formInput("", 0)
	f.name.OnChange = func(string) {
		if !f.prod() {
			f.prefillConfirm()
		}
		f.sync()
	}
	f.gen = fvSelect([]ui.Option{{Value: "2", Text: "Generation 2 (UEFI)"}, {Value: "1", Text: "Generation 1 (BIOS)"}}, "2", func(string) { f.sync() })
	f.genWarn, f.genText = fvWarn()
	f.cpus = formInput("", 0)
	f.cpus.SetValue("2")
	f.cpus.OnChange = func(string) { f.sync() }
	f.memory = formInput("", 0)
	f.memory.SetValue("4")
	f.memory.OnChange = func(string) { f.sync() }
	f.secure = fvSelect([]ui.Option{{Value: "windows", Text: "On, Windows"}, {Value: "linux", Text: "On, Linux (Microsoft UEFI CA)"}, {Value: "off", Text: "Off"}}, "windows", nil)
	f.tpm = ui.NewCheckbox("Add a virtual TPM", false, nil)
	f.uefiRow = fvTwo(boxField("Secure boot", f.secure), tallAs(f.tpm))
	f.netLabel = bodyText("Network", 12, ui.WeightNormal, "#52647c")
	f.sw = fvSelect([]ui.Option{{Value: "", Text: "Not connected"}}, "", func(string) { f.fillNetwork(); f.sync() })
	f.vlan = formInput("", 0)
	f.vlan.OnChange = func(string) { f.sync() }
	f.moreNets = ui.VBox(10)
	f.netSource = formHelp("")
	f.netSource.Hidden = true
	f.netText = ui.Text("", 12.5, ui.WeightNormal, ui.ToneText)
	f.netText.Wrap = true
	f.join = ui.NewCheckbox("The test VM may join this network: the source server is shut down, or this network cannot reach it", false, func(bool) { f.sync() })
	f.join.ColorFn = tickInk("#8c2626")
	f.join.Wrap = true
	f.netWarn = ui.VBox(8, f.netText, f.join)
	f.netWarn.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fdecea"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#f1b5ae"), ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Sym(10, 12)}
	}
	f.netWarn.Hidden = true
	f.adapters = formInput("", 0)
	f.adapters.SetValue("1")
	f.adapters.OnChange = func(string) { f.renderMoreNets(); f.sync() }
	f.cluster = ui.NewCheckbox("Make it highly available in the failover cluster (production only; the copies must be on a Cluster Shared Volume)", false, nil)
	f.cluster.Wrap, f.cluster.Hidden = true, true
	f.sizeWarn, f.sizeText = fvWarn()
	f.sourceOff = ui.NewCheckbox("", false, func(bool) { f.sync() })
	f.sourceOff.Wrap, f.sourceOff.Hidden = true, true
	f.without = ui.NewCheckbox("", false, func(bool) { f.sync(); f.relayout() })
	f.without.Wrap, f.without.Hidden = true, true
	f.startVM = ui.NewCheckbox("Start the VM once it is created", true, nil)
	f.tick = ui.NewConfirmTick("", func(bool) { f.sync() })
	f.tick.TypedLabel = "Type the VM name to confirm"
	f.startBtn = ui.PrimaryButton("Create the VM", f.askStart)
	f.why = inked(formHelp(""), "#7a5410")
	f.why.MinLines = 1
	btnRow := ui.HBox(0, f.startBtn, ui.Spacer())
	// Each row stands 8 px under the one before, a note 10 px.
	f.form = ui.VBox(0,
		mvTopPx(10, fvTwo(f.testMode, f.prodMode)), mvTopPx(10, f.source),
		mvTopPx(10, fvTwo(boxField("VM name", f.name), boxField("Firmware", f.gen))), mvTopPx(10, f.genWarn),
		mvTopPx(8, fvTwo(boxField("Virtual processors", f.cpus), boxField("Memory in GB", f.memory))),
		mvTopPx(8, f.uefiRow),
		mvTopPx(8, fvTwo(ui.VBox(4, f.netLabel, upTo(520, f.sw)), boxField("VLAN (blank for none)", f.vlan))),
		f.moreNets, mvTopPx(10, f.netSource), mvTopPx(10, f.netWarn),
		mvTopPx(10, fvTwo(boxField("Network adapters", f.adapters), tallAs(f.cluster))),
		mvTopPx(10, f.sizeWarn), mvTopPx(8, f.sourceOff), mvTopPx(8, f.without), mvTopPx(8, f.startVM), mvTopPx(6, f.tick), mvTopPx(8, btnRow), mvTopPx(3, f.why))
	f.form.Hidden = true
	f.status = formHelp("")
	f.status.Hidden = true
	f.runList = ui.VBox(8)
	f.running = ui.VBox(6, ui.Text("VMs started from copies", 12.5, ui.WeightBold, ui.ToneText), f.runList)
	f.running.Hidden = true
	f.next = ui.VBox(6)
	f.next.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#eef4ff"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#c7d7f5"), ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Sym(10, 12)}
	}
	f.next.Hidden = true

	quietTick(f.tpm, f.cluster, f.sourceOff, f.without, f.startVM)
	for _, c := range []*ui.Checkbox{f.tpm, f.cluster, f.sourceOff, f.without, f.startVM} {
		c.Side, c.Gap, c.Height = 15, 8, 17
	}
	f.prodMode.Bright = true
	card := mgCard("Start a VM from the copies",
		richHelp("A **test failover** starts a VM on new differencing disks whose parents are the copies, so nothing the test VM writes reaches the copies. Replication pauses for those copies while the test runs (the source keeps running) and catches up by itself when you end the test. Leave the network not connected, or choose an isolated switch, so the test VM never meets the real server on the network. Use **production** after the job's cutover: the VM runs from the copies themselves and they stay held."),
		folderRow, f.copiesBox, f.form, f.status, f.running, f.next)
	f.bh = newBootHere(f)
	f.head = newVMToolHead(f.api, "failover", f.onUI, f.relayout)
	f.head.OpenTool = func(tool string) {
		if f.OpenTool != nil {
			f.OpenTool(tool)
		}
	}
	// The page has no Moving to here: the copies are this host's own.
	f.head.Target.Hidden = true
	f.log = newVMToolLog(f.api, f.onUI, f.relayout, func() *ui.Ctx { return f.ctx })
	f.log.OpenWhole = func() {
		if f.Jobs != nil {
			f.Jobs.openVMLog("")
		}
	}
	sc := ui.NewScroll(ui.VBox(8, f.head.Message, f.head.Busy, mvTopPx(8, bar), card, f.bh.card, f.log.Link))
	sc.Grow = 1
	tc := ui.NewToolCard("Start VMs from copies", f.openAbout, sc)
	tc.SetFoot(f.log.Bar)
	tc.Grow = 1
	f.Children = []ui.Widget{tc}
	f.Grow = 1
}

// tallAs stands a tick box at the top of a row of fields, not at its foot.
func tallAs(w ui.Widget) ui.Widget { return ui.VBox(0, w, mvGap(30)) }

// fvTwo is the page's two-column form row: equal halves, the inputs'
// bottoms lined up.
func fvTwo(a, b ui.Widget) *ui.Box {
	e := newEqualCols(2, 12)
	e.Children = []ui.Widget{a, b}
	return ui.VBox(0, e)
}

// fvSelect is a select the height of the form's text fields.
func fvSelect(opts []ui.Option, value string, fn func(string)) *ui.Select {
	s := ui.NewSelect(opts, value, fn)
	s.Height = 28
	return s
}

func (f *CopiesFailover) openAbout() {
	if f.ctx == nil {
		return
	}
	dr := ui.NewDrawer("About Start VMs from copies", aboutBox("failover",
		formHelp("Start a test VM on differencing disks, or the production VM after cutover, from copies this Hyper-V host received from Move VMs, Replicate servers or Send; or make a running target server the moved server from the copy it received."),
		formHelp("Runs on the Hyper-V host that receives the copies, or the running target server, as administrator.")))
	dr.Kind = ui.DrawerFold
	dr.Open(f.ctx)
}

// Start reads the copies and keeps them current while the tool shows.
func (f *CopiesFailover) Start() {
	if f.stop != nil {
		return
	}
	f.stop = make(chan struct{})
	stop := f.stop
	f.load(true, false)
	f.loadExtras()
	f.loadHead()
	f.bh.load()
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Second):
				f.onUI(func() {
					if f.stop != stop {
						return
					}
					f.tickPoll()
				})
			}
		}
	}()
}

// Stop ends the reads.
func (f *CopiesFailover) Stop() {
	if f.stop != nil {
		close(f.stop)
		f.stop = nil
	}
}

// tickPoll is the page's one-second timers: the copies every 4 s, the boot
// state every 5 s (every second while it runs), on the UI thread.
func (f *CopiesFailover) tickPoll() {
	now := time.Now()
	if !f.busy && now.Sub(f.lastFv) >= 4*time.Second {
		f.lastFv = now
		f.load(f.st == nil || f.st.Switches == nil, f.st != nil)
		f.loadHead()
		f.loadRp()
	}
	f.bh.tick(now)
}

// hostName is fvHostName: the computer that runs the VMs of this page, by name
// for a paired host and "" for this one (rule 684).
func (f *CopiesFailover) hostName() string {
	if f.target == "" || f.rp == nil {
		return ""
	}
	for _, t := range f.rp.Targets {
		if t.ID != f.target || t.IsLocal {
			continue
		}
		if t.Live.Info != nil && t.Live.Info.Computer != "" {
			return t.Live.Info.Computer
		}
		h, _ := rpHostPort(t.Address)
		return h
	}
	return ""
}

func (f *CopiesFailover) targetQuery(hasOther bool) string {
	if f.target == "" {
		return ""
	}
	if hasOther {
		return "&target=" + urlQuery(f.target)
	}
	return "?target=" + urlQuery(f.target)
}

// load is fvLoad.
func (f *CopiesFailover) load(switches, quiet bool) {
	if !quiet {
		f.busy = true
		f.sync()
	}
	f.lastFv = time.Now()
	path := "/api/repl/failover"
	if switches {
		path += "?switches=1"
	}
	path += f.targetQuery(switches)
	api, target := f.api, f.target
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var raw json.RawMessage
		err := api.Get(ctx, path, &raw)
		f.onUI(func() {
			if target != f.target {
				return // another target was chosen meanwhile; its own read answers
			}
			if !quiet {
				f.busy = false
			}
			if err != nil {
				if !quiet {
					f.say(err.Error(), true)
					f.loadErr = true
				}
				f.sync()
				f.relayout()
				return
			}
			if f.loadErr { // an earlier read's error goes once a read works
				f.say("", false)
				f.relayout()
			}
			// A background refresh that brings nothing new leaves the panel
			// alone, so it does not jump while it is being typed in.
			seen := string(raw)
			if quiet && seen == f.lastSeen {
				f.sync()
				return
			}
			f.lastSeen = seen
			var st FvState
			_ = readJSON(raw, &st)
			if st.Switches == nil && f.st != nil {
				st.Switches = f.st.Switches
			}
			f.st = &st
			f.render()
			f.relayout()
		})
	}()
}

// loadRp reads the replication state: the jobs a copy belongs to and the
// paired target servers.
func (f *CopiesFailover) loadRp() {
	api := f.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var rp RpFull
		if err := api.Get(ctx, "/api/repl/state", &rp); err != nil {
			return
		}
		f.onUI(func() {
			f.rp = &rp
			f.syncTargets()
			f.sync()
		})
	}()
}

// loadExtras reads Discovery's inventory and plan (a production VM's shape
// and networks) and whether the host is clustered.
func (f *CopiesFailover) loadExtras() {
	api := f.api
	f.loadRp()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var inv FvInventory
		invErr := api.Get(ctx, "/api/vmware/inventory", &inv)
		var st struct {
			VMware *struct {
				HostStorage struct {
					Clustered bool `json:"clustered"`
				} `json:"hostStorage"`
			} `json:"vmware"`
		}
		stErr := api.Get(ctx, "/api/state", &st)
		var rows JobsState
		var plans PlanFormState
		rowsErr := api.Get(ctx, "/api/servers", &rows)
		plansErr := api.Get(ctx, "/api/plans", &plans)
		f.onUI(func() {
			if invErr == nil {
				f.inv = &inv
			}
			if stErr == nil && st.VMware != nil {
				f.clustered = st.VMware.HostStorage.Clustered
			}
			if rowsErr == nil {
				f.rows = rows.Rows
			}
			if plansErr == nil {
				f.plans = plans.Plans
			}
			f.fillFromSource()
			f.fillNetwork()
			f.sync()
			f.relayout()
		})
	}()
}

func (f *CopiesFailover) say(text string, bad bool) {
	f.loadErr = false
	f.status.Text, f.status.Hidden = text, text == ""
	f.status.Tone = ui.ToneMuted
	if bad {
		f.status.Tone = ui.ToneBad
	}
}

// syncTargets is syncFvTargetOptions.
func (f *CopiesFailover) syncTargets() {
	here := "This computer"
	if f.rp != nil {
		var l LocalReceiver
		if len(f.rp.Local) > 0 {
			_ = readJSON(f.rp.Local, &l)
		}
		if l.Computer != "" {
			here += " (" + l.Computer + ")"
		}
	}
	opts := []ui.Option{{Value: "", Text: here}}
	found := false
	if f.rp != nil {
		for _, t := range f.rp.Targets {
			kind := "Paired target"
			if t.Live.Info != nil {
				kind = "Running Windows target"
				if t.Live.Info.IsHyperV {
					kind = "Hyper-V host"
				}
			} else if !t.Live.Reachable {
				kind = "Not answering"
			}
			name := t.Name
			if name == "" {
				name = t.Address
			}
			opts = append(opts, ui.Option{Value: t.ID, Text: name + " (" + t.Address + ") · " + kind})
			found = found || t.ID == f.target
		}
	}
	f.targetSel.Options = opts
	if !found && f.target != "" && f.rp != nil {
		f.target = ""
	}
	f.targetSel.Value = f.target
}

// ShowTarget picks the target server another screen opens this one for (""
// is this computer).
func (f *CopiesFailover) ShowTarget(id string) {
	if f.rp != nil && id != "" {
		known := false
		for _, t := range f.rp.Targets {
			known = known || t.ID == id
		}
		if !known {
			f.rp = nil // added since the last read
		}
	}
	f.setTarget(id)
}

// setTarget is the Manage target server choice.
func (f *CopiesFailover) setTarget(id string) {
	f.target, f.lastSeen, f.st, f.touched = id, "", nil, false
	f.chosen = map[string]bool{}
	f.say("", false)
	f.bh.reset()
	f.syncTargets()
	f.render()
	f.load(true, false)
	f.bh.load()
	f.relayout()
}

func (f *CopiesFailover) prod() bool { return f.prodMode.On }

// pickMode is a click on one of the two ways to start.
func (f *CopiesFailover) pickMode(prod bool) {
	if prod == f.prod() {
		return
	}
	f.testMode.On, f.prodMode.On = !prod, prod
	f.modeChanged(prod)
}

// loadHead reads the state for the card's head: what holds the tool up,
// and the log.
func (f *CopiesFailover) loadHead() {
	api := f.api
	go func() {
		var raw json.RawMessage
		if discGet(api, "/api/state", &raw) != nil {
			return
		}
		var st struct {
			VMware struct {
				Running         bool        `json:"running"`
				Action          string      `json:"action"`
				CancelRequested bool        `json:"cancelRequested"`
				Logs            []VmLogLine `json:"logs"`
			} `json:"vmware"`
		}
		_ = readJSON(raw, &st)
		f.onUI(func() {
			f.head.sync(raw, false)
			f.log.sync(st.VMware.Running, st.VMware.Action, st.VMware.CancelRequested, st.VMware.Logs)
			f.relayout()
		})
	}()
}

func (f *CopiesFailover) copies() []FvCopy {
	if f.st == nil {
		return nil
	}
	return f.st.Copies
}

// checked is fvChecked: the ticked copies in list order.
func (f *CopiesFailover) checked() []string {
	var out []string
	for _, c := range f.copies() {
		if f.chosen[c.Name] {
			out = append(out, c.Name)
		}
	}
	return out
}

func (f *CopiesFailover) copyNamed(name string) *FvCopy {
	for i, c := range f.copies() {
		if c.Name == name {
			return &f.copies()[i]
		}
	}
	return nil
}

func (f *CopiesFailover) boot() *FvCopy {
	ch := f.checked()
	if len(ch) == 0 {
		return nil
	}
	return f.copyNamed(ch[0])
}

// jobOf is fvJobOf: the replication job a copy belongs to and whether its
// agent answers.
func (f *CopiesFailover) jobOf(c *FvCopy) (*RpJob, bool) {
	if c == nil || f.rp == nil {
		return nil, false
	}
	var found *RpJob
	down := false
	for _, a := range f.rp.Agents {
		for i, j := range a.Live.Jobs {
			if j.Spec.ID == c.Job {
				found = &a.Live.Jobs[i]
				if !a.Live.Reachable {
					down = true
				}
			}
		}
	}
	return found, down
}

func (f *CopiesFailover) jobBlocks(c *FvCopy) bool {
	j, down := f.jobOf(c)
	return j != nil && j.Status.State != "" && j.Status.State != "cut-over" && !down
}

func (f *CopiesFailover) needsSourceOff(c *FvCopy) bool {
	j, down := f.jobOf(c)
	return j != nil && j.Status.State != "" && j.Status.State != "cut-over" && down
}

// autoTick is fvAutoTick: the finished copies of the newest round, while
// nothing was chosen by hand. A server's disks stay together (rule 685): with
// one ticked, the others of its job are too, also while a round writes them,
// and Create waits.
func (f *CopiesFailover) autoTick() {
	if f.touched {
		return
	}
	if b := f.boot(); b != nil {
		// The boot disk may have been added or finished only now: its
		// firmware and size fill the form then.
		added := f.tickMates(b)
		if now := f.boot(); added || now.Generation != 0 && f.bootSeen != fvSeen(now) {
			f.chosenChanged()
		}
		return
	}
	best, bestAt := "", ""
	for _, c := range f.copies() {
		if FvCopyWhy(c) == "" && c.Round != "" && c.RecoveryPoint > bestAt {
			bestAt, best = c.RecoveryPoint, c.Round
		}
	}
	if best == "" {
		return
	}
	any := false
	for _, c := range f.copies() {
		if FvCopyWhy(c) == "" && c.Round == best {
			f.chosen[c.Name] = true
			any = true
		}
	}
	if any {
		f.tickMates(f.boot())
		f.chosenChanged()
	}
}

func fvSeen(c *FvCopy) string { return c.Name + "|" + strconv.Itoa(c.Generation) }

// tickMates is fvTickMates: the other disks of the boot disk's job.
func (f *CopiesFailover) tickMates(boot *FvCopy) bool {
	added := false
	names, sure := f.mates(boot)
	for _, n := range names {
		c := f.copyFold(n)
		if c == nil || f.chosen[c.Name] || c.Held != "" || !sure && FvCopyWhy(*c) == "" && c.RecoveryPoint < boot.RecoveryPoint {
			continue
		}
		f.chosen[c.Name], added = true, true
	}
	return added
}

// mates is fvMates: the names (lower case) of every disk of a copy's job,
// from the job itself when this console runs it (sure), else from the copies
// in the folder.
func (f *CopiesFailover) mates(c *FvCopy) (names []string, sure bool) {
	if c == nil || c.Job == "" {
		return nil, false
	}
	if j, _ := f.jobOf(c); j != nil {
		for _, d := range j.Spec.Disks {
			if d.Target != "" {
				names = append(names, strings.ToLower(d.Target))
			}
		}
		if len(names) > 0 {
			return names, true
		}
	}
	for _, x := range f.copies() {
		if x.Job == c.Job {
			names = append(names, strings.ToLower(x.Name))
		}
	}
	return names, false
}

func (f *CopiesFailover) copyFold(lower string) *FvCopy {
	for i, c := range f.copies() {
		if strings.ToLower(c.Name) == lower {
			return &f.copies()[i]
		}
	}
	return nil
}

// missing is fvMissing: the disks of the ticked server that are not ticked.
func (f *CopiesFailover) missing() []string {
	names, _ := f.mates(f.boot())
	var out []string
	for _, n := range names {
		c := f.copyFold(n)
		if c == nil {
			out = append(out, n)
		} else if !f.chosen[c.Name] {
			out = append(out, c.Name)
		}
	}
	return out
}

// chosenChanged is fvChosenChanged.
func (f *CopiesFailover) chosenChanged() {
	if c := f.boot(); c != nil {
		if c.Generation != 0 {
			f.bootSeen = fvSeen(c)
		}
		if c.Generation == 1 || c.Generation == 2 {
			f.gen.Value = strconv.Itoa(c.Generation)
		}
		if strings.TrimSpace(f.name.Value) == "" {
			n := FvBaseName(c.Name)
			if src := fvSourceOf(c, f.inv); src != nil && src.Name != "" {
				n = src.Name
			}
			if !f.prod() {
				n += "-TEST"
			}
			f.name.SetValue(n)
		}
	}
	f.fillFromSource()
	f.fillNetwork()
	f.prefillConfirm()
	f.sync()
}

func (f *CopiesFailover) modeChanged(prod bool) {
	n := f.name.Value
	if prod {
		f.name.SetValue(strings.TrimSuffix(n, "-TEST"))
		f.netFilled = ""
	} else {
		if strings.TrimSpace(n) != "" && !strings.HasSuffix(n, "-TEST") {
			f.name.SetValue(strings.TrimSpace(n) + "-TEST")
		}
		f.clearNetworks()
		f.netFilled = ""
	}
	f.fillNetwork()
	f.prefillConfirm()
	f.sync()
	f.relayout()
}

// prefillConfirm is fvPrefillConfirm: a test VM is confirmed for you (it
// never touches the copies); a production start is confirmed by hand. A
// confirmation filled in for a test goes with it (data-auto).
func (f *CopiesFailover) prefillConfirm() {
	name := strings.TrimSpace(f.name.Value)
	test := !f.prod()
	f.tick.Expected = name
	if test && name != "" {
		f.tick.Checked = true
	} else if !test && f.autoTicked {
		f.tick.Checked = false
	}
	f.autoTicked = test
}

// fillFromSource is fvFillFromSource.
func (f *CopiesFailover) fillFromSource() *FvSource {
	c := f.boot()
	src := fvSourceOf(c, f.inv)
	if src == nil {
		f.source.Hidden = true
		return nil
	}
	if f.filledFor != c.Name {
		f.filledFor = c.Name
		if src.CPUs > 0 {
			f.cpus.SetValue(strconv.Itoa(src.CPUs))
		}
		if src.MemoryMB > 0 {
			f.memory.SetValue(strconv.FormatFloat(math.Round(src.MemoryMB/1024*10)/10, 'f', -1, 64))
		}
		if src.Adapters > 0 {
			f.adapters.SetValue(strconv.Itoa(minInt(8, src.Adapters)))
			f.renderMoreNets()
		}
	}
	var parts []string
	if src.CPUs > 0 {
		parts = append(parts, plural(src.CPUs, "processor"))
	}
	if src.MemoryMB > 0 {
		parts = append(parts, formatBytesShort(src.MemoryMB*1048576)+" memory")
	}
	if src.Generation > 0 {
		parts = append(parts, FvGenText(src.Generation))
	}
	if src.Adapters > 0 {
		parts = append(parts, plural(src.Adapters, "network adapter"))
	}
	f.source.Text = "From the source (" + src.From + "): " + strings.Join(parts, ", ") + ". These are filled in below."
	f.source.Hidden = false
	return src
}

// adapterCount is fvAdapterCount.
func (f *CopiesFailover) adapterCount() int {
	t := strings.TrimSpace(f.adapters.Value)
	if t == "" {
		return 1
	}
	n, err := strconv.ParseFloat(t, 64)
	if err != nil || n < 1 || n > 8 {
		return 1
	}
	return int(math.Floor(n))
}

func (f *CopiesFailover) switchOptions() []ui.Option {
	opts := []ui.Option{{Value: "", Text: "Not connected"}}
	if f.st != nil {
		for _, s := range f.st.Switches {
			opts = append(opts, ui.Option{Value: s.Name, Text: s.Name + " (" + s.Type + ")"})
		}
	}
	return opts
}

func hasOption(opts []ui.Option, v string) bool {
	for _, o := range opts {
		if o.Value == v {
			return true
		}
	}
	return false
}

// renderMoreNets is fvRenderMoreNets: adapters 2 to N, rebuilt only when
// the count or the switches change, so typing keeps its place.
func (f *CopiesFailover) renderMoreNets() {
	count := f.adapterCount()
	if count > 1 {
		f.netLabel.Text = "Network adapter 1"
	} else {
		f.netLabel.Text = "Network"
	}
	opts := f.switchOptions()
	key := strconv.Itoa(count)
	for _, o := range opts[1:] {
		key += "," + o.Text
	}
	if key == f.moreKey {
		return
	}
	f.moreKey = key
	keepSw, keepVl := map[int]string{}, map[int]string{}
	for i := range f.moreSw {
		keepSw[i+2], keepVl[i+2] = f.moreSw[i].Value, f.moreVlan[i].Value
	}
	f.moreSw, f.moreVlan = nil, nil
	f.moreNets.Children = nil
	for i := 2; i <= count; i++ {
		sel := fvSelect(opts, "", func(string) { f.sync() })
		if v := keepSw[i]; hasOption(opts, v) {
			sel.Value = v
		}
		vl := formInput("", 0)
		vl.SetValue(keepVl[i])
		vl.OnChange = func(string) { f.sync() }
		f.moreSw, f.moreVlan = append(f.moreSw, sel), append(f.moreVlan, vl)
		f.moreNets.Children = append(f.moreNets.Children, mvTopPx(8, fvTwo(cardField("Network adapter "+strconv.Itoa(i), sel), cardField("VLAN (blank for none)", vl))))
	}
	f.moreNets.Hidden = len(f.moreNets.Children) == 0
}

type fvNetPick struct{ Switch, Vlan string }

// networks is fvNetworks: every adapter's switch and VLAN text.
func (f *CopiesFailover) networks() []fvNetPick {
	out := []fvNetPick{{f.sw.Value, strings.TrimSpace(f.vlan.Value)}}
	for i := 0; i < f.adapterCount()-1; i++ {
		if i < len(f.moreSw) {
			out = append(out, fvNetPick{f.moreSw[i].Value, strings.TrimSpace(f.moreVlan[i].Value)})
		} else {
			out = append(out, fvNetPick{})
		}
	}
	return out
}

func (f *CopiesFailover) clearNetworks() {
	f.sw.Value = ""
	f.vlan.SetValue("")
	for i := range f.moreSw {
		f.moreSw[i].Value = ""
		f.moreVlan[i].SetValue("")
	}
}

// forgetNetwork is fvForgetNetwork: the network and the ticks were for the VM
// just made. The next one asks again, so one click never puts a test VM beside
// the running server.
func (f *CopiesFailover) forgetNetwork() {
	f.join.Checked, f.sourceOff.Checked, f.without.Checked = false, false, false
	f.clearNetworks()
	f.netFilled = ""
}

// planOf is fvTestPlan: the migration plan of the copy's live server job
// (rule 371).
func (f *CopiesFailover) planOf(c *FvCopy) *PlanFormPlan {
	if c == nil || c.Job == "" {
		return nil
	}
	for _, r := range f.rows {
		if r.Kind != "job" || r.Job != c.Job || r.Group == "" {
			continue
		}
		for i := range f.plans {
			if f.plans[i].ID == r.Group {
				return &f.plans[i]
			}
		}
		return nil
	}
	return nil
}

// planNewVM is fvPlanNewVm: a production VM from a job in a plan starts and
// joins the cluster as the plan says, filled once per boot disk so a change
// by hand stays.
func (f *CopiesFailover) planNewVM(c *FvCopy) {
	p := f.planOf(c)
	if p == nil || f.planFor == c.Name {
		return
	}
	f.planFor = c.Name
	f.startVM.Checked = p.Settings.StartVMs
	if f.clustered {
		f.cluster.Checked = p.Settings.Cluster
	}
}

// timeSyncOff is fvTimeSyncOff: a domain controller gets Hyper-V's time
// synchronization turned off unless its plan keeps it.
func (f *CopiesFailover) timeSyncOff(c *FvCopy) bool {
	if c == nil || c.Job == "" {
		return false
	}
	for _, r := range f.rows {
		if r.Kind == "job" && r.Job == c.Job && contains(r.Roles, "dc") {
			p := f.planOf(c)
			return p == nil || !p.Settings.KeepTimeSync
		}
	}
	return false
}

// fillNetwork is fvFillNetwork: a production VM gets the source's network
// filled in once per boot disk; a test VM is only connected by the test
// network of its migration plan.
func (f *CopiesFailover) fillNetwork() {
	f.renderMoreNets()
	c := f.boot()
	note := ""
	defer func() { f.netSource.Text, f.netSource.Hidden = note, note == "" }()
	if !f.prod() {
		if p := f.planOf(c); p != nil && p.Settings.TestSwitch != "" {
			sw := p.Settings.TestSwitch
			if f.netFilled != "test:"+c.Name && hasOption(f.sw.Options, sw) {
				f.netFilled, f.sw.Value = "test:"+c.Name, sw
			}
			if f.sw.Value == sw {
				note = "On " + sw + ", the plan " + p.Name + "'s network for test VMs."
				return
			}
		}
		any := false
		for _, n := range f.networks() {
			any = any || n.Switch != ""
		}
		if !any {
			note = "A test VM starts with its network not connected, so it cannot meet the running source server."
		}
		return
	}
	f.planNewVM(c)
	var sw []FvSwitch
	if f.st != nil {
		sw = f.st.Switches
	}
	n := fvNetworkOf(c, f.inv, sw)
	if n == nil {
		if c != nil {
			note = "Choose the network and VLAN: read the source in Discovery to have them filled in."
		}
		return
	}
	if f.netFilled != c.Name && (n.Switch == "" || hasOption(f.sw.Options, n.Switch)) {
		f.netFilled = c.Name
		if n.Switch != "" {
			f.sw.Value = n.Switch
		}
		f.vlan.SetValue(vlanText(n.Vlan))
		for i, m := range n.More {
			if i >= len(f.moreSw) || m.Network == "" {
				continue
			}
			if m.Switch != "" && hasOption(f.moreSw[i].Options, m.Switch) {
				f.moreSw[i].Value = m.Switch
			}
			f.moreVlan[i].SetValue(vlanText(m.Vlan))
		}
	}
	say := func(m FvNet) string {
		s := m.Switch
		if s == "" {
			s = "no matching switch here, choose one"
		}
		if m.Vlan > 0 {
			return s + ", VLAN " + strconv.Itoa(m.Vlan)
		}
		return s + ", no VLAN"
	}
	text := "Suggested from " + n.How + ": " + say(*n)
	for i, m := range n.More {
		if m.Network != "" {
			text += "; adapter " + strconv.Itoa(i+2) + " from " + m.How + ": " + say(m)
		}
	}
	note = text + ". Check it before you create the VM."
}

func vlanText(v int) string {
	if v > 0 {
		return strconv.Itoa(v)
	}
	return ""
}

// netRisk is fvNetRisk: a test VM on an external switch can meet the
// running source with the same name and addresses.
func (f *CopiesFailover) netRisk() (string, string) {
	if f.prod() || f.st == nil {
		return "", ""
	}
	for i, n := range f.networks() {
		if n.Switch == "" {
			continue
		}
		for _, s := range f.st.Switches {
			if s.Name == n.Switch && strings.Contains(strings.ToLower(s.Type), "external") {
				text := n.Switch + " is an external switch"
				if v := FvVlanNumber(n.Vlan); v > 0 {
					text += " (VLAN " + strconv.Itoa(v) + ")"
				}
				if f.adapterCount() > 1 {
					text += " on network adapter " + strconv.Itoa(i+1)
				}
				return text + ". A test VM there has the same computer name and IP addresses as the source server: while the source runs, that causes address conflicts and can reset its computer account in the domain. Choose Not connected or an internal or private switch, unless the source is shut down or this network cannot reach it.", n.Switch
			}
		}
	}
	return "", ""
}

func fvTickOK(t *ui.ConfirmTick) bool {
	return ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt" || t.Checked
}

// whyDisabled is fvWhyDisabled.
func (f *CopiesFailover) whyDisabled() string {
	if f.busy {
		return ""
	}
	chosen := f.checked()
	name := strings.TrimSpace(f.name.Value)
	if len(chosen) == 0 {
		var waiting []string
		for _, c := range f.copies() {
			if c.Busy || !c.Complete {
				waiting = append(waiting, c.Name)
			}
		}
		if len(waiting) > 0 {
			return "Waiting for " + strings.Join(waiting, ", ") + " to finish. The list refreshes by itself and ticks the disks when they are ready."
		}
		return "Tick the disks of the server above."
	}
	rounds := map[string]bool{}
	var writing []string
	for _, n := range chosen {
		c := f.copyNamed(n)
		rounds[c.Round] = true
		if FvCopyWhy(*c) != "" {
			writing = append(writing, n)
		}
	}
	if len(writing) > 0 {
		return "Waiting for " + strings.Join(writing, ", ") + " to finish. All disks of the server are needed."
	}
	if len(rounds) > 1 {
		return "The ticked disks come from different replication rounds. Wait for the round in progress to finish so every disk is from the same moment."
	}
	if miss := f.missing(); len(miss) > 0 && !f.without.Checked {
		belong, are, them := " belongs", "is", "it"
		if len(miss) > 1 {
			belong, are, them = " belong", "are", "them"
		}
		return strings.Join(miss, ", ") + belong + " to this server too and " + are + " not ticked. Tick every disk of the server, or tick the box above to start without " + them + "."
	}
	first := f.copyNamed(chosen[0])
	if f.prod() && f.needsSourceOff(first) && !f.sourceOff.Checked {
		j, _ := f.jobOf(first)
		return "The job " + j.Spec.Name + " is not cut over and its server does not answer. Tick \"The source server is shut down\" if it is off and stays off; the copy is from its last recovery point."
	}
	if f.prod() && f.jobBlocks(first) {
		j, _ := f.jobOf(first)
		return "Production is for after the job is cut over, and " + j.Spec.Name + " is not cut over yet. Choose Test failover, or cut the job over in Replicate servers (or choose Finish cutover by hand there if you already shut the source down)."
	}
	if name == "" {
		return "Type a name for the VM."
	}
	if risk, sw := f.netRisk(); risk != "" && !f.join.Checked {
		return "The test VM would join external switch " + sw + " beside the running source. Choose Not connected, or tick the box under the warning if the source is shut down or the network cannot reach it."
	}
	if !fvTickOK(f.tick) {
		if f.tick.Typed() {
			if f.tick.TypedValue() != "" {
				return "The confirmation does not match the VM name: type " + name + " exactly."
			}
			return "Type " + name + " in \"Type the VM name to confirm\"."
		}
		return "Tick \"I understand\" above the button to create " + name + "."
	}
	return ""
}

// sync is syncFv: what is on, off and warned about.
func (f *CopiesFailover) sync() {
	f.refresh.Disabled = f.busy
	// A tick given for another name is cleared (cfmOk).
	if n := strings.TrimSpace(f.name.Value); !cfmSame(n, f.tick.Expected) || n == "" {
		f.tick.Checked, f.tick.Expected = false, n
	}
	// A tick to start without a disk counts for just the disks it named.
	miss := f.missing()
	if k := strings.Join(miss, "|"); k != f.withoutFor {
		f.without.Checked, f.withoutFor = false, k
	}
	f.without.Hidden, f.without.Text = len(miss) == 0, ""
	if len(miss) > 0 {
		those := "that disk"
		if len(miss) > 1 {
			those = "those disks"
		}
		f.without.Text = "Start the VM without " + strings.Join(miss, ", ") + ". It will not have " + those + "."
	}
	why := f.whyDisabled()
	f.startBtn.Disabled = f.busy || why != ""
	f.why.Text = why
	name := strings.TrimSpace(f.name.Value)
	if name == "" {
		name = "the VM"
	}
	f.tick.Text = "I understand " + name + " is created on this Hyper-V host from the ticked copies"
	f.tick.Hidden = ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt"
	gen2 := f.gen.Value == "2"
	f.uefiRow.Hidden = !gen2
	b := f.boot()
	warn := ""
	if b != nil && b.Generation == 1 && gen2 {
		warn = "The boot disk " + b.Name + " uses BIOS (MBR partitions), so Generation 2 will not start it. Choose Generation 1."
	} else if b != nil && b.Generation == 2 && !gen2 {
		warn = "The boot disk " + b.Name + " uses UEFI (GPT partitions), so Generation 1 will not start it. Choose Generation 2."
	}
	f.genText.Text = warn
	f.genWarn.Base().Hidden = warn == ""
	risk, _ := f.netRisk()
	f.netText.Text, f.netWarn.Hidden = risk, risk == ""
	if risk == "" {
		f.join.Checked = false
	}
	var low []string
	if src := fvSourceOf(b, f.inv); src != nil {
		cp, _ := strconv.ParseFloat(strings.TrimSpace(f.cpus.Value), 64)
		gb, _ := strconv.ParseFloat(strings.TrimSpace(f.memory.Value), 64)
		ad, _ := strconv.ParseFloat(strings.TrimSpace(f.adapters.Value), 64)
		if src.CPUs > 0 && cp < float64(src.CPUs) {
			low = append(low, strings.TrimSpace(f.cpus.Value)+" processors (the source has "+strconv.Itoa(src.CPUs)+")")
		}
		if src.MemoryMB > 0 && gb*1024 < src.MemoryMB-64 {
			low = append(low, strings.TrimSpace(f.memory.Value)+" GB of memory (the source has "+formatBytesShort(src.MemoryMB*1048576)+")")
		}
		if src.Adapters > 0 && ad < float64(src.Adapters) {
			low = append(low, strings.TrimSpace(f.adapters.Value)+" network adapters (the source has "+strconv.Itoa(src.Adapters)+")")
		}
	}
	f.sizeText.Text = ""
	if len(low) > 0 {
		f.sizeText.Text = "Lower than the source: " + strings.Join(low, ", ") + "."
	}
	f.sizeWarn.Base().Hidden = len(low) == 0
	f.cluster.Hidden = !f.clustered || !f.prod()
	blocks := f.jobBlocks(b)
	f.prodMode.Disabled, f.prodMode.Tooltip = blocks, ""
	if blocks {
		if j, _ := f.jobOf(b); j != nil {
			f.prodMode.Tooltip = "Available once " + j.Spec.Name + " is cut over, finished by hand, or its server no longer answers"
		}
		f.testMode.On, f.prodMode.On = true, false
	}
	needOff := f.prod() && f.needsSourceOff(b)
	f.sourceOff.Hidden = !needOff
	if !needOff {
		f.sourceOff.Checked = false
	} else {
		j, _ := f.jobOf(b)
		at := ""
		if w := FmtWhen(b.RecoveryPoint, f.Now(), false); b.RecoveryPoint != "" {
			at = " of " + w
		}
		f.sourceOff.Text = "The source server " + j.Spec.Name + " is shut down and stays off. Its agent does not answer, so this console cannot check; the job is not cut over and the copy is from its recovery point" + at + ". Finish the cutover by hand in Replicate servers once the server answers again, so it stops replicating."
	}
	for _, w := range f.runList.Children {
		ui.Walk(w, func(c ui.Widget) bool {
			if b, ok := c.(*ui.Button); ok && b.Kind != ui.BtnPrimary && strings.HasSuffix(b.Text, "…") {
				b.Disabled = f.busy
			}
			return true
		})
	}
}

// render is renderFv.
func (f *CopiesFailover) render() {
	s := f.st
	if s == nil {
		s = &FvState{}
	}
	f.folder.Text = ""
	if s.Folder != "" {
		f.folder.Text = "Copies in " + s.Folder
	}
	var kids []ui.Widget
	noHV := s.HyperV != nil && !*s.HyperV
	if noHV {
		msg := "This computer has no Hyper-V role or module. Run this on the Hyper-V host that receives the copies, or choose that host as the target."
		if f.target != "" {
			name := "The chosen target"
			if f.rp != nil {
				for _, t := range f.rp.Targets {
					if t.ID == f.target && t.Name != "" {
						name = t.Name
					}
				}
			}
			msg = name + " has no Hyper-V role or module. Choose the Hyper-V host that receives the copies."
		}
		kids = append(kids, fvDanger(msg))
	}
	if s.Error != "" {
		kids = append(kids, fvDanger(s.Error))
	}
	if len(s.Copies) == 0 && s.Folder != "" {
		kids = append(kids, formHelp("No copies here yet. They appear by themselves once a replication round or Send starts writing here."))
	}
	// A ticked disk stays ticked while a round writes it (rule 685).
	kept := map[string]bool{}
	for _, c := range s.Copies {
		if f.chosen[c.Name] && c.Held == "" {
			kept[c.Name] = true
		}
	}
	f.chosen = kept
	f.autoTick()
	for _, c := range s.Copies {
		c := c
		why := FvCopyWhy(c)
		text := c.Name + " (" + formatBytesShort(c.Size) + ", " + FvGenText(c.Generation)
		if when := FmtWhen(c.RecoveryPoint, f.Now(), false); when != "" {
			text += ", recovery point " + when
		}
		if c.Verified {
			text += ", verified"
		}
		text += ")"
		if why != "" {
			text += ": " + why
		}
		cb := ui.NewCheckbox(text, f.chosen[c.Name], func(on bool) {
			f.touched = true
			if on {
				f.chosen[c.Name] = true
			} else {
				delete(f.chosen, c.Name)
			}
			f.chosenChanged()
			f.relayout()
		})
		cb.Wrap, cb.Disabled = true, why != "" && !f.chosen[c.Name]
		quietTick(cb)
		cb.Side, cb.Gap, cb.Height = 15, 8, 17
		gap := 8.0
		if len(kids) == 0 {
			gap = 0 // the row's own gap stands above it
		}
		kids = append(kids, mvTopPx(gap, cb))
	}
	if len(s.Copies) > 0 {
		kids = append(kids, mvTopPx(10, formHelp("Tick every disk of the server, boot disk first in the list. All of them must come from the same round. Finished disks are ticked for you, and a disk that is still being written unlocks by itself when its round finishes.")))
	}
	f.copiesBox.Children = kids
	f.form.Hidden = len(s.Copies) == 0 || noHV
	opts := f.switchOptions()
	cur := f.sw.Value
	f.sw.Options = opts
	if !hasOption(opts, cur) {
		f.sw.Value = ""
	}
	f.fillNetwork()
	f.renderRuns(s.Failovers)
	f.renderNext(s.Failovers)
	f.sync()
}

func fvDanger(text string) ui.Widget {
	l := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	b := ui.VBox(0, l)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fdecea"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#f1b5ae"), ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Sym(8, 12)}
	}
	return b
}

var fvTestSteps = []string{
	"Open its Console here (or connect to %s in Hyper-V Manager). It has no network unless you chose a switch for it.",
	"Sign in and check that the server started cleanly: its services and applications run and its data is there.",
	"Windows shows \"not activated\" while it is isolated: that is expected. Do not activate the test VM.",
	"When you have seen enough, choose End test. The test VM and its test disks are removed, and replication catches up by itself.",
}

// renderRuns is the VMs started from copies list (#fvList).
func (f *CopiesFailover) renderRuns(list []FvRun) {
	f.runList.Children = nil
	for _, r := range list {
		r := r
		test := r.Mode == "test"
		what := "production VM"
		tone := ui.ToneGood
		if test {
			what, tone = "test failover on differencing disks", ui.ToneWarn
		}
		text := what + " from " + strings.Join(r.Copies, ", ")
		if r.RecoveryPoint != "" {
			text += ", recovery point " + FmtWhen(r.RecoveryPoint, f.Now(), false)
		}
		if r.NotStarted {
			text += ". Created " + FmtWhen(r.Started, f.Now(), false) + ", not started by the application."
		} else {
			text += ". Started " + FmtWhen(r.Started, f.Now(), false) + "."
		}
		head := ui.Text(r.Name+": ", 12.5, ui.WeightBold, tone)
		line := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneText)
		line.Wrap, line.Grow, line.Shrink = true, 1, true
		top := ui.HBox(0, head, line)
		kids := []ui.Widget{top}
		var acts []ui.Widget
		if !test && f.Jobs != nil && f.Jobs.after != nil {
			if w := f.Jobs.rbSlot(r.Name); w != nil {
				acts = append(acts, w)
			}
		}
		if test {
			steps := ui.VBox(3)
			for i, s := range fvTestSteps {
				if i == 0 {
					s = strings.Replace(s, "%s", r.Name, 1)
				}
				l := ui.Text(strconv.Itoa(i+1)+". "+s, 12, ui.WeightNormal, ui.ToneText)
				l.Wrap = true
				steps.Children = append(steps.Children, l)
			}
			steps.Style.Padding = ui.Insets{Left: 14}
			kids = append(kids, steps)
		}
		if r.VMID != "" && f.Jobs != nil {
			t := ConsoleTarget{Platform: "hyperv", ID: r.VMID, Name: r.Name, Host: f.hostName()}
			acts = append(acts, ui.SecondaryButton("Console", "", func() {
				if f.ctx != nil {
					f.Jobs.Consoles().Open(f.ctx, t)
				}
			}))
		}
		label := "Release the copies…"
		if test {
			label = "End test: remove the test VM…"
		}
		end := ui.SecondaryButton(label, "", func() { f.end(r) })
		end.Disabled = f.busy
		acts = append(acts, end)
		row := ui.HBox(8, acts...)
		row.Align = ui.AlignCenter
		kids = append(kids, ui.HBox(0, row, ui.Spacer()))
		item := ui.VBox(6, kids...)
		item.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{BorderW: 1, Border: x.Theme.Line, Radius: 8, Padding: ui.Sym(8, 10)}
		}
		f.runList.Children = append(f.runList.Children, item)
	}
	f.running.Hidden = len(list) == 0
}

// renderNext is renderFvNext: what to do after each step.
func (f *CopiesFailover) renderNext(list []FvRun) {
	var prod, test *FvRun
	for i := range list {
		if list[i].Mode != "test" && prod == nil {
			prod = &list[i]
		}
		if list[i].Mode == "test" && test == nil {
			test = &list[i]
		}
	}
	f.next.Children = nil
	add := func(title, text, tool, label string) {
		t := ui.Text(title, 12.5, ui.WeightBold, ui.ToneText)
		p := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneText)
		p.Wrap = true
		f.next.Children = append(f.next.Children, t, p)
		if tool != "" {
			b := ui.SecondaryButton(label, "", func() {
				if f.OpenTool != nil {
					f.OpenTool(tool)
				}
			})
			f.next.Children = append(f.next.Children, ui.HBox(0, b, ui.Spacer()))
		}
	}
	switch {
	case prod != nil:
		add("Next: finish the move of "+prod.Name, "Sign in to "+prod.Name+" and, inside it, run this application: Prepare and fix up, Check what needs fixing. It puts back the IP settings, removes the old network adapters and VMware Tools, brings data disks online and shows how to activate Windows for its license type. Then check the applications, DNS and backups.", "guest", "Open Prepare and fix up")
	case test != nil:
		add("Test VM: "+test.Name, "Follow the checklist above, then End test. Replication into the copies waits until then.", "", "")
	case f.lastEnded != "":
		add("Next: cut over", "The test of "+f.lastEnded+" has ended. When it looked right, cut the job over in Replicate servers (the last changes are sent and checked). Then come back here: the copies refresh by themselves, choose Production, and the VM is built with the source's processors, memory and adapters.", "replicate", "Open Replicate servers")
	}
	f.next.Hidden = len(f.next.Children) == 0
}

// end is End test or Release the copies, in the shared confirmation.
func (f *CopiesFailover) end(r FvRun) {
	if f.ctx == nil {
		return
	}
	ending := r.Mode == "test"
	d := migrateDialog{
		Path: "/api/repl/failover" + f.targetQuery(false), Field: "confirm",
		Body: map[string]any{"action": "end", "id": r.ID}, Expected: r.Name, Label: "Type the VM's name",
		After: func() {
			f.lastEnded = ""
			if ending {
				f.lastEnded = r.Name
				f.say(r.Name+": the test VM and its test disks were removed. Replication catches up on its next round.", false)
			} else {
				f.say(r.Name+": the copies are released.", false)
			}
			f.load(false, false)
			f.relayout()
		},
		Failed: func(e string) { f.say(e, true); f.relayout() },
	}
	if ending {
		d.Title, d.Button = "End the test of "+r.Name, "End test"
		d.Paras = []string{"The test VM " + r.Name + " and its test disks are removed. Replication catches up on its next round."}
		d.Understand = "I understand the test VM " + r.Name + " and its test disks are removed"
	} else {
		d.Title, d.Button = "Release the copies of "+r.Name, "Release the copies"
		d.Paras = []string{"The copies are released and replication can write into them again. The production VM is not changed."}
		d.Understand = "I understand the copies of " + r.Name + " are released for replication"
	}
	openMigrateDialog(f.ctx, f.api, f.onUI, f.relayout, d)
}

// askStart is Create the VM: cfmAsk, then fvStartNow.
func (f *CopiesFailover) askStart() {
	nm := strings.TrimSpace(f.name.Value)
	text := "This creates the test VM " + nm + " on differencing disks; the copies are not changed. Replication into them waits until you end the test."
	if f.prod() {
		text = "This creates the production VM " + nm + " on this Hyper-V host from the ticked copies. Replication into them waits until you release them."
	}
	cfmAsk(f.ctx, "Create "+nm, []string{text}, "Create the VM", f.startNow)
}

// StartRequest is fvStartNow's request, or a refusal to show.
func (f *CopiesFailover) StartRequest() (map[string]any, string) {
	cpus, err1 := strconv.ParseFloat(strings.TrimSpace(f.cpus.Value), 64)
	gb, err2 := strconv.ParseFloat(strings.TrimSpace(f.memory.Value), 64)
	vlan := strings.TrimSpace(f.vlan.Value)
	if err1 != nil || cpus < 1 || cpus > 240 {
		return nil, "Type 1 to 240 virtual processors."
	}
	if err2 != nil || gb < 0.5 || gb > 12288 {
		return nil, "Type the memory in GB, at least 0.5."
	}
	vlanN := 0
	if vlan != "" {
		n, err := strconv.Atoi(vlan)
		if err != nil || len(vlan) > 4 || strings.ContainsAny(vlan, "+-") {
			return nil, "Type the VLAN as a number from 1 to 4094, or leave it blank."
		}
		vlanN = n
	}
	name := strings.TrimSpace(f.name.Value)
	gen, _ := strconv.Atoi(f.gen.Value)
	mode := "test"
	if f.prod() {
		mode = "production"
	}
	secure := "off"
	if gen == 2 {
		secure = f.secure.Value
	}
	req := map[string]any{"mode": mode, "name": name, "copies": f.checked(), "generation": gen, "cpus": cpus, "memoryMB": math.Round(gb * 1024),
		"secureBoot": secure, "tpm": gen == 2 && f.tpm.Checked, "switch": f.sw.Value, "vlan": vlanN, "start": f.startVM.Checked}
	if risk, _ := f.netRisk(); risk != "" && f.join.Checked {
		req["joinNetwork"] = true
	}
	// Files of this job in the folder that are left out on purpose: confirmed
	// above, or of a disk that the job no longer has.
	if b := f.boot(); b != nil && b.Job != "" {
		var out []string
		for _, c := range f.copies() {
			if c.Job == b.Job && !f.chosen[c.Name] {
				out = append(out, c.Name)
			}
		}
		if len(out) > 0 {
			req["without"] = out
		}
	}
	adText := strings.TrimSpace(f.adapters.Value)
	if adText == "" {
		adText = "1"
	}
	adapters, err := strconv.ParseFloat(adText, 64)
	if err != nil || adapters < 1 || adapters > 8 {
		return nil, "Type 1 to 8 network adapters."
	}
	if adapters > 1 {
		req["adapters"] = adapters
		var nets []map[string]any
		for _, n := range f.networks() {
			if n.Vlan != "" && FvVlanNumber(n.Vlan) == 0 {
				return nil, "Type each VLAN as a number from 1 to 4094, or leave it blank."
			}
			nets = append(nets, map[string]any{"switch": n.Switch, "vlan": FvVlanNumber(n.Vlan)})
		}
		req["networks"] = nets
	}
	if mode == "production" && !f.cluster.Hidden && f.cluster.Checked {
		req["cluster"] = true
	}
	if mode == "production" && f.timeSyncOff(f.boot()) {
		req["timeSyncOff"] = true
	}
	return req, ""
}

func (f *CopiesFailover) startNow() {
	req, bad := f.StartRequest()
	if bad != "" {
		f.say(bad, true)
		f.relayout()
		return
	}
	name := req["name"].(string)
	start := req["start"].(bool)
	test := req["mode"] == "test"
	f.busy = true
	f.sync()
	f.say("Creating the VM. This can take a minute.", false)
	f.relayout()
	body := map[string]any{"action": "start", "request": req, "confirm": f.tick.Value()}
	if ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt" {
		body["confirm"] = name
	}
	api, path := f.api, "/api/repl/failover"+f.targetQuery(false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out struct {
			Failover struct {
				ClusterResult string   `json:"clusterResult"`
				Notes         []string `json:"notes"`
			} `json:"failover"`
		}
		err := api.Post(ctx, path, body, &out)
		f.onUI(func() {
			f.busy = false
			if err != nil {
				f.say(err.Error(), true)
			} else {
				f.tick.Checked = false
				f.forgetNetwork()
				f.lastEnded = ""
				msg := name + " was created"
				if start {
					msg += " and started"
				}
				until := "release them"
				if test {
					until = "end the test"
				}
				msg += ". Replication into its copies waits until you " + until + "."
				cr := out.Failover.ClusterResult
				if strings.HasPrefix(cr, "CLUSTER-ROLE-ADDED") {
					msg += " It is highly available in the failover cluster."
				} else if cr != "" {
					msg += " It was not made highly available: " + strings.TrimSpace(strings.TrimPrefix(cr, "CLUSTER-ROLE-FAILED")) + " Add it in Failover Cluster Manager (Configure Role, Virtual Machine)."
				}
				if len(out.Failover.Notes) > 0 {
					msg += " " + strings.Join(out.Failover.Notes, " ")
				}
				f.say(msg, false)
			}
			f.load(false, false)
			f.relayout()
		})
	}()
}

func (f *CopiesFailover) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (f *CopiesFailover) Layout(x *ui.Ctx, rc ui.Rect) {
	f.ctx = x
	f.Bounds = rc
	f.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (f *CopiesFailover) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &f.Node) }

func (f *CopiesFailover) Event(*ui.Ctx, *ui.Event) bool { return false }
