package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type pnAPI struct {
	fakeAPI
	posts []map[string]any
}

const pnPlans = `{"plans":[
 {"id":"p1","name":"Wave 1","server":"vc01.example.com","settings":{"syncMinutes":60,"concurrency":2,"fixUp":true,"fixUpOffline":true,"startVms":true},"networks":[{"source":"VM-Servers","sourceVlan":"20","targetName":"External","targetVlan":"20"}],
  "summary":{"total":1,"ready":1},"vms":[{"id":"vm-1","name":"APP01","state":"ready"}]},
 {"id":"p2","name":"Wave 2","server":"vc01.example.com","settings":{},"summary":{"total":1,"ready":1},"vms":[{"id":"vm-2","name":"SQL01","state":"ready"}]},
 {"id":"p3","name":"Wave 3","server":"vc09.example.com","settings":{},"summary":{"total":1,"ready":1},"vms":[{"id":"vm-2","name":"WEB09","state":"ready"}]}],
 "switches":[{"name":"External","type":"External"},{"name":"Isolated","type":"Private"}]}`

// A later migration left the shared network map on Not connected.
const pnInventory = `{"inventory":{"server":"VC01.example.com","vms":[
 {"id":"vm-1","name":"APP01","nics":[{"network":"VM-Servers"}]},{"id":"vm-2","name":"SQL01","nics":[{"network":"VM-Servers"},{"network":"","notConnecting":true}]}]},
 "plan":{"networks":[{"source":"VM-Servers","sourceVlan":"20","notConnected":true},{"source":"Adapters that are not connected"},{"source":"Unused","targetName":"LAN"}]}}`

func (a *pnAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/plans", "/api/plans?switches=1":
		return json.Unmarshal([]byte(pnPlans), out)
	case "/api/vmware/inventory":
		return json.Unmarshal([]byte(pnInventory), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func (a *pnAPI) Post(_ context.Context, path string, body, _ any) error {
	if m, ok := body.(map[string]any); ok && path == "/api/plans" {
		a.posts = append(a.posts, m)
	}
	return nil
}

// A plan shows its own networks and changes them for itself only; what did
// not change is not sent (rule 586).
func TestPlanSettingsNetworks(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &pnAPI{fakeAPI: fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})

	s := j.openPlanSettings()
	s.selected, s.wantNets = "p1", true
	q.drain(func() bool { return s.form != nil && s.inv != nil })
	f := s.form
	if len(f.nets) != 1 || f.nets[0].sw.Value != "External" || f.nets[0].vlan.Value != "20" || f.nets[0].off.Checked || len(f.nets[0].sw.Choices) != 2 {
		t.Fatalf("networks %+v", f.nets)
	}
	if u.Focus() != ui.Widget(f.nets[0].sw) {
		t.Fatalf("the cursor is in %T", u.Focus())
	}
	u.Layout()
	if b, v := f.nets[0].sw.Bounds, s.formBox.Bounds; b.Y < v.Y || b.Bottom() > v.Bottom() {
		t.Fatal("the networks are not in view", b, v)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "plan-networks")
	if m := f.planNetmap(); len(m) != 1 || m[0].TargetName != "External" {
		t.Fatal("saved defaults", m)
	}
	f.submit()
	q.drain(func() bool { return s.form == nil })
	if b := api.posts[len(api.posts)-1]; b["action"] != "update" || b["id"] != "p1" || b["networks"] != nil {
		t.Fatal("unchanged networks were sent", b)
	}
	// A save keeps the fix-up without an account (rule 590).
	if st := api.posts[len(api.posts)-1]["settings"].(map[string]any); st["fixUp"] != true || st["fixUpOffline"] != true {
		t.Fatal("a save turned the fix-up without an account off", st)
	}
	s.openForm(true)
	q.drain(func() bool { return s.form != nil })
	f = s.form
	f.fixUp.OnChange(false)
	if !f.fixUpOffline.Disabled || !f.fixUpOffline.Checked {
		t.Fatal("no fix-up, but its choice stays open")
	}
	f.fixUp.OnChange(true)
	no := false
	for _, o := range []*bool{nil, &no} {
		f.useProfile(Profile{Options: ProfileOptions{FixUp: true, FixUpOffline: o}})
		if f.fixUpOffline.Checked != (o == nil) || f.fixUpOffline.Disabled {
			t.Fatal("profile", o, f.fixUpOffline.Checked)
		}
	}
	// Saved defaults carry whether and when the old VM is renamed (rule 593).
	f.useProfile(Profile{Options: ProfileOptions{RenameAfterHours: 36}})
	if o := f.profileNow().Options; o.KeepSourceName || o.RenameAfterHours != 36 || f.renameAfter.Disabled {
		t.Fatal("the wait before the rename is lost", o)
	}
	f.useProfile(Profile{Options: ProfileOptions{KeepSourceName: true}})
	if o := f.profileNow().Options; !o.KeepSourceName || o.RenameAfterHours != 0 || !f.renameAfter.Disabled {
		t.Fatal("the old VM's name is not kept", o)
	}
	s.closeForm()
	s.openForm(true)
	q.drain(func() bool { return s.form != nil })
	n := s.form.nets[0]
	n.off.Checked = true
	n.off.OnChange(true)
	if !n.sw.Disabled || !n.vlan.Disabled || n.sw.Placeholder != "Not connected" {
		t.Fatal("not off", n.sw.Placeholder)
	}
	s.form.submit()
	q.drain(func() bool { return s.form == nil })
	got, _ := json.Marshal(api.posts[len(api.posts)-1]["networks"])
	if string(got) != `[{"source":"VM-Servers","sourceVlan":"20","targetName":"","targetVlan":"20","notConnected":true}]` {
		t.Fatal(string(got))
	}

	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "plan-networks-card")
	// The cards.
	fix := func(p Plan) string {
		for _, c := range PlanSettingCards(p, time.Now(), nil) {
			if c.Label == "New VMs" {
				return c.Value + " | " + c.Sub
			}
		}
		return ""
	}
	p := s.state.Plans[0]
	if got := fix(p); got != "Fixed up automatically | IP settings, VMware Tools, drivers and activation" {
		t.Fatal(got)
	}
	p.Settings.FixUpOffline = false
	if got := fix(p); got != "Need a guest account | Without one they are not fixed up" {
		t.Fatal(got)
	}
	card := func(i int) string {
		for _, c := range PlanSettingCards(s.state.Plans[i], time.Now(), s.state.Plans[i].networks(s.inv)) {
			if c.Label == "Networks" {
				return c.Value + " | " + c.Sub
			}
		}
		return ""
	}
	for i, want := range []string{
		"VM-Servers (VLAN 20): External, VLAN 20 | Where the new VMs connect",
		"2 networks | VM-Servers (VLAN 20): stays disconnected; Not connected: stays disconnected",
		"",
	} {
		if got := card(i); got != want {
			t.Errorf("plan %d: %q", i+1, got)
		}
	}
}

func TestKeptPlansText(t *testing.T) {
	if got := keptPlansText(map[string]any{"keptPlans": []any{"Wave 1"}}); got != " Wave 1 keeps its own networks: change them in Plan settings." {
		t.Fatal(got)
	}
	got := keptPlansText(map[string]any{"keptPlans": []any{"A", "B", "C", "D", "E", "F"}})
	if got != " A, B, C, D, E and 1 more keep their own networks: change them in Plan settings." || keptPlansText(nil) != "" {
		t.Fatal(got)
	}
	if !strings.HasPrefix(got, " ") {
		t.Fatal("it follows another sentence")
	}
}
