package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// lcOffFake is a cutover whose shutdown step asks the old server once and
// then waits through the runner's rule 305 wait, on a fake clock.
type lcOffFake struct {
	lcFake
	r      *lcRunner
	clock  *time.Time
	probe  func() string
	power  lcOffPower
	agent  string
	stages []lcStage
	notes  string
	// restarted: the agent says that Windows started again.
	restarted bool
}

func (f *lcOffFake) Shutdown() error {
	f.calls = append(f.calls, "shutdown")
	if !f.r.ShutdownAccepted() {
		f.calls = append(f.calls, "send")
		f.r.AcceptShutdownAt(*f.clock)
	}
	now := func() time.Time { return *f.clock }
	sleep := func(d time.Duration) { *f.clock = f.clock.Add(d) }
	agent := func(string) string { return f.agent }
	note, err := f.r.offWait(lcOffWatch{Probe: f.probe, Agent: agent, Restarted: func(string) (bool, bool) { return f.restarted, f.restarted }, Stage: func(s lcStage) { f.stages = append(f.stages, s) }, Sleep: sleep, Now: now}, func() lcOffPower { return f.power })
	if err == nil {
		f.notes = note
	}
	return err
}

func (f *lcOffFake) Note(step string) string {
	if step == "shutdown" {
		return f.notes
	}
	return ""
}

func lcAlways(what string) func() string { return func() string { return what } }

// Field case (PCRODBROCNEW, 2026-12-16): a domain controller sat on
// "Shutting down" past the 20-minute wait and the step failed. Now the
// window's end is a pause that says what still answers and since when, it
// survives an application restart, and Keep waiting carries on at the
// shutdown step without redoing steps 1 and 2 or asking again.
func TestShutdownWaitTimesOutIntoAPauseThatSurvivesRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "livecut.json")
	plan := lcTestPlan()
	clock := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	var r lcRunner
	r.Attach(file, clock)
	if err := r.Begin("a1", "j1", plan, clock); err != nil {
		t.Fatal(err)
	}
	f := &lcOffFake{r: &r, clock: &clock, probe: lcAlways("file sharing on 192.0.2.10, the agent on 192.0.2.10"), agent: "shutting down (its shutdown was requested)",
		power: lcOffPower{Quiet: true, Services: []string{"NTDS", "DNS"}, Ways: []lcPowerWay{{ID: "redfish", Label: "Turn it off through its controller 192.0.2.20", Address: "192.0.2.20", NeedsSignIn: true}}}}
	r.Run(f, func(string) {}, func() time.Time { return clock })
	if got := strings.Join(f.calls, ","); got != "cutover,drives,shutdown,send" {
		t.Fatalf("ran %s", got)
	}
	v := r.View()
	if v.Done || v.Running || v.Paused == nil || v.Paused.Part != lcPartOffWait || v.Paused.Step != "shutdown" || v.Steps[2].State != cfStateNeedsYou {
		t.Fatalf("not paused at the shutdown wait: %+v", v.Paused)
	}
	info := v.Paused.OffWait
	if info == nil || info.Windows != 1 || info.WaitedSec < int64(lcOffWait.Seconds()) || info.Answering == "" || info.AnsweringSince.IsZero() || !info.Quiet || len(info.Ways) != 1 {
		t.Fatalf("wait info %+v", info)
	}
	fd := v.Paused.Findings[0]
	if fd.Severity != cfBlocking || fd.Title != "The old server is still shutting down" || !strings.Contains(fd.Evidence, "Answering on every check since") || !strings.Contains(fd.Evidence, "Its agent says: shutting down") || !strings.Contains(fd.Evidence, "Asked to shut down at") {
		t.Fatalf("finding %+v", fd)
	}
	if !strings.Contains(v.Error, "Keep waiting") || strings.Contains(v.Error, "Cut over again") {
		t.Fatalf("summary %q", v.Error)
	}
	// The running wait showed what answers, the agent and the time asked.
	last := f.stages[len(f.stages)-1]
	if !strings.Contains(last.Detail, "Its agent says: shutting down") || !strings.Contains(last.Detail, "Asked to shut down") || len(last.Items) != 4 || last.Items[0].State != "running" || last.Items[3].State != "done" {
		t.Fatalf("stage %+v", last)
	}

	// The application restarts: the pause is still there and holds the agent.
	var again lcRunner
	again.Attach(file, clock)
	if p := again.Paused("a1", "j1"); p == nil || p.OffWait == nil || !again.ShutdownAccepted() || again.OffAskedAt().IsZero() {
		t.Fatalf("the pause or the accepted shutdown was lost: %+v", p)
	}
	if held, agent := again.Held(); !held || agent != "a1" {
		t.Fatal("a paused shutdown must keep the old server's agent from updating")
	}
	// Keep waiting: another window; it still answers, so it pauses again
	// with the earlier evidence carried on.
	again.SetOffNext(lcOffNext{Mode: "wait", By: "EXAMPLE\\james"})
	if err := again.Begin("a1", "j1", plan, clock); err != nil {
		t.Fatal(err)
	}
	f2 := &lcOffFake{r: &again, clock: &clock, probe: lcAlways("the agent on 192.0.2.10")}
	again.Run(f2, func(string) {}, func() time.Time { return clock })
	if got := strings.Join(f2.calls, ","); got != "shutdown" {
		t.Fatalf("keep waiting ran %s (steps 1-2 redone or the shutdown asked again)", got)
	}
	p2 := again.View().Paused
	if p2 == nil || p2.OffWait.Windows != 2 || !p2.OffWait.AnsweringSince.Equal(info.AnsweringSince) || p2.OffWait.WaitedSec < 2*int64(lcOffWait.Seconds()) {
		t.Fatalf("second window %+v", p2.OffWait)
	}
	// Keep waiting again: this time it turns off.
	again.SetOffNext(lcOffNext{Mode: "wait"})
	if err := again.Begin("a1", "j1", plan, clock); err != nil {
		t.Fatal(err)
	}
	n := 0
	f3 := &lcOffFake{r: &again, clock: &clock, probe: func() string {
		n++
		if n < 4 {
			return "the agent on 192.0.2.10"
		}
		return ""
	}}
	again.Run(f3, func(string) {}, func() time.Time { return clock })
	v3 := again.View()
	if got := strings.Join(f3.calls, ","); got != "shutdown,prepare,restart" || !v3.Done || v3.Paused != nil {
		t.Fatalf("ran %s, view %+v", got, v3)
	}
	if !strings.Contains(v3.Steps[2].Detail, "Confirmed off") {
		t.Fatalf("shutdown note %q", v3.Steps[2].Detail)
	}
}

// I turned it off myself checks three times; an old server that still
// answers pauses again with that said, and a forced power off says how.
func TestShutdownWaitTurnedOffAndForcedRecheck(t *testing.T) {
	plan := lcTestPlan()
	clock := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	var r lcRunner
	_ = r.Begin("a1", "j1", plan, clock)
	f := &lcOffFake{r: &r, clock: &clock, probe: lcAlways("remote desktop on 192.0.2.10")}
	r.Run(f, func(string) {}, func() time.Time { return clock })
	if r.View().Paused == nil {
		t.Fatal("no pause")
	}
	r.SetOffNext(lcOffNext{Mode: "turned-off"})
	_ = r.Begin("a1", "j1", plan, clock)
	start := clock
	f2 := &lcOffFake{r: &r, clock: &clock, probe: lcAlways("remote desktop on 192.0.2.10")}
	r.Run(f2, func(string) {}, func() time.Time { return clock })
	p := r.View().Paused
	if p == nil || p.OffWait.Mode != "turned-off" || p.OffWait.WindowSec != int64(lcOffTurnedOffWait.Seconds()) || !strings.Contains(p.Findings[0].Title, "after you said it is off") {
		t.Fatalf("turned-off pause %+v", p)
	}
	if clock.Sub(start) > 2*time.Minute {
		t.Fatalf("I turned it off myself waited %v", clock.Sub(start))
	}
	r.SetOffNext(lcOffNext{Mode: "forced", How: "Turned off through its controller 192.0.2.20 (Example R760).", By: "EXAMPLE\\james"})
	_ = r.Begin("a1", "j1", plan, clock)
	f3 := &lcOffFake{r: &r, clock: &clock, probe: lcAlways("")}
	r.Run(f3, func(string) {}, func() time.Time { return clock })
	v := r.View()
	if !v.Done || !strings.Contains(v.Steps[2].Detail, "turned off through its controller 192.0.2.20") || !strings.Contains(v.Steps[2].Detail, "EXAMPLE\\james") {
		t.Fatalf("forced note %q", v.Steps[2].Detail)
	}
}

func TestShutdownWaitActionsAreValidated(t *testing.T) {
	clock := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	still := &lcStillOn{Last: "the agent on 192.0.2.10", Since: clock, Checks: 120, Window: lcOffWait, Start: clock, End: clock.Add(lcOffWait)}
	need := lcOffPauseOf(still, "wait", nil, clock, lcOffPower{Quiet: true, Ways: []lcPowerWay{{ID: "redfish", Address: "192.0.2.20"}}}, nil)
	p := cfNewPause("shutdown", need.Part, lcPartTitle(need.Part), need.Findings, clock)
	p.OffWait = need.OffWait
	ok := func(req lcActionRequest) error { req.Part = lcPartOffWait; return lcValidateAction(p, req) }
	for _, req := range []lcActionRequest{{Action: cfActKeepWaiting}, {Action: cfActTurnedOff}, {Action: cfActRetry},
		{Action: cfActForceOff, Method: "redfish", Confirmed: true},
		{Action: cfActForceOff, Method: "redfish", Confirmed: true, BMC: "https://idrac-old.example.com", BMCUser: "root", BMCPass: "x"}} {
		if err := ok(req); err != nil {
			t.Fatalf("%+v refused: %v", req, err)
		}
	}
	for _, req := range []lcActionRequest{
		{Action: cfActForceOff, Method: "redfish"},                                     // no tick
		{Action: cfActForceOff, Method: "vm", Confirmed: true},                         // no VM known
		{Action: cfActForceOff, Method: "wol", Confirmed: true},                        // Wake-on-LAN cannot turn off
		{Action: cfActForceOff, Method: "redfish", Confirmed: true, BMC: "bad host/x"}, // address
		{Action: cfActForceOff, Method: "redfish", Confirmed: true, BMCUser: "root"},   // half an account
		{Action: cfActContinue, Accept: []string{need.Findings[0].ID}},                 // blocking
		{Action: cfActRollBack},                     // the shutdown was asked
		{Action: cfActStopService, Service: "NTDS"}, // not a service finding
	} {
		if err := ok(req); err == nil {
			t.Fatalf("%+v was accepted", req)
		}
	}
	// An off-wait answer is refused at another pause.
	other := cfNewPause("drives", "copy:D", "Final copy of D:", []cutFinding{cfBlockingFinding("copy:D", "drive", "D: failed", "")}, clock)
	if lcValidateAction(other, lcActionRequest{Action: cfActKeepWaiting}) == nil {
		t.Fatal("keep waiting was accepted at a drive pause")
	}
	if !lcActionKnown(cfActForceOff) || !lcActionKnown(cfActTurnedOff) || !lcActionKnown(cfActKeepWaiting) {
		t.Fatal("the API does not know the answers")
	}
	// A pause at the shutdown wait keeps steps 1-2 for the next attempt.
	v := &lcView{Agent: "a1", Job: "j1", Paused: p, Steps: []lcStep{{ID: "cutover", State: "done"}, {ID: "drives", State: "done"}, {ID: "shutdown", State: cfStateNeedsYou}}}
	if c := lcCarried(v, "a1", "j1"); !c["cutover"] || !c["drives"] || !c["askedShutdown"] {
		t.Fatalf("carried %v", c)
	}
	v.Paused = cfNewPause("shutdown", "roles", "Server roles stay stopped", []cutFinding{cfBlockingFinding("roles", "check", "x", "")}, clock)
	if c := lcCarried(v, "a1", "j1"); c != nil {
		t.Fatal("a role gate pause before the shutdown request carried steps")
	}
}

// Force power off through an iDRAC or iLO: Redfish ComputerSystem.Reset
// with ForceOff, an unknown certificate is shown for a decision first, and
// a server already off is left alone.
func TestShutdownWaitForceOffThroughRedfish(t *testing.T) {
	fake := &hvFakeRedfish{vendor: "Dell", power: "On", inserted: map[string]string{}}
	address, thumb := hvStartFakeRedfish(t, fake)
	untrusted, _ := newHVRedfish(address, "root", "calvin-2026", strings.Repeat("ab", 32))
	if _, err := lcRedfishForceOff(context.Background(), untrusted); err == nil {
		t.Fatal("an unknown certificate was trusted")
	} else {
		var cert *vmCertificateError
		if !errors.As(err, &cert) {
			t.Fatal("the certificate must be shown for a decision:", err)
		}
	}
	if len(fake.resets) != 0 {
		t.Fatal("reset sent before the certificate was confirmed")
	}
	rf, _ := newHVRedfish(address, "root", "calvin-2026", thumb)
	text, err := lcRedfishForceOff(context.Background(), rf)
	if err != nil || strings.Join(fake.resets, ",") != "ForceOff" || !strings.Contains(text, "Turned off through its controller") {
		t.Fatalf("text %q err %v resets %v", text, err, fake.resets)
	}
	fake.power = "Off"
	text, err = lcRedfishForceOff(context.Background(), rf)
	if err != nil || len(fake.resets) != 1 || !strings.Contains(text, "already off") {
		t.Fatalf("already off: %q %v %v", text, err, fake.resets)
	}
	// The recorded controller is kept per agent, never its account.
	path := filepath.Join(t.TempDir(), "Replication", "livecut-bmc.json")
	lcSaveBMC(path, "a1", lcBMCRecord{Address: address, Thumbprint: thumb, At: time.Now()})
	rec := lcLoadBMC(path)["a1"]
	if rec.Address != address || rec.Thumbprint != thumb {
		t.Fatalf("record %+v", rec)
	}
	ways, canType, _ := lcPowerWaysOf(nil, "OLD01", rec, false)
	if len(ways) != 1 || ways[0].ID != "redfish" || !ways[0].NeedsSignIn || !canType {
		t.Fatalf("ways %+v canType %v", ways, canType)
	}
	lcHoldBMC("HTTPS://"+address+"/", lcBMCCred{User: "root", Password: "calvin-2026"})
	if c, ok := lcHeldBMC(address); !ok || c.User != "root" {
		t.Fatal("the typed account was not held for the address")
	}
}

type lcFakeVMOff struct{ off []string }

func (f *lcFakeVMOff) TurnOff(_ context.Context, vm vmMachine, server string) error {
	f.off = append(f.off, vm.Name+"@"+server)
	return nil
}

// Force power off of a VM: the old server's VM on a host or platform open
// in Discovery, by name or guest host name; more than one match is refused.
func TestShutdownWaitForceOffAVM(t *testing.T) {
	inv := []*vmInventory{{Server: "hv01.example.com", VMs: []vmMachine{{Name: "VM-OLD01", GuestHostName: "old01.example.com", ID: "1", Source: "hyperv"}, {Name: "OTHER", ID: "2"}}}}
	fake := &lcFakeVMOff{}
	text, err := lcForceOffVM(context.Background(), inv, "OLD01", fake)
	if err != nil || strings.Join(fake.off, ",") != "VM-OLD01@hv01.example.com" || !strings.Contains(text, "VM-OLD01") {
		t.Fatalf("%q %v %v", text, err, fake.off)
	}
	ways, canType, _ := lcPowerWaysOf(inv, "OLD01", lcBMCRecord{}, false)
	if len(ways) != 1 || ways[0].ID != "vm" || canType {
		t.Fatalf("ways %+v", ways)
	}
	two := append(inv, &vmInventory{Server: "hv02.example.com", VMs: []vmMachine{{Name: "OLD01", ID: "9"}}})
	if _, err := lcForceOffVM(context.Background(), two, "OLD01", fake); err == nil || len(fake.off) != 1 {
		t.Fatal("two matching VMs must be refused:", err)
	}
	if _, err := lcForceOffVM(context.Background(), nil, "OLD01", fake); err == nil {
		t.Fatal("no VM known must be refused")
	}
}

// Rule 403: Prepare works while the last checks run, and the restart waits
// for them. An answer in between stops it.
func TestTheOldServerIsStillCheckedThreeTimesBeforeTheRestart(t *testing.T) {
	for answersAt, want := range map[int]int{0: lcOffChecks - 1, 1: 1, 2: 2} {
		// Each check starts 10 seconds after the one before, whose own four
		// seconds count (rule 441).
		first := time.Date(2026, 12, 24, 0, 0, 48, 0, time.UTC)
		c := &lcQuickClock{at: first.Add(4 * time.Second)}
		probes := 0
		m := lcOffRest(func() string {
			probes++
			if !c.at.Equal(first.Add(time.Duration(probes) * lcOffEvery)) {
				t.Errorf("check %d at %s", probes, c.at.Sub(first))
			}
			c.Sleep(4 * time.Second)
			if probes == answersAt {
				return "file sharing on 192.0.2.10"
			}
			return ""
		}, first, lcOffEvery, c.Sleep, c.Now)
		got := m.Wait()
		if (got != "") != (answersAt > 0) || probes != want {
			t.Fatalf("answer at %d: %q after %d checks", answersAt, got, probes)
		}
	}
	if (*lcOffMore)(nil).Wait() != "" {
		t.Fatal("nothing left to wait for")
	}
}

func TestTheOldServersNamesAreLookedUpAtTheSameTime(t *testing.T) {
	both := make(chan struct{})
	var once sync.Mutex
	asked := 0
	lookup := func(host string) []string {
		once.Lock()
		if asked++; asked == 2 {
			close(both)
		}
		once.Unlock()
		select {
		case <-both:
		case <-time.After(5 * time.Second):
			t.Error("one name waited for the other")
		}
		return map[string][]string{"old.example.com": {"192.0.2.20", "127.0.0.1"}, "OLD": {"192.0.2.10", "192.0.2.20"}}[host]
	}
	if got := strings.Join(lcAddresses([]string{"old.example.com", "OLD"}, lookup), " "); got != "192.0.2.10 192.0.2.20" {
		t.Fatal(got)
	}
	none := func(string) []string { return nil }
	if got := lcAddresses([]string{"192.0.2.30", "old"}, none); len(got) != 1 || got[0] != "192.0.2.30" || lcAddresses([]string{"old", "OLD"}, none) != nil {
		t.Fatal(got)
	}
}
