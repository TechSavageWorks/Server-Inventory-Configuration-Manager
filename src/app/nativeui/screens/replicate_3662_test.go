package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// cutOnTarget puts a running cutover of job j1 on its remote target.
func cutOnTarget(t *testing.T, r *Replicate, cv *LcView, caps ...string) *RpTargetRow {
	t.Helper()
	tg := rpTargetForJob(r.state.Targets, r.state.Agents[0].Live.Jobs[0])
	if tg == nil || tg.Live.Info == nil {
		t.Fatal("no target in the fixture")
	}
	cv.Agent, cv.Job = "a1", "j1"
	tg.IsLocal, tg.Live.Reachable, tg.Live.Info.LiveCut, tg.Live.Info.Capabilities = false, true, cv, caps
	r.list.Selected = "j|a1|j1"
	r.refresh()
	r.showPane()
	return tg
}

func rpMotionOff(t *testing.T) {
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	t.Cleanup(func() { ui.Motion.Setting = was })
}

// Rule 447: Stop the cutover stands in the pane's head and asks the target.
func TestStopTheCutover(t *testing.T) {
	rpMotionOff(t)
	r, _, u, q := newRpTest(t)
	a := &cpAPI{rpAPI: r.api.(*rpAPI), held: true}
	r.api, r.ctx = a, &u.Ctx
	r.state.Agents[0].Live.Jobs[0].Status.State = "cutting-over"
	cv := &LcView{Running: true, Started: "2026-12-21T15:58:00Z", Steps: []LcStep{{ID: "drives", State: "running"}, {ID: "restart", State: "pending"}}}
	cutOnTarget(t, r, cv)
	if findButtonUI(u, "Stop the cutover") != nil {
		t.Fatal("offered by a target that is too old for it")
	}
	cutOnTarget(t, r, cv, "stop-cutover")
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-cut-stop")
	b := findButtonUI(u, "Stop the cutover")
	if b == nil {
		t.Fatal("no Stop the cutover")
	}
	b.OnClick()
	if b = findButtonUI(u, "Stopping…"); b == nil || !b.Disabled {
		t.Fatal("the press does not show")
	}
	q.drain(func() bool { s := r.lcStops[lcStopKey("a1", cv)]; return s != nil && s.ok })
	if p := posts(a, "stop"); len(p) != 1 || p[0]["job"] != "j1" || p[0]["agent"] != "a1" {
		t.Fatalf("posts %v", a.posted())
	}
	if v := r.lcStopPart("a1", cv); v == nil || v.Go || !strings.Contains(v.Text, "does not restart as the moved server") {
		t.Fatalf("after the answer: %+v", v)
	}
	// Not confirmed, and too late.
	r.lcStops[lcStopKey("a1", cv)] = &lcStopped{err: "no answer."}
	if v := r.lcStopPart("a1", cv); !v.Go || !v.Bad || !strings.HasPrefix(v.Text, "Not confirmed as stopped: no answer.") {
		t.Fatalf("after a failure: %+v", v)
	}
	cv.Steps[1].State = "running"
	if v := r.lcStopPart("a1", cv); v.Go || !strings.Contains(v.Text, "came too late") {
		t.Fatalf("while it restarts: %+v", v)
	}
	cv.Running, cv.Done = false, true
	if v := r.lcStopPart("a1", cv); v == nil || !strings.Contains(v.Text, "Roll back the move") {
		t.Fatalf("after the restart: %+v", v)
	}
}

// Rule 446: a silent target is not shown as still working.
func TestASilentTargetIsNotStillCuttingOver(t *testing.T) {
	rpMotionOff(t)
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	r.state.Agents[0].Live.Jobs[0].Status.State = "cutting-over"
	r.state.Agents[0].Live.TellsMoved, r.state.Agents[0].Live.Reachable = true, true
	cv := &LcView{Running: true, Started: "2026-12-21T15:40:00Z", DownSince: "2026-12-21T15:45:00Z", Steps: []LcStep{{ID: "restart", State: "running"}}}
	tg := cutOnTarget(t, r, cv, "stop-cutover")
	tg.Live.Reachable, tg.Live.LastContact = false, r.Now().Add(-time.Minute).Format(time.RFC3339)
	if r.lcAway("a1", cv) != nil {
		t.Fatal("a restart of a minute counts as lost")
	}
	tg.Live.LastContact = r.Now().Add(-5 * time.Minute).Format(time.RFC3339)
	r.refresh()
	r.showPane()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-cut-away")
	l := r.lcAway("a1", cv)
	if l == nil || !strings.Contains(l.Say, "answers, not the moved one") {
		t.Fatalf("lost %+v", l)
	}
	if p := r.progressFor("a1", r.state.Agents[0].Live.Jobs[0], nil); p.Word != "Cutover: no answer" {
		t.Fatalf("progress %+v", p)
	}
	if findButtonUI(u, "Check now") == nil || findButtonUI(u, "Stop the cutover") != nil {
		t.Fatal("it must offer Check now and nothing the target would have to answer")
	}
	if n := r.lcDownNote(cv, "a1", true, false); !strings.Contains(n, "services stopped at") {
		t.Fatalf("note %q", n)
	}
}

// Rule 437: how long the services are down, never more than is known.
func TestHowLongTheServicesAreDown(t *testing.T) {
	r, _, _, _ := newRpTest(t)
	cv := &LcView{Job: "j1", Running: true, DownSince: r.Now().Add(-90 * time.Second).Format(time.RFC3339)}
	if n := r.lcDownNote(cv, "a1", false, false); !strings.Contains(n, "have been down for 1:30") && !strings.Contains(n, "have been down for 1 min") {
		t.Fatalf("running %q", n)
	}
	cv.Running, cv.Done, cv.Finished = false, true, r.Now().Format(time.RFC3339)
	if n := r.lcDownNote(cv, "a1", false, false); !strings.Contains(n, "up to the restart") {
		t.Fatalf("done %q", n)
	}
	cv.HeardAt = cv.Finished
	if n := r.lcDownNote(cv, "a1", false, false); !strings.Contains(n, "did not hear") {
		t.Fatalf("heard %q", n)
	}
	if r.lcDownNote(cv, "a1", false, true) != "" || r.lcDownNote(&LcView{Job: "j1"}, "a1", false, false) != "" {
		t.Fatal("a note without a downtime")
	}
}

// Rule 424: a cutover that was asked for shows as being prepared.
func TestAnAskedCutoverIsBeingPrepared(t *testing.T) {
	r, _, u, _, j := newCpTest(t, true)
	j.Status.State, j.Status.CutoverAsked = "insync", "2026-12-21T16:00:00Z"
	r.refresh()
	r.showPane()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-cut-asked")
	if !rpCutAsked(*j) || rpStateText(*j) != "Preparing the cutover" {
		t.Fatalf("state %q", rpStateText(*j))
	}
	if text, _ := r.rowAction("j|a1|j1"); text == "Cut over" || findButtonUI(u, "Cut over now…") != nil {
		t.Fatal("a second cutover is offered")
	}
	j.Status.State = "cut-over"
	if rpCutAsked(*j) {
		t.Fatal("a finished cutover is still being prepared")
	}
}

// Rule 425: the drive's journal grows by a confirmed press only.
func TestAShortJournalIsMadeLarger(t *testing.T) {
	r, a, u, q, j := newCpTest(t, true)
	withStyle(t, "prompt")
	t.Cleanup(func() { delete(rpGrown, "a1|j1|D") })
	j.Status.ShortJournals = []ShortJournal{{Drive: "D", Size: 32 << 20, Want: 128 << 20, Text: "D: is read whole."}, {Drive: "E", Text: "E: changes too much."}}
	r.refresh()
	r.showPane()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-journal-grow")
	b := findButtonUI(u, "Make the change journal of D: larger")
	if b == nil || findButtonUI(u, "Make the change journal of E: larger") != nil {
		t.Fatal("wrong buttons")
	}
	b.OnClick()
	u.Layout()
	if len(posts(a, "journalgrow")) != 0 {
		t.Fatal("it did not ask first")
	}
	findButtonUI(u, "Make it larger").OnClick()
	if on, busy := grownOf("a1", "j1", j.Status.ShortJournals[0]); !on || !busy {
		t.Fatal("the press does not show")
	}
	q.drain(func() bool { _, busy := grownOf("a1", "j1", j.Status.ShortJournals[0]); return !busy })
	if p := posts(a, "journalgrow"); len(p) != 1 || p[0]["drive"] != "D" {
		t.Fatalf("posts %v", p)
	}
	if !hasText(u.Root, "is larger now. A round that is already running") {
		t.Fatal("the line does not say it was made larger")
	}
	if on, _ := grownOf("a1", "j1", ShortJournal{Drive: "D", Size: 128 << 20}); on {
		t.Fatal("a round with another size does not clear it")
	}
}

// Rule 445: the roll back window names the one missing answer, and asks
// nothing about data on a target that never started.
func TestRollbackNamesTheNextAnswer(t *testing.T) {
	b := &rbkAPI{state: rbkOld}
	w, u, _ := openRb(t, b)
	w.writes.Value, w.isolated.Checked = "", false
	w.draw()
	if !w.writesBox.On || w.isoBox.On || !strings.HasPrefix(w.status.Text, "Next: choose an answer") {
		t.Fatalf("status %q", w.status.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-rollback-next")
	w.writes.Value = "none"
	w.draw()
	if w.writesBox.On || !w.isoBox.On {
		t.Fatal("the next answer is not marked")
	}
	w.st.NeverStarted = true
	w.draw()
	if !w.writesBox.Hidden || w.isoBox.Hidden {
		t.Fatal("never started: only the console check is asked")
	}
	w.st.Settled = true
	w.draw()
	if !w.isoBox.Hidden || w.isoBox.On || w.rollb.Disabled {
		t.Fatal("settled: nothing is left to ask")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-rollback-never")
}

// Rule 451: a task that comes and goes with the state stands after the
// others, and the main action's place stays when it is gone.
func TestComingTasksStandLast(t *testing.T) {
	rows := []JobRow{{Key: "job:a1|j1", Kind: "job", Agent: "a1", Job: "j1", Name: "FS01", State: "paused", StateText: "Paused", Percent: -1, Actions: []string{"resume", "resumecutover"}}}
	j := NewJobs(&fakeAPI{rows: rows})
	can, opened := false, ""
	j.CanGrow = func(string, string) bool { return can }
	j.GrowDrive = func(_ *ui.Ctx, agent, job string) { opened = agent + "|" + job }
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == 1 })
	j.list.Selected = "job:a1|j1"
	j.showPane()
	before := j.tasks.Labels()
	can = true
	j.showPane()
	after := j.tasks.Labels()
	if len(after) != len(before)+1 || after[len(after)-1] != "Extend target drive…" || !contains(before, resumeCutLabel(rows[0])) {
		t.Fatalf("before %q after %q", before, after)
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("%q moved", before[i])
		}
	}
	j.tasks.All()[len(after)-1].OnClick()
	if opened != "a1|j1" {
		t.Fatalf("opened %q", opened)
	}
}
