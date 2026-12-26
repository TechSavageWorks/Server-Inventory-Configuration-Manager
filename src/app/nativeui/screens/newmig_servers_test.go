package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// nwSrvAPI is a console with three fictional servers' agents, this
// computer as a Hyper-V host and a boot-media receiver at 192.0.2.50.
type nwSrvAPI struct {
	nwAPI
	mu      sync.Mutex
	started bool
}

func (a *nwSrvAPI) Get(ctx context.Context, path string, out any) error {
	if path == "/api/servers" {
		a.mu.Lock()
		started := a.started
		a.mu.Unlock()
		rows := `{"key":"agent:a1","kind":"agent","name":"WEB01","agent":"a1","host":"192.0.2.11","os":"Windows Server 2016","state":"ready","stateText":"Agent installed","actions":["createjob","sync"],"percent":-1,"lagSeconds":-1},
 {"key":"agent:a2","kind":"agent","name":"APP02","agent":"a2","host":"192.0.2.12","os":"Windows Server 2012 R2","state":"ready","stateText":"Agent installed","actions":["createjob"],"percent":-1,"lagSeconds":-1},
 {"key":"job:a3:j3","kind":"job","name":"SQL01","agent":"a3","state":"insync","stateText":"In sync","actions":["sync","cutover"],"percent":-1,"lagSeconds":120}`
		if started {
			rows = `{"key":"job:a1:j1","kind":"job","name":"WEB01","agent":"a1","group":"jp1","state":"seeding","stateText":"First copy","actions":["sync","pause"],"percent":42,"secondsLeft":1500,"lagSeconds":-1},
 {"key":"job:a2:j2","kind":"job","name":"APP02","agent":"a2","group":"jp1","state":"insync","stateText":"In sync","actions":["sync","test","cutover","pause"],"percent":-1,"lagSeconds":95},
 {"key":"job:a3:j3","kind":"job","name":"SQL01","agent":"a3","state":"insync","stateText":"In sync","actions":["sync","cutover"],"percent":-1,"lagSeconds":120}`
		}
		s := `{"ok":true,"hyperVHere":true,"isAdministrator":true,"local":{"hyperV":true,"computer":"HV01","running":false,"defaultFolder":"C:\\ClusterStorage\\Volume1\\Replicas"},
 "summary":{"total":3,"plans":[{"id":"p9","name":"Head Office"}]},"bulk":{"running":false},"rows":[` + rows + `]}`
		return json.Unmarshal([]byte(s), out)
	}
	return a.nwAPI.Get(ctx, path, out)
}

func (a *nwSrvAPI) Post(ctx context.Context, path string, body, out any) error {
	a.fakeAPI.Post(ctx, path, body, nil)
	b, _ := json.Marshal(body)
	var in map[string]any
	_ = json.Unmarshal(b, &in)
	answer := `{"ok":true}`
	switch path {
	case "/api/repl/agent":
		switch in["action"] {
		case "receiverdisks":
			answer = `{"ok":true,"folder":false,"from":"agent","disks":[{"name":"Disk 1","label":"Samsung SSD","size":128849018880,"device":"dev1"},{"name":"Disk 2","size":536870912000,"device":"dev2"}]}`
		case "disks":
			answer = `{"ok":true,"disks":[{"id":"0","size":128849018880,"system":true,"volumes":[{"name":"C:","mounts":["C:\\"],"fileSystem":"NTFS","length":128000000000,"used":64000000000}]},{"id":"1","size":214748364800,"volumes":[{"name":"D:","mounts":["D:\\"],"fileSystem":"NTFS","length":214000000000}]}]}`
		}
	case "/api/servers":
		if in["action"] == "createjob" {
			a.mu.Lock()
			a.started = true
			a.mu.Unlock()
		}
		if in["action"] == "newplan" {
			answer = `{"ok":true,"plan":{"id":"jp1"}}`
		}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal([]byte(answer), out)
}

func srvPosts(api *nwSrvAPI, path string) []map[string]any {
	var out []map[string]any
	for _, p := range api.posted() {
		if p["_path"] == path {
			out = append(out, p)
		}
	}
	return out
}

func TestNewMigrationServersHere(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &nwSrvAPI{nwAPI: nwAPI{pfAPI{fakeAPI{}}}}
	m := NewNewMigration(api)
	q := make(uiThread, 64)
	m.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 768})
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.stRead })
	m.source = "servers"
	m.srvLoad()
	m.render()
	q.drain(func() bool { return m.as != nil && len(m.as.Rows) == 3 })
	if m.whyNot(0) != "Tick the servers to replicate, or add servers below." {
		t.Fatal(m.whyNot(0))
	}
	// SQL01 already replicates, so only the two agents can be ticked.
	s := m.srv()
	s.Picks["agent:a1"], s.Picks["agent:a2"], s.Picks["job:a3:j3"] = true, true, true
	if n := len(m.srvPicked()); n != 2 {
		t.Fatal("picked", n)
	}
	m.render()
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-srv-what")
	m.goStep(1)
	m.target = "here"
	m.render()
	if m.whyNot(1) != "" {
		t.Fatal(m.whyNot(1))
	}
	s.w.folder.OnChange("Replicas")
	if !strings.HasPrefix(m.whyNot(1), "Type a full path") {
		t.Fatal(m.whyNot(1))
	}
	s.w.folder.OnChange(`D:\Replicas`)
	m.goStep(2)
	if m.method != "replicate" || !m.srvEnd() {
		t.Fatal("method", m.method)
	}
	s.w.rpo.OnChange("0")
	if !strings.HasPrefix(m.whyNot(2), "Type the recovery point") {
		t.Fatal(m.whyNot(2))
	}
	s.w.rpo.OnChange("30")
	s.serviceMap["a1"] = "W3SVC, WAS"
	s.noStops["a2"] = true
	m.goStep(3)
	m.goStep(4)
	if s.PlanName == "" || !strings.HasPrefix(s.PlanName, "Replication ") {
		t.Fatal("plan name", s.PlanName)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-srv-review")
	if !strings.HasPrefix(m.foot.Why.Text, `Tick "I understand"`) {
		t.Fatal(m.foot.Why.Text)
	}
	s.w.reviewTick.OnChange(true)
	if m.whyNot(4) != "" {
		t.Fatal(m.whyNot(4))
	}
	m.onNext()
	q.drain(func() bool { return m.step == 5 })
	jobs := srvPosts(api, "/api/servers")
	if len(jobs) != 2 || jobs[0]["action"] != "createjob" || jobs[1]["action"] != "newplan" {
		t.Fatal("posts", jobs)
	}
	tmpl, _ := jobs[0]["template"].(map[string]any)
	keys, _ := json.Marshal(jobs[0]["keys"])
	sba, _ := json.Marshal(tmpl["servicesByAgent"])
	nsa, _ := json.Marshal(tmpl["noStopsByAgent"])
	if string(keys) != `["agent:a2","agent:a1"]` || tmpl["local"] != true || tmpl["folder"] != `D:\Replicas` || string(sba) != `{"a1":["W3SVC","WAS"],"a2":[]}` || string(nsa) != `{"a2":true}` {
		t.Fatal("template", string(keys), tmpl, string(sba), string(nsa))
	}
	if s.PlanID != "jp1" || len(s.agents) != 2 || m.statusKind != "servers" {
		t.Fatal("status", s.PlanID, s.agents, m.statusKind)
	}
	q.drain(func() bool { r := m.srvStatusRows(); return len(r) == 2 && r[0].Kind == "job" })
	if rows := m.srvStatusRows(); rows[0].Name != "APP02" || rows[1].Name != "WEB01" {
		t.Fatal("status rows", rows)
	}
	s.chosen["job:a1:j1"], s.chosen["job:a2:j2"] = true, true
	s.Action = "cutover"
	m.render()
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-srv-status")
	// Only APP02 can cut over; the drawer asks for the tick first.
	m.srvRun()
	if s.w.statusRun == nil || !s.w.statusRun.Disabled {
		t.Fatal("drawer", m.srvRunWhy(true))
	}
	s.w.statusTick.OnChange(true)
	s.w.statusTick.Checked = true
	m.srvSyncRun()
	if s.w.statusRun.Disabled {
		t.Fatal(m.srvRunWhy(false))
	}
	s.w.statusRun.OnClick()
	q.drain(func() bool { return len(srvPosts(api, "/api/servers")) == 3 })
	cut := srvPosts(api, "/api/servers")[2]
	ck, _ := json.Marshal(cut["keys"])
	if cut["action"] != "cutover" || string(ck) != `["job:a2:j2"]` || cut["confirm"] != "1" {
		t.Fatal("cutover", cut)
	}
}

func TestNewMigrationServersBootMedia(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &nwSrvAPI{nwAPI: nwAPI{pfAPI{fakeAPI{}}}}
	m := NewNewMigration(api)
	q := make(uiThread, 64)
	m.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), m)
	u.Resize(ui.Size{W: 1366, H: 768})
	m.Start()
	defer m.Stop()
	q.drain(func() bool { return m.stRead })
	m.source = "servers"
	m.srvLoad()
	q.drain(func() bool { return m.as != nil })
	s := m.srv()
	s.Picks["agent:a1"] = true
	m.goStep(1)
	m.target = "physical"
	m.render()
	if !strings.HasPrefix(m.whyNot(1), "Set up the target above") {
		t.Fatal(m.whyNot(1))
	}
	// A paste of the receiver's copied details fills all three fields.
	thumb := strings.Repeat("AB", 32)
	paste := "Receiver: 192.0.2.50:44380\nOther addresses: 10.0.5.50\nThumbprint: " + thumb + "\nPairing code: ABCDE-FGHIJ-KLMNO-PQRST"
	if !s.w.recv.Address.OnPaste(paste) {
		t.Fatal("paste")
	}
	if a, th, c := s.w.recv.Values(); a != "192.0.2.50:44380" || th != thumb || c != "ABCDE-FGHIJ-KLMNO-PQRST" {
		t.Fatal("fields", a, th, c)
	}
	q.drain(func() bool { return s.recvOk && len(s.agentDisks) == 2 })
	if strings.Join(s.diskTargets, ",") != "Disk 1,Disk 2" || m.whyNot(1) != "" {
		t.Fatal("map", s.diskTargets, m.whyNot(1))
	}
	// Swapped, Disk 1 is too small for the 200 GB disk.
	s.diskTargets = []string{"Disk 2", "Disk 1"}
	if !strings.Contains(m.whyNot(1), "Disk 1 is too small for disk 1") {
		t.Fatal(m.whyNot(1))
	}
	if sug := m.srvDiskSuggestion(); strings.Join(sug, ",") != "Disk 1,Disk 2" {
		t.Fatal("suggestion", sug)
	}
	s.diskTargets = []string{"Disk 1", "Disk 2"}
	m.render()
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-srv-where-disks")
	m.goStep(2)
	m.goStep(3)
	m.goStep(4)
	s.PlanChoice = ""
	s.confirmed = true
	if m.whyNot(4) != "" {
		t.Fatal(m.whyNot(4))
	}
	m.srvStart()
	q.drain(func() bool { return m.step == 5 })
	saves := srvPosts(api, "/api/repl/job")
	if len(saves) != 1 {
		t.Fatal("saves", api.posted())
	}
	spec, _ := saves[0]["spec"].(map[string]any)
	d, _ := json.Marshal(spec["disks"])
	r, _ := json.Marshal(spec["receiver"])
	if saves[0]["agent"] != "a1" || string(d) != `[{"source":"0","target":"Disk 1","targetDevice":"dev1"},{"source":"1","target":"Disk 2","targetDevice":"dev2"}]` ||
		string(r) != `{"address":"192.0.2.50:44380","alternates":["10.0.5.50"],"code":"ABCDE-FGHIJ-KLMNO-PQRST","thumbprint":"`+thumb+`"}` {
		t.Fatal("spec", string(d), string(r))
	}
	if _, _, c := s.w.recv.Values(); c != "" {
		t.Fatal("code kept")
	}
}

func TestParseRecvDetails(t *testing.T) {
	d := ParseRecvDetails("Receiver: 192.0.2.50:44380, Other addresses: 10.0.5.50 10.0.6.50\nAA:BB" + strings.Repeat(":CC", 30) + " ABCDE-12345-FGHIJ-67890")
	if d.Address != "192.0.2.50:44380" || len(d.Others) != 2 || len(thumbHex(d.Thumbprint)) != 64 || d.Code != "ABCDE-12345-FGHIJ-67890" {
		t.Fatal(d)
	}
	if ParseRecvDetails("just one 192.0.2.1").count() > 1 {
		t.Fatal("count")
	}
}
