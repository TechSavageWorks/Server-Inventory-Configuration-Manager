package screens

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The shared server picker (#rdPickDialog: rdPickOpen, rdPickDraw,
// rdPickList, rdPickAdd). Replicate servers' and New migration's "Pick
// servers…" open it with rpPickMode's rules, so the names picked are added
// to the caller's Servers field. It opens as a right-side drawer (rule 330)
// with the same sources, columns, Find, Select all and Add as the page.

// ServerPickMode is rpPickMode: what the caller adds and refuses.
type ServerPickMode struct {
	Title string
	// From is the source tab it opens on (rpPickMode.from, "ad").
	From string
	// Platform is the caller's "The servers run" value (windows, linux).
	Platform func() string
	// LinuxWhy replaces the Linux refusal (New migration's own words).
	LinuxWhy string
	// InList says why a name cannot be added again, or "".
	InList func(name string) string
	// Add takes the ticked names in the order shown.
	Add func(names []string)
	// Found is the agents an earlier Find answered with (rpFound).
	Found []NwFoundAgent
	// OnFound passes the agents the picker's own ask found back.
	OnFound func([]NwFoundAgent)
	// Tabs limits the sources shown (Servers' own picker, rdPickOpen
	// without a mode: VMs in Discovery, Recorded hosts, Active Directory).
	Tabs []string
	// AddRows takes the ticked rows, with where each came from, in the
	// order shown; it is used instead of Add when set.
	AddRows func(rows []pickSrvRow)
	// Reading is Servers' own picker (no rpPickMode): a VM must be a
	// Windows VM that is on with a DNS name or address (rdVmWhyNot).
	Reading bool
}

// pickSrvRow is one row of the picker (rdPickRows' entries).
type pickSrvRow struct {
	Name, Label, OS, Detail, Off, Source string
}

// pickSrvVM is a Discovery VM as the picker reads it.
type pickSrvVM struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Template       bool   `json:"template"`
	PowerState     string `json:"powerState"`
	GuestOS        string `json:"guestOs"`
	GuestOSRunning string `json:"guestOsRunning"`
	GuestID        string `json:"guestId"`
	GuestHostName  string `json:"guestHostName"`
	IPAddress      string `json:"ipAddress"`
	Host           string `json:"host"`
}

// pickSrvHost is a GET /api/hostarchive record as the picker reads it.
type pickSrvHost struct {
	Kind         string `json:"kind"`
	Platform     string `json:"platform"`
	Server       string `json:"server"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	ManagementIP string `json:"managementIp"`
	Version      string `json:"version"`
	HostName     string `json:"hostName"`
}

// pickSrvRead is a server listed in Discovery's Servers (rdRows).
type pickSrvRead struct {
	Name   string `json:"name"`
	Local  bool   `json:"local"`
	ReadAt string `json:"readAt"`
	Facts  *struct {
		Computer string `json:"computer"`
		OS       string `json:"os"`
	} `json:"facts"`
}

// pickSrvDir is the domain's server computers (rdDirectory), kept for the
// session as the page keeps it.
type pickSrvDir struct {
	Domain    string `json:"domain"`
	Computers []struct {
		Name      string `json:"name"`
		DNS       string `json:"dns"`
		OS        string `json:"os"`
		LastLogon string `json:"lastLogon"`
	} `json:"computers"`
}

var pickSrvDirCache *pickSrvDir

// lastPicker is the picker opened last (tests reach it through it).
var lastPicker *ServerPicker

var rdNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-]{0,252}$`)

// rdNameForVM is rdNameForVm: the name a VM is reached by.
func rdNameForVM(vm pickSrvVM) string {
	if h := strings.TrimSpace(vm.GuestHostName); h != "" && rdNamePattern.MatchString(h) {
		return h
	}
	if rdNamePattern.MatchString(vm.Name) && !strings.ContainsAny(vm.Name, " \t") {
		return vm.Name
	}
	if rpIsIPv4(vm.IPAddress) {
		return vm.IPAddress
	}
	return ""
}

// ServerPicker is the open picker.
type ServerPicker struct {
	api      API
	post     func(func())
	relayout func()
	mode     ServerPickMode
	from     string
	tabs     []string
	seg      *pickTabs
	find     *ui.TextField
	why      *ui.Label
	list     *ui.Box
	count    *ui.Label
	add      *ui.Button
	d        *ui.Drawer
	close    func()

	rows   []pickSrvRow
	ticked map[string]pickSrvRow
	order  []string

	vmDone, hostDone, readDone, foundDone bool
	vmServer                              string
	vms                                   []pickSrvVM
	hosts                                 []pickSrvHost
	reads                                 []pickSrvRead
	errs                                  map[string]string
	busy                                  map[string]bool
	found                                 []NwFoundAgent
	foundErr                              string
}

var pickSrvTabs = []struct{ key, text string }{
	{"vm", "VMs in Discovery"}, {"host", "Recorded hosts"}, {"ad", "Active Directory"},
	{"read", "Servers read"}, {"agents", "Agents on this network"},
}

// OpenServerPicker is rpOpenPicker: it opens the drawer and asks this
// network for agents so installed ones are marked.
func OpenServerPicker(x *ui.Ctx, api API, post func(func()), relayout func(), mode ServerPickMode) *ServerPicker {
	p := &ServerPicker{api: api, post: post, relayout: relayout, mode: mode, ticked: map[string]pickSrvRow{},
		errs: map[string]string{}, busy: map[string]bool{}, found: mode.Found, foundDone: mode.Found != nil}
	p.from = mode.From
	if p.from == "" {
		p.from = "ad"
	}
	var labels []string
	act := 0
	for _, t := range pickSrvTabs {
		if len(mode.Tabs) > 0 && !contains(mode.Tabs, t.key) {
			continue
		}
		p.tabs = append(p.tabs, t.key)
		labels = append(labels, t.text)
		if t.key == p.from {
			act = len(p.tabs) - 1
		}
	}
	p.seg = newPickTabs(labels, act, func(i int) { p.from = p.tabs[i]; p.draw() })
	p.find = formInput("Find", 0)
	p.find.OnChange = func(string) { p.renderList(); p.relayout() }
	findF := formField("Find", p.find)
	findF.Base().Grow = 1
	all := ui.SecondaryButton("Select all", "", func() { p.setAll(true) })
	none := ui.SecondaryButton("Select none", "", func() { p.setAll(false) })
	bar := ui.HBox(8, findF, all, none)
	bar.Align = ui.AlignEnd
	p.why = formHelp("")
	p.why.Wrap = true
	head := ui.HBox(10, pickSrvCell("", 22, true), pickSrvCell("Server", pickSrvNameW, true), pickSrvCell("System", pickSrvSystemW, true), grow(pickSrvCell("Detail", 0, true)))
	head.Align = ui.AlignCenter
	head.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Line, BorderSides: ui.Sides(false, false, true, false), Padding: ui.Insets{Top: 4, Right: 4, Bottom: 4, Left: 4}}
	}
	p.list = ui.VBox(0)
	rows := ui.NewScroll(p.list)
	rows.MaxH = 384 // .rd-pick-list: half of the window
	frame := ui.VBox(0, head, rows)
	frame.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Line, Radius: 8, Padding: ui.Insets{Top: 1, Right: 1, Bottom: 1, Left: 1}}
	}
	p.count = formHelp("")
	p.add = ui.PrimaryButton("Add", p.doAdd)
	title := mode.Title
	if title == "" {
		title = "Add servers to read"
	}
	p.d = ui.NewDrawer(title, ui.VBox(8, p.seg.box, bar, p.why, frame), p.add, ui.SecondaryButton("Cancel", "", func() { p.Close() }), p.count).Center(520)
	p.d.OnClose = func() { p.Close() }
	p.close = p.d.Open(x)
	lastPicker = p
	p.draw()
	if !p.foundDone {
		p.askAgents()
	}
	return p
}

// Close shuts the drawer.
func (p *ServerPicker) Close() {
	if p.close != nil {
		c := p.close
		p.close = nil
		c()
	}
}

// The picker's column widths in its 520 px window.
const (
	pickSrvNameW   = 134
	pickSrvSystemW = 122
)

// pickTabs is .rd-pick-tabs: one button per place to pick from, wrapping
// onto a second line in a narrow window.
type pickTabs struct {
	Active int
	box    *ui.Box
	btns   []*ui.Button
	pick   func(int)
}

func newPickTabs(labels []string, active int, pick func(int)) *pickTabs {
	t := &pickTabs{Active: active, pick: pick, box: ui.HBox(5)}
	t.box.Wrap = true
	for i, l := range labels {
		i := i
		b := ui.SecondaryButton(l, "", func() { t.Pick(i) })
		b.Selected = i == active
		t.btns = append(t.btns, b)
		t.box.Children = append(t.box.Children, b)
	}
	return t
}

// Pick shows place i.
func (t *pickTabs) Pick(i int) {
	t.Active = i
	for n, b := range t.btns {
		b.Selected = n == i
	}
	t.pick(i)
}

func pickSrvCell(text string, w float64, head bool) *ui.Label {
	l := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneText)
	if head {
		l = ui.Text(text, 12, ui.WeightSemibold, ui.ToneMuted)
	}
	if w > 0 {
		l.FixedW = w
	}
	l.Shrink = true
	return l
}

func (p *ServerPicker) platform() string {
	if p.mode.Platform == nil {
		return ""
	}
	return p.mode.Platform()
}

// vmWhy is rdPickVmWhy.
func (p *ServerPicker) vmWhy(vm pickSrvVM) string {
	if vm.Template {
		return "A template"
	}
	if vm.PowerState != "poweredOn" && vm.PowerState != "running" {
		return "Turned off"
	}
	plat := p.platform()
	os := vm.GuestOSRunning
	if os == "" {
		os = vm.GuestOS
	}
	win := strings.Contains(strings.ToLower(os), "windows")
	if p.mode.Reading {
		switch {
		case !win:
			return "Not Windows"
		case rdNameForVM(vm) == "":
			return "No DNS name or address known"
		}
		return ""
	}
	lin := InvVM{GuestOS: vm.GuestOS, GuestOSRunning: vm.GuestOSRunning, GuestID: vm.GuestID}.IsLinux()
	if plat == "windows" && lin {
		if p.mode.LinuxWhy != "" {
			return p.mode.LinuxWhy
		}
		return "A Linux server: pick Linux under The servers run to install it over SSH"
	}
	if plat == "linux" && win {
		return "A Windows server: pick Windows under The servers run to install it"
	}
	return ""
}

func (p *ServerPicker) load(key string, fn func(ctx context.Context) error) {
	if p.busy[key] {
		return
	}
	p.busy[key] = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
		defer cancel()
		err := fn(ctx)
		p.post(func() {
			p.busy[key] = false
			if err != nil {
				p.errs[key] = err.Error()
			}
			if p.from == key {
				p.draw()
			}
		})
	}()
}

// askAgents is rpOpenPicker's findagents ask.
func (p *ServerPicker) askAgents() {
	p.load("agents", func(ctx context.Context) error {
		var out struct {
			Agents []NwFoundAgent `json:"agents"`
		}
		err := p.api.Post(ctx, "/api/repl/findagents", map[string]any{"host": ""}, &out)
		p.post(func() {
			p.foundDone = true
			if err != nil {
				p.found, p.foundErr = []NwFoundAgent{}, err.Error()
				return
			}
			p.found = out.Agents
			if p.mode.OnFound != nil {
				p.mode.OnFound(out.Agents)
			}
		})
		return nil
	})
}

// draw is rdPickDraw: the rows of the source tab.
func (p *ServerPicker) draw() {
	p.why.Text, p.rows = "", nil
	switch p.from {
	case "vm":
		if !p.vmDone {
			p.why.Text = "Reading the VMs of the server shown in Discovery…"
			p.load("vm", func(ctx context.Context) error {
				var out struct {
					Inventory *struct {
						Server string      `json:"server"`
						VMs    []pickSrvVM `json:"vms"`
					} `json:"inventory"`
				}
				err := p.api.Get(ctx, "/api/vmware/inventory", &out)
				p.post(func() {
					p.vmDone = true
					if err == nil && out.Inventory != nil {
						p.vms, p.vmServer = out.Inventory.VMs, out.Inventory.Server
						if p.vms == nil {
							p.vms = []pickSrvVM{}
						}
					}
				})
				return nil
			})
			break
		}
		if p.vms == nil {
			p.why.Text = "No virtualization platform is open in Discovery. Read one there, or use Active Directory."
			break
		}
		srv := p.vmServer
		if srv == "" {
			srv = "the server shown in Discovery"
		}
		p.why.Text = "VMs of " + srv + ". Windows VMs that are on can be read."
		for _, vm := range p.vms {
			os := vm.GuestOSRunning
			if os == "" {
				os = vm.GuestOS
			}
			var det []string
			for _, s := range []string{vm.IPAddress, vm.Host} {
				if s != "" {
					det = append(det, s)
				}
			}
			p.rows = append(p.rows, pickSrvRow{Name: rdNameForVM(vm), Label: vm.Name, OS: os, Detail: strings.Join(det, " · "), Off: p.vmWhy(vm), Source: "vm"})
		}
	case "host":
		if !p.hostDone {
			p.why.Text = "Reading recorded hosts…"
			if e := p.errs["host"]; e != "" {
				p.why.Text = e
				break
			}
			p.load("host", func(ctx context.Context) error {
				var out struct {
					Records []pickSrvHost `json:"records"`
				}
				err := p.api.Get(ctx, "/api/hostarchive", &out)
				if err == nil {
					p.post(func() { p.hosts, p.hostDone = out.Records, true })
				}
				return err
			})
			break
		}
		for _, r := range p.hosts {
			if r.Kind != "host" || r.Platform != "hyperv" {
				continue
			}
			n := r.HostName
			if n == "" && r.ManagementIP != "" {
				n = strings.SplitN(r.ManagementIP, "/", 2)[0]
			}
			if n == "" {
				n = r.Name
			}
			det := r.Server
			if r.Status == "removed" {
				det += " · removed"
			}
			off := ""
			if !rdNamePattern.MatchString(n) {
				off = "No name or address on record"
			}
			p.rows = append(p.rows, pickSrvRow{Name: n, Label: r.Name, OS: r.Version, Detail: det, Off: off, Source: "host"})
		}
		if len(p.rows) == 0 {
			p.why.Text = "No Hyper-V host is recorded yet. ESXi hosts run no Windows, so they are not listed."
		} else {
			p.why.Text = "Hyper-V hosts recorded on this computer."
		}
	case "read":
		if !p.readDone {
			p.why.Text = "Reading Discovery's Servers…"
			if e := p.errs["read"]; e != "" {
				p.why.Text = e
				break
			}
			p.load("read", func(ctx context.Context) error {
				var out struct {
					View struct {
						Servers []pickSrvRead `json:"servers"`
					} `json:"view"`
				}
				err := p.api.Get(ctx, "/api/remotediscovery", &out)
				if err == nil {
					p.post(func() { p.reads, p.readDone = out.View.Servers, true })
				}
				return err
			})
			break
		}
		for _, r := range p.reads {
			if r.Local {
				continue
			}
			label, os := r.Name, ""
			if r.Facts != nil {
				if r.Facts.Computer != "" {
					label = r.Facts.Computer
				}
				os = r.Facts.OS
			}
			det := ""
			if w := FmtWhen(r.ReadAt, time.Now(), false); w != "" {
				det = "Read " + w
			}
			p.rows = append(p.rows, pickSrvRow{Name: r.Name, Label: label, OS: os, Detail: det, Source: "read"})
		}
		if len(p.rows) > 0 {
			p.why.Text = "Servers listed in Discovery's Servers."
		} else {
			p.why.Text = "No other server is listed in Discovery yet."
		}
	case "agents":
		if !p.foundDone {
			p.why.Text = "Asking this network for installed agents…"
			p.askAgents()
			break
		}
		plat := p.platform()
		for _, a := range p.found {
			if a.Host == "" {
				continue
			}
			lx := a.OS == "linux"
			off := ""
			if plat == "windows" && lx {
				off = p.mode.LinuxWhy
				if off == "" {
					off = "A Linux server: pick Linux under The servers run to pair it over SSH"
				}
			} else if plat == "linux" && !lx {
				off = "A Windows server: pick Windows under The servers run to pair it"
			}
			label := a.Name
			if label == "" {
				label = a.Host
			}
			os := "Windows"
			if lx {
				os = "Linux"
			}
			p.rows = append(p.rows, pickSrvRow{Name: a.Host, Label: label, OS: os, Detail: fmt.Sprintf("Agent %s on port %d", a.Version, a.Port), Off: off, Source: "agent"})
		}
		switch {
		case p.foundErr != "":
			p.why.Text = p.foundErr
		case len(p.rows) > 0:
			p.why.Text = "Agents that answered on this network. Adding one pairs it; a current agent is not installed again."
		default:
			p.why.Text = "No agent answered on this network. Agents on another subnet answer to Find agents with the computer's name."
		}
	default: // ad
		if pickSrvDirCache == nil {
			p.why.Text = "Reading this computer's domain…"
			if e := p.errs["ad"]; e != "" {
				p.why.Text = e
				delete(p.errs, "ad")
				break
			}
			p.load("ad", func(ctx context.Context) error {
				var out pickSrvDir
				err := p.api.Post(ctx, "/api/remotediscovery", map[string]any{"action": "directory"}, &out)
				if err == nil {
					p.post(func() { pickSrvDirCache = &out })
				}
				return err
			})
			break
		}
		d := pickSrvDirCache
		more := ""
		if len(d.Computers) >= 5000 {
			more = " (first 5000)"
		}
		p.why.Text = "Enabled server computers of " + d.Domain + more + "."
		for _, c := range d.Computers {
			n := c.DNS
			if n == "" {
				n = c.Name
			}
			det := ""
			if w := FmtWhen(c.LastLogon, time.Now(), false); w != "" {
				det = "Signed in " + w
			}
			p.rows = append(p.rows, pickSrvRow{Name: n, Label: c.Name, OS: c.OS, Detail: det, Source: "ad"})
		}
	}
	p.renderList()
	p.relayout()
}

// note is rpPickMode.note: a found agent answers as this name.
func (p *ServerPicker) note(name string) string {
	for _, a := range p.found {
		if sameServer(a.Host, name) || sameServer(a.Name, name) || sameServer(a.DNS, name) {
			return "Agent installed"
		}
	}
	return ""
}

func (p *ServerPicker) inList(name string) string {
	if p.mode.InList == nil {
		return ""
	}
	return p.mode.InList(name)
}

func pickKey(n string) string { return strings.ToLower(strings.TrimSpace(n)) }

// shown is the rows Find leaves.
func (p *ServerPicker) shown() []pickSrvRow {
	q := pickKey(p.find.Value)
	var out []pickSrvRow
	for _, x := range p.rows {
		if q == "" || strings.Contains(strings.ToLower(x.Name+" "+x.Label+" "+x.OS+" "+x.Detail), q) {
			out = append(out, x)
		}
	}
	return out
}

// renderList is rdPickList.
func (p *ServerPicker) renderList() {
	p.list.Children = nil
	shown := p.shown()
	for _, x := range shown {
		x := x
		k := pickKey(x.Name)
		in := p.inList(x.Name)
		off := x.Off != "" || in != "" || x.Name == ""
		_, on := p.ticked[k]
		label := x.Label
		if label == "" {
			label = x.Name
		}
		cb := ui.NewCheckbox("", on && !off, func(v bool) { p.tick(k, x, v) })
		cb.Disabled = off
		if off {
			t := x.Off
			if t == "" {
				t = in + "."
			}
			if t == "." {
				t = "No name or address known"
			}
			cb.Tooltip = t
		}
		cbw := ui.HBox(0, cb)
		cbw.FixedW = 22
		tone := ui.ToneText
		if off {
			tone = ui.ToneMuted
		}
		nm := ui.Text(label, 12.5, ui.WeightSemibold, tone)
		nm.Shrink = true
		srv := ui.VBox(1, nm)
		if x.Name != "" && x.Name != x.Label {
			s := formHelp(x.Name)
			s.Shrink = true
			srv.Children = append(srv.Children, s)
		}
		srv.FixedW = pickSrvNameW
		osL := pickSrvCell(x.OS, pickSrvSystemW, false)
		osL.Tone, osL.Wrap, osL.Shrink = tone, true, false
		det := x.Detail
		if x.Off != "" {
			det = x.Off
		} else if in != "" {
			det = in
		}
		dl := formHelp(det)
		dl.Wrap = true
		dcell := ui.HBox(6)
		dcell.Align = ui.AlignCenter
		if n := p.note(x.Name); n != "" && !off {
			dcell.Children = append(dcell.Children, ui.NewChip(n, ui.ChipGood))
		}
		dcell.Children = append(dcell.Children, grow(dl))
		row := ui.HBox(10, cbw, srv, osL, grow(dcell))
		row.Align = ui.AlignCenter
		row.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{BorderW: 1, Border: x.Theme.Line, BorderSides: ui.Sides(false, false, true, false), Padding: ui.Insets{Top: 6, Right: 4, Bottom: 6, Left: 4}}
		}
		p.list.Children = append(p.list.Children, row)
	}
	if len(shown) == 0 && len(p.rows) > 0 {
		p.list.Children = append(p.list.Children, formHelp("Nothing matches."))
	}
	p.syncCount()
}

func (p *ServerPicker) tick(k string, x pickSrvRow, on bool) {
	if on {
		if _, had := p.ticked[k]; !had {
			p.order = append(p.order, k)
		}
		p.ticked[k] = x
	} else {
		delete(p.ticked, k)
	}
	p.renderList()
	p.relayout()
}

// syncCount is rdPickCount.
func (p *ServerPicker) syncCount() {
	n := len(p.ticked)
	p.add.Disabled = n == 0
	p.add.Text = "Add"
	if n > 1 {
		p.add.Text = fmt.Sprintf("Add %d servers", n)
	}
	p.add.Tooltip = ""
	p.count.Text = ""
	if n == 0 {
		p.count.Text = "Tick the servers to add."
		p.add.Tooltip = "Tick the servers to add first."
	}
}

// setAll is rdPickSet: every row Find shows that can be ticked.
func (p *ServerPicker) setAll(on bool) {
	for _, x := range p.shown() {
		k := pickKey(x.Name)
		if x.Off != "" || x.Name == "" || p.inList(x.Name) != "" {
			continue
		}
		if on {
			if _, had := p.ticked[k]; !had {
				p.order = append(p.order, k)
			}
			p.ticked[k] = x
		} else {
			delete(p.ticked, k)
		}
	}
	p.renderList()
	p.relayout()
}

// Ticked is the ticked names in the order they were ticked.
func (p *ServerPicker) Ticked() []string {
	var out []string
	for _, k := range p.order {
		if x, ok := p.ticked[k]; ok {
			out = append(out, x.Name)
		}
	}
	return out
}

// doAdd is rdPickAdd with a mode.
func (p *ServerPicker) doAdd() {
	names := p.Ticked()
	if len(names) == 0 {
		return
	}
	if p.mode.AddRows != nil {
		var rows []pickSrvRow
		for _, k := range p.order {
			if x, ok := p.ticked[k]; ok {
				rows = append(rows, x)
			}
		}
		p.mode.AddRows(rows)
	} else if p.mode.Add != nil {
		p.mode.Add(names)
	}
	p.Close()
}

// rpNamesIn is rpNamesIn: the names typed in a Servers field.
func rpNamesIn(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}

// rpSameName is rpSameName: full match, or first labels when one side
// has no domain, so app01.alpha.example and app01.beta.example stay two.
func rpSameName(a, b string) bool {
	a = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(a)), ".")
	b = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(b)), ".")
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	ip := regexp.MustCompile(`^[0-9.]+$`)
	if ip.MatchString(a) || ip.MatchString(b) {
		return false
	}
	if strings.Contains(a, ".") && strings.Contains(b, ".") {
		return false
	}
	return strings.SplitN(a, ".", 2)[0] == strings.SplitN(b, ".", 2)[0]
}

// rpPickAppend is rpPickMode.add: the names after what is typed.
func rpPickAppend(cur string, names []string) string {
	cur = strings.TrimSpace(cur)
	sep := ""
	if cur != "" && !regexp.MustCompile(`[\n,]\s*$`).MatchString(cur) {
		sep = ", "
	}
	return cur + sep + strings.Join(names, ", ")
}

// rpPickInList is rpPickMode.inList.
func rpPickInList(agents []RpAgentRow, typed, name string) string {
	for _, a := range agents {
		addr := regexp.MustCompile(`:[0-9]+$`).ReplaceAllString(a.Address, "")
		if rpSameName(a.Name, name) || rpSameName(addr, name) {
			return "Agent already added"
		}
	}
	for _, n := range rpNamesIn(typed) {
		if rpSameName(n, name) {
			return "Already in the list"
		}
	}
	return ""
}
