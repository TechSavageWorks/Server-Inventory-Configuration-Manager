package screens

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// nwAPI answers New migration's reads with a fictional vCenter on a
// clustered Hyper-V host.
type nwAPI struct{ pfAPI }

const nwState = `{"computerName":"HV01","isAdministrator":true,"vmware":{"inventorySerial":4,"hyperVHere":true,"canPrepare":true,"server":"vcenter.example.com",
 "connections":[{"server":"vcenter.example.com","kind":"vsphere","serverType":"VirtualCenter","active":true,"signedIn":true,"vms":7}],
 "hostStorage":{"vhdPath":"C:\\ProgramData\\Microsoft\\Windows\\Virtual Hard Disks","vmPath":"C:\\ProgramData\\Microsoft\\Windows\\Hyper-V","clustered":true,
  "volumes":[{"path":"C:\\ClusterStorage\\Volume1","freeBytes":2199023255552,"csv":true},{"path":"C:\\","freeBytes":85899345920}]},
 "target":{"created":{"vm-7":{"platform":"hyperv","cutOver":true}}}}}`

const nwInventory = `{"inventory":{"server":"vcenter.example.com","serverType":"VirtualCenter",
 "networks":[{"name":"VM Network","vlan":"0"},{"name":"Servers","vlan":"20"}],
 "vms":[
 {"id":"vm-1","name":"APP01","host":"esx01.example.com","cluster":"Prod","folder":"Apps","usedBytes":64424509440,"powerState":"poweredOn","nics":[{"network":"Servers"}],"readiness":[{"target":"hyperv","status":"ready"}]},
 {"id":"vm-4","name":"WEB01","host":"esx01.example.com","cluster":"Prod","folder":"Web","usedBytes":42949672960,"powerState":"poweredOn","nics":[{"network":"VM Network"}],"readiness":[{"target":"hyperv","status":"ready"}]},
 {"id":"vm-5","name":"WEB02","host":"esx02.example.com","cluster":"Prod","folder":"Web","usedBytes":42949672960,"powerState":"poweredOff","nics":[{"network":"VM Network"}],"readiness":[{"target":"hyperv","status":"review","findings":[{"code":"old-tools","severity":"warning","message":"VMware Tools is out of date"}]}]},
 {"id":"vm-6","name":"SQL02","guestOs":"Microsoft Windows Server 2019 (64-bit)","guestHostName":"sql02.example.com","host":"esx02.example.com","cluster":"Prod","folder":"Data","usedBytes":214748364800,"powerState":"poweredOn","nics":[{"network":"Servers"}],"readiness":[{"target":"hyperv","status":"ready"}]},
 {"id":"vm-7","name":"DC01","host":"esx02.example.com","powerState":"poweredOn","readiness":[{"target":"hyperv","status":"ready"}]},
 {"id":"vm-8","name":"TEMPLATE-2019","template":true,"readiness":[{"target":"hyperv","status":"ready"}]},
 {"id":"vm-9","name":"OLD01","readiness":[{"target":"hyperv","status":"blocked","findings":[{"code":"ide","severity":"blocker","message":"Its disk controller is not supported"}]}]}]},
 "plan":{"networks":[{"source":"Servers","targetName":"LAN","targetVlan":"20"}],
  "vms":[{"id":"vm-4","wave":1},{"id":"vm-6","wave":2}],"waves":[{"wave":1,"title":"Web tier"},{"wave":2,"title":"Data"}]}}`

const nwPlanP2 = `{"id":"p2","name":"Head Office wave","server":"vcenter.example.com","settings":{"syncMinutes":60,"concurrency":2},"summary":{"total":3,"waiting":1,"copying":1,"ready":1,"scheduled":1},
 "vms":[{"id":"vm-4","name":"WEB01","wave":1,"state":"ready","seeded":true,"copyFolder":"C:\\ClusterStorage\\Volume1\\Migrations\\WEB01"},
  {"id":"vm-5","name":"WEB02","wave":1,"state":"copying","live":{"phase":"copy","percent":42,"bytesPerSecond":52428800,"secondsLeft":900}},
  {"id":"vm-6","name":"SQL02","wave":2,"state":"waiting","cutoverAt":"2099-01-02T23:00:00Z"}]}`

// nwDrafts is a migration the page saved for later at When.
const nwDrafts = `{"drafts":[{"id":"d1","name":"Web tier","step":3,"source":"vms","summary":"2 VMs · Migration plans","saved":"2026-12-21T14:00:00Z",
 "state":{"source":"vms","picks":{"vm-4":true,"vm-5":true},"methods":{},"rdm":{},"rdmAgent":[],"vddkFolder":"","filter":"","target":"here",
  "copyRoot":"C:\\ClusterStorage\\Volume1\\Web","vmFolder":"C:\\ClusterStorage\\Volume1\\WebVMs","cluster":true,"node":"",
  "net":{"VM Network":{"sw":"LAN","vlan":""}},"method":"plans","opts":{"syncMinutes":30,"concurrency":3,"keepMac":true,"startVms":true,"fixUp":true,"bizMbps":"0","offMbps":"0","bizStart":8,"bizEnd":18},
  "startMode":"now","startAt":"","waveMode":"one","waves":{},"cut":{"1":{"mode":"at","at":"2099-01-02T18:00"}},"name":"Web tier","srcKey":"vsphere:vcenter.example.com"}}]}`

func TestNewMigrationDrafts(t *testing.T) {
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
	q.drain(func() bool { return m.stRead && m.plans != nil && m.drafts != nil })
	m.source = "vms"
	m.render()
	q.drain(func() bool { return m.inv != nil })
	m.source = ""
	m.render()
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-drafts")
	m.draftApply(m.drafts[0])
	if m.step != 3 || m.copyRoot != `C:\ClusterStorage\Volume1\Web` || m.opts.SyncMinutes != 30 || !m.picks["vm-5"] || m.picks["vm-6"] {
		t.Fatal("apply", m.step, m.copyRoot, m.opts.SyncMinutes, m.picks, m.foot.Why.Text)
	}
	if r := m.summaryRows(); r[4] != [3]string{"Cutover actions", "None", "2"} {
		t.Fatal("review of a continued setup", r)
	}
	if c := m.cut[1]; c == nil || c.At != "2099-01-02 6:00 PM" || !strings.HasPrefix(m.draftNote, `Continued "Web tier" at When.`) {
		t.Fatal("cut", m.cut[1], m.draftNote)
	}
	if m.saveDraft.Hidden {
		t.Fatal("save hidden")
	}
	m.draftSaveNamed()
	q.drain(func() bool { return !m.draftBusy })
	var saved map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/wizard-drafts" && p["action"] == "save" {
			saved = p["draft"].(map[string]any)
		}
	}
	st := saved["state"].(map[string]any)
	if saved["id"] != "d1" || saved["name"] != "Web tier" || st["cut"].(map[string]any)["1"].(map[string]any)["at"] != "2099-01-02T18:00" || st["opts"].(map[string]any)["syncMinutes"] != 30.0 {
		t.Fatal("saved", saved)
	}
	if _, bad := st["confirm"]; bad {
		t.Fatal("confirmation kept")
	}
	// Started, it leaves "Saved migrations to finish" at once, also when the
	// wizard shows its first step before the answer is there.
	m.draftID = "d1"
	m.draftDone()
	m.reset()
	m.rerender()
	u.Resize(ui.Size{W: 1366, H: 768})
	if svg := nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}); strings.Contains(svg, "Saved migrations to finish") || strings.Contains(svg, "Web tier") {
		t.Fatal("a started migration can be started again from the list")
	}
}

func (a *nwAPI) created() bool {
	for _, p := range a.posted() {
		if p["_path"] == "/api/plans" && p["action"] == "create" {
			return true
		}
	}
	return false
}

func (a *nwAPI) Get(ctx context.Context, path string, out any) error {
	if (path == "/api/plans" || path == "/api/plans?switches=1") && a.created() {
		var v map[string]any
		_ = json.Unmarshal([]byte(pfPlans), &v)
		var p2 any
		_ = json.Unmarshal([]byte(nwPlanP2), &p2)
		v["plans"] = append(v["plans"].([]any), p2)
		b, _ := json.Marshal(v)
		return json.Unmarshal(b, out)
	}
	switch path {
	case "/api/wizard-drafts":
		return json.Unmarshal([]byte(nwDrafts), out)
	case "/api/state":
		return json.Unmarshal([]byte(nwState), out)
	case "/api/vmware/inventory":
		return json.Unmarshal([]byte(nwInventory), out)
	case "/api/vmware/sources":
		return json.Unmarshal([]byte(`{"sources":[]}`), out)
	case "/api/profiles":
		return json.Unmarshal([]byte(`{"profiles":[]}`), out)
	}
	return a.pfAPI.Get(ctx, path, out)
}

const nwDry = `{"dryRun":{"seedSeconds":14400,"seedBytes":300647710720,"concurrency":2,"syncBytesPerDay":16106127360,"syncMbps":1.5,"longestCutover":720,
 "copyNeed":315680096256,"copyFree":2199023255552,"copyOk":true,"rate":41943040,"rateMeasured":false,"warnings":["SQL02 changes about 12 GB a day: keep its sync interval short."],
 "cutoverEstimate":{"totalSeconds":720,"minSeconds":540,"maxSeconds":960,"confidence":"low","phases":[
  {"id":"final_copy_source","title":"Final copy from the source","source":"baseline","seconds":240,"basis":"About 2 GB changed since the last sync"},
  {"id":"turn_off_source","title":"Turn off the source","source":"baseline","seconds":60},
  {"id":"final_copy_destination","title":"Last changes onto the new disks","source":"derived","seconds":180},
  {"id":"start_destination","title":"Start and check the new VM","source":"baseline","seconds":240,"substeps":[{"id":"restart","title":"Restart","seconds":90},{"id":"app_check","title":"Role checks","seconds":150}]}]},
 "vms":[{"name":"WEB01","usedBytes":42949672960,"seedSeconds":1024,"changePerDay":2147483648,"syncSeconds":60,"cutoverSeconds":300},
  {"name":"SQL02","usedBytes":214748364800,"seedSeconds":5120,"changePerDay":12884901888,"syncSeconds":330,"cutoverSeconds":720}],
 "datastores":[{"name":"datastore1","free":1099511627776,"growth":53687091200,"reserve":107374182400,"ok":true}],
 "assumptions":["40 MB/s per copy until a copy measures the real speed."]}}`

func (a *nwAPI) Post(ctx context.Context, path string, body, out any) error {
	if path == "/api/plans/dryrun" {
		a.fakeAPI.Post(ctx, path, body, nil)
		return json.Unmarshal([]byte(nwDry), out)
	}
	return a.pfAPI.Post(ctx, path, body, out)
}

func TestNewMigrationWhatWhere(t *testing.T) {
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
	if m.next.Disabled != true || m.foot.Why.Text != "Choose what you are moving." {
		t.Fatal("nav", m.foot.Why.Text)
	}
	// The facts about this computer open the tool each names.
	var facts []string
	m.OpenFact = func(id string, _ bool) { facts = append(facts, id) }
	m.st.VMware.Receiver.Running = true
	labels := ""
	for _, w := range m.hereFacts().(*ui.Box).Children {
		g := w.(*gdFact)
		labels += g.Label + "; "
		g.Event(&u.Ctx, &ui.Event{Kind: ui.KeyDown, Key: ui.KeyEnter})
	}
	if strings.Join(facts, " ") != "server admin movevms environment diskcopy" || !strings.HasSuffix(labels, "Receiving: Yes, port 44380; ") {
		t.Fatal(facts, labels)
	}
	m.st.VMware.Receiver.Running = false
	m.ctx = &u.Ctx
	m.openAbout()
	if len(u.Overlays()) == 0 {
		t.Fatal("About did not open")
	}
	u.CloseOverlay(u.Overlays()[0])
	// Choose Virtual machines: the VMs of the open read.
	m.source = "vms"
	m.render()
	q.drain(func() bool { return m.inv != nil && m.vmList != nil })
	if m.vmList == nil {
		t.Fatal("no list")
	}
	keys := m.vmList.Rows()
	if strings.Join(keys, ",") != "vm-4,vm-5,vm-6" {
		t.Fatal(keys)
	}
	if m.foot.Why.Text != "Tick the VMs to move." {
		t.Fatal(m.foot.Why.Text)
	}
	m.pickBy("folder\x00Web")
	if !m.picks["vm-4"] || !m.picks["vm-5"] || m.picks["vm-1"] {
		t.Fatal(m.picks)
	}
	m.picks["vm-6"] = true
	m.vmList.OnChecked()
	if !strings.HasPrefix(m.count.Text, "3 VMs ticked, about 280 GB to copy.") {
		t.Fatal(m.count.Text)
	}
	if m.next.Disabled {
		t.Fatal("next off", m.foot.Why.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-what")
	m.onNext()
	if m.step != 1 || m.foot.Why.Text != "Choose where the VMs are going." || m.stepper.Steps[0].Sum != "3 VMs: WEB01, WEB02, SQL02" {
		t.Fatal("where", m.foot.Why.Text, m.stepper.Steps[0].Sum)
	}
	m.target = "here"
	m.render()
	q.drain(func() bool { return len(m.switches) > 0 })
	if m.copyRoot != `C:\ClusterStorage\Volume1\Migrations` || m.vmFolder != `C:\ClusterStorage\Volume1\VMs` || !m.cluster {
		t.Fatal("defaults", m.copyRoot, m.vmFolder)
	}
	nets := m.networks()
	if len(nets) != 2 || m.mapOf(nets[0]).Sw != "LAN" || m.mapOf(nets[0]).VLAN != "20" || m.mapOf(nets[1]).Sw != "LAN" {
		t.Fatal("map", nets, m.mapOf(nets[0]), m.mapOf(nets[1]))
	}
	m.net["VM Network"] = nil
	delete(m.net, "VM Network")
	m.switches = append(m.switches, NwSwitch{Name: "DMZ", Type: "External"})
	m.render()
	if m.foot.Why.Text != "Choose a switch for VM Network." {
		t.Fatal(m.foot.Why.Text)
	}
	m.net["VM Network"] = &nwNet{Set: true, Sw: "LAN"}
	m.render()
	if m.next.Disabled {
		t.Fatal(m.foot.Why.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-where")
	p := m.profileNow()
	if p.CopyRoot != `C:\ClusterStorage\Volume1\Migrations` || len(p.NetworkMap) != 2 || !p.Options.Cluster {
		t.Fatal(p)
	}

	// How: the ways that fit, Migration plans first, and its options.
	if b, err := os.ReadFile("../../index.html"); err == nil {
		_ = LoadMigrationModes(b)
	}
	m.onNext()
	if m.step != 2 || m.method != "plans" || m.foot.Why.Text != "" {
		t.Fatal("how", m.step, m.method, m.foot.Why.Text)
	}
	if ow := m.otherWays(); len(ow) == 0 {
		t.Fatal("no other ways")
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-how")
	m.scroll.Offset = 1000
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-how-options")
	if m.stepper.Steps[1].Sum != "This Hyper-V host" {
		t.Fatal(m.stepper.Steps[1].Sum)
	}

	// When: the plan's waves, a timed cutover checked against now.
	m.onNext()
	if m.step != 3 || m.waveMode != "plan" || len(m.waveList()) != 2 || m.waveOf("vm-5") != 1 || m.waveOf("vm-6") != 2 {
		t.Fatal("when", m.step, m.waveMode, m.waveList())
	}
	if m.waveTitle(1) != "Wave 1: Web tier" {
		t.Fatal(m.waveTitle(1))
	}
	m.cut[2] = &nwCut{Mode: "at", At: "2020-01-01 6:00 PM"}
	m.render()
	if m.foot.Why.Text != "The cutover time of wave 2 must be at least five minutes from now." {
		t.Fatal(m.foot.Why.Text)
	}
	m.cut[2].At = m.Now().Add(48 * time.Hour).Format("2006-01-02 3:04 PM")
	m.render()
	if m.next.Disabled {
		t.Fatal(m.foot.Why.Text)
	}
	m.scroll.Offset = 0
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-when")
	if !strings.HasPrefix(m.stepper.Steps[2].Sum, "Migration plans") {
		t.Fatal(m.stepper.Steps[2].Sum)
	}

	// Review: every check passes; the name and the tick box start it.
	m.onNext()
	if m.step != 4 || !strings.HasPrefix(m.name, "Migration ") {
		t.Fatal("review", m.step, m.name)
	}
	checks := m.reviewChecks()
	for _, c := range checks {
		if c.S == "block" {
			t.Fatal("block", c.T)
		}
	}
	if got := reviewCounts(checks); !strings.HasPrefix(got, "Nothing to fix, 0 notes") {
		t.Fatal(got)
	}
	// The VMs' own files on another drive than the disks (rule 653).
	folder := m.vmFolder
	m.vmFolder = `C:\VMs`
	if c := m.freeFor(m.vmFolder); c == nil {
		t.Fatal("no C:")
	} else {
		full := c.FreeBytes
		for free, want := range map[float64]string{0: "block:Not enough space for the VM configuration: ", 3 << 30: "warn:Little space for the VM configuration: "} {
			c.FreeBytes = free
			if got := nwCheckText(m.reviewChecks()); !strings.Contains(got, want) || !strings.Contains(got, `keep their settings and memory there, in C:\VMs. That can take up to `) {
				t.Error(free, got)
			}
		}
		c.FreeBytes = full
		if got := nwCheckText(m.reviewChecks()); strings.Contains(got, "for the VM configuration: ") {
			t.Error(got)
		}
	}
	// A drive that is no place for the copies is checked too, and so is the
	// system drive; the default folder and its drive are one space (rule 658).
	hs := &m.st.VMware.HostStorage
	hs.Drives, hs.SystemDrive, m.vmFolder = []NwVolume{{Path: `E:\`, FreeBytes: 1 << 20}, {Path: `S:\`, FreeBytes: 1 << 20}}, "S:", `E:\VMs`
	if got := nwCheckText(m.reviewChecks()); !strings.Contains(got, `block:Not enough space for the VM configuration: E:\ has `) || !strings.Contains(got, "block:Not enough space on the system drive of ") {
		t.Error(got)
	}
	if !sameVol(&NwVolume{Path: `C:\Hyper-V`}, &NwVolume{Path: `c:\`}) || sameVol(&NwVolume{Path: `C:\ClusterStorage\Volume1`, CSV: true}, &NwVolume{Path: `C:\`}) {
		t.Error("sameVol")
	}
	for say, label := range map[string]string{"Not enough space for the VM configuration: x": "Choose the folder in Where", "Connect to the host (in Where).": "Connect in Where", "Not enough space on the system drive of x": "Open Where", "Choose a switch for x": "Choose the switch in Where"} {
		if b, _ := m.fixFor(nwChk{T: say, Fix: "where"}).(*ui.Button); b == nil || b.Label != label {
			t.Error(say, b)
		}
	}
	hs.Drives, hs.SystemDrive = nil, ""
	m.vmFolder = folder
	if m.foot.Why.Text != `Tick "I understand" to start `+m.name+"." || m.next.Text != "Start" {
		t.Fatal(m.foot.Why.Text, m.next.Text)
	}
	rows := m.summaryRows()
	if rows[0][1] != "3 VMs from vcenter.example.com: WEB01, WEB02, SQL02 (about 280 GB)" || !strings.Contains(rows[5][1], "Wave 2 (1): cut over at ") {
		t.Fatal(rows)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-review")

	// Dry run: the estimate's tiles and the cutover breakdown.
	run := DryRunPanel(api, m.post, m.Ctx, &m.dry, DryOpts{Body: m.dryBody}, m.rerender)
	run.(*ui.Box).Children[0].(*ui.Box).Children[0].(*ui.Button).OnClick()
	q.drain(func() bool { return m.dry.Result != nil })
	if m.dry.Result.CutoverEstimate == nil || len(m.dry.Result.VMs) != 2 {
		t.Fatal("dry run", m.dry)
	}
	m.st.VMware.PrepareBatch = []PrepareItem{{ID: "vm-6", VM: "SQL02", State: "running", Percent: 42, Step: "Removing the snapshots.", Task: "Delete snapshots", StartedAt: m.Now().Add(-90 * time.Second).UTC().Format(time.RFC3339)}}
	m.st.VMware.Running, m.st.VMware.Action = true, "prepare"
	m.rerender()
	m.scroll.Offset = 560
	u.Resize(ui.Size{W: 1366, H: 900})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "newmig-review-dryrun")
	m.st.VMware.PrepareBatch, m.st.VMware.Running = nil, false
	m.scroll.Offset = 0

	// The optional DC and SQL Server checks open in a right-side drawer.
	if vms := m.pfVMs(); len(vms) != 1 || vms[0].Computer != "sql02.example.com" || PfLikely(vms[0]) != "SQL Server" {
		t.Fatal("pf", vms)
	}
	m.openPreflight()
	if m.pf == nil || len(m.pf.rows) != 1 || m.pf.run.Disabled || m.pf.run.Text != "Run the checks on 1 server" {
		t.Fatal("pf panel", m.pf.status.Text)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-preflight")
	m.pf.runChecks()
	q.drain(func() bool {
		for _, p := range api.posted() {
			if p["_path"] == "/api/vmware/preflight/run" {
				it := p["items"].([]any)[0].(map[string]any)
				return it["computer"] == "sql02.example.com" && it["via"] == "winrm"
			}
		}
		return false
	})
	m.pfClose()
	q.drain(func() bool { return m.pf == nil })

	// A VMware snapshot blocks Start; Remove snapshots asks with a tick box.
	for i := range m.inv.Inventory.VMs {
		if m.inv.Inventory.VMs[i].ID == "vm-6" {
			m.inv.Inventory.VMs[i].Snapshots = []json.RawMessage{json.RawMessage(`{}`)}
		}
	}
	m.render()
	if !strings.HasPrefix(m.foot.Why.Text, "1 VM has VMware snapshots") || len(m.safeFixes(m.reviewChecks())) != 1 {
		t.Fatal(m.foot.Why.Text)
	}
	m.fixAll()
	if m.lastConfirm == nil || !m.lastConfirm.run.Disabled {
		t.Fatal("no confirmation")
	}
	m.lastConfirm.tick.Checked = true
	m.lastConfirm.run.OnClick()
	q.drain(func() bool {
		for _, p := range api.posted() {
			if p["_path"] == "/api/vmware/prepare" {
				return true
			}
		}
		return false
	})
	for i := range m.inv.Inventory.VMs {
		m.inv.Inventory.VMs[i].Snapshots = nil
	}
	m.st.VMware.Running = false
	m.render()

	m.name = "Head Office wave"
	m.confirmed, m.confirmedFor = true, "Head Office wave"
	m.render()
	if m.foot.Why.Text != "" || m.next.Disabled {
		t.Fatal(m.foot.Why.Text)
	}
	m.onNext()
	q.drain(func() bool { return m.step == 5 })
	var create, cut map[string]any
	for _, p := range api.posted() {
		if p["_path"] == "/api/plans" && p["action"] == "create" {
			create = p
		}
		if p["_path"] == "/api/plans" && p["action"] == "cutover" {
			cut = p
		}
	}
	if create == nil || create["name"] != "Head Office wave" || len(create["vmIds"].([]any)) != 3 {
		t.Fatal("create", create)
	}
	st := create["settings"].(map[string]any)
	if st["cluster"] != true || st["copyRoot"] != `C:\ClusterStorage\Volume1\Migrations` || st["keepMac"] != true || st["newIdentity"] != true {
		t.Fatal("settings", st)
	}
	if cut == nil || cut["id"] != "p2" || cut["confirm"] != "Head Office wave" || len(cut["vmIds"].([]any)) != 1 {
		t.Fatal("cutover", cut)
	}
	if m.planID != "p2" || m.next.Text != "New migration" {
		t.Fatal(m.planID, m.next.Text)
	}

	// Status: the plan's tiles and waves; a wave picked and cut over now.
	q.drain(func() bool { return m.statusPlan() != nil && m.cutOpen != nil })
	if m.statusMsg.Text != "Select the VMs to cut over." || !m.cutOpen.Disabled {
		t.Fatal("status", m.statusMsg.Text)
	}
	m.scroll.Offset = 0
	u.Resize(ui.Size{W: 1366, H: 768})
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "newmig-status")
	m.rowsChosen["vm-5"] = true
	m.renderStatusNav()
	if m.statusMsg.Text != "WEB02: its first copy has not finished." {
		t.Fatal(m.statusMsg.Text)
	}
	delete(m.rowsChosen, "vm-5")
	m.rowsChosen["vm-4"] = true
	m.renderStatusNav()
	if m.cutOpen.Disabled {
		t.Fatal(m.statusMsg.Text)
	}
	if got := cutPausedNow(&Plan{}, []PlanVM{{Name: "APP01", Paused: true}, {Name: "APP02"}}); len(got) != 1 || got[0] != "Paused: APP01. Cut over now resumes it by itself." {
		t.Error(got)
	}
	if got := cutPausedNow(&Plan{Paused: true}, []PlanVM{{Name: "APP01"}, {Name: "APP02"}}); len(got) != 1 || got[0] != "Paused: APP01, APP02. Cut over now resumes them by itself." {
		t.Error(got)
	}
	m.openCut()
	m.lastConfirm.tick.Checked = true
	m.lastConfirm.run.OnClick()
	q.drain(func() bool {
		for _, p := range api.posted() {
			if p["action"] == "cutover" && p["at"] == "now" {
				return len(p["vmIds"].([]any)) == 1 && p["confirm"] == "Head Office wave"
			}
		}
		return false
	})
	m.startAnother()
	if m.step != 0 || m.target != "here" || m.method != "plans" || len(m.picks) != 0 {
		t.Fatal("another", m.step, m.target, m.method)
	}
}
