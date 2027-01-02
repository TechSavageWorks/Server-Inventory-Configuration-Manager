package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestNewMigrationTaskReview(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &nwAPI{pfAPI{fakeAPI{rows: []JobRow{{Key: "move:vm-5", Kind: "move", Name: "WEB02", VM: "vm-5"}}}}}
	m := NewNewMigration(api)
	q := make(uiThread, 64)
	m.Post = q.post
	var opened []string
	m.OpenJobs = func(plan, name, key string) { opened = []string{plan, name, key} }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 768})
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.stRead && m.plans != nil })
	m.source = "vms"
	m.render()
	q.drain(func() bool { return m.inv != nil && m.vmList != nil })
	m.picks["vm-4"], m.picks["vm-5"] = true, true
	m.target, m.method = "here", "movevms"
	m.goStep(3)
	if m.whyNot(3) != "" {
		t.Fatal(m.whyNot(3))
	}
	m.goStep(4)
	q.drain(func() bool { return m.as != nil })
	if !strings.HasPrefix(m.name, "Move VMs ") {
		t.Fatal("name", m.name)
	}
	if m.foot.Why.Text != `Tick "I understand" to start `+m.name+"." {
		t.Fatal(m.foot.Why.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-task-review")
	m.tick.OnChange(true)
	if m.foot.Why.Text != "" {
		t.Fatal(m.foot.Why.Text)
	}
	// The check about the name follows what is typed (nwRefreshSimpleReview).
	name := m.name
	shown := func(text string) bool {
		u.Resize(ui.Size{W: 1366, H: 768})
		return strings.Contains(nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}), text)
	}
	field := m.nameF
	m.as.Summary.Plans = []JobsPlan{{ID: "p9", Name: "Branch office"}}
	m.nameF.OnChange("branch Office")
	if !shown("already exists") {
		t.Fatal("the name of another plan")
	}
	m.nameF.OnChange(name)
	if shown("already exists") || m.nameF != field {
		t.Fatal("the message stays after another name was typed")
	}
	m.tick.Checked = true
	m.tick.OnChange(true)
	m.onNext()
	q.drain(func() bool { return opened != nil })
	var sent map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/servers" {
			sent = p
		}
	}
	b, _ := json.Marshal(sent["keys"])
	if sent["action"] != "newplan" || sent["name"] != name || string(b) != `["vm:vm-4","move:vm-5"]` {
		t.Fatal("sent", sent)
	}
	if opened[1] != name || opened[2] != "vm:vm-4" || m.step != 0 {
		t.Fatal("opened", opened, m.step)
	}
}

func TestNewMigrationPlatformQueue(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &nwAPI{pfAPI{fakeAPI{}}}
	m := NewNewMigration(api)
	q := make(uiThread, 64)
	m.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 768})
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.stRead && m.plans != nil })
	m.source = "vms"
	m.render()
	q.drain(func() bool { return m.inv != nil && m.vmList != nil })
	m.picks["vm-4"], m.picks["vm-5"] = true, true
	m.Stop()
	var tg NwTarget
	_ = json.Unmarshal([]byte(`{"connected":true,"platform":"nutanix","server":"prism-central.example.com","iso":"receiver.iso",
	 "inventory":{"version":"pc.2024.3","networks":[{"id":"n1","name":"Servers"},{"id":"n2","name":"DMZ"}],"storages":[{"id":"c1","name":"default-container"}]},
	 "created":{"vm-4":{"platform":"nutanix","pairingName":"WEB01-pair","cutOver":"0001-01-01T00:00:00Z","vm":{"id":"u-1","name":"WEB01"}}},
	 "receivers":{"vm-4":{"link":{"address":"192.0.2.41:44380"}}}}`), &tg)
	m.st.VMware.Target = tg
	m.target, m.method = "nutanix", "movevms"
	m.goStep(2)
	if m.whyNot(1) != "" {
		t.Fatal(m.whyNot(1))
	}
	if txt, _, _, _ := m.tbRowState(m.pickedVMs()[0]); txt != "Paired (192.0.2.41:44380)" {
		t.Fatal(txt)
	}
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "newmig-how-queue")
	m.tb.Map["VM Network"] = nwTbNet{Network: "n2"}
	m.tbOpen("copy", m.pickedVMs()[:1], "Nutanix AHV")
	b, _ := json.Marshal(m.tbBody("copy", m.pickedVMs()[:1]))
	if string(b) != `{"action":"copy","confirm":"1","ejectMedia":true,"networkMap":{"VM Network":{"network":"n2","vlan":0}},"quiesce":true,"template":{"bus":"virtio","keepMac":false,"nicModel":"virtio","storage":""},"vmIds":["vm-4"]}` {
		t.Fatal(string(b))
	}
	if got := m.cutOverBy(m.pickedVMs()[0]); got != "" {
		t.Fatal("zero cutover time read as cut over:", got)
	}
}
