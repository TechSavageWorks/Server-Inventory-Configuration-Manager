package screens

import (
	"fmt"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A VLAN kept from an earlier plan that the VMs don't have now is named, with
// a button that takes the one they have; a typed one is a choice (rule 632).
func TestOldVLANIsNamed(t *testing.T) {
	m := NewNewMigration(&fakeAPI{})
	inv := &NwInventory{}
	if err := readJSON([]byte(`{"inventory":{"server":"HV01","serverType":"Hyper-V host","networks":[{"name":"LAN","vlan":""},{"name":"DMZ","vlan":"20"},{"name":"Trunk","vlan":"1-9"}],
 "vms":[{"id":"a","name":"APP01","source":"hyperv","notCarried":["its disk speed limits","VLAN trunks"],"nics":[{"network":"LAN"},{"network":"DMZ"},{"network":"Trunk"}]}]}}`), inv); err != nil {
		t.Fatal(err)
	}
	m.inv, m.source, m.target, m.method = inv, "vms", "here", "plans"
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	m.st.VMware.HyperVHere, m.step = true, 1
	// No read of the switches may draw on its own thread beside this one.
	m.switchesAsked = true
	m.render()
	m.target, m.method, m.step, m.picks["a"] = "here", "plans", 1, true
	var lan, dmz, trunk nwNetwork
	for _, n := range m.networks() {
		m.net[n.Name] = &nwNet{Set: true, Sw: "vSwitch", VLAN: "7"}
		switch n.Name {
		case "LAN":
			lan = n
		case "DMZ":
			dmz = n
		case "Trunk":
			trunk = n
		}
	}
	if got := m.oldVLANText(lan); got != "The new VMs on LAN get VLAN 7, kept from an earlier plan. They have no VLAN now." {
		t.Error(got)
	}
	if got := m.oldVLANText(dmz); !strings.Contains(got, "get VLAN 7, kept from an earlier plan. They have VLAN 20 now.") {
		t.Error(got)
	}
	if got := m.oldVLANText(trunk); got != "" {
		t.Error("a trunk is not compared:", got)
	}
	s := nwCheckText(m.checks())
	if strings.Count(s, "With the wrong VLAN the new VMs have no network after the cutover.|vlan") != 2 ||
		!strings.Contains(s, "warn:APP01: the new VM does not get its disk speed limits, VLAN trunks, because that depends on the new host.") {
		t.Error(s)
	}
	m.step, m.reached = 1, 1
	m.render()
	u.Resize(ui.Size{W: 1366, H: 900})
	m.revealNetworks()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "old-vlan")
	b := m.oldVLANButton(dmz)
	if b.Text != "Use VLAN 20" || m.oldVLANButton(lan).Text != "Use no VLAN" {
		t.Error(b.Text)
	}
	b.OnClick()
	m.net["LAN"].VLANOwn = true
	if e := m.net["DMZ"]; e.VLAN != "20" || !e.VLANOwn || m.oldVLANText(dmz) != "" || m.oldVLANText(lan) != "" {
		t.Errorf("%+v", m.net["DMZ"])
	}
	// The limit of migrations; one without VMs does not count.
	var ps []string
	for i := 0; i < 21; i++ {
		vms := fmt.Sprintf(`{"id":"x%d","name":"X"}`, i)
		if i < 2 {
			vms = ""
		}
		ps = append(ps, fmt.Sprintf(`{"id":"p%d","vms":[%s]}`, i, vms))
	}
	read := func(list []string) {
		if err := readJSON([]byte(`{"plans":[`+strings.Join(list, ",")+`]}`), &m.plans); err != nil {
			t.Fatal(err)
		}
	}
	read(ps)
	if m.plansFull() {
		t.Error("19 with VMs are not the limit")
	}
	read(append(ps, `{"id":"p99","vms":[{"id":"y","name":"Y"}]}`))
	if !m.plansFull() || !strings.HasPrefix(m.whyNot(1), "There are already 20 migrations with VMs.") || !strings.Contains(nwCheckText(m.checks()), "|plans") {
		t.Error("20 are the limit:", m.whyNot(1))
	}
}
