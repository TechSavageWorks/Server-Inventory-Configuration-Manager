package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type rbFakeOps struct {
	calls     []string
	stopErr   error
	state     string
	stateErr  error
	reconnect error
	rename    error
	start     error
	agent     error
}

func (f *rbFakeOps) StopNew(ctx context.Context, rec *rbRecord, turnOff bool, log func(string)) ([]rbAdapter, error) {
	f.calls = append(f.calls, "stop")
	if f.stopErr != nil {
		return nil, f.stopErr
	}
	return []rbAdapter{{Name: "Network Adapter", Switch: "LAN"}}, nil
}
func (f *rbFakeOps) NewState(ctx context.Context, rec *rbRecord) (string, error) {
	f.calls = append(f.calls, "state")
	return f.state, f.stateErr
}
func (f *rbFakeOps) ReconnectSource(ctx context.Context, rec *rbRecord, log func(string)) (int, error) {
	f.calls = append(f.calls, "reconnect")
	return 2, f.reconnect
}
func (f *rbFakeOps) RenameSource(ctx context.Context, rec *rbRecord, log func(string)) (bool, error) {
	if rec.Source.NameRecord == "" {
		return false, nil
	}
	f.calls = append(f.calls, "rename")
	return f.rename == nil, f.rename
}
func (f *rbFakeOps) StartSource(ctx context.Context, rec *rbRecord, log func(string)) error {
	f.calls = append(f.calls, "start")
	return f.start
}
func (f *rbFakeOps) RollbackAgent(ctx context.Context, rec *rbRecord, log func(string)) error {
	f.calls = append(f.calls, "agent")
	return f.agent
}

func rbSample() rbRecord {
	vm := vmMachine{Name: "APP01", ID: "vm-42", GuestOS: "Microsoft Windows Server 2019", Host: "esx01.example.com"}
	return rbNewRecord(rbMethodMove, rbSource{Kind: "vmware", Server: "vcenter.example.com", VMID: vm.ID, Name: vm.Name, AdapterRecord: `C:\records\APP01-adapters.json`}, rbNew{Kind: "hyperv", ID: "6f1c7a3e-1b2c-4d5e-8f90-0a1b2c3d4e5f", Name: vm.Name}, &vm)
}

func TestRollbackTurnsTheNewVMOffBeforeTheOldOneStarts(t *testing.T) {
	ops := &rbFakeOps{state: "off"}
	options := rbOptions{TurnOff: true, Reconnect: true, Start: true}
	if why := rbCheck(rbSample(), options); why != "" {
		t.Fatal(why)
	}
	ended := rbRun(context.Background(), rbSample(), options, ops, nil)
	if strings.Join(ops.calls, ",") != "stop,state,reconnect,start" {
		t.Fatalf("wrong order: %v", ops.calls)
	}
	if ended.State != rbStateDone || len(ended.New.Adapters) != 1 {
		t.Fatalf("%+v", ended)
	}
	for _, step := range ended.Steps {
		if step.State != rbStepOK {
			t.Fatalf("step %s is %s", step.Key, step.State)
		}
	}
}

func TestRollbackNeverStartsTheOldVMUnlessTheNewOneIsOff(t *testing.T) {
	for name, ops := range map[string]*rbFakeOps{
		"stop fails":   {stopErr: errors.New("it is still running"), state: "running"},
		"still on":     {state: "running"},
		"state failed": {stateErr: errors.New("host unreachable")},
		"saved state":  {state: "saved"},
	} {
		ended := rbRun(context.Background(), rbSample(), rbOptions{TurnOff: true, Reconnect: true, Start: true}, ops, nil)
		for _, call := range ops.calls {
			if call == "start" || call == "reconnect" {
				t.Fatalf("%s: the old VM was touched: %v", name, ops.calls)
			}
		}
		if ended.State != rbStateFailed {
			t.Fatalf("%s: %s", name, ended.State)
		}
	}
}

func TestRollbackStopsWhenTheNetworkCannotBePutBack(t *testing.T) {
	ops := &rbFakeOps{state: "off", reconnect: errors.New("vSphere refused")}
	ended := rbRun(context.Background(), rbSample(), rbOptions{TurnOff: true, Reconnect: true, Start: true}, ops, nil)
	if ended.State != rbStatePartial || strings.Contains(strings.Join(ops.calls, ","), "start") {
		t.Fatalf("the old VM must not start without its network: %v %s", ops.calls, ended.State)
	}
	ops = &rbFakeOps{state: "off", start: errors.New("is no longer in vcenter.example.com")}
	ended = rbRun(context.Background(), rbSample(), rbOptions{TurnOff: true, Reconnect: true, Start: true}, ops, nil)
	if ended.State != rbStatePartial || len(ended.Manual) == 0 {
		t.Fatalf("a failed start must give steps: %+v", ended)
	}
}

func TestRollbackDomainControllersNeedTheirOwnTick(t *testing.T) {
	vm := vmMachine{Name: "DC01", ID: "vm-7", GuestOS: "Microsoft Windows Server 2022"}
	rec := rbNewRecord(rbMethodMove, rbSource{Kind: "vmware", VMID: vm.ID, Name: vm.Name}, rbNew{Kind: "hyperv", ID: "6f1c7a3e-1b2c-4d5e-8f90-0a1b2c3d4e5f"}, &vm)
	if !rec.DC {
		t.Fatal("DC01 is named like a domain controller")
	}
	if why := rbCheck(rec, rbOptions{Start: true}); !strings.Contains(why, "domain controller") {
		t.Fatalf("a domain controller needs the tick: %q", why)
	}
	if why := rbCheck(rec, rbOptions{Start: true, DCConfirmed: true}); why != "" {
		t.Fatal(why)
	}
	checked := vmMachine{Name: "CORE-INFRA", ID: "vm-8", Preflight: &vmPreflight{Facts: &vmPreflightFacts{DC: &vmPreflightDC{IsDC: true}}}}
	if ok, why := rbDomainController(checked); !ok || !strings.Contains(why, "check") {
		t.Fatalf("a check that found a domain controller wins: %v %q", ok, why)
	}
	if ok, _ := rbDomainController(vmMachine{Name: "APP01", GuestOS: "Microsoft Windows Server 2019"}); ok {
		t.Fatal("APP01 is not a domain controller")
	}
}

func TestRollbackOfAnAgentJobGivesStepsWhenTheServerIsOff(t *testing.T) {
	rec := rbNewRecord(rbMethodCopies, rbSource{Kind: "agent", Name: "FILE01", Job: "job1", Services: []string{"LanmanServer"}}, rbNew{Kind: "hyperv", ID: "6f1c7a3e-1b2c-4d5e-8f90-0a1b2c3d4e5f", Name: "FILE01"}, nil)
	ops := &rbFakeOps{state: "off", agent: errRBAgentUnreachable}
	ended := rbRun(context.Background(), rec, rbOptions{TurnOff: true, Start: true}, ops, nil)
	if ended.State != rbStatePartial || len(ended.Manual) == 0 || !strings.Contains(strings.Join(ended.Manual, " "), "LanmanServer") {
		t.Fatalf("%+v", ended)
	}
	if strings.Contains(strings.Join(ops.calls, ","), "reconnect") {
		t.Fatal("an agent job has no vSphere adapters to put back")
	}
	ops = &rbFakeOps{state: "off"}
	if ended = rbRun(context.Background(), rec, rbOptions{TurnOff: true, Start: true}, ops, nil); ended.State != rbStateDone {
		t.Fatalf("%+v", ended)
	}
}

func TestRollbackRefusesWhatItCannotFindSafely(t *testing.T) {
	rec := rbSample()
	rec.New.ID = ""
	if why := rbCheck(rec, rbOptions{}); why == "" {
		t.Fatal("a record without the new VM's ID must be refused")
	}
	rec = rbSample()
	rec.New.ID = "not-a-guid"
	if why := rbCheck(rec, rbOptions{}); why == "" {
		t.Fatal("a Hyper-V ID must be a GUID")
	}
	rec = rbSample()
	rec.State = rbStateDone
	if why := rbCheck(rec, rbOptions{}); !strings.Contains(why, "already") {
		t.Fatal(why)
	}
}

func TestRollbackHyperVScriptsChangeOnlyTheNewVM(t *testing.T) {
	script := rbHyperVStopScript("6f1c7a3e-1b2c-4d5e-8f90-0a1b2c3d4e5f", "O'Brien APP", false)
	for _, forbidden := range []string{"Remove-VM", "Remove-Item", "Remove-VMHardDiskDrive", "Remove-VMNetworkAdapter", "Get-VM -Name", "-TurnOff"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("the stop script must not contain %s:\n%s", forbidden, script)
		}
	}
	if !strings.Contains(script, "'O''Brien APP'") || !strings.Contains(script, "Disconnect-VMNetworkAdapter") || !strings.Contains(script, "-AutomaticStartAction Nothing") || !strings.Contains(script, rbHyperVShutdownService) {
		t.Fatalf("%s", script)
	}
	if !strings.Contains(rbHyperVStopScript("6f1c7a3e-1b2c-4d5e-8f90-0a1b2c3d4e5f", "APP01", true), "Stop-VM -VM $vm -TurnOff -Force") {
		t.Fatal("turning off must be offered when allowed")
	}
	adapters, action, state := rbParseHyperV([]string{"Asking Windows to shut down.", "RB-ADAPTER\tNetwork Adapter\tLAN", "RB-ADAPTER\tNetwork Adapter 2\t", "RB-STARTACTION StartIfRunning", "RB-STATE Off\r"})
	if len(adapters) != 2 || adapters[0].Switch != "LAN" || action != "StartIfRunning" || state != "off" {
		t.Fatalf("%v %q %q", adapters, action, state)
	}
}

func TestRollbackRecordsSurviveARestart(t *testing.T) {
	store := &rbStore{path: filepath.Join(t.TempDir(), "Rollback", "rollbacks.json")}
	first, second := rbSample(), rbSample()
	second.Name, second.Source.Name, second.CutoverAt = "WEB01", "WEB01", time.Now().UTC().Add(time.Minute)
	if err := store.Add(first); err != nil {
		t.Fatal(err)
	}
	if err := store.Add(second); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(first.ID, func(r *rbRecord) error { r.State = rbStateRunning; return nil }); err != nil {
		t.Fatal(err)
	}
	store.RecoverInterrupted()
	list, err := store.List()
	if err != nil || len(list) != 2 || list[0].Name != "WEB01" {
		t.Fatalf("%v %v", list, err)
	}
	if got := rbLatestFor(list, "app01"); got == nil || got.State != rbStateFailed {
		t.Fatalf("an interrupted rollback must show failed: %+v", got)
	}
}

func TestRollbackTellsTheWindowAndWhatIsLost(t *testing.T) {
	rec := rbSample()
	rec.CutoverAt = time.Now().Add(-3 * time.Hour)
	if text := rbDataWarning(rec, time.Now()); !strings.Contains(text, "3 hours") {
		t.Fatal(text)
	}
	rec.RollingHost = "esx01.example.com"
	if text := rbWindow(rec); !strings.Contains(text, "esx01.example.com") || !strings.Contains(text, "rebuilt") {
		t.Fatal(text)
	}
	ids := map[string]bool{}
	for _, guide := range rbGuides() {
		if guide.ID == "" || len(guide.Steps) == 0 || ids[guide.ID] {
			t.Fatalf("guide %+v", guide)
		}
		ids[guide.ID] = true
	}
	for _, want := range []string{"movevms", "platform", "replicate", "rolling", "p2v", "v2p", "convert", "shares", "restore"} {
		if !ids[want] {
			t.Fatalf("every way of moving needs its rollback: %s is missing", want)
		}
	}
}

func TestRollingStageSaysWhereRollbackEnds(t *testing.T) {
	inventory := &vmInventory{
		Hosts:      []vmHost{{Name: "esx01"}, {Name: "esx02"}},
		Datastores: []vmDatastore{{Name: "local01", Hosts: []string{"esx01"}}, {Name: "shared", Hosts: []string{"esx01", "esx02"}}},
	}
	moved := []vmMachine{
		{Name: "ON-HOST", Host: "esx01", Disks: []vmDisk{{Datastore: "shared"}}},
		{Name: "LOCAL", Host: "esx02", Disks: []vmDisk{{Datastore: "local01"}}},
		{Name: "SAFE", Host: "esx02", Disks: []vmDisk{{Datastore: "shared"}}},
	}
	got := strings.Join(vmRollbackEndsAt(inventory, moved, "esx01", nil), ",")
	if got != "ON-HOST,LOCAL" {
		t.Fatalf("got %s", got)
	}
	if got := strings.Join(vmRollbackEndsAt(inventory, moved, "esx01", map[string]bool{"shared": true}), ","); got != "ON-HOST,LOCAL,SAFE" {
		t.Fatalf("a reused LUN ends rollback too: %s", got)
	}
}

func TestReplicationJobRollbackStartsTheStoppedServicesAndPauses(t *testing.T) {
	agent, platform, _, receiver, _ := replTestSetup(t)
	spec := replTestSpec(receiver)
	spec.StopServices = []string{"Spooler"}
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	if err := agent.Action(id, "rollback"); err == nil {
		t.Fatal("a job that is not cut over has nothing to roll back")
	}
	agent.Tick()
	replWaitIdle(t, agent, id)
	if err := agent.Action(id, "finish-by-hand"); err != nil {
		t.Fatal(err)
	}
	if err := agent.Action(id, "rollback"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		platform.mu.Lock()
		started := strings.Join(platform.started, ",")
		platform.mu.Unlock()
		if started == "Spooler" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	platform.mu.Lock()
	started := strings.Join(platform.started, ",")
	platform.mu.Unlock()
	if started != "Spooler" {
		t.Fatalf("the stopped services must start again: %q", started)
	}
	for _, job := range agent.Jobs() {
		if job.Spec.ID == id && (job.Status.State != replStatePaused || !job.Status.RescanNext) {
			t.Fatalf("a rolled back job is paused and rescans first: %+v", job.Status)
		}
	}
}

// A renamed old VM gets its name back before anything that finds it by name,
// and a failed rename leaves it off and unchanged otherwise.
func TestRollbackRenamesTheOldVMBackFirst(t *testing.T) {
	rec := rbSample()
	rec.Source.NameRecord = "C:\\records\\APP01-name.json"
	ops := &rbFakeOps{state: "off"}
	ended := rbRun(context.Background(), rec, rbOptions{TurnOff: true, Reconnect: true, Start: true}, ops, nil)
	if strings.Join(ops.calls, ",") != "stop,state,rename,reconnect,start" || ended.State != rbStateDone {
		t.Fatalf("wrong order: %v %s", ops.calls, ended.State)
	}
	ops = &rbFakeOps{state: "off", rename: errors.New("vSphere refused")}
	ended = rbRun(context.Background(), rec, rbOptions{TurnOff: true, Reconnect: true, Start: true}, ops, nil)
	if ended.State != rbStatePartial || strings.Contains(strings.Join(ops.calls, ","), "start") || !strings.Contains(ended.Message, "MIGRATED") {
		t.Fatalf("a failed rename must stop before the old VM starts: %v %+v", ops.calls, ended)
	}
	if strings.Contains(strings.Join((&rbFakeOps{}).calls, ","), "rename") {
		t.Fatal("unreachable")
	}
	ops = &rbFakeOps{state: "off"}
	rbRun(context.Background(), rbSample(), rbOptions{TurnOff: true, Reconnect: true, Start: true}, ops, nil)
	if strings.Contains(strings.Join(ops.calls, ","), "rename") {
		t.Fatalf("a VM the cutover did not rename is not renamed: %v", ops.calls)
	}
}

// Rule 362: with Start the original unticked, a rollback only takes the new
// VM off the network. The lab rehearsal of 2026-12-21 said "the old one is
// back" while the old VM was still off, named as migrated and disconnected.
// The rename after the fix-up can end while a roll back begins: its record is
// found again, and only the one of this VM and this cutover (rule 584).
func TestRollbackFindsALostRename(t *testing.T) {
	folder := t.TempDir()
	cut := time.Date(2026, 12, 28, 14, 25, 0, 0, time.UTC)
	save := func(file, id, name string, at time.Time) string {
		raw, _ := json.Marshal(vmMarkRecord{VM: name, ID: id, NewName: vmMigratedPrefix + name, Time: at})
		path := filepath.Join(folder, file)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	rec := rbRecord{Name: "APP01", CutoverAt: cut, Source: rbSource{Kind: "hyperv", VMID: "vm-1", Name: "APP01"}}
	save("a-name.json", "vm-1", "APP01", cut.Add(-time.Hour))
	save("b-name.json", "vm-2", "APP01", cut.Add(time.Hour))
	save("c-name.json", "vm-1", "APP09", cut.Add(time.Hour))
	if file := rbLostNameRecord(rec, folder); file != "" {
		t.Fatalf("took %s", file)
	}
	want := save("d-name.json", "vm-1", "APP01", cut.Add(5*time.Minute))
	if file := rbLostNameRecord(rec, folder); file != want {
		t.Fatalf("got %q", file)
	}
	rec.Source.NameRecord = "known"
	if rbLostNameRecord(rec, folder) != "" {
		t.Fatal("a known record is kept")
	}
	if help := strings.Join(rbStartHelp(rec), " "); !strings.Contains(help, vmMigratedPrefix+"APP01") {
		t.Fatal("the steps by hand don't name the MIGRATED name: " + help)
	}
}

func TestRollbackWithoutStartSaysTheOldVMWasLeftOff(t *testing.T) {
	rec := rbSample()
	rec.Source.NameRecord = "C:\\records\\APP01-name.json"
	ops := &rbFakeOps{state: "off"}
	ended := rbRun(context.Background(), rec, rbOptions{TurnOff: true}, ops, nil)
	if strings.Join(ops.calls, ",") != "stop,state" || ended.State != rbStateDone {
		t.Fatalf("only the new VM is stopped: %v %s", ops.calls, ended.State)
	}
	for _, want := range []string{"left off", "still named and noted as migrated", "set not to connect", "rename it back"} {
		if !strings.Contains(ended.Message, want) {
			t.Fatalf("message misses %q: %s", want, ended.Message)
		}
	}
	if strings.Contains(ended.Message, "the old one is back") {
		t.Fatalf("the old VM is not back: %s", ended.Message)
	}
	rec.Plan, rec.OutOfPlan = "Wave 1", true
	if help := rbAfterHelp(rec); strings.Contains(help, "row in the plan") {
		t.Fatalf("points at a row that is gone: %s", help)
	}
	rec.Plan, rec.OutOfPlan = "", false
	// What the rollback put back itself is not asked for again (rule 612).
	ended = rbRun(context.Background(), rec, rbOptions{TurnOff: true, Reconnect: true}, &rbFakeOps{state: "off"}, nil)
	if !strings.Contains(ended.Message, "left off") || strings.Contains(ended.Message, "Before you start it") || strings.Contains(ended.Message, "still named") {
		t.Fatalf("asks for what is done: %s", ended.Message)
	}
	ops = &rbFakeOps{state: "off"}
	ended = rbRun(context.Background(), rec, rbOptions{TurnOff: true, Reconnect: true, Start: true}, ops, nil)
	if !strings.Contains(ended.Message, "the old one is back") {
		t.Fatalf("a full rollback says the old one is back: %s", ended.Message)
	}
}

// While the new VM is cleaned up after a finished roll back, everybody still
// sees it running, with what it does now; the saved record stays done.
func TestARollBackShowsItsCleanUpAsRunning(t *testing.T) {
	list := []rbRecord{{ID: "a", State: rbStateDone, Source: rbSource{Kind: "vmware", Server: "vc01.example.com", VMID: "vm-1"}, Steps: []rbStep{{Key: "stop", State: rbStepOK}, {Key: "start", State: rbStepOK}}}, {ID: "b", State: rbStateDone}, {ID: "c", State: rbStateFailed}}
	shown := rbShownList(list, "a")
	if shown[0].State != rbStateRunning || len(shown[0].Steps) != 3 || shown[0].Steps[2].Title != "The old VM runs again; cleaning up the new one" || shown[1].State != rbStateDone {
		t.Fatalf("shown: %+v", shown)
	}
	if list[0].State != rbStateDone || len(list[0].Steps) != 2 {
		t.Fatalf("the saved record changed: %+v", list[0])
	}
	if rbShownList(list, "c")[2].State != rbStateFailed || rbShownList(list, "")[0].State != rbStateDone {
		t.Fatal("only a finished roll back that still cleans up is shown as running")
	}
	rows, _ := asBuild(asInput{Inventory: &vmInventory{Server: "vc01.example.com", VMs: []vmMachine{{ID: "vm-1", Name: "APP01"}}}, Moved: asMovedVMs(shown), Now: time.Now()})
	if len(rows) != 1 || rows[0].StateText != "Rolling back" || rows[0].Reason != "The old VM runs again; cleaning up the new one." {
		t.Fatalf("the row in Jobs: %+v", rows)
	}
	list[0].Steps = list[0].Steps[:1]
	if got := rbShownList(list, "a")[0].Steps[1].Title; got != "The old VM is ready; cleaning up the new one" {
		t.Fatalf("not started: %s", got)
	}
}

// An old VM that ran again after its cutover is not called unchanged (lab,
// 2026-12-29).
func TestRollbackSaysThatTheOldVMRanAgain(t *testing.T) {
	store := &rbStore{path: filepath.Join(t.TempDir(), "rollback.json")}
	rec := rbSample()
	rec.Source.Kind, rec.Source.Server = "hyperv", "hv01.example.com"
	rec.CutoverAt = time.Now().Add(-3 * time.Hour)
	if !strings.Contains(rbWindow(rec), "off and unchanged") || strings.Contains(rbDataWarning(rec, time.Now()), "ran again") {
		t.Fatal(rbWindow(rec), rbDataWarning(rec, time.Now()))
	}
	if err := store.Add(rec); err != nil {
		t.Fatal(err)
	}
	if rbOldVMRan(store, "APP01", "another", time.Now()) || rbOldVMRan(store, "APP01", "vm-42", rec.CutoverAt.Add(-time.Minute)) {
		t.Fatal("another VM, or a read before the cutover, counted")
	}
	if !rbOldVMRan(store, "APP01", "vm-42", time.Now()) {
		t.Fatal("not recorded")
	}
	list, err := store.List()
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if text := rbWindow(list[0]) + rbDataWarning(list[0], time.Now()); strings.Contains(text, "unchanged") || !strings.Contains(text, "The old VM ran again after the cutover, last seen ") {
		t.Fatal(text)
	}
	// A roll back starts the old VM itself.
	if _, err := store.Update(list[0].ID, func(r *rbRecord) error { r.State = rbStateDone; return nil }); err != nil {
		t.Fatal(err)
	}
	if rbOldVMRan(store, "APP01", "vm-42", time.Now()) {
		t.Fatal("counted after a roll back")
	}
}

// While a second try runs, the steps of the first one to do by hand are gone.
func TestARunningRollbackAsksForNothingByHand(t *testing.T) {
	rec := rbSample()
	rec.State, rec.Finished, rec.Manual = rbStatePartial, time.Now(), []string{"Start it and check it answers."}
	started := rbStarting(rec, rbOptions{Start: true}, "a.log", time.Now())
	if len(started.Manual) != 0 || started.State != rbStateRunning || !started.Finished.IsZero() || len(started.Steps) == 0 {
		t.Fatalf("%+v", started)
	}
	if len(rec.Manual) != 1 {
		t.Fatal("the record itself changed")
	}
}
