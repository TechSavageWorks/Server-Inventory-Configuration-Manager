package screens

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A cutover that stopped keeps its reason (rule 605).
func TestAStoppedCutoverSaysWhy(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.Local)
	v := PlanVMMore{Name: "WEB01", State: "ready", CutoverMissed: now.Add(-2 * time.Hour).Format(time.RFC3339), CutoverWhy: "the old server still has users."}
	if s := v.missedText(now); !strings.Contains(s, " stopped before the old server was shut down: the old server still has users. Copies carry on.") {
		t.Fatal(s)
	}
	if s, tone, title := PlanRowHint(v, nil, nil, now); !strings.HasPrefix(s, "Cutover stopped ") || tone != "warn" || title != v.missedText(now) {
		t.Fatal(s, tone, title)
	}
	if s, _ := RowHint(JobRow{CutoverMissed: "The cutover of today 3:00 AM stopped before the old server was shut down: no room. Copies carry on."}); s != "Cutover stopped" {
		t.Fatal(s)
	}
	v.CutoverWhy = ""
	if s, _, _ := PlanRowHint(v, nil, nil, now); !strings.HasPrefix(s, "Cutover missed ") {
		t.Fatal(s)
	}
}

// A skipped cutover action is not a done one, and a plan whose VMs were
// rolled back does not promise copies (rule 605).
func TestSkippedActionsAndRolledBackPlans(t *testing.T) {
	cx := func(states ...string) *CxNow {
		c := &CxNow{}
		b, _ := json.Marshal(map[string]any{"steps": func() (l []map[string]string) {
			for _, s := range states {
				l = append(l, map[string]string{"key": s, "title": s, "state": s})
			}
			return
		}()})
		if json.Unmarshal(b, c) != nil {
			t.Fatal("json")
		}
		return c
	}
	for _, x := range []struct {
		c                 *CxNow
		chip, state, text string
	}{
		{cx("done", "done"), "Cutover actions done", "ok", "All 2 done."},
		{cx("done", "skipped"), "Cutover actions done, 1 skipped", "skip", "1 done, 1 skipped."},
		{cx("skipped", "skipped"), "Cutover actions skipped", "skip", "2 skipped."},
		{cx("skipped", "running"), "Cutover actions running", "run", "running: running."},
	} {
		if s := x.c.statusChip(false).Text; s != x.chip {
			t.Error(s, "want", x.chip)
		}
		if it := (&acCtx{cx: x.c}).cxItem(); it.state != x.state || it.text != x.text {
			t.Error(it.state, it.text)
		}
	}
	p := Plan{VMs: []PlanVM{{Name: "WEB01", State: "done", RolledBack: &PlanRollback{At: "2026-12-29T01:00:00Z"}}, {Name: "WEB02", State: "done"}}}
	p.Summary.Total, p.Summary.Done = 2, 1
	if s := PlanAdvice(p, time.Now()); s != "WEB01 was rolled back, so nothing is copied. Choose Migrate again in the row when you are ready." {
		t.Fatal(s)
	}
	p.VMs[1].State = "copying"
	if s := PlanAdvice(p, time.Now()); strings.Contains(s, "rolled back") {
		t.Fatal(s)
	}
}

// No fix-up without an account while the VM is rolled back (rule 605).
func TestNoOfflineFixUpDuringARollBack(t *testing.T) {
	g := NewGuestFix(&pfAPI{})
	g.st = &GtState{}
	g.vms = []GtVMChoice{{Name: "SQL01", ID: "ID1"}}
	g.vmName.SetValue("SQL01")
	g.step = 1
	r := RBRecord{State: "running"}
	r.New.ID = "id1"
	g.renderOffline("direct", false)
	if g.offlineB.Disabled {
		t.Fatal("not offered")
	}
	g.st.VMware.Rollback.Records = []RBRecord{r}
	g.renderOffline("direct", false)
	if !g.offlineB.Disabled || g.offlineWhy.Text != "SQL01 is being rolled back, so it is not fixed up now." {
		t.Fatal(g.offlineWhy.Text)
	}
}
