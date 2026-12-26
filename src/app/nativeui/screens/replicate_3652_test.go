package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func unreadReadiness(status string) map[string]RdyResult {
	return map[string]RdyResult{"a1/j1": {Decision: "blocked", Checks: []RdyCheck{{Title: "Latest sync", Status: status, Required: true, Detail: "The agent has not answered yet."}}}}
}

// Rule 407: a press before the servers answered waits for them.
func TestCutOverWaitsForAnswersThatAreNotThereYet(t *testing.T) {
	wait, step := rpCutWaitFor, rpCutWaitStep
	rpCutWaitFor, rpCutWaitStep = 5*time.Second, 5*time.Millisecond
	defer func() { rpCutWaitFor, rpCutWaitStep = wait, step }()
	r, _, _, q, _ := newCpTest(t, true)
	set := func(s string) {
		r.state.Readiness = unreadReadiness(s)
		r.refresh()
		r.showPane()
	}

	set("fail")
	r.runRowAction("j|a1|j1")
	if !r.isErr || !strings.Contains(r.note, "have not passed: latest sync") {
		t.Fatalf("a failed check must be named at once: %q", r.note)
	}
	set("stale")
	r.runRowAction("j|a1|j1")
	if r.isErr || !strings.HasPrefix(r.note, "Reading the servers again.") {
		t.Fatalf("note %q", r.note)
	}
	r.state.Readiness = nil
	r.showPane()
	q.drain(func() bool { return r.cut != nil })
	if r.note != "" {
		t.Fatalf("the note stays: %q", r.note)
	}
	r.cut.closeFn()

	// Still nothing when the wait ends: it says what is missing.
	set("unknown")
	r.rowActionNow("j|a1|j1", true)
	if !strings.Contains(r.note, "Latest sync: The agent has not answered yet.") {
		t.Fatalf("after the wait: %q", r.note)
	}
}

// Rule 402: only a confirmed press turns a change journal on.
func TestAChangeJournalIsTurnedOnByAPress(t *testing.T) {
	r, a, u, q, _ := newCpTest(t, true)
	withStyle(t, "prompt")
	said := ""
	b := r.rdyActor("a1", "j1", func(s string, _ bool) { said = s }, func() {})("journalon", "journal-D")
	if b.Text != "Turn on the change journal" {
		t.Fatalf("button %q", b.Text)
	}
	b.OnClick()
	u.Layout()
	if len(posts(a, "journalon")) != 0 {
		t.Fatal("it did not ask first")
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-journal-on")
	ok := findButtonUI(u, "Turn it on")
	if ok == nil {
		t.Fatal("no confirmation")
	}
	ok.OnClick()
	q.drain(func() bool { return strings.Contains(said, "is on. The next copy") })
	if p := posts(a, "journalon"); len(p) != 1 || p[0]["drive"] != "D" {
		t.Fatalf("posted %v", p)
	}
	if rdyActions["dcpartnerstart"] == "" || rdyActionSay["dcpartnerstart"] == "" {
		t.Fatal("Start it is missing for SYSVOL replication")
	}
}

// Rule 405: a saved password can be forgotten, and an empty box answers.
func TestASavedDrivePasswordCanBeForgotten(t *testing.T) {
	r, a, u, q, _ := newCpTest(t, true)
	if findButtonUI(u, "Forget password") != nil {
		t.Fatal("nothing is saved")
	}
	r.vs.PasswordSaved = true
	r.showPane()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-password-saved")
	b := findButtonUI(u, "Forget password")
	if b == nil {
		t.Fatal("no Forget password")
	}
	b.OnClick()
	u.Layout()
	if len(posts(a, "forget-password")) != 0 {
		t.Fatal("it did not ask first")
	}
	var ok *ui.Button
	for _, o := range u.Overlays() {
		if x := findButton(o.Widget, "Forget password"); x != nil && x != b {
			ok = x
		}
	}
	if ok == nil {
		t.Fatal("no confirmation")
	}
	ok.OnClick()
	q.drain(func() bool { return strings.HasSuffix(r.note, "was forgotten.") })
	if len(posts(a, "forget-password")) != 1 {
		t.Fatalf("posted %v", a.posted())
	}
}

func TestAnEmptyDrivePasswordSendsNothing(t *testing.T) {
	r, a, _, _, _ := newCpTest(t, false)
	before := len(a.posted())
	r.livePassGo(r.lp)
	if r.lp.status != "Type the password first." || len(a.posted()) != before {
		t.Fatalf("status %q", r.lp.status)
	}
}

func TestWordsOfRule405(t *testing.T) {
	r, _, u, _, j := newCpTest(t, true)
	j.Status.State, j.Status.Message = "held", "Held for the moved server."
	if got := rpStateText(*j); got != "Held on the target" {
		t.Errorf("held %q", got)
	}
	j.Status.Message = "Paused by a test failover."
	if got := rpStateText(*j); got != "Paused for a test failover" {
		t.Errorf("test failover %q", got)
	}
	cv := &LcView{Agent: "a1", Job: "j1", Done: true, Started: "2026-12-22T10:00:00Z", Finished: "2026-12-22T10:01:00Z", EarlierSeconds: 120, EarlierRuns: 1}
	u.Root = r.lcTimeline(cv, lcOpts{Agent: "a1", Job: "j1"})
	if !hasText(u.Root, "Took "+lcClock(180)+" in 2 runs") {
		t.Error("the earlier run does not count")
	}
	pl := &VSPlan{Pairs: []VSPair{{Letter: "d", Dest: "X", Recompare: true, NoJournal: "off"}, {Letter: "e", Dest: "Y", Recompare: true}}}
	w := &cutWin{r: r, recompare: ui.Text("", 12, 400, ui.ToneText)}
	w.verifySync(pl)
	if !strings.HasSuffix(w.recompare.Text, "The change journal of D: cannot be read, so every file there is compared once more after the services stop.") {
		t.Errorf("note %q", w.recompare.Text)
	}
	lw := &lmWin{leave: ui.SecondaryButton("", "", nil)}
	lw.leave.Disabled = true
	if got := lw.leaveWhy(false, false); got != "Choose under Changes since cutover first." {
		t.Errorf("why %q", got)
	}
}
