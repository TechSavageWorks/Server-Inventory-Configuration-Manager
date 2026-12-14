package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestRollbackFindsTheOldServersVMByName(t *testing.T) {
	invs := []*vmInventory{
		{Server: "vc1", VMs: []vmMachine{{Name: "APP01-old", GuestHostName: "app01.corp.example.com", ID: "vm-1"}, {Name: "WEB01", ID: "vm-2"}}},
		{Server: "hv1", VMs: []vmMachine{{Name: "DB01", ID: "g-3", Source: "hyperv"}}},
	}
	vm, server, err := lmPickSourceVM(invs, "APP01")
	if err != nil || vm == nil || vm.ID != "vm-1" || server != "vc1" || lmSourceKind(vm) != "vmware" {
		t.Fatalf("by guest name: %+v %q %v", vm, server, err)
	}
	vm, server, err = lmPickSourceVM(invs, "db01.corp.example.com")
	if err != nil || vm == nil || server != "hv1" || lmSourceKind(vm) != "hyperv" {
		t.Fatalf("by VM name: %+v %q %v", vm, server, err)
	}
	if vm, _, err := lmPickSourceVM(invs, "PHYS01"); vm != nil || err != nil {
		t.Fatalf("no match must fall through: %+v %v", vm, err)
	}
	invs = append(invs, &vmInventory{Server: "px1", VMs: []vmMachine{{Name: "WEB01", ID: "101", Source: "proxmox"}}})
	if _, _, err := lmPickSourceVM(invs, "WEB01"); err == nil || !strings.Contains(err.Error(), "2 VMs") {
		t.Fatalf("two matches must be refused: %v", err)
	}
}

func TestRollbackWakeOnLanPacketAndRecord(t *testing.T) {
	pkt, err := lmMagicPacket("00:15:5d:01:02:03")
	if err != nil || len(pkt) != 102 || pkt[0] != 0xFF || pkt[5] != 0xFF || pkt[6] != 0x00 || pkt[101] != 0x03 {
		t.Fatalf("packet %x %v", pkt, err)
	}
	if _, err := lmMagicPacket("nope"); err == nil {
		t.Fatal("bad address accepted")
	}
	path := filepath.Join(t.TempDir(), "agents.json")
	now := time.Date(2026, 12, 12, 22, 0, 0, 0, time.UTC)
	lmSavePower(path, "a1", []string{"10.0.0.5"}, []string{"00:15:5d:01:02:03"}, now)
	lmSavePower(path, "a1", nil, nil, now) // nothing learned keeps the record
	got := lmLoadPower(path)["a1"]
	if len(got.MACs) != 1 || got.IPs[0] != "10.0.0.5" || !got.At.Equal(now) {
		t.Fatalf("record %+v", got)
	}
}

func TestAfterCutoverSQLAndTrustChecks(t *testing.T) {
	got := acSQLInstances("APP01", []string{"W3SVC", "MSSQL$REPORTS", "SQLAgent$REPORTS", "MSSQLSERVER", "mssql$reports"})
	if strings.Join(got, "|") != `APP01\REPORTS|APP01` {
		t.Fatalf("instances %v", got)
	}
	f := acFacts{Answered: true, Address: "10.0.0.5:44390", Computer: "APP01", Expected: "APP01",
		SQL: []acSQLResult{
			{Instance: `APP01\REPORTS`, OK: true, Text: `APP01\REPORTS: 6 databases, 0 not online`},
			{Instance: "APP01", Login: true, Text: "Login failed for user 'CORP\\admin'."},
		},
		Trust: "broken", TrustText: "The secure channel to corp.example.com does not work: Trusted DC Connection Status Status = 1311 0x51f ERROR_NO_LOGON_SERVERS."}
	byID := map[string]acCheck{}
	for _, c := range acEvaluate(f, nil) {
		byID[c.ID] = c
	}
	if c := byID[`sql:app01\reports`]; c.Result != "pass" || c.Covers != "apps" {
		t.Fatalf("named instance %+v", c)
	}
	if c := byID["sql:app01"]; c.Result != "warn" || !strings.Contains(c.Evidence, "no SQL login") {
		t.Fatalf("login %+v", c)
	}
	if c := byID["trust"]; c.Result != "fail" || !strings.Contains(c.Evidence, "1311") {
		t.Fatalf("trust %+v", c)
	}

	ok := "DOMAIN corp.example.com\r\nFlags: 30 HAS_IP  HAS_TIMESERV\r\nTrusted DC Name \\\\DC01.corp.example.com\r\nTrusted DC Connection Status Status = 0 0x0 NERR_Success\r\nThe command completed successfully\r\n"
	if st, text := acTrustVerdict(ok); st != "ok" || !strings.Contains(text, "DC01") {
		t.Fatalf("ok: %s %s", st, text)
	}
	if st, _ := acTrustVerdict("WORKGROUP\r\n"); st != "workgroup" {
		t.Fatal(st)
	}
	if st, text := acTrustVerdict("UNKNOWN Access is denied."); st != "unknown" || !strings.Contains(text, "denied") {
		t.Fatal(st, text)
	}
	if st, _ := acTrustVerdict("DOMAIN corp\r\nI_NetLogonControl failed: Status = 5 0x5 ERROR_ACCESS_DENIED\r\n"); st != "unknown" {
		t.Fatal(st)
	}
	if st, _ := acTrustVerdict("DOMAIN corp\r\nI_NetLogonControl failed: Status = 1355 0x54b ERROR_NO_SUCH_DOMAIN\r\n"); st != "broken" {
		t.Fatal(st)
	}
}

func TestBackupCoverageListsLiveTargetMoves(t *testing.T) {
	at := time.Date(2026, 12, 12, 23, 0, 0, 0, time.UTC)
	cut := replJobView{}
	cut.Spec.ID, cut.Spec.Name = "j1", "APP01"
	cut.Status.State, cut.Status.CutoverAt = replStateCutDone, at
	vmJob := replJobView{}
	vmJob.Spec.ID, vmJob.Status.State = "j2", replStateCutDone
	idle := replJobView{}
	idle.Spec.ID, idle.Status.State = "j3", "idle"
	rows := []replAgentRow{
		{ID: "a1", Name: "APP01", Address: "10.0.0.5:44390", Live: replAgentLive{Jobs: []replJobView{cut, idle}}},
		{ID: "a2", Name: "VM02", Address: "10.0.0.6:44390", Live: replAgentLive{Jobs: []replJobView{vmJob}}},
	}
	records := []rbRecord{{ID: "r2", Source: rbSource{Job: "j2"}}}
	power := map[string]lmPower{"a1": {MACs: []string{"00:15:5d:01:02:03"}, IPs: []string{"10.0.0.5"}}}
	got := bcLiveMoves(rows, records, power)
	if len(got) != 1 {
		t.Fatalf("want only the live move, got %+v", got)
	}
	v := got[0]
	if v.Key != "live:a1|j1" || v.NewKind != "live" || v.Hostname != "APP01" || !v.CutoverAt.Equal(at) || len(v.IPs) != 1 || len(v.MACs) != 1 {
		t.Fatalf("live move %+v", v)
	}
	row := bcCoverage(&acSnapshot{}, v, at.Add(time.Hour))
	if row.Check.Status != hvCheckFail || !strings.Contains(strings.Join(row.Problems, " "), "moved server keeps its name") {
		t.Fatalf("coverage %+v %v", row.Check, row.Problems)
	}
}
