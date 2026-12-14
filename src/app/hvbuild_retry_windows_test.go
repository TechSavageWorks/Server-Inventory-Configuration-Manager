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

// TestStoragePortalAddWaitsTestsAndRetriesInWindowsPowerShell runs the
// storage helpers every step script gets against stand-ins for the network
// and iSCSI cmdlets (HV-HOST03, 2026-12-07: the portal add right after the
// iSCSI address failed with "An internal error occurred").
func TestStoragePortalAddWaitsTestsAndRetriesInWindowsPowerShell(t *testing.T) {
	const mocks = `
$script:states = New-Object System.Collections.ArrayList
$script:link = 'Up'; $script:port = $true; $script:ping = $true; $script:jumboPing = $true
$script:known = @(); $script:fail = New-Object System.Collections.ArrayList; $script:adds = 0
function Start-Sleep { param([int]$Seconds) }
function Get-NetIPAddress { param($IPAddress, $AddressFamily, $InterfaceAlias, $ErrorAction)
    $s = 'Preferred'
    if ($script:states.Count -gt 0) { $s = [string]$script:states[0]; if ($script:states.Count -gt 1) { $script:states.RemoveAt(0) } }
    if ($s -eq 'missing') { return $null }
    return [pscustomobject]@{ IPAddress = $IPAddress; AddressState = $s; InterfaceIndex = 7; InterfaceAlias = 'iSCSI-A' }
}
function Get-NetAdapter { param($InterfaceIndex, [switch]$Physical, $ErrorAction)
    return [pscustomobject]@{ Name = 'iSCSI-A'; MacAddress = '00-15-5D-01-02-03'; Status = $script:link; InterfaceIndex = 7 }
}
function Test-SourcePort { param($Source, $Address, $Port) return $script:port }
function Test-SourcePing { param($Source, $Address, $Size) if ($Size -gt 0) { return $script:jumboPing } return $script:ping }
function Get-IscsiTargetPortal { param($ErrorAction) return $script:known }
function New-IscsiTargetPortal { param($TargetPortalAddress, $TargetPortalPortNumber, $InitiatorPortalAddress)
    $script:adds++
    if ($script:fail.Count -gt 0) { $m = [string]$script:fail[0]; $script:fail.RemoveAt(0); throw $m }
}
$p = @{ address = '10.10.100.100'; port = 3260; via = '10.10.100.13'; jumbo = $true }
$script:stepIndex = 0
function Run-Case { param([string]$Name, [scriptblock]$Setup)
    $script:states.Clear(); $script:fail.Clear(); $script:adds = 0
    $script:link = 'Up'; $script:port = $true; $script:ping = $true; $script:jumboPing = $true; $script:known = @()
    & $Setup
    $out = @(); $err = ''
    try { $out = @(Add-ISCSIPortal $p | ForEach-Object { [string]$_ }) } catch { $err = [string]$_.Exception.Message }
    return @{ name = $Name; out = $out; error = $err; adds = $script:adds }
}
$cases = @(
    (Run-Case 'late' { [void]$script:states.AddRange(@('Tentative', 'Tentative', 'Preferred')) }),
    (Run-Case 'retry' { [void]$script:fail.Add('An internal error occurred.') }),
    (Run-Case 'already' { [void]$script:fail.Add('The target portal already exists. (0xEFFF0004)') }),
    (Run-Case 'known' { $script:known = @([pscustomobject]@{ TargetPortalAddress = '10.10.100.100'; TargetPortalPortNumber = 3260 }) }),
    (Run-Case 'closed' { $script:port = $false }),
    (Run-Case 'dead' { $script:link = 'Disconnected' }),
    (Run-Case 'jumbo' { $script:port = $false; $script:jumboPing = $false }),
    (Run-Case 'twice' { [void]$script:fail.Add('An internal error occurred.'); [void]$script:fail.Add('An internal error occurred.') })
)
$meaning = ''
try { throw (New-Object System.Exception 'Connection to the target failed. (0xEFFF0003)') } catch { $f = Format-StepError $_; $meaning = $f.message + '|' + $f.code + '|' + $f.raw }
$timeout = ''
[void]$script:states.Add('Tentative')
try { Wait-AddressReady '10.10.100.13' 1 | Out-Null } catch { $timeout = [string]$_.Exception.Message }
ConvertTo-Json -InputObject @{ cases = $cases; meaning = $meaning; timeout = $timeout } -Depth 5 -Compress
`
	folder := t.TempDir()
	path := filepath.Join(folder, "storage-helpers.ps1")
	if err := os.WriteFile(path, []byte(hvBuildPrelude+hvBuildStoragePrelude+mocks), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", path).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	text := strings.TrimSpace(string(output))
	if i := strings.LastIndex(text, "\n"); i >= 0 {
		text = strings.TrimSpace(text[i+1:])
	}
	var got struct {
		Cases []struct {
			Name  string   `json:"name"`
			Out   []string `json:"out"`
			Error string   `json:"error"`
			Adds  int      `json:"adds"`
		} `json:"cases"`
		Meaning string `json:"meaning"`
		Timeout string `json:"timeout"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	byName := map[string]int{}
	for i, c := range got.Cases {
		byName[c.Name] = i
	}
	c := func(name string) (string, string, int) {
		x := got.Cases[byName[name]]
		return strings.Join(x.Out, "\n"), x.Error, x.Adds
	}
	if out, e, adds := c("late"); e != "" || adds != 1 || !strings.Contains(out, "Waiting for 10.10.100.13 to come up") {
		t.Fatalf("an address that comes up late: %q %q %d", out, e, adds)
	}
	if out, e, adds := c("retry"); e != "" || adds != 2 || !strings.Contains(out, "trying once more in 5 seconds") {
		t.Fatalf("a retry that works: %q %q %d", out, e, adds)
	}
	for _, name := range []string{"already", "known"} {
		if out, e, _ := c(name); e != "" || !strings.Contains(out, "already added") {
			t.Fatalf("%s: a portal that exists must count as done: %q %q", name, out, e)
		}
	}
	if _, e, adds := c("closed"); adds != 0 || !strings.Contains(e, "iSCSI-A (MAC 00-15-5D-01-02-03)") || !strings.Contains(e, "port 3260 is closed") {
		t.Fatalf("a closed port: %q", e)
	}
	if _, e, adds := c("dead"); adds != 0 || !strings.Contains(e, "the link is down") || !strings.Contains(e, "00-15-5D-01-02-03") {
		t.Fatalf("a dead link: %q", e)
	}
	if _, e, _ := c("jumbo"); !strings.Contains(e, "9000-byte ping") {
		t.Fatalf("a failed jumbo ping: %q", e)
	}
	if _, e, adds := c("twice"); adds != 2 || !strings.Contains(e, "internal error") {
		t.Fatalf("a portal that fails twice: %q %d", e, adds)
	}
	if !strings.HasPrefix(got.Meaning, "This node could not connect to the iSCSI portal") || !strings.Contains(got.Meaning, "|EFFF0003|") || !strings.Contains(got.Meaning, "Connection to the target failed") {
		t.Fatalf("the plain meaning and Windows' words: %q", got.Meaning)
	}
	if !strings.Contains(got.Timeout, "did not come up within 1 seconds") {
		t.Fatalf("an address that never comes up: %q", got.Timeout)
	}
}
