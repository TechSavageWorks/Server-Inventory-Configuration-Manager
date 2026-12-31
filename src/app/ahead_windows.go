//go:build windows

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"
)

// The orchestrator of the checks made ahead of the cutover (rule 306,
// ahead.go). It runs on the computer that holds a live-target job's drive
// plan (the console on the target, or its Target Service): once a minute
// it picks at most one due check (ahPick) and runs it to the end before
// the next, never during a cutover, a heavy one never beside a drive pass.

var (
	ahStores    sync.Map // path -> *ahStore
	ahStartOnce sync.Once
	ahPressCh   = make(chan struct{}, 1)
)

func (a *application) ahStore() *ahStore {
	a.sfUseRehearser()
	path := ahStorePath(a.update.appDataRoot)
	s, _ := ahStores.LoadOrStore(path, &ahStore{path: path})
	return s.(*ahStore)
}

// ahRehearsalInjects asks the Prepare rehearsal hook whether Prepare adds
// the boot disk's driver to the swap image.
func ahRehearsalInjects(job string) bool {
	r, err := lcPrepRehearse.prepareRehearsal(job)
	return err == nil && r.InjectsStorage
}

// sfSwapBasis fingerprints what a swap check rests on, read cheaply and
// without running anything: this computer's recovery configuration
// (ReAgent.xml, Winre.wim in System32\Recovery), its driver store and INF
// folder, its boot settings (the BCD hive's last write) and a pending
// restart. "" when nothing could be read.
func sfSwapBasis() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	h := sha256.New()
	n := 0
	stat := func(path string) {
		if fi, err := os.Stat(path); err == nil {
			fmt.Fprintf(h, "%s|%d|%d\n", strings.ToLower(path), fi.Size(), fi.ModTime().UTC().UnixNano())
			n++
		} else {
			fmt.Fprintf(h, "%s|-\n", strings.ToLower(path))
		}
	}
	stat(filepath.Join(root, "System32", "Recovery", "ReAgent.xml"))
	stat(filepath.Join(root, "System32", "Recovery", "Winre.wim"))
	stat(filepath.Join(root, "System32", "DriverStore", "FileRepository"))
	stat(filepath.Join(root, "INF"))
	key := func(path string) {
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			fmt.Fprintf(h, "hklm\\%s|-\n", strings.ToLower(path))
			return
		}
		defer k.Close()
		if info, err := k.Stat(); err == nil {
			fmt.Fprintf(h, "hklm\\%s|%d|%d\n", strings.ToLower(path), info.SubKeyCount, info.ModTime().UTC().UnixNano())
			n++
		}
	}
	key(`BCD00000000\Objects`)
	key(`SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending`)
	key(`SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired`)
	if n == 0 {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// ahStart starts the orchestrator once (from lcAttach, so both the
// application and its Target Service run it).
func (a *application) ahStart() {
	ahStartOnce.Do(func() {
		go func() {
			t := time.NewTicker(time.Minute)
			defer t.Stop()
			for {
				pressed := false
				select {
				case <-t.C:
				case <-ahPressCh:
					pressed = true
				}
				func() {
					defer func() { _ = recover() }()
					a.ahTick(pressed)
				}()
			}
		}()
	})
}

// ahPress records Check before cutover and wakes the orchestrator.
func (a *application) ahPress(agent, job string) {
	a.ahStore().Update(agent, job, func(j *ahJob) { j.Pressed = time.Now().UTC() })
	select {
	case ahPressCh <- struct{}{}:
	default:
	}
}

// ahCutoverHere says whether a live cutover of the job runs, waits for a
// person, or stopped part way on this computer (never rolled back).
func (a *application) ahCutoverHere(job string) bool {
	if running, _ := a.livecut.Running(); running {
		return true
	}
	v := a.livecut.View()
	if v == nil || v.Job != job || !v.RolledBack.IsZero() {
		return false
	}
	return !lcCopiedSince(v, a.ahJobStatus(v.Agent, job).LastStart, a.vsPlanCopy())
}

// ahJobState is the source job's state as this console last saw it.
func (a *application) ahJobState(agent, job string) string {
	return a.ahJobStatus(agent, job).State
}

func (a *application) ahJobStatus(agent, job string) replJobStatus {
	console := a.replConsole()
	if console == nil {
		return replJobStatus{}
	}
	rows, _ := console.Rows()
	for _, r := range rows {
		if r.ID != agent {
			continue
		}
		for _, j := range r.Live.Jobs {
			if j.Spec.ID == job {
				return j.Status
			}
		}
	}
	return replJobStatus{}
}

// ahTick runs at most one due check of this computer's plan.
func (a *application) ahTick(pressedNow bool) {
	plan := a.vsPlanCopy()
	if plan == nil || plan.Job == "" || plan.Native != nil {
		return
	}
	store := a.ahStore()
	rec := store.Get(plan.Agent, plan.Job)
	now := time.Now().UTC()
	pressed := pressedNow || !rec.Pressed.IsZero() && now.Sub(rec.Pressed) < 30*time.Minute
	a.volsync.mu.Lock()
	copying := a.volsync.running
	signIn := a.vsCanSignInLocked(plan)
	a.volsync.mu.Unlock()
	a.boothere.mu.Lock()
	busy := a.boothere.running != ""
	a.boothere.mu.Unlock()
	sfChecking.Lock()
	busy = busy || sfChecking.running
	sfChecking.Unlock()
	sched := ahSched{Now: now, CutoverRunning: a.ahCutoverHere(plan.Job), JobState: a.ahJobState(plan.Agent, plan.Job), Copying: copying, Busy: busy, Job: rec}
	roles := a.lrStore().Get(plan.Agent, plan.Job)
	read := time.Time{}
	if roles.Facts != nil {
		read = roles.Facts.Checked
	}
	due := []ahDue{
		ahDueSwap(plan, a.sfCheckLoad(), sfSwapBasis(), pressed, now),
		ahDueRoles(read, roles.Old || a.replConsole() == nil, pressed, now),
		ahDueJournal(plan, rec.Runs[ahKindJournal], pressedNow && rec.Runs[ahKindJournal].Started.Before(rec.Pressed), now),
		ahDuePerms(plan, pressed, now),
	}
	if !signIn {
		due = due[:2] // the other two read the old server's drives (rule 395)
	}
	d, _ := ahPick(sched, due, pressedNow)
	if d.Kind == "" {
		return
	}
	trigger := "schedule"
	if pressed {
		trigger = "pressed"
	}
	store.Update(plan.Agent, plan.Job, func(j *ahJob) {
		j.Runs[d.Kind] = ahRun{Started: time.Now().UTC(), Trigger: trigger}
	})
	a.jobLog(plan.Job, "Checks ahead of the cutover: %s (%s).", ahKindText(d.Kind), d.Why)
	outcome, err := a.ahRunKind(plan, d)
	store.Update(plan.Agent, plan.Job, func(j *ahJob) {
		r := j.Runs[d.Kind]
		r.Finished, r.Outcome = time.Now().UTC(), outcome
		if err != nil {
			r.Error = err.Error()
		}
		j.Runs[d.Kind] = r
	})
	if err != nil {
		a.jobLog(plan.Job, "Checks ahead of the cutover: %s did not finish: %v.", ahKindText(d.Kind), err)
	} else if outcome != "" {
		a.jobLog(plan.Job, "Checks ahead of the cutover: %s: %s", ahKindText(d.Kind), outcome)
	}
	if pressedNow {
		// Keep going through what a press made due, one at a time.
		select {
		case ahPressCh <- struct{}{}:
		default:
		}
	}
}

func ahKindText(kind string) string {
	switch kind {
	case ahKindSwap:
		return "the Windows swap check"
	case ahKindRoles:
		return "the server roles"
	case ahKindJournal:
		return "a refresh pass to record a journal checkpoint"
	case ahKindPerms:
		return "the permissions sweep"
	}
	return kind
}

// ahRunKind runs one check to its end.
func (a *application) ahRunKind(plan *vsPlan, d ahDue) (string, error) {
	switch d.Kind {
	case ahKindSwap:
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		c, err := a.sfCheckNow(ctx, false)
		if err != nil {
			return "", err
		}
		if why := sfCheckProblem(c, plan.Job, time.Now()); why != "" {
			return why, nil
		}
		return sfStorageCheck(c.Storage, c.WinRE, ahRehearsalInjects(plan.Job)).Detail, nil
	case ahKindRoles:
		console := a.replConsole()
		if console == nil {
			return "", errors.New("this computer has no console to read the old server's agent")
		}
		client, err := console.Client(plan.Agent)
		if err != nil {
			return "", err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		if _, err := a.lrReadNow(ctx, client, plan.Agent, plan.Job); err != nil {
			return "", err
		}
		return "read.", nil
	case ahKindJournal:
		check, err := a.vsCheckCopyJob(context.Background())
		if err != nil {
			return "", err
		}
		if a.ahCutoverHere(plan.Job) {
			return "", errors.New("a cutover started")
		}
		a.vsRunCheckedPasses(d.Letter, false, "scheduled", &check)
		after := a.vsPlanCopy()
		var left []string
		for _, L := range d.Letter {
			if p, ok := vsPairOf(after, L); ok && !vsFinalJournalLikely(p) {
				left = append(left, L+": ("+vsNoCheckpointWhy(p)+")")
			}
		}
		if len(left) > 0 {
			return "still no journal checkpoint on " + strings.Join(left, ", ") + ".", nil
		}
		return "journal checkpoint recorded.", nil
	case ahKindPerms:
		done := 0
		for _, L := range d.Letter {
			if a.ahCutoverHere(plan.Job) {
				break
			}
			if a.vsSecSweepRun(L, true) {
				done++
			}
		}
		return fmt.Sprintf("%d of %d drives compared.", done, len(d.Letter)), nil
	}
	return "", nil
}

// ahInputFor is readiness' ahead input for a live-target job.
func (a *application) ahInputFor(agent string, view replJobView, in rdyInput) *ahInput {
	if in.Plan == nil {
		return nil
	}
	out := &ahInput{Job: a.ahStore().Get(agent, view.Spec.ID), Verify: vsVerifyAfter}
	if rdyZero(in.TargetChecked) {
		out.Basis = sfSwapBasis()
	}
	if r, err := lcPrepRehearse.prepareRehearsal(view.Spec.ID); err == nil {
		out.Rehearsal = &r
	} else {
		out.RehearsalErr = err.Error()
	}
	// Measured steps: the job's last live cutover on the computer that ran it,
	// a paired target or this one, else the migration history (rule 290's
	// limits).
	last := a.livecut.View()
	if !rdyZero(in.TargetChecked) {
		if row, ok := a.recoveryTarget(view); ok && row.Live.Info != nil && row.Live.Info.LiveCut != nil {
			last = row.Live.Info.LiveCut
		}
	}
	ahMeasured(out, last, agent, view.Spec.ID)
	var past mhMigration
	if m, ok := mhStoreForDir(a.historyDataRoot()).Find("", agent, view.Spec.ID, "", "", ""); ok {
		past = *m
	}
	if start, _, ok := ceAppStages(past, ceContext{AgentJob: &view}); ok {
		out.Apps = &start
	}
	if out.ShutdownSec == 0 {
		if m := &past; len(m.Cutovers) > 0 {
			if sec, ok := ceCutoverPhaseMeasured(ceLatestUsableCutover(*m), mhPhaseTurnOffSource); ok {
				out.ShutdownSec = sec
			}
		}
	}
	ways, _, _ := a.lcPowerWays(agent, in.Plan.Source)
	out.PowerControl = len(ways) > 0
	return out
}

// ahRecordBMC records the old server's iDRAC or iLO address ahead of the
// cutover (rule 305's Force power off then offers it); the account is asked
// for only when it is used.
func (a *application) ahRecordBMC(agent, address string) error {
	address = strings.TrimSpace(address)
	if address == "" || strings.ContainsAny(address, " /\\@") || len(address) > 253 {
		return errors.New("type the controller's address, such as 192.0.2.10 or idrac-server1.example.com")
	}
	lcSaveBMC(lcBMCPath(a.update.appDataRoot), agent, lcBMCRecord{Address: address, At: time.Now().UTC()})
	return nil
}
