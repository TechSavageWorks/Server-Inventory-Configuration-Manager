package main

import (
	"path/filepath"
	"testing"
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
