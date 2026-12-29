package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A roll back ended the fix-up: its step says so and offers no second try,
// and what a start check found before is not shown (rule 604).
func TestARollBackEndsTheFixUp(t *testing.T) {
	rows := append(sampleRows(), JobRow{Key: "plan:p1|v5", Kind: "plan", Plan: "p1", VM: "v5", Name: "SQL01", State: "cutover", Percent: -1})
	j := NewJobs(&acAPI{fakeAPI{rows: rows}})
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) })
	c := j.acContext(j.row("plan:p1|v5"))
	c.hyperVID = "id1"
	c.fx = &FixupNow{VM: "SQL01", HyperVID: "id1", State: "skipped"}
	if s := hbTexts(ui.VBox(0, j.acDetailParts(c)...)); !strings.Contains(s, "Fix up now") {
		t.Fatal("a skipped fix-up has no second try")
	}
	c.fx.RolledBack, c.fx.Message = true, "SQL01 was rolled back to its old VM before its fix-up had finished, so the fix-up ended."
	it := c.fixItem()
	if it.state != "skip" || it.text != c.fx.Message || it.action != nil {
		t.Fatalf("%+v", it)
	}
	s := hbTexts(ui.VBox(0, j.acDetailParts(c)...))
	for _, no := range []string{"Fix up now", "Fix up without an account…", "Mark as fixed up"} {
		if strings.Contains(s, no) {
			t.Fatal("offered after the roll back:", no)
		}
	}

	v := &PlanVMMore{Diag: &PlanDiag{At: "2026-12-29T01:00:00Z"}, RolledBack: &PlanRollback{At: "2026-12-29T02:00:00Z"}}
	if !v.diagBeforeRollback() {
		t.Fatal("a check from before the roll back")
	}
	v.Diag.At = "2026-12-29T03:00:00Z"
	if v.diagBeforeRollback() {
		t.Fatal("a check after the roll back counts")
	}
	v.Name = "SQL01"
	if !diagOffered(v, j.after) {
		t.Fatal("the check is offered")
	}
	j.after.Rollback.Records[0].State = "running"
	if diagOffered(v, j.after) {
		t.Fatal("the check is offered during the roll back")
	}
}

// Prepare and fix up lists a rolled-back VM as that, not as cut over.
func TestTheVMListKnowsRollBacks(t *testing.T) {
	g := NewGuestFix(&pfAPI{})
	g.Now = func() time.Time { return time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC) }
	g.st = &GtState{}
	g.vms = []GtVMChoice{{Name: "SQL01", ID: "ID1", CutOver: "2026-12-29T08:00:00Z", Via: "plan Wave 1", Fix: "waiting"}}
	r := RBRecord{Name: "SQL01", State: "running", Finished: "2026-12-29T10:00:00Z"}
	r.New.ID = "id1"
	text := func() string { g.renderFixState("", ""); return g.vmPick.Options[1].Text }
	g.renderVMs()
	if s := text(); !strings.Contains(s, "cut over ") {
		t.Fatal(s)
	}
	g.st.VMware.Rollback.Records = []RBRecord{r}
	if s := text(); s != "SQL01 (being rolled back)" {
		t.Fatal(s)
	}
	g.st.VMware.Rollback.Records[0].State = "done"
	if s := text(); !strings.HasPrefix(s, "SQL01 (rolled back ") || strings.Contains(s, "cut over") {
		t.Fatal(s)
	}
	g.st.VMware.Rollback.Records[0].State = "failed"
	if s := text(); !strings.Contains(s, "cut over ") {
		t.Fatal(s)
	}
}
