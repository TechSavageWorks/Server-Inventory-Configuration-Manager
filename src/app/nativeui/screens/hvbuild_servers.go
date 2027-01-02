package screens

import (
	"context"
	"fmt"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Step 2 of Build Hyper-V hosts: the Windows servers, their reads, the
// account, the next ESXi host to convert and the hands-off install.

func (h *HvBuild) renderServers() *ui.Box {
	plan, s := h.plan, h.s
	if n := h.autoFill(plan); n > 0 {
		h.dirty = true
		h.say(fmt.Sprintf("Filled in %s from what was read. Check them, change any you like, then Save plan.", plural(n, "value")), false)
	}
	cl := hbObjOf(plan["cluster"])
	join := hbBool(cl, "join")
	title := "2. Identify the Windows servers"
	if join {
		title = "2. Servers joining " + hbStr(cl, "name")
	}
	help := "Install Windows Server and configure a management address and DNS on each server. "
	if hbClusterPlan(plan) {
		help += "Join the servers to the same Active Directory domain. "
	}
	help += "Enter each server name below, then select Read nodes to find its network adapters and disks."
	box := hbSectionBox(title, "On the servers", help)
	box.Children = append(box.Children, over(0, upTo(520, h.input(plan, "name", "Plan name", hbOpt{max: 64, placeholder: "HVCLU01 build"}))))
	if ex := hbObjOf(plan["existing"]); join && ex != nil {
		var m []string
		for _, x := range hbMaps(ex, "members") {
			m = append(m, hbStr(x, "name"))
		}
		box.Children = append(box.Children, formHelp("Already in "+hbStr(cl, "name")+": "+strings.Join(m, ", ")+". They are not changed."))
	}
	if np := h.nextPanel(plan); np != nil {
		box.Children = append(box.Children, np)
	}
	nodes := hbMaps(plan, "nodes")
	for i, node := range nodes {
		box.Children = append(box.Children, h.nodeRow(plan, node, i, len(nodes), join)...)
	}
	readable := false
	for _, n := range nodes {
		if !hbBool(n, "later") && strings.TrimSpace(hbStr(n, "name")) != "" {
			readable = true
		}
	}
	rd := ui.PrimaryButton("Read nodes", h.readNodes)
	rd.Disabled = !readable || h.locked()
	rw := "Type a ready node's name to read it."
	if readable {
		rw = "Reads each ready node's Windows, roles, ports, disks and storage names, then fills in the choices below. Changes nothing."
	}
	h.readWhy = formHelp(rw)
	h.readWhy.Wrap = true
	h.readB = rd
	nrow := ui.HBox(10, rd, grow(h.readWhy))
	nrow.Align = ui.AlignCenter
	if len(nodes) < 16 {
		label := "Add a node and create a cluster"
		if hbClusterPlan(plan) {
			label = "Add node"
		}
		nrow.Children = append(nrow.Children, ui.SecondaryButton(label, "", func() {
			n := map[string]any{"name": "", "esxi": "", "switches": map[string]any{}, "hostIps": map[string]any{}, "storage": []any{}}
			sws := hbObjOf(n["switches"])
			for _, sw := range hbMaps(plan, "switches") {
				sws[hbStr(sw, "name")] = []any{}
			}
			plan["nodes"] = append(hbArr(plan, "nodes"), n)
			if len(hbArr(plan, "nodes")) > 1 {
				hbObj(plan, "cluster")["enabled"] = true
				if h.mode == "new" {
					h.mode, h.modeGuess = "cluster", false
				}
			}
			h.touch()
			h.renderSoon()
		}))
	}
	box.Children = append(box.Children, nrow)
	box.Children = append(box.Children, h.accountBox(s))
	if h.showAll {
		box.Children = append(box.Children, h.firstBootCard(plan))
	} else {
		box.Children = append(box.Children, hbOptional("Prepare a Windows installation ISO (optional)", func() {
			h.openFold("Prepare a Windows installation ISO", h.firstBootCard(plan), ui.DrawerWide)
		}))
	}
	return box
}

// nodeRow is one node of step 2: its name, read chip, state, which ESXi
// host it was, Remove, and under it the read's facts and warnings.
func (h *HvBuild) nodeRow(plan, node map[string]any, index, count int, join bool) []ui.Widget {
	s := h.s
	hbObj(node, "switches")
	hbObj(node, "hostIps")
	if _, ok := node["storage"].([]any); !ok {
		node["storage"] = []any{}
	}
	name := hbStr(node, "name")
	label := fmt.Sprintf("Node %d", index+1)
	if strings.TrimSpace(name) != "" && h.nodeLabel(node, index) != name {
		label += ": " + h.nodeLabel(node, index)
	} else if e := hbStr(node, "esxi"); e != "" {
		label += " (replaces " + e + ")"
	}
	field := h.input(node, "name", label, hbOpt{max: 253, placeholder: "Type its DNS name", input: func(string) {
		if h.readB != nil {
			ok := false
			for _, n := range hbMaps(plan, "nodes") {
				if !hbBool(n, "later") && strings.TrimSpace(hbStr(n, "name")) != "" {
					ok = true
				}
			}
			h.readB.Disabled = !ok || h.locked()
		}
	}, change: func(string) { h.renderSoon() }})
	var read map[string]any
	if !hbBool(node, "later") {
		read = h.hbFacts(name)
	}
	var chip ui.Widget
	switch {
	case hbBool(node, "later"):
		chip = hbRunChip("Still ESXi: waits", "skipped")
	case name == "":
		chip = hbRunChip("Name not typed", "skipped")
	case read == nil:
		chip = hbRunChip("Not read yet", "skipped")
	case !hbBool(read, "ok"):
		chip = hbRunChip("Did not answer", "failed")
	default:
		t := "Read"
		if hbStr(hbObjOf(hbObjOf(read["facts"])["features"]), "Hyper-V") == "Installed" {
			t += ": Hyper-V installed"
		}
		chip = hbRunChip(t, "done")
	}
	field.Base().MaxW = 420
	chip.Base().AlignSelf = ui.AlignCenter
	row := ui.HBox(8, grow(field), chip)
	row.Align = ui.AlignEnd
	row.Above = -1
	if hbBool(node, "existingHost") {
		row.Children = append(row.Children, hbRunChip("Already a Hyper-V host", "copying"))
	}
	if hbStr(node, "esxi") != "" || hbBool(node, "later") {
		v := "ready"
		if hbBool(node, "later") {
			v = "later"
		}
		st := ui.NewSelect([]ui.Option{{Value: "ready", Text: "Ready: Windows is installed"}, {Value: "later", Text: "Still ESXi: convert it later"}}, v, func(v string) {
			node["later"] = v == "later"
			hbMine(node, "later")
			h.touch()
			h.renderSoon()
		})
		st.PageLook = true
		row.Children = append(row.Children, hbState("State", st))
	}
	var hosts []map[string]any
	if !hbBool(plan, "noVmware") {
		hosts = hbMaps(s, "sourceHosts")
	}
	if !hbBool(plan, "noVmware") && !hbBool(node, "later") && (len(hosts) > 0 || hbStr(node, "esxi") != "") {
		opts := []ui.Option{{Value: "", Text: "None (a new server)"}}
		found := false
		for _, x := range hosts {
			t := hbStr(x, "name")
			if ip := hbStr(x, "managementIp"); ip != "" && ip != t {
				t += ", " + ip
			}
			if hbBool(x, "inVCenter") {
				t += ": in vCenter"
			} else {
				t += ": removed from vCenter"
			}
			if hbBool(x, "layoutSaved") {
				t += ", layout saved"
			} else {
				t += ", layout not saved"
			}
			opts = append(opts, ui.Option{Value: hbStr(x, "name"), Text: t})
			if hbStr(x, "name") == hbStr(node, "esxi") {
				found = true
			}
		}
		if e := hbStr(node, "esxi"); e != "" && !found {
			opts = append(opts, ui.Option{Value: e, Text: e + ": layout not saved"})
		}
		rs := ui.NewSelect(opts, hbStr(node, "esxi"), func(v string) {
			node["esxi"] = v
			hbMine(node, "esxi")
			for _, k := range []string{"storage", "names"} {
				if hbIsSug(node, k) {
					var l []string
					for _, x := range hbSugList(node) {
						if x != k {
							l = append(l, x)
						}
					}
					hbSetSug(node, l)
				}
			}
			sws := hbObj(node, "switches")
			for sw := range sws {
				if hbIsSug(node, "switch:"+sw) {
					sws[sw] = []any{}
				}
			}
			h.touch()
			h.renderSoon()
		})
		rs.PageLook = true
		row.Children = append(row.Children, hbState("Was", rs))
	}
	if count > 1 {
		row.Children = append(row.Children, ui.SecondaryButton("Remove", "", func() {
			nodes := hbArr(plan, "nodes")
			plan["nodes"] = append(append([]any{}, nodes[:index]...), nodes[index+1:]...)
			h.touch()
			h.renderSoon()
		}))
	}
	out := []ui.Widget{row}
	if !hbBool(plan, "noVmware") && name != "" && hbStr(node, "esxi") == "" {
		if amb := hbMaps(hbObjOf(s["ambiguous"]), name); len(amb) > 0 {
			var parts []string
			for _, m := range amb {
				parts = append(parts, hbStr(m, "host")+" ("+hbStr(m, "why")+")")
			}
			out = append(out, hbWarnLine("Its network adapters match more than one saved ESXi host: "+strings.Join(parts, "; ")+". Choose which one it was in Was."))
		}
	}
	if !hbBool(node, "later") && name != "" && read != nil && hbBool(read, "ok") && (hbStr(node, "esxi") != "" || len(hbArr(plan, "layouts")) > 0) && hbLayoutFor(plan, hbStr(node, "esxi")) == nil {
		t := "No ESXi layout saved for this host"
		if e := hbStr(node, "esxi"); e != "" {
			t = "No network layout of " + e + " is saved"
		}
		out = append(out, hbWarnLine(t+". Its ports are not matched to what they did under ESXi: check each port's role against the switch (LLDP/MAC table) before applying."))
	}
	if ip := hbStr(node, "managementIp"); ip != "" && read == nil {
		out = append(out, formHelp("Management address under ESXi: "+ip))
	}
	if read != nil {
		out = append(out, h.nodeFacts(plan, read, join))
	}
	if !hbBool(node, "later") && strings.TrimSpace(name) != "" {
		out = append(out, h.workgroupLink(plan, node, read))
	}
	return out
}

// nodeFacts is the read's list under a node.
func (h *HvBuild) nodeFacts(plan, read map[string]any, join bool) ui.Widget {
	b := hbBullets(nil, ui.ToneText)
	add := func(text string, tone ui.Tone) {
		b.Children = append(b.Children, hbBullets([]string{text}, tone).Children...)
	}
	if !hbBool(read, "ok") {
		add("Did not answer: "+hbStr(read, "error"), ui.ToneBad)
		return b
	}
	f := hbObjOf(read["facts"])
	if f == nil {
		return b
	}
	feat := hbObjOf(f["features"])
	tone := ui.ToneText
	if hbNum(f, "productType") == 1 {
		tone = ui.ToneBad
	}
	cap := hbStr(f, "caption")
	if cap == "" {
		cap = "Windows"
	}
	dom := "not in a domain"
	if hbBool(f, "partOfDomain") {
		dom = "domain " + hbStr(f, "domain")
	}
	add(fmt.Sprintf("%s (build %s), %s, %d cores, %s memory.", cap, hbStr(f, "build"), dom, int(hbNum(f, "cores")), BytesShort(hbNum(f, "memoryBytes"))), tone)
	var bits []string
	for _, n := range []string{"Hyper-V", "Failover-Clustering", "Multipath-IO"} {
		v := hbStr(feat, n)
		if v == "" {
			continue
		}
		switch v {
		case "Installed":
			bits = append(bits, n+" installed")
		case "InstallPending":
			bits = append(bits, n+" waits for a restart")
		default:
			bits = append(bits, n+" not installed")
		}
	}
	if len(bits) > 0 {
		add(strings.Join(bits, "; ")+".", ui.ToneText)
	}
	if hbBool(f, "pendingRestart") {
		add("Waits for a restart.", ui.ToneWarn)
	}
	if !hbBool(f, "virtualization") && !hbBool(f, "hypervisorPresent") {
		add("Hardware virtualization looks turned off in the firmware.", ui.ToneWarn)
	}
	if v := hbStr(f, "initiator"); v != "" {
		add("iSCSI initiator name: "+v, ui.ToneText)
	}
	if w := hbStrs(f, "wwpns"); len(w) > 0 {
		add("Fibre Channel WWPNs: "+strings.Join(w, ", "), ui.ToneText)
	}
	if c := hbStr(f, "cluster"); c != "" {
		tone := ui.ToneText
		cn := hbStr(hbObjOf(plan["cluster"]), "name")
		if join && cn != "" && strings.EqualFold(hbShortName(c), hbShortName(cn)) {
			tone = ui.ToneGood
		}
		add("Already in cluster "+c+".", tone)
	}
	svc, vt := hbMaps(f, "shieldedCerts"), hbStrs(f, "vtpmVMs")
	cs := "none"
	if len(svc) > 0 {
		var p []string
		for _, c := range svc {
			t := hbStr(c, "thumbprint")
			if len(t) > 8 {
				t = t[:8]
			}
			t += "…"
			if !hbBool(c, "hasPrivateKey") {
				t += " without its private key"
			}
			p = append(p, t)
		}
		cs = fmt.Sprintf("%d (%s)", len(svc), strings.Join(p, ", "))
	}
	vts := "none"
	if len(vt) > 0 {
		vts = strings.Join(vt, ", ")
	}
	add("Shielded VM local certificates: "+cs+". VMs with a virtual TPM: "+vts+".", ui.ToneText)
	for _, w := range hbStrs(f, "warnings") {
		add(w, ui.ToneWarn)
	}
	return b
}

// hbState is .hb-state: a node's small select, at most 240 px wide.
func hbState(label string, sel *ui.Select) ui.Widget {
	f := hbNamed(label, sel)
	f.FixedW = 240
	return f
}

// readNodes is hbReadNodes: saves a changed plan first.
func (h *HvBuild) readNodes() {
	h.saveThen(func() {
		h.post("/api/hvbuild/read", map[string]any{}, func(err error, _ map[string]any) {
			if err == nil {
				h.markRunning("Reading the nodes.")
			}
		})
	})
}

// saveThen runs fn at once, or after saving a changed plan.
func (h *HvBuild) saveThen(fn func()) {
	if !h.dirty {
		fn()
		return
	}
	h.doSave(func(err error) {
		if err == nil {
			fn()
		}
	})
}

// accountBox is the account for the nodes (signInChoice key hvbuild).
func (h *HvBuild) accountBox(s map[string]any) ui.Widget {
	user := hbStr(s, "user")
	if h.acct == nil {
		h.acctUser = formInput("EXAMPLE\\admin", 0)
		h.acctPass = formInput("", 0)
		h.acctPass.Password = true
		userF, passF := hbNamed("Account", capWide(520, h.acctUser)), hbNamed("Password", capWide(520, h.acctPass))
		use := ui.SecondaryButton("Use this account", "", func() {
			u := strings.TrimSpace(h.acctUser.Value)
			if u == "" {
				h.say("Type the account first.", true)
				h.relayout()
				return
			}
			h.post("/api/hvbuild/account", map[string]any{"user": u, "password": h.acctPass.Value}, func(err error, _ map[string]any) {
				if err == nil {
					h.acctPass.SetValue("")
					h.say("The nodes will be reached as "+u+".", false)
					h.renderEditor()
				}
			})
		})
		h.acctFields = hbStack(userF, passF, ui.HBox(0, use, ui.Spacer()))
		h.acct = &installSignIn{key: "hvbuild", noAdmin: true, user: h.acctUser, pass: h.acctPass, userF: h.acctFields, passF: ui.VBox(0), relayout: h.relayout}
		h.acct.held = user != ""
		h.acct.st = h.signSt
		h.acct.onCurrent = func() {
			if hbStr(h.s, "user") == "" {
				return
			}
			h.post("/api/hvbuild/account", map[string]any{"forget": true}, func(err error, _ map[string]any) {
				if err == nil {
					h.say("The nodes will be reached with your current sign-in.", false)
				}
			})
		}
		h.acct.build()
	}
	if user != "" {
		h.acctUser.Placeholder = user
	}
	h.acct.st = h.signSt
	help := formHelp("Account for the nodes: an administrator on every node. Cluster steps (validate, create the cluster, CSVs, quorum, cluster networks) always run as your current sign-in on this computer, because a remote session cannot pass an account on to the other nodes. A different account stays in memory only, until you choose your current sign-in or close the application.")
	help.Wrap = true
	now := "Reaching the nodes with your current sign-in"
	if a := h.signSt.SignedInAccount; a != "" {
		now += " (" + a + ")"
	}
	now += "."
	if user != "" {
		now = "Reaching the nodes as " + user + "."
	}
	return over(5.6, ui.VBox(4.2, help, h.acct.box, h.acctFields, inked(formHelp(now), "#6a7a8e")))
}

// workgroupLink is hbWorkgroupBox's fold, opened as a right-side drawer.
func (h *HvBuild) workgroupLink(plan, node, read map[string]any) ui.Widget {
	f := hbObjOf(read["facts"])
	inDomain := f != nil && hbBool(f, "partOfDomain")
	addr := strings.TrimSpace(hbStr(node, "reach"))
	held := false
	for _, n := range hbStrs(h.s, "localHeld") {
		if strings.EqualFold(hbShortName(n), hbShortName(hbStr(node, "name"))) {
			held = true
		}
	}
	title := "Not in the domain yet?"
	switch {
	case inDomain:
		title = "In the domain: read by name"
	case addr != "":
		title = "Not in the domain yet: read at " + addr
		if !held {
			title += " (type its password)"
		}
	}
	name := hbStr(node, "name")
	// A node read at an address, or one that did not answer, needs these
	// fields next: they show in place until the fold is closed by hand.
	if !h.wgShut[name] && (addr != "" || hbStr(node, "trusted") != "" || read != nil && !hbBool(read, "ok") && !inDomain) {
		link := foldText(title, 14, false, "#1b2333", func() {
			h.wgShut[name] = true
			h.renderSoon()
		})
		link.Opened = true
		b := hbStack(ui.HBox(0, link, ui.Spacer()), h.workgroupBody(plan, node, read))
		b.Children[1].Base().Above = 4 * 0.7
		b.Above = -1
		return b
	}
	return over(0, hbFold(title, 14, false, "#1b2333", func() {
		h.openFold(name+": "+title, h.workgroupBody(plan, node, read), ui.DrawerDefault)
	}))
}

func (h *HvBuild) workgroupBody(plan, node, read map[string]any) ui.Widget {
	s := h.s
	f := hbObjOf(read["facts"])
	inDomain := f != nil && hbBool(f, "partOfDomain")
	name := hbStr(node, "name")
	addr := strings.TrimSpace(hbStr(node, "reach"))
	held := false
	for _, n := range hbStrs(s, "localHeld") {
		if strings.EqualFold(hbShortName(n), hbShortName(name)) {
			held = true
		}
	}
	b := hbStack()
	b.Children = append(b.Children, formHelpWrap("A server that is not in the domain yet has no name Kerberos can sign in to, so it is read at its temporary IPv4 address with its local administrator account (NTLM over WinRM). Domain servers are always read by name. The password stays in memory only."))
	pw := formInput("", 0)
	pw.Password = true
	pl := "Password"
	if held {
		pl = "Password (held)"
	}
	b.Children = append(b.Children, hbGrid(
		h.input(node, "reach", "Temporary IPv4 address", hbOpt{max: 15, placeholder: "192.0.2.34"}),
		h.input(node, "localUser", "Local administrator", hbOpt{max: 256, placeholder: ".\\Administrator"}),
		hbNamed(pl, pw)))
	kt := "Keep the password for this run"
	if held {
		kt = "Use this password instead"
	}
	b.Children = append(b.Children, ui.HBox(8, ui.SecondaryButton(kt, "", func() {
		h.saveThen(func() {
			v := pw.Value
			pw.SetValue("")
			h.post("/api/hvbuild/workgroup", map[string]any{"node": name, "password": v}, func(err error, _ map[string]any) {
				if err == nil {
					h.say("The local password for "+name+" is held in memory. Read nodes reads it at "+strings.TrimSpace(hbStr(node, "reach"))+".", false)
				}
			})
		})
	}), ui.Spacer()))
	if !inDomain {
		t := "Type the address to see the TrustedHosts entry it needs."
		if addr != "" {
			t = "Windows signs in to an address only when it is in this computer's WinRM TrustedHosts list. The step below adds exactly " + addr + " and nothing else; it is removed again after the join."
		}
		b.Children = append(b.Children, hbWhy(t))
		off := ""
		if addr == "" {
			off = "Type its address first."
		}
		b.Children = append(b.Children, h.nodeStepBox("trustedhosts:"+name, nodeStep{preview: "Check the TrustedHosts entry", apply: "Add it to TrustedHosts…", title: "Let this computer reach " + name + " at " + addr, help: "Preview first: it reads the list and changes nothing.", done: "Added. Read nodes now reads it at " + addr + ".", off: off}))
		ju := formInput("CORP\\joinadmin", 0)
		ju.SetValue(hbStr(s, "joinUser"))
		jp := formInput("", 0)
		jp.Password = true
		jpl := "Its password"
		if hbStr(s, "joinUser") != "" {
			jpl = "Its password (held)"
		}
		b.Children = append(b.Children, hbGrid(h.input(node, "joinDomain", "Domain to join", hbOpt{max: 253, placeholder: "corp.example.com"}), hbNamed("Domain account that joins it", ju), hbNamed(jpl, jp)))
		b.Children = append(b.Children, ui.HBox(8, ui.SecondaryButton("Keep the domain account for this run", "", func() {
			h.saveThen(func() {
				v := jp.Value
				jp.SetValue("")
				u := strings.TrimSpace(ju.Value)
				h.post("/api/hvbuild/workgroup", map[string]any{"joinUser": u, "joinPassword": v}, func(err error, _ map[string]any) {
					if err == nil {
						h.say("The domain account "+u+" is held in memory for the join.", false)
					}
				})
			})
		}), ui.Spacer()))
		off = ""
		if hbStr(s, "joinUser") == "" {
			off = "Keep the domain account first."
		} else if hbStr(node, "joinDomain") == "" {
			off = "Type the domain to join first."
		}
		jd := hbStr(node, "joinDomain")
		if jd == "" {
			jd = "the domain"
		}
		b.Children = append(b.Children, h.nodeStepBox("domainjoin:"+name, nodeStep{preview: "Check before joining", apply: "Join the domain and restart…", title: "Join " + name + " to " + jd, help: "Preview first: it checks that the node finds a domain controller in DNS, that " + hbShortName(name) + " is free in the domain and that its clock is within 5 minutes. Nothing changes until you approve.", done: "Joined and restarted. It is read again by its name.", off: off}))
	}
	if tr := hbStr(node, "trusted"); inDomain && tr != "" {
		b.Children = append(b.Children, hbWhy("This computer's TrustedHosts list still holds "+tr+" from before the join."))
		b.Children = append(b.Children, h.nodeStepBox("untrust:"+name, nodeStep{preview: "Check the TrustedHosts entry", apply: "Remove it from TrustedHosts…", title: "Remove " + tr + " from TrustedHosts", help: "Removes only that address; other entries stay.", done: "Removed."}))
	}
	return b
}

// nodeStep is hbNodeStepBox's options.
type nodeStep struct {
	preview, apply, title, help, done, off string
}

// stepTexts gathers a result's changes, blocks, notes, errors and met.
func hbStepTexts(res map[string]any) (changes, blocks, notes, errs, met []string) {
	for _, r := range hbMaps(res, "runs") {
		if e := hbStr(r, "error"); e != "" {
			errs = append(errs, e)
		}
		x := hbObjOf(r["output"])
		if x == nil {
			continue
		}
		changes = append(changes, hbStrs(x, "changes")...)
		blocks = append(blocks, hbStrs(x, "blocks")...)
		notes = append(notes, hbStrs(x, "notes")...)
		met = append(met, hbStrs(x, "met")...)
		if e := hbStr(x, "error"); e != "" {
			errs = append(errs, e)
		}
		if e := hbStr(x, "refused"); e != "" {
			errs = append(errs, e)
		}
	}
	return
}

// nodeStepBox is hbNodeStepBox: Preview and Apply for a step outside the
// step list (TrustedHosts, domain join), with its result line.
func (h *HvBuild) nodeStepBox(id string, o nodeStep) ui.Widget {
	s := h.s
	res := hbObjOf(hbObjOf(s["results"])[id])
	pv := ui.SecondaryButton(o.preview, "", func() { h.preview(id) })
	pv.Disabled = h.locked() || o.off != ""
	pv.Tooltip = o.off
	ok := res != nil && hbStr(res, "mode") == "preview" && hbBool(res, "approvable") && hbStr(res, "revision") == hbStr(s, "revision") && !h.dirty
	ap := ui.PrimaryButton(o.apply, func() { h.apply(id, o.title, res, nil) })
	ap.Disabled = !ok
	line, warn := o.help, false
	if res != nil {
		changes, blocks, notes, errs, met := hbStepTexts(res)
		switch {
		case len(errs) > 0 || len(blocks) > 0:
			line, warn = strings.Join(append(errs, blocks...), " "), true
		case hbStr(res, "mode") == "preview":
			if len(changes) > 0 {
				line = "Preview: " + strings.Join(changes, " · ") + "."
				if len(notes) > 0 {
					line += " " + strings.Join(notes, " ")
				}
				line += " Approve to make this change."
			} else {
				line = strings.Join(append(met, notes...), " ")
				if line == "" {
					line = "Nothing to change."
				}
			}
		default:
			line = o.done
		}
	}
	l := dcWhy()
	l.Text = line
	if warn {
		l.Tone = ui.ToneWarn
	}
	return ui.VBox(2, ui.HBox(8, pv, ap, ui.Spacer()), l)
}

// preview is hbPreview: saves a changed plan, then previews the step.
func (h *HvBuild) preview(id string) {
	h.saveThen(func() {
		h.post("/api/hvbuild/preview", map[string]any{"step": id}, func(err error, _ map[string]any) {
			if err == nil {
				h.openSteps[id] = true
				h.markRunning("Previewing.")
			}
		})
	})
}

// apply is hbApply: the approval drawer listing every change by computer.
func (h *HvBuild) apply(id, title string, result map[string]any, extra map[string]any) {
	s := h.s
	var items []string
	for _, r := range hbMaps(result, "runs") {
		where := "this computer"
		if c := hbStr(r, "computer"); c != "" && c != "." {
			where = h.labelFor(c)
		}
		for _, c := range hbStrs(hbObjOf(r["output"]), "changes") {
			items = append(items, where+": "+c)
		}
	}
	alert := ""
	switch {
	case strings.HasPrefix(id, "lmtest:"):
		alert = "The VM keeps running while it moves. Its network replies usually pause for under a second at the switch-over."
	case id == "network":
		alert = "Creating a switch on a node's management adapter moves its address to the switch: the remote session drops for a few seconds (longer if the management VLAN changes). Afterwards the application waits for each node to answer over WinRM again and checks its address, gateway, DNS and the cluster's address."
	case id == "restart":
		alert = "Each node restarts in turn and is waited for over WinRM before the next one; a restart counts as done only once the node reports a new boot time. Running VMs on a node stop with it."
	case id == "disks":
		alert = "Only empty disks are touched: each is checked again right before it is initialized."
	case id == "validate" && hbBool(hbObjOf(hbObjOf(s["plan"])["cluster"]), "storageTests"):
		alert = "The Storage tests take the shared disks offline briefly. Run them only before VMs use these disks."
	}
	body := map[string]any{"step": id}
	for k, v := range extra {
		body[k] = v
	}
	paras := []string{"These changes are made, in this order, and nothing else. A computer whose list no longer matches changes nothing."}
	h.lastTick = openMigrateDialog(h.ctx, h.api, h.onUI, h.relayout, migrateDialog{Title: "Apply: " + title,
		Understand: "I understand these changes are made on the listed computers now", Path: "/api/hvbuild/apply", Body: body,
		Expected: hbStr(hbObjOf(s["plan"]), "name"), Label: "Type the plan's name to approve", Button: "Apply", Paras: paras, List: items, Alert: alert,
		After:  func() { h.openSteps[id] = true; h.markRunning("Applying " + title + "."); go h.load() },
		Failed: func(e string) { h.say(e, true); h.relayout() }})
}

// The rolling rebuild's next host (hbNextPanel, hbRb*).
var hbRbLabels = map[string]string{"move": "Move its VMs to Hyper-V", "layout": "Save its network layout in this plan", "checkpoints": "No migrated VM keeps a checkpoint", "vcenter": "Maintenance mode and removed from vCenter", "windows": "Install Windows Server on it", "domain": "Join the domain with its new name", "read": "Read it with Read nodes"}

func hbRbKey(n map[string]any) string {
	k := hbStr(n, "esxi")
	if k == "" {
		k = hbStr(n, "name")
	}
	return strings.ToLower(k)
}

func (h *HvBuild) rbStatus(n map[string]any) map[string]any {
	return hbObjOf(hbObjOf(h.s["rebuild"])[hbRbKey(n)])
}

func hbRbItem(st map[string]any, id string) map[string]any {
	for _, i := range hbMaps(st, "items") {
		if hbStr(i, "id") == id {
			return i
		}
	}
	return nil
}

func hbRbNode(n map[string]any) string {
	if e := hbStr(n, "esxi"); e != "" {
		return e
	}
	return hbStr(n, "name")
}

// rbRead is hbRbRead.
func (h *HvBuild) rbRead(node map[string]any) {
	k := hbRbKey(node)
	if k == "" || h.rbReading[k] {
		return
	}
	h.rbReading[k], h.rbAsked[k], h.rbErr[k] = true, true, ""
	body := map[string]any{"node": hbRbNode(node)}
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		var data map[string]any
		err := h.api.Post(ctx, "/api/hvbuild/rebuild", body, &data)
		h.onUI(func() {
			h.rbReading[k] = false
			if err != nil {
				h.rbErr[k] = err.Error()
			} else {
				h.rbTake(hbObjOf(data["status"]))
			}
			h.renderEditor()
			h.relayout()
		})
	}()
}

// rbTake is hbRbTake: a host whose address answers as Windows leaves Still
// ESXi by itself unless the operator set that state.
func (h *HvBuild) rbTake(st map[string]any) {
	if st == nil || h.s == nil {
		return
	}
	k := hbStr(st, "esxi")
	if k == "" {
		k = hbStr(st, "name")
	}
	hbObj(h.s, "rebuild")[strings.ToLower(k)] = st
	if h.plan == nil || !hbBool(st, "windows") {
		return
	}
	for _, n := range hbMaps(h.plan, "nodes") {
		if hbRbKey(n) == strings.ToLower(hbStr(st, "esxi")) && hbBool(n, "later") && !hbIsMine(n, "later") {
			n["later"] = false
			hbMark(n, "later")
			a := hbStr(hbObjOf(st["facts"]), "address")
			if a == "" {
				a = "Its address"
			}
			h.whys.set(n, "later", a+" answers as Windows, so it is ready.")
			h.dirty = true
			who := hbStr(n, "name")
			if who == "" {
				who = hbStr(n, "esxi")
			}
			h.say(who+" answers as Windows: it is ready to read.", false)
			h.onUI(func() {
				if h.dirty {
					h.doSave(nil)
				}
			})
		}
	}
}

func (h *HvBuild) rbPost(node map[string]any, action, id, note string, done func(error)) {
	body := map[string]any{"node": hbRbNode(node), "action": action, "item": id, "note": note}
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
		defer c()
		var data map[string]any
		err := h.api.Post(ctx, "/api/hvbuild/rebuild", body, &data)
		h.onUI(func() {
			if err == nil {
				h.rbTake(hbObjOf(data["status"]))
				h.renderEditor()
			}
			if done != nil {
				done(err)
			}
			h.relayout()
		})
	}()
}

// rbMarkOpen is the Mark as done outside the app window, as a drawer.
func (h *HvBuild) rbMarkOpen(node map[string]any, id string) {
	if h.ctx == nil {
		return
	}
	lead := hbLine("Records that \""+hbRbLabels[id]+"\" for "+hbRbNode(node)+" was done outside this app, with your name and the time. It changes nothing on any server, and you can undo it.", ui.ToneMuted)
	note := formInput("", 0)
	why := dcWhy()
	why.Tone = ui.ToneBad
	goB := ui.PrimaryButton("Mark as done", nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer("Mark as done outside the app", ui.VBox(12, lead, formField("Note (optional)", note), why), goB, cancel).Center(520)
	cl := d.Open(h.ctx)
	cancel.OnClick = cl
	goB.OnClick = func() {
		goB.Disabled = true
		v := strings.TrimSpace(note.Value)
		if r := []rune(v); len(r) > 300 {
			v = string(r[:300])
		}
		h.rbPost(node, "mark", id, v, func(err error) {
			goB.Disabled = false
			if err != nil {
				why.Text = err.Error()
				return
			}
			cl()
		})
	}
}

// nextPanel is hbNextPanel: the checklist of the next ESXi host to convert.
func (h *HvBuild) nextPanel(plan map[string]any) ui.Widget {
	nodes := hbMaps(plan, "nodes")
	index := -1
	for i, n := range nodes {
		if index < 0 && hbBool(n, "later") {
			index = i
		}
	}
	if index < 0 {
		for i, n := range nodes {
			st := h.rbStatus(n)
			r := hbRbItem(st, "read")
			if index < 0 && hbStr(n, "esxi") != "" && st != nil && r != nil && hbStr(r, "state") != "done" && hbStr(r, "state") != "marked" {
				index = i
			}
		}
	}
	if index < 0 {
		return nil
	}
	node := nodes[index]
	var host map[string]any
	for _, x := range hbMaps(h.inv, "hosts") {
		if hbStr(x, "name") == hbStr(node, "esxi") {
			host = x
		}
	}
	d := hbObjOf(host["details"])
	k := hbRbKey(node)
	st := h.rbStatus(node)
	if st == nil && !h.rbAsked[k] {
		h.onUI(func() { h.rbRead(node) })
	}
	waiting := 0
	for _, n := range nodes {
		if hbBool(n, "later") {
			waiting++
		}
	}
	who := hbStr(node, "esxi")
	if who == "" {
		who = fmt.Sprintf("node %d", index+1)
	}
	again := ui.SecondaryButton("Read again", "", func() { h.rbRead(node) })
	if h.rbReading[k] {
		again.Text, again.Disabled = "Reading…", true
	}
	again.Tooltip = "Reads, without changing anything: whether its address answers as Windows, whether vCenter answers and lists it, and the checkpoints on every Hyper-V node."
	head := hbHead("Next host to convert: "+who, formHelp(fmt.Sprintf("%d of %d still on ESXi", waiting, len(nodes))))
	head.Children = append(head.Children, again)
	sl := dcWhy()
	switch {
	case h.rbReading[k]:
		sl.Text = "Reading what is already done…"
	case h.rbErr[k] != "":
		sl.Text, sl.Tone = "Could not read: "+h.rbErr[k], ui.ToneWarn
	case st != nil:
		sl.Text = "Checked " + FmtWhen(hbStr(st, "at"), h.Now(), true) + "."
	}
	ol := ui.VBox(8)
	n := 0
	step := func(id, text string) (acts *ui.Box, li *ui.Box, done bool) {
		n++
		it := hbRbItem(st, id)
		state := "unknown"
		if it != nil {
			state = hbStr(it, "state")
		}
		if text == "" {
			text = hbRbLabels[id]
		}
		mark := "?"
		switch state {
		case "done", "marked":
			mark = "✓"
		case "todo":
			mark = "○"
		}
		mk := ui.Text(mark, 12.5, ui.WeightBold, ui.ToneMuted)
		if state == "done" || state == "marked" {
			mk.Tone = ui.ToneGood
		}
		mk.FixedW = 16
		tx := hbLine(fmt.Sprintf("%d. %s", n, text), ui.ToneText)
		line := ui.HBox(8, mk, grow(tx))
		line.Align = ui.AlignStart
		switch state {
		case "done":
			line.Children = append(line.Children, ui.NewChip("Done", ui.ChipGood))
		case "marked":
			line.Children = append(line.Children, ui.NewChip("Done (marked)", ui.ChipGood))
		}
		li = ui.VBox(4, line)
		if ev := hbStr(it, "evidence"); ev != "" {
			l := dcWhy()
			l.Text = ev
			li.Children = append(li.Children, l)
		}
		if c := hbStr(it, "conflict"); c != "" {
			li.Children = append(li.Children, hbWarnLine("The latest read disagrees: "+c))
		}
		acts = ui.HBox(8)
		acts.Align, acts.Wrap = ui.AlignCenter, true
		if it != nil && it["mark"] != nil && it["mark"] != false {
			acts.Children = append(acts.Children, ui.NewLinkButton("Undo the mark", func() { h.rbPost(node, "unmark", id, "", nil) }))
		} else if st != nil && state != "done" {
			acts.Children = append(acts.Children, ui.NewLinkButton("Mark as done outside the app…", func() { h.rbMarkOpen(node, id) }))
		}
		li.Children = append(li.Children, acts)
		li.Style.Padding = ui.Insets{Left: 0}
		ol.Children = append(ol.Children, li)
		return acts, li, state == "done" || state == "marked"
	}
	t1 := hbRbLabels["move"]
	if host != nil {
		t1 += " (" + plural(int(hbNum(host, "vmCount")), "VM") + " ran on it at the last read)"
	}
	if stg, sn := h.rollingStage(hbStr(node, "esxi")); stg != nil && hbStr(stg, "wave") != "" {
		t1 += fmt.Sprintf(": stage %d moves wave %s.", sn, hbStr(stg, "wave"))
	}
	if a1, _, done := step("move", t1); !done {
		a1.Children = append(a1.Children, ui.SecondaryButton("Open Migration plans", "", func() {
			if h.OpenTool != nil {
				h.OpenTool("plans")
			}
		}))
	}
	lay := hbLayoutFor(plan, hbStr(node, "esxi"))
	var t2 string
	if lay != nil {
		var v []string
		for _, x := range hbMaps(lay, "vmkernel") {
			s := hbStr(x, "device")
			if ip := hbStr(x, "ip"); ip != "" {
				s += " " + IPMaskText(ip)
			}
			v = append(v, s+" ("+hbStr(x, "role")+")")
		}
		t2 = fmt.Sprintf("Its network layout is saved in this plan (read %s): %d adapters, %s. After the rebuild its ports, iSCSI and live migration addresses are matched to it by MAC address.", FmtWhen(hbStr(lay, "savedAt"), h.Now(), true), len(hbArr(lay, "nics")), strings.Join(v, ", "))
	} else if host != nil && d["physicalNics"] != nil {
		t2 = "Its network layout is not saved in this plan yet. Save it before you remove the host from vCenter; without it the tool has to guess which port did what after the rebuild."
	} else {
		t2 = "Its network layout is not saved, and the vCenter read shown in Discovery has no network details for it. Read vCenter in Discovery while the host is still in it, then save its layout here; without it the tool has to guess which port did what after the rebuild."
	}
	a2, _, _ := step("layout", t2)
	if lay == nil {
		sb := ui.SecondaryButton("Save this host's layout now", "", func() {
			h.saveThen(func() {
				h.post("/api/hvbuild/layout", map[string]any{"host": hbStr(node, "esxi")}, func(err error, data map[string]any) {
					if err == nil {
						h.say("Saved the network layout of "+hbStr(node, "esxi")+" in the plan.", false)
						if p := hbObjOf(data["plan"]); p != nil && !h.dirty {
							h.plan = hbObjOf(hbClone(p))
							h.renderEditor()
							h.rbRead(node)
						}
					}
				})
			})
		})
		sb.Disabled = host == nil
		a2.Children = append(a2.Children, sb)
	}
	cpi := hbRbItem(st, "checkpoints")
	cpLeft := len(h.keptCheckpoints) > 0
	if cpi != nil {
		cpLeft = hbStr(cpi, "state") != "done" && hbStr(cpi, "state") != "marked"
	}
	a3, _, _ := step("checkpoints", "")
	if cpLeft {
		a3.Children = append(a3.Children, ui.SecondaryButton("Review checkpoints…", "", func() {
			if h.OpenCheckpoints != nil {
				h.OpenCheckpoints()
			}
		}))
	}
	step("vcenter", hbRbLabels["vcenter"]+". In vSphere, put it in maintenance mode and remove it from vCenter; nothing here changes ESXi.")
	dom := hbStr(hbObjOf(hbObjOf(h.s["existing"])["template"]), "domain")
	t5 := hbRbLabels["windows"] + " (2016 or later)"
	if ip := hbStr(d, "managementIp"); ip != "" {
		t5 += ", with the management address " + ip
		if g := hbStr(d, "defaultGateway"); g != "" {
			t5 += " (gateway " + g + ")"
		}
	}
	a5, _, done5 := step("windows", t5+".")
	fbText := "Reinstall with an answer ISO…"
	if !done5 {
		fbText = "Install it hands-off with an answer ISO…"
	}
	a5.Children = append(a5.Children, ui.NewLinkButton(fbText, func() {
		nn := hbStr(node, "name")
		if nn == "" {
			nn = hbStr(node, "esxi")
		}
		h.fb.node, h.fb.preview, h.fb.bmc, h.fb.cert = nn, nil, nil, nil
		h.openFold("Prepare a Windows installation ISO", h.firstBootCard(plan), ui.DrawerWide)
		h.fbPreview()
	}))
	if dom == "" {
		dom = "the domain"
	}
	var goB *ui.Button
	_, li6, _ := step("domain", hbRbLabels["domain"]+" ("+dom+"), named:")
	nameField := h.input(node, "name", "New Windows name", hbOpt{max: 253, placeholder: "Type its Windows name", input: func(raw string) {
		if goB != nil {
			goB.Disabled = strings.TrimSpace(raw) == "" || cpLeft
			w := strings.TrimSpace(raw)
			if w == "" {
				w = "It"
			}
			goB.Text = w + " is ready: read it"
		}
	}, change: func(string) { h.renderSoon() }})
	li6.Children = append(li6.Children[:len(li6.Children)-1], hbGrid(nameField), li6.Children[len(li6.Children)-1])
	t7 := "Read it, then run the steps below to set it up like the other nodes."
	if cl := hbObjOf(plan["cluster"]); hbBool(cl, "join") {
		t7 = "Read it, then run the steps below: they set it up like the other nodes and join it to " + hbStr(cl, "name") + "."
	}
	a7, _, _ := step("read", t7)
	w := hbStr(node, "name")
	if w == "" {
		w = "It"
	}
	goB = ui.PrimaryButton(w+" is ready: read it", func() {
		node["later"] = false
		hbMine(node, "later")
		h.dirty = true
		h.doSave(func(err error) {
			if err == nil {
				h.readNodes()
			}
		})
	})
	goB.Disabled = strings.TrimSpace(hbStr(node, "name")) == "" || cpLeft
	if cpLeft {
		goB.Tooltip = "A migrated VM still has a checkpoint. Remove it before this host is retired."
	}
	a7.Children = append(a7.Children, goB)
	return hbCard(head, sl, ol)
}

// rollingStage is the migration plan's rolling stage that rebuilds host.
func (h *HvBuild) rollingStage(host string) (map[string]any, int) {
	for i, s := range hbMaps(hbObjOf(h.rolling), "stages") {
		if hbStr(s, "host") == host {
			return s, i + 1
		}
	}
	return nil, 0
}

// hbRunChip is .run-chip with its run- class.
func hbRunChip(text, kind string) ui.Widget {
	c := map[string][2]string{"skipped": {"#fff1d8", "#8a5612"}, "failed": {"#fceceb", "#a33b3b"}, "done": {"#e8f7ef", "#1d6b43"}, "copying": {"#e8f0fe", "#245eae"}}[kind]
	return &mvPill{text: text, bg: c[0], ink: c[1], weight: ui.WeightBold}
}
