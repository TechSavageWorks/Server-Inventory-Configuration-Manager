package main

import (
	"strings"
	"testing"
	"time"
)

// The field case of 2026-12-07: MCHCDentalSQL-Replacement's "Before first
// start" checkpoint was recorded on HV-HOST01 but the VM moved to
// HV-HOST02, the same VM had four records from earlier migrations, and
// another VM keeps a checkpoint this application did not make.
func TestCheckpointScanFollowsTheVMAndClosesStaleRecords(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	made := now.Add(-5 * 24 * time.Hour)
	vm := "1111-dental"
	records := []tcRecord{
		{ID: "r1", VM: "MCHCDentalSQL-Replacement", HyperVID: vm, Host: "HV-HOST01", CheckpointID: "cp-live", Name: tcFirstStartName, State: tcStateKept, Created: made},
		{ID: "r2", VM: "MCHCDentalSQL-Replacement", HyperVID: vm, Host: "HV-HOST01", CheckpointID: "cp-old1", Name: tcFirstStartName, State: tcStateKept, Created: made.Add(-time.Hour)},
		{ID: "r3", VM: "MCHCDentalSQL-Replacement", HyperVID: vm, Host: "HV-HOST01", CheckpointID: "cp-live", Name: tcFirstStartName, State: tcStateKept, Created: made.Add(-2 * time.Hour)},
		{ID: "r4", VM: "MCHCDentalSQL-Replacement", HyperVID: "2222-earlier-copy", Host: "HV-HOST01", CheckpointID: "cp-old2", Name: tcFirstStartName, State: tcStateKept, Created: made.Add(-3 * time.Hour)},
	}
	answers := []tcScanAnswer{
		{Computer: "HV-HOST01", Listed: true, All: []string{"3333-other"}, Nodes: []string{"HV-HOST01", "HV-HOST02"},
			VMs: []tcScanVM{{ID: "3333-other", Name: "APP01", Checkpoints: []tcScanCp{{ID: "cp-theirs", Name: "Before patching", Created: made.Format(time.RFC3339)}}}}},
		{Computer: "HV-HOST02", Listed: true, All: []string{vm}, Nodes: []string{"HV-HOST01", "HV-HOST02"},
			VMs: []tcScanVM{{ID: vm, Name: "MCHCDentalSQL-Replacement", State: "Running", Checkpoints: []tcScanCp{{ID: "cp-live", Name: tcFirstStartName, Created: made.Format(time.RFC3339)}}}}},
		// The same clustered VM read again through the other node is one finding.
		{Computer: "HV-HOST02", Listed: true, All: []string{vm},
			VMs: []tcScanVM{{ID: vm, Name: "MCHCDentalSQL-Replacement", Checkpoints: []tcScanCp{{ID: "cp-live", Name: tcFirstStartName, Created: made.Format(time.RFC3339)}}}}},
	}
	res := tcJudgeScan(answers, map[string]string{}, records, map[string]string{vm: "MCHCDentalSQL-Replacement"}, now, 24)
	live := 0
	for _, f := range res.View.Findings {
		if f.CheckpointID == "cp-live" {
			live++
			if f.Computer != "HV-HOST02" || !f.Owned || f.RecordID != "r1" {
				t.Fatalf("the live checkpoint must be found on its current node and owned by r1: %+v", f)
			}
		}
		if f.CheckpointID == "cp-theirs" && f.Owned {
			t.Fatalf("a checkpoint this application did not make must never be owned: %+v", f)
		}
	}
	if live != 1 {
		t.Fatalf("the live checkpoint must be one finding, got %d", live)
	}
	gone := map[string]string{}
	for _, id := range res.Gone {
		gone[id] = res.GoneWhy[id]
	}
	if _, ok := gone["r1"]; ok {
		t.Fatal("the record of the live checkpoint must stay open")
	}
	if !strings.Contains(gone["r2"], "Already gone") {
		t.Fatalf("a record whose checkpoint is not on the VM must close as already gone: %q", gone["r2"])
	}
	if !strings.Contains(gone["r3"], "same checkpoint") {
		t.Fatalf("a second record of the same checkpoint must close: %q", gone["r3"])
	}
	if !strings.Contains(gone["r4"], "no Hyper-V host") {
		t.Fatalf("a record of a VM no host has must close: %q", gone["r4"])
	}
	if strings.Join(res.View.Nodes, ",") != "HV-HOST01,HV-HOST02" {
		t.Fatalf("the cluster nodes must be learned: %v", res.View.Nodes)
	}
}

// A scan that could not read every host never closes a record for a VM it
// did not find, and neither does one that never read the record's host.
func TestCheckpointScanKeepsRecordsWhenAHostWasNotRead(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	records := []tcRecord{{ID: "r1", VM: "APP01", HyperVID: "vm-1", Host: "HV-HOST03", CheckpointID: "cp", State: tcStateKept, Created: now}}
	answers := []tcScanAnswer{{Computer: "HV-HOST01", Listed: true, All: []string{"vm-2"}}}
	if res := tcJudgeScan(answers, map[string]string{"HV-HOST02": "refused"}, records, nil, now, 24); len(res.Gone) != 0 {
		t.Fatalf("a scan with a failed host must not close records: %v", res.Gone)
	}
	if res := tcJudgeScan(answers, map[string]string{}, records, nil, now, 24); len(res.Gone) != 0 {
		t.Fatalf("a scan that never read the record's host must not close it: %v", res.Gone)
	}
	old := []tcScanAnswer{{Computer: "HV-HOST03"}}
	if res := tcJudgeScan(old, map[string]string{}, records, nil, now, 24); len(res.Gone) != 0 {
		t.Fatalf("an answer without the full VM list must not close records: %v", res.Gone)
	}
}

func TestCheckpointScanOnlyReadsAndListsClusterNodes(t *testing.T) {
	script := tcScanScript("Write-Output (%s)")
	for _, want := range []string{"FailoverClusters\\Get-ClusterNode", "all = $all", "listed = $true"} {
		if !strings.Contains(script, want) {
			t.Fatalf("scan script lacks %q", want)
		}
	}
	for _, bad := range []string{"Remove-VMSnapshot", "Set-", "Stop-VM", "Move-"} {
		if strings.Contains(script, bad) {
			t.Fatalf("scan script must only read, found %q", bad)
		}
	}
}
