//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The live target cutover (AGENTS.md rules 195 and 197): one Cut over of the
// replication job runs every step on this computer, in order: the job's
// verified final round, the data drives' last copy, the old server's
// shutdown, the switch of this computer to the copy and, when asked, the
// restart. livecut.go holds the order; this file does each step.

const (
	lcCutoverWait = 6 * time.Hour
	lcPrepareWait = 2 * time.Hour
	lcPoll        = 5 * time.Second
	// lcCutoverSettle: how long the agent may show its job idle or syncing
	// after the cutover request, while it ends the running round.
	lcCutoverSettle = 3 * time.Minute
	// lcServicesWait is how long a recovery may take to start the old
	// server's services again before the cutover reports what still stops.
	lcServicesWait = 3 * time.Minute
	// lcAgentRetryWait is how long a check of the old server's job keeps
	// trying through a network drop before the step stops and says so;
	// lcAgentLostWait is the same for the final round, whose agent is busy.
	lcAgentRetryWait = 5 * time.Minute
	lcAgentLostWait  = 30 * time.Minute
	// lcShutdownTries is how often the shutdown request is sent before the
	// step stops (a lost answer is sent again; the agent ignores a repeat).
	lcShutdownTries = 3
)

type lcWindowsOps struct {
	a      *application
	client replAgentAPI
	agent  string
	job    string
	plan   *vsPlan
	// Keep the original addresses through a DNS change.
	originalSource func() string
	// offMore are the checks that still run while Prepare works (rule 403).
	offMore *lcOffMore
	// sureOff: this cutover confirmed the old server off earlier (rule 673).
	sureOff bool
	// restartLast restarts this computer after the last report (rule 441).
	restartLast func(delay int) *userMsg
	// Only this attempt may request service recovery. Never reactivate a
	// previously cut-over source when resuming later takeover steps.
	sourceCutover time.Time
	liveAttempt   string
	// progress shows what a running step waits for; notes keep what each
	// finished step found (lcNoter).
	progress func(string)
	notes    map[string]string
	// wasRunning is which services ran on the old server just before this
	// cutover stopped them; a recovery starts only those again.
	wasRunning map[string]bool
	// verify is the cutover dialog's verification choice (rule 294,
	// vsVerifyMode); drives reports the drives step's per-drive progress.
	verify string
	// verifyAuto: the person left that choice alone (rule 396).
	verifyAuto bool
	drives     func([]lcDrive)
	// cutAt is the old server's job cutover time as last read (its
	// services stopped); checkpoint is the drives step's parts (rule 296).
	cutAt time.Time
	// lastRound is when the old server took the last round of its disks, when
	// an earlier run of this cutover had it made.
	lastRound  time.Time
	checkpoint lcCheckpoint
	// marks is what the drives step decided for each drive, shown with
	// the drives' progress.
	marksMu sync.Mutex
	marks   []lcDriveMark
	// stageFn and warnFn report the running step's sub-stage and its
	// warnings (rule 303).
	stageFn func(lcStage)
	warnFn  func(string)
	// reuseFn records a check made ahead that the cutover reused or made
	// again (rule 306).
	reuseFn func(ahReuse)
	// passWait is what the final copy waits on before it starts (a
	// scheduled pass that still runs), under marksMu.
	passWait string
	// lastStage is the running step's part, under marksMu.
	lastStage string
}

func (o *lcWindowsOps) SetCheckpoint(cp lcCheckpoint) { o.checkpoint = cp }

func (o *lcWindowsOps) SetProgress(fn func(string)) { o.progress = fn }

func (o *lcWindowsOps) SetDrives(fn func([]lcDrive)) { o.drives = fn }

func (o *lcWindowsOps) Note(step string) string { return o.notes[step] }

func (o *lcWindowsOps) note(step, text string) {
	if o.notes == nil {
		o.notes = map[string]string{}
	}
	o.notes[step] = text
}

// DNS changes the job's DNS records at the cutover (rule 223).
func (o *lcWindowsOps) DNS() (string, string) {
	return o.a.jdAtCutover(o.agent, o.job, "")
}

// RecordLiveCutHistory writes the live cutover or failover phase record to the
// console's migration history store (including synchronously before Restart).
func (o *lcWindowsOps) RecordLiveCutHistory(ev lcHistoryEvent) {
	if o == nil || o.a == nil {
		return
	}
	if ev.Source == "" && o.plan != nil {
		ev.Source = o.plan.Source
	}
	if ev.Target == "" {
		ev.Target = o.a.computerName
	}
	mhRecordLiveCut(mhStoreForDir(o.a.update.appDataRoot), ev)
}

func (o *lcWindowsOps) status(ctx context.Context) (replJobView, error) {
	jobs, err := o.client.Jobs(ctx)
	if err != nil {
		return replJobView{}, err
	}
	for _, j := range jobs.Jobs {
		if j.Spec.ID == o.job {
			if o.a != nil {
				o.a.livecut.sawJob(o.agent, o.job, j, time.Now())
			}
			return j, nil
		}
	}
	return replJobView{}, errors.New("the replication job no longer exists on the old server")
}

func (o *lcWindowsOps) JobCutDone() (bool, error) {
	if vsFilesSystem(o.plan) {
		o.stageName("preflight", "")
	}
	if err := o.verifyFiles(false); err != nil {
		return false, err
	}
	j, err := o.statusRetry(lcAgentRetryWait)
	if err != nil {
		return false, err
	}
	o.cutAt, o.lastRound = time.Time{}, time.Time{}
	if j.Status.State == replStateCutDone {
		o.cutAt = j.Status.CutoverAt
		if len(j.Spec.Disks) > 0 {
			o.lastRound = j.Status.RecoveryPoint
		}
	}
	return j.Status.State == replStateCutDone, nil
}

// statusRetry reads the job through a network drop: it tries again with
// backoff for up to wait, saying beside the step what it waits for, and
// then stops with what happened and what to do.
func (o *lcWindowsOps) statusRetry(wait time.Duration) (replJobView, error) {
	start := time.Now()
	for n := 0; ; n++ {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		j, err := o.status(ctx)
		cancel()
		if err == nil {
			return j, nil
		}
		if strings.Contains(err.Error(), "no longer exists") || time.Since(start) >= wait {
			return replJobView{}, fmt.Errorf("the old server's agent did not answer for %s (%v). Check that the old server is on and its network reaches this computer, then choose Continue the cutover", lcDurationText(int(time.Since(start).Seconds())), err)
		}
		d := lcBackoff(n)
		if o.progress != nil {
			o.progress(fmt.Sprintf("The old server's agent does not answer (%v). Trying again in %d seconds.", err, int(d.Seconds())))
		}
		time.Sleep(d)
	}
}

func (o *lcWindowsOps) checkNICBinding() error {
	if o.plan == nil {
		return nil // A disk-only failover has no live drive plan.
	}
	current := o.a.vsPlanCopy()
	if len(o.plan.Network) == 0 && (current == nil || len(current.Network) == 0) {
		return nil
	}
	if current == nil || current.Job != o.job || current.Agent != o.agent ||
		current.Source != o.plan.Source || !reflect.DeepEqual(current.Network, o.plan.Network) {
		return errors.New("the adapter plan changed. Review this job before cutover")
	}
	return nil
}

// SendsAgain says whether the old server sends its disks once more before the
// cutover goes on: its last round is from an earlier run (rule 728). Never
// once it was asked to shut down or this computer's copy was prepared: that
// wrote into the copy.
func (o *lcWindowsOps) SendsAgain() bool {
	r := &o.a.livecut
	return o.plan != nil && o.plan.Shutdown && !vsFilesSystem(o.plan) && !r.ShutdownAccepted() && !r.ShutdownTried() && !o.Prepared() &&
		lcLastRoundOld(o.lastRound, time.Now())
}

func (o *lcWindowsOps) SendAgain() error {
	o.stageName(lcCutoverStageName(o.plan), "Sending what changed on the old server since this cutover was stopped.")
	o.a.jobLog(o.job, "The old server's disks are sent once more: its last round is from %s.", uiClock(o.lastRound))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	err := o.client.Action(ctx, o.job, replActLastRound)
	cancel()
	if err != nil && strings.Contains(err.Error(), "unknown action") {
		o.warn("What was saved on the old server's copied disks after " + uiClock(o.lastRound) + " is not on this computer: its agent is too old to send them again. Roll back and cut over again if it is needed; update the agent first.")
		return nil
	}
	if err != nil {
		return err
	}
	return o.waitCut(false, false)
}

// lastDisks has the old server send the disks it copies itself once more right
// before it is asked to shut down (rule 731): their last round ended before the
// data drives got their final copy. A round that fails starts the services
// again and stops the cutover, as the first one does.
func (o *lcWindowsOps) lastDisks() error {
	if o.plan == nil || !o.plan.Shutdown || vsFilesSystem(o.plan) || o.a.livecut.ShutdownTried() || o.Prepared() {
		return nil
	}
	started := time.Now()
	for done := 0; ; done++ {
		j, err := o.statusRetry(lcAgentRetryWait)
		if err != nil {
			return err
		}
		again, left := lcDisksAgain(j, time.Now())
		if done > 0 {
			// Once more while something new is there (rule 735).
			again, left = again && lcDisksNew(j, done, time.Since(started)), ""
		}
		if left != "" {
			o.a.jobLog(o.job, "%s", left)
			o.warn(left)
		}
		if !again {
			return nil
		}
		o.stageName("last-look", "Sending what changed on the old server's copied disks since "+uiClock(j.Status.RecoveryPoint)+".")
		o.a.jobLog(o.job, "The old server's disks are sent once more before its shutdown: their last round is from %s.", uiClock(j.Status.RecoveryPoint))
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		err = o.client.Action(ctx, o.job, replActLastRound)
		cancel()
		if err != nil && strings.Contains(err.Error(), "unknown action") {
			o.a.jobLog(o.job, "The old server's agent is too old to send its disks again, so what was saved on them after %s is not on this computer.", uiClock(j.Status.RecoveryPoint))
			return nil
		}
		if err != nil {
			return err
		}
		if err := o.waitCut(false, false); err != nil {
			return err
		}
	}
}

// watchLateDisks reads on while the old server shuts down what its agent names
// as changed since its disks were last sent (rule 735). The returned stop ends
// the reading and reports.
func (o *lcWindowsOps) watchLateDisks() func() {
	if o.plan == nil || vsFilesSystem(o.plan) {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan *replLate, 1)
	go func() {
		var late *replLate
		for misses := 0; misses < 5 && ctx.Err() == nil; {
			one, done := context.WithTimeout(ctx, 10*time.Second)
			j, err := o.status(one)
			done()
			if err != nil {
				misses++
			} else if misses = 0; j.Status.State == replStateCutDone && j.Status.Late != nil {
				late = j.Status.Late
			}
			select {
			case <-ctx.Done():
			case <-time.After(lcLookEvery):
			}
		}
		got <- late
	}()
	return func() {
		cancel()
		late := <-got
		if text := strings.TrimSpace(replLateOld(late)); text != "" {
			o.a.jobLog(o.job, "%s", text)
			if list := replLateList(late); list != nil {
				o.a.jobLog(o.job, "All of them: %s", strings.Join(list, ", "))
			}
			o.warn(text)
			o.a.livecut.warnFiles("shutdown", late.Names)
		}
	}
}

func (o *lcWindowsOps) Cutover() (err error) {
	// Re-read both endpoints before asking the source to stop any services.
	if o.plan == nil || lcBinding(o.a.vsPlanCopy()) != lcBinding(o.plan) {
		return errors.New("the live drive plan changed. Check the current drive and network settings before cutting over")
	}
	if err := o.checkNICBinding(); err != nil {
		return err
	}
	if vsFilesSystem(o.plan) {
		// The swap is checked before any service of the old server stops
		// (rule 292), not only at Prepare after it is shut down.
		if o.progress != nil {
			o.progress("Checking that Windows here can swap the old server in at the restart.")
		}
		o.stageName("swap", "")
		reuse, err := o.a.sfGateBefore(o.job, false)
		o.noteReuse(reuse)
		if err != nil {
			return err
		}
	}
	// The server's roles (rule 298): checked before any service stops; the
	// services a role needs stopped are added to the stop list here.
	o.stageName("roles", "")
	if err := o.a.lrGateBefore(o.client, o.agent, o.job, o.plan, false, o.progress); err != nil {
		return err
	}
	if o.plan != nil && len(o.plan.Network) != 0 {
		o.stageName("network", "")
		from, to, err := liveNICRead(context.Background(), o.client, o.plan.Source)
		if err != nil {
			return err
		}
		if err := liveNICCheck(o.plan.Network, from, to); err != nil {
			return err
		}
	}
	// Whatever is missing goes over while the old server still works (rule
	// 396). A paused job is paused again when the cutover ends before that
	// server was asked to stop anything.
	catch := o.catchUp()
	resumed, err := catch.Resume()
	if err != nil {
		return err
	}
	asked := false
	defer func() {
		if resumed && err != nil && !asked {
			if perr := catch.Act("pause"); perr != nil && o.progress != nil {
				o.progress(fmt.Sprintf("The job was paused before and could not be paused again (%v).", perr))
			}
		}
	}()
	var need []string
	if j, serr := catch.Status(); o.verifyAuto && (serr != nil || j.Status.State != replStateCutover) {
		need = o.compareNeeded()
	}
	compare, final := lcCompareChoice(o.verify, o.verifyAuto, o.letters(), need)
	if final != o.verify {
		o.verify = final
		o.a.livecut.SetFinalVerify(final)
	}
	if len(compare) > 0 {
		// Verify everything first (rule 294): every file is compared while
		// the old server still runs, which also records a fresh journal
		// checkpoint, so the final copy after the stop is only the changes.
		o.stageName("verify-first", "")
		if err := o.verifyEverything(compare); err != nil {
			return err
		}
	}
	if j, serr := catch.Status(); serr == nil && j.Status.State != replStateCutover && j.Status.State != replStateCutDone {
		o.permsFirst()
	}
	if err := catch.Prove(); err != nil {
		return err
	}
	if err := catch.Round(); err != nil {
		return err
	}
	if j, serr := catch.Status(); serr == nil && j.Status.State != replStateCutover && j.Status.State != replStateCutDone {
		o.copyOldDrives(compare)
	}
	// A last copy made before this cutover (a rehearsal while the old
	// server's applications still ran) is not the last copy: the drives are
	// copied again once the old server's final round has finished.
	for _, letter := range o.letters() {
		o.a.vsSetPair(letter, func(q *vsPair) { q.FinalOK = false })
	}
	// The scripts of the Prepare step load while the services stop (rule 441).
	o.loadPrepareAhead()
	o.stageName("request", "")
	o.waitRound()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	j, err := o.status(ctx)
	if err == nil && j.Spec.ShutdownAfterCutover {
		// This cutover shuts the old server down itself, after the data
		// drives' last copy; the agent must not do it before.
		spec := j.Spec
		spec.ShutdownAfterCutover = false
		_, err = o.client.SaveJob(ctx, spec)
	}
	startedHere := err == nil && j.Status.State != replStateCutover
	asked = true
	o.sourceCutover, o.liveAttempt = time.Time{}, ""
	o.wasRunning = nil
	if startedHere && len(j.Spec.StopServices) > 0 {
		if rows, restores, lerr := replServicesFull(ctx, o.client); lerr == nil {
			// An agent that restores the services someone stopped before
			// the cutover (rule 291) starts every listed one again.
			o.wasRunning = lcRecoveredServices(acServiceMap(rows), j.Spec.StopServices, restores)
		}
	}
	if startedHere {
		if client, ok := o.client.(replLiveServiceClient); ok {
			o.liveAttempt, err = client.beginLiveCutover(ctx, o.job)
		} else {
			err = o.client.Action(ctx, o.job, "cutover")
		}
		if err == nil && j.Status.State == replStatePaused {
			// A paused job never starts its queued cutover (the agent's
			// scheduler skips paused jobs), so the step used to fail at
			// once and a later Resume ran the cutover with no console
			// driving it (2026-12-16). Resume it so the cutover runs now.
			err = o.client.Action(ctx, o.job, "resume")
		}
	}
	cancel()
	if err != nil {
		return err
	}
	// Without a service to stop, the cutover still makes the shares read-only
	// and stops websites (rule 739), so a failed last copy gives them back.
	return o.waitCut(startedHere, len(j.Spec.StopServices) > 0 || o.liveAttempt != "")
}

// waitCut waits until the old server's last round is sent and checked.
func (o *lcWindowsOps) waitCut(startedHere, stops bool) error {
	settle := time.Now().Add(lcCutoverSettle)
	deadline := time.Now().Add(lcCutoverWait)
	var lostSince time.Time
	var roundDone int64
	var roundAt time.Time
	for time.Now().Before(deadline) {
		time.Sleep(lcPoll)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		j, err := o.status(ctx)
		cancel()
		if err != nil {
			// The agent is busy with its final round, or the network
			// dropped: keep asking, and say so beside the step.
			if lostSince.IsZero() {
				lostSince = time.Now()
			}
			if strings.Contains(err.Error(), "no longer exists") {
				return err
			}
			if time.Since(lostSince) >= lcAgentLostWait {
				return fmt.Errorf("the old server's agent has not answered for %s during its final round (%v). Its services may already be stopped. Check that the old server is on and its agent runs, then choose Continue the cutover: it reads the job's state and carries on", lcDurationText(int(time.Since(lostSince).Seconds())), err)
			}
			if o.progress != nil && time.Since(lostSince) >= time.Minute {
				o.progress(fmt.Sprintf("The old server's agent has not answered since %s (%v). Still trying.", uiClock(lostSince), err))
			}
			o.stage(lcStage{Name: lcCutoverStageName(o.plan), Detail: fmt.Sprintf("The old server's agent has not answered since %s; it may be busy with its final round. Still asking every %d seconds, for up to %s.", uiClock(lostSince), int(lcPoll.Seconds()), vsSpanText(lcAgentLostWait-time.Since(lostSince)))})
			continue
		}
		if !lostSince.IsZero() && o.progress != nil {
			o.progress("The old server's agent answers again.")
		}
		lostSince = time.Time{}
		switch j.Status.State {
		case replStateCutDone:
			o.cutAt = j.Status.CutoverAt
			if startedHere && stops {
				o.sourceCutover = j.Status.CutoverAt
			}
			return nil
		case replStateCutover:
			roundDone, roundAt = o.cutoverStage(j, roundDone, roundAt)
			continue
		case replStateIdle, replStateSyncing:
			// The agent ends the running round before it starts the
			// cutover round: give it a moment.
			if startedHere && time.Now().Before(settle) {
				o.stage(lcStage{Name: "request", Detail: "The old server ends the round it is running before it stops the services (up to " + vsSpanText(time.Until(settle)) + " more)."})
				continue
			}
			fallthrough
		default:
			msg := j.Status.LastError
			if msg == "" {
				msg = j.Status.Message
			}
			return errors.New("the old server's cutover stopped. Check the source services. " + msg)
		}
	}
	return errors.New("the old server's final round did not finish within 6 hours")
}

// copyOldDrives copies the drives whose last pass is old once more while the
// old server still works (rule 406). It never holds the cutover back: what it
// could not copy goes over in the final copy.
func (o *lcWindowsOps) copyOldDrives(compared []string) {
	for start := time.Now(); time.Since(start) < lcCatchUpMax; time.Sleep(lcPoll) {
		letters := lcOldDrives(o.a.vsPlanCopy(), compared, time.Now().UTC())
		if len(letters) == 0 {
			return
		}
		o.stageName("catch-up", "The last copy of "+strings.Join(lcUpperLetters(letters), ", ")+" is older than "+vsSpanText(lcCatchUpAge)+", so what changed is copied while the old server still works. Nothing is stopped yet.")
		o.a.volsync.mu.Lock()
		busy := o.a.volsync.running
		o.a.volsync.mu.Unlock()
		if !busy {
			o.a.vsRunPassesWithTrigger(letters, false, "before the cutover")
			return
		}
	}
}

// waitRound lets a copy round that runs finish while the old server still
// works (rule 392). The request itself cuts a round short, and what it had
// left would be sent with the services stopped.
func (o *lcWindowsOps) waitRound() {
	for start := time.Now(); ; time.Sleep(lcPoll) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		j, err := o.status(ctx)
		cancel()
		if err != nil {
			return // the request right after this says why
		}
		left, wait := lcRoundWait(j, time.Since(start))
		if !wait {
			return
		}
		o.stage(lcStage{Name: "request", Detail: "A copy round is running on the old server. Its services stop when it ends, in " + vsSpanText(left) + " at the latest. Nothing is stopped yet."})
	}
}

// catchUp asks the old server's agent for what a cutover still misses.
func (o *lcWindowsOps) catchUp() lcCatchUp {
	return lcCatchUp{
		Status: func() (replJobView, error) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			return o.status(ctx)
		},
		Act: func(action string) error {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			return o.client.Action(ctx, o.job, action)
		},
		Say:   func(detail string) { o.stageName("catch-up", detail) },
		Sleep: func() { time.Sleep(lcPoll) },
		Now:   time.Now,
	}
}

// compareNeeded lists the drives whose final copy would compare every file
// (rule 396), asking the old server for its journals now.
func (o *lcWindowsOps) compareNeeded() []string {
	plan := o.a.vsPlanCopy()
	if plan == nil {
		return nil
	}
	o.a.volsync.mu.Lock()
	password := o.a.volsync.password
	o.a.volsync.mu.Unlock()
	if closer, err := o.a.volsync.signIns.Connect(plan.Source, plan.User, password, time.Now(), replConnectIPCShared); err == nil {
		defer closer()
	}
	links := o.a.vsRobocopyLinks()
	var need []string
	for _, p := range plan.Pairs {
		if p.Dest == "" {
			continue
		}
		p = o.a.vsPassPair(p)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		mark := o.a.vsJournalMark(ctx, `\\`+plan.Source+`\`+p.Letter+`$`, p, links)
		cancel()
		if vsCompareFirst(p, mark, links) {
			need = append(need, p.Letter)
			o.a.vsLog("Live cutover: %s: is compared whole before anything stops: %s.", strings.ToUpper(p.Letter), vsCompareFirstWhy(p, mark, links))
		}
	}
	if len(need) > 0 {
		o.a.vsLog("Live cutover: the final copy of %s would compare every file, so that runs first, while the old server still works.", strings.Join(lcUpperLetters(need), ", "))
	}
	return need
}

func (o *lcWindowsOps) letters() []string {
	var out []string
	for _, p := range o.plan.Pairs {
		if p.Dest != "" {
			out = append(out, p.Letter)
		}
	}
	return out
}

func (o *lcWindowsOps) DrivesDone(since time.Time) bool {
	if vsFilesSystem(o.plan) {
		return false
	}
	plan := o.a.vsPlanCopy()
	return plan != nil && lcBinding(plan) == lcBinding(o.plan) && lcDrivesFinalAfter(plan, since)
}

// FinalPass is the last step before the source may be shut down. A failed
// file copy/verification must not strand the services stopped by this run.
// Never request automatic rollback once shutdown or target preparation starts.
//
// It runs in parts (rule 296): a drive whose final copy of an earlier
// attempt still counts (lcKeepFinalCopy) is kept, the others are copied,
// then only the checks that did not pass run, each recorded with its
// evidence in the runner's record.
func (o *lcWindowsOps) FinalPass() error {
	o.a.volsync.mu.Lock()
	o.a.volsync.finalMode = vsVerifyMode(o.verify)
	o.a.volsync.mu.Unlock()
	cp := o.checkpoint
	o.checkpoint = lcCheckpoint{}
	started := time.Now().UTC()
	plan := o.a.vsPlanCopy()
	if plan == nil || lcBinding(plan) != lcBinding(o.plan) {
		return o.recoverFinalPass(errors.New("the drive plan changed before the final copy. Verify the job and target before continuing"))
	}
	letters := o.letters()
	running := o.stoppedServicesRunning()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	var marks []lcDriveMark
	var toCopy []string
	recopied := map[string]bool{}
	for _, l := range letters {
		p, _ := vsPairOf(plan, l)
		prev, had := lcMarkOf(cp.Marks, l)
		if had && (prev.State == "copied" || prev.State == "kept") {
			keep, why := lcKeepFinalCopy(prev, p, o.cutAt, running, func(c vsCursor) (int, string) {
				if o.progress != nil {
					o.progress("Checking that nothing changed on " + strings.ToUpper(l) + ": since its final copy.")
				}
				o.stageName("keep", "Reading the old server's change journal of "+strings.ToUpper(l)+": to see whether its final copy of an earlier attempt still counts.")
				return o.a.vsFinalQuiet(ctx, p, c)
			})
			if keep {
				prev.State, prev.Reason = "kept", why
				marks = lcMarkSet(marks, prev)
				o.a.vsLog("Data drives: %s %s.", strings.ToUpper(l)+":", why)
				continue
			}
			marks = lcMarkSet(marks, lcDriveMark{Letter: l, State: "again", Reason: why})
			o.a.vsLog("Data drives: %s copying again: %s.", strings.ToUpper(l)+":", why)
		} else if had && prev.State == "failed" {
			_, why := lcKeepFinalCopy(prev, p, o.cutAt, running, nil)
			marks = lcMarkSet(marks, lcDriveMark{Letter: l, State: "again", Reason: why})
		} else {
			marks = lcMarkSet(marks, lcDriveMark{Letter: l, State: "copying"})
		}
		toCopy = append(toCopy, l)
		recopied[strings.ToUpper(l)] = true
	}
	cancel()
	checks := lcFinalChecks(cp.Checks, letters, vsFilesSystem(o.plan), recopied)
	save := func() {
		o.marksMu.Lock()
		o.marks = append([]lcDriveMark(nil), marks...)
		o.marksMu.Unlock()
		if cp.Save != nil {
			cp.Save(marks, checks)
		}
	}
	save()
	// The permissions check of a drive copied again from the journal
	// covers what this copy changed, plus what the earlier copy changed
	// when that check did not pass; anything unknown checks the drive whole.
	prevScope := map[string][]string{}
	for _, l := range toCopy {
		if rels, ok := vsFinalScopeGet(l); ok && !lcCheckPassedIn(cp.Checks, "permissions", l) {
			prevScope[strings.ToUpper(l)] = rels
		}
	}
	// Only this copy counts: when it cannot even start (the old server does
	// not let us in), an earlier last copy must not pass for it.
	for _, l := range toCopy {
		o.a.vsSetPair(l, func(q *vsPair) { q.FinalOK = false })
	}
	stop := o.reportDrives(started)
	err := o.copyFinalDrives(toCopy)
	stop()
	after := o.a.vsPlanCopy()
	for _, l := range toCopy {
		p, _ := vsPairOf(after, l)
		m := lcMarkAfterCopy(p, started, cp.StoppedSeen, o.cutAt)
		if prev, ok := lcMarkOf(marks, l); ok && prev.State == "again" && m.State == "copied" {
			m.Reason = "copied again: " + prev.Reason
		}
		marks = lcMarkSet(marks, m)
		L := strings.ToUpper(l)
		if old, ok := prevScope[L]; ok {
			if rels, journal := vsFinalScopeGet(l); journal {
				vsFinalScopeSet(l, append(append([]string{}, old...), rels...), true)
			}
		} else if _, journal := vsFinalScopeGet(l); journal && !lcCheckPassedIn(cp.Checks, "permissions", l) && lcHadFinalCopy(cp.Marks, l) {
			// An earlier final copy's changes were never checked and are
			// not known any more (the application restarted): check the
			// drive whole.
			vsFinalScopeSet(l, nil, false)
		}
	}
	if err == nil {
		if why := vsReadyForPrepare(after); why != "" {
			o.a.volsync.mu.Lock()
			last := o.a.volsync.lastErr
			o.a.volsync.mu.Unlock()
			err = errors.New(lcFinalFailText(after, vmNonEmpty(last, why)))
		}
	}
	now := time.Now().UTC()
	if err != nil && lcBinding(after) == lcBinding(o.plan) {
		// Rule 299: a drive that did not copy completely pauses the
		// cutover with what was left out, classified, instead of failing
		// the step and starting the old server's services again. Each
		// file is copied once more first; files accepted earlier with
		// Continue anyway let the drive count.
		stopped, running := o.lcServiceFacts()
		var failed []string
		for _, l := range toCopy {
			if p, ok := vsPairOf(after, l); ok && !p.FinalOK {
				failed = append(failed, l)
			}
		}
		findings := lcCopyFindings(after, failed, stopped, running)
		if len(findings) > 0 && !cfAllAccepted(findings, cp.Accepted) && !(vsEndedSilent(after, failed) && !vsHostAnswers(`\\`+after.Source)) {
			// Not against a server that is still gone (rule 715): the
			// copy just waited for it.
			findings = o.lcCopyRecheck(failed, stopped, running)
			after = o.a.vsPlanCopy()
		}
		if len(findings) == 0 || cfAllAccepted(findings, cp.Accepted) {
			for _, l := range failed {
				if p, ok := vsPairOf(after, l); ok && !p.FinalOK && len(findings) > 0 {
					o.a.vsAcceptFinal(l, fmt.Sprintf("Final copy accepted with %d difference(s) accepted with Continue anyway.", len(findings)))
				}
			}
			after = o.a.vsPlanCopy()
			for _, l := range failed {
				p, _ := vsPairOf(after, l)
				marks = lcMarkSet(marks, lcMarkAfterCopy(p, started, cp.StoppedSeen, o.cutAt))
			}
			if vsReadyForPrepare(after) == "" {
				err = nil
			}
		} else {
			part := lcCopyPart(findings)
			need := &cutNeedsYou{Part: part, Findings: findings}
			need.Summary = cfNewPause("drives", part, lcPartTitle(part), findings, now).Summary
			checks = lcCheckSet(checks, "copy", "", cfStateNeedsYou, need.Summary, now)
			save()
			return need
		}
	}
	if err != nil {
		checks = lcCheckSet(checks, "copy", "", "failed", err.Error(), now)
		save()
		return o.recoverFinalPass(err)
	}
	checks = lcCheckSet(checks, "copy", "", "passed", lcCopyEvidence(marks), now)
	save()
	for _, l := range toCopy {
		if p, ok := vsPairOf(after, l); ok && p.FinalOK {
			o.stage(lcStage{Name: "reading", Ran: true})
			o.stage(lcStage{Name: "copying", Ran: true})
			o.stage(lcStage{Name: "verifying", Ran: true}) // the final copy always reads back what it copied
		}
	}
	scope := vsFinalScopeGet
	if vsVerifyMode(o.verify) == vsVerifyDowntime {
		// Compare every file during the downtime: every item is checked.
		scope = nil
	}
	if !vsFilesSystem(o.plan) {
		o.lcDiskPermissions()
	}
	err = o.verifyFilesSel(true, true, scope, &lcCheckSel{
		perm:   func(l string) bool { return lcCheckNeeded(checks, "permissions", l) },
		shares: lcCheckNeeded(checks, "shares", ""),
		report: func(id, letter, state, detail string) {
			if state == "running" && detail == "" {
				switch id {
				case "shares":
					o.stageName("shares", "")
				case "permissions":
					o.stageName("permissions", "Starting the check of ownership, access and auditing on "+letter+":.")
				}
			}
			checks = lcCheckSet(checks, id, letter, state, detail, time.Now())
			save()
			o.sendDriveChecks(started, marks, checks)
		},
		pause:    true,
		accepted: cp.Accepted,
	})
	if _, ok := cfAsNeedsYou(err); ok {
		// Rule 299: the old server's services stay stopped while the
		// cutover waits for a person.
		return err
	}
	if err != nil {
		return o.recoverFinalPass(errors.New(lcChecksFailText(checks, err)))
	}
	o.sourceCutover, o.liveAttempt = time.Time{}, ""
	return nil
}

// stoppedServicesRunning lists the services the cutover stops that the old
// server runs now; nil when they cannot be listed (the job's state and the
// change journal still decide).
func (o *lcWindowsOps) stoppedServicesRunning() []string {
	lister, ok := o.client.(interface {
		CutoverServices(context.Context) ([]replServiceInfo, error)
	})
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	j, err := o.status(ctx)
	if err != nil || len(j.Spec.StopServices) == 0 {
		return nil
	}
	rows, err := lister.CutoverServices(ctx)
	if err != nil {
		return nil
	}
	return lcServicesRunning(acServiceMap(rows), j.Spec.StopServices)
}

func (o *lcWindowsOps) recoverFinalPass(copyErr error) error {
	if o.sourceCutover.IsZero() {
		return copyErr
	}
	at, attempt := o.sourceCutover, o.liveAttempt
	o.sourceCutover, o.liveAttempt = time.Time{}, ""
	client, ok := o.client.(replLiveServiceClient)
	if !ok || attempt == "" {
		return fmt.Errorf("%w. Could not confirm support for automatic recovery. Check source services manually before retrying", copyErr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := client.recoverLiveCutover(ctx, o.job, attempt, at); err != nil {
		return fmt.Errorf("%w. Could not confirm source service recovery: %v. Check the source before retrying", copyErr, err)
	}
	if ok, text := o.waitServicesBack(); text != "" {
		if ok {
			// The old server is back in service: let its job carry on
			// replicating so it is truthfully running again (rule 291).
			rerr := lcResumeAfterRecovery(func() error {
				rctx, rcancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer rcancel()
				return o.client.Action(rctx, o.job, "resume")
			}, time.Sleep, 6)
			if rerr == nil {
				return fmt.Errorf("%w. %s, and its replication carries on. Fix the copy problem, then choose Cut over again", copyErr, text)
			}
			return fmt.Errorf("%w. The source job is paused. %s. Resume replication before retrying", copyErr, text)
		}
		return fmt.Errorf("%w. The source job is paused. %s, then resume replication before retrying", copyErr, text)
	}
	return fmt.Errorf("%w. The source job is paused. Service recovery requested. Verify the source services and resume replication before retrying", copyErr)
}

// waitServicesBack reads the old server's services until every service the
// cutover stopped runs again, for up to lcServicesWait, and says what it
// found; "" when the agent cannot list services.
func (o *lcWindowsOps) waitServicesBack() (bool, string) {
	lister, ok := o.client.(interface {
		CutoverServices(context.Context) ([]replServiceInfo, error)
	})
	if !ok {
		return false, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	j, err := o.status(ctx)
	cancel()
	if err != nil {
		return false, ""
	}
	if len(j.Spec.StopServices) == 0 {
		return true, "The old server's agent opens its file shares and websites again"
	}
	names := j.Spec.StopServices
	if o.wasRunning != nil {
		// Only what ran before the cutover is started again.
		names = nil
		for _, n := range j.Spec.StopServices {
			if o.wasRunning[strings.ToLower(n)] {
				names = append(names, n)
			}
		}
		if len(names) == 0 {
			return true, "None of the services the cutover stops was running before it"
		}
	}
	deadline := time.Now().Add(lcServicesWait)
	text, done := "", false
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		rows, err := lister.CutoverServices(ctx)
		cancel()
		if err == nil {
			done, text = lcServiceSummary(acServiceMap(rows), names)
			if o.progress != nil {
				o.progress(text)
			}
			if done {
				return true, text
			}
		}
		if time.Now().After(deadline) {
			return done, text
		}
		time.Sleep(lcPoll)
	}
}

// finalWithin reports whether every drive finished its final copy within d
// (3.6.7: a cutover rebuilt after a restart, lcOffAlready).
func (o *lcWindowsOps) finalWithin(d time.Duration) bool {
	plan := o.a.vsPlanCopy()
	if plan == nil || lcBinding(plan) != lcBinding(o.plan) || vsReadyForPrepare(plan) != "" {
		return false
	}
	any := false
	for _, p := range plan.Pairs {
		if p.Dest == "" {
			continue
		}
		if !p.FinalOK || p.FinalAt.IsZero() || time.Since(p.FinalAt) > d || time.Since(p.FinalAt) < 0 {
			return false
		}
		any = true
	}
	return any
}

// copyFinalDrives makes the final copy of the letters, after the old
// server's services stopped; whether every drive has it is checked after.
func (o *lcWindowsOps) copyFinalDrives(letters []string) error {
	if len(letters) == 0 {
		return nil
	}
	for attempt := 0; attempt < 120; attempt++ {
		if o.plan == nil || lcBinding(o.a.vsPlanCopy()) != lcBinding(o.plan) {
			return errors.New("the drive plan changed before the final copy. Verify the job and target before continuing")
		}
		o.a.volsync.mu.Lock()
		busy := o.a.volsync.running
		o.a.volsync.mu.Unlock()
		if !busy {
			o.a.vsRunPassesWithTrigger(letters, true, "cutover")
			current := o.a.vsPlanCopy()
			if lcBinding(current) != lcBinding(o.plan) {
				return errors.New("the drive plan changed during the final copy")
			}
			if why := vsReadyForPrepare(current); why == "" || !strings.Contains(why, "being copied now") {
				return nil
			}
		}
		// A scheduled pass is running; wait for it, then copy once more.
		o.marksMu.Lock()
		o.passWait = fmt.Sprintf("A scheduled pass of the drives is still running; the final copy starts as soon as it ends (checked every 30 seconds, %s so far).", vsSpanText(time.Duration(attempt+1)*30*time.Second))
		o.marksMu.Unlock()
		time.Sleep(30 * time.Second)
		o.marksMu.Lock()
		o.passWait = ""
		o.marksMu.Unlock()
	}
	return errors.New("another copy of the drives kept running for an hour")
}

// Shutdown asks the old server to shut down and then waits until it is off:
// nothing of it answers (its agent, file sharing, remote desktop and RPC, on
// every address it had) on several checks in a row. Only then may this
// computer take its name and address. An old server that is still on after
// lcOffWait waits for a person before anything here changes (rule 305).
func (o *lcWindowsOps) Shutdown() error {
	o.sourceCutover, o.liveAttempt = time.Time{}, ""
	if o.plan == nil || lcBinding(o.a.vsPlanCopy()) != lcBinding(o.plan) {
		return errors.New("the drive plan changed before shutdown. Review the live job and the source services")
	}
	probe := o.sourceProbe()
	o.originalSource = probe
	if probe == nil {
		return errors.New("could not find the old server's address to confirm it turns off. Check the replication job's agent address, then choose Cut over again")
	}
	// A missed response alone must never authorize takeover. A retry of
	// the same plan can keep waiting for a previously acknowledged request.
	r := &o.a.livecut
	if !r.ShutdownAccepted() {
		// Every role service is still stopped, so the final copy is the
		// old server's last state (rule 298).
		o.stageName("roles", "")
		if err := o.a.lrGateBefore(o.client, o.agent, o.job, o.plan, true, o.progress); err != nil {
			// Rule 299: the cutover waits with the old server's services
			// stopped; a role check is never overridable.
			return lcGatePause("roles", "A server role is not ready for the shutdown", err)
		}
	}
	if !r.ShutdownAccepted() && vsFilesSystem(o.plan) {
		// Checked again right before the shutdown (rule 292): an old server
		// that is still on can start its services again.
		if o.progress != nil {
			o.progress("Checking that Windows here can swap the old server in at the restart.")
		}
		o.stageName("swap", "")
		reuse, err := o.a.sfGateBefore(o.job, true)
		o.noteReuse(reuse)
		if err != nil {
			return lcGatePause("swap", "Windows here cannot swap the old server in yet", err)
		}
	}
	o.loadPrepareAhead()
	if !r.ShutdownAccepted() {
		var actionErr error
		if err := o.lastDisks(); err != nil {
			return err
		}
		looked, err := o.lastLook()
		if err != nil {
			return err
		}
		r.AskShutdown(time.Now())
		for n := 0; n < lcShutdownTries; n++ {
			if n > 0 {
				d := lcBackoff(n)
				if o.progress != nil {
					o.progress(fmt.Sprintf("The old server did not answer the shutdown request (%v). Sending it again in %d seconds.", actionErr, int(d.Seconds())))
				}
				o.stage(lcStage{Name: "request-off", Done: int64(n), Total: lcShutdownTries, Unit: "attempts", EtaSec: int64(d.Seconds()), Detail: fmt.Sprintf("The old server did not answer the shutdown request (%v). Sending it again in %d seconds, attempt %d of %d.", actionErr, int(d.Seconds()), n+1, lcShutdownTries)})
				time.Sleep(d)
			} else {
				o.stage(lcStage{Name: "request-off", Done: 0, Total: lcShutdownTries, Unit: "attempts", Detail: fmt.Sprintf("Asking the old server's agent to shut it down (attempt 1 of %d).", lcShutdownTries) + lcOffRollback})
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			actionErr = o.client.Action(ctx, o.job, "shutdown")
			cancel()
			if actionErr == nil {
				break
			}
		}
		if actionErr != nil {
			if r.ShutdownTried() {
				// Continue the cutover after the request went unanswered:
				// the person was told to turn the old server off; only
				// confirm that nothing of it answers, as after a shutdown
				// by hand (BeforeTakeover).
				if o.progress != nil {
					o.progress("The old server does not take requests. Checking that it is off.")
				}
				note, err := o.offWait(probe, false)
				if err != nil {
					return o.noteBack(err)
				}
				o.note("shutdown", "It did not take the shutdown request; "+strings.ToLower(note[:1])+note[1:])
				return nil
			}
			r.MarkShutdownTried()
			return fmt.Errorf("the old server did not answer the shutdown request (%v), so it may still be on. This computer has not taken the old server's name or address yet. Make sure the old server is off (shut it down by hand if needed), then choose Continue the cutover: it checks that nothing of it answers before going on", actionErr)
		}
		r.AcceptShutdown()
		defer o.watchWhileItStops(looked)()
		defer o.watchLateDisks()()
	}
	// Rule 305: a window that ends while it still answers waits for a
	// person (Keep waiting, Force power off, I turned it off myself, Roll
	// back) instead of failing the step.
	note, err := o.offWait(probe, true)
	if err != nil {
		return o.noteBack(err)
	}
	o.note("shutdown", note)
	return nil
}

// lcOffPorts are what a running Windows server answers on: file sharing
// (the drive copies used it), RPC and remote desktop. The agent's own port
// is added from its address.
var lcOffPorts = []string{"445", "135", "3389"}

// wsaeConnRefused: a reset means something at that address is up.
const wsaeConnRefused = syscall.Errno(10061)

// sourceProbe returns a check of whether anything of the old server still
// answers, or nil when none of its addresses is known. The addresses are
// read once, before the shutdown, so a DNS change later cannot hide it.
func (o *lcWindowsOps) sourceProbe() func() string {
	var hosts []string
	agentPort := strconv.Itoa(replAgentPort)
	if c := o.a.replConsole(); c != nil {
		if rec, ok := c.Record(o.agent); ok && rec.Address != "" {
			host, port, err := net.SplitHostPort(rec.Address)
			if err != nil {
				host = rec.Address
			} else if port != "" {
				agentPort = port
			}
			hosts = append(hosts, strings.Trim(host, "[]"))
		}
	}
	if o.plan != nil && o.plan.Source != "" {
		hosts = append(hosts, o.plan.Source)
	}
	ips := lcAddresses(hosts, func(host string) []string {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		addrs, _ := net.DefaultResolver.LookupHost(ctx, host)
		return addrs
	})
	if len(ips) == 0 {
		return nil
	}
	// The old server still answers: keep its adapters' hardware addresses
	// so a rollback can wake it from this console (rule 259).
	// A server that is off takes seconds for each address, so never wait.
	if c := o.a.replConsole(); c != nil {
		agent, known := o.agent, append([]string(nil), ips...)
		go func() {
			if macs := lmArpMACs(known); len(macs) > 0 {
				lmSavePower(c.path, agent, known, macs, time.Now())
			}
		}()
	}
	ports := append([]string{agentPort}, lcOffPorts...)
	return func() string { return lcAnswering(ips, ports, agentPort) }
}

// lcAnswering tries every address and port at once and names what answered:
// a connection or a refusal both mean the computer is up.
func lcAnswering(ips, ports []string, agentPort string) string {
	type door struct{ ip, port string }
	var doors []door
	for _, ip := range ips {
		for _, port := range ports {
			doors = append(doors, door{ip, port})
		}
	}
	hits := lcWhoAnswers(doors, func(d door) bool {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(d.ip, d.port), 4*time.Second)
		if conn != nil {
			conn.Close()
		}
		var errno syscall.Errno
		return err == nil || errors.As(err, &errno) && errno == wsaeConnRefused
	}, lcAnswerGrace)
	if len(hits) == 0 {
		return ""
	}
	names := map[string]string{agentPort: "the agent", "445": "file sharing", "135": "RPC", "3389": "remote desktop"}
	seen := map[string]bool{}
	var parts []string
	for _, h := range hits {
		text := names[h.port] + " on " + h.ip
		if !seen[text] {
			seen[text] = true
			parts = append(parts, text)
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

func (o *lcWindowsOps) BeforeTakeover(step string) error {
	if o.plan == nil || o.job == "" || lcBinding(o.a.vsPlanCopy()) != lcBinding(o.plan) {
		return errors.New("the live drive plan has changed. Check the source, job and destination before retrying")
	}
	if vsFilesSystem(o.plan) {
		if r := o.a.sfLoadRecord(); sfReady(r) && r.Job != o.job {
			return errors.New("a different job has already prepared Windows. Review the existing boot entry first")
		}
	} else if r := o.a.bhLoadRecord(); r != nil && !r.Removed && r.Job != o.job {
		return errors.New("a different job has already prepared a boot disk. Review the existing boot entry first")
	}
	if step == "restart" && !o.Prepared() {
		return errors.New("this job no longer has a prepared boot entry. Check the target before restarting")
	}
	if o.originalSource == nil {
		o.originalSource = o.sourceProbe()
		if o.originalSource == nil {
			return errors.New("could not verify the original server address. Make sure the old server is off and does not answer on the network, then continue")
		}
		// Prepare changes nothing on the network, so after one quiet check
		// the others run beside it. The restart waits for them. Without a
		// restart step a person restarts, and all of them come first.
		if step == "prepare" && o.plan.Restart {
			o.stageName("guard", "Checking that nothing of the old server answers.")
			if first := time.Now(); o.originalSource() == "" {
				o.offMore = lcOffRest(o.originalSource, first, lcOffEvery, time.Sleep, time.Now)
				return nil
			}
		}
		// Manual shutdown or a retry after preparation failed. Only observe
		// the source. Never send a second shutdown from this step.
		if o.progress != nil {
			o.progress("Waiting for the original server to be turned off.")
		}
		_, err := o.guardWait(false, time.Time{})
		return o.noteBack(err)
	}
	if step == "prepare" && o.offMore != nil {
		return nil // the other checks run beside it (rule 441)
	}
	o.stageName("guard", "Checking once more that nothing of the old server answers before this server takes its place.")
	more := o.offMore
	o.offMore = nil
	return o.noteBack(lcOffSettle(more, o.originalSource, func(back time.Time) (string, error) { return o.guardWait(true, back) }, o.a.livecut.ConfirmOff))
}

func (o *lcWindowsOps) Prepared() bool {
	if vsFilesSystem(o.plan) {
		r := o.a.sfLoadRecord()
		return sfReady(r) && r.Job == o.job && !lcPrepStale(o.a.vsPlanCopy(), r.PreparedAt)
	}
	rec := o.a.bhLoadRecord()
	return rec != nil && !rec.Removed && rec.Job == o.job && !lcPrepStale(o.a.vsPlanCopy(), rec.PreparedAt)
}

// Rearm: with a restart step the restart does it, right before it happens.
func (o *lcWindowsOps) Rearm() error {
	if o.plan != nil && o.plan.Restart {
		return nil
	}
	return o.a.lcArmKept(o.job)
}

func (o *lcWindowsOps) Prepare() error {
	o.sourceCutover, o.liveAttempt = time.Time{}, ""
	lcPreparedHere.Store(o.job, true)
	if err := o.checkNICBinding(); err != nil {
		return err
	}
	o.stage(lcPrepareStage("check", ""))
	if err := o.a.lcDropOldPreparationNow(o.job); err != nil {
		return err
	}
	if o.a.livecut.Stopped() {
		return o.a.livecut.StopWhy() // before anything sets the next start (rule 676)
	}
	if vsFilesSystem(o.plan) {
		stop := lcTicker(o.prepareStage)
		defer stop()
		return o.a.sfPrepare(o.job)
	}
	_, copies, _, err := o.a.bhCopies()
	if err != nil {
		return err
	}
	name, m := bhJobCopy(copies, o.job)
	if m != nil {
		return errors.New(m.Text())
	}
	if status, m := o.a.bhStartPrepare(name); m != nil {
		_ = status
		return errors.New(m.Text())
	}
	deadline := time.Now().Add(lcPrepareWait)
	for time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		o.prepareStage()
		o.a.boothere.mu.Lock()
		running, lastErr := o.a.boothere.running, o.a.boothere.lastErr
		o.a.boothere.mu.Unlock()
		if running == "" {
			if lastErr != "" {
				return errors.New(lastErr)
			}
			if !o.Prepared() {
				return errors.New("the copy was checked but no boot entry was made")
			}
			return nil
		}
	}
	return errors.New("preparing the copy did not finish within 2 hours")
}

func (o *lcWindowsOps) Restart() error {
	restart, files := o.a.bhRestart, vsFilesSystem(o.plan)
	if o.plan == nil { // a failover whose plan is gone (rule 702)
		rec := o.a.sfLoadRecord()
		files = sfReady(rec) && rec.Job == o.job
	}
	if files {
		o.stageName("restart", "Asking Windows to restart. Windows Recovery then swaps the old server in and the moved server starts; the after-cutover checks confirm it.")
		restart = o.a.sfRestart
	} else {
		o.stageName("restart", "Asking Windows to restart from the copy of the old server's system disk; the after-cutover checks confirm the moved server.")
	}
	if o.a.serviceMode {
		// A console on another computer still has to hear that the cutover
		// is done (rule 441), so finishRestart asks for the restart.
		o.restartLast = restart
		return nil
	}
	if m := restart(lcRestartDelay); m != nil {
		return errors.New(m.Text())
	}
	return nil
}

// finishRestart restarts this computer once the consoles that follow the
// cutover have its last report, or after lcReportWait.
func (o *lcWindowsOps) finishRestart(log func(string)) {
	restart, r := o.restartLast, &o.a.livecut
	v := r.View()
	if restart == nil || v == nil || !v.Done {
		return
	}
	if lcWaitTold(func() bool { return o.a.lcReports.Told(v.Started) }, lcReportWait, time.Sleep, time.Now) {
		log("The application that follows this cutover has its last report. Windows restarts in 10 seconds.")
	} else {
		log("Not every application that followed this cutover fetched its last report" + o.a.lcReports.Missing() + ". Windows restarts in 10 seconds.")
	}
	if now := r.View(); now == nil || !now.Done || !now.Started.Equal(v.Started) || !now.RolledBack.IsZero() {
		log("The cutover was rolled back, so this computer does not restart.")
		return
	}
	if m := restart(lcRestartDelay); m != nil {
		log("The restart failed: " + m.Text())
		r.RestartFailed(m.Text())
	}
}

func lcExt(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i:]
	}
	return ""
}

// lcBoundPlan is the data drives' plan when it belongs to this job.
func (a *application) lcBoundPlan(agent, job string) *vsPlan {
	plan := a.vsPlanCopy()
	if plan == nil || job == "" || plan.Job != job {
		return nil
	}
	if plan.Agent != agent && agent != "" {
		// The agent's record changed (updated or paired again): the drives
		// belong to the job, so they follow it to the record that reports it.
		a.volsync.mu.Lock()
		if p := a.vsLoadLocked(); p != nil && p.Job == job {
			p.Agent = agent
			a.vsSaveLocked()
		}
		a.volsync.mu.Unlock()
		plan.Agent = agent
	}
	return plan
}

// lcOffAsk is how long an old server that was seen off is asked whether it
// is on again. On a local network it answers at once.
const lcOffAsk = 5 * time.Second

// lcHeldCutover is the record of a job's cutover where it runs: on the
// chosen Target Service, asked just now or as last read, or here.
func (a *application) lcHeldCutover(ctx context.Context, targetID, job string) *lcView {
	mine := func(info *replTargetInfo) *lcView {
		if info == nil || info.LiveCut == nil || info.LiveCut.Job != job {
			return nil
		}
		return info.LiveCut
	}
	if targetID = strings.TrimSpace(targetID); targetID != "" {
		targets := a.replTargets()
		if targets == nil {
			return nil
		}
		if client, err := targets.Client(targetID); err == nil {
			ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
			info, ierr := client.Info(ictx)
			cancel()
			if ierr == nil {
				return mine(&info)
			}
		}
		for _, row := range targets.List() {
			if row.ID == targetID {
				return mine(row.Live.Info)
			}
		}
		return nil
	}
	if client, ok := a.localTargetServiceClient(); ok {
		ictx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if info, err := client.Info(ictx); err == nil && info.LiveCut != nil {
			return mine(&info)
		}
	}
	return a.lcViewNow()
}

// startLiveCutover runs the whole cutover in the background. It is a
// critical operation: closing and update install wait for it.
func (a *application) startLiveCutover(client replAgentAPI, agent, job string, plan *vsPlan, rehearse, offStayed bool, verify ...string) error {
	a.volsync.nativeGate.RLock()
	defer a.volsync.nativeGate.RUnlock()
	if a.nativeTargetHeld() {
		return errors.New(nativeHeld)
	}
	if !isAdministrator() {
		return errors.New("the cutover switches this computer to the copy, which needs administrator rights; start the application as an administrator")
	}
	if rehearse {
		return errors.New("rehearsals run only on the source agent. Update the console and source before rehearsing")
	}
	if entry := a.jobDNS().Get(agent, job); entry != nil && entry.Settings.Enabled {
		copied := *plan
		copied.DNS = true
		plan = &copied
	}
	a.growGate.mu.Lock()
	defer a.growGate.mu.Unlock()
	if a.growGate.hold != nil {
		return errors.New("the target is expanding a drive. Wait for verification before cutting over")
	}
	took := lcPartTimes(func(line string) { a.jobLog(job, "%s", line) }, "Live cutover request", time.Now)
	a.lcResume(&lcWindowsOps{a: a, client: client, agent: agent, job: job, plan: plan})
	took("reading the cutover's record")
	if len(lcCarried(a.livecut.View(), agent, job)) > 0 || a.lcPreparedFor(job) {
		wait := 15 * time.Second
		if lcShutdownSeen(a.livecut.View(), agent, job) {
			wait = lcOffAsk
			if offStayed {
				// The console asked it a moment ago, and its ports are
				// checked again before anything takes its place.
				wait = 2 * time.Second
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		view, err := (&lcWindowsOps{client: client, job: job}).status(ctx)
		cancel()
		took("asking whether the old server is on again")
		state := ""
		if err == nil {
			state = view.Status.State
		}
		if lcReplicates(state) || state == replStatePaused {
			if err := a.lcDropOldPreparation(client, job); err != nil {
				return err
			}
		}
		again, why := lcCarriedState(a.livecut.View(), agent, job, state, view.Status.CutoverAt, offStayed)
		if why != "" {
			return errors.New(why)
		}
		if again {
			a.vsLog("Live cutover: the old server's job runs again since the stopped cutover, so every step runs again.")
			a.livecut.rolledBack(agent, job, time.Now())
		}
	}
	a.volsync.mu.Lock()
	hasPassword := a.volsync.signIns.Usable(plan, a.volsync.password, time.Now())
	a.volsync.mu.Unlock()
	carried := lcCarried(a.livecut.View(), agent, job)
	if why := lcPasswordNeeded(plan, a.serviceMode, hasPassword, carried["drives"]); why != "" {
		return errors.New(lcPasswordWaits(why, lcDownCarried(a.livecut.View(), agent, job)))
	}
	// The record of a finished cutover ends here, and with it the only proof
	// that the moved server used these drives when nothing was prepared.
	if v := a.livecut.View(); v != nil && v.Done {
		a.vsDropOldMarks(job)
	}
	a.vsMarkRecompare()
	sureOff := carried["shutdown"] && lcSureOff(a.livecut.View(), agent, job)
	if err := a.livecut.Begin(agent, job, plan, time.Now()); err != nil {
		return err
	}
	if !a.beginCriticalOperation() {
		a.livecut.mu.Lock()
		a.livecut.view.Running, a.livecut.view.Error = false, "An update is being installed."
		a.livecut.saveLocked()
		a.livecut.mu.Unlock()
		return errors.New("an update is being installed; try again after it finishes")
	}
	choice := ""
	if len(verify) > 0 {
		choice = verify[0]
	}
	mode := vsVerifyFor(choice, a.vsPlanCopy())
	if drives := vsRecompareDrives(a.vsPlanCopy()); choice == "" && len(drives) > 0 {
		a.vsLog("Live cutover: the moved server used %s before the rollback, so every file is compared first, while the old server still runs.", strings.Join(drives, ", "))
	}
	a.livecut.SetFinalVerify(mode)
	timed, began := a.lcTimeStarted(agent, job), time.Now()
	ops := &lcWindowsOps{a: a, client: client, agent: agent, job: job, plan: plan, sureOff: sureOff, verify: mode, verifyAuto: strings.TrimSpace(choice) == ""}
	took("checking and saving the cutover's start")
	go func() {
		defer a.endCriticalOperation()
		defer a.bhDropAhead()
		log := func(line string) { a.jobLog(job, "Live cutover of %s: %s", plan.Source, line) }
		a.livecut.Run(ops, log, time.Now)
		if v := a.livecut.View(); v != nil && !v.Done {
			// Rule 447: one that did not finish leaves this computer's next
			// start alone. Continue the cutover arms it again.
			a.lcDisarmKept(job)
		}
		if a.livecut.RolledBackNow() {
			// Rolled back while it ran: what it prepared last goes too.
			if note := a.lmCleanTarget(job); note != "" {
				log(note)
			}
		}
		ops.finishRestart(log)
		a.lcTimeFinish(timed, began)
	}()
	return nil
}

// lcAttach keeps the live cutover's record in this application's data
// folder and shows a cutover the last run left unfinished (rule 293).
func (a *application) lcAttach() {
	a.livecut.Attach(lcFileName(a.update.appDataRoot), time.Now())
	// Rule 306: the checks made ahead of a cutover run where the plan is.
	a.ahStart()
	// Rule 386: a cutover at a set time starts here too.
	a.lcTimeStart()
}

// lcCuttingAgents lists the agents whose server is in a live cutover now,
// on this computer or on a paired Target Service: their agent is not
// updated by itself until it ends (an update restarts the agent, which ends
// the final round, the shadow copies of the last drive copy and the
// shutdown's checks).
func (a *application) lcCuttingAgents() map[string]bool {
	out := map[string]bool{}
	if held, agent := a.livecut.Held(); held && agent != "" {
		// A cutover waiting for a person (rule 299) holds the agent too.
		out[agent] = true
	}
	if t := a.replTargets(); t != nil {
		for _, row := range t.List() {
			if info := row.Live.Info; info != nil && info.LiveCut != nil && (info.LiveCut.Running || info.LiveCut.Paused != nil && !info.LiveCut.Done && info.LiveCut.RolledBack.IsZero()) && info.LiveCut.Agent != "" {
				out[info.LiveCut.Agent] = true
			}
		}
	}
	return out
}

// targetCuttingNow says whether a paired Target Service was cutting over when
// it was last heard, within the hour: a target that restarts at the end of a
// cutover does not answer for a while (rule 378).
func (a *application) targetCuttingNow(now time.Time) bool {
	t := a.replTargets()
	return t != nil && lcTargetsCutting(t.List(), now)
}

// lcRestartsFor is how long after its cutover a target may still restart.
const lcRestartsFor = 20 * time.Minute

func lcTargetsCutting(rows []replTargetRow, now time.Time) bool {
	for _, row := range rows {
		if info := row.Live.Info; info != nil && info.LiveCut != nil {
			if info.LiveCut.Running && now.Sub(row.Live.LastContact) < time.Hour {
				return true
			}
			// A target restarts more than once at the end: again when it
			// takes over the old server's name and address (rule 378).
			if info.LiveCut.Done && !info.LiveCut.Finished.IsZero() && now.Sub(info.LiveCut.Finished) < lcRestartsFor {
				return true
			}
		}
	}
	return false
}

// Message box flags for the close question.
const (
	lcMBYesNo      = 0x00000004
	lcMBDefButton2 = 0x00000100
)

// isClosing says whether the application is already closing.
func (a *application) isClosing() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closing
}

// lcCloseText is what closing during a live cutover says, or "".
func (a *application) lcCloseText() string {
	if running, _ := a.livecut.Running(); running {
		return "A live cutover is running. Closing stops it at the current step; the old server's services may stay stopped until it carries on. When the application opens again it shows where the cutover stopped and offers Continue the cutover."
	}
	if a.mbCuttingOver() {
		return "A migration plan is cutting over a VM. Closing stops it; the source VM may be left shut down. When the application opens again the VM shows the cutover as stopped, so check the source VM and cut over again."
	}
	return ""
}

// mbCuttingOver says whether a migration plan cuts a VM over now.
func (a *application) mbCuttingOver() bool {
	a.mu.Lock()
	runner := a.plans.runner
	a.mu.Unlock()
	if runner == nil {
		return false
	}
	_, cutovers := runner.CopyActivity()
	return cutovers > 0
}

// reportDrives sends the drives step's per-drive progress every two seconds
// until the returned stop is called, and once more then (rule 294).
func (o *lcWindowsOps) reportDrives(since time.Time) func() {
	if o.drives == nil {
		return func() {}
	}
	send := func() {
		plan := o.a.vsPlanCopy()
		if plan != nil && lcBinding(plan) == lcBinding(o.plan) {
			o.marksMu.Lock()
			marks := append([]lcDriveMark(nil), o.marks...)
			o.marksMu.Unlock()
			drives := lcDrivesWithMarks(lcDrivesFor(plan, since, time.Now().UTC()), marks)
			o.drives(drives)
			o.marksMu.Lock()
			wait := o.passWait
			o.marksMu.Unlock()
			if wait != "" {
				o.stage(lcStage{Name: "copying", Detail: wait})
			} else if st, ok := lcDrivesStage(drives); ok {
				o.stage(st)
			}
		}
	}
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				send()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			<-finished
			send()
		})
	}
}

// verifyEverything is the cutover's "Verify everything first" choice
// (rule 294): before any service of the old server stops, every drive is
// compared whole and, for the files method, every item's permissions are
// checked. Each complete pass records a fresh journal checkpoint, so the
// final copy after the stop holds only what changed since.
func (o *lcWindowsOps) verifyEverything(letters []string) error {
	start := time.Now().UTC()
	deadline := time.Now().Add(48 * time.Hour)
	idle := 0
	for {
		if o.plan == nil || lcBinding(o.a.vsPlanCopy()) != lcBinding(o.plan) {
			return errors.New("the drive plan changed while every file was compared. Nothing was stopped or changed. Check the drives, then Cut over again")
		}
		plan := o.a.vsPlanCopy()
		var left []string
		for _, p := range plan.Pairs {
			if p.Dest == "" || !containsFold(letters, p.Letter) {
				continue
			}
			if p.State == "done" && !p.LastOK.Before(start) && p.LastOK.Equal(p.LastPass) {
				continue
			}
			if !p.LastPass.Before(start) && p.State != "running" {
				why := strings.TrimSpace(vmNonEmpty(p.Error, p.Note))
				if why == "" {
					why = "it did not finish"
				}
				return fmt.Errorf("comparing every file of %s: before the cutover stopped: %s. Nothing was stopped or changed. Fix it and Cut over again, or choose to verify after the restart", strings.ToUpper(p.Letter), strings.TrimSuffix(why, "."))
			}
			left = append(left, p.Letter)
		}
		if len(left) == 0 {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("comparing every file before the cutover took more than 48 hours. Nothing was stopped or changed")
		}
		if o.progress != nil {
			o.progress(fmt.Sprintf("Comparing every file of %s while the old server still runs (Verify everything first). Nothing is stopped yet.", strings.Join(lcUpperLetters(left), ", ")))
		}
		o.stage(lcStage{Name: "verify-first", Done: int64(len(letters) - len(left)), Total: int64(len(letters)), Unit: "drives", StartedAt: start, Detail: fmt.Sprintf("Comparing every file of %s while the old server still runs; nothing is stopped yet.", strings.Join(lcUpperLetters(left), ", "))})
		o.a.volsync.mu.Lock()
		busy := o.a.volsync.running
		if o.a.volsync.walkNext == nil {
			o.a.volsync.walkNext = map[string]bool{}
		}
		for _, l := range left {
			o.a.volsync.walkNext[strings.ToUpper(l)] = true
		}
		o.a.volsync.mu.Unlock()
		if !busy {
			stop := o.reportCompare(len(letters)-len(left), len(letters), left, start)
			o.a.vsRunPassesWithTrigger(left, false, "verify")
			stop()
			if live := o.a.vsPlanCopy(); live != nil && !lcAnyPassSince(live, left, start) {
				idle++
				if idle >= 3 {
					return errors.New("the drive copies did not start, so every file could not be compared before the cutover. Nothing was stopped or changed. Check that the job is running (not paused) and Cut over again")
				}
				time.Sleep(10 * time.Second)
			}
			continue
		}
		time.Sleep(30 * time.Second)
	}
	if o.progress != nil {
		o.progress("Every file matches. Checking ownership, access and auditing of every item while the old server still runs.")
	}
	// Rule 301: every item's security is compared (in bulk from the old
	// server's agent when it can) and fixed; what still differs is checked
	// again at the cutover, where it can pause, never only logged.
	return o.verifyFilesSel(false, true, nil, &lcCheckSel{shares: true, sweep: true})
}

// reportCompare keeps the stage at what the drives compared before the stop
// are doing, until the returned stop is called.
func (o *lcWindowsOps) reportCompare(done, total int, left []string, start time.Time) func() {
	quit, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-quit:
				return
			case <-ticker.C:
				plan := o.a.vsPlanCopy()
				if plan == nil {
					continue
				}
				text := "Comparing every file of " + strings.Join(lcUpperLetters(left), ", ") + " while the old server still runs; nothing is stopped yet."
				for _, p := range plan.Pairs {
					if containsFold(left, p.Letter) && p.State == "running" && p.Note != "" {
						text += " " + strings.ToUpper(p.Letter) + ": " + p.Note
					}
				}
				o.stage(lcStage{Name: "verify-first", Done: int64(done), Total: int64(total), Unit: "drives", StartedAt: start, Detail: text})
			}
		}
	}()
	return func() { close(quit); <-finished }
}

// lcAnyPassSince says whether any of the letters ran a pass since start.
func lcAnyPassSince(plan *vsPlan, letters []string, start time.Time) bool {
	for _, p := range plan.Pairs {
		if containsFold(letters, p.Letter) && (!p.LastPass.Before(start) || p.State == "running") {
			return true
		}
	}
	return false
}

// sendDriveChecks shows each drive's permission check on its card while
// the checks after the final copy run (rule 300).
func (o *lcWindowsOps) sendDriveChecks(since time.Time, marks []lcDriveMark, checks []lcCheck) {
	if o.drives == nil {
		return
	}
	plan := o.a.vsPlanCopy()
	if plan == nil || lcBinding(plan) != lcBinding(o.plan) {
		return
	}
	o.drives(lcDrivesWithChecks(lcDrivesWithMarks(lcDrivesFor(plan, since, time.Now().UTC()), marks), checks))
}

// lcCutoverStageName is the last sub-stage of the first step: a files
// job's agent only ends its replication; a disk job sends its last changes.
func lcCutoverStageName(plan *vsPlan) string {
	if vsFilesSystem(plan) {
		return "end"
	}
	return "round"
}

// cutoverStage shows what the old server's agent does in its cutover: the
// services it stops one by one, then the final round (a disk job's bytes,
// rate and time left) or the end of a files job's replication.
func (o *lcWindowsOps) cutoverStage(j replJobView, prevDone int64, prevAt time.Time) (int64, time.Time) {
	now := time.Now()
	if st, ok := lcServicesStage(j.Status.ServiceStop); ok && st.Done < st.Total && j.Status.ServiceStop.Failed == "" {
		o.stage(st)
		return prevDone, prevAt
	} else if ok && j.Status.ServiceStop.Failed == "" {
		o.stage(lcStage{Name: "services", Ran: true})
	}
	if j.Status.ServiceStop == nil && len(j.Spec.StopServices) > 0 && j.Status.CutoverAttempt == 0 {
		// An agent older than this console says only its message.
		o.stage(lcStage{Name: "services", Detail: vmNonEmpty(j.Status.Message, "Waiting for the old server's agent to stop "+strings.Join(j.Spec.StopServices, ", ")+".")})
		return prevDone, prevAt
	}
	if vsFilesSystem(o.plan) {
		o.stage(lcStage{Name: "end", Detail: vmNonEmpty(j.Status.Message, lcStageWait("end"))})
		return prevDone, prevAt
	}
	st := lcRoundStage(j, prevDone, prevAt, now)
	o.stage(st)
	return st.Done, now
}

func (a *application) lcLegacyPath() string {
	return filepath.Join(a.update.appDataRoot, "Replication", "Live-Cutover.json")
}

// lcResume gives a cutover started after an update or restart the steps an
// earlier run finished when livecut.json holds none (rule 293 keeps every
// cutover there): from 3.6.7's Live-Cutover.json, or, when an older version
// kept nothing, from what can be seen now (the old server answers nothing
// and every drive's final copy is recent).
func (a *application) lcResume(o *lcWindowsOps) {
	if o.plan == nil || a.livecut.View() != nil {
		return
	}
	now := time.Now()
	if data, err := os.ReadFile(a.lcLegacyPath()); err == nil {
		var saved lcLegacySaved
		if json.Unmarshal(data, &saved) == nil && saved.View.Agent == o.agent && saved.View.Job == o.job && a.livecut.RestoreLegacy(&saved, now) {
			_ = os.Remove(a.lcLegacyPath())
			a.vsLog("Live cutover: carrying on from the steps an earlier run finished (saved %s).", uiWhen(saved.Saved))
			return
		}
	}
	if !o.plan.Shutdown || !o.finalWithin(lcSavedMaxAge) {
		return
	}
	probe := o.sourceProbe()
	if probe == nil {
		return
	}
	for i := 0; i < lcOffChecks; i++ {
		if i > 0 {
			time.Sleep(lcOffEvery)
		}
		if what := probe(); what != "" {
			return
		}
	}
	if a.livecut.RestoreLegacy(lcOffAlready(o.agent, o.job, o.plan, lcBinding(o.plan), now), now) {
		a.vsLog("Live cutover: the old server answers nothing and every drive finished its final copy within the last %s, so the cutover carries on at Prepare.", lcSavedMaxAge)
	}
}
