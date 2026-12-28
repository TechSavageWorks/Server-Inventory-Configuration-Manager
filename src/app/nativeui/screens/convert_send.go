package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Send to a host and create the VM (#cvSend, renderConvertSend and
// cvSend*), the page's fold, opens as a right-side drawer (rule 330). The
// page's typed name confirmation is a tick box that sends the name (rule 55).

// CvChoice is vmTargetChoice.
type CvChoice struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

// CvSend is convertSendState.
type CvSend struct {
	Platforms []CvChoice `json:"platforms"`
	Platform  string     `json:"platform"`
	Server    string     `json:"server"`
	User      string     `json:"user"`
	Node      string     `json:"node"`
	Connected bool       `json:"connected"`
	Version   string     `json:"version"`
	Inventory *struct {
		Version  string     `json:"version"`
		Networks []CvChoice `json:"networks"`
		Storages []CvChoice `json:"storages"`
	} `json:"inventory"`
	VSphere *struct {
		Datacenters []string   `json:"datacenters"`
		Computes    []CvChoice `json:"computes"`
		Datastores  []CvChoice `json:"datastores"`
		Networks    []CvChoice `json:"networks"`
	} `json:"vsphere"`
	Switches    []CvChoice `json:"switches"`
	Certificate *struct {
		Thumbprint string `json:"thumbprint"`
	} `json:"certificate"`
	HyperVHere bool   `json:"hyperVHere"`
	Stage      string `json:"stage"`
	Done       int64  `json:"done"`
	Total      int64  `json:"total"`
}

// cvGuest is a guest operating system choice: value, words, Windows.
type cvGuest struct {
	v, t string
	win  bool
}

var cvSendGuests = map[string][]cvGuest{
	"vsphere": {{"windows2019srvNext_64Guest", "Windows Server 2022 or later", true}, {"windows2019srv_64Guest", "Windows Server 2019", true}, {"windows9Server64Guest", "Windows Server 2016", true},
		{"windows11_64Guest", "Windows 11", true}, {"windows9_64Guest", "Windows 10", true}, {"rhel9_64Guest", "Red Hat Enterprise Linux 9", false}, {"ubuntu64Guest", "Ubuntu Linux", false},
		{"otherLinux64Guest", "Other Linux", false}, {"otherGuest64", "Other", false}},
	"other": {{"Microsoft Windows Server 2022", "Windows Server 2022 or later", true}, {"Microsoft Windows 11", "Windows 11", true}, {"Microsoft Windows Server 2019", "Windows Server 2019, 2016 or Windows 10", true},
		{"Microsoft Windows Server 2012 R2", "Older Windows", true}, {"", "Linux or other", false}},
}

var cvSendBuses = map[string][]ui.Option{
	"vsphere": {{Value: "lsilogicsas", Text: "LSI Logic SAS"}, {Value: "pvscsi", Text: "VMware Paravirtual"}},
	"kvm":     {{Value: "virtio", Text: "VirtIO (needs VirtIO drivers)"}, {Value: "scsi", Text: "SCSI"}, {Value: "sata", Text: "SATA"}, {Value: "ide", Text: "IDE"}},
}

var cvSendNICs = map[string][]ui.Option{
	"vsphere": {{Value: "vmxnet3", Text: "VMXNET 3"}, {Value: "e1000e", Text: "E1000E"}},
	"kvm":     {{Value: "virtio", Text: "VirtIO"}, {Value: "e1000", Text: "E1000"}},
}

type cvSendWin struct {
	c     *Convert
	d     *ui.Drawer
	close func()
	body  *ui.Box
	row   ui.Widget
	sum   *ui.Label

	path, server, user, pass, node *ui.TextField
	name, cpus, mem, vlan, folder  *ui.TextField
	browse, fBrowse                *ui.Button
	platform, guest, firmware      *ui.Select
	dc, compute, storage, imp      *ui.Select
	network, bus, nic              *ui.Select
	secure, tpm, thick, start      *ui.Checkbox
	tick                           *ui.ConfirmTick
	connect, forget, trust, goB    *ui.Button
	openJobs                       *ui.Button
	hint, status, certText         *ui.Label
	userL, passL, storL, netL      *ui.Label
	foldL, foldHint                *ui.Label
	connBox, nodeF, cert, vm, run  *ui.Box
	dcF, compF, storF, impF        *ui.Box
	vlanF, busF, nicF              ui.Widget
	runDot                         *statusDot
	runTitle, runMsg               *ui.Label
	bar                            *liveBar

	built, pathEdited, nameEdited bool
	bootSet                       bool
	auto                          cvSendAuto
	choicesKey, lastResult, thumb string
}

// cvSendAuto is what the panel offers by itself. A field a person changed
// stays.
type cvSendAuto struct {
	path, folder   string
	converted      bool
	target, source string // the result and the source seen last
}

// guess is cvSendGuess: the disk to send follows what was chosen or converted
// last, so a finished conversion replaces its original (rule 532).
func (s *cvSendWin) guess(st *CvState) {
	target, from, source := "", "", strings.TrimSpace(s.c.source.Value)
	if r := st.Convert.Result; r != nil {
		target = r.Target
		if r.Source != nil {
			from = r.Source.Path
		}
	}
	a := &s.auto
	switch {
	case target != "" && target != a.target:
		a.path, a.converted = target, true
	case source != "" && source != a.source && !(target != "" && strings.EqualFold(from, source)):
		a.path, a.converted = source, false
	}
	a.target, a.source = target, source
}

// fill names the disk to send, its folder and the new VM.
func (s *cvSendWin) fill(st *CvState) {
	trim := func(f *ui.TextField) string { return strings.TrimSpace(f.Value) }
	sending := st.Convert.Running && st.Convert.Task == "send"
	if !sending {
		s.guess(st)
		if had := trim(s.path); s.auto.path != "" && !s.pathEdited && had != s.auto.path {
			s.path.SetValue(s.auto.path)
			if had != "" && !s.auto.converted && !s.nameEdited {
				s.name.SetValue("")
			}
		}
	}
	path := trim(s.path)
	if now := trim(s.folder); !sending && (now == "" || now == s.auto.folder) {
		if i := strings.LastIndex(path, `\`); i > 0 && path[:i] != now {
			s.folder.SetValue(path[:i])
			s.auto.folder = path[:i]
		}
	}
	if !s.nameEdited && trim(s.name) == "" {
		base := path[strings.LastIndex(path, `\`)+1:]
		if i := strings.LastIndex(base, "."); i > 0 {
			base = base[:i]
		}
		base = strings.TrimSuffix(strings.TrimSuffix(base, "-flat"), "-FLAT")
		base = cvNameBad.ReplaceAllString(base, "-")
		if len(base) > 63 {
			base = base[:63]
		}
		if base != "" {
			s.name.SetValue(base)
		}
	}
}

func cvSel(w float64) *ui.Select {
	s := ui.NewSelect(nil, "", nil)
	s.PageLook = true
	return s
}

func cvField(label string, w ui.Widget) (*ui.Box, *ui.Label) {
	l := ui.Text(label, 12, ui.WeightSemibold, ui.ToneText)
	b := ui.VBox(4, l, w)
	b.Grow = 1
	return b, l
}

func newCvSend(c *Convert) *cvSendWin {
	s := &cvSendWin{c: c}
	re := func(string) { c.render(); c.relayout() }
	s.path = formInput(`E:\Converted\server.vhdx`, 0)
	s.path.OnChange = func(string) { s.pathEdited = true; re("") }
	s.browse = ui.SecondaryButton("Browse…", "", func() { s.doBrowse("source") })
	s.platform = cvSel(0)
	s.platform.OnChange = func(string) { s.say("", false); re("") }
	s.hint = formHelp("")
	s.hint.Wrap = true
	s.server = formInput("vcenter.example.com", 0)
	s.user = formInput("", 0)
	s.pass = formInput("", 0)
	s.pass.Password = true
	s.node = formInput("", 0)
	s.connect = ui.SecondaryButton("Connect", "", func() { s.doConnect("") })
	s.forget = ui.SecondaryButton("Forget", "", s.doForget)
	s.trust = ui.SecondaryButton("Trust this certificate", "", func() { s.doConnect(s.thumb) })
	s.status = formHelp("")
	s.status.Wrap, s.status.Hidden = true, true
	s.certText = formHelp("")
	s.certText.Wrap = true
	s.cert = ui.VBox(6, s.certText, ui.HBox(0, s.trust, ui.Spacer()))
	s.cert.Hidden = true

	sf, _ := cvField("Server", s.server)
	uf, ul := cvField("User name", s.user)
	pf, pl := cvField("Password", s.pass)
	nf, _ := cvField("Node (optional)", s.node)
	s.userL, s.passL, s.nodeF = ul, pl, nf
	s.connBox = ui.HBox(12, sf, uf, pf, nf)
	s.connBox.Align = ui.AlignEnd

	s.name = formInput("", 0)
	s.name.OnChange = func(v string) {
		// maxlength="63", as the page's field has.
		if r := []rune(v); len(r) > 63 {
			s.name.SetValue(string(r[:63]))
		}
		s.nameEdited = true
		re("")
	}
	s.guest = cvSel(0)
	s.cpus = formInput("", 0)
	s.cpus.SetValue("2")
	s.mem = formInput("", 0)
	s.mem.SetValue("4")
	s.firmware = ui.NewSelect([]ui.Option{{Value: "bios", Text: "BIOS"}, {Value: "uefi", Text: "UEFI"}}, "bios", re)
	s.firmware.PageLook = true
	s.dc, s.compute, s.storage, s.imp, s.network, s.bus, s.nic = cvSel(0), cvSel(0), cvSel(0), cvSel(0), cvSel(0), cvSel(0), cvSel(0)
	s.vlan = formInput("", 0)
	s.vlan.SetValue("0")
	nameF, _ := cvField("New VM name", s.name)
	guestF, _ := cvField("Guest operating system", s.guest)
	cpuF, _ := cvField("Virtual CPUs", s.cpus)
	memF, _ := cvField("Memory (GiB)", s.mem)
	fwF, _ := cvField("Firmware", s.firmware)
	s.dcF, _ = cvField("Datacenter", s.dc)
	s.compF, _ = cvField("Cluster or host", s.compute)
	s.storF, s.storL = cvField("Storage", s.storage)
	s.impF, _ = cvField("Upload to (Import storage)", s.imp)
	netF, netL := cvField("Network", s.network)
	s.netL = netL
	vf, _ := cvField("VLAN (0 for none)", s.vlan)
	bf, _ := cvField("Disk controller", s.bus)
	nicF, _ := cvField("Network adapter", s.nic)
	s.vlanF, s.busF, s.nicF = vf, bf, nicF
	cells := []ui.Widget{nameF, guestF, cpuF, memF, fwF, s.dcF, s.compF, s.storF, s.impF, netF, vf, bf, nicF}
	for _, w := range cells {
		w.Base().FixedW = 228
		w.Base().Grow = 0
	}
	grid := ui.HBox(12, cells...)
	grid.Wrap = true
	s.secure = ui.NewCheckbox("Secure Boot", false, nil)
	s.secure.ColorFn = tickInk("#334156")
	s.tpm = ui.NewCheckbox("Virtual TPM", false, nil)
	s.tpm.ColorFn = tickInk("#334156")
	s.thick = ui.NewCheckbox("Thick provision the disk (eager zeroed); thin when unticked", false, nil)
	s.thick.ColorFn = tickInk("#334156")
	s.folder = formInput(`E:\Converted`, 0)
	s.folder.OnChange = re
	s.fBrowse = ui.SecondaryButton("Choose folder…", "", func() { s.doBrowse("folder") })
	s.foldL = ui.Text("Folder for the converted file", 12, ui.WeightSemibold, ui.ToneText)
	s.foldHint = formHelp("")
	s.foldHint.Wrap = true
	fRow := ui.HBox(8, grow(s.folder), s.fBrowse)
	fRow.Align = ui.AlignCenter
	s.start = ui.NewCheckbox("Start the new VM when it is created", false, nil)
	s.start.ColorFn = tickInk("#334156")
	s.tick = ui.NewConfirmTick("I understand the new VM is created on the destination", func(bool) { re("") })
	s.goB = ui.PrimaryButton("Send and create the VM", func() {
		n := strings.TrimSpace(s.name.Value)
		cfmAsk(s.c.ctx, "Send and create "+n, []string{"The converted disk is uploaded under a new name and the VM " + n + " is created on the destination. Nothing that already exists there is changed."}, "Send and create the VM", s.doSend)
	})
	// Help > Settings' typed confirmations show the page's field instead
	// of the tick box (cfmBox).
	s.tick.TypedLabel = "Type the new VM's name again to confirm"
	s.vm = ui.VBox(10, grid, s.secure, s.tpm, s.thick, ui.VBox(4, s.foldL, fRow), s.foldHint, s.start, s.tick, ui.HBox(0, s.goB, ui.Spacer()))
	s.vm.Hidden = true

	s.runTitle = bodyText("Sending", 14, ui.WeightBold, "#1b2942")
	s.runMsg = formHelp("")
	s.runMsg.Wrap = true
	s.runDot, s.bar = &statusDot{}, &liveBar{}
	s.openJobs = ui.SecondaryButton("Open in Jobs", "", func() {
		// Jobs opens behind the panel, so the panel goes first (T42).
		if s.close != nil {
			s.d.OnClose()
		}
		if c.OpenJobs != nil {
			c.OpenJobs()
		}
	})
	s.run = ui.VBox(8, runHead(s.runDot, s.runTitle, s.runMsg, nil), s.bar, ui.HBox(0, s.openJobs, ui.Spacer()))
	s.run.Hidden, s.run.Bleed = true, 4

	intro := formHelp("Converts the disk to the destination's format, uploads it and creates a new VM from it. An image or VM name that is already used there stops the send before anything is uploaded, and nothing on the destination is replaced. The new VM stays off unless you tick Start. For a Windows disk moving to another hypervisor, run the fix-ups above on a VHDX first and send that VHDX.")
	intro.Wrap = true
	pRow := ui.HBox(8, grow(s.path), s.browse)
	pRow.Align = ui.AlignCenter
	plF, _ := cvField("Destination", s.platform)
	plF.Grow = 0
	plF.FixedW = 260
	plRow := ui.HBox(12, plF, grow(s.hint))
	plRow.Align = ui.AlignEnd
	acts := ui.HBox(8, s.connect, s.forget, ui.Spacer())
	s.body = ui.VBox(10, intro, formField("Disk to send", pRow), plRow, s.connBox, acts, s.cert, s.status, s.vm, s.run)
	s.sum = formHelp("Optional: ESXi or vCenter, Hyper-V, Proxmox VE, Nutanix AHV, Scale HyperCore")
	s.row = newFoldRow("Send to a host and create the VM", s.sum, s.open)
	return s
}

func (s *cvSendWin) open() {
	c := s.c
	if c.ctx == nil || s.close != nil {
		return
	}
	s.d = ui.NewDrawer("Send to a host and create the VM", s.body)
	s.d.Width = ui.DrawerWide + 80
	s.close = s.d.Open(c.ctx)
	s.d.OnClose = func() {
		cl := s.close
		s.close = nil
		if cl != nil {
			cl()
		}
	}
}

func (s *cvSendWin) say(t string, bad bool) {
	s.status.Text, s.status.Tone = t, ui.ToneMuted
	s.status.Hidden = t == ""
	if bad {
		s.status.Tone = ui.ToneBad
	}
}

func cvChoiceOpts(list []CvChoice, blank string) []ui.Option {
	var out []ui.Option
	if blank != "" {
		out = append(out, ui.Option{Value: "", Text: blank})
	}
	for _, c := range list {
		t := c.Name
		if c.Detail != "" {
			t += " (" + c.Detail + ")"
		}
		out = append(out, ui.Option{Value: c.ID, Text: t})
	}
	return out
}

// cvFill is cvSendFill: new options, keeping the value when it is still one.
func cvFill(s *ui.Select, opts []ui.Option) {
	old := s.Value
	s.Options = opts
	s.Value = ""
	if len(opts) > 0 {
		s.Value = opts[0].Value
	}
	for _, o := range opts {
		if o.Value == old && old != "" {
			s.Value = old
		}
	}
}

func (s *cvSendWin) guestKey() string {
	if s.platform.Value == "vsphere" {
		return "vsphere"
	}
	return "other"
}

func (s *cvSendWin) guestWindows() bool {
	for _, g := range cvSendGuests[s.guestKey()] {
		if g.v == s.guest.Value {
			return g.win
		}
	}
	return false
}

// renderChoices is cvSendRenderChoices.
func (s *cvSendWin) renderChoices(send *CvSend) {
	p := send.Platform
	ver := ""
	if send.Inventory != nil {
		ver = send.Inventory.Version
	}
	var dcs []string
	if send.VSphere != nil {
		dcs = send.VSphere.Datacenters
	}
	key := fmt.Sprintf("%s|%s|%s|%v|%d", p, send.Server, ver, dcs, len(send.Switches))
	if key == s.choicesKey {
		return
	}
	s.choicesKey = key
	var g []ui.Option
	for _, x := range cvSendGuests[s.guestKey()] {
		g = append(g, ui.Option{Value: x.v, Text: x.t})
	}
	cvFill(s.guest, g)
	k := "kvm"
	if p == "vsphere" {
		k = "vsphere"
	}
	cvFill(s.bus, cvSendBuses[k])
	cvFill(s.nic, cvSendNICs[k])
	switch p {
	case "vsphere":
		vs := send.VSphere
		if vs == nil {
			vs = &struct {
				Datacenters []string   `json:"datacenters"`
				Computes    []CvChoice `json:"computes"`
				Datastores  []CvChoice `json:"datastores"`
				Networks    []CvChoice `json:"networks"`
			}{}
		}
		var d []ui.Option
		for _, x := range vs.Datacenters {
			d = append(d, ui.Option{Value: x, Text: x})
		}
		cvFill(s.dc, d)
		blank := "The only cluster or host"
		if len(vs.Computes) > 1 {
			blank = ""
		}
		cvFill(s.compute, cvChoiceOpts(vs.Computes, blank))
		cvFill(s.storage, cvChoiceOpts(vs.Datastores, ""))
		cvFill(s.network, cvChoiceOpts(vs.Networks, "Not connected"))
	case "hyperv":
		cvFill(s.network, cvChoiceOpts(send.Switches, "Not connected"))
	default:
		var st, nw []CvChoice
		if send.Inventory != nil {
			st, nw = send.Inventory.Storages, send.Inventory.Networks
		}
		blank := ""
		if p == "nutanix" {
			blank = "The cluster's default"
		}
		cvFill(s.storage, cvChoiceOpts(st, blank))
		cvFill(s.imp, cvChoiceOpts(st, ""))
		cvFill(s.network, cvChoiceOpts(nw, "Not connected"))
	}
}

func (s *cvSendWin) post(path string, body any, then func(raw json.RawMessage, err error)) {
	c := s.c
	c.pending = true
	c.render()
	c.relayout()
	api := c.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var out json.RawMessage
		err := api.Post(ctx, path, body, &out)
		c.onUI(func() {
			c.pending = false
			then(out, err)
			c.render()
			c.relayout()
			go c.load()
		})
	}()
}

// doConnect is cvSendConnect; the password is cleared once sent.
func (s *cvSendWin) doConnect(thumb string) {
	p := s.platform.Value
	dc := ""
	if p == "vsphere" && len(s.dc.Options) > 0 {
		dc = s.dc.Value
	}
	body := map[string]any{"platform": p, "server": strings.TrimSpace(s.server.Value), "user": strings.TrimSpace(s.user.Value), "password": s.pass.Value,
		"node": strings.TrimSpace(s.node.Value), "thumbprint": thumb, "datacenter": dc}
	s.pass.SetValue("")
	if p == "hyperv" {
		s.say("Checking this computer…", false)
	} else {
		s.say("Connecting…", false)
	}
	s.post("/api/convert/connect", body, func(raw json.RawMessage, err error) {
		if err != nil {
			s.say(err.Error(), true)
			return
		}
		var out struct {
			Send struct {
				Version string `json:"version"`
			} `json:"send"`
		}
		_ = readJSON(raw, &out)
		t := "Connected"
		if out.Send.Version != "" {
			t += " to " + out.Send.Version
		}
		s.say(t+".", false)
		s.choicesKey = ""
	})
}

func (s *cvSendWin) doForget() {
	s.post("/api/convert/forget", map[string]any{}, func(_ json.RawMessage, err error) {
		if err != nil {
			s.say(err.Error(), true)
		} else {
			s.say("Forgotten. The password was cleared from memory.", false)
		}
		s.choicesKey = ""
	})
}

// doBrowse is cvSendBrowse.
func (s *cvSendWin) doBrowse(kind string) {
	k, cur := "source", s.path.Value
	if kind == "folder" {
		k, cur = "folder", s.folder.Value
	}
	s.post("/api/convert/browse", map[string]any{"kind": k, "current": strings.TrimSpace(cur)}, func(raw json.RawMessage, err error) {
		if err != nil {
			s.c.say(err.Error())
			return
		}
		var out struct {
			Selected bool   `json:"selected"`
			Path     string `json:"path"`
		}
		_ = readJSON(raw, &out)
		if !out.Selected {
			return
		}
		if kind == "folder" {
			s.folder.SetValue(out.Path)
		} else {
			s.path.SetValue(out.Path)
			s.pathEdited = true
		}
	})
}

// doSend is cvSendGo.
func (s *cvSendWin) doSend() {
	p := s.platform.Value
	name := strings.TrimSpace(s.name.Value)
	cpus, _ := strconv.Atoi(strings.TrimSpace(s.cpus.Value))
	mem, _ := strconv.ParseFloat(strings.TrimSpace(s.mem.Value), 64)
	vlan, _ := strconv.Atoi(strings.TrimSpace(s.vlan.Value))
	pick := func(on bool, v string) string {
		if on {
			return v
		}
		return ""
	}
	if p == "vsphere" {
		vlan = 0
	}
	spec := map[string]any{"platform": p, "name": name, "cpus": cpus, "memoryMiB": int(math.Round(mem * 1024)), "firmware": s.firmware.Value,
		"secureBoot": s.secure.Checked, "tpm": p != "vsphere" && s.tpm.Checked, "windows": s.guestWindows(), "guestOs": s.guest.Value,
		"storage": pick(p != "hyperv" && p != "scale", s.storage.Value), "importStorage": pick(p == "proxmox", s.imp.Value), "network": s.network.Value,
		"vlan": vlan, "bus": pick(p != "vsphere" && p != "hyperv", s.bus.Value), "nic": pick(p != "hyperv", s.nic.Value),
		"controller": pick(p == "vsphere", s.bus.Value), "datacenter": pick(p == "vsphere", s.dc.Value), "compute": pick(p == "vsphere", s.compute.Value),
		"folder": strings.TrimSpace(s.folder.Value), "thick": p == "vsphere" && s.thick.Checked, "start": s.start.Checked}
	s.say("", false)
	confirm := s.tick.Value()
	if ui.ConfirmStyle == "none" {
		confirm = name
	}
	s.post("/api/convert/send", map[string]any{"source": strings.TrimSpace(s.path.Value), "confirm": confirm, "spec": spec}, func(_ json.RawMessage, err error) {
		if err != nil {
			s.say(err.Error(), true)
			return
		}
		s.tick.Checked = false
	})
}

var cvNameBad = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// render is renderConvertSend.
func (s *cvSendWin) render(st *CvState, busy, elsewhere bool) {
	cv := st.Convert
	send := &cv.Send
	if !s.built && len(send.Platforms) > 0 {
		s.built = true
		var o []ui.Option
		for _, p := range send.Platforms {
			o = append(o, ui.Option{Value: p.ID, Text: p.Name})
		}
		s.platform.Options = o
		s.platform.Value = send.Platforms[0].ID
		if send.Platform != "" {
			s.platform.Value = send.Platform
		}
		if send.Server != "" {
			s.server.SetValue(send.Server)
			s.user.SetValue(send.User)
			s.node.SetValue(send.Node)
		}
	}
	p := s.platform.Value
	s.hint.Text = ""
	for _, x := range send.Platforms {
		if x.ID == p {
			s.hint.Text = x.Detail
		}
	}
	connected := send.Connected && send.Platform == p
	running := cv.Running && cv.Task == "send"
	s.connBox.Hidden, s.forget.Hidden = p == "hyperv", p == "hyperv"
	s.nodeF.Hidden = p != "proxmox"
	s.userL.Text, s.passL.Text = "User name", "Password"
	if p == "proxmox" {
		s.userL.Text, s.passL.Text = "API token ID (user@realm!token)", "Token secret"
	}
	s.server.Placeholder = map[string]string{"vsphere": "vcenter.example.com", "proxmox": "pve.example.com", "nutanix": "prism-central.example.com", "scale": "hypercore.example.com"}[p]
	switch {
	case p == "hyperv":
		s.connect.Text = "Check this computer"
	case connected:
		s.connect.Text = "Reconnect"
	default:
		s.connect.Text = "Connect"
	}
	s.cert.Hidden = true
	if send.Certificate != nil && send.Platform == p {
		s.cert.Hidden = false
		s.thumb = send.Certificate.Thumbprint
		s.certText.Text = "The server's certificate is not trusted by Windows. Trust it only if this SHA-256 thumbprint matches the one the server shows: " + s.thumb
	}
	if p == "hyperv" && !send.HyperVHere && s.status.Text == "" {
		s.say("This computer is not a Hyper-V host. Run the application on the Hyper-V host to send a disk there.", false)
	}
	s.fill(st)
	if !s.bootSet && s.c.info != nil && s.c.boot != nil {
		s.bootSet = true
		s.firmware.Value = "bios"
		if strings.HasPrefix(cvBootText(s.c.boot), "UEFI") {
			s.firmware.Value = "uefi"
		}
	}
	s.vm.Hidden = !connected
	if connected {
		s.renderChoices(send)
		s.dcF.Hidden, s.compF.Hidden = p != "vsphere", p != "vsphere"
		s.storF.Hidden = !(p == "vsphere" || p == "proxmox" || p == "nutanix")
		s.impF.Hidden = p != "proxmox"
		s.vlanF.Base().Hidden = p == "vsphere"
		s.busF.Base().Hidden, s.nicF.Base().Hidden = p == "hyperv", p == "hyperv"
		s.tpm.Hidden, s.thick.Hidden = p == "vsphere", p != "vsphere"
		s.storL.Text = map[string]string{"vsphere": "Datastore", "nutanix": "Storage container"}[p]
		if s.storL.Text == "" {
			s.storL.Text = "Storage for the VM"
		}
		s.netL.Text = map[string]string{"hyperv": "Virtual switch", "scale": "Network (VLAN)"}[p]
		if s.netL.Text == "" {
			s.netL.Text = "Network"
		}
		s.foldL.Text = "Folder for the converted file"
		switch p {
		case "hyperv":
			s.foldL.Text = "Folder for the VM's VHDX"
			s.foldHint.Text = "The VM uses the VHDX in this folder, so choose a folder on the storage the VM should run from."
		case "vsphere":
			s.foldHint.Text = "A stream-optimized VMDK is written here first, then imported. It can be deleted afterwards."
		default:
			s.foldHint.Text = "Used only when the disk is not already in a format the destination takes. Delete the converted file after the VM is created."
		}
		if s.firmware.Value == "bios" {
			s.secure.Checked, s.tpm.Checked = false, false
		}
	}
	for _, f := range []*ui.TextField{s.path, s.server, s.user, s.pass, s.node, s.name, s.cpus, s.mem, s.vlan, s.folder} {
		f.Disabled = busy
	}
	for _, sel := range []*ui.Select{s.platform, s.guest, s.firmware, s.dc, s.compute, s.storage, s.imp, s.network, s.bus, s.nic} {
		sel.Disabled = busy
	}
	for _, b := range []*ui.Button{s.browse, s.connect, s.forget, s.trust, s.fBrowse} {
		b.Disabled = busy
	}
	s.start.Disabled, s.thick.Disabled, s.tick.Disabled = busy, busy, busy
	uefi := s.firmware.Value == "uefi"
	s.secure.Disabled, s.tpm.Disabled = busy || !uefi, busy || !uefi
	name := strings.TrimSpace(s.name.Value)
	what := name
	if what == "" {
		what = "the new VM"
	}
	s.tick.Text, s.tick.Label = "I understand "+what+" is created on the destination", "I understand "+what+" is created on the destination"
	s.tick.Expected = name
	auto := ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt"
	confirmed := s.tick.Checked || auto
	s.tick.Hidden = auto
	s.goB.Disabled = busy || elsewhere || !connected || name == "" || !confirmed || strings.TrimSpace(s.path.Value) == "" || strings.TrimSpace(s.folder.Value) == ""
	s.goB.Text = "Send and create the VM"
	if running {
		s.goB.Text = "Sending…"
	}
	show := cv.Task == "send" && (running || cv.Status == "success" || cv.Status == "failed" || cv.Status == "canceled")
	s.run.Hidden = !show
	s.openJobs.Hidden = !show || s.c.OpenJobs == nil
	if show {
		pct := 0
		if cv.Status == "success" {
			pct = 100
		} else if send.Total > 0 {
			pct = int(send.Done * 100 / send.Total)
		}
		s.runDot.State = runDot(cv.Status)
		if running {
			s.runDot.State = "running"
		}
		s.bar.Pct, s.bar.State = pct, s.runDot.State
		if running {
			t := send.Stage
			if t == "" {
				t = "Sending"
			}
			if send.Total > 0 {
				t += fmt.Sprintf(" %d%%", pct)
			}
			s.runTitle.Text = t
			s.open()
		} else {
			s.runTitle.Text = map[string]string{"success": "VM created", "failed": "Send failed", "canceled": "Send stopped"}[cv.Status]
		}
		s.runMsg.Text, s.runMsg.Hidden = cv.Message, cv.Message == ""
		key := fmt.Sprintf("%d:%s", cv.Serial, cv.Status)
		if !running && s.lastResult != key {
			s.lastResult = key
			if cv.Status == "failed" {
				m := cv.Message
				if m == "" {
					m = "The send failed."
				}
				s.c.say(m)
			}
		}
	}
}
