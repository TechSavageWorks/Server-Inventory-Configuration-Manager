package main

import (
	"strings"
	"testing"
)

// The storage step says before applying whether this node needs a restart
// before MPIO claims its disks, and after applying reports disks that
// still show once per path.
func TestHVBuildStorageStepSaysWhetherMPIONeedsARestart(t *testing.T) {
	plan := hvBuildFieldPlan(t)
	script, err := hvBuildScript(plan, "storage", "HV1.example.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Met 'MPIO already claims iSCSI disks on this node. No restart needed.'",
		"'A restart of ' + $env:COMPUTERNAME + ' will be needed '",
		"$mpioPaths = 4",
		"'before the disks show ' + $mpioPaths + ' paths.'",
		"$mpioNew = $true; Plan-Change 'Let Microsoft MPIO claim iSCSI disks'",
		"MPIO hasn''t claimed the disks yet",
		"(not a cluster member yet, so a restart is safe).",
		"Drain ' + $env:COMPUTERNAME + ' in cluster ",
		// The claim set by an earlier apply but not in force yet: the
		// preview reads the disks before it says no restart is needed.
		"$mpioBus = '^iSCSI$'",
		"elseif ($mpioTwice.Count -gt 0) { Note ('MPIO is set to claim the disks, but '",
		"[string]$_.BusType -match '^iSCSI$' -and",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("the storage script lacks %s", want)
		}
	}
	if strings.Index(script, "$mpioTwice = ") > strings.Index(script, "else { Met 'MPIO already claims") {
		t.Fatal("the preview says no restart is needed before it reads the disks")
	}
	if strings.Contains(script, "'iSCSI|Fibre|SAS'") {
		t.Fatal("local SAS data disks still count as LUNs in the storage step")
	}
	if strings.Contains(script, "(takes effect after a restart)") {
		t.Fatal("the storage script still says only that a restart is needed, not whether this node needs one")
	}
	// The restart step never restarts a cluster member that is not drained.
	restart := hvBuildRestartScript(plan)
	if !strings.Contains(restart, "$drain.member -and -not $drain.drained") || !strings.Contains(restart, "Block (") {
		t.Fatal("the restart step does not refuse an undrained cluster member")
	}
	// An outstanding MPIO claim is a restart change, so check 10's fix can do what it says.
	for _, want := range []string{"$mpioKind = 'iscsi'", "Get-MSDSMAutomaticClaimSettings)['iSCSI']", "-match '^iSCSI$'", "elseif ($mpioWait) { Plan-Change ('Restart '", "-or $mpioWait -or"} {
		if !strings.Contains(restart, want) {
			t.Fatalf("the restart step does not handle an outstanding MPIO claim: missing %q", want)
		}
	}
	if !strings.Contains(hvBuildRestartScript(hvBuildPlan{}), "$mpioKind = ''") {
		t.Fatal("a plan without SAN storage must not look for MPIO disks")
	}
}

func hvMPIOTestInput(claimed bool, disks int) *hvCheckInput {
	in := hvCheckTestInput()
	n := in.Nodes["HV-HOST02"]
	n.Disks = []hvCheckDisk{{Number: 0, Name: "BOOT", Bus: "SAS", Boot: true, System: true}}
	for i := 0; i < disks; i++ {
		n.Disks = append(n.Disks, hvCheckDisk{Number: 1 + i, Name: "ME4 LUN", Bus: "iSCSI", UniqueID: "600C0FF0", SizeBytes: 2e12})
	}
	n.MPIO = hvCheckMPIO{Installed: true, ClaimISCSI: claimed}
	n.Cluster = ""
	return in
}

func TestHVCheckMPIOWaitsForARestartOnlyWhenSafe(t *testing.T) {
	// Newly claimed: the LUN shows once per path; a node not yet in the
	// cluster is offered the restart.
	in := hvMPIOTestInput(true, 4)
	r := hvCheckOne(t, hvCheckRun(t, "disks", in), "HV-HOST02", "ME4 LUN")
	why := strings.Join(r.Evidence, " ")
	if r.Status != hvCheckFail || r.FixID != hvFixRestart || !strings.Contains(why, "MPIO hasn't claimed the disks yet. Restart HV-HOST02 (not a cluster member yet, so a restart is safe).") {
		t.Fatalf("newly claimed: %+v", r)
	}
	if m := hvCheckOne(t, hvCheckRun(t, "mpio", in), "HV-HOST02", "MPIO disks"); m.Status != hvCheckFail || m.FixID != hvFixRestart {
		t.Fatalf("mpio check, newly claimed: %+v", m)
	}
	// A cluster member that is not drained is never offered the restart.
	in.Nodes["HV-HOST02"].Cluster, in.Nodes["HV-HOST02"].ClusterNodeState, in.Nodes["HV-HOST02"].ClusterVMRoles = "HVCL01", "Up", 3
	r = hvCheckOne(t, hvCheckRun(t, "disks", in), "HV-HOST02", "ME4 LUN")
	if r.FixID == hvFixRestart || !strings.Contains(strings.Join(r.Evidence, " "), "Drain HV-HOST02 in cluster HVCL01 first") {
		t.Fatalf("undrained member: %+v", r)
	}
	// Once paused and drained, it is.
	in.Nodes["HV-HOST02"].ClusterNodeState, in.Nodes["HV-HOST02"].ClusterVMRoles = "Paused", 0
	if r = hvCheckOne(t, hvCheckRun(t, "disks", in), "HV-HOST02", "ME4 LUN"); r.FixID != hvFixRestart {
		t.Fatalf("drained member: %+v", r)
	}
	// Claim off: the storage step is the fix, not a restart.
	in = hvMPIOTestInput(false, 4)
	if r = hvCheckOne(t, hvCheckRun(t, "disks", in), "HV-HOST02", "ME4 LUN"); r.FixID != hvFixStorage {
		t.Fatalf("not claimed: %+v", r)
	}
	// After the restart: one disk with four paths passes both checks.
	in = hvMPIOTestInput(true, 1)
	in.Plan.Storage.Portals = []string{"10.0.20.50:3260", "10.0.21.50:3260"}
	in.Nodes["HV-HOST02"].MPIO.Disks = []hvCheckMPIODisk{{Name: "MPIO Disk1", UniqueID: "600C0FF0", DSM: "Microsoft DSM", Policy: "Round Robin", Paths: 4, States: []string{"Active/Optimized", "Active/Optimized", "Active/Unoptimized", "Active/Unoptimized"}}}
	if r = hvCheckOne(t, hvCheckRun(t, "disks", in), "HV-HOST02", "ME4 LUN"); r.Status != hvCheckPass {
		t.Fatalf("after restart, disk: %+v", r)
	}
	for _, m := range hvCheckRun(t, "mpio", in) {
		if m.Target == "HV-HOST02" && m.Status == hvCheckFail {
			t.Fatalf("after restart, mpio: %+v", m)
		}
	}
}

// A local data disk (SAS, NVMe) on a node whose array presents no LUN yet
// is never taken as a SAN disk waiting for a restart.
func TestHVCheckMPIOIgnoresLocalDataDisks(t *testing.T) {
	in := hvMPIOTestInput(true, 0)
	in.Nodes["HV-HOST02"].Disks = append(in.Nodes["HV-HOST02"].Disks,
		hvCheckDisk{Number: 1, Name: "Local data", Bus: "SAS", UniqueID: "5000C500"},
		hvCheckDisk{Number: 2, Name: "Scratch", Bus: "NVMe", UniqueID: "eui.0025"})
	for _, m := range hvCheckRun(t, "mpio", in) {
		if m.Target == "HV-HOST02" && m.Item == "MPIO disks" && (m.Status == hvCheckFail || m.FixID == hvFixRestart) {
			t.Fatalf("a local data disk was taken for a SAN LUN waiting for a restart: %+v", m)
		}
	}
	// A clustered disk counts whatever its bus says.
	in.Nodes["HV-HOST02"].Disks[1].Clustered = true
	if m := hvCheckOne(t, hvCheckRun(t, "mpio", in), "HV-HOST02", "MPIO disks"); m.FixID != hvFixRestart {
		t.Fatalf("a clustered disk was not taken for a shared LUN: %+v", m)
	}
	// A Fibre Channel plan counts Fibre Channel disks, not iSCSI ones.
	in = hvMPIOTestInput(true, 2)
	in.Plan.Storage.Kind = "fc"
	if hvCheckSANDisksSeen(in.Plan, in.Nodes["HV-HOST02"]) {
		t.Fatal("an iSCSI disk counted for a Fibre Channel plan")
	}
	in.Nodes["HV-HOST02"].Disks[1].Bus = "Fibre Channel"
	if !hvCheckSANDisksSeen(in.Plan, in.Nodes["HV-HOST02"]) {
		t.Fatal("a Fibre Channel disk did not count for a Fibre Channel plan")
	}
}

// A Fibre Channel array not yet registered with Microsoft DSM needs the
// storage step, not a restart: a restart alone never sets up the claim.
func TestHVCheckFibreChannelRestartNeedsTheArrayRegistered(t *testing.T) {
	in := hvMPIOTestInput(true, 2)
	in.Plan.Storage.Kind = "fc"
	node := in.Nodes["HV-HOST02"]
	node.Disks[1].Bus = "Fibre Channel"
	node.MPIO.Installed = true
	node.MPIO.PendingInstall = false
	node.MPIO.ClaimFC = false
	if hvCheckMPIOWaitsForRestart(in.Plan, node) {
		t.Fatal("an unregistered Fibre Channel array was taken as waiting only for a restart")
	}
	for _, m := range hvCheckRun(t, "mpio", in) {
		if m.Target == "HV-HOST02" && m.FixID == hvFixRestart {
			t.Fatalf("restart offered before the array is registered: %+v", m)
		}
	}
	node.MPIO.ClaimFC = true
	if !hvCheckMPIOWaitsForRestart(in.Plan, node) {
		t.Fatal("a registered Fibre Channel array with a disk once per path did not wait for a restart")
	}
	if !strings.Contains(hvCheckScript(hvCheckWant{}), "claimFc") {
		t.Fatal("the check script does not read the Fibre Channel claim")
	}
}

// A node whose cluster service is stopped or starting is still a member
// (the cluster registry key says so) and counts as not drained, so the
// restart step blocks it instead of calling a restart safe.
func TestHVBuildClusterDrainKeepsMembershipWhenTheServiceIsStopped(t *testing.T) {
	i := strings.Index(hvBuildPrelude, "function Get-ClusterDrain")
	j := strings.Index(hvBuildPrelude, "function Get-RestartSafety")
	if i < 0 || j < i {
		t.Fatal("Get-ClusterDrain not found")
	}
	body := hvBuildPrelude[i:j]
	member := strings.Index(body, "$r.member = $true")
	svc := strings.Index(body, "ClusSvc")
	if member < 0 || svc < 0 || svc < member {
		t.Fatalf("membership must come from the registry before the service is checked:\n%s", body)
	}
}
