package screens

import (
	"strings"
	"testing"
)

// After a failover that was called off because the old server came back by
// itself, going on with the copies is the main button (rule 717).
func TestACalledOffFailoverOffersToGoOn(t *testing.T) {
	r, a, _, q, j := newCpTest(t, true)
	cv := &LcView{Agent: "a1", Job: "j1", Failover: true, Running: true, Steps: []LcStep{{ID: "prepare", State: "running"}}}
	r.vs.Cutover = cv
	show := func() {
		r.attachDrives()
		r.refresh()
		r.showPane()
	}
	r.note, r.isErr = rmFailing, false
	show()
	if s := hbTexts(r.body); !strings.Contains(s, rmFailing) {
		t.Fatal("the failover's line is gone while it runs", s)
	}
	cv.Running, cv.CameBack, cv.Error = false, "2027-01-02T10:00:00Z", "the old server answers again"
	show()
	p := r.tasks.Primary
	if p == nil || p.Text != "Start drive copies" || p.Disabled {
		t.Fatalf("main button %+v", p)
	}
	if r.canOpenCut("a1", "j1", *j) {
		t.Error("Cut over can still be opened")
	}
	if s := hbTexts(r.body); strings.Contains(s, rmFailing) {
		t.Error("it still says that it fails over")
	}
	p.OnClick()
	q.drain(func() bool { return len(posts(a, "resumecopies")) == 1 && !r.busy })
	// Another note stays, and after a rollback the button goes.
	r.note = "Saved."
	show()
	if r.note != "Saved." {
		t.Error("another note was removed")
	}
	cv.RolledBack = "2027-01-02T10:05:00Z"
	show()
	if p := r.tasks.Primary; p != nil && p.Text == "Start drive copies" {
		t.Error("the button stays after the rollback")
	}
}
