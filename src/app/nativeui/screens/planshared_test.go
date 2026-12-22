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

type sharedPlanAPI struct{ pfAPI }

func (a *sharedPlanAPI) Get(ctx context.Context, path string, out any) error {
	if strings.HasPrefix(path, "/api/plans") {
		return json.Unmarshal([]byte(pfPlans[:len(pfPlans)-1]+`,"liveJobs":{"p1":["SQL01 to HV01","FS02"]},"shared":[
		 {"key":"startAt","label":"Start the first copies","why":"Live server jobs start when they are saved."},
		 {"key":"syncMinutes","label":"Sync each VM every","live":true,"why":"Each live server job starts a round this often."},
		 {"key":"throttle","label":"Bandwidth limits and business hours","live":true,"why":"Uses the same limits."},
		 {"key":"trustRoleCBT","label":"Read SQL Server and domain controllers in full at their cutover","live":true,"why":"Reads every used block."}]}`), out)
	}
	return a.pfAPI.Get(ctx, path, out)
}

// The plan form names the plan's live server jobs and tags the settings
// they follow, without moving any field (rule 371).
func TestPlanFormSharedSettings(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	j := NewJobs(&sharedPlanAPI{pfAPI{fakeAPI{rows: sampleRows()}}})
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	s := j.openPlanSettings()
	q.drain(func() bool { return s.loaded })
	s.openForm(true)
	q.drain(func() bool { return s.form != nil })
	u.Layout()
	f := s.form
	got := hbTexts(f)
	if !strings.Contains(got, "Also used by 2 live server jobs in this plan (SQL01 to HV01, FS02).") || strings.Count(got, "Also live servers") != 4 {
		t.Fatalf("form %q", got)
	}
	if a, b := f.sync.Bounds.Y, f.conc.Bounds.Y; a != b {
		t.Fatalf("sync at %v, copied at once at %v", a, b)
	}
	if a, b := f.biz.Bounds.Y, f.bizStart.Bounds.Y; a != b {
		t.Fatalf("business limit at %v, hours at %v", a, b)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "plan-shared-settings")
	f.openShared()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "plan-shared-which")

	// A new plan has no live jobs yet: nothing changes.
	s.openForm(false)
	q.drain(func() bool { return s.form != nil && !s.form.pick.loading })
	if got := hbTexts(s.form); strings.Contains(got, "live server") {
		t.Fatalf("new plan %q", got)
	}
}

type rpInPlanAPI struct{ rpAPI }

func (a *rpInPlanAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/servers":
		return json.Unmarshal([]byte(`{"ok":true,"rows":[{"key":"job:a1|j1","kind":"job","name":"SQL01","group":"p9"}]}`), out)
	case "/api/plans":
		return json.Unmarshal([]byte(`{"plans":[{"id":"p9","name":"Weekend move","settings":{"syncMinutes":10,"throttle":{"limitMbps":300,"businessMbps":50,"businessStart":7,"businessEnd":19}}}]}`), out)
	}
	return a.rpAPI.Get(ctx, path, out)
}

// The job editor shows its plan's values, locked, with the way to change
// them; a job in no plan keeps its own (rule 371).
func TestReplicateEditorFollowsThePlan(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	r := NewReplicate(&rpInPlanAPI{})
	q := make(uiThread, 64)
	r.Post = q.post
	r.Now = func() time.Time { return time.Date(2026, 12, 21, 16, 6, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), r)
	u.Resize(ui.Size{W: 1366, H: 768})
	go r.load()
	q.drain(func() bool { return r.state != nil })
	u.Layout()
	opened := ""
	r.OpenPlan = func(id string) { opened = id }
	_, job, _ := r.job("a1", "j1")
	e := r.openEditor("a1", &job)
	q.drain(func() bool { return !e.planNote.Hidden && e.disks != nil })
	if e.interval.Value != "10" || optionMissing(e.interval, "10") || syncText(10) != "Every 10 minutes" || syncText(720) != "Every 12 hours" || !e.interval.Disabled {
		t.Fatalf("interval %q", e.interval.Value)
	}
	if e.limit.Value != "300" || e.bizLimit.Value != "50" || e.bizStart.Value != "7" || e.bizEnd.Value != "19" || !e.limit.Disabled || !e.bizEnd.Disabled {
		t.Fatalf("limits %q %q %q %q", e.limit.Value, e.bizLimit.Value, e.bizStart.Value, e.bizEnd.Value)
	}
	if e.rpo.Disabled || !strings.Contains(hbTexts(e.planNote), "This server is in the plan Weekend move") {
		t.Fatal("note or the job's own settings")
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "replicate-editor-plan")
	e.planNote.Children[1].Base().Children[0].(*ui.LinkButton).OnClick()
	if opened != "p9" || r.editor != nil {
		t.Fatalf("opened %q", opened)
	}
	_, job, _ = r.job("a2", "j2")
	e = r.openEditor("a2", &job)
	q.drain(func() bool { return e.disks != nil })
	if !e.planNote.Hidden || e.interval.Disabled {
		t.Fatal("a job in no plan is locked")
	}
}
