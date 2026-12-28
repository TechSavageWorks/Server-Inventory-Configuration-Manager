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

// discAPI answers the Discovery reads with fictional data.
type discAPI struct {
	mu    sync.Mutex
	get   map[string]string
	posts []map[string]any
	reply map[string]string
	// replyFn, when set, answers a post by its body (the Directory's
	// browse and object reads).
	replyFn func(path string, body map[string]any) string
}

func (a *discAPI) Get(_ context.Context, path string, out any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s, ok := a.get[path]; ok {
		return json.Unmarshal([]byte(s), out)
	}
	base := path
	if i := strings.Index(base, "?"); i >= 0 {
		base = base[:i]
	}
	if s, ok := a.get[base]; ok {
		return json.Unmarshal([]byte(s), out)
	}
	return json.Unmarshal([]byte(`{}`), out)
}

func (a *discAPI) Post(_ context.Context, path string, body, out any) error {
	b, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["_path"] = path
	a.mu.Lock()
	a.posts = append(a.posts, m)
	r := a.reply[path]
	fn := a.replyFn
	a.mu.Unlock()
	if fn != nil {
		if s := fn(path, m); s != "" {
			r = s
		}
	}
	if r == "" {
		r = `{"ok":true}`
	}
	if out != nil {
		return json.Unmarshal([]byte(r), out)
	}
	return nil
}

func (a *discAPI) lastPost() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.posts) == 0 {
		return nil
	}
	return a.posts[len(a.posts)-1]
}

const haRecordsJSON = `{"serial":3,"records":[
 {"key":"vc1|host-21","kind":"host","platform":"vmware","server":"vcenter.example.com","serverType":"vCenter","datacenter":"Main","cluster":"Prod","name":"esx01.example.com","status":"removed","why":"vcenter.example.com no longer lists this host.","firstSeen":"2026-11-02T14:00:00Z","lastSeen":"2026-12-10T15:30:00Z","managementIp":"192.0.2.21/24","model":"PowerEdge R740","serial":"ABC1234","version":"ESXi 7.0.3","cpu":"2 x Xeon Gold 6230","memoryBytes":412316860416,"nics":4,"macs":["00:50:56:aa:bb:01"],"vlans":["10","20"],"vms":14,"buildable":true,"hostName":"esx01","nicsRead":true},
 {"key":"vc1|host-22","kind":"host","platform":"vmware","server":"vcenter.example.com","serverType":"vCenter","cluster":"Prod","name":"esx02.example.com","status":"present","lastSeen":"2026-12-21T13:00:00Z","managementIp":"192.0.2.22/24","model":"PowerEdge R740","nics":4,"buildable":true,"nicsRead":true,"also":[{"key":"esx02|host","name":"192.0.2.22","server":"192.0.2.22"}]},
 {"key":"hv|cl1","kind":"cluster","platform":"hyperv","server":"hv-cl1.example.com","name":"HV-CL1","status":"offline","lastSeen":"2026-12-19T09:00:00Z","members":["HV01","HV02"],"nicsRead":false}]}`

const haFullJSON = `{"record":{"name":"esx01.example.com","server":"vcenter.example.com","serverType":"vCenter","datacenter":"Main","cluster":"Prod","firstSeen":"2026-11-02T14:00:00Z","lastSeen":"2026-12-10T15:30:00Z","readBy":"admin@example.com",
 "host":{"details":{"defaultGateway":"192.0.2.1","dnsServers":["192.0.2.10","192.0.2.11"],"ntpServers":["time.example.com"],
  "physicalNics":[{"device":"vmnic0","mac":"00:50:56:aa:bb:01","speedMb":10000,"switch":"vSwitch0","driver":"ixgben"},{"device":"vmnic1","mac":"00:50:56:aa:bb:02","speedMb":0,"switch":"","driver":"ixgben"}],
  "vmkernel":[{"device":"vmk0","ip":"192.0.2.21","mask":"255.255.255.0","portgroup":"Management Network","vlan":10,"services":["management"]}],
  "switches":[{"name":"vSwitch0","kind":"standard","uplinks":["vmnic0"],"portgroups":["Management Network","VM Network"]}],
  "storageAdapters":[{"device":"vmhba64","kind":"iSCSI","identifier":"iqn.1998-01.com.vmware:esx01","sendTargets":["192.0.2.50:3260"]}]}},
 "datastores":[{"name":"datastore1","type":"VMFS","capacityBytes":1099511627776}]}}`

func newDiscAPI() *discAPI {
	return &discAPI{get: map[string]string{
		"/api/hostarchive":                   haRecordsJSON,
		"/api/hostarchive?key=vc1%7Chost-21": haFullJSON,
		"/api/remotediscovery":               `{"ok":true,"view":{"atOnce":2,"servers":[{"name":"APP01","source":"typed","state":"done","readAt":"2026-12-20T18:00:00Z","facts":{"domain":"example.com","os":"Windows Server 2019 Standard"}},{"name":"FS01","source":"ad","state":"problem","message":"WinRM is not answering."}]}}`,
		"/api/state":                         `{"computerName":"ADMIN01","status":"success","endedAtUnixMs":1797800000000}`,
		"/api/directory":                     `{"sources":[{"id":"d1","kind":"ad","name":"example.com","state":"done","lastRead":"2026-12-21T12:00:00Z"}]}`,
		"/api/directory?id=d1":               `{"result":{"ad":{"dcs":[{"name":"DC01","dns":"dc01.example.com","gc":true,"site":"Main","os":"Windows Server 2022","addresses":["192.0.2.10"]}],"exchangeServers":[{"name":"EX01","fqdn":"ex01.example.com","roles":"Mailbox","version":"15.2"}]}}}`,
	}, reply: map[string]string{"/api/hostarchive": haRecordsJSON}}
}

func TestDiscoveredSystems(t *testing.T) {
	api := newDiscAPI()
	h := NewHosts(api)
	q := make(uiThread, 64)
	h.Post = q.post
	h.Now = func() time.Time { return time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC) }
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), h)
	u.Resize(ui.Size{W: 1366, H: 768})
	go h.load()
	q.drain(func() bool { return len(h.records) > 0 && len(h.devs) > 0 })
	// Records, then Servers (This server, APP01, FS01), then DC01 and EX01.
	if c := h.tiles.Counts; c["all"] != 8 || c["hosts"] != 2 || c["servers"] != 3 || c["directory"] != 2 || c["removed"] != 1 || c["offline"] != 2 || c["present"] != 5 {
		t.Fatalf("counts %v", c)
	}
	order := h.list.Order()
	if len(order) != 11 || !ui.IsGroupRow(order[0]) || order[1] != "vc1|host-21" || !ui.IsGroupRow(order[4]) {
		t.Fatalf("order %q", order)
	}
	// The first removed record is picked, and its record read.
	q.drain(func() bool { return h.full["vc1|host-21"] != nil })
	u.Layout()
	if h.list.Selected != "vc1|host-21" || len(h.body.Children) < 4 {
		t.Fatalf("pane %q %d", h.list.Selected, len(h.body.Children))
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "discovery-discovered-systems")
	if got := menuFor(t, u, h.list, h.list.Selected, ""); !strings.HasPrefix(got, "esx01.example.com|Build a Hyper-V host from it|Delete record…|-|Show details") {
		t.Fatalf("menu %s", got)
	}
	renderDocks(t, u, h.pane, h.list, ui.Size{W: 1366, H: 768}, "discovery-discovered-systems")
	// At 1024x768 the columns scroll sideways, as the page's table does,
	// and every header keeps its sort arrow inside its own column.
	u.Resize(ui.Size{W: 1024, H: 768})
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1024, H: 768}, "discovery-discovered-systems-1024")
	if cols := h.list.ColumnRects(); cols[len(cols)-1].W < 48 || cols[len(cols)-1].Right() <= h.list.Bounds.Right() {
		t.Fatalf("columns at 1024 should keep their widths and scroll sideways: %v", cols[len(cols)-1])
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	u.Layout()

	h.search.SetValue("ab:02")
	h.render()
	if len(h.keys) != 0 {
		h.search.SetValue("ABC1234")
		h.render()
	}
	if h.search.SetValue("ABC1234"); true {
		h.render()
		if len(h.keys) != 1 || h.keys[0] != "vc1|host-21" {
			t.Fatalf("search %q", h.keys)
		}
	}
	h.search.SetValue("")
	h.tiles.OnPick("directory")
	if len(h.keys) != 2 || h.list.Selected != "dc:dc01.example.com" {
		t.Fatalf("directory %q %q", h.keys, h.list.Selected)
	}
	h.tiles.OnPick("all")

	h.doScan()
	q.drain(func() bool { return !h.scan.Disabled })
	if p := api.lastPost(); p["action"] != "scan" || !strings.HasPrefix(h.status.Text, "Looked again at ") {
		t.Fatalf("scan %v %q", p, h.status.Text)
	}
}
