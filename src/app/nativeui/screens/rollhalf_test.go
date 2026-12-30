package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

const halfStopped = "The new VM is off, but the old VM did not start. Follow the steps below."

type halfAPI struct{ fakeAPI }

func (a *halfAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/plans" {
		return json.Unmarshal([]byte(`{"plans":[{"id":"p1","name":"Wave 1","settings":{"node":"HV02"},"vms":[
 {"id":"v7","name":"DESK07","state":"done","seeded":true,"hyperVId":"id-7","rolledBack":{"at":"2026-12-21T07:40:00Z","partial":true,"newId":"id-7","newName":"DESK07","host":"HV02","message":"`+halfStopped+`"}}],
 "summary":{"total":1,"rolledBack":1,"halfBack":1}}]}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func halfRecord(state string) *AfterCutover {
	a := &AfterCutover{}
	r := RBRecord{ID: "r7", Name: "DESK07", State: state, Message: halfStopped, Manual: []string{"Open Hyper-V Manager for HV01.", "Start DESK07 there."}}
	r.Source.Name = "DESK07"
	a.Rollback.Records = []RBRecord{r}
	return a
}

// A roll back whose old VM did not start is red, says that both VMs are off
// and offers only Roll back again (rule 621, fault 240).
func TestPartlyRolledBackSaysBothAreOff(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	row := JobRow{Key: "plan:p1|v7", Kind: "plan", Plan: "p1", VM: "v7", Method: "Migration plan", Name: "DESK07", State: "rolledback", StateText: halfBackText, Percent: -1, LagSeconds: -1,
		Reason: "Partly rolled back", RolledBack: &PlanRollback{Partial: true, Message: halfStopped}}
	rows := append(sampleRows(), row)
	j := NewJobs(&halfAPI{fakeAPI{rows: rows}})
	q := make(uiThread, 32)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == len(rows) && j.plansMore != nil })
	show := func(state string) (string, map[string]int) {
		j.after = halfRecord(state)
		j.refresh()
		j.list.Selected = row.Key
		j.showPane()
		u.Layout()
		tasks := map[string]int{}
		if j.tasks.Primary != nil {
			tasks[j.tasks.Primary.Text]++
		}
		for _, g := range j.tasks.Groups {
			for _, x := range g.Tasks {
				tasks[x.Text]++
			}
		}
		for _, x := range j.tasks.Danger {
			tasks[x.Text]++
		}
		return hbTexts(j.body), tasks
	}
	got, tasks := show("partial")
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "jobs-half-back")
	for _, want := range []string{"Partly rolled back 2026-12-21", "Both VMs are off, so nobody can use this server now. The old VM was not started, and the new VM DESK07 was turned off on HV02. Nothing is lost.", halfStopped, "Start DESK07 there."} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "runs again") || strings.Contains(got, "Diagnose") {
		t.Error(got)
	}
	if p := j.tasks.Primary; p == nil || p.Text != againText {
		t.Errorf("the next step is %+v", p)
	}
	if tasks[againText] != 1 || tasks["Roll back…"]+tasks["Migrate again"]+tasks["Delete the new VM"]+tasks["Start problem"] != 0 {
		t.Error(tasks)
	}
	r := j.byKey[row.Key]
	if hint, tone := RowHint(r); hint != bothOffText || tone != "bad" {
		t.Error(hint, tone)
	}
	if fix, run := j.rowFix(r); fix != againText || run == nil {
		t.Error("row fix", fix)
	}
	if m := j.rowTrackStates(r); m[3] != trkFailed {
		t.Error(m)
	}
	// New migration's Status has no Tasks: the box has the button there, and
	// Roll back… stands beside the time.
	j.after.Rollback.Records[0].Steps = []RBStep{{State: "failed", Message: "The old VM did not start: no memory\r\n\r\nis free."}}
	cell, cut := j.PlanVMState(&u.Ctx, "p1", "v7")
	if b := findButton(cell, againText); b == nil || b.Kind != ui.BtnPrimary {
		t.Error("Status has no", againText, hbTexts(cell))
	}
	if len(cut) == 0 || findButton(cut[0], againText) == nil {
		t.Error("no Roll back beside the time")
	}
	if txt := hbTexts(cell); !strings.Contains(txt, "The old VM did not start: no memory is free.\n"+halfStopped) {
		t.Error("the reason comes first", txt)
	}
	v := &j.plansMore.Plans[0].VMs[0]
	was7, full := v.RolledBack, *v.RolledBack
	full.Partial, full.Message, full.NewID = false, "the old one is back: its system answers.", "n7"
	v.RolledBack = &full
	cell, _ = j.PlanVMState(&u.Ctx, "p1", "v7")
	if findButton(cell, "Migrate again") == nil || findButton(cell, "Delete the new VM") == nil {
		t.Error("a rolled back VM has no next step in Status", hbTexts(cell))
	}
	full.Step = "delete"
	if cell, _ = j.PlanVMState(&u.Ctx, "p1", "v7"); !findButton(cell, "Migrate again").Disabled {
		t.Error("Migrate again while it works")
	}
	v.RolledBack = was7
	got, tasks = show("running")
	if !strings.Contains(got, "Rolling back again") || tasks[againText]+tasks["Migrate again"] != 0 {
		t.Error(got, tasks)
	}
}

// A VM whose roll back runs isn't cut over and its plan isn't done (fault 239).
func TestARunningRollBackIsNotDone(t *testing.T) {
	var st PlansState
	(&halfAPI{}).Get(context.Background(), "/api/plans", &st)
	p := st.Plans[0]
	if s, tone := PlanState(p.Summary, true); s != "1 partly rolled back" || tone != "failed" {
		t.Error(s, tone)
	}
	if a := PlanAdvice(p, time.Now()); a != "DESK07 is only partly rolled back: the old VM and the new VM are both off. Choose Roll back again in the row." {
		t.Error(a)
	}
	first := []Plan{{Summary: PlanSummary{Total: 1, Done: 1}, VMs: []PlanVM{{ID: "v7", Name: "DESK07", State: "done"}}}}
	for _, ps := range [][]Plan{st.Plans, first} {
		markRolling(ps, halfRecord("running").runsNow, nil)
		p := ps[0]
		if s, _ := PlanState(p.Summary, false); s != "Rolling back" || p.Summary.Done+p.Summary.RolledBack+p.Summary.HalfBack != 0 {
			t.Error(s, p.Summary)
		}
		if a := PlanAdvice(p, time.Now()); a != "A VM is being rolled back: the old VM takes over again." {
			t.Error(a)
		}
		if v := p.VMs[0]; !PlanMatches(v, "rolling") || PlanMatches(v, "done") || PlanMatches(v, "rolledBack") || !PlanMatches(v, "total") {
			t.Error("tiles pick the wrong VMs")
		}
		if n := len(planTilesFor(p.Summary)); n != 9 || planSegs(p.Summary)[0].what != "rolling back" {
			t.Error(n, planSegs(p.Summary))
		}
	}
}

// Such a VM can't be picked for another move, with or without its plan.
func TestPartlyRolledBackIsNotFree(t *testing.T) {
	r := halfRecord("partial").Rollback.Records
	r[0].CutoverAt, r[0].Source.VMID, r[0].Source.Server = "2026-12-21T07:00:00Z", "vm-7", "VC01"
	if got := movedOnRecord(r, "VC01", "", "vm-7", "poweredOff"); !strings.HasPrefix(got, "Partly rolled back: both VMs are off.") {
		t.Error(got)
	}
	r[0].Message = "DESK07 is back on the old VM, but its DNS records could not be put back."
	if got := movedOnRecord(r, "VC01", "", "vm-7", "poweredOff"); got != "" {
		t.Error(got)
	}
	if got := rolledBackIn("Wave 1", true); !strings.Contains(got, "both VMs are off") {
		t.Error(got)
	}
}
