package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// The group-mapping cases from the MCHC ME4012 (2026-12-08): the cluster's
// volumes are mapped to host group HV-CLUSTER only (HV-CLUSTER.*.*), and
// check 11 said the existing node "sees 0 volume(s)". Fictional names and
// addresses only.

// sanGroupCheck runs check 11 on the golden ME4 with HV-HOST03 joining.
func sanGroupCheck(t *testing.T, snap sanSnapshot, source sanCheckSource, members map[string][]hvCheckDisk) hvCheckResult {
	t.Helper()
	source.Snapshots = []sanSnapshot{snap}
	plan := hvBuildPlan{Name: "Join HV-CLUSTER", Nodes: []hvBuildNode{{Name: "HV-HOST03"}}}
	plan.Storage.Kind = "iscsi"
	in := &hvCheckInput{
		Plan: plan,
		Nodes: map[string]*hvCheckNode{
			"HV-HOST01": {Computer: "HV-HOST01", Reached: true},
			"HV-HOST03": {Computer: "HV-HOST03", Reached: true},
		},
		Members: []string{"HV-HOST01"},
		Sources: map[string]any{"san": source},
	}
	in.Nodes["HV-HOST01"].ISCSI.Initiator = "iqn.1991-05.com.microsoft:hv-host01.example.com"
	in.Nodes["HV-HOST03"].ISCSI.Initiator = "iqn.1991-05.com.microsoft:hv-host03.example.com"
	for name, disks := range members {
		in.Nodes[name].Disks = disks
	}
	results := sanCheckMappings(in)
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	return results[0]
}

// sanJoinedHost03 puts HV-HOST03 in group HV-CLUSTER with a nickname.
func sanJoinedHost03(snap sanSnapshot) sanSnapshot {
	snap.Initiators[2].Nickname, snap.Initiators[2].Host, snap.Initiators[2].Mapped = "HV-HOST03-iSCSI", "HV-HOST03", true
	snap.Hosts = append(snap.Hosts, sanHost{Name: "HV-HOST03", Group: "HV-CLUSTER", Initiators: []string{snap.Initiators[2].ID}})
	snap.Groups[0].Hosts = append(snap.Groups[0].Hosts, "HV-HOST03")
	return snap
}

func TestSANGroupOnlyMapsCountForTheExistingAndTheJoiningNode(t *testing.T) {
	snap := sanJoinedHost03(sanGoldenME4())
	access := sanEffectiveAccess(snap, snap.Hosts[0])
	if len(access) != 2 || access["hv-csv01"].Via() != "via group HV-CLUSTER" || access["hv-witness"].Via() != "via group HV-CLUSTER" {
		t.Fatalf("existing node's access = %+v", access)
	}
	an := sanAnalyze(snap, sanGoldenContext())
	if an.Volumes["HV-CSV01"].Via != "via group HV-CLUSTER" {
		t.Fatalf("card volume = %+v", an.Volumes["HV-CSV01"])
	}
	if an.Nodes[0].State != "ready" {
		t.Fatalf("joining node in the group = %+v", an.Nodes[0])
	}
	r := sanGroupCheck(t, snap, sanCheckSource{}, nil)
	if r.Status != hvCheckPass || !strings.Contains(r.Actual, "through it") {
		t.Fatalf("check 11 = %+v", r)
	}
	if !strings.Contains(strings.Join(r.Evidence, "\n"), "sees 2 volume(s)") || !strings.Contains(strings.Join(r.Evidence, "\n"), "(via group HV-CLUSTER)") {
		t.Fatalf("evidence = %v", r.Evidence)
	}
}

func TestSANGroupAndHostDuplicateShowsBothAndOnlyANote(t *testing.T) {
	snap := sanJoinedHost03(sanGoldenME4())
	snap.Mappings = append(snap.Mappings, sanMapping{Volume: "HV-CSV01", Kind: "host", Target: "HV-HOST01", LUN: 0, Access: "read-write", Ports: "0,1,2,3"})
	if v := sanEffectiveAccess(snap, snap.Hosts[0])["hv-csv01"].Via(); v != "both" {
		t.Fatalf("via = %q", v)
	}
	an := sanAnalyze(snap, sanGoldenContext())
	if an.Volumes["HV-CSV01"].Via != "both" || !strings.Contains(strings.Join(an.Notes, " "), "harmless duplication") || !strings.Contains(strings.Join(an.Notes, " "), "group map must stay") {
		t.Fatalf("card = %+v notes %v", an.Volumes["HV-CSV01"], an.Notes)
	}
	r := sanGroupCheck(t, snap, sanCheckSource{}, nil)
	if r.Status != hvCheckPass || !strings.Contains(strings.Join(r.Evidence, "\n"), "harmless duplication") {
		t.Fatalf("check 11 = %+v", r)
	}
}

func TestSANEmptyMapsReadWithTheClusterOnlineIsAConnectorWarning(t *testing.T) {
	snap := sanJoinedHost03(sanGoldenME4())
	snap.Mappings = nil
	disks := map[string][]hvCheckDisk{"HV-HOST01": {
		{Number: 1, Name: "Cluster Disk 1", UniqueID: "600C0FF000AAAAAA0000000001000000", Clustered: true},
		{Number: 2, Name: "Cluster Disk 2", UniqueID: "600C0FF000AAAAAA0000000002000000", Clustered: true},
	}}
	r := sanGroupCheck(t, snap, sanCheckSource{}, disks)
	if r.Status != hvCheckWarn || r.Item != "Connector read" {
		t.Fatalf("check 11 = %+v", r)
	}
	want := "The array read didn't show the mappings, but the cluster is using HV-CSV01 and HV-WITNESS (WWNs 600C0FF000AAAAAA0000000001000000, 600C0FF000AAAAAA0000000002000000). The connector read is incomplete."
	if r.Actual != want {
		t.Fatalf("actual = %q", r.Actual)
	}
	if strings.Contains(strings.Join(r.Evidence, "\n"), "sees 0 volume") {
		t.Fatalf("still says 0 volumes: %v", r.Evidence)
	}
	an := sanAnalyze(snap, sanGoldenContext())
	if !strings.Contains(strings.Join(an.Notes, " "), "connector read is incomplete") {
		t.Fatalf("card notes = %v", an.Notes)
	}
	// HV-HOST03 is already in the group, but nothing proves it sees the
	// cluster's volumes: the card must not say ready or offer changes.
	if len(an.Nodes) != 1 || an.Nodes[0].State == "ready" || an.Nodes[0].CanApply || len(an.Nodes[0].Steps) > 0 || !strings.Contains(an.Nodes[0].Why, "connector read is incomplete") {
		t.Fatalf("node status = %+v", an.Nodes)
	}
}

func TestSANDatastoreReachableThroughTheGroupFailsHard(t *testing.T) {
	snap := sanJoinedHost03(sanGoldenME4())
	snap.Volumes = append(snap.Volumes, sanVolume{Name: "Datastore002", SizeBytes: 2 << 40, WWN: "600C0FF000BBBBBB0000000004000000"})
	snap.Mappings = append(snap.Mappings, sanMapping{Volume: "Datastore002", Kind: "group", Target: "HV-CLUSTER", LUN: 2, Access: "read-write", Ports: "0,1,2,3"})
	source := sanCheckSource{VMwareWWNs: []string{"naa.600c0ff000bbbbbb0000000004000000"}}
	r := sanGroupCheck(t, snap, source, nil)
	if r.Status != hvCheckFail || !strings.Contains(r.Actual, "Datastore002") || !strings.Contains(r.Actual, "via group HV-CLUSTER") {
		t.Fatalf("check 11 = %+v", r)
	}
	ctx := sanGoldenContext()
	ctx.VMwareWWNs = source.VMwareWWNs
	an := sanAnalyze(snap, ctx)
	if an.Blocked == "" || !strings.Contains(an.Blocked, "Datastore002") {
		t.Fatalf("card not blocked: %+v", an)
	}
	for _, n := range an.Nodes {
		if n.CanApply {
			t.Fatalf("a node can still be prepared: %+v", n)
		}
	}
}

func TestSANDefaultMappingCountsAndIsNeverPlanned(t *testing.T) {
	snap := sanGoldenME4()
	snap.Mappings = append(snap.Mappings, sanMapping{Volume: "HV-WITNESS", Kind: "all", Target: "all other initiators", LUN: 1, Access: "read-write", Ports: "0,1,2,3"})
	ctx := sanGoldenContext()
	// On this array a VMware host is known, so a default mapping reaches
	// VMware too and the guard stops the plan.
	if _, err := sanPlanJoin(snap, sanJoinRequest{Reference: ctx.Reference, Node: "HV-HOST03", Initiators: ctx.Nodes[0].Initiators, Members: ctx.Members, VMware: ctx.VMwareInitiators, Plan: ctx.Plan}); err == nil || !strings.Contains(err.Error(), "default mapping, which also reaches VMware host") {
		t.Fatalf("a default mapping that reaches VMware was not refused: %v", err)
	}
	if an := sanAnalyze(snap, ctx); an.Volumes["HV-WITNESS"].Use != "vmware" {
		t.Fatalf("card volume = %+v", an.Volumes["HV-WITNESS"])
	}
	// Without any VMware host or initiator it counts and is never planned.
	snap.Hosts = sanWithoutVMwareHosts(snap.Hosts, ctx.VMwareInitiators)
	var inits []sanInitiator
	for _, i := range snap.Initiators {
		if !sanVMwareInitiator(i.ID, ctx.VMwareInitiators) {
			inits = append(inits, i)
		}
	}
	snap.Initiators = inits
	steps, err := sanPlanJoin(snap, sanJoinRequest{Reference: ctx.Reference, Node: "HV-HOST03", Initiators: ctx.Nodes[0].Initiators, Members: ctx.Members, Plan: ctx.Plan})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		if s.Kind == "map" && s.Volume == "HV-WITNESS" && strings.Contains(s.Text, "all other") {
			t.Fatalf("the default mapping was planned: %+v", s)
		}
	}
}

// The MCHC firmware's show maps answer: the list may carry its mappings
// under another key, or name the group in nickname instead of mapped-id.
func TestSANParsesGroupMapsFromOtherFirmwareShapes(t *testing.T) {
	shapes := map[string]string{
		"standard":  `{"volume-view":[{"volume-name":"HV-CSV01","volume-serial":"00c0ff0000000001","volume-view-mappings":[{"mapped-id":"HV-CLUSTER.*.*","ports":"0,1,2,3","lun":"0","access":"read-write"}]}]}`,
		"nickname":  `{"volume-view":[{"volume-name":"HV-CSV01","volume-view-mappings":[{"nickname":"HV-CLUSTER.*.*","identifier":"AAA","ports":"0,1,2,3","lun":"0","access":"read-write"}]}]}`,
		"otherkey":  `{"volume-view":[{"volume-name":"HV-CSV01","mappings":[{"mapped-id":"HV-CLUSTER.*.*","ports":"0,1,2,3","lun":"0","access":"read-write"}]}]}`,
		"otherlist": `{"volume-views":[{"volume-name":"HV-CSV01","volume-view-mappings":[{"mapped-id":"HV-CLUSTER.*.*","ports":"0,1,2,3","lun":"0","access":"read-write"}]}],"status":[{"response-type":"Success"}]}`,
	}
	for name, body := range shapes {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &raw); err != nil {
			t.Fatal(err)
		}
		snap := sanParseME(map[string]map[string]json.RawMessage{"maps": raw})
		if len(snap.Mappings) != 1 || snap.Mappings[0].Kind != "group" || snap.Mappings[0].Target != "HV-CLUSTER" || snap.Mappings[0].Volume != "HV-CSV01" {
			t.Fatalf("%s: mappings = %+v notes %v", name, snap.Mappings, snap.Notes)
		}
	}
	// A volume group mapped to the host group, as Dell's own show maps
	// output lists it: the group's mapping row, then each volume at its LUN.
	var grp map[string]json.RawMessage
	_ = json.Unmarshal([]byte(`{"volume-group-view":[{"serial-number":"00c0ff00000000aa","group-name":"HV-VOLS.*","volume-group-view-mappings":[{"ports":"0-3","access":"read-write","identifier":"00c0ff00000000bb","nickname":"HV-CLUSTER.*.*","host-profile":"Standard"}],"volumes":[{"volume-name":"HV-CSV01","serial-number":"00c0ff0000000001","lun":"0"},{"volume-name":"HV-WITNESS","serial-number":"00c0ff0000000002","lun":"1"}]}],"volume-view":[{"volume-name":"Datastore001","volume-view-mappings":[{"mapped-id":"esx01.*","ports":"0-3","lun":"5","access":"read-write"}]}]}`), &grp)
	gs := sanParseME(map[string]map[string]json.RawMessage{"maps": grp})
	got := map[string]sanMapping{}
	for _, m := range gs.Mappings {
		got[m.Volume] = m
	}
	if len(gs.Mappings) != 3 || got["HV-CSV01"].Kind != "group" || got["HV-CSV01"].Target != "HV-CLUSTER" || got["HV-CSV01"].LUN != 0 || got["HV-WITNESS"].LUN != 1 || got["HV-WITNESS"].Serial != "00c0ff0000000002" || got["Datastore001"].Kind != "host" {
		t.Fatalf("volume group view: mappings = %+v notes %v", gs.Mappings, gs.Notes)
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal([]byte(`{"volume-view":[{"volume-name":"HV-CSV01","weird":"x"}]}`), &raw)
	snap := sanParseME(map[string]map[string]json.RawMessage{"maps": raw})
	if len(snap.Notes) == 0 || !strings.Contains(snap.Notes[0], "connector read is incomplete") || strings.Contains(snap.Notes[0], "HV-CSV01") {
		t.Fatalf("unreadable maps note = %v", snap.Notes)
	}
}

// A volume only the existing node's own host map gives is its private access:
// a joining node already in the group is ready on the card, as check 11 says
// it is only a warning, and nothing is planned to copy it.
func TestSANCardTreatsAReferenceOnlyHostMapAsNotRequired(t *testing.T) {
	snap := sanJoinedHost03(sanGoldenME4())
	snap.Volumes = append(snap.Volumes, sanVolume{Name: "HV-HOST01-SCRATCH", SizeBytes: 100 << 30})
	snap.Mappings = append(snap.Mappings, sanMapping{Volume: "HV-HOST01-SCRATCH", Kind: "host", Target: "HV-HOST01", LUN: 9, Access: "read-write", Ports: "0,1,2,3"})
	an := sanAnalyze(snap, sanGoldenContext())
	if an.Nodes[0].State != "ready" || len(an.Nodes[0].Steps) != 0 {
		t.Fatalf("joining node with a reference-only host map = %+v", an.Nodes[0])
	}
	if r := sanGroupCheck(t, snap, sanCheckSource{}, nil); r.Status != hvCheckWarn {
		t.Fatalf("check 11 = %+v", r)
	}
	// A group volume the node does not see still blocks.
	snap.Mappings = append(snap.Mappings, sanMapping{Volume: "HV-CSV01", Kind: "host", Target: "HV-HOST03", LUN: 5, Access: "read-write", Ports: "0,1,2,3"})
	if an := sanAnalyze(snap, sanGoldenContext()); an.Nodes[0].State != "blocked" {
		t.Fatalf("a different group volume mapping must still block: %+v", an.Nodes[0])
	}
}

// When the existing nodes' host reaches a volume through its group and its
// own map, and the two differ, the group map is no safe baseline: the card
// blocks the joining node, says so instead of "harmless duplication", and
// check 11 fails.
func TestSANReferenceOwnMapThatDiffersFromItsGroupMapBlocks(t *testing.T) {
	snap := sanJoinedHost03(sanGoldenME4())
	snap.Mappings = append(snap.Mappings, sanMapping{Volume: "HV-CSV01", Kind: "host", Target: "HV-HOST01", LUN: 7, Access: "read-write", Ports: "0,1"})
	an := sanAnalyze(snap, sanGoldenContext())
	notes := strings.Join(an.Notes, " ")
	if an.Nodes[0].State != "blocked" || !strings.Contains(an.Nodes[0].Why, "two different ways") || strings.Contains(notes, "harmless duplication") {
		t.Fatalf("card = %+v notes %v", an.Nodes[0], an.Notes)
	}
	r := sanGroupCheck(t, snap, sanCheckSource{}, nil)
	if r.Status != hvCheckFail || !strings.Contains(r.Actual+strings.Join(r.Evidence, " "), "own map gives HV-CSV01 as LUN 7") {
		t.Fatalf("check 11 = %+v", r)
	}
	// The planner behind preview and apply refuses it too, so an approval
	// made before the conflicting map appeared can never be applied.
	ctx := sanGoldenContext()
	if _, err := sanPlanJoin(snap, sanJoinRequest{Reference: ctx.Reference, Node: "HV-HOST03", Initiators: ctx.Nodes[0].Initiators, Members: ctx.Members, Plan: ctx.Plan}); err == nil || !strings.Contains(err.Error(), "two different ways") {
		t.Fatalf("planner err = %v", err)
	}
}

func sanWithoutVMwareHosts(hosts []sanHost, vmware []string) []sanHost {
	var out []sanHost
	for _, h := range hosts {
		keep := !sanVMwareName(h.Name)
		for _, i := range h.Initiators {
			if sanVMwareInitiator(i, vmware) {
				keep = false
			}
		}
		if keep {
			out = append(out, h)
		}
	}
	return out
}
