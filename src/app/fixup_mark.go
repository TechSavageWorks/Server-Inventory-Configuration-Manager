package main

// Once a new VM is fixed up (the automatic fix-up, Fix up now, a Prepare and
// fix up that put the IP settings back, or Mark as fixed up), the old VMware
// or Hyper-V VM gets the MIGRATED - DO NOT POWER ON name and note when its
// cutover did not give it one (coordinator for the owner: "the old VMware or
// whatever old system VM", so Hyper-V sources too) (owner 2026-11-28: "Running FixUp successfully, either
// automatically or with the manual button should rename the old VMware ...
// vm as migrated"; ACMEHQ-DC02 cut over on 3.3.2, before the marker). The
// rename is vmMarkSourceMigrated's, so the VM must be powered off and still
// carry its own name, a record is saved first, and Roll back renames it back
// through the cutover's rollback record.

import "strings"

// fxRenameStep is the fix-up step that reports the old VM's rename.
const fxRenameStep = "Old VM"

// fxRenameCandidate picks the cutover record whose old VM a finished fix-up
// renames. It returns nil with a reason to show, or nil with no reason when
// there is nothing to do: the old VM was renamed at cutover, the operator
// chose to keep its name, it is not a VMware or Hyper-V VM (an agent job's
// server is not a VM) or the cutover was rolled back.
func fxRenameCandidate(list []rbRecord, name string) (*rbRecord, string) {
	rec := rbLatestFor(list, strings.TrimSpace(name))
	if rec == nil {
		return nil, "No cutover of " + name + " is recorded on this computer, so the old VM was not renamed MIGRATED - DO NOT POWER ON. Rename it by hand."
	}
	if (rec.Source.Kind != "vmware" && rec.Source.Kind != "hyperv" && !kvmAgentless(rec.Source.Kind)) || rec.Source.VMID == "" || rec.Source.NameRecord != "" || rec.Source.KeepName || rec.State != rbStateReady {
		return nil, ""
	}
	return rec, ""
}

// fxKeepRename returns the steps of next, with the finished rename of the old
// VM from an earlier fix-up of the same new VM: a second fix-up has nothing to
// rename, so it would say nothing about the old VM (rule 595).
func fxKeepRename(old, next guestFixStatus) []guestAutoFixStep {
	if next.HyperVID == "" || !strings.EqualFold(old.HyperVID, next.HyperVID) {
		return next.Steps
	}
	for _, step := range next.Steps {
		if step.Step == fxRenameStep {
			return next.Steps
		}
	}
	for _, step := range old.Steps {
		if step.Step == fxRenameStep && step.Status == "done" {
			return append(next.Steps, step)
		}
	}
	return next.Steps
}

// NoteStep puts one step on a VM's fix-up status, replacing an earlier step
// of the same name. The state and message stay as they are.
func (b *guestFixBoard) NoteStep(vm string, step guestAutoFixStep) {
	status := b.Get(vm)
	if status == nil {
		return
	}
	steps := []guestAutoFixStep{}
	for _, existing := range status.Steps {
		if existing.Step != step.Step {
			steps = append(steps, existing)
		}
	}
	status.Steps = append(steps, step)
	b.Set(*status)
}
