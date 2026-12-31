package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type asFakeAgent struct {
	calls   []string
	disks   []replDiskInfo
	saved   []replJobSpec
	failing bool
}

func (f *asFakeAgent) Hello(ctx context.Context) (replAgentHello, error) {
	return replAgentHello{Capabilities: mcAgentCapabilities()}, nil
}
func (f *asFakeAgent) Disks(ctx context.Context) ([]replDiskInfo, error) {
	f.calls = append(f.calls, "disks")
	return f.disks, nil
}
func (f *asFakeAgent) Jobs(ctx context.Context) (replAgentJobs, error) { return replAgentJobs{}, nil }
func (f *asFakeAgent) SaveJob(ctx context.Context, spec replJobSpec) (replJobView, error) {
	f.saved = append(f.saved, spec)
	return replJobView{Spec: spec}, nil
}
func (f *asFakeAgent) Action(ctx context.Context, id, action string) error {
	if f.failing {
		return errors.New("the agent refused")
	}
	f.calls = append(f.calls, action+" "+id)
	return nil
}
func (f *asFakeAgent) Schedule(ctx context.Context, id string, at *time.Time) error {
	if at == nil {
		f.calls = append(f.calls, "unschedule "+id)
	} else {
		f.calls = append(f.calls, "schedule "+id+" "+at.UTC().Format("15:04"))
	}
	return nil
}
func (f *asFakeAgent) Log(ctx context.Context, id string) ([]string, error) { return nil, nil }

type asFakeJobs map[string]*asFakeAgent

func (f asFakeJobs) Client(id string) (replAgentAPI, error) {
	if a, ok := f[id]; ok {
		return a, nil
	}
	return nil, errors.New("that agent is not listed")
}

type asFakePlans struct {
	calls []string
	skip  string
}

func (p *asFakePlans) SetPaused(id string, paused bool) error {
	p.calls = append(p.calls, "paused "+id+" "+map[bool]string{true: "yes", false: "no"}[paused])
	return nil
}
func (p *asFakePlans) SetVMPaused(id string, ids []string, paused bool) ([]string, error) {
	p.calls = append(p.calls, "vmpaused "+id+" "+strings.Join(ids, ",")+" "+map[bool]string{true: "yes", false: "no"}[paused])
	return ids, nil
}
func (p *asFakePlans) ResumeCutover(id, vmID string) error {
	p.calls = append(p.calls, "resumecutover "+id+" "+vmID)
	return nil
}
func (p *asFakePlans) SyncRequest(id string, ids []string) (mbSyncAnswer, error) {
	p.calls = append(p.calls, "sync "+id+" "+strings.Join(ids, ","))
	if p.skip != "" {
		return mbSyncAnswer{Skipped: []string{p.skip}}, nil
	}
	return mbSyncAnswer{Queued: len(ids)}, nil
}
func (p *asFakePlans) ScheduleCutover(id string, ids []string, at time.Time) error {
	if at.IsZero() {
		p.calls = append(p.calls, "unschedule "+id+" "+strings.Join(ids, ","))
	} else {
		p.calls = append(p.calls, "cutover "+id+" "+strings.Join(ids, ",")+" "+at.UTC().Format("15:04"))
	}
	return nil
}
func (p *asFakePlans) StartTest(ctx context.Context, id, vmID string) error {
	p.calls = append(p.calls, "test "+id+" "+vmID)
	return nil
}
func (p *asFakePlans) EndTest(ctx context.Context, id, vmID string) error {
	p.calls = append(p.calls, "endtest "+id+" "+vmID)
	return nil
}
func (p *asFakePlans) SetWave(id string, ids []string, wave int) error {
	p.calls = append(p.calls, "wave "+id+" "+strings.Join(ids, ","))
	return nil
}

func asTestInput(now time.Time) asInput {
	seededAt := now.Add(-2 * time.Hour)
	job := func(id, name, state string, seeded bool, rpo int64) replJobView {
		v := replJobView{Spec: replJobSpec{ID: id, Name: name, RPOMinutes: 15, Disks: []replDiskMap{{Source: "0", Target: name + "-disk0.vhdx"}}}, Status: replJobStatus{State: state}, RPOSecond: rpo}
		if seeded {
			v.Status.InitialCopyAt, v.Status.RecoveryPoint, v.Status.Rounds = seededAt, now.Add(-time.Duration(rpo)*time.Second), 3
		}
		return v
	}
	syncing := job("j3", "FS01", replStateSyncing, false, 0)
	syncing.Status.Disks = []replDiskStatus{{Chunks: 100, Done: 25, Read: 1 << 30}}
	return asInput{
		Now: now,
		Agents: []replAgentRow{
			{ID: "a1", Name: "APP01", Address: "app01.example.com:44390", Live: replAgentLive{Reachable: true, Computer: "APP01", Jobs: []replJobView{job("j1", "APP01", replStateIdle, true, 120)}}},
			{ID: "a2", Name: "SQL01", Address: "192.0.2.20:44390", Live: replAgentLive{Reachable: true, Jobs: []replJobView{job("j2", "SQL01", replStateIdle, true, 3600)}}},
			{ID: "a3", Name: "FS01", Address: "fs01:44390", Live: replAgentLive{Reachable: true, Jobs: []replJobView{syncing}}},
			{ID: "a4", Name: "WEB01", Address: "web01:44390", Live: replAgentLive{Reachable: true}},
			{ID: "a5", Name: "OLD01", Address: "old01:44390", Live: replAgentLive{Reachable: false, Hint: "The server did not answer in time."}},
		},
		Plans: []mbPlanView{{ID: "p1", Name: "Wave 1", Settings: mbSettings{SyncMinutes: 60}, VMs: []mbVMView{
			{mbVM: mbVM{ID: "vm-10", Name: "DC01", Wave: 1, State: mbReady, Seeded: true, LastSync: now.Add(-20 * time.Minute)}},
			{mbVM: mbVM{ID: "vm-11", Name: "PRINT01", Wave: 2, State: mbCopying}, Live: &mbLiveView{Percent: 40, BytesPerSecond: 1 << 20, SecondsLeft: 90}},
			{mbVM: mbVM{ID: "vm-12", Name: "TEST01", Wave: 1, State: mbTesting, Seeded: true, Test: &mbTest{Name: "TEST01-TEST"}}},
		}}},
		Transfers: []vmTransfer{
			{ID: "move-vm-20|Hard disk 1", Kind: "move", Source: "MAIL01 (Hard disk 1)", Target: "Hyper-V", State: "running", Chunks: 10, Done: 5},
			{ID: "move-vm-10|Hard disk 1", Kind: "move", Source: "DC01 (Hard disk 1)", State: "running"},
		},
		Inventory: &vmInventory{Server: "vcenter.example.com", VMs: []vmMachine{
			{ID: "vm-10", Name: "DC01"},
			{ID: "vm-20", Name: "MAIL01"},
			{ID: "vm-30", Name: "app01", GuestHostName: "app01.example.com"},
			{ID: "vm-31", Name: "NEW01", GuestHostName: "new01.example.com", PowerState: "poweredOn"},
			{ID: "vm-32", Name: "OFF01", PowerState: "poweredOff"},
			{ID: "vm-33", Name: "vCLS-1", Readiness: []vmReadiness{{Target: "hyperv", Status: vmStatusSkip}}},
			{ID: "vm-34", Name: "TPL", Template: true},
		}},
		JobWaves: map[string]int{"a2|j2": 3},
		VMWaves:  map[string]int{"vm-31": 2},
		Testing:  map[string]bool{},
	}
}

func asByName(rows []asRow) map[string]asRow {
	out := map[string]asRow{}
	for _, r := range rows {
		out[r.Name] = r
	}
	return out
}

func asHas(row asRow, action string) bool {
	for _, a := range row.Actions {
		if a == action {
			return true
		}
	}
	return false
}

func TestAllServersListsEveryMethodWithOneStateEach(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	rows, summary := asBuild(asTestInput(now))
	by := asByName(rows)
	want := map[string]string{"APP01": asInSync, "SQL01": asBehind, "FS01": asSeeding, "WEB01": asAgent, "old01:44390": "", "OLD01": asUnreachable,
		"DC01": asInSync, "PRINT01": asSeeding, "TEST01": asTesting, "MAIL01": asSeeding, "NEW01": asNotConfigured, "OFF01": asNotConfigured}
	for name, state := range want {
		if state == "" {
			continue
		}
		row, ok := by[name]
		if !ok {
			t.Fatalf("%s is missing from %+v", name, rows)
		}
		if row.State != state || row.StateText == "" || row.Method == "" {
			t.Fatalf("%s: state %q (%q, %q), want %q", name, row.State, row.StateText, row.Method, state)
		}
	}
	// Covered by an agent, a plan or a move: not listed again from the
	// inventory; system VMs and templates never.
	if len(rows) != 11 {
		t.Fatalf("%d rows: %+v", len(rows), rows)
	}
	for _, name := range []string{"app01", "vCLS-1", "TPL"} {
		if _, ok := by[name]; ok {
			t.Fatalf("%s was listed", name)
		}
	}
	if by["DC01"].Kind != asKindPlan || by["MAIL01"].Kind != asKindMove || by["MAIL01"].Percent != 50 {
		t.Fatalf("plan/move rows: %+v %+v", by["DC01"], by["MAIL01"])
	}
	if by["FS01"].Percent != 25 || by["FS01"].BytesRead != 1<<30 || by["PRINT01"].BytesPerSecond != 1<<20 || by["PRINT01"].SecondsLeft != 90 {
		t.Fatalf("progress: %+v %+v", by["FS01"], by["PRINT01"])
	}
	if by["APP01"].LagSeconds != 120 || by["DC01"].LagSeconds != 1200 || by["FS01"].LagSeconds != -1 {
		t.Fatalf("lag: %d %d %d", by["APP01"].LagSeconds, by["DC01"].LagSeconds, by["FS01"].LagSeconds)
	}
	if by["SQL01"].Wave != 3 || by["NEW01"].Wave != 2 || by["DC01"].Wave != 1 {
		t.Fatal("waves were not carried over")
	}
	// Actions follow the state.
	if !asHas(by["APP01"], asActCutover) || !asHas(by["APP01"], asActTest) || asHas(by["FS01"], asActCutover) || asHas(by["FS01"], asActTest) {
		t.Fatal("cutover/test offered wrongly for agent jobs")
	}
	if !asHas(by["WEB01"], asActCreateJob) || len(by["OLD01"].Actions) != 0 {
		t.Fatalf("agent rows: %+v %+v", by["WEB01"], by["OLD01"])
	}
	if !asHas(by["NEW01"], asActInstall) || asHas(by["OFF01"], asActInstall) {
		t.Fatal("install offered wrongly")
	}
	if !asHas(by["TEST01"], asActEndTest) || asHas(by["TEST01"], asActCutover) || asHas(by["TEST01"], asActSync) || !asHas(by["DC01"], asActTest) {
		t.Fatal("plan test actions")
	}
	if summary.Total != 11 || summary.States[asInSync] != 2 || summary.States[asSeeding] != 3 || summary.States[asNotConfigured] != 2 || summary.States[asCutOver] != 0 {
		t.Fatalf("summary %+v", summary)
	}
	// Waves first, in order; no wave last.
	if rows[0].Wave != 1 || rows[len(rows)-1].Wave != 0 {
		t.Fatalf("order: first %+v last %+v", rows[0], rows[len(rows)-1])
	}
	// A test running from a job's copies.
	in := asTestInput(now)
	in.Testing["j1"] = true
	rows, _ = asBuild(in)
	if app := asByName(rows)["APP01"]; app.State != asTesting || !asHas(app, asActEndTest) || asHas(app, asActCutover) {
		t.Fatalf("testing job %+v", app)
	}
}

func TestAllServersBulkActionsUseEachMethodAndSkipWhatDoesNotApply(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	rows, _ := asBuild(asTestInput(now))
	agents := asFakeJobs{"a1": {}, "a2": {}, "a3": {}, "a4": {disks: []replDiskInfo{{ID: "1", Size: 1 << 30}, {ID: "0", Size: 1 << 34, System: true}}}}
	plans := &asFakePlans{}
	waves := newASWaveStore(filepath.Join(t.TempDir(), "waves.json"))
	runner := &asRunner{jobs: agents, plans: plans, waves: waves, now: func() time.Time { return now }}
	keyOf := map[string]string{}
	for _, r := range rows {
		keyOf[r.Name] = r.Key
	}
	keys := func(names ...string) []string {
		out := []string{}
		for _, n := range names {
			out = append(out, keyOf[n])
		}
		return out
	}

	// Sync: FS01's agent, DC01's plan; TEST01 (testing) is skipped.
	results := runner.Run(context.Background(), asBulkRequest{Action: asActSync, Keys: keys("FS01", "DC01", "TEST01")}, rows, nil)
	if len(results) != 2 || agents["a3"].calls[0] != "sync j3" || plans.calls[0] != "sync p1 vm-10" {
		t.Fatalf("sync: %+v %v %v", results, agents["a3"].calls, plans.calls)
	}

	// Pause each chosen plan VM by itself, never its whole plan.
	plans.calls = nil
	results = runner.Run(context.Background(), asBulkRequest{Action: asActPause, Keys: keys("DC01", "PRINT01", "APP01")}, rows, nil)
	if agents["a1"].calls[0] != "pause j1" || len(results) != 3 || len(plans.calls) == 0 {
		t.Fatalf("pause: %+v %v", results, plans.calls)
	}
	for _, c := range plans.calls {
		if !strings.HasPrefix(c, "vmpaused p1 ") || !strings.HasSuffix(c, " yes") {
			t.Fatalf("a row's pause must pause only its VM: %v", plans.calls)
		}
	}

	// Cutover in waves: DC01 is wave 1, SQL01 is wave 3, APP01 has none
	// and goes with the first group; each later wave 30 minutes on.
	plans.calls = nil
	at := now.Add(2 * time.Hour)
	results = runner.Run(context.Background(), asBulkRequest{Action: asActCutover, Keys: keys("APP01", "DC01", "SQL01", "FS01"), At: at, StaggerMinutes: 30}, rows, nil)
	if len(results) != 3 {
		t.Fatalf("cutover results %+v", results)
	}
	if agents["a1"].calls[1] != "schedule j1 14:00" || plans.calls[0] != "cutover p1 vm-10 14:30" || agents["a2"].calls[0] != "schedule j2 15:00" {
		t.Fatalf("wave times: %v %v %v", agents["a1"].calls, plans.calls, agents["a2"].calls)
	}
	// Now: the first group cuts over at once, the next waits its gap.
	results = runner.Run(context.Background(), asBulkRequest{Action: asActCutover, Keys: keys("APP01", "SQL01"), StaggerMinutes: 60}, rows, nil)
	if agents["a1"].calls[2] != "cutover-ahead j1" || agents["a2"].calls[1] != "schedule j2 13:00" {
		t.Fatalf("now: %v %v %+v", agents["a1"].calls, agents["a2"].calls, results)
	}
	// The one that started is told apart from the one that only got a time.
	if len(results) != 2 || results[0].Name != "SQL01" || !results[0].Scheduled || results[1].Scheduled {
		t.Fatalf("scheduled: %+v", results)
	}

	// Create replication jobs: every disk, system disk first, the shared
	// receiver, named like the editor names them.
	tmpl := asJobTemplate{Receiver: replReceiverLink{Address: "hv01:44380", Thumbprint: "AB", Code: "ABCDE-FGHIJ-KLMNO-PQRST"}, RPOMinutes: 30, Compress: true}
	runner.checkReceiver = func(ctx context.Context, link replReceiverLink) (bool, error) { return true, nil }
	results = runner.Run(context.Background(), asBulkRequest{Action: asActCreateJob, Keys: keys("WEB01", "APP01"), Template: tmpl}, rows, nil)
	if len(results) != 1 || !results[0].OK || len(agents["a4"].saved) != 1 {
		t.Fatalf("create: %+v", results)
	}
	spec := agents["a4"].saved[0]
	if spec.Name != "WEB01" || spec.RPOMinutes != 30 || !spec.Compress || spec.Receiver.Address != "hv01:44380" || len(spec.Disks) != 2 || spec.Disks[0].Source != "0" || spec.Disks[0].Target != "WEB01-disk0.vhdx" {
		t.Fatalf("spec %+v", spec)
	}
	// A boot-media receiver takes one machine only: every row is refused.
	runner.checkReceiver = func(ctx context.Context, link replReceiverLink) (bool, error) { return false, nil }
	results = runner.Run(context.Background(), asBulkRequest{Action: asActCreateJob, Keys: keys("WEB01"), Template: tmpl}, rows, nil)
	if len(results) != 1 || results[0].OK || len(agents["a4"].saved) != 1 {
		t.Fatalf("raw receiver: %+v", results)
	}

	// To this computer: the receiver here is started and paired for each
	// server, with no receiver details typed and no receiver check.
	agents["a4"].saved = nil
	runner.checkReceiver = func(ctx context.Context, link replReceiverLink) (bool, error) {
		t.Fatal("a local job checked a remote receiver")
		return false, nil
	}
	runner.localReceiver = func(row asRow, folder string) (replReceiverLink, error) {
		return replReceiverLink{Address: "192.0.2.5:44380", Thumbprint: "LOCAL", Code: "C" + folder}, nil
	}
	results = runner.Run(context.Background(), asBulkRequest{Action: asActCreateJob, Keys: keys("WEB01"), Template: asJobTemplate{Local: true, Folder: `C:\ClusterStorage\Volume1\Replicas`, RPOMinutes: 15}}, rows, nil)
	if len(results) != 1 || !results[0].OK || agents["a4"].saved[0].Receiver.Thumbprint != "LOCAL" || agents["a4"].saved[0].Receiver.Code != `C`+`C:\ClusterStorage\Volume1\Replicas` {
		t.Fatalf("local: %+v %+v", results, agents["a4"].saved)
	}

	// Waves: agent jobs in the console's store, plan VMs in the plan.
	plans.calls = nil
	runner.Run(context.Background(), asBulkRequest{Action: asActWave, Keys: keys("APP01", "FS01", "PRINT01"), Wave: 4}, rows, nil)
	if w := waves.All(); w["a1|j1"] != 4 || w["a3|j3"] != 4 || plans.calls[0] != "wave p1 vm-11" {
		t.Fatalf("waves %v %v", w, plans.calls)
	}
	if again := newASWaveStore(waves.path).All(); again["a1|j1"] != 4 {
		t.Fatal("waves were not saved")
	}

	// Tests: plan VMs through the plan, agent jobs through testJob.
	plans.calls = nil
	tested := []string{}
	runner.testJob = func(ctx context.Context, row asRow, sw string) error { tested = append(tested, row.Job); return nil }
	results = runner.Run(context.Background(), asBulkRequest{Action: asActTest, Keys: keys("DC01", "APP01", "FS01")}, rows, nil)
	if len(results) != 2 || plans.calls[0] != "test p1 vm-10" || len(tested) != 1 || tested[0] != "j1" {
		t.Fatalf("test %+v %v %v", results, plans.calls, tested)
	}

	// One server failing never stops the others; a stopped run stops
	// before the next server.
	agents["a1"].failing = true
	results = runner.Run(context.Background(), asBulkRequest{Action: asActSync, Keys: keys("APP01", "FS01")}, rows, nil)
	if results[0].OK || !results[1].OK {
		t.Fatalf("failure isolation %+v", results)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results = runner.Run(ctx, asBulkRequest{Action: asActSync, Keys: keys("FS01")}, rows, nil)
	if results[0].OK || !strings.Contains(results[0].Text, "stopped") {
		t.Fatalf("stopped %+v", results)
	}
}

func TestAllServersConfirmsChangingActionsByTheServerCount(t *testing.T) {
	if asCheckConfirm(asActCutover, "3", 3) != nil || asCheckConfirm(asActCutover, "2", 3) == nil || asCheckConfirm(asActTest, "", 1) == nil {
		t.Fatal("cutover and test must be confirmed by the count")
	}
	if asCheckConfirm(asActPause, "", 5) != nil {
		t.Fatal("pause needs no confirmation")
	}
	if got := asTargetName("SRV 01", "/dev/sda"); got != "SRV-01-disksda.vhdx" {
		t.Fatalf("target %q", got)
	}
}

func TestAllServersBuildsATestVMFromAJobsCopies(t *testing.T) {
	row := asRow{Name: "APP01"}
	job := replJobView{Spec: replJobSpec{Disks: []replDiskMap{{Source: "0", Target: "APP01-disk0.vhdx"}, {Source: "1", Target: "APP01-disk1.vhdx"}}}}
	copies := []replCopyInfo{
		{Name: "APP01-disk1.vhdx", Complete: true, Round: "j1@x", Generation: 2},
		{Name: "APP01-disk0.vhdx", Complete: true, Round: "j1@x", Generation: 2, Machine: &vmSourceMachine{CPUs: 8, MemoryMB: 16384, Adapters: 2, OS: "windows"}},
	}
	r, err := asFailoverRequest(row, job, copies, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Mode != "test" || r.Name != "APP01-TEST" || r.Copies[0] != "APP01-disk0.vhdx" || r.CPUs != 8 || r.MemoryMB != 16384 || r.Adapters != 2 || r.Generation != 2 || r.SecureBoot != "windows" || r.Switch != "" {
		t.Fatalf("request %+v", r)
	}
	copies[0].Round = "j1@y"
	if _, err := asFailoverRequest(row, job, copies, ""); err == nil {
		t.Fatal("copies from different rounds were accepted")
	}
	if _, err := asFailoverRequest(row, job, copies[1:], ""); err == nil {
		t.Fatal("a missing copy was accepted")
	}
}

func TestMigrationPlanSetsWaves(t *testing.T) {
	runner := newMBRunner(filepath.Join(t.TempDir(), "plans.json"), nil)
	runner.plans = []*mbPlan{{ID: "p1", Name: "P", VMs: []*mbVM{{ID: "v1", Name: "A"}, {ID: "v2", Name: "B"}}}}
	if err := runner.SetWave("p1", []string{"v2"}, 5); err != nil {
		t.Fatal(err)
	}
	if runner.plans[0].VMs[1].Wave != 5 || runner.plans[0].VMs[0].Wave != 0 {
		t.Fatal("wave not set")
	}
	if runner.SetWave("p1", []string{"v1"}, 100) == nil || runner.SetWave("p1", []string{"zz"}, 1) == nil {
		t.Fatal("bad waves were accepted")
	}
}

func (f *asFakeAgent) CheckReceiver(ctx context.Context, link replReceiverLink) (replReceiverCheck, error) {
	return replReceiverCheck{Address: link.Address}, nil
}

func TestAllServersRowsOfferTheSourceNewAndTestVMConsoles(t *testing.T) {
	inventory := &vmInventory{Server: "vc1", VMs: []vmMachine{{ID: "vm-1", Name: "APP01"}, {ID: "4C4D-HV", Name: "HV01VM", Source: "hyperv"}}}
	plans := []mbPlanView{{ID: "p1", Name: "Wave", Settings: mbSettings{RemoteHost: "hvc", Node: "node2"}, VMs: []mbVMView{{mbVM: mbVM{ID: "vm-1", Name: "APP01", HyperVID: "11111111-2222-3333-4444-555555555555", Test: &mbTest{Name: "APP01-TEST", VMID: "66666666-2222-3333-4444-555555555555"}}}}}}
	consoles := asConsolesFor(asRow{Kind: asKindPlan, Plan: "p1", VM: "vm-1", State: asTesting}, asInput{Inventory: inventory, Plans: plans})
	if len(consoles) != 3 || consoles[0].Target.Platform != "vmware" || consoles[1].Target.Host != "node2" || consoles[2].Label != "Test VM" {
		t.Fatalf("plan row consoles %+v", consoles)
	}
	consoles = asConsolesFor(asRow{Kind: asKindPlan, Plan: "p1", VM: "vm-1", State: asCutOver}, asInput{Inventory: inventory, Plans: plans})
	if len(consoles) != 2 || consoles[0].Label != "New VM" {
		t.Fatalf("a cut-over VMware VM is off, so only the new VMs are offered: %+v", consoles)
	}
	consoles = asConsolesFor(asRow{Kind: asKindVM, VM: "4C4D-HV"}, asInput{Inventory: inventory})
	if len(consoles) != 1 || consoles[0].Target.Platform != "hyperv" || consoles[0].Target.Host != "vc1" {
		t.Fatalf("Hyper-V source console %+v", consoles)
	}
	// A test VM whose ID was not recorded (its creation stopped part way)
	// still gets its console button: the page reads it through the plan.
	plans[0].VMs[0].Test = &mbTest{Name: "APP01-TEST", Error: "the test VM was not made"}
	consoles = asConsolesFor(asRow{Kind: asKindPlan, Plan: "p1", VM: "vm-1", State: asTesting}, asInput{Inventory: inventory, Plans: plans})
	if len(consoles) != 3 || consoles[2].FindPlan != "p1" || consoles[2].FindVM != "vm-1" || consoles[2].Target.Host != "node2" || consoles[2].Error == "" {
		t.Fatalf("test VM without an ID %+v", consoles)
	}
}

// A seeded VM whose round is running shows Syncing with its progress,
// whether its last sync was recent or overdue; overdue is a detail, not a
// different state (owner, 3.3.0-test.1: one VM showed "In sync" and the
// other "Behind" while both were mid-sync).
func TestAPlanVMMidSyncShowsSyncingWhetherOrNotItIsOverdue(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	plan := mbPlanView{ID: "p1", Name: "Wave 1", Settings: mbSettings{SyncMinutes: 30}}
	row := func(lastSync time.Time, state string) asRow {
		vm := mbVMView{mbVM: mbVM{ID: "vm-1", Name: "APP01", State: state, Seeded: true, LastSync: lastSync}}
		if state == mbCopying {
			vm.Live = &mbLiveView{Percent: 3}
		}
		return asPlanRow(plan, vm, now)
	}
	fresh := row(now.Add(-40*time.Minute), mbCopying)
	late := row(now.Add(-2*time.Hour-12*time.Minute), mbCopying)
	for _, r := range []asRow{fresh, late} {
		if r.State != asSyncing || r.StateText != "Syncing" || r.Percent != 3 || !asHas(r, asActCutover) {
			t.Fatalf("mid-sync row = %+v", r)
		}
	}
	if fresh.Overdue || !late.Overdue || !strings.Contains(late.Reason, "brings it up to date") {
		t.Fatalf("overdue: fresh %v, late %v %q", fresh.Overdue, late.Overdue, late.Reason)
	}
	if idle := row(now.Add(-2*time.Hour), mbReady); idle.State != asBehind || !idle.Overdue {
		t.Fatalf("idle overdue row = %+v", idle)
	}
	if idle := row(now.Add(-10*time.Minute), mbReady); idle.State != asInSync || idle.Overdue {
		t.Fatalf("idle current row = %+v", idle)
	}
}

// An agent added by a server's second address matches its VM: the VM is not
// listed again as Not configured.
func TestAllServersMatchesAnAgentByAnyOfTheVMsAddresses(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	in := asTestInput(now)
	in.Agents = append(in.Agents, replAgentRow{ID: "a6", Name: "192.0.2.77", Address: "192.0.2.77:44390", Live: replAgentLive{Reachable: true}})
	in.Inventory.VMs = append(in.Inventory.VMs,
		vmMachine{ID: "vm-40", Name: "BACKUP01", IPAddress: "198.51.100.40", PowerState: "poweredOn", NICs: []vmNIC{{IPAddresses: []string{"198.51.100.40/24"}}, {IPAddresses: []string{"192.0.2.77/24"}}}},
		vmMachine{ID: "vm-41", Name: "192", PowerState: "poweredOn"})
	rows, _ := asBuild(in)
	byName := asByName(rows)
	if _, listed := byName["BACKUP01"]; listed {
		t.Fatalf("BACKUP01 is the agent at its second address: %+v", byName["BACKUP01"])
	}
	if _, listed := byName["192"]; !listed {
		t.Fatal("an address has no short name, so a VM named 192 is not taken for the agent at 192.0.2.77")
	}
}

// A cutover reading its new disks back, and Verify copy, fill the Progress
// column with the read-back (owner 2026-12-01: the bar stayed at the copy's
// 100% while only the reason text said how far verification had got).
func TestAPlanVMVerifyingShowsTheReadBackInProgress(t *testing.T) {
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	plan := mbPlanView{ID: "p1", Name: "Wave 1", Settings: mbSettings{SyncMinutes: 30}}
	cut := mbVMView{mbVM: mbVM{ID: "vm-1", Name: "APP01", State: mbCutting, Seeded: true},
		Live: &mbLiveView{Cutover: true, Phase: "verify", Percent: 100, BytesRead: 90 << 30, VerifyPercent: 42, VerifyBytes: 42 << 30, VerifyTotalBytes: 100 << 30, VerifyBytesPerSecond: 300 << 20, VerifySecondsLeft: 198}}
	r := asPlanRow(plan, cut, now)
	if r.Phase != "verify" || r.Percent != 42 || r.BytesRead != 42<<30 || r.BytesTotal != 100<<30 || r.BytesPerSecond != 300<<20 || r.SecondsLeft != 198 {
		t.Fatalf("cutover verify row = %+v", r)
	}
	check := mbVMView{mbVM: mbVM{ID: "vm-2", Name: "APP02", State: mbReady, Seeded: true, LastSync: now.Add(-time.Minute),
		Verify: &mbVerify{Running: true, Percent: 10, Bytes: 5 << 30, TotalBytes: 50 << 30, BytesPerSecond: 100 << 20, SecondsLeft: 460}}}
	r = asPlanRow(plan, check, now)
	if r.Phase != "verify" || r.Percent != 10 || r.BytesTotal != 50<<30 || r.SecondsLeft != 460 {
		t.Fatalf("verify copy row = %+v", r)
	}
}

// A deleted plan's rounds stay on the transfer board for an hour; they
// must not bring its VM back as a Move VMs copy (owner, 2026-12-02: "i
// deleted the plan containing this vm so i can start over, but it still
// shows in all jobs").
func TestAllServersForgetsADeletedPlansCopies(t *testing.T) {
	now := time.Date(2026, 12, 2, 5, 0, 0, 0, time.UTC)
	inv := &vmInventory{Server: "vc.example.com", VMs: []vmMachine{{ID: "vm-7", Name: "APP07", PowerState: "poweredOn"}}}
	planRound := vmTransfer{ID: "move-vm-7|disk1", Kind: "move", Source: "APP07 (disk1)", Target: "D:\\Copies", State: "done", Finished: now.Add(-time.Minute), Plan: "plan-1"}
	rows, _ := asBuild(asInput{Now: now, Inventory: inv, Transfers: []vmTransfer{planRound}})
	if len(rows) != 1 || rows[0].Kind != asKindVM || rows[0].State != asNotConfigured {
		t.Fatalf("a deleted plan's VM should be listed once as not configured, got %+v", rows)
	}
	board := newVMTransferBoard()
	board.Begin(vmTransfer{ID: "move-vm-7|disk1", Kind: "move"})
	board.End("move-vm-7|disk1", nil, false, true)
	board.Begin(vmTransfer{ID: "move-vm-8|disk1", Kind: "move"})
	board.Forget("move-vm-7|")
	board.Forget("move-vm-8|")
	list := board.List()
	if len(list) != 1 || list[0].ID != "move-vm-8|disk1" {
		t.Fatalf("Forget should drop finished copies of the VM only, got %+v", list)
	}
}

// Rows carry the roles shown beside a server's name: a plan VM's from the
// plan (rcRolesFor through decoratePlanRoles), an inventory VM's worked out
// the same way, and none for a Linux VM.
func TestAllServersRowsCarryDetectedRoles(t *testing.T) {
	now := time.Now()
	in := asInput{Now: now,
		Plans: []mbPlanView{{ID: "p1", Name: "Wave 1", VMs: []mbVMView{
			{mbVM: mbVM{ID: "vm-1", Name: "SQL01", State: mbReady}, Roles: []string{rcRoleSQL}, RoleWhy: "Found by the SQL Server and DC check."},
		}}},
		Inventory: &vmInventory{Server: "vc1", VMs: []vmMachine{
			{ID: "vm-2", Name: "DC02", GuestOS: "Microsoft Windows Server 2022 (64-bit)", PowerState: "poweredOn"},
			{ID: "vm-3", Name: "db-linux", GuestOS: "Ubuntu Linux (64-bit)", PowerState: "poweredOn"},
			{ID: "vm-4", Name: "APP04", GuestOS: "Microsoft Windows Server 2022 (64-bit)", PowerState: "poweredOn"},
		}},
	}
	rows, _ := asBuild(in)
	got := map[string]string{}
	for _, r := range rows {
		got[r.Name] = strings.Join(r.Roles, ",")
		if len(r.Roles) > 0 && r.RoleWhy == "" {
			t.Fatalf("%s has roles without saying how they were found", r.Name)
		}
	}
	want := map[string]string{"SQL01": "sql", "DC02": "dc", "db-linux": "", "APP04": ""}
	for name, roles := range want {
		if got[name] != roles {
			t.Fatalf("%s: roles %q, want %q (all: %v)", name, got[name], roles, got)
		}
	}
}

func TestAllServersGroupsAgentsMovesTasksAndInheritedJobs(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	in := asInput{
		Now: now,
		Agents: []replAgentRow{
			{ID: "ag1", Name: "APP01", Address: "app01.example.com:44390", Live: replAgentLive{Reachable: true}},
			{ID: "ag2", Name: "SQL02", Address: "sql02.example.com:44390", Live: replAgentLive{Reachable: true, Jobs: []replJobView{{
				Spec:   replJobSpec{ID: "j2", Name: "SQL02", RPOMinutes: 15},
				Status: replJobStatus{State: replStateIdle, Rounds: 1, InitialCopyAt: now.Add(-time.Hour), RecoveryPoint: now.Add(-time.Minute)},
			}}}},
		},
		Transfers: []vmTransfer{
			{ID: "move-vm-5|disk0", Kind: "move", Source: "FILE05 (Hard disk 1)", Target: "Proxmox", State: "done", Finished: now.Add(-5 * time.Minute)},
		},
		Tasks: []asRow{
			{Key: "task:shares", Kind: asKindTask, Method: "Move file shares", Name: "FS01", State: asRunning, StateText: asStateText[asRunning]},
		},
		Groups: planGroupFile{
			Groups: []planGroup{{ID: "rp-1", Name: "Cutover weekend", Created: now}},
			Members: map[string]string{
				"agent:ag1":   "rp-1",
				"agent:ag2":   "rp-1",
				"move:vm-5":   "rp-1",
				"task:shares": "rp-1",
			},
		},
	}
	rows, summary := asBuild(in)
	if len(summary.Plans) != 1 || summary.Plans[0].Count != 4 {
		t.Fatalf("summary.Plans = %+v", summary.Plans)
	}
	byName := asByName(rows)
	for _, name := range []string{"APP01", "SQL02", "FILE05", "FS01"} {
		if byName[name].Group != "rp-1" || byName[name].GroupName != "Cutover weekend" {
			t.Fatalf("%s group = %q (%q), want rp-1", name, byName[name].Group, byName[name].GroupName)
		}
	}
}

func TestAllServersFilesOnlyAndHybridVolSyncHonestState(t *testing.T) {
	now := time.Date(2026, 12, 10, 18, 45, 0, 0, time.UTC)
	passAt := now.Add(-6 * time.Minute)
	filesOnlyAgent := func() replAgentRow {
		return replAgentRow{
			ID:      "ag1",
			Name:    "DEPOTMAINNEW",
			Address: "depotmainnew.example.com:44390",
			Live: replAgentLive{
				Reachable: true,
				Computer:  "DEPOTMAINNEW",
				Platform:  "Windows",
				Jobs: []replJobView{{
					Spec:      replJobSpec{ID: "job-files", Name: "DEPOTMAINNEW", FilesOnly: true, RPOMinutes: 15},
					RPOSecond: 10,
					Status: replJobStatus{
						State:         replStateIdle,
						Rounds:        682,
						InitialCopyAt: now.Add(-48 * time.Hour),
						RecoveryPoint: passAt,
					},
				}},
			},
		}
	}

	// 1. Field report scenario: C: failed (4 access-denied error 5) + D: shadow-copying,
	// both with LastPass from an earlier failed pass and no LastOK.
	in := asInput{
		Now:    now,
		Agents: []replAgentRow{filesOnlyAgent()},
		VolSync: &vsPlan{
			Source:       "DEPOTMAINNEW",
			Agent:        "ag1",
			Job:          "job-files",
			SystemMethod: "files",
			Pairs: []vsPair{
				{
					Letter: "C", System: true, Dest: `C:\Moved server\C\`,
					UsedBytes: 422 << 30, DestUsed: 398 << 30,
					State: "failed", LastPass: passAt, Failed: 4,
					Error: "4 file(s) not copied, for example C:\\Windows\\file (error 5).",
					FailedDetails: []vsFailedFile{
						{Path: `C:\Windows\file1`, Reason: "access denied: the account cannot read it", Code: "5"},
					},
				},
				{
					Letter: "D", Label: "Data", Dest: `D:\`,
					UsedBytes: 3000 << 30, DestUsed: 2700 << 30,
					State: "running", LastPass: passAt, Rate: 111 << 20, SampledAt: now,
					SnapNow: &vsSnapNow{File: 19, Files: 20, Name: "P_ROD.mdf", Sent: 78 << 30, StartedAt: now.Add(-10 * time.Minute)},
				},
			},
		},
	}
	rows, summary := asBuild(in)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	r := rows[0]
	if r.State != asFailed {
		t.Fatalf("failed+running FilesOnly state = %q (%q), want %q", r.State, r.StateText, asFailed)
	}
	if summary.States[asFailed] != 1 || summary.States[asInSync] != 0 {
		t.Fatalf("summary = %+v, want failed=1 insync=0", summary.States)
	}
	if !r.UsableAt.IsZero() {
		t.Fatalf("failed FilesOnly must not expose UsableAt, got %v", r.UsableAt)
	}
	if asHas(r, asActCutover) || asHas(r, asActTest) {
		t.Fatalf("failed FilesOnly must not offer cutover or test: %v", r.Actions)
	}
	if !strings.Contains(r.Reason, "still copying") {
		t.Fatalf("reason should note other drive still copying: %q", r.Reason)
	}

	// 2. C: cleanly done, D: running its first pass (no LastOK, even with old LastPass).
	in.VolSync.Pairs = []vsPair{
		{Letter: "C", System: true, Dest: `C:\Moved server\C\`, UsedBytes: 100 << 30, DestUsed: 100 << 30, State: "done", LastPass: passAt, LastOK: passAt},
		{Letter: "D", Dest: `D:\`, UsedBytes: 500 << 30, DestUsed: 150 << 30, State: "running", LastPass: passAt, Rate: 100 << 20, SampledAt: now},
	}
	rows, summary = asBuild(in)
	if rows[0].State != asSeeding || summary.States[asSeeding] != 1 || summary.States[asInSync] != 0 {
		t.Fatalf("initial copy running: state=%q summary=%+v", rows[0].State, summary.States)
	}
	if !rows[0].UsableAt.IsZero() || asHas(rows[0], asActCutover) {
		t.Fatalf("initial copy running must not be usable or cutover-ready: %+v", rows[0])
	}

	// 3. Both drives have LastOK, D: is running a delta pass -> Syncing (Active), not In sync (Ready).
	in.VolSync.Pairs[1].LastOK = passAt
	rows, summary = asBuild(in)
	if rows[0].State != asSyncing || summary.States[asSyncing] != 1 || summary.States[asInSync] != 0 {
		t.Fatalf("delta copy running: state=%q summary=%+v", rows[0].State, summary.States)
	}

	// 4. SnapMissed == true or Failed > 0 on a "done" drive -> Failed / Needs attention, not In sync.
	in.VolSync.Pairs = []vsPair{
		{Letter: "C", System: true, Dest: `C:\Moved server\C\`, UsedBytes: 100 << 30, DestUsed: 100 << 30, State: "done", LastPass: passAt, LastOK: passAt},
		{Letter: "D", Dest: `D:\`, UsedBytes: 500 << 30, DestUsed: 500 << 30, State: "done", LastPass: passAt, SnapMissed: true},
	}
	rows, summary = asBuild(in)
	if rows[0].State != asFailed || summary.States[asInSync] != 0 || !rows[0].UsableAt.IsZero() {
		t.Fatalf("snapMissed drive must be failed and not usable: %+v %+v", rows[0], summary.States)
	}

	in.VolSync.Pairs[1].SnapMissed = false
	in.VolSync.Pairs[1].Failed = 7
	in.VolSync.Pairs[1].FailedDetails = []vsFailedFile{{Path: `D:\SQL\db.mdf`, Code: "32"}}
	rows, summary = asBuild(in)
	if rows[0].State != asFailed || summary.States[asInSync] != 0 || !rows[0].UsableAt.IsZero() {
		t.Fatalf("drive with Failed>0 must not report In sync: %+v %+v", rows[0], summary.States)
	}

	// 5. FilesOnly with no volsync plan at all -> Seeding, never In sync.
	inNoPlan := asInput{Now: now, Agents: []replAgentRow{filesOnlyAgent()}}
	rows, summary = asBuild(inNoPlan)
	if rows[0].State != asSeeding || summary.States[asInSync] != 0 || !rows[0].UsableAt.IsZero() {
		t.Fatalf("FilesOnly without volsync plan must not be In sync: %+v %+v", rows[0], summary.States)
	}

	// 6. All drives cleanly done within RPO -> In sync, UsableAt = oldest LastOK, Cutover offered (no Test).
	olderOK := now.Add(-10 * time.Minute)
	in.VolSync.Pairs = []vsPair{
		{Letter: "C", System: true, Dest: `C:\Moved server\C\`, UsedBytes: 100 << 30, DestUsed: 100 << 30, State: "done", LastPass: passAt, LastOK: passAt},
		{Letter: "D", Dest: `D:\`, UsedBytes: 500 << 30, DestUsed: 500 << 30, State: "done", LastPass: olderOK, LastOK: olderOK},
	}
	rows, summary = asBuild(in)
	if rows[0].State != asInSync || summary.States[asInSync] != 1 {
		t.Fatalf("clean FilesOnly: state=%q summary=%+v", rows[0].State, summary.States)
	}
	if !rows[0].UsableAt.Equal(olderOK) || !asHas(rows[0], asActCutover) || asHas(rows[0], asActTest) {
		t.Fatalf("clean FilesOnly actions/usable: usable=%v actions=%v", rows[0].UsableAt, rows[0].Actions)
	}

	// 7. Hybrid job (block disk idle + local volsync data drive failed) -> Failed, not In sync.
	hybrid := asInput{
		Now: now,
		Agents: []replAgentRow{{
			ID: "ag2", Name: "SQLHYBRID", Address: "sqlhybrid.example.com:44390",
			Live: replAgentLive{Reachable: true, Computer: "SQLHYBRID", Jobs: []replJobView{{
				Spec:      replJobSpec{ID: "j-hyb", Name: "SQLHYBRID", RPOMinutes: 15, Disks: []replDiskMap{{Source: "0", Target: "SQLHYBRID-disk0.vhdx"}}},
				RPOSecond: 60,
				Status:    replJobStatus{State: replStateIdle, Rounds: 5, InitialCopyAt: now.Add(-2 * time.Hour), RecoveryPoint: passAt},
			}}},
		}},
		VolSync: &vsPlan{
			Source: "SQLHYBRID", Agent: "ag2", Job: "j-hyb",
			Pairs: []vsPair{{Letter: "D", Dest: `D:\`, UsedBytes: 400 << 30, DestUsed: 380 << 30, State: "failed", LastPass: passAt, Failed: 2, Error: "access denied"}},
		},
	}
	rows, summary = asBuild(hybrid)
	if rows[0].State != asFailed || summary.States[asInSync] != 0 || !rows[0].UsableAt.IsZero() || asHas(rows[0], asActCutover) {
		t.Fatalf("hybrid with failed drive must be failed: %+v %+v", rows[0], summary.States)
	}
}

func TestAllServersVolSyncDeltaPassKeepsVerifiedProgressAndHonestStatus(t *testing.T) {
	now := time.Date(2026, 12, 11, 1, 0, 0, 0, time.UTC)
	passAt := now.Add(-4 * time.Minute)
	agent := replAgentRow{
		ID:      "ag1",
		Name:    "DEPOTMAINNEW",
		Address: "depotmainnew.example.com:44390",
		Live: replAgentLive{
			Reachable: true,
			Computer:  "DEPOTMAINNEW",
			Platform:  "Windows",
			Jobs: []replJobView{{
				Spec:      replJobSpec{ID: "job-files", Name: "DEPOTMAINNEW", FilesOnly: true, RPOMinutes: 15},
				RPOSecond: 240,
				Status:    replJobStatus{State: replStateIdle, Rounds: 400, InitialCopyAt: now.Add(-48 * time.Hour), RecoveryPoint: passAt},
			}},
		},
	}

	// 1. Field report: C:/D:/E: all already synced (LastOK set), D: starts a scheduled delta check.
	// Source volume usage is inflated by excluded VSS/system space, while SourceBytes/SyncedBytes reflect real files.
	plan := &vsPlan{
		Source:       "DEPOTMAINNEW",
		Agent:        "ag1",
		Job:          "job-files",
		SystemMethod: "files",
		Pairs: []vsPair{
			{
				Letter: "C", System: true, Dest: `C:\Moved server\C\`,
				UsedBytes: 422 << 30, SourceBytes: 350 << 30, DestUsed: 350 << 30, SyncedBytes: 350 << 30,
				State: "done", LastPass: passAt, LastOK: passAt,
			},
			{
				Letter: "D", Label: "Data", Dest: `D:\`,
				UsedBytes: 369 << 30, SourceBytes: 100 << 30, DestUsed: 100 << 30, SyncedBytes: 100 << 30,
				State: "running", Step: "copy", LastPass: passAt, LastOK: passAt, Rate: 0, SampledAt: now,
			},
			{
				Letter: "E", Label: "Images", Dest: `E:\`,
				UsedBytes: 3163 << 30, SourceBytes: 3000 << 30, DestUsed: 3000 << 30, SyncedBytes: 3000 << 30,
				State: "done", LastPass: passAt, LastOK: passAt,
			},
		},
	}
	rows, _ := asBuild(asInput{Now: now, Agents: []replAgentRow{agent}, VolSync: plan})
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	wantTotal := int64(3450) << 30
	if rows[0].State != asSyncing || rows[0].Percent != 100 || rows[0].BytesRead != wantTotal || rows[0].BytesTotal != wantTotal {
		t.Fatalf("delta check must keep 100%% verified progress on copyable totals: %+v", rows[0])
	}
	if !strings.Contains(rows[0].Reason, "Checking drives for changes") {
		t.Fatalf("delta check reason = %q, want plain-English checking summary", rows[0].Reason)
	}

	// 2. Active delta write (Rate > 0) reports copying changes without reverting progress.
	plan.Pairs[1].Rate = 60 << 20
	rows, _ = asBuild(asInput{Now: now, Agents: []replAgentRow{agent}, VolSync: plan})
	if rows[0].State != asSyncing || rows[0].Percent != 100 || !strings.Contains(rows[0].Reason, "Copying changes") {
		t.Fatalf("active delta copy = %+v", rows[0])
	}

	// 3. Shadow-copy phase on D: reports file X of Y in plain English and keeps verified progress.
	plan.Pairs[1].SnapNow = &vsSnapNow{
		File: 19, Files: 20, Name: `SQL\P_ROD.mdf`,
		Sent: 78 << 30, FileDone: 78 << 30, FileSize: 90 << 30, StartedAt: now.Add(-10 * time.Minute),
	}
	rows, _ = asBuild(asInput{Now: now, Agents: []replAgentRow{agent}, VolSync: plan})
	if rows[0].State != asSyncing || rows[0].Percent != 100 || !strings.Contains(rows[0].Reason, "file 19 of 20: P_ROD.mdf") {
		t.Fatalf("shadow-copy delta = %+v", rows[0])
	}

	// 4. Legacy volsync.json (SourceBytes=0, SyncedBytes=0) with LastOK set still stays at 100% during delta pass.
	legacyPlan := &vsPlan{
		Source: "DEPOTMAINNEW", Agent: "ag1", Job: "job-files",
		Pairs: []vsPair{
			{Letter: "D", Dest: `D:\`, UsedBytes: 369 << 30, DestUsed: 100 << 30, State: "running", LastPass: passAt, LastOK: passAt},
		},
	}
	rows, _ = asBuild(asInput{Now: now, Agents: []replAgentRow{agent}, VolSync: legacyPlan})
	if rows[0].State != asSyncing || rows[0].Percent != 100 {
		t.Fatalf("legacy delta pass reverted progress: %+v", rows[0])
	}

	// 5. Initial copy (no LastOK) still reports actual DestUsed / effectiveTotal progress (27%).
	legacyPlan.Pairs[0].LastOK = time.Time{}
	rows, _ = asBuild(asInput{Now: now, Agents: []replAgentRow{agent}, VolSync: legacyPlan})
	if rows[0].State != asSeeding || rows[0].Percent != 27 {
		t.Fatalf("initial copy progress = %+v, want seeding at 27%%", rows[0])
	}
}

// A job whose drive copies lost their password in a restart says so on its
// row, long before the cutover needs it (rule 377).
func TestAJobSaysThatItsPasswordIsNeeded(t *testing.T) {
	plan := &vsPlan{Source: "OLD01", User: `OLD01\Administrator`, Agent: "a1", Job: "j1", Pairs: []vsPair{{Letter: "D", Dest: `D:\`}}}
	rows := func(state string) []asRow {
		return []asRow{{Kind: asKindJob, Agent: "a1", Job: "j1", State: state}, {Kind: asKindJob, Agent: "a1", Job: "j2", State: asInSync}}
	}
	got := rows(asInSync)
	asNotePassword(got, plan, false)
	if got[0].PasswordFor != plan.User || !strings.Contains(got[0].Reason, "password of "+plan.User) || got[1].PasswordFor != "" {
		t.Fatalf("%+v", got)
	}
	for name, run := range map[string]func([]asRow){
		"held":            func(r []asRow) { asNotePassword(r, plan, true) },
		"no plan":         func(r []asRow) { asNotePassword(r, nil, false) },
		"current sign-in": func(r []asRow) { p := *plan; p.User = ""; asNotePassword(r, &p, false) },
		"block only":      func(r []asRow) { p := *plan; p.Pairs = nil; asNotePassword(r, &p, false) },
		"cut over":        func(r []asRow) { r[0].State = asCutOver; asNotePassword(r, plan, false) },
		"copies ended":    func(r []asRow) { r[0].CopiesEnded = true; asNotePassword(r, plan, false) },
	} {
		got := rows(asInSync)
		if run(got); got[0].PasswordFor != "" {
			t.Errorf("%s: a password was asked for", name)
		}
	}
}

// A job whose agent went silent in the middle of a round shows no bar: nothing
// is copied (rule 538).
func TestAJobWithASilentAgentShowsNoProgress(t *testing.T) {
	in := asTestInput(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC))
	running := map[string]bool{}
	rows, _ := asBuild(in)
	for _, r := range rows {
		if r.Kind == asKindJob && r.Percent >= 0 {
			running[r.Key] = true
		}
	}
	if len(running) == 0 {
		t.Fatal("no running job to look at")
	}
	for i := range in.Agents {
		in.Agents[i].Live.Reachable, in.Agents[i].Live.Pending = false, false
	}
	rows, _ = asBuild(in)
	for _, r := range rows {
		if running[r.Key] && r.State == asUnreachable {
			delete(running, r.Key)
			if r.Percent != -1 || r.BytesTotal != 0 {
				t.Errorf("%s: %d%%, %d bytes", r.Name, r.Percent, r.BytesTotal)
			}
		}
	}
	if len(running) != 0 {
		t.Fatalf("not looked at: %v", running)
	}
}

// Windows alone fills the new server's drive by a few hundred bytes a second.
// That isn't a copy that goes on without the agent (rule 558).
func TestASilentAgentWithAnIdleDriveShowsNoCopy(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	row := func(rate int64) asRow {
		job := replJobView{Spec: replJobSpec{ID: "job-files", Name: "OLDFS", FilesOnly: true}, Status: replJobStatus{State: replStateSyncing}}
		in := asInput{Now: now, Agents: []replAgentRow{{ID: "ag1", Name: "OLDFS", Address: "oldfs:44390", Live: replAgentLive{Hint: "Check the service.", Jobs: []replJobView{job}}}},
			VolSync: &vsPlan{Source: "OLDFS", Agent: "ag1", Job: "job-files", SystemMethod: "files",
				Pairs: []vsPair{{Letter: "D", Dest: `D:\`, UsedBytes: 28 << 30, DestUsed: 28 << 30, State: "running", LastPass: now.Add(-time.Minute), Rate: rate, SampledAt: now}}}}
		rows, _ := asBuild(in)
		if len(rows) != 1 || rows[0].State != asUnreachable {
			t.Fatalf("%+v", rows)
		}
		return rows[0]
	}
	if r := row(409); r.Percent != -1 || r.BytesPerSecond != 0 || r.BytesTotal != 0 {
		t.Errorf("409 bytes a second look like a copy: %d%%, %d/s, %d", r.Percent, r.BytesPerSecond, r.BytesTotal)
	}
	if r := row(20 << 20); r.Percent < 0 || r.BytesPerSecond != 20<<20 {
		t.Errorf("files that still arrive lost their bar: %d%%, %d/s", r.Percent, r.BytesPerSecond)
	}
}

// Right after a start no agent was asked yet: its rows say that it is being
// checked, and offer nothing that needs its answer (rule 381).
func TestAnAgentNotAskedYetIsBeingChecked(t *testing.T) {
	in := asTestInput(time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC))
	jobs := 0
	for i := range in.Agents {
		in.Agents[i].Live.Reachable, in.Agents[i].Live.Pending = false, true
		jobs += len(in.Agents[i].Live.Jobs)
	}
	if jobs == 0 {
		t.Fatal("no job to look at")
	}
	rows, summary := asBuild(in)
	checked := 0
	for _, r := range rows {
		if r.Kind != asKindJob && r.Kind != asKindAgent {
			continue
		}
		if r.State == asUnreachable || asHas(r, asActCutover) || asHas(r, asActSync) || asHas(r, asActCreateJob) {
			t.Errorf("%s: %s %v", r.Name, r.State, r.Actions)
		}
		if r.State == asChecking && r.StateText == "Checking the agent" {
			checked++
		}
	}
	if checked == 0 || summary.States[asUnreachable] != 0 {
		t.Fatalf("checked %d, %+v", checked, summary.States)
	}
}

// Rule 482: the agent's round leaves out the drives copied as files, so the
// bulk Sync now starts those too and reports why when it can't.
func TestAllServersSyncStartsTheDriveCopies(t *testing.T) {
	agents := asFakeJobs{"a": {}}
	asked, refuse := []string{}, error(nil)
	runner := &asRunner{jobs: agents, driveSync: func(_ context.Context, agent, job string) (bool, error) {
		asked = append(asked, agent+" "+job)
		return refuse == nil, refuse
	}}
	rows := []asRow{{Key: "k", Kind: asKindJob, Agent: "a", Job: "j", Actions: []string{asActSync, asActPause}}}
	run := func(action string) asBulkResult {
		t.Helper()
		out := runner.Run(context.Background(), asBulkRequest{Action: action, Keys: []string{"k"}}, rows, nil)
		if len(out) != 1 {
			t.Fatalf("%s: %+v", action, out)
		}
		return out[0]
	}
	if r := run(asActSync); !r.OK || r.Text != "The copies start now." || len(asked) != 1 || asked[0] != "a j" {
		t.Fatalf("%+v %v", r, asked)
	}
	refuse = errors.New("Type the password again")
	if r := run(asActSync); r.OK || r.Text != "Type the password again." {
		t.Fatalf("a drive copy that did not start must not read as done: %+v", r)
	}
	if run(asActPause); len(asked) != 2 {
		t.Fatal("Pause started a copy")
	}
}

// A plan that waits for its old host copies nothing, so its row doesn't go on
// saying In sync (rule 501).
func TestAPlanThatCannotCopyIsNotShownInSync(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	plan := mbPlanView{ID: "p1", Name: "Wave 1", Settings: mbSettings{SyncMinutes: 15}, Blocked: "Read HV-OLD in Discovery to let this plan copy."}
	row := func(last time.Duration) asRow {
		at := now.Add(-last)
		return asPlanRow(plan, mbVMView{mbVM: mbVM{ID: "vm-1", Name: "APP01", State: mbReady, Seeded: true, LastSync: at, LastAttempt: at}}, now)
	}
	if r := row(10 * time.Minute); r.State != asInSync || !strings.Contains(r.Reason, "Not copying now: Read HV-OLD") {
		t.Fatalf("row = %s %q", r.State, r.Reason)
	}
	if r := row(20 * time.Minute); r.State != asBehind || r.StateText != "Not copying" || !r.Overdue {
		t.Fatalf("row = %s %q", r.State, r.StateText)
	}
}

// End test takes most of a minute on the host; the row says so meanwhile and
// again offers End test when it failed (rule 504).
func TestEndTestSaysThatItIsRunning(t *testing.T) {
	target := &mbFakeTarget{}
	runner, now := mbTestRunner(t, target)
	plan, err := runner.Create("Wave 1", "vc.example.com", mbSettings{SyncMinutes: 60, Concurrency: 1}, mbVMs("APP01"))
	if err != nil {
		t.Fatal(err)
	}
	vm := runner.plans[0].VMs[0]
	vm.State, vm.Seeded, vm.Test = mbTesting, true, &mbTest{Name: "APP01-TEST", VMID: "id"}
	row := func() asRow { return asPlanRow(mbPlanView{ID: plan.ID}, mbVMView{mbVM: *vm}, *now) }
	during := asRow{}
	target.onEnd = func(*mbVM) error { during = row(); return errors.New("the host did not answer") }
	if err := runner.EndTest(context.Background(), plan.ID, vm.ID); err == nil {
		t.Fatal("the failure is reported")
	}
	if during.StateText != "Removing the test VM" || asHas(during, asActEndTest) {
		t.Fatalf("while it runs: %q %v", during.StateText, during.Actions)
	}
	if r := row(); r.StateText == "Removing the test VM" || !asHas(r, asActEndTest) {
		t.Fatalf("after a failure: %q %v", r.StateText, r.Actions)
	}
}

// A Hyper-V VM of a plan made before 3.6.74 is not shown as vCenter's, also
// when another host's inventory is open (rule 504).
func TestAnOldPlansHyperVVMNamesItsPlatform(t *testing.T) {
	for id, want := range map[string]string{"7a1c1d6e-2b1a-4c55-9d3e-0f1e2d3c4b5a": vmSourceHyperV, "vm-101": ""} {
		if got := asPlanRow(mbPlanView{}, mbVMView{mbVM: mbVM{ID: id, State: mbReady}}, time.Now()).Source; got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
}

// Behind in the row and In sync in its steps can't both be true (fault 351).
func TestALateCopyIsLateEverywhere(t *testing.T) {
	now, own := time.Now(), 240
	settings := mbSettings{SyncMinutes: 60}
	for _, c := range []struct {
		vm   mbVM
		late bool
	}{
		{mbVM{State: mbReady, Seeded: true, LastSync: now.Add(-8 * time.Hour)}, true},
		{mbVM{State: mbReady, Seeded: true, LastSync: now.Add(-2 * time.Hour)}, false},
		{mbVM{State: mbReady, Seeded: true, LastSync: now.Add(-8 * time.Hour), Overrides: &mbOverrides{SyncMinutes: &own}}, false},
		{mbVM{State: mbWaiting}, false},
	} {
		if got := mbSyncLate(settings, &c.vm, now); got != c.late {
			t.Errorf("%+v: late %v", c.vm, got)
		}
		row := asPlanRow(mbPlanView{Settings: settings, Paused: true}, mbVMView{mbVM: c.vm}, now)
		if row.Overdue && !c.late || !row.Paused {
			t.Errorf("row: %+v", row)
		}
	}
}

// A cutover refused before it touched anything is not told as a failed one.
func TestAllServersTellsARefusedCutoverApart(t *testing.T) {
	now := time.Now()
	row := func(text string) string {
		return asPlanRow(mbPlanView{}, mbVMView{mbVM: mbVM{Name: "APP01", State: mbFailed, Seeded: true, CutoverFailed: now, Error: text}}, now).Reason
	}
	for _, text := range []string{"The cutover did not start and nothing was changed: HV02 has 3.0 GB of memory available.", "the cutover did not start and nothing was changed on the source: no answer"} {
		if got := row(text); !strings.HasPrefix(got, "The cutover did not start and nothing") || strings.Contains(got, "failed") {
			t.Errorf("got %q", got)
		}
	}
	late := "TINY1 cannot start: HV02 has 206 MB of memory free and the VM needs 512 MB of memory, so the cutover did not start and nothing was changed. Free memory there, then cut over again."
	view := mbVMView{mbVM: mbVM{Name: "TINY1", State: mbFailed, Seeded: true, CutoverFailed: now, Error: errMBNoRoom.Error() + ": " + late}}
	if got := asPlanRow(mbPlanView{}, view, now); got.StateText != "Cutover did not start" || !strings.HasPrefix(got.Reason, "TINY1 cannot start") {
		t.Errorf("got %q, %q", got.StateText, got.Reason)
	}
	if s := mbSummarize(&mbPlan{VMs: []*mbVM{&view.mbVM, {State: mbFailed, Error: "no answer"}, {State: mbFailed, Error: "a disk is larger now", CutoverWhy: "a disk is larger now"}}}); s.Failed != 3 || s.NotStarted != 1 || s.Stopped != 1 {
		t.Errorf("summary %+v", s)
	}
	if got := mbRollbackText(&mbRollback{At: now, NewName: "TINY1", Message: "The old VM TINY1" + rbLeftOff + "."}); !strings.Contains(got, "the old VM was left off, as chosen and the new VM TINY1 is off") {
		t.Errorf("rollback: %q", got)
	}
	if got := row("the new VM was not created"); !strings.HasPrefix(got, "The cutover failed: the new VM") {
		t.Errorf("got %q", got)
	}
}

// A VM that is left out of a sync is not counted as started, except one
// that copies already (rule 663).
func TestASyncThatLeavesAVMOutIsNotStarted(t *testing.T) {
	rows := []asRow{{Key: "k", Kind: asKindPlan, Plan: "p1", VM: "vm-1", Actions: []string{asActSync}}}
	for skip, ok := range map[string]bool{"": true, "app01 is copying now": true, "app01 is paused; resume it to sync": false} {
		runner := &asRunner{plans: &asFakePlans{skip: skip}}
		r := runner.Run(context.Background(), asBulkRequest{Action: asActSync, Keys: []string{"k"}}, rows, nil)[0]
		if r.OK != ok {
			t.Errorf("%q: %+v", skip, r)
		}
	}
}
