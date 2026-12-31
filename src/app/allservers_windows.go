//go:build windows

package main

// /api/servers: the All servers tool's list (GET) and its bulk actions
// (POST). See allservers.go for the rules.

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

type asRuntime struct {
	waves  *asWaveStore
	groups *planGroupStore
	// The running (or last) bulk action.
	running bool
	action  string
	total   int
	results []asBulkResult
	started time.Time
	ended   time.Time
	cancel  context.CancelFunc
	// reports are the files the last Write status report made
	// (statusreports.go), opened by index through /api/open statusreport:N.
	reports []string
	// report is the last status report written (allservers_report.go).
	report string
}

func (a *application) asWavesLocked() *asWaveStore {
	if a.servers.waves == nil {
		a.servers.waves = newASWaveStore(filepath.Join(a.update.appDataRoot, "Replication", "waves.json"))
	}
	return a.servers.waves
}

func (a *application) planGroupsLocked() *planGroupStore {
	if a.servers.groups == nil {
		a.servers.groups = newPlanGroupStore(filepath.Join(a.update.appDataRoot, "Replication", "plan-groups.json"))
	}
	return a.servers.groups
}

// asTestingJobs lists replication job IDs that a test VM on this host runs
// from (the copies' job, from their records).
func (a *application) asTestingJobs(console *replConsole) map[string]bool {
	out := map[string]bool{}
	list, err := a.replFailoverStore().Load()
	if err != nil || len(list) == 0 {
		return out
	}
	testCopies := map[string]bool{}
	for _, f := range list {
		if f.Mode == "test" {
			for _, c := range f.Copies {
				testCopies[strings.ToLower(c)] = true
			}
		}
	}
	if len(testCopies) == 0 || console == nil {
		return out
	}
	rows, _ := console.Rows()
	for _, agent := range rows {
		for _, job := range agent.Live.Jobs {
			for _, d := range job.Spec.Disks {
				if testCopies[strings.ToLower(d.Target)] {
					out[job.Spec.ID] = true
				}
			}
		}
	}
	return out
}

// asRows builds the current list.
func (a *application) asRows() ([]asRow, asSummary, *replConsole, *mbRunner) {
	runner, _ := a.mbRunner()
	a.mu.Lock()
	console := a.replConsoleLocked()
	waves := a.asWavesLocked()
	groups := a.planGroupsLocked()
	inventory := a.vmware.inventory
	vmWaves := map[string]int{}
	if a.vmware.plan != nil {
		for _, p := range a.vmware.plan.VMs {
			vmWaves[p.ID] = p.Wave
		}
	}
	board := a.transfers
	tasks := a.rememberTasksLocked()
	a.rbStoreLocked()
	moved := asMovedVMs(rbShownList(a.rollback.list, a.rollback.running))
	a.mu.Unlock()
	tasks = append(tasks, a.asPlanTasks()...)
	in := asInput{Inventory: inventory, JobWaves: waves.All(), VMWaves: vmWaves, Customers: a.customerStore().Snapshot(), Moved: moved, Now: time.Now()}
	if console != nil {
		in.Agents, _ = console.Rows()
		snap := groups.Snapshot()
		for _, agent := range in.Agents {
			if len(agent.Live.Jobs) > 0 && snap.Members[asKey(asKindAgent, agent.ID)] != "" {
				jobIDs := make([]string, 0, len(agent.Live.Jobs))
				for _, j := range agent.Live.Jobs {
					jobIDs = append(jobIDs, j.Spec.ID)
				}
				groups.PromoteAgent(agent.ID, jobIDs)
			}
		}
		a.decorateRecovery(in.Agents, nil, in.Now)
		in.Monitors = a.rmViews(in.Agents)
		in.Readiness = a.rdyForRows(in.Agents)
	}
	in.Groups = groups.Snapshot()
	if runner != nil {
		in.Plans, _, _ = runner.View()
		a.decoratePlanRoles(in.Plans)
	}
	if board != nil {
		in.Transfers = board.List()
	}
	in.Testing = a.asTestingJobs(console)
	in.VolSync = a.vsPlanCopy()
	a.volsync.mu.Lock()
	held := a.volsync.signIns.Usable(in.VolSync, a.volsync.password, time.Now())
	a.volsync.mu.Unlock()
	cut := a.lcViewNow()
	if loc, ok := a.localTargetServiceClient(); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		info, infoErr := loc.Info(ctx)
		cancel()
		if infoErr == nil && info.VolSyncPlan != nil {
			in.VolSync, held, cut = info.VolSyncPlan, info.VolSyncHasCreds, info.LiveCut
		}
	}
	if targets := a.replTargets(); targets != nil {
		in.VolSyncs = targets.VolSyncPlans()
	}
	in.Tasks = tasks
	if fr := a.fileJobsRunner(); fr != nil {
		in.Tasks = append(in.Tasks, ffOverviewRows(fr.View())...)
	}
	in.Cuts = append(in.Cuts, cut)
	if targets := a.replTargets(); targets != nil {
		for _, t := range targets.List() {
			if t.Live.Reachable && !t.Live.NeedsKey && t.Live.Info != nil {
				in.Cuts = append(in.Cuts, t.Live.Info.LiveCut)
			}
		}
	}
	rows, summary := asBuild(in)
	asNoteCopiesEnded(rows, in.VolSync, cut)
	asNotePassword(rows, in.VolSync, held)
	asNoteRestart(rows, cut)
	asNoteOldVMs(rows)
	if targets := a.replTargets(); targets != nil {
		for _, t := range targets.List() {
			if t.Live.Reachable && !t.Live.NeedsKey && t.Live.Info != nil {
				asNoteCopiesEnded(rows, t.Live.Info.VolSyncPlan, t.Live.Info.LiveCut)
				asNotePassword(rows, t.Live.Info.VolSyncPlan, t.Live.Info.VolSyncHasCreds)
				asNoteRestart(rows, t.Live.Info.LiveCut)
			}
		}
	}
	return rows, summary, console, runner
}

func (a *application) asJobView(console *replConsole, agentID, jobID string) (replJobView, bool) {
	rows, _ := console.Rows()
	for _, agent := range rows {
		if agent.ID != agentID {
			continue
		}
		for _, job := range agent.Live.Jobs {
			if job.Spec.ID == jobID {
				return job, true
			}
		}
	}
	return replJobView{}, false
}

func (a *application) handleServers(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	fail := func(status int, message string) {
		writeJSON(response, status, map[string]any{"ok": false, "error": message})
	}
	if request.Method == http.MethodGet {
		rows, summary, console, _ := a.asRows()
		a.mu.Lock()
		bulk := map[string]any{"running": a.servers.running, "action": a.servers.action, "total": a.servers.total, "results": append([]asBulkResult{}, a.servers.results...)}
		if !a.servers.started.IsZero() {
			bulk["started"] = a.servers.started.UTC()
		}
		if !a.servers.ended.IsZero() {
			bulk["ended"] = a.servers.ended.UTC()
		}
		inventory := ""
		if a.vmware.inventory != nil {
			inventory = a.vmware.inventory.Server
		}
		loadErr := a.repl.loadErr
		a.mu.Unlock()
		a.mu.Lock()
		local := a.replLocalStateLocked()
		a.mu.Unlock()
		state := map[string]any{"ok": true, "local": local, "rows": rows, "summary": summary, "bulk": bulk, "hyperVHere": vmHyperVHere(), "isAdministrator": isAdministrator(), "inventory": inventory, "console": console != nil, "now": time.Now().UTC()}
		if loadErr != "" {
			state["error"] = "The replication console's records could not be opened: " + loadErr
		}
		writeJSON(response, http.StatusOK, state)
		return
	}
	var input asBulkRequest
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	if input.Action == "stop" {
		a.mu.Lock()
		if a.servers.cancel != nil {
			a.servers.cancel()
		}
		a.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
		return
	}
	switch input.Action {
	case "joinplan", "newplan", "deleteplan", "rerun":
		a.handlePlanGroupAction(response, input)
		return
	}
	label, known := asActionLabels[input.Action]
	if !known || input.Action == asActInstall {
		fail(http.StatusBadRequest, "Unknown action.")
		return
	}
	if input.Wave < 0 || input.Wave > 99 {
		fail(http.StatusBadRequest, "Choose a wave from 0 to 99.")
		return
	}
	if input.StaggerMinutes < 0 || input.StaggerMinutes > 7*24*60 {
		fail(http.StatusBadRequest, "Choose a gap between waves from 0 minutes to 7 days.")
		return
	}
	if input.Action == asActCreateJob && input.Template.Local {
		input.Template.Receiver = replReceiverLink{}
	}
	if input.Action == asActCreateJob {
		t := &input.Template
		if targets := a.replTargets(); targets != nil {
			if err := t.useTarget(targets.Record); err != nil {
				fail(http.StatusBadRequest, err.Error())
				return
			}
		}
		t.Receiver.Address, t.Receiver.Thumbprint, t.Receiver.Code = strings.TrimSpace(t.Receiver.Address), strings.ToUpper(strings.NewReplacer(" ", "", ":", "").Replace(t.Receiver.Thumbprint)), strings.TrimSpace(t.Receiver.Code)
		if !t.Local && (t.Receiver.Address == "" || t.Receiver.Thumbprint == "" || len(strings.NewReplacer("-", "", " ", "").Replace(t.Receiver.Code)) != 20) {
			fail(http.StatusBadRequest, "Type the receiver's address, certificate thumbprint and 20-character pairing code (or find it on the network).")
			return
		}
		if t.RPOMinutes < 1 || t.RPOMinutes > 10080 {
			fail(http.StatusBadRequest, "Type the recovery point alert as a number of minutes from 1 to 10080.")
			return
		}
		if t.IntervalMinutes < 0 || t.IntervalMinutes > 1440 {
			fail(http.StatusBadRequest, "Choose how often to replicate.")
			return
		}
		if err := t.Throttle.Validate(); err != nil {
			fail(http.StatusBadRequest, "The bandwidth limit was not accepted: "+err.Error()+".")
			return
		}
	}
	if input.Action == asActCutover && !input.At.IsZero() && input.At.Before(time.Now().Add(-time.Minute)) {
		fail(http.StatusBadRequest, "The cutover time has passed; choose a later one, or Cut over now.")
		return
	}
	rows, _, console, runner := a.asRows()
	chosen := asApplicable(rows, input.Keys, input.Action)
	if len(chosen) == 0 {
		fail(http.StatusBadRequest, "None of the selected servers can take "+strings.ToLower(label)+" now. The row's state says why.")
		return
	}
	if err := asCheckConfirm(input.Action, input.Confirm, len(chosen)); err != nil {
		fail(http.StatusBadRequest, strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
		return
	}
	testing := input.Action == asActTest || input.Action == asActEndTest
	if testing {
		for _, row := range chosen {
			if row.Kind == asKindJob && !vmHyperVHere() {
				fail(http.StatusBadRequest, "Test failovers from replication copies run on the Hyper-V host that receives them; this computer has no Hyper-V role or module. Run this on that host, or use Start VMs from copies there.")
				return
			}
		}
		if !a.beginCriticalOperation() {
			fail(http.StatusConflict, "An update is being installed.")
			return
		}
	}
	a.mu.Lock()
	if a.servers.running || a.closing || (testing && (a.repl.failing || a.plans.testing)) {
		a.mu.Unlock()
		if testing {
			a.endCriticalOperation()
		}
		fail(http.StatusConflict, "Another bulk action or VM step is running, or the application is closing.")
		return
	}
	if testing {
		a.repl.failing, a.plans.testing = true, true
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.servers.running, a.servers.action, a.servers.total, a.servers.results = true, input.Action, len(chosen), []asBulkResult{}
	a.servers.started, a.servers.ended, a.servers.cancel = time.Now(), time.Time{}, cancel
	waves := a.asWavesLocked()
	a.mu.Unlock()
	runnerArg := asPlans(nil)
	if runner != nil {
		runnerArg = runner
	}
	jobsArg := asJobs(nil)
	if console != nil {
		jobsArg = console
	}
	bulk := &asRunner{jobs: jobsArg, plans: runnerArg, waves: waves,
		cutoverLock: &a.reverse.operation,
		copyAction:  a.replCopyAction,
		driveSync:   a.replDriveSync,
		cutoverGate: a.asCutoverGate,
		takeover:    a.asTakeover,
		dropTimed:   a.lcTimeDrop,
		oldVM:       func(key string) error { return a.msPressOldVM(console, key) },
		checkReceiver: func(ctx context.Context, link replReceiverLink) (bool, error) {
			address, err := vmReceiverAddress(link.Address)
			if err != nil {
				return false, errors.New("the receiver was not accepted: " + err.Error())
			}
			callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			folder, _, err := vmReceiverDescribe(callCtx, address, link.Thumbprint, link.Code)
			if err != nil {
				return false, errors.New("the receiver could not be reached from this computer: " + err.Error())
			}
			return folder, nil
		},
		localReceiver: func(row asRow, folder string) (replReceiverLink, error) {
			address := row.Host
			if record, ok := console.Record(row.Agent); ok {
				address = record.Address
			}
			return a.replLocalReceiver(address, folder)
		},
		testJob: func(ctx context.Context, row asRow, testSwitch string) error {
			job, ok := a.asJobView(console, row.Agent, row.Job)
			if !ok {
				return errors.New("the job is no longer listed")
			}
			a.mu.Lock()
			folder, receiver := a.replFailoverFolderLocked(), a.vmReceive.receiver
			a.mu.Unlock()
			store := a.replFailoverStore()
			list, err := store.Load()
			if err != nil {
				return err
			}
			held := map[string]string{}
			for _, f := range list {
				for _, name := range f.Copies {
					held[strings.ToLower(name)] = replHoldReason(f)
				}
			}
			busy := func(name string) bool { return receiver != nil && receiver.Busy(name) }
			copies, err := replListCopies(folder, busy, func(name string) string { return held[strings.ToLower(name)] })
			if err != nil {
				return errors.New("the copies could not be listed: " + err.Error())
			}
			req, err := asFailoverRequest(row, job, copies, testSwitch)
			if err != nil {
				return err
			}
			_, _, err = a.replStartFromCopiesLocked(req, list, store, folder, receiver)
			return err
		},
		endTestJob: func(ctx context.Context, row asRow) error {
			job, ok := a.asJobView(console, row.Agent, row.Job)
			if !ok {
				return errors.New("the job is no longer listed")
			}
			targets := map[string]bool{}
			for _, d := range job.Spec.Disks {
				targets[strings.ToLower(d.Target)] = true
			}
			a.mu.Lock()
			receiver := a.vmReceive.receiver
			a.mu.Unlock()
			store := a.replFailoverStore()
			ended := 0
			for {
				list, err := store.Load()
				if err != nil {
					return err
				}
				index := -1
				for i, f := range list {
					if f.Mode != "test" {
						continue
					}
					for _, c := range f.Copies {
						if targets[strings.ToLower(c)] {
							index = i
						}
					}
				}
				if index < 0 {
					break
				}
				if _, err := a.replEndFailoverLocked(list, index, store, receiver); err != nil {
					return err
				}
				ended++
			}
			if ended == 0 {
				return errors.New("no test VM from this job's copies is recorded on this host")
			}
			return nil
		},
	}
	a.vmwareLog("All servers: %s on %s.", label, vmPlural(len(chosen), "server", "servers"))
	go func() {
		defer cancel()
		if testing {
			defer a.endCriticalOperation()
		}
		results := bulk.Run(ctx, input, rows, func(result asBulkResult) {
			a.mu.Lock()
			a.servers.results = append(a.servers.results, result)
			by := a.signedInAccount
			a.mu.Unlock()
			outcome := vmActionDone
			if !result.OK {
				outcome = vmActionFailed
			}
			a.vmLogFiles().Act(vmAction{VM: result.Name, Action: label, By: by, Result: outcome, Text: result.Text, Where: "All jobs and servers"})
			if !result.OK {
				a.vmwareLog("All servers: %s: %s", result.Name, result.Text)
			}
		})
		failed := 0
		for _, r := range results {
			if !r.OK {
				failed++
			}
		}
		a.mu.Lock()
		a.servers.running, a.servers.ended, a.servers.cancel = false, time.Now(), nil
		if testing {
			a.repl.failing, a.plans.testing = false, false
		}
		a.mu.Unlock()
		a.vmwareLog("All servers: %s finished, %d of %d done.", label, len(results)-failed, len(results))
		if console != nil {
			console.Refresh(context.Background())
		}
		if runner != nil {
			go runner.Sweep()
		}
	}()
	writeJSON(response, http.StatusAccepted, map[string]any{"ok": true, "count": len(chosen)})
}

// rememberTasksLocked lists the one-off tasks and lets each task's plan keep
// how it ended. Call it before a tool forgets its last run. Caller holds a.mu.
func (a *application) rememberTasksLocked() []asRow {
	rows := a.asTasksLocked(time.Now())
	a.planGroupsLocked().Remember(rows)
	return rows
}

// asTasksLocked lists this computer's one-off tasks: a disk conversion (or
// fix-up or send), a restore and a file share migration. Caller holds a.mu.
func (a *application) asTasksLocked(now time.Time) []asRow {
	out := []asRow{}
	failed := func(status string) bool {
		status = strings.ToLower(status)
		return strings.Contains(status, "fail") || strings.Contains(status, "error")
	}
	c := a.convert
	if c.status != "" && c.status != "idle" {
		name := convertSourceName(c.source)
		if name == "." || name == "" {
			name = "Disk image"
		}
		method := map[string]string{"repair": "Disk fix-up", "send": "Send to a host"}[c.task]
		if method == "" {
			method = "Disk conversion"
		}
		percent := -1
		if c.progress.Chunks > 0 {
			percent = c.progress.Done * 100 / c.progress.Chunks
		} else if c.sendTotal > 0 {
			percent = int(c.sendDone * 100 / c.sendTotal)
		}
		detail := c.target
		if detail != "" {
			detail = "To " + detail
		}
		if row, ok := asTaskRow("convert", method, name, detail, c.running, failed(c.status), c.status == "canceled", c.message, percent, c.progress.BytesRead, c.endedAt, now); ok {
			out = append(out, row)
		}
	}
	r := a.restore
	if !a.serverMoveRestoreLocked() && (r.status == "running" || (!r.endedAt.IsZero() && r.status != "ready" && r.status != "scanning")) {
		name := filepath.Base(r.packagePath)
		if name == "." || name == "" {
			name = "Restore"
		}
		if row, ok := asTaskRow("restore", "Restore", name, "Restore package", r.status == "running", failed(r.status), r.status == "canceled", r.message, -1, 0, r.endedAt, now); ok {
			out = append(out, row)
		}
	}
	m := a.migrate
	if m.action != "" || (!m.endedAt.IsZero() && m.source != "") {
		name := m.source
		if name == "" {
			name = "File shares"
		}
		to := "File shares to this server"
		if m.target != "" {
			to = "File shares to " + m.target
		}
		if row, ok := asTaskRow("shares", "Move file shares", name, to, m.action != "", failed(m.status), m.status == "canceled", m.message, -1, 0, m.endedAt, now); ok {
			row.History, row.Check = migrateRowExtras(m.source, m.target, m.plan)
			out = append(out, row)
		}
	}
	sm := a.serverMove
	if sm.status == "picking" {
		// The old server answered; nothing is copied yet (rule 555).
		if row, ok := asTaskRow("servermove", "Move a server live", sm.old, smPickText(smWantedText(sm.new, sm.newIsHere, sm.wanted, sm.wantedHere)), false, false, true, sm.message, -1, 0, sm.discoveredAt, now); ok {
			row.StateText, row.NoResult = "Pick what to move", true
			out = append(out, row)
		}
	} else if a.serverMoveBusyLocked() || (sm.old != "" && (!sm.readAt.IsZero() || sm.status == "failed")) {
		to := smWantedText(sm.new, sm.newIsHere, sm.wanted, sm.wantedHere)
		name := sm.old
		if name == "" {
			name = "Server roles"
		}
		restoring, restored := a.serverMoveRestoreLocked() && r.status == "running", sm.restored
		if restoring {
			restored = asMoveRestore{Message: r.message}
		}
		if row, ok := asServerMoveRow(name, to, a.serverMoveBusyLocked(), sm.status == "failed", sm.message, sm.readAt, restoring, restored, now); ok {
			out = append(out, row)
		}
	}
	return out
}

// asPlanTasks turns saved SQL Server and domain controller migration plans
// into rows in Plans so they can be monitored and grouped alongside every
// other migration.
func (a *application) asPlanTasks() []asRow {
	out := []asRow{}
	if sr := a.sqlRunnerReady(); sr != nil {
		running := sr.Running()
		for _, p := range sr.View() {
			row := asRow{
				Key:        asKey(asKindTask, "sql:"+p.ID),
				Kind:       asKindTask,
				Method:     "Move SQL databases",
				Name:       firstNonEmpty(p.Name, p.Source.Server),
				Detail:     p.Source.Server + " to " + p.Target.Server,
				Percent:    -1,
				LagSeconds: -1,
				Actions:    []string{},
			}
			var hasFailed, hasCutting, hasTesting, hasSeeding, hasSyncing, hasReady, hasDone, hasRolled bool
			var firstErr string
			for _, db := range p.Databases {
				if !db.LastRound.IsZero() && db.LastRound.After(row.LastSync) {
					row.LastSync = db.LastRound
				}
				if !db.CutoverAt.IsZero() && db.State != sqlDone && (row.CutoverAt.IsZero() || db.CutoverAt.Before(row.CutoverAt)) {
					row.CutoverAt = db.CutoverAt
				}
				if !db.CutoverMissed.IsZero() && db.State != sqlDone && db.State != sqlCutting {
					row.CutoverMissed = cutoverMissedText(db.CutoverMissed)
				}
				if !db.CutAt.IsZero() && !db.movedBack() && db.CutAt.After(row.CutOver) {
					row.CutOver = db.CutAt
				}
				if db.Wave > 0 && (row.Wave == 0 || db.Wave < row.Wave) {
					row.Wave = db.Wave
				}
				switch db.State {
				case sqlFailed:
					if db.copySoon() {
						hasSyncing = true
						break
					}
					hasFailed = true
					if firstErr == "" {
						firstErr = db.Error
					}
				case sqlCutting:
					hasCutting = true
				case sqlTesting:
					hasTesting = true
				case sqlSeeding:
					hasSeeding = true
				case sqlSyncing:
					hasSyncing = true
				case sqlReady:
					hasReady = true
				case sqlDone:
					hasDone = true
					if db.NewOff {
						// A roll back stopped half way (rule 526).
						hasFailed = true
						if firstErr == "" {
							firstErr = db.Error
						}
					}
				case sqlRolledBack:
					hasRolled = true
				}
			}
			total := len(p.Databases)
			switch {
			case hasFailed:
				row.State, row.Reason = asFailed, firstNonEmpty(firstErr, "A database step failed. Open Move SQL databases to review it.")
			case hasCutting:
				row.State, row.Reason = asCuttingOver, "Cutting over databases to "+p.Target.Server+"."
			case hasTesting:
				row.State, row.Reason = asTesting, "A test copy is online on "+p.Target.Server+"."
			case hasSeeding:
				row.State, row.Reason = asSeeding, "Seeding databases to "+p.Target.Server+"."
			case hasSyncing:
				row.State, row.Reason = asSyncing, "Shipping transaction logs to "+p.Target.Server+"."
			case p.Paused:
				row.State, row.Reason = asPaused, "Paused. Open Move SQL databases to resume."
			case total > 0 && hasDone && !hasReady && !hasSeeding && !hasSyncing && !hasFailed && !hasTesting && !hasCutting && !hasRolled:
				row.State, row.Reason = asCutOver, "Every database is cut over on "+p.Target.Server+"."
			case total > 0 && hasRolled && !hasDone && !hasReady:
				row.State, row.Reason = asRolledBack, "Rolled back to "+p.Source.Server+"."
			case running[p.ID] != "":
				row.State, row.Reason = asRunning, "Running "+running[p.ID]+"."
			case hasReady || hasDone:
				row.State, row.Reason = asInSync, "Databases are seeded and kept in sync. Open Move SQL databases to test or cut over."
			default:
				row.State, row.Reason = asAtCutover, "Waiting to seed or copy at cutover. Open Move SQL databases to start."
			}
			if row.CutoverMissed != "" {
				row.Reason = row.CutoverMissed + " Open Move SQL databases to cut over now or clear the time. " + row.Reason
			}
			row.StateText = asStateText[row.State]
			out = append(out, row)
		}
	}
	if dr := a.dcRunnerReady(); dr != nil {
		running := dr.Running()
		for _, p := range dr.View() {
			row := asRow{
				Key:        asKey(asKindTask, "dc:"+p.ID),
				Kind:       asKindTask,
				Method:     "Move a domain controller",
				Name:       firstNonEmpty(p.Name, p.Target, p.Source),
				Detail:     p.Source + " to " + p.Target,
				Wave:       p.Wave,
				Percent:    -1,
				LagSeconds: -1,
				Actions:    []string{},
			}
			var failedMsg string
			for _, id := range dcStepOrder {
				st := p.step(id)
				if st.State == dcFailed && failedMsg == "" {
					failedMsg = firstNonEmpty(st.Message, dcStepNames[id]+" failed.")
				}
				if !st.Ended.IsZero() && st.Ended.After(row.LastSync) {
					row.LastSync = st.Ended
				}
			}
			if p.Schedule != nil && !p.Schedule.At.IsZero() {
				row.CutoverAt = p.Schedule.At
			}
			switch {
			case running[p.ID] != "":
				row.State = asRunning
				row.Reason = "Running: " + firstNonEmpty(dcPhaseNames[running[p.ID]], running[p.ID]) + "."
			case failedMsg != "":
				row.State, row.Reason = asFailed, failedMsg
			case !p.RolledBackAt.IsZero():
				row.State, row.Reason = asRolledBack, "Rolled back to "+p.Source+"."
			case p.done(dcStepDemote) && p.done(dcStepIP):
				row.State, row.Reason = asCutOver, "Roles moved and old DC retired."
			case p.done(dcStepVerify):
				row.State, row.Reason = asInSync, "New DC built and verified. Open Move a domain controller to move FSMO roles and retire the old DC."
			default:
				row.State, row.Reason = asPaused, "Open Move a domain controller to build the new DC."
			}
			row.StateText = asStateText[row.State]
			out = append(out, row)
		}
	}
	return out
}

// handlePlanGroupAction adds non-plan rows (jobs, agents, moves, tasks, VMs)
// to a plan, makes a replication plan or deletes one (rule 207). It changes
// only plan membership: no job, receiver or migration plan is touched.
func asHasKey(keys []string, key string) bool {
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}

func (a *application) handlePlanGroupAction(response http.ResponseWriter, input asBulkRequest) {
	fail := func(status int, message string) {
		writeJSON(response, status, map[string]any{"ok": false, "error": message})
	}
	rows, summary, _, _ := a.asRows()
	a.mu.Lock()
	store := a.planGroupsLocked()
	a.mu.Unlock()
	seen := map[string]bool{}
	members := []string{}
	for _, row := range asPick(rows, input.Keys) {
		if row.Kind != asKindPlan && !seen[row.Key] {
			seen[row.Key] = true
			members = append(members, row.Key)
		}
	}
	// Keep agent keys for newly added jobs and valid non-plan member keys
	// even if their task row has not yet appeared in rows.
	for _, k := range input.Keys {
		k = strings.TrimSpace(k)
		if k == "" || strings.HasPrefix(k, asKindPlan+":") {
			continue
		}
		if strings.HasPrefix(k, asKindAgent+":") {
			agentID := strings.TrimPrefix(k, asKindAgent+":")
			if agentID == "" {
				continue
			}
			for _, row := range rows {
				if row.Kind == asKindJob && row.Agent == agentID && !seen[row.Key] {
					seen[row.Key] = true
					members = append(members, row.Key)
				}
			}
		}
		if !seen[k] {
			for _, prefix := range []string{asKindAgent + ":", asKindJob + ":", asKindMove + ":", asKindTask + ":", asKindVM + ":"} {
				if strings.HasPrefix(k, prefix) && len(k) > len(prefix) {
					seen[k] = true
					members = append(members, k)
					break
				}
			}
		}
	}
	find := func(id string) (asPlanGroup, bool) {
		for _, g := range summary.Plans {
			if g.ID == id {
				return g, true
			}
		}
		return asPlanGroup{}, false
	}
	switch input.Action {
	case "newplan":
		if len(input.Keys) > 0 && len(members) == 0 {
			fail(http.StatusBadRequest, "VMs of a migration plan stay in their own plan; select other servers or jobs to make a plan.")
			return
		}
		names := []string{}
		for _, g := range summary.Plans {
			names = append(names, g.Name)
		}
		g, err := store.Create(input.Name, names)
		if err != nil {
			fail(http.StatusBadRequest, strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
			return
		}
		if input.Fresh {
			store.StartTasks(members, g.ID)
			if asHasKey(members, "task:convert") {
				store.PickDisk(input.Disk)
			}
		}
		n, err := store.Assign(members, g.ID)
		if err != nil {
			fail(http.StatusInternalServerError, "The plan was made, but its members could not be added: "+err.Error()+".")
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "plan": g, "added": n})
	case "joinplan":
		if input.Plan != "" {
			if _, ok := find(input.Plan); !ok {
				fail(http.StatusNotFound, "That plan is no longer listed. Refresh and choose it again.")
				return
			}
		}
		if len(members) == 0 {
			fail(http.StatusBadRequest, "Select servers, jobs or other non-plan rows. VMs of a migration plan stay in their own plan.")
			return
		}
		if input.Fresh {
			store.StartTasks(members, input.Plan)
			if asHasKey(members, "task:convert") {
				store.PickDisk(input.Disk)
			}
		}
		n, err := store.Assign(members, input.Plan)
		if err != nil {
			fail(http.StatusInternalServerError, "The plan could not be saved: "+err.Error()+".")
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "changed": n})
	case "rerun":
		ok, err := false, error(nil)
		if len(input.Keys) == 1 {
			ok, err = store.Rerun(input.Keys[0])
		}
		if err != nil {
			fail(http.StatusInternalServerError, "The plan could not be saved: "+err.Error()+".")
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "moved": ok})
	case "deleteplan":
		g, ok := find(input.Plan)
		if !ok || g.Kind != asGroupReplication {
			fail(http.StatusBadRequest, "Only a replication plan is deleted here; a migration plan is deleted from its own settings.")
			return
		}
		if !strings.EqualFold(strings.TrimSpace(input.Confirm), g.Name) {
			fail(http.StatusBadRequest, "Confirm with the plan's name, "+g.Name+".")
			return
		}
		if _, err := store.Delete(g.ID); err != nil {
			fail(http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	}
}

// asCutoverGate decides on one job of a bulk cutover from what its agent
// answers now. Only the agent cuts over here, so a job whose drives a target
// copies is refused (rule 382).
func (a *application) asCutoverGate(ctx context.Context, c replAgentAPI, row asRow) error {
	jobs, err := c.Jobs(ctx)
	if err != nil {
		return errors.New("the source agent did not answer, so the job's readiness could not be checked: " + err.Error())
	}
	for _, view := range jobs.Jobs {
		if view.Spec.ID == row.Job {
			return a.rdyGateCutover(row.Agent, view, "bulk-cutover", "", nil)
		}
	}
	return errors.New("that job no longer exists")
}

// asTakeover cuts one job of a bulk cutover over where its drive plan is, as
// its Cut over window does, with the choices saved in the job (rule 384); at
// a set time that computer keeps the time (rule 386).
func (a *application) asTakeover(ctx context.Context, c replAgentAPI, row asRow, at time.Time) (bool, error) {
	jobs, err := c.Jobs(ctx)
	if err != nil {
		return false, errors.New("the source agent did not answer, so nothing was started: " + err.Error())
	}
	for _, view := range jobs.Jobs {
		if view.Spec.ID != row.Job {
			continue
		}
		var when []time.Time
		if !at.IsZero() {
			when = []time.Time{at}
		}
		if started, _, _, err := a.startJobTakeover(ctx, c, row.Agent, view.Spec, "", "", false, when...); started || err != nil {
			return started, err
		}
		if why := a.lcAgentAloneWhyNot(ctx, "", row.Agent, view.Spec); why != "" {
			return false, errors.New(why)
		}
		return false, nil
	}
	return false, errors.New("that job no longer exists")
}
