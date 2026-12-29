package main

// The rollback window (rule 145): a migration plan can keep each old VM's
// own name for a number of hours after its cutover, on top of the role
// checks, so the old VM stays the obvious way back while the new VM proves
// itself. The adapter disconnect is not held; only the MIGRATED rename
// waits. Nothing is renamed by this file: once a window ends the
// application renames through the same path a finished fix-up uses
// (markSourceAfterFixup), which saves the record first and puts it on the
// cutover's rollback record so Roll back renames it back.

import (
	"fmt"
	"strings"
	"time"
)

// mbMaxRenameAfterHours is the longest rollback window a plan can keep (30
// days, the same span old VMs are read again for, mbOldVMCheckFor).
const mbMaxRenameAfterHours = 720

// mbCheckRenameWindow refuses a window outside 0 to 30 days.
func mbCheckRenameWindow(hours int) error {
	if hours < 0 || hours > mbMaxRenameAfterHours {
		return fmt.Errorf("keep the old VM's name for 0 to %d hours after the cutover", mbMaxRenameAfterHours)
	}
	return nil
}

// mbRenameWindowEnds is when the old VM of vm may be renamed MIGRATED,
// or zero when the plan keeps no window (or never renames). A VM still
// cutting over counts from now.
func mbRenameWindowEnds(s mbSettings, vm *mbVM, now time.Time) time.Time {
	if s.RenameAfterHours <= 0 || s.KeepSourceName || vm == nil {
		return time.Time{}
	}
	from := vm.CutOver
	if from.IsZero() {
		from = now
	}
	return from.Add(time.Duration(s.RenameAfterHours) * time.Hour)
}

// mbRenameWindowText says why the old VM keeps its name for now.
func mbRenameWindowText(end time.Time) string {
	return "The old VM keeps its name until " + uiWhen(end) + ", the end of this plan's rollback window, so it stays the way back."
}

// RenameWindowHold says why the old VM of the plan VM named name keeps its
// name ("" when the window, if any, is over).
func (r *mbRunner) RenameWindowHold(name string) string {
	plan, vm, ok := r.VMByName(name)
	if !ok || (vm.State != mbDone && vm.State != mbCutting) || mbRolledBackHeld(&vm) {
		return ""
	}
	now := r.now()
	end := mbRenameWindowEnds(mbSettingsFor(plan.Settings, &vm), &vm, now)
	if end.IsZero() || !end.After(now) {
		return ""
	}
	return mbRenameWindowText(end)
}

// mbWindowEnded is a cut-over VM whose rollback window is over and whose
// old VM has not been renamed yet.
type mbWindowEnded struct {
	Key   string
	Name  string
	FixUp bool
}

// RenameWindowsEnded lists the cut-over VMs whose rollback window ended
// and whose old VM may still need its MIGRATED name. Each is listed until
// TriedRename is called for it.
func (r *mbRunner) RenameWindowsEnded() []mbWindowEnded {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	out := []mbWindowEnded{}
	for _, plan := range r.plans {
		for _, vm := range plan.VMs {
			if vm.State != mbDone || mbRolledBackHeld(vm) || vm.CutOver.IsZero() {
				continue
			}
			s := mbSettingsFor(plan.Settings, vm)
			end := mbRenameWindowEnds(s, vm, now)
			if end.IsZero() || end.After(now) {
				continue
			}
			if vm.OldVM != nil && (vm.OldVM.Missing || vmOldVMRenamed(vm.OldVM.Name)) {
				continue
			}
			key := plan.ID + "|" + vm.ID + "|" + vm.CutOver.UTC().Format(time.RFC3339)
			if r.windowTried[key] {
				continue
			}
			out = append(out, mbWindowEnded{Key: key, Name: vm.Name, FixUp: s.FixUp && s.StartVMs})
		}
	}
	return out
}

// TriedRename marks a window's rename as started, so it is tried once per
// run of the application (Rename the old VM is there after that).
func (r *mbRunner) TriedRename(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.windowTried == nil {
		r.windowTried = map[string]bool{}
	}
	r.windowTried[key] = true
}

// NamesWanted gives each cutover record the plan's present choice for the
// old VM's name. The choice can change after the cutover, and the plan's page
// shows the present one (rule 603). A record without a plan VM keeps its own.
func (r *mbRunner) NamesWanted(list []rbRecord) []rbRecord {
	if r == nil {
		return list
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append([]rbRecord{}, list...)
	for index := range out {
		rec := &out[index]
		if rec.Plan == "" || rec.New.ID == "" {
			continue
		}
		for _, plan := range r.plans {
			for _, vm := range plan.VMs {
				if strings.EqualFold(plan.Name, rec.Plan) && strings.EqualFold(vm.HyperVID, rec.New.ID) {
					rec.Source.KeepName = mbSettingsFor(plan.Settings, vm).KeepSourceName
				}
			}
		}
	}
	return out
}

// PlanHasNew reports whether the plan of that name still has the VM whose new
// VM has this ID.
func (r *mbRunner) PlanHasNew(planName, newID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, plan := range r.plans {
		if !strings.EqualFold(plan.Name, planName) {
			continue
		}
		for _, vm := range plan.VMs {
			if vm.HyperVID != "" && strings.EqualFold(vm.HyperVID, newID) {
				return true
			}
		}
	}
	return false
}

// NewVMs lists the Hyper-V IDs of a plan's new VMs: of the VMs in ids, or of
// all when ids is empty.
func (r *mbRunner) NewVMs(id string, ids []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.planLocked(id)
	if err != nil {
		return nil
	}
	want := map[string]bool{}
	for _, v := range ids {
		want[v] = true
	}
	out := []string{}
	for _, vm := range plan.VMs {
		if vm.HyperVID != "" && (len(ids) == 0 || want[vm.ID]) {
			out = append(out, vm.HyperVID)
		}
	}
	return out
}
