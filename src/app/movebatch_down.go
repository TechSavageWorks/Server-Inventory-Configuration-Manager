package main

// A server a stopped cutover left off (3.6.103, lab 2026-12-28): the
// application stopped (a power cut) right after a plan's cutover had shut
// the old VM down. The server was off on both hosts, but the row said the
// same words as when nothing had happened yet, and "it copies again by
// itself". The plan VM now carries what is known about its old VM (mbVM.Down):
// it is read from the source host every minute, the row and Jobs say in red
// that the server is off, and offer Finish the cutover and Start the old VM.
// Neither ever starts by itself.

import (
	"context"
	"errors"
	"strings"
	"time"
)

const (
	mbDownUnknown = "unknown"
	mbDownOff     = "off"
	mbDownStart   = "start"

	// What the new host showed of the new VM while the old one is off
	// (rule 644). "" when it was not looked at, or has a VM that is not ours.
	mbNewNone    = "none"
	mbNewOff     = "off"
	mbNewRuns    = "runs"
	mbNewUnknown = "unknown"

	// mbDownCheckEvery is how often the old VM is read while its server may
	// be off.
	mbDownCheckEvery = 50 * time.Second

	// mbOldWatch is how long the old VM is read after Start the old VM:
	// "started" is not "stays on" (rule 667).
	mbOldWatch = time.Hour

	mbInterruptedText = "The application stopped during the cutover. Check the source VM, then cut over again."
)

// mbDown is a cutover that stopped and may have left its server off.
type mbDown struct {
	// Stopped is when the cutover stopped, or when it began for one the
	// application did not see end (Interrupted).
	Stopped     time.Time `json:"stopped"`
	Interrupted bool      `json:"interrupted,omitempty"`
	// Restarted: Start the old VM started it at Stopped, and it went off.
	Restarted bool      `json:"restarted,omitempty"`
	State     string    `json:"state"`
	Checked   time.Time `json:"checked,omitempty"`
	// Problem is why the old VM could not be read last time.
	Problem string `json:"problem,omitempty"`
	// New is what the new host shows of the new VM, NewHost that host and
	// NewProblem why it could not be read.
	New        string `json:"new,omitempty"`
	NewHost    string `json:"newHost,omitempty"`
	NewProblem string `json:"newProblem,omitempty"`
	// Step is "start" while Start the old VM runs, Error its last failure.
	Step  string `json:"step,omitempty"`
	Error string `json:"error,omitempty"`
}

// mbDownTarget starts the old VM of a plan VM on its source host.
type mbDownTarget interface {
	StartOld(ctx context.Context, plan *mbPlan, vm *mbVM, log func(string)) error
}

// mbDownShown is true while the row shows the stopped cutover: a cutover
// that runs again, or a VM that is cut over or rolled back, has its own words.
func mbDownShown(vm *mbVM) bool {
	return vm.Down != nil && vm.State != mbCutting && vm.State != mbCopying && vm.State != mbDone && !mbRolledBackHeld(vm)
}

// mbDownText is the line of the plan row and of Jobs.
func mbDownText(vm *mbVM) string {
	d := vm.Down
	text := vm.Name + " is off: its cutover stopped on " + uiWhen(d.Stopped) + ", after the old VM was shut down. Nobody can use this server. Finish the cutover, or start the old VM. Neither happens by itself."
	if d.Interrupted {
		text = vm.Name + " is off: the application stopped during its cutover, which began on " + uiWhen(d.Stopped) + ". Nobody can use this server. Finish the cutover, or start the old VM. Neither happens by itself."
	}
	if d.Restarted {
		text = vm.Name + " is off: its old VM was started again on " + uiWhen(d.Stopped) + ", but it is off now. Nobody can use this server. Start the old VM again and look at its console, or finish the cutover. Neither happens by itself."
	}
	switch {
	case d.Step == mbDownStart:
		return "Starting the old VM of " + vm.Name + "."
	case d.State != mbDownOff:
		text = vm.Name + " may be off: the application stopped during its cutover, which began on " + uiWhen(d.Stopped) + ", and the old VM has not been read since."
		if d.Problem != "" {
			text += " " + d.Problem
		}
	}
	if d.Step == "" && (d.New == mbNewRuns || d.New == mbNewUnknown) {
		text = mbDownNewText(vm.Name, d)
	}
	if d.Error != "" {
		text += " The old VM was not started: " + strings.TrimSuffix(d.Error, ".") + "."
	}
	return text
}

// mbDownNewText is the line while the new VM runs, or may run: then nobody
// can say that the server is off (lab fault 270). mpDownText in index.html
// says the same.
func mbDownNewText(name string, d *mbDown) string {
	old, host := "The old VM is off.", vmNonEmpty(d.NewHost, "the new Hyper-V host")
	if d.State != mbDownOff {
		old = strings.TrimSpace("Whether the old VM is off is not known. " + d.Problem)
	}
	if d.New == mbNewRuns {
		return "The cutover of " + name + " stopped before it was finished, but the new VM runs on " + host + ". " + old + " Finish the cutover with that VM."
	}
	text := "The cutover of " + name + " stopped on " + uiWhen(d.Stopped) + ". " + old + " The new VM may be running on " + host + ", which could not be read, so it is not known whether this server can be used."
	if d.NewProblem != "" {
		text += " " + strings.TrimSuffix(d.NewProblem, ".") + "."
	}
	return text + " It is read again every minute. If " + host + " stays away, make sure that it is off before you start the old VM on its own host."
}

// ReadDownNew looks on the new host for the VM a stopped cutover may have
// made. failed carries the hosts that did not answer in this pass, so ten VMs
// of one lost host wait for it once.
func (r *mbRunner) ReadDownNew(ctx context.Context, id, vmID string, failed map[string]error) {
	if _, ok := r.target.(mbLeftoverTarget); !ok {
		return
	}
	r.mu.Lock()
	plan, err := r.planLocked(id)
	var vm *mbVM
	if err == nil {
		vm = mbFindVM(plan, vmID)
	}
	if vm == nil || !mbDownShown(vm) || vm.Down.Step != "" || mbLeftoverBusy(vm) {
		r.mu.Unlock()
		return
	}
	host := mbUncheckedLeftover(plan, vm, r.now()).Host
	key := id + "|" + vm.Node + "|" + vm.StartedOn
	r.mu.Unlock()
	lo, err := (*mbLeftover)(nil), failed[key]
	if err == nil {
		if lo, err = r.CheckLeftover(ctx, id, vmID); err != nil && failed != nil {
			failed[key] = err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if plan, perr := r.planLocked(id); perr != nil {
		return
	} else if vm = mbFindVM(plan, vmID); vm == nil || !mbDownShown(vm) || vm.Down.Step != "" {
		return
	}
	if r.noteDownNewLocked(vm, lo, host, err) {
		_ = r.saveLocked()
	}
}

// noteDownNewLocked keeps what a reading of the new host says about the new
// VM of a stopped cutover, whoever asked for it (lab fault 277: the red box
// said "off" above a box that said "running"). It reports a change.
func (r *mbRunner) noteDownNewLocked(vm *mbVM, lo *mbLeftover, host string, err error) bool {
	if !mbDownShown(vm) {
		return false
	}
	d, was, text := vm.Down, *vm.Down, vm.Error
	d.New, d.NewHost, d.NewProblem = mbNewOf(lo), vmNonEmpty(host, d.NewHost), ""
	if lo != nil {
		d.NewHost = vmNonEmpty(lo.Host, d.NewHost)
	}
	if err != nil {
		d.New, d.NewProblem = mbNewUnknown, err.Error()
	}
	vm.Error = mbCreateFailedNow(vm.Error, lo, err == nil)
	if d.New == was.New && d.NewHost == was.NewHost && d.NewProblem == was.NewProblem && vm.Error == text {
		return false
	}
	if err != nil {
		mbLeftoverLastSeen(vm.Leftover, d.NewHost)
	}
	// Before the old VM was read once, SetDown says both in one line.
	if d.New != was.New && !mbDownUnread(d) && (d.New == mbNewRuns || d.New == mbNewUnknown) {
		r.logFor(vm.Name, mbDownNewText(vm.Name, d))
	}
	return true
}

// mbNewOf is what a found VM means for a stopped cutover.
func mbNewOf(lo *mbLeftover) string {
	switch {
	case lo == nil:
		return mbNewNone
	case !lo.Ours:
		return ""
	case strings.EqualFold(lo.State, "off"):
		return mbNewOff
	}
	return mbNewRuns
}

// mbDownInterrupted marks a VM whose cutover ran when the application
// stopped. Whether the old VM is off is read from its host later.
func mbDownInterrupted(vm *mbVM) {
	mbDropRefusedPlacement(vm)
	vm.Down = &mbDown{Stopped: vm.LastAttempt, Interrupted: true, State: mbDownUnknown}
}

// mbDropRefusedPlacement forgets that an earlier cutover found no host with
// room: what the VM's next round says counts, and the next cutover reads the
// hosts again.
func mbDropRefusedPlacement(vm *mbVM) {
	if vm.Placement != nil && vm.Placement.Chosen == "" {
		vm.Placement = nil
	}
}

// mbDownUnread is true until the hosts were read once after a cutover that the
// application did not see end.
func mbDownUnread(d *mbDown) bool {
	return d.State != mbDownOff && d.Problem == ""
}

// mbLeftoverGivenUp rewrites the new VM of a cutover that was given up: the
// old VM is in use again, so the new one can only be removed, never used
// (lab fault 317).
func mbLeftoverGivenUp(vm *mbVM) {
	lo := vm.Leftover
	if lo == nil {
		return
	}
	lo.FromCutover, lo.CreateError = false, ""
	mbMarkAdoptable(vm, lo)
	if lo.Ours {
		lo.Why = "The cutover was given up and the old VM is in use again. The new VM " + lo.Name + " that it made is still on " + vmNonEmpty(lo.Host, "the Hyper-V host") + "."
	}
}

// mbAwaitsSync says that vm migrates again after a roll back and was not
// synced since: its copies still hold what the new VM wrote (lab fault 316).
func mbAwaitsSync(vm *mbVM) bool {
	return vm.Seeded && vm.State != mbDone && vm.RolledBack != nil && !vm.RolledBack.Again.IsZero() && vm.LastSync.Before(vm.RolledBack.Again)
}

const mbAwaitsText = "Its copies still hold what the new VM wrote until the first sync after Migrate again."

// mbCopiesInUse says, after "X does not sync", why nobody may touch the
// copies of vm now, or "". A new VM that runs on them has already changed
// them, so a check would call a good copy damaged (rule 663).
func mbCopiesInUse(vm *mbVM) string {
	if vm.Leftover != nil {
		return "while a VM named " + vm.Name + " is on the Hyper-V host, because it may run on the copies"
	}
	if mbDownNewMayRun(vm) {
		return "until its Hyper-V host was read, because the new VM may run on the copies"
	}
	return ""
}

// mbDownNewMayRun is true while the new VM may run on the copies: nothing
// writes to them then, whoever asks (lab fault 306).
func mbDownNewMayRun(vm *mbVM) bool {
	return mbDownShown(vm) && (mbDownUnread(vm.Down) || vm.Down.New == mbNewRuns || vm.Down.New == mbNewUnknown)
}

// mbDownHolds keeps copies from starting by themselves while the server is
// off, so a cutover that finishes the job never has to wait for one.
func mbDownHolds(vm *mbVM) bool {
	return vm.Down != nil && (vm.Down.State == mbDownOff && !vm.SyncNow || mbDownNewMayRun(vm))
}

// mbOldWatched is true while an old VM that Start the old VM started is read,
// to say so when it doesn't stay on.
func mbOldWatched(vm *mbVM, now time.Time) bool {
	return vm.Down == nil && !vm.OldStarted.IsZero() && now.Sub(vm.OldStarted) < mbOldWatch &&
		vm.State != mbCutting && vm.State != mbDone && !mbRolledBackHeld(vm) && !mbLeftoverBusy(vm)
}

// noteOldLocked takes one reading of a watched old VM. Two readings in a row
// must say off, so a restart of its system is none. Caller holds r.mu.
func (r *mbRunner) noteOldLocked(plan *mbPlan, vm *mbVM, read vmOldVMRead, problem string) {
	now := r.now()
	vm.oldRead = now
	if problem != "" {
		return
	}
	if read.PowerState != "poweredOff" {
		vm.oldOff = time.Time{}
		return
	}
	if vm.oldOff.IsZero() {
		vm.oldOff = now
		return
	}
	// Checked stays empty, so the new host is read in the next pass.
	vm.Down = &mbDown{Stopped: vm.OldStarted, Restarted: true, State: mbDownOff}
	vm.OldStarted, vm.oldOff = time.Time{}, time.Time{}
	r.logFor(vm.Name, mbDownText(vm))
	if r.act != nil {
		r.act(vm.Name, plan.Name, vmActionFailed, mbDownText(vm))
	}
	_ = r.saveLocked()
}

// DownsDue lists the VMs whose old VM should be read now.
func (r *mbRunner) DownsDue() []mbOldVMCheck {
	r.mu.Lock()
	defer r.mu.Unlock()
	now, out := r.now(), []mbOldVMCheck{}
	for _, plan := range r.plans {
		for _, vm := range plan.VMs {
			if mbDownShown(vm) && vm.Down.Step == "" && now.Sub(vm.Down.Checked) >= mbDownCheckEvery ||
				mbOldWatched(vm, now) && now.Sub(vm.oldRead) >= mbDownCheckEvery {
				out = append(out, mbOldVMCheck{Plan: plan.ID, Server: plan.Server, Settings: mbSettingsFor(plan.Settings, vm), VMID: vm.ID, Name: vm.Name})
			}
		}
	}
	return out
}

// CheckDown makes the next reading of a VM's old VM due now (Check now).
func (r *mbRunner) CheckDown(id, vmID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.planLocked(id)
	if err != nil {
		return err
	}
	vm := mbFindVM(plan, vmID)
	if vm == nil || !mbDownShown(vm) {
		return errors.New("this VM has no stopped cutover")
	}
	vm.Down.Checked = time.Time{}
	return nil
}

// downName is the name to confirm Start the old VM with, empty when the VM
// is not in the plan.
func (r *mbRunner) downName(id, vmID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if plan, err := r.planLocked(id); err == nil {
		if vm := mbFindVM(plan, vmID); vm != nil {
			return vm.Name
		}
	}
	return ""
}

// remoteHostOf is the other computer that the plan makes the new VM on ("" for
// this one), and the VM's name.
func (r *mbRunner) remoteHostOf(id, vmID string) (host, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if plan, err := r.planLocked(id); err == nil {
		if vm := mbFindVM(plan, vmID); vm != nil {
			return plan.Settings.RemoteHost, vm.Name
		}
	}
	return "", ""
}

// NoteDownRead records a reading of the old VM. The new host is read before an
// old VM is said to be off: for half a minute the row said "nobody can use
// this server" and offered Start the old VM while the new one ran (lab fault
// 306).
func (r *mbRunner) NoteDownRead(ctx context.Context, id, vmID string, read vmOldVMRead, problem string, failed map[string]error) {
	if problem != "" || read.PowerState != "poweredOn" {
		r.ReadDownNew(ctx, id, vmID, failed)
	}
	r.SetDown(id, vmID, read, problem)
}

// SetDown records a reading of the old VM, or why it could not be read. An
// old VM that runs ends it: nothing is down.
func (r *mbRunner) SetDown(id, vmID string, read vmOldVMRead, problem string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.planLocked(id)
	if err != nil {
		return
	}
	vm := mbFindVM(plan, vmID)
	if vm != nil && mbOldWatched(vm, r.now()) {
		r.noteOldLocked(plan, vm, read, problem)
		return
	}
	if vm == nil || !mbDownShown(vm) || vm.Down.Step != "" {
		return
	}
	d := vm.Down
	changed, first := d.Problem != problem, mbDownUnread(d)
	d.Checked, d.Problem = r.now().UTC(), problem
	switch {
	case problem != "":
		if first && (d.New == mbNewRuns || d.New == mbNewUnknown) {
			r.logFor(vm.Name, mbDownText(vm))
		}
	case read.Missing:
		d.Problem = "The old VM is no longer on " + plan.Server + "."
		changed = true
	case read.PowerState == "poweredOn":
		interrupted := d.Interrupted
		vm.Down = nil
		if interrupted && vm.Error == mbInterruptedText {
			vm.Error = "The application stopped during the cutover. The old VM is running, so nothing was lost. Cut over again when you are ready."
		}
		r.logFor(vm.Name, "The old VM is running on "+plan.Server+".")
		changed = true
	case d.State != mbDownOff:
		d.State, changed = mbDownOff, true
		r.logFor(vm.Name, mbDownText(vm))
		if r.act != nil {
			r.act(vm.Name, plan.Name, vmActionFailed, mbDownText(vm))
		}
	}
	if changed {
		_ = r.saveLocked()
	}
}

// BeginStartOld is Start the old VM: it gives the cutover up. The Hyper-V
// host is read first, so the old VM never starts beside a new one that runs.
func (r *mbRunner) BeginStartOld(id, vmID string) error {
	target, ok := r.target.(mbDownTarget)
	if !ok {
		return errors.New("this computer cannot start the old VM")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.planLocked(id)
	if err != nil {
		return err
	}
	vm := mbFindVM(plan, vmID)
	switch {
	case vm == nil:
		return errors.New("the VM is no longer in the plan")
	case !mbDownShown(vm):
		return errors.New(vm.Name + " has no stopped cutover")
	case vm.Down.Step != "":
		return errors.New("the old VM of " + vm.Name + " is already being started")
	case mbLeftoverBusy(vm):
		return errors.New(vm.Name + " is being cleaned up and then cut over; it can't be started now")
	}
	vm.Down.Step, vm.Down.Error, vm.CutoverAt = mbDownStart, "", time.Time{}
	_ = r.saveLocked()
	planCopy, vmCopy := *plan, *vm
	go r.startOld(target, &planCopy, &vmCopy)
	return nil
}

func (r *mbRunner) startOld(target mbDownTarget, plan *mbPlan, vm *mbVM) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	log := func(text string) { r.logFor(vm.Name, text) }
	err := func() error {
		if _, ok := r.target.(mbLeftoverTarget); ok {
			lo, err := r.CheckLeftover(ctx, plan.ID, vm.ID)
			if err != nil {
				return errors.New("the new Hyper-V host could not be read, so a new VM may be running there: " + err.Error())
			}
			if lo != nil && strings.ToLower(lo.State) != "off" {
				return errors.New("a VM named " + lo.Name + " on " + vmNonEmpty(lo.Host, "the new host") + " is not off, so both could run at once")
			}
		}
		return target.StartOld(ctx, plan, vm, log)
	}()
	r.mu.Lock()
	defer r.mu.Unlock()
	now, findErr := r.planLocked(plan.ID)
	if findErr != nil {
		return
	}
	row := mbFindVM(now, vm.ID)
	if row == nil || row.Down == nil {
		return
	}
	row.Down.Step = ""
	if err != nil {
		row.Down.Error = err.Error()
		r.logFor(row.Name, "The old VM was not started: "+err.Error())
	} else {
		row.Down, row.NeedsYou, row.CutoverFailed, row.Error = nil, nil, time.Time{}, ""
		row.State = mbReadyOrWaiting(row)
		row.OldStarted, row.oldRead, row.oldOff = r.now().UTC(), r.now(), time.Time{}
		mbLeftoverGivenUp(row)
		row.Notes = append(row.Notes, uiWhen(r.now())+": the cutover was given up and the old VM was started again.")
		r.logFor(row.Name, "The old VM was started again. Copies carry on; cut over again when you are ready.")
	}
	_ = r.saveLocked()
}
