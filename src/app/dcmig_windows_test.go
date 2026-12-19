//go:build windows

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Invoke-DcMigration.ps1 reaches servers through PowerShell remoting. The
// GitHub runner answers WinRM on localhost and is not a domain controller,
// so it plays the new server: ReadNew reads it, ReadOld refuses it as an old
// DC, a computer that does not exist fails, and a typed account never
// reaches the output or the result.
func TestDCMigrationScriptReadsTheRunnerThroughRemoting(t *testing.T) {
	folder := t.TempDir()
	script := filepath.Join(folder, dcScriptName)
	if err := os.WriteFile(script, dcScriptData, 0600); err != nil {
		t.Fatal(err)
	}
	const secret = "Synthetic-DC-Secret-8f2a"
	run := func(mode string, input map[string]any) (dcEngineResult, string) {
		result := filepath.Join(folder, "result-"+mode+".json")
		_ = os.Remove(result)
		line, _ := json.Marshal(input)
		command := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", script, "-Mode", mode, "-ResultPath", result)
		command.Stdin = strings.NewReader(string(line) + "\n")
		output, _ := command.CombinedOutput()
		data, err := os.ReadFile(result)
		if err != nil {
			t.Fatalf("no result for %s: %v\n%s", mode, err, output)
		}
		if strings.Contains(string(output), secret) || strings.Contains(string(data), secret) {
			t.Fatal("a password reached the output or the result")
		}
		var parsed dcEngineResult
		if err := json.Unmarshal(stripUTF8BOMBytes(data), &parsed); err != nil {
			t.Fatalf("%v\n%s", err, data)
		}
		return parsed, string(output)
	}
	if res, output := run("ReadNew", map[string]any{"target": "simm-no-such-host.invalid", "user": `EXAMPLE\tester`, "password": secret, "dsrm": secret}); res.OK {
		t.Fatalf("a computer that does not exist answered:\n%s", output)
	}
	res, output := run("ReadNew", map[string]any{"target": "localhost"})
	if !res.OK {
		if strings.Contains(output+res.Error, "WinRM") {
			t.Skipf("WinRM does not answer on this runner:\n%s", output)
		}
		t.Fatalf("ReadNew failed: %s\n%s", res.Error, output)
	}
	if res.New == nil || !strings.EqualFold(res.New.Name, os.Getenv("COMPUTERNAME")) || res.New.OS == "" || res.New.IsDC {
		t.Fatalf("new = %+v", res.New)
	}
	if res.New.FreeGB <= 0 {
		t.Fatalf("free space was not read: %+v", res.New)
	}
	if res, output := run("ReadOld", map[string]any{"source": "localhost"}); res.OK && res.Old != nil && res.Old.Domain != "" {
		t.Fatalf("the runner was read as a domain controller:\n%s", output)
	}
}

// Restarts go over WinRM and are watched over WinRM by boot time: never
// Restart-Computer, which watches over DCOM that a new server's firewall
// blocks (lab 2026-12-18: joining a workgroup server failed with "Fail to
// retrieve its LastBootUpTime via the WMI service"; rule 43).
func TestDCMigrationScriptRestartsOverWinRM(t *testing.T) {
	text := string(dcScriptData)
	if strings.Contains(text, "Restart-Computer -") || strings.Contains(text, "Wait-Answer") {
		t.Fatal("the engine still restarts with Restart-Computer")
	}
	for _, want := range []string{
		"function Restart-AndWait {",
		"& shutdown.exe /r /t 5",
		"LastBootUpTime",
		"if ($boot -gt $before)",
		"Restart-AndWait $target $localCredential 3600 $domainCredential",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("engine misses %q", want)
		}
	}
}

// Test-ADDS*Installation returns one result per test (Server 2025: four for
// a domain controller, all Success). [string] of the array never equals
// "Success", so every check reads each result (lab 2026-12-18: promotion
// refused with "The prerequisites check failed: Test ... completed
// successfully ...").
func TestDCMigrationScriptReadsEveryDeploymentResult(t *testing.T) {
	text := string(dcScriptData)
	if strings.Contains(text, "[string]$test.Status") || strings.Contains(text, "[string]$r.Status") {
		t.Fatal("a deployment result is still read as one object")
	}
	if n := strings.Count(text, "Where-Object { $_ -and [string]$_.Status -ne 'Success' }"); n != 7 {
		t.Fatalf("%d deployment checks read every result, want 7", n)
	}
}

// A domain's NetBIOS name does not answer a name query, so the forest check
// also asks the server's DNS servers, when they are DCs, for their domain
// and its short name, anonymously (lab 2026-12-18: LABTEST was reported free
// while the domain lab.example.test (LABTEST) ran).
func TestDCMigrationScriptFindsADomainsNetBIOSName(t *testing.T) {
	text := string(dcScriptData)
	for _, want := range []string{
		"[System.DirectoryServices.Protocols.AuthType]::Anonymous",
		"'defaultNamingContext'",
		"& nltest.exe ('/dsgetdc:' + $other) /RET_NETBIOS",
		"'^\\s*Dom Name:\\s*(\\S+)'",
		"('The domain ' + $other + ' already uses the NetBIOS name '",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("forest check misses %q", want)
		}
	}
}

// The old DC is demoted only once the new DC has had one successful inbound
// replication of every partition, the DNS application partitions included;
// verify waits for the same (lab 2026-12-18: demoting NEWDC1 a minute after
// NEWDC3 verified failed with "The naming context could not be found" for
// DC=ForestDnsZones, whose first replication to NEWDC3 had not run yet).
func TestDCMigrationScriptWaitsForEveryPartition(t *testing.T) {
	text := string(dcScriptData)
	m := regexp.MustCompile(`(?s)\$addressReader = @'\r?\n(.*?)\r?\n'@`).FindStringSubmatch(text)
	if m == nil {
		t.Fatal("the helpers were not found")
	}
	folder := t.TempDir()
	helpers := filepath.Join(folder, "helpers.ps1")
	if err := os.WriteFile(helpers, []byte(m[1]), 0600); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(folder, "probe.ps1")
	body := `param([string]$Helpers)
. $Helpers
$lines = @(
  'showrepl_COLUMNS,Destination DSA Site,Destination DSA,Naming Context,Source DSA Site,Source DSA,Transport Type,Number of Failures,Last Failure Time,Last Success Time,Last Failure Status',
  'showrepl_INFO,Site,NEW,"DC=lab,DC=example,DC=test",Site,OLD,RPC,0,0,2026-12-18 14:24:41,0',
  'showrepl_INFO,Site,NEW,"CN=Configuration,DC=lab,DC=example,DC=test",Site,OLD,RPC,0,0,2026-12-18 14:22:00,0',
  'showrepl_INFO,Site,NEW,"DC=DomainDnsZones,DC=lab,DC=example,DC=test",Site,OLD,RPC,0,0,2026-12-18 14:22:26,0',
  'showrepl_INFO,Site,NEW,"DC=ForestDnsZones,DC=lab,DC=example,DC=test",Site,OLD,RPC,0,0,0,0'
)
$need = @('DC=lab,DC=example,DC=test', 'cn=configuration,dc=lab,dc=example,dc=test', 'DC=DomainDnsZones,DC=lab,DC=example,DC=test', 'DC=ForestDnsZones,DC=lab,DC=example,DC=test', 'CN=Schema,CN=Configuration,DC=lab,DC=example,DC=test')
'missing=' + (@(Select-SimmUnsyncedNCs $need $lines) -join '|')
'none=' + (@(Select-SimmUnsyncedNCs $need @()) ).Count
`
	if err := os.WriteFile(probe, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", probe, "-Helpers", helpers).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	got := string(output)
	if !strings.Contains(got, "missing=DC=ForestDnsZones,DC=lab,DC=example,DC=test|CN=Schema,CN=Configuration,DC=lab,DC=example,DC=test") {
		t.Fatalf("partitions with no successful replication were not all found:\n%s", got)
	}
	if !strings.Contains(got, "none=5") {
		t.Fatalf("with no replication at all every partition is missing:\n%s", got)
	}
	for _, want := range []string{
		"(msDS-NC-Replica-Locations=",
		"'the first replication of ' + $nc + ' has not finished yet'",
		"Invoke-On $target $demoteGateBlock @($addressReader, $source) $credential",
		"@('/replicate', 'localhost', $Old, $nc)",
		"' was not demoted: '",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("the engine misses %q", want)
		}
	}
}

// A demoted DC takes no new domain sign-in until it restarts ("No mapping
// between account names and security IDs was done", lab 2026-12-18), so the
// demotion asks for the restart in its own session and the wait only reads
// the start time afterwards. A later run that finds the old server already
// demoted says to restart it instead of demoting again.
func TestDCMigrationScriptRestartsADemotedDCInItsOwnSession(t *testing.T) {
	text := string(dcScriptData)
	demotions := strings.Count(text, "Uninstall-ADDSDomainController @p") + strings.Count(text, "$r = Uninstall-ADDSDomainController -Credential")
	waits := strings.Count(text, "3600 $null ([long]($since | Select-Object -Last 1))")
	if demotions != 2 || waits != 2 {
		t.Fatalf("demotions = %d, in-session restarts = %d; want 2 and 2", demotions, waits)
	}
	if strings.Count(text, "return $boot") != 2 {
		t.Fatal("each demotion must return the start time it read before it restarted")
	}
	for _, want := range []string{
		"param([string]$Computer, $Credential, [int]$Seconds, $After, [long]$Since = 0)",
		"if (-not [bool]$gate.stillDC) {",
		"' is already demoted but takes no domain sign-in yet: either it has not restarted, or it cannot find the domain",
		"Set-DnsClientServerAddress -InterfaceIndex $a.InterfaceIndex -ServerAddresses (@($NewDC) + $others)",
		"[string]$request.localAdmin, [string]$request.newAddress) $credential",
		"$move @($oldIP, $spare, $prefix, $gateway, [string[]]@($oldIP))",
		"Get-ADDomainController -Server localhost -Filter *",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("the engine misses %q", want)
		}
	}
	if strings.Contains(text, "Restart-AndWait $source $credential 3600\n") || strings.Contains(text, "Restart-AndWait $target $credential 3600\n                [void]$notes.Add($target + ' is a member server again.')") {
		t.Fatal("a demoted DC is restarted over a new session")
	}
}

// A role move tries again for a while: a DC that has just been given the
// roles refuses to give them back at once (lab 2026-12-18: a roll back
// seconds after the move failed with "The directory service is unavailable",
// event 1837 error 9).
func TestDCMigrationScriptRetriesRoleMoves(t *testing.T) {
	text := string(dcScriptData)
	if n := strings.Count(text, "try { Move-ADDirectoryServerOperationMasterRole "); n != 2 {
		t.Fatalf("role moves inside a retry = %d, want 2", n)
	}
	if n := strings.Count(text, "Move-ADDirectoryServerOperationMasterRole"); n != 2 {
		t.Fatalf("role moves = %d, want 2 (each inside its retry)", n)
	}
	if n := strings.Count(text, "catch { if ((Get-Date) -gt $deadline) { throw }; Start-Sleep -Seconds 15 }"); n != 2 {
		t.Fatalf("bounded retries = %d, want 2", n)
	}
}

// After the new DC takes the old address every DC works out its replication
// links again (lab 2026-12-18: NEWDC2 was left with no inbound link, error
// 1722, until its next topology pass).
func TestDCMigrationScriptRefreshesReplicationAfterTheIPSwap(t *testing.T) {
	text := string(dcScriptData)
	swap := strings.Index(text, "'ipswap' {")
	kcc := strings.Index(text, "& repadmin.exe /kcc * 2>&1 | Out-Null")
	sync := strings.Index(text, "& repadmin.exe /syncall /AdeP 2>&1 | Out-Null")
	back := strings.Index(text, "did not answer at its new address")
	if swap < 0 || kcc < 0 || sync < 0 || back < 0 || !(swap < back && back < kcc && kcc < sync) {
		t.Fatalf("ipswap=%d back=%d kcc=%d syncall=%d", swap, back, kcc, sync)
	}
}
