package screens

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// Build Hyper-V hosts, steps 4 and 5: where VMs live (storage, iSCSI,
// disks) and the cluster, live migration and host settings.

const hbGiB = 1073741824

// hbSettingWhy is the reason shown under each recommended host setting.
var hbSettingWhy = map[string]string{
	"set:migrationAuth":        "Kerberos works from any admin computer and inside the cluster; CredSSP only works while you are signed in on the source host.",
	"set:performance":          "Compression uses spare processor time to send less over the network. SMB is faster only with RDMA adapters of 10 Gbps or more.",
	"set:maxMigrations":        "Two at a time is Hyper-V's default; more rarely finishes sooner and can fill the live migration network.",
	"set:maxStorageMigrations": "Two at a time keeps storage moves from slowing the VMs that stay on the same disks.",
	"set:enhancedSession":      "Lets Virtual Machine Connection and this application's console share the clipboard, drives and screen size with Windows VMs. Windows Server leaves it off.",
	"set:numaSpanning":         "On lets a VM use more memory than one processor socket holds and start on a busy node after a failover. Off only for workloads tuned to one NUMA node; keep every node the same.",
	"set:powerPlan":            "Microsoft's guidance for Hyper-V hosts: Balanced parks processor cores and adds latency for VMs. Set the firmware power profile to OS control or maximum performance too.",
	"set:remoteDesktop":        "Lets you sign in to the host with Remote Desktop to use Hyper-V Manager and Failover Cluster Manager there. Network Level Authentication is required and the built-in firewall rules are turned on. Windows Server leaves it off.",
}

// hbTimeZoneList is the common Windows time zone IDs offered in Host
// settings (any ID Windows knows can be typed).
var hbTimeZoneList = []string{"UTC", "Eastern Standard Time", "Central Standard Time", "Mountain Standard Time", "US Mountain Standard Time", "Pacific Standard Time", "Alaskan Standard Time", "Hawaiian Standard Time", "Atlantic Standard Time", "Newfoundland Standard Time", "GMT Standard Time", "W. Europe Standard Time", "Romance Standard Time", "Central Europe Standard Time", "Central European Standard Time", "GTB Standard Time", "FLE Standard Time", "India Standard Time", "Singapore Standard Time", "China Standard Time", "Tokyo Standard Time", "AUS Eastern Standard Time", "E. Australia Standard Time", "W. Australia Standard Time", "New Zealand Standard Time", "South Africa Standard Time"}

var hbExistingSetting = regexp.MustCompile(`migrationAuth|performance|maxMigrations|maxStorageMigrations|numaSpanning`)

// hbActiveFirst is the first node not left for later.
func hbActiveFirst(plan map[string]any) map[string]any {
	for _, n := range hbMaps(plan, "nodes") {
		if !hbBool(n, "later") {
			return n
		}
	}
	return nil
}

// hbSvm is hbSvmStatus: which read computers lack a Shielded VM local
// certificate another one has.
func (h *HvBuild) hbSvm(plan map[string]any) (lacking []string, text string) {
	have := map[string][]map[string]any{}
	var names []string
	if ex := hbObjOf(plan["existing"]); ex != nil && hbStr(ex, "readFrom") != "" && ex["shieldedCerts"] != nil {
		have[hbStr(ex, "readFrom")] = hbMaps(ex, "shieldedCerts")
		names = append(names, hbStr(ex, "readFrom"))
	}
	for _, n := range hbMaps(plan, "nodes") {
		if hbBool(n, "later") {
			continue
		}
		r := h.hbFacts(hbStr(n, "name"))
		if r == nil || !hbBool(r, "ok") || hbObjOf(r["facts"]) == nil {
			continue
		}
		k := h.labelFor(hbStr(n, "name"))
		if _, ok := have[k]; !ok {
			names = append(names, k)
		}
		have[k] = hbMaps(hbObjOf(r["facts"]), "shieldedCerts")
	}
	owners := map[string]string{}
	var thumbs []string
	for _, k := range names {
		for _, c := range have[k] {
			t := hbStr(c, "thumbprint")
			if hbBool(c, "hasPrivateKey") && owners[t] == "" {
				owners[t] = k
				thumbs = append(thumbs, t)
			}
		}
	}
	for _, k := range names {
		miss := 0
		for _, t := range thumbs {
			ok := false
			for _, c := range have[k] {
				if hbStr(c, "thumbprint") == t && hbBool(c, "hasPrivateKey") {
					ok = true
				}
			}
			if !ok {
				miss++
			}
		}
		if miss > 0 {
			lacking = append(lacking, fmt.Sprintf("%s lacks %d", k, miss))
		}
	}
	switch {
	case len(names) == 0:
		return nil, "Read nodes to see each node's certificates."
	case len(thumbs) == 0:
		return nil, "No read computer has Shielded VM local certificates yet: none of its VMs has a virtual TPM."
	case len(lacking) == 0:
		return nil, fmt.Sprintf("Every read computer has the same %d certificate(s) with their private keys.", len(thumbs))
	}
	return lacking, "Not on every node: " + strings.Join(lacking, ", ") + ". VMs with a virtual TPM cannot start or live migrate there until you run Copy Shielded VM local certificates."
}

// form is hbForm: values kept only in this window (keys, passwords).
func (h *HvBuild) formVals() map[string]any {
	if h.form == nil {
		h.form = map[string]any{}
	}
	return h.form
}

func (h *HvBuild) copyText(t string) {
	if h.ctx != nil && h.ctx.Host != nil && h.ctx.Host.SetClipboardText(t) {
		h.say("Copied.", false)
		h.relayout()
	}
}

func (h *HvBuild) renderStorage() *ui.Box {
	plan := h.plan
	st := hbObj(plan, "storage")
	clustered := hbClusterPlan(plan)
	help := "A standalone host can store its VMs on a local data drive. Choose a SAN here only if the host will use an external storage array."
	none := "Local disk or storage prepared separately"
	if clustered {
		help = "Every node must be able to open the same VM files for failover. Choose how the nodes reach the storage. A Cluster Shared Volume (CSV) gives each node the same path to a shared disk."
		none = "Shared storage prepared separately"
	}
	box := hbSectionBox("4. Choose where VMs will live", "On each node", help)
	kind := hbStr(st, "kind")
	box.Children = append(box.Children, hbGrid(h.sel(st, "kind", "Storage", [][2]string{{"none", none}, {"iscsi", "iSCSI SAN"}, {"fc", "Fibre Channel SAN"}}, hbOpt{change: func(string) {
		if hbStr(st, "kind") != "none" {
			st["mpio"] = true
		}
		h.renderSoon()
	}})))
	switch {
	case kind == "none" && clustered:
		box.Children = append(box.Children, formHelpWrap("Prepare shared storage before placing VMs on the cluster. For an existing CSV, confirm its path under Failover Cluster Manager, Storage, Disks. For Hyper-V over SMB, prepare a supported SMB 3 share with permissions for every host and select the share when creating the VM. A local drive on just one node cannot host a VM that needs failover."))
	case kind == "none":
		box.Children = append(box.Children, formHelpWrap("Choose the VM and virtual disk folders on the Host settings step. Confirm the data drive has enough free space before creating VMs."))
	case kind == "iscsi":
		box.Children = append(box.Children, formHelpWrap("iSCSI uses Ethernet to reach a storage array. Enter the array portal addresses, select dedicated storage adapters and give each an address. Present the intended disks to each node on the array."))
	default:
		box.Children = append(box.Children, formHelpWrap("Fibre Channel uses dedicated storage ports. Use the port identifiers (WWPNs) from Read nodes to zone the fabric and present the intended disks to each node."))
	}
	if kind != "none" {
		box.Children = append(box.Children, h.check(st, "mpio", "Multipath I/O (MPIO)", h.renderSoon))
		if hbBool(st, "mpio") {
			box.Children = append(box.Children, hbGrid(h.sel(st, "loadBalance", "MPIO default load balancing policy", [][2]string{{"", "Leave Windows' default (recommended)"}, {"RR", "Round robin on every path (RR)"}, {"LQD", "Least queue depth (LQD)"}, {"LB", "Least blocks (LB)"}, {"FOO", "Fail over only (FOO)"}, {"None", "Clear a default set earlier (None)"}}, hbOpt{})))
			why := ""
			if ex := hbObjOf(plan["existing"]); ex != nil && hbBool(hbObj(plan, "cluster"), "join") {
				if lb := hbStr(st, "loadBalance"); lb != "" {
					why = "Copied from " + hbStr(ex, "readFrom") + ", which has " + lb + ". "
				} else {
					why = hbStr(ex, "readFrom") + " leaves Windows' default, so the new nodes leave it too. "
				}
			}
			l := dcWhy()
			l.Text = why + "Left alone, Windows picks a policy for each disk. On arrays with two controllers (ALUA) that keeps I/O on the controller that owns the LUN; round robin on every path also uses the slower paths through the other controller."
			box.Children = append(box.Children, l)
		} else if kind == "iscsi" {
			box.Children = append(box.Children, hbTick("Connect one path per target while MPIO is off (several paths without MPIO show each LUN more than once, which can corrupt data)", !hbBool(st, "allPathsWithoutMpio"), func(on bool) {
				st["allPathsWithoutMpio"] = !on
				h.touch()
				h.renderSoon()
			}))
		}
	}
	if kind == "iscsi" {
		box.Children = append(box.Children,
			hbGrid(h.input(st, "portals", "Target portals (address:port)", hbOpt{list: true, max: 600, placeholder: "address:3260, address:3260"}), h.input(st, "targetFilter", "Only targets whose name contains (optional)", hbOpt{max: 200})),
			h.check(st, "jumbo", "Jumbo frames on the iSCSI adapters", nil),
			formHelpWrap("iSCSI adapters: physical adapters kept out of the virtual switches, one address each. Every adapter is connected to every portal in its own subnet, so each controller is reached on each path."))
		for ni, node := range hbMaps(plan, "nodes") {
			if hbBool(node, "later") {
				continue
			}
			box.Children = append(box.Children, h.iscsiCard(plan, st, node, ni))
		}
	}
	if kind == "fc" {
		if arrays := hbMaps(st, "arrays"); len(arrays) > 0 {
			var names []string
			for _, a := range arrays {
				names = append(names, hbStr(a, "vendor")+" "+hbStr(a, "product"))
			}
			box.Children = append(box.Children, hbLine("Microsoft MPIO will claim: "+strings.Join(names, ", ")+" (as the LUNs reported themselves to ESXi). Install the array vendor's DSM instead if it requires one.", ui.ToneMuted))
		}
	}
	sizing := hbMaps(plan, "sizing")
	if len(sizing) > 0 {
		box.Children = append(box.Children, hbSub("Cluster Shared Volumes the datastores need"))
		var rows [][]any
		caps := ui.VBox(12)
		for _, z := range sizing {
			rows = append(rows, []any{hbStr(z, "datastore"), hbStr(z, "type"), BytesShort(hbNum(z, "capacityBytes")), BytesShort(hbNum(z, "usedBytes")), BytesShort(hbNum(z, "suggestedBytes")), hbStr(z, "label"), hbStr(z, "note")})
			used := maxF(0, hbNum(z, "usedBytes"))
			sug := maxF(used, hbNum(z, "suggestedBytes"))
			total := maxF(sug, hbNum(z, "capacityBytes"))
			label := hbStr(z, "label")
			if label == "" {
				label = hbStr(z, "datastore")
			}
			if label == "" {
				label = "CSV"
			}
			if ds := hbStr(z, "datastore"); ds != "" && hbStr(z, "label") != "" && hbStr(z, "label") != ds {
				label += " (" + ds + ")"
			}
			caps.Children = append(caps.Children, CapBar(CapBarOpts{Label: label, Used: used, Growth: sug - used, Total: total, Reserve: float64(int64(total*0.10 + 0.5)), UsedLabel: "In use", GrowthLabel: "Headroom"}))
		}
		st := vmTable([]string{"Datastore", "Type", "VMware size", "In use", "LUN of at least", "Suggested label", ""}, rows).tall()
		st.Above = 5.6
		box.Children = append(box.Children, st, caps)
	}
	// The optional checks follow the disks, whatever those show.
	defer func() {
		if !h.showAll {
			box.Children = append(box.Children, over(5, h.connectorsLink()))
		}
	}()
	dh := ui.HBox(0, hbSub("Disks to prepare"))
	dh.Children = append(dh.Children, nonNil(h.tagFor(plan, "disks"))...)
	dh.Align, dh.Above = ui.AlignCenter, 7
	box.Children = append(box.Children, dh)
	cl := hbObj(plan, "cluster")
	if hbBool(cl, "join") {
		t := hbStr(cl, "name") + " already has its shared disks"
		if ex := hbObjOf(plan["existing"]); ex != nil {
			var csv []string
			for _, v := range hbMaps(ex, "csvs") {
				csv = append(csv, hbStr(v, "name"))
			}
			if len(csv) > 0 {
				t += " (" + strings.Join(csv, ", ") + ")"
			}
		}
		box.Children = append(box.Children, formHelpWrap(t+". Present the same LUNs to the new nodes on the array; they see the Cluster Shared Volumes once they join."))
		return box
	}
	if w := h.whyLine(plan, "disks"); w != nil {
		box.Children = append(box.Children, w)
	}
	first := hbActiveFirst(plan)
	var fr map[string]any
	if first != nil {
		fr = h.hbFacts(hbStr(first, "name"))
	}
	var disks []map[string]any
	if fr != nil && hbBool(fr, "ok") {
		for _, d := range hbMaps(hbObjOf(fr["facts"]), "disks") {
			if !hbBool(d, "boot") && !hbBool(d, "system") {
				disks = append(disks, d)
			}
		}
	}
	if len(disks) == 0 {
		if fr != nil {
			box.Children = append(box.Children, formHelpWrap("The first node sees no disks other than its Windows disk yet. Connect storage, then Read nodes again."))
		} else {
			box.Children = append(box.Children, formHelpWrap("Read nodes to choose the shared disks the first node sees."))
		}
		return box
	}
	box.Children = append(box.Children, formHelpWrap("Only empty disks are initialized and formatted. Disks with partitions are left in place. Select only disks assigned to this build. A disk witness, if chosen, needs its own disk."))
	for _, d := range disks {
		box.Children = append(box.Children, h.diskCard(plan, st, d, sizing, clustered))
	}
	return box
}

func nonNil(w ui.Widget) []ui.Widget {
	if w == nil {
		return nil
	}
	return []ui.Widget{w}
}

// diskCard is one disk the first node sees: its tick box and, once chosen,
// its label, use and file system.
func (h *HvBuild) diskCard(plan, st, d map[string]any, sizing []map[string]any, clustered bool) ui.Widget {
	uid := hbStr(d, "uniqueId")
	var chosen map[string]any
	for _, x := range hbMaps(st, "disks") {
		if hbStr(x, "uniqueId") == uid {
			chosen = x
		}
	}
	empty := hbStr(d, "style") == "RAW"
	state := "empty"
	if !empty {
		if hbBool(d, "clustered") {
			state = "a cluster disk"
		} else {
			state = fmt.Sprintf("%d partition(s), never changed", int(hbNum(d, "partitions")))
		}
	}
	name := hbStr(d, "name")
	if name == "" {
		name = "disk"
	}
	text := fmt.Sprintf("Disk %d: %s, %s, %s", int(hbNum(d, "number")), name, BytesShort(hbNum(d, "sizeBytes")), state)
	if b := hbStr(d, "bus"); b != "" {
		text += ", " + b
	}
	mine := func() { hbMine(plan, "disks") }
	hasWitness := func() bool {
		for _, x := range hbMaps(st, "disks") {
			if hbStr(x, "use") == "witness" {
				return true
			}
		}
		return false
	}
	cb := hbTick(text, chosen != nil, func(on bool) {
		if on {
			size := hbNum(d, "sizeBytes")
			var match map[string]any
			for _, z := range sizing {
				if hbNum(z, "suggestedBytes") > 0 && size >= hbNum(z, "capacityBytes")*0.9 {
					match = z
					break
				}
			}
			small := size < 10*hbGiB && clustered && !hasWitness()
			label := fmt.Sprintf("CSV-%d", len(hbArr(st, "disks"))+1)
			if match != nil {
				label = hbStr(match, "label")
			} else if small {
				label = "Witness"
			}
			use := "volume"
			if clustered {
				use = "csv"
				if small {
					use = "witness"
				}
			}
			ds := ""
			if match != nil {
				ds = hbStr(match, "datastore")
			}
			st["disks"] = append(hbArr(st, "disks"), map[string]any{"uniqueId": uid, "label": label, "fileSystem": "ReFS", "use": use, "sizeBytes": size, "datastore": ds})
		} else {
			var keep []any
			for _, x := range hbMaps(st, "disks") {
				if hbStr(x, "uniqueId") != uid {
					keep = append(keep, x)
				}
			}
			if keep == nil {
				keep = []any{}
			}
			st["disks"] = keep
		}
		mine()
		h.touch()
		h.renderSoon()
	})
	cb.Disabled = !empty && chosen == nil && !hbBool(d, "clustered")
	card := hbCard(under8(cb))
	if chosen != nil {
		uses := [][2]string{{"volume", "Data volume with a drive letter"}}
		if clustered {
			uses = [][2]string{{"csv", "Cluster Shared Volume"}, {"witness", "Witness disk"}}
		}
		ws := []ui.Widget{h.input(chosen, "label", "Label", hbOpt{max: 32, input: func(string) { mine() }}), h.sel(chosen, "use", "Use", uses, hbOpt{change: func(string) { mine(); h.renderSoon() }})}
		if hbStr(chosen, "use") != "witness" {
			ws = append(ws, h.sel(chosen, "fileSystem", "File system", [][2]string{{"ReFS", "ReFS"}, {"NTFS", "NTFS"}}, hbOpt{change: func(string) { mine() }}))
		}
		card.Children = append(card.Children, hbGrid(ws...))
	}
	return card
}

// iscsiCard is one node's iSCSI adapters, sessions and initiator name.
func (h *HvBuild) iscsiCard(plan, st, node map[string]any, ni int) ui.Widget {
	card := hbCard(hbHead(h.nodeLabel(node, ni), nonNil(h.tagFor(node, "storage"))...))
	read := h.hbFacts(hbStr(node, "name"))
	var nf map[string]any
	if read != nil && hbBool(read, "ok") {
		nf = hbObjOf(read["facts"])
	}
	adapters := hbMaps(nf, "adapters")
	mine := func() { hbMine(node, "storage") }
	for i, nic := range hbMaps(node, "storage") {
		i := i
		var ad ui.Widget
		if len(adapters) > 0 {
			ch := [][2]string{{"", "Choose"}}
			for _, a := range adapters {
				ch = append(ch, [2]string{hbStr(a, "name"), hbAdapterLabel(a)})
			}
			ad = h.sel(nic, "adapter", "Adapter", ch, hbOpt{change: func(string) { mine() }})
		} else {
			ad = h.input(nic, "adapter", "Adapter", hbOpt{max: 128, placeholder: "Port name", input: func(string) { mine() }})
		}
		rm := ui.SecondaryButton("Remove", "", func() {
			l := hbArr(node, "storage")
			if i < len(l) {
				node["storage"] = append(append([]any{}, l[:i]...), l[i+1:]...)
			}
			mine()
			h.touch()
			h.renderSoon()
		})
		card.Children = append(card.Children, hbGrid(ad, h.input(nic, "ip", "Address", hbOpt{max: 40, ipMask: true, placeholder: "address / subnet mask", input: func(string) { mine() }}), hbNamed(" ", ui.HBox(0, rm, ui.Spacer()))))
	}
	if w := h.whyLine(node, "storage"); w != nil {
		card.Children = append(card.Children, w)
	}
	if len(hbArr(node, "storage")) == 0 && len(hbStrs(node, "sourceIscsi")) > 0 {
		l := dcWhy()
		l.Text = "Under ESXi: " + strings.Join(hbStrs(node, "sourceIscsi"), ", ") + "."
		card.Children = append(card.Children, l)
	}
	card.Children = append(card.Children, ui.HBox(0, ui.SecondaryButton("Add iSCSI adapter", "", func() {
		node["storage"] = append(hbArr(node, "storage"), map[string]any{"adapter": "", "ip": ""})
		mine()
		h.touch()
		h.renderSoon()
	}), ui.Spacer()))
	// .hb-sessions: the count in bold and the pairs after it on its line.
	count, notes := mvRich("", "#1b2333", "", "#52647c", nil), ui.VBox(0)
	count.leadGap = 4.2
	notes.Above = -1
	card.Children = append(card.Children, over(5.6, count), notes)
	h.livePart(func() {
		pairs, ns := hbIscsiPlan(st, node)
		if len(pairs) > 0 {
			count.lead = plural(len(pairs), "session") + " per target"
			var parts []string
			for _, p := range pairs {
				parts = append(parts, p[0]+" to "+p[1])
			}
			count.text = strings.Join(parts, " · ")
		} else {
			count.lead = "1 session per target"
			count.text = "Windows chooses the path until this node's iSCSI adapters have addresses."
		}
		notes.Children = nil
		for _, t := range ns {
			notes.Children = append(notes.Children, over(2, hbWhy(t)))
		}
	})
	if nf != nil && hbStr(nf, "initiator") != "" {
		iqn := hbStr(node, "initiator")
		if iqn == "" {
			iqn = hbStr(nf, "initiator")
		}
		say := mvRich("", "#1b2333", "iSCSI initiator name: **"+iqn+"**. On the array, give exactly this name access to the LUNs.", "#1b2333", nil)
		row := ui.HBox(4.2, grow(say), ui.SecondaryButton("Copy", "", func() { h.copyText(iqn) }))
		row.Align = ui.AlignCenter
		card.Children = append(card.Children, hbIqnBox(false, row))
	} else if nf != nil {
		card.Children = append(card.Children, h.iscsiMissing(node, nf))
	}
	if nf != nil && !hbBool(nf, "partOfDomain") && (hbBool(hbObj(plan, "cluster"), "enabled") || len(hbArr(plan, "nodes")) > 1) {
		card.Children = append(card.Children, hbWarnLine("Not joined to the domain yet. Joining changes this name, so join first, read the node again and register the name it shows then. The storage step waits for that."))
	}
	l := dcWhy()
	l.Text = "Only to match a name already registered on the array. Empty keeps the name Windows gave the node."
	card.Children = append(card.Children, hbGrid(h.input(node, "initiator", "Use this initiator name instead (optional)", hbOpt{max: 223, placeholder: "iqn.yyyy-mm.domain:name"})), l)
	return card
}

// hbIqnBox is .hb-iqn: a node's iSCSI name in a blue box, amber while the
// name is missing.
func hbIqnBox(missing bool, kids ...ui.Widget) ui.Widget {
	fill, line := "#f4f8ff", "#c7d7f2"
	if missing {
		fill, line = "#fffbf2", "#f3d19c"
	}
	b := ui.VBox(4.2, kids...)
	b.Above = 5.6
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex(fill), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex(line), ui.TwinFill), Radius: 6,
			Padding: ui.Insets{Top: 1 + 6*x.Sp(), Bottom: 1 + 6*x.Sp(), Left: 1 + 8*x.Sp(), Right: 1 + 8*x.Sp()}}
	}
	return b
}

// iscsiMissing is hbIscsiMissing: why a node has no initiator name yet,
// with Start the iSCSI service when the service is only stopped.
func (h *HvBuild) iscsiMissing(node, nf map[string]any) ui.Widget {
	name := hbStr(node, "name")
	switch hbStr(nf, "iscsiState") {
	case "stopped":
		svc := hbObjOf(nf["iscsiService"])
		status := strings.ToLower(hbStr(svc, "status"))
		if status == "" {
			status = "stopped"
		}
		t := "iSCSI initiator name: not available yet. The Microsoft iSCSI Initiator service on this node is " + status
		if s := hbStr(svc, "startType"); s != "" {
			t += " (start type " + s + ")"
		}
		t += ", so Windows has not created the name."
		if e := hbStr(nf, "expectedInitiator"); e != "" {
			t += " It will be **" + e + "** (expected, not confirmed) once the service starts (if the node is renamed or joined to a domain first, the name follows the new name)."
		}
		return hbIqnBox(true, mvRich("", "#1b2333", t, "#1b2333", nil), h.nodeStepBox("iscsiservice:"+name, nodeStep{preview: "Start the iSCSI service on this node", apply: "Approve and start…", title: "Start the iSCSI service on " + name, help: "Preview first: it lists what changes on " + name + " only. Approving starts the service, then reads this node again.", done: "Started. Reading " + name + " again."}))
	case "missing":
		return hbIqnBox(true, bodyText("iSCSI initiator name: none. The Microsoft iSCSI Initiator service (MSiSCSI) is not on this node, so it cannot connect to iSCSI storage.", 12, ui.WeightNormal, "#92400e"))
	case "error":
		e := hbStr(nf, "iscsiError")
		if e == "" {
			e = "no details"
		}
		return hbIqnBox(true, bodyText("iSCSI initiator name: could not be read. Windows answered: "+e+". Read nodes again; if it keeps failing, open iSCSI Initiator (iscsicpl.exe) on the node.", 12, ui.WeightNormal, "#92400e"))
	case "noport":
		return hbIqnBox(true, bodyText("iSCSI initiator name: not found. The Microsoft iSCSI Initiator service is running, but Windows reports no iSCSI initiator port on this node. Read nodes again in a moment; if it stays empty, open iSCSI Initiator (iscsicpl.exe) on the node.", 12, ui.WeightNormal, "#92400e"))
	}
	return hbIqnBox(true, bodyText("iSCSI initiator name: not read. Read nodes again to see it.", 12, ui.WeightNormal, "#1b2333"))
}

// keepSecret posts a key or password to /api/hvbuild/account, held in
// memory for this session.
func (h *HvBuild) keepSecret(field, key, done string) {
	h.post("/api/hvbuild/account", map[string]any{"user": hbStr(h.s, "user"), "password": "", key: hbStr(h.formVals(), field)}, func(err error, _ map[string]any) {
		if err == nil {
			h.formVals()[field] = ""
			h.say(done, false)
			h.renderSoon()
		}
	})
}

func (h *HvBuild) renderSettings() *ui.Box {
	plan := h.plan
	cl := hbObj(plan, "cluster")
	if _, ok := cl["addresses"].([]any); !ok {
		cl["addresses"] = []any{}
	}
	multi := hbClusterPlan(plan)
	join := hbBool(cl, "join")
	title := "5. Live migration and default folders"
	where, help := "On each node", ""
	cname := hbStr(cl, "name")
	if cname == "" {
		cname = "the cluster"
	}
	if join {
		title = "5. Joining " + cname + ", and live migration"
	} else if multi {
		title = "5. Failover cluster and live migration"
	}
	if multi {
		where = "On this computer"
		help = "The cluster steps run from this computer with your own Windows account (PowerShell remoting cannot pass an account on from one node to the others). It must be an administrator on every node"
		if join {
			help += " and on " + cname + "."
		} else {
			help += " and allowed to create the cluster's computer object in Active Directory."
		}
	}
	box := hbSectionBox(title, where, help)
	add := func(ws ...ui.Widget) { box.Children = append(box.Children, ws...) }
	if multi {
		if join {
			add(formHelpWrap("The existing cluster supplies its name, networks, shared volumes and quorum settings. Check that the new node can reach the same storage."))
		} else {
			add(formHelpWrap("Give the cluster its own name and a free management IP address. A witness provides an extra vote so the cluster can decide which nodes may keep running. For a two-node cluster, choose a witness that can stay online if either host fails."))
		}
	}
	s := h.s
	if join {
		add(hbGrid(h.input(cl, "name", "Cluster the nodes join", hbOpt{max: 15, placeholder: "Its name, as read in step 1"})))
		t := "Its networks, quorum and Cluster Shared Volumes are left as they are; the new nodes only join."
		if ex := hbObjOf(plan["existing"]); ex != nil {
			n := len(hbArr(ex, "members"))
			w := ""
			if x := hbStr(ex, "witness"); x != "" {
				w = ", " + x
			}
			t = "Read at " + h.when(hbStr(ex, "readAt")) + ": " + plural(n, "node") + w + ". " + t
		}
		add(hbLine(t, ui.ToneMuted))
	} else if multi {
		add(hbGrid(
			h.input(cl, "name", "Cluster name (its computer name in AD)", hbOpt{max: 15, placeholder: "Up to 15 characters", sug: &hbSug{plan, "cluster.name"}}),
			h.input(cl, "addresses", "Cluster IP address", hbOpt{list: true, max: 120, placeholder: "A free address", sug: &hbSug{plan, "cluster.addresses"}}),
			h.sel(cl, "witness", "Quorum witness", [][2]string{{"disk", "Disk witness"}, {"fileshare", "File share witness"}, {"cloud", "Cloud witness (Azure)"}, {"none", "None (not recommended)"}}, hbOpt{sug: &hbSug{plan, "witness"}, change: func(string) { h.renderSoon() }})))
		switch hbStr(cl, "witness") {
		case "fileshare":
			add(h.input(cl, "witnessShare", "Witness share (the cluster's computer account needs Full Control)", hbOpt{max: 260, placeholder: `\\server\share`}))
		case "cloud":
			held := "kept in memory only"
			if hbBool(s, "hasCloudKey") {
				held = "held for this session"
			}
			add(hbGrid(h.input(cl, "cloudAccount", "Azure storage account", hbOpt{max: 24}), h.input(h.formVals(), "cloudKey", "Access key ("+held+")", hbOpt{password: true, max: 512, noTouch: true})))
			add(ui.HBox(0, ui.SecondaryButton("Keep the key for this session", "", func() {
				k := strings.TrimSpace(hbStr(h.formVals(), "cloudKey"))
				if k == "" {
					h.say("Type the access key first.", true)
					h.relayout()
					return
				}
				h.formVals()["cloudKey"] = k
				h.keepSecret("cloudKey", "cloudKey", "The access key is held in memory for the quorum step.")
			}), ui.Spacer()))
		}
		add(h.check(cl, "storageTests", "Include the Storage tests in validation (they take the new shared disks offline briefly; left out once the cluster exists)", nil))
	}
	if multi || join {
		add(h.testDiskPicker(plan, cl))
		add(h.svmCard(plan, cl))
	}
	if h.showAll {
		add(h.settingsForm(plan))
	} else {
		add(hbOptional("Change recommended host settings", func() {
			h.openFold("Change recommended host settings", h.settingsForm(plan), ui.DrawerWide)
		}))
	}
	se := hbObj(plan, "settings")
	ph := `D:\Hyper-V\Virtual Hard Disks`
	pv := `D:\Hyper-V`
	if multi {
		ph, pv = `C:\ClusterStorage\Volume1\Hyper-V`, `C:\ClusterStorage\Volume1\Hyper-V`
	}
	firstHost := func() string {
		for _, n := range hbMaps(plan, "nodes") {
			if !hbBool(n, "later") && strings.TrimSpace(hbStr(n, "name")) != "" {
				return strings.TrimSpace(hbStr(n, "name"))
			}
		}
		return ""
	}
	note := dcWhy()
	note.Hidden = true
	pathField := func(key, label, placeholder string) ui.Widget {
		w, f := h.inputF(se, key, label, hbOpt{max: 260, placeholder: placeholder})
		b := PathBrowse(h.api, h.Post, f, note, PathPick{Title: "Choose the default folder on the nodes.", NoHost: "Type the first node's name in step 2 first.", Remote: firstHost})
		return hbBeside(w, b)
	}
	cols := hbGrid(pathField("vhdPath", "Default virtual hard disk folder (optional)", ph), pathField("vmPath", "Default VM folder (optional)", pv))
	add(cols, note, over(0, hbLine("These are paths on the nodes. Browse host opens the first node's drives through its administrative shares (C$, D$) with your Windows account; a folder on a Cluster Shared Volume is the same on every node.", ui.ToneMuted)))
	return box
}

// when is fmtWhen with the screen's clock.
func (h *HvBuild) when(s string) string {
	return FmtWhen(s, h.Now(), false)
}

// testDiskPicker is the optional spare LUN for validation's Storage tests.
func (h *HvBuild) testDiskPicker(plan, cl map[string]any) ui.Widget {
	st := hbObj(plan, "storage")
	tf := hbActiveFirst(plan)
	var tr map[string]any
	if tf != nil {
		tr = h.hbFacts(hbStr(tf, "name"))
	}
	inPlan := func(id string) bool {
		for _, x := range hbMaps(st, "disks") {
			if hbStr(x, "uniqueId") == id {
				return true
			}
		}
		return false
	}
	choices := [][2]string{{"", "None: leave the Storage tests out"}}
	found := false
	n := 0
	if tr != nil && hbBool(tr, "ok") {
		for _, d := range hbMaps(hbObjOf(tr["facts"]), "disks") {
			id := hbStr(d, "uniqueId")
			if hbBool(d, "boot") || hbBool(d, "system") || hbBool(d, "clustered") || !(hbStr(d, "style") == "RAW" || hbNum(d, "partitions") == 0) || id == "" || inPlan(id) {
				continue
			}
			name := hbStr(d, "name")
			if name == "" {
				name = "disk"
			}
			choices = append(choices, [2]string{id, fmt.Sprintf("Disk %d: %s, %s, empty", int(hbNum(d, "number")), name, BytesShort(hbNum(d, "sizeBytes")))})
			n++
			if id == hbStr(cl, "testDisk") {
				found = true
			}
		}
	}
	if td := hbStr(cl, "testDisk"); td != "" && !found {
		choices = append(choices, [2]string{td, "Disk " + td})
	}
	why := "A small spare LUN presented to every node that is not a cluster disk, Cluster Shared Volume or witness. Validation then tests disk reservations on that disk only, so the cluster's disks and running VMs are not touched."
	if n == 0 && tf != nil {
		if tr != nil && hbBool(tr, "ok") {
			why += " " + hbStr(tf, "name") + " sees no empty spare disk yet."
		} else {
			why += " Read nodes to list the first node's empty disks."
		}
	}
	l := dcWhy()
	l.Text = why
	return over(0, ui.VBox(2, hbGrid(h.sel(cl, "testDisk", "Test disk for storage validation (optional)", choices, hbOpt{})), l))
}

// svmCard is the Shielded VM local certificates card.
func (h *HvBuild) svmCard(plan, cl map[string]any) ui.Widget {
	lacking, text := h.hbSvm(plan)
	line := hbLine(text, ui.ToneMuted)
	if len(lacking) > 0 {
		line.Tone = ui.ToneWarn
	}
	held := "kept in memory only"
	if hbBool(h.s, "hasCertKey") {
		held = "held for this session"
	}
	note := dcWhy()
	note.Hidden = true
	bw, bf := h.inputF(cl, "certBackup", "Backup folder on this computer (optional)", hbOpt{max: 260, placeholder: "Leave empty for no backup"})
	bb := PathBrowse(h.api, h.Post, bf, note, PathPick{Kind: "folder", Title: "Choose the folder for the certificate backup."})
	cols := hbGrid(hbBeside(bw, bb), h.input(h.formVals(), "certKey", "Backup password ("+held+")", hbOpt{password: true, max: 256, noTouch: true}))
	keep := ui.SecondaryButton("Keep the password for this session", "", func() {
		if len(hbStr(h.formVals(), "certKey")) < 8 {
			h.say("Type a backup password of at least 8 characters first.", true)
			h.relayout()
			return
		}
		h.keepSecret("certKey", "certKey", "The backup password is held in memory for the certificate step.")
	})
	why := dcWhy()
	why.Text = "A VM with a virtual TPM starts or live migrates only on a host that has the certificates of the host that made it, with their private keys. The step Copy Shielded VM local certificates copies them between every node in both directions; with a backup folder it also saves one password-protected PFX per certificate here."
	return hbCard(hbHead("Shielded VM local certificates"), line, cols, note, ui.HBox(0, keep, ui.Spacer()), why)
}

// settingsForm is hbRenderSettings: every host setting with its
// recommended default and reason until the operator changes it.
func (h *HvBuild) settingsForm(plan map[string]any) ui.Widget {
	se := hbObj(plan, "settings")
	ex := hbObjOf(plan["existing"])
	for _, k := range hbSettingKeys {
		if hbIsSug(plan, k) {
			why := hbSettingWhy[k]
			if ex != nil && hbExistingSetting.MatchString(k) {
				n := hbStr(ex, "name")
				if n == "" {
					n = "the existing Hyper-V"
				}
				why = "Matches " + n + ". " + why
			}
			h.whys.set(plan, k, why)
		}
	}
	on := [][2]string{{"on", "On"}, {"off", "Off"}, {"", "Leave as it is"}}
	nums := func(l ...int) [][2]string {
		var r [][2]string
		for _, n := range l {
			r = append(r, [2]string{strconv.Itoa(n), strconv.Itoa(n)})
		}
		return r
	}
	sug := func(k string) *hbSug { return &hbSug{plan, k} }
	if hbStr(se, "timeZone") == "" && !hbIsMine(plan, "set:timeZone") {
		hbMark(plan, "set:timeZone")
	}
	if hbIsSug(plan, "set:timeZone") {
		if hbStr(se, "timeZone") != "" {
			from := hbStr(se, "timeZoneFrom")
			if from == "" {
				from = "the hosts read"
			}
			h.whys.set(plan, "set:timeZone", "Matches "+from+". Every node uses it; Compare and Validate warn when nodes differ.")
		} else {
			h.whys.set(plan, "set:timeZone", "Nothing to copy from: each host keeps its own zone. Pick one for a new build so every node matches.")
		}
	}
	tzW, tzF := h.inputF(se, "timeZone", "Time zone", hbOpt{max: 64, placeholder: "Leave each host's own", sug: sug("set:timeZone"), input: func(string) { se["timeZoneFrom"] = "" }})
	for _, z := range hbTimeZoneList {
		tzF.Choices = append(tzF.Choices, ui.Option{Value: z, Text: z})
	}
	_ = tzW
	macW := h.input(se, "macBase", "MAC address range per host (optional)", hbOpt{max: 11, placeholder: "00-15-5D-0A"})
	macWhy := dcWhy()
	macWhy.Text = "Four bytes: each host then hands out its own 256 addresses (01 for node 1, 02 for node 2), and VMs keep the ones they have. Left empty, hosts keep the range Hyper-V picked from their address, which hosts whose addresses end alike can share."
	note := dcWhy()
	note.Hidden = true
	upW, upF := h.inputF(se, "updatePackage", "Update package for Install updates (optional, .msu or .cab)", hbOpt{max: 260, placeholder: `D:\Updates\windows-kb.msu`})
	upB := PathBrowse(h.api, h.Post, upF, note, PathPick{Kind: "file", Filter: "update", Title: "Choose the update package to install"})
	grid := hbGrid(
		h.sel(se, "migrationAuth", "Live migration authentication", [][2]string{{"Kerberos", "Kerberos"}, {"CredSSP", "CredSSP"}}, hbOpt{sug: sug("set:migrationAuth")}),
		h.sel(se, "performance", "Live migration traffic", [][2]string{{"Compression", "Compression"}, {"SMB", "SMB (with RDMA)"}, {"TCPIP", "TCP/IP"}}, hbOpt{sug: sug("set:performance")}),
		h.sel(se, "maxMigrations", "Simultaneous live migrations", nums(1, 2, 3, 4, 6, 8, 12, 16), hbOpt{number: true, sug: sug("set:maxMigrations")}),
		h.sel(se, "maxStorageMigrations", "Simultaneous storage migrations", nums(1, 2, 3, 4, 6, 8), hbOpt{number: true, sug: sug("set:maxStorageMigrations")}),
		h.sel(se, "enhancedSession", "Enhanced session mode policy", on, hbOpt{sug: sug("set:enhancedSession")}),
		h.sel(se, "numaSpanning", "NUMA spanning", on, hbOpt{sug: sug("set:numaSpanning")}),
		h.sel(se, "powerPlan", "Power plan", [][2]string{{"high", "High performance"}, {"", "Leave as it is"}}, hbOpt{sug: sug("set:powerPlan")}),
		h.sel(se, "remoteDesktop", "Remote Desktop", [][2]string{{"on", "On, with Network Level Authentication"}, {"", "Leave as it is"}}, hbOpt{sug: sug("set:remoteDesktop")}),
		tzW,
		ui.VBox(2, macW, macWhy),
		hbBeside(upW, upB),
	)
	box := hbStack(grid, note)
	// Hosts already running Hyper-V that take the settings too (none ticked).
	var members []string
	for _, m := range hbMaps(ex, "members") {
		members = append(members, hbStr(m, "name"))
	}
	if _, ok := plan["settingsHosts"].([]any); !ok {
		plan["settingsHosts"] = []any{}
	}
	isMember := func(h2 string) bool {
		for _, m := range members {
			if strings.EqualFold(m, h2) {
				return true
			}
		}
		return false
	}
	hosts := ui.VBox(4.2, bodyText("Also give these settings to hosts already running Hyper-V", 14, ui.WeightNormal, "#1b2333"))
	hosts.Above = 5.6
	for _, name := range members {
		name := name
		ticked := false
		for _, x := range hbStrs(plan, "settingsHosts") {
			if strings.EqualFold(x, name) {
				ticked = true
			}
		}
		label := name
		if hbStr(ex, "kind") == "join" {
			n := hbStr(ex, "name")
			if n == "" {
				n = "the cluster"
			}
			label += " (in " + n + ")"
		}
		hosts.Children = append(hosts.Children, hbTick(label, ticked, func(on bool) {
			var l []any
			for _, x := range hbStrs(plan, "settingsHosts") {
				if !strings.EqualFold(x, name) {
					l = append(l, x)
				}
			}
			if on {
				l = append(l, name)
			}
			if l == nil {
				l = []any{}
			}
			plan["settingsHosts"] = l
			h.touch()
		}))
	}
	var others []string
	for _, x := range hbStrs(plan, "settingsHosts") {
		if !isMember(x) {
			others = append(others, x)
		}
	}
	ov := map[string]any{"v": strings.Join(others, ", ")}
	hosts.Children = append(hosts.Children, h.input(ov, "v", "Other Hyper-V hosts (separate several with commas)", hbOpt{max: 600, placeholder: "HV-HOST09.example.com", input: func(raw string) {
		var l []any
		for _, x := range hbStrs(plan, "settingsHosts") {
			if isMember(x) {
				l = append(l, x)
			}
		}
		for _, x := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' }) {
			l = append(l, x)
		}
		if l == nil {
			l = []any{}
		}
		plan["settingsHosts"] = l
	}}))
	box.Children = append(box.Children, hosts)
	return box
}
