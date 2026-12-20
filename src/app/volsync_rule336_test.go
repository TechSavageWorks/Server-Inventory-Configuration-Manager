package main

import (
	"strings"
	"testing"
	"time"
)

// Rule 336: the 3.6.21 cutover rehearsal. A data drive of a saved job on a
// paired Target Service never started its first copy with Full check every
// off, and Sync now on the admin console copied into a plan the console had
// kept from an earlier drive read instead of the job's.

type vsFirstPassCase struct {
	name   string
	change func(p *vsPlan, q *vsPair, now time.Time)
}

func TestVSFirstPassDueOnlyForAJobsUncopiedDrive(t *testing.T) {
	now := time.Now().UTC()
	plan := &vsPlan{Agent: "a", Job: "j", Every: 0}
	fresh := vsPair{Letter: "D", Dest: `C:\ProgramData\x\Volumes\D\`}
	if !vsFirstPassDue(plan, fresh, now) {
		t.Fatal("a saved job's never-copied drive must be due with Full check every off")
	}
	if vsDue(fresh, plan.Every, now) {
		t.Fatal("control: vsDue alone never starts it (the field failure)")
	}
	cases := []vsFirstPassCase{
		{
			name:   "no job (a plan left by reading drives)",
			change: func(p *vsPlan, q *vsPair, now time.Time) { p.Job = "" },
		},
		{
			name:   "paused",
			change: func(p *vsPlan, q *vsPair, now time.Time) { p.Paused = true },
		},
		{
			name:   "job unavailable",
			change: func(p *vsPlan, q *vsPair, now time.Time) { p.JobUnavailable = true },
		},
		{
			name:   "no destination",
			change: func(p *vsPlan, q *vsPair, now time.Time) { q.Dest = "" },
		},
		{
			name: "already copied once",
			change: func(p *vsPlan, q *vsPair, now time.Time) {
				q.LastPass, q.State = now.Add(-time.Hour), "done"
			},
		},
		{
			name:   "running",
			change: func(p *vsPlan, q *vsPair, now time.Time) { q.State = "running" },
		},
		{
			name:   "final copy made",
			change: func(p *vsPlan, q *vsPair, now time.Time) { q.FinalOK = true },
		},
		{
			name: "a copy from before a restart still fills it",
			change: func(p *vsPlan, q *vsPair, now time.Time) {
				q.Rate, q.SampledAt = 2<<20, now.Add(-30*time.Second)
			},
		},
	}
	for _, c := range cases {
		p, q := *plan, fresh
		c.change(&p, &q, now)
		if vsFirstPassDue(&p, q, now) {
			t.Errorf("%s: must not start a first pass", c.name)
		}
	}
	if vsFirstPassDue(nil, fresh, now) {
		t.Error("no plan: nothing is due")
	}
}

type vsSyncMismatchCase struct {
	name string
	plan *vsPlan
}

func TestVSSyncJobMismatchRefusesAnotherPlan(t *testing.T) {
	job := &vsPlan{Agent: "a", Job: "j"}
	if m := vsSyncJobMismatch(job, "a", "j"); m != nil {
		t.Fatalf("the job's own plan must be copied: %v", m.Say)
	}
	if m := vsSyncJobMismatch(job, "", "j"); m != nil {
		t.Fatal("a request without the agent still matches on the job")
	}
	if m := vsSyncJobMismatch(&vsPlan{Agent: "a"}, "a", ""); m != nil {
		t.Fatal("a request naming no job (this computer's own page) is not refused here")
	}
	cases := []vsSyncMismatchCase{
		{name: "no plan"},
		{name: "plan left by a drive read", plan: &vsPlan{Agent: "a"}},
		{name: "plan of another job", plan: &vsPlan{Agent: "a", Job: "other"}},
		{name: "same job id, another agent", plan: &vsPlan{Agent: "b", Job: "j"}},
	}
	for _, c := range cases {
		m := vsSyncJobMismatch(c.plan, "a", "j")
		if m == nil || m.Say == "" || m.Do == "" {
			t.Errorf("%s: must be refused with what happened and what to do", c.name)
		}
	}
}

func TestVSServiceReadNeedsAccountSaysWhatToChoose(t *testing.T) {
	m := vsServiceReadNeedsAccount("SRV1")
	if m == nil || !strings.Contains(m.Say, "Local System") || !strings.Contains(m.Do, "A different account") || !strings.Contains(m.Do, "SRV1") {
		t.Fatalf("the refusal must name Local System and the account choice: %+v", m)
	}
}