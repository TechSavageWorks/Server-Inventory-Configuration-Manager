package screens

import (
	"context"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

const offInv = `{"inventory":{"server":"HVOLD","serverType":"hyperv","networks":[{"name":"LAN","vlan":"20"}],"vms":[
 {"id":"a","name":"APP01","nics":[{"label":"Network Adapter","network":"","notConnecting":true}]},
 {"id":"b","name":"APP02","nics":[{"label":"Network Adapter","network":"LAN"}]},
 {"id":"c","name":"APP03","nics":[{"network":"LAN"},{"network":"","notConnecting":true}]},
 {"id":"d","name":"APP04"}]},"plan":{"networks":%s}}`

func offFixture(t *testing.T, nets string) *NwInventory {
	t.Helper()
	inv := &NwInventory{}
	if err := readJSON([]byte(strings.Replace(offInv, "%s", nets, 1)), inv); err != nil {
		t.Fatal(err)
	}
	return inv
}

// The cutover window names the VMs that will be on no network (rule 568).
func TestOffNetworkText(t *testing.T) {
	all := []string{"a", "b", "c", "d", "gone"}
	if got := offFixture(t, `[]`).offNetworkText(nil, all); got != "APP01 won't be on a network after the cutover: its adapters are not connected on the old host or set to Not connected in the plan. Connect it in Hyper-V Manager when needed." {
		t.Fatal(got)
	}
	got := offFixture(t, `[{"source":"LAN","notConnected":true}]`).offNetworkText(nil, all)
	if !strings.HasPrefix(got, "APP01, APP02, APP03 won't be on a network") || !strings.HasSuffix(got, "Connect them in Hyper-V Manager when needed.") {
		t.Fatal(got)
	}
	if got := offFixture(t, `[{"source":"Adapters that are not connected","targetName":"vSwitch"}]`).offNetworkText(nil, all); got != "" {
		t.Fatal(got)
	}
	if got := (*NwInventory)(nil).offNetworkText(nil, all); got != "" {
		t.Fatal(got)
	}
}

// A plan's own networks win over a network map that a later migration changed,
// and the plan says it also while another server is shown (rule 586).
func TestOffNetworkTextOfAPlan(t *testing.T) {
	var plans []offPlan
	if err := readJSON([]byte(`[{"server":"hvold","networks":[{"source":"LAN","targetName":"External"}],"vms":[{"id":"b","name":"APP02","state":"ready"}]},
 {"server":"HV09","vms":[{"id":"z","name":"WEB09","state":"ready","offNetwork":true}]}]`), &plans); err != nil {
		t.Fatal(err)
	}
	v := offFixture(t, `[{"source":"LAN","notConnected":true}]`)
	if got := v.offNetworkText(plans, []string{"b"}); got != "" {
		t.Fatal(got)
	}
	if got := v.offNetworkText(nil, []string{"b"}); !strings.HasPrefix(got, "APP02 won't be") {
		t.Fatal(got)
	}
	if got := (*NwInventory)(nil).offNetworkText(plans, []string{"z"}); !strings.HasPrefix(got, "WEB09 won't be on a network") {
		t.Fatal(got)
	}
}

// An adapter that is off, and a network set to Not connected, get no switch,
// also when the host has only one; an empty name alone means nothing chosen.
func TestSwitchForLeavesAdaptersOff(t *testing.T) {
	m := &vmModel{plan: jv{"networks": []any{
		map[string]any{"source": "LAN", "targetName": "", "notConnected": true},
		map[string]any{"source": "DMZ", "targetName": ""},
	}}}
	off, lan, dmz := jv{"label": "Network Adapter", "notConnecting": true}, jv{"network": "LAN"}, jv{"network": "DMZ"}
	if !m.nicOff(off) || !m.nicOff(lan) || m.nicOff(dmz) {
		t.Fatal(m.nicOff(off), m.nicOff(lan), m.nicOff(dmz))
	}
	if sw, _ := m.switchFor("LAN", []string{"vSwitch"}); sw != "" {
		t.Fatalf("LAN goes to %q", sw)
	}
	if sw, auto := m.switchFor("DMZ", []string{"vSwitch"}); sw != "vSwitch" || !auto {
		t.Fatalf("DMZ goes to %q", sw)
	}
	n := jv{"source": vmUnconnectedNet}
	netMapName(n, "vSwitch")
	if n.b("notConnected") || n.s("targetName") != "vSwitch" {
		t.Fatal(n)
	}
	if netMapName(n, " "); !n.b("notConnected") {
		t.Fatal(n)
	}
}

// New migration lists the adapters that are off as Not connected, and saves
// the choice.
func TestNewMigrationKeepsAdaptersOff(t *testing.T) {
	m := &NewMigration{source: "vms", target: "here", net: map[string]*nwNet{}, picks: map[string]bool{"a": true, "c": true}}
	m.inv = offFixture(t, `[{"source":"LAN","targetName":"","notConnected":true}]`)
	nets := m.networks()
	if len(nets) != 2 || nets[0].Name != vmUnconnectedNet || nets[0].Count != 2 || nets[1].Name != "LAN" {
		t.Fatalf("%+v", nets)
	}
	for _, n := range nets {
		if d := m.mapDefault(n); !d.Set || d.Sw != "" {
			t.Errorf("%s: %+v", n.Name, d)
		} else if d.Kept != (n.Name == "LAN") {
			t.Errorf("%s kept %v", n.Name, d.Kept)
		}
	}
	m.planRaw = map[string]any{"networks": []any{}}
	p := m.planForStart(m.pickedVMs())
	for _, x := range jvList(p["networks"]) {
		if e := x.(map[string]any); e["notConnected"] != true {
			t.Errorf("%v", e)
		}
	}
	m.net["LAN"] = &nwNet{Set: true, Sw: "vSwitch"}
	if e := jvList(m.planForStart(m.pickedVMs())["networks"])[1].(map[string]any); e["notConnected"] != nil || e["targetName"] != "vSwitch" {
		t.Errorf("%v", e)
	}
}

// The cutover window names the VMs that nothing gives their IP settings back;
// a VM's own setting counts before the plan's (rule 590).
func TestNoFixText(t *testing.T) {
	var plans []offPlan
	if err := readJSON([]byte(`[{"settings":{"fixUp":true,"startVms":true},"vms":[{"id":"a","name":"APP01","state":"ready"},
 {"id":"b","name":"APP02","state":"ready","overrides":{"fixUpOffline":true}},{"id":"c","name":"APP03","state":"done"},{"id":"d","name":"APP04","state":"ready"}]},
 {"settings":{"fixUp":true,"startVms":true,"fixUpOffline":true},"vms":[{"id":"e","name":"APP05","state":"ready"}]}]`), &plans); err != nil {
		t.Fatal(err)
	}
	if got := noFixText(plans, []string{"a", "b", "c", "e"}); got != "APP01 won't get its IP settings back by itself: no guest administrator account is held, and the plan does not fix up from the Hyper-V host. Turn that on in Plan settings, New VMs, or enter an account." {
		t.Fatal(got)
	}
	if got := noFixText(plans, []string{"a", "d"}); !strings.HasPrefix(got, "APP01, APP04 won't get their IP settings back by themselves:") {
		t.Fatal(got)
	}
	for _, held := range []bool{false, true} {
		api := &noFixAPI{held: held}
		q := make(uiThread, 8)
		var got []string
		readCutNotes(api, q.post, []string{"a"}, nil, func(s []string) { got = s })
		if held {
			time.Sleep(50 * time.Millisecond)
			if len(q) != 0 {
				t.Fatal("said while an account is held")
			}
			continue
		}
		q.drain(func() bool { return len(got) == 1 && strings.HasPrefix(got[0], "APP01 won't get its IP") })
	}
}

type noFixAPI struct {
	fakeAPI
	held bool
}

func (a *noFixAPI) Get(_ context.Context, path string, out any) error {
	switch path {
	case "/api/plans":
		return readJSON([]byte(`{"plans":[{"settings":{"fixUp":true,"startVms":true},"vms":[{"id":"a","name":"APP01","state":"ready"}]}]}`), out)
	case "/api/state":
		if a.held {
			return readJSON([]byte(`{"vmware":{"guestAuto":{"hasPassword":true}}}`), out)
		}
		return readJSON([]byte(`{"vmware":{}}`), out)
	}
	return readJSON([]byte(`{}`), out)
}

type offAPI struct{ fakeAPI }

func (a *offAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/vmware/inventory" {
		return readJSON([]byte(strings.Replace(offInv, "%s", "[]", 1)), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

// Jobs' window for several servers says in itself, above the tick, which VM
// will be on no network and which one a set time does not start (rule 581).
func TestSeveralServersCutoverSaysWhatIsOff(t *testing.T) {
	withStyle(t, "tick")
	j := NewJobs(&offAPI{})
	q := make(uiThread, 64)
	j.Post = q.post
	j.Now = func() time.Time { return time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	j.ctx = &u.Ctx
	j.plansMore = &PlansMore{Plans: []PlanMore{{ID: "p1", Name: "Wave 1", VMs: []PlanVMMore{{ID: "a", Name: "APP01", State: "ready"}, {ID: "b", Name: "APP02", State: "ready", Paused: true}}}}}
	j.openCutover(&u.Ctx, []JobRow{{Kind: "plan", Plan: "p1", VM: "a", Key: "a", Name: "APP01"}, {Kind: "plan", Plan: "p1", VM: "b", Key: "b", Name: "APP02", State: "paused"}})
	win := func() ui.Widget { o := u.Overlays(); return o[len(o)-1].Widget }
	q.drain(func() bool { return strings.Contains(hbTexts(win()), "APP01 won't be on a network after the cutover") })
	if got := hbTexts(win()); !strings.Contains(got, "Paused: APP02. Cut over now resumes it by itself.") || strings.Contains(got, "A cutover at a set time") {
		t.Fatal(got)
	}
	var pick func(w ui.Widget) bool
	pick = func(w ui.Widget) bool {
		if s, ok := w.(*ui.Select); ok && s.Value == "now" {
			s.Value = "at"
			s.OnChange("at")
			return true
		}
		for _, c := range w.Base().Children {
			if pick(c) {
				return true
			}
		}
		return false
	}
	if !pick(win()) {
		t.Fatal("no When")
	}
	if got := hbTexts(win()); !strings.Contains(got, "Paused: APP02. A cutover at a set time does not start until you press Resume.") {
		t.Fatal(got)
	}
}
