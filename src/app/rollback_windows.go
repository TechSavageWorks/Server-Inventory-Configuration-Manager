//go:build windows

package main

// Roll back (rollback.go) on Windows: the records each cutover leaves, the
// /api/rollback endpoints and the platform steps. The new VM is reached on
// this Hyper-V host with the Hyper-V module, on a remote host or cluster node
// through Connect-HyperVTarget.ps1 (PowerShell remoting only), or on
// HyperCore, Nutanix AHV or Proxmox VE through the connected platform; the
// old VM through vSphere, the source Hyper-V host (Move-HyperVVM.ps1, WMI) or
// the replication agent. Nothing is copied to any server and no service,
// task or WMI process is created.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type rbRuntime struct {
	store   *rbStore
	list    []rbRecord
	loaded  bool
	loadErr string
	running string
	cancel  context.CancelFunc
	serial  uint64
	// names is held while an old VM gets its MIGRATED name, so a roll back
	// begins before the rename or after it, never during it (rule 584).
	names sync.Mutex
}

// rbView is a record with what the page shows beside it.
type rbView struct {
	rbRecord
	Window      string   `json:"window"`
	DataWarning string   `json:"dataWarning"`
	DCWarning   string   `json:"dcWarning,omitempty"`
	Planned     []rbStep `json:"planned"`
}

type rbStateResponse struct {
	Running string   `json:"running"`
	Serial  uint64   `json:"serial"`
	Error   string   `json:"error,omitempty"`
	Records []rbView `json:"records"`
}

// Caller holds a.mu.
func (a *application) rbStoreLocked() *rbStore {
	if a.rollback.store == nil {
		a.rollback.store = &rbStore{path: filepath.Join(a.update.appDataRoot, "Rollback", "rollbacks.json")}
	}
	if !a.rollback.loaded {
		a.rollback.loaded = true
		for _, rec := range a.rollback.store.RecoverInterrupted() {
			if rec.State == rbStateFailed {
				go a.rbWatchNew(rec)
			} else {
				go a.rbWatchAnswer(rec)
			}
		}
		list, err := a.rollback.store.List()
		if err != nil {
			a.rollback.loadErr = err.Error()
		}
		a.rollback.list = list
	}
	return a.rollback.store
}

// Caller holds a.mu.
func (a *application) rbStateLocked() *rbStateResponse {
	a.rbStoreLocked()
	now := time.Now()
	state := &rbStateResponse{Running: a.rollback.running, Serial: a.rollback.serial, Error: a.rollback.loadErr, Records: []rbView{}}
	defaults := rbOptions{TurnOff: true, Reconnect: true, Start: true}
	for index, rec := range rbShownList(a.rollback.list, a.rollback.running) {
		if index >= 200 {
			break
		}
		view := rbView{rbRecord: rec, Window: rbWindow(rec), DataWarning: rbDataWarning(rec, now), Planned: rbPlanSteps(rec, defaults)}
		if rec.DC {
			view.DCWarning = rbDCWarning
		}
		state.Records = append(state.Records, view)
	}
	return state
}

func (a *application) rbRefresh() {
	a.mu.Lock()
	store := a.rbStoreLocked()
	a.mu.Unlock()
	list, err := store.List()
	a.mu.Lock()
	if err == nil {
		a.rollback.list = list
		a.rollback.loadErr = ""
	} else {
		a.rollback.loadErr = err.Error()
	}
	a.rollback.serial++
	a.mu.Unlock()
}

// recordCutover saves a record so the cutover can be rolled back. A failure
// here never fails the cutover; it is logged.
func (a *application) recordCutover(rec rbRecord, log func(string)) {
	a.mu.Lock()
	store := a.rbStoreLocked()
	a.mu.Unlock()
	if err := store.Add(rec); err != nil {
		if log != nil {
			log("The rollback record for " + rec.Name + " could not be saved: " + err.Error() + ". Roll back by hand if needed (Roll back lists the steps).")
		}
		return
	}
	a.rbRefresh()
}

// recordVMCutover records a cutover to Hyper-V (this host when node is "").
func (a *application) recordVMCutover(vm vmMachine, hyperVID, node, plan, adapterRecord, nameRecord string, keepName, startHeld bool) {
	a.mu.Lock()
	server, migration := "", a.vmware.plan
	if inventory := a.vmware.inventoryHolding(vm.ID); inventory != nil {
		server, migration = inventory.Server, a.vmware.planFor(inventory.Server)
	} else if a.vmware.inventory != nil {
		server = a.vmware.inventory.Server
	}
	rolling := rbRollingHostFor(migration, vm)
	a.mu.Unlock()
	kind := "vmware"
	if vm.Source == vmSourceHyperV {
		kind = "hyperv"
	} else if kvmPlatformSource(vm.Source) {
		kind = vm.Source
	}
	method := rbMethodMove
	if node != "" && !strings.EqualFold(node, a.computerName) {
		method = rbMethodHVRemote
	} else {
		node = ""
	}
	rec := rbNewRecord(method, rbSource{Kind: kind, Server: server, VMID: vm.ID, Name: vm.Name, Host: vm.Host, Datacenter: vm.Datacenter, AdapterRecord: adapterRecord, NameRecord: nameRecord, KeepName: keepName, StartHeld: startHeld}, rbNew{Kind: "hyperv", ID: hyperVID, Name: vm.Name, Host: node}, &vm)
	rec.Plan, rec.RollingHost = plan, rolling
	a.recordCutover(rec, func(text string) { a.vmwareLog("%s", text) })
}

// handleRollback serves /api/rollback/run and /api/rollback/stop.
// rbSetNewSince records when a new VM first ran, for the words about the data
// a roll back leaves behind.
func (a *application) rbSetNewSince(hyperVID string, since time.Time) {
	if since.IsZero() || hyperVID == "" {
		return
	}
	a.mu.Lock()
	store := a.rbStoreLocked()
	id, at := "", time.Time{}
	for _, rec := range a.rollback.list {
		if strings.EqualFold(rec.New.ID, hyperVID) && rec.CutoverAt.After(at) {
			id, at = rec.ID, rec.CutoverAt
		}
	}
	a.mu.Unlock()
	if id == "" {
		return
	}
	if _, err := store.Update(id, func(r *rbRecord) error { r.NewSince = since; return nil }); err == nil {
		a.rbRefresh()
	}
}

func (a *application) handleRollback(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	fail := func(status int, message string) {
		writeJSON(response, status, map[string]any{"ok": false, "error": message})
	}
	switch strings.TrimPrefix(request.URL.Path, "/api/rollback") {
	case "/guides":
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "guides": rbGuides()})
	case "/stop":
		if !decodeVMwareRequest(response, request, nil) {
			return
		}
		a.mu.Lock()
		if a.rollback.cancel != nil {
			a.rollback.cancel()
		}
		a.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "/check":
		// Reads the new VM of a roll back that could not (rule 648), or an old
		// VM that did not answer or was off (rule 661).
		var input struct {
			ID string `json:"id"`
		}
		if !decodeVMwareRequest(response, request, &input) {
			return
		}
		a.mu.Lock()
		store := a.rbStoreLocked()
		var rec *rbRecord
		for index := range a.rollback.list {
			if a.rollback.list[index].ID == input.ID && (rbUnsure(a.rollback.list[index]) || rbAnswerBad(a.rollback.list[index])) {
				copied := a.rollback.list[index]
				rec = &copied
			}
		}
		a.mu.Unlock()
		if rec != nil && rbAnswerBad(*rec) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			answer, err := a.rbReadAnswer(ctx, rec)
			cancel()
			if err != nil {
				fail(http.StatusBadGateway, "The old VM still can't be read: "+rbReason(err)+".")
				return
			}
			if answer != rbAnswerUnknown {
				a.rbSayAnswer(store, rec, answer)
			}
		} else if rec != nil {
			if _, err := a.rbSettle(rec); err != nil {
				fail(http.StatusBadGateway, "This still can't be read: "+rbReason(err)+".")
				return
			}
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "/run":
		var input struct {
			ID      string `json:"id"`
			Confirm string `json:"confirm"`
			rbOptions
		}
		if !decodeVMwareRequest(response, request, &input) {
			return
		}
		a.mu.Lock()
		store := a.rbStoreLocked()
		var rec *rbRecord
		for index := range a.rollback.list {
			if a.rollback.list[index].ID == input.ID {
				copied := a.rollback.list[index]
				rec = &copied
			}
		}
		running := a.rollback.running
		a.mu.Unlock()
		if rec == nil {
			fail(http.StatusNotFound, "That cutover is no longer in the list.")
			return
		}
		if running != "" {
			fail(http.StatusConflict, "Another rollback is running; wait for it to finish.")
			return
		}
		if !strings.EqualFold(strings.TrimSpace(input.Confirm), rec.Name) {
			fail(http.StatusBadRequest, "Confirm the rollback of "+rec.Name+".")
			return
		}
		if why := rbCheck(*rec, input.rbOptions); why != "" {
			fail(http.StatusBadRequest, why)
			return
		}
		// After a start the new VM's host may not be connected yet, or its
		// plan is finished: it is connected here (fault 300).
		if rec.New.Kind == "hyperv" && rec.New.Host != "" {
			if err := a.guestFixReach(rec.Name, rec.New.Host); err != nil {
				writeUserError(response, http.StatusBadRequest, err)
				return
			}
		}
		if why := a.rbReady(*rec, input.rbOptions); why != "" {
			fail(http.StatusBadRequest, why)
			return
		}
		if !a.beginCriticalOperation() {
			fail(http.StatusConflict, "An update is being installed.")
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		logPath := filepath.Join(filepath.Dir(store.path), rec.ID+".log")
		a.mu.Lock()
		a.rollback.running, a.rollback.cancel = rec.ID, cancel
		a.mu.Unlock()
		started := rbStarting(*rec, input.rbOptions, logPath, time.Now())
		store.Update(rec.ID, func(r *rbRecord) error { *r = started; return nil })
		a.rbRefresh()
		options := input.rbOptions
		go func() {
			defer a.endCriticalOperation()
			defer cancel()
			file, _ := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			log := func(text string) {
				text = vmLogBare(text)
				a.vmwareLogFor(started.Name, "Roll back %s: %s", started.Name, text)
				if file != nil {
					fmt.Fprintf(file, "%s %s\r\n", uiLogStamp(time.Now()), text)
				}
			}
			log(fmt.Sprintf("Chosen: turn the new VM off if it does not shut down: %s; put the old machine's network back: %s; start the old machine: %s; domain controller warning confirmed: %s.", vmYesNo(options.TurnOff), vmYesNo(options.Reconnect), vmYesNo(options.Start), vmYesNo(options.DCConfirmed)))
			// The record says "running" from here on, so no rename starts. One
			// that already runs is waited for, and its record is taken over.
			a.rollback.names.Lock()
			if list, err := store.List(); err == nil {
				for index := range list {
					if list[index].ID == started.ID {
						started.Source.NameRecord = list[index].Source.NameRecord
					}
				}
			}
			a.rollback.names.Unlock()
			if file := rbLostNameRecord(started, filepath.Join(a.vmwareRoot(), safeName(strings.ToLower(started.Source.Server)), "Move")); file != "" {
				started.Source.NameRecord = file
				log("The old VM was renamed after its cutover, so it gets its own name back first.")
			}
			if started.New.Kind == "hyperv" {
				a.fixups.Hold(started.New.ID)
			}
			if runner, _ := a.mbRunner(); runner != nil && started.Plan != "" && started.New.Kind == "hyperv" {
				started.OutOfPlan = !runner.PlanHasNew(started.Plan, started.New.ID)
			}
			ended := rbRun(ctx, started, options, &rbWindowsOps{a: a}, log)
			watch := rbAnswerWatched(ended)
			if watch {
				ended.Message = rbAnswerMessage(ended.Message, rbAnswerStarting)
			}
			unsure := rbUnsure(ended)
			if unsure {
				// The new VM may be off as ordered: nothing touches it until
				// its host was read (rbWatchNew).
			} else if started.New.Kind == "hyperv" && ended.State == rbStateFailed {
				a.fixups.Release(started.New.ID, true)
			} else if started.New.Kind == "hyperv" {
				a.cutovers.RolledBack(started.New.ID)
			}
			if ended.State == rbStateDone && ended.New.Kind == "hyperv" && ended.New.ID != "" {
				// The new VM is off and stays as it is, with its checkpoint
				// and everything written on it (rule 649).
				ended.LogPath = logPath
				store.Update(ended.ID, func(r *rbRecord) error { *r = ended; return nil })
				a.rbRefresh()
				a.tcAfterRollback(ended.New.ID, log)
			}
			if ended.New.Kind == "hyperv" && ended.New.ID != "" && (unsure || ended.State == rbStatePartial) {
				a.tcAfterHalfRollback(ended.New.ID)
			}
			ended.LogPath = logPath
			if file != nil {
				file.Close()
			}
			store.Update(ended.ID, func(r *rbRecord) error { *r = ended; return nil })
			if mbRollbackMarks(ended) {
				if runner, _ := a.mbRunner(); runner != nil && runner.MarkRolledBack(ended.Plan, ended.New.ID, ended.New.Name, ended.New.Host, ended.Message, ended.State != rbStateDone, time.Now()) {
					log(rbPlanLogLine(ended))
					if ended.State == rbStateDone {
						go runner.CheckSourceAfterRollback(ended.Plan, ended.New.ID, func(d time.Duration) bool { time.Sleep(d); return true })
					}
				}
			}
			outcome := vmActionFailed
			if ended.State == rbStateDone {
				outcome = vmActionDone
			}
			a.mu.Lock()
			by := a.signedInAccount
			a.mu.Unlock()
			a.vmLogFiles().Act(vmAction{VM: ended.Name, Action: "Roll back", By: by, Result: outcome, Text: ended.Message})
			a.mu.Lock()
			a.rollback.running, a.rollback.cancel = "", nil
			if ended.State == rbStateDone && a.vmware.inventory != nil && ended.Source.Kind != "agent" {
				for index := range a.vmware.inventory.VMs {
					if a.vmware.inventory.VMs[index].ID == ended.Source.VMID {
						a.vmware.inventory.VMs[index].setPower("poweredOn", time.Now())
					}
				}
				a.vmware.inventorySerial++
			}
			a.mu.Unlock()
			a.rbRefresh()
			if watch {
				go a.rbWatchAnswer(ended)
			}
			if unsure || rbMayGoOff(ended, time.Now()) {
				go a.rbWatchNew(ended)
			}
		}()
		writeJSON(response, http.StatusAccepted, map[string]any{"ok": true})
	default:
		fail(http.StatusNotFound, "Not found.")
	}
}

// rbReady says what must be connected first, or "".
func (a *application) rbReady(rec rbRecord, options rbOptions) string {
	if rec.New.Kind == "hyperv" {
		if why := rbNewVMBusy(rec, a.fixups.List(), a.tcStoreNow().List()); why != "" {
			return why
		}
	}
	if rec.New.Kind == "hyperv" && rec.New.Host != "" {
		a.localCluster()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if rec.New.Kind == "hyperv" && rec.New.Host != "" {
		if err := a.guestCheckHostLocked(rec.New.Host); err != nil {
			return "Connect to the Hyper-V host or cluster that runs the new VM first (Move VMs, Another Hyper-V host or cluster): " + err.Error()
		}
	} else if rec.New.Kind == "hyperv" && !vmHyperVHere() {
		return "Run Roll back on the Hyper-V host that runs the new VM (" + vmNonEmpty(rec.New.Host, "the host this cutover ran on") + ")."
	}
	if rec.New.Kind == "platform" {
		if a.vmware.target.platform == nil || a.vmware.target.connection.Platform != rec.New.Platform || (rec.New.PlatformHost != "" && !strings.EqualFold(a.vmware.target.connection.Server, rec.New.PlatformHost)) {
			return "Connect to " + vmTargetLabel(rec.New.Platform) + " " + rec.New.PlatformHost + " first (Move VMs, the VM's Move panel), so the new VM can be turned off."
		}
		if !options.TurnOff {
			return "On " + vmTargetLabel(rec.New.Platform) + " the new VM is turned off, not shut down from inside: tick Turn it off, or shut it down from inside first."
		}
	}
	// The old KVM-platform VM is started with the account Discovery
	// holds; without it nothing may change, or both machines end up off.
	if kvmPlatformSource(rec.Source.Kind) {
		if !kvmAgentless(rec.Source.Kind) {
			if options.Start {
				return "Start " + rec.Source.Name + " again on " + kvmPlatformWords(rec.Source.Kind) + " yourself, or untick Start the old VM: this application does not start VMs there."
			}
		} else if options.Start || (options.Reconnect && (rec.Source.AdapterRecord != "" || rec.Source.NameRecord != "")) {
			if a.kvm.Get(rec.Source.Server) == nil {
				return "Read " + rec.Source.Server + " in Discovery again first (its account is kept only while this application runs), so the old VM can be started."
			}
		}
	}
	if rec.Source.Kind == "vmware" && (options.Reconnect && rec.Source.AdapterRecord != "" || options.Start || rec.Source.NameRecord != "" && (options.Reconnect || options.Start)) {
		if _, signedIn := a.vmware.vsphereSignIn(rec.Source.Server); !signedIn {
			return "Sign in to " + rec.Source.Server + " again (the password is kept only while this application runs), so the old VM can be started."
		}
	}
	return ""
}

// rollingBack refuses work on a new VM whose roll back runs (rule 602).
func (a *application) rollingBack(hyperVID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return rbRunsFor(a.rollback.list, a.rollback.running, hyperVID)
}

// rollbackEnded says that a new VM was rolled back and that the roll back is
// over, so nothing needs to wait for the VM any more (rule 604).
func (a *application) rollbackEnded(hyperVID string) bool {
	return a.fixups.Held(hyperVID) && a.rollingBack(hyperVID) == nil
}

// rolledBack refuses what may only be done while the new VM is the server:
// DNS changes and scripts after the cutover that began at cutover (rule 604).
func (a *application) rolledBack(hyperVID string, cutover time.Time) error {
	if err := a.rollingBack(hyperVID); err != nil {
		return err
	}
	a.mu.Lock()
	why := rbDoneFor(a.rollback.list, hyperVID, cutover)
	a.mu.Unlock()
	if why == nil && a.fixups.Held(hyperVID) {
		why = errors.New("the VM was rolled back to its old VM")
	}
	return why
}

type rbWindowsOps struct{ a *application }

func (o *rbWindowsOps) runHyperV(ctx context.Context, rec *rbRecord, script string, log func(string)) ([]string, error) {
	a := o.a
	// The new VM may have moved to another node since it was created
	// (AGENTS rule 151): ask where it runs now, every time.
	if rec.New.ID != "" {
		node, err := a.vmOwnerNode(ctx, rec.New.ID, rec.New.Name, rec.New.Host, log)
		if err != nil {
			return nil, err
		}
		rec.New.Host = node
	}
	if rec.New.Host == "" {
		out, err := vmRunPowerShell(script)
		lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
		for _, line := range lines {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "RB-") {
				log(line)
			}
		}
		return lines, err
	}
	a.mu.Lock()
	user, password := a.hostAccountLocked(rec.New.Host)
	a.mu.Unlock()
	var result struct {
		Lines []string `json:"lines"`
	}
	err := a.runHVRemote(ctx, rec.New.Host, user, password, "Create", script, &result)
	return result.Lines, err
}

func (o *rbWindowsOps) StopNew(ctx context.Context, rec *rbRecord, turnOff bool, log func(string)) ([]rbAdapter, error) {
	switch rec.New.Kind {
	case "hyperv":
		lines, err := o.runHyperV(ctx, rec, rbHyperVStopScript(rec.New.ID, rec.New.Name, turnOff), log)
		adapters, startAction, state := rbParseHyperV(lines)
		if startAction != "" {
			rec.New.StartAction = startAction
		}
		if err != nil {
			return adapters, err
		}
		if state != "off" {
			return adapters, fmt.Errorf("it is %s", state)
		}
		return adapters, nil
	case "platform":
		platform := o.platform()
		if platform == nil {
			return nil, errors.New("the platform is not connected")
		}
		state, err := platform.State(ctx, rec.New.ID)
		if err != nil {
			return nil, err
		}
		if rbPowerWord(state) == "off" {
			return nil, nil
		}
		log("Turning the new VM off on " + vmTargetLabel(rec.New.Platform) + ".")
		if err := platform.PowerOff(ctx, rec.New.ID); err != nil {
			return nil, err
		}
		deadline := time.Now().Add(rbShutdownWait)
		for time.Now().Before(deadline) {
			if state, err = platform.State(ctx, rec.New.ID); err == nil && rbPowerWord(state) == "off" {
				return nil, nil
			}
			if vmSleep(ctx, 5*time.Second) != nil {
				return nil, ctx.Err()
			}
		}
		return nil, errors.New("it did not turn off within ten minutes")
	}
	return nil, errors.New("this kind of new VM is not known")
}

func (o *rbWindowsOps) platform() vmTargetPlatform {
	o.a.mu.Lock()
	defer o.a.mu.Unlock()
	return o.a.vmware.target.platform
}

func (o *rbWindowsOps) NewState(ctx context.Context, rec *rbRecord) (string, error) {
	switch rec.New.Kind {
	case "hyperv":
		lines, err := o.runHyperV(ctx, rec, rbHyperVStateScript(rec.New.ID, rec.New.Name), func(string) {})
		if err != nil {
			return "", err
		}
		_, _, state := rbParseHyperV(lines)
		return state, nil
	case "platform":
		platform := o.platform()
		if platform == nil {
			return "", errors.New("the platform is not connected")
		}
		state, err := platform.State(ctx, rec.New.ID)
		return rbPowerWord(state), err
	}
	return "", errors.New("this kind of new VM is not known")
}

func (o *rbWindowsOps) vsphere(rec *rbRecord) (vmConnectOptions, error) {
	a := o.a
	a.mu.Lock()
	defer a.mu.Unlock()
	options, ok := a.vmware.signInFor(rec.Source.Server)
	if !ok {
		return vmConnectOptions{}, errors.New("sign in to " + rec.Source.Server + " again first")
	}
	return options, nil
}

func (o *rbWindowsOps) ReconnectSource(ctx context.Context, rec *rbRecord, log func(string)) (int, error) {
	if kvmAgentless(rec.Source.Kind) && rec.Source.AdapterRecord != "" {
		session := o.a.kvm.Get(rec.Source.Server)
		if session == nil {
			return 0, errors.New("read " + rec.Source.Server + " in Discovery again first: its account is kept only while the application runs")
		}
		host := newKVMSSHHost(session)
		defer host.Close()
		return kvmReconnectSourceAdapters(ctx, host, rec.Source.Kind, rec.Source.VMID, rec.Source.Name, rec.Source.AdapterRecord, filepath.Join(o.a.vmwareRoot(), safeName(strings.ToLower(rec.Source.Server)), "Move"), log)
	}
	if rec.Source.Kind != "vmware" || rec.Source.AdapterRecord == "" {
		return 0, nil
	}
	options, err := o.vsphere(rec)
	if err != nil {
		return 0, err
	}
	defer func() { options.Password = "" }()
	return vmReconnectSourceAdapters(ctx, options, rec.Source.VMID, rec.Source.Name, rec.Source.AdapterRecord, filepath.Join(o.a.vmwareRoot(), safeName(strings.ToLower(rec.Source.Server)), "Move"), log)
}

func (o *rbWindowsOps) RenameSource(ctx context.Context, rec *rbRecord, log func(string)) (bool, error) {
	if kvmAgentless(rec.Source.Kind) && rec.Source.NameRecord != "" {
		session := o.a.kvm.Get(rec.Source.Server)
		if session == nil {
			return false, errors.New("read " + rec.Source.Server + " in Discovery again first: its account is kept only while the application runs")
		}
		host := newKVMSSHHost(session)
		defer host.Close()
		return kvmUnmarkSource(ctx, host, rec.Source.Kind, rec.Source.VMID, rec.Source.NameRecord, log)
	}
	if rec.Source.Kind == "hyperv" && rec.Source.NameRecord != "" {
		return o.a.hypervUnmarkSource(ctx, rec, log)
	}
	if rec.Source.Kind != "vmware" || rec.Source.NameRecord == "" {
		return false, nil
	}
	options, err := o.vsphere(rec)
	if err != nil {
		return false, err
	}
	defer func() { options.Password = "" }()
	return vmUnmarkSource(ctx, options, rec.Source.VMID, rec.Source.NameRecord, log)
}

// rbReadAnswer reads whether the system of an old VM answers its host.
func (a *application) rbReadAnswer(ctx context.Context, rec *rbRecord) (string, error) {
	if rec.Source.Kind == "vmware" {
		options, err := (&rbWindowsOps{a: a}).vsphere(rec)
		if err != nil {
			return "", err
		}
		defer func() { options.Password = "" }()
		reads, err := vmReadOldVMs(ctx, options, []string{rec.Source.VMID}, nil)
		read, err := mbDownRead(reads, rec.Source.VMID, err)
		if err != nil {
			return "", err
		}
		return rbAnswerOf(read.PowerState, read.Heartbeat), nil
	}
	state, err := a.hypervSourceHostNow(ctx, rec, nil).State(ctx, rec.Source.VMID)
	if err != nil {
		return "", err
	}
	return rbAnswerOf(state.PowerState, state.Heartbeat), nil
}

// rbLogLater writes what was found after a roll back's own log was closed into
// that log too, not only into the VM's.
func (a *application) rbLogLater(rec rbRecord, text string) {
	text = vmLogBare(text)
	a.vmwareLogFor(rec.Name, "Roll back %s: %s", rec.Name, text)
	rbAppendLog(rec.LogPath, text, time.Now())
}

// rbWatchAnswer looks whether the system of a rolled back old VM answers and
// says so on the roll back and in its plan (rollback_answer.go).
func (a *application) rbWatchAnswer(rec rbRecord) {
	a.mu.Lock()
	store := a.rbStoreLocked()
	a.mu.Unlock()
	rbWatch(rbAnswerSince(rec), func() (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		return a.rbReadAnswer(ctx, &rec)
	}, time.Sleep, time.Now, func(answer string) bool {
		if answer == rbAnswerUnknown && rbAnswerBad(rec) {
			return true // What was found before stands until something else is known.
		}
		return a.rbSayAnswer(store, &rec, answer)
	})
}

// rbSayAnswer puts an answer on the roll back and in its plan. It returns
// false when this roll back is not the latest any more.
func (a *application) rbSayAnswer(store *rbStore, rec *rbRecord, answer string) bool {
	was := ""
	saved, err := store.Update(rec.ID, func(r *rbRecord) error {
		was = r.Message
		return rbSetAnswer(r, rec, answer)
	})
	if err != nil {
		return false
	}
	if saved.Message != was {
		a.rbLogLater(saved, rbOldVMNow(saved.Message)+".")
	}
	if runner, _ := a.mbRunner(); runner != nil && saved.Plan != "" {
		runner.SetRollbackMessage(saved.Plan, saved.New.ID, saved.Message)
	}
	a.rbRefresh()
	return true
}

// rbSettle reads the new VM of a roll back that could not, and puts what its
// host shows on the roll back and in its plan. It says whether nothing is left
// to read; the error is why the host could not be read.
func (a *application) rbSettle(rec *rbRecord) (bool, error) {
	a.mu.Lock()
	store := a.rbStoreLocked()
	open := false
	for _, r := range a.rollback.list {
		open = open || r.ID == rec.ID && (rbUnsure(r) || rbMayGoOff(r, time.Now())) && r.Finished.Equal(rec.Finished)
	}
	a.mu.Unlock()
	if !open {
		return true, nil
	}
	read := *rec
	state, err := rbReadNew(&rbWindowsOps{a: a}, &read)
	if err != nil {
		return false, err
	}
	if state != "off" && !rbUnsure(*rec) {
		return false, nil // It may still go off.
	}
	old, asked := "", false
	if rbCutShort(*rec) && state == "off" && (rec.Source.Kind == "vmware" || rec.Source.Kind == "hyperv") {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		old, err = a.rbReadAnswer(ctx, &read)
		cancel()
		if err != nil {
			return false, fmt.Errorf("the old VM on %s could not be read: %w", vmNonEmpty(rec.Source.Server, "its host"), err)
		}
		asked = true
	}
	saved, err := store.Update(rec.ID, func(r *rbRecord) error {
		switch {
		case rbCutShort(*r):
			return rbSettleCutShort(r, rec, state, old, asked)
		case !rbUnsure(*r):
			return rbSettleWentOff(r, rec)
		}
		return rbSettleNew(r, rec, state)
	})
	if err != nil {
		return true, nil // A newer roll back has its own end.
	}
	watch := rbAnswerWatched(saved)
	if watch {
		if saved, err = store.Update(saved.ID, func(r *rbRecord) error {
			r.Message = rbAnswerMessage(r.Message, rbAnswerStarting)
			return nil
		}); err != nil {
			return true, nil
		}
		defer func() { go a.rbWatchAnswer(saved) }()
	}
	if saved.New.Kind == "hyperv" && saved.State == rbStateDone {
		a.tcAfterRollback(saved.New.ID, func(text string) { a.rbLogLater(saved, text) })
	}
	if saved.New.Kind == "hyperv" && saved.State == rbStatePartial {
		a.tcAfterHalfRollback(saved.New.ID)
	}
	if saved.New.Kind == "hyperv" {
		if state == "off" {
			a.cutovers.RolledBack(saved.New.ID)
		} else {
			a.fixups.Release(saved.New.ID, true)
		}
	}
	a.rbLogLater(saved, saved.Message)
	if mbRollbackMarks(saved) {
		if runner, _ := a.mbRunner(); runner != nil && runner.MarkRolledBack(saved.Plan, saved.New.ID, saved.New.Name, saved.New.Host, saved.Message, saved.State != rbStateDone, time.Now()) {
			a.rbLogLater(saved, rbPlanLogLine(saved))
			if saved.State == rbStateDone {
				go runner.CheckSourceAfterRollback(saved.Plan, saved.New.ID, func(d time.Duration) bool { time.Sleep(d); return true })
			}
		}
	}
	a.rbRefresh()
	if rbMayGoOff(saved, time.Now()) {
		*rec = saved
		return false, nil
	}
	return true, nil
}

// rbWatchNew reads the new VM again until its host answers.
func (a *application) rbWatchNew(rec rbRecord) {
	if rec.New.Kind == "hyperv" && rbUnsure(rec) {
		a.fixups.Hold(rec.New.ID)
	}
	if rbCutShort(rec) {
		// The hosts answer as a rule; the application only just started.
		time.Sleep(15 * time.Second)
		if done, _ := a.rbSettle(&rec); done {
			return
		}
	}
	rbWatchNew(rec.Finished, func() bool { done, _ := a.rbSettle(&rec); return done }, time.Sleep, time.Now)
}

func (o *rbWindowsOps) StartSource(ctx context.Context, rec *rbRecord, log func(string)) error {
	switch rec.Source.Kind {
	case "vmware":
		options, err := o.vsphere(rec)
		if err != nil {
			return err
		}
		defer func() { options.Password = "" }()
		return vmPowerOnSource(ctx, options, rec.Source.VMID, rec.Source.Name, log)
	case "hyperv":
		args := []string{"-VMName", rec.Source.Name}
		if rec.Source.StartHeld {
			args = append(args, "-PutStartBack")
		}
		return o.a.hypervSourceHostNow(ctx, rec, log).run(ctx, "Start", rec.Source.VMID, args, nil)
	case vmSourceProxmox, vmSourceKVM, vmSourceNutanix, vmSourceHyperCore:
		session := o.a.kvm.Get(rec.Source.Server)
		if session == nil {
			return errors.New("read " + rec.Source.Server + " in Discovery again first: its account is kept only while the application runs")
		}
		host, closeHost, err := o.a.kvmHostFor(session, "")
		if err != nil {
			return err
		}
		defer closeHost()
		node := rec.Source.Host
		if sshHost, ok := host.(*kvmSSHHost); ok && kvmAgentless(rec.Source.Kind) {
			live, _, readErr := kvmReadSourceVM(ctx, sshHost, rec.Source.Kind, rec.Source.VMID)
			if readErr != nil {
				return readErr
			}
			if live.Missing {
				return fmt.Errorf("%s is no longer on %s", rec.Source.Name, vmNonEmpty(rec.Source.Server, kvmPlatformWords(rec.Source.Kind)))
			}
			if live.Name != rec.Source.Name {
				return &vmRenamedError{Now: live.Name, Want: rec.Source.Name}
			}
			if live.Node != "" {
				node = live.Node
			}
		}
		log("Starting " + rec.Source.Name + " on " + rec.Source.Server + ".")
		return host.Start(ctx, vmMachine{ID: rec.Source.VMID, Name: rec.Source.Name, Host: node, Source: rec.Source.Kind})
	}
	return errors.New("this kind of old machine is not known")
}

func (o *rbWindowsOps) RollbackAgent(ctx context.Context, rec *rbRecord, log func(string)) error {
	a := o.a
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console == nil {
		return errors.New("the replication console's records could not be opened")
	}
	agent, reachable := rec.Source.Agent, false
	rows, _ := console.Rows()
	for _, row := range rows {
		for _, job := range row.Live.Jobs {
			if job.Spec.ID == rec.Source.Job && (agent == "" || agent == row.ID) {
				agent, reachable = row.ID, row.Live.Reachable
			}
		}
		if row.ID == agent && !row.Live.Reachable {
			reachable = false
		}
	}
	if agent == "" {
		return fmt.Errorf("%w: no agent on this console has the job", errRBAgentUnreachable)
	}
	client, err := console.Client(agent)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	console.RefreshOne(callCtx, agent)
	if live, ok := console.Live(agent); ok {
		reachable = live
	}
	if !reachable {
		return errRBAgentUnreachable
	}
	log("Asking the agent on " + rec.Source.Name + " to roll its job back.")
	if err := client.Action(callCtx, rec.Source.Job, "rollback"); err != nil {
		if strings.Contains(err.Error(), "unknown action") {
			return errors.New("the agent on " + rec.Source.Name + " is older than this console and cannot roll back its job; update it with Install agents in Replicate servers")
		}
		return err
	}
	console.RefreshOne(context.Background(), agent)
	return nil
}

// recordCopiesCutover records a production VM started from agent
// replication copies on this host.
func (a *application) recordCopiesCutover(failover replFailover, job string) {
	source := rbSource{Kind: "agent", Name: failover.Name, Job: job}
	if job == "" {
		// Copies sent by hand or by Move VMs: no agent to ask.
		source.Kind = "other"
	}
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console != nil && job != "" {
		rows, _ := console.Rows()
		for _, row := range rows {
			for _, view := range row.Live.Jobs {
				if view.Spec.ID == job {
					source.Agent, source.Name, source.Services = row.ID, vmNonEmpty(row.Name, failover.Name), append([]string(nil), view.Spec.StopServices...)
				}
			}
		}
	}
	rec := rbNewRecord(rbMethodCopies, source, rbNew{Kind: "hyperv", ID: failover.VMID, Name: failover.Name}, nil)
	a.recordCutover(rec, func(text string) { a.vmwareLog("%s", text) })
	if source.Agent != "" && job != "" {
		// The job's DNS changes (rule 222), after the rollback record
		// exists so Roll back puts the records back too.
		go a.jdAtCutover(source.Agent, job, failover.VMID)
	}
}

// recordPlatformCutover records a cutover to HyperCore, Nutanix AHV or
// Proxmox VE.
func (a *application) recordPlatformCutover(vm vmMachine, created vmTargetRecord) {
	a.mu.Lock()
	server, migration := "", a.vmware.plan
	if inventory := a.vmware.inventoryHolding(vm.ID); inventory != nil {
		server, migration = inventory.Server, a.vmware.planFor(inventory.Server)
	} else if a.vmware.inventory != nil {
		server = a.vmware.inventory.Server
	}
	host := a.vmware.target.connection.Server
	rolling := rbRollingHostFor(migration, vm)
	a.mu.Unlock()
	kind := "vmware"
	if vm.Source == vmSourceHyperV {
		kind = "hyperv"
	} else if kvmPlatformSource(vm.Source) {
		kind = vm.Source
	}
	rec := rbNewRecord(rbMethodPlatform, rbSource{Kind: kind, Server: server, VMID: vm.ID, Name: vm.Name, Host: vm.Host, Datacenter: vm.Datacenter}, rbNew{Kind: "platform", ID: created.VM.ID, Name: vmNonEmpty(created.VM.Name, vm.Name), Platform: created.Platform, PlatformHost: vmNonEmpty(created.Server, host)}, &vm)
	rec.RollingHost = rolling
	a.recordCutover(rec, func(text string) { a.vmwareLog("%s", text) })
}

// markSourceAfterFixup gives the old VMware VM of a fixed-up VM the MIGRATED
// name and note when its cutover did not (fixup_mark.go), and records the
// rename on the cutover's rollback record so Roll back renames it back. The
// result is a step on the VM's fix-up status.
func (a *application) markSourceAfterFixup(name string) {
	name = strings.TrimSpace(name)
	if why := a.roleChecksHoldSource(name); why != "" {
		a.fixups.NoteStep(name, guestAutoFixStep{Step: fxRenameStep, Status: "skipped", Message: why})
		return
	}
	a.mu.Lock()
	store := a.rbStoreLocked()
	a.mu.Unlock()
	list, err := store.List()
	if err != nil {
		return
	}
	runner, _ := a.mbRunner()
	rec, why := fxRenameCandidate(runner.NamesWanted(list), name)
	// The sign-in of the old VM's own server, whichever tab holds it.
	server, user, password, thumbprint := "", "", "", ""
	var kvmSession *kvmSession
	if rec != nil {
		if kvmAgentless(rec.Source.Kind) {
			kvmSession = a.kvm.Get(rec.Source.Server)
		} else {
			a.mu.Lock()
			if signIn, ok := a.vmware.vsphereSignIn(rec.Source.Server); ok {
				server, user, password, thumbprint = signIn.server, signIn.account, signIn.password, signIn.thumbprint
			}
			a.mu.Unlock()
		}
	}
	note := func(status, message string) {
		a.fixups.NoteStep(name, guestAutoFixStep{Step: fxRenameStep, Status: status, Message: message})
		a.vmwareLogFor(name, "%s", message)
	}
	if rec == nil {
		if why != "" {
			note("skipped", why)
		}
		return
	}
	if rec.Source.Kind == "vmware" && (!strings.EqualFold(server, rec.Source.Server) || password == "") {
		note("warning", "The old VM was not renamed MIGRATED - DO NOT POWER ON yet: sign in to "+rec.Source.Server+" in Discovery, then use Rename the old VM.")
		return
	}
	if kvmAgentless(rec.Source.Kind) && kvmSession == nil {
		note("warning", "The old VM was not renamed "+kvmMigratedLabel(rec.Source.Kind)+" yet: read "+rec.Source.Server+" in Discovery, then use Rename the old VM.")
		return
	}
	if !a.beginCriticalOperation() {
		return
	}
	defer a.endCriticalOperation()
	// A roll back that began meanwhile needs the old VM's own name.
	a.rollback.names.Lock()
	defer a.rollback.names.Unlock()
	if list, err = store.List(); err != nil {
		return
	}
	if now, _ := fxRenameCandidate(runner.NamesWanted(list), name); now == nil || now.ID != rec.ID {
		return
	}
	target := rec.New.Host
	if target == "" {
		target = "Hyper-V host " + a.computerName
	}
	records := filepath.Join(a.vmwareRoot(), safeName(strings.ToLower(rec.Source.Server)), "Move")
	log := func(text string) { a.vmwareLogFor(name, "%s", text) }
	var newName, file string
	switch {
	case rec.Source.Kind == "hyperv":
		newName, file, err = a.hypervMarkSource(context.Background(), rec, target, records, log)
	case kvmAgentless(rec.Source.Kind):
		host := newKVMSSHHost(kvmSession)
		newName, file, err = kvmMarkSourceMigrated(context.Background(), host, rec.Source.Kind, rec.Source.VMID, rec.Source.Name, target, records, log)
		host.Close()
	default:
		connect := vmConnectOptions{Server: server, User: user, Password: password, Thumbprint: thumbprint, UserAgent: displayName + " " + appVersion, AppVersion: appVersion}
		newName, file, err = vmMarkSourceMigrated(context.Background(), connect, rec.Source.VMID, rec.Source.Name, target, records, log)
		connect.Password = ""
	}
	password = ""
	var renamed *vmRenamedError
	switch {
	case errors.As(err, &renamed) && vmOldVMRenamed(renamed.Now):
		note("done", "The old VM is already called "+renamed.Now+".")
	case err != nil:
		note("warning", "The old VM was not renamed "+kvmMigratedLabel(rec.Source.Kind)+": "+err.Error()+". Turn it off if it is on, then use Rename the old VM.")
	default:
		if _, updateErr := store.Update(rec.ID, func(r *rbRecord) error { r.Source.NameRecord = file; return nil }); updateErr != nil {
			a.vmwareLogFor(name, "The rollback record was not updated with the rename (%v); rename the old VM back by hand if you roll back.", updateErr)
		}
		a.rbRefresh()
		note("done", "The old VM was renamed "+newName+" and given a note saying it was migrated. Roll back renames it back.")
	}
	if rec.Source.Kind == "vmware" || kvmAgentless(rec.Source.Kind) {
		// The plan row shows the old VM as it is now (movebatch_oldvm.go).
		go a.recheckOldVMs(true)
	}
}

// hypervMarkSource gives an old Hyper-V VM the MIGRATED name and note
// (Move-HyperVVM.ps1 Rename) under the same rules as a VMware VM: powered
// off, still its own name, the record saved first.
func (a *application) hypervMarkSource(ctx context.Context, rec *rbRecord, target, records string, log func(string)) (string, string, error) {
	host := a.hypervSourceHostNow(ctx, rec, log)
	var state struct {
		Name       string `json:"name"`
		PowerState string `json:"powerState"`
		Notes      string `json:"notes"`
	}
	if err := host.run(ctx, "State", rec.Source.VMID, nil, &state); err != nil {
		return "", "", err
	}
	if state.Name != rec.Source.Name {
		return "", "", &vmRenamedError{Now: state.Name, Want: rec.Source.Name}
	}
	record, err := vmMarkPlan(state.Name, rec.Source.Name, state.PowerState, state.Notes, target, time.Now())
	if err != nil {
		return "", "", err
	}
	record.ID = rec.Source.VMID
	file, err := vmSaveMarkRecord(record, records)
	if err != nil {
		return "", "", err
	}
	if err := host.run(ctx, "Rename", rec.Source.VMID, []string{"-VMName", record.VM, "-NewName", record.NewName, "-NoteBase64", base64.StdEncoding.EncodeToString([]byte(record.NewAnnotation))}, nil); err != nil {
		return "", "", fmt.Errorf("the old VM was not renamed: %w", err)
	}
	return record.NewName, file, nil
}

// hypervHoldStart stops the old Hyper-V VM of a cutover from starting with its
// host beside the new one (rule 634). It reports whether it changed that.
func (a *application) hypervHoldStart(ctx context.Context, vm vmMachine, log func(string)) (bool, error) {
	a.mu.Lock()
	server := ""
	if inventory := a.vmware.inventoryHolding(vm.ID); inventory != nil {
		server = inventory.Server
	} else if a.vmware.inventory != nil {
		server = a.vmware.inventory.Server
	}
	a.mu.Unlock()
	var result struct {
		Held bool `json:"held"`
	}
	rec := &rbRecord{Name: vm.Name, Source: rbSource{Kind: "hyperv", Server: server, VMID: vm.ID, Name: vm.Name, Host: vm.Host}}
	err := a.hypervSourceHostNow(ctx, rec, log).run(ctx, "HoldStart", vm.ID, []string{"-VMName", vm.Name}, &result)
	return result.Held, err
}

// hypervUnmarkSource renames an old Hyper-V VM back for Roll back
// (Move-HyperVVM.ps1 RestoreName): the note goes back only while it is still
// the one the rename wrote.
func (a *application) hypervUnmarkSource(ctx context.Context, rec *rbRecord, log func(string)) (bool, error) {
	record, err := vmReadMarkRecord(rec.Source.NameRecord, rec.Source.VMID)
	if err != nil {
		return false, err
	}
	var result struct {
		Renamed bool `json:"renamed"`
	}
	err = a.hypervSourceHostNow(ctx, rec, log).run(ctx, "RestoreName", rec.Source.VMID, []string{"-VMName", record.VM, "-NewName", record.NewName,
		"-NoteBase64", base64.StdEncoding.EncodeToString([]byte(record.Annotation)), "-ExpectNoteBase64", base64.StdEncoding.EncodeToString([]byte(record.NewAnnotation))}, &result)
	return result.Renamed, err
}
