package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// hostAPI is pfAPI on a computer that is a Hyper-V host or not.
type hostAPI struct {
	pfAPI
	here bool
}

func (a *hostAPI) Get(ctx context.Context, path string, out any) error {
	if err := a.pfAPI.Get(ctx, path, out); err != nil || !strings.HasPrefix(path, "/api/plans") {
		return err
	}
	b, _ := json.Marshal(map[string]bool{"hyperVHere": a.here})
	return json.Unmarshal(b, out)
}

// A new plan starts in New migration on a computer that is no Hyper-V host,
// and in Plan settings with the chosen VMs ticked on one (rule 614).
func TestNewPlanWhereItCanFinish(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	for _, here := range []bool{true, false} {
		j := NewJobs(&hostAPI{pfAPI{fakeAPI{rows: sampleRows()}}, here})
		q := make(uiThread, 64)
		j.Post = q.post
		went, ids := 0, []string(nil)
		j.StartElsewhere = func(x []string) { went, ids = went+1, x }
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
		u.Resize(ui.Size{W: 1366, H: 768})
		s := j.openPlanSettings()
		q.drain(func() bool { return s.state != nil })
		if !here {
			s.newPlan.OnClick()
			if went != 1 || ids != nil || s.form != nil {
				t.Error("New plan went to", went, ids)
			}
			// Before the plans are read, the answer decides.
			j.NewPlan(nil, []string{"vm-4"}, "Wave 1")
			q.drain(func() bool { return went == 2 })
			if len(ids) != 1 || ids[0] != "vm-4" {
				t.Error(ids)
			}
			continue
		}
		// WEB01 can move; the template can't.
		s.startNew([]string{"vm-4", "vm-8"}, "Wave 1")
		q.drain(func() bool { return s.form != nil && !s.form.pick.loading })
		if got := s.form.pick.Chosen(); len(got) != 1 || got[0] != "vm-4" || s.form.name.Value != "Wave 1" || went != 0 {
			t.Error(got, s.form.name.Value, went)
		}
		s.openForm(false)
		q.drain(func() bool { return s.form != nil && !s.form.pick.loading && s.formWait.Hidden })
		if got := s.form.pick.Chosen(); len(got) != 0 || s.form.name.Value != "" {
			t.Error("the next new plan starts with", got)
		}
	}
}

// History opens at a chosen file share move, and the badge beside a VM's
// name says that its roll back runs.
func TestShareMoveHistoryAndRollingBackBadge(t *testing.T) {
	h := &HistoryView{list: &ui.List{}, state: &HistoryState{}}
	h.state.Migrations = []Migration{{ID: "m1", AgentID: "a", JobID: "b"}, {ID: "m2"}}
	for id, r := range map[string]*JobRow{"m2": {Kind: "task", History: "m2"}, "": {Kind: "task", History: "gone", Agent: "a", Job: "b"}, "m1": {Kind: "job", Agent: "a", Job: "b"}} {
		h.want = r
		if got := h.takeWant(); got != id {
			t.Errorf("%q, not %q", got, id)
		}
	}
	a := &AfterCutover{}
	a.Rollback.Records = []RBRecord{{Name: "APP01", State: "running"}, {Name: "APP02", State: "done"}}
	if !a.runsNow("app01") || a.runsNow("APP02") || (*AfterCutover)(nil).runsNow("APP01") {
		t.Error("runsNow")
	}
}

// Every state of the plan list has a color of its own to be read in.
func TestEveryPlanStateIsReadable(t *testing.T) {
	for _, p := range []struct {
		sm     PlanSummary
		paused bool
	}{{PlanSummary{}, true}, {PlanSummary{Total: 2, Failed: 1}, false}, {PlanSummary{Total: 1, Done: 1}, false}, {PlanSummary{Total: 2, RolledBack: 1}, false}, {PlanSummary{Total: 2, Copying: 1}, false}} {
		if s, tone := PlanState(p.sm, p.paused); s == "" || planStateInk[tone].A == 0 {
			t.Errorf("%q in %q cannot be read", s, tone)
		}
	}
}
