//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// checkpointNewVMs says whether cutovers on this computer checkpoint new
// VMs before their first start (Help > Settings, Recovery points).
func (a *application) checkpointNewVMs() bool {
	return a.checkpointNewVMsFor(nil)
}

// checkpointNewVMsFor uses a plan's own setting when it has one.
func (a *application) checkpointNewVMsFor(own *vmPointPolicy) bool {
	a.mu.Lock()
	computer := a.pointPolicy
	a.mu.Unlock()
	return !vmPointPolicyFor(own, computer).NoCheckpoint
}

func (a *application) tcHours() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.pointPolicy.tcHours()
}

func (a *application) tcStoreNow() *tcStore {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.targetCheckpoints == nil {
		path := ""
		if a.update.appDataRoot != "" {
			path = filepath.Join(a.update.appDataRoot, "Rollback", "target-checkpoints.json")
		}
		a.targetCheckpoints = newTCStore(path)
	}
	return a.targetCheckpoints
}

// tcRun runs one of the checkpoint scripts on this host or the VM's node.
func (a *application) tcRun(ctx context.Context, host, id, name, script string, log func(string)) ([]string, error) {
	if log == nil {
		log = func(string) {}
	}
	return (&rbWindowsOps{a: a}).runHyperV(ctx, &rbRecord{New: rbNew{Kind: "hyperv", Host: host, ID: id, Name: name}}, script, log)
}

// recordFirstStartCheckpoint records the checkpoint the creation script
// took before the VM's first start, and returns the note for the move.
func (a *application) recordFirstStartCheckpoint(plan *vmHyperVPlan, hyperVID, host string) []string {
	if plan == nil || !plan.Checkpoint || plan.CheckpointResult == "" || hyperVID == "" {
		return nil
	}
	id, problem := tcParseKept([]string{plan.CheckpointResult})
	now := time.Now().UTC()
	record := tcRecord{VM: plan.Name, HyperVID: hyperVID, Host: host, CheckpointID: id, Name: tcFirstStartName, Why: "first start", Created: now, RemoveAfter: now.Add(time.Duration(a.tcHours()) * time.Hour)}
	if id == "" {
		a.vmwareLogFor(plan.Name, "No checkpoint was taken before the first start: %s", problem)
		return []string{tcNote(record, problem)}
	}
	if err := a.tcStoreNow().Add(record); err != nil {
		a.vmwareLogFor(plan.Name, "The checkpoint before the first start could not be recorded: %s", err.Error())
	}
	a.vmwareLogFor(plan.Name, "Checkpoint %q taken before the first start; it is removed once the VM's fix-up and checks pass.", tcFirstStartName)
	return []string{tcNote(record, "")}
}

// checkpointBeforeFixup checkpoints a VM before Fix up now when no kept
// checkpoint of it is recorded. A failure is logged and the fix-up goes on.
func (a *application) checkpointBeforeFixup(name, hyperVID, host string) {
	if hyperVID == "" || !a.checkpointNewVMs() {
		return
	}
	store := a.tcStoreNow()
	if _, ok := store.KeptFor(hyperVID); ok {
		return
	}
	now := time.Now().UTC()
	record := tcRecord{VM: name, HyperVID: hyperVID, Host: host, Name: tcFixupName, Why: "fix-up", Created: now, RemoveAfter: now.Add(time.Duration(a.tcHours()) * time.Hour)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	ctx = hvRemoteWithPurpose(ctx, "Taking the checkpoint of "+name+" on {host} through PowerShell remoting.")
	lines, err := a.tcRun(ctx, host, hyperVID, name, tcTakeScript(record), func(text string) { a.vmwareLogFor(name, "%s", text) })
	id, _ := tcParseKept(lines)
	if err != nil || id == "" {
		why := "no checkpoint was reported"
		if err != nil {
			why = err.Error()
		}
		a.vmwareLogFor(name, "No checkpoint was taken before the fix-up (%s); the fix-up goes on.", why)
		return
	}
	record.CheckpointID = id
	store.Add(record)
	a.vmwareLogFor(name, "Checkpoint %q taken before the fix-up; it is removed once the fix-up and checks pass.", tcFixupName)
}

// tcReadyFor is what the sweep knows about one kept checkpoint's VM.
func (a *application) tcReadyFor(r tcRecord, rolledBack, half map[string]bool) tcReadyInput {
	in := tcReadyInput{Record: r, Fix: a.fixups.Get(r.VM), Now: time.Now(), RolledBack: rolledBack[strings.ToLower(r.HyperVID)], HalfBack: half[strings.ToLower(r.HyperVID)]}
	if role, ok := a.roleVMFor(r.VM); ok && strings.EqualFold(role.vm.HyperVID, r.HyperVID) {
		in.Roles = role.roles
		in.RoleCheck = a.roleChecks.Get(r.VM)
	}
	return in
}

// tcRolledBack lists the Hyper-V IDs of new VMs a finished Roll back left
// off (and that are not deleted yet), and in half those whose old VM did not
// start, so the roll back is not finished (rule 621).
func (a *application) tcRolledBack() (out, half map[string]bool) {
	out, half = map[string]bool{}, map[string]bool{}
	a.mu.Lock()
	store := a.rbStoreLocked()
	a.mu.Unlock()
	if store != nil {
		if records, err := store.List(); err == nil {
			for _, r := range records {
				if r.New.Kind != "hyperv" || r.New.ID == "" {
					continue
				}
				switch {
				case r.State == rbStateDone:
					out[strings.ToLower(r.New.ID)] = true
				case rbUnsure(r), r.State == rbStatePartial && rbNewIsOff(r) && rbHalfDone(true, r.Message):
					half[strings.ToLower(r.New.ID)] = true
				}
			}
		}
	}
	if runner, _ := a.mbRunner(); runner != nil {
		plans, _, _ := runner.View()
		for _, plan := range plans {
			for _, vm := range plan.VMs {
				if rb := vm.RolledBack; rb != nil && rb.NewID != "" && rb.Deleted.IsZero() {
					if rbHalfDone(rb.Partial, rb.Message) {
						half[strings.ToLower(rb.NewID)] = true
					} else {
						out[strings.ToLower(rb.NewID)] = true
					}
				}
			}
		}
	}
	return out, half
}

// tcRollbackHolds refuses to touch the checkpoint of a rolled back VM.
func (a *application) tcRollbackHolds(r tcRecord) error {
	done, half := a.tcRolledBack()
	return tcRefuseRolledBack(r.VM, done[strings.ToLower(r.HyperVID)], half[strings.ToLower(r.HyperVID)])
}

// tcTried keeps when each record's removal was last tried, so a removal
// that fails is tried again only every tcRetryEvery.
var tcTried sync.Map

const (
	tcRetryEvery  = 10 * time.Minute
	tcSweepEvery  = 2 * time.Minute
	tcScanEvery   = 6 * time.Hour
	tcMergeEvery  = 15 * time.Second
	tcMergeLimit  = 3 * time.Hour
	tcScanLimit   = 2 * time.Minute
	tcScanFresh   = 10 * time.Minute
	tcKickSweep   = "checkpoints"
	tcRemoveLimit = 30 * time.Minute
)

// removeDueCheckpoints removes every kept checkpoint whose VM passed its
// checks (tcJudgeReady). It runs while the application is open.
func (a *application) removeDueCheckpoints() {
	store := a.tcStoreNow()
	a.mu.Lock()
	store.SetWarnHours(a.pointPolicy.tcWarnHours())
	a.mu.Unlock()
	rolledBack, half := a.tcRolledBack()
	modes := map[string]string{}
	due := store.Due(time.Now(), func(r tcRecord) (bool, string) {
		mode, hold := tcJudgeReady(a.tcReadyFor(r, rolledBack, half))
		modes[r.ID] = mode
		return mode != "", hold
	})
	for _, r := range due {
		if last, ok := tcTried.Load(r.ID); ok && time.Since(last.(time.Time)) < tcRetryEvery {
			continue
		}
		tcTried.Store(r.ID, time.Now())
		why := "the new VM's checks passed"
		a.tcRemove(r.ID, why, modes[r.ID], false)
	}
}

// tcRemove removes one recorded checkpoint and follows Hyper-V's merge
// until the checkpoint is gone and the VM's disks are back on their .vhdx
// files. manual (Remove now) needs no heartbeat.
func (a *application) tcRemove(id, why, mode string, manual bool) error {
	store := a.tcStoreNow()
	record, err := store.Begin(id, "removing")
	if err != nil {
		return err
	}
	log := func(text string) { a.vmwareLogFor(record.VM, "%s", text) }
	script := tcRemoveScript(record, !manual)
	if mode == tcModeRollback {
		script = tcRollbackScript(record)
	}
	ctx, cancel := context.WithTimeout(context.Background(), tcRemoveLimit)
	if manual {
		ctx = hvRemoteWithPurpose(ctx, "Removing the checkpoint of "+record.VM+" on {host} through PowerShell remoting.")
	} else {
		ctx = hvRemoteWithPurpose(ctx, vmBackgroundLine("checkpoint clean-up", "looking whether the checkpoint of "+record.VM+" on {host} can be removed ("+why+")."))
	}
	// A VM no host has any more leaves nothing to remove: close the record
	// rather than keep failing on the host it was recorded on.
	if nowhere, where := a.tcVMNowhere(ctx, record); nowhere {
		cancel()
		store.End(id, func(r *tcRecord) {
			r.State, r.Hold, r.Note = tcStateGone, "", "Already gone: no Hyper-V host has this VM any more ("+where+")."
		})
		log(fmt.Sprintf("The checkpoint %q needs no removal: no Hyper-V host has %s any more (%s).", tcLabel(record.Name), record.VM, where))
		return nil
	}
	lines, err := a.tcRun(ctx, record.Host, record.HyperVID, record.VM, script, log)
	cancel()
	outcome := tcOutcome(lines)
	if wait := tcWaitReason(lines); err == nil && wait != "" {
		store.End(id, func(r *tcRecord) { r.Hold = wait })
		return errors.New(wait)
	}
	if err != nil || outcome != "TC-REMOVING" {
		store.End(id, func(r *tcRecord) {
			switch {
			case err != nil:
				r.Note = "Not removed yet: " + err.Error()
			case outcome == "TC-GONE":
				r.State, r.Hold, r.Note = tcStateGone, "", "The checkpoint is no longer on the VM: its removal had finished, or somebody removed it in Hyper-V."
			default:
				r.Note = "Not removed yet: Hyper-V did not say it removed the checkpoint."
			}
		})
		if err != nil {
			log(fmt.Sprintf("The checkpoint %q could not be removed: %s", tcLabel(record.Name), err.Error()))
			return err
		}
		return nil
	}
	log(fmt.Sprintf("Removing the checkpoint %q (%s); Hyper-V merges it into the VM's disks.", tcLabel(record.Name), why))
	store.Progress(id, "merging", -1)
	deadline := time.Now().Add(tcMergeLimit)
	misses := 0
	for {
		time.Sleep(tcMergeEvery)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		ctx = hvRemoteWithPurpose(ctx, vmBackgroundLine("checkpoint clean-up", "checking how far the merge of "+record.VM+"'s checkpoint is on {host}."))
		lines, err := a.tcRun(ctx, record.Host, record.HyperVID, record.VM, tcMergeScript(record), nil)
		cancel()
		state, ok := tcParseMerge(lines)
		if err != nil || !ok {
			misses++
			// The VM was deleted during the merge, for example before a second
			// cutover: its page would show the old checkpoint as merging.
			if nowhere, where := a.tcVMNowhereNow(record); nowhere {
				store.End(id, func(r *tcRecord) {
					r.State, r.Hold, r.Note = tcStateGone, "", "Already gone: no Hyper-V host has this VM any more ("+where+")."
				})
				log(fmt.Sprintf("The checkpoint %q needs no removal: no Hyper-V host has %s any more (%s).", tcLabel(record.Name), record.VM, where))
				return nil
			}
			if misses >= 8 || time.Now().After(deadline) {
				why := "the VM could not be read"
				if err != nil {
					why = err.Error()
				}
				store.End(id, func(r *tcRecord) {
					r.Note = "Removal asked for; the merge could not be followed: " + why + ". Check now reads it again."
				})
				return errors.New(why)
			}
			continue
		}
		misses = 0
		store.Progress(id, "merging", state.Percent())
		if state.Done() {
			now := time.Now().UTC()
			store.End(id, func(r *tcRecord) {
				r.State, r.Hold, r.RemovedAt = tcStateRemoved, "", now
				r.Note = "Removed (" + why + "); Hyper-V merged it into the VM's disks, which are back on their .vhdx files."
			})
			log(fmt.Sprintf("The checkpoint %q was removed; the VM's disks are back on their .vhdx files.", tcLabel(record.Name)))
			return nil
		}
		if time.Now().After(deadline) {
			note := "Hyper-V is still merging after three hours."
			if !state.Present && len(state.AVHDX()) > 0 {
				note = "The checkpoint is gone but the VM still runs on " + strings.Join(state.AVHDX(), ", ") + "."
			}
			store.End(id, func(r *tcRecord) { r.Note = note })
			log(note)
			return errors.New(note)
		}
	}
}

// tcAfterRollback leaves the checkpoints of a rolled back VM as they are: its
// disks hold what was written on it since it first ran (rule 649).
func (a *application) tcAfterRollback(hyperVID string, log func(string)) {
	store := a.tcStoreNow()
	for _, r := range store.ForVM(hyperVID) {
		if tcKeptState(r.State) {
			store.SetHold(r.ID, tcHoldRolledBack)
			log("The new VM keeps its checkpoint " + tcLabel(r.Name) + " and everything written on it. Migrate again or Delete the new VM removes both.")
		}
	}
}

// tcAfterHalfRollback says at once that the checkpoints of a VM whose roll
// back is not finished stay; the next sweep would only say it minutes later.
func (a *application) tcAfterHalfRollback(hyperVID string) {
	store := a.tcStoreNow()
	for _, r := range store.ForVM(hyperVID) {
		if tcKeptState(r.State) {
			store.SetHold(r.ID, tcHoldHalfBack)
		}
	}
}

// tcBeforeDelete applies and removes the kept checkpoints of a rolled back VM
// that is deleted now, so its copies are as they were before it first ran.
// A failure doesn't stop the deletion: the copies are read again after it.
func (a *application) tcBeforeDelete(hyperVID string, log func(string)) {
	for _, r := range a.tcStoreNow().ForVM(hyperVID) {
		if !tcKeptState(r.State) {
			continue
		}
		if err := a.tcRemove(r.ID, "the rolled back VM is deleted", tcModeRollback, true); err != nil {
			log("The new VM was not turned back to its checkpoint " + tcLabel(r.Name) + " (" + rbReason(err) + "). It is deleted as it is, and the copies are read again.")
			continue
		}
		log("The new VM was turned back to its checkpoint " + tcLabel(r.Name) + " and the checkpoint was removed.")
	}
}

// tcScanComputers lists the Hyper-V computers this application reaches:
// this computer, its cluster's nodes and the connected host or cluster.
func (a *application) tcScanComputers() []string {
	self := []string{}
	if vmHyperVHere() {
		self = append(self, "")
	}
	local := vmOwnerUpNodes(a.localCluster().Nodes)
	a.mu.Lock()
	remote := []string{}
	if info := a.hvRemote.info; info != nil {
		remote = append(remote, a.hvRemote.host)
		remote = append(remote, vmOwnerUpNodes(info.Nodes)...)
	}
	a.mu.Unlock()
	return a.vmOwnerNormalize(vmOwnerCandidates(self, local, remote, a.tcLearnedHosts()))
}

// tcLearnedHosts are the hosts kept checkpoint records name and the
// cluster nodes the last scan reported, so an admin computer that is no
// cluster member, with no host connected, still reads every node a VM may
// have moved to (rule 184).
func (a *application) tcLearnedHosts() []string {
	out := []string{}
	store := a.tcStoreNow()
	for _, r := range store.List() {
		if tcKeptState(r.State) && strings.TrimSpace(r.Host) != "" {
			out = append(out, r.Host)
		}
	}
	if view := store.Scan(); view != nil {
		out = append(out, view.Nodes...)
	}
	return out
}

// tcKnownVMs maps the Hyper-V IDs of the VMs this application made to
// their names.
func (a *application) tcKnownVMs() map[string]string {
	known := map[string]string{}
	for _, r := range a.tcStoreNow().List() {
		known[strings.ToLower(r.HyperVID)] = r.VM
	}
	a.mu.Lock()
	store := a.rbStoreLocked()
	a.mu.Unlock()
	if store != nil {
		if records, err := store.List(); err == nil {
			for _, r := range records {
				if r.New.Kind == "hyperv" && r.New.ID != "" {
					known[strings.ToLower(r.New.ID)] = r.New.Name
				}
			}
		}
	}
	if runner, _ := a.mbRunner(); runner != nil {
		plans, _, _ := runner.View()
		for _, plan := range plans {
			for _, vm := range plan.VMs {
				if vm.HyperVID != "" {
					known[strings.ToLower(vm.HyperVID)] = vm.Name
				}
				if vm.RolledBack != nil && vm.RolledBack.NewID != "" {
					known[strings.ToLower(vm.RolledBack.NewID)] = vm.Name
				}
			}
		}
	}
	return known
}

// tcReadComputers runs the read-only scan on each computer at once, then
// on any cluster node the answers name that was not read yet.
func (a *application) tcReadComputers(ctx context.Context, computers []string) ([]tcScanAnswer, map[string]string) {
	answers := []tcScanAnswer{}
	errs := map[string]string{}
	read := map[string]bool{}
	for round := 0; round < 2 && len(computers) > 0; round++ {
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, node := range computers {
			read[strings.ToLower(a.vmOwnerLocal(node))] = true
			wg.Add(1)
			go func(node string) {
				defer wg.Done()
				name := node
				if name == "" {
					name = a.computerName
				}
				ctx, cancel := context.WithTimeout(hvRemoteWithPurpose(ctx, vmBackgroundLine("checkpoint scan", "reading the checkpoints on {host}.")), tcScanLimit)
				lines, err := a.runHostScript(ctx, node, tcScanScript(a.guestOfflineReport(node)))
				cancel()
				answer, ok := tcParseScan(lines)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case ok:
					if answer.Computer == "" {
						answer.Computer = name
					}
					answers = append(answers, answer)
				case err != nil:
					errs[name] = err.Error()
				default:
					errs[name] = "the host gave no answer"
				}
			}(node)
		}
		wg.Wait()
		next := []string{}
		for _, answer := range answers {
			for _, node := range answer.Nodes {
				local := a.vmOwnerLocal(node)
				already := read[strings.ToLower(local)]
				for _, other := range answers {
					if mbSameNode(other.Computer, node) {
						already = true
					}
				}
				if !already {
					read[strings.ToLower(local)] = true
					next = append(next, local)
				}
			}
		}
		computers = next
	}
	return answers, errs
}

// tcScan reads every Hyper-V computer this application reaches, keeps the
// result and adopts this application's own unrecorded checkpoints.
func (a *application) tcScan(ctx context.Context) (*tcScanView, error) {
	store := a.tcStoreNow()
	computers := a.tcScanComputers()
	if len(computers) == 0 {
		return nil, errors.New("this computer is not a Hyper-V host and no Hyper-V host or cluster is connected")
	}
	if !store.BeginScan() {
		return store.Scan(), nil
	}
	answers, errs := a.tcReadComputers(ctx, computers)
	a.mu.Lock()
	warn := a.pointPolicy.tcWarnHours()
	a.mu.Unlock()
	res := tcJudgeScan(answers, errs, store.List(), a.tcKnownVMs(), time.Now(), warn)
	store.EndScan(&res)
	for _, r := range res.Adopt {
		a.vmwareLogFor(r.VM, "Found the checkpoint %q on %s that no record named; it is recorded now and removed once the VM's checks pass.", tcLabel(r.Name), r.Host)
	}
	return store.Scan(), nil
}

// tcAdoptOn records this application's checkpoints on one VM (by ID) of
// one computer, for a VM adopted after a cutover whose start failed.
func (a *application) tcAdoptOn(ctx context.Context, host, hyperVID, name string, log func(string)) {
	if hyperVID == "" {
		return
	}
	node, err := a.vmOwnerNode(ctx, hyperVID, name, host, nil)
	if err != nil {
		node = host
	}
	answers, _ := a.tcReadComputers(ctx, []string{a.vmOwnerLocal(node)})
	res := tcJudgeScan(answers, nil, a.tcStoreNow().List(), map[string]string{strings.ToLower(hyperVID): name}, time.Now(), 0)
	for _, r := range res.Adopt {
		if !strings.EqualFold(r.HyperVID, hyperVID) {
			continue
		}
		if got, added := a.tcStoreNow().Adopt(r); added {
			log("Found the checkpoint " + tcLabel(got.Name) + " the cutover took before its first start; it is recorded and removed once the VM's checks pass.")
		}
	}
}

func (a *application) tcRestore(id string) error {
	store := a.tcStoreNow()
	record, err := store.Begin(id, "going back")
	if err != nil {
		return err
	}
	if !a.beginCriticalOperation() {
		store.End(id, nil)
		return errors.New("an update is being installed")
	}
	go func() {
		defer a.endCriticalOperation()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		a.vmwareLogFor(record.VM, "Going back to the checkpoint %q.", tcLabel(record.Name))
		ctx = hvRemoteWithPurpose(ctx, "Going back to the checkpoint of "+record.VM+" on {host} through PowerShell remoting.")
		var lines []string
		if err = a.oldVMOffBeforeStart(ctx, record.VM, record.HyperVID, record.Host, "go back again", func(text string) { a.vmwareLogFor(record.VM, "%s", text) }); err == nil {
			lines, err = a.tcRun(ctx, record.Host, record.HyperVID, record.VM, tcRestoreScript(record), func(text string) { a.vmwareLogFor(record.VM, "%s", text) })
		}
		outcome := tcOutcome(lines)
		now := time.Now().UTC()
		store.End(id, func(r *tcRecord) {
			switch {
			case err != nil:
				r.Note = "Going back failed: " + err.Error()
			case outcome == "TC-GONE":
				r.State, r.Note = tcStateGone, "The checkpoint was no longer on the VM, so nothing was changed."
			default:
				r.State, r.Restored = tcStateRestored, now
				r.Note = "Went back to it " + uiWhen(now) + " and started the VM again."
				// It stays until its time is up again, counted from now.
				if minimum := now.Add(time.Duration(a.tcHours()) * time.Hour); r.RemoveAfter.Before(minimum) {
					r.RemoveAfter = minimum
				}
			}
		})
		if err != nil {
			a.vmwareLogFor(record.VM, "Going back to the checkpoint %q failed: %s", tcLabel(record.Name), err.Error())
			return
		}
		if outcome == "TC-RESTORED" {
			a.vmwareLogFor(record.VM, "Went back to the checkpoint %q and started %s again.", tcLabel(record.Name), record.VM)
			a.fixups.Set(guestFixStatus{VM: record.VM, HyperVID: record.HyperVID, Host: record.Host, Via: "checkpoint", State: guestFixFailed,
				Message: "Went back to the checkpoint " + tcLabel(record.Name) + " at " + uiClock(now) + ", so the fix-up has to run again. Use Fix up now.", Started: now, Finished: now})
		}
	}()
	return nil
}

func (a *application) handleTargetCheckpoints(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	store := a.tcStoreNow()
	if request.Method == http.MethodGet {
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "checkpoints": store.List(), "scan": store.Scan()})
		return
	}
	if request.Method != http.MethodPost {
		writeJSON(response, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET or POST is required."})
		return
	}
	var input struct {
		Action  string `json:"action"`
		ID      string `json:"id"`
		Confirm string `json:"confirm"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(response, request.Body, 8*1024))
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": "The request could not be read."})
		return
	}
	if input.Action == "scan" {
		go a.tcScan(context.Background())
		a.kicks.Kick(waitKickKey(tcKickSweep, ""))
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "checkpoints": store.List(), "scan": store.Scan()})
		return
	}
	record, ok := store.Get(input.ID)
	if !ok {
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": "That checkpoint is not recorded here."})
		return
	}
	if err := a.rollingBack(record.HyperVID); err != nil {
		writeJSON(response, http.StatusConflict, map[string]any{"ok": false, "error": err.Error() + "."})
		return
	}
	var err error
	switch input.Action {
	case "restore":
		if !strings.EqualFold(strings.TrimSpace(input.Confirm), record.VM) {
			err = errors.New("confirm with the VM's name, " + record.VM)
			break
		}
		if err = a.tcRollbackHolds(record); err != nil {
			break
		}
		err = a.tcRestore(record.ID)
	case "remove":
		if !strings.EqualFold(strings.TrimSpace(input.Confirm), record.VM) {
			err = errors.New("confirm with the VM's name, " + record.VM)
			break
		}
		if !tcKeptState(record.State) {
			err = errors.New("the checkpoint " + tcLabel(record.Name) + " of " + record.VM + " is no longer kept")
			break
		}
		if err = a.tcRollbackHolds(record); err != nil {
			break
		}
		go a.tcRemove(record.ID, "removed by hand", "", true)
	default:
		err = errors.New("unknown action")
	}
	if err != nil {
		message := err.Error()
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": strings.ToUpper(message[:1]) + message[1:] + "."})
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "checkpoints": store.List(), "scan": store.Scan()})
}

// targetCheckpointsLocked lists the records for the state response; the
// caller holds a.mu, so the store is read only when it is already open.
func (a *application) targetCheckpointsLocked() []tcRecord {
	if a.targetCheckpoints == nil {
		return []tcRecord{}
	}
	return a.targetCheckpoints.List()
}

// targetCheckpointScanLocked is the latest scan for the state response.
func (a *application) targetCheckpointScanLocked() *tcScanView {
	if a.targetCheckpoints == nil {
		return nil
	}
	return a.targetCheckpoints.Scan()
}

// runTargetCheckpoints opens the records and removes checkpoints whose VM
// passed its checks every tcSweepEvery (sooner after Check now), and scans
// every Hyper-V computer this application reaches at start and every
// tcScanEvery while the application is open.
func (a *application) runTargetCheckpoints() {
	a.tcStoreNow()
	hvRegisterCheckSource(tcCheckSource, func(ctx context.Context, _ hvBuildPlan) (any, error) {
		if view := a.tcStoreNow().Scan(); view != nil && !view.Running && time.Since(view.At) < tcScanFresh {
			return view, nil
		}
		return a.tcScan(ctx)
	})
	go func() {
		time.Sleep(2 * time.Minute)
		for {
			if len(a.tcScanComputers()) > 0 {
				a.tcScan(context.Background())
			}
			time.Sleep(tcScanEvery)
		}
	}()
	for {
		a.removeDueCheckpoints()
		a.kicks.Wait(waitKickKey(tcKickSweep, ""), tcSweepEvery)
	}
}

// tcVMNowhereNow is tcVMNowhere with a limit of its own.
func (a *application) tcVMNowhereNow(r tcRecord) (bool, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return a.tcVMNowhere(ctx, r)
}

// tcVMNowhere asks every host this application knows whether it holds the
// record's VM. It answers true only when every host answered and none has
// it, with the hosts asked.
func (a *application) tcVMNowhere(ctx context.Context, r tcRecord) (bool, string) {
	if r.HyperVID == "" {
		return false, ""
	}
	candidates := a.vmOwnerNormalize(vmOwnerCandidates([]string{a.vmOwnerLocal(r.Host)}, a.tcScanComputers()))
	ctx = hvRemoteLookupPurpose(ctx, r.VM)
	result, err := vmOwnerResolve(ctx, r.VM, candidates, func(ctx context.Context, node string) ([]string, error) {
		return a.runHostScript(ctx, node, vmOwnerScript(r.HyperVID, a.guestOfflineReport(node)))
	})
	if err != nil || result.Found || len(result.Failures) > 0 || result.Answered == 0 {
		return false, ""
	}
	names := []string{}
	for _, c := range candidates {
		if c == "" {
			c = a.computerName
		}
		names = append(names, c)
	}
	return true, strings.Join(names, ", ")
}
