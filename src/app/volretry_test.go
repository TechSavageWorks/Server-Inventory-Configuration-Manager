package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"syscall"
	"testing"
	"time"
)

func TestAFailedConnectionIsTriedAgainWithAShortCappedWait(t *testing.T) {
	now := time.Now().UTC()
	cut := fmt.Errorf("could not connect to OLDSRV: %w", syscall.Errno(53))
	for _, every := range []int{0, 15, 1440} {
		for _, resume := range []bool{false, true} {
			last := now.Add(-time.Hour)
			plan := &vsPlan{Agent: "a", Job: "j", Every: every, Pairs: []vsPair{{Letter: "D", Dest: `X:\`, FileSystem: "NTFS", State: "failed", Resume: resume, LastPass: last, LastOK: last}}}
			due := func(at time.Time) bool {
				p := plan.Pairs[0]
				return vsDue(p, plan.Every, at) || vsFailedRetryDue(plan, p, at)
			}
			if !due(now) {
				t.Fatal("a drive that an older version left failed never started again")
			}
			at := now
			for i, want := range []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 5 * time.Minute, 5 * time.Minute} {
				vsConnectFailed(&plan.Pairs[0], cut, at)
				// As it is read again after a restart of the service.
				data, _ := json.Marshal(plan)
				plan = &vsPlan{}
				if err := json.Unmarshal(data, plan); err != nil {
					t.Fatal(err)
				}
				if due(at.Add(want-time.Second)) || !due(at.Add(want)) {
					t.Fatalf("try %d, every %d, resume %v: not due after exactly %s", i+1, every, resume, want)
				}
				at = at.Add(want)
			}
		}
	}
}

func TestARefusedAccountIsNotTriedOften(t *testing.T) {
	now := time.Now().UTC()
	for err, want := range map[error]time.Duration{
		errors.New("the account or password was refused by OLDSRV"):                      vsRefusedWait,
		fmt.Errorf("could not connect: %w", syscall.Errno(1909)):                         vsRefusedWait,
		errors.New("this computer is already connected to OLDSRV under another account"): vsRetryEvery,
		fmt.Errorf("could not connect: %w", syscall.Errno(87)):                           vsRetryEvery,
		fmt.Errorf("could not connect: %w", syscall.Errno(64)):                           time.Minute,
	} {
		q := vsPair{State: "failed", Dest: `X:\`}
		vsConnectFailed(&q, err, now)
		if got := q.RetryAt.Sub(now); got != want {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
	plan := &vsPlan{Source: "OLDSRV", User: "admin", Agent: "a", Job: "j", Pairs: []vsPair{{Letter: "D", Dest: `X:\`, State: "failed", RetryAt: now.Add(vsRefusedWait)}}}
	vsKeepPlanPassword(plan, nil, nil, "typed", now)
	if !vsFailedRetryDue(plan, plan.Pairs[0], now) {
		t.Error("a typed password waited")
	}
}

func TestAFailedDriveIsNotTriedWhenItMustNotCopy(t *testing.T) {
	now := time.Now().UTC()
	for name, change := range map[string]func(*vsPlan, *vsPair){
		"paused":             func(p *vsPlan, _ *vsPair) { p.Paused = true },
		"job not confirmed":  func(p *vsPlan, _ *vsPair) { p.JobUnavailable = true },
		"no job":             func(p *vsPlan, _ *vsPair) { p.Job = "" },
		"automatic is off":   func(p *vsPlan, _ *vsPair) { p.WatchOff, p.Every = true, 0 },
		"a last copy":        func(_ *vsPlan, q *vsPair) { q.LastFinal = true },
		"a last copy kept":   func(_ *vsPlan, q *vsPair) { q.FinalOK = true },
		"almost full":        func(_ *vsPlan, q *vsPair) { q.Full = true },
		"no target":          func(_ *vsPlan, q *vsPair) { q.Dest = "" },
		"copying now":        func(_ *vsPlan, q *vsPair) { q.State = "running" },
		"copied":             func(_ *vsPlan, q *vsPair) { q.State = "done" },
		"an old copy writes": func(_ *vsPlan, q *vsPair) { q.Rate, q.SampledAt = 4<<20, now },
	} {
		plan, q := &vsPlan{Agent: "a", Job: "j", Every: 15}, vsPair{Letter: "D", Dest: `X:\`, State: "failed"}
		if !vsFailedRetryDue(plan, q, now) {
			t.Fatal("the fixture must be due")
		}
		change(plan, &q)
		if vsFailedRetryDue(plan, q, now) {
			t.Error(name)
		}
	}
}
