package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestWhichComputerRunsWhat(t *testing.T) {
	for target, want := range map[string]int{"hyperv": 3, "scale": 4, "nutanix": 4, "proxmox": 4, "physical": 4, "azure": 3, "aws": 3} {
		rows := vmRoleRows(target)
		if len(rows) != want || rows[0].Key != "console" {
			t.Fatal(target, rows)
		}
		if (vmRolesFlow(target) == "") != (target == "azure" || target == "aws") {
			t.Fatal(target, "the way the disks travel")
		}
	}
	if _, here, warn := vmRolesText("hyperv", jv{"hyperVHere": true}, "HV01"); here != "This computer (HV01) is a Hyper-V host." || warn {
		t.Fatal(here, warn)
	}
	if _, here, warn := vmRolesText("hyperv", jv{"hyperVHere": false}, ""); !strings.HasPrefix(here, "This computer is not a Hyper-V host") || !warn {
		t.Fatal(here, warn)
	}
	remote := jv{"hyperVHere": false, "hvRemote": map[string]any{"connected": true, "host": "HV02"}}
	if _, here, warn := vmRolesText("hyperv", remote, ""); !strings.HasSuffix(here, "connected to Hyper-V host HV02.") || warn {
		t.Fatal(here, warn)
	}
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	x.s.openMoveAbout()
	x.u.Layout()
	nativeuitest.Render(t, x.u, ui.Size{W: 1366, H: 768}, "vm-roles")
	if svg := nativeuitest.SVG(x.u, ui.Size{W: 1366, H: 768}); !strings.Contains(svg, "Which computer runs what?") {
		t.Fatal("About Move VMs does not show it")
	}
}
