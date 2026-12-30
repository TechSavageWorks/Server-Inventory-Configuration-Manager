package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Use this VM and finish the cutover (2026-12-01, DESK1000VM1): a cutover
// built the whole new VM (disks, cluster role, checkpoint) and only its
// start failed, there for lack of memory. Clean up and cut over again made
// the same VM again and failed the same way. Once the operator has made
// room (or moved the off VM to another node and started it there), this
// takes that VM as the cutover's result, with every after-cutover step a
// successful cutover runs.

// mbAdoptTarget runs what follows a successful cutover for a VM made by a
// cutover that failed after the VM existed.
type mbAdoptTarget interface {
	AfterAdopt(ctx context.Context, plan *mbPlan, vm *mbVM, id, node string, running bool, log func(string)) []string
}

// mbAdoptStart starts the VM the cutover made, after asking the old VM's own
// host that the old VM is off. A VM that runs is left as it is.
type mbAdoptStart interface {
	StartMade(ctx context.Context, plan *mbPlan, vm *mbVM, id string) error
}

// mbAdoptable is "" when the VM's leftover may be taken as its new VM, else
// why not.
func mbAdoptable(vm *mbVM) string {
	lo := vm.Leftover
	switch {
	case lo == nil:
		return "no new VM is recorded for " + vm.Name
	case mbLeftoverBusy(vm):
		return vm.Name + " is being cleaned up"
	case !lo.Ours || lo.ID == "" || (!lo.FromCutover && vm.CutoverFailed.IsZero()):
		return "only a VM the last cutover of " + vm.Name + " made can be used; this one was not made by it"
	case vm.State == mbCopying || vm.State == mbCutting:
		return vm.Name + " is busy; try again when it finishes"
	}
	return ""
}

// mbAdoptStartFailed keeps the reason in plain words, with the host's own
// text under Details.
func mbAdoptStartFailed(name string, err error) error {
	var msg *userMsg
	if errors.As(err, &msg) {
		return err
	}
	text := strings.TrimSpace(err.Error())
	if mbStartFailedForMemory(text) {
		return &userMsg{Say: "The new VM " + name + " did not start, because its host has too little free memory", Do: "Make room on the host or give the new VM less memory, then try again. Nothing was changed", Details: text}
	}
	if strings.Contains(text, "was not started") {
		return err // The old VM's own check says what to do.
	}
	return &userMsg{Say: "The new VM " + name + " did not start, so the cutover is not finished", Do: "Look at the reason under Details, then try again", Details: text}
}

// AdoptLeftover reads the host again and, when the same VM (by its ID) is
// still there, on this host or another node of the cluster, records it as
// the cutover's new VM. It changes nothing on the host itself: the
// after-cutover steps (old VM's adapters and name, rollback record, fix-up,
// high availability) run as after any cutover.
func (r *mbRunner) AdoptLeftover(ctx context.Context, id, vmID string) error {
	finder, ok := r.target.(mbLeftoverTarget)
	if !ok {
		return errors.New("this computer cannot look at Hyper-V VMs")
	}
	r.mu.Lock()
	plan, err := r.planLocked(id)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	vm := mbFindVM(plan, vmID)
	if vm == nil {
		r.mu.Unlock()
		return errors.New("the VM is no longer in the plan")
	}
	if why := mbAdoptable(vm); why != "" {
		r.mu.Unlock()
		return errors.New(why)
	}
	want := vm.Leftover.ID
	planCopy, vmCopy := *plan, *vm
	vmCopy.Disks = append([]string(nil), vm.Disks...)
	r.mu.Unlock()
	info, err := finder.FindLeftover(ctx, &planCopy, &vmCopy)
	if err != nil {
		return errors.New("the Hyper-V host could not be read: " + err.Error())
	}
	node, running := "", false
	switch {
	case info.Found && info.Count == 1 && strings.EqualFold(info.ID, want):
		running = strings.EqualFold(info.State, "Running")
	case !info.Found && info.Elsewhere != "" && strings.EqualFold(info.ElsewhereID, want):
		node, running = info.Elsewhere, true
	case !info.Found && info.Elsewhere != "":
		return errors.New("the cluster role " + vmCopy.Name + " is on " + info.Elsewhere + " but its VM could not be matched to the one the cutover made, so nothing was recorded")
	case info.Found:
		return errors.New("the VM named " + vmCopy.Name + " on " + info.Host + " is not the one the cutover made (its ID differs), so nothing was recorded")
	default:
		return errors.New("the VM " + vmCopy.Name + " the cutover made is no longer on the Hyper-V host or in its cluster, so nothing was recorded; cut over again")
	}
	// A server that is off is not moved (lab fault 303): unless the plan
	// leaves new VMs off, the VM is started first, and a start that fails
	// leaves the row as it is, with its reason.
	if starter, ok := r.target.(mbAdoptStart); ok && !running && mbSettingsFor(planCopy.Settings, &vmCopy).StartVMs {
		r.logFor(vmCopy.Name, "The VM the cutover made is off. It is started once its old VM is seen to be off.")
		if err := starter.StartMade(ctx, &planCopy, &vmCopy, want); err != nil {
			r.logFor(vmCopy.Name, "The VM the cutover made did not start: "+err.Error())
			return mbAdoptStartFailed(vmCopy.Name, err)
		}
		running = true
	}
	r.mu.Lock()
	plan, err = r.planLocked(id)
	if err == nil {
		vm = mbFindVM(plan, vmID)
	}
	if err != nil || vm == nil {
		r.mu.Unlock()
		return errors.New("the VM is no longer in the plan")
	}
	if why := mbAdoptable(vm); why != "" || !strings.EqualFold(vm.Leftover.ID, want) {
		r.mu.Unlock()
		if why == "" {
			why = "the plan changed while the host was read"
		}
		return errors.New(why)
	}
	now := r.now().UTC()
	reason := ""
	if why := strings.TrimSuffix(vm.Leftover.CreateError, "."); why != "" {
		reason = " Its cutover had stopped: " + why + "."
	}
	// The new VM may have run long before this: its data counts from there.
	since := time.Time{}
	if running || vm.Leftover.Ran {
		since = vm.CutoverFailed
	}
	vm.State, vm.HyperVID, vm.CutOver, vm.CutoverAt, vm.Failures = mbDone, want, now, time.Time{}, 0
	vm.Leftover, vm.CutoverFailed, vm.Error, vm.CutoverPoint = nil, time.Time{}, "", time.Time{}
	vm.Down = nil
	vm.CutoverMissed = time.Time{}
	where := "this host"
	if node != "" {
		where = node
	}
	note := uiWhen(now) + ": the VM the cutover made is used as the new VM (on " + where + ")"
	if !running {
		note += "; it is not running yet, so start it"
	}
	vm.Notes = append(vm.Notes, note+".")
	if _, ok := r.target.(mbHATarget); ok && mbHAWanted(plan, vm) {
		r.beginHALocked(plan, vm, true)
	}
	_ = r.saveLocked()
	planCopy, vmCopy = *plan, *vm
	vmCopy.newSince = since
	r.mu.Unlock()
	r.logFor(vmCopy.Name, "The cutover's new VM "+want+" is used as the new VM on "+where+"."+reason)
	r.record(vmCopy.Name, planCopy.Name, vmActionDone, "Used the VM the cutover made as the new VM.")
	if after, ok := r.target.(mbAdoptTarget); ok {
		go func() {
			notes := after.AfterAdopt(context.Background(), &planCopy, &vmCopy, want, node, running, func(text string) { r.logFor(vmCopy.Name, text) })
			if len(notes) == 0 {
				return
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			if p, err := r.planLocked(id); err == nil {
				if v := mbFindVM(p, vmID); v != nil {
					v.Notes = append(v.Notes, notes...)
					_ = r.saveLocked()
				}
			}
		}()
	}
	return nil
}
