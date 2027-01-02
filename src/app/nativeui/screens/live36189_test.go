package screens

import (
	"strings"
	"testing"
)

// Only buttons and words that help in the state at hand (rule 719).
func TestTheRestartQuestionKnowsAFailover(t *testing.T) {
	rpMotionOff(t)
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	findButton(r.lcRestartBox("a1", &LcView{Done: true, Armed: true, Failover: true, Job: "j1"}, "BIRCH"), "Restart BIRCH…").OnClick()
	o := u.Overlays()
	s := textOf(o[len(o)-1].Widget)
	if !strings.Contains(s, "Was the old server turned on again? Then cancel. Once it answers here, nothing is taken over, and Start drive copies goes on copying from it.") || strings.Contains(s, "Roll back") {
		t.Error(s)
	}
}

func TestNoSyncNowWhileACutoverRuns(t *testing.T) {
	r, _, _, _, j := newCpTest(t, true)
	has := func(cv *LcView) bool {
		r.vs.Cutover = cv
		r.attachDrives()
		r.refresh()
		r.showPane()
		for _, g := range r.tasks.Groups {
			for _, x := range g.Tasks {
				if x.Text == "Sync now" {
					return true
				}
			}
		}
		return false
	}
	j.Status.State = "idle"
	if !has(nil) {
		t.Fatal("no Sync now without a cutover")
	}
	if has(&LcView{Agent: "a1", Job: "j1", Failover: true, Running: true, Steps: []LcStep{{ID: "prepare", State: "running"}}}) {
		t.Error("Sync now while the failover prepares itself")
	}
}

func TestASilentDriveOffersToCopyAgain(t *testing.T) {
	rpMotionOff(t)
	n := newDriveInspectorForTest(t)
	p := n.item().Pair
	look := func(text string, hidden bool) {
		t.Helper()
		n.render()
		if n.retry.Text != text || n.primary.Hidden != hidden {
			t.Errorf("%q, services button hidden %v", n.retry.Text, n.primary.Hidden)
		}
	}
	look("Retry shadow copy", false)
	p.Error = "The old server stopped answering during the copy. What was already copied is kept."
	look("Copy again", true)
	p.Error, p.NoAnswer = "", "2027-01-02T10:00:00Z"
	look("Copy again", true)
	n.primary.Text = "Open in Replicate servers"
	look("Copy again", false)
	p.NoAnswer = ""
	look("Retry shadow copy", false)
}

func newDriveInspectorForTest(t *testing.T) *DriveInspector {
	t.Helper()
	r, _, u, _, _ := newCpTest(t, false)
	r.ctx = &u.Ctx
	p := VSPair{Letter: "D", Dest: "E:", State: "failed"}
	it := PairItem(p, "", &VSPlan{Source: "BIRCH", Pairs: []VSPair{p}}, "BIRCH", r.Now())
	it.Key = "file:D"
	return r.openDriveInspector("a1", "j1", []DriveItem{it}, it.Key)
}
