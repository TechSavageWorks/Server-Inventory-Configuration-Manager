package screens

import (
	"encoding/json"
	"fmt"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// ---- Write report… (vmReportOpen with dxRepStart): the selected object
// and what it holds, from the last read, as a web page, Word, PDF or
// Excel, written by /api/vmware/tree-report.

type vmRepCell struct {
	Text string `json:"text"`
	Link string `json:"link,omitempty"`
}

type vmRepRow struct {
	Cells []vmRepCell `json:"cells"`
}

type vmRepTable struct {
	ID      string     `json:"id"`
	Columns []string   `json:"columns"`
	Rows    []vmRepRow `json:"rows"`
}

type vmRepBlock struct {
	Kind  string      `json:"kind"`
	Table *vmRepTable `json:"table"`
}

type vmRepSection struct {
	ID     string       `json:"id"`
	Title  string       `json:"title"`
	Blocks []vmRepBlock `json:"blocks"`
}

type vmRepDoc struct {
	Title    string          `json:"title"`
	Subtitle string          `json:"subtitle"`
	Sections []*vmRepSection `json:"sections"`
}

func vmRepText(v any) vmRepCell {
	switch t := v.(type) {
	case vmRepCell:
		return t
	case nil:
		return vmRepCell{}
	case string:
		return vmRepCell{Text: t}
	case int:
		return vmRepCell{Text: fmt.Sprint(t)}
	case float64:
		return vmRepCell{Text: jvString(t)}
	}
	return vmRepCell{Text: fmt.Sprint(v)}
}

func (sec *vmRepSection) table(id string, cols []string, rows [][]any) {
	if len(rows) == 0 {
		return
	}
	t := &vmRepTable{ID: id, Columns: cols}
	for _, r := range rows {
		var row vmRepRow
		for _, c := range r {
			row.Cells = append(row.Cells, vmRepText(c))
		}
		t.Rows = append(t.Rows, row)
	}
	sec.Blocks = append(sec.Blocks, vmRepBlock{Kind: "table", Table: t})
}

func (sec *vmRepSection) facts(id string, rows [][2]any) {
	var keep [][]any
	for _, r := range rows {
		if vmRepText(r[1]).Text != "" {
			keep = append(keep, []any{r[0], r[1]})
		}
	}
	sec.table(id, []string{"Property", "Value"}, keep)
}

// treeReport is vmReportOpen's document.
func (s *VmPlatforms) treeReport(ref vmRef, data any) (vmRepDoc, string) {
	m := s.m
	title, _, _ := m.resolve(ref)
	inv := m.inv
	rel := m.relations()
	sc := m.scope(ref, data)
	doc := vmRepDoc{}
	section := func(id, t string) *vmRepSection {
		p := &vmRepSection{ID: id, Title: t}
		doc.Sections = append(doc.Sections, p)
		return p
	}
	link := func(t, l string) vmRepCell { return vmRepCell{Text: t, Link: l} }
	hosts := sc.hosts
	if ref.kind == "host" {
		hosts = []*vmHostN{data.(*vmHostN)}
	}
	vms := sc.vms
	if ref.kind == "vm" {
		vms = []jv{data.(jv)}
	}
	stores := sc.datastores
	if ref.kind == "datastore" {
		stores = []*vmDsN{data.(*vmDsN)}
	}
	nets := sc.networks
	if ref.kind == "network" {
		nets = []*vmNetN{data.(*vmNetN)}
	}
	clusters := sc.clusters
	if ref.kind == "cluster" {
		clusters = []*vmClN{data.(*vmClN)}
	}
	kind := m.kindLabel(ref, data)
	sel := section("selected", title)
	sel.facts("scope", [][2]any{{"Object type", kind}, {"Source", inv.s("server")}, {"Inventory read", m.readAt()}, {"Migration target", vmTargetName(m.tgt())}})
	switch ref.kind {
	case "switch":
		sw := data.(*vmSwitchD)
		sel.facts("switch", [][2]any{{"Switch", sw.name}, {"Datacenter", sw.datacenter}})
	case "folder":
		sel.facts("branch", [][2]any{{"Datacenter", data.(*vmFolderD).datacenter}})
	case "datacenter":
		dc, _ := data.(string)
		sel.facts("branch", [][2]any{{"Datacenter", dc}})
	}
	var lic []jv
	if ref.kind == "root" {
		lic = rel.licenses
	} else if ref.kind == "license" {
		lic = []jv{data.(jv)}
	}
	if len(lic) > 0 {
		var rows [][]any
		for _, l := range lic {
			rows = append(rows, []any{l.s("name"), l.s("edition"), l.s("used"), l.s("total"), l.s("expires")})
		}
		section("licenses", "Licenses").table("licenses", []string{"Name", "Edition", "Used", "Total", "Expires"}, rows)
	}
	if len(clusters) > 0 {
		var rows [][]any
		for _, c := range clusters {
			rows = append(rows, []any{c.name, c.cluster.s("datacenter"), len(c.hosts), c.vms})
		}
		section("clusters", "Clusters").table("clusters", []string{"Cluster", "Datacenter", "Hosts", "VMs"}, rows)
	}
	if len(hosts) > 0 {
		var rows [][]any
		for i, n := range hosts {
			h := n.h
			rows = append(rows, []any{link(h.s("name"), fmt.Sprintf("host-%d", i)), h.s("datacenter"), h.s("cluster"), vmJoin([]string{h.s("vendor"), h.s("model")}, " "), vmJoin([]string{h.s("version"), h.s("build")}, " "), h.s("cores"), formatBytesShort(h.n("memoryBytes"))})
		}
		section("hosts", "Hosts").table("hosts", []string{"Host", "Datacenter", "Cluster", "Hardware", "Version", "Cores", "Memory"}, rows)
	}
	if len(vms) > 0 {
		var rows [][]any
		for i, vm := range vms {
			r := m.readiness(vm)
			os := vm.s("guestOsRunning")
			if os == "" {
				os = vm.s("guestOs")
			}
			pw := vmPower(vm)
			if vm.b("template") {
				pw = "Template"
			}
			rows = append(rows, []any{link(vm.s("name"), fmt.Sprintf("vm-%d", i)), vm.s("host"), os, pw, vm.s("cpus"), vm.s("memoryMb"), vmStatusLabel(r.s("status"))})
		}
		section("vms", "Virtual machines and templates").table("vms", []string{"Name", "Host", "Guest OS", "Power", "vCPU", "Memory (MB)", "Readiness"}, rows)
	}
	if len(stores) > 0 {
		var rows [][]any
		for i, n := range stores {
			d := n.ds
			rows = append(rows, []any{link(d.s("name"), fmt.Sprintf("store-%d", i)), d.s("datacenter"), d.s("type"), formatBytesShort(d.n("capacityBytes")), formatBytesShort(d.n("freeBytes")), n.vmCount})
		}
		section("storage", m.words().datastores).table("storage", []string{"Name", "Datacenter", "Type", "Capacity", "Free", "VMs"}, rows)
	}
	if len(nets) > 0 {
		var rows [][]any
		for i, n := range nets {
			x := n.net
			rows = append(rows, []any{link(x.s("name"), fmt.Sprintf("net-%d", i)), x.s("datacenter"), x.s("switch"), x.s("vlan"), n.vmCount})
		}
		section("networks", m.words().networks).table("networks", []string{"Name", "Datacenter", "Switch", "VLAN", "VMs"}, rows)
	}
	for i, n := range hosts {
		h := n.h
		d := h.o("details")
		part := section(fmt.Sprintf("host-%d", i), h.s("name"))
		ip := d.s("managementIp")
		bios := h.s("bios")
		if bios == "" {
			bios = d.s("biosVersion")
		}
		part.facts(fmt.Sprintf("host-%d", i), [][2]any{{"Datacenter", h.s("datacenter")}, {"Cluster", h.s("cluster")}, {"Management IP", ip}, {"Vendor", h.s("vendor")}, {"Model", h.s("model")}, {"Serial number", d.s("serialNumber")},
			{"BIOS", bios}, {"Version", h.s("version")}, {"Build", h.s("build")}, {"State", vmHostState(h)}, {"CPU", h.s("cpuModel")}, {"Memory", formatBytesShort(h.n("memoryBytes"))}, {"VMs", len(n.vms)},
			{"Default gateway", d.s("defaultGateway")}, {"DNS servers", strings.Join(d.sa("dnsServers"), ", ")}, {"NTP servers", strings.Join(d.sa("ntpServers"), ", ")}, {"Health", d.s("overallStatus")}, {"Last boot", m.when(d.s("bootTime"))}})
		nics := d.a("physicalNics")
		if len(nics) == 0 {
			nics = d.a("pnics")
		}
		var rows [][]any
		for _, p := range nics {
			name := p.s("device")
			if name == "" {
				name = p.s("name")
			}
			sp := p.s("speedMb")
			if sp == "" {
				sp = p.s("speedMbps")
			}
			rows = append(rows, []any{name, p.s("mac"), sp, p.s("driver")})
		}
		part.table(fmt.Sprintf("host-nics-%d", i), []string{"Adapter", "MAC", "Speed (Mbps)", "Driver"}, rows)
	}
	for i, vm := range vms {
		r := m.readiness(vm)
		part := section(fmt.Sprintf("vm-%d", i), vm.s("name"))
		os := vm.s("guestOsRunning")
		if os == "" {
			os = vm.s("guestOs")
		}
		pw := vmPower(vm)
		if vm.b("template") {
			pw = "Template"
		}
		var ips []string
		for _, ip := range vmIpList(vm) {
			ips = append(ips, IPMaskText(ip))
		}
		part.facts(fmt.Sprintf("vm-%d", i), [][2]any{{"Host", vm.s("host")}, {"Datacenter", vm.s("datacenter")}, {"Folder", vm.s("folder")}, {"Guest OS", os}, {"Hostname", vm.s("guestHostName")}, {"Power", pw}, {"Firmware", vm.s("firmware")},
			{"vCPU", vm.s("cpus")}, {"Memory (MB)", vm.s("memoryMb")}, {"IP addresses", strings.Join(ips, ", ")}, {"Readiness", vmStatusLabel(r.s("status"))}, {"Hyper-V generation", r.s("generation")}})
		var dr, nr, fr [][]any
		for _, d := range vm.a("disks") {
			mode := d.s("rdm")
			if mode == "" {
				mode = d.s("mode")
			}
			dr = append(dr, []any{d.s("label"), d.s("datastore"), formatBytesShort(d.n("capacityBytes")), mode})
		}
		for _, n := range vm.a("nics") {
			var a []string
			for _, ip := range n.sa("ipAddresses") {
				a = append(a, IPMaskText(ip))
			}
			con := "No"
			if n.b("connected") {
				con = "Yes"
			}
			nr = append(nr, []any{n.s("label"), n.s("network"), n.s("mac"), con, strings.Join(a, ", ")})
		}
		for _, f := range r.a("findings") {
			fr = append(fr, []any{f.s("severity"), f.s("message"), f.s("action"), f.s("detail")})
		}
		part.table(fmt.Sprintf("disks-%d", i), []string{"Disk", "Datastore", "Capacity", "Mode"}, dr)
		part.table(fmt.Sprintf("nics-%d", i), []string{"Adapter", "Network", "MAC", "Connected", "IP addresses"}, nr)
		part.table(fmt.Sprintf("readiness-%d", i), []string{"Severity", "Finding", "Action", "Details"}, fr)
	}
	for i, n := range stores {
		d := n.ds
		part := section(fmt.Sprintf("store-%d", i), d.s("name"))
		part.facts(fmt.Sprintf("store-%d", i), [][2]any{{"Datacenter", d.s("datacenter")}, {"Type", d.s("type")}, {"Capacity", formatBytesShort(d.n("capacityBytes"))}, {"Free", formatBytesShort(d.n("freeBytes"))}, {"Mounted on", strings.Join(d.sa("hosts"), ", ")}})
		var rows [][]any
		for _, x := range n.disks {
			rows = append(rows, []any{x.vm.s("name"), x.disk.s("label"), formatBytesShort(x.disk.n("capacityBytes"))})
		}
		part.table(fmt.Sprintf("store-disks-%d", i), []string{"Virtual machine", "Disk", "Capacity"}, rows)
	}
	for i, n := range nets {
		x := n.net
		part := section(fmt.Sprintf("net-%d", i), x.s("name"))
		part.facts(fmt.Sprintf("net-%d", i), [][2]any{{"Datacenter", x.s("datacenter")}, {"Switch", x.s("switch")}, {"VLAN", x.s("vlan")}})
		var rows [][]any
		for _, y := range n.nics {
			con := "No"
			if y.nic.b("connected") {
				con = "Yes"
			}
			rows = append(rows, []any{y.vm.s("name"), y.nic.s("label"), y.nic.s("mac"), con})
		}
		part.table(fmt.Sprintf("net-nics-%d", i), []string{"Virtual machine", "Adapter", "MAC", "Connected"}, rows)
	}
	doc.Title = kind + " discovery: " + title
	doc.Subtitle = "Source: " + inv.s("server") + " · Inventory read " + m.readAt()
	return doc, title
}

// vmRepWin is the open Write report drawer (#dxRepDialog).
type vmRepWin struct {
	boxes   map[string]*ui.Checkbox
	formats []string
	go1     *ui.Button
	why     *ui.Label
	out     *ui.Box
	saved   *ui.Label
	busy    bool
	doc     vmRepDoc
}

// openTreeReport is vmReportOpen.
func (s *VmPlatforms) openTreeReport(ref vmRef, data any) {
	if s.ctx == nil || s.m.inv == nil {
		return
	}
	doc, title := s.treeReport(ref, data)
	w := &vmRepWin{boxes: map[string]*ui.Checkbox{}, formats: []string{"html", "docx", "pdf", "xlsx"}, doc: doc}
	names := map[string]string{"html": "Interactive web page (search, navigation and links)", "docx": "Word (contents, headings and tables)", "pdf": "PDF (contents, bookmarks and links)", "xlsx": "Excel (a worksheet for each table)"}
	kids := []ui.Widget{discHelp("Writes the selected " + strings.ToLower(s.m.kindLabel(ref, data)) + " from the last inventory read. Pick one or more formats.")}
	for _, f := range w.formats {
		cb := ui.NewCheckbox(names[f], false, func(bool) { w.sync() })
		w.boxes[f] = cb
		kids = append(kids, cb)
	}
	all := ui.SecondaryButton("Select all", "", func() {
		for _, cb := range w.boxes {
			cb.Checked = true
		}
		w.sync()
	})
	w.go1 = ui.PrimaryButton("Write report", func() { s.writeTreeReport(w) })
	w.why = formHelp("")
	row := vmRow(all, w.go1, w.why, ui.Spacer())
	w.out = ui.VBox(8)
	w.saved = formHelp("")
	kids = append(kids, row, w.out, w.saved)
	closeBtn := ui.SecondaryButton("Close", "", nil)
	dr := ui.NewDrawer("Write report: "+title, ui.VBox(10, kids...), closeBtn)
	closeBtn.OnClick = dr.Open(s.ctx)
	w.sync()
}

func (w *vmRepWin) picked() []string {
	var out []string
	for _, f := range w.formats {
		if w.boxes[f].Checked {
			out = append(out, f)
		}
	}
	return out
}

func (w *vmRepWin) sync() {
	n := len(w.picked())
	w.go1.Disabled = w.busy || n == 0
	switch {
	case w.busy:
		w.why.Text = "Writing…"
	case n == 0:
		w.why.Text = "Pick at least one format."
	default:
		w.why.Text = ""
	}
}

// writeTreeReport is dxRepWrite with a document.
func (s *VmPlatforms) writeTreeReport(w *vmRepWin) {
	formats := w.picked()
	if len(formats) == 0 || w.busy {
		return
	}
	w.busy = true
	w.sync()
	w.out.Children = nil
	body := map[string]any{"title": w.doc.Title, "subtitle": w.doc.Subtitle, "sections": w.doc.Sections, "formats": formats}
	go func() {
		var raw json.RawMessage
		err := discPost(s.api, "/api/vmware/tree-report", body, &raw)
		s.onUI(func() {
			w.busy = false
			w.sync()
			w.out.Children = nil
			if err != nil {
				e := ui.Text(err.Error(), 12.5, ui.WeightNormal, ui.ToneBad)
				e.Wrap = true
				w.out.Children = []ui.Widget{e}
				s.relayout()
				return
			}
			var out struct {
				Files []struct {
					Format   string `json:"format"`
					Name     string `json:"name"`
					OpenKind string `json:"openKind"`
				} `json:"files"`
				Error any `json:"error"`
			}
			discJSON(raw, &out)
			if out.Error != nil && out.Error != "" {
				w.out.Children = append(w.out.Children, vmWarnBox(discHelp(fmt.Sprint(msgText(out.Error)))))
			}
			w.out.Children = append(w.out.Children, discHelp("Wrote "+plural(len(out.Files), "file")+"."))
			names := map[string]string{"html": "Web page", "docx": "Word", "pdf": "PDF", "xlsx": "Excel"}
			for i, f := range out.Files {
				kind := f.OpenKind
				if kind == "" {
					kind = fmt.Sprintf("statusreport:%d", i)
				}
				nm := names[f.Format]
				if nm == "" {
					nm = f.Format
				}
				open := ui.SecondaryButton("Open", "", func() { s.openKind(kind) })
				save := ui.SecondaryButton("Save as…", "", func() { s.saveCopy(kind, w.saved) })
				fn := formHelp(f.Name)
				fn.Shrink = true
				line := vmRow(ui.Text(nm, 12.5, ui.WeightSemibold, ui.ToneText), grow(fn), open, save)
				w.out.Children = append(w.out.Children, line)
			}
			s.relayout()
		})
	}()
}

// saveCopy is rcSave: Windows asks where, the server copies.
func (s *VmPlatforms) saveCopy(kind string, status *ui.Label) {
	status.Text = "Choose where to save the copy…"
	s.relayout()
	go func() {
		var raw json.RawMessage
		err := discPost(s.api, "/api/report/savecopy", map[string]any{"kind": kind}, &raw)
		s.onUI(func() {
			if err != nil {
				status.Text = err.Error()
			} else {
				var r struct {
					Path      string `json:"path"`
					Cancelled bool   `json:"cancelled"`
				}
				discJSON(raw, &r)
				if r.Cancelled {
					status.Text = "Nothing was saved."
				} else {
					status.Text = "Saved a copy to " + r.Path + "."
				}
			}
			s.relayout()
		})
	}()
}

type vmCopyItem struct{ kind, title, what string }

// reportCopies is rcVmwareItems.
func (s *VmPlatforms) reportCopies() []vmCopyItem {
	v := s.st
	var out []vmCopyItem
	if v.s("reportPath") != "" {
		out = append(out, vmCopyItem{"vmwarereport", "Readiness report", "Web page"})
	}
	if v.s("discoveryPath") != "" {
		out = append(out, vmCopyItem{"vmwarediscovery", "Discovery report", "Web page"})
	}
	if v.s("reportDocxPath") != "" {
		out = append(out, vmCopyItem{"vmwarereportdocx", "Discovery and readiness report", "Word"})
	}
	if v.s("reportPdfPath") != "" {
		out = append(out, vmCopyItem{"vmwarereportpdf", "Discovery and readiness report", "PDF"})
	}
	return out
}

// openSaveCopies is rcOpen.
func (s *VmPlatforms) openSaveCopies(items []vmCopyItem) {
	if s.ctx == nil {
		return
	}
	status := formHelp("")
	var rows []ui.Widget
	for _, it := range items {
		kind := it.kind
		rows = append(rows, vmRow(ui.Text(it.title, 12.5, ui.WeightSemibold, ui.ToneText), formHelp(it.what), ui.Spacer(), ui.SecondaryButton("Save as…", "", func() { s.saveCopy(kind, status) })))
	}
	rows = append(rows, status)
	closeBtn := ui.SecondaryButton("Close", "", nil)
	dr := ui.NewDrawer("Save a copy of the reports", ui.VBox(10, rows...), closeBtn)
	closeBtn.OnClick = dr.Open(s.ctx)
}
