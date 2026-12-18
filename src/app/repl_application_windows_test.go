package main

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Parse only. A runner must never connect to a share or SQL endpoint.
func TestApplicationProviderSyntax(t *testing.T) {
	cmd := exec.Command(powershellPath(), "-NoProfile", "-NonInteractive", "-Command", `$ErrorActionPreference='Stop'; [void][scriptblock]::Create([Console]::In.ReadToEnd())`)
	cmd.Stdin = strings.NewReader(applicationScript)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("application script syntax: %v %s", err, out)
	}
}

// The fixture test below replaces Confirm-SimmProbeRow, so check the real
// connection string here without connecting (rule 314). SqlClient accepts
// only [protocol:]host[,port]; "tcp,host,1433" fails with error 25.
func TestApplicationProviderConnectionString(t *testing.T) {
	const check = `$ErrorActionPreference='Stop'
$b=New-Object System.Data.SqlClient.SqlConnectionStringBuilder (Get-SimmProbeConnectionString '10.88.0.10')
if($b.DataSource -cne 'tcp:10.88.0.10,1433'){throw ('data source '+$b.DataSource)}
if($b.InitialCatalog -cne 'SIMMRecovery' -or !$b.IntegratedSecurity -or !$b.Encrypt -or $b.TrustServerCertificate -or $b.Pooling -or $b.ConnectTimeout -ne 8){throw 'settings'}
foreach($bad in @('10.88.0.10,1433','host.example','10.88.0.10;Database=master','')){
 $ok=$false
 try { [void](Get-SimmProbeConnectionString $bad); $ok=$true } catch {}
 if($ok){throw ('accepted '+$bad)}
}
'passed'
`
	cmd := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", applicationSQL+check)
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "passed" {
		t.Fatalf("SQL probe connection string: %v %s", err, out)
	}
	if strings.Contains(applicationScript, "tcp,") {
		t.Fatal("the probe still uses the invalid tcp, data source")
	}
}

// Exercise the same file and permission checks as the service. SQL is an
// in-memory table here. There is no connection string or network endpoint.
func TestApplicationProviderDisposableFixtures(t *testing.T) {
	const fixture = `$ErrorActionPreference='Stop'
$root=[Environment]::CurrentDirectory+'\'
$known=$root+'known.txt'
$rows=@{known='SIMM-database-known'}
function Confirm-SimmProbeRow($server, $id, $expected, [bool]$create){
 if($server -cne 'synthetic'){throw 'wrong endpoint'}
 if($create){$rows.Add($id,$expected)}
 if($rows[$id] -cne $expected){throw 'incorrect row'}
}
function Check-Step($step,[bool]$pass) {
 $q.step=$step
 $ok=$false
 try { Confirm-SimmFixtures $root $q; $ok=$true } catch { if($pass){throw} }
 if($ok -ne $pass){throw "unexpected outcome for $step"}
}
$first='a'*64
$second='b'*64
$q=@{id=$first;previous='';server='synthetic';step=''}
$fileRead='` + appReadShare + `'
$rowRead='` + appReadDatabase + `'
$fileWrite='` + appWriteShare + `'
$rowWrite='` + appWriteDatabase + `'
Check-Step $fileRead $false
[IO.File]::WriteAllText($known,'SIMM-share-known')
Check-Step $fileRead $false
[IO.File]::SetAttributes($known,[IO.FileAttributes]::ReadOnly)
try {
 Check-Step $fileRead $true
 $rows.known='wrong'
 Check-Step $rowRead $false
 $rows.known='SIMM-database-known'
 Check-Step $rowRead $true
 Check-Step $fileWrite $true
 Check-Step $rowWrite $true
 Check-Step $fileWrite $false
 Check-Step $rowWrite $false
 if([IO.File]::ReadAllText($root+$first+'.txt') -cne ('share-'+$first) -or $rows[$first] -cne ('database-'+$first)){throw 'wrong move values'}
 $q.previous=$first
 Check-Step $fileRead $false
 $q.id=$second
 Check-Step $fileRead $true
 Check-Step $rowRead $true
 $rows[$first]='changed'
 Check-Step $rowRead $false
 $rows[$first]='database-'+$first
 [IO.File]::WriteAllText($root+$first+'.txt','changed')
 Check-Step $fileRead $false
 [IO.File]::WriteAllText($root+$first+'.txt','share-'+$first)
 Check-Step $fileRead $true
 Check-Step $rowRead $true
 Check-Step $fileWrite $true
 Check-Step $rowWrite $true
 if($rows.Count -ne 3 -or [IO.File]::ReadAllText($root+$second+'.txt') -cne ('share-'+$second) -or $rows[$second] -cne ('database-'+$second)){throw 'wrong return values'}
} finally {
 [IO.File]::SetAttributes($known,[IO.FileAttributes]::Normal)
}
'passed'
`
	cmd := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", applicationFixtures+fixture)
	cmd.Dir = t.TempDir()
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "passed" {
		t.Fatalf("disposable fixture checks: %v %s", err, out)
	}
}

type applicationAgentFixture struct {
	*accessFixture
	services []replServiceInfo
}

func (a *applicationAgentFixture) CutoverServices(context.Context) ([]replServiceInfo, error) {
	return a.services, nil
}

func TestApplicationWorkerChecksBeforeEachWrite(t *testing.T) {
	for _, tc := range []struct {
		name     string
		original bool
		probes   int
	}{
		{"move", false, 4}, {"return", true, 4}, {"stopped", false, 0}, {"expired", true, 0},
		{"two owners", true, 3}, {"permissions", false, 1}, {"unknown database write", true, 4}, {"service stopped after write", false, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			r, pair, _ := bootWatchFixture(t, tc.original)
			a := r.Access
			a.Choice.Applications, a.Choice.TCP = true, "445,1433"
			g := a.Startup.Grant
			e := &bootEvidence{Tag: g.Tag, Profile: g.Profile, Started: time.Now().UTC().Add(-time.Second), Result: bootIntact}
			a.Startup.State, a.Startup.Evidence, a.Startup.At = bootConfirmed, e, time.Now().UTC()
			a.State = "test-" + g.role()
			a.record(a.State, "private-ticket")
			if tc.name == "expired" {
				a.Events[len(a.Events)-1].At = time.Now().UTC().Add(-2 * applicationWindow)
			}
			host, _, _ := isolationFixture()
			agent := &applicationAgentFixture{&accessFixture{host: r.Server, peer: accessPeer{Adapter: g.Receiver, Boot: g.To, Started: e}}, []replServiceInfo{{Name: "LanmanServer", State: "Running"}, {Name: "MSSQLSERVER", State: "Running"}}}
			if tc.original {
				a.ForwardProbe = nativeHash("verified-move")
				host.actual.Replacement.Power = "Off"
				agent.host = r.Return.Boundary.Host
			} else {
				host.actual.Original.Power = "Off"
			}
			host.actual = a.desired(host.actual, r.ID, a.State)
			if tc.name == "stopped" {
				agent.services[1].State = "Stopped"
			}
			c := &replConsole{agents: []*replAgentRecord{&pair}, newClient: func(*replAgentRecord) (replAgentAPI, error) { return agent, nil }}
			path := applicationPath(dir, r)
			returnOK(t, queueApplication(dir, r))
			worker := applicationWorker{console: c, access: host.apply, endpoint: func(*replConsole, rvRecord) (string, error) { return "synthetic", nil }}
			var steps []string
			worker.probe = func(_ context.Context, server, id, previous, step string) error {
				if server != "synthetic" || id != nativeHash(g) || previous != a.ForwardProbe || !strings.Contains(readApplication(path).Message, step) {
					t.Fatal("wrong probe or unsaved progress")
				}
				steps = append(steps, step)
				if tc.name == "permissions" && step == appReadShare || tc.name == "unknown database write" && step == appWriteDatabase {
					return errors.New("unconfirmed")
				}
				if tc.name == "two owners" && step == appWriteShare {
					host.actual.Replacement.Power = "Running"
				}
				if tc.name == "service stopped after write" && step == appWriteDatabase {
					agent.services[1].State = "Stopped"
				}
				return nil
			}
			run := func(path string, req rvRecord) { returnOK(t, worker.run(ctx, path, req)) }
			scanApplications(ctx, dir, run)
			scanApplications(ctx, dir, run)
			proof := savedApplication(path, r)
			if proof.Passed != (tc.name == "move" || tc.name == "return") || len(steps) != tc.probes || host.writes != 0 || agent.approvals != 0 {
				t.Fatalf("steps %v, result %s", steps, proof.Message)
			}
		})
	}
}

type applicationWorkgroupFixture struct {
	*applicationAgentFixture
	joined string
	local  []applicationLocalQuery
	fail   string
}

func (a *applicationWorkgroupFixture) Hello(ctx context.Context) (replAgentHello, error) {
	h, err := a.applicationAgentFixture.Hello(ctx)
	h.Joined = a.joined
	return h, err
}

func (a *applicationWorkgroupFixture) applicationLocal(_ context.Context, q applicationLocalQuery) error {
	a.local = append(a.local, q)
	if q.Step == a.fail {
		return errors.New("unconfirmed")
	}
	return nil
}

// Rule 321: a workgroup server's data steps run on the server through its
// agent, after the ports answer the test client; a domain member, or an
// agent that does not say, keeps the network check unchanged.
func TestApplicationWorkerChecksAWorkgroupServerOnItself(t *testing.T) {
	for _, tc := range []struct {
		name, joined, fail string
		reach              error
		network, local     int
		verdict            string
	}{
		{"workgroup", "workgroup", "", nil, 0, 4, "review"},
		{"domain", "domain", "", nil, 4, 0, "pass"},
		{"older agent", "", "", nil, 4, 0, "pass"},
		{"ports closed", "workgroup", "", errors.New("port 1433 did not answer the test client"), 0, 0, "fail"},
		{"write refused", "workgroup", appWriteShare, nil, 0, 3, "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			r, pair, _ := bootWatchFixture(t, false)
			a := r.Access
			a.Choice.Applications, a.Choice.TCP = true, "445,1433"
			g := a.Startup.Grant
			e := &bootEvidence{Tag: g.Tag, Profile: g.Profile, Started: time.Now().UTC().Add(-time.Second), Result: bootIntact}
			a.Startup.State, a.Startup.Evidence, a.Startup.At = bootConfirmed, e, time.Now().UTC()
			a.State = "test-" + g.role()
			a.record(a.State, "private-ticket")
			host, _, _ := isolationFixture()
			base := &applicationAgentFixture{&accessFixture{host: r.Server, peer: accessPeer{Adapter: g.Receiver, Boot: g.To, Started: e}}, []replServiceInfo{{Name: "LanmanServer", State: "Running"}, {Name: "MSSQLSERVER", State: "Running"}}}
			agent := &applicationWorkgroupFixture{applicationAgentFixture: base, joined: tc.joined, fail: tc.fail}
			host.actual.Original.Power = "Off"
			host.actual = a.desired(host.actual, r.ID, a.State)
			c := &replConsole{agents: []*replAgentRecord{&pair}, newClient: func(*replAgentRecord) (replAgentAPI, error) { return agent, nil }}
			path := applicationPath(dir, r)
			returnOK(t, queueApplication(dir, r))
			network, reached := 0, ""
			worker := applicationWorker{console: c, access: host.apply, endpoint: func(*replConsole, rvRecord) (string, error) { return "synthetic", nil },
				probe: func(context.Context, string, string, string, string) error { network++; return nil },
				reach: func(_ context.Context, h string) error { reached = h; return tc.reach }}
			run := func(path string, req rvRecord) { returnOK(t, worker.run(ctx, path, req)) }
			scanApplications(ctx, dir, run)
			scanApplications(ctx, dir, run)
			proof := savedApplication(path, r)
			if network != tc.network || len(agent.local) != tc.local || proof.verdictFor() != tc.verdict || host.writes != 0 || agent.approvals != 0 {
				t.Fatalf("network %d, local %v, result %s", network, agent.local, proof.Message)
			}
			if tc.joined == "workgroup" && reached != "synthetic" {
				t.Fatal("ports were not checked from the test client")
			}
			for _, q := range agent.local {
				if q.ID != nativeHash(g) || q.Step == appOwnership || q.Step == appReach {
					t.Fatalf("wrong local step %+v", q)
				}
			}
			if tc.name == "workgroup" && !strings.Contains(proof.Message, "Checked on the server itself; network sign-in not tested") {
				t.Fatal(proof.Message)
			}
		})
	}
}
