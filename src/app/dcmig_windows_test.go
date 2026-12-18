//go:build windows

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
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
