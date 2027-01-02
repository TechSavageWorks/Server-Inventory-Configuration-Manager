package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Pausing a job that is behind leaves its In sync step amber; a test failover
// and a fresh copy keep theirs green (live 3.6.168, fault 332).
func TestPausedJobKeepsItsAmberStep(t *testing.T) {
	for _, c := range []struct {
		state string
		age   int64
		want  string
	}{{"idle", 1380, trkWarn}, {"paused", 1380, trkWarn}, {"paused", 60, trkDone}, {"held", 1380, trkDone}} {
		j := RpJob{Spec: RpSpec{ID: "j1", RPOMinutes: 15}, RPOSeconds: c.age}
		j.Status.State, j.Status.Rounds, j.Status.RecoveryPoint = c.state, 3, "2026-12-30T17:00:00Z"
		if s, _ := rpJobTrack(j, false); s[1] != c.want {
			t.Errorf("%s, %d s old: %s", c.state, c.age, s[1])
		}
		if c.state == "paused" && (rpBehind(j) || rpTone(j) != "") {
			t.Errorf("the chip of a paused job: %q", rpTone(j))
		}
	}
}

func textOf(w ui.Widget) string {
	var out []string
	ui.Walk(w, func(w ui.Widget) bool {
		switch x := w.(type) {
		case *ui.Label:
			out = append(out, x.Text)
		case *ui.Button:
			out = append(out, "["+x.Text+"]")
		}
		return true
	})
	return strings.Join(out, " ")
}

// A finished cutover whose target is not armed waits for the Restart button,
// which says why Windows' own restart won't do (rule 672, fault 333).
func TestADisarmedTargetWaitsForTheButton(t *testing.T) {
	r, _, _, _ := newRpTest(t)
	r.state.Agents[0].Live.Jobs[0].Status.State = "cut-over"
	cv := &LcView{Done: true, Disarmed: true, Finished: "2026-12-21T15:50:00Z", Steps: []LcStep{{ID: "drives", State: "done"}, {ID: "prepare", State: "done"}}}
	cutOnTarget(t, r, cv, "restart-prepared")
	name := r.lcRestartOf("a1", cv)
	if name == "" {
		t.Fatal("it says the cutover is finished")
	}
	// Starting the old server would end the wait (rule 673).
	r.attachFlows()
	if !r.state.Agents[0].cutRuns {
		t.Error("the old server can be started meanwhile")
	}
	if s := textOf(r.lcRestartBox("a1", cv, name)); !strings.Contains(s, "Use this button: a restart in Windows alone would start its own Windows.") || strings.Contains(s, "does the same") {
		t.Error(s)
	}
	cv.Disarmed, cv.Armed = false, true
	if s := textOf(r.lcRestartBox("a1", cv, name)); !strings.Contains(s, "in Windows does the same.") {
		t.Error(s)
	}
}

// An old server that ran again after its last copy: the roll back leads, and
// going on says what is lost (rule 672).
func TestAnOldServerThatStartedAgain(t *testing.T) {
	rpMotionOff(t)
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	r.state.Agents[0].Live.Jobs[0].Status.State = "cut-over"
	cv := &LcView{Error: "The old server started again after its last copy.", StartedAgain: "2026-12-21T15:55:00Z", Finished: "2026-12-21T15:56:00Z",
		Steps: []LcStep{{ID: "shutdown", State: "done"}, {ID: "prepare", State: "failed"}}}
	tg := cutOnTarget(t, r, cv)
	tg.Live.Info.VolSyncPlan = &VSPlan{Agent: "a1", Job: "j1", Source: "SQL01", Pairs: []VSPair{{Letter: "C", Dest: "C:", State: "ok"}}}
	r.refresh()
	r.showPane()
	if s := textOf(r.lcFixButton("a1", "j1")); s != "[Roll back the move…]" {
		t.Error("the card's button:", s)
	}
	j := r.state.Agents[0].Live.Jobs[0]
	pl := r.net.livePlanFor("a1", j)
	if pl == nil {
		t.Fatal("no live plan in the fixture")
	}
	if got, _ := r.cutOpenText("a1", "j1", j); got != cutLosing {
		t.Error("the pane's button:", got)
	}
	if r.tasks.Primary != nil {
		t.Error("going on is still the blue button:", r.tasks.Primary.Text)
	}
	var first string
	for _, g := range r.tasks.Groups {
		if len(g.Tasks) > 0 && first == "" {
			first = g.Tasks[0].Text
		}
	}
	if first != cutLosing {
		t.Error("the first task:", first)
	}
	w := &cutWin{r: r, agent: "a1", job: "j1", stayed: ui.NewCheckbox("", false, nil), offHelp: formHelp("")}
	w.offWords()
	if !strings.HasPrefix(w.stayed.Text, "The old server can't be turned on any more. Continue without what was saved on it after its last copy") || strings.HasSuffix(w.stayed.Text, ")") || !strings.HasSuffix(w.offHelp.Text, "Then nothing is lost.") {
		t.Error(w.stayed.Text, w.offHelp.Text)
	}
	// With every drive copied it names the first of those copies.
	pairs := []VSPair{{Letter: "C", Dest: "C:", FinalOK: true, FinalAt: "2026-12-21T15:50:00Z"}, {Letter: "D", Dest: "D:", FinalOK: true, FinalAt: "2026-12-21T15:40:00Z"}, {Letter: "E"}}
	tg.Live.Info.VolSyncPlan.Pairs = pairs
	want := " (" + FmtWhen("2026-12-21T15:40:00Z", r.Now(), false) + ")"
	if w.offWords(); !strings.HasSuffix(w.stayed.Text, want) {
		t.Error(w.stayed.Text, want)
	}
	pairs[0].FinalOK = false
	if w.lastCopy() != "" {
		t.Error("a drive without a last copy has a time")
	}
	cv.StartedAgain = "0001-01-01T00:00:00Z"
	w.offWords()
	if w.stayed.Text != "The old server stayed off and was not used since its last copy" {
		t.Error(w.stayed.Text)
	}
	if got, _ := r.cutOpenText("a1", "j1", j); got != "Continue the cutover…" {
		t.Error(got)
	}
}

// While its cutover runs, a server that is off is no fault (rule 671).
func TestAServerInItsCutover(t *testing.T) {
	r, _, _, _ := newRpTest(t)
	a := &r.state.Agents[0]
	a.Live.Reachable, a.Live.Pending, a.Live.Error = false, false, "timed out"
	a.Live.Jobs[0].Status.State = "cutting-over"
	cv := &LcView{Running: true, Started: "2026-12-21T16:00:00Z"}
	cutOnTarget(t, r, cv)
	a = &r.state.Agents[0]
	if s := rpAgentState(*a); s.Text != "In its cutover" || s.Tone != "" || s.Start || rpCanStart(*a) {
		t.Errorf("%+v", s)
	}
	if s := rpAwayText(*a); s != a.Name+" is being cut over, which shuts it down, so it does not answer." {
		t.Error(s)
	}
	act := r.rdyActor("a1", "j1", nil, nil)
	if b := act("ahead", ""); !b.Disabled || b.Tooltip != "The cutover is running." {
		t.Error(b.Disabled, b.Tooltip)
	}
	if act("journalon", "journal-D").Disabled {
		t.Error("another button is off too")
	}
	cv.Running, cv.Error, cv.Finished = false, "stopped", "2026-12-21T16:03:00Z"
	a.Live.Jobs[0].Status.State = "paused"
	if s := r.rdyHeldWhy("a1", "j1"); s != "The cutover of "+a.Live.Jobs[0].Spec.Name+" stopped. Continue it or roll it back first." {
		t.Error(s)
	}
	// Copied again since: the pause is a person's (rule 670).
	a.Live.Jobs[0].Status.LastStart = "2026-12-21T16:04:00Z"
	if r.lcRowView("a1", a.Live.Jobs[0]) != nil || r.rdyHeldWhy("a1", "j1") != "" {
		t.Error("the stopped cutover still shows")
	}
	r.refresh()
	if r.state.Agents[0].cutRuns {
		t.Error("still in its cutover")
	}
}

// Closing says a server job's set time as well, and only one that can still start.
func TestClosingSaysAServerJobsTime(t *testing.T) {
	now := time.Date(2026, 12, 30, 17, 0, 0, 0, time.UTC)
	j := NewJobs(&fakeAPI{})
	job := RpJob{Spec: RpSpec{ID: "j1", Name: "OAK"}, TimedCutover: &RpTimed{At: "2026-12-30T17:30:00Z"}}
	set := func(x RpJob) {
		j.rp = &RpFull{Agents: []RpAgentRow{{ID: "a1", Live: RpLive{Jobs: []RpJob{x}}}}}
	}
	set(job)
	if s := j.CutSoon(now); !strings.HasPrefix(s, "The cutover of OAK is set for ") {
		t.Error(s)
	}
	if s := j.CutSoon(now.Add(-time.Hour)); s != "" {
		t.Error("too early:", s)
	}
	job.TimedCutover = &RpTimed{At: "2026-12-30T17:30:00Z", Started: true}
	set(job)
	if s := j.CutSoon(now); s != "" {
		t.Error("started:", s)
	}
}

// A VM that waits for its first sync after Migrate again counts as Waiting.
func TestMigratedAgainCountsAsWaiting(t *testing.T) {
	v := PlanVM{State: "ready", Seeded: true, LastSync: "2026-12-30T10:00:00Z", RolledBack: &PlanRollback{Again: "2026-12-30T11:00:00Z"}}
	if !v.awaitsSync() {
		t.Fatal("fixture")
	}
	if !PlanMatches(v, "waiting") || PlanMatches(v, "ready") || !PlanMatches(v, "total") {
		t.Error("counts as In sync")
	}
	v.LastSync = "2026-12-30T12:00:00Z"
	if PlanMatches(v, "waiting") || !PlanMatches(v, "ready") {
		t.Error("synced, but waiting")
	}
}

// The row of a drive that is compared shows the file of its shadow copy, and
// what is there (rule 670).
func TestComparingRowShowsOpenFiles(t *testing.T) {
	now := time.Date(2026, 12, 30, 17, 0, 0, 0, time.UTC)
	c := &VSPair{Letter: "D", State: "running", DestUsed: 5 << 30, SnapNow: &VSSnapNow{Files: 4, File: 2, Name: "x", FileDone: 1, FileSize: 2}}
	j := RpJob{Spec: RpSpec{ID: "j1", FilesOnly: true}, files: &rpDrives{plan: &VSPlan{}, pairs: []VSPair{*c}, state: "syncing", running: 1, comparing: c, at: now}}
	j.Status.State = "idle"
	p, _ := filesProgress(j)
	if p.Word != "Copying open files" || p.Pct != 38 || strings.Join(p.Keep, "|") != "file 2 of 4|"+BytesShort(5<<30)+" there" {
		t.Errorf("%+v", p)
	}
	c.SnapNow = nil
	if p, _ = filesProgress(j); p.Word != "Comparing files" || p.Pct != 0 || len(p.Keep) != 1 {
		t.Errorf("%+v", p)
	}
	j.files.state = "idle"
	if s := rpNextRound(j, false, now); s != "When you choose" {
		t.Error(s)
	}
	j.files.plan = &VSPlan{Agent: "a1", Job: "j1"}
	if s := rpNextRound(j, false, now); s != "Within seconds" {
		t.Error(s)
	}
	h := &VSHalf{Own: []string{"D:\\A.txt"}, Files: []string{"d:\\a.TXT", "D:\\b.txt"}, More: 1}
	if h.count() != 3 || len(h.names()) != 2 {
		t.Error(h.count(), h.names())
	}
}

// The question closes when its step is no longer offered (fault 335), and a
// replacement that never started has its own warning (fault 336).
func TestRollbackQuestionClosesWithItsStep(t *testing.T) {
	w, u, _ := openRb(t, &rbkAPI{state: rbkOff})
	if w.power.Hidden || w.power.Disabled {
		t.Fatal("Turn on is not offered")
	}
	n := len(u.Overlays())
	w.power.OnClick()
	if len(u.Overlays()) != n+1 {
		t.Fatal("no question")
	}
	w.draw()
	if len(u.Overlays()) != n+1 {
		t.Fatal("the question closed while its step is offered")
	}
	w.st.Answering, w.st.Computer, w.st.Version, w.st.JobState = true, "SQL01", "3.6.168", "cut-over"
	w.draw()
	if !w.power.Hidden || len(u.Overlays()) != n {
		t.Fatalf("hidden %v, %d windows, want %d", w.power.Hidden, len(u.Overlays()), n)
	}
	w.st.NeverStarted = true
	// Not on a Hyper-V host, where the replacement is a new VM (rule 748).
	_, j, _ := w.r.job(w.agent, w.job)
	rpTargetForJob(w.r.state, j).Live.Info = &RpTargetInfo{}
	w.draw()
	if !strings.HasPrefix(w.startWarn.Text, "The replacement has not restarted since the cutover. Do not restart it") {
		t.Error(w.startWarn.Text)
	}
	// The preparation is gone after the roll back: the questions about the
	// replacement don't come back.
	w.st.NeverStarted, w.st.Settled, w.st.JobState, w.sent = false, false, "paused", "rollback"
	w.draw()
	if !w.askBox.Hidden || !w.isoBox.Base().Hidden || !w.startWarnBox.Hidden {
		t.Error("questions about the replacement came back", w.askBox.Hidden, w.isoBox.Base().Hidden, w.startWarnBox.Hidden)
	}
}

// What Stop the cutover ends depends on who restarts the target, and a
// reason ends as a sentence.
func TestStopNamesWhatItEnds(t *testing.T) {
	r, _, _, _ := newRpTest(t)
	cv := &LcView{Running: true, Job: "j1", Steps: []LcStep{{ID: "prepare", State: "running"}}}
	cutOnTarget(t, r, cv, "stop-cutover")
	if v := r.lcStopPart("a1", cv); v == nil || !strings.Contains(v.Text, " is set to start as the moved server. You can continue") || strings.Contains(v.Text, "before This computer") {
		t.Errorf("%+v", v)
	}
	cv.Steps = append(cv.Steps, LcStep{ID: "restart"})
	if v := r.lcStopPart("a1", cv); v == nil || !strings.Contains(v.Text, " restarts. You can continue") {
		t.Errorf("%+v", v)
	}
	for in, want := range map[string]string{"": "", " it ended ": "it ended.", "Done.": "Done.", "Why?": "Why?"} {
		if got := lcEnded(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// Finish the move says no answer in plain words (fault 334), and the Restart
// question asks whether the old server ran since (fault 338).
func TestNoAnswerInPlainWords(t *testing.T) {
	for e, silent := range map[string]bool{
		"Post \"https://192.0.2.7:44381\": context deadline exceeded":                                                      true,
		"dial tcp 192.0.2.7:44381: connectex: No connection could be made because the target machine actively refused it.": true,
		"read: connection reset by peer": true, "Access is denied.": false,
	} {
		if fmSilent.MatchString(e) != silent {
			t.Error(e)
		}
	}
	rpMotionOff(t)
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	cv := &LcView{Done: true, Armed: true, Job: "j1"}
	findButton(r.lcRestartBox("a1", cv, "BIRCH"), "Restart BIRCH…").OnClick()
	o := u.Overlays()
	if s := textOf(o[len(o)-1].Widget); !strings.Contains(s, "Was the old server turned on since the cutover? Then cancel and choose Roll back the move: what was saved on it since then is not on BIRCH.") {
		t.Error(s)
	}
}

// A press on Read the cluster is lost neither to a redraw between press and
// release nor to a request that is still answered (rule 674).
func TestReadTheClusterKeepsThePress(t *testing.T) {
	h, api, u, q := newHbTest(t, `"serial":1,"plan":null`)
	h.sections[0].Children[1].(*ui.ChoiceGrid).OnPick(2)
	*h.existName = "hvclu.example.com"
	h.renderEditor()
	u.Layout()
	b := findButton(h.editor, "Read the cluster").Bounds
	at := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	h.busy = true
	u.Dispatch(&ui.Event{Kind: ui.MouseDown, Pos: at, Button: ui.ButtonLeft, Clicks: 1})
	h.renderEditor()
	u.Layout()
	u.Dispatch(&ui.Event{Kind: ui.MouseUp, Pos: at, Button: ui.ButtonLeft})
	if h.saveStatus.Text != "Waiting for the last request to finish…" {
		t.Fatalf("the press did nothing: %q", h.saveStatus.Text)
	}
	if api.last("/api/hvbuild/readexisting") != nil {
		t.Fatal("sent beside another request")
	}
	h.busy = false
	q.drain(func() bool { return api.last("/api/hvbuild/readexisting") != nil })
}
