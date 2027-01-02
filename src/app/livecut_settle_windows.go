//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// lcPreparedFor says whether this computer is prepared to start as the old
// server of the job.
func (a *application) lcPreparedFor(job string) bool {
	files, disk := a.sfLoadRecord(), a.bhLoadRecord()
	return sfReady(files) && files.Job == job || disk != nil && !disk.Removed && disk.Job == job
}

// vsPassWhyNot is lcPassWhyNot for this computer now.
func (a *application) vsPassWhyNot(plan *vsPlan) string {
	if plan == nil || plan.Job == "" {
		return ""
	}
	return lcPassWhyNot(plan, a.livecut.View(), a.lcPreparedFor(plan.Job), permIsNativeVHDBoot())
}

// lcRollbackProof asks the old server whether the cutover recorded here was
// rolled back (lcUnrecordedRollback). "" is a yes.
func (a *application) lcRollbackProof(parent context.Context, agent, job string) string {
	if permIsNativeVHDBoot() {
		return "This computer runs as the moved server."
	}
	console := a.replConsole()
	if console == nil {
		return "The old server is not in this computer's list."
	}
	client, err := console.Client(agent)
	if err != nil {
		return "The old server cannot be asked (" + err.Error() + ")."
	}
	return lcAskRollback(parent, client, a.livecut.View(), job, a.computerName)
}

func lcAskRollback(parent context.Context, client replAgentAPI, v *lcView, job, here string) string {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	src := lmReadState(ctx, client, job)
	view, err := (&lcWindowsOps{client: client, job: job}).status(ctx)
	if err != nil {
		src.Error = err.Error()
	}
	if v != nil && v.Job != job {
		v = nil
	}
	return lcUnrecordedRollback(v, src, view.Status, here)
}

// lcStartCopiesWhyNot is lcCopiesWhyNot after a rollback this computer was
// not told of is settled: with the old server's proof, its record is marked
// and its preparation removed, exactly as Roll back the move does.
func (a *application) lcStartCopiesWhyNot(ctx context.Context, plan *vsPlan) string {
	why := func() string {
		return lcCopiesWhyNot(a.livecut.View(), plan.Job, a.lcPreparedFor(plan.Job), permIsNativeVHDBoot())
	}
	first := why()
	if running, _ := a.livecut.Running(); first == "" || running {
		return first
	}
	if no := a.lcRollbackProof(ctx, plan.Agent, plan.Job); no != "" {
		return first + " " + no
	}
	note := a.lcCleanRolledBack(plan.Job)
	if a.lcPreparedFor(plan.Job) {
		return first + " " + note
	}
	a.vsLog("Live cutover: the old server confirmed that it was rolled back after the cutover recorded here. %s", note)
	return why()
}

// lcCleanRolledBack is lmCleanTarget once the old server is known to run
// again. A swap this computer restarted for a while ago is over then too, so
// its boot entry goes as well.
func (a *application) lcCleanRolledBack(job string) string {
	note := a.lmCleanTarget(job)
	if r := a.sfLoadRecord(); sfReady(r) && r.Job == job && !r.RestartAt.IsZero() && time.Since(r.RestartAt) > 10*time.Minute && !permIsNativeVHDBoot() {
		if m := a.sfUndo(); m != nil {
			return strings.TrimSpace(note + " " + m.Text())
		}
	}
	return note
}

// lcSettleRecord settles a cutover whose old server proves that it
// replicates again: a finished one is marked as rolled back, so the page
// stops calling it finished, and the drives whose copies ended with it are
// copied between rounds again (rule 752). It leaves a prepared computer to a
// person.
func (a *application) lcSettleRecord(ctx context.Context, plan *vsPlan) {
	v := a.livecut.View()
	if plan == nil || plan.Job == "" || v == nil || v.Job != plan.Job || a.lcPreparedFor(plan.Job) {
		return
	}
	took, ended := v.tookOver(), lcLastCopiesOver(plan, v)
	if !took && !ended || a.lcRollbackProof(ctx, plan.Agent, plan.Job) != "" {
		return
	}
	if took {
		if !a.livecut.rolledBack("", plan.Job, time.Now()) {
			return
		}
		a.lcTimeForget(plan.Agent, plan.Job)
		a.vsLog("Live cutover: the old server replicates again since the cutover recorded here, so that cutover is marked as rolled back.")
	}
	// The question above takes a while: a cutover started since keeps its marks.
	if running, _ := a.livecut.Running(); running || !ended {
		return
	}
	if a.vsEndFinal(plan.Job) {
		a.vsLog("Data drives: the old server replicates again after the last copy, so the drives are copied between rounds again.")
	}
}

// lcDropOldPreparation removes what an earlier, rolled back cutover left
// prepared on this computer before a new cutover starts: Prepare would
// otherwise be skipped, and the restart would use the old preparation. It
// needs the same proof, so a target that took over is never touched.
func (a *application) lcDropOldPreparation(client replAgentAPI, job string) error {
	if !a.lcPreparedFor(job) {
		return nil
	}
	no := "This computer runs as the moved server."
	if !permIsNativeVHDBoot() {
		no = lcAskRollback(context.Background(), client, a.livecut.View(), job, a.computerName)
	}
	if no != "" {
		return errors.New("this computer is still prepared from an earlier cutover, so nothing was started. " + no + " If the old server runs again, resume its job, wait for one finished round and cut over again. Otherwise choose Roll back the move first")
	}
	note := a.lcCleanRolledBack(job)
	if a.lcPreparedFor(job) {
		return errors.New("this computer is still prepared from an earlier cutover, and that could not be removed. Nothing was changed on the old server. " + note)
	}
	if v := a.livecut.View(); v != nil && v.Failover && v.Job == job {
		a.rmGoOn(v.Agent, job)
	}
	a.vsLog("Live cutover: %s", note)
	return nil
}

// lcDropOldPreparationNow does the same at the Prepare step, when the last
// copy of a drive is newer than what is prepared.
func (a *application) lcDropOldPreparationNow(job string) error {
	files, disk, plan := a.sfLoadRecord(), a.bhLoadRecord(), a.vsPlanCopy()
	if sfReady(files) && files.Job == job && lcPrepStale(plan, files.PreparedAt) {
		if m := a.sfUndo(); m != nil {
			return errors.New("this computer is still prepared from an earlier cutover. " + m.Text())
		}
	}
	if disk != nil && !disk.Removed && disk.Job == job && lcPrepStale(plan, disk.PreparedAt) {
		return errors.New("this computer still has a boot entry from an earlier cutover of this job (" + uiWhen(disk.PreparedAt) + "). Choose Roll back the move, then cut over again")
	}
	return nil
}

// lcGoOn goes on copying from an old server that came back before this
// computer started in its place (rule 710): what the failover prepared here
// is removed, and a job the monitor paused runs again. The first result is
// false when there is no such failover.
func (a *application) lcGoOn(ctx context.Context, agent, job string) (bool, *userMsg) {
	v := a.livecut.View()
	if !v.calledOff(job) {
		return false, nil
	}
	if agent == "" {
		agent = v.Agent
	}
	refuse := func(why string) (bool, *userMsg) {
		return true, &userMsg{Say: "The drive copies were not started. " + why, Do: "Check that the old server is on and its agent answers, then try again."}
	}
	if no := a.lcRollbackProof(ctx, agent, job); no != "" {
		return refuse(no)
	}
	note := a.lcCleanRolledBack(job)
	if a.lcPreparedFor(job) {
		return refuse(note)
	}
	a.rmGoOn(agent, job)
	a.jobLog(job, "Failover: the old server runs again, so copying from it goes on. %s", note)
	console := a.replConsole()
	if console == nil {
		return true, nil
	}
	client, err := console.Client(agent)
	if err != nil {
		return refuse(err.Error())
	}
	call, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	view, err := (&lcWindowsOps{client: client, job: job}).status(call)
	if err == nil && view.Status.State == replStatePaused {
		err = client.Action(call, job, "resume")
	}
	if err != nil {
		return true, &userMsg{Say: "This computer is ready to receive copies again, but the old server's job could not be resumed.", Do: "Choose Resume in its row.", Details: err.Error()}
	}
	return true, nil
}
