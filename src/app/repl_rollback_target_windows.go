//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// lcStopWait is how long a roll back waits for the cutover here to end; a
// check of the old server and a preparation both fit. lcCleanMu keeps the
// ended cutover and the roll back from cleaning up at once.
const lcStopWait = time.Minute

var lcCleanMu sync.Mutex

// lmCleanTarget runs after Roll back returned the old server to service
// (rule 291). When this computer is the target of that job's stopped live
// cutover and was prepared to start as the old server but has not restarted
// into it, the preparation is removed, so a later restart cannot bring up a
// second copy of a server that runs again; and the stopped cutover is marked
// rolled back, so the next Cut over runs every step again. It returns what
// it did, in plain words, for the dialog ("" when nothing here belonged to
// the job). Rule 344: a boot entry goes even after this computer started
// from the copy and was switched back, and a console whose target is
// another computer asks that target's service to run this.
func (a *application) lmCleanTarget(job string) string {
	if job == "" || permIsNativeVHDBoot() {
		return ""
	}
	a.lcDisarm(job)
	neverRan := a.lcNeverStarted(job)
	// Rule 441: a cutover of the job that still runs here ends first, or it
	// would restart this computer as soon as the old server goes off again.
	if a.livecut.StopFor(job) {
		a.vsLog("Live cutover: the move was rolled back, so the cutover that runs here ends.")
		for end := time.Now().Add(lcStopWait); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
			if running, _ := a.livecut.Running(); !running {
				break
			}
		}
	}
	lcCleanMu.Lock()
	defer lcCleanMu.Unlock()
	a.lcDisarm(job) // a cutover that ended just now may have set it again
	if neverRan {
		a.lcKeepNeverRan(job)
	}
	note, ends := "", ""
	if running, _ := a.livecut.Running(); running && a.livecut.Stopped() {
		ends = "The cutover here ends after the part it works on and does not restart this computer. "
	}
	if r := a.sfLoadRecord(); r != nil && !r.Removed && r.Job == job && r.RestartAt.IsZero() {
		if m := a.sfUndo(); m != nil {
			note = "This computer is still set to swap in the old server's files at its next restart (" + m.Say + "). Do not restart it; choose Roll back again as an administrator."
		} else {
			note = "This computer's preparation to start as the old server was removed, so restarting it keeps it as it is."
		}
	} else if rec := a.bhLoadRecord(); bhRollbackReleases(rec, job) {
		folder, _, receiver, err := a.bhCopies()
		if err == nil {
			_, err = a.bhScript("Undo", filepath.Join(folder, rec.Copy), rec.Entry, "", nil)
		}
		if err != nil {
			note = "This computer still has a boot entry that starts it as the old server (" + err.Error() + "). Do not restart it; choose Roll back again as an administrator."
		} else {
			rec.Removed = true
			_ = a.bhSaveRecord(*rec)
			if receiver != nil {
				receiver.Release(rec.Copies())
			}
			note = "This computer's boot entry for the old server's copy was removed, so restarting it keeps it as it is."
		}
	}
	if a.livecut.rolledBack("", job, time.Now()) { // job IDs are unique; the agent record may have been paired again
		if t := a.lcTimeNow(); t != nil {
			a.lcTimeForget(t.Agent, job)
		}
		if note != "" {
			note += " "
		}
		note += "The next Cut over runs every step again."
	}
	// Rule 344: the drives' final copy ended their passes; the old server
	// runs again, so they copy its changes between rounds again.
	if a.vsEndFinal(job) {
		if note != "" {
			note += " "
		}
		note += "The drive copies run again between rounds."
	}
	note = strings.TrimSpace(ends + note)
	if note != "" {
		a.vsLog("Live cutover: this computer was told that the move was rolled back. %s", note)
	}
	return note
}

// lcPreparedHere are the jobs this process prepared this computer for. A
// restart ends the process, so while it is here the computer cannot have
// started as the moved server since (rule 445).
var lcPreparedHere sync.Map

// lcUptime is how long this Windows has run.
var lcUptime = func() time.Duration {
	ms, _, _ := permGetTickCount64.Call()
	return time.Duration(ms) * time.Millisecond
}

// lcNeverStarted says whether this computer is known not to have started as
// the moved server of the job's last cutover. What it does not know counts as
// started: a person can restart a prepared computer by hand.
func (a *application) lcNeverStarted(job string) bool {
	v := a.livecut.View()
	if job == "" || v == nil || v.Job != job || v.Done && !lcWaitsForRestart(v) || permIsNativeVHDBoot() {
		return false
	}
	files, disk := a.sfLoadRecord(), a.bhLoadRecord()
	if files != nil && files.Job == job && !files.Removed && !files.RestartAt.IsZero() ||
		disk != nil && disk.Job == job && !disk.Removed && !disk.RestartAt.IsZero() {
		return false
	}
	if _, here := lcPreparedHere.Load(job); here {
		return true
	}
	// An application that was closed and opened again knows it from Windows,
	// which runs since before this computer was prepared (rule 673).
	now, up := time.Now(), lcUptime()
	if files != nil && files.Job == job && !files.Removed && lcSameStart(files.PreparedAt, now, up) ||
		disk != nil && disk.Job == job && !disk.Removed && lcSameStart(disk.PreparedAt, now, up) {
		return true
	}
	// Never prepared at all.
	return lcPrepareWaits(v) && !a.lcPreparedFor(job)
}

// lcArmedHere are the jobs this process set the next start for again.
var lcArmedHere sync.Map

// lcWaitsArmed says whether this computer waits to start as the moved server
// of the job and has not restarted since its next start was set for that. It
// may have restarted before, while its next start was its own Windows, so
// lcNeverStarted can't tell (rule 688).
func (a *application) lcWaitsArmed(job string) bool {
	if job == "" || permIsNativeVHDBoot() || !a.lcArmed(job) {
		return false
	}
	if a.lcNeverStarted(job) {
		return true
	}
	_, here := lcArmedHere.Load(job)
	now, up := time.Now(), lcUptime()
	if r := a.sfLoadRecord(); sfReady(r) && r.Job == job && !r.Disarmed {
		return lcArmedStill(r.ArmedAt, r.RestartAt, here, now, up)
	}
	r := a.bhLoadRecord()
	return r != nil && lcArmedStill(r.ArmedAt, r.RestartAt, here, now, up)
}

// lcKeepNeverRan keeps that on the records of what was prepared, so the next
// copies of the drives don't compare every file.
func (a *application) lcKeepNeverRan(job string) {
	if r := a.sfLoadRecord(); r != nil && r.Job == job && !r.Removed {
		r.NeverRan = true
		_ = a.sfSaveRecord(*r)
	}
	if r := a.bhLoadRecord(); r != nil && r.Job == job && !r.Removed {
		r.NeverRan = true
		_ = a.bhSaveRecord(*r)
	}
}

// lcDisarm takes the moved server off this computer's next start at once,
// with bcdedit alone. Removing the whole preparation runs a script, and
// PowerShell took 30 seconds to start in the lab (rule 445).
func (a *application) lcDisarm(job string) bool {
	entry := ""
	if r := a.sfLoadRecord(); r != nil && !r.Removed && r.Job == job && r.RestartAt.IsZero() {
		entry = r.Entry
	} else if r := a.bhLoadRecord(); bhRollbackReleases(r, job) {
		entry = r.Entry
	}
	if entry == "" {
		return false
	}
	if err := swapArmBoot(entry, false); err != nil {
		a.vsLog("Live cutover: the next start could not be set back at once (%v). Removing the preparation does it.", err)
		return false
	}
	a.vsLog("Live cutover: this computer's next start is its own Windows again.")
	return true
}

// lcDisarmKept does that for a preparation that stays, so the cutover can be
// continued: the restart sets the next start again (lcArmAgain).
func (a *application) lcDisarmKept(job string) {
	lcCleanMu.Lock()
	defer lcCleanMu.Unlock()
	if !a.lcPreparedFor(job) || !a.lcArmed(job) || !a.lcDisarm(job) {
		return
	}
	if r := a.sfLoadRecord(); sfReady(r) && r.Job == job {
		r.Disarmed = true
		_ = a.sfSaveRecord(*r)
	}
	if r := a.bhLoadRecord(); r != nil && r.Job == job && !r.Removed {
		r.Disarmed = true
		_ = a.bhSaveRecord(*r)
	}
}

// lcArmKept is the way back: this computer's next start is the moved server
// again. It is saved only when Windows took it.
func (a *application) lcArmKept(job string) error {
	lcCleanMu.Lock()
	defer lcCleanMu.Unlock()
	if r := a.sfLoadRecord(); sfReady(r) && r.Job == job && r.Disarmed {
		if m := lcArmAgain(r.Entry, &r.Disarmed); m != nil {
			return errors.New(m.Text())
		}
		r.ArmedAt = time.Now().UTC()
		lcArmedHere.Store(job, true)
		if err := a.sfSaveRecord(*r); err != nil {
			return err
		}
	}
	if r := a.bhLoadRecord(); r != nil && r.Job == job && !r.Removed && r.Disarmed {
		if m := lcArmAgain(r.Entry, &r.Disarmed); m != nil {
			return errors.New(m.Text())
		}
		r.ArmedAt = time.Now().UTC()
		lcArmedHere.Store(job, true)
		return a.bhSaveRecord(*r)
	}
	return nil
}

// lcArmed says whether this computer's next start would be the moved server
// of the job.
func (a *application) lcArmed(job string) bool {
	files, disk := a.sfLoadRecord(), a.bhLoadRecord()
	return sfReady(files) && files.Job == job && !files.Disarmed || disk != nil && !disk.Removed && disk.Job == job && !disk.Disarmed
}

// lcArmAgain sets the next start of a preparation that a stopped cutover had
// set back, right before the restart.
func lcArmAgain(entry string, disarmed *bool) *userMsg {
	if !*disarmed {
		return nil
	}
	if err := swapArmBoot(entry, true); err != nil {
		return &userMsg{Say: "Windows did not take the moved server as its next start.", Do: "Choose Continue the cutover to try again.", Details: err.Error()}
	}
	*disarmed = false
	return nil
}

// lcViewNow is the cutover's record with what this computer knows of itself.
func (a *application) lcViewNow() *lcView {
	v := a.livecut.View()
	if v != nil {
		v.NeverStarted, v.Armed = a.lcNeverStarted(v.Job), a.lcArmed(v.Job)
		v.Disarmed = !v.Armed && a.lcPreparedFor(v.Job)
	}
	return v
}

// vsEndFinal lets the drives of a job that was rolled back copy between
// rounds again, and reports whether any had ended its copies.
func (a *application) vsEndFinal(job string) bool {
	plan, resumed := a.vsPlanCopy(), false
	if plan == nil || job == "" || plan.Job != job {
		return false
	}
	for _, p := range plan.Pairs {
		if p.FinalOK || p.LastFinal {
			a.vsSetPair(p.Letter, func(q *vsPair) { q.FinalOK, q.LastFinal = false, false })
			resumed = true
		}
	}
	a.vsDropOldMarks(job)
	return resumed
}

// vsRanAsMoved is when this computer was last ready to start as a job's old
// server, zero when it never was. A person can restart it by hand, so being
// prepared counts, and so does a cutover that finished here.
func (a *application) vsRanAsMoved(job string) time.Time {
	var last time.Time
	if job == "" {
		return last
	}
	later := func(times ...time.Time) {
		for _, t := range times {
			if t.After(last) {
				last = t
			}
		}
	}
	if r := a.sfLoadRecord(); r != nil && r.Job == job && !r.NeverRan {
		later(r.PreparedAt, r.RestartAt)
	}
	if r := a.bhLoadRecord(); r != nil && r.Job == job && !r.NeverRan {
		later(r.PreparedAt, r.RestartAt)
	}
	if v := a.livecut.View(); v != nil && v.Job == job && v.Done {
		later(v.Finished)
	}
	return last
}

// vsDropOldMarks makes the next copy of every drive of a job compare every
// file when this computer ran as the moved server since its last one.
func (a *application) vsDropOldMarks(job string) {
	plan, ran := a.vsPlanCopy(), a.vsRanAsMoved(job)
	if plan == nil || plan.Job != job || ran.IsZero() {
		return
	}
	for _, p := range plan.Pairs {
		files, perms := vsDropMarksBefore(&p, ran)
		if say := vsDroppedMarksSay(p.Letter, files, perms); say != "" {
			a.vsSetPair(p.Letter, func(q *vsPair) { vsDropMarksBefore(q, ran) })
			a.vsLog("%s", say)
		}
	}
}

// vsMarkRecompare does it ahead of the next copy, so that the page and a
// cutover know that every file has to be compared (rule 389). While this
// computer is prepared or runs a cutover the drives' last copy counts.
func (a *application) vsMarkRecompare() {
	plan := a.vsPlanCopy()
	if plan == nil || plan.Job == "" || a.vsCuttingOver(plan) || a.lcPreparedFor(plan.Job) || permIsNativeVHDBoot() {
		return
	}
	a.vsDropOldMarks(plan.Job)
}

// vsPassPair is the pair a pass works with, a final copy's too, without what
// the moved server made worthless. It is asked at every pass: a rollback may
// have ended without this computer being told, or in an older version that
// kept the marks.
func (a *application) vsPassPair(p vsPair) vsPair {
	if plan := a.vsPlanCopy(); plan != nil {
		a.vsDropOldMarks(plan.Job)
		vsDropMarksBefore(&p, a.vsRanAsMoved(plan.Job))
	}
	return p
}

// lmCleanRemoteTarget asks the paired Target Service that received the job
// to do what lmCleanTarget does on its own computer (rule 344): a console
// whose target is another computer otherwise leaves that target's boot
// entry and its hold on the copy, so the copied disk never replicates
// again. It returns what happened, in plain words ("" when no paired target
// holds this job).
func (a *application) lmCleanRemoteTarget(console *replConsole, agentID, agent, job string) (note string, untold bool) {
	target, targets, found := a.lmTargetOf(console, agentID, agent, job)
	if !found {
		return "", false
	}
	if info := target.Live.Info; info != nil && !lmHasCapability(info.Capabilities, "rollback-release") {
		return "The target " + target.Name + " runs an older version and still holds the copy. Update its Target Service, then choose Roll back again.", false
	}
	client, err := targets.Client(target.ID)
	if err != nil {
		return "The target " + target.Name + " was not told about the rollback (" + err.Error() + "). " + lmUntoldSay, true
	}
	body, _ := json.Marshal(map[string]string{"job": job})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	status, _, raw, err := client.Proxy(ctx, http.MethodPost, "rolled-back", "", body)
	var answer struct {
		Note  string `json:"note"`
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &answer)
	if err == nil && status/100 != 2 {
		err = errors.New(firstNonEmpty(answer.Error, fmt.Sprintf("HTTP %d", status)))
	}
	if err != nil {
		return "The target " + target.Name + " was not told about the rollback (" + err.Error() + "). " + lmUntoldSay, true
	}
	go targets.RefreshOne(context.Background(), target.ID)
	if answer.Note == "" {
		return "", false
	}
	return "On " + target.Name + ": " + answer.Note, false
}

// lmTargetOf is the paired Target Service that received the job.
func (a *application) lmTargetOf(console *replConsole, agentID, agent, job string) (target replTargetRow, targets *replTargetConsole, found bool) {
	targets = a.replTargets()
	if targets == nil || console == nil || job == "" {
		return target, targets, false
	}
	var spec *replJobSpec
	if rows, _ := console.Rows(); rows != nil {
		for _, row := range rows {
			if row.ID != agentID {
				continue
			}
			for i := range row.Live.Jobs {
				if row.Live.Jobs[i].Spec.ID == job {
					s := row.Live.Jobs[i].Spec
					spec = &s
				}
			}
		}
	}
	if spec != nil {
		target, found = targets.FindByReceiver(spec.Receiver.Address, spec.Receiver.Thumbprint)
	}
	if !found {
		for _, row := range targets.List() {
			if row.Live.Info != nil && volSyncPlanMatchesJob(row.Live.Info.VolSyncPlan, agent, job) {
				target, found = row, true
				break
			}
		}
	}
	return target, targets, found
}

const lmUntoldSay = "It is told by itself when it answers, as long as this application stays open. Until then the job shows Finish the rollback."

// lmTellLater tells a target that did not answer during a rollback as soon
// as it does (rule 398). Until it knows, it holds the copy and its record
// says that the cutover finished.
func (a *application) lmTellLater(console *replConsole, agentID, agent, job string, at time.Time) {
	if at.IsZero() {
		return
	}
	if _, waiting := a.lmTelling.LoadOrStore(job, true); waiting {
		return
	}
	go func() {
		defer a.lmTelling.Delete(job)
		for end := time.Now().Add(24 * time.Hour); time.Now().Before(end); {
			time.Sleep(30 * time.Second)
			client, err := console.Client(agentID)
			if err != nil {
				return // no longer in the list
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			st := lmReadState(ctx, client, job)
			cancel()
			tell, stop := lmTellNow(st, at)
			if stop {
				return
			}
			if !tell {
				continue
			}
			note, untold := a.lmCleanRemoteTarget(console, agentID, agent, job)
			if untold {
				continue
			}
			a.replLog("The target of " + job + " was told about the rollback now that it answers. " + note)
			return
		}
	}()
}

func lmHasCapability(caps []string, want string) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}
