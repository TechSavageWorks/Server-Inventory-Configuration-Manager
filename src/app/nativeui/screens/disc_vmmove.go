package screens

import (
	"encoding/json"
	"math"
	"regexp"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// vmMoveTab is the Move tab of a VM's page when Virtualization Platforms is
// opened as Move VMs (the page's renderVmPrepare, renderVmMove,
// renderVmMoveRemote and renderVmMoveTarget): Prepare on VMware, the move to
// this Hyper-V host, to another one from this computer
// (disc_vmmove_remote.go) or to HyperCore, Nutanix AHV, Proxmox VE or a
// physical server (disc_vmmove_target.go), and the live progress
// (disc_vmmove_live.go). The page keeps its typed values in form objects and
// draws again when the state's serials change; here the inputs themselves
// are kept, so a redraw keeps the focus, the caret and what was typed.
type vmMoveTab struct {
	s *VmPlatforms
	// vms are the values of one VM's forms (own), shared those the page keeps
	// for every VM (the host signed in to, the after-cutover choices).
	vms, shared map[string]*mvForm
	bulk        map[string]bool

	lives []*mvLive
	acts  []func() []vmAct
	sig   string

	hvStatus, tgStatus, fxStatus *mvStatus
	sign                         *installSignIn
	ga                           *GuestAutoPanel
	gaKey                        string
	noteSeen                     string
}

// mvForm holds inputs by name: text fields with their text, ticks and picks.
type mvForm struct {
	fields map[string]*ui.TextField
	on     map[string]bool
	pick   map[string]string
	recv   *RecvFields
	find   *ReceiverFinder
}

func newVMMoveTab(s *VmPlatforms) *vmMoveTab {
	return &vmMoveTab{s: s, vms: map[string]*mvForm{}, shared: map[string]*mvForm{}, bulk: map[string]bool{"snapshots": true},
		hvStatus: newMvStatus(), tgStatus: newMvStatus(), fxStatus: newMvStatus()}
}

func mvFormOf(m map[string]*mvForm, key string) *mvForm {
	f := m[key]
	if f == nil {
		f = &mvForm{fields: map[string]*ui.TextField{}, on: map[string]bool{}, pick: map[string]string{}}
		m[key] = f
	}
	return f
}

// own is a VM's own form of that kind (rule 369): what is typed on its Move
// tab stays with it. By server too, because two vCenters can use one id.
func (t *vmMoveTab) own(kind, id string) *mvForm {
	server := ""
	if inv := t.s.m.inv; inv != nil {
		server = strings.ToLower(inv.s("server"))
	}
	return mvFormOf(t.vms, kind+"|"+server+"|"+id)
}

// text is the input called key; value fills it while it is empty.
func (f *mvForm) text(key, placeholder, value string, change func()) *ui.TextField {
	t := f.fields[key]
	if t == nil {
		t = ui.NewTextField(placeholder, nil)
		mvInput(t)
		f.fields[key] = t
	}
	t.Placeholder = placeholder
	if t.Value == "" && value != "" {
		t.SetValue(value)
	}
	t.OnChange = func(string) {
		if change != nil {
			change()
		}
	}
	return t
}

func (f *mvForm) secret(key, placeholder string) *ui.TextField {
	t := f.text(key, placeholder, "", nil)
	t.Password = true
	return t
}

func mvInput(t *ui.TextField) {
	t.Height, t.FontSize, t.FzMin, t.Pad = 28, 12, 10.5, 4
}

// val is a field's trimmed text; raw keeps a password as typed.
func (f *mvForm) val(key string) string { return strings.TrimSpace(f.raw(key)) }
func (f *mvForm) raw(key string) string {
	if t := f.fields[key]; t != nil {
		return t.Value
	}
	return ""
}

func (f *mvForm) clear(keys ...string) {
	for _, k := range keys {
		if t := f.fields[k]; t != nil {
			t.SetValue("")
		}
	}
}

// ticked is a tick as chosen, or its default until it is touched.
func (f *mvForm) ticked(key string, def bool) bool {
	if on, ok := f.on[key]; ok {
		return on
	}
	return def
}

func (f *mvForm) check(key, label string, def bool, change func()) *ui.Checkbox {
	return mvCheck(label, f.ticked(key, def), func(on bool) {
		f.on[key] = on
		if change != nil {
			change()
		}
	})
}

// sel is a select called key; the first choice stands until one is picked.
func (f *mvForm) sel(key string, opts []ui.Option) *ui.Select {
	v, ok := f.pick[key], false
	for _, o := range opts {
		ok = ok || o.Value == v
	}
	if !ok && len(opts) > 0 {
		v = opts[0].Value
	}
	f.pick[key] = v
	s := ui.NewSelect(opts, v, func(v string) { f.pick[key] = v })
	s.Height, s.FontSize, s.Pad = 28, 12, 4
	return s
}

// mvStatus is a .migrate-inline-status line: the state's message, or what a
// post of this tab answered until the state says something new.
type mvStatus struct {
	*ui.Label
	last string
}

func newMvStatus() *mvStatus {
	l := mvText("", "#52647c", ui.WeightNormal)
	l.ColorFn, l.Tone, l.Hidden = nil, ui.ToneMuted, true
	return &mvStatus{Label: l}
}

func (m *mvStatus) sync(msg string, failed bool) {
	key := msg
	if failed {
		key += "\x00failed"
	}
	if key == m.last {
		return
	}
	m.last = key
	m.say(msg, failed)
}

func (m *mvStatus) say(msg string, bad bool) {
	m.Tone = ui.ToneMuted
	if bad {
		m.Tone = ui.ToneBad
	}
	discSay(m.Label, msg)
}

// mvLive is a part drawn again on every read of the state.
type mvLive struct {
	ui.Box
	fill func() []ui.Widget
	// key, when set, says what the part shows: it is drawn again only
	// when that changes, so a button under the pointer stays the same.
	key  func() string
	last string
}

func (t *vmMoveTab) live(key func() string, fill func() []ui.Widget) *mvLive {
	l := &mvLive{fill: fill, key: key}
	l.Axis = ui.AxisColumn
	l.refill(true)
	t.lives = append(t.lives, l)
	return l
}

func (l *mvLive) refill(force bool) {
	if l.key != nil {
		k := l.key()
		if !force && k == l.last {
			return
		}
		l.last = k
	}
	l.Children = discKids(l.fill()...)
	l.Hidden = len(l.Children) == 0
}

// ---- The tab.

func (t *vmMoveTab) draw(vm jv) []ui.Widget {
	t.lives, t.acts = nil, nil
	t.sig = t.signature(vm)
	r := t.s.m.readiness(vm)
	kids := discKids(t.prepare(vm, r), t.move(vm, r), t.target(vm, r))
	if len(kids) == 0 {
		msg := "Nothing to move for this VM."
		if r.s("status") == "skip" {
			msg = "This system VM is not moved."
		}
		return []ui.Widget{vmHelp(msg)}
	}
	return []ui.Widget{ui.VBox(0, kids...)}
}

// signature is what the tab's fixed parts are drawn from (the page's serial
// checks): the live parts are left out, so progress never redraws the forms.
func (t *vmMoveTab) signature(vm jv) string {
	v := t.s.st
	part := map[string]any{"vm": vm.s("id"), "serial": t.s.loaded, "target": t.s.m.tgt(), "locked": t.s.locked()}
	for _, k := range []string{"move", "moveError", "moveSerial", "target", "hvRemote", "canPrepare", "hyperVHere", "hostStorage", "moveCopyRoot", "prepare", "prepareError", "guestAuto"} {
		part["v."+k] = v[k]
	}
	if t.s.m.plan != nil {
		part["networks"] = t.s.m.plan["networks"]
	}
	b, _ := json.Marshal(part)
	return string(b)
}

// tick follows a new state: the whole tab when its fixed parts changed,
// else the live parts and the Tasks.
func (t *vmMoveTab) tick() {
	v := t.s.inv
	ref := v.current()
	if t.s.m.inv == nil || ref.kind != "vm" || v.curTab != "move" {
		return
	}
	vm := t.s.m.find(ref.id)
	if vm == nil {
		return
	}
	if t.signature(vm) != t.sig {
		v.drawPage()
		return
	}
	for _, l := range t.lives {
		l.refill(false)
	}
	v.tasksAgain()
}

// tasks are the tab's own actions for the Tasks column (.dp-actions).
func (t *vmMoveTab) tasks() []vmAct {
	var out []vmAct
	for _, f := range t.acts {
		out = append(out, f()...)
	}
	return out
}

func (t *vmMoveTab) act(f func() []vmAct) { t.acts = append(t.acts, f) }

// ask is openMigrateDialog for this tab.
func (t *vmMoveTab) ask(o migrateDialog) {
	s := t.s
	o.Field = "confirm"
	o.Failed = func(m string) { discSay(s.errLine, m); s.relayout() }
	after := o.After
	o.After = func() {
		if after != nil {
			after()
		}
		s.relayout()
	}
	openMigrateDialog(s.ctx, s.api, s.onUI, s.relayout, o)
}

// post is vmPost with the error in st.
func (t *vmMoveTab) post(path string, body map[string]any, st *mvStatus, done func(error)) {
	var l *ui.Label
	if st != nil {
		l = st.Label
	}
	t.s.postTo(path, body, l, func(err error, _ jv) {
		if done != nil {
			done(err)
		}
	})
	t.s.relayout()
}

// button is vmTargetButton: a secondary button off while a step runs.
func (t *vmMoveTab) button(text string, fn func()) *ui.Button {
	b := ui.SecondaryButton(text, "", fn)
	b.Disabled = t.s.locked()
	return b
}

// signIn is siNote: a note that needs a sign-in, with the button for it.
func (t *vmMoveTab) signIn(text string) ui.Widget {
	b := ui.SecondaryButton("Sign in…", "", func() { t.s.openSignIn("") })
	return mvTop(4, mvRich("", "", text, "#52647c", b))
}

// openSignIn is siOpen: the Sign in window for server, or the one read here.
func (s *VmPlatforms) openSignIn(server string) {
	if s.SignIn == nil {
		return
	}
	if server == "" {
		server = s.st.s("server")
	}
	kind, last := "vsphere", ""
	for _, c := range s.connList() {
		if c.b("active") {
			last = c.s("server")
		}
	}
	if server == "" {
		server = last
	}
	if server == "" {
		server = s.st.s("lastServer")
	}
	for _, c := range s.connList() {
		if HostKey(c.s("server")) == HostKey(server) && c.s("kind") == "hyperv" {
			kind = "hyperv"
		}
	}
	s.SignIn(server, kind, false, false, nil)
}

var mvWindowsRe = regexp.MustCompile(`(?i)windows`)

func mvWindows(vm jv) bool {
	return mvWindowsRe.MatchString(vm.s("guestOsRunning") + " " + vm.s("guestOs") + " " + vm.s("guestId"))
}

// mvVMware is vmIsVMwareVM.
func mvVMware(vm jv) bool { return vm.s("source") == "" }

// mvEncrypted is vmDisksEncrypted: an older inventory does not say which
// disks are encrypted, so they count as encrypted.
func mvEncrypted(vm jv) bool {
	if !vm.b("encrypted") || vm.s("source") == "hyperv" {
		return false
	}
	if !vm.b("encryptionRead") {
		return true
	}
	for _, d := range vm.a("disks") {
		if d.b("encrypted") {
			return true
		}
	}
	return false
}

// lastMove is v.move when it is this VM's.
func (t *vmMoveTab) lastMove(vm jv) jv {
	if m := t.s.st.o("move"); m != nil && m.s("vm") == vm.s("name") {
		return m
	}
	return nil
}

// ---- Prepare this VM on VMware (renderVmPrepare).

func (t *vmMoveTab) prepare(vm, r jv) ui.Widget {
	s := t.s
	v := s.st
	if r.s("status") == "skip" || vm.b("template") || !mvVMware(vm) {
		return nil
	}
	name := vm.s("name")
	kids := []ui.Widget{mvStrong("Prepare this VM on VMware")}
	if last := v.o("prepare"); last != nil && last.s("vm") == name {
		var li []ui.Widget
		for _, d := range last.sa("done") {
			li = append(li, mvFind("good", d))
		}
		for _, d := range last.sa("skipped") {
			li = append(li, mvFind("", d))
		}
		if e := v.s("prepareError"); e != "" {
			li = append(li, mvFind("warning", e))
		}
		if len(li) > 0 {
			kids = append(kids, vmFindings(li...))
		}
	}
	if !v.b("canPrepare") {
		kids = append(kids, mvHelp("To delete snapshots, remove the virtual TPM or decrypt this VM, sign in to vCenter or ESXi in Discovery (a saved read opened from a folder cannot change anything)."))
		return mvTop(10, mvSection(kids...))
	}
	kids = append(kids, mvHelp("These steps change the VM in vSphere. Its current settings are saved first, and each step asks you to confirm first."))
	locked := mvEncrypted(vm)
	if vm.b("encrypted") && !locked {
		kids = append(kids, mvHelp("Only this VM's own files are encrypted (for its virtual TPM); its disks are plain and copy as they are, so it does not need decrypting. Save the BitLocker keys and suspend BitLocker before the cutover instead (Prepare and fix up)."))
	}
	// A newly read inventory starts the ticks at what the VM needs now.
	form := t.own("prepare", vm.s("id")+"|"+itoa(int(s.loaded)))
	steps := []struct {
		key, label string
		on         bool
	}{
		{"snapshots", "Delete all snapshots and consolidate the disks (also merges disks that need consolidation)", len(vm.a("snapshots")) > 0 || vm.b("consolidationNeeded")},
		{"shutdown", "Shut down the guest through VMware Tools", vm.s("powerState") == "poweredOn" && locked},
		{"removeTpm", "Remove the virtual TPM", vm.b("vtpm") && locked},
		{"decrypt", "Decrypt the VM and its disks", locked},
	}
	for _, st := range steps {
		kids = append(kids, mvTopPx(8, form.check(st.key, st.label, st.on, nil)))
	}
	t.act(func() []vmAct {
		return []vmAct{{label: "Prepare VM…", group: "Prepare", order: 35, disabled: s.locked(), fn: func() {
			chosen := map[string]any{}
			var names []string
			for _, st := range steps {
				on := form.ticked(st.key, st.on)
				chosen[st.key] = on
				if on {
					names = append(names, st.label)
				}
			}
			if len(names) == 0 {
				s.message.Tone = ui.ToneBad
				discSay(s.message, "Choose at least one step.")
				s.relayout()
				return
			}
			paras, alert := []string{"vSphere will run these steps on " + name + " in this order:"}, ""
			if chosen["removeTpm"] == true && mvWindows(vm) {
				alert = "Before removing the virtual TPM, save the BitLocker recovery keys and suspend BitLocker inside Windows (Prepare and fix up: Save keys and suspend). Otherwise Windows asks for the recovery key at the next start."
			}
			if chosen["decrypt"] == true {
				paras = append(paras, "Decrypting rewrites every encrypted disk and needs the key provider online.")
			}
			t.ask(migrateDialog{Title: "Prepare " + name, Understand: "I understand " + name + " is changed in vSphere now", Path: "/api/vmware/prepare", Body: map[string]any{"vmId": vm.s("id"), "steps": chosen},
				Expected: name, Label: "Type the VM's name to confirm", Button: "Prepare VM", Alert: alert, Paras: paras, List: names,
				After: func() { s.markRunning("prepare", "preparing", "Preparing "+name+".") }})
		}}}
	})
	kids = append(kids, t.prepareSlot(vm))
	return mvTop(10, mvSection(kids...))
}

// ---- Move this VM to Hyper-V (renderVmMove).

const mvCheckpointStep = `take a checkpoint named "Server Inventory and Migration Manager copy" (a recovery checkpoint on Windows Server 2016 and later). When the copy succeeds it is kept as a change tracking reference point, so the next copy reads only the blocks written since; otherwise, and on older hosts, it is removed, even if the copy fails or is stopped. Hyper-V merges it back either way, and the last reference point is removed after the cutover`

var mvSnapshotSteps = []string{"turn on changed block tracking for this VM, if it is off", `take a snapshot named "Server Inventory and Migration Manager replication" and remove it when the copy ends`}

func mvHyperVAlert(until string) string {
	return "The source VM is shut down through the Hyper-V shutdown integration service (never a forced power-off) and stays off. Users lose access until the " + until + "."
}

var mvCopyModes = map[string]string{"seed": "first copy of the used areas", "changed": "changed blocks only", "full": "full pass", "delta": "changed chunks only", "resumed": "resumed where it stopped"}

// copied are a round's disks as good findings.
func mvCopied(last jv, to bool) []ui.Widget {
	var li []ui.Widget
	for _, d := range last.o("round").a("disks") {
		mode := mvCopyModes[d.s("mode")]
		if mode == "" {
			mode = d.s("mode")
		}
		s := d.s("label") + ": " + mode
		if to {
			s += " to " + d.s("target")
		}
		s += ", " + formatBytesShort(d.n("bytesWritten")) + " written"
		if d.b("verified") {
			s += ", verified"
		}
		li = append(li, mvFind("good", s+"."))
	}
	return li
}

func mvClusterFailed(cr string) string {
	return strings.TrimSpace(strings.TrimPrefix(cr, "CLUSTER-ROLE-FAILED"))
}

// movedList is what the last move did (vmMoveLastList).
func (t *vmMoveTab) movedList(vm, last jv) []ui.Widget {
	if last == nil {
		return nil
	}
	li := mvCopied(last, false)
	if last.s("hyperVId") != "" {
		gen := ""
		if g := last.o("hyperV").i("generation"); g > 0 {
			gen = " (generation " + itoa(g) + ")"
		}
		li = append(li, mvFind("good", "Created on Hyper-V as "+vm.s("name")+gen+"."))
	}
	if cr := last.o("hyperV").s("clusterResult"); strings.HasPrefix(cr, "CLUSTER-ROLE-ADDED") {
		li = append(li, mvFind("good", "Made highly available in the failover cluster."))
	} else if cr != "" {
		li = append(li, mvFind("warning", "Created, but not made highly available: "+mvClusterFailed(cr)+" Add it in Failover Cluster Manager (Roles, Configure Role, Virtual Machine)."))
	}
	if e := t.s.st.s("moveError"); e != "" {
		li = append(li, mvFind("warning", e))
	}
	return li
}

// mvCutOver is acMoveCut: Move VMs cut this VM over itself.
func mvCutOver(last jv) bool { return last != nil && last.b("cutover") && last.s("hyperVId") != "" }

// remoteHost is vmHvrWhere() === 'remote'.
func (t *vmMoveTab) remoteHost() bool {
	if w := mvFormOf(t.shared, "hv").pick["where"]; w != "" {
		return w == "remote"
	}
	here, known := t.s.st["hyperVHere"].(bool)
	return t.s.st.o("hvRemote").b("connected") || known && !here
}

func (t *vmMoveTab) move(vm, r jv) ui.Widget {
	s := t.s
	v := s.st
	if r.s("status") == "skip" || vm.b("template") || s.m.tgt() != "hyperv" {
		return nil
	}
	name, id := vm.s("name"), vm.s("id")
	hv, last := !mvVMware(vm), t.lastMove(vm)
	var tip, done ui.Widget
	if last == nil {
		var go2 ui.Widget
		if s.MigrateVMs != nil {
			go2 = ui.SecondaryButton("Move it with New migration", "", func() { s.MigrateVMs([]string{id}) })
		}
		tip = mvTop(4, mvRich("Usually:", "#52647c", "move it with New migration. It makes a migration plan of this one VM that keeps the copy in sync on a schedule, lets you test it isolated and cuts over when you choose, here or on another Hyper-V host. Use the steps below only to copy and cut over by hand, one step at a time.", "#52647c", go2))
	}
	list := t.movedList(vm, last)
	if len(list) > 0 && !mvCutOver(last) {
		done = vmFindings(list...)
	}
	title := mvStrong("Move this VM to Hyper-V")
	var pick ui.Widget
	if !hv {
		remote := t.remoteHost()
		choose := func(where, text string, on bool) ui.Widget {
			p := newMvPick(text, func() {
				mvFormOf(t.shared, "hv").pick["where"] = where
				s.inv.drawPage()
				s.relayout()
			})
			p.on = on
			return p
		}
		pick = mvPicks(choose("here", "This computer is the Hyper-V host", !remote), choose("remote", "Another Hyper-V host or cluster, from this computer", remote))
		if remote {
			kids := []ui.Widget{title, pick,
				mvTop(8, mvRunsOn("Runs on this computer, your admin computer.", "It connects to vCenter or ESXi and to the Hyper-V host over PowerShell remoting (WinRM, the channel Windows Admin Center uses). Nothing is installed on the Hyper-V host or in the VMware VM, and the disk data passes through this computer.", false)),
				tip, done}
			return mvTop(10, mvSection(append(kids, t.remote(vm, last, list)...)...))
		}
	}
	here, known := v["hyperVHere"].(bool)
	notHost := known && !here
	var where ui.Widget
	if notHost {
		where = mvRunsOn("This computer is not a Hyper-V host.", "Run the application on the Hyper-V host that will run the VM and read vCenter or the Hyper-V host there in Discovery: the disks are written and the VM is created on the computer running the move.", true)
	} else {
		lead, text := "Runs on the Hyper-V host.", "The disks are written and the VM is created here. Nothing is installed in the VMware VM."
		if here {
			lead = "Runs on the Hyper-V host (this computer)."
		}
		if hv {
			text = "The disks are read from the source host through its administrative shares with this computer's Windows account, written here, and the VM is created here. Nothing is installed in the source VM."
		}
		where = mvRunsOn(lead, text, false)
	}
	kids := []ui.Widget{title, where, pick, tip, done}
	if !v.b("canPrepare") && !hv {
		return mvTop(10, mvSection(append(kids, t.signIn("To copy this VM's disks, run this on the Hyper-V host and sign in to vCenter or ESXi."))...))
	}
	if hv {
		kids = append(kids, mvHelp("Copy while the VM keeps running, as often as you like: each copy takes a checkpoint on the source host and copies the disks it froze. On Windows Server 2016 and later Hyper-V's own change tracking (RCT) then makes each copy after the first read only the blocks written since the last one; older hosts read all used data and write only what changed. Cut over when ready: the guest is shut down through its shutdown integration service, the last changes are copied and verified and the new VM is created on the copied disks. The source VM is left off, so going back is starting it again."))
	} else {
		kids = append(kids, mvHelp("Copy while the VM keeps running, as often as you like; each copy after the first sends only what changed. Cut over when ready: the guest is shut down, the last changes are copied and the Hyper-V VM is created on the copied disks. The VMware VM is left powered off, so going back is starting it again."))
	}
	store := v.o("hostStorage")
	form := t.own("local", id)
	csv := ""
	if store.b("clustered") {
		csv = ", a Cluster Shared Volume for a highly available VM"
	}
	kids = append(kids, t.subhead("Where the VM's files go"),
		mvHelp("The copied disks become the new VM's disks: it runs from this folder after the cutover, so choose the storage the VM should live on"+csv+"."))
	root := v.s("moveCopyRoot")
	if root == "" {
		root = "VMware-Copies"
	}
	def := "Hyper-V host's default"
	if p := store.s("vmPath"); p != "" {
		def += " (" + p + ")"
	}
	sp := &mvSpace{vm: vm, vols: store.a("volumes"), free: " is free on "}
	folder := form.text("folder", root+`\`+name, "", func() { sp.sync(); s.inv.tasksAgain(); s.relayout() })
	vmFolder := form.text("vmFolder", def, "", nil)
	sp.folder = folder
	var cluster *ui.Checkbox
	var picks []ui.Widget
	for _, vol := range sp.vols {
		vol := vol
		lead := "Host default "
		if vol.b("csv") {
			lead = "Cluster Shared Volume "
		}
		picks = append(picks, mvStorage(lead+vol.s("path")+": "+formatBytesShort(vol.n("freeBytes"))+" free", sp.tight(vol), func() {
			folder.SetValue(vol.s("path") + `\` + name)
			vmFolder.SetValue("")
			if vol.b("csv") {
				vmFolder.SetValue(vol.s("path"))
				if cluster != nil {
					cluster.Checked, form.on["cluster"] = true, true
				}
			}
			sp.sync()
			s.inv.tasksAgain()
			s.relayout()
		}))
	}
	if len(picks) > 0 {
		kids = append(kids, mvVolumes(picks...))
	}
	n1, n2 := t.browseNote(), t.browseNote()
	sp.line = mvDetail("", "")
	sp.sync()
	kids = append(kids,
		mvField("Copied disks", folder, PathBrowse(s.api, s.Post, folder, n1, PathPick{Title: "Choose the folder on this Hyper-V host for " + name + "'s copied disks. The VM runs from them after the cutover."}), n1),
		mvField("Hyper-V VM folder", vmFolder, PathBrowse(s.api, s.Post, vmFolder, n2, PathPick{Title: "Choose the folder on this Hyper-V host for " + name + "'s configuration files."}), n2),
		mvTop(6, sp.line))
	tools := vm.b("toolsRunning")
	if hv {
		kids = append(kids, mvTopPx(8, form.check("keepMac", "Keep the source VM's MAC addresses", true, nil)))
	} else {
		kids = append(kids, mvTopPx(8, form.check("quiesce", "Quiesce the guest for each copy (VMware Tools, VSS in Windows)", tools, nil)),
			mvTopPx(8, form.check("keepMac", "Keep the VMware MAC addresses", true, nil)))
	}
	eject := !hv && len(vm.sa("mediaImages")) > 0
	if eject {
		kids = append(kids, mvTopPx(8, form.check("ejectMedia", mvEjectText(vm), true, nil)))
	}
	if store.b("clustered") {
		cluster = form.check("cluster", "Make it highly available in the failover cluster at the cutover (the copied disks folder and the VM configuration folder must both be on a Cluster Shared Volume)", false, nil)
		kids = append(kids, mvTopPx(8, cluster))
	}
	var unmapped, auto, off []string
	for _, n := range vm.a("nics") {
		label := mvNicName(n)
		if s.m.nicOff(n) {
			off = append(off, firstNonEmpty(n.s("label"), n.s("network")))
			continue
		}
		if sw, how := s.m.switchFor(nicNetwork(n.s("network"), n.b("notConnecting")), store.sa("switches")); sw == "" {
			unmapped = append(unmapped, label)
		} else if how {
			auto = append(auto, label+" to "+sw)
		}
	}
	kids = append(kids, mvNetworks(auto))
	if len(off) > 0 {
		stay := " stay"
		if len(off) == 1 {
			stay = " stays"
		}
		kids = append(kids, mvTop(6, mvDetail(strings.Join(off, ", ")+stay+" disconnected: not connected on the old host, or set to Not connected in the plan's network map.", "")))
	}
	if len(unmapped) > 0 {
		kids = append(kids, mvTop(6, mvDetail("No Hyper-V switch is named for "+strings.Join(unmapped, ", ")+" in the plan's network map; those adapters are added disconnected.", "warning")))
	}
	after := t.after(vm, mvFormOf(t.shared, "after"))
	kids = append(kids, after.kids...)

	body := func(action string) map[string]any {
		b := map[string]any{"vmId": id, "action": action, "copyFolder": form.val("folder"), "vmFolder": form.val("vmFolder"), "quiesce": !hv && form.ticked("quiesce", tools),
			"keepMac": form.ticked("keepMac", true), "cluster": cluster != nil && form.ticked("cluster", false)}
		after.into(b)
		if eject {
			b["ejectMedia"] = form.ticked("ejectMedia", true)
		}
		return b
	}
	to := func() string {
		if f := form.val("folder"); f != "" {
			return f
		}
		return folder.Placeholder
	}
	t.act(func() []vmAct {
		off := s.locked() || notHost
		return t.moveActs(vm, last, off || sp.short, off, func() {
			steps, para := mvSnapshotSteps, "The VM keeps running. vSphere will:"
			if hv {
				steps, para = []string{mvCheckpointStep}, "The VM keeps running. On the source Hyper-V host this will:"
			}
			t.askCopy(vm, "/api/vmware/move", body("copy"), para, append(append([]string{}, steps...), "copy each disk to a VHDX file in "+to()), "move", nil)
		}, func() {
			alert := "The VMware VM is shut down through VMware Tools and stays off. Users lose access until the Hyper-V VM is started."
			if hv {
				alert = mvHyperVAlert("Hyper-V VM is started")
			}
			create := "create the Hyper-V VM " + name + " on the copied disks"
			if cluster != nil && cluster.Checked {
				create += ", make it highly available in the cluster"
			}
			t.askCut(vm, "/api/vmware/move", body("cutover"), alert, append([]string{"shut the guest down (never a hard power-off)", "copy the last changes and verify every disk", create + after.startText()}, after.steps()...), "Cutting "+name+" over to Hyper-V.", "move", nil)
		})
	})
	kids = append(kids, t.progress(vm), t.prepareSlot(vm), t.afterMove(vm, last), t.transfers(vm))
	return mvTop(10, mvSection(kids...))
}

func (t *vmMoveTab) subhead(s string) ui.Widget {
	l := mvText(s, "#1b2942", ui.WeightBold)
	l.Size = 12.5
	return mvTop(10, l)
}

func (t *vmMoveTab) browseNote() *ui.Label {
	n := mvText("", "#8c2626", ui.WeightNormal)
	n.Hidden = true
	return n
}

func mvNicName(n jv) string {
	if s := n.s("network"); s != "" {
		return s
	}
	return n.s("label")
}

func mvEjectText(vm jv) string {
	return "Eject CD/DVD and floppy images before copying: the drives are set to a client device, not connected (the ISO path is recorded first), so a missing ISO cannot stop the copy (" + strings.Join(vm.sa("mediaImages"), ", ") + ")"
}

func mvNetworks(auto []string) ui.Widget {
	if len(auto) == 0 {
		return nil
	}
	return mvTop(6, mvDetail("Networks: "+strings.Join(auto, ", ")+" (the same name, or the host's only switch; name another in the plan's network map to change it). VLANs come from the VMware port groups.", ""))
}

// nicOff is vmNicOff for an adapter of the inventory.
func (m *vmModel) nicOff(n jv) bool {
	var nets []NetMap
	if m.plan != nil {
		for _, x := range m.plan.a("networks") {
			nets = append(nets, NetMap{Source: x.s("source"), TargetName: x.s("targetName"), NotConnected: x.b("notConnected")})
		}
	}
	return nicOff(n.s("network"), n.b("notConnecting"), nets)
}

// netMapName keeps the new name typed for a network. Without one, the
// adapters that are off stay off.
func netMapName(n jv, name string) {
	n["targetName"] = name
	setNotConnected(n, n.s("source") == vmUnconnectedNet && strings.TrimSpace(name) == "")
}

// setNotConnected keeps the choice in a network map entry, which holds the
// field only when it is on.
func setNotConnected(n map[string]any, on bool) {
	if delete(n, "notConnected"); on {
		n["notConnected"] = true
	}
}

// netMapHint says Not connected in the empty field of such a network.
func netMapHint(n jv, f *ui.TextField) {
	if n.b("notConnected") {
		f.Placeholder = "Not connected"
	}
}

// switchFor is vmSwitchFor: the plan's network map first, then a switch of
// the same name, then the host's only one (auto).
func (m *vmModel) switchFor(network string, host []string) (name string, auto bool) {
	if m.plan != nil {
		for _, n := range m.plan.a("networks") {
			if n.s("source") == network {
				if to := strings.TrimSpace(n.s("targetName")); to != "" {
					return to, false
				}
				if n.b("notConnected") {
					return "", false
				}
				break
			}
		}
	}
	for _, h := range host {
		if strings.EqualFold(h, network) {
			return h, true
		}
	}
	if len(host) == 1 {
		return host[0], true
	}
	return "", false
}

// mvSpace is the space line under the folders: what the VM holds, and what
// is free where the disks go.
type mvSpace struct {
	vm     jv
	vols   []jv
	folder *ui.TextField
	line   *ui.Label
	free   string
	// tail follows the volume when the figures are from an earlier read.
	tail  string
	short bool
}

func (p *mvSpace) need() float64 { return math.Round(p.vm.n("usedBytes") * 1.05) }
func (p *mvSpace) tight(vol jv) bool {
	return p.need() > 0 && vol.n("freeBytes") < p.need()
}

func (p *mvSpace) sync() {
	path := strings.ToLower(strings.TrimSpace(p.folder.Value))
	if path == "" {
		path = strings.ToLower(p.folder.Placeholder)
	}
	var best jv
	size := -1
	for _, vol := range p.vols {
		root := strings.ToLower(strings.TrimRight(vol.s("path"), `\`))
		if (path == root || strings.HasPrefix(path, root+`\`)) && len(root) > size {
			best, size = vol, len(root)
		}
	}
	p.short = best != nil && p.tight(best)
	s := ""
	if u := p.vm.n("usedBytes"); u > 0 {
		s = p.vm.s("name") + " holds about " + formatBytesShort(u) + " of data. "
	}
	if best != nil {
		s += formatBytesShort(best.n("freeBytes")) + p.free + best.s("path") + p.tail + "."
		if p.short {
			s += " Not enough: choose a larger volume before copying."
		}
	} else {
		s += "Free space is checked when the copy starts."
	}
	tone := ""
	if p.short {
		tone = "warning"
	}
	p.line.Text = s
	mvDetailTone(p.line, tone)
}

// ---- Copy and Cut over, the same for every way.

// moveActs are Copy disks… and Cut over… with Open in Jobs.
func (t *vmMoveTab) moveActs(vm, last jv, noCopy, noCut bool, copyFn, cutFn func()) []vmAct {
	label := "Copy disks…"
	if last != nil && !last.b("cutover") {
		label = "Copy changes…"
	}
	out := []vmAct{{label: label, group: "Move", order: 20, disabled: noCopy, fn: copyFn}, {label: "Cut over…", group: "Move", order: 10, primary: true, disabled: noCut, fn: cutFn}}
	if last != nil {
		out = append(out, t.jobsAct(vm)...)
	}
	return out
}

// jobsAct is vmMovePlansButton.
func (t *vmMoveTab) jobsAct(vm jv) []vmAct {
	s := t.s
	if s.OpenJobs == nil {
		return nil
	}
	return []vmAct{{label: "Open in Jobs", group: "More", order: 70, fn: func() {
		id := vm.s("id")
		for _, p := range s.m.plans.a("plans") {
			for _, x := range p.a("vms") {
				if x.s("id") == id {
					s.OpenJobs(p.s("id"), p.s("name"), "plan:"+p.s("id")+"|"+id)
					return
				}
			}
		}
		s.OpenJobs("", "", "move:"+id)
	}}}
}

func (t *vmMoveTab) askCopy(vm jv, path string, body map[string]any, para string, list []string, action string, sent func()) {
	name := vm.s("name")
	t.ask(migrateDialog{Title: "Copy " + name, Path: path, Understand: "I understand " + name + " gets a temporary snapshot in vSphere while it copies", Body: body, Expected: name, Label: "Type the VM's name to confirm", Button: "Copy disks",
		Paras: []string{para}, List: list, After: func() {
			if sent != nil {
				sent()
			}
			t.s.markRunning(action, "moving", "Copying "+name+"'s disks.")
		}})
}

func (t *vmMoveTab) askCut(vm jv, path string, body map[string]any, alert string, list []string, message, action string, sent func()) {
	name := vm.s("name")
	t.ask(migrateDialog{Title: "Cut over " + name, Path: path, Understand: "I understand " + name + " is shut down and moved now", Body: body, Expected: name, Label: "Type the VM's name to confirm", Button: "Shut down and cut over",
		Alert: alert, Paras: []string{"In this order:"}, List: list, After: func() {
			if sent != nil {
				sent()
			}
			t.s.markRunning(action, "moving", message)
		}})
}

// ---- After the cutover (vmAfterCutover).

type mvAfter struct {
	t    *vmMoveTab
	vm   jv
	form *mvForm
	hv   bool
	why  string
	kids []ui.Widget
	note *ui.Label
}

const (
	mvNoTouch    = "Nothing is installed in the old or the new VM: the settings were recorded from vCenter, and the fix-up runs through PowerShell Direct from the Hyper-V host."
	mvSerialMax  = 32
	mvMigratedAs = "MIGRATED - DO NOT POWER ON - "
)

var (
	mvUUID      = regexp.MustCompile(`^\{?[0-9a-fA-F]{8}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{4}-?[0-9a-fA-F]{12}\}?$`)
	mvUUIDEmpty = regexp.MustCompile(`^[0{}-]+$`)
	mvSerial    = regexp.MustCompile(`^[\x20-\x7E]{1,64}$`)
)

// mvIdentityWhy is vmIdentityWhy: why the old VM's identity cannot carry
// over whole, or nothing. Keep in step with vmidentity.go.
func mvIdentityWhy(vm jv) string {
	serial, uuid := strings.TrimSpace(vm.s("biosSerial")), strings.TrimSpace(vm.s("biosUuid"))
	switch {
	case uuid == "" && serial == "":
		return "" // not read yet (an older inventory): the cutover says so
	case !mvUUID.MatchString(uuid) || mvUUIDEmpty.MatchString(uuid):
		return "the old VM's BIOS UUID is not one Hyper-V can take"
	case serial != "" && !mvSerial.MatchString(serial):
		return "the old VM's BIOS serial number has characters Hyper-V does not take"
	case len(serial) > mvSerialMax:
		lead := "The old VM's BIOS serial number"
		if vm.s("source") != "hyperv" && strings.HasPrefix(serial, "VMware-") {
			lead = "VMware's serial number for " + vm.s("name")
		}
		return lead + " has " + itoa(len(serial)) + " characters and Hyper-V takes at most " + itoa(mvSerialMax) + ", so its identity cannot carry over in full"
	}
	return ""
}

// mvMigratedName is vmMigratedName (movebatch_mark.go).
func mvMigratedName(name string) string {
	if strings.HasPrefix(name, mvMigratedAs) {
		return name
	}
	r := []rune(mvMigratedAs + name)
	if len(r) > 80 {
		r = r[:80]
	}
	return string(r)
}

func (t *vmMoveTab) after(vm jv, form *mvForm) *mvAfter {
	a := &mvAfter{t: t, vm: vm, form: form, hv: !mvVMware(vm), why: mvIdentityWhy(vm)}
	add := func(key, text string) {
		cb := form.check(key, text, key != "identity", func() { a.sync(); t.s.relayout() })
		if key == "identity" && a.why != "" {
			cb.Checked, cb.Disabled = false, true
			cb.Tooltip = strings.ToUpper(a.why[:1]) + a.why[1:] + ". The new VM gets its own BIOS UUID and serial number."
			a.kids = append(a.kids, mvTopPx(8, newMvCheckNote(cb, "Not offered: "+a.why+".")))
			return
		}
		a.kids = append(a.kids, mvTopPx(8, cb))
	}
	a.kids = append(a.kids, t.subhead("After the cutover"))
	add("start", "Start the new Hyper-V VM")
	add("identity", "Give the new VM the old VM's BIOS UUID and serial number, so RMM, monitoring and remote access agents (ScreenConnect and the like) may see the same machine instead of a new one. Off by default: Hyper-V's own values always start safely, and an RMM that still lists the VM twice just needs the old record removed (test VMs always get new ones)")
	add("timeSync", "For a domain controller, turn off Hyper-V's time synchronization on the new VM, so it keeps its time from the domain and not from the host (other VMs keep it on)")
	if a.hv {
		add("fixUp", "Fix the new VM up automatically once Windows starts: put back the static IP settings, gateway and DNS the Hyper-V host recorded from the running VM, remove the old hidden adapters, bring data disks online and check activation")
	} else {
		add("disconnect", "Set the old VMware VM's network adapters to not connect (recorded first), so its address is never used twice")
		add("markSource", `Rename the old VMware VM "`+mvMigratedName(vm.s("name"))+`" and add a note saying where it moved (Roll back renames it back)`)
		add("fixUp", "Fix the new VM up automatically once Windows starts: put back the static IP settings, gateway and DNS recorded from vCenter, remove VMware Tools and the hidden VMware adapters, bring data disks online and activate Windows")
	}
	a.note = mvDetail("", "")
	t.guestPanel()
	a.kids = append(a.kids, mvTop(6, a.note), mvTop(6, t.ga))
	a.sync()
	return a
}

func (a *mvAfter) on(key string) bool {
	switch key {
	case "identity":
		return a.why == "" && a.form.ticked(key, false)
	case "disconnect", "markSource":
		return !a.hv && a.form.ticked(key, true)
	}
	return a.form.ticked(key, true)
}

func (a *mvAfter) sync() {
	text, warn := "", false
	fix := a.on("fixUp")
	switch {
	case fix && !a.on("start"):
		text, warn = "The fix-up needs the new VM started: tick Start, or fix it up later in Prepare and fix up.", true
	case fix && !a.t.ga.Held().HasPassword:
		text, warn = "Enter the guest account above, or the cutover leaves the fix-up to Prepare and fix up.", true
	case fix:
		text = mvNoTouch
	}
	tone := ""
	if warn {
		tone = "warning"
	}
	discSay(a.note, text)
	mvDetailTone(a.note, tone)
	a.t.ga.Hidden = !fix
	a.t.ga.Changed = func() {
		b, _ := json.Marshal(a.t.ga.Held())
		if a.t.s.st != nil {
			a.t.s.st["guestAuto"] = map[string]any(jvParse(b))
		}
		if vm := a.vm; vm != nil {
			a.t.sig = a.t.signature(vm)
		}
		a.sync()
		a.t.s.relayout()
	}
}

// guestPanel keeps one guest account panel, made again when the account the
// server holds changes.
func (t *vmMoveTab) guestPanel() {
	var ga GuestAutoState
	b, _ := json.Marshal(map[string]any(t.s.st.o("guestAuto")))
	_ = readJSON(b, &ga)
	key := string(b)
	if t.ga != nil && (key == t.gaKey || t.ga.Held() == ga) {
		t.gaKey = key
		return
	}
	t.gaKey = key
	t.ga = NewGuestAutoPanel(t.s.api, t.s.onUI, ga, t.s.account).Stack()
}

// into adds the choices to a move's body.
func (a *mvAfter) into(b map[string]any) {
	b["start"], b["newIdentity"], b["keepIdentity"] = a.on("start"), !a.on("identity"), a.on("identity")
	b["disconnectSource"], b["keepSourceName"], b["fixUp"] = a.on("disconnect"), !a.on("markSource"), a.on("fixUp")
	if !a.on("timeSync") {
		b["keepTimeSync"] = true
	}
}

func (a *mvAfter) startText() string {
	if a.on("start") {
		return " and start it"
	}
	return " (left off)"
}

func (a *mvAfter) steps() []string {
	var l []string
	if a.on("identity") {
		l = append(l, "give the new VM the old VM's BIOS UUID and serial number")
	}
	if a.on("disconnect") {
		l = append(l, "set the old VM's network adapters to not connect")
	}
	if a.on("markSource") {
		l = append(l, "rename the old VM "+mvMigratedName(a.vm.s("name"))+" and add a note")
	}
	if a.on("fixUp") && a.on("start") {
		what := "VMware Tools, "
		if a.hv {
			what = ""
		}
		l = append(l, "once Windows starts, put the IP settings back and fix it up ("+what+"hidden adapters, disks, activation)")
	}
	return l
}
