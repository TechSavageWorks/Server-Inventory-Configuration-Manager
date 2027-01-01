package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGrowStepTextHasOneTime(t *testing.T) {
	for in, want := range map[string]string{
		"2027-01-02 05:32:17Z Extending E: to 42931847168 bytes.": "Extending E: to 42931847168 bytes.",
		"Rechecking FILES01, disk 2.":                             "Rechecking FILES01, disk 2.",
		"":                                                        "",
	} {
		if got := growStepText(in); got != want {
			t.Errorf("growStepText(%q) = %q", in, got)
		}
	}
}

// Two jobs of one server are told apart by their own names; one job is not.
func TestJobRowsOfOneServerCarryTheJobName(t *testing.T) {
	job := func(id, name string) replJobView {
		return replJobView{Spec: replJobSpec{ID: id, Name: name}, Status: replJobStatus{State: replStateIdle}}
	}
	rows, _ := asBuild(asInput{Now: time.Unix(100000, 0), Agents: []replAgentRow{
		{ID: "a1", Name: "FILES01", Address: "192.0.2.10", Live: replAgentLive{Reachable: true, Jobs: []replJobView{job("j1", "System disk"), job("j2", "Shares")}}},
		{ID: "a2", Name: "WEB01", Address: "192.0.2.11", Live: replAgentLive{Reachable: true, Jobs: []replJobView{job("j3", "Everything")}}},
	}})
	got := map[string]string{}
	for _, r := range rows {
		got[r.Job] = r.JobName
	}
	if got["j1"] != "System disk" || got["j2"] != "Shares" || got["j3"] != "" {
		t.Fatalf("job names = %v", got)
	}
}

func TestCheckNamesACopyWithoutWindows(t *testing.T) {
	data, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"$one = Read-CopyDisk $ImagePath", "holds no Windows", "[void]$blocks.Add($script:NoWindowsBlock)"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("Switch-ToCopy.ps1 lacks %q", want)
		}
	}
}

func TestAdaptersNamedAlikeAreToldApartInTheLog(t *testing.T) {
	before := []vmNIC{{Label: "Network Adapter", Network: "LAN", HostPort: "p1"}, {Label: "Network Adapter", Network: "Backup", HostPort: "p2"}}
	now := []vmNIC{{Label: "Network Adapter", MAC: "02:00:5E:00:53:01", HostPort: "p1"}, {Label: "Network Adapter", MAC: "02:00:5E:00:53:02", HostPort: "p2"}}
	_, changes := guestSameNICs(before, now)
	if got := strings.Join(changes, "; "); !strings.Contains(got, "Network Adapter on LAN has") || !strings.Contains(got, "Network Adapter on Backup has") {
		t.Fatal(got)
	}
}

// A paired host's answers record its test VMs here, and only a whole list
// without an error ends one.
func TestTestVMsOnAPairedHostAreRecorded(t *testing.T) {
	list := `{"ok":true,"failovers":[{"id":"f1","mode":"test","name":"APP01-TEST","vmId":"v1"},{"id":"f2","mode":"production","vmId":"v2"}]}`
	tests, whole := vrRemoteTests([]byte(list))
	if !whole || len(tests) != 1 || tests[0].VMID != "v1" {
		t.Fatalf("list %v %+v", whole, tests)
	}
	if tests, whole := vrRemoteTests([]byte(`{"ok":true,"failover":{"id":"f1","mode":"test","vmId":"v1"}}`)); whole || len(tests) != 1 {
		t.Fatalf("start %v %+v", whole, tests)
	}
	for _, bad := range []string{`{"ok":true,"error":"The list could not be read.","failovers":[]}`, `{"ok":true}`, `{"ok":true,"failovers":null}`, `{"ok":false,"failovers":[]}`, `x`} {
		if tests, whole := vrRemoteTests([]byte(bad)); whole || len(tests) != 0 {
			t.Fatalf("%s ends tests", bad)
		}
	}
	v := vrRecord{Tests: []vrTest{
		{replTargetTest: replTargetTest{ID: "f1", Remote: "t1"}, Cleanup: "running"},
		{replTargetTest: replTargetTest{ID: "gone", Remote: "t1"}, Cleanup: "running"},
		{replTargetTest: replTargetTest{ID: "other", Remote: "t2"}, Cleanup: "running"},
		{replTargetTest: replTargetTest{ID: "here"}, Cleanup: "running"}}}
	if ended := vrRemoteEnded(v, "t1", tests); len(ended) != 1 || ended[0].ID != "gone" {
		t.Fatalf("ended %+v", ended)
	}
	if running := vrRemoteRunning(v); len(running) != 3 || vrEverTested(v) {
		t.Fatalf("running %+v", running)
	}
	v.Tests[1].Cleanup = "removed"
	if running := vrRemoteRunning(v); len(running) != 2 || !vrEverTested(v) {
		t.Fatalf("after the end %+v", running)
	}
}

// A VM that can't start is taken away again; only the VM the script made is.
func TestFailedStartFromCopiesLeavesNoVM(t *testing.T) {
	for _, mode := range []string{"test", "production"} {
		r := replFailoverRequest{Mode: mode, Name: "APP01-TEST", Copies: []string{"APP01-disk0.vhdx"}, Generation: 2, CPUs: 2, MemoryMB: 2048, Start: true, Cluster: true}
		plan, children, err := replFailoverPlan(r, `D:\Received`, `D:\Received\Test failovers`)
		if err != nil {
			t.Fatal(err)
		}
		script := replFailoverUndoScript(plan, replFailoverScript(plan, `D:\Received`, r.Copies, children), mode == "test")
		undo := script[strings.LastIndex(script, "$undoWhy = [string]"):]
		if !strings.Contains(undo, "Remove-VM -VM $undoVM") || strings.Contains(undo, "-Name") || strings.Contains(undo, "Remove-Item") {
			t.Fatalf("%s: %s", mode, undo)
		}
		if strings.Contains(undo, "-TurnOff") != (mode == "test") || strings.Contains(undo, "Remove-ClusterGroup") != (mode == "production") || strings.Contains(script, "$oldDisks") != (mode == "test") {
			t.Fatalf("%s: %s", mode, script)
		}
		if strings.Count(script, "{") != strings.Count(script, "}") {
			t.Fatalf("%s: braces differ", mode)
		}
		got := replStartFailedText(plan, "exit status 1: VM-SIZE 2147483648 2 0 1 2\r\nStart-VM : 'APP01-TEST' failed to start. Not enough memory in the system to start the virtual machine.", false)
		if !strings.Contains(got, "needs 2.0 GB of memory") || !strings.Contains(got, "Nothing was left behind") || strings.Contains(got, "VM-SIZE") {
			t.Fatal(got)
		}
		if got = replStartFailedText(plan, "exit status 1: x "+replNewVMLeft+" (denied).", true); !strings.Contains(got, "still on the host") || strings.Contains(got, "Nothing was left") {
			t.Fatal(got)
		}
	}
}

func TestFailedCheckForgetsAnEarlierVerification(t *testing.T) {
	at := time.Unix(100000, 0)
	old := &replDiskCheckpoint{Sequence: 4, Point: at, Verified: at, VerifiedSequence: 4}
	s := replJobStatus{Checkpoint: old}
	replForgetVerified(&s, errors.New("the receiver did not answer"))
	if s.Checkpoint.VerifiedSequence != 4 {
		t.Fatal("a lost connection says nothing about the copy")
	}
	replForgetVerified(&s, errors.New("disk 0: verification failed at 1.0 GB: the copy does not match the source"))
	if s.Checkpoint.VerifiedSequence != 0 || !s.Checkpoint.Verified.IsZero() || !s.Checkpoint.Point.Equal(at) || old.VerifiedSequence != 4 {
		t.Fatalf("checkpoint = %+v", s.Checkpoint)
	}
}

// Fault 379: a cutover stopped before Prepare never changed the target, so
// the roll back asks for no proof that it is off.
func TestACutoverStoppedBeforePrepareIsKnown(t *testing.T) {
	now := time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC)
	for at, want := range map[string]bool{"cutover": true, "drives": true, "shutdown": true, "prepare": false} {
		var r lcRunner
		_ = r.Begin("a1", "j1", lcTestPlan(), now)
		r.Run(&lcHoldFake{r: &r, at: at}, func(string) {}, func() time.Time { return now })
		if v := r.View(); lcPrepareWaits(v) != want {
			t.Fatalf("stopped in %s: %+v", at, v.Steps)
		}
	}
	unsure := lcOffAlready("a1", "j1", lcTestPlan(), "", now).View
	if lcPrepareWaits(nil) || lcPrepareWaits(&lcView{}) || lcPrepareWaits(&unsure) {
		t.Fatal("nothing known counts as started")
	}
}

// Fault 379: "Cut over" only once the target finished, in the row and the tile.
func TestAStoppedCutoverIsNotCutOver(t *testing.T) {
	now := time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		cut         *lcView
		state, text string
	}{
		"stopped":     {&lcView{Agent: "a1", Job: "j1", Error: "You stopped it.", Steps: []lcStep{{ID: "drives", Title: "Final copy", State: "failed"}, {ID: "prepare"}}}, asFailed, asCutoverStopped},
		"runs":        {&lcView{Agent: "a1", Job: "j1", Running: true}, asCuttingOver, "Cutting over"},
		"done":        {&lcView{Agent: "a1", Job: "j1", Done: true}, asCutOver, "Cut over"},
		"rolled back": {&lcView{Agent: "a1", Job: "j1", Error: "x", RolledBack: now}, asCutOver, "Cut over"},
		"another job": {&lcView{Agent: "a1", Job: "j2", Error: "x"}, asCutOver, "Cut over"},
		"no record":   {nil, asCutOver, "Cut over"},
	} {
		in := asInput{Now: now, Cuts: []*lcView{nil, c.cut}, Agents: []replAgentRow{{ID: "a1", Name: "OLDFS", Live: replAgentLive{Reachable: true, Jobs: []replJobView{{Spec: replJobSpec{ID: "j1", Name: "OLDFS"}, Status: replJobStatus{State: replStateCutDone}}}}}}}
		rows, summary := asBuild(in)
		if len(rows) != 1 || rows[0].State != c.state || rows[0].StateText != c.text || summary.States[c.state] != 1 || c.state != asCutOver && summary.States[asCutOver] != 0 {
			t.Errorf("%s: %+v %v", name, rows, summary.States)
		}
		if name == "stopped" && (!strings.Contains(rows[0].Reason, "Final copy") || !strings.Contains(rows[0].Reason, "You stopped it.")) {
			t.Error(rows[0].Reason)
		}
		asNoteCopiesEnded(rows, &vsPlan{Agent: "a1", Job: "j1"}, nil)
		if name == "stopped" && rows[0].CopiesEnded {
			t.Error("the stopped cutover is what the row says")
		}
	}
	// Another computer knows the same job by another agent record.
	paired := []asRow{{Kind: asKindJob, Agent: "b7", Job: "j1", State: asCutOver}}
	if asNoteCutOpen(paired, []*lcView{{Agent: "a1", Job: "j1", Error: "x"}}); paired[0].State != asFailed {
		t.Fatalf("%+v", paired[0])
	}
	later := &lcView{Agent: "a1", Job: "j1", Done: true, Started: now}
	rows := []asRow{{Kind: asKindJob, Agent: "a1", Job: "j1", State: asCutOver}}
	asNoteCutOpen(rows, []*lcView{later, {Agent: "a1", Job: "j1", Error: "x", Started: now.Add(-time.Hour)}})
	if rows[0].State != asCutOver {
		t.Fatal("an older record counted")
	}
}

// Fault 380: after the roll back no step says that the services stay stopped.
func TestARolledBackCutoverForgetsTheChoice(t *testing.T) {
	now := time.Date(2026, 12, 31, 3, 0, 0, 0, time.UTC)
	var r lcRunner
	_ = r.Begin("a1", "j1", lcTestPlan(), now)
	r.view.DownSince = now
	r.Run(&lcHoldFake{r: &r, at: "drives"}, func(string) {}, func() time.Time { return now })
	said := func() (all string) {
		for _, s := range r.View().Steps {
			all += s.Detail + "\n"
		}
		return all
	}
	if !strings.Contains(said(), "until you choose one of the two") {
		t.Fatal(said())
	}
	if !r.rolledBack("a1", "j1", now) || strings.Contains(said(), "stay") && !strings.Contains(said(), "runs again") || strings.Contains(said(), "until you choose") || !strings.Contains(said(), "it was stopped as asked") {
		t.Fatal(said())
	}
}

// Fault 381: Delete during a copy stops the round and then deletes the job,
// before another round can begin.
func TestDeleteDuringACopyDeletesTheJob(t *testing.T) {
	wait := replDeleteWait
	defer func() { replDeleteWait = wait }()
	for _, slow := range []bool{false, true} {
		agent, platform, clock, receiver, _ := replTestSetup(t)
		view, err := agent.SaveJob(replTestSpec(receiver))
		if err != nil {
			t.Fatal(err)
		}
		platform.gate = make(chan struct{})
		agent.Tick()
		if slow {
			replDeleteWait = 20 * time.Millisecond
			if err := agent.Action(view.Spec.ID, "delete"); err == nil || !strings.Contains(err.Error(), "deleted by itself") {
				t.Fatal(err)
			}
			if err := agent.Action(view.Spec.ID, "sync"); err != errReplDeleting {
				t.Fatal(err)
			}
			close(platform.gate)
			for end := time.Now().Add(20 * time.Second); len(agent.Jobs()) != 0; {
				clock.Add(time.Hour)
				agent.Tick()
				if time.Now().After(end) {
					t.Fatalf("still there: %+v", agent.Jobs())
				}
				time.Sleep(10 * time.Millisecond)
			}
			continue
		}
		replDeleteWait = 20 * time.Second
		go func() { time.Sleep(100 * time.Millisecond); close(platform.gate) }()
		if err := agent.Action(view.Spec.ID, "delete"); err != nil || len(agent.Jobs()) != 0 {
			t.Fatalf("%v %+v", err, agent.Jobs())
		}
	}
}

// New migration names a paired Hyper-V host by its ID; the application adds
// the thumbprint and the pairing code (fault 385).
func TestAJobTemplateUsesThePairedHost(t *testing.T) {
	console := &replTargetConsole{targets: []*replTargetRecord{
		{ID: "t1", Name: "HV-BIRCH", Address: "192.0.2.60:44380", Thumbprint: "AB", code: "K7QMZ-2RT4X-9WBNP-H3VDA"},
		{ID: "t2", Name: "HV-ELM", Address: "192.0.2.61:44380"},
	}}
	one := asJobTemplate{Target: "t1", Receiver: replReceiverLink{Code: "from the page"}}
	if err := one.useTarget(console.Record); err != nil || one.Receiver.Address != "192.0.2.60:44380" || one.Receiver.Thumbprint != "AB" || one.Receiver.Code != "K7QMZ-2RT4X-9WBNP-H3VDA" {
		t.Fatalf("%v %+v", err, one.Receiver)
	}
	other := asJobTemplate{Target: "t1", Receiver: replReceiverLink{Address: "198.51.100.60:44380"}}
	if err := other.useTarget(console.Record); err != nil || other.Receiver.Address != "198.51.100.60:44380" {
		t.Fatalf("%v %+v", err, other.Receiver)
	}
	for id, want := range map[string]string{"gone": "no longer in the list", "t2": "HV-ELM could not be read"} {
		bad := asJobTemplate{Target: id}
		if err := bad.useTarget(console.Record); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", id, err)
		}
	}
	plain := asJobTemplate{Receiver: replReceiverLink{Code: "typed"}}
	if err := plain.useTarget(console.Record); err != nil || plain.Receiver.Code != "typed" {
		t.Fatalf("%v %+v", err, plain.Receiver)
	}
}

// The file chosen for a conversion names its row until it runs, also after
// the application was opened again, and a finished one counts (fault 384).
func TestAChosenDiskImageNamesItsRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan-groups.json")
	s := newPlanGroupStore(path)
	put := func(name string, pick *planDiskPick) planGroup {
		g, err := s.Create(name, nil)
		if err != nil {
			t.Fatal(err)
		}
		s.StartTasks([]string{"task:convert"}, g.ID)
		s.PickDisk(pick)
		if _, err := s.Assign([]string{"task:convert"}, g.ID); err != nil {
			t.Fatal(err)
		}
		return g
	}
	first := put("First", &planDiskPick{Source: ` D:\Exports\oak.vmdk `, Target: `E:\Converted\oak.vhdx`, Format: "vhdx", Verify: true})
	s = newPlanGroupStore(path)
	rows := asPlannedTaskStubs(nil, s.Snapshot())
	if len(rows) != 1 || rows[0].Name != "oak.vmdk" || rows[0].Detail != `To E:\Converted\oak.vhdx` || rows[0].DiskPick == nil || rows[0].DiskPick.Source != `D:\Exports\oak.vmdk` {
		t.Fatalf("%+v", rows)
	}
	// A second plan without a file: the first keeps its own.
	put("Second", &planDiskPick{})
	snap := s.Snapshot()
	past := planTaskRows(nil, snap)
	if len(past) != 1 || past[0].Name != "oak.vmdk" || past[0].DiskPick == nil {
		t.Fatalf("%+v", past)
	}
	if rows = asPlannedTaskStubs(past, snap); len(rows) != 1 || rows[0].Name != "Disk image conversion" || rows[0].DiskPick != nil {
		t.Fatalf("%+v", rows)
	}
	past[0].State = asFinished
	for _, g := range asApplyGroups(past, nil, snap) {
		if g.ID == first.ID && (g.Done != 1 || g.Count != 1) {
			t.Fatalf("%+v", g)
		}
	}
}

// A role move set up for another server never goes onto this computer by a
// default, and Jobs never calls an unknown new server "This server" (386).
func TestARoleMoveKeepsItsNewServer(t *testing.T) {
	for _, c := range []struct {
		new        string
		here       bool
		wanted     string
		wantedHere bool
		want       string
	}{
		{"", false, "", false, "New server not chosen yet"}, {"", false, "WEB-ASH", false, "WEB-ASH"}, {"", false, "", true, "This server"},
		{"ADMIN-A", true, "", false, "This server"}, {"WEB-ELM", false, "WEB-ASH", false, "WEB-ELM"}, {"WEB-ELM", false, "", true, "WEB-ELM"},
	} {
		if got := smWantedText(c.new, c.here, c.wanted, c.wantedHere); got != c.want {
			t.Fatalf("%+v: %s", c, got)
		}
	}
	if text := smHereRefusal("WEB-OAK", "WEB-ASH", "web-oak", "ADMIN-A", true, false); !strings.Contains(text, "set up for WEB-ASH, not for this computer (ADMIN-A)") {
		t.Fatal(text)
	}
	for _, text := range []string{
		smHereRefusal("WEB-OAK", "WEB-ASH", "WEB-OAK", "ADMIN-A", true, true),
		smHereRefusal("WEB-OAK", "WEB-ASH", "WEB-OAK", "ADMIN-A", false, false),
		smHereRefusal("WEB-OAK", "", "WEB-OAK", "ADMIN-A", true, false),
		smHereRefusal("WEB-OAK", "ADMIN-A", "WEB-OAK", "ADMIN-A", true, false),
		smHereRefusal("WEB-OAK", "WEB-ASH", "WEB-ELM", "ADMIN-A", true, false),
	} {
		if text != "" {
			t.Fatal(text)
		}
	}
}
