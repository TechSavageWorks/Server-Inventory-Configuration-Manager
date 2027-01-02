package screens

import (
	"fmt"
	"sort"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// Step 3 of Build Hyper-V hosts: virtual switches and their ports on each
// node, adapter names, host adapters and the VM networks.

// renameSwitch is hbRenameSwitch.
func (h *HvBuild) renameSwitch(oldName, newName string) {
	if h.plan == nil || oldName == "" || oldName == newName {
		return
	}
	for _, n := range hbMaps(h.plan, "nodes") {
		sws := hbObj(n, "switches")
		if v, ok := sws[oldName]; ok {
			sws[newName] = v
			delete(sws, oldName)
		}
	}
	for _, x := range hbMaps(h.plan, "hostNics") {
		if hbStr(x, "switch") == oldName {
			x["switch"] = newName
		}
	}
	for _, x := range hbMaps(h.plan, "networks") {
		if hbStr(x, "switch") == oldName {
			x["switch"] = newName
		}
	}
}

// renameNIC is hbRenameNIC.
func (h *HvBuild) renameNIC(oldName, newName string) {
	if h.plan == nil || oldName == "" || oldName == newName {
		return
	}
	for _, n := range hbMaps(h.plan, "nodes") {
		for _, k := range []string{"hostIps", "hostAdapters"} {
			m := hbObjOf(n[k])
			if m == nil {
				continue
			}
			if v, ok := m[oldName]; ok {
				m[newName] = v
				delete(m, oldName)
			}
		}
	}
}

// hbAdapterLabel is hbAdapterLabel.
func hbAdapterLabel(a map[string]any) string {
	var bits []string
	if m := hbStr(a, "mac"); m != "" {
		bits = append(bits, hbMac(m))
	}
	if sb := hbNum(a, "speedBits"); sb > 0 {
		if sb >= 1e9 {
			bits = append(bits, fmt.Sprintf("%d Gbps", int(sb/1e9+0.5)))
		} else {
			bits = append(bits, fmt.Sprintf("%d Mbps", int(sb/1e6+0.5)))
		}
	}
	if s := hbStr(a, "status"); s != "" {
		bits = append(bits, s)
	}
	for _, ip := range hbStrs(a, "ips") {
		bits = append(bits, IPMaskText(ip))
	}
	if hbBool(a, "switchBound") {
		bits = append(bits, "in a virtual switch")
	}
	if len(bits) > 0 {
		return hbStr(a, "name") + " (" + strings.Join(bits, ", ") + ")"
	}
	return hbStr(a, "name")
}

func (h *HvBuild) renderNetworking() *ui.Box {
	plan := h.plan
	box := hbSectionBox("3. Connect the networks", "On each node", "A virtual switch connects VMs to the physical network. Select the physical ports to use on each server. Keep management enabled if these ports also carry your connection to the server. Leave its VLAN blank on an untagged port; enter a VLAN only if the physical switch carries that tag.")
	switches := hbMaps(plan, "switches")
	for index, sw := range switches {
		box.Children = append(box.Children, h.switchCard(plan, sw, index, len(switches)))
	}
	if np := h.namePicker(plan); np != nil {
		box.Children = append(box.Children, np)
	}
	box.Children = append(box.Children, ui.HBox(0, ui.SecondaryButton("Add switch", "", func() {
		name := fmt.Sprintf("SET-%d", len(hbArr(plan, "switches"))+1)
		plan["switches"] = append(hbArr(plan, "switches"), map[string]any{"name": name, "from": []any{}, "managementOs": false, "managementVlan": "", "loadBalancing": "HyperVPort", "mtu": float64(1500)})
		for _, n := range hbMaps(plan, "nodes") {
			hbObj(n, "switches")[name] = []any{}
		}
		h.touch()
		h.renderSoon()
	}), ui.Spacer()))
	box.Children = append(box.Children, formHelpWrap("For a VM on a tagged network, set its VLAN in Hyper-V Manager under the VM settings, Network Adapter. Allow that VLAN on the physical switch ports used by every host that will run the VM."))
	box.Children = append(box.Children, hbSub("Host adapters for cluster and live migration traffic"),
		formHelpWrap("Add an adapter if you have a separate network for live migration or cluster traffic. Live migration moves a running VM between hosts. Give each server its own address on that network and enter the VLAN only when it is tagged."))
	nics := hbMaps(plan, "hostNics")
	for index, nic := range nics {
		box.Children = append(box.Children, h.hostNicCard(plan, nic, index))
	}
	box.Children = append(box.Children, ui.HBox(0, ui.SecondaryButton("Add host adapter", "", func() {
		used := map[string]bool{}
		for _, x := range hbMaps(plan, "hostNics") {
			used[hbStr(x, "name")] = true
		}
		name := "LiveMigration"
		if used["LiveMigration"] {
			name = "Cluster"
			if used["Cluster"] {
				name = fmt.Sprintf("Adapter%d", len(hbArr(plan, "hostNics"))+1)
			}
		}
		swn := ""
		if sws := hbMaps(plan, "switches"); len(sws) > 0 {
			swn = hbStr(sws[0], "name")
		}
		role := "livemigration"
		if name == "Cluster" {
			role = "cluster"
		}
		plan["hostNics"] = append(hbArr(plan, "hostNics"), map[string]any{"name": name, "switch": swn, "vlan": "", "role": role})
		h.touch()
		h.renderSoon()
	}), ui.Spacer()))
	if nets := hbMaps(plan, "networks"); len(nets) > 0 {
		box.Children = append(box.Children, hbSub("VM networks"),
			formHelpWrap("Each VMware port group becomes a switch and VLAN for the VMs that move. Use for Move VMs writes this into the migration plan's network map."))
		var rows [][]any
		for _, n := range nets {
			n := n
			opts := []ui.Option{{Value: "", Text: "(not moved)"}}
			for _, sw := range hbMaps(plan, "switches") {
				opts = append(opts, ui.Option{Value: hbStr(sw, "name"), Text: hbStr(sw, "name")})
			}
			sel := ui.NewSelect(opts, hbStr(n, "switch"), func(v string) { n["switch"] = v; h.touch() })
			sel.PageLook = true
			vi := formInput("untagged", 0)
			vi.SetValue(hbStr(n, "vlan"))
			vi.OnChange = func(v string) {
				if r := []rune(v); len(r) > 4 {
					v = string(r[:4])
					vi.SetValue(v)
				}
				n["vlan"] = strings.TrimSpace(v)
				h.touch()
			}
			rows = append(rows, []any{hbStr(n, "portgroup"), hbStr(n, "sourceVlan"), fmt.Sprint(int(hbNum(n, "vms"))), sel, vi})
		}
		nt := vmTable([]string{"Port group", "VMware VLAN", "VMs", "Hyper-V switch", "VLAN"}, rows).tall()
		nt.Above = 5.6
		box.Children = append(box.Children, nt, ui.HBox(0, ui.SecondaryButton("Use for Move VMs", "", func() {
			if h.dirty {
				h.say("Save the plan first.", true)
				h.relayout()
				return
			}
			h.post("/api/hvbuild/networkmap", map[string]any{}, func(err error, data map[string]any) {
				if err == nil {
					t := fmt.Sprintf("%d network(s) in the migration plan now go to these switches and VLANs.", int(hbNum(data, "changed"))) + keptPlansText(data)
					if w := hbStr(data, "warning"); w != "" {
						t += " " + w
					}
					h.say(t, false)
				}
			})
		}), ui.Spacer()))
	}
	return box
}

func formHelpWrap(text string) *ui.Label {
	l := formHelp(text)
	l.Wrap = true
	return l
}

// switchCard is one virtual switch: its settings and the ports of each node.
func (h *HvBuild) switchCard(plan, sw map[string]any, index, count int) ui.Widget {
	var headExtra []ui.Widget
	if from := hbStrs(sw, "from"); len(from) > 0 {
		headExtra = append(headExtra, formHelp("replaces "+strings.Join(from, ", ")))
	}
	title := hbStr(sw, "name")
	if title == "" {
		title = "New switch"
	}
	oldName := hbStr(sw, "name")
	fields := []ui.Widget{
		h.input(sw, "name", "Switch name", hbOpt{max: 64, change: func(v string) { h.renameSwitch(oldName, strings.TrimSpace(v)); h.renderSoon() }}),
		h.sel(sw, "mtu", "Frames", [][2]string{{"1500", "Standard (1500)"}, {"9000", "Jumbo (9014)"}}, hbOpt{number: true}),
		h.sel(sw, "loadBalancing", "Load balancing", [][2]string{{"HyperVPort", "Hyper-V port"}, {"Dynamic", "Dynamic"}}, hbOpt{}),
	}
	if hbBool(sw, "managementOs") {
		fields = append(fields, h.input(sw, "managementVlan", "Management VLAN (only if the ports are trunks)", hbOpt{max: 4, placeholder: "untagged", sug: &hbSug{plan, "vlan:" + hbStr(sw, "name")}}))
	}
	card := hbCard(hbHead(title, headExtra...), hbGrid(fields...))
	if hbBool(sw, "managementOs") {
		vw := hbWarnLine("")
		card.Children = append(card.Children, vw)
		h.livePart(func() {
			vlan := strings.TrimSpace(hbStr(sw, "managementVlan"))
			var list []string
			if vlan != "" && vlan != "0" {
				for ni, node := range hbMaps(plan, "nodes") {
					f := h.readOf(node)
					if f == nil {
						continue
					}
					for _, a := range hbMaps(f, "adapters") {
						if hbStr(a, "gateway") != "" {
							if !(hbNum(a, "vlanId") > 0) {
								list = append(list, h.nodeLabel(node, ni)+" (on "+hbStr(a, "name")+")")
							}
							break
						}
					}
				}
			}
			t := ""
			if len(list) > 0 {
				verb := " are"
				if len(list) == 1 {
					verb = " is"
				}
				t = strings.Join(list, ", ") + verb + " reached untagged now, but after this switch is built its management traffic is tagged with VLAN " + vlan + ". Every port in the team must carry VLAN " + vlan + " tagged, and the switch port the node uses now must be changed at the same time, or the node loses its connection during the network step."
			}
			vw.Text, vw.Hidden = t, t == ""
		})
	}
	card.Children = append(card.Children, h.check(sw, "managementOs", "The node keeps its management address on this switch", func() { h.renderSoon() }))
	for ni, node := range hbMaps(plan, "nodes") {
		card.Children = append(card.Children, h.adapterPicker(plan, node, ni, sw))
	}
	if count > 1 {
		card.Children = append(card.Children, ui.HBox(0, ui.SecondaryButton("Remove switch", "", func() {
			l := hbArr(plan, "switches")
			plan["switches"] = append(append([]any{}, l[:index]...), l[index+1:]...)
			for _, n := range hbMaps(plan, "nodes") {
				delete(hbObj(n, "switches"), hbStr(sw, "name"))
			}
			h.touch()
			h.renderSoon()
		}), ui.Spacer()))
	}
	return card
}

// adapterPicker is hbAdapterPicker: the physical ports of one node for one
// switch, tick boxes once the node is read.
func (h *HvBuild) adapterPicker(plan, node map[string]any, ni int, sw map[string]any) ui.Widget {
	swName := hbStr(sw, "name")
	key := "switch:" + swName
	var read map[string]any
	if !hbBool(node, "later") {
		read = h.hbFacts(hbStr(node, "name"))
	}
	var facts map[string]any
	if read != nil && hbBool(read, "ok") {
		facts = hbObjOf(read["facts"])
	}
	adapters := hbMaps(facts, "adapters")
	sws := hbObj(node, "switches")
	selected := hbStrs(sws, swName)
	head := ui.HBox(4.2, bodyText("Ports on "+h.nodeLabel(node, ni)+" that form "+swName, 11.5, ui.WeightBold, "#334156"))
	head.Align = ui.AlignCenter
	if t := h.tagFor(node, key); t != nil {
		head.Children = append(head.Children, t)
	}
	// .hb-adapters: 2 px between its lines, and 2 more over a reason.
	box := ui.VBox(2, head)
	box.Above = 4.2
	box.GapFn = func(_ *ui.Ctx, w ui.Widget) float64 {
		if l, ok := w.(*ui.Label); ok && l.Size <= 11 {
			return 4
		}
		return 2
	}
	typed := func() ui.Widget {
		f := formInput("SLOT 1 Port 1, SLOT 1 Port 2", 0)
		f.SetValue(strings.Join(selected, ", "))
		f.OnChange = func(v string) {
			var l []any
			for _, x := range strings.Split(v, ",") {
				if x = strings.TrimSpace(x); x != "" {
					l = append(l, x)
				}
			}
			if l == nil {
				l = []any{}
			}
			sws[swName] = l
			hbMine(node, key)
			h.touch()
		}
		return hbFold("Type port names instead", 11.5, false, "#52647c", func() {
			h.openFold("Port names on "+h.nodeLabel(node, ni)+" for "+swName, ui.VBox(8, formHelpWrap("Separate the names with commas."), f), ui.DrawerNarrow)
		})
	}
	if hbBool(node, "later") {
		who := hbStr(node, "esxi")
		if who == "" {
			who = "this host"
		}
		box.Children = append(box.Children, hbWhy("Chosen when "+who+" is rebuilt with Windows and read."))
		return box
	}
	if len(adapters) == 0 {
		name := hbStr(node, "name")
		t := "Type the node's name in step 2, then Read nodes."
		switch {
		case read != nil && !hbBool(read, "ok"):
			who := name
			if who == "" {
				who = "This node"
			}
			t = who + " did not answer, so its ports are not listed."
		case name != "":
			t = name + " has not been read yet; Read nodes lists its ports here and ticks the right ones."
		}
		rb := ui.SecondaryButton("Read nodes", "", h.readNodes)
		rb.Disabled = name == ""
		say := bodyText(t, 12, ui.WeightNormal, "#334156")
		say.Shrink = true
		line := ui.HBox(5.6, say, rb, ui.Spacer())
		line.Align = ui.AlignCenter
		box.Children = append(box.Children, line, over(4, typed()))
		return box
	}
	lyn := hbLayoutFor(plan, hbStr(node, "esxi"))
	grid := newDxGrid(300, 8.4, 2.8)
	grid.Stretch = true
	for _, a := range adapters {
		a := a
		an := hbNameEntry(node, hbStr(a, "mac"))
		aka := []string{hbStr(a, "name")}
		if an != nil {
			aka = append(aka, hbStr(an, "name"), hbStr(an, "from"))
		}
		checked := false
		for _, x := range selected {
			if containsStr(aka, x) {
				checked = true
			}
		}
		var bits []string
		if hbNum(a, "speedBits") > 0 {
			bits = append(bits, hbSpeedText(hbSpeedMb(a)))
		}
		switch st := hbStr(a, "status"); {
		case st == "Up":
			bits = append(bits, "connected")
		case st != "":
			bits = append(bits, strings.ToLower(st))
		default:
			bits = append(bits, "unknown")
		}
		if m := hbStr(a, "mac"); m != "" {
			bits = append(bits, hbMac(m))
		}
		_, v4 := hbPortIPv4(a)
		bits = append(bits, v4)
		if hbNum(a, "vlanId") > 0 {
			bits = append(bits, "VLAN ID "+hbStr(a, "vlanId")+" on the port")
		}
		if hbStr(a, "gateway") != "" {
			bits = append(bits, "management address")
		}
		for _, n := range hbLayoutNics(lyn, func(n map[string]any) bool { return hbMac(hbStr(n, "mac")) == hbMac(hbStr(a, "mac")) }) {
			if s := hbStr(n, "switch"); s != "" {
				bits = append(bits, "was "+hbStr(n, "device")+" on "+s+" under ESXi")
			} else {
				bits = append(bits, "was "+hbStr(n, "device")+" (not in a switch) under ESXi")
			}
		}
		other := ""
		names := make([]string, 0, len(sws))
		for k := range sws {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			if k != swName && containsStr(hbStrs(sws, k), hbStr(a, "name")) {
				other = k
				break
			}
		}
		if other != "" {
			bits = append(bits, "chosen for "+other)
		} else if hbBool(a, "switchBound") {
			bits = append(bits, "in a virtual switch")
		}
		cb := hbTick("", checked, func(on bool) {
			var l []any
			for _, x := range hbStrs(sws, swName) {
				if !containsStr(aka, x) {
					l = append(l, x)
				}
			}
			if on {
				l = append(l, hbStr(a, "name"))
			}
			if l == nil {
				l = []any{}
			}
			sws[swName] = l
			hbMine(node, key)
			h.touch()
			h.renderSoon()
		})
		up := hbStr(a, "status") == "Up"
		grid.Children = append(grid.Children, hbPortCard(cb, hbStr(a, "name"), strings.Join(bits, " · "), up))
	}
	box.Children = append(box.Children, grid)
	if why := h.whyLine(node, key); why != nil {
		box.Children = append(box.Children, why)
	} else if len(hbArr(sws, swName)) == 0 {
		if g := h.whys.get(node, "guess:"+swName); g != "" {
			box.Children = append(box.Children, hbWarnLine(g))
		}
	}
	tw := hbWarnLine("")
	fixB := ui.SecondaryButton("Use the existing nodes' layout", "", func() { h.useClusterLayout(node, swName) })
	twRow := ui.HBox(8, grow(tw), fixB)
	twRow.Align = ui.AlignCenter
	box.Children = append(box.Children, twRow)
	h.livePart(func() {
		r := hbTeamRoleWarning(h.plan, node, facts, sw)
		t := r
		if t == "" {
			t = hbTeamWarning(facts, hbStrs(hbObjOf(node["switches"]), swName))
		}
		tw.Text = t
		twRow.Hidden = t == ""
		fixB.Hidden = r == ""
	})
	if hints := hbMaps(hbObjOf(node["sourceNics"]), swName); len(hints) > 0 {
		var p []string
		for _, x := range hints {
			s := hbStr(x, "device") + " " + hbMac(hbStr(x, "mac"))
			if sp := hbNum(x, "speedMb"); sp > 0 {
				s += " (" + hbSpeedText(sp) + ")"
			}
			p = append(p, s)
		}
		lead := "Under ESXi: "
		if hbBool(plan, "noVmware") {
			lead = "On the recorded host: "
		}
		l := dcWhy()
		l.Text = lead + strings.Join(p, ", ") + "."
		box.Children = append(box.Children, l)
	}
	return box
}

// hbPortCard is .hb-port: a port's tick box, name and facts in a small card,
// faded while the port is down.
func hbPortCard(cb *ui.Checkbox, name, facts string, up bool) ui.Widget {
	nl, fl := bodyText(name, 14, ui.WeightBold, "#1b2333"), bodyText(facts, 11, ui.WeightNormal, "#52647c")
	if !up {
		nl.ColorFn, fl.ColorFn = mvColor("#545a66"), mvColor("#7d8b9d")
	}
	b := ui.HBox(8, cb, grow(ui.VBox(0, nl, fl)))
	b.Align = ui.AlignStart
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e3e8f0"), ui.TwinFill), Radius: 7,
			Padding: ui.Insets{Top: 1 + 4*x.Sp(), Bottom: 1 + 4*x.Sp(), Left: 1 + 6*x.Sp(), Right: 1 + 6*x.Sp()}}
	}
	b.OnClick = func() {
		if cb.OnChange != nil && !cb.Disabled {
			cb.Checked = !cb.Checked
			cb.OnChange(cb.Checked)
		}
	}
	return b
}

// useClusterLayout is hbUseClusterLayout.
func (h *HvBuild) useClusterLayout(node map[string]any, swName string) {
	hbObj(node, "switches")[swName] = []any{}
	hbMark(node, "switch:"+swName)
	if !hbIsMine(node, "names") {
		node["adapterNames"] = []any{}
		hbMark(node, "names")
	}
	if ha := hbObjOf(node["hostAdapters"]); ha != nil {
		for k := range ha {
			if !hbIsMine(node, "hostad:"+k) {
				delete(ha, k)
				hbMark(node, "hostad:"+k)
			}
		}
	}
	h.autoFill(h.plan)
	h.touch()
	h.renderSoon()
}

func hbAdapterRoleText(role string) string {
	switch {
	case role == "iscsi":
		return "iSCSI"
	case strings.HasPrefix(role, "host:"):
		return strings.TrimPrefix(role, "host:") + " (host adapter)"
	}
	return strings.Replace(role, "switch:", "switch ", 1)
}

// namePicker is hbNamePicker: every port of each read node with a name
// field for those the plan uses.
func (h *HvBuild) namePicker(plan map[string]any) ui.Widget {
	shown := false
	card := hbCard(hbHead("Adapter names"), formHelpWrap("Optional. A named port is renamed first, found by its MAC address, so every node can use the same names. Check each MAC address against the server's ports; empty keeps the name Windows gave it."))
	ex := hbObjOf(plan["existing"])
	if set := hbMaps(ex, "adapterSettings"); len(set) > 0 {
		shown = true
		who := hbStr(ex, "readFrom")
		if who == "" {
			who = "the existing node"
		}
		card.Children = append(card.Children, hbTick("Match "+who+"'s adapter settings on ports with the same name: jumbo frames, VLAN ID, and DHCP off on spare ports", !hbBool(plan, "skipAdapterMatch"), func(on bool) {
			plan["skipAdapterMatch"] = !on
			h.touch()
			h.renderSoon()
		}))
		var items []string
		for _, x := range set {
			var bits []string
			j := hbNum(x, "jumbo")
			switch {
			case j > 1514:
				bits = append(bits, "jumbo frames "+hbStr(x, "jumbo"))
			case j >= 0 && x["jumbo"] != nil:
				bits = append(bits, "no jumbo frames")
			default:
				bits = append(bits, "no jumbo frame setting")
			}
			if hbNum(x, "mtu") > 0 {
				bits = append(bits, "MTU "+hbStr(x, "mtu"))
			}
			switch {
			case hbBool(x, "hasIp") && hbBool(x, "dhcp"):
				bits = append(bits, "DHCP")
			case hbBool(x, "hasIp"):
				bits = append(bits, "static address")
			case hbBool(x, "dhcp"):
				bits = append(bits, "DHCP, no address")
			default:
				bits = append(bits, "DHCP off, no address")
			}
			if v := hbStr(x, "vlan"); v != "" && v != "0" {
				bits = append(bits, "VLAN ID "+v)
			}
			if hbBool(x, "switch") || hbStr(x, "switch") != "" {
				bits = append(bits, "in a virtual switch")
			}
			if hbBool(x, "gateway") || hbStr(x, "gateway") != "" {
				bits = append(bits, "management")
			}
			items = append(items, hbStr(x, "name")+": "+strings.Join(bits, ", "))
		}
		l := dcWhy()
		l.Text = "The network step changes only ports of this node that have the same name (after the renames below), never the port that holds its management address, and lists each change in its preview."
		card.Children = append(card.Children, hbBullets(items, ui.ToneText), l)
	}
	for ni, node := range hbMaps(plan, "nodes") {
		if hbBool(node, "later") {
			continue
		}
		f := h.readOf(node)
		ads := hbMaps(f, "adapters")
		if f == nil || len(ads) == 0 {
			continue
		}
		shown = true
		roleOf := map[string]string{}
		for _, p := range hbChosenPorts(node, f) {
			roleOf[hbMac(hbStr(p.a, "mac"))] = p.role
		}
		sh := ui.HBox(4.2, bodyText(h.nodeLabel(node, ni), 11.5, ui.WeightBold, "#334156"))
		sh.Align = ui.AlignCenter
		if t := h.tagFor(node, "names"); t != nil {
			sh.Children = append(sh.Children, t)
		}
		sub := ui.VBox(4.2, sh)
		sub.Above = 5.6
		sorted := append([]map[string]any{}, ads...)
		sort.SliceStable(sorted, func(i, j int) bool {
			ri, rj := roleOf[hbMac(hbStr(sorted[i], "mac"))] != "", roleOf[hbMac(hbStr(sorted[j], "mac"))] != ""
			if ri != rj {
				return ri
			}
			return hbStr(sorted[i], "name") < hbStr(sorted[j], "name")
		})
		for _, a := range sorted {
			a := a
			role := roleOf[hbMac(hbStr(a, "mac"))]
			entry := hbNameEntry(node, hbStr(a, "mac"))
			bits := []string{hbMac(hbStr(a, "mac"))}
			if hbNum(a, "speedBits") > 0 {
				bits = append(bits, hbSpeedText(hbSpeedMb(a)))
			}
			if role != "" {
				bits = append(bits, hbAdapterRoleText(role))
			} else {
				bits = append(bits, "not used by this plan")
			}
			text := ui.VBox(0, bodyText(hbStr(a, "name"), 14, ui.WeightBold, "#1b2333"), bodyText(strings.Join(bits, " · "), 11, ui.WeightNormal, "#52647c"))
			row := ui.HBox(5.6, grow(text))
			row.Align = ui.AlignCenter
			if role != "" || entry != nil {
				in := formInput(hbStr(a, "name"), 320)
				if entry != nil {
					in.SetValue(hbStr(entry, "name"))
				}
				in.OnChange = func(v string) {
					if r := []rune(v); len(r) > 128 {
						v = string(r[:128])
						in.SetValue(v)
					}
					hbSetAdapterName(node, a, v)
					hbMine(node, "names")
					h.touch()
				}
				row.Children = append(row.Children, in)
			} else {
				row.Children = append(row.Children, hbWhy("Left as it is"))
			}
			sub.Children = append(sub.Children, row)
		}
		if why := h.whyLine(node, "names"); why != nil {
			sub.Children = append(sub.Children, why)
		}
		card.Children = append(card.Children, sub)
	}
	if !shown {
		return nil
	}
	return card
}

// hostNicCard is one host adapter for cluster or live migration traffic.
func (h *HvBuild) hostNicCard(plan, nic map[string]any, index int) ui.Widget {
	oldName := hbStr(nic, "name")
	onOpts := [][2]string{}
	for _, sw := range hbMaps(plan, "switches") {
		onOpts = append(onOpts, [2]string{hbStr(sw, "name"), "Switch " + hbStr(sw, "name")})
	}
	onOpts = append(onOpts, [2]string{"", "A physical adapter of its own (no switch)"})
	vph := "set on the switch port"
	if hbStr(nic, "switch") != "" {
		vph = "untagged"
	}
	vlW, vlF := h.inputF(nic, "vlan", "VLAN", hbOpt{max: 4, placeholder: vph})
	vlF.Disabled = hbStr(nic, "switch") == ""
	card := hbCard(hbGrid(
		h.input(nic, "name", "Name", hbOpt{max: 64, change: func(v string) { h.renameNIC(oldName, strings.TrimSpace(v)); h.renderSoon() }}),
		h.sel(nic, "role", "Traffic", [][2]string{{"livemigration", "Live migration"}, {"cluster", "Cluster"}, {"storage", "Storage (SMB)"}}, hbOpt{}),
		h.sel(nic, "switch", "On", onOpts, hbOpt{change: func(string) {
			if hbStr(nic, "switch") == "" {
				nic["vlan"] = ""
			}
			h.renderSoon()
		}}),
		vlW))
	name := hbStr(nic, "name")
	if hbStr(nic, "switch") == "" {
		var pa []ui.Widget
		for ni, node := range hbMaps(plan, "nodes") {
			if hbBool(node, "later") {
				continue
			}
			ha := hbObj(node, "hostAdapters")
			f := h.readOf(node)
			nn := hbStr(node, "name")
			if nn == "" {
				nn = fmt.Sprintf("node %d", ni+1)
			}
			cur := hbStr(ha, name)
			first := "Read nodes first"
			if f != nil {
				first = "Choose an adapter"
			}
			choices := [][2]string{{"", first}}
			if f != nil {
				busy := map[string]bool{}
				for _, p := range hbChosenPorts(node, f) {
					if p.role != "host:"+name {
						busy[hbStr(p.a, "name")] = true
					}
				}
				for _, a := range hbMaps(f, "adapters") {
					if busy[hbStr(a, "name")] {
						continue
					}
					t := hbStr(a, "name")
					if sp := hbSpeedMb(a); sp > 0 {
						if sp >= 1000 {
							t += fmt.Sprintf(" (%g Gbps)", sp/1000)
						} else {
							t += fmt.Sprintf(" (%g Mbps)", sp)
						}
					}
					if ips := hbStrs(a, "ips"); len(ips) > 0 {
						t += " " + IPMaskText(ips[0])
					}
					choices = append(choices, [2]string{hbStr(a, "name"), t})
				}
			}
			found := false
			for _, c := range choices {
				if c[0] == cur {
					found = true
				}
			}
			if cur != "" && !found {
				choices = append(choices, [2]string{cur, cur})
			}
			w := h.sel(ha, name, "Adapter on "+nn, choices, hbOpt{sug: &hbSug{node, "hostad:" + name}, change: func(string) { h.renderSoon() }})
			if f == nil && cur == "" {
				if b, ok := w.(*ui.Box); ok {
					if s, ok := b.Children[1].(*ui.Select); ok {
						s.Disabled = true
					}
				}
			}
			pa = append(pa, w)
		}
		if len(pa) > 0 {
			card.Children = append(card.Children, hbGrid(pa...))
		}
	}
	var ips []ui.Widget
	for ni, node := range hbMaps(plan, "nodes") {
		if hbBool(node, "later") {
			continue
		}
		nn := hbStr(node, "name")
		if nn == "" {
			nn = fmt.Sprintf("node %d", ni+1)
		}
		ips = append(ips, h.input(hbObj(node, "hostIps"), name, "Address on "+nn, hbOpt{max: 40, ipMask: true, placeholder: "address / subnet mask", sug: &hbSug{node, "ip:" + name}}))
	}
	if len(ips) > 0 {
		card.Children = append(card.Children, hbGrid(ips...))
	}
	if ex := hbObjOf(plan["existing"]); ex != nil {
		if v := hbStr(hbObjOf(ex["hostIps"]), name); v != "" {
			l := dcWhy()
			l.Text = "The existing nodes use " + IPMaskText(v) + "."
			card.Children = append(card.Children, l)
		}
	}
	card.Children = append(card.Children, ui.HBox(0, ui.SecondaryButton("Remove adapter", "", func() {
		l := hbArr(plan, "hostNics")
		plan["hostNics"] = append(append([]any{}, l[:index]...), l[index+1:]...)
		for _, n := range hbMaps(plan, "nodes") {
			delete(hbObj(n, "hostIps"), name)
			if ha := hbObjOf(n["hostAdapters"]); ha != nil {
				delete(ha, name)
			}
		}
		h.touch()
		h.renderSoon()
	}), ui.Spacer()))
	return card
}
