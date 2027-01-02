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
	// Rule 358: a moved PDC emulator has no secure channel to check (lab run 3).
	st, text := acTrustVerdict("PDC lab.example.test\r\n")
	if st != "pdc" || !strings.Contains(text, "PDC emulator of lab.example.test") {
		t.Fatal(st, text)
	}
	if c := acTrustRow(acEvaluate(acFacts{Answered: true, Trust: st, TrustText: text}, nil)); c.Result != "pass" {
		t.Fatal(c)
	}
}

// Rule 358: Roll back again after a rolled-back job only retells the
// targets; it never resumes or re-runs anything on another kind of job.
func TestRollbackAgainOnlyRetellsTheTargets(t *testing.T) {
	at := time.Date(2026, 12, 21, 6, 46, 0, 0, time.UTC)
	done := lmState{Answering: true, Computer: "NEWDC1", JobState: replStatePaused, CutoverAt: at}
	if !lmRollbackRetry(done) {
		t.Fatal("a rolled-back job must allow telling the targets again")
	}
	for _, state := range []string{replStateIdle, replStateSyncing, replStateError, replStateHeld} {
		if st := done; true {
			st.JobState = state
			if !lmRollbackRetry(st) {
				t.Errorf("a resumed job (%s) still has a target to tell", state)
			}
		}
	}
	for name, st := range map[string]lmState{
		"cutting over":      {Answering: true, JobState: replStateCutover, CutoverAt: at},
		"never cut over":    {Answering: true, JobState: replStatePaused},
		"still cut over":    {Answering: true, JobState: replStateCutDone, CutoverAt: at},
		"moved server":      {Answering: true, Moved: true, JobState: replStatePaused, CutoverAt: at},
		"another job's":     {Answering: true, OtherMove: true, JobState: replStatePaused, CutoverAt: at},
		"nothing answering": {JobState: replStatePaused, CutoverAt: at},
	} {
		if lmRollbackRetry(st) {
			t.Errorf("%s: must not count as a retry", name)
		}
	}
}

// Rule 398: a target that was off is told later, but never of another
// cutover than the one that was rolled back.
func TestATargetIsToldOfARollbackOnlyWhileItStands(t *testing.T) {
	at := time.Date(2026, 12, 22, 22, 50, 0, 0, time.UTC)
	back := lmState{Answering: true, Computer: "OLDSRV", JobState: replStatePaused, CutoverAt: at}
	if tell, stop := lmTellNow(back, at); !tell || stop {
		t.Fatal("told while the rollback stands")
	}
	for name, st := range map[string]lmState{
		"no answer":       {},
		"unreadable jobs": {Answering: true, Error: "timeout"},
	} {
		if tell, stop := lmTellNow(st, at); tell || stop {
			t.Errorf("%s: must be asked again later", name)
		}
	}
	again := back
	again.JobState = replStateCutDone
	other := back
	other.CutoverAt = at.Add(time.Hour)
	for name, st := range map[string]lmState{
		"cut over again":  again,
		"another cutover": other,
		"moved server":    {Answering: true, Moved: true, JobState: replStatePaused, CutoverAt: at},
	} {
		if tell, stop := lmTellNow(st, at); tell || !stop {
			t.Errorf("%s: must end it", name)
		}
	}
}

func acTrustRow(checks []acCheck) acCheck {
	for _, c := range checks {
		if c.ID == "trust" {
			return c
		}
	}
	return acCheck{}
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

// Rule 295: the after-cutover checks prove the replacement answered. A job
// flagged cut over by the source agent alone, with the old server still on,
// must fail every moved-server check instead of passing them against it.
func TestAfterCutoverChecksFailWhenTheOldServerAnswers(t *testing.T) {
	if got := acIdentity("j1", []string{"j1"}, "3.6.2"); got != "moved" {
		t.Fatalf("marker for the job: %s", got)
	}
	if got := acIdentity("j1", nil, "3.6.2"); got != "old" {
		t.Fatalf("new agent without the marker: %s", got)
	}
	if got := acIdentity("j1", []string{"j9"}, "3.6.2"); got != "other" {
		t.Fatalf("another job's moved server: %s", got)
	}
	if got := acIdentity("j1", nil, "3.5.80"); got != "unknown" {
		t.Fatalf("an agent too old to say: %s", got)
	}
	healthy := acFacts{Answered: true, Address: "10.0.0.5:44390", Computer: "REH-SRC", Expected: "reh-src.example.com",
		OS: "Windows Server 2019", Platform: "Scale HyperCore", Letters: []string{"C", "D"}, Want: []string{"C", "D"},
		Services: map[string]string{"w3svc": "Running"}, Resolved: []string{"10.0.0.5"}, AgentIPs: []string{"10.0.0.5"},
		Ports: map[string]bool{"445": true, "3389": true}, Shares: []acShare{{Name: "Data", Opened: true}}}

	old := healthy
	old.Identity = "old"
	checks := acEvaluate(old, []string{"W3SVC"})
	if len(checks) < 6 {
		t.Fatalf("every check is listed: %+v", checks)
	}
	for _, c := range checks {
		if c.Result != "fail" || c.Covers != "" || c.Fix != "cutover" || !strings.HasPrefix(c.Evidence, acOldAnswered) {
			t.Fatalf("%s passed against the old server: %+v", c.ID, c)
		}
	}
	if acFind(checks, "oldoff").ID == "" || acFind(checks, "svc:W3SVC").ID == "" {
		t.Fatalf("old server off and service rows: %+v", checks)
	}
	if acAppsReady(old, []string{"W3SVC"}) {
		t.Fatal("the old server's running services measured the moved server's application start")
	}

	other := healthy
	other.Identity = "other"
	if c := acEvaluate(other, nil)[0]; c.Result != "fail" || !strings.Contains(c.Evidence, "Another job's moved server") {
		t.Fatalf("another job's moved server: %+v", c)
	}

	unknown := healthy
	unknown.Identity = "unknown"
	checks = acEvaluate(unknown, []string{"W3SVC"})
	if c := acFind(checks, "answers"); c.Result != "warn" || !strings.Contains(c.Evidence, "too old") {
		t.Fatalf("unknown identity: %+v", c)
	}
	for _, c := range checks {
		if c.Covers != "" {
			t.Fatalf("an unconfirmed computer ticks the checklist: %+v", c)
		}
	}

	moved := healthy
	moved.Identity, moved.OldOff = "moved", "Confirmed off: nothing answered on 3 checks in a row (2 minutes after the request)"
	checks = acEvaluate(moved, []string{"W3SVC"})
	for _, c := range checks {
		if c.Result != "pass" {
			t.Fatalf("%s is %s on the moved server: %s", c.ID, c.Result, c.Evidence)
		}
	}
	if c := acFind(checks, "oldoff"); !strings.Contains(c.Evidence, "Confirmed off") || !strings.Contains(acFind(checks, "answers").Evidence, "moved server of this job") {
		t.Fatalf("moved evidence: %+v", checks)
	}
	if acFind(checks, "answers").Covers != "network" {
		t.Fatalf("the moved server still confirms the network line: %+v", acFind(checks, "answers"))
	}
}

func TestLiveCutoverOldOffNoteComesFromThisConsolesShutdown(t *testing.T) {
	v := &lcView{Agent: "a1", Job: "j1", Steps: []lcStep{{ID: "shutdown", State: "done", Detail: "Confirmed off: nothing answered on 3 checks in a row (40 seconds after the request)"}}}
	if lcOldOffNote(v, "a1", "j1") == "" {
		t.Fatal("the shutdown step's confirmation is the evidence")
	}
	if lcOldOffNote(v, "a1", "j2") != "" || lcOldOffNote(nil, "a1", "j1") != "" {
		t.Fatal("another job's cutover is no evidence")
	}
	v.Steps[0].State = "failed"
	if lcOldOffNote(v, "a1", "j1") != "" {
		t.Fatal("a failed shutdown is no evidence")
	}
	// The drives field travels with the step (rule 295, shared with the final
	// drive pass) and a View copy does not share it.
	r := &lcRunner{view: &lcView{Job: "j1", Steps: []lcStep{{ID: "drives", Drives: []lcDrive{{Letter: "D", Method: "journal", State: "running"}}}}}}
	got := r.View()
	got.Steps[0].Drives[0].State = "done"
	if r.view.Steps[0].Drives[0].State != "running" {
		t.Fatal("View shares the drives slice")
	}
}

// Rule 296: the after-cutover checks start the moved server's read of every
// copied file when the cutover chose "after", and show it as a row in plain
// words with Check again.
func TestAfterCutoverChecksShowTheReadSweep(t *testing.T) {
	v := &lcView{Agent: "a1", Job: "j1", FinalVerify: vsVerifyAfter, Steps: []lcStep{{ID: "drives", Marks: []lcDriveMark{{Letter: "e", State: "kept"}}, Drives: []lcDrive{{Letter: "D"}, {Letter: "E"}}}}}
	if got := strings.Join(acSweepDrives(v, nil, "a1", "j1"), ","); got != "E,D" {
		t.Fatalf("drives %s", got)
	}
	for _, mode := range []string{vsVerifyChanged, vsVerifyBefore, vsVerifyDowntime, ""} {
		w := *v
		w.FinalVerify = mode
		if d := acSweepDrives(&w, nil, "a1", "j1"); d != nil {
			t.Fatalf("%q started a read sweep: %v", mode, d)
		}
	}
	if acSweepDrives(v, nil, "a1", "other") != nil {
		t.Fatal("another job's cutover started a sweep")
	}
	rolled := *v
	rolled.RolledBack = time.Now()
	if acSweepDrives(&rolled, nil, "a1", "j1") != nil {
		t.Fatal("a rolled-back cutover started a sweep")
	}
	plan := &vsPlan{Job: "j1", Pairs: []vsPair{{Letter: "C", Dest: `C:\Moved server\C\`}, {Letter: "F"}}}
	if got := strings.Join(acSweepDrives(&lcView{Agent: "a1", Job: "j1", FinalVerify: vsVerifyAfter}, plan, "a1", "j1"), ","); got != "C" {
		t.Fatalf("plan drives %s", got)
	}
	if !acSweepStart(vsSweepStatus{State: "idle"}, false) || acSweepStart(vsSweepStatus{State: "done"}, false) || !acSweepStart(vsSweepStatus{State: "done"}, true) || acSweepStart(vsSweepStatus{State: "running"}, true) {
		t.Fatal("start rules")
	}
	f := acFacts{Answered: true, Address: "10.0.0.5:44390", Identity: "moved", SweepDrives: []string{"D", "E"}}
	row := func(f acFacts) acCheck {
		for _, c := range acEvaluate(f, nil) {
			if c.ID == "readsweep" {
				return c
			}
		}
		t.Fatalf("no read sweep row in %+v", acEvaluate(f, nil))
		return acCheck{}
	}
	cases := []struct {
		st     vsSweepStatus
		result string
		want   string
	}{
		{vsSweepStatus{State: "running", Drives: []string{"D", "E"}, Files: 1200, Bytes: 1 << 30}, "running", "Reading every copied file on D:, E:: 1200 files"},
		{vsSweepStatus{State: "done", Drives: []string{"D", "E"}, Files: 5000, Bytes: 2 << 30}, "pass", "Every copied file on D:, E: was read: 5000 files"},
		{vsSweepStatus{State: "done", Drives: []string{"D"}, Unreadable: 2, Samples: []string{`D:\a.mdf: Access is denied.`}}, "fail", `2 of the copied files could not be read on this server (D:\a.mdf`},
		{vsSweepStatus{State: "failed", Error: "the drive went offline"}, "fail", "The read of every copied file stopped: the drive went offline"},
	}
	for _, c := range cases {
		st := c.st
		f.Sweep, f.SweepErr = &st, ""
		r := row(f)
		if r.Result != c.result || !strings.Contains(r.Evidence, c.want) || r.Fix != "readsweep" {
			t.Errorf("%s: %+v", c.st.State, r)
		}
	}
	f.Sweep, f.SweepErr = nil, "not found"
	if r := row(f); r.Result != "warn" || !strings.Contains(r.Evidence, "could not start reading the copied files of D:, E: (not found)") {
		t.Fatalf("older agent %+v", r)
	}
	// The old server answering never shows a read of its own files.
	f.Identity, f.Sweep, f.SweepErr = "old", &vsSweepStatus{State: "done"}, ""
	for _, c := range acEvaluate(f, nil) {
		if c.ID == "readsweep" {
			t.Fatal("read sweep shown for the old server")
		}
	}
}

// Rule 422: a moved server that restarted minutes ago is starting, not failed.
func TestAMovedServerThatIsStillStartingIsNoFailure(t *testing.T) {
	now := time.Now()
	view := func(ago time.Duration) *lcView {
		return &lcView{Agent: "a1", Job: "j1", Steps: []lcStep{{ID: "restart", State: "done", StartedAt: now.Add(-ago)}}}
	}
	if !acStarting(view(5*time.Minute), "a1", "j1", now) || acStarting(view(time.Hour), "a1", "j1", now) ||
		acStarting(view(time.Minute), "a1", "j2", now) || acStarting(nil, "a1", "j1", now) || acStarting(&lcView{Agent: "a1", Job: "j1"}, "a1", "j1", now) {
		t.Fatal("wrong time")
	}
	c := acEvaluate(acFacts{AnswerErr: "timeout", Starting: true}, nil)
	if len(c) != 1 || c[0].Result != "running" || !strings.Contains(c[0].Evidence, "restarts once more") {
		t.Fatalf("%+v", c)
	}
}

// Rule 423: the console on another computer goes by the record the Target
// Service last reported, also when that was just before the restart.
func TestAStartingMovedServerIsSeenFromAnotherComputer(t *testing.T) {
	now := time.Now()
	row := func(v *lcView, ago time.Duration, reachable bool) []replTargetRow {
		return []replTargetRow{{ID: "other"}, {ID: "t1", Live: replTargetLive{Reachable: reachable, LastContact: now.Add(-ago), Info: &replTargetInfo{LiveCut: v}}}}
	}
	restarted := &lcView{Agent: "a1", Job: "j1", Done: true, Steps: []lcStep{{ID: "restart", State: "done", StartedAt: now.Add(-3 * time.Minute)}}}
	before := &lcView{Agent: "a1", Job: "j1", Running: true, Steps: []lcStep{{ID: "shutdown", State: "done"}, {ID: "restart"}}}
	copying := &lcView{Agent: "a1", Job: "j1", Running: true, Steps: []lcStep{{ID: "drives", State: "running"}, {ID: "shutdown"}}}
	rolled := &lcView{Agent: "a1", Job: "j1", Running: true, RolledBack: now, Steps: before.Steps}
	for _, c := range []struct {
		name string
		rows []replTargetRow
		job  string
		want bool
	}{
		{"restarted", row(restarted, 3*time.Minute, false), "j1", true},
		{"last heard before the restart", row(before, 3*time.Minute, false), "j1", true},
		{"long ago", row(before, time.Hour, false), "j1", false},
		{"still answering", row(before, time.Second, true), "j1", false},
		{"old server still on", row(copying, time.Minute, false), "j1", false},
		{"rolled back", row(rolled, time.Minute, false), "j1", false},
		{"another job", row(restarted, time.Minute, false), "j2", false},
		{"no target", nil, "j1", false},
	} {
		if _, got := acCutover(nil, c.rows, "a1", c.job, now); got != c.want {
			t.Errorf("%s: starting = %v", c.name, got)
		}
	}
	// The other facts of the checks come from the same record.
	v := &lcView{Agent: "a1", Job: "j1", FinalVerify: vsVerifyAfter, Steps: []lcStep{{ID: "drives", Marks: []lcDriveMark{{Letter: "D"}}}}}
	cut, _ := acCutover(nil, row(v, time.Hour, false), "a1", "j1", now)
	if got := acSweepDrives(cut, nil, "a1", "j1"); len(got) != 1 || got[0] != "D" {
		t.Fatalf("the read after the restart is skipped: %v", got)
	}
	// Rule 429: without the drives in that record, the target's plan names
	// them, and when nothing does the row says that the read did not run.
	bare := &lcView{Agent: "a1", Job: "j1", FinalVerify: vsVerifyAfter, Steps: []lcStep{{ID: "drives", State: "done"}}}
	rows := row(bare, time.Hour, false)
	rows[1].Live.Info.VolSyncPlan = &vsPlan{Agent: "a1", Job: "j1", Pairs: []vsPair{{Letter: "D", Dest: `E:\`}}}
	if got := acSweepDrives(bare, acDrivePlan(&vsPlan{Job: "other"}, rows, "a1", "j1"), "a1", "j1"); len(got) != 1 || got[0] != "D" {
		t.Fatalf("the target's plan was not used: %v", got)
	}
	if !acSweepWanted(bare, "a1", "j1") || acSweepWanted(&lcView{Agent: "a1", Job: "j1", FinalVerify: vsVerifyAfter}, "a1", "j1") || acSweepWanted(bare, "a1", "j2") {
		t.Fatal("wanted")
	}
	if c, ok := acSweepRow(acFacts{SweepWanted: true}); !ok || c.Result != "warn" || !strings.Contains(c.Evidence, "did not run") {
		t.Fatalf("a chosen read that did not run is not shown: %+v", c)
	}
	// This console's own newer record wins.
	own := &lcView{Agent: "a1", Job: "j1", Started: now}
	if cut, _ := acCutover(own, row(restarted, time.Minute, false), "a1", "j1", now); cut != own {
		t.Fatal("an older record of the target replaced this console's")
	}
}

func TestAServiceOfAStartingMovedServerIsNoFailure(t *testing.T) {
	result := func(starting bool, state, identity string) string {
		f := acFacts{Answered: true, Identity: identity, Starting: starting, Services: map[string]string{"mssql$reports": state}}
		if state == "" {
			f.Services = map[string]string{}
		}
		for _, c := range acEvaluate(f, []string{"MSSQL$REPORTS"}) {
			if c.ID == "svc:MSSQL$REPORTS" {
				return c.Result
			}
		}
		return "none"
	}
	for _, c := range []struct {
		starting        bool
		state, identity string
		want            string
	}{
		{true, "Stopped", "moved", "running"}, {true, "Pending or paused", "moved", "running"},
		{false, "Stopped", "moved", "fail"}, {true, "", "moved", "fail"},
		{true, "Running", "moved", "pass"}, {true, "Stopped", "old", "fail"},
	} {
		if got := result(c.starting, c.state, c.identity); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

// Rule 430: network error 26 is the lookup of the instance's name, not the
// instance, so it is no failure while the instance's service runs.
func TestAnInstanceThatCannotBeLookedUpIsAWarning(t *testing.T) {
	lookup := "a network-related error occurred (provider: SQL Network Interfaces, error: 26 - Error Locating Server/Instance Specified)"
	for _, c := range []struct{ instance, text, state, want string }{
		{`REH-SRC\REPORTS`, lookup, "Running", "warn"},
		{`REH-SRC\REPORTS`, lookup, "Stopped", "fail"},
		{`REH-SRC\REPORTS`, lookup, "", "fail"},
		{`REH-SRC`, lookup, "Running", "fail"},
		{`REH-SRC\REPORTS`, "error: 40 - Could not open a connection", "Running", "fail"},
		{`REH-SRC\REPORTS`, "error: 260", "Running", "fail"},
	} {
		f := acFacts{Answered: true, Identity: "moved", Services: map[string]string{"mssql$reports": c.state}, SQL: []acSQLResult{{Instance: c.instance, Text: c.text}}}
		got := ""
		for _, r := range acEvaluate(f, nil) {
			if strings.HasPrefix(r.ID, "sql:") {
				got = r.Result
			}
		}
		if got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

// A moved server notes a broken trust when it tried before its network was up;
// the second try's answer counts (rule 480).
func TestAcTrustSecondTryCounts(t *testing.T) {
	const noted = "DOMAIN corp.example.com\r\nFlags: 0\r\nTrusted DC Name \r\nTrusted DC Connection Status Status = 1311 0x51f ERROR_NO_LOGON_SERVERS\r\nThe command completed successfully\r\n"
	st, text := acTrustVerdict(noted + "Flags: b0 HAS_IP  HAS_TIMESERV\r\nTrusted DC Name \\\\DC01.corp.example.com\r\nTrusted DC Connection Status Status = 0 0x0 NERR_Success\r\nTrust Verification Status = 0 0x0 NERR_Success\r\nThe command completed successfully\r\n")
	if st != "ok" || !strings.Contains(text, "DC01") {
		t.Fatal(st, text)
	}
	st, text = acTrustVerdict(noted + "I_NetLogonControl failed: Status = 5 0x5 ERROR_ACCESS_DENIED\r\n")
	if st != "broken" || !strings.Contains(acTrustFix(text), "DNS servers") {
		t.Fatal(st, text)
	}
	if !strings.Contains(acTrustFix("Status = 1789 ERROR_TRUSTED_RELATIONSHIP_FAILURE"), "Reset the computer account") {
		t.Fatal("a broken account needs a reset")
	}
}

// Rule 701: while the old server goes off after its cutover, the checklist
// waits for the new one instead of showing every check as failed.
func TestAnOldServerOnItsWayOutIsNoFailure(t *testing.T) {
	now := time.Now()
	status := replJobStatus{State: replStateCutDone, Shutdown: &replShutdownPlan{Cutover: now, Due: now.Add(30 * time.Second)}}
	if !acLeaving(status, now) || acLeaving(status, now.Add(time.Hour)) || acLeaving(replJobStatus{State: replStateCutDone}, now) {
		t.Fatal("when it is on its way out")
	}
	status.Shutdown = &replShutdownPlan{Due: now, StillOn: now}
	if acLeaving(status, now) {
		t.Fatal("a server known to stay on is not on its way out")
	}
	f := acFacts{Answered: true, Identity: "old", Address: "192.0.2.20", Leaving: true}
	if rows := acEvaluate(f, []string{"W3SVC"}); len(rows) != 1 || rows[0].Result != "running" || rows[0].Fix != "" {
		t.Fatal("rows", rows)
	}
	f.Identity = "moved"
	for _, row := range acEvaluate(f, nil) {
		if row.Result == "running" {
			t.Fatal("the new server answered", row)
		}
	}
	f.Identity, f.Leaving = "old", false
	if rows := acEvaluate(f, nil); rows[0].Result != "fail" || rows[0].Fix != "cutover" {
		t.Fatal("an old server that stays on", rows)
	}
}

// Rule 724: a new server that is started from the copies, not by this
// console's cutover, is waited for as well.
func TestANewServerThatJustStartsIsNoFailure(t *testing.T) {
	now := time.Now()
	done := func(ago time.Duration) replJobStatus {
		return replJobStatus{State: replStateCutDone, CutoverAt: now.Add(-ago)}
	}
	for name, c := range map[string]struct {
		status replJobStatus
		heard  time.Time
		want   bool
	}{
		"just cut over":                 {done(time.Minute), time.Time{}, true},
		"old server heard a minute ago": {done(time.Hour), now.Add(-time.Minute), true},
		"long ago":                      {done(time.Hour), now.Add(-time.Hour), false},
		"not cut over":                  {replJobStatus{State: replStateIdle}, now, false},
		"time unknown":                  {replJobStatus{State: replStateCutDone}, time.Time{}, false},
	} {
		if got := acAwaited(c.status, c.heard, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	c := acEvaluate(acFacts{AnswerErr: "timeout", Awaited: true}, nil)
	if len(c) != 1 || c[0].Result != "running" || !strings.Contains(c[0].Evidence, "Start it if that is not done") {
		t.Fatalf("%+v", c)
	}
}
