package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A plan with a roll back that did not finish is not done (fault 305).
func TestPlanWithAnOpenRollBackIsNotDone(t *testing.T) {
	a := &AfterCutover{}
	a.Rollback.Records = []RBRecord{{ID: "r1", Name: "APP01", State: "failed", Message: "The application closed while this roll back ran."}}
	ps := []Plan{{Summary: PlanSummary{Total: 2, Done: 2}, VMs: []PlanVM{{ID: "1", Name: "APP01", State: "done"}, {ID: "2", Name: "APP02", State: "done"}}}}
	markRolling(ps, a.runsNow, a.backOpen)
	p := ps[0]
	if s, tone := PlanState(p.Summary, false); s != "Roll back not finished" || tone != "failed" || p.Summary.Done != 1 {
		t.Error(s, tone, p.Summary)
	}
	if got := PlanAdvice(p, time.Now()); got != "The roll back of APP01 did not finish, so this server may be down. Choose Roll back again in the row." {
		t.Error(got)
	}
	if segs := planSegs(p.Summary); len(segs) != 2 || segs[1].what != "with a roll back that did not finish" || segs[1].tone != "bad" {
		t.Error(segs)
	}
	v := PlanVMMore{}
	v.Name, v.State = "APP01", "done"
	if text, tone, _ := PlanRowHint(v, nil, a, time.Now()); text != "Server may be down" || tone != "bad" {
		t.Error(text, tone)
	}
}

// Until the new host was read, nothing offers to write to the copies (fault
// 306), and a paused VM says so beside its stopped cutover (fault 310).
func TestNoCopyWhileTheNewVMMayRun(t *testing.T) {
	v := PlanVMMore{}
	v.State = "failed"
	for _, x := range []struct {
		d    PlanDown
		want bool
	}{
		{PlanDown{State: "unknown"}, true},
		{PlanDown{State: "unknown", Problem: "hv01 did not answer."}, false},
		{PlanDown{State: "off"}, false},
		{PlanDown{State: "off", New: "off"}, false},
		{PlanDown{State: "off", New: "unknown"}, true},
		{PlanDown{State: "off", New: "runs"}, true},
	} {
		d := x.d
		if v.Down = &d; v.downMayRun() != x.want {
			t.Errorf("%+v", d)
		}
	}
	v.Down, v.Paused, v.Error = nil, true, "The cutover failed."
	if text, _, _ := PlanRowHint(v, nil, nil, time.Now()); text != "Cutover failed, paused" {
		t.Error(text)
	}
	j := NewJobs(&fakeAPI{})
	for state, want := range map[string]string{"off": "Finish the cutover with the new VM named below, or start", "none": "Fix the cause shown here and cut over again, or start"} {
		box := j.downBox(&PlanDown{State: "off", New: state}, "p1", "Wave 1", "vm-a", "APP01", false, "")
		if got := hbTexts(box); !strings.Contains(got, want) {
			t.Error(state, got)
		}
	}
}

// An old VM that did not answer after its roll back can be read again (fault
// 309).
func TestAnOldVMIsReadAgain(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	v := &PlanVMMore{RolledBack: &PlanRollback{Message: "APP01 is back on the old VM, but its system has not answered yet."}}
	v.Name, v.State = "APP01", "done"
	j.plansMore = &PlansMore{Plans: []PlanMore{{ID: "p1", VMs: []PlanVMMore{*v}}}}
	j.after = &AfterCutover{}
	j.after.Rollback.Records = []RBRecord{{ID: "r1", Name: "APP01", State: "done", Message: v.RolledBack.Message}}
	box := j.rollbackBox(JobRow{Key: "plan:p1|", Kind: "plan", Plan: "p1", Name: "APP01"})
	if box == nil {
		t.Fatal("no box")
	}
	if b := findButton(box, "Check now"); b == nil || b.Tooltip != rbReadsOld {
		t.Error("no Check now")
	}
	j.rbReads = map[string]bool{"r1": true}
	if b := findButton(j.rollbackBox(JobRow{Key: "plan:p1|", Kind: "plan", Plan: "p1", Name: "APP01"}), "Checking the VMs…"); b == nil || !b.Disabled {
		t.Error("it does not say that it reads")
	}
}

// The advice for a full drive at a cutover is read from the page.
func TestNotEnoughSpaceAdvice(t *testing.T) {
	loadCatalog(t)
	e := ErrorExplain("There is not enough free space in C:\\Hyper-V.\nFree some, then cut over again.")
	if e == nil || e.Title != "Not enough free space" {
		t.Errorf("%+v", e)
	}
}

// A fix button in a row is whole: the words beside it give way, but never
// all of them (rule 702, before it fault 312).
func TestARowsFixButtonIsWhole(t *testing.T) {
	r := JobRow{Kind: "plan", State: "failed", Name: "APP01", PlanHint: "Server is off", PlanTone: "bad"}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 400, H: 60})
	cell := ui.Rect{X: 10, Y: 10, W: 220, H: 32}
	c := &nativeuitest.SVGCanvas{}
	const fix = "Finish the cutover"
	r.PlanHint = "The old server is on again since its cutover"
	at, shown := paintNow(&u.Ctx, c, r, cell, fix)
	if !shown || at.Right() > cell.Right() || at.W < fixW(&u.Ctx, fix)-0.5 || at.X < cell.X+48 || !strings.Contains(c.String(), "The old") {
		t.Error(at, shown, fixW(&u.Ctx, fix))
	}
}
