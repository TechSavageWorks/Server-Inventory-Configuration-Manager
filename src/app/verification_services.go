package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// A startup plan is a separate decision from stopping services on the
// source. Only a successfully transferred, actual stop list can authorize
// starts. A check-only plan and a rehearsal never request a start.
type vrStartupPlan struct {
	Mode    string    `json:"mode"`
	Timeout int       `json:"timeout"`
	Scope   string    `json:"scope"`
	Names   []string  `json:"names"`
	Skipped []string  `json:"skipped,omitempty"`
	Saved   time.Time `json:"saved"`
}

type vrServiceOutcome struct {
	Name   string    `json:"name"`
	Status string    `json:"status"`
	Detail string    `json:"detail"`
	At     time.Time `json:"at"`
}

type vrStartupRun struct {
	ID       string             `json:"id"`
	Job      string             `json:"job"`
	Cutover  time.Time          `json:"cutover"`
	Plan     vrStartupPlan      `json:"plan"`
	Started  time.Time          `json:"started"`
	Ended    time.Time          `json:"ended,omitempty"`
	State    string             `json:"state"`
	Outcomes []vrServiceOutcome `json:"outcomes,omitempty"`
}

// This is minted only by the agent that read the complete source stop
// record from jobs.json and the corresponding moved-server marker.
type vrStopReceipt struct {
	Mark  time.Time `json:"mark"`
	Names []string  `json:"names"` // actual source stop order
}

func vrLiveJob(in rdyInput) bool {
	return in.View.Spec.FilesOnly || in.View.Status.StopReceipt != nil || (in.Plan != nil && in.Plan.Agent == in.Agent && in.Plan.Job == in.View.Spec.ID && len(in.Plan.Pairs) > 0)
}

func vrStartupScope(spec replJobSpec) string {
	// The live coordinator changes the shutdown flag as part of takeover.
	// Do not conflate that with a change in the selected services.
	names := append([]string(nil), spec.StopServices...)
	for i, n := range names {
		names[i] = strings.ToLower(strings.TrimSpace(n))
	}
	sort.Strings(names)
	return vrHash([]any{spec.ID, spec.FilesOnly, spec.Disks, strings.ToLower(spec.Receiver.Address), strings.ToLower(spec.Receiver.Thumbprint), names})
}

func vrStartupOptions(mode string, timeout int) error {
	if mode != "verify" && mode != "start" {
		return errors.New("choose verify only or start and verify")
	}
	if timeout < 5 || timeout > 180 {
		return errors.New("choose a per-service timeout from 5 to 180 seconds")
	}
	return nil
}

func vrServiceOrder(stops, selected []string) (names, skipped []string) {
	got := map[string]bool{}
	for i := len(stops) - 1; i >= 0; i-- {
		names = append(names, stops[i])
		got[strings.ToLower(stops[i])] = true
	}
	for _, n := range selected {
		if !got[strings.ToLower(n)] {
			skipped = append(skipped, n)
		}
	}
	return
}

func vrBuildStartup(spec replJobSpec, rows []replServiceInfo, mode string, seconds int, now time.Time) (*vrStartupPlan, error) {
	if len(spec.StopServices) == 0 {
		return nil, errors.New("choose services to stop on a live Windows job first")
	}
	if err := vrStartupOptions(mode, seconds); err != nil {
		return nil, err
	}
	stops, err := replServicePlan(rows, spec.StopServices, false)
	if err != nil {
		return nil, err
	}
	if len(stops) > 50 {
		return nil, errors.New("review the service dependencies. A plan can cover up to 50 affected services")
	}
	names, skipped := vrServiceOrder(stops, spec.StopServices)
	if len(names) == 0 {
		// Preserve the explicit exclusions, but never retain authority to
		// start a service when the pre-move inventory found none running.
		mode = "verify"
	}
	if err := checkCutoverServices(append([]string(nil), names...)); err != nil {
		return nil, err
	}
	return &vrStartupPlan{Scope: vrStartupScope(spec), Names: names, Skipped: skipped, Mode: mode, Timeout: seconds, Saved: now.UTC()}, nil
}

func (p vrStartupPlan) matches(j replJobView) error {
	st := j.Status
	if p.Scope != vrStartupScope(j.Spec) || st.State != replStateCutDone || rdyZero(st.CutoverAt) || st.StopReceipt == nil ||
		rdyZero(st.StopReceipt.Mark) || rdyZero(p.Saved) || p.Saved.After(st.CutoverAt) || st.Rehearsing || st.RestoringServices || st.Native != nil || st.LeavingMoved {
		return errors.New("this job has no matching pre-move plan and confirmed list of services stopped for this cutover")
	}
	if err := vrStartupOptions(p.Mode, p.Timeout); err != nil {
		return err
	}
	names, skipped := vrServiceOrder(st.StopReceipt.Names, j.Spec.StopServices)
	if len(names) == 0 && (len(skipped) == 0 || p.Mode != "verify") || len(names) != len(p.Names) || len(skipped) != len(p.Skipped) || checkCutoverServices(names) != nil {
		return errors.New("no matching services were stopped. Review the actual service list before starting anything")
	}
	for i, n := range names {
		if !strings.EqualFold(n, p.Names[i]) {
			return errors.New("the affected services or dependency order changed during cutover. Verify them individually")
		}
	}
	for i, n := range skipped {
		if !strings.EqualFold(n, p.Skipped[i]) {
			return errors.New("the set of previously stopped services changed. Check the moved server")
		}
	}
	return nil
}

type vrStartRequest struct {
	ID     string        `json:"id"`
	Plan   vrStartupPlan `json:"plan"`
	Review string        `json:"review"`
}

func vrStartupReview(j replJobView, p vrStartupPlan) string {
	last := ""
	if j.Status.Startup != nil {
		last = j.Status.Startup.ID
	}
	return vrHash([]any{j.Spec.ID, vrStartupScope(j.Spec), j.Status.CutoverAt, j.Status.StopReceipt, p, last})
}

type vrStartClient interface {
	runDestination(context.Context, vrStartRequest) (vrStartupRun, error)
}

func (c *replAgentClient) runDestination(ctx context.Context, q vrStartRequest) (vrStartupRun, error) {
	var run vrStartupRun
	err := c.call(ctx, http.MethodPost, "verify-moved-services", nil, q, &run)
	return run, err
}

type vrStartProvider interface {
	checkDestinationService(name string, start bool, timeout time.Duration) (string, string)
}

func (a *replAgent) runDestination(q vrStartRequest) (vrStartupRun, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var empty vrStartupRun
	j := a.jobs[q.ID]
	p, ok := a.platform.(vrStartProvider)
	if !ok || j == nil || a.stopping || !a.moved[q.ID] || j.running || j.pending != nil || j.cutover || j.recovering || j.restartServices || a.rehearsingLocked() || a.nativeHeldLocked() {
		return empty, errors.New("only the idle moved Windows server can verify or start destination services")
	}
	view := a.viewLocked(j, a.now())
	if err := q.Plan.matches(view); err != nil {
		return empty, err
	}
	if vrStartupReview(view, q.Plan) != q.Review {
		return empty, errors.New("review the current moved server and plan again")
	}
	for _, other := range a.jobs {
		if other != j && (other.recovering || other.restartServices || other.cutover || other.status.State == replStateCutover || other.spec.CutoverAt != nil) {
			return empty, errors.New("another job on this computer has a cutover or service recovery pending")
		}
	}
	if !a.vrHasMarkLocked(j) {
		return empty, errors.New("the moved server marker changed. Check the active Windows installation")
	}
	run := vrStartupRun{ID: replNewID(), Job: q.ID, Cutover: view.Status.CutoverAt, Plan: q.Plan, Started: a.now().UTC(), State: "running"}
	prior := j.status.Startup
	initial := run
	j.recovering, j.status.Startup = true, &initial
	if err := a.saveLocked(); err != nil {
		j.recovering, j.status.Startup = false, prior
		return empty, err
	}
	a.logLocked(j, "Started the reviewed service %s on the moved server.", map[bool]string{true: "starts", false: "checks"}[q.Plan.Mode == "start"])
	a.wg.Add(1)
	go a.verifyDestination(j, p, run)
	return initial, nil
}

// Caller holds a.mu. Revalidate the marker before each operation.
func (a *replAgent) vrHasMarkLocked(j *replJob) bool {
	mark, at := replMovedServerJobs(a.dir)
	return !a.stopping && a.moved[j.spec.ID] && mark[j.spec.ID] && j.status.StopReceipt != nil && at.Equal(j.status.StopReceipt.Mark) && !j.status.LeavingMoved && j.status.State == replStateCutDone
}

// Each publication replaces the pointer and the result slice. Jobs readers
// can retain a previous snapshot safely. Never replay an interrupted start.
func (a *replAgent) verifyDestination(j *replJob, p vrStartProvider, run vrStartupRun) {
	defer a.wg.Done()
	publish := func() error {
		a.mu.Lock()
		defer a.mu.Unlock()
		snap := run
		snap.Outcomes = append([]vrServiceOutcome(nil), run.Outcomes...)
		j.status.Startup = &snap
		err := a.saveLocked()
		if err != nil {
			a.logLocked(j, "The service results on the moved server could not be saved. Check the services by hand.")
		}
		return err
	}
	defer func() {
		if recover() != nil || run.State == "running" {
			run.State = "interrupted"
		}
		run.Ended = a.now().UTC()
		publish()
		a.mu.Lock()
		j.recovering = false
		a.logLocked(j, "The service plan on the moved server %s.", map[string]string{rdyPass: "finished and every service passed", rdyFail: "finished; at least one service failed or could not be confirmed", "interrupted": "was interrupted; check the services by hand"}[run.State])
		a.mu.Unlock()
	}()
	failed := false
	for _, name := range run.Plan.Names {
		a.mu.Lock()
		owned := a.vrHasMarkLocked(j)
		a.mu.Unlock()
		var status, detail string
		switch {
		case !owned:
			status, detail = rdyUnknown, "This server no longer carries the mark of the moved copy, so the service was not checked."
		case failed && run.Plan.Mode == "start":
			status, detail = rdyUnknown, "An earlier service failed. No further starts were requested."
		default:
			status, detail = p.checkDestinationService(name, run.Plan.Mode == "start", time.Duration(run.Plan.Timeout)*time.Second)
		}
		if status != rdyPass {
			failed = true
		}
		run.Outcomes = append(run.Outcomes, vrServiceOutcome{Name: name, Status: status, Detail: detail, At: a.now().UTC()})
		if publish() != nil {
			return
		}
	}
	for _, name := range run.Plan.Skipped {
		run.Outcomes = append(run.Outcomes, vrServiceOutcome{Name: name, Status: rdyNA, Detail: "Someone had stopped it on the source before the cutover. Its startup type was put back first, so Windows starts it here when it starts automatically; the after-cutover checks show whether it runs.", At: a.now().UTC()})
	}
	run.State = rdyPass
	if failed {
		run.State = rdyFail
	}
}

func vrRememberStartup(v *vrRecord, run vrStartupRun) error {
	if v.Job != run.Job || run.ID == "" {
		return fmt.Errorf("the destination evidence belongs to another job")
	}
	for i, r := range v.ServiceRuns {
		if r.ID == run.ID {
			if r.State == "running" {
				v.ServiceRuns[i] = run
			}
			return nil
		}
	}
	v.ServiceRuns = append(v.ServiceRuns, run)
	return nil
}
