//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hvLMFakeModules writes stand-in FailoverClusters and Hyper-V modules that
// answer the live migration test's reads: APP01 runs on HV-HOST01 with the
// memory in SIMM_FAKE_VM_MB, and any HV-HOST node answers Invoke-Command
// with the free memory in SIMM_FAKE_FREE_MB. Nothing in them changes
// anything.
func hvLMFakeModules(t *testing.T) string {
	root := t.TempDir()
	write := func(name, body string) {
		folder := filepath.Join(root, name)
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, name+".psm1"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("FailoverClusters", `
function Get-ClusterGroup { param($Cluster, $Name, $ErrorAction)
    if ($Name -ne 'APP01') { return $null }
    [pscustomobject]@{ Name = 'APP01'; GroupType = 'VirtualMachine'; State = 'Online'; OwnerNode = [pscustomobject]@{ Name = 'HV-HOST01' } }
}
function Get-ClusterNode { param($Cluster, $ErrorAction)
    'HV-HOST01', 'HV-HOST02', 'HV-HOST03' | ForEach-Object { [pscustomobject]@{ Name = $_; State = 'Up' } }
}
function Get-ClusterResource { param($Cluster, $ErrorAction)
    [pscustomobject]@{ Name = 'Virtual Machine APP01'; OwnerGroup = 'APP01'; ResourceType = 'Virtual Machine'; State = 'Online' }
}
function Get-ClusterResourceType { param($Cluster, $Name, $ErrorAction) [pscustomobject]@{ Name = $Name } }
function Get-ClusterParameter { param([Parameter(ValueFromPipeline = $true)]$InputObject, $Name, $ErrorAction)
    process { if ($Name -eq 'VmID') { [pscustomobject]@{ Value = '6c1f2a3b-0000-4000-8000-000000000001' } } else { [pscustomobject]@{ Value = '' } } }
}
function Get-ClusterNetwork { param($Cluster, $ErrorAction)
    [pscustomobject]@{ Name = 'Management'; Role = 3; Id = 'a' }
    [pscustomobject]@{ Name = 'LiveMigration'; Role = 1; Id = 'b' }
    [pscustomobject]@{ Name = 'iSCSI-A'; Role = 0; Id = 'c' }
}
function Invoke-Command { param($ComputerName, $ScriptBlock, $ErrorAction, $ArgumentList)
    if ($ComputerName -like 'HV-HOST*') { return @{ availableMB = [int64]$env:SIMM_FAKE_FREE_MB; windowsMB = [int64]$env:SIMM_FAKE_FREE_MB; hypervMB = -1; certs = @() } }
    throw ('Not reachable: ' + $ComputerName)
}
Export-ModuleMember -Function *
`)
	write("Hyper-V", `
function Get-VM { param($ComputerName, $Id, $ErrorAction)
    [pscustomobject]@{ Name = 'APP01'; Id = $Id; MemoryAssigned = [int64]$env:SIMM_FAKE_VM_MB * 1MB; MemoryStartup = 0; NetworkAdapters = @([pscustomobject]@{ IPAddresses = @('192.0.2.50', 'fe80::1') }) }
}
function Get-VMProcessor { param($VM, $ErrorAction) [pscustomobject]@{ CompatibilityForMigrationEnabled = $true } }
function Get-VMSecurity { param($VM, $ErrorAction) [pscustomobject]@{ TpmEnabled = $false } }
Export-ModuleMember -Function *
`)
	return root
}

// TestLiveMigrationTestPreviewRunsEndToEnd runs the test's preview through
// runHVBuild exactly as Verify does (this computer, no -Computers), which
// in 3.5.19 ended with "the Hyper-V build engine wrote no result" for every
// VM (2026-12-08). It must list the move with memory, processor, TPM and
// networks, block a node short of memory with the numbers, and refuse the
// node the VM already runs on.
func TestLiveMigrationTestPreviewRunsEndToEnd(t *testing.T) {
	modules := hvLMFakeModules(t)
	t.Setenv("PSModulePath", modules+";"+os.Getenv("PSModulePath"))
	a := &application{powerShellPath: powershellPath()}
	a.update.appDataRoot = t.TempDir()
	plan := hvCheckTestPlan()
	plan.Nodes = append(plan.Nodes, hvBuildNode{Name: "HV-HOST03"})

	preview := func(id string) hvBuildRun {
		t.Helper()
		step, ok := hvBuildStepByID(plan, id)
		if !ok {
			t.Fatalf("no step %s", id)
		}
		script, err := hvBuildScript(plan, step.ID, hvBuildHere)
		if err != nil {
			t.Fatal(err)
		}
		var answer struct {
			Runs []hvBuildRun `json:"runs"`
		}
		if err := a.runHVBuild(context.Background(), "Run", []string{hvBuildHere}, script, nil, false, false, "", "", nil, &answer); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if len(answer.Runs) != 1 || answer.Runs[0].Output == nil {
			t.Fatalf("%s: answer %+v", id, answer)
		}
		return answer.Runs[0]
	}

	t.Setenv("SIMM_FAKE_VM_MB", "4096")
	t.Setenv("SIMM_FAKE_FREE_MB", "16384")
	run := preview("lmtest:HV-HOST03|APP01")
	out := run.Output
	notes := strings.Join(out.Notes, " ")
	if run.Error != "" || out.Error != "" || len(out.Blocks) != 0 || len(out.Changes) != 1 || !strings.Contains(out.Changes[0], "Live migrate APP01 from HV-HOST01 to HV-HOST03, then back to HV-HOST01, pinging 192.0.2.50") {
		t.Fatalf("preview %+v / %+v", run, out)
	}
	for _, want := range []string{"Runs on HV-HOST01 now", "needs 4,096 MB", "can give 16,384 MB", "Processor compatibility for migration: on", "Virtual TPM: none", "Live migration networks: Management, LiveMigration."} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q: %s", want, notes)
		}
	}
	if stay := preview("lmtest:HV-HOST03!|APP01").Output; len(stay.Changes) != 1 || strings.Contains(stay.Changes[0], "back to") {
		t.Fatalf("one-way preview %+v", stay)
	}

	t.Setenv("SIMM_FAKE_FREE_MB", "1024")
	short := preview("lmtest:HV-HOST03|APP01").Output
	if len(short.Changes) != 0 || len(short.Blocks) != 1 || !strings.Contains(short.Blocks[0], "needs 4,096 MB of memory; HV-HOST03 can give 1,024 MB") {
		t.Fatalf("short of memory %+v", short)
	}

	t.Setenv("SIMM_FAKE_FREE_MB", "16384")
	owner := preview("lmtest:HV-HOST01|APP01").Output
	if len(owner.Changes) != 0 || len(owner.Blocks) != 1 || !strings.Contains(owner.Blocks[0], "already runs on HV-HOST01") {
		t.Fatalf("the owner as target %+v", owner)
	}
}

// TestBuildEngineWithoutAnAnswerShowsItsOutput stands a program that writes
// an error and no result in for PowerShell: the error names the exit code
// and what it wrote, never "wrote no result", and the command is logged.
func TestBuildEngineWithoutAnAnswerShowsItsOutput(t *testing.T) {
	where := filepath.Join(os.Getenv("SystemRoot"), "System32", "where.exe")
	if _, err := os.Stat(where); err != nil {
		t.Skip("where.exe is not here")
	}
	a := &application{powerShellPath: where}
	a.update.appDataRoot = t.TempDir()
	var answer struct{}
	err := a.runHVBuild(context.Background(), "Run", []string{hvBuildHere}, "Write-Output 1", nil, false, false, "", "", nil, &answer)
	if err == nil {
		t.Fatal("no error")
	}
	text := err.Error()
	if strings.Contains(text, "wrote no result") || !strings.Contains(text, "exit code") || !strings.Contains(text, "It wrote:") || !strings.Contains(text, "Press Preview again") {
		t.Fatalf("%s", text)
	}
	logged := ""
	for _, entry := range a.vmware.logs {
		logged += entry.Text + "\n"
	}
	if !strings.Contains(logged, "Hyper-V build engine: "+where) || strings.Contains(logged, " -Computers") {
		t.Fatalf("log %s", logged)
	}
}
