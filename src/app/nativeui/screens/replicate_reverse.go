package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Protect in reverse and fail back (rvOpen, rule 224): after a cutover the
// new machine replicates back to the original server, which boots failback
// media whose receiver writes only the original's own disks. A guided
// return (rvGuideRender) walks the owner's reports, the write freeze, the
// one restart of the original and the client check, all through
// /api/repl/reverse.

// RvPlan is POST /api/repl/reverse plan's answer.
type RvPlan struct {
	Job         string `json:"job"`
	Server      string `json:"server"`
	ReverseName string `json:"reverseName"`
	CommonPoint string `json:"commonPoint"`
	GuidedWhy   string `json:"guidedWhy"`
	TakeoverKey any    `json:"takeoverKey"`
	Disks       []struct {
		Label  string `json:"label"`
		Source string `json:"source"`
		System bool   `json:"system"`
		Size   int64  `json:"size"`
		Target string `json:"target"`
	} `json:"disks"`
	Open *RvRecord `json:"open"`
}

// RvPreview is an owner's report as the console read it.
type RvPreview struct {
	Report        string `json:"report"`
	Owner         string `json:"owner"`
	Rollback      string `json:"rollback"`
	OriginalID    string `json:"originalID"`
	ReplacementID string `json:"replacementID"`
	Digest        string `json:"digest"`
	Changes       struct {
		New, Changed, Deleted, Renamed, Permissions, Shares, Writes int
	} `json:"changes"`
	Loss     RvLoss   `json:"loss"`
	Problems []string `json:"problems"`
	Details  []string `json:"details"`
}

var rvStageNames = map[string]string{"review": "Compare changes", "seeding": "Find the reverse job", "copying": "Copy and freeze", "starting": "Check ownership", "client": "Test client access", "protection": "Restore protection", "complete": "Protection restored", "cancelled": "Return canceled"}

var rvTargets = [][3]string{{"physical", "A physical server", "Or a VMware VM that boots from a CD/DVD image"}, {"hyperv", "A Hyper-V VM", "Boots the media in its own DVD drive"}, {"scale", "A Scale HyperCore VM", "VirtIO drivers are added to the media"}, {"nutanix", "A Nutanix AHV VM", "VirtIO drivers are added to the media"}, {"proxmox", "A Proxmox VE VM", "VirtIO drivers are added to the media"}}

// rvInv is one inventory or report being supplied.
type rvInv struct{ raw string }

// rvGuide is the guided return's inputs for one record version.
type rvGuide struct {
	key      string
	fields   rcFields
	raw      string
	template map[string]any
	preview  *RvPreview
	assembly map[string]*rvInv
	form     rcFields
	extra    map[string]*rvInv
}

type rvWin struct {
	r          *Replicate
	agent, job string
	plan       *RvPlan
	record     *RvRecord
	err        string
	step       int
	busy       bool
	building   bool
	closed     bool
	logs       []string
	target     string
	drivers    string
	address    string
	setup      rcFields
	setupInv   *rvInv
	setupExtra *rvInv
	guide      *rvGuide
	timer      *time.Timer
	iso        *isoWin

	d       *ui.Drawer
	stepper *ui.Stepper
	box     *ui.Box
	why     *ui.Label
	back    *ui.Button
	next    *ui.Button
}

// openReverse is rvOpen.
func (r *Replicate) openReverse(agent, job string) *rvWin {
	if r.ctx == nil {
		return nil
	}
	v := &rvWin{r: r, agent: agent, job: job, target: "physical", setup: rcFields{}, setupInv: &rvInv{}, setupExtra: &rvInv{raw: `{"objects":[],"writes":[]}`}}
	v.stepper = ui.NewStepper("Check", "Failback media", "Connect the original", "Protecting")
	v.stepper.OnPick = func(i int) {
		if !v.busy && !v.building && i <= v.step {
			v.step = i
			v.render()
		}
	}
	v.box = ui.VBox(10)
	v.why = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	v.why.Wrap = true
	v.back = ui.SecondaryButton("Back", "", func() {
		if v.step > 0 {
			v.step--
			v.err = ""
			v.render()
		}
	})
	v.next = ui.PrimaryButton("Next", v.onNext)
	step := ui.NewScroll(v.box)
	step.Between = wizardStepH
	foot := ui.NewWizardFooter(v.next)
	foot.Children = []ui.Widget{v.back, grow(v.why), v.next}
	v.d = ui.NewDrawer("Protect in reverse", ui.VBox(8.4, v.stepper, spaceOver(8, 0, step), foot)).Center(960)
	v.d.OnClose = func() {
		v.closed = true
		if v.timer != nil {
			v.timer.Stop()
		}
		r.rvRedraw = nil
	}
	v.d.Open(r.ctx)
	r.rvRedraw = func() {
		if v.guide != nil && !v.busy && v.record != nil && v.record.Guided != nil && v.record.Guided.Step == "copying" {
			v.render()
		}
	}
	v.render()
	v.load(func() {
		if v.record != nil {
			switch {
			case v.record.State == "protecting":
				v.step = 3
			case v.record.Media != "":
				v.step = 2
			default:
				v.step = 1
			}
			if v.record.State == "protecting" || v.record.Guided != nil && v.record.State == "done" {
				return
			}
		}
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			var p RvPlan
			err := r.api.Post(ctx, "/api/repl/reverse", map[string]any{"action": "plan", "agent": agent, "job": job}, &p)
			r.onUI(func() {
				if v.closed {
					return
				}
				if err != nil {
					if v.record == nil {
						v.err = err.Error()
					}
				} else {
					v.plan = &p
					if p.Open != nil {
						v.record = p.Open
					}
				}
				v.render()
			})
		}()
	})
	return v
}

// load is rvLoad.
func (v *rvWin) load(done ...func()) {
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		var data rvReply
		err := v.r.api.Get(ctx, "/api/repl/reverse", &data)
		v.r.onUI(func() {
			if v.closed {
				return
			}
			if err != nil {
				v.err = err.Error()
				v.render()
				return
			}
			var rec, past *RvRecord
			for i := range data.Records {
				x := &data.Records[i]
				if x.Agent != v.agent || x.Job != v.job {
					continue
				}
				if rec == nil && x.State != "done" && x.State != "cancelled" {
					rec = x
				} else if past == nil && (x.Media != "" || x.State == "done" && x.Guided != nil) {
					past = x
				}
			}
			if rec == nil {
				rec = past
			}
			if rec != nil {
				v.record = rec
			} else if v.record != nil && v.record.Guided != nil && v.record.State != "cancelled" {
				v.record, v.guide, v.step, v.plan = nil, nil, 0, nil
				v.err = "Reopen the return to check the current operation."
			}
			v.building = rec != nil && data.Building[rec.ID]
			v.logs = nil
			if rec != nil {
				v.logs = data.Logs[rec.ID]
			}
			for _, f := range done {
				f()
			}
			v.render()
			if rec != nil && rec.Guided != nil && rec.Guided.Step == "starting" && isoWaiting(rec.Access) {
				return
			}
			if v.timer != nil {
				v.timer.Stop()
			}
			if v.building {
				v.timer = time.AfterFunc(2*time.Second, func() { v.r.onUI(func() { v.load() }) })
			}
		})
	}()
}

// post is rvPost.
func (v *rvWin) post(body map[string]any, done func(rvReply)) {
	if v.busy {
		return
	}
	v.busy, v.err = true, ""
	v.render()
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 10*time.Minute)
		defer c()
		var out rvReply
		err := v.r.api.Post(ctx, "/api/repl/reverse", body, &out)
		v.r.onUI(func() {
			if v.closed {
				return
			}
			v.busy = false
			if err != nil {
				v.err = err.Error()
				v.render()
				return
			}
			if out.Record != nil {
				v.record = out.Record
			}
			if out.Warning != "" {
				v.err = out.Warning
			}
			if done != nil {
				done(out)
			}
			v.load()
			go v.r.load()
		})
	}()
}

func (v *rvWin) closeNow() {
	if v.d != nil {
		if o := v.d.Overlay(); o != nil && o.Dismiss != nil {
			o.Dismiss()
		}
	}
}

// openJob closes the window and picks a job in the list.
func (v *rvWin) openJob(job string, cut bool) {
	v.closeNow()
	v.r.list.Selected = "j|" + v.agent + "|" + job
	v.r.showPane()
	v.r.relayout()
	if cut {
		v.r.cutOpen("j|"+v.agent+"|"+job, false)
	}
}

func (v *rvWin) setStepper(names []string, current int, done func(int) bool) {
	if len(v.stepper.Steps) != len(names) || v.stepper.Steps[0].Name != names[0] {
		v.stepper.Steps = nil
		for _, n := range names {
			v.stepper.Steps = append(v.stepper.Steps, &ui.WizardStep{Name: n})
		}
	}
	for i, s := range v.stepper.Steps {
		switch {
		case i == current:
			s.State = ui.StepCurrent
		case done(i):
			s.State = ui.StepDone
		case i < current:
			s.State = ui.StepOpen
		default:
			s.State = ui.StepTodo
		}
	}
}

func rvDiskText(d struct {
	Label  string `json:"label"`
	Source string `json:"source"`
	System bool   `json:"system"`
	Size   int64  `json:"size"`
	Target string `json:"target"`
}) string {
	s := d.Label
	if s == "" {
		s = d.Source
	}
	if d.System {
		s += " (Windows starts from it)"
	}
	s += ", " + BytesShort(float64(d.Size))
	if d.Target != "" {
		s += " → " + d.Target
	}
	return s
}

// render is rvRender.
func (v *rvWin) render() {
	if v.closed {
		return
	}
	r := v.record
	kids := []ui.Widget{}
	next, nextOff, why := "Next", false, ""
	title := "Protect in reverse"
	if v.plan != nil {
		title += ": " + v.plan.Job
	}
	v.d.SetTitle(title)
	v.setStepper([]string{"Check", "Failback media", "Connect the original", "Protecting"}, v.step, func(i int) bool { return i < v.step })
	v.back.Hidden = false
	if v.err != "" {
		kids = append(kids, rcProblem(v.err))
	}
	finish := func() {
		v.box.Children = kids
		v.next.Text, v.next.Disabled = next, nextOff
		v.back.Disabled = v.step == 0 || v.busy
		v.why.Text = why
		v.r.relayout()
	}
	if r != nil && r.State == "media" && r.PartialMedia {
		m := r.Message
		if m == "" {
			m = "The failback media is incomplete."
		}
		cleanup := ui.PrimaryButton("Delete incomplete media", func() {
			rev := int64(0)
			if r.Guided != nil {
				rev = r.Guided.Version
			}
			v.post(map[string]any{"action": "deletemedia", "id": r.ID, "revision": rev}, func(rvReply) { v.step = 1 })
		})
		cleanup.Disabled = v.busy || v.building
		kids = append(kids, rcProblem(m), formHelp("Do not boot from this file. Eject it, delete the incomplete media and write a new copy. "+r.Media), ui.HBox(8, cleanup))
		next, nextOff = "Next", true
		v.back.Disabled = true
		finish()
		v.back.Disabled = true
		return
	}
	if r != nil && r.Guided != nil && (v.step >= 2 || r.State == "protecting" || r.State == "done" || r.State == "cancelled" || r.Guided.Step != "review") {
		kids = append(kids, v.guideRender(r)...)
		next, nextOff = "Close", v.busy
		finish()
		v.back.Disabled = true
		return
	}
	if r != nil && (r.State == "done" || r.State == "cancelled") && r.Media != "" {
		dm := ui.PrimaryButton("Delete the failback media", func() { v.post(map[string]any{"action": "deletemedia", "id": r.ID}, nil) })
		dm.Disabled = v.busy
		kids = append(kids, formHelp("This reverse protection has ended, but its failback media is still on disk: "+r.Media+". It holds the receiver’s key and pairing code. Eject it from the server or VM that has it attached, then delete it."), ui.HBox(8, dm))
		v.step = 3
		v.setStepper([]string{"Check", "Failback media", "Connect the original", "Protecting"}, 3, func(i int) bool { return i < 3 })
		next = "Close"
		finish()
		v.back.Disabled = true
		return
	}
	switch v.step {
	case 0:
		switch {
		case v.plan == nil && v.err == "":
			kids = append(kids, formHelp("Reading the new machine’s disks…"))
			nextOff = true
		case v.plan != nil:
			p := v.plan
			kids = append(kids, formHelp(p.Server+" can send changes back to the original server. Review the matching disk identities and keep the original isolated during the copy."))
			for _, d := range p.Disks {
				kids = append(kids, ui.Text("•  "+rvDiskText(d), 12.5, ui.WeightNormal, ui.ToneText))
			}
			if p.ReverseName != "" {
				kids = append(kids, formHelp("The reverse job is named "+p.ReverseName+"."))
			}
			if p.CommonPoint != "" {
				kids = append(kids, formHelp("Guided return · Shared point "+FmtWhen(p.CommonPoint, v.r.Now(), true)+"."))
				if r == nil {
					kids = append(kids, v.takeoverFields()...)
					next, nextOff = "Record takeover", v.busy
					if v.busy {
						next = "Saving…"
					}
				} else if r.Guided != nil && r.Guided.Takeover != nil {
					kids = append(kids, kvGrid([][2]string{{"Takeover ticket", r.Guided.Takeover.Report}, {"Fallback", r.Guided.Takeover.Rollback}}))
				}
			} else if p.GuidedWhy != "" {
				kids = append(kids, formHelp("Operator-managed return · "+p.GuidedWhy+". Check both copies and reconcile all changes independently before using reverse protection."))
				if r == nil {
					f := v.setup
					kids = append(kids, rcInput(f, "reference", "Reconciliation ticket"),
						rcTick(f, "sole", "Only the replacement serves clients and the original is isolated.", nil),
						rcTick(f, "protected", "I reconciled the changes independently and protected the fallback.", nil),
						rcNameTick(f, p.Server, "I understand "+p.Server+" stays the server clients use while the way back is built"))
				}
			}
		default:
			nextOff = true
		}
	case 1:
		if r != nil && r.Guided != nil && r.Guided.Takeover != nil {
			t := r.Guided.Takeover
			kids = append(kids, kvGrid([][2]string{{"Takeover ticket", t.Report}, {"Protected fallback", t.Rollback}, {"Writer", "Replacement · " + r.Server}}))
			if !v.building && r.Media == "" {
				kids = append(kids, formHelp("Takeover saved. Close and reopen this job when you are ready to prepare the return."))
				rec := r
				kids = append(kids, ui.NewLinkButton("Cancel a mistaken takeover record", func() {
					cf := rcFields{}
					var close func()
					b := ui.PrimaryButton("Cancel this record", func() {
						v.post(map[string]any{"action": "cancel", "id": rec.ID, "revision": rec.Guided.Version, "reference": cf.str("reference")}, nil)
						close()
					})
					d := ui.NewDrawer("Cancel a mistaken takeover record", ui.VBox(10, rcInput(cf, "reference", "Owner’s correction reference")), b)
					d.Width = 520
					close = d.Open(v.r.ctx)
				}))
			}
		}
		kids = append(kids, formHelp("What is the original server? It boots this media instead of its own Windows while it receives the copy."))
		pinned := r != nil && r.Access != nil
		if pinned {
			v.target = "hyperv"
		}
		var choices []*ui.Choice
		var ids []string
		sel := -1
		for _, t := range rvTargets {
			if pinned && t[0] != "hyperv" {
				continue
			}
			if v.target == t[0] {
				sel = len(ids)
			}
			ids = append(ids, t[0])
			choices = append(choices, &ui.Choice{Title: t[1], Desc: t[2], Disabled: v.busy || v.building})
		}
		grid := ui.NewChoiceGrid(choices...)
		grid.Selected = sel
		grid.OnPick = func(i int) { v.target = ids[i]; v.render() }
		kids = append(kids, grid)
		drv := formInput("", 0)
		drv.Value = v.drivers
		drv.OnChange = func(s string) { v.drivers = s }
		note := formHelp("")
		note.Hidden = true
		browse := PathBrowse(v.r.api, v.r.onUI, drv, note, PathPick{Append: true})
		kids = append(kids, endRow(grow(formField("Driver folders for its Windows PE, separated by ; (optional)", drv)), browse), note)
		if v.building {
			kids = append(kids, formHelp("Writing the failback media…"))
		}
		if r != nil && r.Media != "" {
			kids = append(kids, copyAfter(rdyText("Media: "+r.Media, ui.ToneText).(*ui.Label), r.Media, "path"))
		} else if r != nil && r.Message != "" {
			kids = append(kids, rcProblem(r.Message))
		}
		if len(v.logs) > 0 {
			lg := v.logs
			if len(lg) > 12 {
				lg = lg[len(lg)-12:]
			}
			log := newLogPane("Log", v.r.api, func() *ui.Ctx { return v.r.ctx }, v.r.onUI)
			log.text.MinH, log.text.MaxH = 78, 360
			log.set(lg)
			kids = append(kids, log.box)
		}
		switch {
		case r != nil && r.Media != "" && !v.building:
			next = "Next"
		case v.building:
			next = "Writing…"
		default:
			next = "Write failback media"
		}
		nextOff = v.busy || v.building
	case 2:
		kids = append(kids, formHelp("Boot the original server from the failback media (its CD/DVD drive, or the virtual drive of its controller) and press a key when it asks to start from the disc. It shows its address and waits. Its own Windows is not changed until the copy runs."))
		ai := formInput("", 0)
		ai.Value = v.address
		ai.OnChange = func(s string) { v.address = s }
		kids = append(kids, formField("Its address, if it is on another network (optional)", ai))
		next, nextOff = "Connect and protect", v.busy
		if v.busy {
			next = "Connecting…"
		}
		if r == nil || r.Media == "" {
			why = "Write the failback media first."
		}
	default:
		if r != nil && r.State == "protecting" {
			kids = append(kids, v.protecting(r)...)
		} else if r != nil && r.State == "done" {
			kids = append(kids, formHelp("Failed back. The failback media was deleted."))
		}
		next = "Close"
	}
	finish()
}

func (v *rvWin) protecting(r *RvRecord) []ui.Widget {
	rn := r.ReverseName
	if rn == "" && v.plan != nil {
		rn = v.plan.ReverseName
	}
	if rn == "" {
		rn = "the reverse job"
	}
	kids := []ui.Widget{formHelp(r.Server + " replicates to the original at " + r.Receiver + ". To fail back, cut over " + rn + " in its row: the new machine is shut down after the last changes. Then choose Finish: the original restarts from its own disks and the failback media is deleted.")}
	if r.Message != "" {
		kids = append(kids, formHelp(r.Message))
	}
	open := ui.SecondaryButton("Open the reverse job", "", func() { v.openJob(r.ReverseJob, false) })
	fb := ui.PrimaryButton("Fail back…", func() { v.openJob(r.ReverseJob, true) })
	after := func() { v.load(); go v.r.load() }
	fin := ui.SecondaryButton("Finish", "", func() {
		v.r.confirmWith("Finish failing back", "Finish", []string{"The original server restarts from its own disks and the failback media is deleted. " + r.Server + " must be shut down first, so the two never run at once."},
			"I understand "+r.Server+" is shut down and the original starts now", "/api/repl/reverse", map[string]any{"action": "finish", "id": r.ID, "confirm": r.Server}, after)
	})
	fin.Tooltip = "After failing back and once " + r.Server + " is shut down: restarts the original from its own disks, deletes the failback media and closes this reverse protection."
	row := []ui.Widget{open, fb, fin}
	if r.ReceiverGone {
		kids = append(kids, formHelp("The failback media at "+r.Receiver+" did not answer when Finish asked it to restart the original, so nothing was closed. If the original is still on the failback media, check its network and choose Finish again."))
		own := ui.SecondaryButton("Finish: the original already started…", "", func() {
			v.r.confirmWith("Finish: the original already started", "Finish", []string{"Use this only when the original server already runs Windows from its own disks. The failback media is deleted and this protection is closed; the original is not asked to restart."},
				"I understand the original already started from its own disks and "+r.Server+" is shut down", "/api/repl/reverse", map[string]any{"action": "finish", "id": r.ID, "startedOwn": true, "confirm": r.Server}, after)
		})
		own.Tooltip = "Only when the original already runs from its own disks: closes this protection and deletes the failback media without asking the original to restart."
		row = append(row, own)
	}
	cn := ui.SecondaryButton("Stop reverse protection", "", func() {
		v.r.askCfm("Stop reverse protection?", []string{"The failback media is deleted. The reverse job stays in the list until you delete it."}, "Stop", true, func() {
			v.post(map[string]any{"action": "cancel", "id": r.ID}, nil)
		})
	})
	cn.Tooltip = "Deletes the failback media. The reverse job stays until you delete it."
	row = append(row, cn)
	for _, b := range row {
		b.(*ui.Button).Disabled = v.busy
	}
	bar := ui.HBox(8, row...)
	bar.Wrap = true
	return append(kids, bar)
}

// onNext is rvNext's click.
func (v *rvWin) onNext() {
	r := v.record
	switch {
	case v.step == 0:
		if v.plan != nil && v.plan.CommonPoint != "" && r == nil {
			v.r.askCfm("Record the takeover of "+v.plan.Server+"?", []string{"This records that " + v.plan.Server + " is the server clients use now."}, "Record", false, v.saveTakeover)
			return
		}
		if v.plan != nil && v.plan.GuidedWhy != "" && r == nil {
			m := v.setup
			if !m.on("sole") || !m.on("protected") || strings.TrimSpace(m.str("reference")) == "" || !strings.EqualFold(m.str("confirm"), v.plan.Server) {
				v.why.Text = rcTickWhy("Confirm the operator review and enter the ticket and replacement name.", "Tick every confirmation and enter the ticket.")
				v.r.relayout()
				return
			}
		}
		v.step = 1
		v.render()
	case v.step == 1:
		if r != nil && r.Media != "" && !v.building {
			v.step = 2
			v.render()
			return
		}
		var drivers []string
		for _, d := range strings.Split(v.drivers, ";") {
			if d = strings.TrimSpace(d); d != "" {
				drivers = append(drivers, d)
			}
		}
		id, rev := "", int64(0)
		if r != nil {
			id = r.ID
			if r.Guided != nil {
				rev = r.Guided.Version
			}
		}
		f := v.setup
		v.post(map[string]any{"action": "media", "agent": v.agent, "job": v.job, "reference": f.str("reference"), "sole": f.on("sole"), "protected": f.on("protected"), "confirm": f.str("confirm"),
			"id": id, "revision": rev, "guided": v.plan != nil && v.plan.CommonPoint != "", "target": v.target, "drivers": drivers}, nil)
	case v.step == 2 && r != nil && r.Guided != nil:
		v.render()
	case v.step == 2:
		id := ""
		if r != nil {
			id = r.ID
		}
		v.post(map[string]any{"action": "connect", "id": id, "address": v.address}, func(rvReply) { v.step = 3 })
	default:
		v.closeNow()
	}
}

// takeoverFields is rvTakeoverFields.
func (v *rvWin) takeoverFields() []ui.Widget {
	f := v.setup
	kids := []ui.Widget{rcHead("Record who owns the workload"),
		formHelp("Use the inventory of the last shared point from a protected read-only copy. The console retains its fingerprint and references. This step writes no server data."),
		rcGrid(rcInput(f, "owner", "Owner"), rcInput(f, "report", "Takeover ticket"), rcInput(f, "rollback", "Protected fallback reference"), rcInput(f, "originalID", "Original hardware or VM ID"), rcInput(f, "replacementID", "Replacement hardware or VM ID")),
		ui.NewLinkButton("Which items should I include?", func() {
			tpl := map[string]any{"objects": []any{map[string]any{"kind": "file", "id": "", "name": "", "sha256": "", "accessSHA256": ""}}, "writes": []any{}}
			body := []ui.Widget{formHelp("Include every file and share in scope. Use a stable ID, name, SHA-256 of its content or definition, and SHA-256 of its access rules. Include the ID and result hash of each committed transaction, or an empty list if there are none.")}
			body = append(body, v.rcDocument(tpl, "Inventory template", "SIMM-inventory.json")...)
			d := ui.NewDrawer("Which items should I include?", ui.VBox(10, body...))
			d.Width = 620
			d.Open(v.r.ctx)
		})}
	kids = append(kids, v.inventoryEntry(v.setupInv, v.setupExtra, "Choose the shared inventory")...)
	kids = append(kids, rcTick(f, "protected", "I verified the rollback copy is protected separately.", nil),
		rcTick(f, "sole", "Only the replacement serves clients. The original is isolated.", nil), rcNameTick(f, v.plan.Server, "I understand "+v.plan.Server+" stays the server clients use, and its takeover is recorded now"))
	return kids
}

func (v *rvWin) saveTakeover() {
	f := v.setup
	take := map[string]any{"owner": f.str("owner"), "report": f.str("report"), "rollback": f.str("rollback"), "originalID": f.str("originalID"), "replacementID": f.str("replacementID")}
	v.post(map[string]any{"action": "takeover", "agent": v.agent, "job": v.job, "takeover": take, "reviewed": v.plan.TakeoverKey, "evidence": v.setupInv.raw,
		"sole": f.on("sole"), "protected": f.on("protected"), "confirm": f.str("confirm")}, func(rvReply) {
		v.setup = rcFields{}
		v.setupInv = &rvInv{}
		v.step = 1
	})
}

// rcReport is a JSON report from a file or pasted (rcReport).
func (v *rvWin) rcReport(inv *rvInv, label string, limitMB int64, reset func()) []ui.Widget {
	ta := ui.NewTextArea("", nil)
	ta.Value, ta.Rows, ta.Mono = inv.raw, 4, true
	note := rcProblem("").(*ui.Label)
	note.Hidden = true
	ta.OnChange = func(s string) {
		inv.raw = s
		note.Hidden = true
		if reset != nil {
			reset()
		}
	}
	path := formInput("", 0)
	path.OnChange = func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		st, err := os.Stat(p)
		switch {
		case err != nil:
			note.Text, note.Hidden = "The report could not be read.", false
		case st.Size() > limitMB*1048576:
			note.Text, note.Hidden = fmt.Sprintf("Use a JSON file up to %d MB.", limitMB), false
		default:
			b, err := os.ReadFile(p)
			if err != nil {
				note.Text, note.Hidden = "The report could not be read.", false
				break
			}
			ta.Value = string(b)
			inv.raw = ta.Value
			if reset != nil {
				reset()
			}
		}
		v.r.relayout()
	}
	browse := PathBrowse(v.r.api, v.r.onUI, path, note, PathPick{Kind: "file", Filter: "JSON files (*.json)|*.json", Title: label})
	return []ui.Widget{endRow(grow(formField(label, path)), browse), formField("Or paste the report here", ta), note}
}

// rcDocument shows a JSON document with Copy and Save JSON….
func (v *rvWin) rcDocument(value any, label, filename string) []ui.Widget {
	b, _ := json.MarshalIndent(value, "", "  ")
	text := string(b)
	ta := &ui.TextArea{Value: text, ReadOnly: true, Mono: true, Rows: 5}
	note := formHelp("")
	note.Hidden = true
	save := ui.SecondaryButton("Save JSON…", "", func() {
		go func() {
			ctx, c := context.WithTimeout(context.Background(), time.Minute)
			defer c()
			var out struct {
				Path string `json:"path"`
			}
			err := v.r.api.Post(ctx, "/api/savetext", map[string]any{"name": strings.TrimSuffix(filename, ".json"), "text": text, "ext": "json"}, &out)
			v.r.onUI(func() {
				note.Hidden = false
				if err != nil {
					note.Text = err.Error()
				} else {
					note.Text = "Saved " + out.Path
				}
				v.r.relayout()
			})
		}()
	})
	row := ui.HBox(8, newDxCopy(text, strings.ToLower(label)), save, grow(note))
	row.Align = ui.AlignCenter
	return []ui.Widget{rcHead(label), row, ta}
}

// inventoryEntry is rvInventoryEntry: the report, and a right-side drawer
// to build one from a local NTFS snapshot.
func (v *rvWin) inventoryEntry(inv, extra *rvInv, title string) []ui.Widget {
	kids := v.rcReport(inv, title, 10, nil)
	kids = append(kids, ui.NewLinkButton("Or build an inventory from a local NTFS snapshot", func() {
		area := ui.VBox(10, formHelp("Select the same folder inside each disk snapshot. An ordinary folder copy changes file IDs. The console reads files, folders, owners and access rules. Links, extra streams and unreadable entries stop the scan."),
			formHelp("Include the share definitions and application writes from this snapshot below. Leave both lists empty only if neither is in scope. Keep an independent list of acknowledged transactions for the comparison."))
		area.Children = append(area.Children, v.rcReport(extra, "Share and transaction inventory for this copy", 5, nil)...)
		note := formHelp("")
		var cancel context.CancelFunc
		var scan, stop *ui.Button
		docs := ui.VBox(8)
		scan = ui.SecondaryButton("Read snapshot folder…", "", func() {
			if cancel != nil || v.busy {
				return
			}
			if strings.TrimSpace(inv.raw) != "" {
				note.Text = "Clear the current inventory before choosing a new folder."
				v.r.relayout()
				return
			}
			scan.Disabled, stop.Hidden = true, false
			note.Text = "Select a snapshot folder. Reading large files can take several minutes."
			ctx, c := context.WithTimeout(context.Background(), 2*time.Hour)
			cancel = c
			before := inv.raw
			go func() {
				var out rvReply
				err := v.r.api.Post(ctx, "/api/repl/reverse", map[string]any{"action": "inventory", "evidence": extra.raw}, &out)
				v.r.onUI(func() {
					cancel = nil
					c()
					scan.Disabled, stop.Hidden = false, true
					var obj struct {
						Objects []any `json:"objects"`
					}
					switch {
					case ctx.Err() == context.Canceled:
						note.Text = "Reading stopped. No inventory was added."
					case err != nil:
						note.Text = err.Error()
					case len(out.Inventory) == 0 || json.Unmarshal(out.Inventory, &obj) != nil:
						note.Text = "No inventory was added."
					case inv.raw != before:
						note.Text = "The inventory field changed during the scan. Keep the current input or clear it and scan again."
					default:
						inv.raw = string(out.Inventory)
						note.Text = fmt.Sprintf("%d items read. Save this inventory separately with the recovery ticket.", len(obj.Objects))
						var val any
						_ = readJSON(out.Inventory, &val)
						docs.Children = v.rcDocument(val, "Save the inventory", "SIMM-inventory.json")
						v.render()
					}
					v.r.relayout()
				})
			}()
		})
		stop = ui.SecondaryButton("Stop reading", "", func() {
			if cancel != nil {
				cancel()
			}
		})
		stop.Hidden = true
		row := ui.HBox(8, scan, stop)
		area.Children = append(area.Children, note, row, docs)
		d := ui.NewDrawer("Build an inventory from a local NTFS snapshot", area)
		d.Width = 640
		d.Open(v.r.ctx)
	}))
	return kids
}
