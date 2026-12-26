package screens

import (
	"encoding/json"
	"testing"
	"time"
)

func TestPlanWorkAndHint(t *testing.T) {
	var pm PlansMore
	_ = json.Unmarshal([]byte(`{"plans":[{"id":"p1","paused":false,"vms":[
 {"id":"v1","name":"APP01","state":"ready","seeded":true,"verify":{"running":true,"percent":40,"bytes":4294967296,"totalBytes":10737418240,"bytesPerSecond":104857600,"secondsLeft":60}},
 {"id":"v2","name":"APP02","state":"ready","seeded":true,"testedAt":"0001-01-01T00:00:00Z","cutoverAt":"0001-01-01T00:00:00Z"},
 {"id":"v3","name":"SQL01","state":"done","roles":["sql"]},
 {"id":"v4","name":"APP04","state":"failed","error":"The cutover stopped: the host did not answer."}]}],
 "replicaChecks":{"active":null}}`), &pm)
	after := &AfterCutover{}
	_ = json.Unmarshal([]byte(`{"fixups":[{"vm":"SQL01","state":"done"}],"roleChecks":[{"vm":"sql01","state":"running","roles":["sql"]}]}`), after)
	p := &pm.Plans[0]
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	w := RowWork(p.VMs[0], p, &pm, after)
	if w == nil || w.Short != "Verifying" || !w.Verify || w.Pct != 40 {
		t.Fatal(w)
	}
	if h, tone, _ := PlanRowHint(p.VMs[0], p, after, now); h != "Verifying" || tone != "" {
		t.Fatal(h, tone)
	}
	if h, _, next := PlanRowHint(p.VMs[1], p, after, now); h != "Test, then cut over" || next != "Next: test it, then cut over." {
		t.Fatal(h, next)
	}
	if w := RowWork(p.VMs[2], p, &pm, after); w == nil || w.Short != "Checking roles" || w.Text != "Checking that SQL Server came up" {
		t.Fatal(w)
	}
	if h, tone, _ := PlanRowHint(p.VMs[3], p, after, now); h != "Cutover failed" || tone != "bad" {
		t.Fatal(h, tone)
	}
	// The Now cell shows the plan VM's own work.
	j := NewJobs(&fakeAPI{})
	j.plansMore, j.after = &pm, after
	r := j.withPlan(JobRow{Kind: "plan", Plan: "p1", VM: "v1", State: "insync", Percent: -1})
	if n := Now(r); !n.Stack || n.Top != "Verifying" || n.Sub != "40% · 100 MB/s · about 1 min left" {
		t.Fatalf("%+v", n)
	}
}

func TestRoleCheckRowProgress(t *testing.T) {
	var pm PlansMore
	_ = json.Unmarshal([]byte(`{"plans":[{"id":"p1","vms":[{"id":"v3","name":"SQL01","state":"done","roles":["sql"]}]}]}`), &pm)
	after := &AfterCutover{}
	_ = json.Unmarshal([]byte(`{"roleChecks":[{"vm":"SQL01","roles":["sql"],"state":"running","tries":2,"maxTries":30,"message":"Checking SQL Server."}]}`), after)
	j := NewJobs(&fakeAPI{})
	j.plansMore, j.after = &pm, after
	r := j.withPlan(JobRow{Kind: "plan", Plan: "p1", VM: "v3", State: "cutover", Percent: -1})
	if n := Now(r); !n.Stack || n.Top != "Checking SQL Server again" || n.Sub != "Try 2 of 30" || !n.Busy {
		t.Fatalf("%+v", n)
	}
}

func TestRolledBackHintNamesFailedChecks(t *testing.T) {
	var pm PlansMore
	if err := json.Unmarshal([]byte(`{"plans":[{"id":"p1","vms":[
 {"id":"v1","name":"APP01","state":"ready","seeded":true,"rolledBack":{"at":"2026-12-20T10:00:00Z","sourceCheck":{"running":false,"blocks":["The old server does not answer."]}}}]}]}`), &pm); err != nil {
		t.Fatal(err)
	}
	p := &pm.Plans[0]
	h, tone, _ := PlanRowHint(p.VMs[0], p, &AfterCutover{}, time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC))
	if h != "Rolled back, old server checks failed" || tone != "bad" {
		t.Fatal(h, tone)
	}
}
