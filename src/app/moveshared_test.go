package main

import (
	"reflect"
	"testing"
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
	pushes := msPlan(groups, plans, jobs, nil)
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
