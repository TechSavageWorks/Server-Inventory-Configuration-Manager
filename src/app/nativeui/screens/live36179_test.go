package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// After a failover the restart is the next step, and it is a button in the
// row, the details and Jobs (rule 702, fault 401).
func TestTheRestartAfterAFailoverIsAButton(t *testing.T) {
	rpMotionOff(t)
	r, base, u, q := newRpTest(t)
	api := &cpAPI{rpAPI: base, held: true}
	r.api, r.ctx = api, &u.Ctx
	// The job of the dead server stays as it was last heard.
	r.state.Agents[0].Live.Reachable, r.state.Agents[0].Live.Error = false, "did not answer"
	cv := &LcView{Done: true, Armed: true, Started: "2026-12-21T15:38:00Z", Finished: "2026-12-21T15:50:00Z", Steps: []LcStep{{ID: "prepare", State: "done"}}}
	cutOnTarget(t, r, cv, "restart-prepared")
	r.attachFlows()
	r.refresh()
	r.showPane()
	name := r.lcRestartOf("a1", cv)
	if name == "" {
		t.Fatal("the failover waits for no restart")
	}
	want := "Restart " + name + "…"
	a, j, _ := r.job("a1", "j1")
	p := r.progressFor("a1", j, nil)
	if p.Word != "Ready to restart" || p.Fix != want || p.Run == nil {
		t.Fatalf("row %+v", p)
	}
	if text, run := r.agentFix(a); run != nil {
		t.Errorf("the row offers %q", text)
	}
	size := ui.Size{W: 1366, H: 768}
	u.Resize(size)
	nativeuitest.SVG(u, size)
	k := "j|a1|j1"
	at, ok := r.fixAt["restart:"+k]
	if !ok || at.W < rowButtonW(&u.Ctx, want, false)-0.5 {
		t.Fatalf("the row's button %+v", at)
	}
	found := false
	for _, f := range r.rowFixes(k) {
		found = found || f.label == want
	}
	if !found {
		t.Error("not in the right-click menu")
	}
	if findButtonUI(u, want) == nil {
		t.Error("no button in the details")
	}
	var tasks []string
	for _, g := range r.tasks.Groups {
		for _, x := range g.Tasks {
			tasks = append(tasks, x.Text)
		}
	}
	if r.tasks.Primary != nil {
		tasks = append(tasks, r.tasks.Primary.Text)
	}
	all := "|" + strings.Join(tasks, "|") + "|"
	for _, no := range []string{"Sync now", "Pause", "Change", "Cut over…", "Start agent", "Finish the move…"} {
		if strings.Contains(all, "|"+no+"|") {
			t.Errorf("%s is offered: %s", no, all)
		}
	}

	// Jobs takes the same button, as the row's fix and the next step.
	r.stop = make(chan struct{}) // the state is current
	jobs := NewJobs(&fakeAPI{})
	jobs.RestartOf = func(x *ui.Ctx, agent, job string) (string, func()) { return r.RestartOf(x, agent, job, func() {}) }
	row := JobRow{Key: "job:a1|j1", Kind: "job", Agent: "a1", Job: "j1", Name: "SQL01", State: "cutover", StateText: "Cut over", Percent: -1, RestartReady: true}
	if n := Now(row); n.Hint != "Ready to restart" {
		t.Errorf("Jobs %+v", n)
	}
	text, run := jobs.rowFix(row)
	if l := jobs.withWaiting(row, nil); text != want || len(l) != 1 || l[0].Text != want || !l[0].strong {
		t.Fatalf("Jobs offers %q", text)
	}
	run()
	u.Layout()
	o := u.Overlays()
	if len(o) != 1 || len(posts(api, "restart-prepared")) != 0 {
		t.Fatal("it asks first")
	}
	findButton(o[0].Widget, "Restart now").OnClick()
	if p := r.progressFor("a1", j, nil); p.Fix != "Restarting…" || p.Run != nil {
		t.Errorf("on its way: %+v", p)
	}
	q.drain(func() bool { return len(posts(api, "restart-prepared")) == 1 && len(r.lcRestarting) == 0 })

	// An old server that answers, and a cutover that had more steps.
	r.state.Agents[0].Live.Reachable = true
	if r.lcRestartOf("a1", cv) != "" {
		t.Error("the old server answers again")
	}
	r.state.Agents[0].Live.Reachable = false
	cv.Steps = []LcStep{{ID: "drives", State: "done"}, {ID: "prepare", State: "done"}}
	if r.lcRestartOf("a1", cv) != "" {
		t.Error("a cutover of a job that copies again")
	}
}
