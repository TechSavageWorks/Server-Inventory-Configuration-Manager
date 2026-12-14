package main

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// readiness keeps exceptions and approvals beside the other replication
// records (AGENTS rule 260).
func (a *application) readiness() *rdyStore {
	a.repl.readinessOnce.Do(func() {
		a.repl.readiness = &rdyStore{path: filepath.Join(a.update.appDataRoot, "Replication", "readiness.json")}
	})
	return a.repl.readiness
}

// Consult the separate active lists even when the job is offline. A crash
// between saving a clone and writing the verification journal must never
// turn missing history into confirmation that cleanup succeeded.
func (a *application) rdyActiveTests(agent, job string) (runs []replTargetTest, unavailable bool) {
	if tests, err := a.replTargetTestStore().Load(); err == nil {
		for _, t := range tests {
			if t.Job == job && t.Agent == "" {
				// Older records with no agent cannot safely identify one of
				// several sources with the same job ID.
				unavailable = true
			} else if t.Job == job && t.Agent == agent {
				runs = append(runs, t)
			}
		}
	} else {
		unavailable = true
	}
	if files, err := a.replFailoverStore().Load(); err == nil {
		for _, f := range files {
			if t := f.Verification; f.Mode == "test" && t != nil && t.Agent == agent && t.Job == job {
				runs = append(runs, *t)
			}
		}
	} else {
		unavailable = true
	}
	return runs, unavailable
}

// rdyInputFor gathers what this console knows of one job. It reads only
// saved records and never mutates the live target plan.
func (a *application) rdyInputFor(agent string, view replJobView, reachable bool, checked, now time.Time) rdyInput {
	in := a.recoveryInput(agent, view, reachable, checked, now)
	if entry := a.jobDNS().Get(agent, view.Spec.ID); entry != nil {
		if entry.Settings.Enabled {
			settings := entry.Settings
			in.DNS = &settings
		}
		if entry.Plan != nil {
			plan := *entry.Plan
			in.NetPlan = &plan
		}
	}
	in.Tests, in.TestError = a.rdyActiveTests(agent, view.Spec.ID)
	var vErr error
	in.Verification, vErr = a.readiness().verification(agent, view.Spec.ID)
	in.VerificationError = vErr != nil
	in.Exceptions, in.Approval = a.readiness().For(agent, view.Spec.ID, now)
	return in
}

// rdyForRows evaluates every job the console sees, keyed agent/job, for the
// state the page polls.
func (a *application) rdyForRows(rows []replAgentRow) map[string]rdyResult {
	out := map[string]rdyResult{}
	now := time.Now().UTC()
	for _, row := range rows {
		for _, job := range row.Live.Jobs {
			in := a.rdyInputFor(row.ID, job, row.Live.Reachable, row.Live.Checked, now)
			if job.Status.Startup != nil && row.Live.Reachable {
				a.vrImportStartup(&in)
			}
			out[row.ID+"/"+job.Spec.ID] = rdyEvaluate(in)
		}
	}
	return out
}

// rdyGateCutover evaluates the job the agent just reported (so its
// evidence is current) and refuses a blocked cutover, or one confirmed on
// settings that changed since they were reviewed. A cutover that already
// started (a resume) is not gated again.
func (a *application) rdyGateCutover(agent string, job replJobView, action, reviewed string) error {
	store := a.rvStoreGet()
	if err := store.health(); err != nil {
		return err
	}
	if _, managed := store.accessFor(agent, job.Spec.ID); managed && action != "cutover" {
		return errors.New("open the isolated job and use Cut over now so both adapters can be checked")
	}
	if job.Spec.ReturnID != "" {
		r, ok := a.rvStoreGet().Get(job.Spec.ReturnID)
		if !ok || !r.rvCanCutover(agent, job, action) {
			return errors.New("open Protect in reverse on the forward job. Confirm isolation and drain writes before cutting over this approved reverse job")
		}
	}
	if job.Status.State == replStateCutover {
		return nil
	}
	now := time.Now().UTC()
	res := rdyEvaluate(a.rdyInputFor(agent, job, true, now, now))
	if err := rdyGate(res, reviewed); err != nil {
		a.replLog("Cutover of " + job.Spec.Name + " refused by its readiness: " + err.Error())
		return err
	}
	if err := a.readiness().Approve(res, action, now, a.rdyForecastFor(agent, job, now)...); err != nil {
		a.replLog("The cutover approval of " + job.Spec.Name + " could not be recorded: " + err.Error())
	}
	return nil
}

// rdyForecastFor is the cutover estimate the approval freezes, from the
// migration history; none when the history has no record of the job.
func (a *application) rdyForecastFor(agent string, job replJobView, now time.Time) []rdyForecast {
	store := mhStoreForDir(a.historyDataRoot())
	m, ok := store.Find("", agent, job.Spec.ID, "", "", "")
	if !ok {
		return nil
	}
	est := ceEstimateMigration(*m, mhLoadEstimateContext(a.historyDataRoot(), *m), ceOptions{}, now)
	if est.TotalSeconds <= 0 {
		return nil
	}
	return []rdyForecast{{Seconds: est.TotalSeconds, MinSeconds: est.MinSeconds, MaxSeconds: est.MaxSeconds, Confidence: est.Confidence}}
}

// replCloseout writes the job's technical record and client summary from
// the migration history and readiness records (rule 266). It reads no
// agent, so it works after the job is gone from the agent.
func (a *application) replCloseout(agent, job string) (string, string, error) {
	store := mhStoreForDir(a.historyDataRoot())
	m, ok := store.Find("", agent, job, "", "", "")
	if !ok {
		return "", "", errors.New("this console has no migration history for that job")
	}
	ex, ap := a.readiness().History(agent, job)
	now := time.Now().UTC()
	record, recordErr := a.readiness().verification(agent, job)
	input := coInput{Migration: *m, Approvals: ap, Exceptions: ex, Now: now, Verification: record, VerificationError: recordErr != nil}
	input.ActiveTests, input.TestError = a.rdyActiveTests(agent, job)
	// Never open a new console or place a network call to export a job.
	// If a live row exists, changes in the plan invalidate older decisions.
	a.mu.Lock()
	cached := a.repl.console
	a.mu.Unlock()
	if cached != nil {
		rows, _ := cached.Rows()
		for _, row := range rows {
			if row.ID != agent || !row.Live.Reachable {
				continue
			}
			for _, j := range row.Live.Jobs {
				if j.Spec.ID != job {
					continue
				}
				in := a.rdyInputFor(agent, j, true, row.Live.Checked, now)
				in.Verification = record
				scope := vrScopeFor(in)
				input.CurrentScope = &scope
			}
		}
	}
	r := coBuild(input)
	folder := filepath.Join(a.vmwareOutputRoot(), "Closeout-Reports", vmLogFileName(r.Name))
	var trialErr error
	r.Trials, trialErr = a.readiness().trials(agent, job)
	r.TrialsUnavailable = trialErr != nil
	return coWrite(folder, r, appVersion)
}

// handleReplReadiness reads one job's readiness from its agent now, and
// records or withdraws exceptions for advisory checks.
func (a *application) handleReplReadiness(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Agent        string    `json:"agent"`
		ID           string    `json:"id"`
		Action       string    `json:"action"` // get, except, unexcept, closeout
		Check        string    `json:"check"`
		Owner        string    `json:"owner"`
		Reason       string    `json:"reason"`
		Days         int       `json:"days"`
		Verification vrRequest `json:"verification"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	if strings.TrimSpace(input.Action) == "closeout" {
		tech, client, err := a.replCloseout(input.Agent, input.ID)
		if err != nil {
			a.replFail(response, http.StatusBadRequest, "The closeout reports were not written: "+err.Error()+".")
			return
		}
		a.replLog("Closeout reports written for job " + input.ID + ".")
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "record": tech, "summary": client})
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	if input.Action == "trends" {
		rows, _ := console.Rows()
		a.decorateRecovery(rows, nil, time.Now().UTC())
		for _, row := range rows {
			if row.ID != input.Agent {
				continue
			}
			for _, j := range row.Live.Jobs {
				if j.Spec.ID != input.ID {
					continue
				}
				in := a.rdyInputFor(row.ID, j, row.Live.Reachable, row.Live.Checked, time.Now().UTC())
				result := a.readiness().trendRead(in)
				var cut *mhCutoverRun
				if m, ok := mhStoreForDir(a.historyDataRoot()).Find("", row.ID, j.Spec.ID, "", "", ""); ok {
					cut = coLastCutover(*m)
				}
				result.Access = trendAccessResult(in.Verification, rdyRevision(in), j.Status.CutoverAt, in.Now, cut)
				if in.VerificationError {
					result.Access = trendAccess{Detail: "The application verification record could not be read."}
				}
				writeJSON(response, http.StatusOK, map[string]any{"ok": true, "trends": result})
				return
			}
		}
		a.replFail(response, http.StatusBadRequest, "No saved readings were found for that job.")
		return
	}
	client, err := console.Client(input.Agent)
	if err != nil {
		a.replFail(response, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	jobs, err := client.Jobs(ctx)
	if err != nil {
		a.replFail(response, http.StatusBadGateway, "The source agent did not answer, so its readiness could not be checked now: "+err.Error())
		return
	}
	var view *replJobView
	for i := range jobs.Jobs {
		if jobs.Jobs[i].Spec.ID == input.ID {
			view = &jobs.Jobs[i]
		}
	}
	if view == nil {
		a.replFail(response, http.StatusBadRequest, "That job no longer exists.")
		return
	}
	now := time.Now().UTC()
	in := a.rdyInputFor(input.Agent, *view, true, now, now)
	res := rdyEvaluate(in)
	if input.Action == "verification" {
		a.vrHandle(response, request, console, client, in, input.Verification)
		return
	}
	switch strings.TrimSpace(input.Action) {
	case "", "get":
	case "except":
		if _, err := a.readiness().AddException(res, input.Check, input.Owner, input.Reason, input.Days, now); err != nil {
			a.replFail(response, http.StatusBadRequest, "The exception was not saved: "+err.Error()+".")
			return
		}
		a.replLog("Readiness exception recorded for " + view.Spec.Name + " (" + input.Check + ") by " + strings.TrimSpace(input.Owner) + ".")
		res = rdyEvaluate(a.rdyInputFor(input.Agent, *view, true, now, now))
	case "unexcept":
		if err := a.readiness().RemoveException(input.Agent, input.ID, input.Check); err != nil {
			a.replFail(response, http.StatusInternalServerError, "The exception was not removed: "+err.Error()+".")
			return
		}
		res = rdyEvaluate(a.rdyInputFor(input.Agent, *view, true, now, now))
	default:
		a.replFail(response, http.StatusBadRequest, "Unknown action.")
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "readiness": res})
}

// Only the normal console poll writes readings. Opening a chart is read-only.
func (a *application) trendPoll(console *replConsole, previous map[string]trendSample) map[string]trendSample {
	current := map[string]trendSample{}
	rows, _ := console.Rows()
	now := time.Now().UTC()
	a.decorateRecovery(rows, nil, now)
	for _, r := range rows {
		for _, j := range r.Live.Jobs {
			key := r.ID + "|" + j.Spec.ID
			in := a.recoveryInput(r.ID, j, r.Live.Reachable, r.Live.Checked, now)
			sample, files := trendObservation(in)
			last := previous[key]
			if !trendDue(last, sample) {
				current[key] = last
				continue
			}
			if err := a.readiness().trendWrite(in, sample, files); err != nil {
				// Avoid repeatedly logging the same storage problem for every poll.
				if last.State != "recording unavailable" {
					a.replLog("Recovery readings could not be saved for " + j.Spec.Name + ". Check the console's data folder.")
				}
				sample.State = "recording unavailable"
			}
			current[key] = sample
		}
	}
	return current
}
