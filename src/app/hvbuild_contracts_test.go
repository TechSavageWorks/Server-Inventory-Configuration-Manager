package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func hvContractsJoinPlan(t *testing.T) hvBuildPlan {
	t.Helper()
	inventory := vmRollingTestInventory()
	inventory.Hosts[0].ConnectionState = "connected"
	inventory.Hosts[1].ConnectionState = "connected"
	drafted, err := hvBuildSuggestFor(inventory, "Prod", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	drafted.Nodes[2].Name = "hv-host01"
	plan, err := hvBuildAdopt(&drafted, hvBuildTestCluster())
	if err != nil {
		t.Fatal(err)
	}
	for i := range plan.Nodes {
		plan.Nodes[i].Later = false
	}
	return plan
}

// Every step needs only what an earlier step provides, in every kind of plan.
func TestHVBuildStepsNeverDependOnALaterStep(t *testing.T) {
	cluster := hvBuildTestPlan(t)
	single := hvBuildTestPlan(t)
	single.Nodes = single.Nodes[:1]
	single.Cluster.Enabled = false
	noStorage := hvBuildTestPlan(t)
	noStorage.Storage.Portals = nil
	csvFolders := hvBuildTestPlan(t)
	csvFolders.Settings.VMPath = `C:\ClusterStorage\Volume1\VMs`
	csvFolders.Settings.VHDPath = `C:\ClusterStorage\Volume1\Disks`
	plans := map[string]hvBuildPlan{"cluster": cluster, "single": single, "nostorage": noStorage, "csvfolders": csvFolders, "join": hvContractsJoinPlan(t)}
	for name, plan := range plans {
		steps := hvBuildSteps(plan)
		if bad := hvBuildForwardDependencies(steps); len(bad) > 0 {
			t.Fatalf("%s: forward dependencies %v", name, bad)
		}
		place := map[string]int{}
		for i, step := range steps {
			place[step.ID] = i
			if _, ok := hvBuildContracts[step.ID]; !ok {
				t.Fatalf("%s: step %s has no contract", name, step.ID)
			}
		}
		for _, step := range steps {
			for _, dep := range step.Depends {
				if place[dep] >= place[step.ID] {
					t.Fatalf("%s: %s waits for %s, which comes after it", name, step.ID, dep)
				}
			}
		}
		if hs, ok := place["hostsettings"]; ok {
			for _, later := range []string{"compare", "validate", "cluster"} {
				if p, ok := place[later]; ok && p < hs {
					t.Fatalf("%s: %s runs before Host settings", name, later)
				}
			}
		}
	}
	// A deliberately wrong order is caught.
	steps := hvBuildSteps(cluster)
	steps[0], steps[len(steps)-1] = steps[len(steps)-1], steps[0]
	if len(hvBuildForwardDependencies(steps)) == 0 {
		t.Fatal("a step moved before what it needs must be reported")
	}
	for _, step := range hvBuildSteps(cluster) {
		if post := step.PostJoin; post != (step.ID == "csv" || step.ID == "quorum" || step.ID == "clusternetworks" || step.ID == "hostfolders") {
			t.Fatalf("%s post-join = %v", step.ID, post)
		}
	}
}

// A VM folder on a Cluster Shared Volume that does not exist yet is left for
// the post-join step, so Host settings never makes a local folder there.
func TestHVBuildDefersClusterVolumeFoldersUntilTheVolumeExists(t *testing.T) {
	plan := hvBuildTestPlan(t)
	plan.Settings.VMPath = `C:\ClusterStorage\Volume1\VMs`
	ids := []string{}
	for _, step := range hvBuildSteps(plan) {
		ids = append(ids, step.ID)
	}
	if !strings.HasSuffix(strings.Join(ids, ","), "csv,quorum,clusternetworks,hostfolders") {
		t.Fatalf("steps = %v", ids)
	}
	settings := hvBuildFoldersScript(plan, false)
	if !strings.Contains(settings, "Note") || !strings.Contains(settings, `Volume1\VMs`) {
		t.Fatalf("host settings must leave the cluster volume folder with a note: %s", settings)
	}
	late := hvBuildFoldersScript(plan, true)
	if !strings.Contains(late, "Block") || !strings.Contains(late, "Set-VMHost") {
		t.Fatalf("the post-join step blocks on a missing volume and sets the folder: %s", late)
	}
	if strings.Contains(hvBuildFoldersScript(plan, true), plan.Settings.VHDPath) && !hvBuildOnClusterStorage(plan.Settings.VHDPath) {
		t.Fatal("the post-join step sets only cluster volume folders")
	}
}

func TestHVBuildAddRecheckPreviewsTheRowAgain(t *testing.T) {
	steps := hvBuildSteps(hvBuildTestPlan(t))
	hs, _ := hvBuildStepByID(hvBuildTestPlan(t), "hostsettings")
	targets := hvBuildAddRecheck(steps, []hvBuildStepInfo{hs}, "compare")
	if len(targets) != 2 || targets[1].ID != "compare" {
		t.Fatalf("targets = %+v", targets)
	}
	if again := hvBuildAddRecheck(steps, targets, "compare"); len(again) != 2 {
		t.Fatal("a step already listed is not added twice")
	}
	if none := hvBuildAddRecheck(steps, targets, "nosuchstep"); len(none) != 2 {
		t.Fatal("an unknown step is ignored")
	}
}

func hvCompareFacts(t *testing.T, facts ...hvBuildCompareFact) []string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"facts": facts})
	if err != nil {
		t.Fatal(err)
	}
	return []string{"HV-HOST01: read", hvBuildCompareFactsTag + string(data)}
}

func hvCompareMember(name string) hvBuildCompareFact {
	return hvBuildCompareFact{Computer: name, OK: true, BIOS: "Dell Inc. 2.29.3", Model: "PowerEdge R740", CPU: "Intel Xeon Gold 6230", SLAT: true, VTX: true, Build: "26100.2894", Zone: "(UTC-05:00) Eastern Time (US & Canada)", ZoneID: "Eastern Standard Time"}
}

// Compare's time zone difference is fixed by Host settings, with the zone
// the members use, and the facts note never reaches the page.
func TestHVBuildCompareTimeZoneFindingCarriesItsFix(t *testing.T) {
	plan := hvContractsJoinPlan(t)
	members := hvBuildMembers(plan)
	if len(members) == 0 {
		t.Fatal("fixture needs a member")
	}
	node := plan.Nodes[0].Name
	odd := hvCompareMember(node)
	odd.Zone, odd.ZoneID = "(UTC-08:00) Pacific Time (US & Canada)", "Pacific Standard Time"
	notes := hvCompareFacts(t, hvCompareMember(members[0]), odd)
	facts, rest, found := hvBuildCompareParse(notes)
	if !found || len(facts) != 2 || len(rest) != 1 || strings.Contains(strings.Join(rest, ""), hvBuildCompareFactsTag) {
		t.Fatalf("parse: found %v facts %d rest %v", found, len(facts), rest)
	}
	_, findings := hvBuildCompareJudge(plan, facts)
	var tz *hvBuildCompareFinding
	for i := range findings {
		if findings[i].Kind == "timezone" {
			tz = &findings[i]
		}
	}
	if tz == nil || !tz.Blocks || tz.Owner != "hostsettings" || tz.Fix != hvFixTimeZone || tz.Value != "Eastern Standard Time" || !strings.Contains(tz.Text, strings.ToUpper(hvBuildShort(node))) {
		t.Fatalf("time zone finding = %+v (all %+v)", tz, findings)
	}
	if len(hvBuildCompareBlockers(findings)) != 1 {
		t.Fatalf("blockers = %+v", hvBuildCompareBlockers(findings))
	}
}

// A BIOS difference on the same processor does not block and names the node.
func TestHVBuildCompareBIOSDifferenceDoesNotBlock(t *testing.T) {
	plan := hvContractsJoinPlan(t)
	members := hvBuildMembers(plan)
	old := hvCompareMember(members[0])
	old.BIOS = "Dell Inc. 2.21.2"
	_, findings := hvBuildCompareJudge(plan, []hvBuildCompareFact{old, hvCompareMember(plan.Nodes[0].Name), hvCompareMember(plan.Nodes[1].Name)})
	if len(findings) != 1 {
		t.Fatalf("findings = %+v", findings)
	}
	f := findings[0]
	name := strings.ToUpper(hvBuildShort(members[0]))
	want := name + " is on BIOS 2.21.2; the others are on 2.29.3. This doesn't block the join (same CPU model). Update " + name + " after draining it."
	if f.Kind != "bios" || f.Blocks || f.Fix != "" || f.Text != want {
		t.Fatalf("bios finding = %+v, want %q", f, want)
	}
	if note := hvBuildCompareNote([]hvBuildCompareFact{hvCompareMember("A"), hvCompareMember("B")}, nil); !strings.Contains(note, "same BIOS") {
		t.Fatalf("note = %q", note)
	}
}

// A project saved under the old order (Host settings after Validate) keeps
// its finished steps: they are recorded by step ID, never by number.
func TestHVBuildOldOrderProjectKeepsItsDoneSteps(t *testing.T) {
	plan := hvBuildTestPlan(t)
	record := &hvCheckRecord{}
	if err := json.Unmarshal([]byte(`{"applied":{"roles":"2026-12-01T10:00:00Z","restart":"2026-12-01T10:30:00Z","network":"2026-12-01T11:00:00Z","storage":"2026-12-01T11:30:00Z","validate":"2026-12-01T12:00:00Z","hostsettings":"2026-12-01T12:30:00Z"}}`), record); err != nil {
		t.Fatal(err)
	}
	done := hvCheckDoneSteps(record, nil)
	for _, id := range []string{"roles", "restart", "network", "storage", "validate", "hostsettings"} {
		if !done[id] {
			t.Fatalf("%s must stay done after the reorder: %v", id, done)
		}
	}
	if done["compare"] || done["cluster"] {
		t.Fatalf("steps never applied stay to do: %v", done)
	}
	if deps := hvBuildStepDepends(plan, "validate"); !vmContainsFold(deps, "hostsettings") {
		t.Fatalf("validate waits for host settings by ID: %v", deps)
	}
}

// Virtualization is judged against what Hyper-V needs, never the majority:
// a member with it off is named and the healthy new node is not.
func TestHVBuildCompareVirtualizationNamesTheNodeWithItOff(t *testing.T) {
	plan := hvContractsJoinPlan(t)
	members := hvBuildMembers(plan)
	off := hvCompareMember(members[0])
	off.SLAT = false
	_, findings := hvBuildCompareJudge(plan, []hvBuildCompareFact{off, hvCompareMember(plan.Nodes[0].Name)})
	var virt []hvBuildCompareFinding
	for _, f := range findings {
		if f.Kind == "virt" {
			virt = append(virt, f)
		}
	}
	if len(virt) != 1 || !strings.EqualFold(virt[0].Node, members[0]) || !virt[0].Blocks {
		t.Fatalf("virt findings = %+v", virt)
	}
}
