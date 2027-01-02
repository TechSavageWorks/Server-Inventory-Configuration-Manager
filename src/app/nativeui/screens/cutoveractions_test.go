package screens

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type cxAPI struct{ fakeAPI }

const cxPlansJSON = `{"plans":[{"id":"p1","name":"Head Office","server":"vcenter.example.com","throttle":"no limit","settings":{"syncMinutes":15,"concurrency":2,
 "cutoverActions":{"dns":{"enabled":false},"reip":{"setId":"s1","name":"Datacenter B","rules":[{"from":"10.1.20.0/24","to":"172.16.40.0/24","gateway":"172.16.40.1"}]},
  "vms":[{"vmId":"vm-3","name":"FS01","address":"192.0.2.50/24","nic":1,"gateway":"192.0.2.1","services":["LanmanServer"]}]}},
 "summary":{"total":3,"ready":2,"done":1},
 "vms":[{"id":"vm-1","name":"APP01","state":"ready","seeded":true},{"id":"vm-3","name":"FS01","state":"ready","seeded":true},{"id":"vm-9","name":"OLD01","state":"done"}]}]}`

const cxInvJSON = `{"inventory":{"vms":[
 {"id":"vm-1","name":"APP01","guestHostName":"app01.corp.example.com","nics":[{"staticAddresses":["10.1.20.15/24"],"dnsServers":["10.1.0.10"]}]},
 {"id":"vm-3","name":"FS01","nics":[{"ipAddresses":["10.9.0.20"],"dhcp":true}]}]}}`

func (a *cxAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/plans":
		return json.Unmarshal([]byte(cxPlansJSON), out)
	case "/api/vmware/inventory":
		return json.Unmarshal([]byte(cxInvJSON), out)
	case "/api/reip":
		return json.Unmarshal([]byte(`{"sets":[{"id":"s1","name":"Datacenter B","rules":[{"from":"10.1.20.0/24","to":"172.16.40.0/24","gateway":"172.16.40.1"}]}],"usedBy":{"s1":["Head Office"]}}`), out)
	}
	return a.fakeAPI.Get(ctx, path, out)
}

func (a *cxAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/cutover" {
		a.fakeAPI.Post(ctx, path, body, nil)
		return json.Unmarshal([]byte(`{"previews":[{"key":"vm-1","vm":"APP01","fqdn":"app01.corp.example.com","old":"10.1.20.15","new":"172.16.40.15","hash":"h1",
		 "changes":[{"op":"remove","type":"A","name":"app01","zone":"corp.example.com","data":"10.1.20.15"},{"op":"add","type":"A","name":"app01","zone":"corp.example.com","data":"172.16.40.15"}]},
		 {"key":"vm-3","vm":"FS01","block":"the zone was not found on 10.1.0.10"}]}`), out)
	}
	return a.fakeAPI.Post(ctx, path, body, out)
}

func TestCutoverActions(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &cxAPI{fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	q := make(uiThread, 64)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	s := j.openPlanSettings()
	q.drain(func() bool { return s.loaded })
	s.openCutoverActions()
	q.drain(func() bool { return s.cx != nil && s.cx.ed != nil && len(s.cx.ed.sets) == 1 })
	w := s.cx
	if len(w.vms) != 2 || w.vms[0].Name != "APP01" {
		t.Fatal("the done VM should be left out")
	}
	c := w.ed.c
	if c.Reip == nil || c.VMs["vm-3"].Address != "192.0.2.50 / 255.255.255.0 (/24)" || c.DNS.Server != "" || !c.Mine.Server {
		t.Fatalf("%+v %+v", c.Reip, c.DNS)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "cutover-actions")
	// Saved actions keep their own (blank) DNS server, as the page does.
	srv, zone, _, _ := CxGuess(w.vms)
	if srv != "10.1.0.10" || zone != "corp.example.com" {
		t.Fatal(srv, zone)
	}
	c.DNS.Enabled, c.DNS.Server = true, srv
	w.ed.preview()
	q.drain(func() bool { return w.ed.previews != nil })
	var sent map[string]any
	for _, p := range api.posted() {
		if p["action"] == "preview" {
			sent = p
		}
	}
	if sent["server"] != "vcenter.example.com" || len(sent["vms"].([]any)) != 2 {
		t.Fatal(sent)
	}
	if !strings.HasPrefix(w.ed.prevStat.Text, "Read 10.1.0.10.") || len(w.ed.prevBox.Children) != 2 {
		t.Fatal(w.ed.prevStat.Text)
	}
	c.DNS.Approved["vm-1"] = "h1"
	w.saveActions()
	q.drain(func() bool { return strings.HasPrefix(w.status.Text, "Saved") })
	var saved map[string]any
	for _, p := range api.posted() {
		if p["action"] == "cutoverActions" {
			saved = p
		}
	}
	ca := saved["cutoverActions"].(map[string]any)
	if ca["dns"].(map[string]any)["approved"].(map[string]any)["vm-1"] != "h1" || ca["reip"].(map[string]any)["rules"].([]any)[0].(map[string]any)["to"] != "172.16.40.0/24" {
		t.Fatal(ca)
	}
	// The rule set manager lists the saved set and says who uses it.
	m := &ruleSets{e: w.ed}
	m.open(s.ctx, "s1")
	if m.edit.ID != "s1" || !strings.HasPrefix(m.used.Text, "Used by Head Office.") || len(m.rules) != 1 || m.rules[0].From != "10.1.20.0 / 255.255.255.0 (/24)" {
		t.Fatal(m.used.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "reip-sets")
}
