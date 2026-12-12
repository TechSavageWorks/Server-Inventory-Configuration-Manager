package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func acFind(checks []acCheck, id string) acCheck {
	for _, c := range checks {
		if c.ID == id {
			return c
		}
	}
	return acCheck{}
}

func TestAfterCutoverChecksPassForAHealthyMovedServer(t *testing.T) {
	f := acFacts{Answered: true, Address: "10.0.0.5:44390", Computer: "REH-SRC", Expected: "reh-src.example.com",
		OS: "Windows Server 2019", Platform: "Scale HyperCore", Letters: []string{"C", "D"}, Want: []string{"C", "D"},
		Services: map[string]string{"mssql$reports": "Running", "w3svc": "Running"},
		Resolved: []string{"10.0.0.5"}, AgentIPs: []string{"10.0.0.5"},
		Ports:  map[string]bool{"445": true, "3389": true},
		Shares: []acShare{{Name: "Data", Opened: true}}, Web: "http://reh-src/ answered 200 OK", WebOK: true}
	checks := acEvaluate(f, []string{"MSSQL$REPORTS", "W3SVC"})
	covers := map[string]bool{}
	for _, c := range checks {
		if c.Result != "pass" {
			t.Fatalf("%s is %s: %s", c.Name, c.Result, c.Evidence)
		}
		if c.Covers != "" {
			covers[c.Covers] = true
		}
	}
	for _, want := range []string{"network", "services", "apps", "dns"} {
		if !covers[want] {
			t.Fatalf("checklist line %s not confirmed: %+v", want, checks)
		}
	}
}

func TestAfterCutoverChecksNameWhatIsWrong(t *testing.T) {
	if c := acEvaluate(acFacts{AnswerErr: "connection refused"}, nil); len(c) != 1 || c[0].Result != "fail" || !strings.Contains(c[0].Evidence, "connection refused") {
		t.Fatalf("not answering: %+v", c)
	}
	f := acFacts{Answered: true, Computer: "REH-TGT", Expected: "REH-SRC", Letters: []string{"C"}, Want: []string{"C", "D"},
		Services: map[string]string{"w3svc": "Stopped"}, Resolved: []string{"10.0.0.9"}, AgentIPs: []string{"10.0.0.5"},
		Ports: map[string]bool{"445": false, "3389": false}, Shares: []acShare{{Name: "Data", Error: "access denied"}}}
	checks := acEvaluate(f, []string{"W3SVC", "MSSQL$REPORTS"})
	for id, want := range map[string]string{"name": "fail", "drives": "fail", "svc:W3SVC": "fail", "svc:MSSQL$REPORTS": "fail", "dns": "warn", "port:445": "fail", "port:3389": "warn", "shares": "fail"} {
		if got := acFind(checks, id).Result; got != want {
			t.Fatalf("%s is %q, want %s: %+v", id, got, want, checks)
		}
	}
	if !strings.Contains(acFind(checks, "drives").Evidence, "Missing D:") {
		t.Fatalf("drives evidence %q", acFind(checks, "drives").Evidence)
	}
	for _, c := range checks {
		if c.Covers != "" {
			t.Fatalf("a failing check confirms %s", c.Covers)
		}
	}
}

func TestAfterCutoverDriveLettersComeFromMounts(t *testing.T) {
	disks := []replDiskInfo{{Volumes: []replVolumeInfo{{Mounts: []string{`C:\`}}, {Mounts: []string{`E:\`, `C:\Mount\Logs`}}}}, {Volumes: []replVolumeInfo{{Mounts: []string{"D:"}}}}}
	if got := strings.Join(acDriveLetters(disks), ","); got != "C,D,E" {
		t.Fatalf("letters %s", got)
	}
	path := filepath.Join(t.TempDir(), "agents.json")
	acSaveDrives(path, "a1", []string{"C", "D"})
	if got := acLoadDrives(path)["a1"]; strings.Join(got, ",") != "C,D" {
		t.Fatalf("saved %v", got)
	}
}

func TestLiveCutoverReportsTheOldServersServicesAfterRecovery(t *testing.T) {
	ok, text := lcServiceSummary(map[string]string{"mssql$reports": "Running", "w3svc": "Running"}, []string{"MSSQL$REPORTS", "W3SVC"})
	if !ok || !strings.Contains(text, "MSSQL$REPORTS, W3SVC running again") {
		t.Fatalf("%v %q", ok, text)
	}
	ok, text = lcServiceSummary(map[string]string{"w3svc": "Stopped"}, []string{"MSSQL$REPORTS", "W3SVC"})
	if ok || !strings.Contains(text, "MSSQL$REPORTS (not found), W3SVC (stopped)") {
		t.Fatalf("%v %q", ok, text)
	}
}

// The old server's agent starts again inside the moved server, with its job
// saved in the middle of the cutover. The mark Prepare wrote into the copy
// keeps it cut over instead of "rolled back, replication carries on".
func TestMovedServerAgentKeepsItsJobCutOver(t *testing.T) {
	agent, platform, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.mu.Lock()
	agent.jobs[id].status.State = replStateCutover
	agent.jobs[id].spec.StopServices = []string{"W3SVC"}
	agent.saveLocked()
	agent.mu.Unlock()

	plain, err := newReplAgent(agent.dir, platform)
	if err != nil || plain.jobs[id].status.State == replStateCutDone {
		t.Fatalf("without the mark the job should roll back: %v %+v", err, plain.jobs[id].status)
	}
	if err := os.WriteFile(filepath.Join(agent.dir, "moved-server.json"), []byte(`{"jobs":["`+id+`"],"at":"2026-12-12T22:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	moved, err := newReplAgent(agent.dir, platform)
	if err != nil {
		t.Fatal(err)
	}
	j := moved.jobs[id]
	if j.status.State != replStateCutDone || j.restartServices || j.interrupted || !strings.Contains(j.status.Message, "moved server") || j.status.CutoverAt.IsZero() {
		t.Fatalf("moved server's job %+v restart=%v", j.status, j.restartServices)
	}
}

type lmLeaverFake struct {
	*replFakePlatform
	left int
}

func (f *lmLeaverFake) LeaveMovedServer(log func(string)) error {
	f.left++
	log("Own Windows set to start next.")
	return nil
}

func TestRollbackPicksTheComputersOwnWindows(t *testing.T) {
	own := permBootEntry{ID: "{11111111-1111-1111-1111-111111111111}", Description: "Windows Server"}
	moved := permBootEntry{ID: "{22222222-2222-2222-2222-222222222222}", Description: "Moved server APP01", IsVHD: true}
	pe := permBootEntry{ID: "{33333333-3333-3333-3333-333333333333}", Description: "Windows Setup", IsWinPE: true}
	got, err := lmPickOwnEntry([]permBootEntry{own, moved, pe}, moved.ID)
	if err != nil || got != own.ID {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := lmPickOwnEntry([]permBootEntry{own, moved}, own.ID); err == nil || !strings.Contains(err.Error(), "files") {
		t.Fatalf("a files swap has no other Windows: %v", err)
	}
	if _, err := lmPickOwnEntry([]permBootEntry{moved}, moved.ID); err == nil || !strings.Contains(err.Error(), "permanent") {
		t.Fatalf("no own entry: %v", err)
	}
	other := permBootEntry{ID: "{44444444-4444-4444-4444-444444444444}", Description: "Windows 10"}
	if _, err := lmPickOwnEntry([]permBootEntry{own, other, moved}, moved.ID); err == nil || !strings.Contains(err.Error(), "boot menu") {
		t.Fatalf("two candidates: %v", err)
	}
	if _, err := lmPickOwnEntry([]permBootEntry{own}, moved.ID); err == nil {
		t.Fatal("unknown current entry must fail")
	}
}

func TestOnlyTheMovedServerSwitchesBack(t *testing.T) {
	agent, platform, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	if err := agent.Action(id, "leave-moved-server"); err == nil || !strings.Contains(err.Error(), "not the moved server") {
		t.Fatalf("an unmarked agent must refuse: %v", err)
	}
	agent.mu.Lock()
	agent.jobs[id].status.State = replStateCutover
	agent.saveLocked()
	agent.mu.Unlock()
	if err := os.WriteFile(filepath.Join(agent.dir, "moved-server.json"), []byte(`{"jobs":["`+id+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &lmLeaverFake{replFakePlatform: platform}
	moved, err := newReplAgent(agent.dir, fake)
	if err != nil {
		t.Fatal(err)
	}
	if got := moved.movedJobs(); len(got) != 1 || got[0] != id {
		t.Fatalf("movedFor %v", got)
	}
	if err := moved.Action(id, "leave-moved-server"); err != nil || fake.left != 1 {
		t.Fatalf("leave: %v left=%d", err, fake.left)
	}
	if !strings.Contains(moved.jobs[id].status.Message, "own Windows") {
		t.Fatalf("message %q", moved.jobs[id].status.Message)
	}
}

func TestRollbackStepsRefuseTheWrongServer(t *testing.T) {
	if why := lmLeaveRefusal(lmState{}); !strings.Contains(why, "Nothing answers") {
		t.Fatal(why)
	}
	if why := lmLeaveRefusal(lmState{Answering: true}); !strings.Contains(why, "not the moved server") {
		t.Fatal(why)
	}
	if why := lmLeaveRefusal(lmState{Answering: true, Moved: true}); why != "" {
		t.Fatal(why)
	}
	old := lmState{Answering: true, JobState: replStateCutDone, Version: "3.5.84"}
	if why := lmRollbackRefusal(old, false); why != "" {
		t.Fatal(why)
	}
	moved := old
	moved.Moved = true
	if why := lmRollbackRefusal(moved, true); !strings.Contains(why, "Switch it back first") {
		t.Fatal(why)
	}
	older := old
	older.Version = "3.5.81"
	if why := lmRollbackRefusal(older, false); !strings.Contains(why, "too old") {
		t.Fatal(why)
	}
	if why := lmRollbackRefusal(older, true); why != "" {
		t.Fatal(why)
	}
	idle := old
	idle.JobState = "idle"
	if why := lmRollbackRefusal(idle, true); !strings.Contains(why, "not cut over") {
		t.Fatal(why)
	}
	if why := lmRollbackRefusal(lmState{}, true); !strings.Contains(why, "Turn it on") {
		t.Fatal(why)
	}
}
