package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var lrNow = time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)

func lrRunning(names ...string) []lrService {
	var out []lrService
	for _, n := range names {
		out = append(out, lrService{Name: n, State: "Running", Start: "Automatic"})
	}
	return out
}

// A healthy domain controller with one partner, also DNS, sharing SYSVOL.
func lrTestDC() *lrFacts {
	return &lrFacts{Checked: lrNow, Computer: "DC01", DomainDC: true, Domain: "corp.example.com",
		Services: lrRunning("NTDS", "DNS", "Netlogon", "Kdc", "DFSR", "IsmServ"),
		Shares:   []lrShare{{Name: "SYSVOL", Path: `C:\Windows\SYSVOL\sysvol`, ShareACL: "a", RootACL: "b"}, {Name: "NETLOGON", Path: `C:\Windows\SYSVOL\sysvol\corp.example.com\SCRIPTS`, ShareACL: "a", RootACL: "b"}},
		DC: &lrDC{Domain: "corp.example.com", SysvolReady: true, SharesSysvol: true, SharesNetlogon: true, Replication: "DFSR",
			Junctions: []lrLink{{Path: `C:\Windows\SYSVOL\sysvol\corp.example.com`, Link: true}, {Path: `C:\Windows\SYSVOL\staging areas\corp.example.com`, Link: true}},
			DCs:       []string{"dc01.corp.example.com", "dc02.corp.example.com"}, DCsRead: true, TimeType: "NT5DS"}}
}

func lrTestSQL() *lrFacts {
	return &lrFacts{Checked: lrNow, Computer: "SQL01",
		Services: lrRunning("MSSQLSERVER", "SQLSERVERAGENT", "MSSQL$REPORTS"),
		SQL: []lrSQL{{Name: "MSSQLSERVER", Service: "MSSQLSERVER", Agent: "SQLSERVERAGENT", Account: `NT Service\MSSQLSERVER`, Paths: []string{`D:\Data`, `E:\Logs`}, TempDB: []string{`T:\tempdb.mdf`}, Databases: 6},
			{Name: "REPORTS", Service: "MSSQL$REPORTS", Paths: []string{`D:\Reports`}, Databases: 3}}}
}

func lrLivePlan(letters ...string) *vsPlan {
	p := &vsPlan{Shutdown: true}
	for _, l := range letters {
		p.Pairs = append(p.Pairs, vsPair{Letter: l, Dest: `V:\` + l})
	}
	return p
}

func lrFind(t *testing.T, checks []rdyCheck, id string) rdyCheck {
	t.Helper()
	for _, c := range checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no check %s in %+v", id, checks)
	return rdyCheck{}
}

func TestLiveRolesAreFoundFromTheAgentsReading(t *testing.T) {
	f := lrTestDC()
	f.Services = append(f.Services, lrService{Name: "MSSQL$X", State: "Stopped", Start: "Disabled"}, lrService{Name: "W3SVC", State: "Running"}, lrService{Name: "DHCPServer", State: "Running"})
	f.Shares = append(f.Shares, lrShare{Name: "Finance$", Path: `D:\Finance`})
	f.Printers = 2
	got := lrRoles(f)
	want := []string{vmRoleDC, vmRoleDNS, vmRoleDHCP, vmRoleIIS, vmRoleFile, vmRolePrint}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("roles %v, want %v (a disabled SQL Server is not a role, SYSVOL is not a file server)", got, want)
	}
	if r := lrRoles(&lrFacts{Shares: []lrShare{{Name: "NETLOGON"}, {Name: "SYSVOL"}}}); len(r) != 0 {
		t.Fatalf("role shares made a file server: %v", r)
	}
}

func TestLiveRoleStopsAreOrderedAndOnlyRunningOnes(t *testing.T) {
	f := lrTestDC()
	f.Services = append(f.Services, lrRunning("MSExchangeIS", "MSExchangeTransport", "DHCPServer", "CertSvc", "SQLSERVERAGENT", "MSSQLSERVER")...)
	f.Services = append(f.Services, lrService{Name: "NtFrs", State: "Stopped"})
	f.SQL = []lrSQL{{Name: "MSSQLSERVER", Service: "MSSQLSERVER", Agent: "SQLSERVERAGENT"}}
	got := lrStopsFor(f)
	want := []string{"MSExchangeIS", "MSExchangeTransport", "SQLSERVERAGENT", "MSSQLSERVER", "DHCPServer", "CertSvc", "DFSR", "IsmServ", "Kdc"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stops %v, want %v", got, want)
	}
	if lrContains(got, "Netlogon") || lrContains(got, "DNS") || lrContains(got, "NTDS") {
		t.Fatal("Netlogon, DNS and the directory keep running (rule 358: a stopped NTDS refuses every shadow copy)")
	}
	if kept := lrDropDirectoryStop(f, []string{"W3SVC", "ntds", "DFSR"}); !reflect.DeepEqual(kept, []string{"W3SVC", "DFSR"}) {
		t.Fatalf("an older job's NTDS stop was kept: %v", kept)
	}
	if kept := lrDropDirectoryStop(&lrFacts{}, []string{"NTDS"}); len(kept) != 1 {
		t.Fatal("a server that is not a DC lost its own stop")
	}
	missing, declined := lrStopPlan(got, []string{"msexchangeis", "W3SVC"}, []string{"MSExchangeTransport"})
	if len(declined) != 1 || declined[0] != "MSExchangeTransport" || lrContains(missing, "MSExchangeIS") || !lrContains(missing, "Kdc") {
		t.Fatalf("missing %v declined %v", missing, declined)
	}
	merged := lrMergeStops([]string{"W3SVC"}, missing)
	if merged[0] != "W3SVC" || merged[len(merged)-1] != "Kdc" {
		t.Fatalf("merged %v", merged)
	}
}

func TestLiveDirectoryServicesMayStopOnlyAtACutover(t *testing.T) {
	for _, n := range []string{"NTDS", "kdc", "DFSR", "NtFrs", "IsmServ"} {
		if replCutoverBlock(n) != "" {
			t.Errorf("%s refused at a cutover", n)
		}
		if n != "IsmServ" && replServiceBlock(n) == "" {
			t.Errorf("%s unprotected elsewhere", n)
		}
	}
	for _, n := range []string{"Netlogon", "RPCSS", "VSS", "SIMMReplicationAgent"} {
		if replCutoverBlock(n) == "" {
			t.Errorf("%s allowed", n)
		}
	}
	if err := checkCutoverServices([]string{"NTDS", "Kdc"}); err != nil {
		t.Fatal(err)
	}
	if err := checkCutoverServices([]string{"Netlogon"}); err == nil {
		t.Fatal("Netlogon accepted")
	}
	rows := []replServiceInfo{{Name: "NTDS", State: "Running", Dependents: []string{"Kdc", "DFSR"}}, {Name: "Kdc", State: "Running"}, {Name: "DFSR", State: "Running"}}
	plan, err := replServicePlan(rows, []string{"NTDS"}, false)
	if err != nil || len(plan) != 3 || plan[2] != "NTDS" {
		t.Fatalf("plan %v %v: dependents must stop first", plan, err)
	}
}

func TestLiveDomainControllerChecksBeforeTheCutover(t *testing.T) {
	spec := replJobSpec{ID: "j"}
	in := lrInput{Facts: lrTestDC(), Spec: spec, Plan: lrLivePlan("C"), Now: lrNow}
	checks := lrReadiness(in)
	if c := lrFind(t, checks, "roles"); c.Status != rdyPass || !strings.Contains(c.Detail, "Domain controller") {
		t.Fatalf("roles %+v", c)
	}
	for _, id := range []string{"role-dc-health", "role-dc-sysvol", "role-dc-partners", "role-dc-usn"} {
		if c := lrFind(t, checks, id); c.Status != rdyPass {
			t.Fatalf("%s %+v", id, c)
		}
	}
	if c := lrFind(t, checks, "role-stops"); c.Status != rdyWarn || c.Action != "rolestops" || !strings.Contains(c.Detail, "Kdc") || strings.Contains(c.Detail, "NTDS") {
		t.Fatalf("stops %+v", c)
	}
	if !strings.Contains(lrFind(t, checks, "role-dc-usn").Detail, "Never start the old DC again") {
		t.Fatal("no warning about the old DC")
	}
	if err := lrGateError(checks, false); err != nil {
		t.Fatalf("healthy DC refused: %v", err)
	}

	// Quarantined, single, FRS, a followed junction.
	f := lrTestDC()
	f.DC.NotWritable = true
	f.DC.DCs = []string{"DC01.corp.example.com."}
	f.DC.Replication = "FRS"
	f.DC.Junctions[0].Link = false
	checks = lrReadiness(lrInput{Facts: f, Spec: spec, Plan: lrLivePlan("C"), Now: lrNow})
	if c := lrFind(t, checks, "role-dc-health"); c.Status != rdyFail || !c.Required {
		t.Fatalf("health %+v", c)
	}
	if c := lrFind(t, checks, "role-dc-partners"); c.Status != rdyWarn || !strings.Contains(c.Detail, "only domain controller") {
		t.Fatalf("partners %+v", c)
	}
	if c := lrFind(t, checks, "role-dc-sysvol"); c.Status != rdyWarn || !strings.Contains(c.Detail, "real folders") {
		t.Fatalf("sysvol %+v", c)
	}
	if err := lrGateError(checks, false); err == nil || !strings.HasPrefix(err.Error(), "Nothing was stopped or changed") {
		t.Fatalf("gate %v", err)
	}

	// Rule 358: NTDS left on the stop list by an older console warns (the
	// cutover takes it off); taking it off is never a blocker.
	in = lrInput{Facts: lrTestDC(), Spec: replJobSpec{StopServices: []string{"DFSR", "IsmServ", "Kdc", "NTDS"}}, Added: []string{"NTDS", "DFSR"}, Plan: lrLivePlan("C"), Now: lrNow}
	checks = lrReadiness(in)
	if c := lrFind(t, checks, "role-dc-usn"); c.Status != rdyWarn || !strings.Contains(c.Detail, "shadow copy") {
		t.Fatalf("usn %+v", c)
	}
	in.Spec.StopServices = []string{"DFSR", "IsmServ", "Kdc"}
	checks = lrReadiness(in)
	if c := lrFind(t, checks, "role-dc-usn"); c.Status != rdyPass || !strings.Contains(c.Detail, "VSS writer") {
		t.Fatalf("usn without NTDS %+v", c)
	}
	if c := lrFind(t, checks, "role-stops"); c.Status != rdyPass {
		t.Fatalf("stops without NTDS %+v", c)
	}
	plan := lrLivePlan("C")
	plan.Shutdown = false
	checks = lrReadiness(lrInput{Facts: lrTestDC(), Plan: plan, Now: lrNow})
	if c := lrFind(t, checks, "role-dc-usn"); c.Status != rdyFail || !strings.Contains(c.Fix, "Shut the old server down") {
		t.Fatalf("no shutdown %+v", c)
	}
	// A block-disk agent job that shuts the old server down passes.
	checks = lrReadiness(lrInput{Facts: lrTestDC(), Spec: replJobSpec{ShutdownAfterCutover: true}, Now: lrNow})
	if c := lrFind(t, checks, "role-dc-usn"); c.Status != rdyPass {
		t.Fatalf("agent job %+v", c)
	}
}

func TestLiveSQLAndFileChecksFollowTheCopiedDrives(t *testing.T) {
	f := lrTestSQL()
	f.Shares = []lrShare{{Name: "Data", Path: `D:\Share`, ShareACL: "x", RootACL: "y"}, {Name: "Old", Path: `F:\Old`, ShareACL: "x", RootACL: "y"}}
	checks := lrReadiness(lrInput{Facts: f, Plan: lrLivePlan("C", "D", "E"), Now: lrNow})
	c := lrFind(t, checks, "role-sql:mssqlserver")
	if c.Status != rdyFail || !c.Required || !strings.Contains(c.Detail, `T:\tempdb.mdf`) {
		t.Fatalf("tempdb on an uncopied drive %+v", c)
	}
	if c := lrFind(t, checks, "role-sql:reports"); c.Status != rdyPass || !strings.Contains(c.Detail, "SPNs") {
		t.Fatalf("reports %+v", c)
	}
	if c := lrFind(t, checks, "role-file"); c.Status != rdyFail || !strings.Contains(c.Detail, "Old") {
		t.Fatalf("share on F: %+v", c)
	}
	// Whole-disk jobs copy every letter.
	checks = lrReadiness(lrInput{Facts: f, Now: lrNow})
	if c := lrFind(t, checks, "role-sql:mssqlserver"); c.Status != rdyPass {
		t.Fatalf("disk job %+v", c)
	}
	f.SQL[0].NotOnline = []string{"Sales (RECOVERY_PENDING)"}
	checks = lrReadiness(lrInput{Facts: f, Now: lrNow})
	if c := lrFind(t, checks, "role-sql:mssqlserver"); c.Status != rdyWarn || c.Required {
		t.Fatalf("offline db %+v", c)
	}
	if c := lrFind(t, checks, "role-stops"); !strings.Contains(c.Detail, "SQLSERVERAGENT, MSSQLSERVER") {
		t.Fatalf("agent before engine: %+v", c)
	}
	if lrSPNNote(`CORP\svc-sql`) != "Its sign-in names (SPNs) stay on CORP\\svc-sql, which does not change." {
		t.Fatal(lrSPNNote(`CORP\svc-sql`))
	}
}

func TestLiveRoleChecksWithoutAReading(t *testing.T) {
	checks := lrReadiness(lrInput{Unsupported: true, Now: lrNow})
	if len(checks) != 1 || checks[0].Status != rdyWarn || checks[0].Required {
		t.Fatalf("old agent %+v", checks)
	}
	checks = lrReadiness(lrInput{Err: "timeout", Now: lrNow})
	if len(checks) != 1 || checks[0].Status != rdyUnknown || checks[0].Required || checks[0].Action != "rolecheck" {
		t.Fatalf("unread %+v", checks)
	}
	// Readiness carries them; a required role failure blocks the cutover.
	in := rdyTestInput(lrNow)
	f := lrTestDC()
	f.DC.NotWritable = true
	in.Roles = &lrInput{Facts: f}
	r := rdyEvaluate(in)
	if rdyFind(t, r, "role-dc-health").Status != rdyFail || r.Decision != rdyBlocked {
		t.Fatalf("decision %s", r.Decision)
	}
	if err := rdyGate(r, ""); err == nil || !strings.Contains(err.Error(), "domain controller health") {
		t.Fatalf("gate %v", err)
	}
}

func TestLiveRoleServicesMustStayStoppedUntilTheShutdown(t *testing.T) {
	f := lrTestSQL()
	spec := replJobSpec{StopServices: []string{"SQLSERVERAGENT", "MSSQLSERVER"}}
	checks := lrReadiness(lrInput{Facts: f, Spec: spec, Phase: "shutdown", Now: lrNow})
	err := lrGateError(checks, true)
	if err == nil || !strings.HasPrefix(err.Error(), "The old server was not shut down") || !strings.Contains(err.Error(), "MSSQLSERVER") || strings.Contains(err.Error(), "REPORTS") {
		t.Fatalf("running SQL at shutdown: %v", err)
	}
	for i := range f.Services {
		f.Services[i].State = "Stopped"
	}
	if err := lrGateError(lrReadiness(lrInput{Facts: f, Spec: spec, Phase: "shutdown", Now: lrNow}), true); err != nil {
		t.Fatal(err)
	}
}

func TestLiveRolesWorkOnTheMovedServer(t *testing.T) {
	before, after := lrTestDC(), lrTestDC()
	before.Shares = append(before.Shares, lrShare{Name: "Data", Path: `D:\Data`, ShareACL: "s1", RootACL: "r1"}, lrShare{Name: "Hidden$", Path: `D:\H`, ShareACL: "s2", RootACL: "r2"})
	after.Shares = append(after.Shares, lrShare{Name: "Data", Path: `D:\Data`, ShareACL: "s1", RootACL: "r1"}, lrShare{Name: "Hidden$", Path: `D:\H`, ShareACL: "s2", RootACL: "r2"})
	after.Services = append(after.Services, lrService{Name: "W3SVC", State: "Running"})
	after.IIS = []lrBinding{{Site: "Default", Protocol: "http", Port: "80"}, {Site: "App", Protocol: "https", Port: "443", CertKey: true}}
	before.Services = append(before.Services, lrService{Name: "W3SVC", State: "Running"})
	rows := lrAfter(before, after, map[string]bool{"80": true, "443": true, "53": true})
	for _, r := range rows {
		if r.Result != "pass" || r.Area != "roles" {
			t.Errorf("%s %s: %s", r.ID, r.Result, r.Evidence)
		}
	}
	ids := map[string]bool{}
	for _, r := range rows {
		ids[r.ID] = true
	}
	for _, id := range []string{"role:dc-services", "role:dc-sysvol", "role:dc-junctions", "role:dc-dns", "role:dc-partners", "role:file", "role:iis-bindings", "role:dns"} {
		if !ids[id] {
			t.Errorf("missing %s", id)
		}
	}

	// Broken: DFSR stopped, a followed junction, not in DNS, a share's
	// permissions changed, port 443 closed, the directory quarantined.
	after = lrTestDC()
	after.Services[4].State = "Stopped"
	after.DC.Junctions[1].Link = false
	after.DC.DCs = []string{"dc02.corp.example.com"}
	after.Shares = append(after.Shares, lrShare{Name: "Data", Path: `D:\Data`, ShareACL: "s1", RootACL: "CHANGED"})
	after.IIS = []lrBinding{{Protocol: "https", Port: "443", CertKey: true}}
	after.Services = append(after.Services, lrService{Name: "W3SVC", State: "Running"})
	rows = lrAfter(before, after, map[string]bool{"443": false})
	want := map[string]string{"role:dc-services": "fail", "role:dc-junctions": "fail", "role:dc-dns": "fail", "role:file": "fail", "role:iis-bindings": "fail"}
	for _, r := range rows {
		if w, ok := want[r.ID]; ok && r.Result != w {
			t.Errorf("%s %s: %s", r.ID, r.Result, r.Evidence)
		}
		delete(want, r.ID)
	}
	if len(want) > 0 {
		t.Errorf("missing rows %v", want)
	}
	after.DC.NotWritable = true
	rows = lrAfter(before, after, nil)
	found := false
	for _, r := range rows {
		if r.ID == "role:dc-usn" && r.Result == "fail" && strings.Contains(r.Evidence, "Keep the old DC off") {
			found = true
		}
	}
	if !found {
		t.Fatalf("quarantine not reported: %+v", rows)
	}

	// SQL Server: a database not online on the moved server fails.
	sb, sa := lrTestSQL(), lrTestSQL()
	sa.SQL[0].NotOnline = []string{"Sales (SUSPECT)"}
	sa.Services[2].State = "Stopped"
	rows = lrAfter(sb, sa, nil)
	var sqlFail, svcFail bool
	for _, r := range rows {
		sqlFail = sqlFail || r.ID == "role:sql:mssqlserver" && r.Result == "fail"
		svcFail = svcFail || r.ID == "role:sql" && r.Result == "fail" && strings.Contains(r.Evidence, "MSSQL$REPORTS")
	}
	if !sqlFail || !svcFail {
		t.Fatalf("sql rows %+v", rows)
	}
}

func TestLiveRoleStoreKeepsReadingsAndAddedStops(t *testing.T) {
	s := &lrStore{path: filepath.Join(t.TempDir(), "Replication", "role-facts.json")}
	s.Update("a", "j", func(e *lrEntry) { e.Facts, e.Added = lrTestDC(), []string{"NTDS"} })
	got := s.Get("a", "j")
	if got.Facts == nil || got.Facts.Computer != "DC01" || !lrContains(got.Added, "ntds") {
		t.Fatalf("%+v", got)
	}
	if e := s.Get("a", "other"); e.Facts != nil {
		t.Fatal("another job's reading")
	}
}

// Rule 750: a data drive set to "Not copied" takes its shares with it. They
// are named, and neither the start nor the checks after the move fail on them.
func TestSharesOnADriveThatStaysBehind(t *testing.T) {
	f := &lrFacts{Computer: "FILES01", Shares: []lrShare{{Name: "Apps", Path: `C:\Apps`, ShareACL: "a", RootACL: "r"}, {Name: "Finance", Path: `D:\Finance`, ShareACL: "b", RootACL: "s"}}}
	plan := lrLivePlan("C", "D")
	plan.Pairs[0].System, plan.Pairs[1].Dest = true, ""
	spec := replJobSpec{ID: "j", FilesOnly: true}
	checks := lrReadiness(lrInput{Facts: f, Spec: spec, Plan: plan, Now: lrNow})
	if c := lrFind(t, checks, "role-file"); c.Status != rdyWarn || c.Required || !strings.Contains(c.Detail, "will not have Finance: its folder is on a drive that is not copied") {
		t.Fatalf("%+v", c)
	}
	if err := lrGateError(checks, false); err != nil {
		t.Fatal(err)
	}
	before := lrWithoutLeft(f, lrLeftOut(plan, spec))
	if len(before.Shares) != 1 || len(f.Shares) != 2 || len(before.SharesLeft) != 1 {
		t.Fatalf("%+v", before)
	}
	after := *f
	after.Shares = []lrShare{f.Shares[0], {Name: "Finance", Path: `D:\Finance`, ShareACL: "b"}}
	pass, warn := false, false
	for _, r := range lrAfter(before, &after, nil) {
		pass = pass || r.ID == "role:file" && r.Result == "pass"
		warn = warn || r.ID == "role:file-left" && r.Result == "warn" && strings.Contains(r.Evidence, "Finance")
	}
	if !pass || !warn {
		t.Fatalf("%+v", lrAfter(before, &after, nil))
	}
	// A drive the plan doesn't know still stops the start, and so does SQL
	// Server with its files on a drive that stays behind.
	plan.Pairs = plan.Pairs[:1]
	if c := lrFind(t, lrReadiness(lrInput{Facts: f, Spec: spec, Plan: plan, Now: lrNow}), "role-file"); c.Status != rdyFail {
		t.Fatalf("%+v", c)
	}
}
