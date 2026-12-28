package main

import (
	"os"
	"strings"
	"testing"
)

// A cutover uses the network map of the plan's own source server, never the
// one of the server that Discovery shows at that moment.
func TestPlansUseTheNetworkMapOfTheirOwnServer(t *testing.T) {
	for _, file := range []string{"movebatch_windows.go", "movebatch_remote_windows.go"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "vmMoveNetworkMap(inventory, mbNetworkPlan(plan, a.vmware.planFor(plan.Server)))") || strings.Contains(string(raw), "vmMoveNetworkMap(inventory, a.vmware.plan)") {
			t.Errorf("%s takes the network map of the server shown in Discovery", file)
		}
	}
	conns := vmConnFields{}
	conns.inventory, conns.plan = &vmInventory{Server: "hv-shown"}, &vmPlan{}
	other := vmConnection{}
	other.inventory, other.plan = &vmInventory{Server: "hv-old"}, &vmPlan{Networks: []vmNetworkMap{{Source: "LAN", NotConnected: true}}}
	conns.others = append(conns.others, other)
	if plan := conns.planFor("HV-OLD"); plan != other.plan {
		t.Fatalf("got %+v", plan)
	}
}
