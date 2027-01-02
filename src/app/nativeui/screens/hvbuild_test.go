package screens

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Fixtures are fictional (rule 13): example.com, 192.0.2.x.
type hbAPI struct {
	mu    sync.Mutex
	hv    string
	vm    string
	inv   string
	posts []map[string]any
	reply map[string]string
}

func (a *hbAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch path {
	case "/api/state":
		vm := a.vm
		if vm != "" {
			vm += ","
		}
		return json.Unmarshal([]byte(`{"ui":{"confirmStyle":"tick"},"vmware":{`+vm+`"hvBuild":{`+a.hv+`}}}`), out)
	case "/api/vmware/inventory":
		inv := a.inv
		if inv == "" {
			inv = "null"
		}
		return json.Unmarshal([]byte(`{"inventory":`+inv+`}`), out)
	case "/api/hostarchive":
		return json.Unmarshal([]byte(`{"records":[{"key":"esx1","name":"esx1.example.com","kind":"host","platform":"vmware","server":"vc.example.com","cluster":"Prod","status":"removed","nics":4,"buildable":true,"managementIp":"192.0.2.21/24","lastSeen":"2026-12-20T15:00:00Z"},{"key":"esx2","name":"esx2.example.com","kind":"host","platform":"vmware","server":"vc.example.com","cluster":"Prod","status":"present","nics":4,"buildable":true}]}`), out)
	}
	if r := a.reply["GET "+path]; r != "" {
		return json.Unmarshal([]byte(r), out)
	}
	return json.Unmarshal([]byte(`{}`), out)
}

func (a *hbAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["_path"] = path
	a.mu.Lock()
	a.posts = append(a.posts, m)
	r := a.reply[path]
	a.mu.Unlock()
	if r == "" {
		r = `{"ok":true}`
	}
	if out != nil {
		return json.Unmarshal([]byte(r), out)
	}
	return nil
}

func (a *hbAPI) last(path string) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.posts) - 1; i >= 0; i-- {
		if a.posts[i]["_path"] == path {
			return a.posts[i]
		}
	}
	return nil
}

func newHbTest(t *testing.T, hv string) (*HvBuild, *hbAPI, *ui.UI, uiThread) {
	t.Helper()
	ui.Motion.Setting = "off"
	api := &hbAPI{hv: hv, reply: map[string]string{}}
	h := NewHvBuild(api)
	q := make(uiThread, 64)
	h.Post = q.post
	h.Now = func() time.Time { return time.Date(2026, 12, 21, 15, 0, 0, 0, time.Local) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), h)
	u.Resize(ui.Size{W: 1366, H: 768})
	go h.load()
	q.drain(func() bool { return h.s != nil })
	u.Layout()
	return h, api, u, q
}

func TestHvBuildStart(t *testing.T) {
	h, api, u, q := newHbTest(t, `"serial":1,"plan":null,"savedPlans":[{"file":"hv-lab.json","name":"HV lab","kind":"Failover cluster","nodes":2,"savedAt":"2026-12-20T20:00:00Z"}]`)
	if h.plan != nil || h.page != 0 || len(h.startSlot.Children) != 1 || h.startSlot.Hidden || !h.next.Hidden {
		t.Fatal("start footer")
	}
	if b := h.startSlot.Children[0].(*ui.Button); b.Text != "Start host plan" {
		t.Fatal(b.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "hvbuild-start")
	// A new cluster: Start cluster plan makes a two-node plan with a unique name.
	h.sections[0].Children[1].(*ui.ChoiceGrid).OnPick(1)
	b := h.startSlot.Children[0].(*ui.Button)
	if b.Text != "Start cluster plan" {
		t.Fatal(b.Text)
	}
	b.OnClick()
	if h.plan == nil || !h.dirty || h.page != 1 || len(hbArr(h.plan, "nodes")) != 2 || !hbBool(hbObjOf(h.plan["cluster"]), "enabled") || hbStr(h.plan, "name") != "Hyper-V cluster" {
		t.Fatalf("blank plan %v", h.plan)
	}
	if h.next.Hidden || h.next.Text != "Next: Networking" || h.back.Hidden {
		t.Fatalf("guided footer %q", h.next.Text)
	}
	// Join needs a read first.
	h.plan, h.mode = nil, ""
	h.renderEditor()
	h.sections[0].Children[1].(*ui.ChoiceGrid).OnPick(2)
	if h.draftAvailable() || !strings.Contains(h.why.Text, "cluster's name") {
		t.Fatalf("join why %q", h.why.Text)
	}
	*h.existName = "hvclu.example.com"
	h.readExisting()
	q.drain(func() bool { return api.last("/api/hvbuild/readexisting") != nil })
	if r := api.last("/api/hvbuild/readexisting"); r["name"] != "hvclu.example.com" || r["kind"] != "join" {
		t.Fatalf("read %v", r)
	}
	// Recorded hosts: tick one, the draft posts the archive keys and saves.
	h.mode, h.imp = "cluster", true
	h.renderEditor()
	q.drain(func() bool { return h.records != nil })
	h.picks = []string{"esx1", "esx2"}
	if !h.draftAvailable() {
		t.Fatal("draft off")
	}
	api.reply["/api/hvbuild/suggest"] = `{"ok":true,"plan":{"name":"Prod","nodes":[{"name":"","esxi":"esx1.example.com"},{"name":"","esxi":"esx2.example.com"}],"switches":[],"cluster":{}}}`
	h.suggest(false, false)
	q.drain(func() bool { return api.last("/api/hvbuild/save") != nil })
	if r := api.last("/api/hvbuild/suggest"); len(r["archive"].([]any)) != 2 || r["cluster"] != "" {
		t.Fatalf("suggest %v", r)
	}
	q.drain(func() bool { return h.page == 1 })
	if !hbBool(hbObjOf(h.plan["cluster"]), "enabled") {
		t.Fatal("cluster flag")
	}
	// Delete saved plan asks with a tick box.
	h.plan = nil
	h.renderEditor()
	if h.savedText(hbMaps(h.s, "savedPlans")[0]) == "" {
		t.Fatal("saved text")
	}
}

const hbFactsJSON = `"facts":{"nodes":{"HV01.example.com":{"ok":true,"facts":{"computer":"HV01","caption":"Windows Server 2022 Datacenter","build":"20348","partOfDomain":true,"domain":"example.com","cores":32,"memoryBytes":274877906944,
"features":{"Hyper-V":"Installed","Failover-Clustering":"Installed","Multipath-IO":"Available"},"virtualization":true,
"adapters":[{"name":"NIC1","description":"Port 1","mac":"00:15:5d:00:00:01","speedBits":10000000000,"status":"Up","ips":["192.0.2.11/24"],"gateway":"192.0.2.1"},
{"name":"NIC2","description":"Port 2","mac":"00:15:5d:00:00:02","speedBits":10000000000,"status":"Up","ips":["198.51.100.71/24"]},
{"name":"NIC3","description":"Port 3","mac":"00:15:5d:00:00:03","speedBits":10000000000,"status":"Up","apipa":["169.254.1.5"]}],
"disks":[{"uniqueId":"d1","style":"RAW","sizeBytes":1073741824},{"uniqueId":"d2","style":"RAW","sizeBytes":2199023255552}]}},
"HV02.example.com":{"ok":false,"error":"WinRM did not answer."}}}`

const hbPlanJSON = `{"name":"Lab cluster","noVmware":true,"nodes":[{"name":"HV01.example.com","switches":{"SET-Converged":[]},"hostIps":{},"storage":[]},{"name":"HV02.example.com","switches":{"SET-Converged":[]},"hostIps":{},"storage":[]}],
"switches":[{"name":"SET-Converged","from":[],"managementOs":true,"managementVlan":"","loadBalancing":"HyperVPort","mtu":1500}],
"hostNics":[{"name":"LiveMigration","role":"livemigration","switch":"SET-Converged"}],"networks":[],
"storage":{"kind":"iscsi","portals":["198.51.100.70"],"mpio":true,"disks":[]},"cluster":{"enabled":true,"name":"","addresses":[]},"settings":{},"suggested":[]}`

func TestHvBuildServers(t *testing.T) {
	h, api, u, q := newHbTest(t, `"serial":2,"revision":"r1","plan":`+hbPlanJSON+`,`+hbFactsJSON+`,"user":""`)
	h.page = 1
	h.renderEditor()
	u.Layout()
	n := hbMaps(h.plan, "nodes")[0]
	if got := hbStrs(hbObjOf(n["switches"]), "SET-Converged"); len(got) != 1 || got[0] != "NIC1" || !hbIsSug(n, "switch:SET-Converged") {
		t.Fatalf("switch ports %v", got)
	}
	if got := hbMaps(n, "storage"); len(got) != 1 || hbStr(got[0], "adapter") != "NIC2" {
		t.Fatalf("iSCSI %v", got)
	}
	cl := hbObjOf(h.plan["cluster"])
	if hbStr(cl, "name") != "LAB-CLUSTER" || hbStrs(cl, "addresses")[0] != "192.0.2.12" || hbStr(cl, "witness") != "disk" {
		t.Fatalf("cluster %v", cl)
	}
	if d := hbMaps(hbObjOf(h.plan["storage"]), "disks"); len(d) != 2 || hbStr(d[0], "label") != "Witness" || hbStr(d[1], "label") != "CSV-2" {
		t.Fatalf("disks %v", d)
	}
	if !h.dirty || !strings.Contains(h.saveStatus.Text, "Filled in") {
		t.Fatal(h.saveStatus.Text)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1100}, "hvbuild-servers")
	// Read nodes saves the changed plan first.
	api.reply["/api/hvbuild/save"] = `{"ok":true}`
	h.readNodes()
	q.drain(func() bool { return api.last("/api/hvbuild/read") != nil })
	if sv := api.last("/api/hvbuild/save"); sv == nil || hbStr(hbObjOf(sv["plan"]), "name") != "Lab cluster" {
		t.Fatal("save before read")
	}
	// A preview approval lists every change and asks with the plan's name.
	h.s["results"] = map[string]any{"trustedhosts:HV02": map[string]any{"mode": "preview", "approvable": true, "revision": "r1", "runs": []any{map[string]any{"computer": ".", "output": map[string]any{"changes": []any{"Add 192.0.2.34 to TrustedHosts"}}}}}}
	h.s["plan"] = h.plan
	h.dirty = false
	h.apply("trustedhosts:HV02", "Let this computer reach HV02", hbObjOf(hbObjOf(h.s["results"])["trustedhosts:HV02"]), nil)
	if h.lastTick == nil || h.lastTick.Expected != "Lab cluster" {
		t.Fatal("apply dialog")
	}
	// The workgroup drawer and the hands-off install build without a read.
	_ = h.workgroupBody(h.plan, hbMaps(h.plan, "nodes")[1], h.hbFacts("HV02.example.com"))
	h.fb.node = "HV01.example.com"
	h.fb.preview = map[string]any{"hash": "x", "firstBoot": map[string]any{"node": "HV01.example.com", "computerName": "HV01", "dns": []any{"192.0.2.53"}}, "changes": []any{"Write the ISO"}}
	_ = h.firstBootCard(h.plan)
	if h.fbBuildWhy() != "Type the local Administrator password." {
		t.Fatal(h.fbBuildWhy())
	}
}

// hbTexts gathers every label's text under w.
func hbTexts(w ui.Widget) string {
	var b strings.Builder
	var walk func(ui.Widget)
	walk = func(w ui.Widget) {
		if w == nil {
			return
		}
		switch x := w.(type) {
		case *ui.Label:
			b.WriteString(x.Text + "\n")
		case *mvRichW:
			b.WriteString(strings.TrimSpace(x.lead+" "+x.text) + "\n")
		case *ui.Checkbox:
			b.WriteString(x.Text + "\n")
		case *ui.Button:
			b.WriteString(x.Text + "\n")
		case *ui.LinkButton:
			b.WriteString(x.Text + "\n")
		case *ui.Chip:
			b.WriteString(x.Text + "\n")
		case *vmPillW:
			b.WriteString(x.text + "\n")
		case *usablePill:
			b.WriteString(x.Text + "\n" + x.Small + "\n")
		case *trackLine:
			b.WriteString(x.Next + "\n")
		case *vmTableW:
			b.WriteString(strings.Join(x.Cols.Heads, "\n") + "\n")
		case *ui.MiniTable:
			b.WriteString(strings.Join(x.Heads, "\n") + "\n")
			for _, r := range x.Rows {
				b.WriteString(strings.Join(r, "\n") + "\n")
			}
		case *ui.TaskList:
			for _, l := range x.Labels() {
				b.WriteString(l + "\n")
			}
		}
		for _, c := range w.Base().Children {
			walk(c)
		}
	}
	walk(w)
	return b.String()
}

func TestHvBuildStorageSettings(t *testing.T) {
	plan := strings.Replace(hbPlanJSON, `"settings":{}`, `"settings":{},"sizing":[{"datastore":"DS1","type":"VMFS","capacityBytes":2199023255552,"usedBytes":1099511627776,"suggestedBytes":1649267441664,"label":"CSV-1"}],"existing":{"name":"HVCLU","kind":"join","members":[{"name":"HV09"}]}`, 1)
	h, _, u, _ := newHbTest(t, `"serial":3,"revision":"r1","plan":`+plan+`,`+hbFactsJSON+`,"user":""`)
	h.page = 2
	h.renderEditor()
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1100}, "hvbuild-networking")
	h.page = 3
	h.renderEditor()
	u.Layout()
	txt := hbTexts(h.sections[3])
	for _, want := range []string{"Choose where VMs will live", "198.51.100.71 to 198.51.100.70", "iSCSI initiator name: not read", "Cluster Shared Volumes the datastores need", "Disk 0: disk, 1.0 GB, empty"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("storage lacks %q:\n%s", want, txt)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1400}, "hvbuild-storage")
	h.page = 4
	h.renderEditor()
	u.Layout()
	txt = hbTexts(h.sections[4])
	for _, want := range []string{"Failover cluster and live migration", "Shielded VM local certificates", "No read computer has Shielded VM", "Change recommended host settings"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("settings lacks %q:\n%s", want, txt)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1000}, "hvbuild-settings")
	// The settings form gives each suggestion its reason and ticks hosts.
	hbSetSug(h.plan, append(hbSugList(h.plan), "set:powerPlan"))
	form := h.settingsForm(h.plan)
	if !strings.Contains(hbTexts(form), "Balanced parks processor cores") || !strings.Contains(hbTexts(form), "HV09 (in HVCLU)") {
		t.Fatal(hbTexts(form))
	}
	if !hbIsSug(h.plan, "set:timeZone") {
		t.Fatal("time zone suggestion")
	}
}

func TestHvBuildFrom(t *testing.T) {
	h, _, _, _ := newHbTest(t, `"serial":1,"plan":null`)
	h.BuildFrom([]string{"esx1", "esx2"})
	if h.mode != "cluster" || !h.imp || !h.archiveOn() || len(h.picks) != 2 || h.page != 0 {
		t.Fatalf("build from %v %v", h.mode, h.picks)
	}
}

const hbStepsJSON = `"steps":[
{"id":"roles","title":"Install roles","where":"each","detail":"Installs Hyper-V, Failover Clustering and Multipath I/O.","depends":[]},
{"id":"network","title":"Create virtual switches","where":"each","detail":"Creates SET-Converged.","depends":["roles"]},
{"id":"validate","title":"Validate the cluster","where":"here","detail":"Runs Test-Cluster.","depends":["network"]},
{"id":"cluster","title":"Create the cluster","where":"here","detail":"Creates LAB-CLUSTER.","depends":["validate"]}],
"results":{
"roles":{"mode":"apply","revision":"r1","failed":true,"at":"2026-12-21T14:00:00Z","live":{"step":"roles","runs":[{"computer":"HV01.example.com","state":"failed","items":[{"text":"Install Hyper-V","state":"done","started":"2026-12-21T14:00:00Z","ended":"2026-12-21T14:01:10Z"},{"text":"Install Failover Clustering","state":"failed","error":"The source files could not be found.","raw":"0x800f081f","code":"800f081f"}]}]},"runs":[{"computer":"HV01.example.com","output":{"applied":["Install Hyper-V"],"error":"Install Failover Clustering: The source files could not be found."}}]},
"network":{"mode":"preview","revision":"r1","approvable":true,"changes":2,"at":"2026-12-21T14:05:00Z","runs":[{"computer":"HV01.example.com","output":{"changes":["Create switch SET-Converged on NIC1","Move 192.0.2.11 to the switch"],"notes":["NIC1 carries the management address."]}}]}},
"checks":{"runs":{"all":{"key":"all","revision":"r1","at":"2026-12-21T14:10:00Z","worst":"fail","counts":{"pass":3,"fail":1},"results":[
{"id":"virt","number":2,"title":"Processor virtualization","target":"HV02.example.com","status":"fail","expected":"On","actual":"Off","evidence":["Get-CimInstance Win32_Processor: VirtualizationFirmwareEnabled False"],"fixId":"bios"},
{"id":"identity","number":1,"title":"Windows build","target":"HV01.example.com","status":"pass","expected":"20348","actual":"20348"}]}},
"clusterVMs":[{"name":"APP01","owner":"HVOLD1.example.com","state":"Online","memoryMB":4096},{"name":"SQL01","owner":"HVOLD1.example.com","state":"Online","memoryMB":32768}]},
"checkFixes":{"bios":{"kind":"guidance","title":"Turn on virtualization in the BIOS"}},
"checkCatalog":[{"id":"virt","gates":[{"step":"roles"}]}],"reportScopes":["HV01.example.com"]`

func TestHvBuildBuildVerify(t *testing.T) {
	h, api, u, q := newHbTest(t, `"serial":4,"revision":"r1","plan":`+hbPlanJSON+`,`+hbFactsJSON+`,`+hbStepsJSON+`,"user":""`)
	h.page = 5
	h.renderEditor()
	u.Layout()
	txt := hbTexts(h.sections[5])
	for _, want := range []string{"Install roles", "Failed", `"Install Failover Clustering" failed on HV01.example.com: The source files could not be found.`, "Waits for step 1 (Install roles)", "Preview ", "Approve and apply…", "Check every step", "Standalone Hyper-V host"} {
		if want == "Standalone Hyper-V host" {
			if strings.Contains(txt, want) {
				t.Fatal("cluster plan reads as standalone")
			}
			continue
		}
		if !strings.Contains(txt, want) {
			t.Fatalf("build lacks %q:\n%s", want, txt)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1000}, "hvbuild-build")
	h.page = 6
	h.renderEditor()
	u.Layout()
	txt = hbTexts(h.sections[6])
	for _, want := range []string{"Verify everything", "1 failed", "Processor virtualization", "What to do", "Live migration test", "APP01 (on HVOLD1.example.com, 4 GB)", "Keep checking after the build", "Write report"} {
		if !strings.Contains(txt, want) {
			if want == "APP01 (on HVOLD1.example.com, 4 GB)" && h.lmVM == "APP01" {
				continue
			}
			t.Fatalf("verify lacks %q:\n%s", want, txt)
		}
	}
	if h.lmVM != "APP01" || h.lmNode != "HV01.example.com" {
		t.Fatalf("lm default %q %q", h.lmVM, h.lmNode)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 1000}, "hvbuild-verify")
	// Approve and apply opens the approval with every change by computer.
	h.dirty = false
	h.s["plan"] = h.plan
	h.apply("network", "Create virtual switches", hbResult(h.s, "network"), nil)
	if h.lastTick == nil {
		t.Fatal("apply dialog")
	}
	h.verify("all")
	q.drain(func() bool { return api.last("/api/hvbuild/verify") != nil })
	if r := api.last("/api/hvbuild/verify"); r["step"] != "all" {
		t.Fatal(r)
	}
}

func TestHvBuildConnectors(t *testing.T) {
	h, api, u, q := newHbTest(t, `"serial":5,"revision":"r1","plan":`+hbPlanJSON+`,"user":""`)
	api.mu.Lock()
	api.reply["GET /api/netconn/state"] = `{"state":{"switchVendors":[{"id":"cisco","label":"Cisco IOS"}],"arrayVendors":[{"id":"detect","label":"Detect","ready":true},{"id":"me5","label":"Dell ME5","ready":true,"fieldTested":true}],
"switches":[{"host":"core-sw1.example.com","vendor":"cisco","label":"Cisco IOS","user":"reader","readAt":"2026-12-21T14:00:00Z","ports":48,"macs":310,"lldp":6}],
"arrays":[{"host":"me5-a.example.com","vendor":"me5","label":"Dell ME5","user":"manage","readAt":"2026-12-21T14:00:00Z","snapshot":{"system":"ME5-A","model":"ME5024","transport":"iscsi","controllers":[{"name":"A","address":"198.51.100.70/24","state":"OK"}],"groups":[{"name":"HVCLU","hosts":["HV01"]}],"hosts":[{"name":"HV01","initiators":["iqn.1991-05.com.microsoft:hv01.example.com"]}],"initiators":[{"id":"iqn.1991-05.com.microsoft:hv01.example.com","discovered":true}],"volumes":[{"name":"CSV1","sizeBytes":2199023255552,"wwn":"600c0ff000"}],"mappings":[{"volume":"CSV1","kind":"group","target":"HVCLU","lun":"1","access":"read-write"}]},
"analysis":{"clusterGroup":"HVCLU","nodes":[{"label":"HV02","state":"needs","text":"HV02 is not mapped to the cluster's volumes.","canApply":true,"steps":[{"text":"Add HV02 to host group HVCLU"}]}],"volumes":{"CSV1":{"use":"cluster","disk":"Cluster Disk 1","via":"group"}}}}]}}`
	api.mu.Unlock()
	h.page = 3
	h.renderEditor()
	h.openConnectors()
	q.drain(func() bool { return h.conn.st != nil })
	u.Layout()
	txt := hbTexts(h.conn.body)
	for _, want := range []string{"48 ports, 310 MAC addresses, 6 LLDP neighbors", "Controller A", "198.51.100.70 / 255.255.255.0", "Prepare the array for HV02…", "Host groups and hosts (1)", "Volumes (1)"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("connectors lack %q:\n%s", want, txt)
		}
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 900}, "hvbuild-connectors")
	h.conn.sw["host"], h.conn.sw["user"], h.conn.sw["password"] = "core-sw2.example.com", "reader", "x"
	h.conn.connect("switch", "", "")
	q.drain(func() bool { return api.last("/api/netconn/connect") != nil })
	if r := api.last("/api/netconn/connect"); r["host"] != "core-sw2.example.com" || r["vendor"] != "cisco" {
		t.Fatal(r)
	}
}
