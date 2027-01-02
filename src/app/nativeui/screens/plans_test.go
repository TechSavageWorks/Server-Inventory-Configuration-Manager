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

// plansAPI answers /api/plans with a fictional plan; Jobs routes go to fakeAPI.
type plansAPI struct{ fakeAPI }

const plansJSON = `{"plans":[{"id":"p1","name":"Head Office","server":"vcenter.example.com","paused":false,"throttle":"no limit","cutovers":1,
 "settings":{"startAt":"0001-01-01T00:00:00Z","syncMinutes":15,"concurrency":2,"cluster":true,"disconnectSource":true,"keepSourceName":false},
 "summary":{"total":5,"waiting":0,"copying":2,"ready":2,"testing":0,"scheduled":1,"done":1,"failed":0},
 "vms":[
  {"id":"vm-1","name":"APP01","wave":2,"state":"ready","seeded":true,"lastSync":"2026-12-21T08:50:00Z","testedAt":"2026-12-20T10:00:00Z","cutoverAt":"2026-12-22T23:00:00Z"},
  {"id":"vm-2","name":"APP02","wave":2,"state":"ready","seeded":true,"lastSync":"2026-12-21T08:52:00Z","testedAt":"2026-12-20T11:00:00Z"},
  {"id":"vm-3","name":"FS01","wave":3,"state":"copying","seeded":false},
  {"id":"vm-4","name":"SQL01","wave":4,"state":"copying","seeded":false,"roles":["sql"],"overrides":{"syncMinutes":5}},
  {"id":"vm-5","name":"DC01","wave":1,"state":"done","seeded":true}]},
 {"id":"p2","name":"Branch","server":"esx-lab.example.com","paused":true,"throttle":"no limit","settings":{"syncMinutes":60,"concurrency":1},"summary":{"total":1,"waiting":1},"vms":[{"id":"vm-9","name":"PRINT01","state":"waiting"}]}]}`

func (p *plansAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/plans" {
		return json.Unmarshal([]byte(plansJSON), out)
	}
	if path == "/api/netuse" {
		return json.Unmarshal([]byte(netUseJSON(path)), out)
	}
	return p.fakeAPI.Get(ctx, path, out)
}

func (p *plansAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/plans" {
		p.fakeAPI.Post(ctx, path, body, nil)
		if m, ok := out.(*map[string]any); ok {
			*m = map[string]any{"sync": map[string]any{"queued": 3.0, "skipped": []any{"DC01 is cut over"}}}
		}
		return nil
	}
	return p.fakeAPI.Post(ctx, path, body, out)
}

func TestPlanHelpers(t *testing.T) {
	var st PlansState
	if err := json.Unmarshal([]byte(plansJSON), &st); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	p := st.Plans[0]
	want := []PlanSetting{
		{"Moves to", "This Hyper-V host", "From vcenter.example.com"},
		{"Keeps in sync", "Every 15 min", "Each VM, until its cutover"},
		{"VMs copied at once", "2", "1 VM with settings of its own"},
		{"Bandwidth", "No limit", "Copies may use the full network"},
		{"High availability", "Yes, clustered", "New VMs join the failover cluster"},
		{"Old VM after cutover", "Network disconnected, renamed MIGRATED", "Shut down and kept for roll back"},
		{"New VMs", "Fixed up by hand", "Use Prepare and fix up on each VM"},
		{"After cutover", "New VMs stay off", "Adapters get new MAC addresses"},
		{"Test VMs", "Disconnected", "Production is never touched by a test"},
	}
	for i, c := range PlanSettingCards(p, now, nil) {
		if c != want[i] {
			t.Errorf("card %+v, want %+v", c, want[i])
		}
	}
	p2 := p
	p2.Settings.RemoteHost, p2.Settings.Node, p2.Settings.RenameAfterHours, p2.Settings.TestSwitch = "HV-CLUSTER", "HV01", 48, "Lab"
	p2.Settings.StartAt, p2.Throttle = "2026-12-22T03:00:00Z", "50 Mbps in business hours"
	c := PlanSettingCards(p2, now, nil)
	if c[0].Value != "Hyper-V host HV01" || c[0].Sub != "From vcenter.example.com, in HV-CLUSTER, run from this computer" ||
		c[1].Sub != "First copies start 2026-12-22 3:00 AM" || c[3].Sub != "Business hours are Monday to Friday" ||
		c[5].Value != "Network disconnected, renamed MIGRATED after 2 days" || c[8].Value != "On Lab" {
		t.Errorf("%+v", c)
	}
	// Four in sync of which one is scheduled count once each.
	var parts []string
	for _, g := range planSegs(PlanSummary{Total: 6, Done: 1, Ready: 4, Scheduled: 1, Waiting: 1}) {
		parts = append(parts, plural(g.n, "VM")+" "+g.what)
	}
	if got := strings.Join(parts, ", "); got != "1 VM cut over, 3 VMs in sync, 1 VM cutover scheduled, 1 VM waiting for the first copy" {
		t.Error(got)
	}
	act := Plan{Summary: PlanSummary{Total: 2}, VMs: []PlanVM{
		{Name: "A", LastSync: "2026-12-21T08:00:00Z", NextSync: "2026-12-21T09:15:00Z"},
		{Name: "B", LastSync: "2026-12-21T08:30:00Z", NextSync: "2026-12-21T09:05:00Z"}}}
	if got := planActivity(act, now); got != "Last activity: synced B, 2026-12-21 8:30 AM · Next sync: 2026-12-21 9:05 AM" {
		t.Error(got)
	}
	act.Paused = true
	if got := planActivity(act, now); !strings.HasSuffix(got, " · Paused: nothing copies until you resume it.") {
		t.Error(got)
	}
	if got := planActivity(Plan{Summary: PlanSummary{Total: 1, Done: 1}}, now); got != "Every VM is cut over; nothing more copies." {
		t.Error(got)
	}
	if a := PlanAdvice(p, now); !strings.HasPrefix(a, "Copying. Each VM syncs again 15 min") {
		t.Fatal(a)
	}
	if st, tone := PlanState(p.Summary, false); st != "Copying" || tone != "copying" {
		t.Fatal(st, tone)
	}
	waves := Waves(p, now)
	if len(waves) != 3 || waves[0].Wave != 2 || waves[0].Verdict != "Go" || waves[1].Verdict != "Not yet" || waves[2].Verdict != "Not yet" {
		t.Fatalf("%+v", waves)
	}
	if !PlanMatches(p.VMs[0], "scheduled") || PlanMatches(p.VMs[4], "scheduled") || !PlanMatches(p.VMs[2], "copying") {
		t.Fatal("matches")
	}
	if txt, bad := SyncText(map[string]any{"queued": 2.0, "paused": true}); bad != true || !strings.Contains(txt, "plan is paused") {
		t.Fatal(txt)
	}
}

func TestPlanSettingsDrawer(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &plansAPI{fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	s := j.openPlanSettings()
	s.Now = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	q.drain(func() bool { return s.loaded })
	if s.pick.Name != "Head Office" || s.pick.Badge != "1/5" || s.pause.Text != "Pause the whole plan (5 VMs, 1 scheduled cutover)" {
		t.Fatal(s.pick.Name, s.pick.Badge, s.pause.Text)
	}
	if s.tiles.Counts["ready"] != 2 || s.gobar.Hidden || len(s.gobar.Waves) != 3 {
		t.Fatal("tiles or waves")
	}
	if s.chip.Text != "Copying" || s.progress.big.Text != "20%" || s.progress.of.Text != "1 VM of 5 cut over" || len(s.cards.Children) != 9 {
		t.Fatal(s.chip.Text, s.progress.big.Text, s.progress.of.Text, len(s.cards.Children))
	}
	// A card's Change opens the plan's settings; Cancel comes back.
	s.cards.Children[2].(*planSetCard).change.OnClick()
	if s.formWait.Hidden && s.form == nil {
		t.Fatal("Change did not open the settings")
	}
	s.closeForm()
	s.syncAll()
	q.drain(func() bool { return !s.busy })
	if p := api.posted(); len(p) != 1 || p[0]["action"] != "sync" || p[0]["id"] != "p1" {
		t.Fatal(p)
	}
	if !strings.HasPrefix(s.status.Text, "3 VMs asked to sync. Copying starts") || !strings.Contains(s.status.Text, "Left alone: DC01 is cut over.") {
		t.Fatal(s.status.Text)
	}
	q.drain(func() bool { return false })
	for _, th := range []struct {
		name  string
		theme ui.Theme
	}{{"light", ui.Light}, {"dark", ui.Dark}} {
		u.SetTheme(th.theme)
		u.Resize(ui.Size{W: 1366, H: 768})
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "plans-"+th.name)
		u.Resize(ui.Size{W: 1366, H: 1200})
		nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1200}, "plans-tall-"+th.name)
	}
	// The In sync count shows those two VMs in Jobs, filter bar and all.
	s.showInJobs("ready")
	if j.pickLabel != "Head Office · In sync" || len(j.pickKeys) != 2 || !j.pickKeys["plan:p1|vm-1"] || j.fbar.Hidden {
		t.Fatal(j.pickLabel, j.pickKeys)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "plans-shown-in-jobs")
	j.clearFilters()
	if j.pickKeys != nil || !j.fbar.Hidden || len(j.keys) != 5 {
		t.Fatal("Show all")
	}
	// Second plan: paused, so Resume and no Sync all.
	s2 := j.openPlanSettings()
	q.drain(func() bool { return s2.loaded })
	s2.selected = "p2"
	s2.apply()
	if s2.pause.Text != "Resume the whole plan" || !s2.sync.Disabled || !s2.adviceBox.Hidden {
		t.Fatal(s2.pause.Text)
	}
}

// A rolled-back VM's record is an object (mbRollback); reading it must
// not fail the whole plans answer.
func TestPlanVMRolledBackDecodes(t *testing.T) {
	var out struct {
		Plans []Plan `json:"plans"`
	}
	err := json.Unmarshal([]byte(`{"plans":[{"id":"p1","vms":[{"id":"v1","name":"APP01","state":"failed","rolledBack":{"at":"2026-12-20T10:00:00Z","step":"delete","percent":40}}]}]}`), &out)
	if err != nil || out.Plans[0].VMs[0].RolledBack == nil || out.Plans[0].VMs[0].RolledBack.Step != "delete" {
		t.Fatal(err, out)
	}
}

func TestSyncTextPointsAtTheSignIn(t *testing.T) {
	if txt, _ := SyncText(map[string]any{"queued": 1.0, "waiting": "Sign in to vc01.example.com in Discovery"}); !strings.Contains(txt, " Sign in above and it syncs.") {
		t.Fatal(txt)
	}
	if txt, _ := SyncText(map[string]any{"queued": 1.0, "waiting": "The host is busy"}); strings.Contains(txt, "Sign in above") {
		t.Fatal(txt)
	}
}
