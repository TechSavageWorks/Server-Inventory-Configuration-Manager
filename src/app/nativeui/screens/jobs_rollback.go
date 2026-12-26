package screens

import (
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
		understand := "I understand " + name + " syncs again into its kept copies"
		if !gone {
			para = "The new VM " + newName + " (off since the rollback) is deleted" + cl + "; its checkpoint files go too, the copies stay. " + para
			understand = "I understand the new VM " + newName + " is deleted and " + name + " syncs again"
		}
		j.planConfirm("Migrate "+name+" again", "Migrate again", []string{para}, understand,
			map[string]any{"action": "migrateAgain", "id": plan, "vmIds": []string{id}, "confirm": name})
	}
	return again
}

// rollbackBox is asRollbackBox (mpRollbackBox with noBar): a rolled-back
// plan VM's own box in its details, what was rolled back, the old
// server's check, and Migrate again and Delete the new VM. Its progress
// shows in the row's Progress column.
func (j *Jobs) rollbackBox(r JobRow) ui.Widget {
	if r.Kind != "plan" {
		return nil
	}
	p, v := j.planVM(r)
	if p == nil || v == nil || v.RolledBack == nil || when(v.RolledBack.Again) {
		return nil
	}
	rb, now := v.RolledBack, j.Now()
	busy := rbBusyText(rb, v.Name)
	title := "Rolled back "
	if rb.Partial {
		title = "Rolled back in part "
	}
	head := ui.Text(title+FmtWhen(rb.At, now, true), 12.5, ui.WeightSemibold, ui.ToneText)
	head.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#74551f"), ui.TwinText) }
	newName := rb.NewName
	if newName == "" {
		newName = v.Name
	}
	t := "The old VM runs again. The new VM " + newName + " is off for review"
	if rb.Host != "" {
		t += " on " + rb.Host
	}
	t += "; the copies are kept."
	if when(rb.Deleted) {
		t = "The old VM runs again. The new VM was deleted " + FmtWhen(rb.Deleted, now, true) + "; the copies are kept."
	}
	kids := []ui.Widget{head, mpNote(t, ui.ToneText)}
	if rb.Error != "" {
		kids = append(kids, mpErrLine("Last try failed: "+rb.Error, ui.ToneBad))
	}
	if rb.Message != "" {
		kids = append(kids, mpNote(rb.Message, ui.ToneMuted))
	}
	sc := rb.SourceCheck
	scBad := sc != nil && !sc.Running && len(sc.Blocks) > 0
	if sc != nil {
		var sk []ui.Widget
		switch {
		case sc.Running:
			sk = append(sk, mpNote("Checking the old server now that it runs again (read only)…", ui.ToneMuted))
		case scBad:
			sk = append(sk, ui.Text("The old server did not pass its checks after the rollback: look at what is listed on it.", 12, ui.WeightSemibold, ui.ToneBad))
			for _, b := range sc.Blocks {
				sk = append(sk, mpNote(b, ui.ToneBad))
			}
		default:
			sk = append(sk, mpNote("The old server passed its checks after the rollback, "+FmtWhen(sc.CheckedAt, now, true)+".", ui.ToneGood))
		}
		for _, n := range sc.Notes {
			sk = append(sk, mpErrLine(n, ui.ToneMuted))
		}
		kids = append(kids, ui.VBox(4, sk...))
	}
	plan, id, name := p.ID, v.ID, v.Name
	var acts []ui.Widget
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
				[]string{"The Hyper-V VM " + newName + " is removed" + cl + ", only while it is off and still has that name. The checkpoint files it ran on go too; the plan's copies stay, so Migrate again later sends only what changed."},
				"I understand the new VM "+newName+" is deleted",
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
	row := mpRow(acts...)
	kids = append(kids, row)
	box := &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}}
	box.Children = []ui.Widget{ui.VBox(4, kids...)}
	return box
}
