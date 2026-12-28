//go:build windows

package main

import (
	"strings"
	"testing"
)

// A plan between two Hyper-V hosts goes on after the app was started again:
// it waits only for the old host's inventory and the new host's connection,
// never refuses the VMs' platform (lab, 2026-12-26: "moves VMware VMs only").
func TestHypervToHypervPlanGoesOnAfterARestart(t *testing.T) {
	a := &application{}
	plan := &mbPlan{Server: "HV01", Settings: mbSettings{RemoteHost: "HV02"}}
	if why := a.mbRemoteReadyLocked(plan); !strings.HasPrefix(why, "Read HV01 in Discovery") {
		t.Fatalf("nothing is open yet: %q", why)
	}
	a.vmware.inventory = &vmInventory{Server: "HV01", ServerType: hypervServerType}
	if why := a.mbRemoteReadyLocked(plan); why == "" || strings.Contains(why, "VMware") {
		t.Fatalf("the new host is not connected: %q", why)
	}
	a.hvRemote.host, a.hvRemote.info = "hv02", &hvRemoteInfo{}
	if why := a.mbRemoteReadyLocked(plan); why != "" {
		t.Fatalf("the plan does not go on: %q", why)
	}
}
