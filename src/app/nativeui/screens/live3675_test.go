package screens

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// hv2hvAPI has VMs of one Hyper-V host open, and the app runs on a third
// computer that connects to another Hyper-V host.
type hv2hvAPI struct {
	nwAPI
	mu     sync.Mutex
	hv     string // hvRemote, "" until connected
	hosts  string // the answer of sourceHosts
	asked  []map[string]any
	spares []string
	refuse string // why /api/hvremote/connect fails
}

const hv2hvNew = `{"connected":true,"host":"HV02","info":{"host":"HV02","computer":"HV02","systemDrive":"C:","vhdPath":"C:\\ProgramData\\Microsoft\\Windows\\Virtual Hard Disks",
 "volumes":[{"path":"C:\\","freeBytes":900000000000},{"path":"D:\\","freeBytes":500000000000},{"path":"E:\\","freeBytes":700000000000}],"switches":[],"vms":[],"supported":true}}`

func (a *hv2hvAPI) Get(ctx context.Context, path string, out any) error {
	switch path {
	case "/api/state":
		a.mu.Lock()
		hv := a.hv
		a.mu.Unlock()
		s := `{"computerName":"ADMIN01","isAdministrator":true,"vmware":{"inventorySerial":4,"hyperVHere":false,"canPrepare":true,"server":"HV01","connections":[{"server":"HV01","kind":"hyperv","serverType":"Hyper-V host","active":true,"vms":2}]`
		if hv != "" {
			s += `,"hvRemote":` + hv
		}
		return json.Unmarshal([]byte(s+`}}`), out)
	case "/api/vmware/inventory":
		return json.Unmarshal([]byte(`{"inventory":{"server":"HV01","serverType":"Hyper-V host","networks":[{"name":"Old switch","vlan":"0"}],"vms":[
{"id":"b","name":"APP02","host":"HV01","source":"hyperv","usedBytes":42949672960,"powerState":"poweredOn","nics":[{"network":"Old switch"}],"readiness":[{"target":"hyperv","status":"ready"}]},
{"id":"a","name":"APP01","host":"HV01","source":"hyperv","usedBytes":42949672960,"powerState":"poweredOn","nics":[{"network":"Old switch"}],"readiness":[{"target":"hyperv","status":"ready"}]}]}}`), out)
	}
	return a.nwAPI.Get(ctx, path, out)
}

func (a *hv2hvAPI) Post(ctx context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case path == "/api/hvremote/connect" && a.refuse != "":
		return errors.New(a.refuse)
	case path == "/api/plans" && m["action"] == "sourceHosts":
		a.asked = append(a.asked, m)
		return json.Unmarshal([]byte(a.hosts), out)
	case path == "/api/dc/spare":
		ip := m["settings"].(map[string]any)["oldNewAddress"].(string)
		a.spares = append(a.spares, ip)
		return json.Unmarshal([]byte(map[string]string{
			"192.0.2.20": `{"spare":{"answers":true,"name":"files01"}}`,
			"192.0.2.21": `{"spare":{"answers":false,"name":"old01"}}`}[ip]+map[bool]string{true: `{"spare":{}}`}[ip == "192.0.2.22"]), out)
	}
	return a.nwAPI.Post(ctx, path, body, out)
}

func newSized(w ui.Widget, s ui.Size) *ui.UI {
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), w)
	u.Resize(s)
	return u
}

func nwCheckText(list []nwChk) string {
	var b strings.Builder
	for _, c := range list {
		b.WriteString(c.S + ":" + c.T + "|" + c.Fix + "\n")
	}
	return b.String()
}

func TestNewMigrationHyperVToAnotherHyperVHost(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &hv2hvAPI{hosts: `{"ok":true,"hosts":[{"host":"HV01","vms":["APP01"],"error":"HV01 does not answer on file sharing (TCP port 445)."}],"target":{"host":"HV02","error":""}}`}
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
	m.picks["a"], m.picks["b"] = true, true
	m.onNext()
	m.target = "hvremote"
	m.render()
	if m.foot.Why.Text != "Connect to the Hyper-V host or cluster (above)." {
		t.Fatal("no connection box for VMs of a Hyper-V host:", m.foot.Why.Text)
	}
	api.mu.Lock()
	api.hv = hv2hvNew
	api.mu.Unlock()
	m.load(false)
	q.drain(func() bool { return m.hvr() != nil })
	m.render()
	// The host's own default folder is a system folder: not suggested.
	if m.copyRoot != `E:\Hyper-V\Migrations` {
		t.Fatal("folder", m.copyRoot)
	}
	none := "HV02 has no virtual switch yet. Create one in Hyper-V Manager or Build Hyper-V hosts, then choose Read again in Where, or choose Not connected there."
	if m.foot.Why.Text != none {
		t.Fatal("no switch:", m.foot.Why.Text)
	}
	if s := nwCheckText(m.checks()); !strings.Contains(s, "block:"+none+"|where") {
		t.Fatal(s)
	}
	m.net["Old switch"] = &nwNet{Set: true}
	m.copyRoot = `C:\Windows\Copies`
	m.render()
	if m.foot.Why.Text != `Choose folders outside Windows, Program Files, ProgramData and Users on HV02, such as E:\Hyper-V\Migrations.` {
		t.Fatal(m.foot.Why.Text)
	}
	m.copyRoot = `D:\Copies`
	m.render()
	if m.foot.Why.Text != "" {
		t.Fatal(m.foot.Why.Text)
	}
	m.onNext()
	if ids := m.methodIDs(); len(ids) != 2 || ids[0] != "plans" || !m.isBatchPlan() {
		t.Fatal("methods", ids, m.method)
	}
	// The way's badges wrap under its name; they are never squeezed.
	if b, err := os.ReadFile("../../index.html"); err != nil || LoadMigrationModes(b) != nil {
		t.Fatal("no ways to migrate", err)
	}
	widths := func(w float64) []float64 {
		card := m.methodCard("plans", true)
		nativeuitest.SVG(newSized(card, ui.Size{W: w, H: 300}), ui.Size{W: w, H: 300})
		var out []float64
		var walk func(ui.Widget)
		walk = func(x ui.Widget) {
			if p, ok := x.(*vmPillW); ok && (p.text == "Recommended" || p.text == "Runs from here, start to finish") {
				if p.Bounds.X+p.Bounds.W > w {
					t.Fatal(p.text, "runs past the card at", w)
				}
				out = append(out, p.Bounds.W)
			}
			for _, c := range x.Base().Children {
				walk(c)
			}
		}
		walk(card)
		return out
	}
	wide := widths(1200)
	for _, w := range []float64{420, 330, 260} {
		got := widths(w)
		if len(got) != 2 || len(wide) != 2 || got[0] < wide[0]-0.5 || got[1] < wide[1]-0.5 {
			t.Fatal("badges at", w, got, wide)
		}
	}
	m.checks()
	q.drain(func() bool { return m.srcHosts != nil && !m.srcHosts.busy })
	s := nwCheckText(m.checks())
	if !strings.Contains(s, "block:HV01 does not answer on file sharing (TCP port 445).|recheck") || !strings.Contains(s, "ok:This computer writes the copies to HV02 over file sharing (TCP 445).|") {
		t.Fatal(s)
	}
	if len(api.asked) != 1 || api.asked[0]["targetHost"] != "HV02" || api.asked[0]["vmIds"].([]any)[0] != "a" {
		t.Fatal("asked", api.asked)
	}
	api.mu.Lock()
	api.hosts = `{"ok":true,"hosts":[{"host":"HV01","error":""}]}`
	api.mu.Unlock()
	m.step = 4
	m.recheck()
	q.drain(func() bool { return !m.rechecking && m.srcHosts != nil && !m.srcHosts.busy })
	if s := nwCheckText(m.checks()); !strings.Contains(s, "ok:This computer reads the VMs' disks on HV01 over file sharing (TCP 445).|") {
		t.Fatal(s)
	}
	// Recheck read the other host again; a refusal is a warning, a host that
	// no longer answers stops Start (rule 504).
	posts := 0
	for _, p := range api.posted() {
		if p["_path"] == "/api/hvremote/connect" && p["host"] == m.hvr().Host && p["password"] == "" {
			posts++
		}
	}
	if posts != 1 || m.hostNotRead != "" {
		t.Fatal("host read again", posts, m.hostNotRead)
	}
	api.mu.Lock()
	api.refuse = "Another step is running."
	api.mu.Unlock()
	m.recheck()
	q.drain(func() bool { return !m.rechecking })
	if s := nwCheckText(m.reviewChecks()); !strings.Contains(s, "warn:HV02 was not read again, so its switches and free space are from its last read. Another step is running.|recheck") {
		t.Fatal(s)
	}
	api.mu.Lock()
	api.refuse, api.hv = "", strings.Replace(hv2hvNew, `"connected":true`, `"connected":true,"failed":true,"message":"HV02 does not answer."`, 1)
	api.mu.Unlock()
	m.recheck()
	q.drain(func() bool { return !m.rechecking })
	if m.reviewErr != "HV02 could not be read again. HV02 does not answer. Recheck before starting." || m.hostNotRead != "" {
		t.Fatal(m.reviewErr, m.hostNotRead)
	}
	m.reviewErr = ""
	// A given name follows the choices, a typed one stays; a confirmation
	// belongs to the step it was given on.
	m.name = ""
	m.fillName(func() string { return "First" })
	m.fillName(func() string { return "Second" })
	if m.name != "First" {
		t.Fatal(m.name)
	}
	delete(m.picks, "b")
	if m.fillName(func() string { return "Second" }); m.name != "Second" {
		t.Fatal(m.name)
	}
	m.name = "Typed"
	m.picks["b"] = true
	if m.fillName(func() string { return "Third" }); m.name != "Typed" {
		t.Fatal(m.name)
	}
	m.confirmed = true
	m.goStep(0)
	if m.confirmed {
		t.Fatal("the confirmation stayed")
	}
}

func TestSystemFoldersOfAHost(t *testing.T) {
	for p, want := range map[string]bool{`C:\Windows`: true, `c:\ProgramData\Microsoft`: true, `C:\Program Files (x86)\x`: true, `C:\Users\`: true,
		`C:\WindowsCopies`: false, `D:\Hyper-V`: false, `C:\ClusterStorage\Volume1`: false, ``: false} {
		if nwSystemFolder(p) != want {
			t.Error(p)
		}
	}
	if f := nwHostFolder(NwStorage{}, ""); f != `C:\Hyper-V\Migrations` {
		t.Error(f)
	}
}

func TestNewMigrationDCSpareAddress(t *testing.T) {
	api := &hv2hvAPI{}
	m := NewNewMigration(api)
	q := make(uiThread, 64)
	m.Post = q.post
	m.source = "dcs"
	m.o().DCKind = "replace"
	m.dc = &NwDCState{}
	if err := json.Unmarshal([]byte(`{"readKind":"replace","readOld":{"name":"DC01"},"readNew":{"name":"DC02"},"suggest":{"ipMode":"takeover"}}`), m.dc); err != nil {
		t.Fatal(err)
	}
	checks := func() string {
		var list []nwChk
		m.dcSwapChecks(func(s, x, fix string) { list = append(list, nwChk{S: s, T: x, Fix: fix}) })
		return nwCheckText(list)
	}
	if s := checks(); s != "block:Type a free IP address for the old server in How. It gives its own address to the new DC.|how\n" {
		t.Fatal(s)
	}
	for ip, want := range map[string]string{
		"192.0.2.20": "block:192.0.2.20 is in use: a device (files01) answers there.",
		"192.0.2.21": "warn:DNS has a record for 192.0.2.21 (old01), but nothing answers there now.",
		"192.0.2.22": "ok:The new DC takes over the old address, and the old server gets 192.0.2.22.",
	} {
		m.o().DCSpare = ip
		if s := checks(); !strings.HasPrefix(s, "block:Checking whether something answers on "+ip) {
			t.Fatal(s)
		}
		q.drain(func() bool { return !m.spare.busy })
		if s := checks(); !strings.HasPrefix(s, want) {
			t.Fatal(s)
		}
	}
	if len(api.spares) != 3 {
		t.Fatal("asked again", api.spares)
	}
	// The old server keeps its gateway, so the address has to be beside it.
	m.dc.Suggest = json.RawMessage(`{"ipMode":"takeover","oldNewGateway":"198.51.100.1","oldNewPrefix":24}`)
	if s := checks(); !strings.HasPrefix(s, "block:"+m.o().DCSpare+" is not in the subnet of the old server's gateway 198.51.100.1,") {
		t.Fatal(s)
	}
	m.dc.Suggest = json.RawMessage(`{"ipMode":"takeover","oldNewGateway":"192.0.2.1","oldNewPrefix":24}`)
	if s := checks(); !strings.HasPrefix(s, "ok:") && !strings.HasPrefix(s, "warn:DNS") && !strings.HasPrefix(s, "block:192.0.2.20 is in use") {
		t.Fatal(s)
	}
	m.o().DCIP = "repoint"
	if s := checks(); s != "" {
		t.Fatal(s)
	}
	m.o().DCIP = ""
	m.dc.Suggest = json.RawMessage(`{"ipMode":"takeover","oldDead":true}`)
	if m.dcSwaps() {
		t.Fatal("a dead DC gives no address")
	}
}

func TestPlanTestVMThatDidNotStart(t *testing.T) {
	var v PlanVMMore
	if err := json.Unmarshal([]byte(`{"id":"a","name":"APP01","state":"testing","seeded":true,"disks":["C:\\a.vhdx","D:\\b.vhdx"],"test":{"name":"APP01-Test","error":"Start-VM failed","notStarted":true}}`), &v); err != nil {
		t.Fatal(err)
	}
	if !v.testOff() || mpStateText(v.State, v.testOff(), false) != "Test VM did not start" {
		t.Fatal("state")
	}
	if short, next := planTrackWords(v, nil, time.Now()); short != "Test VM did not start" || !strings.Contains(next, "End test and test again") {
		t.Fatal(short, next)
	}
	v.Test.NotStarted = false
	if v.testOff() {
		t.Fatal("a running test VM")
	}
	var p PlanVM
	_ = json.Unmarshal([]byte(`{"state":"testing","test":{"notStarted":true}}`), &p)
	if !anyTestOff([]PlanVM{p}) {
		t.Fatal("plan")
	}
}

func TestSqlMoveLetUsersSaveAgain(t *testing.T) {
	was := ui.ConfirmStyle
	defer func() { ui.ConfirmStyle = was }()
	s, api, u, _ := newSqTest(t, `"plans":`+strings.Replace(sqPlanJSON, `"name":"Finance",`, `"name":"Finance","sourceHeld":"review",`, 1)+`,"read":`+sqReadJSON)
	p := s.state.plan("s1")
	s.planPick["s1"]["Finance"] = true
	s.lists["s1"].OnChecked()
	u.Layout()
	find := func(dbs []SqDB, label string) (b dpBtn) {
		for _, x := range s.dbActions(p, dbs, true, false) {
			if x.Label == label {
				return x
			}
		}
		return b
	}
	b, cut := find(p.Databases[:1], "Let users save again"), find(p.Databases[:1], "Cut over…")
	if b.OnClick == nil || b.Disabled || !cut.Disabled || cut.Tooltip != "The last cutover failed and the old database may be read-only. Let users save there again first." {
		t.Fatalf("%+v %+v", b, cut)
	}
	if b := find(p.Databases[:2], "Let users save again"); !b.Disabled || b.Tooltip != "Choose only databases whose cutover failed." {
		t.Fatalf("%+v", b)
	}
	if b := find(p.Databases[1:2], "Let users save again"); b.Label != "" {
		t.Fatal("offered for a database that is not held")
	}
	noteConfirmStyle("none")
	b.OnClick()
	u.Layout()
	if api.last("/api/sql/action") != nil || !strings.Contains(nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}), "Let users save on Finance again?") {
		t.Fatal("did not ask first")
	}
}

// A plan that waits for its old host is not shown in sync (rule 501), and a
// second migration of the day gets a name of its own.
func TestPlanThatWaitsForItsHost(t *testing.T) {
	v := PlanVMMore{Name: "APP01", State: "ready"}
	p := &PlanMore{Blocked: "Read HV01 in Discovery to let this plan copy."}
	if text, tone, title := PlanRowHint(v, p, nil, time.Now()); text != "Not copying" || tone != "warn" || title != p.Blocked {
		t.Fatal(text, tone, title)
	}
	if short, next := planTrackWords(v, p, time.Now()); short != "Not copying" || next != "Not copying now, and it can't cut over: "+p.Blocked {
		t.Fatal(short, next)
	}
	v.Seeded = true
	if st := planTrackStates(&v, p, nil); st[1] != trkWarn {
		t.Fatal(st)
	}
	if mpStateText("ready", false, true) != "Not copying" || mpStateText("ready", false, false) != "In sync" {
		t.Fatal("state text")
	}
	p.Paused = true
	if text, _, _ := PlanRowHint(v, p, nil, time.Now()); text != "Paused with the plan" {
		t.Fatal(text)
	}
	if n := freePlanName("Migration 2026-12-27", []string{"migration 2026-12-27", "Migration 2026-12-27 (2)"}); n != "Migration 2026-12-27 (3)" {
		t.Fatal(n)
	}
}

// A server moved again after a roll back has a record for each cutover: the
// newest counts. A bulk cutover's bar says started or set, not done (rule 502).
func TestNewestCutoverAndBulkEnd(t *testing.T) {
	a := &AfterCutover{}
	a.Rollback.Records = []RBRecord{
		{ID: "old", Name: "APP01", CutoverAt: "2026-12-20T10:00:00Z"},
		{ID: "new", Name: "app01", CutoverAt: "2026-12-26T10:00:00.5-05:00"},
	}
	if r := a.rbFor("APP01"); r == nil || r.ID != "new" {
		t.Fatal(r)
	}
	ok, timed, bad := JobsBulkResult{OK: true}, JobsBulkResult{OK: true, Scheduled: true}, JobsBulkResult{}
	name := actionName("cutover")
	for _, c := range []struct {
		action string
		res    []JobsBulkResult
		want   string
	}{
		{"cutover", []JobsBulkResult{ok, timed}, name + ": 2 of 2 started"},
		{"cutover", []JobsBulkResult{timed, bad}, "Cutover time: 1 of 2 set, 1 not"},
		{"cutover", []JobsBulkResult{bad, bad}, name + ": 0 of 2 started, 2 not"},
		{"pause", []JobsBulkResult{ok, ok}, actionName("pause") + ": 2 of 2 done"},
	} {
		if text, _, _ := bulkState(&JobsBulk{Action: c.action, Total: 2, Results: c.res}); text != c.want {
			t.Fatal(text, c.want)
		}
	}
}

// A switch the wizard chose is chosen again when the host no longer has it;
// one chosen by hand stays, and Review names it (rule 504).
func TestSwitchChosenAgain(t *testing.T) {
	m := NewNewMigration(&hv2hvAPI{})
	m.net, m.switchesGot = map[string]*nwNet{}, true
	m.switches = []NwSwitch{{Name: "Old LAN", Type: "External"}}
	n := nwNetwork{Name: "VM Network", VLAN: "20"}
	if e := m.mapOf(n); e.Sw != "Old LAN" || !e.Auto {
		t.Fatal(e)
	}
	m.net[n.Name].VLAN = "30"
	m.switches = []NwSwitch{{Name: "New LAN", Type: "External"}}
	if e := m.mapOf(n); e.Sw != "New LAN" || e.VLAN != "30" {
		t.Fatal(e)
	}
	m.net[n.Name].Auto = false
	m.switches = nil
	if e := m.mapOf(n); e.Sw != "New LAN" {
		t.Fatal(e)
	}
}

// End test shows that the test VM is being removed (rule 504).
func TestEndTestShowsItsWork(t *testing.T) {
	var v PlanVMMore
	if err := json.Unmarshal([]byte(`{"name":"APP01","state":"testing","test":{"name":"APP01-TEST","ending":true,"notStarted":true}}`), &v); err != nil {
		t.Fatal(err)
	}
	if short, next := planTrackWords(v, nil, time.Now()); short != "Removing the test VM" || !strings.HasPrefix(next, "Removing the test VM and its test disks.") || v.testOff() {
		t.Fatal(short, next)
	}
}
