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
		 {"key":"startAt","label":"Start the first copies","live":true,"why":"Live server jobs start when they are saved."},
		 {"key":"syncMinutes","label":"Sync each VM every","live":true,"why":"Each live server job starts a round this often."},
		 {"key":"concurrency","label":"VMs copied at once","live":true,"why":"At most this many at the same time."},
		 {"key":"testSwitch","label":"Network for test VMs","live":true,"why":"A test VM is put on this network."},
		 {"key":"keepMac","label":"Keep each adapter's MAC address","why":"New addresses for now."},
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
	if !strings.Contains(got, "Also used by 2 live server jobs in this plan (SQL01 to HV01, FS02).") || strings.Count(got, "Also live servers") != 7 {
		t.Fatalf("form %q", got)
	}
	if a, b := f.sync.Bounds.Y, f.conc.Bounds.Y; a != b {
		t.Fatalf("sync at %v, copied at once at %v", a, b)
	}
	if a, b := f.biz.Bounds.Y, f.bizStart.Bounds.Y; a != b {
		t.Fatalf("business limit at %v, hours at %v", a, b)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "plan-shared-settings")
	f.sharedFold.set(true)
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
		return json.Unmarshal([]byte(`{"plans":[{"id":"p9","name":"Weekend move","settings":{"syncMinutes":10,"concurrency":3,"startAt":"2026-12-22T03:00:00Z","throttle":{"limitMbps":300,"businessMbps":50,"businessStart":7,"businessEnd":19}}}]}`), out)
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
	if got := hbTexts(e.planNote); !strings.Contains(got, "takes its turn (3 first copies at once) as the plan says. Its first copy starts at ") {
		t.Fatalf("note %q", got)
	}
	// A job that exists keeps the start it has; it never gets a new one.
	spec := map[string]any{}
	if e.planStart(spec); len(spec) != 0 {
		t.Fatal(spec)
	}
	had := *e.job
	had.Spec.FirstRoundAt = "2026-12-22T01:00:00Z"
	e.job = &had
	if e.planStart(spec); spec["firstRoundAt"] != "2026-12-22T01:00:00Z" {
		t.Fatal(spec)
	}
	// A new job waits for the plan's start, or a minute for its turn.
	fresh := &rpEditor{r: r, plan: e.plan}
	if fresh.planStart(spec); spec["firstRoundAt"] != "2026-12-22T03:00:00Z" {
		t.Fatal(spec)
	}
	now := *e.plan
	now.Settings.StartAt = "0001-01-01T00:00:00Z"
	fresh.plan = &now
	if fresh.planStart(spec); spec["firstRoundAt"] != "2026-12-21T16:07:00Z" {
		t.Fatal(spec)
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

type fvPlanAPI struct {
	fvAPI
	keepTime bool
}

func (a *fvPlanAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/servers":
		return json.Unmarshal([]byte(`{"ok":true,"rows":[{"key":"job:a1|j1","kind":"job","job":"j1","name":"APP01","group":"p9","roles":["dc"]}]}`), out)
	case "/api/plans":
		keep := "false"
		if a.keepTime {
			keep = "true"
		}
		return json.Unmarshal([]byte(`{"plans":[{"id":"p9","name":"Weekend move","settings":{"testSwitch":"Isolated","startVms":false,"cluster":true,"keepTimeSync":`+keep+`}}]}`), out)
	case "/api/state":
		return json.Unmarshal([]byte(`{"vmware":{"hostStorage":{"clustered":true}}}`), out)
	}
	return a.fvAPI.Get(ctx, path, out)
}

func (a *fvPlanAPI) Post(ctx context.Context, path string, body, out any) error {
	_ = a.fvAPI.Post(ctx, path, body, out)
	return json.Unmarshal([]byte(`{"failover":{"notes":["Time synchronization is off for APP01."]}}`), out)
}

// Start VMs from copies takes the plan's test network, start and cluster
// choices once per boot disk, and a domain controller's production VM gets
// time synchronization turned off unless the plan keeps it (rule 371).
func TestCopiesFailoverFollowsThePlan(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	for _, keep := range []bool{false, true} {
		f := NewCopiesFailover(&fvPlanAPI{keepTime: keep})
		q := make(uiThread, 64)
		f.Post = q.post
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
		u.Resize(ui.Size{W: 1366, H: 1400})
		u.Layout()
		f.load(true, false)
		f.loadExtras()
		q.drain(func() bool { return f.st != nil && len(f.plans) > 0 })
		u.Layout()
		if f.sw.Value != "Isolated" || f.netSource.Text != "On Isolated, the plan Weekend move's network for test VMs." {
			t.Fatalf("test switch %q note %q", f.sw.Value, f.netSource.Text)
		}
		if req, _ := f.StartRequest(); req["mode"] != "test" || req["timeSyncOff"] != nil {
			t.Fatal(req)
		}
		// A choice by hand stays.
		f.sw.Value = ""
		f.fillNetwork()
		if f.sw.Value != "" || !strings.HasPrefix(f.netSource.Text, "A test VM starts with its network not connected") {
			t.Fatalf("by hand %q note %q", f.sw.Value, f.netSource.Text)
		}
		f.testMode.On, f.prodMode.On = false, true
		f.modeChanged(true)
		if f.startVM.Checked || !f.cluster.Checked {
			t.Fatal("start or cluster does not follow the plan")
		}
		req, bad := f.StartRequest()
		if bad != "" || req["cluster"] != true || req["start"] != false || (req["timeSyncOff"] == true) == keep {
			t.Fatal(bad, req)
		}
		f.startVM.Checked = true
		f.fillNetwork()
		if !f.startVM.Checked {
			t.Fatal("a change by hand did not stay")
		}
		f.startNow()
		q.drain(func() bool { return !f.busy })
		if !strings.HasSuffix(f.status.Text, "Time synchronization is off for APP01.") {
			t.Fatalf("status %q", f.status.Text)
		}
		// Back to a test: the plan's network is filled again.
		f.testMode.On, f.prodMode.On = true, false
		f.modeChanged(false)
		if f.sw.Value != "Isolated" {
			t.Fatal("test network not filled again")
		}
	}
}
