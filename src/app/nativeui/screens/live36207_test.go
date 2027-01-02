package screens

import (
	"strings"
	"testing"
	"time"
)

// A drive that was left out says so on its card (rule 750).
func TestALeftOutDriveSaysSo(t *testing.T) {
	p := VSPair{Letter: "D", LeftOut: true, UsedBytes: 5 << 30}
	pl := &VSPlan{Pairs: []VSPair{p}}
	if it := PairItem(p, "", pl, "TGT01", time.Now()); it.Badge != "Not copied" || it.Amount != "Stays on the old server" || it.Where != "Left out, as chosen" {
		t.Errorf("%q %q %q", it.Badge, it.Amount, it.Where)
	}
	p.LeftOut = false
	if it := PairItem(p, "", pl, "TGT01", time.Now()); it.Badge != "Pick destination" || it.Where != "Goes to not chosen yet" {
		t.Errorf("%q %q", it.Badge, it.Where)
	}
}

// The tick names the shared folders that stay behind, Finish by hand needs it
// too (rule 750), and a cutover that was rolled back doesn't answer it (753).
func TestSharesThatStayBehind(t *testing.T) {
	r, a, _, _, j := newCpTest(t, true)
	j.Spec.FilesOnly, j.Spec.Disks = true, nil
	r.openCutForm("a1", "j1")
	w := r.cut
	set := func(s ...string) string {
		r.state.Readiness = map[string]RdyResult{"a1/j1": {Checks: []RdyCheck{{ID: "left-out", Shares: s}}}}
		w.sync()
		return w.left.Text
	}
	if s := set("Sales"); !strings.HasSuffix(s, "does not get them. The shared folder Sales is there too, so users cannot open it on the new server.") {
		t.Error(s)
	}
	if s := set("A", "B", "C", "D", "E", "F", "G"); !strings.HasSuffix(s, " The shared folders A, B, C, D, E and 2 more are there too, so users cannot open them on the new server.") {
		t.Error(s)
	}
	n := len(a.posted())
	w.tick.Checked = true
	if w.doByHand(); !strings.HasPrefix(w.status.Text, "Tick that E: stays") || len(a.posted()) != n {
		t.Errorf("by hand: %q", w.status.Text)
	}
	cv := &LcView{Agent: "a1", Job: "j1", Steps: []LcStep{{ID: "shutdown", State: "done"}}}
	if tg := rpTargetForJob(r.state, *j); tg != nil {
		tg.Live.Info = &RpTargetInfo{LiveCut: cv}
	} else {
		r.vs.Cutover = cv
	}
	pl := r.net.livePlanFor("a1", *j)
	if s := w.leftPairs(*j, pl); len(s) != 0 {
		t.Errorf("the old server is off: %q", s)
	}
	cv.RolledBack = "2027-01-02T12:00:00Z"
	if s := w.leftPairs(*j, pl); len(s) != 1 {
		t.Errorf("rolled back: %q", s)
	}
}
