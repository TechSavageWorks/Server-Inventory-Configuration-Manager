//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"golang.org/x/sys/windows/svc/eventlog"
)

// The Windows service owns this loop. No UI poll, interactive account,
// mail profile, application startup or failover runner is required.
type rmWindowsService struct {
	app       *application
	ctx       context.Context
	journal   *rmJournal
	startOnce sync.Once
	done      chan struct{}
	event     func(rmNotice, string) error
}

func newRMWindowsService(ctx context.Context, app *application, dir string) *rmWindowsService {
	s := &rmWindowsService{ctx: ctx, app: app, done: make(chan struct{})}
	s.journal = openRMJournal(dir, s.notify)
	return s
}

func rmWindowsEvent(n rmNotice, text string) error {
	log, err := eventlog.Open(vmReceiverServiceName)
	if err != nil {
		return err
	}
	defer log.Close()
	switch n.Kind {
	case "unreachable":
		return log.Error(401, text)
	case "started", "stopped", "restored", "current":
		return log.Info(402, text)
	default:
		return log.Warning(403, text)
	}
}

func (s *rmWindowsService) notify(r rmServiceRecord, n rmNotice) {
	msg := fmt.Sprintf("Background monitor for job %s (%s, decision %s). %s", r.Owner.Job, n.Kind, n.ID, n.Text)
	if r.Recovery != nil && n.Kind != "overdue" {
		msg += " " + r.Recovery.Detail()
	}
	s.app.serviceLog(msg)
	if s.event != nil && s.event(n, msg) != nil {
		s.app.serviceLog("The Application event could not be written. The monitor history and receiver log contain the alert.")
	}
}

func (s *rmWindowsService) start() { s.startOnce.Do(func() { go s.run() }) }
func (s *rmWindowsService) stop() {
	// Host.Stop has already cancelled ctx. Handle a failed receiver start.
	s.startOnce.Do(func() { close(s.done) })
	<-s.done
}

func (s *rmWindowsService) run() {
	defer close(s.done)
	if s.journal.loadError == nil && s.app != nil && s.app.serviceMode && s.app.update.appDataRoot == vmReceiverServiceDataDir() {
		if dir := s.app.bootWatchDir(); replProtectFolder(dir) == nil {
			done := make(chan struct{})
			go func() { defer close(done); s.bootWatchLoop(dir) }()
			defer func() { <-done }()
		} else {
			s.app.serviceLog("The Target Service could not protect its startup checks directory. Background handoffs are unavailable.")
		}
		dir := applicationDir(s.app.update.appDataRoot)
		if replProtectFolder(dir) == nil {
			done := make(chan struct{})
			go func() { defer close(done); s.applicationLoop(dir) }()
			defer func() { <-done }()
		}
	}
	if err := s.journal.loadError; err != nil {
		s.app.serviceLog(err.Error())
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	// Bound parallel work. A slow source never queues another check for
	// itself. Workers use host cancellation and never outlive the receiver.
	finished := make(chan string, 8)
	active := map[string]bool{}
	last := map[string]time.Time{}
	for {
		if s.ctx.Err() != nil {
			for len(active) > 0 {
				delete(active, <-finished)
			}
			return
		}
		now := time.Now().UTC()
		records, _ := s.journal.snapshot()
		for _, r := range records {
			k := r.key()
			if len(active) >= cap(finished) {
				break
			}
			if !r.due(now) || active[k] || now.Sub(last[k]) < time.Duration(r.Settings.Beat)*time.Second && !last[k].After(now) {
				continue
			}
			active[k], last[k] = true, now
			go func(r rmServiceRecord) {
				defer func() { finished <- r.key() }()
				s.check(r)
			}(r)
		}
		select {
		case <-s.ctx.Done():
		case key := <-finished:
			delete(active, key)
		case <-ticker.C:
		}
	}
}

func (s *rmWindowsService) receiver() string {
	s.app.mu.Lock()
	defer s.app.mu.Unlock()
	if s.app.closing || s.app.vmReceive.receiver == nil {
		return ""
	}
	return vmNormalizeThumbprint(s.app.vmReceive.receiver.Thumbprint())
}

// A different console can know the same source under a different local
// record ID. Match by the pinned identity only. Never guess from a name.
func (s *rmWindowsService) paired(source string) (*replConsole, replAgentRecord, bool) {
	c := s.app.replConsole()
	if c != nil && rmValidPin(source) {
		for _, rec := range c.Records() {
			if vmNormalizeThumbprint(rec.Thumbprint) == source {
				return c, rec, true
			}
		}
	}
	return c, replAgentRecord{}, false
}

func (s *rmWindowsService) plan(job string) *vsPlan {
	p := s.app.vsPlanCopy()
	// Keep a conflicting plan visible so validation can reject it.
	if p != nil && p.Job == job {
		return p
	}
	return nil
}

type rmSourceAPI interface {
	Jobs(context.Context) (replAgentJobs, error)
	changeMonitorOwner(context.Context, rmOwnerChange) error
}

type rmObservation struct {
	client  rmSourceAPI
	row     replAgentRow
	view    replJobView
	plan    *vsPlan
	problem string
}

func (s *rmWindowsService) read(ctx context.Context, source, job string) rmObservation {
	c, rec, ok := s.paired(source)
	x := rmObservation{}
	if !ok {
		x.problem = "The saved source pairing is unavailable. Pair the source again."
		return x
	}
	x.row = replAgentRow{ID: rec.ID, Address: rec.Address, Thumbprint: rec.Thumbprint}
	x.plan = s.plan(job)
	client, err := c.Client(rec.ID)
	x.client, ok = client.(rmSourceAPI)
	if err != nil || !ok {
		x.problem = "The service cannot use the saved source pairing."
		return x
	}
	jobs, err := x.client.Jobs(ctx)
	if err != nil {
		return x
	}
	now := time.Now().UTC()
	x.row.Live = replAgentLive{Reachable: true, Observed: now, Checked: now, AgentTime: jobs.Time}
	for _, v := range jobs.Jobs {
		if v.Spec.ID == job {
			if v.MonitorVersion != rmProtocol {
				x.problem = "Update the source agent before continuing background monitoring."
			}
			x.view = v
			return x
		}
	}
	x.problem = "The paired source no longer reports this job. Check the current roles."
	return x
}

func (s *rmWindowsService) targetHold() string {
	if s.app.nativeTargetHeld() {
		return "The destination is reserved for native replication."
	}
	if s.app.nativeOtherWork() {
		return "The destination is changing roles. Check both servers."
	}
	return ""
}

func (s *rmWindowsService) validate(r rmServiceRecord, x rmObservation) string {
	if x.problem != "" {
		return x.problem
	}
	if r.Owner.Target != s.receiver() {
		return "The receiver identity changed. Check both roles."
	}
	if x.row.ID != r.Settings.Agent || r.DriveRevision != rmDriveRevision(x.plan) ||
		x.plan != nil && (x.plan.Agent != r.Settings.Agent || x.plan.JobUnavailable || x.plan.Native != nil) {
		return "The paired drive plan changed or is reserved. Review both servers before resuming alerts."
	}
	if !x.row.Live.Reachable {
		return ""
	}
	v := x.view
	if vmNormalizeThumbprint(v.Spec.Receiver.Thumbprint) != r.Owner.Target ||
		r.Owner.Revision != rmSourceRevision(v.Spec) || r.PlanRevision != rmPlanRevision(v, x.plan) {
		return "The source job or target plan changed. Review the plan and save monitoring again."
	}
	if why := rmTransitionBlock(v); why != "" {
		return why
	}
	if v.Spec.FilesOnly && !recoveryHasDrives(x.plan) {
		return "The paired drive plan is unavailable or reserved for native replication."
	}
	return s.targetHold()
}

// An interrupted handoff is reconciled with the durable source marker.
// Retrying the same change cannot create a second owner or a second alert.
func (s *rmWindowsService) reconcile(ctx context.Context, r rmServiceRecord, x rmObservation) rmServiceRecord {
	now := time.Now().UTC()
	wait := func(why string) rmServiceRecord { return r.observe(rmBeat{}, nil, why, now) }
	if x.problem != "" {
		return wait(x.problem)
	}
	if r.Owner.Target != s.receiver() {
		return wait("The receiver identity changed. Check the owner on both servers.")
	}
	if !x.row.Live.Reachable {
		return wait("Waiting for the paired source to confirm the monitoring change.")
	}
	current := x.view.Status.Monitor
	if current == nil || *current != r.Owner {
		if rmOwnerID(current) != r.Expected {
			return wait("A different monitor generation was reported. Refresh the source and target.")
		}
		if r.Owner.Active {
			if hold := s.validate(r, x); hold != "" {
				return wait(hold)
			}
		}
		if err := x.client.changeMonitorOwner(ctx, rmOwnerChange{Expected: r.Expected, Owner: r.Owner}); err != nil {
			return wait("The agent has not confirmed the change. The service will check again.")
		}
	}
	r.Pending, r.Expected, r.Hold = false, "", ""
	r.Status = rmStatus{Agent: r.Settings.Agent, Job: r.Owner.Job, LastCheck: now, State: rmNotWatched, Detail: "Background monitoring stopped."}
	if r.Owner.Active {
		r.Status.State, r.Status.LastBeat, r.Status.Detail = rmWatching, now, "The paired agent answers."
		r.notice(now, "started", "Background alerts started. Failover requires an operator.")
		return s.evaluate(r, x, now)
	}
	r.notice(now, "stopped", "Background monitoring stopped. Console monitoring stays off until selected.")
	return r
}

func (s *rmWindowsService) evaluate(r rmServiceRecord, x rmObservation, now time.Time) rmServiceRecord {
	if why := s.validate(r, x); why != "" {
		return r.observe(rmBeat{}, nil, why, now)
	}
	if !x.row.Live.Reachable {
		if hold := s.targetHold(); hold != "" {
			return r.observe(rmBeat{}, nil, hold, now)
		}
		// Reuse the interactive monitor's liveness and witness rules. Only
		// enrolled peers with a recent successful observation can be witnesses.
		rows := []replAgentRow{x.row}
		peers, _ := s.journal.snapshot()
		for _, p := range peers {
			if p.Owner.Source != r.Owner.Source && p.Owner.Active && !p.Pending && p.Owner.Target == r.Owner.Target {
				rows = append(rows, replAgentRow{ID: p.Settings.Agent, Live: replAgentLive{Reachable: p.Status.State == rmWatching, Checked: p.Status.LastBeat}})
			}
		}
		var job replJobView
		s.app.mu.Lock()
		receiver := s.app.vmReceive.receiver
		s.app.mu.Unlock()
		if receiver != nil {
			for _, tr := range receiver.Transfers() {
				for _, d := range r.Disks {
					if tr.State == "running" && rmTransferID(tr.Target) == d {
						job.Spec.Disks = append(job.Spec.Disks, replDiskMap{Target: tr.Target})
					}
				}
			}
		}
		beat := s.app.rmBeatFor(x.row, rows, job, r.Settings)
		return r.observe(beat, nil, "", time.Now().UTC())
	}
	sample := recoveryForJob(x.row, x.view, x.plan, now)
	hold := ""
	switch {
	case sample.ClockError:
		hold = sample.Hold
	case x.view.Status.State == replStatePaused || x.plan != nil && x.plan.Paused:
		sample.VerifiedCurrent = false
		sample.Hold = "The job is paused. Copy age continues to increase."
		sample.Summary = sample.describe()
	}
	return r.observe(rmBeat{Answered: true}, &sample, hold, now)
}

func (s *rmWindowsService) check(r rmServiceRecord) {
	if !r.watching() || s.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
	defer cancel()
	if r.Owner.Target != s.receiver() {
		r = r.observe(rmBeat{}, nil, "The receiver identity changed. Check both roles.", time.Now().UTC())
	} else {
		x := s.read(ctx, r.Owner.Source, r.Owner.Job)
		if s.ctx.Err() != nil {
			return
		}
		switch {
		case x.row.Live.Reachable && x.problem == "" && rmReleasedAfter(x.view.Status.Monitor, r, r.Owner.Source, r.Owner.Job):
			// An operator revoked the assignment while this service was
			// unavailable. A stale worker cannot reacquire it on reconnect.
			r.Owner, r.Pending, r.Expected, r.Hold = *x.view.Status.Monitor, false, "", ""
			now := time.Now().UTC()
			r.Status = rmStatus{Agent: r.Settings.Agent, Job: r.Owner.Job, LastCheck: now, State: rmNotWatched, Detail: "Background alerts were stopped at the source."}
			r.notice(now, "stopped", r.Status.Detail)
		case r.Pending:
			r = s.reconcile(ctx, r, x)
		case x.row.Live.Reachable && x.problem == "" && (x.view.Status.Monitor == nil || *x.view.Status.Monitor != r.Owner):
			r = r.observe(rmBeat{}, nil, "The source reports a different monitoring owner. Check both roles.", time.Now().UTC())
		default:
			r = s.evaluate(r, x, time.Now().UTC())
		}
	}
	if s.ctx.Err() == nil {
		if err := s.journal.commit(r); err != nil && !errors.Is(err, errRMChanged) {
			s.app.serviceLog(err.Error())
		}
	}
}

func (s *rmWindowsService) handle(w http.ResponseWriter, request *http.Request) {
	fail := func(code int, msg string) { writeJSON(w, code, map[string]any{"ok": false, "error": msg}) }
	if request.Method != http.MethodPost {
		fail(http.StatusMethodNotAllowed, "POST is required.")
		return
	}
	var req rmServiceChange
	if json.NewDecoder(http.MaxBytesReader(w, request.Body, 64<<10)).Decode(&req) != nil || req.Action != "enable" && req.Action != "stop" ||
		req.Job == "" || req.Agent == "" || !rmValidPin(req.Source) || req.Target == "" || req.Target != s.receiver() || s.ctx.Err() != nil {
		fail(http.StatusBadRequest, "Choose a job on this paired Target Service.")
		return
	}
	req.Enable = req.Action == "enable"
	if s.journal.loadError != nil {
		fail(http.StatusConflict, s.journal.loadError.Error())
		return
	}
	prev := s.journal.get(req.Source, req.Job)
	if prev.Pending || req.Expected != prev.Owner.ID && (!req.Enable || prev.Owner.Active) {
		fail(http.StatusConflict, errRMChanged.Error())
		return
	}
	if req.Enable {
		if why := s.targetHold(); why != "" {
			fail(http.StatusConflict, why)
			return
		}
		if c, _, found := s.paired(req.Source); !found && c != nil {
			if _, exists := c.Record(req.Agent); exists {
				fail(http.StatusConflict, "Another source is already paired under this ID.")
				return
			}
			writeJSON(w, http.StatusConflict, map[string]any{"needsSource": true, "error": "Pair the source with the Target Service first."})
			return
		}
	}
	ctx, cancel := context.WithTimeout(request.Context(), 12*time.Second)
	defer cancel()
	x := s.read(ctx, req.Source, req.Job)
	var next rmServiceRecord
	var err error
	if !req.Enable && !x.row.Live.Reachable && prev.Owner.Active && prev.Owner.Target == req.Target {
		// Immediately stop counting alerts. Keep ownership on hold until
		// the source is reachable and has acknowledged the release.
		next = prev
		next.Owner.ID, next.Owner.Active, next.Owner.Generation = replNewID(), false, prev.Owner.Generation+1
		next.Expected, next.Pending = prev.Owner.ID, true
	} else {
		if x.problem != "" {
			fail(http.StatusConflict, x.problem)
			return
		}
		if !x.row.Live.Reachable {
			fail(http.StatusConflict, "The service could not confirm the paired source job.")
			return
		}
		req.Agent = x.row.ID
		next, err = rmPrepareChange(prev, req, x.view, x.plan, time.Now().UTC())
		if err != nil {
			fail(http.StatusConflict, err.Error())
			return
		}
	}
	if err = s.journal.commit(next); err != nil {
		fail(http.StatusConflict, err.Error())
		return
	}
	next.Serial++
	next = s.reconcile(ctx, next, x)
	if err = s.journal.commit(next); err != nil && !errors.Is(err, errRMChanged) {
		fail(http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "record": s.journal.get(req.Source, req.Job)})
}
