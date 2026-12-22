package main

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func msTestPlan() mbSettings {
	return mbSettings{SyncMinutes: 15, Throttle: vmThrottleSchedule{LimitMbps: 200, BusinessMbps: 50, BusinessStart: 8, BusinessEnd: 18}}
}

func TestMoveSharedJobFollowsPlan(t *testing.T) {
	spec := replJobSpec{ID: "j1", Name: "FS01", IntervalMinutes: 0, Compress: true, StopServices: []string{"Spooler"}}
	next, changed := msJobSpec(spec, msTestPlan(), nil, false)
	if !reflect.DeepEqual(changed, []string{"syncMinutes", "throttle"}) {
		t.Fatalf("changed = %v", changed)
	}
	if next.IntervalMinutes != 15 || next.Throttle.BusinessMbps != 50 {
		t.Fatalf("plan settings not applied: %+v", next)
	}
	if !next.Compress || len(next.StopServices) != 1 || next.FullReadAtCutover {
		t.Fatalf("job's own settings changed: %+v", next)
	}
	if _, again := msJobSpec(next, msTestPlan(), nil, false); len(again) != 0 {
		t.Fatalf("a job that already follows its plan changed again: %v", again)
	}
}

func TestMoveSharedThrottleWaitsForRunningRound(t *testing.T) {
	spec := replJobSpec{ID: "j1", IntervalMinutes: 15}
	next, changed := msJobSpec(spec, msTestPlan(), nil, true)
	if len(changed) != 0 || next.Throttle.LimitMbps != 0 {
		t.Fatalf("a running round's bandwidth changed (it would stop the round): %v", changed)
	}
}

func TestMoveSharedFullReadOnlyForSQLAndDC(t *testing.T) {
	plan := msTestPlan()
	spec := replJobSpec{IntervalMinutes: 15, Throttle: plan.Throttle}
	if _, changed := msJobSpec(spec, plan, []string{vmRoleFile}, false); len(changed) != 0 {
		t.Fatalf("a file server got the SQL/DC full read: %v", changed)
	}
	next, changed := msJobSpec(spec, plan, []string{vmRoleDC}, false)
	if !next.FullReadAtCutover || !reflect.DeepEqual(changed, []string{"trustRoleCBT"}) {
		t.Fatalf("a DC did not get the full read: %v %+v", changed, next)
	}
	plan.TrustRoleCBT = true
	next, _ = msJobSpec(next, plan, []string{vmRoleSQL}, false)
	if next.FullReadAtCutover {
		t.Fatal("the plan's untick did not reach the SQL job")
	}
}

func TestMoveSharedPlanPicksMembersOnly(t *testing.T) {
	plans := []mbPlanView{{ID: "p1", Name: "Wave 1", Settings: msTestPlan()}}
	groups := planGroupFile{Members: map[string]string{
		asKey(asKindJob, "a1", "j1"): "p1",
		asKey(asKindJob, "a2", "j2"): "rg-1", // a replication plan: no settings
		asKey(asKindJob, "a3", "j3"): "p1",
		asKey(asKindJob, "a4", "j4"): "p1",
	}}
	jobs := []msJob{
		{Agent: "a1", Reachable: true, Job: replJobView{Spec: replJobSpec{ID: "j1", Name: "FS01", Receiver: replReceiverLink{Code: "secret"}}, Status: replJobStatus{State: replStateIdle}}},
		{Agent: "a2", Reachable: true, Job: replJobView{Spec: replJobSpec{ID: "j2"}, Status: replJobStatus{State: replStateIdle}}},
		{Agent: "a3", Reachable: true, Job: replJobView{Spec: replJobSpec{ID: "j3"}, Status: replJobStatus{State: replStateCutover}}},
		{Agent: "a4", Reachable: false, Job: replJobView{Spec: replJobSpec{ID: "j4"}, Status: replJobStatus{State: replStateIdle}}},
		{Agent: "a5", Reachable: true, Job: replJobView{Spec: replJobSpec{ID: "j5"}, Status: replJobStatus{State: replStateIdle}}},
	}
	pushes := msPlan(groups, plans, jobs, nil, time.Now())
	if len(pushes) != 1 || pushes[0].Agent != "a1" || pushes[0].PlanName != "Wave 1" {
		t.Fatalf("pushes = %+v", pushes)
	}
	if pushes[0].Spec.Receiver.Code != "" {
		t.Fatal("a push carried the receiver code")
	}
}

func TestMoveSharedTableCoversEveryKeyOnce(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range msTable {
		if s.Key == "" || s.Label == "" || s.Why == "" || seen[s.Key] {
			t.Fatalf("bad or repeated entry %+v", s)
		}
		seen[s.Key] = true
	}
	for _, key := range []string{"syncMinutes", "throttle", "trustRoleCBT"} {
		found := false
		for _, s := range msTable {
			if s.Key == key && s.Live {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s is pushed to live jobs but not marked Live", key)
		}
	}
}

func msNewJob(agent, id, name, state string) msJob {
	return msJob{Agent: agent, Name: name, Reachable: true, Job: replJobView{Spec: replJobSpec{ID: id, Name: name, IntervalMinutes: 15, Throttle: msTestPlan().Throttle}, Status: replJobStatus{State: state}}}
}

func TestMoveSharedCopiedAtOnceHoldsTheRest(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	plan := msTestPlan()
	plan.Concurrency = 2
	plans := []mbPlanView{{ID: "p1", Name: "Wave 1", Settings: plan}}
	groups := planGroupFile{Members: map[string]string{}}
	jobs := []msJob{msNewJob("a1", "j1", "APP01", replStateSyncing), msNewJob("a2", "j2", "FS02", replStateNeverRun), msNewJob("a3", "j3", "FS01", replStateNeverRun), msNewJob("a4", "j4", "SQL01", replStateIdle)}
	jobs[3].Job.Status.InitialCopyAt = now // seeded: takes no seat
	for _, j := range jobs {
		groups.Members[asKey(asKindJob, j.Agent, j.Job.Spec.ID)] = "p1"
	}
	pushes := msPlan(groups, plans, jobs, nil, now)
	got := map[string]*time.Time{}
	for _, p := range pushes {
		got[p.Spec.Name] = p.Spec.FirstRoundAt
	}
	// APP01 copies (seat 1); FS01 comes first by name and takes seat 2,
	// starting now (no change needed); FS02 is held for 15 minutes.
	if _, pushed := got["FS01"]; pushed {
		t.Fatalf("FS01 has a seat and nothing to change: %+v", pushes)
	}
	if at := got["FS02"]; at == nil || !at.Equal(now.Add(msHoldFor)) {
		t.Fatalf("FS02 should be held until %s, got %v", now.Add(msHoldFor), at)
	}
	// The next poll, five minutes on, does not push FS02 again.
	jobs[1].Job.Spec.FirstRoundAt = got["FS02"]
	for _, p := range msPlan(groups, plans, jobs, nil, now.Add(5*time.Minute)) {
		if p.Spec.Name == "FS02" {
			t.Fatal("a fresh hold was pushed again at every poll")
		}
	}
	// APP01 finishes its first copy: FS02 is released.
	jobs[0].Job.Status = replJobStatus{State: replStateIdle, InitialCopyAt: now}
	released := false
	for _, p := range msPlan(groups, plans, jobs, nil, now.Add(6*time.Minute)) {
		if p.Spec.Name == "FS02" && p.Spec.FirstRoundAt == nil {
			released = true
		}
	}
	if !released {
		t.Fatal("FS02 was not released when a seat freed")
	}
}

func TestMoveSharedStartTimeHoldsNewJobsOnly(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	plan := msTestPlan()
	plan.Concurrency, plan.StartAt = 1, now.Add(3*time.Hour)
	plans := []mbPlanView{{ID: "p1", Name: "Wave 1", Settings: plan}}
	jobs := []msJob{msNewJob("a1", "j1", "APP01", replStateNeverRun), msNewJob("a2", "j2", "APP02", replStateNeverRun), msNewJob("a3", "j3", "APP03", replStateIdle)}
	groups := planGroupFile{Members: map[string]string{}}
	for _, j := range jobs {
		groups.Members[asKey(asKindJob, j.Agent, j.Job.Spec.ID)] = "p1"
	}
	got := map[string]*time.Time{}
	for _, p := range msPlan(groups, plans, jobs, nil, now) {
		got[p.Spec.Name] = p.Spec.FirstRoundAt
	}
	if at := got["APP01"]; at == nil || !at.Equal(plan.StartAt) {
		t.Fatalf("APP01 should start with the plan: %v", at)
	}
	if at := got["APP02"]; at == nil || !at.Equal(plan.StartAt.Add(msHoldFor)) {
		t.Fatalf("APP02 has no seat and waits past the plan's start: %v", at)
	}
	if _, pushed := got["APP03"]; pushed {
		t.Fatal("a job that already copies was given a start time")
	}
}

func TestReplicationFirstRoundWaitsForItsPlan(t *testing.T) {
	agent, _, clock, receiver, _ := replTestSetup(t)
	spec := replTestSpec(receiver)
	at := clock.Now().Add(30 * time.Minute)
	spec.FirstRoundAt = &at
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	if view.Spec.FirstRoundAt == nil || !view.Spec.FirstRoundAt.Equal(at) {
		t.Fatalf("the start time was not kept: %+v", view.Spec.FirstRoundAt)
	}
	agent.Tick()
	view = replWaitIdle(t, agent, view.Spec.ID)
	if view.Status.State != replStateNeverRun || view.Status.Rounds != 0 || !view.Status.NextRun.Equal(at) || !strings.Contains(view.Status.Message, "Waiting for its migration plan") {
		t.Fatalf("a job waiting for its plan started or said nothing: %+v", view.Status)
	}
	// The plan releases it early (a seat freed): it starts at the next tick.
	spec.ID, spec.FirstRoundAt, spec.Receiver.Code = view.Spec.ID, nil, ""
	if _, err := agent.SaveJob(spec); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	view = replWaitIdle(t, agent, spec.ID)
	if view.Status.Rounds != 1 {
		t.Fatalf("the released job did not start: %+v", view.Status)
	}
	// A job that has run is never held again by a start time.
	later := clock.Now().Add(time.Hour)
	spec.FirstRoundAt = &later
	if _, err := agent.SaveJob(spec); err != nil {
		t.Fatal(err)
	}
	clock.Add(6 * time.Minute)
	agent.Tick()
	view = replWaitIdle(t, agent, spec.ID)
	if view.Status.Rounds != 2 {
		t.Fatalf("a start time held a job that already copies: %+v", view.Status)
	}
}

func TestMoveSharedJobThatLeftItsPlanIsReleased(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	hold := now.Add(10 * time.Minute)
	j := msNewJob("a1", "j1", "APP01", replStateNeverRun)
	j.Job.Spec.FirstRoundAt = &hold
	pushes := msPlan(planGroupFile{Members: map[string]string{}}, []mbPlanView{{ID: "p1", Settings: msTestPlan()}}, []msJob{j}, nil, now)
	if len(pushes) != 1 || pushes[0].Spec.FirstRoundAt != nil || pushes[0].Plan != "" {
		t.Fatalf("a job outside any plan kept its hold: %+v", pushes)
	}
	// An agent added to a plan before its job existed counts as in it.
	groups := planGroupFile{Members: map[string]string{asKey(asKindAgent, "a1"): "p1"}}
	for _, p := range msPlan(groups, []mbPlanView{{ID: "p1", Settings: msTestPlan()}}, []msJob{j}, nil, now) {
		if p.Plan != "p1" {
			t.Fatalf("the agent's plan was not used: %+v", p)
		}
	}
}

func TestMoveSharedDomainControllerTimeSyncOffInProductionOnly(t *testing.T) {
	// Rule 371: a production VM from a domain controller's live server
	// copies gets Hyper-V's time synchronization turned off; a test VM never.
	folder, tests := `D:\Received`, `D:\Received\Test failovers`
	request := replFailoverRequest{Mode: "production", Name: "DC01", Copies: []string{"DC01-disk0.vhdx"}, Generation: 2, CPUs: 2, MemoryMB: 4096, Start: true, TimeSyncOff: true}
	plan, _, err := replFailoverPlan(request, folder, tests)
	if err != nil || !plan.TimeSyncOff || !strings.Contains(plan.Script(), "Disable-VMIntegrationService") {
		t.Fatalf("production DC: err %v, off %v", err, plan != nil && plan.TimeSyncOff)
	}
	plan.noteReport(vmTimeSyncWas + " True")
	plan.noteReport(vmTimeSyncOff)
	notes := plan.TimeSyncNotes("6f1d4c3a-0000-4000-8000-000000000001", "")
	if len(notes) != 1 || !strings.Contains(notes[0], "was turned off") {
		t.Fatalf("notes %q", notes)
	}
	request.Mode, request.Name = "test", "DC01-TEST"
	if plan, _, _ := replFailoverPlan(request, folder, tests); plan.TimeSyncOff || strings.Contains(plan.Script(), "Disable-VMIntegrationService") {
		t.Fatal("a test VM had time synchronization turned off")
	}
}

func TestMoveSharedCopiesKeepTheirPlansRecoveryPoints(t *testing.T) {
	// Rule 371: copies this computer receives for a live server job keep the
	// plan's recovery points; other copies keep the receiver's own.
	plan := msTestPlan()
	plan.Points = &vmPointPolicy{Keep: 7, MaxHours: 48}
	other := msTestPlan()
	j := msNewJob("a1", "j1", "FS01", replStateIdle)
	j.Job.Spec.Disks = []replDiskMap{{Source: "0", Target: "FS01-disk0.vhdx"}, {Source: "1", Target: "FS01-Disk1.vhdx"}}
	k := msNewJob("a2", "j2", "APP01", replStateIdle)
	k.Job.Spec.Disks = []replDiskMap{{Source: "0", Target: "APP01-disk0.vhdx"}}
	groups := planGroupFile{Members: map[string]string{asKey(asKindJob, "a1", "j1"): "p1", asKey(asKindJob, "a2", "j2"): "p2"}}
	got := msCopyPoints(groups, []mbPlanView{{ID: "p1", Settings: plan}, {ID: "p2", Settings: other}}, []msJob{j, k})
	if len(got) != 2 || got["fs01-disk1.vhdx"].Keep != 7 || got["fs01-disk0.vhdx"].MaxHours != 48 {
		t.Fatalf("copy points %+v", got)
	}
	r := &vmReceiver{points: &vmPointOptions{Policy: vmPointPolicy{Keep: 2}}}
	r.SetCopyPoints(got)
	if r.pointOptions("FS01-disk0.vhdx").Policy.Keep != 7 || r.pointOptions("APP01-disk0.vhdx").Policy.Keep != 2 {
		t.Fatal("the receiver did not use each copy's own policy")
	}
	r.SetCopyPoints(nil)
	if r.pointOptions("FS01-disk0.vhdx").Policy.Keep != 2 {
		t.Fatal("a cleared policy was kept")
	}
}

func TestMoveSharedOldVMOnlyWhenOneMatchIsOff(t *testing.T) {
	// Rule 371: a cut-over live server job's old VM is changed only when
	// exactly one VMware VM carries the server's name and it is off.
	plan := msTestPlan()
	plan.DisconnectSource = true
	keep := msTestPlan()
	keep.KeepSourceName = true
	groups := planGroupFile{Members: map[string]string{asKey(asKindJob, "a1", "j1"): "p1", asKey(asKindJob, "a2", "j2"): "p2", asKey(asKindJob, "a3", "j3"): "p1"}}
	jobs := []msJob{msNewJob("a1", "j1", "APP01", replStateCutDone), msNewJob("a2", "j2", "WEB01", replStateCutDone), msNewJob("a3", "j3", "SQL01", replStateIdle)}
	work := msOldVMWork(groups, []mbPlanView{{ID: "p1", Name: "Wave 1", Settings: plan}, {ID: "p2", Settings: keep}}, jobs)
	if len(work) != 1 || work[0].Server != "APP01" || !work[0].Disconnect || !work[0].Rename {
		t.Fatalf("work %+v", work)
	}
	seen := lmPower{MACs: []string{"00-50-56-01-02-03"}, IPs: []string{"192.0.2.10"}}
	inv := &vmInventory{Server: "vc01.example.com", VMs: []vmMachine{{ID: "vm-1", Name: "APP01", PowerState: "poweredOff", NICs: []vmNIC{{MAC: "00:50:56:01:02:03"}}}, {ID: "vm-2", Name: "other", GuestHostName: "web01.example.com", PowerState: "poweredOn"}, {ID: "vm-3", Name: "tmpl", GuestHostName: "APP01", Template: true}}}
	if vm, why := msOldVMOf(inv, "APP01", seen); vm == nil || vm.ID != "vm-1" {
		t.Fatalf("APP01 confirmed by its MAC: %v %s", vm, why)
	}
	// An old clone with the server's name but other addresses is never picked.
	inv.VMs[0].NICs = []vmNIC{{MAC: "00:50:56:0a:0b:0c", IPAddresses: []string{"192.0.2.99"}}}
	if vm, why := msOldVMOf(inv, "APP01", seen); vm != nil || !strings.Contains(why, "none of its network addresses") {
		t.Fatalf("a clone was picked: %v %s", vm, why)
	}
	// Nothing to compare: left alone.
	inv.VMs[0].NICs = nil
	if vm, why := msOldVMOf(inv, "APP01", seen); vm != nil || !strings.Contains(why, "could not be compared") {
		t.Fatalf("an unconfirmed VM was picked: %v %s", vm, why)
	}
	inv.VMs[0].IPAddress = "192.0.2.10"
	if vm, _ := msOldVMOf(inv, "APP01", lmPower{}); vm != nil {
		t.Fatal("picked with no recorded addresses for the server")
	}
	if vm, why := msOldVMOf(inv, "APP01", seen); vm == nil {
		t.Fatalf("APP01 confirmed by its IP address: %s", why)
	}
	if vm, why := msOldVMOf(inv, "WEB01", seen); vm != nil || !strings.Contains(why, "not powered off") {
		t.Fatalf("a running VM was picked: %v %s", vm, why)
	}
	inv.VMs = append(inv.VMs, vmMachine{ID: "vm-4", Name: "APP01-old", GuestHostName: "app01.example.com", PowerState: "poweredOff"})
	if vm, why := msOldVMOf(inv, "APP01", seen); vm != nil || !strings.Contains(why, "2 VMware VMs") {
		t.Fatalf("an unclear match was picked: %v %s", vm, why)
	}
	if vm, why := msOldVMOf(inv, "FS01", seen); vm != nil || !strings.HasPrefix(why, "no VMware VM") {
		t.Fatalf("FS01: %v %s", vm, why)
	}
}
