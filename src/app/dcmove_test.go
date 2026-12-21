package main

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// dcFakeHive is an offline SYSTEM hive in memory.
type dcFakeHive struct {
	keys     map[string]bool
	dwords   map[string]uint32
	strs     map[string]string
	failSet  bool
	dropSet  bool
	setCalls int
}

func newDCFakeHive(current uint32) *dcFakeHive {
	h := &dcFakeHive{keys: map[string]bool{"Select": true}, dwords: map[string]uint32{}, strs: map[string]string{}}
	if current != 0 {
		h.dwords[`select|current`] = current
	}
	return h
}

func (h *dcFakeHive) k(path, name string) string { return strings.ToLower(path + "|" + name) }
func (h *dcFakeHive) KeyExists(path string) bool { return h.keys[path] }
func (h *dcFakeHive) GetDWORD(path, name string) (uint32, bool, error) {
	v, ok := h.dwords[h.k(path, name)]
	return v, ok, nil
}
func (h *dcFakeHive) GetString(path, name string) (string, bool, error) {
	v, ok := h.strs[h.k(path, name)]
	return v, ok, nil
}
func (h *dcFakeHive) SetDWORD(path, name string, v uint32) error {
	h.setCalls++
	if h.failSet {
		return errors.New("access denied")
	}
	if !h.dropSet {
		h.dwords[h.k(path, name)] = v
	}
	return nil
}

func (h *dcFakeHive) DeleteValue(path, name string) error {
	if h.failSet {
		return errors.New("access denied")
	}
	if !h.dropSet {
		delete(h.dwords, h.k(path, name))
	}
	return nil
}

func (h *dcFakeHive) asDC(cs string) *dcFakeHive {
	h.keys[cs] = true
	h.keys[cs+`\Services\NTDS\Parameters`] = true
	h.strs[h.k(cs+`\Services\NTDS\Parameters`, "DSA Database file")] = `C:\Windows\NTDS\ntds.dit`
	return h
}

func TestDCPrepareSetsRestoredFlagInCurrentControlSet(t *testing.T) {
	h := newDCFakeHive(2).asDC("ControlSet002")
	h.keys["ControlSet001"] = true
	h.keys[`ControlSet001\Services\NTDS\Parameters`] = true
	r, err := dcPrepareHive(h)
	if err != nil || !r.IsDC || !r.Set || !r.Verified || r.ControlSet != "ControlSet002" {
		t.Fatalf("%+v %v", r, err)
	}
	if v := h.dwords[h.k(`ControlSet002\Services\NTDS\Parameters`, dcRestoredValue)]; v != 1 {
		t.Fatalf("flag not written in the current control set: %d", v)
	}
	if _, ok := h.dwords[h.k(`ControlSet001\Services\NTDS\Parameters`, dcRestoredValue)]; ok {
		t.Fatal("wrote into a control set Select\\Current does not name")
	}
	if !strings.Contains(r.Note, "read it back") {
		t.Fatalf("note: %s", r.Note)
	}
	// Idempotent: a second run only reads.
	calls := h.setCalls
	r, err = dcPrepareHive(h)
	if err != nil || !r.AlreadySet || r.Set || h.setCalls != calls {
		t.Fatalf("second run %+v %v (%d sets)", r, err, h.setCalls)
	}
}

func TestDCPrepareLeavesMemberServersAlone(t *testing.T) {
	h := newDCFakeHive(1)
	h.keys["ControlSet001"] = true
	r, err := dcPrepareHive(h)
	if err != nil || r.IsDC || h.setCalls != 0 {
		t.Fatalf("no NTDS: %+v %v", r, err)
	}
	// AD DS binaries installed but never promoted: no database.
	h.keys[`ControlSet001\Services\NTDS\Parameters`] = true
	r, err = dcPrepareHive(h)
	if err != nil || r.IsDC || h.setCalls != 0 || !strings.Contains(r.Note, "no directory database") {
		t.Fatalf("unpromoted: %+v %v", r, err)
	}
	// A working directory alone counts as a DC.
	h.strs[h.k(`ControlSet001\Services\NTDS\Parameters`, "DSA Working Directory")] = `D:\NTDS`
	if r, err = dcPrepareHive(h); err != nil || !r.IsDC || !r.Set {
		t.Fatalf("working directory: %+v %v", r, err)
	}
}

func TestDCPrepareFailsLoudly(t *testing.T) {
	if _, err := dcPrepareHive(newDCFakeHive(0)); err == nil {
		t.Fatal("no Select\\Current must fail")
	}
	h := newDCFakeHive(3)
	if _, err := dcPrepareHive(h); err == nil || !strings.Contains(err.Error(), "ControlSet003") {
		t.Fatalf("missing control set: %v", err)
	}
	h = newDCFakeHive(1).asDC("ControlSet001")
	h.failSet = true
	if r, err := dcPrepareHive(h); err == nil || !r.IsDC {
		t.Fatalf("write failure: %+v %v", r, err)
	}
	h = newDCFakeHive(1).asDC("ControlSet001")
	h.dropSet = true
	if r, err := dcPrepareHive(h); err == nil || !strings.Contains(err.Error(), "read back") || r.Verified {
		t.Fatalf("read-back failure: %+v %v", r, err)
	}
	// Select\Default when Current is missing.
	h = newDCFakeHive(0).asDC("ControlSet001")
	h.dwords[`select|default`] = 1
	if r, err := dcPrepareHive(h); err != nil || !r.Set {
		t.Fatalf("default: %+v %v", r, err)
	}
}

const dcSampleReplSummary = `Replication Summary Start Time: 2026-12-16 10:15:02

Beginning data collection for replication summary, this may take awhile:
  ....


Source DSA          largest delta    fails/total %%   error
 PCRODAPP1                 12m:03s    0 /   5    0
 PCRODBROCNEW           01h:02m:41s    2 /   5   40  (1722) The RPC server is unavailable.


Destination DSA     largest delta    fails/total %%   error
 PCRODAPP1              01h:02m:41s    2 /   5   40  (1722) The RPC server is unavailable.
 PCRODBROCNEW              12m:03s    0 /   5    0


Experienced the following operational errors trying to retrieve replication information:
          58 - pcrodold.pcrod.mass
`

const dcSampleReplOK = `Replication Summary Start Time: 2026-12-16 11:00:00

Beginning data collection for replication summary, this may take awhile:
  .....


Quelle-DSA          Größtes Delta    Fehler/Gesamt %%   Fehler
 PCRODAPP1                    :42s    0 /   5    0
 PCRODBROCNEW              04m:10s    0 /   5    0


Ziel-DSA            Größtes Delta    Fehler/Gesamt %%   Fehler
 PCRODAPP1                 04m:10s    0 /   5    0
 PCRODBROCNEW                 :42s    0 /   5    0
`

func TestDCParseReplSummary(t *testing.T) {
	s := dcParseReplSummary(dcSampleReplSummary)
	if len(s.Source) != 2 || len(s.Destination) != 2 {
		t.Fatalf("rows %+v", s)
	}
	if s.Fails != 4 || s.Total != 20 || s.LargestDelta != time.Hour+2*time.Minute+41*time.Second || s.LargestRaw != "01h:02m:41s" {
		t.Fatalf("summary %+v", s)
	}
	if s.Source[1].Error == "" || !strings.Contains(s.Source[1].Error, "1722") {
		t.Fatalf("error %+v", s.Source[1])
	}
	if len(s.OpErrors) != 1 || !strings.Contains(s.OpErrors[0], "pcrodold") {
		t.Fatalf("op errors %v", s.OpErrors)
	}
	ok := dcParseReplSummary(dcSampleReplOK)
	if ok.Fails != 0 || ok.Total != 20 || len(ok.Source) != 2 || len(ok.Destination) != 2 || ok.LargestRaw != "04m:10s" {
		t.Fatalf("localized %+v", ok)
	}
	if d, over, okd := dcParseDelta(">60 days"); !okd || !over || d != 60*24*time.Hour {
		t.Fatal(">60 days")
	}
	if d, _, okd := dcParseDelta("5d.01h:20m:15s"); !okd || d != 5*24*time.Hour+time.Hour+20*time.Minute+15*time.Second {
		t.Fatal("days")
	}
}

const dcSampleDcdiag = `
Directory Server Diagnosis

Performing initial setup:
   Trying to find home server...
   Home Server = PCRODBROCNEW
   * Identified AD Forest.
   Done gathering initial info.

Doing initial required tests

   Testing server: Default-First-Site-Name\PCRODBROCNEW
      Starting test: Connectivity
         ......................... PCRODBROCNEW passed test Connectivity

Doing primary tests

   Testing server: Default-First-Site-Name\PCRODBROCNEW
      Starting test: Advertising
         ......................... PCRODBROCNEW passed test Advertising
      Starting test: NetLogons
         ......................... PCRODBROCNEW passed test NetLogons
      Starting test: SysVolCheck
         ......................... PCRODBROCNEW failed test SysVolCheck
      Starting test: KnowsOfRoleHolders
         ......................... PCRODBROCNEW failed test KnowsOfRoleHolders

   Running partition tests on : ForestDnsZones

   Running enterprise tests on : pcrod.mass
      Starting test: LocatorCheck
         ......................... pcrod.mass passed test LocatorCheck
`

func TestDCParseDcdiag(t *testing.T) {
	tests := dcParseDcdiag(dcSampleDcdiag)
	if len(tests) != 6 {
		t.Fatalf("%+v", tests)
	}
	var failed []string
	for _, x := range tests {
		if !x.Passed {
			failed = append(failed, x.Test)
		}
	}
	if strings.Join(failed, ",") != "SysVolCheck,KnowsOfRoleHolders" || tests[5].Target != "pcrod.mass" {
		t.Fatalf("%+v", tests)
	}
}

func TestDCSysvolStateAndInvocation(t *testing.T) {
	ev := func(log string, id int, at string) dcEvent { return dcEvent{Log: log, ID: id, Time: at} }
	if s, _ := dcSysvolState(nil); s != "unknown" {
		t.Fatal(s)
	}
	waiting := []dcEvent{ev("DFS Replication", 4614, "2026-12-16T10:01:00.1234567Z")}
	if s, _ := dcSysvolState(waiting); s != "waiting" {
		t.Fatal(s)
	}
	if s, _ := dcSysvolState(append(waiting, ev("DFS Replication", 4604, "2026-12-16T10:09:00Z"))); s != "ready" {
		t.Fatal(s)
	}
	if s, at := dcSysvolState(append(waiting, ev("DFS Replication", 4602, "2026-12-16T10:12:00Z"))); s != "ready" || at.Minute() != 12 {
		t.Fatal(s)
	}
	// A wait logged after an earlier success (a DFSR restart) waits again.
	if s, _ := dcSysvolState([]dcEvent{ev("DFS Replication", 4604, "2026-12-16T09:00:00Z"), ev("DFS Replication", 4614, "2026-12-16T10:00:00Z")}); s != "waiting" {
		t.Fatal(s)
	}
	// Rule 313: the clock was set back 5 hours between 4614 and 4604, so
	// by time 4604 came first; the record numbers order them.
	stepped := []dcEvent{{Log: "DFS Replication", ID: 4614, Time: "2026-12-17T02:22:00Z", Record: 40}, {Log: "DFS Replication", ID: 4604, Time: "2026-12-16T21:25:19Z", Record: 41}}
	if s, at := dcSysvolState(stepped); s != "ready" || at.Hour() != 21 {
		t.Fatal(s, at)
	}
	stepped[1].Record = 39
	if s, _ := dcSysvolState(stepped); s != "waiting" {
		t.Fatal(s)
	}
	// One event without a record (an older report): by time.
	stepped[1].Record = 0
	if s, _ := dcSysvolState(stepped); s != "waiting" {
		t.Fatal(s)
	}
	// Directory Service events never count for SYSVOL.
	if s, _ := dcSysvolState([]dcEvent{ev("Directory Service", 4614, "2026-12-16T10:00:00Z")}); s != "unknown" {
		t.Fatal(s)
	}
	msg := "The invocationID attribute for this directory server has been changed. The highest update sequence number at the time the backup was created is as follows:\n\nInvocationID attribute (old value):\n1b8e4f3a-2c1d-4e5f-9a8b-7c6d5e4f3a2b\nInvocationID attribute (new value):\n9f8e7d6c-5b4a-4321-8765-0fedcba98765\nUpdate sequence number:\n812345"
	ok, old, now, _ := dcInvocationChange([]dcEvent{{Log: "Directory Service", ID: 1109, Time: "2026-12-16T10:00:05Z", Message: msg}})
	if !ok || old != "1b8e4f3a-2c1d-4e5f-9a8b-7c6d5e4f3a2b" || now != "9f8e7d6c-5b4a-4321-8765-0fedcba98765" {
		t.Fatalf("%v %s %s", ok, old, now)
	}
	if ok, _, _, _ := dcInvocationChange(waiting); ok {
		t.Fatal("no 1109")
	}
}

func TestDCStaleRecordsFindAPIPAAndOldNICs(t *testing.T) {
	got := dcStaleRecords([]string{"172.16.1.20", "169.254.12.7", "172.16.1.99", "172.16.1.20", "fe80::1"}, []string{"172.16.1.20"})
	if len(got) != 2 || got[0].IP != "169.254.12.7" || !strings.Contains(got[0].Why, "APIPA") || got[1].IP != "172.16.1.99" {
		t.Fatalf("%+v", got)
	}
	// No local addresses known: only APIPA counts.
	if got := dcStaleRecords([]string{"172.16.1.99", "169.254.1.1"}, nil); len(got) != 1 || got[0].IP != "169.254.1.1" {
		t.Fatalf("%+v", got)
	}
	if !dcIsAPIPA("169.254.0.1") || dcIsAPIPA("169.255.0.1") || dcIsAPIPA("bogus") {
		t.Fatal("apipa")
	}
	text := dcStaleText("pcrodbrocnew.pcrod.mass", "pcrod.mass", got)
	if !strings.Contains(text, "dnscmd /recorddelete pcrod.mass pcrodbrocnew A 169.254.12.7 /f") {
		t.Fatal(text)
	}
	f := &lrFacts{Computer: "PCRODBROCNEW", DC: &lrDC{Domain: "pcrod.mass", SelfRead: true, SelfRecords: []string{"172.16.1.20", "169.254.12.7"}, Local: []string{"172.16.1.20"}}}
	ch := dcDNSRemovals(f)
	if len(ch) != 1 || ch[0].Op != "remove" || ch[0].Type != "A" || ch[0].Zone != "pcrod.mass" || ch[0].Name != "pcrodbrocnew" || ch[0].Data != "169.254.12.7" {
		t.Fatalf("%+v", ch)
	}
}

func dcTestFacts(others ...string) *lrFacts {
	dcs := append([]string{"PCRODBROCNEW.pcrod.mass"}, others...)
	f := &lrFacts{Checked: time.Now(), Computer: "PCRODBROCNEW", DomainDC: true, Domain: "pcrod.mass",
		Services: []lrService{{Name: "NTDS", State: "Running"}, {Name: "DFSR", State: "Running"}},
		DC: &lrDC{Domain: "pcrod.mass", SysvolReady: true, SharesSysvol: true, SharesNetlogon: true, Replication: "DFSR", DCs: dcs, DCsRead: true,
			SelfName: "pcrodbrocnew.pcrod.mass", SelfRead: true, SelfRecords: []string{"172.16.1.20"}, Local: []string{"172.16.1.20"}}}
	for _, o := range others {
		f.DC.DCHosts = append(f.DC.DCHosts, dcmHost{Name: o, Addrs: []string{"172.16.1.61"}})
	}
	return f
}

func dcFind(checks []rdyCheck, id string) *rdyCheck {
	for i := range checks {
		if checks[i].ID == id {
			return &checks[i]
		}
	}
	return nil
}

func TestDCReadinessSoleAndMultiple(t *testing.T) {
	// Several DCs: non-authoritative sync from a named partner with its address.
	multi := dcTestFacts("PCRODAPP1.pcrod.mass")
	multi.DC.PDC = "PCRODAPP1.pcrod.mass"
	checks := lrReadiness(lrInput{Facts: multi, Now: time.Now(), Spec: replJobSpec{ShutdownAfterCutover: true}})
	c := dcFind(checks, "role-dc-sysvolsync")
	if c == nil || c.Status != rdyPass || !strings.Contains(c.Detail, "non-authoritatively") || !strings.Contains(c.Detail, "PCRODAPP1.pcrod.mass (172.16.1.61)") {
		t.Fatalf("multi %+v", c)
	}
	p := dcFind(checks, "role-dc-partners")
	if p == nil || !strings.Contains(p.Detail, "172.16.1.61") || !strings.Contains(p.Detail, "PDC emulator is PCRODAPP1") {
		t.Fatalf("partners %+v", p)
	}
	if u := dcFind(checks, "role-dc-usn"); u == nil || !strings.Contains(u.Detail, "MIGRATED - DO NOT POWER ON") || !strings.Contains(u.Detail, dcRestoredValue) {
		t.Fatalf("usn %+v", u)
	}
	// Only DC: the option is on by default and can be turned off.
	sole := dcTestFacts()
	c = dcFind(lrReadiness(lrInput{Facts: sole, Now: time.Now()}), "role-dc-sysvolsync")
	if c == nil || c.Status != rdyPass || c.Action != "dcsysvoloff" || !strings.Contains(c.Title, "(only DC): on") || !strings.Contains(c.Detail, "msDFSR-Options=1") {
		t.Fatalf("sole on %+v", c)
	}
	c = dcFind(lrReadiness(lrInput{Facts: sole, Now: time.Now(), SysvolAuthOff: true}), "role-dc-sysvolsync")
	if c == nil || c.Status != rdyWarn || c.Action != "dcsysvolon" {
		t.Fatalf("sole off %+v", c)
	}
	if !dcSoleFor(sole) || dcSoleFor(multi) {
		t.Fatal("dcSoleFor")
	}
	// Unknown DCs: never assumed sole.
	unk := dcTestFacts()
	unk.DC.DCsRead = false
	if c = dcFind(lrReadiness(lrInput{Facts: unk, Now: time.Now()}), "role-dc-sysvolsync"); c == nil || c.Status != rdyUnknown || dcSoleFor(unk) {
		t.Fatalf("unknown %+v", c)
	}
	// Stale self records warn with the exact record.
	stale := dcTestFacts("PCRODAPP1.pcrod.mass")
	stale.DC.SelfRecords = []string{"172.16.1.20", "169.254.3.4"}
	if c = dcFind(lrReadiness(lrInput{Facts: stale, Now: time.Now()}), "role-dc-dnsself"); c == nil || c.Status != rdyWarn || !strings.Contains(c.Detail, "169.254.3.4") {
		t.Fatalf("stale %+v", c)
	}
}

func dcFindAC(checks []acCheck, id string) *acCheck {
	for i := range checks {
		if checks[i].ID == "role:"+id {
			return &checks[i]
		}
	}
	return nil
}

func TestDCAfterCutoverRows(t *testing.T) {
	before := dcTestFacts()
	after := dcTestFacts()
	after.DC.NetSharesRead = true
	after.DC.NetShares = []string{"SYSVOL"}
	after.DC.SelfRecords = []string{"172.16.1.20", "169.254.9.9"}
	after.DC.Move = &dcmHealth{OthersRead: true, Events: []dcEvent{{Log: "DFS Replication", ID: 4614, Time: "2026-12-16T10:01:00Z"}}, Auth: dcAuthState{Wanted: true, State: "failed", Message: "DFS Replication did not log 4602 within 10 minutes."}}
	rows := lrAfter(before, after, nil)
	if r := dcFindAC(rows, "dc-netshare"); r == nil || r.Result != "fail" || !strings.Contains(r.Evidence, "NETLOGON") {
		t.Fatalf("netshare %+v", r)
	}
	if r := dcFindAC(rows, "dc-dfsr"); r == nil || r.Result != "fail" || r.Fix != "dcsysvol" || !strings.Contains(r.Evidence, "failed") {
		t.Fatalf("dfsr sole %+v", r)
	}
	if r := dcFindAC(rows, "dc-dnsself"); r == nil || r.Result != "fail" || r.Fix != "dcdns" {
		t.Fatalf("dns %+v", r)
	}
	if r := dcFindAC(rows, "dc-repl"); r == nil || r.Result != "pass" {
		t.Fatalf("sole repl %+v", r)
	}
	if r := dcFindAC(rows, "dc-invocation"); r == nil || r.Result != "warn" {
		t.Fatalf("invocation %+v", r)
	}
	// With a partner: waiting is a warning without the authoritative fix,
	// and the replication summary and dcdiag are read.
	after.DC.Move.Others = []string{"PCRODAPP1"}
	after.DC.Move.ReplSummary = dcSampleReplSummary
	after.DC.Move.Dcdiag = dcSampleDcdiag
	after.DC.Move.Events = append(after.DC.Move.Events, dcEvent{Log: "Directory Service", ID: 1109, Time: "2026-12-16T10:00:05Z", Message: "old 1b8e4f3a-2c1d-4e5f-9a8b-7c6d5e4f3a2b new 9f8e7d6c-5b4a-4321-8765-0fedcba98765"})
	rows = lrAfter(dcTestFacts("PCRODAPP1.pcrod.mass"), after, nil)
	if r := dcFindAC(rows, "dc-dfsr"); r == nil || r.Result != "warn" || r.Fix != "" {
		t.Fatalf("dfsr multi %+v", r)
	}
	if r := dcFindAC(rows, "dc-repl"); r == nil || r.Result != "fail" || !strings.Contains(r.Evidence, "1722") || !strings.Contains(r.Evidence, "01h:02m:41s") {
		t.Fatalf("repl %+v", r)
	}
	if r := dcFindAC(rows, "dc-dcdiag"); r == nil || r.Result != "fail" || !strings.Contains(r.Evidence, "SysVolCheck") {
		t.Fatalf("dcdiag %+v", r)
	}
	if r := dcFindAC(rows, "dc-invocation"); r == nil || r.Result != "pass" || !strings.Contains(r.Evidence, "9f8e7d6c") {
		t.Fatalf("invocation %+v", r)
	}
	// Ready, clean.
	after.DC.Move.Events = []dcEvent{{Log: "DFS Replication", ID: 4614, Time: "2026-12-16T10:01:00Z"}, {Log: "DFS Replication", ID: 4604, Time: "2026-12-16T10:08:00Z"}}
	after.DC.Move.ReplSummary = dcSampleReplOK
	after.DC.NetShares = []string{"SYSVOL", "NETLOGON"}
	after.DC.SelfRecords = []string{"172.16.1.20"}
	rows = lrAfter(dcTestFacts("PCRODAPP1.pcrod.mass"), after, nil)
	for _, id := range []string{"dc-netshare", "dc-dfsr", "dc-repl", "dc-dnsself"} {
		if r := dcFindAC(rows, id); r == nil || r.Result != "pass" {
			t.Fatalf("%s %+v", id, r)
		}
	}
	// No report yet.
	after.DC.Move = nil
	if r := dcFindAC(lrAfter(before, &lrFacts{Computer: "X", DomainDC: true, Services: after.Services, DC: &lrDC{}}, nil), "dc-move"); r != nil {
		t.Fatalf("older agent %+v", r)
	}
	if r := dcFindAC(lrAfter(before, after, nil), "dc-move"); r == nil || r.Result != "warn" {
		t.Fatalf("no report %+v", r)
	}
}

// The prepare scripts set the flag in the current control set, read it
// back, never unload late, and the first-start step keeps to built-in tools.
func TestDCMoveScripts(t *testing.T) {
	sw, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	s := string(sw)
	for _, want := range []string{"function Set-RestoredDirectory", "$script:DcResult = Set-RestoredDirectory", "did not read back as 1", "Add-DcMoveFiles $Root $DcFiles", "$in.dcMove", "Complete-DcMove\\.cmd"} {
		if !strings.Contains(s, want) {
			t.Errorf("Switch-ToCopy.ps1 lacks %s", want)
		}
	}
	// The DC flag is written inside Set-BootDrivers' try, whose finally unloads the hive.
	i, j, k := strings.Index(s, "$script:DcResult = Set-RestoredDirectory"), strings.Index(s, "function Set-BootDrivers"), strings.Index(s, "('HKLM\\' + $hiveName))")
	if i < j || k < i {
		t.Error("the DC flag is not written inside the loaded hive's try/finally")
	}
	rc, _ := os.ReadFile("Repair-ConvertedDisk.ps1")
	if !strings.Contains(string(rc), "Set-RecordedValue $changes $system $ntds 'Database restored from backup' 1") {
		t.Error("Repair-ConvertedDisk.ps1 does not set the restored flag")
	}
	cd, err := os.ReadFile("Complete-DcMove.ps1")
	if err != nil {
		t.Fatal(err)
	}
	c := string(cd)
	for _, want := range []string{"msDFSR-Options', 1", "msDFSR-Enabled', $false", "msDFSR-Enabled', $true", "dfsrdiag.exe' @('pollad')", "Wait-DfsrEvent 4602", "Other domain controllers exist", "repadmin.exe' @('/replsummary')", "dcdiag.exe", "DCMOVE-RESULT"} {
		if !strings.Contains(c, want) {
			t.Errorf("Complete-DcMove.ps1 lacks %s", want)
		}
	}
	for _, never := range []string{"-EncodedCommand", "Invoke-Expression", "Bypass", "Install-", "vssadmin", "wmic"} {
		if strings.Contains(c, never) {
			t.Errorf("Complete-DcMove.ps1 uses %s", never)
		}
	}
	// Rule 358: Get-OtherDcs gives one name per object and every caller
	// wraps it in @(), so no list nests in a list. Lab run 3 found the
	// report's others as [["NEWDC2"]] and a sole DC counting one other DC.
	if strings.Contains(c, "return , $others") {
		t.Error("Get-OtherDcs returns its list as one object again")
	}
	for i := strings.Index(c, "Get-OtherDcs"); i >= 0; {
		if !strings.HasPrefix(c[i-len("function "):], "function ") && !strings.HasSuffix(c[:i], "@(") {
			t.Errorf("Get-OtherDcs called without @() near %q", c[i-30:i+12])
		}
		next := strings.Index(c[i+1:], "Get-OtherDcs")
		if next < 0 {
			break
		}
		i += next + 1
	}
}

// Rule 358: a report written by an older first-start script, with the other
// DCs nested in a list, still reads; the moved DC's own report is not lost.
func TestDCHealthReadsNestedOthers(t *testing.T) {
	for raw, want := range map[string]string{
		`{"at":"x","othersRead":true,"others":[["NEWDC2"]]}`:          "NEWDC2",
		`{"at":"x","othersRead":true,"others":["DC2","DC3"]}`:         "DC2,DC3",
		`{"at":"x","othersRead":true,"others":[[]]}`:                  "",
		`{"at":"x","othersRead":true,"others":[["DC2","DC3"],"DC4"]}`: "DC2,DC3,DC4",
	} {
		var h dcmHealth
		if err := json.Unmarshal([]byte(raw), &h); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got := strings.Join(h.Others, ","); got != want {
			t.Errorf("%s: others %q, want %q", raw, got, want)
		}
	}
}

// Rule 313: the restored flag makes Windows restart once at the moved DC's
// first start (DC lab runs 1 and 2, with and without a VM-Generation ID),
// so it stays off only where the VM-Generation ID safeguard is proven to
// renew the DC's identity; every missing proof keeps the flag.
func TestDCRestoreUsesGenIDSafeguardOnlyWhenProven(t *testing.T) {
	proven := func() (*dcFakeHive, dcSafeguardInput) {
		h := newDCFakeHive(1).asDC("ControlSet001")
		h.keys[`ControlSet001\Services\gencounter`] = true
		h.dwords[h.k(`ControlSet001\Services\gencounter`, "Start")] = 3
		h.keys[`ControlSet001\Enum\ACPI\MSFT1002\0`] = true
		h.strs[h.k(`ControlSet001\Enum\ACPI\MSFT1002\0`, "Service")] = "gencounter"
		return h, dcSafeguardInput{Target: dcGenIDHere{Running: true, Devices: []string{`ACPI\MSFT1002\0`}}, SourceRunning: true, SourceKnown: true}
	}
	params := `ControlSet001\Services\NTDS\Parameters`
	h, in := proven()
	r, err := dcPrepareHiveFor(h, &in)
	if err != nil || r.Method != "genid" || r.Set || !r.Verified || h.setCalls != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, ok := h.dwords[h.k(params, dcRestoredValue)]; ok {
		t.Fatal("the flag was set although the safeguard is proven")
	}
	// A flag an earlier Prepare set is taken out.
	h, in = proven()
	h.dwords[h.k(params, dcRestoredValue)] = 1
	if r, err = dcPrepareHiveFor(h, &in); err != nil || r.Method != "genid" || !r.Removed {
		t.Fatalf("%+v %v", r, err)
	}
	if _, ok := h.dwords[h.k(params, dcRestoredValue)]; ok {
		t.Fatal("the earlier flag stayed")
	}
	// A removal that does not stick fails Prepare.
	h, in = proven()
	h.dwords[h.k(params, dcRestoredValue)] = 1
	h.dropSet = true
	if _, err = dcPrepareHiveFor(h, &in); err == nil {
		t.Fatal("a flag that could not be taken out passed")
	}
	// Each missing proof keeps the flag.
	for name, spoil := range map[string]func(h *dcFakeHive, in *dcSafeguardInput){
		"source not read":       func(h *dcFakeHive, in *dcSafeguardInput) { in.SourceKnown = false },
		"source without GenID":  func(h *dcFakeHive, in *dcSafeguardInput) { in.SourceRunning = false },
		"target without GenID":  func(h *dcFakeHive, in *dcSafeguardInput) { in.Target.Running = false },
		"target device unknown": func(h *dcFakeHive, in *dcSafeguardInput) { in.Target.Devices = nil },
		"copy driver off": func(h *dcFakeHive, in *dcSafeguardInput) {
			h.dwords[h.k(`ControlSet001\Services\gencounter`, "Start")] = 4
		},
		"copy driver missing": func(h *dcFakeHive, in *dcSafeguardInput) {
			delete(h.dwords, h.k(`ControlSet001\Services\gencounter`, "Start"))
		},
		"copy never saw device": func(h *dcFakeHive, in *dcSafeguardInput) { in.Target.Devices = []string{`ACPI\VMW0003\4&1`} },
		"device of other driver": func(h *dcFakeHive, in *dcSafeguardInput) {
			h.strs[h.k(`ControlSet001\Enum\ACPI\MSFT1002\0`, "Service")] = "other"
		},
	} {
		h, in := proven()
		spoil(h, &in)
		r, err := dcPrepareHiveFor(h, &in)
		if err != nil || r.Method != "flag" || !r.Set || r.Why == "" || h.dwords[h.k(params, dcRestoredValue)] != 1 || !strings.Contains(r.Note, "restarts once") {
			t.Errorf("%s: %+v %v", name, r, err)
		}
	}
	// No proof given at all (VHDX and other callers): the flag, as before.
	h, _ = proven()
	if r, err = dcPrepareHive(h); err != nil || r.Method != "flag" || !r.Set {
		t.Fatalf("%+v %v", r, err)
	}
	// Prepare's script takes the console's choice and records it.
	sw, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"$script:DcRestore = 'flag'", "if ([string]$in.dcRestore -eq 'genid') { $script:DcRestore = 'genid' }", "if ($script:DcRestore -eq 'genid') {", "$o['restoreMethod']", "$o['logMarks'] = Get-CopyLogMarks $Root", "$out['logMarks'] = Get-CopyLogMarks $Root"} {
		if !strings.Contains(string(sw), want) {
			t.Errorf("Switch-ToCopy.ps1 lacks %s", want)
		}
	}
}

// Rehearsal run 2: SQL Server Express keeps SQLAgent$REPORTS disabled, so
// the after-cutover check failed a healthy moved server.
func TestAfterCutoverServicesSkipWhatDidNotRunBefore(t *testing.T) {
	facts := func(agent string) *lrFacts {
		return &lrFacts{Computer: "REH-SRC",
			Services: []lrService{{Name: "MSSQL$REPORTS", State: "Running", Start: "Automatic"}, {Name: "SQLAgent$REPORTS", State: agent, Start: "Disabled"}},
			SQL:      []lrSQL{{Name: "REPORTS", Service: "MSSQL$REPORTS", Agent: "SQLAgent$REPORTS"}}}
	}
	for _, before := range []*lrFacts{facts("Stopped"), nil} {
		if r := dcFindAC(lrAfter(before, facts("Stopped"), nil), "sql"); r == nil || r.Result != "pass" {
			t.Fatalf("express agent (before %v): %+v", before != nil, r)
		}
	}
	running := facts("Running")
	running.Services[1].Start = "Automatic"
	if r := dcFindAC(lrAfter(running, facts("Stopped"), nil), "sql"); r == nil || r.Result != "fail" || !strings.Contains(r.Evidence, "SQLAgent$REPORTS") {
		t.Fatalf("agent that ran before: %+v", r)
	}
}
