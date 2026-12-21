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
	name := m.name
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
