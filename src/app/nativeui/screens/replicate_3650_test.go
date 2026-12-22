package screens

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// carryTest is job j1 whose cutover stopped at Prepare after the old server
// was seen off, as rule 382's lab run.
func carryTest(t *testing.T) (*Replicate, *cpAPI, *ui.UI, uiThread, *RpJob) {
	t.Helper()
	r, a, u, q, j := newCpTest(t, true)
	r.state.Agents[0].Live.Reachable = false
	j.Status.State = "cutting-over"
	r.state.Readiness = map[string]RdyResult{"a1/j1": {Revision: "r1", Decision: "blocked"}}
	r.vs.Cutover = &LcView{Agent: "a1", Job: "j1", Error: "The cutover stopped.", Steps: []LcStep{
		{ID: "cutover", State: "done"}, {ID: "shutdown", State: "done"}, {ID: "prepare", Title: "Prepare the target server", State: "failed"}}}
	r.showPane()
	return r, a, u, q, j
}

func TestContinueAsksOnlyWhetherTheOldServerStayedOff(t *testing.T) {
	r, a, u, q, _ := carryTest(t)
	if r.tasks.Primary == nil || r.tasks.Primary.Text != "Continue the cutover…" {
		t.Fatalf("primary %+v", r.tasks.Primary)
	}
	r.tasks.Primary.OnClick()
	w := r.cut
	if w == nil || w.closed || w.d.Title != "Continue the cutover of SQL01 to HV01" || w.cut.Text != "Continue the cutover" {
		t.Fatalf("window %+v", w)
	}
	if w.offRow.Hidden || !w.tick.Hidden || !w.live.Hidden || !w.byHand.Hidden || !w.sched.Hidden || !w.rdy.Hidden || w.carryText.Hidden {
		t.Fatal("it shows what no longer applies, or not the question")
	}
	if !strings.Contains(w.carryText.Text, `carries on at "Prepare the target server"`) || !w.cut.Disabled || !strings.HasPrefix(w.why.Text, "Tick that the old server stayed off") {
		t.Fatalf("text %q disabled %v why %q", w.carryText.Text, w.cut.Disabled, w.why.Text)
	}
	r.showPane()
	if w.closed {
		t.Fatal("the window closed by itself while the old server is off")
	}
	w.stayed.Checked = true
	w.sync()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-continue")
	w.cut.OnClick()
	u.Layout()
	findButton(u.Overlays()[len(u.Overlays())-1].Widget, "Continue the cutover").OnClick()
	if !strings.HasPrefix(w.status.Text, "Checking that the old server is still off.") || !w.cut.Disabled {
		t.Fatalf("status %q disabled %v", w.status.Text, w.cut.Disabled)
	}
	q.drain(func() bool { return w.closed })
	c := posts(a, "cutover")
	if len(c) != 1 || c[0]["offStayed"] != true || c[0]["typed"] != "SQL01 to HV01" || c[0]["reviewed"] != "r1" || len(posts(a, "options")) != 0 {
		t.Fatalf("posted %v", a.posted())
	}
}

func TestContinueKeepsTheQuestionAfterARefusal(t *testing.T) {
	r, a, _, q, _ := carryTest(t)
	a.held = false
	r.openCutForm("a1", "j1")
	w := r.cut
	w.stayed.Checked = true
	w.act("cutover", map[string]any{"typed": "x", "offStayed": true})
	q.drain(func() bool { return !w.pass.box.Hidden })
	if w.closed || w.offRow.Hidden {
		t.Fatal("the question is gone after another refusal")
	}
}

func TestCutWindowStaysOpenWhenItsReadinessFails(t *testing.T) {
	r, _, _, _, j := newCpTest(t, true)
	r.openCutForm("a1", "j1")
	w := r.cut
	w.tick.Checked, w.shutdown.Checked = true, true
	r.state.Readiness = map[string]RdyResult{"a1/j1": {Decision: "blocked", Checks: []RdyCheck{{Title: "Latest sync", Status: "stale", Required: true}}}}
	r.showPane()
	if w.closed || !w.cut.Disabled || !strings.Contains(w.why.Text, "have not passed: latest sync") {
		t.Fatalf("closed %v disabled %v why %q", w.closed, w.cut.Disabled, w.why.Text)
	}
	j.Status.State = "cutting-over"
	r.showPane()
	if !w.closed {
		t.Fatal("it stays open although the cutover runs")
	}
}

func TestCutOverSaysAtOnceThatARoundRuns(t *testing.T) {
	r, _, _, _, j := newCpTest(t, true)
	j.Status.State = "syncing"
	r.openCutForm("a1", "j1")
	w := r.cut
	r.busy = true
	w.act("cutover", map[string]any{"typed": "x"})
	if !strings.Contains(w.status.Text, "Nothing was started") {
		t.Fatalf("status %q", w.status.Text)
	}
	r.busy = false
	w.act("cutover", map[string]any{"typed": "x"})
	if !strings.HasPrefix(w.status.Text, "A copy round is running.") {
		t.Fatalf("status %q", w.status.Text)
	}
}

func TestAFinishedCutoverKeepsItsProof(t *testing.T) {
	r, _, u, _, _ := newCpTest(t, true)
	cv := &LcView{Agent: "a1", Job: "j1", Done: true, Steps: []LcStep{{ID: "drives", State: "done", Checks: []LcCheck{{Title: "Every drive has its final copy", State: "passed", Detail: "E: copied at 7:49 AM."}}}}}
	u.Root = r.lcTimeline(cv, lcOpts{Agent: "a1", Job: "j1"})
	if !hasText(u.Root, "Final copy of the drives") {
		t.Fatal("no proof of the final copy")
	}
}

func TestATargetThatRestartsDuringItsCutover(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	j := r.state.Agents[0].Live.Jobs[0]
	tg := rpTargetForJob(r.state.Targets, j)
	if tg == nil {
		t.Fatal("no target")
	}
	tg.IsLocal, tg.Live.Reachable = false, false
	if tg.Live.Info == nil {
		t.Skip("the fixture's target has no info")
	}
	tg.Live.Info.LiveCut = &LcView{Agent: "a1", Job: "j1", Running: true, Steps: []LcStep{{ID: "restart", State: "running"}}}
	p := r.progressFor("a1", j, nil)
	if p.Word != "Target restarting or away" || !p.Hide || !strings.Contains(p.Line, "The last it said was: Restart.") {
		t.Fatalf("progress %+v", p)
	}
	u.Layout()
	nativeuitest.SVG(u, ui.Size{W: 1366, H: 768})
}

func TestAnAgentNotAskedYetIsBeingChecked(t *testing.T) {
	a := RpAgentRow{Name: "SQL01", Live: RpLive{Pending: true, Error: "Not checked since this application started."}}
	if st := rpAgentState(a); st.Text != "Checking…" || st.Tone != "" {
		t.Fatalf("state %+v", st)
	}
	r, _, _, _ := newRpTest(t)
	r.state.Agents[0].Live.Reachable, r.state.Agents[0].Live.Pending = false, true
	r.filter, r.view = "unreachable", "agents"
	for _, k := range r.rowKeys() {
		if k == "a|a1" {
			t.Fatal("an agent nobody asked yet counts as not answering")
		}
	}
}

func TestAnOldRecoveryPointNamesThePassword(t *testing.T) {
	r, _, _, _, j := newCpTest(t, false)
	j.Status.RecoveryPoint, j.RPOSeconds, j.Spec.RPOMinutes = "2026-12-21T10:00:00Z", 21600, 15
	j.Status.State = "idle"
	if got := rpJobAdvice(r.state.Agents[0], *j, r.passwordNeeded("a1", *j)); !strings.Contains(got, `wait for the password of SQL01\Administrator`) {
		t.Fatalf("advice %q", got)
	}
}

func TestTheNewestDrivePlanDecidesAboutThePassword(t *testing.T) {
	old, now := &VSPlan{Updated: "2026-12-21T10:00:00Z"}, &VSPlan{Updated: "2026-12-21T10:02:00Z"}
	if !vsPlanNewer(now, old) || vsPlanNewer(old, now) || vsPlanNewer(&VSPlan{}, old) {
		t.Fatal("the older reading wins")
	}
}

func TestNeedsShowDuringARound(t *testing.T) {
	n := Now(JobRow{Kind: "job", State: "syncing", StateText: "Syncing", Percent: 9, PasswordFor: `EXAMPLE\admin`, Reason: "Again."})
	if !n.Stack || n.Hint != "Password needed" || n.HintTitle != "Again." {
		t.Fatalf("now %+v", n)
	}
	if n = Now(JobRow{Kind: "job", State: "syncing", StateText: "Syncing", Percent: 9}); n.Hint != "" {
		t.Fatalf("hint %q", n.Hint)
	}
}

// slowRb holds each answer until the test lets it go.
type slowRb struct {
	*rbkAPI
	gate chan error
	hold bool
}

func (a *slowRb) Post(ctx context.Context, path string, body, out any) error {
	if a.hold && path == "/api/repl/livetarget-rollback" {
		if err := <-a.gate; err != nil {
			return err
		}
	}
	return a.rbkAPI.Post(ctx, path, body, out)
}

const rbkOld = `{"state":{"review":"r1","answering":true,"computer":"SQL01","jobState":"cut-over","version":"3.6.50"}}`

func openSlowRb(t *testing.T, state string) (*lmWin, *slowRb, uiThread) {
	t.Helper()
	b := &rbkAPI{state: state}
	w, _, q := openRb(t, b)
	s := &slowRb{rbkAPI: b, gate: make(chan error, 4), hold: true}
	w.r.api = s
	return w, s, q
}

func TestAQuietRollbackCheckLeavesTheButtons(t *testing.T) {
	w, s, q := openSlowRb(t, rbkOld)
	w.send("state", true)
	if w.rollb.Disabled || w.check.Disabled || w.isolated.Disabled {
		t.Fatal("the check every 15 seconds takes the buttons away")
	}
	w.call("rollback")
	if !w.rollb.Disabled || w.next != "rollback" {
		t.Fatal("a press during the check is not kept")
	}
	s.gate <- nil
	s.gate <- nil
	q.drain(func() bool { return w.sent == "rollback" })
	if w.sent != "rollback" {
		t.Fatal("the press was dropped")
	}
}

func TestARollbackPressIsNotSentAfterAChange(t *testing.T) {
	w, s, q := openSlowRb(t, rbkOld)
	w.send("state", true)
	w.call("rollback")
	s.state = strings.Replace(rbkOld, `"r1"`, `"r2"`, 1)
	s.gate <- nil
	q.drain(func() bool { return !w.busy })
	if w.sent != "" || !strings.HasPrefix(w.status.Text, "Nothing was sent:") || w.isolated.Checked {
		t.Fatalf("sent %q status %q", w.sent, w.status.Text)
	}
}

func TestOneFailedRollbackCheckIsNoChange(t *testing.T) {
	w, s, q := openSlowRb(t, rbkOld)
	for i, want := range []bool{true, false} {
		w.send("state", true)
		s.gate <- errors.New("no answer")
		q.drain(func() bool { return !w.busy })
		if w.isolated.Checked != want || (w.st != nil) != want {
			t.Fatalf("check %d: tick %v state %v", i, w.isolated.Checked, w.st)
		}
		if want && !strings.HasPrefix(w.status.Text, "The last check got no answer.") {
			t.Fatalf("status %q", w.status.Text)
		}
	}
	if !w.cleared {
		t.Fatal("it does not know that it cleared the answers")
	}
}

func TestAStepErrorStaysThroughTheNextCheck(t *testing.T) {
	w, s, q := openSlowRb(t, rbkOld)
	w.call("rollback")
	s.gate <- errors.New("The services did not start.")
	q.drain(func() bool { return !w.busy })
	w.send("state", true)
	s.gate <- nil
	q.drain(func() bool { return !w.busy })
	if w.status.Text != "The services did not start." || !w.isolated.Checked {
		t.Fatalf("status %q tick %v", w.status.Text, w.isolated.Checked)
	}
}

func TestTurnOnShowsOnlyWhenTheConsoleCan(t *testing.T) {
	a := &rbkAPI{state: strings.Replace(rbkOff, `"powerReady":true`, `"powerReady":true,"powerWay":"none"`, 1)}
	w, _, _ := openRb(t, a)
	if !w.power.Hidden || !hasText(w.steps, "Verify isolation, then turn it on where it runs") {
		t.Fatal("it offers to turn on a server it cannot reach")
	}
	w.bmc.Value = "192.0.2.9"
	w.draw()
	if w.power.Hidden || w.power.Disabled {
		t.Fatal("a typed iDRAC does not turn it on")
	}
}

func TestTheChecklistOpensOncePerSwitch(t *testing.T) {
	r, _, u, _, j := newCpTest(t, true)
	p := NewPlaces(nil)
	p.After = func(time.Duration, func()) {}
	r.Places = p
	j.Status.State = "cut-over"
	at := r.Now().Add(-time.Hour).Format(time.RFC3339)
	r.vs.Cutover = &LcView{Agent: "a1", Job: "j1", Done: true, Finished: at, Steps: []LcStep{{ID: "restart", State: "done"}}}
	r.checklistAfterSwitch("a1", "j1")
	if len(u.Overlays()) != 0 {
		t.Fatal("it opened before the remembered places were read")
	}
	p.ok = true
	r.checklistAfterSwitch("a1", "j1")
	if len(u.Overlays()) != 1 {
		t.Fatal("it did not open after the switch")
	}
	if seen, _ := p.Seen("rpco:a1|j1|lc|" + at); !seen {
		t.Fatal("the page's key was not kept")
	}
	u.Overlays()[0].Dismiss()
	u.Layout()
	n := len(u.Overlays())
	r.checklistAfterSwitch("a1", "j1")
	if len(u.Overlays()) != n {
		t.Fatal("it opened twice")
	}
}
