package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type dynSizeAPI struct{ fakeAPI }

func (a *dynSizeAPI) Post(_ context.Context, _ string, _, out any) error {
	return json.Unmarshal([]byte(`{"source":{"memoryMB":1024,"cpus":2,"dynamic":true,"minMB":512,"maxMB":8192},"text":"1.0 GB of memory"}`), out)
}

// The size window shows a Hyper-V VM's own Dynamic Memory, the same as now
// means it is kept, and clearing the tick gives a fixed amount (rule 629).
func TestSizeWindowKeepsDynamicMemory(t *testing.T) {
	vm := NwVM{MemoryMB: 1024, CPUs: 2, DynamicMemory: true, MemoryMinMB: 512, MemoryMaxMB: 8192}
	if nwSizeOf(vm).Dynamic {
		t.Error("a VM that isn't Hyper-V's")
	}
	vm.Source = "hyperv"
	for _, src := range []*SizeSource{nwSizeOf(vm), nil} {
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
		u.Resize(ui.Size{W: 1366, H: 768})
		q := make(uiThread, 64)
		w := OpenSizeWindow(&u.Ctx, &dynSizeAPI{}, q.post, SizeOpen{VM: "v1", Name: "APP01", Source: src})
		q.drain(func() bool { return len(w.warn.Children) > 0 })
		if !w.dyn.Checked || w.mem.Value != "1" || w.min.Value != "0.5" || w.max.Value != "8" || w.min.Disabled {
			t.Fatalf("filled in: %v %q %q %q", w.dyn.Checked, w.mem.Value, w.min.Value, w.max.Value)
		}
		if s, bad := w.read(); bad != "" || !szEmpty(s) {
			t.Fatalf("the same: %+v %s", s, bad)
		}
		w.dyn.Checked = false
		if s, _ := w.read(); s.Dynamic || s.MemoryMB != 1024 {
			t.Fatalf("fixed: %+v", s)
		}
		w.dyn.Checked = true
		w.max.SetValue("4")
		if s, _ := w.read(); !s.Dynamic || s.MemoryMB != 1024 || s.MinMB != 512 || s.MaxMB != 4096 {
			t.Fatalf("another range: %+v", s)
		}
		// Another number of processors leaves the memory as it is.
		w.fill(&VMSize{CPUs: 4})
		if s, _ := w.read(); s.CPUs != 4 || s.MemoryMB != 0 || s.Dynamic || !w.dyn.Checked {
			t.Fatalf("processors: %+v", s)
		}
	}
}

// Review names the VMs whose final copy reads the whole disks, and so does
// the cutover question (rule 628).
func TestWholeReadsAreSaid(t *testing.T) {
	vms := []NwVM{{ConfigVersion: "5.0"}, {ConfigVersion: "9.0"}, {ConfigVersion: "5.0", ProvisionedBytes: 36e10}, {ConfigVersion: "5.0"}, {}}
	for i := range vms {
		vms[i].ID, vms[i].Name, vms[i].Source = string(rune('a'+i)), "APP0"+string(rune('1'+i)), "hyperv"
	}
	vms[0].UsedBytes = 1e9
	got := wholeReadText(vms, map[string]string{"d": "offline"})
	if !strings.HasPrefix(got, "APP01, APP03: Hyper-V keeps no change tracking for these VMs (") || !strings.Contains(got, "Each one is off for that long: at 100 MB a second about 1 h for APP03 (") {
		t.Fatal(got)
	}
	if got = wholeReadText(vms[:2], nil); !strings.Contains(got, "for this VM (") || !strings.Contains(got, "It is off for that long: at 100 MB a second about 1 min for APP01") {
		t.Fatal(got)
	}
	if got = wholeReadText(vms[1:2], nil); got != "" {
		t.Fatal(got)
	}
	var plans []offPlan
	if err := json.Unmarshal([]byte(`[{"vms":[{"id":"a","name":"APP01","source":"hyperv","lastMode":"full","rounds":2},{"id":"b","name":"APP02","source":"hyperv","lastMode":"full","rounds":1},
 {"id":"c","name":"APP03","source":"hyperv","lastMode":"full","rounds":1,"lastWhy":"the VM has configuration version 5.0"},{"id":"d","name":"APP04","lastMode":"full","rounds":5}]}]`), &plans); err != nil {
		t.Fatal(err)
	}
	if got = wholeText(plans, []string{"a", "b", "c", "d"}); !strings.HasPrefix(got, "APP01, APP03: the final copy reads the whole disks") {
		t.Fatal(got)
	}
	if got = wholeText(plans, []string{"b"}); got != "" {
		t.Fatal(got)
	}
}

func TestVLANNameOnce(t *testing.T) {
	for _, c := range [][3]string{{"LAN", "20", "LAN (VLAN 20)"}, {"LAN (VLAN 20)", "20", "LAN (VLAN 20)"}, {"LAN", "0", "LAN"}, {"LAN", "", "LAN"}} {
		if got := vlanName(c[0], c[1]); got != c[2] {
			t.Errorf("%v: %s", c, got)
		}
	}
}

// The cutover of one database borrows the ticks and gives them back when its
// window closes, with the database still shown.
func TestCutoverOfOneGivesTheTicksBack(t *testing.T) {
	s, _, u, _ := newSqTest(t, `"plans":`+sqPlanJSON+`,"ready":{}`)
	s.planPick["s1"] = map[string]bool{"Finance": true, "Payroll": true}
	s.renderPlans()
	s.cutOne("s1", "Orders")
	if len(s.planPick["s1"]) != 1 || len(u.Overlays()) != 1 {
		t.Fatalf("borrowed %v", s.planPick)
	}
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyEscape})
	if p := s.planPick["s1"]; !p["Finance"] || !p["Payroll"] || p["Orders"] || s.paneKey != "s1|Orders" || !s.paneOne || s.cutTicks != nil {
		t.Fatalf("given back %v, pane %s %v", p, s.paneKey, s.paneOne)
	}
}
