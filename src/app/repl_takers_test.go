package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Rule 739: a cutover closes the server to clients before its last round also
// when its job names no service.

type takersFake struct {
	*replFakePlatform
	rows     []replServiceInfo
	refuse   string
	locked   int
	unlocked int
}

func (p *takersFake) CutoverServices() ([]replServiceInfo, error) { return p.rows, nil }
func (p *takersFake) StopServices(names []string, log func(string)) error {
	if p.refuse != "" && containsFold(names, p.refuse) {
		return errors.New("access denied")
	}
	return p.replFakePlatform.StopServices(names, log)
}
func (p *takersFake) ShareLocks() ([]replShareLock, error) {
	return []replShareLock{{Name: "Projects"}}, nil
}
func (p *takersFake) LockShares([]replShareLock, func(string)) (int, error) {
	p.locked++
	return 0, nil
}
func (p *takersFake) UnlockShares([]replShareLock, func(string)) error {
	p.unlocked++
	return nil
}

func TestReplTakers(t *testing.T) {
	rows := []replServiceInfo{
		{Name: "W3SVC", State: "Running", Dependents: []string{"Shop"}}, {Name: "Shop", State: "Running"},
		{Name: "FTPSVC", State: "Stopped"}, {Name: "SMTPSVC", Display: "Mail", State: "Running", Blocked: "Cannot be stopped."},
		{Name: "MSSQLSERVER", State: "Running"}, {Name: "Spooler", State: "Running"}, {Name: "Apache2.4", State: "Running"},
	}
	plan, refused := replTakers(rows, false)
	if !reflect.DeepEqual(plan, []string{"Shop", "W3SVC", "Apache2.4"}) || len(refused) != 1 || !strings.Contains(refused[0], "Mail") {
		t.Fatalf("plan %v refused %v", plan, refused)
	}
	if !replTaker("nginx.service") || replTaker("WAS") || replTaker("LanmanServer") {
		t.Fatal("the wrong services take data from clients")
	}
}

func takersAgent(t *testing.T, p *takersFake, spec replJobSpec) (*replAgent, *replJob, *[]string) {
	t.Helper()
	p.replFakePlatform = &replFakePlatform{}
	a, err := newReplAgent(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	job := &replJob{spec: spec, recovery: a.newServiceRecovery()}
	a.jobs[spec.ID] = job
	return a, job, &[]string{}
}

func TestStopTakersAndShares(t *testing.T) {
	p := &takersFake{rows: []replServiceInfo{{Name: "W3SVC", Display: "World Wide Web", State: "Running"}, {Name: "FTPSVC", State: "Running"}}, refuse: "FTPSVC"}
	a, job, lines := takersAgent(t, p, replJobSpec{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ShutdownAfterCutover: true})
	log := func(s string) { *lines = append(*lines, s) }
	if !a.holdsClients(job, job.spec) {
		t.Fatal("a job without services left the server open to clients")
	}
	if err := a.stopForCutover(context.Background(), job, nil, log); err != nil {
		t.Fatal(err)
	}
	if err := a.stopTakers(context.Background(), job, log); err != nil {
		t.Fatal(err)
	}
	if p.locked != 1 || !reflect.DeepEqual(p.stopped, []string{"W3SVC"}) || !reflect.DeepEqual(job.restoreNames(), []string{"W3SVC"}) {
		t.Fatalf("locked %d stopped %v restore %v", p.locked, p.stopped, job.restoreNames())
	}
	s := job.status.ServiceStop
	if s == nil || s.Total != 3 || s.Done != 3 || s.Failed != "" {
		t.Fatalf("steps %+v", s)
	}
	if !strings.Contains(strings.Join(*lines, "\n"), "FTPSVC did not stop") {
		t.Fatalf("a service that kept running was not told: %v", *lines)
	}
	// What an interrupted cutover held is given back after a restart.
	if !job.holdsSource() {
		t.Fatal("nothing to give back")
	}
	a.recoverJobServices(job, job.restoreNames(), log)
	if p.unlocked != 1 || !reflect.DeepEqual(p.started, []string{"W3SVC"}) || len(job.status.ShareLocks) != 0 {
		t.Fatalf("unlocked %d started %v", p.unlocked, p.started)
	}
}

func TestStopTakersOnlyWhenTheServerGoesOff(t *testing.T) {
	p := &takersFake{rows: []replServiceInfo{{Name: "W3SVC", State: "Running"}}}
	a, job, _ := takersAgent(t, p, replJobSpec{ID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"})
	if err := a.stopTakers(context.Background(), job, func(string) {}); err != nil || len(p.stopped) != 0 {
		t.Fatalf("stopped %v: %v", p.stopped, err)
	}
	job.liveAttempt = "one"
	if err := a.stopTakers(context.Background(), job, func(string) {}); err != nil || len(p.stopped) != 1 {
		t.Fatalf("stopped %v: %v", p.stopped, err)
	}
	job.status.Rehearsing = true
	if a.holdsClients(job, job.spec) {
		t.Fatal("a rehearsal closed the server to clients")
	}
}

// Rule 740: data drives first, logs last, and the whole list on request.
func TestReplLateList(t *testing.T) {
	late := &replLate{Since: time.Now(), Count: 7}
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		late.Names = append(late.Names, `D:\Shared\`+n+".txt")
	}
	list := replLateList(late)
	if len(list) != 7 || list[6] != "and 1 more" || len(late.Names) != 6 {
		t.Fatalf("list %v", list)
	}
	if got := acLateRows(late); len(got) != 1 || len(got[0].List) != 7 {
		t.Fatalf("row %+v", got)
	}
	late.Count, late.Names = 2, late.Names[:2]
	if replLateList(late) != nil {
		t.Fatal("a short list was repeated")
	}
	for path, minor := range map[string]bool{`D:\Shared\order.txt`: false, `C:\inetpub\logs\LogFiles\W3SVC1\u.log`: true, `C:\Windows\System32\winevt\Logs\System.evtx`: true, `C:\inetpub\wwwroot\upload\a.pdf`: false} {
		if replLateMinor(path) != minor {
			t.Fatalf("%s: %v", path, !minor)
		}
	}
}

// Rule 741: a drive set to Not copied is named.
func TestDriveLeftOutIsNamed(t *testing.T) {
	plan := &vsPlan{SystemMethod: "files", Pairs: []vsPair{{Letter: "C", System: true, Dest: `C:\SIMM`}, {Letter: "D"}}}
	if got := rdyLeftOutText(plan, replJobSpec{FilesOnly: true}); got != "D: is set to Not copied, so its files stay on the old server." {
		t.Fatal(got)
	}
	plan.Pairs[1].Dest = `D:\`
	if got := rdyLeftOutText(plan, replJobSpec{FilesOnly: true}); got != "" {
		t.Fatal(got)
	}
	disks := replJobSpec{Disks: []replDiskMap{{Source: "0"}}}
	plan = &vsPlan{SystemMethod: "vhdx", Pairs: []vsPair{{Letter: "C", System: true}, {Letter: "E"}}}
	if got := rdyLeftOutText(plan, disks); got != "" {
		t.Fatal(got) // its disk may be one of the job's
	}
	plan.Pairs[1].LeftOut = true
	if got := rdyLeftOutText(plan, disks); !strings.HasPrefix(got, "E: is set") || !strings.Contains(got, "sends its whole disk") {
		t.Fatal(got)
	}
	if b, _ := json.Marshal(acCheck{ID: "x"}); strings.Contains(string(b), "list") {
		t.Fatal(string(b))
	}
}

// Rule 742: the shutdown step keeps every file it leaves behind.
func TestLiveCutoverKeepsEveryLateFile(t *testing.T) {
	r := &lcRunner{view: &lcView{Steps: []lcStep{{ID: "final"}, {ID: "shutdown"}}}}
	r.warnFiles("shutdown", []string{`D:\a.txt`})
	if r.view.Steps[1].Warnings != nil {
		t.Fatal("files without a warning")
	}
	r.warn("shutdown", "C: late")
	r.warnFiles("shutdown", []string{`C:\inetpub\logs\u.log`, `C:\orders\1.txt`})
	r.warn("shutdown", "D: late")
	r.warnFiles("shutdown", lcLookPaths("d", []string{`x\run.log`, `x\b.txt`, `x\b.txt`}))
	want := []string{`D:\x\b.txt`, `C:\orders\1.txt`, `D:\x\run.log`, `C:\inetpub\logs\u.log`}
	if got := r.view.Steps[1].Warnings.Files; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

// Rule 743: leaving a drive out keeps what was proven of the others, and a
// new reading of the drives doesn't bring it back.
func TestDriveLeftOutStaysOut(t *testing.T) {
	at := time.Now().UTC()
	plan := &vsPlan{Agent: "a", Job: "j", Source: "OLD-01", SystemMethod: "files", Pairs: []vsPair{
		{Letter: "C", System: true, Dest: `C:\Moved`, State: "done", PassCount: 1, LastOK: at},
		{Letter: "D", Dest: `D:\`, State: "done", PassCount: 1, LastOK: at, UsedBytes: 1 << 30},
	}}
	for i := range plan.Pairs {
		p := &plan.Pairs[i]
		p.Receipt = vsNewPassReceipt(vsPassScope(plan, *p), *p, at.Add(-time.Minute), at, false, vsCursor{})
	}
	started := *plan
	started.Pairs = append([]vsPair(nil), plan.Pairs...)
	vsChooseDest(plan, &plan.Pairs[1], "")
	c, d := plan.Pairs[0], plan.Pairs[1]
	if !d.LeftOut || d.Dest != "" || d.Receipt != nil || !c.Receipt.matches(plan, c) {
		t.Fatalf("C: %+v D: %+v", c.Receipt, d)
	}
	if vsPassScopeAfter(&started, plan, c) != vsPassScope(plan, c) {
		t.Fatal("a pass that ran meanwhile proves nothing")
	}
	dests := []vsDest{{Path: `E:\`, TotalBytes: 1 << 40}}
	if got := vsSuggest(plan.Pairs, dests); got[1].Dest != "" {
		t.Fatalf("suggested again: %s", got[1].Dest)
	}
	next := *plan
	next.Pairs = append([]vsPair(nil), plan.Pairs...)
	next.Pairs[1].Dest, next.Pairs[1].LeftOut = `E:\`, false
	if got := vsFinalizeReadPlan(plan, &next, nil); got.Pairs[1].Dest != "" || !got.Pairs[1].LeftOut {
		t.Fatalf("read again: %+v", got.Pairs[1])
	}
	vsChooseDest(plan, &plan.Pairs[1], `D:\`)
	if plan.Pairs[1].LeftOut || !plan.Pairs[0].Receipt.matches(plan, plan.Pairs[0]) {
		t.Fatal("chosen again")
	}
}
