package screens

import (
	"context"
	"errors"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// cpAPI refuses a cutover the way the engine does until its password works.
type cpAPI struct {
	*rpAPI
	held, offUnsure bool
}

func (a *cpAPI) Post(ctx context.Context, path string, body, out any) error {
	m, _ := body.(map[string]any)
	err := a.rpAPI.Post(ctx, path, body, out)
	switch {
	case m["action"] == "password":
		if m["password"] != "Fict10nal!" {
			return errors.New(`The password of SQL01\Administrator did not sign in to SQL01. Check it and type it again.`)
		}
		a.held = true
		return nil
	case path == "/api/repl/job" && m["action"] == "cutover" && a.offUnsure && m["offStayed"] != true:
		return errors.New("The old server is off, so nobody can tell from here whether it was used again after its last copy.")
	case path == "/api/repl/job" && m["action"] == "cutover" && !a.held:
		return errors.New(`Type the password of SQL01\Administrator for the drive copies first: the application restarted and keeps it only in memory.`)
	}
	return err
}

// newCpTest is job j1 as a live move onto this computer.
func newCpTest(t *testing.T, held bool) (*Replicate, *cpAPI, *ui.UI, uiThread, *RpJob) {
	t.Helper()
	r, api, u, q := newRpTest(t)
	was := ui.Motion.Setting
	ui.Motion.Setting = "off"
	t.Cleanup(func() { ui.Motion.Setting = was })
	a := &cpAPI{rpAPI: api, held: held}
	r.api, r.ctx = a, &u.Ctx
	j := &r.state.Agents[0].Live.Jobs[0]
	j.Spec.Receiver.Address, j.Spec.Receiver.Thumbprint = "", ""
	r.vs = &VSState{HasPassword: &held, Plan: &VSPlan{Job: "j1", Agent: "a1", Source: "SQL01", User: `SQL01\Administrator`, Every: 15,
		Pairs: []VSPair{{Letter: "D", Dest: `X:\`, State: "done"}, {Letter: "E"}}}}
	r.list.Selected = "j|a1|j1"
	r.showPane()
	u.Layout()
	return r, a, u, q, j
}

func posts(a *cpAPI, action string) []map[string]any {
	var out []map[string]any
	for _, p := range a.posted() {
		if p["action"] == action {
			out = append(out, p)
		}
	}
	return out
}

func TestPasswordNeededIsAskedInTheJob(t *testing.T) {
	r, a, u, q, j := newCpTest(t, false)
	if got := r.passwordNeeded("a1", *j); got != `SQL01\Administrator` {
		t.Fatalf("needed %q", got)
	}
	if findButtonUI(u, "Use this password") == nil || !strings.Contains(r.lp.status, "it is not held any more") {
		t.Fatal("the details do not ask for the password")
	}
	if r.lp.remember.Checked || !strings.HasPrefix(r.lp.remember.Text, "Remember it on this computer") {
		t.Fatalf("remember %v %q", r.lp.remember.Checked, r.lp.remember.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-password-needed")
	r.lp.field.SetValue("wrong")
	r.livePassGo(r.lp)
	q.drain(func() bool { return strings.Contains(r.lp.status, "did not sign in") })
	if r.lp.kept || r.lp.field.Value != "" {
		t.Fatal("a refused password was kept")
	}
	r.lp.field.SetValue("Fict10nal!")
	r.lp.remember.Checked = true
	r.livePassGo(r.lp)
	q.drain(func() bool { return strings.Contains(r.note, "works. It is remembered") })
	if p := posts(a, "password"); len(p) != 2 || p[0]["remember"] != false || p[1]["remember"] != true || len(posts(a, "sync")) != 0 {
		t.Fatalf("posts %v", a.posted())
	}
	// A cut-over job asks for nothing, and neither does the current sign-in.
	j.Status.State = "cut-over"
	if r.passwordNeeded("a1", *j) != "" {
		t.Fatal("a cut-over job asks for a password")
	}
}

func TestCutoverAsksForThePasswordItNeeds(t *testing.T) {
	r, a, u, q, _ := newCpTest(t, false)
	r.openCutForm("a1", "j1")
	w := r.cut
	w.tick.Checked, w.shutdown.Checked = true, true
	w.sync()
	if !w.pass.box.Hidden || !w.offRow.Hidden {
		t.Fatal("asked before anything was refused")
	}
	w.act("cutover", map[string]any{"typed": "SQL01 to HV01"})
	q.drain(func() bool { return !w.pass.box.Hidden })
	if w.closed || w.pass.label.Text != `Password of SQL01\Administrator` || !strings.HasPrefix(w.status.Text, "Nothing was stopped.") {
		t.Fatalf("closed %v label %q status %q", w.closed, w.pass.label.Text, w.status.Text)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-cut-password")
	w.pass.field.SetValue("wrong")
	w.usePassword()
	q.drain(func() bool { return strings.Contains(w.status.Text, "did not sign in") })
	if len(posts(a, "cutover")) != 1 || w.pass.box.Hidden {
		t.Fatal("a wrong password cut over or hid the box")
	}
	w.pass.field.SetValue("Fict10nal!")
	w.usePassword()
	q.drain(func() bool { return len(posts(a, "cutover")) == 2 && w.closed })
	if c := posts(a, "cutover"); len(c) != 2 || c[1]["typed"] != c[0]["typed"] || !w.closed || w.pass.field.Value != "" {
		t.Fatalf("cutovers %v closed %v", c, w.closed)
	}
}

func TestCutoverAsksWhetherTheOldServerStayedOff(t *testing.T) {
	r, a, _, q, _ := newCpTest(t, true)
	a.offUnsure = true
	r.openCutForm("a1", "j1")
	w := r.cut
	w.act("cutover", map[string]any{"typed": "x"})
	q.drain(func() bool { return !w.offRow.Hidden })
	if w.offRow.Hidden || w.stayed.Checked {
		t.Fatal("the window does not ask whether the old server stayed off")
	}
	w.stayed.Checked, w.tick.Checked, w.shutdown.Checked = true, true, true
	w.sync()
	// E: has no destination, so it needs its own tick first (rule 743).
	w.cut.OnClick()
	if !strings.HasPrefix(w.status.Text, "Tick that E: stays on the old server") || len(posts(a, "cutover")) != 1 {
		t.Fatalf("E: is left behind without a word: %q", w.status.Text)
	}
	w.left.Checked = true
	w.cut.OnClick()
	u := r.ctx.UI
	u.Layout()
	o := u.Overlays()[len(u.Overlays())-1]
	findButton(o.Widget, "Cut over now").OnClick()
	q.drain(func() bool { return len(posts(a, "cutover")) == 2 })
	if c := posts(a, "cutover"); len(c) != 2 || c[1]["offStayed"] != true {
		t.Fatalf("cutovers %v", c)
	}
}

func TestDriveCopiesStopped(t *testing.T) {
	r, a, u, q, j := newCpTest(t, true)
	if r.copiesEnded("a1", *j) || findButtonUI(u, "Start drive copies") != nil {
		t.Fatal("running copies read as stopped")
	}
	r.vs.Plan.Pairs[0].FinalOK = true
	r.refresh()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-copies-stopped")
	nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}) // paints, which places the button
	if _, ok := r.fixAt["copies:j|a1|j1"]; !ok {
		t.Fatal("the row has no Start drive copies button")
	}
	findButtonUI(u, "Start drive copies").OnClick()
	q.drain(func() bool { return len(posts(a, "resumecopies")) == 1 && !r.busy })
	if p := posts(a, "resumecopies"); len(p) != 1 || p[0]["job"] != "j1" || p[0]["agent"] != "a1" {
		t.Fatalf("posts %v", a.posted())
	}
	if r.copiesEnded("a1", *j) {
		t.Fatal("the row still says stopped after the target confirmed the start")
	}
	r.vs.Plan.Pairs[0].FinalOK = true
	j.Status.State = "paused"
	if r.copiesEnded("a1", *j) {
		t.Fatal("a paused job reads as stopped copies")
	}
}

func TestAnOldTargetIsUpdatedBeforeItStartsCopies(t *testing.T) {
	r, a, u, q, j := newCpTest(t, true)
	tg := r.state.Targets[0]
	j.Spec.Receiver.Address = tg.Address
	r.state.Targets[0].Live.Info.VolSyncPlan = &VSPlan{Job: "j1", Agent: "a1", Pairs: []VSPair{{Letter: "D", Dest: `X:\\`, FinalOK: true}}}
	r.vs = nil
	r.refresh()
	u.Layout()
	if findButtonUI(u, "Update target") == nil {
		t.Fatal("no Update target for an older Target Service")
	}
	r.startCopies("a1", "j1")
	if text, _, busy := r.targetUpdateFace(tg); text != "Updating target…" || !busy {
		t.Fatalf("the press does not show that it is updating: %q", text)
	}
	q.drain(func() bool { return strings.Contains(r.note, "is updated.") })
	var pushed []map[string]any
	for _, p := range a.posted() {
		if p["computer"] != nil {
			pushed = append(pushed, p)
		}
	}
	if len(posts(a, "resumecopies")) != 0 || len(pushed) != 1 || pushed[0]["computer"] != "192.0.2.20" || r.tgtUpdating[tg.ID] {
		t.Fatalf("posts %v note %q", a.posted(), r.note)
	}
	r.state.Targets[0].Live.Info.Capabilities = []string{"volsync", "start-copies"}
	if r.copiesFix(*j) != "Start drive copies" {
		t.Fatal("a current target still asks to be updated")
	}
}

func TestRolledBackCutoverIsNotDone(t *testing.T) {
	r, _, u, _, j := newCpTest(t, true)
	cv := &LcView{Agent: "a1", Job: "j1", Done: true, RolledBack: "2026-12-21T15:00:00Z", Steps: []LcStep{{ID: "drives", State: "done"}}}
	r.vs.Cutover = cv
	j.Status.State = "cut-over"
	if _, resume := r.cutOpenText("a1", "j1", *j); !resume {
		t.Fatal("a rolled-back cutover reads as done")
	}
	r.ctx.UI.Root = r.lcTimeline(cv, lcOpts{Agent: "a1", Job: "j1"})
	u.Layout()
	if !hasText(r.ctx.UI.Root, "Cutover rolled back") || !hasText(r.ctx.UI.Root, "runs every step from the start") {
		t.Fatal("the timeline does not say it was rolled back")
	}
}

func hasText(w ui.Widget, s string) bool {
	if l, ok := w.(*ui.Label); ok && strings.Contains(l.Text, s) {
		return true
	}
	for _, k := range w.Base().Children {
		if hasText(k, s) {
			return true
		}
	}
	return false
}

func TestUpdateAgentResultIsTold(t *testing.T) {
	r, _, _, _, _ := newCpTest(t, true)
	r.pairing = rpPairing{host: "SQL01", mode: "update", serial: r.state.Serial}
	r.state.PushResults = []RpPushResult{{Host: "SQL01", Waiting: true}}
	r.pairResult()
	if r.pairing.host == "" {
		t.Fatal("an older result was taken for this press")
	}
	r.state.Serial++
	r.pairResult()
	if r.isErr || !strings.Contains(r.note, "SQL01 is copying now") || r.pairing.host != "" {
		t.Fatalf("note %q error %v", r.note, r.isErr)
	}
}

func TestJobRowSaysPasswordNeeded(t *testing.T) {
	row := JobRow{Kind: "job", State: "insync", PasswordFor: `SQL01\Administrator`, Reason: "Type it in the job's details."}
	if h, tone := RowHint(row); h != "Password needed" || tone != "warn" || !NeedsYou(row) {
		t.Fatal(h, tone)
	}
	row.CopiesEnded = true
	if h, _ := RowHint(row); h != "Drive copies stopped" {
		t.Fatal(h)
	}
}
