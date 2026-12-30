package screens

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Hosts is Discovery > Discovered systems (#tabHostArchive, ha*): the host
// archive's records (host_archive.go, rule 125), the servers Servers lists
// and the domain controllers and Exchange servers of every Directory and
// Exchange read, grouped by kind, with the seven count tiles, the search,
// Look through discovery folders again, the list and the pinned details
// pane (rule 137) with Build a Hyper-V host from it and Delete record….

// HaRecord is one /api/hostarchive summary (hostArchiveSummary).
type HaRecord struct {
	Key          string    `json:"key"`
	Kind         string    `json:"kind"`
	Platform     string    `json:"platform"`
	Server       string    `json:"server"`
	ServerType   string    `json:"serverType"`
	Datacenter   string    `json:"datacenter"`
	Cluster      string    `json:"cluster"`
	Name         string    `json:"name"`
	Status       string    `json:"status"`
	Why          string    `json:"why"`
	FirstSeen    string    `json:"firstSeen"`
	LastSeen     string    `json:"lastSeen"`
	ManagementIP string    `json:"managementIp"`
	Model        string    `json:"model"`
	Serial       string    `json:"serial"`
	Version      string    `json:"version"`
	CPU          string    `json:"cpu"`
	MemoryBytes  int64     `json:"memoryBytes"`
	NICs         int       `json:"nics"`
	MACs         []string  `json:"macs"`
	VLANs        []string  `json:"vlans"`
	VMs          int       `json:"vms"`
	Members      []string  `json:"members"`
	Buildable    bool      `json:"buildable"`
	HostName     string    `json:"hostName"`
	NICsRead     *bool     `json:"nicsRead"`
	Also         []HaAlias `json:"also"`
}

// HaAlias is another record of the same machine or cluster.
type HaAlias struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Server string `json:"server"`
}

// HaFull is one /api/hostarchive?key= record.
type HaFull struct {
	Name       string   `json:"name"`
	Server     string   `json:"server"`
	ServerType string   `json:"serverType"`
	Datacenter string   `json:"datacenter"`
	Cluster    string   `json:"cluster"`
	FirstSeen  string   `json:"firstSeen"`
	LastSeen   string   `json:"lastSeen"`
	ReadBy     string   `json:"readBy"`
	Members    []string `json:"members"`
	Host       *struct {
		Datacenter string `json:"datacenter"`
		Cluster    string `json:"cluster"`
		Details    struct {
			DefaultGateway string   `json:"defaultGateway"`
			DNSServers     []string `json:"dnsServers"`
			NTPServers     []string `json:"ntpServers"`
			PhysicalNICs   []struct {
				Device  string `json:"device"`
				MAC     string `json:"mac"`
				SpeedMb int    `json:"speedMb"`
				Switch  string `json:"switch"`
				Driver  string `json:"driver"`
			} `json:"physicalNics"`
			VMkernel []struct {
				Device    string   `json:"device"`
				DHCP      bool     `json:"dhcp"`
				IP        string   `json:"ip"`
				Mask      string   `json:"mask"`
				Portgroup string   `json:"portgroup"`
				VLAN      any      `json:"vlan"`
				Services  []string `json:"services"`
			} `json:"vmkernel"`
			Switches []struct {
				Name       string   `json:"name"`
				Kind       string   `json:"kind"`
				Uplinks    []string `json:"uplinks"`
				Portgroups []string `json:"portgroups"`
			} `json:"switches"`
			StorageAdapters []struct {
				Device        string   `json:"device"`
				Kind          string   `json:"kind"`
				Identifier    string   `json:"identifier"`
				SendTargets   []string `json:"sendTargets"`
				StaticTargets []string `json:"staticTargets"`
			} `json:"storageAdapters"`
		} `json:"details"`
	} `json:"host"`
	Datastores []struct {
		Name          string `json:"name"`
		Type          string `json:"type"`
		CapacityBytes int64  `json:"capacityBytes"`
	} `json:"datastores"`
}

// haDevice is one row: a record (Rec) or a server, domain controller or
// Exchange server (haDevices).
type haDevice struct {
	Key, Group, Name, KindText, Status   string
	Server, Cluster, Model, IP, LastSeen string
	Chip                                 *ui.Chip
	OpenText, OpenTool                   string
	RdKey                                string
	Rec                                  *HaRecord
}

var haStatusText = map[string]string{"present": "Still listed", "offline": "Not answering", "removed": "Removed"}
var haStatusTone = map[string]ui.ChipTone{"present": ui.ChipGood, "offline": ui.ChipWarning, "removed": ui.ChipDanger}
var haGroups = [][2]string{{"hosts", "Hosts and clusters"}, {"servers", "Servers"}, {"directory", "Domain and Exchange servers"}}

// HaTiles is #haTiles.
var HaTiles = [][3]string{{"all", "Discovered", ""}, {"hosts", "Hosts", ""}, {"servers", "Servers", ""}, {"directory", "Domain and Exchange", ""}, {"removed", "Removed", "danger"}, {"offline", "Not answering", "warning"}, {"present", "Still listed", "good"}}

func haChip(status, why string) *ui.Chip {
	t := haStatusText[status]
	if t == "" {
		t = status
	}
	c := ui.NewChip(t, haStatusTone[status])
	c.Tooltip = why
	return c
}

func haKindText(r *HaRecord) string {
	p, k := "ESXi ", "host"
	if r.Platform == "hyperv" {
		p = "Hyper-V "
	}
	if r.Kind == "cluster" {
		k = "cluster"
	}
	return p + k
}

func haAlsoText(r *HaRecord) string {
	if len(r.Also) == 0 {
		return ""
	}
	var parts []string
	for _, a := range r.Also {
		if a.Name == a.Server {
			parts = append(parts, a.Name)
		} else {
			parts = append(parts, a.Name+" through "+a.Server)
		}
	}
	return "Also read as " + strings.Join(parts, ", ")
}

// haNicsUnread is "Hyper-V reads before 3.4.9 did not list adapters".
func haNicsUnread(r *HaRecord) bool { return r.NICsRead != nil && !*r.NICsRead && r.NICs == 0 }

func haNicsText(r *HaRecord) string {
	if r.Kind == "cluster" {
		return fmt.Sprintf("%d hosts", len(r.Members))
	}
	if haNicsUnread(r) {
		return "Not recorded"
	}
	return fmt.Sprint(r.NICs)
}

// Hosts is the screen.
type Hosts struct {
	nothing ui.Widget // the list before anything was found
	ui.Node
	api      API
	Post     func(func())
	Relayout func()
	Now      func() time.Time
	Places   *Places
	// OpenTool shows another Discovery tool (showTool), with a server key
	// for Servers; BuildFrom drafts Build Hyper-V hosts from records.
	OpenTool  func(tool, key string)
	BuildFrom func(keys []string)

	ctx  *ui.Ctx
	stop chan struct{}

	records []HaRecord
	serial  int64
	rd      *RdView
	local   *LocalState
	dir     []DirSource
	dirRes  dirResults
	devs    []haDevice
	byKey   map[string]*haDevice
	keys    []string
	filter  string
	openKey string
	paneKey string
	full    map[string]*HaFull
	fullErr map[string]string
	mu      sync.Mutex

	errLine *ui.Label
	tiles   *StatTiles
	search  *ui.TextField
	scan    *ui.Button
	status  *ui.Label
	list    *ui.List
	body    *ui.Box
	pane    *ui.DetailsPane
	tasks   *ui.TaskList
}

// NewHosts builds the screen; Start begins reading.
func NewHosts(api API) *Hosts {
	h := &Hosts{api: api, Now: time.Now, byKey: map[string]*haDevice{}, full: map[string]*HaFull{}, fullErr: map[string]string{}}
	h.errLine = discError()
	h.tiles = &StatTiles{Tiles: HaTiles, Counts: map[string]int{}, hover: -1, OnPick: func(k string) {
		h.filter = k
		if k == "all" {
			h.filter = ""
		}
		h.render()
	}}
	h.search = ui.NewTextField("", func(string) { h.render() })
	h.search.Label, h.search.FixedW = "Find a host, server, model, serial or MAC address", 520
	h.search.Height = 28
	h.scan = ui.SecondaryButton("Look through discovery folders again", "", h.doScan)
	h.status = formHelp("")
	bar := ui.HBox(8, listField("Find a host, server, model, serial or MAC address", h.search), h.scan, h.status, ui.Spacer())
	bar.Align = ui.AlignEnd

	h.list = ui.NewList(h.columns(), func() []string { return h.keys })
	h.list.FitCols = true
	h.list.Whole = true
	h.list.Frame = 10
	h.list.Squeeze = 0.95
	remember(h.list, "haTable", func() *Places { return h.Places })
	h.nothing = emptyCell("Nothing discovered yet", "Read a host, servers or Active Directory in Discovery and they show up here.",
		emptyAction{Label: "Open Discovery", Run: func() {
			if h.OpenTool != nil {
				h.OpenTool("environment", "")
			}
		}})
	h.list.RowH, h.list.Grow, h.list.Dense = 30, 1, true
	h.list.Empty = "Nothing matches."
	h.list.GroupOf = func(k string) string {
		if d := h.byKey[k]; d != nil {
			return d.Group
		}
		return "hosts"
	}
	h.list.GroupTitle = func(g string) string {
		n := 0
		for _, k := range h.keys {
			if d := h.byKey[k]; d != nil && d.Group == g {
				n++
			}
		}
		for _, x := range haGroups {
			if x[0] == g {
				return fmt.Sprintf("%s (%s)", x[1], formatCount(n))
			}
		}
		return g
	}
	h.list.OnSelect = func(k string) { h.show(k, true) }
	h.body = ui.VBox(8)
	h.tasks = &ui.TaskList{}
	h.tasks.ID = "hosts-tasks"
	h.pane = ui.NewDetailsPane(h.body, h.tasks)
	pagePane(h.pane, "ha", func() *Places { return h.Places }, h.relayout)
	rowMenus{ctx: func() *ui.Ctx { return h.ctx }, list: h.list, pane: h.pane, named: true, strong: []string{"Open in Servers", "Open in Directory and Exchange", "Build a Hyper-V host from it"}}.attach()

	card := ui.NewToolCard("Discovered systems", h.openAbout, h.errLine, h.tiles, mvTopPx(7, bar), listWrap(h.list), ui.NewDockBar(h.pane)).AsDock(0)
	card.Grow = 1
	card.Body().LeftFrom = h.tiles
	h.Children = []ui.Widget{card}
	h.Grow = 1
	h.render()
	return h
}

func (h *Hosts) onUI(fn func()) {
	if h.Post != nil {
		h.Post(fn)
	} else {
		fn()
	}
}

func (h *Hosts) relayout() {
	if h.Relayout != nil {
		h.Relayout()
	} else if h.ctx != nil && h.ctx.UI != nil {
		h.ctx.UI.Layout()
	}
}

// Start reads the records, Servers' list, the state and Directory and
// Exchange's reads now (haOpen) and every 10 s while the screen shows.
func (h *Hosts) Start() {
	if h.stop != nil {
		return
	}
	h.stop = make(chan struct{})
	discLoop(h.stop, func() time.Duration { return 10 * time.Second }, h.load)
}

// Stop ends the reading.
func (h *Hosts) Stop() {
	if h.stop != nil {
		close(h.stop)
		h.stop = nil
	}
}

func (h *Hosts) load() {
	var recs struct {
		Records []HaRecord `json:"records"`
		Serial  int64      `json:"serial"`
	}
	err := discGet(h.api, "/api/hostarchive", &recs)
	var rdOut struct {
		View RdView `json:"view"`
	}
	rdErr := discGet(h.api, "/api/remotediscovery", &rdOut)
	rd := rdOut.View
	var st LocalState
	stErr := discGet(h.api, "/api/state", &st)
	var dx struct {
		Sources []DirSource `json:"sources"`
	}
	dxErr := discGet(h.api, "/api/directory", &dx)
	res := map[string]*DirServers{}
	if dxErr == nil {
		for _, s := range dx.Sources {
			if r := h.dirRes.get(h.api, s); r != nil {
				res[s.ID] = r
			}
		}
	}
	h.onUI(func() {
		if err != nil {
			discSay(h.errLine, err.Error())
		} else {
			discSay(h.errLine, "")
			if recs.Serial != h.serial {
				h.full = map[string]*HaFull{}
			}
			h.records, h.serial = recs.Records, recs.Serial
		}
		if rdErr == nil {
			h.rd = &rd
		}
		if stErr == nil {
			h.local = &st
		}
		if dxErr == nil {
			h.dir = dx.Sources
		}
		h.devs = h.devices(res)
		h.render()
		h.relayout()
	})
}

// devices is haDevices.
func (h *Hosts) devices(res map[string]*DirServers) []haDevice {
	var out []haDevice
	seen := map[string]bool{}
	var rows []RdServer
	if l := rdLocalRow(h.local); l != nil {
		rows = append(rows, *l)
	}
	if h.rd != nil {
		rows = append(rows, h.rd.Servers...)
	}
	for _, r := range rows {
		if r.Local && r.State != "done" && r.ReadAt == "" {
			continue
		}
		k := "srv:" + rdK(r)
		if seen[k] {
			continue
		}
		seen[k] = true
		d := haDevice{Key: k, Group: "servers", Name: r.Name, KindText: "Windows server", RdKey: rdK(r), OpenText: "Open in Servers", OpenTool: "server"}
		if r.Local {
			d.KindText, d.Server = "This server", "This computer"
		} else if d.Server = rdSourceText[r.Source]; d.Server == "" {
			d.Server = r.Source
		}
		switch r.State {
		case "done":
			d.Status = "present"
		case "problem", "failed":
			d.Status = "offline"
		}
		t := rdStateText[r.State]
		if t == "" {
			t = r.State
		}
		d.Chip = ui.NewChip(t, rdStateTone[r.State])
		d.Chip.Tooltip = r.Message
		if r.Facts != nil {
			d.Cluster, d.Model = r.Facts.Domain, r.Facts.OS
		}
		d.LastSeen = r.ReadAt
		if d.LastSeen == "" {
			d.LastSeen = r.CheckedAt
		}
		out = append(out, d)
	}
	for _, src := range h.dir {
		r := res[src.ID]
		if r == nil || r.Error != "" {
			continue
		}
		if r.AD != nil {
			for _, dc := range r.AD.DCs {
				nm := dc.DNS
				if nm == "" {
					nm = dc.Name
				}
				k := "dc:" + strings.ToLower(nm)
				if seen[k] {
					continue
				}
				seen[k] = true
				kind := "Domain controller"
				if dc.RODC {
					kind = "Read-only domain controller"
				} else if dc.GC {
					kind += ", global catalog"
				}
				st := "present"
				if dc.Reachable != nil && !*dc.Reachable {
					st = "offline"
				}
				ip := ""
				if len(dc.Addresses) > 0 {
					ip = dc.Addresses[0]
				}
				out = append(out, haDevice{Key: k, Group: "directory", Name: nm, KindText: kind, Status: st, Server: src.Name, Cluster: dc.Site, Model: dc.OS, IP: ip,
					LastSeen: src.LastRead, OpenText: "Open in Directory and Exchange", OpenTool: "directory"})
			}
		}
		var xs []DirExchange
		if r.AD != nil {
			xs = append(xs, r.AD.ExchangeServers...)
		}
		if r.Exchange != nil {
			xs = append(xs, r.Exchange.Servers...)
		}
		for _, x := range xs {
			nm := x.FQDN
			if nm == "" {
				nm = x.DNS
			}
			if nm == "" {
				nm = x.Name
			}
			if nm == "" {
				continue
			}
			k := "ex:" + strings.ToLower(nm)
			if seen[k] {
				continue
			}
			seen[k] = true
			kind := "Exchange server"
			if x.Roles != "" {
				kind += " (" + x.Roles + ")"
			}
			model := x.Edition
			if model == "" {
				model = x.Version
			}
			out = append(out, haDevice{Key: k, Group: "directory", Name: nm, KindText: kind, Status: "present", Server: src.Name, Cluster: x.Site, Model: model,
				LastSeen: src.LastRead, OpenText: "Open in Directory and Exchange", OpenTool: "directory"})
		}
	}
	return out
}

// all is the records followed by the devices.
func (h *Hosts) all() []*haDevice {
	var out []*haDevice
	for i := range h.records {
		r := &h.records[i]
		out = append(out, &haDevice{Key: r.Key, Group: "hosts", Name: r.Name, KindText: haKindText(r), Status: r.Status, Server: r.Server, Cluster: r.Cluster,
			Model: r.Model, IP: r.ManagementIP, LastSeen: r.LastSeen, Rec: r})
	}
	for i := range h.devs {
		out = append(out, &h.devs[i])
	}
	return out
}

// matches is haMatches.
func (h *Hosts) matches(d *haDevice) bool {
	switch h.filter {
	case "", "all":
	case "hosts":
		if d.Rec == nil || d.Rec.Kind != "host" {
			return false
		}
	case "servers", "directory":
		if d.Group != h.filter {
			return false
		}
	default:
		if d.Status != h.filter {
			return false
		}
	}
	q := strings.ToLower(strings.TrimSpace(h.search.Value))
	if q == "" {
		return true
	}
	parts := []string{d.Name, d.KindText, d.Model, d.Server, d.Cluster, d.IP}
	if r := d.Rec; r != nil {
		parts = append(parts, r.Datacenter, r.Serial, r.HostName)
		parts = append(parts, r.MACs...)
		for _, a := range r.Also {
			parts = append(parts, a.Name+" "+a.Server)
		}
	}
	return strings.Contains(strings.ToLower(strings.Join(parts, " ")), q)
}

func (h *Hosts) render() {
	all := h.all()
	count := func(f func(*haDevice) bool) int {
		n := 0
		for _, d := range all {
			if f(d) {
				n++
			}
		}
		return n
	}
	h.tiles.Pressed = orAll(h.filter)
	h.tiles.Counts = map[string]int{
		"all":       len(all),
		"hosts":     count(func(d *haDevice) bool { return d.Rec != nil && d.Rec.Kind == "host" }),
		"servers":   count(func(d *haDevice) bool { return d.Group == "servers" }),
		"directory": count(func(d *haDevice) bool { return d.Group == "directory" }),
		"removed":   count(func(d *haDevice) bool { return d.Status == "removed" }),
		"offline":   count(func(d *haDevice) bool { return d.Status == "offline" }),
		"present":   count(func(d *haDevice) bool { return d.Status == "present" }),
	}
	h.byKey = map[string]*haDevice{}
	h.keys = h.keys[:0]
	var firstRemoved string
	for _, d := range all {
		if !h.matches(d) {
			continue
		}
		h.byKey[d.Key] = d
		h.keys = append(h.keys, d.Key)
		if firstRemoved == "" && d.Status == "removed" {
			firstRemoved = d.Key
		}
	}
	// Groups follow haGroups' order.
	var ordered []string
	for _, g := range haGroups {
		for _, k := range h.keys {
			if h.byKey[k].Group == g[0] {
				ordered = append(ordered, k)
			}
		}
	}
	h.keys = ordered
	h.list.EmptyCard = nil
	if len(all) == 0 {
		h.list.EmptyCard = h.nothing
		h.list.Empty = "Nothing discovered yet. Read a host, servers or Active Directory in Discovery and they show up here."
	} else {
		h.list.Empty = "Nothing matches."
	}
	h.list.Order()
	want := h.openKey
	if want == "" && h.Places != nil {
		want = h.Places.Pick("ha")
	}
	if h.byKey[want] == nil {
		want = firstRemoved
		if want == "" && len(h.keys) > 0 {
			want = h.keys[0]
		}
	}
	h.list.Selected = want
	if want != h.paneKey || want == "" || h.byKey[want] != nil && h.byKey[want].Rec == nil {
		h.show(want, false)
	}
}

func (h *Hosts) columns() []*ui.ListColumn {
	d := func(k string) *haDevice {
		if x := h.byKey[k]; x != nil {
			return x
		}
		return &haDevice{}
	}
	text := func(f func(*haDevice) string) func(string) string { return func(k string) string { return f(d(k)) } }
	// Widths follow the page's table at 1366x768 (th boxes in the demo),
	// with room for the full dotted mask and Last seen's time.
	name := &ui.ListColumn{Key: "device", Title: "Device", Width: 240, MinW: 150, Text: text(func(x *haDevice) string { return x.Name })}
	name.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		dv := d(k)
		f, sf := x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightSemibold), x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightNormal)
		nm := ui.TextFits(c, f, dv.Name, cell.W)
		ui.PaintLink(x, c, f, cell.X, cell, nm, cell.W)
		at := cell.X + c.MeasureText(f, nm).W + 8
		if at < cell.Right()-20 {
			ui.TextCentered(c, sf, x.Theme.Themed(ui.Hex("#596b80"), ui.TwinText), at, cell, ui.TextFits(c, sf, dv.KindText, cell.Right()-at))
		}
	}
	status := &ui.ListColumn{Key: "status", Title: "Status", Width: 120, MinW: 100, Text: text(func(x *haDevice) string { return x.Status })}
	status.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		dv := d(k)
		ch := dv.Chip
		if ch == nil {
			why := ""
			if dv.Rec != nil {
				why = dv.Rec.Why
			}
			ch = haChip(dv.Status, why)
		}
		paintChipAt(x, c, ch, cell.X, cell)
	}
	nics := &ui.ListColumn{Key: "nics", Title: "Adapters", Width: 90, Text: text(func(x *haDevice) string {
		if x.Rec == nil {
			return ""
		}
		return haNicsText(x.Rec)
	}), Less: func(a, b string) bool { return haNicsSort(d(a)) < haNicsSort(d(b)) },
		Tip: func(k string, _ ui.Point, _ ui.Rect) string {
			if r := d(k).Rec; r != nil && r.Kind != "cluster" && haNicsUnread(r) {
				return "The read that made this record did not list network adapters. Read the host again in Discovery to record them."
			}
			return ""
		}}
	seen := &ui.ListColumn{Key: "seen", Title: "Last seen", Width: 150, Text: text(func(x *haDevice) string { return discTime(x.LastSeen, h.Now()) }),
		Less: func(a, b string) bool { return d(a).LastSeen < d(b).LastSeen }}
	return []*ui.ListColumn{name, status,
		{Key: "server", Title: "Found through", Width: 145, Text: text(func(x *haDevice) string { return x.Server })},
		{Key: "cluster", Title: "Cluster or site", Width: 130, Text: text(func(x *haDevice) string { return x.Cluster })},
		{Key: "model", Title: "Model or Windows", Width: 200, Text: text(func(x *haDevice) string { return x.Model })},
		{Key: "ip", Title: "Management address", Width: 240, Mono: true, Text: text(func(x *haDevice) string { return IPMaskText(x.IP) })},
		nics, seen}
}

func haNicsSort(d *haDevice) int {
	if d.Rec == nil {
		return -1
	}
	if d.Rec.Kind == "cluster" {
		return len(d.Rec.Members)
	}
	return d.Rec.NICs
}

const haEmpty = "Pick a host in the list to see its adapters, addresses, switches and storage here."

// show is haShow: the picked row's details in the pinned pane.
func (h *Hosts) show(key string, byHand bool) {
	h.openKey, h.paneKey = key, key
	h.list.Selected = key
	if byHand && key != "" && h.Places != nil {
		h.Places.SetPick("ha", key)
	}
	dv := h.byKey[key]
	paneTasks(h.tasks, nil, nil)
	if dv == nil {
		h.pane.SetHead("Nothing selected", "")
		h.body.Children = []ui.Widget{dpEmpty(haEmpty)}
		return
	}
	if dv.Rec == nil {
		ch := dv.Chip
		if ch == nil {
			ch = haChip(dv.Status, "")
		}
		h.pane.SetHead(dv.Name, "", ch)
		h.body.Children = discKids(discKV([][2]string{{"Kind", dv.KindText}, {"Found through", dv.Server}, {"Domain, cluster or site", dv.Cluster},
			{"Windows or version", dv.Model}, {"Address", IPMaskText(dv.IP)}, {"Last seen", discTime(dv.LastSeen, h.Now())}}))
		tool, rk := dv.OpenTool, dv.RdKey
		paneTasks(h.tasks, []*ui.Button{ui.PrimaryButton(dv.OpenText, func() {
			if h.OpenTool != nil {
				h.OpenTool(tool, rk)
			}
		})}, nil)
		return
	}
	r := dv.Rec
	h.pane.SetHead(r.Name+" · "+haKindText(r), "", haChip(r.Status, r.Why))
	h.mu.Lock()
	full, ferr := h.full[key], h.fullErr[key]
	h.mu.Unlock()
	if full == nil && ferr == "" {
		h.body.Children = []ui.Widget{discHelp("Reading the record…")}
		go func() {
			var out struct {
				Record json.RawMessage `json:"record"`
			}
			err := discGet(h.api, "/api/hostarchive?key="+urlQuery(key), &out)
			rec := &HaFull{}
			discJSON(out.Record, rec)
			h.onUI(func() {
				h.mu.Lock()
				if err != nil {
					h.fullErr[key] = err.Error()
				} else {
					h.full[key] = rec
				}
				h.mu.Unlock()
				if h.openKey == key {
					h.show(key, false)
					h.relayout()
				}
			})
		}()
		return
	}
	h.body.Children = h.detail(r, full, ferr)
	var tools []*ui.Button
	if r.Buildable {
		tools = append(tools, ui.PrimaryButton("Build a Hyper-V host from it", func() {
			if h.BuildFrom != nil {
				h.BuildFrom([]string{key})
			}
		}))
	}
	name := r.Name
	if full != nil && full.Name != "" {
		name = full.Name
	}
	tools = append(tools, ui.SecondaryButton("Delete record…", "", func() { h.confirmDelete(r, full, name) }))
	paneTasks(h.tasks, tools, nil)
}

// detail is the record's card (.ha-detail).
func (h *Hosts) detail(sum *HaRecord, rec *HaFull, ferr string) []ui.Widget {
	now := h.Now()
	var kids []ui.Widget
	if !sum.Buildable && sum.Kind == "host" {
		kids = append(kids, discHelp("Its network adapters were not read, so it cannot be drafted from."))
	}
	if sum.Why != "" {
		kids = append(kids, discHelp(sum.Why))
	}
	if len(sum.Also) > 0 {
		same := "machine (same serial number, BIOS UUID, adapter MAC address or DNS name)"
		if sum.Kind == "cluster" {
			same = "cluster"
		}
		from := sum.Server
		if rec != nil && rec.Server != "" {
			from = rec.Server
		}
		kids = append(kids, discHelp(haAlsoText(sum)+". These are the same "+same+", so they are shown here once; the details below are from the read through "+from+"."))
	}
	if ferr != "" {
		e := ui.Text(ferr, 12.5, ui.WeightNormal, ui.ToneBad)
		e.Wrap = true
		return append(kids, e)
	}
	if rec == nil {
		rec = &HaFull{}
	}
	hostDC, hostCl := "", ""
	if rec.Host != nil {
		hostDC, hostCl = rec.Host.Datacenter, rec.Host.Cluster
	}
	if sum.Kind == "host" && haNicsUnread(sum) && (rec.Host == nil || len(rec.Host.Details.PhysicalNICs) == 0) {
		kids = append(kids, discHelp("Its network adapters are not on record: the read that made this record did not list them. Read the host again in Discovery to record its adapters, MAC addresses and switches."))
	}
	or := func(a, b string) string {
		if a != "" {
			return a
		}
		return b
	}
	readFrom := rec.Server
	if rec.ServerType != "" {
		readFrom += " (" + rec.ServerType + ")"
	}
	last := discTime(rec.LastSeen, now)
	if rec.ReadBy != "" {
		last += " by " + rec.ReadBy
	}
	mem, vms := "", ""
	if sum.MemoryBytes > 0 {
		mem = formatBytesShort(float64(sum.MemoryBytes))
	}
	if sum.VMs > 0 {
		vms = fmt.Sprint(sum.VMs)
	}
	var gw string
	var dns, ntp []string
	if rec.Host != nil {
		gw, dns, ntp = rec.Host.Details.DefaultGateway, rec.Host.Details.DNSServers, rec.Host.Details.NTPServers
	}
	kids = append(kids, discKids(discKV([][2]string{{"Read from", readFrom}, {"Datacenter", or(rec.Datacenter, hostDC)}, {"Cluster", or(rec.Cluster, hostCl)},
		{"First seen", discTime(rec.FirstSeen, now)}, {"Last seen", last}, {"Model", sum.Model}, {"Serial number", sum.Serial}, {"Version", sum.Version},
		{"Processor", sum.CPU}, {"Memory", mem}, {"DNS name", sum.HostName}, {"Management address", IPMaskText(sum.ManagementIP)}, {"Default gateway", gw},
		{"DNS servers", strings.Join(dns, ", ")}, {"NTP servers", strings.Join(ntp, ", ")}, {"VLANs", strings.Join(sum.VLANs, ", ")},
		{"Members", strings.Join(rec.Members, ", ")}, {"VMs it ran", vms}}))...)
	if rec.Host != nil {
		hd := rec.Host.Details
		var nics, vmk, sw, sa [][]string
		for _, n := range hd.PhysicalNICs {
			sp := "down"
			if n.SpeedMb >= 1000 {
				sp = fmt.Sprintf("%g Gb/s", float64(n.SpeedMb)/1000)
			} else if n.SpeedMb > 0 {
				sp = fmt.Sprintf("%d Mb/s", n.SpeedMb)
			}
			nics = append(nics, []string{n.Device, n.MAC, sp, n.Switch, n.Driver})
		}
		for _, k := range hd.VMkernel {
			addr := ""
			if k.DHCP {
				addr = "DHCP"
			} else if k.IP != "" {
				a := k.IP
				if k.Mask != "" {
					a += "/" + k.Mask
				}
				addr = IPMaskText(a)
			}
			vlan := ""
			if k.VLAN != nil && k.VLAN != false && k.VLAN != float64(0) && k.VLAN != "" {
				vlan = fmt.Sprint(k.VLAN)
			}
			vmk = append(vmk, []string{k.Device, addr, k.Portgroup, vlan, strings.Join(k.Services, ", ")})
		}
		for _, s := range hd.Switches {
			sw = append(sw, []string{s.Name, s.Kind, strings.Join(s.Uplinks, ", "), strings.Join(s.Portgroups, ", ")})
		}
		for _, s := range hd.StorageAdapters {
			sa = append(sa, []string{s.Device, s.Kind, s.Identifier, strings.Join(append(append([]string{}, s.SendTargets...), s.StaticTargets...), ", ")})
		}
		mono := map[int]bool{1: true}
		kids = append(kids, discKids(
			discTable("Network adapters", []string{"Adapter", "MAC address", "Speed", "Switch", "Driver"}, nics, mono),
			discTable("VMkernel ports", []string{"Port", "Address", "Port group", "VLAN", "Used for"}, vmk, mono),
			discTable("Switches", []string{"Switch", "Kind", "Uplinks", "Port groups"}, sw, mono),
			discTable("Storage adapters", []string{"Adapter", "Kind", "Identifier", "Targets"}, sa, mono))...)
	}
	var ds [][]string
	for _, s := range rec.Datastores {
		c := ""
		if s.CapacityBytes > 0 {
			c = formatBytesShort(float64(s.CapacityBytes))
		}
		ds = append(ds, []string{s.Name, s.Type, c})
	}
	kids = append(kids, discKids(discTable("Datastores", []string{"Datastore", "Kind", "Capacity"}, ds, map[int]bool{1: true}))...)
	return kids
}

// confirmDelete is Delete record…: the page's openMigrateDialog as a
// right-side drawer following Help > Settings' confirmation style.
func (h *Hosts) confirmDelete(sum *HaRecord, rec *HaFull, name string) {
	if h.ctx == nil {
		return
	}
	server := sum.Server
	if rec != nil && rec.Server != "" {
		server = rec.Server
	}
	p1 := "The record is moved to Host-Archive\\Deleted under this computer's application data, so it can be put back by hand. Nothing changes on any host."
	if len(sum.Also) > 0 {
		var names []string
		for _, a := range sum.Also {
			names = append(names, a.Name)
		}
		kind := "machine"
		if sum.Kind == "cluster" {
			kind = "cluster"
		}
		p1 += " The other records of the same " + kind + " (" + strings.Join(names, ", ") + ") are moved with it."
	}
	p2 := "The next read of " + server + " records it again while it is still listed."
	if sum.Status == "removed" {
		p2 = "This host is no longer listed by " + server + ", so it is not recorded again unless it comes back."
	}
	key := sum.Key
	openMigrateDialog(h.ctx, h.api, h.onUI, h.relayout, migrateDialog{
		Title: "Delete the record of " + name + "?", Paras: []string{p1, p2},
		Label: "Type the name", Expected: name, Understand: "I understand the record of " + name + " is removed from the list",
		Button: "Delete record", Path: "/api/hostarchive", Body: map[string]any{"action": "delete", "key": key}, Field: "confirm",
		After: func() {
			h.openKey, h.paneKey = "", ""
			go h.load()
		},
	})
}

// doScan is haScan.
func (h *Hosts) doScan() {
	h.scan.Disabled = true
	h.status.Text = "Looking through the discovery folders…"
	go func() {
		var out struct {
			Records []HaRecord `json:"records"`
		}
		err := discPost(h.api, "/api/hostarchive", map[string]any{"action": "scan"}, &out)
		h.onUI(func() {
			h.scan.Disabled = false
			if err != nil {
				h.status.Text = ""
				discSay(h.errLine, err.Error())
			} else {
				h.status.Text = "Looked again at " + FmtWhen(h.Now().UTC().Format(time.RFC3339Nano), h.Now(), false) + "."
				discSay(h.errLine, "")
				h.records = out.Records
			}
			h.render()
			h.relayout()
		})
	}()
}

func (h *Hosts) openAbout() {
	if h.ctx == nil {
		return
	}
	closeBtn := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDrawer("About Discovered systems", aboutBox("hosts",
		discHelp("Every vCenter, ESXi and Hyper-V host and cluster this computer has read, kept for the whole project, with the servers read in Servers and the domain controllers and Exchange servers found in Directory and Exchange. A host removed from vCenter or rebuilt as Hyper-V keeps its hardware, adapters, addresses, VLANs, switches and storage here, so Build Hyper-V hosts can still draft from it.")), closeBtn)
	closeBtn.OnClick = d.Open(h.ctx)
}

func (h *Hosts) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (h *Hosts) Layout(x *ui.Ctx, rc ui.Rect) {
	h.ctx = x
	h.Bounds = rc
	h.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (h *Hosts) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &h.Node) }

func (h *Hosts) Event(*ui.Ctx, *ui.Event) bool { return false }

// Find types text into the search (the command palette's Discovered
// entries set #haSearch).
func (h *Hosts) Find(text string) {
	h.search.SetValue(text)
	h.render()
}
