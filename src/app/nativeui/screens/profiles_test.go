package screens

import (
	"context"
	"encoding/json"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type profAPI struct{ pfAPI }

const profList = `{"profiles":[{"name":"Main site","copyRoot":"C:\\ClusterStorage\\Volume2\\Moves","vmFolder":"C:\\ClusterStorage\\Volume2\\VMs","testSwitch":"Lab","syncMinutes":30,"concurrency":3,
 "throttle":{"businessMbps":100,"limitMbps":400,"businessStart":7,"businessEnd":19},
 "options":{"keepMac":false,"startVms":true,"cluster":true,"quiesce":false,"ejectMedia":true,"disconnectSource":true,"fixUp":true,"newIdentity":true,"keepIdentity":false,"keepTimeSync":false,"trustRoleCBT":false,"skipRoleGate":false},
 "networkMap":[{"source":"VM Network","targetName":"LAN"}]}]}`

func (a *profAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/profiles" {
		return json.Unmarshal([]byte(profList), out)
	}
	if path == "/api/vmware/inventory" {
		var inv map[string]any
		_ = json.Unmarshal([]byte(pfInventory), &inv)
		inv["plan"].(map[string]any)["networks"] = []map[string]any{{"source": "VM Network", "targetName": "LAN"}, {"source": "Backup", "targetName": ""}}
		b, _ := json.Marshal(inv)
		return json.Unmarshal(b, out)
	}
	return a.pfAPI.Get(ctx, path, out)
}

func (a *profAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/profiles" {
		a.fakeAPI.Post(ctx, path, body, nil)
		m := body.(map[string]any)
		switch m["action"] {
		case "export":
			return json.Unmarshal([]byte(`{"path":"C:\\Users\\admin\\Documents\\Main site.simm-defaults.json"}`), out)
		case "delete":
			return json.Unmarshal([]byte(`{"profiles":[]}`), out)
		}
		return json.Unmarshal([]byte(profList), out)
	}
	return a.pfAPI.Post(ctx, path, body, out)
}

func TestPlanProfiles(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	if s := ProfileSummary(Profile{CopyRoot: `D:\M`, SyncMinutes: 30, Concurrency: 3, Throttle: PlanThrottle{BusinessMbps: 100, LimitMbps: 400, BusinessStart: 7, BusinessEnd: 19}, NetworkMap: []NetMap{{Source: "a"}}}); s != `copies in D:\M · sync every 30 min · 3 at once · bandwidth 100 Mbps 7:00 to 19:00, 400 Mbps otherwise · 1 network mapped` {
		t.Fatal(s)
	}
	api := &profAPI{pfAPI{fakeAPI{rows: sampleRows()}}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	s := j.openPlanSettings()
	q.drain(func() bool { return s.loaded })
	s.openForm(false)
	q.drain(func() bool {
		return s.form != nil && s.form.profile != nil && len(s.profiles.list) == 1 && s.form.pick.inv != nil
	})
	f := s.form
	b := f.profile
	if !b.useB.Disabled || len(b.sel.Options) != 2 || b.sel.Options[0].Text != "Choose saved defaults…" {
		t.Fatal("bar", b.sel.Options)
	}
	b.sel.Value = "Main site"
	b.sel.OnChange("Main site")
	if b.useB.Disabled || b.note.Text != `copies in C:\ClusterStorage\Volume2\Moves · sync every 30 min · 3 at once · bandwidth 100 Mbps 7:00 to 19:00, 400 Mbps otherwise · 1 network mapped.` {
		t.Fatal(b.note.Text)
	}
	f.name.SetValue("Wave 3")
	b.useB.OnClick()
	if f.sync.Value != "30" || f.conc.Value != "3" || f.copyRoot.Value != `C:\ClusterStorage\Volume2\Moves` || f.testSwitch.Value != "Lab" || !f.cluster.Checked || f.keepMac.Checked || f.biz.Value != "100" || f.bizStart.Value != "7" || f.name.Value != "Wave 3" {
		t.Fatal("not filled", f.sync.Value, f.conc.Value, f.copyRoot.Value, f.testSwitch.Value)
	}
	if f.profile.status.Text != "Filled in from Main site. Change anything before you go on." {
		t.Fatal(f.profile.status.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "plan-profiles")
	// Save as defaults posts the form as a profile with the plan's network map.
	b = f.profile
	b.saveNow()
	if b.status.Text != "Name the defaults, for example the site or the job." {
		t.Fatal(b.status.Text)
	}
	b.name.SetValue("Branch")
	b.keep.name = "Branch"
	b.saveNow()
	q.drain(func() bool { return b.keep.msg == "Saved as Branch. No password or account is saved." })
	var saved map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/profiles" && p["action"] == "save" {
			saved = p["profile"].(map[string]any)
		}
	}
	if saved == nil || saved["name"] != "Branch" || saved["syncMinutes"].(float64) != 30 || len(saved["networkMap"].([]any)) != 1 {
		t.Fatal(saved)
	}
	// Save to a file and Delete (tick box).
	b = f.profile
	b.sel.Value = "Main site"
	b.export()
	q.drain(func() bool { return f.profile.keep.msg != "Saved as Branch. No password or account is saved." })
	b = f.profile
	if b.status.Text != `Saved Main site as C:\Users\admin\Documents\Main site.simm-defaults.json. Open it with Open a template… on the other computer.` && b.chosen() != nil {
		t.Fatal(b.status.Text)
	}
	b.sel.Value = "Main site"
	b.askDelete()
	if b.lastDelete == nil || !b.lastDelete.run.Disabled {
		t.Fatal("no delete question")
	}
	b.lastDelete.tick.Checked = true
	b.lastDelete.run.Disabled = false
	b.lastDelete.run.OnClick()
	q.drain(func() bool { return len(s.profiles.list) == 0 })
	if f.profile.status.Text != "Deleted Main site." {
		t.Fatal(f.profile.status.Text)
	}
}
