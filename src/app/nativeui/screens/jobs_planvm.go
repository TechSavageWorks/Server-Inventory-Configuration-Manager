package screens

import (
	"fmt"

	ui "serverinventory/src/app/nativeui"
)

// A plan VM's own details and tools in its Jobs row (mpVmBody with
// o.jobs, rule 324: a plan VM's one home is its Jobs row): its copy
// method, its own settings, the usable copy badge, Settings…, Plan
// settings, Take out of the plan and Retry; History… for every row but a
// plain VM (asHistoryKeyOf).

// HistoryKeyOf is asHistoryKeyOf.
func HistoryKeyOf(r JobRow) string {
	switch {
	case r.Kind == "job" && r.Agent != "" && r.Job != "":
		return "job:" + r.Agent + "|" + r.Job
	case r.Kind == "plan" && r.Plan != "" && r.VM != "":
		return "plan:" + r.Plan + ":" + r.VM
	case r.Key != "":
		return r.Key
	}
	return r.Name
}

func jobFact(k string, v ui.Widget) ui.Widget {
	kl := ui.Text(k, 12, ui.WeightSemibold, ui.ToneMuted)
	kl.Base().FixedW = 110
	v.Base().Grow = 1
	return ui.HBox(8, kl, v)
}

// planVMFacts are mpVmBody's Copy method and Settings facts and the
// usable copy badge.
func (j *Jobs) planVMFacts(r JobRow) []ui.Widget {
	var out []ui.Widget
	if b := j.usableBadge(r); b != nil {
		out = append(out, b)
	}
	_, v := j.planVM(r)
	if v == nil {
		return out
	}
	method := "While it runs"
	if v.Method == "offline" {
		method = "At its cutover, while shut down"
	}
	out = append(out, jobFact("Copy method", ui.Text(method, 12, ui.WeightNormal, ui.ToneText)))
	set := ui.Text(OvFactText(v.Overrides), 12, ui.WeightNormal, ui.ToneText)
	set.Wrap = true
	val := ui.Widget(set)
	switch {
	case v.State != "done" && v.State != "cutting":
		word := "Give this VM its own settings…"
		if len(v.Overrides) > 0 && OvFactText(v.Overrides) != "As the plan" {
			word = "Change this VM's settings…"
		}
		plan, id := r.Plan, r.VM
		lb := ui.NewLinkButton(word, func() { j.openVMSettings(plan, id) })
		lb.Tooltip = "Choose settings for " + v.Name + " only, for example when it needs a different setting than the other VMs of the plan"
		box := ui.VBox(2, set, lb)
		val = box
	case v.State == "done" && OvFactText(v.Overrides) != "As the plan":
		val = ui.VBox(2, set, ui.Text("Used by its cutover.", 12, ui.WeightNormal, ui.ToneMuted))
	}
	out = append(out, jobFact("Settings", val))
	return out
}

// usableBadge is usableBadge: "Usable copy from …" and the earlier points;
// on a plan VM it opens Recovery points.
func (j *Jobs) usableBadge(r JobRow) ui.Widget {
	if rpTime(r.UsableAt) == "" {
		return nil
	}
	text := "Usable copy from " + FmtWhen(r.UsableAt, j.Now(), true, false)
	if r.EarlierPoints > 0 {
		text += fmt.Sprintf("  +%d earlier", r.EarlierPoints)
	}
	if r.Kind == "plan" {
		plan, vm := r.Plan, r.VM
		b := ui.NewLinkButton(text, func() {
			if j.ctx == nil {
				return
			}
			if w := OpenRecoveryPoints(j.ctx, j.api, j.onUI, plan, vm); w != nil {
				w.OnDone = func() { go j.load() }
			}
		})
		b.Tooltip = "The newest whole copy a test or cutover can start from. Open it to test or cut over from an earlier recovery point."
		return b
	}
	l := ui.Text(text, 12, ui.WeightSemibold, ui.ToneGood)
	l.Tooltip = "The newest whole copy a test or cutover can start from."
	if r.Kind == "job" {
		l.Tooltip = "The newest whole copy of every disk (the last finished round). Start VMs from copies on the receiving Hyper-V host starts a test or production VM from it."
	}
	return l
}

func (j *Jobs) openVMSettings(plan, vm string) {
	if j.ctx == nil {
		return
	}
	OpenVMSettings(j.ctx, j.api, j.onUI, plan, []string{vm}, func() { go j.load() })
}

// planVMTasks are mpVmBody's Settings…, Take out of the plan and Plan
// settings, and the row's Retry when it failed (asRetryRow).
func (j *Jobs) planVMTasks(r JobRow) []*ui.Task {
	if r.Kind != "plan" {
		return nil
	}
	var out []*ui.Task
	key, plan, vm := r.Key, r.Plan, r.VM
	if r.State == "failed" {
		out = append(out, &ui.Task{Text: "Retry", Tooltip: "Copies " + r.Name + " again now", OnClick: func() { j.run("sync", key) }})
	}
	_, v := j.planVM(r)
	if v != nil && v.State != "done" && v.State != "cutting" {
		out = append(out, &ui.Task{Text: "Settings…", Tooltip: "Choose settings for " + v.Name + " only, for example when it needs a different setting than the other VMs of the plan", OnClick: func() { j.openVMSettings(plan, vm) }})
	}
	name := r.PlanName
	if name == "" {
		name = "its plan"
	}
	out = append(out, &ui.Task{Text: "Plan settings", Tooltip: "Waves, schedule, bandwidth, cutover actions and boot order of " + name, OnClick: func() {
		if s := j.openPlanSettings(); s != nil {
			s.selected = plan
		}
	}})
	return out
}

// planVMDanger is mpVmBody's Take out of the plan.
func (j *Jobs) planVMDanger(r JobRow) []*ui.Task {
	if r.Kind != "plan" {
		return nil
	}
	_, v := j.planVM(r)
	if v == nil {
		return nil
	}
	plan, vm, name := r.Plan, r.VM, r.PlanName
	if name == "" {
		name = "its plan"
	}
	return []*ui.Task{{Text: "Take out of the plan", Tooltip: "Takes " + v.Name + " out of " + name + "; its copies so far stay where they are", OnClick: func() { j.takeOut(plan, vm) }}}
}

// takeOut posts {action: remove} for one plan VM (mpPost).
func (j *Jobs) takeOut(plan, vm string) {
	go func() {
		err := discPost(j.api, "/api/plans", map[string]any{"action": "remove", "id": plan, "vmIds": []string{vm}}, nil)
		j.onUI(func() {
			if err != nil {
				j.actErr = err.Error()
				j.showPane()
				j.relayout()
				return
			}
			go j.load()
		})
	}()
}

// historyTask is History… (openMigHistoryDrawer) for every row but a
// plain VM.
func (j *Jobs) historyTask(r JobRow) *ui.Task {
	if r.Kind == "vm" || j.ctx == nil {
		return nil
	}
	o := MhOpts{Key: HistoryKeyOf(r), Agent: r.Agent, Job: r.Job, Plan: r.Plan, VM: r.VM, Name: r.Name, OpenFull: j.OpenHistoryAt}
	return &ui.Task{Text: "History…", Icon: "migHistory", Tooltip: "Every run of " + r.Name + " and its cutover estimate", OnClick: func() { OpenMigHistoryDrawer(j.ctx, j.api, j.onUI, o) }}
}
