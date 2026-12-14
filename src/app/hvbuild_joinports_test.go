package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// hvBuildMCHCLayout is VMHOST003's network layout before it was rebuilt as
// HV-HOST03 (2026-12-07): vSwitch0 carries management and VMs on vmnic3 and
// vmnic5, vSwitch1 only vMotion on vmnic1 and vmnic2, and two iSCSI ports.
func hvBuildMCHCLayout() hvBuildESXiLayout {
	return hvBuildESXiLayout{Host: "VMHOST003", ManagementIP: "192.168.120.34/24",
		NICs: []hvBuildLayoutNIC{
			{Device: "vmnic0", MAC: "00-0A-F7-00-C6-5C", SpeedMb: 1000, Link: true, Switch: "iSCSI-100", Roles: []string{"iscsi"}},
			{Device: "vmnic1", MAC: "00-0A-F7-00-C6-5D", SpeedMb: 1000, Link: true, Switch: "vSwitch1", Roles: []string{"vmotion"}},
			{Device: "vmnic2", MAC: "00-0A-F7-00-C6-5E", SpeedMb: 1000, Link: true, Switch: "vSwitch1", Roles: []string{"vmotion"}},
			{Device: "vmnic3", MAC: "00-0A-F7-00-C6-5F", SpeedMb: 1000, Link: true, Switch: "vSwitch0", Roles: []string{"management", "vm"}},
			{Device: "vmnic4", MAC: "A0-36-9F-B3-C0-94", SpeedMb: 1000, Link: true, Switch: "iSCSI-200", Roles: []string{"iscsi"}},
			{Device: "vmnic5", MAC: "A0-36-9F-B3-C0-95", SpeedMb: 1000, Link: true, Switch: "vSwitch0", Roles: []string{"management", "vm"}},
		},
		VMkernel: []hvBuildLayoutVMK{
			{Device: "vmk0", Portgroup: "Management Network", Switch: "vSwitch0", IP: "192.168.120.34/24", VLAN: "120", Role: "management"},
			{Device: "vmk1", Portgroup: "iSCSI-100", Switch: "iSCSI-100", IP: "10.10.100.13/24", Role: "iscsi"},
			{Device: "vmk2", Portgroup: "iSCSI-200", Switch: "iSCSI-200", IP: "10.10.200.13/24", Role: "iscsi"},
			{Device: "vmk3", Portgroup: "vMotion", Switch: "vSwitch1", IP: "10.10.111.13/24", Role: "vmotion"},
		}}
}

// hvBuildMCHCDraft is the plan drafted from VMHOST003's record: one SET
// switch per VMware switch, LiveMigration on the vMotion switch.
func hvBuildMCHCDraft() hvBuildPlan {
	return hvBuildPlan{Schema: hvBuildSchema, Name: "Join MCHC-HVCL01",
		Switches: []hvBuildSwitch{
			{Name: "SET-vSwitch0", From: []string{"vSwitch0"}, ManagementOS: true, LoadBalancing: "HyperVPort", MTU: 1500, Uplinks: 2, SourceVLAN: "120"},
			{Name: "SET-vSwitch1", From: []string{"vSwitch1"}, LoadBalancing: "HyperVPort", MTU: 1500, Uplinks: 2},
		},
		HostNICs: []hvBuildHostNIC{
			{Name: "LiveMigration", Switch: "SET-vSwitch1", Role: "livemigration", From: "vMotion"},
			{Name: "Cluster", Switch: "SET-vSwitch0", Role: "cluster"},
		},
		Networks: []hvBuildNetwork{{Portgroup: "VM Network", Switch: "SET-vSwitch0", VLAN: "120", VMs: 9}},
		Nodes: []hvBuildNode{{Name: "HV-HOST03", ESXi: "VMHOST003", Switches: map[string][]string{"SET-vSwitch0": {}, "SET-vSwitch1": {}},
			HostIPs: map[string]string{"LiveMigration": "10.10.111.13/24"}, Storage: []hvBuildNodeNIC{}}},
		Layouts: []hvBuildESXiLayout{hvBuildMCHCLayout()},
	}
}

// hvBuildMCHCCluster is MCHC-HVCL01 as Read existing reports it from
// HV-HOST01: vSwitch-VM on VM-1 and VM-2, live migration on the physical
// LM-1 (LM-2 a spare with no address), iSCSI-A and iSCSI-B physical.
func hvBuildMCHCCluster(lmOnSwitch bool) hvBuildExistingRead {
	text := `{"computer":"HV-HOST01","dnsName":"HV-HOST01.example.com","build":26100,"domain":"example.com","partOfDomain":true,"hyperV":true,
	"switches":[{"name":"vSwitch-VM","type":"External","embedded":true,"adapters":["VM-1","VM-2"],"speedsMb":[1000,1000],"loadBalancing":"HyperVPort","managementOs":true}],
	"hostNics":[{"name":"vSwitch-VM","switch":"vSwitch-VM","vlan":"120","ips":["192.168.120.32/24"],"gateway":true}],
	"physicalNics":[{"name":"VM-1","ips":[],"speedMb":1000,"switch":true},{"name":"LM-1","ips":["10.10.111.11/24"],"speedMb":1000},
	                {"name":"iSCSI-A","ips":["10.10.100.11/24"],"speedMb":1000},{"name":"iSCSI-B","ips":["10.10.200.11/24"],"speedMb":1000}],
	"adapterSettings":[{"name":"VM-1","speedMb":1000,"jumbo":-1,"switch":true},{"name":"VM-2","speedMb":1000,"jumbo":-1,"switch":true},
	                   {"name":"LM-1","speedMb":1000,"jumbo":9014,"hasIp":true},{"name":"LM-2","speedMb":1000,"jumbo":9014},
	                   {"name":"iSCSI-A","speedMb":1000,"jumbo":9014,"hasIp":true},{"name":"iSCSI-B","speedMb":1000,"jumbo":9014,"hasIp":true}],
	"storage":{"initiator":"iqn.1991-05.com.microsoft:hv-host01.example.com","portals":["10.10.100.5:3260","10.10.200.5:3260"],"targets":["iqn.array:lun"],"mpio":true,"fc":false,"arrays":[],
	           "adapters":[{"adapter":"iSCSI-A","ip":"10.10.100.11/24"},{"adapter":"iSCSI-B","ip":"10.10.200.11/24"}]},
	"host":{"migrationEnabled":true,"auth":"Kerberos","max":2,"maxStorage":2,"performance":"Compression","migrationNetworks":[]},
	"cluster":"MCHC-HVCL01","warnings":[]}`
	var template hvBuildTemplate
	if err := json.Unmarshal([]byte(text), &template); err != nil {
		panic(err)
	}
	networks := []hvBuildClusterNetwork{
		{ID: "a", Name: "Management", Address: "192.168.120.0", Mask: "255.255.255.0", Role: 3},
		{ID: "b", Name: "LiveMigration", Address: "10.10.111.0", Mask: "255.255.255.0", Role: 1, Migration: true},
		{ID: "c", Name: "iSCSI-100", Address: "10.10.100.0", Mask: "255.255.255.0", Role: 0},
		{ID: "d", Name: "iSCSI-200", Address: "10.10.200.0", Mask: "255.255.255.0", Role: 0},
	}
	if lmOnSwitch {
		// The variant: live migration on a host adapter of the switch.
		template.HostNICs = append(template.HostNICs, hvBuildTemplateNIC{Name: "LiveMigration", Switch: "vSwitch-VM", VLAN: "111", IPs: hvStrings{"10.10.111.11/24"}})
		template.PhysicalNICs = template.PhysicalNICs[:1]
		template.PhysicalNICs = append(template.PhysicalNICs, hvBuildTemplatePhysical{Name: "iSCSI-A", IPs: hvStrings{"10.10.100.11/24"}, SpeedMb: 1000}, hvBuildTemplatePhysical{Name: "iSCSI-B", IPs: hvStrings{"10.10.200.11/24"}, SpeedMb: 1000})
	}
	cluster := &hvBuildClusterFacts{Name: "MCHC-HVCL01", Nodes: []hvBuildMember{{Name: "HV-HOST01", State: "Up"}, {Name: "HV-HOST02", State: "Up"}}, Addresses: hvStrings{"192.168.120.45"}, WitnessType: "File Share Witness", Witness: "File Share Witness", WitnessPath: `\\fs01\witness`, Networks: networks}
	return hvBuildExistingRead{Kind: "join", Names: []string{"MCHC-HVCL01"}, ReadFrom: "HV-HOST01", Template: &template, Cluster: cluster}
}

func TestHVBuildRebuiltESXiHostJoinsWithTheClustersPortLayout(t *testing.T) {
	draft := hvBuildMCHCDraft()
	plan, err := hvBuildAdopt(&draft, hvBuildMCHCCluster(false))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Switches) != 1 || plan.Switches[0].Name != "vSwitch-VM" || strings.Join(plan.Switches[0].From, ",") != "vSwitch0" || plan.Switches[0].Uplinks != 2 {
		t.Fatalf("switches = %+v (vSwitch-VM replaces vSwitch0 only)", plan.Switches)
	}
	if len(plan.HostNICs) != 1 || plan.HostNICs[0].Name != "LiveMigration" || plan.HostNICs[0].Switch != "" || plan.HostNICs[0].Role != "livemigration" {
		t.Fatalf("host adapters = %+v (live migration on a physical adapter)", plan.HostNICs)
	}
	node := plan.Nodes[0]
	if len(node.Switches) != 1 || node.Switches["SET-vSwitch1"] != nil {
		t.Fatalf("node switches = %+v", node.Switches)
	}
	if node.HostIPs["LiveMigration"] != "10.10.111.13/24" {
		t.Fatalf("the former vMotion address must stay the live migration address: %+v", node.HostIPs)
	}
	roles := []string{}
	for _, adapter := range plan.Existing.Adapters {
		roles = append(roles, adapter.Name+"="+adapter.Role)
	}
	got := strings.Join(roles, " ")
	for _, want := range []string{"VM-1=switch:vSwitch-VM VM-2=switch:vSwitch-VM", "LM-1=host:LiveMigration", "iSCSI-A=iscsi", "iSCSI-B=iscsi", "LM-2=unused"} {
		if !strings.Contains(got, want) {
			t.Fatalf("existing adapters %q lack %q (team order, LM-1, the spare LM-2)", got, want)
		}
	}
	notes := strings.Join(plan.Notes, "\n")
	if !strings.Contains(notes, "vSwitch1 carried only vMotion under ESXi") {
		t.Fatalf("notes must say why vSwitch1 is not merged:\n%s", notes)
	}
	if hvBuildMigrationOnlySwitch(draft, draft.Switches[0]) || !hvBuildMigrationOnlySwitch(draft, draft.Switches[1]) {
		t.Fatal("only vSwitch1 carried nothing but vMotion")
	}
}

func TestHVBuildVMotionPortsMayJoinASwitchThatCarriesLiveMigration(t *testing.T) {
	draft := hvBuildMCHCDraft()
	plan, err := hvBuildAdopt(&draft, hvBuildMCHCCluster(true))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Switches) != 1 || !hvBuildContains(plan.Switches[0].From, "vSwitch0") || !hvBuildContains(plan.Switches[0].From, "vSwitch1") {
		t.Fatalf("with live migration on a host adapter of the switch, vSwitch1's ports may join it: %+v", plan.Switches)
	}
	if strings.Contains(strings.Join(plan.Notes, "\n"), "carried only vMotion") {
		t.Fatal("nothing is left out when the cluster runs live migration on its switch")
	}
	found := false
	for _, nic := range plan.HostNICs {
		if nic.Name == "LiveMigration" && nic.Switch == "vSwitch-VM" {
			found = true
		}
	}
	if !found {
		t.Fatalf("host adapters = %+v", plan.HostNICs)
	}
}

// A switch member with its own VLAN ID (HV-HOST03's NIC4 kept VLAN 120 from
// before it had a switch): the network step clears it in the change that
// makes the switch, after the management adapter carries the address and
// the VLAN, and says so in the preview.
func TestHVBuildClearsASwitchMembersOwnVLANAfterTheManagementAdapterIsTagged(t *testing.T) {
	draft := hvBuildMCHCDraft()
	plan, err := hvBuildAdopt(&draft, hvBuildMCHCCluster(false))
	if err != nil {
		t.Fatal(err)
	}
	plan.Switches[0].ManagementVLAN = "120"
	plan.Nodes[0].Switches["vSwitch-VM"] = []string{"NIC4", "SLOT 1 Port 2"}
	script := hvBuildNetworkScript(plan, plan.Nodes[0])
	for _, want := range []string{
		"foreach ($vlanKey in @('VlanID', '*VLANID'))",
		"$x.untag += @(@{ mac = [string]$member.MacAddress; key = $vlanKey })",
		"'; then clear VLAN ID ' + [string]$tag.RegistryValue + ' on ' + $adapterName + ' (set to 0)'",
		"It is set to 0 in the same change, right after the management adapter carries the address and VLAN",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("the network script lacks %q", want)
		}
	}
	tag := strings.Index(script, "if ($x.mgmt -and $x.vlan -gt 0) { Set-ManagementVlan $x.name $x.vlan 30 }")
	clear := strings.Index(script, "Set-NetAdapterAdvancedProperty -Name $port.Name -RegistryKeyword $m.key -RegistryValue '0'")
	create := strings.Index(script, "Hyper-V\\New-VMSwitch -Name $x.name -NetAdapterName @(Resolve-Adapters $x.refs) -EnableEmbeddedTeaming")
	if create < 0 || tag < create || clear < tag {
		t.Fatalf("the member's VLAN must be cleared after the switch is made and its management adapter tagged (create %d, tag %d, clear %d)", create, tag, clear)
	}
	if strings.Contains(script, "-RegistryKeyword 'VlanID' -RegistryValue '0'") {
		t.Fatal("the cleared keyword is the one the adapter has, VlanID or *VLANID")
	}
}
