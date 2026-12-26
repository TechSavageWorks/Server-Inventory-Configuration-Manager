package screens

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// vpFixture is the demo inventory with three waves, one VM on hold and the
// templates excluded, as Suggest waves leaves it.
func vpFixture(t *testing.T) (state, inv, plans string) {
	state, inv, plans = vmFixture(t)
	d := map[string]any{}
	if err := json.Unmarshal([]byte(inv), &d); err != nil {
		t.Fatal(err)
	}
	plan := d["plan"].(map[string]any)
	waves := map[string]float64{"vm-1001": 1, "vm-1003": 1, "vm-1009": 1, "vm-1005": 2, "vm-1006": 2, "vm-1007": 2, "vm-1008": 2, "vm-1004": 3, "vm-1002": 3}
	for _, v := range plan["vms"].([]any) {
		m := v.(map[string]any)
		id := m["id"].(string)
		m["wave"] = waves[id]
		if w := waves[id]; w > 0 {
			m["why"] = "Suggested: wave " + jvString(w)
		}
		switch id {
		case "vm-1010":
			m["hold"] = true
		case "vm-1014", "vm-1015", "vm-2001":
			m["exclude"] = true
		}
	}
	plan["waves"] = []any{
		map[string]any{"wave": 1.0, "title": "Infrastructure", "reason": "One domain controller early, file and print first."},
		map[string]any{"wave": 2.0, "title": "Wave 2", "reason": "Application and web servers together."},
		map[string]any{"wave": 3.0, "title": "Wave 3", "reason": "The database alone, the last domain controller last."},
	}
	b, _ := json.Marshal(d)
	return state, string(b), plans
}

func TestVmPlan(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	nativeuitest.LoadIcons(t)
	state, inv, plans := vpFixture(t)
	api := newDiscAPI()
	api.get["/api/state"] = state
	api.get["/api/vmware/inventory"] = inv
	api.get["/api/plans"] = plans
	p := NewVmPlan(api)
	q := make(uiThread, 64)
	p.Post = q.post
	p.Now = func() time.Time { return time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC) }
	var added []string
	var addedName string
	p.AddToPlan = func(ids []string, name string) { added, addedName = ids, name }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), p)
	u.Resize(ui.Size{W: 1366, H: 1500})
	p.loadState()
	q.drain(func() bool { return p.m.plan != nil && p.m.plans != nil })
	u.Layout()
	if p.content.Hidden || !p.stagesSec.Hidden {
		t.Fatal("content", p.content.Hidden, p.stagesSec.Hidden)
	}
	if got := p.waveNumbers(); len(got) != 3 {
		t.Fatal(got)
	}
	txt := hbTexts(p)
	for _, want := range []string{"Migration scenario", "New cluster size", "Fits", "Moving 13 VMs", "Networks and storage", "Servers-120 (VLAN 120)", "SAN-PROD-01",
		"Wave 1", "One domain controller early", "On hold", "Not moving", "LEGACY-ERP", "Merge into wave 1", "Save plan", "Write runbook"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("plan lacks %q:\n%s", want, txt)
		}
	}
	if p.waveSum.Text != "wave 1: 3, wave 2: 4, wave 3: 2, 3 not in a wave, 1 on hold, 3 excluded" {
		t.Fatal(p.waveSum.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1500}, "vmplan")

	// "Set its wave" from a VM page ticks the VM and searches the board.
	p.OpenVM("vm-1011")
	if !p.m.picked["vm-1011"] || len(p.m.picked) != 1 || p.waveSearch.Value != "MON01" {
		t.Fatal(p.m.picked, p.waveSearch.Value)
	}
	p.waveSearch.SetValue("")
	p.m.picked = map[string]bool{}
	// Tick two VMs of wave 2 and split them into a wave of their own.
	p.m.picked["vm-1007"], p.m.picked["vm-1008"] = true, true
	p.splitWave(2)
	if got := p.waveNumbers(); len(got) != 4 || p.m.planEntry("vm-1007").i("wave") != 3 || p.m.planEntry("vm-1004").i("wave") != 4 {
		t.Fatal(got, p.m.planEntry("vm-1007"), p.m.planEntry("vm-1004"))
	}
	if !p.dirty || p.dirtyLbl.Text != "Unsaved changes." || p.bulkMsg != "Split 2 VMs into wave 3." {
		t.Fatal(p.dirty, p.dirtyLbl.Text, p.bulkMsg)
	}
	// Merge it back, then put the ticked VMs on hold through the bulk row.
	p.mergeWave(3)
	if p.m.planEntry("vm-1007").i("wave") != 2 || len(p.waveNumbers()) != 3 {
		t.Fatal(p.waveNumbers())
	}
	p.placeVms(p.pickedIDs(), "hold")
	if !p.m.planEntry("vm-1008").b("hold") || !p.m.planEntry("vm-1008").b("manual") || vpWhyText(p.m.planEntry("vm-1008")) != "Placed by you." {
		t.Fatal(p.m.planEntry("vm-1008"))
	}
	// Dragging a VM onto a card moves it.
	p.renderWaves()
	p.dropOn("vm-1011", "1")
	if p.m.planEntry("vm-1011").i("wave") != 1 {
		t.Fatal(p.m.planEntry("vm-1011"))
	}
	// Moving wave 3 first renumbers the waves.
	p.moveWave(2, 0)
	if p.m.planEntry("vm-1004").i("wave") != 1 || p.m.planEntry("vm-1001").i("wave") != 2 || p.waveInfo(2).s("title") != "Infrastructure" {
		t.Fatal(p.m.planEntry("vm-1004"), p.waveInfo(2))
	}
	// One wave's VMs go to Migration plans with its name.
	p.m.picked = map[string]bool{"vm-1004": true, "vm-1002": true}
	p.toPlans(p.pickedIDs())
	if len(added) != 2 || addedName != "Wave 1" {
		t.Fatal(added, addedName)
	}
	// Save posts the plan with the capacity typed in, and takes the answer.
	p.capFields[0].SetValue("4")
	api.reply["/api/vmware/plan"] = `{"ok":true,"plan":{"target":"hyperv","scenario":"rolling","vms":[],"waves":[],"networks":[],"storage":[],"capacity":{"nodes":4},"rolling":{"autoCapacity":true,"sourceCluster":"Production","stages":[{"host":"esx01.example.com","wave":1,"moveFirst":false}]}},
	 "sizing":{"status":"tight","vms":0},"rolling":{"source":"VMware","status":"tight","hosts":[{"name":"esx01.example.com","cores":32,"memoryBytes":549755813888,"nics":4,"vms":5,"vmMemoryBytes":68719476736}],
	 "storage":[{"datastore":"SAN-PROD-01","type":"VMFS","capacityBytes":4398046511104,"reusable":true,"reuse":true,"advice":"Reused once every VM has left it."}],
	 "stages":[{"status":"tight","wave":1,"waveVms":["DC01"],"source":{"status":"ok","hosts":["esx02.example.com"],"vms":4},"target":{"status":"tight","hosts":["esx01.example.com"],"vms":1},"notes":["Memory is tight on the first node."],"steps":["Empty esx01.example.com.","Rebuild it as a Hyper-V node."]}],"notes":["Keep one host free for a failure."]}}`
	p.save(nil, "Plan saved.", nil)
	q.drain(func() bool { return !p.busy })
	var posted map[string]any
	for _, b := range api.posts {
		if b["_path"] == "/api/vmware/plan" {
			posted = b
		}
	}
	if posted == nil || posted["plan"].(map[string]any)["capacity"].(map[string]any)["nodes"] != 4.0 {
		t.Fatal(posted)
	}
	if p.dirty || p.status.Text != "Plan saved." || p.stagesSec.Hidden {
		t.Fatal(p.dirty, p.status.Text, p.stagesSec.Hidden)
	}
	u.Layout()
	txt = hbTexts(p)
	for _, want := range []string{"Stages: one host at a time", "Stage 1", "Tight", "Wave 1: DC01", "VMware hosts left once esx01.example.com is empty", "Memory is tight on the first node.", "Steps (2)…", "Hosts being reused", "Reused once every VM has left it.", "Build Hyper-V hosts from these stages", "Keep one host free for a failure."} {
		if !strings.Contains(txt, want) {
			t.Fatalf("rolling lacks %q:\n%s", want, txt)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1500}, "vmplan-rolling")
	p.addStage()
	if len(p.stages()) != 2 || p.stages()[1].i("wave") != 2 || p.stagesSum.Text != "Save the plan to check the stages again." {
		t.Fatal(p.stages(), p.stagesSum.Text)
	}
}

// A suggestion that comes back before any plan is saved can still be edited.
func TestVmPlanWithoutASavedPlan(t *testing.T) {
	p := NewVmPlan(nil)
	p.take(jv{"inventory": map[string]any{"server": "vc01.example.com"}})
	p.setWaves(nil)
	if len(p.waveList()) != 0 {
		t.Fatal(p.waveList())
	}
}
