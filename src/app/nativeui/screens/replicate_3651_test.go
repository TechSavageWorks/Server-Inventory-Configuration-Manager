package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// jobOf is job j1's agent row and job after a change to the state.
func jobOf(t *testing.T, r *Replicate) (RpAgentRow, RpJob) {
	t.Helper()
	a, j, ok := r.job("a1", "j1")
	if !ok {
		t.Fatal("no job j1")
	}
	return a, j
}

func TestAMissedCutoverIsToldInTheRow(t *testing.T) {
	r, _, u, _, j := newCpTest(t, true)
	j.TimedCutover = &RpTimed{At: "2026-12-21T15:00:00Z", Missed: "2026-12-21T15:01:00Z", Problem: "the old server did not answer."}
	r.refresh()
	r.showPane()
	a, job := jobOf(t, r)
	n := r.rowNeed(a, job)
	if n.Hint != "Scheduled cutover not started" || !strings.Contains(n.Tip, " was not started: the old server did not answer. Review") {
		t.Fatalf("need %+v", n)
	}
	if rpCutAt(job) != "" {
		t.Fatal("a missed time still reads as set")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-cutover-missed")
	j.TimedCutover.Started = true
	_, job = jobOf(t, r)
	if n := r.rowNeed(a, job); n.Hint != "Scheduled cutover stopped" {
		t.Fatalf("started: %+v", n)
	}
	// A time the target still keeps shows as the job's cutover time.
	j.TimedCutover = &RpTimed{At: "2026-12-22T03:00:00Z"}
	j.Status.State = "paused"
	_, job = jobOf(t, r)
	if rpCutAt(job) == "" || !strings.HasPrefix(rpCutSays(job, r.Now(), ""), "Paused. The cutover on ") {
		t.Fatalf("says %q", rpCutSays(job, r.Now(), ""))
	}
}

func TestAnOlderTargetIsUpdatedFromItsJob(t *testing.T) {
	r, a, u, q, j := newCpTest(t, true)
	tg := &r.state.Targets[0]
	j.Spec.Receiver.Address = tg.Address
	tg.Live.Info.Version, tg.Live.Info.Capabilities = "3.6.20", []string{"volsync", "start-copies"}
	r.refresh()
	r.showPane()
	u.Layout()
	ag, job := jobOf(t, r)
	if n := r.rowNeed(ag, job); n.Fix != "Update target" || n.Hint != "" || n.Run == nil || !strings.Contains(n.Tip, "is version 3.6.20, older than this app") {
		t.Fatalf("need %+v", n)
	}
	b := findButtonUI(u, "Update target")
	if b == nil {
		t.Fatal("the details have no Update target")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-target-older")
	b.OnClick()
	r.updateTarget(tg.ID) // a second press while it runs sends nothing
	r.showPane()
	u.Layout()
	if b := findButtonUI(u, "Updating target…"); b == nil || !b.Disabled {
		t.Fatal("the details do not show the update")
	}
	q.drain(func() bool { return strings.Contains(r.note, "is updated.") })
	n := 0
	for _, p := range a.posted() {
		if p["computer"] == "192.0.2.20" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("pushed %d times: %v", n, a.posted())
	}
	// A cutover that runs keeps its target as it is.
	r.vs.Cutover = &LcView{Agent: "a1", Job: "j1", Running: true}
	_, job = jobOf(t, r)
	if c := r.rpLiveCutoverFor("a1", "j1"); c != nil && r.targetOlder("a1", job) != nil {
		t.Fatal("a target is offered an update during its cutover")
	}
}

func TestAnUntoldRollbackIsFinishedFromTheRow(t *testing.T) {
	r, _, _, _, j := newCpTest(t, true)
	j.Status.State, j.Status.CutoverDone = "paused", "2026-12-21T15:00:00Z"
	ag, job := jobOf(t, r)
	if r.rollbackUntold("a1", job) {
		t.Fatal("untold without a finished cutover on the target")
	}
	r.vs.Cutover = &LcView{Agent: "a1", Job: "j1", Done: true, Steps: []LcStep{{ID: "drives", State: "done"}}}
	_, job = jobOf(t, r)
	if n := r.rowNeed(ag, job); n.Hint != "Rollback not finished" || n.Fix != "Finish the rollback…" {
		t.Fatalf("need %+v", n)
	}
	if text, _ := r.rowAction("j|a1|j1"); text == "Cut over" {
		t.Fatal("Cut over is offered before the rollback is finished")
	}
	r.vs.Cutover.RolledBack = "2026-12-21T15:30:00Z"
	_, job = jobOf(t, r)
	if r.rollbackUntold("a1", job) {
		t.Fatal("a rollback the target knows still reads as untold")
	}
}
