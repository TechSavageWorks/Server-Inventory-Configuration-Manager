package screens

import (
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// rbBusyText is mpRbBusyText: the step a rolled-back VM runs now, "" when
// none.
func rbBusyText(rb *PlanRollback, name string) string {
	newName := rb.NewName
	if newName == "" {
		newName = name
	}
	switch rb.Step {
	case "delete":
		return "Deleting the new VM " + newName + "…"
	case "again":
		if when(rb.Deleted) || rb.NewID == "" {
			return "Checking the copies: each record is rebuilt from what the copy holds, so the next sync sends only what changed…"
		}
		return "Deleting the new VM, then checking the copies…"
	}
	return ""
}

// againButton is the box's Migrate again (data-mp-again).
func (j *Jobs) againButton(p *PlanMore, v *PlanVMMore) *ui.Button {
	rb, plan, id, name := v.RolledBack, p.ID, v.ID, v.Name
	busy, sc := rbBusyText(rb, name), rb.SourceCheck
	scBad := sc != nil && !sc.Running && len(sc.Blocks) > 0
	newName := rb.NewName
	if newName == "" {
		newName = name
	}
	gone := when(rb.Deleted) || rb.NewID == ""
	cl := ""
	if p.Settings.Cluster {
		cl = " with its failover cluster role"
	}
	again := ui.PrimaryButton("Migrate again", nil)
	if scBad {
		again = ui.SecondaryButton("Migrate again", "", nil)
	}
	again.Disabled = busy != ""
	again.Tooltip = "Checks the kept copies, then syncs the running old VM into them; only what changed is sent. Test and cut over as before."
	if !gone {
		again.Tooltip = "Deletes the new VM first. " + again.Tooltip
	}
	again.OnClick = func() {
		para := "Each copy's record is then rebuilt from what the copy holds, and the plan syncs the running old VM " + name + " into the copies again, sending only what changed. Test and cut over as before."
		paras := []string{}
		understand := "I understand " + name + " syncs again into its kept copies"
		if !gone {
			para = "The new VM " + newName + " (off since the rollback) is deleted" + cl + "; its checkpoint files go too, the copies stay. " + para
			understand = "I understand the new VM " + newName + " and files saved only on it are deleted, and " + name + " syncs again"
			paras = append(paras, newVMFilesLost(name))
		}
		j.planConfirm("Migrate "+name+" again", "Migrate again", append(paras, cfmWait+checkingHost, para), understand,
			map[string]any{"action": "migrateAgain", "id": plan, "vmIds": []string{id}, "confirm": name})
	}
	return again
}

// checkingHost is on the button while the new VM's host is looked at, and
// connected when it isn't yet.
const checkingHost = "Checking the host…"

// newVMFilesLost warns before the new VM of a rolled-back move is deleted.
func newVMFilesLost(name string) string {
	return "Files that users saved on the new VM between the cutover and the roll back exist only there and are lost with it. Copy what you still need to " + name + " first: turn the new VM on without a network to look."
}

// rollbackBox is asRollbackBox (mpRollbackBox with noBar): a rolled-back
// plan VM's own box in its details, what was rolled back and the old
// server's check. Its buttons are in Tasks (rollbackTasks), its progress in
// the row's Progress column.
func (j *Jobs) rollbackBox(r JobRow) ui.Widget {
	if r.Kind != "plan" {
		return nil
	}
	p, v := j.planVM(r)
	if p == nil || v == nil || v.RolledBack == nil || when(v.RolledBack.Again) {
		return nil
	}
	var acts []ui.Widget
	if r.boxActs {
		for _, t := range j.rollbackTasks(p, v) {
			b := ui.SecondaryButton(t.Text, "", t.OnClick)
			if t.strong {
				b = ui.PrimaryButton(t.Text, t.OnClick)
			}
			b.Tooltip, b.Disabled = t.Tooltip, t.Disabled
			acts = append(acts, b)
		}
		if len(acts) > 0 {
			acts = []ui.Widget{stateRow(acts...)}
		}
	}
	if v.isHalfBack() {
		return j.halfBox(v, acts...)
	}
	rb, now := v.RolledBack, j.Now()
	title := "Rolled back "
	if rb.Partial {
		title = "Rolled back in part "
	}
	newName := rb.NewName
	if newName == "" {
		newName = v.Name
	}
	oldNow := "The" + strings.TrimPrefix(rbOldNow(rb.Message), "the")
	t := oldNow + ". The new VM " + newName + " is off for review"
	if rb.Host != "" {
		t += " on " + rb.Host
	}
	t += "; the copies are kept."
	if when(rb.Deleted) {
		t = oldNow + ". The new VM was deleted " + FmtWhen(rb.Deleted, now, false) + "; the copies are kept."
	}
	kids := []ui.Widget{rbTitle(title + FmtWhen(rb.At, now, false)), greenNote(t)}
	if t := rbOldBad(rb.Message); t != "" {
		kids = append(kids, inkErrLine(t, "#7a5608")) // .mp-held
		if rec := j.after.rbFor(v.Name); rec != nil && rec.State == "done" {
			kids = append(kids, stateRow(rbCheckButton(rbReadsOld, j.rbReads[rec.ID], j.rbReadAgain(rec.ID))))
		}
	}
	if busy := rbBusyText(rb, v.Name); r.boxActs && busy != "" {
		kids = append(kids, ui.Text(busy, 12, ui.WeightNormal, ui.ToneText), &progressBar{Pct: rb.Percent})
	}
	if rb.Error != "" {
		kids = append(kids, inkErrLine("Last try failed: "+rb.Error, mpErrInk))
	}
	if rb.Message != "" {
		kids = append(kids, detailLink(j, r.Name, rb.Message))
	}
	sc := rb.SourceCheck
	scBad := sc != nil && !sc.Running && len(sc.Blocks) > 0
	if sc != nil {
		var sk []ui.Widget
		switch {
		case sc.Running:
			sk = append(sk, heldLine("", "Checking the old server now that it runs again (read only)…", nil))
		case scBad:
			sk = append(sk, heldLine("The old server did not pass its checks after the rollback:", "look at what is listed on it.", nil))
			for _, b := range sc.Blocks {
				sk = append(sk, inkErrLine(b, mpErrInk))
			}
		default:
			sk = append(sk, heldLine("", "The old server passed its checks after the rollback, "+FmtWhen(sc.CheckedAt, now, false)+".", nil))
		}
		for _, n := range sc.Notes {
			sk = append(sk, inkErrLine(n, vmNoteInk))
		}
		kids = append(kids, ui.VBox(0, sk...))
	}
	return rbPart("#fff9ea", "#f0cf8a", append(kids, acts...)...)
}

// rollbackTasks are the box's buttons, which stand in Tasks so that Migrate
// again is the next step there (rule 548).
func (j *Jobs) rollbackTasks(p *PlanMore, v *PlanVMMore) []paneTask {
	if p == nil || v == nil || !v.isRolledBack() {
		return nil
	}
	if v.isHalfBack() {
		b := j.halfAgain(v)
		if b == nil {
			return nil
		}
		return []paneTask{{Task: &ui.Task{Text: b.Text, Tooltip: b.Tooltip, OnClick: b.OnClick}, group: "More", order: 50, strong: true}}
	}
	rb := v.RolledBack
	busy, sc, newName := rbBusyText(rb, v.Name), rb.SourceCheck, rb.NewName
	if newName == "" {
		newName = v.Name
	}
	scBad := sc != nil && !sc.Running && len(sc.Blocks) > 0
	plan, id, name := p.ID, v.ID, v.Name
	var acts []*ui.Button
	if sc != nil && !sc.Running && busy == "" {
		check := ui.SecondaryButton("Check the old server again", "", nil)
		if scBad {
			check = ui.PrimaryButton("Check the old server again", nil)
		}
		check.Tooltip = "Runs the SQL Server and domain controller checks on the old server again, read only"
		check.OnClick = func() {
			j.note = "Checking the old server (read only)..."
			j.planPost(map[string]any{"action": "checkSource", "id": plan, "vmIds": []string{id}})
		}
		acts = append(acts, check)
	}
	gone := when(rb.Deleted) || rb.NewID == ""
	cl := ""
	if p.Settings.Cluster {
		cl = " with its failover cluster role"
	}
	again := j.againButton(p, v)
	acts = append(acts, again)
	if !gone {
		del := ui.SecondaryButton("Delete the new VM", "", func() {
			j.planConfirm("Delete the new VM "+newName, "Delete the new VM",
				[]string{cfmWait + checkingHost, newVMFilesLost(name), "The Hyper-V VM " + newName + " is removed" + cl + ", only while it is off and still has that name. The checkpoint files it ran on go too; the plan's copies stay, so Migrate again later sends only what changed."},
				"I understand the new VM "+newName+" and files saved only on it are deleted",
				map[string]any{"action": "deleteNewVM", "id": plan, "vmIds": []string{id}, "confirm": name})
		})
		del.Disabled = busy != ""
		del.Tooltip = "Removes the Hyper-V VM " + newName + " (off since the rollback)"
		if p.Settings.Cluster {
			del.Tooltip += " and its failover cluster role"
		}
		del.Tooltip += ". The copies stay."
		acts = append(acts, del)
	}
	var out []paneTask
	for _, b := range acts {
		out = append(out, paneTask{Task: &ui.Task{Text: b.Text, Tooltip: b.Tooltip, Disabled: b.Disabled, OnClick: b.OnClick}, group: "More", order: 50, strong: b.Kind == ui.BtnPrimary})
	}
	return out
}

// detailLink is detailFold: what is kept under Details, in a drawer.
func detailLink(j *Jobs, name, text string) ui.Widget {
	return ui.HBox(0, ui.NewLinkButton("Details", func() { openDetails(j.ctx, "Details: "+name, text) }))
}

// rbOldNow is rbOldNow: what a finished roll back did with the old VM.
func rbOldNow(message string) string {
	for _, w := range [][2]string{
		{" was left off, as chosen", "the old VM was left off, as chosen"},
		{"the old one is starting", "the old VM is starting"},
		{rbSilent, "the old VM was started, but its system has not answered yet"},
		{rbOffNow, "the old VM was started, but it is off now"},
		{"its heartbeat service is off", "the old VM was started; its heartbeat service is off, so its system can't be checked"},
		{"the old one was started", "the old VM was started"},
	} {
		if strings.Contains(message, w[0]) {
			return w[1]
		}
	}
	return "the old VM runs again"
}

// rbOldHint is a row's few words about it (rule 645).
func rbOldHint(rb *PlanRollback) (text, tone string) {
	switch m := rb.Message; {
	case strings.Contains(m, "the old one is starting"):
		return "Rolled back, old VM is starting", "warn"
	case strings.Contains(m, rbSilent):
		return "Rolled back, old VM doesn't answer", "bad"
	case strings.Contains(m, rbOffNow):
		return "Rolled back, old VM is off", "bad"
	}
	return "Rolled back", "warn"
}

const rbSilent, rbOffNow = "its system has not answered", "started, but it is off now"

// rbOldBad is what to do about an old VM that was started and does not run
// (rule 643).
func rbOldBad(message string) string {
	switch {
	case strings.Contains(message, rbSilent):
		return "Open the old VM's console on its host and see what it shows: it may still start, or stand at a repair screen."
	case strings.Contains(message, rbOffNow):
		return "Start the old VM on its host, and look at its console."
	}
	return ""
}
