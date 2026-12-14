package main

import (
	"strings"
	"testing"
)

func hvHealthInput() *hvCheckInput {
	in := hvCheckTestInput()
	in.Cluster = &hvCheckCluster{Name: "HVCL01", Groups: []hvCheckClusterGroup{
		{Name: "APP01", Type: "VirtualMachine", Owner: "HV-HOST01"},
		{Name: "GONE01", Type: "VirtualMachine", Owner: "HV-HOST02"},
	}}
	one, two := in.Nodes["HV-HOST01"], in.Nodes["HV-HOST02"]
	one.Guests = []hvCheckGuest{
		{Name: "APP01", ID: "11111111-1111-1111-1111-111111111111", State: "Running", Clustered: true, KVP: "OK", GSI: "OK", Heartbeat: "OK"},
		{Name: "SQL01", ID: "22222222-2222-2222-2222-222222222222", State: "Off", Clustered: true, Checkpoints: []string{"Before patch"}, DiffDisks: []string{`C:\VMs\SQL01_1.avhdx`}},
		{Name: "LOCAL01", ID: "33333333-3333-3333-3333-333333333333", State: "Running", KVP: "off", GSI: "off", Heartbeat: "No Contact"},
	}
	two.Guests = []hvCheckGuest{
		{Name: "SQL01", ID: "44444444-4444-4444-4444-444444444444", State: "Off", Clustered: false},
		{Name: "DESK01", ID: "55555555-5555-5555-5555-555555555555", State: "Running", Clustered: true, DiffDisks: []string{`C:\VMs\DESK01_9.avhdx`}, KVP: "OK", GSI: "OK", Heartbeat: "OK"},
	}
	one.Ports = []hvCheckPort{{To: "HV-HOST02", Port: 445, OK: true}, {To: "HV-HOST02", Port: 135, OK: false}}
	one.SMB = hvCheckSMB{Read: true, TempShares: []string{`{0A1B2C3D-0000-1111-2222-333344445555} (D:\Temp)`}, Mixed: []string{`HV-HOST02: MATCHC\hubtech, MATCHC\admin`}}
	two.SMB = hvCheckSMB{Read: true}
	one.Services = []hvCheckService{
		{Name: "SQLAgent", Display: "SQL Server Agent", State: "Running", StartMode: "Auto", Account: `MATCHC\jsmith`},
		{Name: "AppSvc", Display: "App service", State: "Running", StartMode: "Auto", Account: `MATCHC\svc-app`},
		{Name: "Gmsa", Display: "Managed", State: "Running", StartMode: "Auto", Account: `MATCHC\app-gmsa$`},
		{Name: "MMS", Display: "Acronis Managed Machine Service", State: "Stopped", StartMode: "Auto", Account: "LocalSystem"},
		{Name: "SentinelAgent", Display: "Sentinel Agent", State: "Running", StartMode: "Auto", Account: "LocalSystem"},
	}
	return in
}

func TestHealthCheckFindsDuplicateAndUnclusteredVMs(t *testing.T) {
	res := hvCheckRun(t, "cluster-vms", hvHealthInput())
	dup := hvCheckOne(t, res, "HVCL01", "VM SQL01")
	if dup.Status != hvCheckFail || !strings.Contains(dup.Actual, "On 2 hosts") {
		t.Fatalf("duplicate: %+v", dup)
	}
	local := hvCheckOne(t, res, "HV-HOST01", "VM LOCAL01")
	if local.Status != hvCheckWarn {
		t.Fatalf("not clustered: %+v", local)
	}
	gone := hvCheckOne(t, res, "HVCL01", "Role GONE01")
	if gone.Status != hvCheckWarn {
		t.Fatalf("role without a VM: %+v", gone)
	}
}

func TestHealthCheckFlagsCheckpointsAndOrphanedDifferencingDisks(t *testing.T) {
	res := hvCheckRun(t, "vm-checkpoints", hvHealthInput())
	if r := hvCheckOne(t, res, "HV-HOST01", "VM SQL01"); r.Status != hvCheckWarn || !strings.Contains(strings.Join(r.Evidence, " "), "SQL01_1.avhdx") {
		t.Fatalf("checkpoint: %+v", r)
	}
	if r := hvCheckOne(t, res, "HV-HOST02", "VM DESK01"); r.Status != hvCheckFail {
		t.Fatalf("avhdx without checkpoint: %+v", r)
	}
}

func TestHealthCheckGuestServicesPortsSMBAndAccounts(t *testing.T) {
	in := hvHealthInput()
	if r := hvCheckOne(t, hvCheckRun(t, "guest-services", in), "HV-HOST01", "VM LOCAL01"); r.Status != hvCheckWarn || !strings.Contains(r.Actual, "data exchange off") {
		t.Fatalf("guest services: %+v", r)
	}
	ports := hvCheckRun(t, "node-ports", in)
	if r := hvCheckOne(t, ports, "HV-HOST01", "To HV-HOST02 RPC"); r.Status != hvCheckFail {
		t.Fatalf("port 135: %+v", r)
	}
	smb := hvCheckRun(t, "smb-sessions", in)
	if r := hvCheckOne(t, smb, "HV-HOST01", "Connections as two accounts"); r.Status != hvCheckWarn || !strings.Contains(strings.Join(r.Evidence, " "), "1219") {
		t.Fatalf("1219: %+v", r)
	}
	if r := hvCheckOne(t, smb, "HV-HOST02", "SMB"); r.Status != hvCheckPass {
		t.Fatalf("clean SMB: %+v", r)
	}
	acc := hvCheckRun(t, "service-accounts", in)
	if r := hvCheckOne(t, acc, "HV-HOST01", "SQL Server Agent"); r.Status != hvCheckWarn || !strings.Contains(r.Actual, "person") {
		t.Fatalf("person account: %+v", r)
	}
	if r := hvCheckOne(t, acc, "HV-HOST01", "Managed"); r.Status != hvCheckPass {
		t.Fatalf("gMSA: %+v", r)
	}
	if r := hvCheckOne(t, hvCheckRun(t, "backup-agent", in), "HV-HOST01", "Acronis"); r.Status != hvCheckWarn {
		t.Fatalf("stopped backup agent: %+v", r)
	}
	edr := hvCheckOne(t, hvCheckRun(t, "edr", in), "HV-HOST01", "Endpoint protection")
	if edr.Status != hvCheckPass || !strings.Contains(edr.Actual, "Sentinel Agent") {
		t.Fatalf("EDR is information only: %+v", edr)
	}
}

func TestHealthChecksFailAComputerThatDidNotAnswer(t *testing.T) {
	in := hvHealthInput()
	in.Nodes["HV-HOST02"].Reached = false
	in.Nodes["HV-HOST02"].Error = "WinRM refused"
	for _, id := range []string{"cluster-vms", "vm-checkpoints", "guest-services", "smb-sessions", "service-accounts", "backup-agent", "edr"} {
		if r := hvCheckOne(t, hvCheckRun(t, id, in), "HV-HOST02", ""); r.Status != hvCheckFail {
			t.Errorf("%s: an unreached computer is %s", id, r.Status)
		}
	}
}

func TestHealthReadsAreInEveryCheckScriptWithPeers(t *testing.T) {
	plan := hvCheckTestPlan()
	wants := hvCheckWants(plan, []string{"HV-HOST01"})
	if len(wants) < 2 || len(wants[0].Peers) != len(wants)-1 {
		t.Fatalf("peers: %+v", wants)
	}
	script := hvCheckScript(wants[0])
	for _, want := range []string{"Hyper-V\\Get-VM", "Get-SmbShare", "Get-SmbConnection", "Win32_Service", "$wantPeers = @(", "6C09BB55-D683-4DA0-8931-C9BF705F6480"} {
		if !strings.Contains(script, want) {
			t.Errorf("check script lacks %q", want)
		}
	}
}
