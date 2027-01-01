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
	in.Tests = append(in.Tests, vrRemoteRunning(in.Verification)...)
	in.Exceptions, in.Approval = a.readiness().For(agent, view.Spec.ID, now)
	a.rdySwapInput(&in)
	in.Roles = a.lrInputFor(agent, view)
	in.Ahead = a.ahInputFor(agent, view, in)
	return in
}

// rdySwapInput adds the Windows swap check (rule 292) of the computer that
// holds the job's files-method stage: a paired target's from its last
// report, this computer's from its own record (a stale one is checked again
// in the background).
func (a *application) rdySwapInput(in *rdyInput) {
	if !vsFilesSystem(in.Plan) {
		return
	}
	if !rdyZero(in.TargetChecked) {
		if row, ok := a.recoveryTarget(in.View); ok && row.Live.Info != nil {
			in.SwapRemote = true
			for _, c := range row.Live.Info.Capabilities {
				if c == "swap-precheck" {
					in.SwapSupported = true
				}
			}
			in.SwapCheck = row.Live.Info.SwapCheck
		}
		return
	}
	in.SwapSupported = true
	a.sfCheckKick()
	in.SwapCheck = a.sfCheckLoad()
}

// rdySwapRun checks the job's target for the Windows swap again (with the
// VirtIO drivers downloaded first when drivers is set), on this computer or
// through the paired target's service. wait blocks until it is done.
func (a *application) rdySwapRun(agent string, view replJobView, drivers, wait bool) error {
	now := time.Now().UTC()
	in := a.recoveryInput(agent, view, true, now, now)
	if !vsFilesSystem(in.Plan) {
		return errors.New("this job does not swap Windows files in at the restart")
	}
	limit := 2 * time.Hour
	if wait && !drivers {
		limit = 10 * time.Minute
	}
	run := func() {}
	if !rdyZero(in.TargetChecked) {
		row, ok := a.recoveryTarget(view)
		if !ok {
			return errors.New("the paired target is not listed")
		}
		var client replTargetAPI
		local := false
		a.mu.Lock()
		localRow := a.repl.localTarget
		a.mu.Unlock()
		if localRow.Thumbprint != "" && localRow.Thumbprint == row.Thumbprint {
			c, found := a.localTargetServiceClient()
			if !found {
				return errors.New("the target service on this computer is not running")
			}
			client, local = c, true
		} else if targets := a.replTargets(); targets != nil {
			c, err := targets.Client(row.ID)
			if err != nil {
				return err
			}
			client = c
		} else {
			return errors.New("the paired target is not listed")
		}
		body := []byte(`{"drivers":false}`)
		if drivers {
			body = []byte(`{"drivers":true}`)
		}
		run = func() {
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			if status, _, raw, err := client.Proxy(ctx, http.MethodPost, "swapcheck", "", body); err != nil || status != http.StatusOK {
				a.replLog("The target's Windows swap check did not answer: " + strings.TrimSpace(errText(err)+" "+string(raw)))
			}
			if local {
				a.refreshLocalTarget(ctx)
			} else if targets := a.replTargets(); targets != nil {
				targets.RefreshOne(ctx, row.ID)
			}
		}
	} else {
		run = func() {
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			if _, err := a.sfCheckNow(ctx, drivers); err != nil {
				a.replLog("Windows swap check: " + err.Error())
			}
		}
	}
	if wait {
		run()
	} else {
		go run()
	}
	return nil
}

// rdyReread reads again what a blocked readiness rests on (rule 292): the
// paired target's report and the Windows swap check, so a stale snapshot
// heals itself instead of refusing the cutover.
func (a *application) rdyReread(agent string, view replJobView, res rdyResult) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	if row, ok := a.recoveryTarget(view); ok {
		a.mu.Lock()
		localRow := a.repl.localTarget
		a.mu.Unlock()
		if localRow.Thumbprint != "" && localRow.Thumbprint == row.Thumbprint {
			a.refreshLocalTarget(ctx)
		} else if targets := a.replTargets(); targets != nil && row.ID != "" {
			targets.RefreshOne(ctx, row.ID)
		}
	}
	cancel()
	for _, c := range res.Checks {
		if c.ID == "swap" && c.Status != rdyPass && c.Status != rdyNA {
			_ = a.rdySwapRun(agent, view, false, true)
			break
		}
	}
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
			res := rdyEvaluate(in)
			a.readiness().remember(res.Revision, rdyRevisionParts(in))
			out[row.ID+"/"+job.Spec.ID] = res
		}
	}
	return out
}

// rdyGateCutover evaluates the job the agent just reported (so its
// evidence is current) and refuses a blocked cutover, or one confirmed on
// settings that changed since they were reviewed. A cutover that already
// started (a resume) is not gated again.
func (a *application) rdyGateCutover(agent string, job replJobView, action, reviewed string, chosen *rdyChosen) error {
	if err := a.rvStoreGet().accessCutover(agent, job.Spec, action); err != nil {
		return err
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
	in := a.rdyInputFor(agent, job, true, now, now)
	res := rdyEvaluate(in)
	if reviewed != "" && reviewed != res.Revision && rdyOnlyChosen(a.readiness().partsOf(reviewed), rdyRevisionParts(in), in.Plan, chosen) {
		reviewed = res.Revision
	}
	if err := rdyGate(res, reviewed); err != nil {
		// Read again what may be stale before refusing (rule 292), and say
		// what changed when the page showed other settings.
		if res.Decision == rdyBlocked && rdyRereadWorth(res) {
			a.replLog("Cutover of " + job.Spec.Name + ": reading its readiness again before deciding.")
			a.rdyReread(agent, job, res)
			now = time.Now().UTC()
			in = a.rdyInputFor(agent, job, true, now, now)
			res = rdyEvaluate(in)
			err = rdyGate(res, reviewed)
		}
		parts := rdyRevisionParts(in)
		a.readiness().remember(res.Revision, parts)
		if err != nil {
			var changed []string
			if reviewed != "" && reviewed != res.Revision {
				changed = rdyChanged(a.readiness().partsOf(reviewed), parts)
			}
			refusal := rdyRefusal(err, res, reviewed, changed)
			a.replLog("Cutover of " + job.Spec.Name + " refused by its readiness: " + refusal.Error())
			return refusal
		}
		a.replLog("Cutover of " + job.Spec.Name + ": its readiness passed when read again.")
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
	if est.TotalSeconds <= 0 || est.Insufficient {
		// Never freeze a figure the estimate itself calls incomplete (rule 290).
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
		Address      string    `json:"address"`
		Drive        string    `json:"drive"`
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
	case "swapcheck", "swapdrivers":
		// The Windows swap check's fix button (rule 292): runs in the
		// background; the page sees the result on its next read.
		if err := a.rdySwapRun(input.Agent, *view, input.Action == "swapdrivers", false); err != nil {
			a.replFail(response, http.StatusBadRequest, "The Windows swap was not checked: "+err.Error()+".")
			return
		}
		a.replLog("Windows swap check started for " + view.Spec.Name + ".")
	case "ahead", "secsweep", "refreshpass":
		// Rule 306: Check before cutover runs every check made ahead that
		// is due or older than an hour (permissions older than 12 hours),
		// one at a time in the background; Run it now and Run a refresh
		// pass now are the same press. They run where the drive plan is.
		if !volSyncPlanMatchesJob(a.vsPlanCopy(), input.Agent, view.Spec.ID) {
			a.replFail(response, http.StatusConflict, "The drive copies of "+view.Spec.Name+" are made on the target server, so these checks run there. Open the application on the target server and choose Check before cutover in this job's readiness.")
			return
		}
		if a.ahCutoverHere(view.Spec.ID) {
			a.replFail(response, http.StatusConflict, "A cutover of "+view.Spec.Name+" runs or stopped part way, so nothing more is checked ahead of it. Continue the cutover or roll it back first.")
			return
		}
		if input.Action == "refreshpass" {
			a.ahStore().Update(input.Agent, view.Spec.ID, func(j *ahJob) {
				r := j.Runs[ahKindJournal]
				r.Started = time.Time{}
				j.Runs[ahKindJournal] = r
			})
		}
		a.ahPress(input.Agent, view.Spec.ID)
		a.replLog("Checks ahead of the cutover started for " + view.Spec.Name + ".")
		res = rdyEvaluate(a.rdyInputFor(input.Agent, *view, true, now, now))
	case "journalon":
		// Rule 402: only this press turns a drive's change journal on. The
		// old server's agent does it, so it works from any console.
		drive := strings.ToUpper(strings.TrimSpace(input.Drive))
		if !replSnapDrive.MatchString(drive) {
			a.replFail(response, http.StatusBadRequest, "Choose the drive whose change journal is turned on.")
			return
		}
		agent, ok := client.(interface {
			turnOnJournal(context.Context, string) error
		})
		if !ok {
			a.replFail(response, http.StatusConflict, "The change journal of "+drive+": cannot be turned on through this connection to the old server.")
			return
		}
		if err := agent.turnOnJournal(ctx, drive); err != nil {
			a.replFail(response, http.StatusBadGateway, "The change journal of "+drive+": was not turned on: "+strings.TrimSuffix(err.Error(), ".")+".")
			return
		}
		a.replLog("Turned on the change journal of " + drive + ": on the old server of " + view.Spec.Name + ".")
		a.jobLog(view.Spec.ID, "The change journal of %s: was turned on with the button. The next copy of %s: records its position.", drive, drive)
		if volSyncPlanMatchesJob(a.vsPlanCopy(), input.Agent, view.Spec.ID) {
			a.vsSetPair(drive, func(q *vsPair) { q.NoJournal = "" })
			if !a.ahCutoverHere(view.Spec.ID) {
				// The pass that records the journal's first position.
				a.ahStore().Update(input.Agent, view.Spec.ID, func(j *ahJob) {
					r := j.Runs[ahKindJournal]
					r.Started = time.Time{}
					j.Runs[ahKindJournal] = r
				})
				a.ahPress(input.Agent, view.Spec.ID)
			}
		}
		res = rdyEvaluate(a.rdyInputFor(input.Agent, *view, true, now, now))
	case "journalgrow":
		// Rule 425: only this press changes the size of a drive's journal.
		drive := strings.ToUpper(strings.TrimSpace(input.Drive))
		if !replSnapDrive.MatchString(drive) {
			a.replFail(response, http.StatusBadRequest, "Choose the drive whose change journal is made larger.")
			return
		}
		want := journalShortWant(view.Status, in.Plan, drive)
		if want == 0 {
			a.replFail(response, http.StatusConflict, "The change journal of "+drive+": does not need to be larger now.")
			return
		}
		agent, ok := client.(interface {
			growJournal(context.Context, string, int64) (int64, error)
		})
		if !ok {
			a.replFail(response, http.StatusConflict, "The change journal of "+drive+": cannot be made larger through this connection to the old server.")
			return
		}
		size, err := agent.growJournal(ctx, drive, want)
		if err != nil {
			a.replFail(response, http.StatusBadGateway, "The change journal of "+drive+": was not made larger: "+strings.TrimSuffix(err.Error(), ".")+".")
			return
		}
		a.replLog("Made the change journal of " + drive + ": on the old server of " + view.Spec.Name + " larger (" + journalSizeText(size) + ").")
		a.jobLog(view.Spec.ID, "The change journal of %s: was made larger with the button and now holds up to %s.", drive, journalSizeText(size))
		if volSyncPlanMatchesJob(a.vsPlanCopy(), input.Agent, view.Spec.ID) {
			a.vsSetPair(drive, func(q *vsPair) { q.JournalShort = 0 })
		}
		res = rdyEvaluate(a.rdyInputFor(input.Agent, *view, true, now, now))
	case "bmc":
		if err := a.ahRecordBMC(input.Agent, input.Address); err != nil {
			a.replFail(response, http.StatusBadRequest, "The controller was not recorded: "+err.Error()+".")
			return
		}
		a.replLog("Recorded the controller " + strings.TrimSpace(input.Address) + " of " + view.Spec.Name + "'s old server for Force power off.")
		res = rdyEvaluate(a.rdyInputFor(input.Agent, *view, true, now, now))
	case "rolecheck":
		// Read the server's roles again (rule 298), in the background.
		a.lrKick(input.Agent, view.Spec.ID, true)
		a.replLog("Server role check started for " + view.Spec.Name + ".")
	case "dcpartnerstart":
		// Rule 359: start SYSVOL replication on the other DCs that have it
		// stopped, then read the roles (and the partners) again.
		facts := a.lrStore().Get(input.Agent, view.Spec.ID).Facts
		if facts == nil || facts.DC == nil {
			a.replFail(response, http.StatusConflict, "The server's roles have not been read yet. Choose Check again first.")
			return
		}
		// Its own time limit: a remote service manager can take 20 seconds
		// or more to answer (lab: the start landed after this request's 20).
		sctx, scancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer scancel()
		started, failed := dcStartPartners(sctx, facts)
		if len(started) > 0 {
			a.replLog("Started " + dcServiceTitle(dcPartnerService(facts.DC)) + " on " + strings.Join(started, ", ") + " for the cutover of " + view.Spec.Name + ".")
		}
		if len(failed) > 0 {
			a.replFail(response, http.StatusBadGateway, dcServiceTitle(dcPartnerService(facts.DC))+" was not started on "+strings.Join(failed, ", ")+". Start it there by hand (services.msc), then choose Check again.")
			return
		}
		if _, err := a.lrReadNow(sctx, client, input.Agent, view.Spec.ID); err != nil {
			a.replLog("Server roles of " + view.Spec.Name + " could not be read again: " + err.Error())
		}
		res = rdyEvaluate(a.rdyInputFor(input.Agent, *view, true, now, now))
	case "dcsysvolon", "dcsysvoloff":
		// Rule 302: the only-DC SYSVOL step's choice, kept per job.
		off := input.Action == "dcsysvoloff"
		a.lrStore().Update(input.Agent, view.Spec.ID, func(e *lrEntry) { e.SysvolAuthOff = off })
		a.replLog("Make SYSVOL authoritative on the moved server (only DC) turned " + map[bool]string{true: "off", false: "on"}[off] + " for " + view.Spec.Name + ".")
		res = rdyEvaluate(a.rdyInputFor(input.Agent, *view, true, now, now))
	case "rolestops":
		// Add the services the roles need stopped, including any taken
		// off before (rule 298).
		facts := a.lrStore().Get(input.Agent, view.Spec.ID).Facts
		if facts == nil {
			a.replFail(response, http.StatusConflict, "The server's roles have not been read yet. Choose Check again first.")
			return
		}
		added, err := a.lrApplyStops(ctx, client, input.Agent, view.Spec.ID, facts, true)
		if err != nil {
			a.replFail(response, http.StatusBadGateway, "The stop list was not changed: "+err.Error()+".")
			return
		}
		if len(added) > 0 {
			a.replLog("Added " + strings.Join(added, ", ") + " to the stop list of " + view.Spec.Name + " for its server roles.")
		}
		if jobs, jerr := client.Jobs(ctx); jerr == nil {
			for i := range jobs.Jobs {
				if jobs.Jobs[i].Spec.ID == view.Spec.ID {
					view = &jobs.Jobs[i]
				}
			}
		}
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
	a.readiness().remember(res.Revision, rdyRevisionParts(in))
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
