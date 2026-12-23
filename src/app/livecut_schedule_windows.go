//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"time"
)

// Rule 386, livecut_schedule.go: this computer's side of a cutover at a set
// time, and the console's calls to the computer that keeps it.

var (
	lcTimeOnce sync.Once
	lcTimeMu   sync.Mutex // the record's file
	// lcTimeDNS holds the timed cutovers whose DNS records this console
	// already watches for.
	lcTimeDNS sync.Map
	// lcTimeTold holds those whose missed start was alerted.
	lcTimeTold sync.Map
	// lcTimeProved holds when a timed cutover's copy was last looked at to be
	// read back ahead, or its own time once that round was started.
	lcTimeProved sync.Map
)

// lcTimeNow is this computer's timed cutover, nil when there is none.
func (a *application) lcTimeNow() *lcTimed {
	lcTimeMu.Lock()
	defer lcTimeMu.Unlock()
	t, err := lcTimeLoad(lcTimeFile(a.update.appDataRoot))
	if err != nil {
		a.vsLog("Live cutover: the scheduled time could not be read: %v", err)
	}
	return t
}

func (a *application) lcTimePut(t *lcTimed) error {
	lcTimeMu.Lock()
	defer lcTimeMu.Unlock()
	return lcTimeSave(lcTimeFile(a.update.appDataRoot), t)
}

// lcTimeSet keeps a time for the job of this computer's drive plan.
func (a *application) lcTimeSet(agent, job string, plan *vsPlan, at time.Time, verify string) error {
	if a.nativeTargetHeld() {
		return errors.New(nativeHeld)
	}
	if !isAdministrator() {
		return errors.New("the cutover switches this computer to the copy, which needs administrator rights; start the application as an administrator")
	}
	if running, _ := a.livecut.Running(); running {
		return errors.New("a cutover runs on this computer already")
	}
	a.volsync.mu.Lock()
	hasPassword := a.volsync.signIns.Usable(plan, a.volsync.password, time.Now())
	a.volsync.mu.Unlock()
	if why := lcPasswordNeeded(plan, a.serviceMode, hasPassword, false); why != "" {
		return errors.New(why)
	}
	t, err := lcTimeNew(plan, agent, job, at, time.Now(), verify)
	if err != nil {
		return err
	}
	if err := a.lcTimePut(t); err != nil {
		return errors.New("the time could not be saved: " + err.Error())
	}
	a.jobLog(job, "Live cutover of %s is scheduled for %s.", plan.Source, uiWhen(at))
	return nil
}

// lcTimeCancel drops the job's time.
func (a *application) lcTimeCancel(agent, job string) error {
	t := a.lcTimeNow()
	if !t.For(agent, job) {
		return errors.New(lcTimeNone)
	}
	if err := a.lcTimePut(nil); err != nil {
		return errors.New("the scheduled cutover could not be canceled: " + err.Error())
	}
	a.jobLog(job, "The scheduled live cutover was canceled.")
	return nil
}

// lcTimeStarted drops the job's time once its cutover runs, however it was
// started, so it never starts a second time. It returns the time that was
// still waiting, if any.
func (a *application) lcTimeStarted(agent, job string) *lcTimed {
	t := a.lcTimeNow()
	if !t.For(agent, job) {
		return nil
	}
	if err := a.lcTimePut(nil); err != nil {
		a.jobLog(job, "Live cutover: the scheduled time could not be removed: %v", err)
	}
	if !t.Waiting() {
		return nil
	}
	return t
}

// lcTimeFinish keeps a note when a cutover that its time started ended
// before it was finished, unless a new time was set meanwhile (rule 399).
func (a *application) lcTimeFinish(t *lcTimed, started time.Time) {
	note := lcTimeEnded(t, a.livecut.View(), started, time.Now())
	if note == nil || a.lcTimeNow() != nil {
		return
	}
	if err := a.lcTimePut(note); err != nil {
		a.jobLog(t.Job, "Scheduled live cutover: its state could not be saved: %v", err)
	}
}

// lcTimeForget drops the note of a cutover that was not finished, once its
// server is rolled back.
func (a *application) lcTimeForget(agent, job string) {
	if t := a.lcTimeNow(); t.For(agent, job) && !t.Waiting() {
		_ = a.lcTimePut(nil)
	}
}

// lcTimeStart looks for a due cutover every 15 seconds, in the application
// and in its Target Service.
func (a *application) lcTimeStart() {
	lcTimeOnce.Do(func() {
		go func() {
			t := time.NewTicker(15 * time.Second)
			defer t.Stop()
			for range t.C {
				func() {
					defer func() { _ = recover() }()
					a.lcTimeTick(time.Now())
				}()
			}
		}()
	})
}

// lcTimeTick starts this computer's cutover when its time has come.
func (a *application) lcTimeTick(now time.Time) {
	a.lcTimeWatchDNS(now)
	a.lcTimeAlert(now)
	t := a.lcTimeNow()
	if t.Ran(a.livecut.View()) {
		_ = a.lcTimePut(nil) // tried again at every look until it is gone
		return
	}
	if t.Waiting() && now.Before(t.At) {
		a.lcTimeAhead(t, now)
	}
	if !t.Waiting() || now.Before(t.At) {
		return
	}
	problem, again := "", true
	if now.Sub(t.At) > lcTimeGrace {
		again = false
		if problem = t.Problem; problem == "" {
			problem = "this computer or the application was not running at that time"
		}
	} else {
		problem, again = a.lcTimeRun(t, now)
	}
	if problem == "" {
		return
	}
	// Canceled or set again while this one was looked at.
	if now2 := a.lcTimeNow(); !now2.For(t.Agent, t.Job) || !now2.Set.Equal(t.Set) {
		return
	}
	if again && problem == t.Problem {
		return
	}
	t.Problem = problem
	if again {
		a.jobLog(t.Job, "Scheduled live cutover: waiting, %s.", problem)
	} else {
		t.Missed = now.UTC()
		a.jobLog(t.Job, "The live cutover scheduled for %s was not started: %s. Review the job's readiness, then schedule it again or cut over now.", uiWhen(t.At), problem)
	}
	if err := a.lcTimePut(t); err != nil {
		a.jobLog(t.Job, "Scheduled live cutover: its state could not be saved: %v", err)
	}
}

// lcTimeAhead has the disk copy read back before the set time, once, while
// the old server works (rule 400): the cutover then starts at its time and
// reads back only what was written since. A job that is paused or busy, and
// one without disks, is left alone; the cutover does it itself then.
func (a *application) lcTimeAhead(t *lcTimed, now time.Time) {
	if t.At.Sub(now) > vmProofFor/2 {
		return
	}
	key := t.Job + "|" + t.Set.String()
	if last, ok := lcTimeProved.Load(key); ok && now.Sub(last.(time.Time)) < 5*time.Minute {
		return
	}
	lcTimeProved.Store(key, now)
	console := a.replConsole()
	if console == nil {
		return
	}
	client, err := console.Client(t.Agent)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	jobs, err := client.Jobs(ctx)
	if err != nil {
		return
	}
	for _, view := range jobs.Jobs {
		if view.Spec.ID != t.Job || view.Status.State != replStateIdle || !replAheadDue(view.Spec, view.Status, t.At, time.Time{}, now) {
			continue
		}
		if err := client.Action(ctx, t.Job, "verify-ahead"); err != nil {
			return // busy, or an older agent: looked at again in five minutes
		}
		lcTimeProved.Store(key, t.At)
		a.jobLog(t.Job, "The cutover is scheduled for %s. The disk copy is read back before that, while the old server works.", uiWhen(t.At))
	}
}

// lcTimeRun starts the cutover, or says why not and whether it may work
// within the grace.
func (a *application) lcTimeRun(t *lcTimed, now time.Time) (string, bool) {
	plan := a.lcBoundPlan(t.Agent, t.Job)
	console := a.replConsole()
	if console == nil {
		return "the agent store on this computer could not be opened", true
	}
	if on, ok := a.localTargetServiceClient(); ok && !a.serviceMode {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		info, err := on.Info(ctx)
		cancel()
		if err == nil && volSyncPlanMatchesJob(info.VolSyncPlan, t.Agent, t.Job) {
			return "the Target Service on this computer copies its drives now, and the time was set before that", false
		}
	}
	client, err := console.Client(t.Agent)
	if err != nil {
		return "the old server's agent is not paired with this computer", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	jobs, err := client.Jobs(ctx)
	cancel()
	if err != nil {
		return "the old server's agent did not answer", true
	}
	for _, view := range jobs.Jobs {
		if view.Spec.ID != t.Job {
			continue
		}
		if why := lcLeaseRefusal(view.CutoverOwner); why != "" {
			return why, true
		}
		if why, later := lcTimeWhyNot(t, plan, view, now); why != "" {
			return why, later
		}
		// Cancel may have come while the agent was asked.
		if cur := a.lcTimeNow(); !cur.For(t.Agent, t.Job) || !cur.Set.Equal(t.Set) {
			return "", false
		}
		a.jobLog(t.Job, "The scheduled time of the live cutover has come.")
		if err := a.startLiveCutover(client, t.Agent, t.Job, plan, false, false, t.Verify); err != nil {
			return err.Error(), true
		}
		return "", false
	}
	return "the job no longer exists on the old server's agent", false
}

// lcTimeHeld is the job's timed cutover where it is kept, as last read, and
// a call to that computer (nil for this window).
func (a *application) lcTimeHeld(agent, job string) (*lcTimed, func() (replTargetAPI, error)) {
	if targets := a.replTargets(); targets != nil {
		for _, row := range targets.List() {
			if info := row.Live.Info; info != nil && info.LiveCutAt.For(agent, job) {
				id := row.ID
				return info.LiveCutAt, func() (replTargetAPI, error) { return targets.Client(id) }
			}
		}
	}
	if t := a.lcTimeNow(); t.For(agent, job) {
		return t, nil
	}
	return nil, nil
}

// lcTimeDrop cancels the job's timed cutover where it is kept. held is false
// when no computer keeps one: then the agent is asked, as before.
func (a *application) lcTimeDrop(ctx context.Context, agent, job string) (held bool, err error) {
	drop := func(on replTargetAPI) error {
		code, body, err := on.StartLiveCutover(ctx, targetLiveCutRequest{Agent: agent, Job: job, Action: lcActUnschedule})
		if err != nil {
			return errors.New("the target did not answer, so its scheduled cutover still stands: " + err.Error())
		}
		if code < 200 || code >= 300 {
			var problem struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(body, &problem)
			return errors.New(firstNonEmpty(problem.Error, http.StatusText(code)))
		}
		return nil
	}
	t, client := a.lcTimeHeld(agent, job)
	if t != nil && client == nil {
		return true, a.lcTimeCancel(agent, job)
	}
	if t != nil {
		on, err := client()
		if err == nil {
			err = drop(on)
		}
		if targets := a.replTargets(); targets != nil && err == nil {
			for _, row := range targets.List() {
				if info := row.Live.Info; info != nil && info.LiveCutAt.For(agent, job) {
					targets.RefreshOne(ctx, row.ID)
				}
			}
		}
		if err != nil && err.Error() == lcTimeNone {
			return false, nil // it started or was dropped since the last look
		}
		return true, err
	}
	if on, ok := a.localTargetServiceClient(); ok {
		if info, err := on.Info(ctx); err == nil && info.LiveCutAt.For(agent, job) {
			return true, drop(on)
		}
	}
	return false, nil
}

// lcTimeWatchDNS changes the DNS records of a job after its target's timed
// cutover, as watchRemoteLiveCutDNS does for one started from here. It is
// read from the target, so it survives a restart of this application.
func (a *application) lcTimeWatchDNS(now time.Time) {
	targets := a.replTargets()
	if targets == nil || a.serviceMode {
		return
	}
	for _, row := range targets.List() {
		info := row.Live.Info
		if info == nil || !info.LiveCutAt.Waiting() {
			continue
		}
		t := *info.LiveCutAt
		if now.Before(t.At.Add(-2*time.Minute)) || now.Sub(t.At) > lcTimeGrace {
			continue
		}
		if dns := a.jobDNS().Get(t.Agent, t.Job); dns == nil || !dns.Settings.Enabled {
			continue
		}
		if _, on := lcTimeDNS.LoadOrStore(row.ID+"|"+t.Job+"|"+t.Set.String(), true); on {
			continue
		}
		go func(id string) {
			for end := t.At.Add(lcTimeGrace + time.Minute); time.Now().Before(end); time.Sleep(5 * time.Second) {
				client, err := targets.Client(id)
				if err != nil {
					return
				}
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				live, err := client.Info(ctx)
				cancel()
				if err != nil {
					continue
				}
				if v := live.LiveCut; v != nil && v.Job == t.Job && v.Started.After(t.Set) {
					a.watchRemoteLiveCutDNS(id, t.Agent, t.Job)
					return
				}
				if !live.LiveCutAt.Waiting() {
					return
				}
			}
		}(row.ID)
	}
}

// lcTimeAlert tells once that a timed cutover was not started, or stopped,
// also when this application is opened only days later.
func (a *application) lcTimeAlert(now time.Time) {
	if a.serviceMode {
		return
	}
	tell := func(t *lcTimed, plan *vsPlan) {
		if t == nil || t.Missed.IsZero() || now.Sub(t.Missed) > lcTimeTellFor {
			return
		}
		key := t.Agent + "|" + t.Job + "|" + t.Set.UTC().Format(time.RFC3339Nano)
		if _, told := lcTimeTold.LoadOrStore(key, true); told {
			return
		}
		if first, err := lcTimeTellOnce(filepath.Join(a.update.appDataRoot, "Replication", "live-cutover-told.json"), key, now); err != nil {
			a.jobLog(t.Job, "Scheduled live cutover: that its alert was sent could not be saved: %v", err)
		} else if !first {
			return
		}
		a.jobLog(t.Job, "%s", t.MissedText())
		name := "a live server move"
		if plan != nil && plan.Source != "" {
			name = plan.Source
		}
		what := " was not started"
		if t.Started {
			what = " stopped before it was finished"
		}
		a.alertEmit(alEvent{Kind: alCutoverBlocked, Title: "The scheduled cutover of " + name + what, Severity: "warning", Key: asKey(asKindJob, t.Agent, t.Job), Name: name, Method: "agent",
			Detail: "It was set for " + uiWhen(t.At) + ".", Reason: t.Problem})
	}
	if targets := a.replTargets(); targets != nil {
		for _, row := range targets.List() {
			if info := row.Live.Info; info != nil {
				tell(info.LiveCutAt, info.VolSyncPlan)
			}
		}
	}
	tell(a.lcTimeNow(), a.vsPlanCopy())
}
