package screens

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// NwSwitch is a Hyper-V switch of this host (mpState.switches).
type NwSwitch struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// nwNetwork is a network the picked VMs use (nwNetworks).
type nwNetwork struct {
	Name, VLAN string
	Count      int
}

// vmTargetCreatable are the platforms a VMware VM moves to one by one.
var vmTargetCreatable = map[string]bool{"scale": true, "nutanix": true, "proxmox": true}

// platform is nwPlatform.
func (m *NewMigration) platform() bool {
	return m.source == "vms" && m.invType() == "vmware" && vmTargetCreatable[m.target]
}

func (m *NewMigration) remote() bool { return m.target == "hvremote" }

// networks is nwNetworks.
func (m *NewMigration) networks() []nwNetwork {
	count := map[string]int{}
	for _, vm := range m.pickedVMs() {
		for _, n := range vm.NICs {
			if k := nicNetwork(n.Network, n.NotConnecting); k != "" {
				count[k]++
			}
		}
	}
	names := make([]string, 0, len(count))
	for k := range count {
		names = append(names, k)
	}
	sort.Strings(names)
	var out []nwNetwork
	for _, name := range names {
		vlan := ""
		if m.inv != nil {
			for _, x := range m.inv.Inventory.Networks {
				if x.Name == name {
					vlan = x.VLAN
				}
			}
		}
		out = append(out, nwNetwork{Name: name, VLAN: vlan, Count: count[name]})
	}
	return out
}

// mapDefault is nwMapDefault.
func (m *NewMigration) mapDefault(n nwNetwork) nwNet {
	var entry *NetMap
	if m.inv != nil && m.inv.Plan != nil {
		for i := range m.inv.Plan.Networks {
			if m.inv.Plan.Networks[i].Source == n.Name {
				entry = &m.inv.Plan.Networks[i]
			}
		}
	}
	sw := m.switchList()
	var same *NwSwitch
	var ext []NwSwitch
	for i, s := range sw {
		if strings.EqualFold(s.Name, n.Name) {
			same = &sw[i]
		}
		if regexp.MustCompile(`(?i)external`).MatchString(s.Type) {
			ext = append(ext, s)
		}
	}
	planned := ""
	if entry != nil {
		planned = strings.TrimSpace(entry.TargetName)
	}
	known := len(sw) == 0 && !m.switchesRead()
	for _, s := range sw {
		known = known || strings.EqualFold(s.Name, planned)
	}
	out := nwNet{}
	switch {
	case planned != "" && known:
		out.Set, out.Sw = true, planned
	case n.Name == vmUnconnectedNet || (entry != nil && planned == "" && entry.NotConnected):
		// Adapters that are off on the old host stay off, and so does a
		// network set to Not connected.
		out.Set, out.Kept = true, n.Name != vmUnconnectedNet
	case same != nil:
		out.Set, out.Sw = true, same.Name
	case len(ext) == 1:
		out.Set, out.Sw = true, ext[0].Name
	}
	if entry != nil && strings.TrimSpace(entry.TargetVLAN) != "" {
		out.VLAN = entry.TargetVLAN
	} else {
		out.VLAN = oneVLAN(n.VLAN)
	}
	return out
}

// mapOf is nwMap.
func (m *NewMigration) mapOf(n nwNetwork) *nwNet {
	e := m.net[n.Name]
	gone := e != nil && e.Auto && e.Sw != "" && m.switchesRead()
	if gone {
		for _, s := range m.switchList() {
			gone = gone && !strings.EqualFold(s.Name, e.Sw)
		}
	}
	if e != nil && !gone {
		return e
	}
	d := m.mapDefault(n)
	if gone {
		d.VLAN = e.VLAN
		delete(m.net, n.Name)
	}
	if !d.Set || !m.switchesRead() {
		// A default made before the switch list came is made again with it:
		// the plan may name a switch this host does not have.
		return &d
	}
	d.Auto = true
	m.net[n.Name] = &d
	return &d
}

// storage is nwStorage.
func (m *NewMigration) storage() NwStorage {
	if m.remote() {
		h := m.hvr()
		if h == nil {
			return NwStorage{}
		}
		i := h.Info
		vhd := i.VHDPath
		if nwSystemFolder(vhd) {
			vhd = ""
		}
		return NwStorage{VHDPath: vhd, VMPath: i.VMPath, Clustered: i.Cluster != "" && i.ClusterModule, Volumes: i.Volumes}
	}
	return m.st.VMware.HostStorage
}

// fillKey is what fillDefaults fills once for. It holds the number of the
// host's read, so a new read is looked at once it is there, never the old one
// again.
func (m *NewMigration) fillKey() string {
	key := m.source + "|" + m.target + "|" + m.invKey
	if h := m.hvr(); h != nil && m.remote() {
		key += fmt.Sprint("|", strings.ToLower(h.Host), "|", h.Serial)
	}
	return key
}

// fillPlace is fillKey without the read: the same servers (nw.filledPlace).
func (m *NewMigration) fillPlace() string {
	key := m.source + "|" + m.target
	if m.inv != nil && m.inv.Inventory != nil {
		key += "|" + m.invType() + "|" + strings.ToLower(m.inv.Inventory.Server)
	}
	if h := m.hvr(); h != nil && m.remote() {
		key += "|" + strings.ToLower(h.Host)
	}
	return key
}

// nwFill is what fillDefaults chose by itself.
type nwFill struct {
	node, copyRoot, vmFolder string
	cluster                  bool
}

// fillDefaults is nwFillDefaults: the folders, cluster choice and network
// map once per target.
func (m *NewMigration) fillDefaults() {
	hvr := m.hvr()
	if m.remote() && hvr == nil {
		return
	}
	key := m.fillKey()
	if m.filled == key {
		return
	}
	// The VMs' own server read again is the same place too, whatever the time
	// of the read (rule 620).
	place := m.fillPlace()
	reread := m.filled != "" && m.filledPlace == place
	m.filled, m.filledPlace = key, place
	if m.target != "here" && !m.remote() {
		return
	}
	// Read again of the same host fills only what nobody changed (rule 578).
	// A continued setup keeps all it was saved with (rule 620).
	host := ""
	if hvr != nil {
		host = hvr.Host
	}
	draft := m.refill == nwDraftFill(m.target, host, m.remote())
	again, had, now := draft || reread, m.fill, nwFill{m.node, m.copyRoot, m.vmFolder, m.cluster}
	m.refill = ""
	if !again {
		m.net = map[string]*nwNet{}
	}
	if m.remote() {
		m.node = ""
		var up []NwHvNode
		for _, n := range m.nodes() {
			if n.State == "" || n.State == "Up" {
				up = append(up, n)
			}
		}
		for _, n := range up {
			if strings.EqualFold(n.Name, hvr.Info.Computer) {
				m.node = n.Name
			}
		}
		if m.node == "" && len(up) > 0 {
			m.node = up[0].Name
		}
	}
	hs := m.storage()
	var csv *NwVolume
	for i, v := range hs.Volumes {
		if v.CSV && (csv == nil || v.FreeBytes > csv.FreeBytes) {
			csv = &hs.Volumes[i]
		}
	}
	if hs.Clustered && csv != nil {
		m.cluster, m.copyRoot, m.vmFolder = true, csv.Path+`\Migrations`, csv.Path+`\VMs`
	} else {
		m.cluster, m.copyRoot, m.vmFolder = false, hs.VHDPath, ""
		if m.copyRoot == "" && hvr != nil && m.remote() {
			m.copyRoot = nwHostFolder(hs, hvr.Info.SystemDrive)
		}
		if v := m.freeFor(m.copyRoot); v != nil && !v.CSV {
			m.vmFolder = m.cfgBeside(strings.TrimRight(v.Path, `\`))
		}
	}
	m.fill = nwFill{m.node, m.copyRoot, m.vmFolder, m.cluster}
	// The folder worked out above is beside the host's own disk folder. The
	// person may have another drive for the disks, and an empty folder is the
	// host's default, so it is worked out again for the drive shown now.
	mine := again && (draft || now.vmFolder != had.vmFolder) && strings.TrimSpace(now.vmFolder) != ""
	defer func() {
		if m.cluster || mine {
			return
		}
		if v := m.freeFor(m.copyRoot); v != nil && !v.CSV {
			m.vmFolder = m.cfgBeside(strings.TrimRight(v.Path, `\`))
			m.fill.vmFolder = m.vmFolder
		}
	}()
	if !again {
		return
	}
	if draft || now.node != had.node {
		for _, n := range m.nodes() {
			if n.Name == now.node {
				m.node = now.node
			}
		}
	}
	if draft || now.copyRoot != had.copyRoot {
		m.copyRoot = now.copyRoot
	}
	if draft || now.vmFolder != had.vmFolder {
		m.vmFolder = now.vmFolder
	}
	if (draft || now.cluster != had.cluster) && (!now.cluster || hs.Clustered) {
		m.cluster = now.cluster
	}
}

// loadSwitches reads this host's switches once (nwLoadPlans(true)).
func (m *NewMigration) loadSwitches() {
	if m.switchesAsked || !m.st.VMware.HyperVHere {
		return
	}
	m.switchesAsked = true
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var v struct {
			Switches []NwSwitch `json:"switches"`
		}
		err := api.Get(ctx, "/api/plans?switches=1", &v)
		m.post(func() {
			if err == nil {
				m.switches, m.switchesGot = v.Switches, true
				m.render()
				m.relayout()
			}
		})
	}()
}

// renderWhere is renderNwWhere for virtual machines.
func (m *NewMigration) renderWhere() {
	v := m.st.VMware
	if m.source == "vms" {
		m.heading("Where are the VMs going?")
	} else if m.source == "servers" {
		m.heading("Where are the servers going?")
	} else {
		m.heading("Where is it going?")
	}
	ids := NwTargetsFor(m.source)
	var cs []*ui.Choice
	sel := -1
	comp := m.st.ComputerName
	if comp == "" {
		comp = "this computer"
	}
	for i, id := range ids {
		t := NwTargetInfo[id]
		c := &ui.Choice{Title: t[0], Desc: t[1]}
		if id == "here" && m.source == "servers" {
			if m.as != nil && !m.srvHere() {
				c.Needs, c.Disabled = "This computer ("+comp+") is not a Hyper-V host. Choose Another Hyper-V host to run the migration from here.", true
			}
		} else if id == "here" && m.source == "vms" && !v.HyperVHere {
			c.Needs, c.Disabled = "This computer ("+comp+") is not a Hyper-V host. Choose Another Hyper-V host or cluster to run the migration from here.", true
		}
		cs = append(cs, c)
		if id == m.target {
			sel = i
		}
	}
	g := ui.NewChoiceGrid(cs...)
	g.Selected = sel
	g.OnPick = func(i int) {
		if cs[i].Disabled {
			return
		}
		if ids[i] != m.target {
			was := m.target
			m.target, m.method, m.filled, m.reached = ids[i], "", "", 1
			if m.source == "servers" && (m.target == "hvhost" || was == "hvhost") {
				m.hvPick("")
				if m.target == "hvhost" {
					m.srvLoad()
				}
			}
		}
		m.render()
		m.relayout()
	}
	m.add(g)
	if m.target == "" {
		return
	}
	if m.source == "servers" {
		m.renderSrvWhere()
		return
	}
	if m.source != "vms" {
		m.renderTaskWhere()
		return
	}
	remote := m.remote()
	if m.platform() {
		m.renderPlatformConnect()
		return
	}
	if m.target != "here" && !remote {
		m.add(formHelp("Next: choose how the VMs move and create your plan."))
		return
	}
	if remote {
		if !m.renderHvConnect() {
			return
		}
	} else {
		m.loadSwitches()
	}
	m.heading("Saved defaults")
	m.add(formHelp("Fill the folders, network map, sync interval, bandwidth and options from saved defaults, or save what you set here (on this screen and When) for next time. Nothing is saved with a password."))
	if m.profileKeep == nil {
		m.profileKeep = &profileKeep{}
	}
	m.add(NewProfileBar(m.api, m.Post, func() *ui.Ctx { return m.ctx }, &m.profiles, m.profileKeep, m.profileNow, func(p Profile) {
		m.useProfile(p)
		m.render()
		m.relayout()
	}, m.relayout), mvGap(1.4))

	hs := m.storage()
	if remote {
		n := m.node
		if n == "" {
			n = m.hvrName()
		}
		m.heading("Folders on " + n + " (paths as the host sees them)")
	} else {
		m.heading("Folders on this host")
	}
	note := formHelp("")
	note.Hidden = true
	copyPH := hs.VHDPath
	if copyPH == "" {
		copyPH = `D:\Hyper-V\Migrations`
	}
	copyF := formInput(copyPH, 0)
	copyF.SetValue(m.copyRoot)
	copyF.Grow = 1
	copyF.OnChange = func(s string) { m.copyRoot = strings.TrimSpace(s); m.renderNav() }
	vmF := formInput(hs.VMPath, 0)
	vmF.SetValue(m.vmFolder)
	vmF.Grow = 1
	vmF.OnChange = func(s string) { m.vmFolder = strings.TrimSpace(s); m.renderNav() }
	defHelp := func(p string) string {
		if p != "" {
			return "Empty uses the host's default: " + p
		}
		return "Empty uses the host's default."
	}
	copyHelp := defHelp(hs.VHDPath)
	if remote && hs.VHDPath == "" {
		copyHelp = "A folder on the new host, outside its system folders."
	}
	node := func() string { return m.node }
	cp, vp := PathPick{Title: "Choose the folder for the copied disks"}, PathPick{Title: "Choose the folder for the VMs' configuration files"}
	if remote {
		cp = PathPick{Title: "Choose the folder on the node for the copied disks.", Remote: node}
		vp = PathPick{Title: "Choose the folder on the node for the VMs' configuration files.", Remote: node}
	}
	cr := ui.HBox(8, copyF, PathBrowse(m.api, m.Post, copyF, note, cp))
	cr.Align = ui.AlignCenter
	vr := ui.HBox(8, vmF, PathBrowse(m.api, m.Post, vmF, note, vp))
	vr.Align = ui.AlignCenter
	m.two(ui.VBox(4, pageField("Copied disks (each VM gets its own folder)", cr), formHelp(copyHelp)),
		ui.VBox(4, pageField("VM configuration", vr), formHelp(defHelp(hs.VMPath))))
	m.add(note)
	if remote && len(hs.Volumes) > 0 {
		need := m.usedBytes() * 1.05
		var picks []ui.Widget
		for _, vol := range hs.Volumes {
			vol := vol
			kind := "Drive "
			if vol.CSV {
				kind = "Cluster Shared Volume "
			}
			b := ui.SecondaryButton(kind+vol.Path+": "+BytesShort(vol.FreeBytes)+" free", "", func() {
				root := strings.TrimRight(vol.Path, `\`)
				if vol.CSV {
					m.copyRoot, m.vmFolder = root+`\Migrations`, root+`\VMs`
					if m.storage().Clustered {
						m.cluster = true
					}
				} else {
					m.copyRoot, m.vmFolder = root+`\Hyper-V\Migrations`, m.cfgBeside(root)
				}
				m.rerender()
			})
			b.Small = true
			if need > 0 && vol.FreeBytes < need {
				b.Tooltip = "Less free space than the chosen VMs hold."
			}
			picks = append(picks, b)
		}
		row := ui.HBox(8, picks...)
		row.Wrap = true
		m.add(row)
	}
	if len(hs.Volumes) > 0 {
		var bits []string
		for _, x := range hs.Volumes {
			b := x.Path + " " + BytesShort(x.FreeBytes)
			if x.CSV {
				b += " (Cluster Shared Volume)"
			}
			bits = append(bits, b)
		}
		m.add(formHelp("Free space: "+strings.Join(bits, ", ")+". The chosen VMs hold about "+BytesShort(m.usedBytes())+"."), mvTop(1.5, m.capBars(hs)))
	}
	if hs.Clustered {
		in := ""
		if h := m.hvr(); remote && h != nil && h.Info.Cluster != "" {
			in = " " + h.Info.Cluster
		}
		cb := nwCheck("Make the new VMs highly available in the failover cluster"+in+" (the copied disks folder and the VM configuration folder must both be on a Cluster Shared Volume)", m.cluster, func(on bool) { m.cluster = on; m.renderNav() })
		m.add(cb)
	}
	m.heading("Networks")
	nets := m.networks()
	if len(nets) == 0 {
		m.add(formHelp("The chosen VMs have no network adapters."))
		return
	}
	m.add(formHelp("Only the networks the chosen VMs use. Each adapter of the new VMs is connected to the switch named here, with the VLAN shown. The new plan keeps these choices. Plans you already have keep theirs."))
	m.add(mvTopPx(5.6, m.netTable(nets)))
	if len(m.switchList()) == 0 {
		if remote {
			m.add(formHelp("No virtual switch was found on " + m.hvrName() + " yet. Create one in Hyper-V Manager (or Build Hyper-V hosts), then come back to this step and choose Read again."))
		} else {
			m.add(formHelp("No virtual switch was found on this host yet. Create one in Hyper-V Manager (or Build Hyper-V hosts), then come back to this step."))
		}
	}
}

// capBars is renderNwCapBars: what the chosen folder's volume (or the first
// two) holds, what the copies add and what stays free.
func (m *NewMigration) capBars(hs NwStorage) ui.Widget {
	pct, least := 10.0, 20.0
	if s := m.st.Production.settings(); s != nil {
		if s.ReservePercent > 0 {
			pct = float64(s.ReservePercent)
		}
		if s.ReserveGB > 0 {
			least = float64(s.ReserveGB)
		}
	}
	at := m.copyRoot
	if at == "" {
		at = hs.VHDPath
	}
	at = strings.ToLower(at)
	var list []NwVolume
	for _, v := range hs.Volumes {
		if p := strings.ToLower(v.Path); p != "" && strings.HasPrefix(at, p) && (len(list) == 0 || len(p) > len(list[0].Path)) {
			list = []NwVolume{v}
		}
	}
	if list == nil {
		if list = hs.Volumes; len(list) > 2 {
			list = list[:2]
		}
	}
	need := m.usedBytes()
	box := ui.VBox(10)
	for _, v := range list {
		total := v.SizeBytes
		if total <= 0 {
			total = v.FreeBytes + need
		}
		kind := "Volume "
		if v.CSV {
			kind = "Cluster Shared Volume "
		}
		box.Children = append(box.Children, CapBar(CapBarOpts{Label: kind + v.Path, Used: maxF(0, total-v.FreeBytes), Growth: need, Total: total,
			Reserve: minF(math.Round(total*0.5), maxF(math.Round(total*pct/100), least*(1<<30))), UsedLabel: "Existing", GrowthLabel: "Planned copy"}))
	}
	in := &NoteBox{Fill: ui.Hex("#fbfcfe"), Line: ui.Hex("#e4e8ef"), Pad: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}
	in.Children = []ui.Widget{box}
	out := ui.VBox(0, in)
	out.Style.Padding = ui.Insets{Top: 8, Bottom: 8}
	return out
}

// netTable is the network map table (.nw-net-table).
func (m *NewMigration) netTable(nets []nwNetwork) ui.Widget {
	var rows [][]any
	for _, n := range nets {
		n := n
		mp := m.mapOf(n)
		name := n.Name
		if name == vmUnconnectedNet {
			name = "Not connected"
		}
		name = vlanName(name, n.VLAN)
		var opts []ui.Option
		if !mp.Set {
			opts = append(opts, ui.Option{Value: "\x00", Text: "Choose a switch…"})
		}
		have := false
		for _, s := range m.switchList() {
			t := s.Name
			if s.Type != "" {
				t += " (" + s.Type + ")"
			}
			opts = append(opts, ui.Option{Value: s.Name, Text: t})
			have = have || s.Name == mp.Sw
		}
		if mp.Set && mp.Sw != "" && !have {
			where := "this host"
			if h := m.hvr(); m.remote() && h != nil && h.Info.Cluster != "" {
				where = "every node"
			}
			opts = append(opts, ui.Option{Value: mp.Sw, Text: mp.Sw + " (not on " + where + ")"})
		}
		opts = append(opts, ui.Option{Value: "\x01", Text: "Not connected"})
		val := "\x00"
		if mp.Set {
			val = mp.Sw
			if mp.Sw == "" {
				val = "\x01"
			}
		}
		sel := pageSelect(opts, val)
		sel.Label = "Switch for " + n.Name
		sel.FixedW = 200
		vlan := formInput("none", 0)
		vlan.SetValue(mp.VLAN)
		vlan.Label = "VLAN for " + n.Name
		vlan.FixedW = 80
		typed := false
		var old ui.Widget
		if t := m.oldVLANText(n); t != "" {
			note := mpNote(t, ui.ToneText)
			note.ColorFn = mvColor("#74551f")
			old = ui.VBox(4, note, ui.HBox(0, m.oldVLANButton(n), ui.Spacer()))
		}
		sel.OnChange = func(v string) {
			cur := m.net[n.Name]
			if cur == nil {
				cur = &nwNet{VLAN: vlan.Value, VLANOwn: typed}
			}
			cur.Auto, cur.Kept = false, false
			switch v {
			case "\x00":
				delete(m.net, n.Name)
			case "\x01":
				cur.Set, cur.Sw = true, ""
				m.net[n.Name] = cur
			default:
				cur.Set, cur.Sw = true, v
				m.net[n.Name] = cur
			}
			m.renderNav()
			m.relayout()
		}
		vlan.OnChange = func(s string) {
			clean := regexp.MustCompile(`[^0-9]`).ReplaceAllString(s, "")
			if len(clean) > 4 {
				clean = clean[:4]
			}
			if clean != s {
				vlan.SetValue(clean)
			}
			if cur := m.net[n.Name]; cur != nil {
				cur.VLAN, cur.VLANOwn = clean, true
			}
			typed = true
			if old != nil && !old.Base().Hidden {
				old.Base().Hidden = true
				m.relayout()
			}
		}
		vcell := ui.VBox(4, ui.HBox(0, vlan, ui.Spacer()))
		if old != nil {
			vcell.Children = append(vcell.Children, old)
		}
		rows = append(rows, []any{name, strconv.Itoa(n.Count), ui.HBox(0, sel, ui.Spacer()), vcell})
	}
	return vmTable([]string{"Network now", "VMs", "Hyper-V switch", "VLAN"}, rows)
}

var nwVLANNumber = regexp.MustCompile(`(?i)^(none|\d{1,4})$`)

// oneVLAN is nwNetVlan: a network's VLAN when it is one number from 1 to 4094.
// "None", a trunk's range or 4095 is no VLAN a new VM can be given.
func oneVLAN(v string) string {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 1 || n > 4094 {
		return ""
	}
	return strconv.Itoa(n)
}

// oldVLAN is nwOldVlan: a VLAN kept from an earlier plan that is not the one
// these VMs have now, said in Where and in Review (rule 632). "" is none.
func (m *NewMigration) oldVLAN(n nwNetwork) (now, next string, ok bool) {
	e := m.net[n.Name]
	if e == nil || e.VLANOwn || e.Sw == "" || n.Name == vmUnconnectedNet {
		return
	}
	now = strings.TrimSpace(n.VLAN)
	if now == "" && m.invType() != "hyperv" || now != "" && !nwVLANNumber.MatchString(now) {
		return "", "", false
	}
	num := func(s string) string {
		if v, _ := strconv.Atoi(strings.TrimSpace(s)); v > 0 {
			return strconv.Itoa(v)
		}
		return ""
	}
	now, next = num(now), num(e.VLAN)
	return now, next, now != next
}

func (m *NewMigration) oldVLANText(n nwNetwork) string {
	now, next, ok := m.oldVLAN(n)
	if !ok {
		return ""
	}
	name := func(v string) string {
		if v == "" {
			return "no VLAN"
		}
		return "VLAN " + v
	}
	return "The new VMs on " + n.Name + " get " + name(next) + ", kept from an earlier plan. They have " + name(now) + " now."
}

func (m *NewMigration) oldVLANButton(n nwNetwork) *ui.Button {
	now, _, _ := m.oldVLAN(n)
	text := "Use no VLAN"
	if now != "" {
		text = "Use VLAN " + now
	}
	return ui.SecondaryButton(text, "", func() {
		if e := m.net[n.Name]; e != nil {
			e.VLAN, e.VLANOwn = now, true
		}
		m.rerender()
	})
}

// nwPlansFullText is nwPlansFullText.
const nwPlansFullText = "There are already 20 migrations with VMs. Delete a finished one in Plan settings first; this setup stays filled in."

// plansFull is nwPlansFull: as many migrations as the application keeps
// (mbMaxPlans); one without VMs does not count.
func (m *NewMigration) plansFull() bool {
	if !m.isBatchPlan() || m.plans == nil {
		return false
	}
	n := 0
	for _, p := range m.plans.Plans {
		if len(p.VMs) > 0 {
			n++
		}
	}
	return n >= 20
}

// profileNow is nwProfileCurrent.
func (m *NewMigration) profileNow() Profile {
	o := m.opts
	var nm []NetMap
	for _, n := range m.networks() {
		mp := m.mapOf(n)
		if mp.Set {
			nm = append(nm, NetMap{Source: n.Name, SourceVLAN: n.VLAN, TargetName: mp.Sw, TargetVLAN: mp.VLAN, NotConnected: mp.Sw == ""})
		}
	}
	biz, _ := strconv.Atoi(o.BizMbps)
	off, _ := strconv.Atoi(o.OffMbps)
	return profileFrom(map[string]any{
		"copyRoot": strings.TrimSpace(m.copyRoot), "vmFolder": strings.TrimSpace(m.vmFolder), "testSwitch": o.TestSwitch,
		"syncMinutes": o.SyncMinutes, "concurrency": o.Concurrency, "keepMac": o.KeepMac, "startVms": o.StartVMs, "cluster": m.cluster,
		"quiesce": o.Quiesce, "ejectMedia": o.EjectMedia, "disconnectSource": o.DisconnectSource, "fixUp": o.FixUp, "fixUpOffline": !o.NoFixUpOffline,
		"newIdentity": !o.KeepIdentity, "keepIdentity": o.KeepIdentity, "keepTimeSync": !o.TimeSyncOff, "trustRoleCBT": !o.RoleFullRead, "skipRoleGate": !o.RoleGate,
		"keepSourceName": !o.MarkSource, "renameAfterHours": o.RenameAfterHours,
		"throttle": map[string]any{"businessMbps": biz, "limitMbps": off, "businessStart": o.BizStart, "businessEnd": o.BizEnd},
	}, nm)
}

// useProfile is nwUseProfile.
func (m *NewMigration) useProfile(p Profile) {
	o := p.Options
	// Defaults without a folder say nothing about it (rule 602).
	if p.CopyRoot != "" {
		m.copyRoot = p.CopyRoot
	}
	if p.VMFolder != "" {
		m.vmFolder = p.VMFolder
	}
	m.cluster = o.Cluster
	t := p.Throttle
	m.opts.SyncMinutes, m.opts.Concurrency, m.opts.TestSwitch = p.SyncMinutes, p.Concurrency, p.TestSwitch
	m.opts.KeepMac, m.opts.StartVMs, m.opts.Quiesce, m.opts.EjectMedia = o.KeepMAC, o.StartVMs, o.Quiesce, o.EjectMedia
	m.opts.DisconnectSource, m.opts.FixUp, m.opts.NoFixUpOffline = o.DisconnectSource, o.FixUp, !o.offline()
	m.opts.KeepIdentity = o.KeepIdentity && !o.NewIdentity
	m.opts.TimeSyncOff, m.opts.RoleFullRead, m.opts.RoleGate = !o.KeepTimeSync, !o.TrustRoleCBT, !o.SkipRoleGate
	m.opts.MarkSource, m.opts.RenameAfterHours = !o.KeepSourceName, o.RenameAfterHours
	m.opts.BizMbps, m.opts.OffMbps = strconv.Itoa(t.BusinessMbps), strconv.Itoa(t.LimitMbps)
	m.opts.BizStart, m.opts.BizEnd = t.BusinessStart, t.BusinessEnd
	for _, nm := range p.NetworkMap {
		m.net[nm.Source] = &nwNet{Set: true, Sw: nm.TargetName, VLAN: nm.TargetVLAN}
	}
}
