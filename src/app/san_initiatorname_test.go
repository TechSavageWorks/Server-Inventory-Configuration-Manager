package main

import (
	"strings"
	"testing"
)

// The field card said "No initiator yet" for a node the array already
// listed as logged in, because the node was read before its iSCSI service
// started. The array's own read now names it.
func TestSANNodeWithNoInitiatorReadIsFoundOnTheArrayByName(t *testing.T) {
	snap, ctx := sanGoldenME4(), sanGoldenContext()
	ctx.Nodes = []sanContextNode{{Label: "HV-HOST03 (was VMHOST003)", Node: "HV-HOST03", Why: "Read nodes in step 2 first."}}
	snap.Hosts = append(snap.Hosts, sanHost{Name: "HV-HOST03", Group: "HV-CLUSTER", Initiators: []string{"iqn.1991-05.com.microsoft:hv-host03.example.com"}})
	snap.Groups[0].Hosts = append(snap.Groups[0].Hosts, "HV-HOST03")
	an := sanAnalyze(snap, ctx)
	n := an.Nodes[0]
	if n.State == "noinitiator" || n.Initiator != "iqn.1991-05.com.microsoft:hv-host03.example.com" {
		t.Fatalf("the array's initiator for the node must be used: %+v", n)
	}
	if !strings.Contains(n.Text, "found on the array by its name") {
		t.Fatalf("the line must say where the initiator came from: %q", n.Text)
	}
}

func TestSANInitiatorByNameNeverGuesses(t *testing.T) {
	snap := sanGoldenME4()
	if got := sanInitiatorByName(snap, "hv-host03.example.com"); got != "iqn.1991-05.com.microsoft:hv-host03.example.com" {
		t.Fatalf("full name: %q", got)
	}
	if got := sanInitiatorByName(snap, "HV-HOST09"); got != "" {
		t.Fatalf("an unknown name has no initiator: %q", got)
	}
	if got := sanInitiatorByName(snap, "esx01"); got != "" {
		t.Fatalf("only Windows' own IQN form counts: %q", got)
	}
	if got := sanInitiatorByName(snap, "192.0.2.13"); got != "" {
		t.Fatalf("an address is never a name: %q", got)
	}
	snap.Initiators = append(snap.Initiators, sanInitiator{ID: "iqn.1991-05.com.microsoft:hv-host03.other.example"})
	if got := sanInitiatorByName(snap, "HV-HOST03"); got != "" {
		t.Fatalf("two matches are never guessed between: %q", got)
	}
	join, err := sanFillJoinInitiator(sanGoldenME4(), sanJoinRequest{Node: "HV-HOST03"})
	if err != nil || len(join.Initiators) != 1 {
		t.Fatalf("join filled from the array: %+v %v", join, err)
	}
	if _, err := sanFillJoinInitiator(sanGoldenME4(), sanJoinRequest{Node: "HV-HOST09"}); err == nil {
		t.Fatal("a node with no initiator anywhere is refused")
	}
}
