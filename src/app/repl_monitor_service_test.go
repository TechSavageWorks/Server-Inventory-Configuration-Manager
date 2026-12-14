package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func rmFixture(now time.Time) (replJobView, rmServiceChange, rmServiceRecord) {
	pin := vmNormalizeThumbprint(strings.Repeat("A", 64))
	dst := vmNormalizeThumbprint(strings.Repeat("B", 64))
	v := replJobView{Spec: replJobSpec{ID: "job", Name: "App", Receiver: replReceiverLink{Thumbprint: dst, Address: "localhost:40001"}, Disks: []replDiskMap{{Source: "disk1", Target: "App.vhdx"}}},
		RecoveryTracking: true, MonitorVersion: rmProtocol, Status: replJobStatus{State: replStateIdle, InitialCopyAt: now}}
	c := rmServiceChange{Action: "enable", Source: pin, Target: dst, Agent: "a", Job: "job", Enable: true, Revision: rmSourceRevision(v.Spec), PlanRevision: rmPlanRevision(v, nil), Settings: rmSettings{Agent: "a", Job: "job", Mode: rmModeAlert, Beat: 10, Missed: 2}}
	r, err := rmPrepareChange(rmServiceRecord{}, c, v, nil, now)
	if err != nil {
		panic(err)
	}
	r.Pending = false
	r.Status = rmStatus{Agent: c.Agent, Job: c.Job, State: rmWatching, LastBeat: now, LastCheck: now}
	return v, c, r
}

func TestBackgroundMonitorRestartWitnessAndOneAlert(t *testing.T) {
	at := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
	_, _, r := rmFixture(at)
	dir := t.TempDir()
	var events []rmNotice
	notify := func(_ rmServiceRecord, n rmNotice) { events = append(events, n) }
	j := openRMJournal(dir, notify)
	save := func(r rmServiceRecord) rmServiceRecord {
		t.Helper()
		if err := j.commit(r); err != nil {
			t.Fatal(err)
		}
		return j.get(r.Owner.Source, r.Owner.Job)
	}
	r = save(r)
	if r.due(at.Add(9*time.Second)) || !r.due(at.Add(10*time.Second)) {
		t.Fatal("wrong check interval")
	}
	r = save(r.observe(rmBeat{HostUp: true}, nil, "", at.Add(10*time.Second)))
	if r.Status.State != rmAgentOnly || r.Status.Missed != 0 {
		t.Fatal("agent only", r.Status)
	}
	r = save(r.observe(rmBeat{Checked: true}, nil, "", at.Add(20*time.Second)))
	if r.Status.State != rmCutOff || r.Status.Missed != 0 {
		t.Fatal("isolated", r.Status)
	}
	missing := rmBeat{Checked: true, Reached: true}
	r = save(r.observe(missing, nil, "", at.Add(30*time.Second)))
	if r.Status.Missed != 1 || r.Outage {
		t.Fatal("first miss", r.Status)
	}
	j = openRMJournal(dir, notify)
	if j.loadError != nil {
		t.Fatal(j.loadError)
	}
	r = j.get(r.Owner.Source, r.Owner.Job)
	if r.Status.Missed != 1 || !r.Status.LastBeat.Equal(at) {
		t.Fatal("restart reset heartbeat", r.Status)
	}
	r = save(r.observe(missing, nil, "", at.Add(40*time.Second)))
	if r.Status.State != rmDown || r.Status.Auto || !r.Outage {
		t.Fatal("threshold", r.Status)
	}
	stale := r
	for i, beat := range []rmBeat{missing, {Checked: true}, missing, {HostUp: true}, missing, missing, {Answered: true}} {
		j = openRMJournal(dir, notify)
		r = save(j.get(r.Owner.Source, r.Owner.Job).observe(beat, nil, "", at.Add(time.Duration(50+i*10)*time.Second)))
	}
	if r.Outage || r.Status.State != rmWatching || r.Status.Missed != 0 {
		t.Fatal("did not recover", r)
	}
	if err := j.commit(stale); !errors.Is(err, errRMChanged) {
		t.Fatal("replayed old decision", err)
	}
	counts := map[string]int{}
	ids := map[string]bool{}
	for _, n := range events {
		if ids[n.ID] || n.ID == "" {
			t.Fatal("duplicate notice", n)
		}
		ids[n.ID] = true
		counts[n.Kind]++
	}
	if counts["unreachable"] != 1 || counts["restored"] != 1 {
		t.Fatal(counts, events)
	}
}

func TestBackgroundMonitorPlanOwnershipAndCAS(t *testing.T) {
	now := time.Now().UTC()
	v, c, r := rmFixture(now)
	for _, mode := range []string{rmModeAuto, rmModeOneClick, rmModeOff, ""} {
		other := c
		other.Settings.Mode = mode
		if _, err := rmPrepareChange(rmServiceRecord{}, other, v, nil, now); err == nil {
			t.Fatal("accepted unsafe policy", mode)
		}
	}
	for _, change := range []func(*replJobView){
		func(x *replJobView) { x.MonitorVersion = 0 },
		func(x *replJobView) { x.Status.Native = &nativePlan{} },
		func(x *replJobView) { x.Status.State = replStateHeld },
		func(x *replJobView) { x.Status.Rehearsing = true },
		func(x *replJobView) { x.Spec.CutoverAt = &now },
		func(x *replJobView) { x.Spec.StopServices = []string{"Other"} },
		func(x *replJobView) { x.Spec.Receiver.Thumbprint = c.Source },
	} {
		other := v
		change(&other)
		if _, err := rmPrepareChange(rmServiceRecord{}, c, other, nil, now); err == nil {
			t.Fatal("accepted stale or reserved job", other)
		}
	}
	j := openRMJournal(t.TempDir(), nil)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- j.commit(r) }()
	}
	wg.Wait()
	e1, e2 := <-results, <-results
	if (e1 == nil) == (e2 == nil) {
		t.Fatal("two consoles claimed the same generation", e1, e2)
	}
	winner := j.get(c.Source, c.Job)
	if _, err := rmPrepareChange(winner, c, v, nil, now); err == nil {
		t.Fatal("stale change won")
	}
	v.Status.Monitor = &winner.Owner
	c.Expected = winner.Owner.ID
	c.Action, c.Enable = "stop", false
	stop, err := rmPrepareChange(winner, c, v, nil, now)
	if err != nil || !stop.Pending || stop.Owner.Active || stop.Owner.Generation != 2 {
		t.Fatal("stop", err, stop)
	}
	if err := j.commit(stop); err != nil {
		t.Fatal(err)
	}
	if err := j.commit(winner.observe(rmBeat{}, nil, "", now)); !errors.Is(err, errRMChanged) {
		t.Fatal("late check after stop", err)
	}
	if st, action := rmStep(rmStatus{}, rmDefaults("a", "job"), v, rmBeat{}, now); action != rmDoNothing || st.Missed != 0 {
		t.Fatal("console also checked a delegated job")
	}
	// A release on one receiver cannot prevent monitoring on the next.
	v.Status.Monitor = &stop.Owner
	c.Expected, c.Enable, c.Action, c.Target = stop.Owner.ID, true, "enable", vmNormalizeThumbprint(strings.Repeat("C", 64))
	v.Spec.Receiver.Thumbprint = c.Target
	c.Revision, c.PlanRevision = rmSourceRevision(v.Spec), rmPlanRevision(v, nil)
	moved, err := rmPrepareChange(rmServiceRecord{}, c, v, nil, now)
	if err != nil || moved.Owner.Generation != 3 {
		t.Fatal("receiver change after explicit release", moved, err)
	}
}

func TestBackgroundMonitorAgeAndCorruptHistory(t *testing.T) {
	now := time.Now().UTC()
	_, _, r := rmFixture(now)
	recovery := replRecovery{CopyAt: now.Add(-time.Minute), ObservedAt: now, LimitMinutes: 1, AgeSeconds: 60, VerifiedAgeSeconds: -1}
	r = r.observe(rmBeat{Answered: true}, &recovery, "", now)
	r = r.observe(rmBeat{}, nil, "", now.Add(10*time.Second))
	if !r.Overdue || r.Recovery.AgeSeconds != 70 || !r.Recovery.Stale || len(r.History) != 1 || r.History[0].Kind != "overdue" {
		t.Fatal("offline age", r)
	}
	r = r.observe(rmBeat{}, nil, "Changed plan", now.Add(20*time.Second))
	if r.Status.State != rmMonitorHold || r.Status.Missed != 0 || r.History[1].Kind != "review" {
		t.Fatal(r)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "service-monitors.json")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	j := openRMJournal(dir, nil)
	if j.loadError == nil || j.commit(r) == nil {
		t.Fatal("corrupt data silently overwritten")
	}
	if data, _ := os.ReadFile(path); string(data) != "{" {
		t.Fatal("lost corrupt data")
	}
	dir = t.TempDir()
	j = openRMJournal(dir, func(rmServiceRecord, rmNotice) { t.Error("emitted before saving") })
	if err := os.Mkdir(j.path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := j.commit(r); err == nil {
		t.Fatal("failed write committed")
	}
	if rows, problem := j.snapshot(); len(rows) != 0 || problem == "" {
		t.Fatal("failed write published", rows, problem)
	}
}

func TestFailoverDecisionNeedsExplicitReview(t *testing.T) {
	now := time.Now().UTC()
	v, _, _ := rmFixture(now)
	path := filepath.Join(t.TempDir(), "monitor.json")
	store := newRMStore(path)
	policy := rmDefaults("a", "job")
	policy.Mode = rmModeAuto
	if err := store.SetSettings(policy, now); err != nil {
		t.Fatal(err)
	}
	st := rmStatus{State: rmDown, Agent: "a", Job: "job"}
	if !store.acceptBeat(store.Settings("a", "job"), rmStatus{}, st) {
		t.Fatal("missed threshold")
	}
	policy = store.Settings("a", "job")
	prompt := rmConfirmation{Kind: rmKindHyperV, Observed: now.Add(-time.Minute)}
	token := rmConfirmKey(st, policy, v, prompt)
	reconnected := prompt
	reconnected.Observed = now
	if err := store.beginConfirmed(policy, v, reconnected, "", token); err == nil {
		t.Fatal("accepted a confirmation after the source answered again")
	}
	newPlan := prompt
	newPlan.Plan = "different"
	if err := store.beginConfirmed(policy, v, newPlan, "", token); err == nil {
		t.Fatal("accepted a confirmation for a different target plan")
	}
	changed := v
	changed.Status.RoundSeq++
	if err := store.beginConfirmed(policy, changed, prompt, "", token); err == nil {
		t.Fatal("accepted a changed copy")
	}
	if err := store.beginConfirmed(policy, v, prompt, "", token); err != nil {
		t.Fatal(err)
	}
	if store.acceptBeat(policy, st, rmStatus{State: rmWatching}) || store.beginConfirmed(policy, v, prompt, "", token) == nil {
		t.Fatal("duplicate decision")
	}
	restarted := newRMStore(path)
	saved := restarted.Status("a", "job")
	if saved.Decision == "" || !saved.ReviewRoles || saved.State != rmFailFailed {
		t.Fatal("lost decision", saved)
	}
	if restarted.beginConfirmed(policy, v, prompt, "", token) == nil {
		t.Fatal("replayed after restart")
	}
	if got, act := rmStep(saved, policy, v, rmBeat{Answered: true}, now); got != saved || act != rmDoNothing {
		t.Fatal("reconnect ignored interrupted failover")
	}
}
