package screens

import (
	"regexp"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// Move to HyperCore, Nutanix AHV, Proxmox VE or a physical server
// (renderVmMoveTarget): connect to the platform, build and upload the
// receiver media, create the VM, pair with its receiver, then copy and cut
// over, all from this computer.

var mvCreatable = map[string]bool{"scale": true, "nutanix": true, "proxmox": true}

var mvIsoJunk = regexp.MustCompile(`[^a-z0-9.-]+`)

var mvListSep = regexp.MustCompile(`[;\r\n]+`)

func mvList(text string) []string {
	out := []string{}
	for _, p := range mvListSep.Split(text, -1) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// by picks a text by target platform; any is every other one's.
func mvBy(target string, m map[string]string, any string) string {
	if s, ok := m[target]; ok {
		return s
	}
	return any
}

func (t *vmMoveTab) target(vm, r jv) ui.Widget {
	s := t.s
	target, v := s.m.tgt(), s.st
	if r.s("status") == "skip" || vm.b("template") || !(mvCreatable[target] || target == "physical") {
		return nil
	}
	tg := v.o("target")
	name, id := vm.s("name"), vm.s("id")
	label, creatable, physical := vmTargetName(target), mvCreatable[target], target == "physical"
	connected := tg.b("connected") && tg.s("platform") == target
	conn := mvFormOf(t.shared, "target|"+target)
	form := t.own("target|"+target, id)
	title, makes, ends, box := "Move this VM to "+label, "The new VM is created on "+label+", boots receiver media and", " and the new VM starts from its own disk.", "VM"
	reach := label + ", "
	if physical {
		title, makes, ends, box, reach = "Move this VM to a physical server", "The new server boots receiver media and", " and you restart the server from its own disk.", "server", ""
	}
	t.tgStatus.sync(tg.s("message"), tg.b("failed"))
	kids := []ui.Widget{mvStrong(title),
		mvRunsOn("Runs on this computer, your admin computer or jump box.", "It must reach vCenter, "+reach+"and the receiver on the new "+box+"; the disks pass through it. Nothing is installed in the VMware VM.", false),
		mvHelp(makes + " receives each disk straight onto its own disk. Copy while the VMware VM keeps running, as often as you like; each copy after the first sends only what changed. At the cutover the guest is shut down, the last changes are copied" + ends + " The VMware VM is left powered off, so going back is starting it again."),
		mvTop(6, t.tgStatus)}
	created, receiver, last := tg.o("created").o(id), tg.o("receivers").o(id), t.lastMove(vm)
	n := 0
	step := func(title string) string { n++; return strconv.Itoa(n) + ". " + title }
	if creatable {
		kids = append(kids, t.targetConnect(step("Connect to "+label), target, tg, conn, connected))
	}

	// Receiver media.
	drivers := "the VirtIO drivers (virtio-win) for " + label
	ph := `D:\virtio-win\amd64\2k22`
	if physical {
		drivers, ph = drivers+" guests, or the server vendor's storage and network drivers", `D:\Drivers\Server`
	}
	folders := conn.text("drivers", ph, "", nil)
	dn := t.browseNote()
	media := []ui.Widget{mvField("Driver folders (separate with ;)", folders, PathBrowse(s.api, s.Post, folders, dn, PathPick{Append: true, Title: "Choose a drivers folder on this computer to add. Each Browse adds one more folder."}), dn),
		mvRow(t.button("Build receiver media", func() {
			t.post("/api/vmware/target/media", map[string]any{"target": target, "drivers": mvList(conn.raw("drivers"))}, t.tgStatus, func(err error) {
				if err == nil {
					s.markRunning("media", "media", "Building receiver media.")
				}
			})
		}))}
	if p := tg.s("mediaPath"); p != "" {
		media = append(media, mvTop(6, mvDetail("Built: "+p, "good")))
	}
	if creatable {
		iso := conn.text("isoPath", `C:\Path\receiver.iso`, tg.s("mediaPath"), nil)
		in := t.browseNote()
		def, asLabel := "receiver-"+mvIsoJunk.ReplaceAllString(strings.ToLower(name), "-")+".iso", "Upload as"
		if target == "proxmox" {
			def, asLabel = "local/"+def, "Upload as (storage/file.iso)"
		}
		as := form.text("isoName", "", def, nil)
		upload := t.button("Upload to "+label, func() {
			t.post("/api/vmware/target/upload", map[string]any{"path": conn.val("isoPath"), "name": form.val("isoName")}, t.tgStatus, func(err error) {
				if err == nil {
					s.markRunning("upload", "uploading", "Uploading the receiver media.")
				}
			})
		})
		upload.Disabled = upload.Disabled || !connected
		media = append(media, mvField("ISO to upload", iso, PathBrowse(s.api, s.Post, iso, in, PathPick{Kind: "file", Filter: "iso", Title: "Choose the receiver ISO to upload"}), in),
			mvField(asLabel, as, nil, nil), mvTop(8, mvLeft(upload)))
		if tg.s("iso") != "" && connected {
			media = append(media, mvTop(6, mvDetail("Uploaded: "+tg.s("iso"), "good")))
		}
	}
	kids = append(kids, mvStep(step("Receiver media"), "Builds a Windows PE ISO with this program as the receiver, using the Windows ADK and its Windows PE add-on on this computer. Add the drivers the new machine needs to see its disks and network: "+drivers+".", "On this computer", media...))
	if creatable {
		kids = append(kids, mvStep(step("Create the VM"), "Same CPUs, memory, firmware and disks as on VMware (disk sizes round up). Nothing is changed if a VM with this name already exists.", "On "+label, t.targetCreate(vm, target, tg, created, form, connected)...))
	}

	// Receiver.
	waiting := created != nil && created.s("pairingName") != "" && !vmMadeCutOver(created)
	rtitle := step("Receiver")
	hand := func(st *mvStatus) []ui.Widget {
		if receiver != nil {
			if form.recv == nil || form.recv.Address.Value == "" && form.recv.Thumb.Value == "" {
				defer func() {
					a, th := receiver.o("link").s("address"), receiver.o("link").s("thumbprint")
					form.recv.Fill(&a, &th, nil)
				}()
			}
		}
		code := "ABCDE-FGHIJ-KLMNO-PQRST"
		if receiver != nil {
			code = "Held for this session"
		}
		out := t.receiver(form, "Paste the copied connection details, or type 192.0.2.50:8443", code, true)
		check := t.button("Check receiver", func() {
			a, th, c := form.recv.Values()
			t.post("/api/vmware/target/receiver", map[string]any{"vmId": id, "address": a, "code": c, "thumbprint": th}, st, func(err error) {
				if err == nil {
					form.recv.Code.SetValue("")
				}
			})
		})
		out = append(out, mvTop(8, mvLeft(check)))
		if receiver != nil {
			var li []ui.Widget
			disks := vm.a("disks")
			for i, m := range receiver.sa("mapping") {
				var d, rd jv
				if i < len(disks) {
					d = disks[i]
				}
				for _, x := range receiver.a("disks") {
					if x.s("name") == m {
						rd = x
						break
					}
				}
				dl := d.s("label")
				if dl == "" {
					dl = "Disk " + itoa(i+1)
				}
				to := m
				if rd.s("label") != "" {
					to += ", " + rd.s("label")
				}
				li = append(li, mvFind("good", dl+" ("+formatBytesShort(d.n("capacityBytes"))+") goes to "+to+" ("+formatBytesShort(rd.n("size"))+")."))
			}
			out = append(out, vmFindings(li...))
		}
		return out
	}
	if waiting {
		help := "Pairs by itself: the new VM carries its own pairing disc, so nothing is typed from its console. The disc is deleted at the cutover."
		var body []ui.Widget
		if receiver != nil {
			help = "Paired with this computer at " + receiver.o("link").s("address") + "."
		} else {
			body = append(body, mvHelp("Waiting for its receiver. The next Copy pairs it first if it has not answered yet."))
		}
		// The page's Pair by hand instead fold opens as a drawer (rule
		// 330), so it says what happened to its Check itself.
		body = append(body, mvTop(6, &vmFoldRow{Title: "Pair by hand instead", OnOpen: func() {
			st := newMvStatus()
			s.openFold("Pair by hand", ui.VBox(0, append(hand(st), mvTop(6, st))...))
		}}))
		kids = append(kids, mvStep(rtitle, help, "On the new VM", body...))
	} else {
		help, where := "Open the new VM's console on "+label+". The receiver shows its address, pairing code and thumbprint. Type them here.", "On the new VM's console"
		if physical {
			help, where = "Boot the new server from the receiver media (for example through its out-of-band console). Its screen shows the address, pairing code and thumbprint. Type them here.", "On the new server's console"
		}
		kids = append(kids, mvStep(rtitle, help, where, hand(t.tgStatus)...))
	}
	kids = append(kids, t.targetCopy(step("Copy and cut over"), vm, target, box, created, receiver, last, form, waiting))
	return mvTop(10, mvSection(kids...))
}

func (t *vmMoveTab) targetConnect(title, target string, tg jv, conn *mvForm, connected bool) ui.Widget {
	s := t.s
	held := func(k string) string {
		if connected {
			return tg.s(k)
		}
		return ""
	}
	proxmox := target == "proxmox"
	help, user, userPH, pass := "The password stays in memory until Forget or exit.", "User name", "admin", "Password"
	if proxmox {
		help, user, userPH, pass = "Use an API token (Datacenter > Permissions > API Tokens) with VM and storage rights. The secret stays in memory until Forget or exit.", "API token ID", "migrate@pve!move", "Token secret"
	}
	secretPH := ""
	if connected {
		secretPH = "Held for this session"
	}
	kids := []ui.Widget{
		mvField(mvBy(target, map[string]string{"nutanix": "Prism Central", "proxmox": "Proxmox VE host"}, "HyperCore cluster"),
			conn.text("server", mvBy(target, map[string]string{"nutanix": "prism-central.example.com", "proxmox": "pve1.example.com"}, "hypercore.example.com"), held("server"), nil), nil, nil),
		mvField(user, conn.text("user", userPH, held("user"), nil), nil, nil),
		mvField(pass, conn.secret("password", secretPH), nil, nil)}
	if target != "scale" {
		l, ph := "AHV cluster name", "Only cluster"
		if proxmox {
			l, ph = "Node", "First node"
		}
		kids = append(kids, mvField(l, conn.text("node", ph, held("node"), nil), nil, nil))
	}
	connect := func(thumb string) {
		body := map[string]any{"platform": target, "server": conn.val("server"), "user": conn.val("user"), "password": conn.raw("password"), "node": conn.val("node")}
		if body["server"] == "" || body["user"] == "" {
			t.tgStatus.say("Type the server and the user name or token ID.", true)
			s.relayout()
			return
		}
		if thumb != "" {
			body["thumbprint"] = thumb
		}
		t.post("/api/vmware/target/connect", body, t.tgStatus, func(err error) {
			if err == nil {
				conn.clear("password")
			}
		})
	}
	text := "Connect"
	if connected {
		text = "Connect again"
	}
	row := []ui.Widget{t.button(text, func() { connect("") })}
	if cert := tg.o("certificate"); cert != nil && !connected {
		thumb := cert.s("thumbprint")
		kids = append(kids, mvTop(6, mvDetail("The certificate is not trusted by Windows. SHA-256 thumbprint: "+thumb+". Trust it only if it matches the one shown on the server.", "warning")))
		row = append(row, t.button("Trust this thumbprint and connect", func() { connect(thumb) }))
	}
	if tg.b("connected") {
		row = append(row, t.button("Forget", func() {
			t.post("/api/vmware/target/forget", map[string]any{}, t.tgStatus, func(error) { conn.clear("password") })
		}))
	}
	kids = append(kids, mvRow(row...))
	if inv := tg.o("inventory"); connected && inv != nil {
		ver := inv.s("version")
		if ver == "" {
			ver = vmTargetName(target)
		}
		kids = append(kids, mvTop(6, mvDetail("Connected to "+tg.s("server")+": "+ver+".", "good")))
	}
	return mvStep(title, help, "From this computer", kids...)
}

func (t *vmMoveTab) targetCreate(vm jv, target string, tg, created jv, form *mvForm, connected bool) []ui.Widget {
	s := t.s
	name, id, label := vm.s("name"), vm.s("id"), vmTargetName(target)
	var k []ui.Widget
	if p := dsPlatform(target); p != nil {
		unit := "GB (binary)"
		if p.ID == "scale" {
			unit = "GB"
		}
		for _, d := range vm.a("disks") {
			size := d.n("capacityBytes")
			gb := size / dsGiB
			if gb <= 0 {
				continue
			}
			dl := d.s("label")
			if dl == "" {
				dl = "Disk"
			}
			system := "0"
			if d.b("bootCandidate") {
				system = "1"
			}
			value := strconv.FormatFloat(float64(int64(gb*10+0.5))/10, 'f', -1, 64)
			k = append(k, mvTop(6, mvRich("", "", dl+": "+dsNum(gb)+" GB as Windows counts it, "+dsNum(size/p.Bytes)+" "+unit+" on "+p.Name+". Made at the exact size, so nothing needs typing.", "#6a7a8e",
				ui.NewLinkButton("Disk size calculator…", func() {
					OpenDiskSize(s.ctx, &DsOpts{Mode: "win", Value: value, System: system, Plat: p.ID})
				}))))
		}
	}
	if created != nil {
		end := "."
		if vmMadeCutOver(created) {
			end = ", cut over."
		}
		k = append(k, mvTop(6, mvDetail("Created on "+vmTargetName(created.s("platform"))+" as "+created.o("vm").s("name")+" ("+created.o("vm").s("id")+")"+end, "good")))
	}
	k = append(k, mvField("New VM name", form.text("name", "", name, nil), nil, nil))
	inv := tg.o("inventory")
	choices := func(key string) []ui.Option {
		var o []ui.Option
		for _, c := range inv.a(key) {
			text := c.s("name")
			if d := c.s("detail"); d != "" {
				text += " (" + d + ")"
			}
			o = append(o, ui.Option{Value: c.s("id"), Text: text})
		}
		return o
	}
	// A value is typed, or picked once the platform's list is read.
	value := map[string]func() string{}
	field := func(key, label, def string, opts []ui.Option) {
		// The storage carries over to the next VM, as on the page.
		form := form
		if key == "storage" {
			form = mvFormOf(t.shared, "target|"+target)
		}
		if len(opts) > 0 {
			k = append(k, mvField(label, form.sel(key, opts), nil, nil))
			value[key] = func() string { return form.pick[key] }
			return
		}
		k = append(k, mvField(label, form.text(key, "", def, nil), nil, nil))
		value[key] = func() string { return form.val(key) }
	}
	switch target {
	case "proxmox":
		field("storage", "Storage for the disks", "local-lvm", choices("storages"))
	case "nutanix":
		field("storage", "Storage container UUID (empty for the default)", "", nil)
	}
	field("bus", "Disk bus", "", []ui.Option{{Value: "virtio", Text: "VirtIO (needs VirtIO drivers in the guest)"}, {Value: "scsi", Text: "SCSI"}, {Value: "sata", Text: "SATA"}, {Value: "ide", Text: "IDE"}})
	field("nicModel", "Network adapter", "", []ui.Option{{Value: "virtio", Text: "VirtIO"}, {Value: "e1000", Text: "Intel E1000"}})
	nets := choices("networks")
	nics := vm.a("nics")
	for i, n := range nics {
		key, on := "net"+strconv.Itoa(i), n.s("network")
		if on == "" {
			on = "no network"
		}
		l, def := n.s("label")+" ("+on+")", ""
		if len(nets) == 0 {
			if target == "scale" {
				l, def = l+": VLAN", "0"
			} else {
				l += ": network"
			}
		}
		field(key, l, def, nets)
		if target == "proxmox" {
			field("vlan"+strconv.Itoa(i), n.s("label")+": VLAN tag (0 for none)", "0", nil)
		}
	}
	k = append(k, mvTopPx(8, form.check("keepMac", "Keep the VMware MAC addresses", false, nil)))
	get := func(key string) string {
		if f := value[key]; f != nil {
			return f()
		}
		return ""
	}
	create := t.button("Create VM…", func() {
		var list []map[string]any
		for i := range nics {
			vlan, _ := strconv.Atoi(get("vlan" + strconv.Itoa(i)))
			list = append(list, map[string]any{"network": get("net" + strconv.Itoa(i)), "vlan": vlan})
		}
		if list == nil {
			list = []map[string]any{}
		}
		as := form.val("name")
		shown := as
		if shown == "" {
			shown = name
		}
		t.ask(migrateDialog{Title: "Create " + shown + " on " + label, Understand: "I understand a new VM is created on " + label, Path: "/api/vmware/target/create", Expected: name, Label: "Type the VMware VM's name to confirm", Button: "Create VM",
			Body:  map[string]any{"vmId": id, "name": as, "storage": get("storage"), "bus": get("bus"), "nicModel": get("nicModel"), "keepMac": form.ticked("keepMac", false), "networks": list},
			Paras: []string{label + " will:"}, List: []string{"create the VM " + shown + " with " + vmPlural(len(vm.a("disks")), "blank disk"), "upload a pairing disc of its own and attach it beside the receiver media " + tg.s("iso"), "start the VM from the receiver media; its receiver pairs with this computer by itself"},
			After: func() { s.markRunning("target-create", "creating", "Creating the VM.") }})
	})
	create.Disabled = create.Disabled || !connected || tg.s("iso") == ""
	return append(k, mvTop(8, mvLeft(create)))
}

func (t *vmMoveTab) targetCopy(title string, vm jv, target, box string, created, receiver, last jv, form *mvForm, waiting bool) ui.Widget {
	s := t.s
	v, name, id, src := s.st, vm.s("name"), vm.s("id"), vm.s("source")
	hv, kvm := !mvVMware(vm), src == "proxmox" || src == "kvm"
	help, where := "", "From this computer: vCenter to the receiver"
	switch {
	case kvm:
		p := "libvirt"
		if src == "proxmox" {
			p = "Proxmox VE"
		}
		help, where = "Each copy takes a "+p+" snapshot of the running VM, reads the frozen disks read only over SSH and removes the snapshot. The cutover shuts the guest down from inside and reads it once more.", "From this computer: the KVM host to the receiver"
	case hv:
		help, where = "Each copy takes a checkpoint on the source Hyper-V host and sends the disks it froze; on Windows Server 2016 and later Hyper-V's change tracking (RCT) makes later copies read only what changed. The disks are read through the host's administrative shares with this computer's Windows account.", "From this computer: the Hyper-V host to the receiver"
	}
	var k []ui.Widget
	if last != nil {
		li := mvCopied(last, true)
		if e := v.s("moveError"); e != "" {
			li = append(li, mvFind("warning", e))
		}
		if len(li) > 0 {
			k = append(k, vmFindings(li...))
		}
	}
	can := v.b("canPrepare")
	if !can && !hv {
		k = append(k, t.signIn("To copy, sign in to vCenter or ESXi."))
	}
	tools, eject := vm.b("toolsRunning"), !hv && len(vm.sa("mediaImages")) > 0
	if !hv {
		k = append(k, mvTopPx(8, form.check("quiesce", "Quiesce the guest for each copy (VMware Tools, VSS in Windows)", tools, nil)))
	}
	if eject {
		k = append(k, mvTopPx(8, form.check("ejectMedia", mvEjectText(vm), true, nil)))
	}
	with := func(b map[string]any) map[string]any {
		if eject {
			b["ejectMedia"] = form.ticked("ejectMedia", true)
		}
		return b
	}
	t.act(func() []vmAct {
		off := s.locked() || !(receiver != nil || waiting) || !(can || hv)
		acts := t.moveActs(vm, last, off, off, func() {
			steps, para := mvSnapshotSteps, "The VM keeps running. vSphere will:"
			if hv {
				steps, para = []string{mvCheckpointStep}, "The VM keeps running. On the source Hyper-V host this will:"
			}
			to := "its new VM, pairing it first"
			if receiver != nil {
				to = "the receiver at " + receiver.o("link").s("address")
			}
			t.askCopy(vm, "/api/vmware/target/move", with(map[string]any{"vmId": id, "action": "copy", "quiesce": !hv && form.ticked("quiesce", tools)}), para, append(append([]string{}, steps...), "send each disk to "+to), "move", nil)
		}, func() {
			alert := "The VMware VM is shut down through VMware Tools and stays off. Users lose access until the new " + box + " is running."
			if hv {
				alert = mvHyperVAlert("new " + box + " is running")
			}
			end := "then restart the new " + box + " from its own disk yourself"
			if created != nil {
				end = "turn off the receiver VM on " + vmTargetName(target) + ", switch it to boot from its first disk and start it"
			}
			t.askCut(vm, "/api/vmware/target/move", with(map[string]any{"vmId": id, "action": "cutover"}), alert, []string{"shut the guest down (never a hard power-off)", "copy the last changes and verify every disk", end}, "Cutting "+name+" over.", "move", nil)
		})
		if last == nil && created != nil {
			acts = append(acts, t.jobsAct(vm)...)
		}
		return append(acts, t.rollbackAct(vm)...)
	})
	k = append(k, t.progress(vm), t.prepareSlot(vm), t.transfers(vm))
	return mvStep(title, help, where, k...)
}
