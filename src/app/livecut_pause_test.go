package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCutoverFindingsAreClassified(t *testing.T) {
	stopped := []string{"MSSQLSERVER", "AppSvc"}
	running := map[string]bool{"mms": true}
	cases := []struct {
		kind, path, want, owner string
		stopFix                 bool
	}{
		// The incident: an Acronis agent log rotated mid-check.
		{"vanished", `C:\ProgramData\Acronis\BackupAndRecovery\MMS\mms.0.log`, cfMinor, "MMS", true},
		{"new", `C:\ProgramData\Acronis\BackupAndRecovery\MMS\mms.log`, cfMinor, "MMS", true},
		{"changed", `D:\SQLData\sales.mdf`, cfBlocking, "MSSQLSERVER", false},
		{"changed", `C:\Windows\NTDS\ntds.dit`, cfBlocking, "NTDS", false},
		{"changed", `C:\Windows\NTDS\edb.log`, cfBlocking, "NTDS", false},
		{"notcopied", `E:\Shares\Finance\budget.xlsx`, cfBlocking, "", false},
		{"notcopied", `E:\Apps\Tool\debug.log`, cfMinor, "", false},
		{"changed", `E:\Shares\Finance\budget.xlsx`, cfMinor, "", false},
		{"acl", `E:\Shares\Finance\budget.xlsx`, cfMinor, "", false},
		{"rootacl", `E:\`, cfBlocking, "", false},
		{"type", `E:\Shares\link`, cfBlocking, "", false},
		{"read", `E:\Shares\locked.bin`, cfBlocking, "", false},
		{"changed", `C:\Windows\System32\winevt\Logs\System.evtx`, cfMinor, "EventLog", false},
	}
	for _, c := range cases {
		f := cfFinding("permissions:E", c.kind, c.path, "", nil, nil, stopped, running)
		if f.Severity != c.want || f.Owner != c.owner || f.Why == "" || f.ID == "" {
			t.Errorf("%s %s: got %s owner %q why %q", c.kind, c.path, f.Severity, f.Owner, f.Why)
		}
		hasFix := len(f.Fixes) == 1 && f.Fixes[0].ID == cfActStopService && f.Fixes[0].Service == "MMS"
		if hasFix != c.stopFix {
			t.Errorf("%s %s: stop fix %v, fixes %+v", c.kind, c.path, hasFix, f.Fixes)
		}
	}
	// A file of a service the cutover stopped is never minor.
	f := cfFinding("copy:D", "changed", `D:\App\Logs\x.log`, "", nil, nil, []string{"W3SVC"}, nil)
	if f.Severity != cfMinor {
		t.Fatalf("a log not owned by a stopped service: %s", f.Severity)
	}
	f = cfFinding("copy:D", "changed", `C:\inetpub\logs\LogFiles\W3SVC1\u_ex.log`, "", nil, nil, []string{"W3SVC"}, nil)
	if f.Severity != cfBlocking {
		t.Fatalf("a file of a stopped service: %s (%s)", f.Severity, f.Why)
	}
	// The same difference keeps its ID; another path gets another.
	a := cfFinding("copy:D", "changed", `D:\a.log`, "x", nil, nil, nil, nil)
	b := cfFinding("copy:D", "changed", `D:\a.log`, "y", nil, nil, nil, nil)
	c := cfFinding("copy:D", "changed", `D:\b.log`, "x", nil, nil, nil, nil)
	if a.ID != b.ID || a.ID == c.ID {
		t.Fatal("finding IDs are not stable")
	}
}

func TestCutoverCopyFindingsListEachFileAndTheDrive(t *testing.T) {
	plan := &vsPlan{Pairs: []vsPair{
		{Letter: "D", Dest: `D:\`, State: "failed", Failed: 3, Error: "2 files were not copied", FailedDetails: []vsFailedFile{
			{Path: `\\OLD\D$\ProgramData\Acronis\mms.log`, Reason: "in use", Code: "32"},
			{Path: `\\OLD\D$\Data\orders.db`, Reason: "in use", Code: "32"},
		}},
		{Letter: "E", Dest: `F:\`, Full: true},
		{Letter: "G", Dest: `G:\`, FinalOK: true},
	}}
	got := lcCopyFindings(plan, []string{"D", "E", "G"}, nil, nil)
	if len(got) != 4 {
		t.Fatalf("findings %+v", got)
	}
	if got[0].Severity != cfMinor || got[1].Severity != cfBlocking || got[2].Kind != "drive" || got[2].Severity != cfBlocking || got[3].Part != "copy:E" || got[3].Severity != cfBlocking {
		t.Fatalf("findings %+v", got)
	}
	if lcCopyPart(got) != "copy" || lcCopyPart(got[:1]) != "copy:D" {
		t.Fatal("copy part")
	}
	// Only the minor file left: a pause offers Continue anyway.
	p := cfNewPause("drives", "copy:D", "Final copy of D:", got[:1], time.Now())
	if !p.CanContinue || len(p.Services) != 1 || p.Services[0] != "MMS" || !strings.Contains(p.Summary, "Continue anyway") {
		t.Fatalf("pause %+v", p)
	}
	p = cfNewPause("drives", "copy", "Final copy", got, time.Now())
	if p.CanContinue || !strings.Contains(p.Summary, "must be fixed") {
		t.Fatalf("pause %+v", p)
	}
}

// lcPauseFake pauses the drives step with findings until told otherwise and
// records the checkpoint it got.
type lcPauseFake struct {
	lcFake
	findings []cutFinding
	cp       lcCheckpoint
}

func (f *lcPauseFake) SetCheckpoint(cp lcCheckpoint) { f.cp = cp }
func (f *lcPauseFake) FinalPass() error {
	f.calls = append(f.calls, "drives")
	if len(f.findings) > 0 && !cfAllAccepted(f.findings, f.cp.Accepted) {
		return &cutNeedsYou{Part: f.findings[0].Part, Summary: "needs you", Findings: f.findings}
	}
	return nil
}

func lcMinorFindings() []cutFinding {
	return []cutFinding{
		cfFinding("permissions:E", "vanished", `E:\ProgramData\Acronis\mms.0.log`, "", &cutFileFacts{Exists: false}, &cutFileFacts{Exists: true, Size: 10}, nil, map[string]bool{"mms": true}),
		cfFinding("permissions:E", "new", `E:\ProgramData\Acronis\mms.log`, "", &cutFileFacts{Exists: true, Size: 4}, &cutFileFacts{Exists: false}, nil, nil),
	}
}

func TestLiveCutoverPausesKeepsServicesStoppedAndSurvivesARestart(t *testing.T) {
	plan := lcTestPlan()
	file := filepath.Join(t.TempDir(), "livecut.json")
	var r lcRunner
	r.Attach(file, time.Now())
	if err := r.Begin("a1", "j1", plan, time.Now()); err != nil {
		t.Fatal(err)
	}
	f := &lcPauseFake{findings: lcMinorFindings()}
	f.cutDone = true
	var lines []string
	r.Run(f, func(s string) { lines = append(lines, s) }, time.Now)
	if got := strings.Join(f.calls, ","); got != "drives" {
		t.Fatalf("ran %s: a paused step must not go on to the shutdown", got)
	}
	v := r.View()
	if v.Running || v.Done || v.Paused == nil || v.Paused.Part != "permissions:E" || !v.Paused.CanContinue || v.Steps[1].State != cfStateNeedsYou {
		t.Fatalf("view %+v", v)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "mms.0.log") {
		t.Fatalf("the log does not list the findings: %v", lines)
	}
	if held, agent := r.Held(); !held || agent != "a1" {
		t.Fatal("a paused cutover must hold the agent")
	}
	// The application restarts: the pause is still there, not turned into
	// an interrupted step.
	var again lcRunner
	again.Attach(file, time.Now())
	w := again.View()
	if w == nil || w.Paused == nil || len(w.Paused.Findings) != 2 || w.Steps[1].State != cfStateNeedsYou || strings.Contains(w.Error, "application closed") {
		t.Fatalf("after restart %+v", w)
	}
	if again.Paused("a1", "j1") == nil || again.Paused("a1", "other") != nil {
		t.Fatal("Paused")
	}
}

func TestLiveCutoverContinueAnywayIsRecordedAndNeverOverridesABlockingFinding(t *testing.T) {
	plan := lcTestPlan()
	file := filepath.Join(t.TempDir(), "livecut.json")
	var r lcRunner
	r.Attach(file, time.Now())
	_ = r.Begin("a1", "j1", plan, time.Now())
	block := cfFinding("permissions:E", "rootacl", `E:\`, "", nil, nil, nil, nil)
	f := &lcPauseFake{findings: append(lcMinorFindings(), block)}
	f.cutDone = true
	r.Run(f, func(string) {}, time.Now)
	ids := []string{}
	for _, x := range f.findings {
		ids = append(ids, x.ID)
	}
	// Even a crafted request naming every finding cannot accept a blocking one.
	if _, err := r.Accept("a1", "j1", "permissions:E", ids, "ADMIN", "CONSOLE1", time.Now()); err == nil || !strings.Contains(err.Error(), "cannot be accepted") {
		t.Fatalf("blocking accepted: %v", err)
	}
	if err := lcValidateAction(r.Paused("a1", "j1"), lcActionRequest{Action: cfActContinue, Part: "permissions:E", Accept: ids}); err == nil {
		t.Fatal("the API validation let a blocking finding through")
	}
	if len(r.View().Overrides) != 0 {
		t.Fatal("a refused override was recorded")
	}

	// Only minor findings: a partial list is refused, the exact list accepted.
	var r2 lcRunner
	r2.Attach(filepath.Join(t.TempDir(), "livecut.json"), time.Now())
	_ = r2.Begin("a1", "j1", plan, time.Now())
	f2 := &lcPauseFake{findings: lcMinorFindings()}
	f2.cutDone = true
	r2.Run(f2, func(string) {}, time.Now)
	if _, err := r2.Accept("a1", "j1", "permissions:E", []string{f2.findings[0].ID}, "ADMIN", "CONSOLE1", time.Now()); err == nil {
		t.Fatal("a partial list was accepted")
	}
	if _, err := r2.Accept("a1", "j1", "shares", []string{f2.findings[0].ID, f2.findings[1].ID}, "ADMIN", "CONSOLE1", time.Now()); err == nil {
		t.Fatal("another part was accepted")
	}
	o, err := r2.Accept("a1", "j1", "permissions:E", []string{f2.findings[1].ID, f2.findings[0].ID}, `CORP\ADMIN`, "CONSOLE1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Accepted) != 2 || o.By != `CORP\ADMIN` || o.Console != "CONSOLE1" || o.Step != "drives" {
		t.Fatalf("override %+v", o)
	}
	text := cfOverrideText(o)
	if !strings.Contains(text, `CORP\ADMIN on CONSOLE1`) || !strings.Contains(text, "mms.0.log") || !strings.Contains(text, "Accepted discrepancy") {
		t.Fatalf("override text %q", text)
	}
	v := r2.View()
	var check lcCheck
	for _, c := range v.Steps[1].Checks {
		if c.ID == "permissions" && c.Letter == "E" {
			check = c
		}
	}
	if check.State != "passed" || !strings.Contains(check.Detail, "accepted") {
		t.Fatalf("the accepted check must pass and say so: %+v", v.Steps[1].Checks)
	}
	rows := acAcceptedRows(v, "a1", "j1")
	if len(rows) != 1 || rows[0].Result != "warn" || !strings.Contains(rows[0].Evidence, "mms.log") {
		t.Fatalf("after-cutover rows %+v", rows)
	}

	// Carry on: the next attempt keeps the override and goes on, running
	// only the paused step and the ones after it.
	if err := r2.Begin("a1", "j1", plan, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(r2.View().Overrides) != 1 {
		t.Fatal("the override was not carried to the next attempt")
	}
	f3 := &lcPauseFake{findings: lcMinorFindings()}
	f3.cutDone = true
	r2.Run(f3, func(string) {}, time.Now)
	if got := strings.Join(f3.calls, ","); got != "drives,shutdown,prepare,restart" || !r2.View().Done {
		t.Fatalf("after Continue anyway ran %s, view %+v", got, r2.View())
	}
	if !f3.cp.Accepted[f3.findings[0].ID] || len(f3.cp.Checks) == 0 {
		t.Fatalf("checkpoint %+v", f3.cp)
	}
	// The override survives in the record on disk.
	var reread lcRunner
	reread.Attach(r2.file, time.Now())
	if len(reread.View().Overrides) != 1 {
		t.Fatal("the override is not in livecut.json")
	}
}

func TestLiveCutoverRetryRunsOnlyThatPart(t *testing.T) {
	plan := lcTestPlan()
	var r lcRunner
	_ = r.Begin("a1", "j1", plan, time.Now())
	f := &lcPauseFake{findings: lcMinorFindings()}
	f.cutDone = true
	r.Run(f, func(string) {}, time.Now)
	// The checks that passed in the paused attempt are kept for the retry.
	r.setParts("drives", []lcDriveMark{{Letter: "D", State: "copied"}}, []lcCheck{{ID: "copy", State: "passed"}, {ID: "permissions", Letter: "D", State: "passed"}, {ID: "permissions", Letter: "E", State: cfStateNeedsYou}})
	_ = r.Begin("a1", "j1", plan, time.Now())
	f2 := &lcPauseFake{} // the log settled: nothing found now
	f2.cutDone = true
	r.Run(f2, func(string) {}, time.Now)
	if got := strings.Join(f2.calls, ","); got != "drives,shutdown,prepare,restart" {
		t.Fatalf("retry ran %s", got)
	}
	if len(f2.cp.Marks) != 1 || len(f2.cp.Checks) != 3 {
		t.Fatalf("the retry did not get the earlier parts: %+v", f2.cp)
	}
	if lcCheckNeeded(f2.cp.Checks, "permissions", "D") || !lcCheckNeeded(f2.cp.Checks, "permissions", "E") {
		t.Fatal("only the paused check runs again")
	}
	if r.View().Paused != nil {
		t.Fatal("the pause is cleared once the cutover carries on")
	}
}

func TestLiveCutoverActionsAreValidated(t *testing.T) {
	p := cfNewPause("drives", "permissions:E", "x", lcMinorFindings(), time.Now())
	if err := lcValidateAction(p, lcActionRequest{Action: cfActStopService, Service: "MMS"}); err != nil {
		t.Fatal(err)
	}
	if lcValidateAction(p, lcActionRequest{Action: cfActStopService, Service: "LanmanServer"}) == nil {
		t.Fatal("a service the findings do not name was stopped")
	}
	if lcValidateAction(p, lcActionRequest{Action: cfActStopService, Service: "SIMMReplicationAgent"}) == nil {
		t.Fatal("a protected service")
	}
	if lcValidateAction(p, lcActionRequest{Action: cfActRetry, Part: "shares"}) == nil {
		t.Fatal("another part")
	}
	if lcValidateAction(nil, lcActionRequest{Action: cfActRetry}) == nil || lcValidateAction(nil, lcActionRequest{Action: cfActRollBack}) != nil {
		t.Fatal("not paused")
	}
	if lcValidateAction(p, lcActionRequest{Action: "delete"}) == nil {
		t.Fatal("unknown action")
	}
	if lcLeaseRefusal(&replCutoverOwnerView{Console: "OPS-02"}) == "" || lcLeaseRefusal(&replCutoverOwnerView{Console: "OPS-02", You: true}) != "" || lcLeaseRefusal(&replCutoverOwnerView{Console: "OPS-02", Stale: true}) != "" || lcLeaseRefusal(nil) != "" {
		t.Fatal("lease refusal")
	}
	g := lcGatePause("swap", "Windows here cannot swap", errTest("boot.sdi missing"))
	need, ok := cfAsNeedsYou(g)
	if !ok || need.Findings[0].Severity != cfBlocking || need.Part != "swap" {
		t.Fatalf("gate pause %+v", g)
	}
}

type errTest string

func (e errTest) Error() string { return string(e) }

func TestCutoverAcceptedDiscrepancyIsInTheHistory(t *testing.T) {
	store := mhStoreForDir(t.TempDir())
	o := cutOverride{At: time.Now(), By: "ADMIN", Console: "C1", Step: "drives", Part: "permissions:E", Accepted: []cutAccepted{{ID: "x", Title: "t", Path: `E:\a.log`}}}
	v := lcView{Agent: "a1", Job: "j1", Started: time.Now().Add(-time.Minute), Finished: time.Now(), Done: true, Overrides: []cutOverride{o}, Steps: []lcStep{{ID: "drives", State: "done"}}}
	mhRecordLiveCut(store, lcHistoryEvent{View: v, Source: "OLD01", Mode: "files", Final: true})
	found := false
	for _, m := range store.List() {
		for _, c := range m.Cutovers {
			for _, e := range c.Errors {
				if e.Scope == "accepted" && strings.Contains(e.Message, `E:\a.log`) {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal("the accepted discrepancy is not in the migration history")
	}
}

func TestVMPlanCutoverFailureIsABlockingPause(t *testing.T) {
	now := time.Now()
	if mbCutoverNeedsYou("VM1", errTest("x"), time.Time{}, time.Time{}, false, nil, now) != nil {
		t.Fatal("a cutover that never reached its final round is not a pause")
	}
	p := mbCutoverNeedsYou("VM1", errTest("disk 0 did not verify"), now, now, false, &vmMoveResult{ShutDown: true}, now)
	if p == nil || p.CanContinue || p.Part != "vm-round" || p.Findings[0].Severity != cfBlocking || p.Findings[0].Evidence == "" {
		t.Fatalf("pause %+v", p)
	}
	if _, err := cfValidateAccept(p, "", []string{p.Findings[0].ID}); err == nil {
		t.Fatal("a VM disk that did not verify was accepted")
	}
}
