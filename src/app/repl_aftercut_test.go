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
