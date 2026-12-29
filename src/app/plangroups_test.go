package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestPlanGroupsGroupJobsAndMigrationPlans(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan-groups.json")
	store := newPlanGroupStore(path)
	if _, err := store.Create("  ", nil); err == nil {
		t.Fatal("an empty name was accepted")
	}
	if _, err := store.Create("wave 1", []string{"Wave 1"}); err == nil {
		t.Fatal("a name a migration plan uses was accepted")
	}
	g, err := store.Create("Print servers", []string{"Wave 1"})
	if err != nil {
		t.Fatal(err)
	}
	jobKey := asKey(asKindJob, "a1", "j1")
	planVMKey := asKey(asKindPlan, "p1", "vm1")
	if n, err := store.Assign([]string{jobKey, planVMKey}, g.ID); err != nil || n != 1 {
		t.Fatalf("assign: %d %v (a plan VM must not be reassigned)", n, err)
	}
	// Reloaded from disk.
	store = newPlanGroupStore(path)
	snap := store.Snapshot()
	if snap.Members[jobKey] != g.ID || len(snap.Groups) != 1 {
		t.Fatalf("not saved: %+v", snap)
	}
	rows := []asRow{
		{Key: jobKey, Kind: asKindJob, Name: "PRINT01", State: asInSync},
		{Key: asKey(asKindJob, "a1", "j2"), Kind: asKindJob, Name: "FILE01", State: asSeeding},
		{Key: planVMKey, Kind: asKindPlan, Plan: "p1", Name: "APP01", State: asFailed},
		{Key: asKey(asKindPlan, "p1", "vm2"), Kind: asKindPlan, Plan: "p1", Name: "APP02", State: asCutOver},
	}
	groups := asApplyGroups(rows, []mbPlanView{{ID: "p1", Name: "Wave 1"}}, snap)
	if len(groups) != 2 || groups[0].ID != "p1" || groups[1].ID != g.ID {
		t.Fatalf("groups: %+v", groups)
	}
	if groups[0].Count != 2 || groups[0].Done != 1 || groups[0].Worst != asFailed {
		t.Fatalf("migration plan counts: %+v", groups[0])
	}
	if groups[0].WorstText != "" {
		t.Fatalf("a real failure is called %q", groups[0].WorstText)
	}
	rows[2].Reason = "The cutover did not start and nothing was changed: the VM now has 2 virtual hard disks, not the 1 read earlier."
	if again := asApplyGroups(rows, []mbPlanView{{ID: "p1", Name: "Wave 1"}}, snap); again[0].WorstText != "Cutover did not start" {
		t.Fatalf("a refused cutover: %+v", again[0])
	}
	rows[2].Reason, rows[2].StateText = "the guest could not be shut down, so nothing was cut over", asCutoverStopped
	if again := asApplyGroups(rows, []mbPlanView{{ID: "p1", Name: "Wave 1"}}, snap); again[0].WorstText != "Cutover stopped" {
		t.Fatalf("a stopped cutover: %+v", again[0])
	}
	if groups[1].Count != 1 || groups[1].Kind != asGroupReplication || rows[0].GroupName != "Print servers" {
		t.Fatalf("replication plan: %+v %+v", groups[1], rows[0])
	}
	if rows[1].Group != "" {
		t.Fatal("a job in no plan was grouped")
	}
	// A deleted migration plan takes its jobs out; deleting a replication
	// plan keeps the jobs and only forgets the membership.
	store.Assign([]string{rows[1].Key}, "p1")
	store.ForgetPlan("p1")
	if _, ok := store.Snapshot().Members[rows[1].Key]; ok {
		t.Fatal("ForgetPlan kept the job")
	}
	if _, err := store.Delete(g.ID); err != nil {
		t.Fatal(err)
	}
	if s := store.Snapshot(); len(s.Groups) != 0 || len(s.Members) != 0 {
		t.Fatalf("delete left: %+v", s)
	}
}

func TestPlanGroupsAcceptAgentsMovesTasksAndPromoteAgent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan-groups.json")
	store := newPlanGroupStore(path)
	g, err := store.Create("Branch cutover", []string{"Wave 1"})
	if err != nil {
		t.Fatal(err)
	}
	agentKey := asKey(asKindAgent, "a9")
	moveKey := asKey(asKindMove, "vm-9")
	taskKey := asKey(asKindTask, "shares")
	vmKey := asKey(asKindVM, "vm-10")
	planVMKey := asKey(asKindPlan, "p1", "vm-1")
	if n, err := store.Assign([]string{agentKey, moveKey, taskKey, vmKey, planVMKey, "badkey", "plan:"}, g.ID); err != nil || n != 4 {
		t.Fatalf("assign non-plan keys: %d %v", n, err)
	}
	rows := []asRow{
		{Key: agentKey, Kind: asKindAgent, Agent: "a9", Name: "APP09", State: asAgent},
		{Key: moveKey, Kind: asKindMove, VM: "vm-9", Name: "WEB09", State: asInSync},
		{Key: taskKey, Kind: asKindTask, Name: "FS01", State: asRunning},
		{Key: vmKey, Kind: asKindVM, VM: "vm-10", Name: "DB10", State: asNotConfigured},
		{Key: planVMKey, Kind: asKindPlan, Plan: "p1", Name: "APP01", State: asInSync},
	}
	groups := asApplyGroups(rows, []mbPlanView{{ID: "p1", Name: "Wave 1"}}, store.Snapshot())
	if groups[1].Count != 4 || groups[1].Worst != asRunning {
		t.Fatalf("replication group counts/worst: %+v", groups[1])
	}
	for i := 0; i < 4; i++ {
		if rows[i].Group != g.ID || rows[i].GroupName != "Branch cutover" {
			t.Fatalf("row %d not grouped: %+v", i, rows[i])
		}
	}
	if rows[4].Group != "p1" {
		t.Fatalf("migration plan VM changed group: %+v", rows[4])
	}
	// Before PromoteAgent runs, a job on agent a9 inherits agent:a9's plan.
	jobRow := []asRow{{Key: asKey(asKindJob, "a9", "j9"), Kind: asKindJob, Agent: "a9", Job: "j9", Name: "APP09", State: asSeeding}}
	groups = asApplyGroups(jobRow, nil, store.Snapshot())
	if jobRow[0].Group != g.ID || groups[0].Count != 1 {
		t.Fatalf("job did not inherit agent membership: %+v %+v", jobRow[0], groups[0])
	}
	// PromoteAgent transfers agent:a9 -> job:a9|j9 and lets that job leave later.
	store.PromoteAgent("a9", []string{"j9"})
	snap := store.Snapshot()
	if snap.Members[agentKey] != "" || snap.Members[jobRow[0].Key] != g.ID {
		t.Fatalf("PromoteAgent state: %+v", snap.Members)
	}
	if n, err := store.Assign([]string{jobRow[0].Key}, ""); err != nil || n != 1 {
		t.Fatalf("unassign promoted job: %d %v", n, err)
	}
	asApplyGroups(jobRow, nil, store.Snapshot())
	if jobRow[0].Group != "" {
		t.Fatalf("unassigned job kept group: %+v", jobRow[0])
	}
}

func TestPlanGroupsTaskStubsAndFallbacks(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	store := newPlanGroupStore(filepath.Join(t.TempDir(), "plan-groups.json"))
	g, err := store.Create("Branch cutover", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Assign([]string{"task:shares", "task:sql", "task:dc"}, g.ID); err != nil {
		t.Fatal(err)
	}
	// When no live task rows exist yet, asBuild adds ready stubs under the plan.
	rows, summary := asBuild(asInput{Now: now, Groups: store.Snapshot()})
	if len(rows) != 3 || len(summary.Plans) != 1 || summary.Plans[0].Count != 3 {
		t.Fatalf("expected 3 planned task stubs, got rows=%+v plans=%+v", rows, summary.Plans)
	}
	// Once a real task:sql:q1 row exists, it inherits task:sql and drops the stub.
	rows2, summary2 := asBuild(asInput{
		Now:    now,
		Groups: store.Snapshot(),
		Tasks: []asRow{
			{Key: "task:sql:q1", Kind: asKindTask, Method: "Move SQL databases", Name: "Finance SQL", State: asInSync, StateText: "In sync"},
		},
	})
	if len(rows2) != 3 || summary2.Plans[0].Count != 3 {
		t.Fatalf("expected 3 rows (shares stub, dc stub, real sql), got rows=%+v plans=%+v", rows2, summary2.Plans)
	}
	foundReal := false
	for _, r := range rows2 {
		if r.Key == "task:sql" {
			t.Fatalf("task:sql stub remained alongside real task:sql:q1: %+v", rows2)
		}
		if r.Key == "task:sql:q1" && r.Group == g.ID {
			foundReal = true
		}
	}
	if !foundReal {
		t.Fatalf("real task:sql:q1 did not inherit task:sql plan: %+v", rows2)
	}
}
