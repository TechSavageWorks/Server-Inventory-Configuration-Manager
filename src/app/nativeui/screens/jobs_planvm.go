package screens

import (
	"fmt"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// A plan VM's own details and tools in its Jobs row (mpVmBody with
// o.jobs, rule 324: a plan VM's one home is its Jobs row): its copy
// method, its role, its own settings, the usable copy badge, where it
// starts, its size and its tools; History… for every row but a
// plain VM (asHistoryKeyOf).

// HistoryKeyOf is asHistoryKeyOf.
func HistoryKeyOf(r JobRow) string {
	switch {
	case r.Kind == "job" && r.Agent != "" && r.Job != "":
		return "job:" + r.Agent + "|" + r.Job
	case r.Kind == "plan" && r.Plan != "" && r.VM != "":
		return "plan:" + r.Plan + ":" + r.VM
	case r.History != "":
		return r.History
	case r.Key != "":
		return r.Key
	}
	return r.Name
}

// planBody is mpVmBody: the plan VM's state and tools, its facts beside
// them, and its replica check.
func (j *Jobs) planBody(r JobRow) []ui.Widget {
	out := []ui.Widget{dpSplit(ui.VBox(6, j.planMain(r)...), j.planVMFacts(r))}
	if rb := j.rckBox(r); rb != nil {
		out = append(out, rb)
	}
	return out
}

// pastCutover is a VM that is cut over and shown as such, whatever an old
// note about a VM in the way says (rule 668).
func (v *PlanVMMore) pastCutover() bool { return v.State == "done" && !v.isRolledBack() }

// inTheWay is a VM that a VM of its name on the new host holds up: nothing
// is copied, tested or cut over beside it (rule 668).
func (v *PlanVMMore) inTheWay() bool {
	return v.Leftover != nil && v.Leftover.Step == "" && v.State != "done" && v.State != "cutting" && v.State != "copying"
}

// planMain is mpStateCell without its row of actions, which Jobs shows in
// its Tasks column.
func (j *Jobs) planMain(r JobRow) []ui.Widget {
	p, v := j.planVM(r)
	main := []ui.Widget{&trackLine{States: planTrackStates(v, p, j.after), Next: planNext(v, p, j)}}
	rolled := v.RolledBack != nil && !when(v.RolledBack.Again)
	if v.pastCutover() {
		if b := j.unsureBox(v.Name); b != nil {
			main = append(main, b)
		}
		main = append(main, j.alertLines(r)...)
	} else {
		var chips []ui.Widget
		if v.State != "done" {
			// The plan's own record says it, also for a rolled-back VM.
			r.UsableAt, r.EarlierPoints = v.UsableAt, 0
			if n := len(v.Points); n > 1 {
				r.EarlierPoints = n - 1
			}
			if b := j.usableBadge(r); b != nil {
				chips = append(chips, b)
			}
		}
		if st := LiveStep(JobRow{Live: v.Live, Seeded: v.Seeded}); st != nil {
			tone := "active"
			if st.Verify {
				tone = "verify"
			}
			if len(chips) > 0 {
				main = append(main, badgeRow(chips...))
			}
			main = append(main, stepBox(st.Text, st.Pct, st.Busy, tone, st.Bits, 520))
		} else {
			text := mpStateText(v.State, v.testOff(), p != nil && p.Blocked != "")
			if v.State == "ready" && v.awaitsSync() {
				text = awaitsSyncText
			} else if v.testEnding() {
				text = testEndingText
			} else if v.State == "testing" && v.Test == nil {
				text = testStartingText
			} else if v.State == "failed" && cutNotStarted(v.Error) {
				text = "Cutover did not start"
			} else if v.stopped() {
				text = cutStoppedText
			}
			tone := map[string]ui.ChipTone{"ready": ui.ChipGood, "done": ui.ChipGood, "failed": ui.ChipDanger, "testing": ui.ChipWarning}[v.State]
			switch {
			case v.State == "done" && j.after.runsNow(v.Name):
				text, tone = "Rolling back", ui.ChipWarning
			case v.isHalfBack():
				text, tone = halfBackText, ui.ChipDanger
			case rolled:
				text, tone = "Rolled back", ui.ChipWarning
			case v.Method == "offline" && (v.State == "waiting" || v.State == "ready"):
				text = "Copies at cutover"
			case v.State == "ready" && v.awaitsSync():
				tone = ui.ChipWarning
			}
			// The steps right above already say the state; the chip stands
			// only beside the usable copy (.vm-track+.mp-chip).
			if len(chips) > 0 {
				main = append(main, badgeRow(append(chips, ui.NewChip(text, tone))...))
			}
		}
		if v.RolledBack != nil && !rolled && v.State != "done" {
			main = append(main, mvNote("Rolled back "+FmtWhen(v.RolledBack.At, j.Now(), false)+"; migrating again since "+FmtWhen(v.RolledBack.Again, j.Now(), false)+"."))
		}
		if rolled {
			if rb := j.rollbackBox(r); rb != nil {
				main = append(main[:len(main)-1], ui.VBox(0, main[len(main)-1], rb))
			}
			if db := j.diagBox(r); db != nil {
				main = append(main, db)
			}
		} else {
			// The lines follow the state without a gap, as the page's do.
			main = append(main[:len(main)-1], ui.VBox(0, append([]ui.Widget{main[len(main)-1]}, j.planStateLines(r)...)...))
		}
	}
	return main
}

func planNext(v *PlanVMMore, p *PlanMore, j *Jobs) string {
	if v.isHalfBack() && j.after.runsNow(v.Name) {
		return "Rolling back again."
	}
	if v.State == "done" && !v.isRolledBack() && j.after.backOpen(v.Name) {
		return "The roll back did not finish. Next: check the VMs, or Roll back again."
	}
	_, next := planTrackWords(*v, p, j.Now())
	return next
}

// placeLine is plLine: where the VM starts and its size on Hyper-V.
func (j *Jobs) placeLine(r JobRow, p *PlanMore, v *PlanVMMore) ui.Widget {
	if v.State == "done" {
		return nil
	}
	var kids []ui.Widget
	if p.Settings.RemoteHost != "" && p.Settings.Node != "" {
		t := "Starts on the node with room at cutover."
		if v.Node != "" {
			t = "Starts on " + v.Node + " (chosen by you)."
		}
		kids = append(kids, paneInk(t, 12, ui.WeightNormal, "#1f6a3a"))
		if v.State != "cutting" {
			b := ui.NewLinkButton("Choose where it starts…", func() { j.openWhere(r) })
			b.Tooltip = "Shows what " + v.Name + " needs and what each Hyper-V host has free; nothing is changed until you choose"
			kids = append(kids, b)
		}
	}
	if v.Size != nil {
		kids = append(kids, paneInk("Size on Hyper-V: "+chosenSizeText(v.Size)+".", 12, ui.WeightNormal, "#1f6a3a"))
	}
	if v.State != "cutting" {
		word := "Size on Hyper-V…"
		if v.Size != nil {
			word = "Change size…"
		}
		b := ui.NewLinkButton(word, func() {
			OpenSizeWindow(j.ctx, j.api, j.onUI, SizeOpen{Plan: p.ID, VM: v.ID, Name: v.Name, Size: v.Size, Saved: func() { go j.load() }})
		})
		b.Tooltip = "Give the new Hyper-V VM less (or more) memory or fewer processors so it fits; the old VM is not changed"
		kids = append(kids, b)
	}
	if len(kids) == 0 {
		return nil
	}
	b := ui.HBox(4, kids...)
	b.Align, b.Wrap = ui.AlignCenter, true
	return b
}

// planVMFacts are mpVmBody's facts.
func (j *Jobs) planVMFacts(r JobRow) ui.Widget {
	p, v := j.planVM(r)
	now := j.Now()
	last := ui.VBox(2, factText("Never"))
	if t := FmtWhen(v.LastSync, now, false); t != "" {
		last.Children[0] = factText(t)
	}
	if v.Mode != "" {
		last.Children = append(last.Children, readInfo(v.readRound)...)
	}
	method := "While it runs"
	if v.Method == "offline" {
		method = "At its cutover, while shut down"
	}
	next := FmtWhen(v.NextSync, now, false)
	switch {
	case v.State == "done":
		next = ""
	case p.Paused || v.Paused:
		next = "Paused"
	case v.State == "testing":
		next = "After the test"
	case v.Leftover != nil || v.Down != nil:
		next = "Once the cutover is settled"
	}
	if next == "" {
		next = "None"
	}
	cut := "Not scheduled"
	switch {
	case v.State == "done":
		cut = "Cut over " + FmtWhen(v.CutOver, now, false)
	case v.State == "cutting":
		cut = "Running now"
	case when(v.CutoverAt):
		cut = "Scheduled " + FmtWhen(v.CutoverAt, now, false)
	}
	return factWidgets(fact{"Role", j.roleFact(p, v)}, fact{"Wave", factText(formatCount(v.Wave))}, fact{"Copy method", factText(method)}, fact{"Last sync", last},
		fact{"Next sync", factText(next)}, fact{"Cutover", factText(cut)}, fact{"Settings", j.ownSettings(r, v)}, fact{"Copy folder", factText(v.CopyFolder)}, fact{"Encryption", factText(volumesText(v))})
}

// ownSettings is ovFact: the VM's own settings and the way to change them.
func (j *Jobs) ownSettings(r JobRow, v *PlanVMMore) ui.Widget {
	set := OvFactText(v.Overrides)
	box := ui.VBox(2, factText(set))
	switch {
	case v.State != "done" && v.State != "cutting":
		word := "Give this VM its own settings…"
		if set != "As the plan" {
			word = "Change this VM's settings…"
		}
		plan, id := r.Plan, r.VM
		lb := ui.NewLinkButton(word, func() { j.openVMSettings(plan, id) })
		lb.Tooltip = "Choose settings for " + v.Name + " only, for example when it needs a different setting than the other VMs of the plan"
		box.Children = append(box.Children, lb)
	case v.State == "done" && set != "As the plan":
		box.Children = append(box.Children, paneInk("Used by its cutover.", 12, ui.WeightNormal, "#596b80"))
	}
	return box
}

// volumesText is mpVolumesText: whether the VM's volumes are encrypted.
func volumesText(v *PlanVMMore) string {
	if len(v.Volumes) == 0 {
		if v.Seeded {
			return ""
		}
		return "Read after the first copy"
	}
	var lk, kinds []string
	for _, x := range v.Volumes {
		switch x.Kind {
		case "bitlocker":
			lk = append(lk, fmt.Sprintf("disk %d partition %d (%s)", x.Disk, x.Partition, BytesShort(float64(x.SizeBytes))))
		case "ntfs":
			kinds = append(kinds, "NTFS")
		case "fat":
			kinds = append(kinds, "FAT")
		case "refs":
			kinds = append(kinds, "ReFS")
		case "empty":
		default:
			kinds = append(kinds, x.Kind)
		}
	}
	if len(lk) > 0 {
		return "BitLocker on " + strings.Join(lk, ", ") + ". Suspend it inside Windows before the cutover, or have the recovery key ready."
	}
	return "Not encrypted (" + strings.Join(kinds, ", ") + ")"
}

// roleFact is mpRoleFact: what the VM is, found or set by hand. A SQL
// Server or domain controller is copied while shut down with every block
// read, and its roles are checked after the fix-up.
func (j *Jobs) roleFact(p *PlanMore, v *PlanVMMore) ui.Widget {
	plan, id, name := p.ID, v.ID, v.Name
	sel := ui.NewSelect([]ui.Option{{Value: "", Text: "Found automatically: " + rcRolesText(v.Roles)}, {Value: "sql", Text: "SQL Server"}, {Value: "dc", Text: "Domain controller"}, {Value: "sql,dc", Text: "SQL Server and domain controller"}, {Value: "none", Text: "Neither"}}, v.Role, nil)
	sel.Height, sel.FontSize, sel.Pad = 28, 12, 5
	sel.Label, sel.Tooltip, sel.Disabled = "Role of "+name, v.RoleWhy, v.State == "cutting" || j.roleBusy
	sel.OnChange = func(role string) {
		j.roleBusy, sel.Disabled = true, true
		go func() {
			err := discPost(j.api, "/api/plans", map[string]any{"action": "role", "id": plan, "vmIds": []string{id}, "role": role}, nil)
			j.onUI(func() {
				j.roleBusy = false
				j.actErr, j.note = "", ""
				switch {
				case err != nil:
					j.answer(err.Error(), true)
				case role == "none":
					j.answer(name+" is copied and checked as an ordinary VM.", false)
				case role != "":
					j.answer(name+" is now set as "+rcRolesText(strings.Split(role, ","))+".", false)
				default:
					j.answer(name+" follows what was found.", false)
				}
				j.showPane()
				j.relayout()
			})
			j.load()
		}()
	}
	if len(v.Roles) == 0 || v.State == "done" {
		return sel
	}
	t := "Its final copy is made while it is shut down and reads every block; its roles are checked after the fix-up."
	if p.Settings.TrustRoleCBT {
		t = "Its final copy is made while it is shut down and uses changed block tracking (this plan turned the full read off); its roles are checked after the fix-up."
	}
	return ui.VBox(0, sel, paneInk(t, 12, ui.WeightNormal, "#596b80"))
}

// usableBadge is usableBadge: "Usable copy from …" and the earlier points;
// on a plan VM it opens Recovery points.
func (j *Jobs) usableBadge(r JobRow) ui.Widget {
	if rpTime(r.UsableAt) == "" {
		if r.NoWholeCopy {
			b := &usablePill{Text: "No complete copy at the moment"}
			b.Tooltip = "The last sync stopped after it had written into the copy. The next sync that finishes makes the copy complete again."
			return b
		}
		return nil
	}
	b := &usablePill{Text: "Usable copy from " + FmtWhen(r.UsableAt, j.Now(), true)}
	b.Tooltip = "The newest whole copy a test or cutover can start from."
	if r.EarlierPoints > 0 {
		b.Small = fmt.Sprintf("+%d earlier", r.EarlierPoints)
	}
	switch r.Kind {
	case "plan":
		plan, vm := r.Plan, r.VM
		b.Focusable, b.Cursor, b.Label = true, ui.CursorHand, b.Text
		b.Tooltip += " Open it to test or cut over from an earlier recovery point."
		b.OnClick = func() {
			if j.ctx == nil {
				return
			}
			if w := OpenRecoveryPoints(j.ctx, j.api, j.onUI, plan, vm); w != nil {
				w.OnDone = func() { go j.load() }
			}
		}
	case "job":
		b.Tooltip = "The newest whole copy of every disk (the last finished round). Start VMs from copies on the receiving Hyper-V host starts a test or production VM from it."
	}
	return b
}

func (j *Jobs) openVMSettings(plan, vm string) {
	if j.ctx == nil {
		return
	}
	OpenVMSettings(j.ctx, j.api, j.onUI, plan, []string{vm}, func() { go j.load() })
}

// planVMTasks are a plan VM's own tools: Settings…, Verify copy, Start
// from a restored copy…, Plan settings and Take out of the plan….
func (j *Jobs) planVMTasks(r JobRow) []paneTask {
	if r.Kind != "plan" {
		return nil
	}
	var out []paneTask
	name := j.planNameOf(r)
	if name == "" {
		name = "its plan"
	}
	plan, vm := r.Plan, r.VM
	add := func(group string, order int, text, tip string, run func()) {
		out = append(out, paneTask{Task: &ui.Task{Text: text, Tooltip: tip, OnClick: run}, group: group, order: order})
	}
	if p, v := j.planVM(r); v != nil {
		if v.State != "done" && v.State != "cutting" {
			add("Actions", 45, "Settings…", "Choose settings for "+v.Name+" only, for example when it needs a different setting than the other VMs of the plan", func() { j.openVMSettings(plan, vm) })
		}
		checking := v.Verify != nil && v.Verify.Running
		if v.Seeded && !v.isRolledBack() && v.State != "done" && v.State != "copying" && v.State != "cutting" && !checking && !v.copiesInUse() {
			add("Actions", 52, "Verify copy", "Reads every chunk of "+v.Name+"'s copies back and compares it with its record, then writes a pass or fail report. Nothing is changed; syncs of "+v.Name+" wait until it ends", j.planAct("verify", plan, vm, "Verifying the copy..."))
		}
		if !v.Seeded && !v.isRolledBack() && v.Test == nil && (v.State == "ready" || v.State == "failed" || v.State == "waiting") && !checking && !(v.Seed != nil && v.Seed.Running) {
			remote := ""
			if p.Settings.RemoteHost != "" {
				if remote = p.Settings.Node; remote == "" {
					remote = p.Settings.RemoteHost
				}
			}
			o := SdOpts{Plan: plan, VM: vm, Name: v.Name, Remote: remote, OnDone: func() { go j.load() }}
			add("Actions", 54, "Start from a restored copy…", "Uses a copy of "+v.Name+" already restored on the Hyper-V host (from a backup, or a disk shipped by hand), so its first copy sends only what changed instead of the whole disk", func() {
				if j.ctx != nil {
					OpenSeed(j.ctx, j.api, j.onUI, o)
				}
			})
		}
		if v.State != "done" || !j.after.rollingBack(v.Name) {
			add("More", 90, takeOutText, "Takes "+v.Name+" out of "+name+"; its copies so far stay where they are", func() { j.takeOut(p, v) })
		}
	}
	add("More", 60, "Plan settings", "Waves, schedule, bandwidth, cutover actions and boot order of "+name, func() {
		if s := j.openPlanSettings(); s != nil {
			s.selected = plan
		}
	})
	return out
}

// takeOutText is the button; the drawer's own has no dots.
const takeOutText = "Take out of the plan…"

// takeOut is mpTakeOut for one VM: taking it out of its plan forgets its
// cutover too, so it always asks (rule 611).
func (j *Jobs) takeOut(p *PlanMore, v *PlanVMMore) {
	if j.ctx == nil {
		return
	}
	text := "The app stops copying " + v.Name + ". The disks copied so far stay where they are, and the old VM is not touched."
	if v.State == "done" && !v.isRolledBack() {
		text = v.Name + " is moved to Hyper-V. Nothing changes on the old or the new VM, but the plan forgets the cutover and its steps. Do this once nothing is left to do there. Roll back stays: in Jobs for 30 days after the cutover, and in Tools, Roll back."
	}
	openMigrateDialog(j.ctx, j.api, j.onUI, j.relayout, migrateDialog{
		Title:      "Take " + v.Name + " out of the plan " + p.Name + "?",
		Paras:      []string{text},
		Understand: "I understand " + v.Name + " leaves the plan",
		Label:      "Type the VM’s name", Expected: v.Name, Button: "Take out of the plan",
		Path: "/api/plans", Field: "confirm", Body: map[string]any{"action": "remove", "id": p.ID, "vmIds": []string{v.ID}},
		After: func() { go j.load() },
		Failed: func(why string) {
			j.answer(why, true)
			j.showPane()
			j.relayout()
		},
	})
}

// historyTask is History… (openMigHistoryDrawer) for every row but a
// plain VM and a one-off task that keeps no record (rule 548).
func (j *Jobs) historyTask(r JobRow) *ui.Task {
	if r.Kind == "vm" || r.Kind == "task" && r.History == "" || j.ctx == nil {
		return nil
	}
	o := MhOpts{Key: HistoryKeyOf(r), Agent: r.Agent, Job: r.Job, Plan: r.Plan, VM: r.VM, Name: r.Name, OpenFull: j.OpenHistoryAt}
	return &ui.Task{Text: "History…", Icon: "migHistory", Tooltip: "Every run of " + r.Name + " and its cutover estimate", OnClick: func() { OpenMigHistoryDrawer(j.ctx, j.api, j.onUI, o) }}
}
