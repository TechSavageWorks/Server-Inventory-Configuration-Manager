package main

import (
	"strings"
	"testing"
	"time"
)

// hvOwnerMCHCInput is the MCHC case (HV-HOST03, 3.5.17): the network step
// applied cleanly, Connect storage has not run, so both iSCSI adapters hold
// only an APIPA address and the four jumbo pings to the array's portals
// fail. Fixture-tested only; not yet run on a real host.
func hvOwnerMCHCInput() *hvCheckInput {
	in := hvCheckTestInput()
	in.Plan.Storage.Portals = []string{"10.0.20.50:3260", "10.0.20.52:3260", "10.0.21.50:3260", "10.0.21.52:3260"}
	n := in.Nodes["HV-HOST02"]
	for _, i := range []int{2, 3} {
		n.Adapters[i].IPs = nil
		n.Adapters[i].DHCP = true
		n.Adapters[i].APIPA = []string{"169.254.7.1"}
	}
	n.ISCSI.Sessions, n.ISCSI.Logins = nil, nil
	n.Pings = []hvCheckPing{
		{From: "10.0.20.12", To: "10.0.20.50", Size: 8972}, {From: "10.0.20.12", To: "10.0.20.52", Size: 8972},
		{From: "10.0.21.12", To: "10.0.21.50", Size: 8972}, {From: "10.0.21.12", To: "10.0.21.52", Size: 8972},
	}
	return in
}

func hvOwnerVerify(t *testing.T, in *hvCheckInput, step string, done map[string]bool) *hvCheckRunView {
	t.Helper()
	results := append(hvCheckRun(t, "adapters", in), hvCheckRun(t, "jumbo", in)...)
	view := &hvCheckRunView{Key: step, Step: step, Results: results}
	hvCheckApplyOwners(in.Plan, view, done)
	return view
}

func TestHVCheckStepVerifyWaitsForTheStepThatOwnsACheck(t *testing.T) {
	in := hvOwnerMCHCInput()
	done := map[string]bool{"roles": true, "restart": true, "network": true}
	view := hvOwnerVerify(t, in, "network", done)
	if view.Counts[hvCheckFail] != 0 || view.Counts[hvCheckWait] != 6 || view.Worst != hvCheckPass {
		t.Fatalf("step 4 verify: counts %v worst %s: %+v", view.Counts, view.Worst, view.Results)
	}
	storage := hvCheckStepNumber(in.Plan, "storage")
	for _, r := range view.Results {
		if r.Status != hvCheckWait {
			continue
		}
		if r.FixID != "" || r.Owner != "storage" || !strings.HasPrefix(r.Waiting, "Waiting for step "+storage+" (") {
			t.Fatalf("waiting result: %+v", r)
		}
	}
	if !strings.Contains(view.StepText, "not run yet (6 checks waiting)") {
		t.Fatalf("step text: %q", view.StepText)
	}
	if text := hvCheckSummaryText(view); !strings.Contains(text, "6 waiting for later steps") || strings.Contains(text, "failed") {
		t.Fatalf("summary: %q", text)
	}

	// Once Connect storage has run, the same six grade as failures.
	done["storage"] = true
	view = hvOwnerVerify(t, in, "network", done)
	if view.Counts[hvCheckFail] != 6 || view.Counts[hvCheckWait] != 0 {
		t.Fatalf("after storage: %v", view.Counts)
	}
	// Verify everything treats a step not run as later too.
	delete(done, "storage")
	view = hvOwnerVerify(t, in, hvCheckStepAll, done)
	if view.Counts[hvCheckWait] != 6 || view.Counts[hvCheckFail] != 0 {
		t.Fatalf("verify everything: %v", view.Counts)
	}
}

func TestHVCheckAddressSetOutsideTheAppGradesAtOnce(t *testing.T) {
	in := hvOwnerMCHCInput()
	n := in.Nodes["HV-HOST02"]
	n.Adapters[2].IPs, n.Adapters[2].APIPA, n.Adapters[2].DHCP = []string{"10.0.20.12/24"}, nil, false
	view := hvOwnerVerify(t, in, "network", map[string]bool{"network": true})
	// ISCSI-A's own check passes; its two pings fail and are graded,
	// because the address they leave from is on the node.
	if a := hvCheckOne(t, view.Results, "HV-HOST02", "ISCSI-A"); a.Status != hvCheckPass {
		t.Fatalf("ISCSI-A: %+v", a)
	}
	if view.Counts[hvCheckFail] != 2 || view.Counts[hvCheckWait] != 3 {
		t.Fatalf("counts: %v %+v", view.Counts, view.Results)
	}
}

func TestHVCheckVLANLeftOnASwitchMember(t *testing.T) {
	in := hvCheckTestInput()
	in.Plan.Switches = []hvBuildSwitch{{Name: "VM", ManagementOS: true, ManagementVLAN: "120"}}
	in.Nodes["HV-HOST02"].Adapters[0].VLAN = 120
	results := hvCheckRun(t, "adapters", in)
	r := hvCheckOne(t, results, "HV-HOST02", "NIC1 VLAN ID")
	want := "VLAN ID 120 is still set on NIC1's card. Set it to 0; the management vNIC carries VLAN 120."
	if r.Status != hvCheckFail || r.Owner != "network" || !strings.Contains(strings.Join(r.Evidence, " "), want) {
		t.Fatalf("VLAN 120: %+v", r)
	}
	if ok := hvCheckOne(t, results, "HV-HOST02", "NIC2 VLAN ID"); ok.Status != hvCheckPass {
		t.Fatalf("VLAN 0: %+v", ok)
	}
}

func TestHVCheckSpareDHCPPortIsAReviewForHostSettings(t *testing.T) {
	in := hvCheckTestInput()
	n := in.Nodes["HV-HOST02"]
	n.Adapters = append(n.Adapters, hvCheckNIC{Name: "LM-2", MAC: "00-15-5D-00-00-06", Status: "Up", DHCP: true, APIPA: []string{"169.254.1.1"}})
	r := hvCheckOne(t, hvCheckRun(t, "adapters", in), "HV-HOST02", "LM-2")
	want := "Spare port with DHCP on and no address. Step " + hvCheckStepNumber(in.Plan, "hostsettings") + " (Host settings) turns DHCP off."
	if r.Status != hvCheckWarn || r.Owner != "hostsettings" || r.FixID != hvFixHostSettings || !strings.Contains(strings.Join(r.Evidence, " "), want) {
		t.Fatalf("spare port: %+v", r)
	}
	if !strings.Contains(hvBuildSparePortsScript(in.Plan, "HV-HOST02"), "Set-NetIPInterface") {
		t.Fatalf("host settings does not turn DHCP off on spare ports")
	}
}

func TestHVCheckEveryStepGroupsWaitingChecksByStep(t *testing.T) {
	in := hvOwnerMCHCInput()
	view := hvOwnerVerify(t, in, hvCheckStepAll, map[string]bool{"network": true})
	net, sto := hvCheckStepNumber(in.Plan, "network"), hvCheckStepNumber(in.Plan, "storage")
	want := "Step " + net + ": all passed · Step " + sto + ": not run yet (6 checks waiting)"
	if view.StepText != want {
		t.Fatalf("got %q, want %q", view.StepText, want)
	}
}

func TestHVCheckUnreachedComputerNeverWaits(t *testing.T) {
	in := hvOwnerMCHCInput()
	in.Nodes["HV-HOST02"].Reached = false
	view := hvOwnerVerify(t, in, "network", map[string]bool{})
	if view.Counts[hvCheckWait] != 0 || view.Counts[hvCheckFail] == 0 {
		t.Fatalf("unreached: %v", view.Counts)
	}
}

func TestHVCheckDoneStepsComeFromTheRecord(t *testing.T) {
	record := &hvCheckRecord{Applied: map[string]time.Time{"network": {}}, Runs: map[string]*hvCheckRunView{
		"roles": {Phase: hvCheckPost}, "storage": {Phase: hvCheckPost, Error: "could not run"},
	}}
	done := hvCheckDoneSteps(record, map[string]bool{"restart": true})
	if !done["network"] || !done["roles"] || !done["restart"] || done["storage"] {
		t.Fatalf("done: %v", done)
	}
}
