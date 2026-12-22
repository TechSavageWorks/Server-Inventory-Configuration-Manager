package screens

import (
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// Move VMs from one console (renderVmMoveRemote): this computer holds the
// vCenter or ESXi session and a PowerShell remoting connection to a remote
// Hyper-V host or failover cluster. Copies are written onto the node's
// storage through its administrative share, or through a receiver started on
// the node; the cutover creates the VM there. Nothing is installed.

const mvRemoteWorks = "vCenter Server or ESXi 6.5, 6.7, 7.0 or 8.0 (ESXi with a vSphere license: the free ESXi Hypervisor's API is read-only) to Hyper-V on Windows Server 2012 R2, 2016, 2019, 2022 or 2025, or Hyper-V Server 2012 R2 to 2019: a standalone host, or a failover cluster with Cluster Shared Volumes. A virtual TPM needs Windows Server 2016 or later."

// remote are the steps under the lines the tab shares with the local move.
func (t *vmMoveTab) remote(vm, last jv, list []ui.Widget) []ui.Widget {
	s := t.s
	v := s.st
	h := v.o("hvRemote")
	form := mvFormOf(t.shared, "hv")
	name, id := vm.s("name"), vm.s("id")
	var tags []ui.Widget
	for _, k := range []string{"agentless", "live"} {
		text := modeTagNames[k]
		if text == "" {
			text = k
		}
		tags = append(tags, &mvPill{text: text, bg: "#f5f8fd", line: "#c9d6ea", ink: "#2b4a7a", weight: ui.WeightSemibold})
	}
	tagRow := ui.HBox(2.8, tags...)
	tagRow.Wrap, tagRow.RowGap = true, 2.8
	kids := []ui.Widget{mvTop(8, mvRich("Works with", "#1f4f9d", mvRemoteWorks, "#3d5170", nil)), mvTop(5, tagRow)}
	if !v.b("canPrepare") {
		kids = append(kids, t.signIn("Copying needs a live sign-in to vCenter or ESXi, not a saved read."))
	}
	t.hvStatus.sync(h.s("message"), h.b("failed"))
	status := mvTop(6, t.hvStatus)

	// 1. Connect.
	const help1 = "Type the host's or the failover cluster's DNS name. Your current sign-in is used unless you choose a different account; either must be an administrator on the hosts. A different account's password stays in memory only, until Forget or you close the application."
	info := h.o("info")
	if !h.b("connected") {
		step := []ui.Widget{mvField("Hyper-V host or cluster name", form.text("host", "hvclu01.example.com", h.s("host"), nil), nil, nil), t.hvSignIn(form, h)}
		connect := t.button("Connect", func() {
			host := form.val("host")
			t.post("/api/hvremote/connect", map[string]any{"host": host, "user": form.val("user"), "password": form.raw("password")}, t.hvStatus, func(err error) {
				if err == nil {
					form.clear("password")
					s.markRunning("hvconnect", "hvconnecting", "Connecting to Hyper-V host "+host+".")
				}
			})
		})
		step = append(step, mvRow(connect), status)
		return append(kids, mvStep("1. Connect to the Hyper-V host or cluster", help1, "On this computer", step...))
	}
	if info == nil {
		info = jv{}
	}
	lead, sev := "Connected to ", "good"
	if !info.b("supported") {
		lead, sev = "Connected, but this host cannot receive the VM: ", "warning"
	}
	fact := lead + info.s("computer")
	if c := info.s("cluster"); c != "" {
		fact += " in failover cluster " + c
	}
	if u := h.s("user"); u != "" {
		fact += " as " + u
	} else {
		fact += " with your current sign-in"
		if s.account != "" {
			fact += " (" + s.account + ")"
		}
	}
	facts := []ui.Widget{mvFind(sev, fact+". "+info.s("support"))}
	for _, w := range info.sa("warnings") {
		facts = append(facts, mvFind("warning", w))
	}
	again := t.button("Read again", func() {
		t.post("/api/hvremote/connect", map[string]any{"host": h.s("host"), "user": h.s("user"), "password": ""}, t.hvStatus, func(err error) {
			if err == nil {
				s.markRunning("hvconnect", "hvconnecting", "Reading Hyper-V host "+h.s("host")+".")
			}
		})
	})
	forget := t.button("Forget", func() {
		t.post("/api/hvremote/forget", map[string]any{}, t.hvStatus, func(error) {
			form.clear("password", "code")
			if form.recv != nil {
				form.recv.Code.SetValue("")
			}
		})
	})
	kids = append(kids, mvStep("1. Connect to the Hyper-V host or cluster", help1, "On this computer", vmFindings(facts...), mvRow(again, forget), status))
	if !info.b("supported") {
		return kids
	}

	// 2. Node and storage.
	node := info.s("computer")
	csv := ""
	if info.s("cluster") != "" {
		csv = ": a Cluster Shared Volume for a highly available VM"
	}
	var s2 []ui.Widget
	nodeOf := func() string {
		if n := form.pick["node"]; n != "" {
			return n
		}
		return node
	}
	if nodes := info.a("nodes"); len(nodes) > 0 {
		var opts []ui.Option
		up, valid := "", false
		if form.pick["node"] == "" {
			form.pick["node"] = node
		}
		for _, n := range nodes {
			o := ui.Option{Value: n.s("name"), Text: n.s("name")}
			if st := n.s("state"); st != "" && st != "Up" {
				o.Text += " (" + st + ", not usable)"
				o.Disabled = true
			} else {
				if up == "" {
					up = o.Value
				}
				valid = valid || o.Value == form.pick["node"]
			}
			opts = append(opts, o)
		}
		if !valid {
			form.pick["node"] = up
		}
		sel := form.sel("node", opts)
		sel.OnChange = func(n string) {
			form.pick["node"] = n
			s.inv.drawPage()
			s.relayout()
		}
		s2 = append(s2, mvField("Node that runs the VM", sel, nil, nil))
	} else {
		form.pick["node"] = node
	}
	files := mvFormOf(t.vms, "remote|"+id)
	vhd := info.s("vhdPath")
	if vhd == "" {
		vhd = `D:\Hyper-V`
	}
	def := "The host's default"
	if p := info.s("vmPath"); p != "" {
		def += " (" + p + ")"
	}
	sp := &mvSpace{vm: vm, vols: info.a("volumes"), free: " was free on ", tail: " when the host was read"}
	folder := files.text("folder", vhd+`\`+name, "", func() { sp.sync(); s.inv.tasksAgain(); s.relayout() })
	vmFolder := files.text("vmFolder", def, "", nil)
	sp.folder, sp.line = folder, mvDetail("", "")
	var cluster *ui.Checkbox
	var picks []ui.Widget
	for _, vol := range sp.vols {
		vol := vol
		kind := "Drive "
		if vol.b("csv") {
			kind = "Cluster Shared Volume "
		}
		picks = append(picks, mvStorage(kind+vol.s("path")+": "+formatBytesShort(vol.n("freeBytes"))+" free", sp.tight(vol), func() {
			root := strings.TrimRight(vol.s("path"), `\`)
			if vol.b("csv") {
				folder.SetValue(root + `\VMs\` + name)
				vmFolder.SetValue(root + `\VMs`)
				if cluster != nil {
					cluster.Checked, form.on["cluster"] = true, true
				}
			} else {
				folder.SetValue(root + `\Hyper-V\` + name)
				vmFolder.SetValue("")
			}
			sp.sync()
			s.inv.tasksAgain()
			s.relayout()
		}))
	}
	if len(picks) > 0 {
		s2 = append(s2, mvVolumes(picks...))
	}
	n1, n2 := t.browseNote(), t.browseNote()
	sp.sync()
	s2 = append(s2,
		mvField("Copied disks (path on the host)", folder, PathBrowse(s.api, s.Post, folder, n1, PathPick{Remote: nodeOf, Title: "Choose the folder on the node for " + name + "'s copied disks."}), n1),
		mvField("Hyper-V VM folder (path on the host)", vmFolder, PathBrowse(s.api, s.Post, vmFolder, n2, PathPick{Remote: nodeOf, Title: "Choose the folder on the node for " + name + "'s configuration files."}), n2),
		mvNote("These are paths on the node that runs the VM. Explorer on this computer cannot browse the node's own disks, so Browse host opens its drives through the administrative shares (C$, D$) with your Windows account. If that is not allowed, pick a volume above or type the path."),
		mvTop(6, sp.line))
	kids = append(kids, mvStep("2. Choose the node and storage", "The copied disks become the new VM's disks, so put them on the storage the VM will run from"+csv+".", "On the Hyper-V host", s2...))

	// 3. How the disks travel.
	receiver := form.pick["path"] == "receiver"
	route := func(key, name, help string) ui.Widget {
		return mvTopPx(8, newMvRoute(name, help, receiver == (key == "receiver"), func() {
			form.pick["path"] = key
			s.inv.drawPage()
			s.relayout()
		}))
	}
	s3 := []ui.Widget{route("share", "Over the node's administrative share", `Nothing runs on the node. Uses \\node\C$ (or the drive's $ share) with the account above.`),
		route("receiver", "Through a receiver on the node", "For when administrative shares are blocked: start Receive and send disks on the node with the copy folder, then paste its connection details here.")}
	if receiver {
		code := "ABCDE-FGHIJ-KLMNO-PQRST"
		if h.s("receiver") != "" {
			code = "Held for this session"
		}
		s3 = append(s3, t.receiver(form, "Paste the copied connection details, or type hv02.example.com:8443", code, false)...)
		s3 = append(s3, mvHelp("The receiver's folder is used for the copied disks; it must be on the node chosen above"+map[bool]string{true: " and on a Cluster Shared Volume for a highly available VM"}[info.s("cluster") != ""]+"."))
	}
	kids = append(kids, mvStep("3. How the disks get to the node", "Either way the disks are read from vSphere by this computer and written as VHDX files on the node; each copy after the first sends only what changed.", "On this computer", s3...))

	// 4. Copy and cut over.
	tools := vm.b("toolsRunning")
	s4 := []ui.Widget{mvTopPx(8, form.check("quiesce", "Quiesce the guest for each copy (VMware Tools, VSS in Windows)", tools, nil)), mvTopPx(8, form.check("keepMac", "Keep the VMware MAC addresses", true, nil))}
	eject := len(vm.sa("mediaImages")) > 0
	if eject {
		s4 = append(s4, mvTopPx(8, form.check("ejectMedia", mvEjectText(vm), true, nil)))
	}
	if info.s("cluster") != "" && info.b("clusterModule") {
		cluster = form.check("cluster", "Make it highly available in failover cluster "+info.s("cluster")+" at the cutover (the copied disks folder and the VM configuration folder must both be on a Cluster Shared Volume)", false, nil)
		s4 = append(s4, mvTopPx(8, cluster))
	}
	var switches, auto, problems []string
	for _, w := range info.a("switches") {
		switches = append(switches, w.s("name"))
	}
	for _, n := range vm.a("nics") {
		label := mvNicName(n)
		sw, how := s.m.switchFor(n.s("network"), switches)
		if how {
			auto = append(auto, label+" to "+sw)
		}
		if sw == "" {
			problems = append(problems, label+" has no Hyper-V switch in the plan's network map, so its adapter is added disconnected.")
			continue
		}
		found := false
		for _, x := range switches {
			found = found || strings.EqualFold(x, sw)
		}
		if !found {
			have := strings.Join(switches, ", ")
			if have == "" {
				have = "its switches"
			}
			problems = append(problems, label+` maps to switch "`+sw+`", which `+nodeOf()+" does not have: the cutover is refused until the plan names one of "+have+".")
		}
	}
	s4 = append(s4, mvNetworks(auto))
	for _, p := range problems {
		s4 = append(s4, mvTop(6, mvDetail(p, "warning")))
	}
	after := t.after(vm, mvFormOf(t.shared, "hvafter"))
	s4 = append(s4, after.kids...)
	body := func(action string) map[string]any {
		b := map[string]any{"vmId": id, "action": action, "node": nodeOf(), "copyFolder": files.val("folder"), "vmFolder": files.val("vmFolder"), "path": "share", "address": "", "thumbprint": "", "code": "",
			"quiesce": form.ticked("quiesce", tools), "keepMac": form.ticked("keepMac", true), "cluster": cluster != nil && form.ticked("cluster", false)}
		if receiver {
			b["path"] = "receiver"
		}
		if form.recv != nil {
			b["address"], b["thumbprint"], b["code"] = form.recv.Values()
		}
		after.into(b)
		if eject {
			b["ejectMedia"] = form.ticked("ejectMedia", true)
		}
		return b
	}
	sent := func() {
		if form.recv != nil {
			form.recv.Code.SetValue("")
		}
	}
	t.act(func() []vmAct {
		off := s.locked() || !v.b("canPrepare")
		return t.moveActs(vm, last, off || sp.short, off, func() {
			to := files.val("folder")
			if to == "" {
				to = folder.Placeholder
			}
			to += " on " + nodeOf()
			if receiver {
				to = "the receiver's folder on " + nodeOf()
			}
			t.askCopy(vm, "/api/hvremote/move", body("copy"), "The VM keeps running. vSphere will:", append(append([]string{}, mvSnapshotSteps...), "copy each disk to a VHDX file in "+to), "hvmove", sent)
		}, func() {
			create := "create the Hyper-V VM " + name + " on " + nodeOf()
			if cluster != nil && cluster.Checked {
				create += ", make it highly available in " + info.s("cluster")
			}
			t.askCut(vm, "/api/hvremote/move", body("cutover"), "The VMware VM is shut down through VMware Tools and stays off. Users lose access until the Hyper-V VM is started.",
				append([]string{"read the Hyper-V host again (a VM named " + name + " there, or the node being down, stops here with nothing shut down)", "shut the guest down (never a hard power-off)", "copy the last changes and verify every disk", create + after.startText()}, after.steps()...),
				"Cutting "+name+" over to Hyper-V.", "hvmove", sent)
		})
	})
	s4 = append(s4, t.progress(vm), t.prepareSlot(vm), t.afterMove(vm, last), t.transfers(vm))
	return append(kids, mvStep("4. Copy, then cut over", "Copy while the VMware VM keeps running, as often as you like. Cut over when ready: the host is read again, the guest is shut down through VMware Tools (never a hard power-off), the last changes are copied and verified, and the VM is created on "+nodeOf()+". The VMware VM is left powered off, so going back is starting it again.", "On this computer", s4...))
}

// hvSignIn is the step's signInChoice: the current sign-in, or an account
// and its password.
func (t *vmMoveTab) hvSignIn(form *mvForm, h jv) ui.Widget {
	user, pass := form.text("user", `EXAMPLE\admin`, h.s("user"), nil), form.secret("password", "")
	held := h.s("user") != ""
	if t.sign == nil || held && !t.sign.held {
		t.sign = &installSignIn{user: user, pass: pass, nearby: true, held: held, relayout: t.s.relayout}
		t.sign.userF, t.sign.passF = mvField("Account", user, nil, nil), mvField("Password", pass, nil, nil)
		t.sign.st = SignInState{ComputerName: t.s.computer, SignedInAccount: t.s.account}
		t.sign.build()
		mvFz(t.sign.box)
	} else {
		t.sign.st.ComputerName, t.sign.st.SignedInAccount = t.s.computer, t.s.account
		t.sign.cur.Text = t.sign.st.SignInLabel()
	}
	return ui.VBox(0, mvTopPx(8, t.sign.box), &mvTwo{Node: ui.Node{Children: []ui.Widget{t.sign.userF, t.sign.passF}}})
}

// mvTwo is .vm-two: the account and its password side by side, one under
// the other in a window up to 900 px, and nothing for the current sign-in.
type mvTwo struct{ ui.Node }

func (m *mvTwo) place(x *ui.Ctx, r ui.Rect, lay bool) float64 {
	if m.Children[0].Base().Hidden {
		return 0
	}
	gap, w := 10*x.Sp(), r.W
	side := x.ViewW() > 900
	if side {
		w = (r.W - gap) / 2
	}
	y, h := r.Y, 0.0
	for i, c := range m.Children {
		ch := ui.MeasureOf(x, c, ui.Size{W: w, H: r.H}).H
		at := ui.Rect{X: r.X, Y: y, W: w, H: ch}
		if side {
			at.X += float64(i) * (w + gap)
			h = math.Max(h, ch)
		} else {
			y += ch + gap
			h = y - gap - r.Y
		}
		if lay {
			c.Layout(x, at)
		}
	}
	return h
}

func (m *mvTwo) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	return ui.Size{W: a.W, H: m.place(x, ui.Rect{W: a.W, H: a.H}, false)}
}
func (m *mvTwo) Layout(x *ui.Ctx, r ui.Rect)   { m.Bounds = r; m.place(x, r, true) }
func (m *mvTwo) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &m.Node) }
func (m *mvTwo) Event(*ui.Ctx, *ui.Event) bool { return false }

// receiver are the address, finder, code and thumbprint fields.
func (t *vmMoveTab) receiver(form *mvForm, address, code string, disks bool) []ui.Widget {
	s := t.s
	if form.recv == nil {
		f := NewRecvFields()
		f.AcceptPaste(s.api, s.onUI)
		f.Code.Password = false
		f.Changed = s.relayout
		for _, x := range []*ui.TextField{f.Address, f.Thumb, f.Code} {
			mvInput(x)
		}
		form.recv = f
		form.find = NewReceiverFinder(s.api, s.onUI, s.relayout, f)
		form.find.DisksOnly = disks
		form.find.Style = mvFz
		mvInput(form.find.host)
	}
	form.recv.Address.Placeholder, form.recv.Code.Placeholder, form.recv.Thumb.Placeholder = address, code, ""
	finder := form.find.Widget()
	finder.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#c9d6ea"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill),
			Padding: ui.Insets{Top: 7 * x.Sp(), Right: 9 * x.Sp(), Bottom: 7 * x.Sp(), Left: 9 * x.Sp()}}
	}
	return []ui.Widget{mvField("Receiver address (host:port)", form.recv.Address, nil, nil), mvTop(6, finder),
		mvField("Pairing code", form.recv.Code, nil, nil), mvField("Thumbprint", form.recv.Thumb, nil, nil)}
}
