//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// Failover monitoring (AGENTS.md rule 215): after each poll of the agents
// the console checks each watched job's server on its own heartbeat, and
// when the server stopped answering it alerts and, as the job's setting
// says, offers an operator-confirmed failover. repl_monitor.go holds
// the rules; this file reads the network, the receiver and the copies, and
// runs the failover through the existing ways of starting a copy: a VM from
// the copies on this Hyper-V host (Start VMs from copies' own path), or this
// computer from its copy (the live target's Prepare and restart).

// rmProbeTimeout limits each connection a beat opens.
const rmProbeTimeout = 3 * time.Second

func (a *application) rmStoreGet() *rmStore {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.repl.monitor == nil {
		a.repl.monitor = newRMStore(filepath.Join(a.update.appDataRoot, "Replication", "failover-monitor.json"))
	}
	return a.repl.monitor
}

// rmKindFor says how this computer can fail a job over, or why it cannot.
func (a *application) rmKindFor(job replJobView) (string, string) {
	a.mu.Lock()
	receiver := a.vmReceive.receiver
	a.mu.Unlock()
	if receiver == nil || vmNormalizeThumbprint(job.Spec.Receiver.Thumbprint) == "" ||
		vmNormalizeThumbprint(job.Spec.Receiver.Thumbprint) != vmNormalizeThumbprint(receiver.Thumbprint()) {
		return "", "This job's copies are kept on another computer, so it fails over there. This computer still watches the server and alerts."
	}
	if job.Spec.FilesOnly {
		at, why := rmFilesPoint(job, a.vsPlanCopy())
		if why != "" {
			return "", why
		}
		return rmKindHere, "This computer starts as the old server from the files copied until " + uiWhen(at) + "."
	}
	if vmHyperVHere() {
		return rmKindHyperV, "A VM is made from the copies on this Hyper-V host and started."
	}
	return rmKindHere, "This computer starts from the copy as the old server."
}

func (a *application) rmPrompt(row replAgentRow, job replJobView, kind string) rmConfirmation {
	p := rmConfirmation{Kind: kind, Source: vmNormalizeThumbprint(row.Thumbprint), Observed: row.Live.Observed}
	if kind == rmKindHere {
		if plan := a.vsPlanCopy(); plan != nil && plan.Job == job.Spec.ID {
			p.Plan = rmPlanRevision(job, plan)
		}
	}
	return p
}

// Console polling, incoming data and a monitor beat can arrive at different
// times. Any positive observation wins over a previously missed heartbeat.
func (a *application) rmConfirmHold(row replAgentRow, job replJobView, st rmStatus, s rmSettings, now time.Time) string {
	window := time.Duration(s.Beat*2)*time.Second + time.Minute
	if row.Live.Reachable || row.Live.Observed.After(st.LastCheck) || a.rmSending(job, window) {
		return "The source answered or resumed sending data. Check both servers before trying again."
	}
	if st.LastCheck.IsZero() || now.Before(st.LastCheck) || now.Sub(st.LastCheck) > window || job.Status.RecoveryPoint.After(now) || job.Status.LastEnd.After(now) {
		return "Check the server clocks and refresh the monitor before confirming failover."
	}
	return ""
}

// rmViewFor builds one job's monitor for the page.
func (a *application) rmViewFor(store *rmStore, row replAgentRow, job replJobView, now time.Time) rmView {
	agent := row.ID
	s := store.Settings(agent, job.Spec.ID)
	v := rmView{Settings: s, Status: store.Status(agent, job.Spec.ID)}
	v.Kind, v.KindWhy = a.rmKindFor(job)
	if why := rmJobReady(job); why != "" {
		v.Why = why
	} else if v.Kind == "" {
		v.Why = v.KindWhy
	} else {
		v.Ready = true
	}
	v.CanFailNow, v.FailNowWhy = rmCanFailNow(v.Status, s, job, v.Kind, v.KindWhy)
	if v.CanFailNow {
		if hold := a.rmConfirmHold(row, job, v.Status, s, now); hold != "" {
			v.CanFailNow, v.FailNowWhy = false, hold
		}
	}
	if !v.Status.LastCheck.IsZero() && s.Mode != rmModeOff {
		v.NextBeat = v.Status.LastCheck.Add(time.Duration(s.Beat) * time.Second)
	}
	rmSummarize(&v)
	if v.CanFailNow && v.Kind == rmKindHere {
		// The dialog shows this text before the copy becomes the server.
		if plan := a.vsPlanCopy(); plan != nil && plan.Job == job.Spec.ID {
			if half := vsPlanHalf(plan, true); half != "" {
				v.Summary += " " + half + " Check those files after the failover, or restore them from a backup."
			}
		}
	}
	if v.Status.ReviewRoles {
		v.Summary += " " + a.rmRoleEvidence(row.ID, job)
	}
	a.rmBackground(row, job, now).present(&v, now)
	if v.CanFailNow {
		v.Confirmation = rmConfirmKey(v.Status, s, job, a.rmPrompt(row, job, v.Kind))
	}
	return v
}

// A saved VM or cutover record is evidence to review, never proof that
// a guest is running or that the other server has stopped writing.
func (a *application) rmRoleEvidence(agent string, job replJobView) string {
	if live := a.livecut.View(); live != nil && live.Agent == agent && live.Job == job.Spec.ID && (live.Running || live.tookOver()) {
		return "This computer has a live cutover record. Check its current boot and the original server before clearing the warning."
	}
	records, err := a.replFailoverStore().Load()
	if err != nil {
		return "The VM start history is unavailable. Check both servers directly."
	}
	for _, rec := range records {
		if rec.Mode != "production" {
			continue
		}
		for _, disk := range job.Spec.Disks {
			for _, copy := range rec.Copies {
				if strings.EqualFold(copy, disk.Target) {
					return "A production start was recorded for " + rec.Name + ". Check that VM and the original server before clearing the warning."
				}
			}
		}
	}
	return "No matching start is recorded here. Check both servers directly before clearing the warning."
}

// rmViews lists every job's monitor, keyed agent|job.
func (a *application) rmViews(rows []replAgentRow) map[string]rmView {
	store, now := a.rmStoreGet(), time.Now()
	out := map[string]rmView{}
	for _, row := range rows {
		for _, job := range row.Live.Jobs {
			out[rmKey(row.ID, job.Spec.ID)] = a.rmViewFor(store, row, job, now)
		}
	}
	return out
}

// rmSending reports whether the server sends data to this computer's
// receiver now, for any of the job's disks.
func (a *application) rmSending(job replJobView, within time.Duration) bool {
	a.mu.Lock()
	receiver := a.vmReceive.receiver
	a.mu.Unlock()
	if receiver == nil {
		return false
	}
	names := map[string]bool{}
	for _, d := range job.Spec.Disks {
		names[strings.ToLower(d.Target)] = true
	}
	for _, t := range receiver.Transfers() {
		if t.State == "running" && names[strings.ToLower(t.Target)] && time.Since(t.Updated) < within {
			return true
		}
	}
	return false
}

// rmTick runs after each poll: each watched job whose beat is due is
// checked once.
func (a *application) rmTick(console *replConsole) {
	if console == nil || a.serviceMode {
		return
	}
	store, now := a.rmStoreGet(), time.Now()
	rows, _ := console.Rows()
	a.decorateRecovery(rows, nil, now)
	keep := map[string]bool{}
	for _, row := range rows {
		for _, job := range row.Live.Jobs {
			keep[rmKey(row.ID, job.Spec.ID)] = true
			s := store.Settings(row.ID, job.Spec.ID)
			st := store.Status(row.ID, job.Spec.ID)
			if st.ReviewRoles || a.rmBackground(row, job, now).blocksLocal(s) {
				continue
			}
			if s.Mode == rmModeOff {
				if st.State != "" && st.State != rmNotWatched && st.State != rmFailedOver && st.State != rmBack {
					store.Clear(row.ID, job.Spec.ID)
				}
				continue
			}
			if job.Status.State == replStateCutDone && st.State == "" {
				continue // cut over: nothing to watch
			}
			if !st.LastCheck.IsZero() && now.Sub(st.LastCheck) < time.Duration(s.Beat)*time.Second-time.Second {
				continue
			}
			beat := a.rmBeatFor(row, rows, job, s)
			before := st.State
			if st.State == rmFailedOver {
				v := a.livecut.View()
				beat.NotStarted = v != nil && v.Failover && v.Job == job.Spec.ID && !permIsNativeVHDBoot()
			}
			next, action := rmStep(st, s, job, beat, now)
			if !store.acceptBeat(s, st, next) {
				continue
			}
			if next.State != before && next.State != rmWatching && next.State != rmNotWatched {
				a.vmwareLog("Failover monitor, %s (%s): %s", job.Spec.Name, row.Name, next.Detail)
			}
			if before != "" && before != rmWatching && next.State == rmWatching {
				a.vmwareLog("Failover monitor, %s (%s): the server answers again.", job.Spec.Name, row.Name)
			}
			a.rmAct(action, row, job, s, next)
		}
	}
	store.Forget(keep)
}

// rmBeatFor checks one job's server: its agent's answer from this poll,
// data arriving at the receiver, then, only when neither, whether anything
// answers on the server's address and whether this computer reaches the
// second check (or another paired server).
func (a *application) rmBeatFor(row replAgentRow, rows []replAgentRow, job replJobView, s rmSettings) rmBeat {
	beat := rmBeat{Answered: row.Live.Reachable && time.Since(row.Live.Checked) < 2*time.Minute}
	if !beat.Answered {
		beat.Err = row.Live.Error
	}
	beat.Sending = a.rmSending(job, 2*time.Duration(s.Beat)*time.Second+time.Minute)
	if beat.Answered || beat.Sending {
		return beat
	}
	host := asHostOf(row.Address)
	ports := append([]int{replAgentPortOf(row.Address)}, rmProbePorts...)
	beat.HostUp = rmAnswers(host, ports, rmProbeTimeout)
	if s.Witness != "" {
		wh, wp := rmWitnessTarget(s.Witness)
		beat.Checked, beat.Reached = true, rmAnswers(wh, wp, rmProbeTimeout)
		return beat
	}
	for _, other := range rows {
		if other.ID == row.ID {
			continue
		}
		beat.Checked = true
		if other.Live.Reachable && time.Since(other.Live.Checked) < 2*time.Minute {
			beat.Reached = true
			break
		}
	}
	return beat
}

// replAgentPortOf is the port of an agent's address.
func replAgentPortOf(address string) int {
	if i := strings.LastIndex(address, ":"); i > 0 {
		var port int
		if _, err := fmt.Sscan(address[i+1:], &port); err == nil && port > 0 {
			return port
		}
	}
	return replAgentPort
}

// rmAct does what a beat asked for.
func (a *application) rmAct(action rmAction, row replAgentRow, job replJobView, s rmSettings, st rmStatus) {
	key := rmKey(row.ID, job.Spec.ID)
	switch action {
	case rmDoAlert:
		detail := st.Detail
		if s.Mode == rmModeOneClick || s.Mode == rmModeAuto {
			detail += " Check both servers before approving failover."
		}
		if job.Recovery != nil {
			detail += " " + job.Recovery.Detail()
		}
		a.alertEmit(alEvent{Kind: alSourceDown, Title: job.Spec.Name + " is unreachable", Severity: "error", Key: key, Name: job.Spec.Name, Method: "agent", Detail: detail, Reason: st.Detail})
	case rmDoEarly:
		// Nothing to pause: what is prepared here takes no copies until a
		// person goes on (rule 710).
		a.vmwareLog("Failover monitor, %s: the old server answers again before this computer started in its place.", job.Spec.Name)
		a.alertEmit(alEvent{Kind: alSourceBack, Title: job.Spec.Name + " answers again before the failover finished", Severity: "warning", Key: key, Name: job.Spec.Name, Method: "agent", Detail: st.Detail})
	case rmDoBack:
		// The old server is back while its copy runs as the server: pause its
		// job so no round writes into the copies, and say so. It is never
		// shut down from here.
		client, err := a.rmClient(row.ID)
		paused := false
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			paused = client.Action(ctx, job.Spec.ID, "pause") == nil
			cancel()
		}
		a.rmStoreGet().Update(row.ID, job.Spec.ID, func(x *rmStatus) { x.Paused = paused })
		a.vmwareLog("Failover monitor, %s: the old server answers again after its failover; its job was %s.", job.Spec.Name, map[bool]string{true: "paused", false: "not paused (it did not take the request)"}[paused])
		a.alertEmit(alEvent{Kind: alSourceBack, Title: job.Spec.Name + " answers again after failover", Severity: "warning", Key: key, Name: job.Spec.Name, Method: "agent", Detail: st.Detail})
	}
}

// rmGoOn watches a job again after its failover was called off (rule 710).
func (a *application) rmGoOn(agent, job string) {
	store := a.rmStoreGet()
	if st := store.Status(agent, job); st.State != rmBack && st.State != rmFailedOver && !st.ReviewRoles {
		return
	}
	store.Update(agent, job, func(x *rmStatus) { *x = rmStatus{State: rmWatching, Detail: "The server answers."} })
}

func (a *application) rmClient(agent string) (replAgentAPI, error) {
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console == nil {
		return nil, errors.New("the console's records could not be opened")
	}
	return console.Client(agent)
}

// rmJob finds a job in the console's last poll.
func (a *application) rmJob(agent, jobID string) (replAgentRow, replJobView, error) {
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console == nil {
		return replAgentRow{}, replJobView{}, errors.New("the console's records could not be opened")
	}
	rows, _ := console.Rows()
	for _, row := range rows {
		if row.ID != agent {
			continue
		}
		for _, job := range row.Live.Jobs {
			if job.Spec.ID == jobID {
				return row, job, nil
			}
		}
	}
	return replAgentRow{}, replJobView{}, errors.New("that replication job is no longer listed")
}

// rmFailover starts the job's copy as the server, from its newest whole
// recovery point. It runs in the background and records each step.
func (a *application) rmFailover(agent, jobID string, isolated bool, confirmation string) error {
	if !isolated || a.serviceMode {
		return errors.New("confirm that the original server cannot accept writes before starting its copy")
	}
	row, job, err := a.rmJob(agent, jobID)
	if err != nil {
		return err
	}
	if why := rmJobReady(job); why != "" {
		return errors.New(why)
	}
	kind, kindWhy := a.rmKindFor(job)
	if kind == "" {
		return errors.New(kindWhy)
	}
	if kind == rmKindHere && !isAdministrator() {
		return errors.New("starting this computer from the copy needs administrator rights; use Restart as administrator")
	}
	store := a.rmStoreGet()
	v := a.rmViewFor(store, row, job, time.Now())
	if !v.CanFailNow {
		return errors.New(v.FailNowWhy)
	}
	s := v.Settings
	if err := store.beginConfirmed(s, job, a.rmPrompt(row, job, kind), kindWhy, confirmation); err != nil {
		return err
	}
	// Recheck after waits and before changing any disk or starting a copy.
	// A saved intent does not authorize a later incident or a changed plan.
	recheck := func() error {
		current, copyJob, err := a.rmJob(agent, jobID)
		if err != nil {
			return err
		}
		st := store.Status(agent, jobID)
		now := time.Now()
		if st.State != rmFailing || st.Decision != confirmation || !st.LastBeat.Equal(v.Status.LastBeat) ||
			a.rmBackground(current, copyJob, now).blocksLocal(s) ||
			rmConfirmKey(v.Status, s, copyJob, a.rmPrompt(current, copyJob, kind)) != confirmation {
			return errors.New("the source, monitoring owner or copy changed after confirmation, check both roles")
		}
		if ok, why := rmCanFailNow(v.Status, s, copyJob, kind, kindWhy); !ok {
			return errors.New(why)
		}
		if hold := a.rmConfirmHold(current, copyJob, st, s, now); hold != "" {
			return errors.New(hold)
		}
		return nil
	}
	if !a.beginCriticalOperation() {
		store.Update(agent, jobID, func(x *rmStatus) { x.State, x.Error = rmFailFailed, "an update is being installed" })
		return errors.New("an update is being installed; try again after it finishes")
	}
	go func() {
		defer a.endCriticalOperation()
		step := func(text string) {
			store.Update(agent, jobID, func(x *rmStatus) { x.Step = text })
			a.vmwareLog("Failover of %s: %s.", job.Spec.Name, text)
		}
		to, point, err := a.rmRunFailover(kind, row, job, s, step, recheck)
		if err != nil {
			store.Update(agent, jobID, func(x *rmStatus) { x.State, x.Error, x.ReviewRoles = rmFailFailed, err.Error(), true })
			a.vmwareLog("Failover of %s stopped: %v", job.Spec.Name, err)
			a.alertEmit(alEvent{Kind: alFailedOver, Title: "Failover of " + job.Spec.Name + " stopped", Severity: "error", Key: rmKey(agent, jobID), Name: job.Spec.Name, Method: "agent", Detail: err.Error()})
			return
		}
		now := time.Now()
		store.Update(agent, jobID, func(x *rmStatus) {
			x.State, x.Step, x.FailedAt, x.FailedTo, x.FailedPoint = rmFailedOver, "", now, to, point
			x.Detail = "Failed over to " + to + "."
		})
		a.vmwareLog("Operator-confirmed failover of %s finished. %s runs as the server, from the copy of %s.", job.Spec.Name, to, uiWhen(point))
		a.alertEmit(alEvent{Kind: alFailedOver, Title: job.Spec.Name + " failed over", Severity: "warning", Key: rmKey(agent, jobID), Name: job.Spec.Name, Method: "agent", Detail: to + " runs as the server, from the copy of " + uiWhen(point) + "."})
	}()
	return nil
}

// rmRunFailover does the failover's steps and returns what runs now and
// the point it started from.
func (a *application) rmRunFailover(kind string, row replAgentRow, job replJobView, s rmSettings, step func(string), recheck func() error) (string, time.Time, error) {
	a.volsync.nativeGate.RLock()
	defer a.volsync.nativeGate.RUnlock()
	if a.nativeTargetHeld() {
		return "", time.Time{}, errors.New(nativeHeld)
	}
	if err := recheck(); err != nil {
		return "", time.Time{}, err
	}
	a.mu.Lock()
	folder, receiver := a.replFailoverFolderLocked(), a.vmReceive.receiver
	a.mu.Unlock()
	if receiver == nil {
		return "", time.Time{}, errors.New("this computer is not receiving copies now; start receiving in Replicate servers")
	}
	if pin := vmNormalizeThumbprint(job.Spec.Receiver.Thumbprint); pin == "" || pin != vmNormalizeThumbprint(receiver.Thumbprint()) {
		return "", time.Time{}, errors.New("the receiver changed after confirmation, check both roles")
	}
	if job.Spec.FilesOnly { // no disk copies to choose from (rule 697)
		at, why := rmFilesPoint(job, a.lcBoundPlan(row.ID, job.Spec.ID))
		if why != "" || kind != rmKindHere {
			return "", at, errors.New(orText(why, "this computer cannot fail the job over"))
		}
		return a.rmFailoverHere(row, job, s, at, step, recheck)
	}
	var names []string
	for _, d := range job.Spec.Disks {
		names = append(names, d.Target)
	}
	idle := 2 * time.Duration(s.Beat) * time.Second
	if idle < time.Minute {
		idle = time.Minute
	}
	if err := receiver.ReleaseIdle(names, idle); err != nil {
		return "", time.Time{}, err
	}
	all, err := replListCopies(folder, receiver.Busy, nil)
	if err != nil {
		return "", time.Time{}, errors.New("the copies could not be listed: " + err.Error())
	}
	copies := rmOrderCopies(job.Spec, all)
	if len(copies) != len(job.Spec.Disks) || len(copies) == 0 {
		return "", time.Time{}, errors.New("not every disk of the job has a copy in " + folder)
	}
	var targets []string
	for _, c := range copies {
		targets = append(targets, filepath.Join(folder, c.Name))
	}
	points, _ := vmVMPoints(targets)
	at, revert, err := rmPickPoint(copies, points)
	if err != nil {
		return "", time.Time{}, err
	}
	for i, seq := range revert {
		if seq == 0 {
			continue
		}
		if err := recheck(); err != nil {
			return "", at, err
		}
		step("Going back to the whole copy of " + uiWhen(at) + " for " + copies[i].Name)
		if _, err := vmRevertCopy(targets[i], seq, nil, nil); err != nil {
			return "", time.Time{}, fmt.Errorf("%s could not go back to the copy of %s: %w", copies[i].Name, uiWhen(at), err)
		}
	}
	if all, err = replListCopies(folder, receiver.Busy, nil); err == nil {
		copies = rmOrderCopies(job.Spec, all)
	}
	switch kind {
	case rmKindHyperV:
		return a.rmFailoverHyperV(job, s, copies, folder, receiver, at, step, recheck)
	case rmKindHere:
		return a.rmFailoverHere(row, job, s, at, step, recheck)
	}
	return "", time.Time{}, errors.New("this computer cannot fail the job over")
}

func (a *application) rmFailoverHyperV(job replJobView, s rmSettings, copies []replCopyInfo, folder string, receiver *vmReceiver, at time.Time, step func(string), recheck func() error) (string, time.Time, error) {
	r, err := rmFailoverRequest(s, job.Spec.Name, copies)
	if err != nil {
		return "", at, err
	}
	if r.Switch == "" {
		// No switch set: the only external switch, so the server is on the
		// network it needs; otherwise it starts not connected.
		if switches, err := replHyperVSwitches(); err == nil {
			external := ""
			count := 0
			for _, sw := range switches {
				if strings.EqualFold(sw.Type, "External") {
					external, count = sw.Name, count+1
				}
			}
			if count == 1 {
				r.Switch = external
			}
		}
	}
	for wait := 0; ; wait++ {
		a.mu.Lock()
		busy := a.repl.failing || a.closing
		if !busy {
			a.repl.failing = true
		}
		a.mu.Unlock()
		if !busy {
			break
		}
		if wait > 60 {
			return "", at, errors.New("another VM step kept running for 10 minutes")
		}
		time.Sleep(10 * time.Second)
	}
	defer func() { a.mu.Lock(); a.repl.failing = false; a.mu.Unlock() }()
	store := a.replFailoverStore()
	list, err := store.Load()
	if err != nil {
		return "", at, err
	}
	if err := recheck(); err != nil {
		return "", at, err
	}
	step("Making the VM " + r.Name + " from the copies and starting it")
	record, _, err := a.replStartFromCopiesLocked(r, list, store, folder, receiver)
	if err != nil {
		return "", at, err
	}
	return "the VM " + record.Name + " on this Hyper-V host", at, nil
}

func (a *application) rmFailoverHere(row replAgentRow, job replJobView, s rmSettings, at time.Time, step func(string), recheck func() error) (string, time.Time, error) {
	if err := recheck(); err != nil {
		return "", at, err
	}
	plan := a.lcBoundPlan(row.ID, job.Spec.ID)
	if plan != nil {
		// The old server is gone: the drives keep what their last pass
		// copied. Stop any pass still trying and take those as the last copy.
		a.volsync.mu.Lock()
		for _, cancel := range a.volsync.active {
			cancel()
		}
		a.volsync.mu.Unlock()
		for i := 0; i < 60; i++ {
			a.volsync.mu.Lock()
			busy := len(a.volsync.active) > 0
			a.volsync.mu.Unlock()
			if !busy {
				break
			}
			time.Sleep(2 * time.Second)
		}
		if err := recheck(); err != nil {
			return "", at, err
		}
		missing := []string{}
		for _, p := range plan.Pairs {
			if p.Dest == "" {
				continue
			}
			if p.LastPass.IsZero() && p.FinalAt.IsZero() {
				missing = append(missing, strings.ToUpper(p.Letter)+":")
				continue
			}
			a.vsSetPair(p.Letter, func(q *vsPair) {
				if q.State == "running" {
					q.State = "done"
				}
				q.FinalOK, q.Resume = true, false
			})
		}
		if len(missing) > 0 {
			return "", at, errors.New(strings.Join(missing, ", ") + " never finished a copy, so the server cannot start without them")
		}
	}
	if err := recheck(); err != nil {
		return "", at, err
	}
	if err := a.livecut.BeginFailover(row.ID, job.Spec.ID, s.Restart, time.Now()); err != nil {
		return "", at, err
	}
	step("Preparing this computer to start as the old server")
	ops := &lcWindowsOps{a: a, agent: row.ID, job: job.Spec.ID, plan: plan}
	a.livecut.Run(ops, func(line string) { a.jobLog(job.Spec.ID, "Failover of %s: %s", job.Spec.Name, line) }, time.Now)
	if v := a.livecut.View(); v != nil && v.Error != "" {
		return "", at, errors.New(v.Error)
	}
	if s.Restart {
		return "this computer (it restarts into the copy)", at, nil
	}
	return "this computer (restart it to start as the server)", at, nil
}

// handleReplMonitor serves /api/repl/monitor: GET lists every job's monitor;
// POST save sets a job's setting, failover fails a job over now (confirmed
// with the job's name), and clear watches a job again after its failover.
func (a *application) handleReplMonitor(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	if request.Method == http.MethodGet {
		rows, _ := console.Rows()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "monitors": a.rmViews(rows)})
		return
	}
	var input rmConsoleChange
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	row, job, err := a.rmJob(input.Agent, input.Job)
	if err != nil {
		writeUserError(response, http.StatusNotFound, &userMsg{Say: "That replication job is no longer listed.", Do: "Refresh Replicate servers."})
		return
	}
	store := a.rmStoreGet()
	b := a.rmBackground(row, job, time.Now())
	if input.Action != "enable" && input.Action != "stop" && input.Action != "stop-at-source" && (b.Owned || b.Expected != input.Expected || b.Record != nil && b.Record.Owner.ID != b.Expected) {
		writeUserError(response, http.StatusConflict, &userMsg{Say: "Monitoring is managed by the Target Service or has changed. Refresh both servers."})
		return
	}
	switch input.Action {
	case "enable", "stop", "stop-at-source":
		if err := a.rmDelegate(request.Context(), row, job, input); err != nil {
			writeUserError(response, http.StatusConflict, &userMsg{Say: "Monitoring needs review.", Details: err.Error()})
			return
		}
		if updated, view, err := a.rmJob(row.ID, job.Spec.ID); err == nil {
			row, job = updated, view
		}
	case "save":
		input.Settings.Agent, input.Settings.Job = row.ID, job.Spec.ID
		input.Settings.ReviewedOwner = b.Expected
		s, err := rmCheckSettings(input.Settings)
		if err != nil {
			writeUserError(response, http.StatusBadRequest, &userMsg{Say: strings.ToUpper(err.Error()[:1]) + err.Error()[1:] + "."})
			return
		}
		if err := store.SetSettings(s, time.Now()); err != nil {
			writeUserError(response, http.StatusInternalServerError, &userMsg{Say: "The setting could not be saved.", Details: err.Error()})
			return
		}
		a.vmwareLog("Failover monitor, %s: %s (every %d seconds, down after %d missed).", job.Spec.Name, rmModeText(s.Mode), s.Beat, s.Missed)
	case "failover":
		if !strings.EqualFold(strings.TrimSpace(input.Confirm), job.Spec.Name) {
			writeUserError(response, http.StatusBadRequest, &userMsg{Say: "Confirm with the job's name, " + job.Spec.Name + "."})
			return
		}
		v := a.rmViewFor(store, row, job, time.Now())
		if !v.CanFailNow {
			writeUserError(response, http.StatusConflict, &userMsg{Say: v.FailNowWhy})
			return
		}
		if err := a.rmFailover(row.ID, job.Spec.ID, input.Isolated, input.Confirmation); err != nil {
			writeUserError(response, http.StatusConflict, &userMsg{Say: strings.ToUpper(err.Error()[:1]) + err.Error()[1:] + "."})
			return
		}
		a.vmwareLog("An operator confirmed source isolation for failover of %s.", job.Spec.Name)
	case "clear":
		st := store.Status(row.ID, job.Spec.ID)
		if st.ReviewRoles && !input.RolesReviewed {
			writeUserError(response, http.StatusConflict, &userMsg{Say: "Check which server is running before clearing this failover."})
			return
		}
		if st.State == rmFailing {
			writeUserError(response, http.StatusConflict, &userMsg{Say: "The failover runs now."})
			return
		}
		store.Clear(row.ID, job.Spec.ID)
	default:
		writeUserError(response, http.StatusBadRequest, &userMsg{Say: "Choose save, failover or clear."})
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "monitor": a.rmViewFor(store, row, job, time.Now())})
}
