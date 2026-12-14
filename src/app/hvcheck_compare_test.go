package main

import (
	"strings"
	"testing"
)

// hvCmpTestJoin is MCHC after HV-HOST03 joined: two existing members and
// the new node, HV-HOST01 waiting for a restart, the new node with an older
// firmware and its live migration port on another VLAN.
func hvCmpTestJoin() *hvCheckInput {
	in := hvCheckTestInput()
	in.Plan.Nodes[0].Name = "HV-HOST03"
	in.Members = []string{"HV-HOST01", "HV-HOST02"}
	one, two, three := hvCheckTestNode("HV-HOST01"), hvCheckTestNode("HV-HOST02"), hvCheckTestNode("HV-HOST03")
	for _, n := range []*hvCheckNode{one, two, three} {
		n.Identity.BIOSVersion = "2.21.2"
		n.MPIO.Disks = []hvCheckMPIODisk{{Name: "MPIO Disk1", DSM: "Microsoft DSM", Policy: "RRWS", Paths: 4, States: []string{"Active/Optimized", "Active/Unoptimized", "Active/Optimized", "Active/Unoptimized"}}}
	}
	one.Identity.PendingRestart = true
	three.Identity.BIOSVersion = "2.19.1"
	three.Adapters[4].VLAN = 30
	// The new node's ports carry other names; roles still line them up.
	three.Adapters[2].Name, three.Adapters[3].Name = "SLOT3-1", "SLOT3-2"
	in.Nodes = map[string]*hvCheckNode{"HV-HOST01": one, "HV-HOST02": two, "HV-HOST03": three}
	return in
}

func hvCmpRowOf(t *testing.T, view *hvCmpView, group, label string) hvCmpRow {
	t.Helper()
	for _, g := range view.Groups {
		if !strings.HasPrefix(g.Title, group) {
			continue
		}
		for _, r := range g.Rows {
			if r.Label == label {
				return r
			}
		}
	}
	t.Fatalf("no row %q in %q", label, group)
	return hvCmpRow{}
}

func TestCompareAfterAJoinShowsEveryNodeByRole(t *testing.T) {
	view := hvCheckCompare(hvCmpTestJoin())
	if view == nil || len(view.Computers) != 3 {
		t.Fatalf("want three columns, got %+v", view)
	}
	if view.Computers[0].Name != "HV-HOST03" || view.Computers[0].Existing || !view.Computers[1].Existing {
		t.Fatalf("columns: %+v", view.Computers)
	}
	for _, g := range view.Groups {
		for _, r := range g.Rows {
			if len(r.Cells) != 3 {
				t.Fatalf("%s/%s has %d cells", g.Title, r.Label, len(r.Cells))
			}
			for i, c := range r.Cells {
				if c.Value == "" && c.Missing == "" {
					t.Fatalf("%s/%s is blank for %s", g.Title, r.Label, view.Computers[i].Name)
				}
			}
		}
	}
	firmware := hvCmpRowOf(t, view, "Computer", "Firmware")
	if !strings.HasPrefix(firmware.Cells[1].Value, "2.21.2") || firmware.Cells[1].Differs || !firmware.Cells[0].Differs {
		t.Fatalf("firmware: %+v", firmware.Cells)
	}
	restart := hvCmpRowOf(t, view, "Computer", "Restart pending")
	if restart.Cells[1].Value != "Waiting for a restart" || !restart.Cells[1].Differs {
		t.Fatalf("HV-HOST01's restart: %+v", restart.Cells[1])
	}
	if restart.Cells[1].FixID != "" {
		t.Fatalf("an existing member is not restarted by a plan step: %+v", restart.Cells[1])
	}
	for _, role := range []string{"iSCSI-A", "iSCSI-B", "Live migration", "VM member 1", "VM member 2"} {
		row := hvCmpRowOf(t, view, "Network adapters", role)
		for i, c := range row.Cells {
			if c.Value == "" || c.Value == "None" {
				t.Fatalf("%s missing on %s: %+v", role, view.Computers[i].Name, row.Cells)
			}
		}
	}
	a := hvCmpRowOf(t, view, "Network adapters", "iSCSI-A")
	if !strings.HasPrefix(a.Cells[0].Value, "SLOT3-1") || !strings.Contains(a.Cells[1].Value, "255.255.255.0") {
		t.Fatalf("iSCSI-A matched by role with its mask: %+v", a.Cells)
	}
	if !a.Cells[0].Differs || a.Cells[0].FixID != hvFixNetwork || a.Cells[0].Node != "HV-HOST03" {
		t.Fatalf("a differently named port on the new node is marked with its fix: %+v", a.Cells[0])
	}
	lm := hvCmpRowOf(t, view, "Network adapters", "Live migration")
	if !strings.Contains(lm.Cells[0].Value, "VLAN 30") || !lm.Cells[0].Differs || lm.Cells[1].Differs {
		t.Fatalf("live migration VLAN: %+v", lm.Cells)
	}
	disk := hvCmpRowOf(t, view, "iSCSI and Multipath I/O", "MPIO disk 1")
	want := "Microsoft DSM, Round Robin with Subset, 4 paths (2 Active/Optimized, 2 Active/Unoptimized)"
	for i, c := range disk.Cells {
		if !strings.HasSuffix(c.Value, want) {
			t.Fatalf("MPIO disk on %s: %q", view.Computers[i].Name, c.Value)
		}
	}
}

func TestCompareSaysWhyAValueIsMissing(t *testing.T) {
	in := hvCmpTestJoin()
	in.Nodes["HV-HOST02"] = &hvCheckNode{Computer: "HV-HOST02", Error: "WinRM timeout"}
	in.Nodes["HV-HOST01"].Host = nil
	in.Nodes["HV-HOST01"].Warnings = []string{"Hyper-V settings: Get-VMHost did not answer"}
	view := hvCheckCompare(in)
	row := hvCmpRowOf(t, view, "Computer", "Windows")
	if row.Cells[2].Missing != "Not read: WinRM timeout" {
		t.Fatalf("unreached member: %+v", row.Cells[2])
	}
	host := hvCmpRowOf(t, view, "Hyper-V settings", "NUMA spanning")
	if !strings.Contains(host.Cells[1].Missing, "Get-VMHost did not answer") {
		t.Fatalf("missing Hyper-V settings: %+v", host.Cells[1])
	}
}
