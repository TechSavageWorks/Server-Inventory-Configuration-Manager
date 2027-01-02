package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// nwChk is one Review check (nwChecks): S is ok, warn, unknown or block.
type nwChk struct {
	S, T, Fix string
	// More is what Details holds beside a short T.
	More string
	VM   *NwVM
	// Net is the network a check is about.
	Net *nwNetwork
}

// nwRdm is nw.rdm[id]: how a VM's physical RDMs move.
type nwRdm struct {
	Mode string
	PT   map[string]string
}

// NwVddk is GET /api/vddk's vddk.
type NwVddk struct {
	Ready   bool   `json:"ready"`
	Folder  string `json:"folder"`
	Version string `json:"version"`
	Message string `json:"message"`
	err     string
}

// nwCheckLabels is nwCheckLabels.
var nwCheckLabels = map[string]string{"block": "Fix", "warn": "Note", "unknown": "Not checked", "ok": "OK"}

// nwSortChecks is nwSortChecks: blockers first, then notes, then passes.
func nwSortChecks(list []nwChk) []nwChk {
	rank := map[string]int{"block": 0, "warn": 1, "unknown": 2, "ok": 3}
	out := append([]nwChk(nil), list...)
	sort.SliceStable(out, func(a, b int) bool { return rank[out[a].S] < rank[out[b].S] })
	return out
}

var nwFirstSentence = regexp.MustCompile(`^(.{20,}?[.])\s+[A-Z0-9]`)

// nwCheckLine is nwCheckLine: a long check's first sentence and the rest. A
// colon doesn't end it: after "FS01, APP01:" the reason still follows.
func nwCheckLine(text string) (string, string) {
	if len([]rune(text)) < 140 {
		return text, ""
	}
	loc := nwFirstSentence.FindStringSubmatchIndex(text)
	if loc == nil {
		return text, ""
	}
	head := text[loc[2]:loc[3]]
	return head, strings.TrimSpace(text[loc[3]:])
}

func nwNames(vms []NwVM) string {
	n := make([]string, len(vms))
	for i, v := range vms {
		n[i] = v.Name
	}
	return strings.Join(n, ", ")
}

// nwIt picks the singular or plural word.
func nwIt(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// pickedInv is the picked VMs as the cutover actions read them.
func (m *NewMigration) pickedInv() []InvVM {
	picked := map[string]bool{}
	for _, vm := range m.pickedVMs() {
		picked[vm.ID] = true
	}
	var vms []InvVM
	for _, v := range m.invVMs {
		if picked[v.ID] {
			vms = append(vms, v)
		}
	}
	return vms
}

// cxDNSCount is cxDNSCount.
func cxDNSCount(c *Cx, vms []InvVM) (moving, approved int, auto bool) {
	s := c.Settings(vms)
	if s.DNS.Enabled {
		for _, v := range c.Moving(vms) {
			moving++
			if c.DNS.Approved[strings.ToLower(v.ID)] != "" {
				approved++
			}
		}
	}
	return moving, approved, s.DNS.Auto
}

// cxSummary is cxSummary.
func cxSummary(c *Cx, vms []InvVM) string {
	s := c.Settings(vms)
	if s.Empty {
		return "None"
	}
	var bits, ips, svc, cmd []string
	for _, v := range c.Moving(vms) {
		ips = append(ips, v.Name+" "+IPMaskText(c.Resolve(v).Addr))
	}
	for _, v := range s.VMs {
		if v.Services != nil {
			svc = append(svc, v.Name)
		}
		if v.Command != "" {
			cmd = append(cmd, v.Name)
		}
	}
	if s.Reip != nil {
		name := ""
		if s.Reip.Name != "" {
			name = s.Reip.Name + " "
		}
		bits = append(bits, "re-IP rules "+name+"("+plural(len(s.Reip.Rules), "rule")+")")
	}
	if len(ips) > 0 {
		bits = append(bits, plural(len(ips), "VM")+" get a new address ("+strings.Join(ips, "; ")+")")
	}
	if s.DNS.Enabled {
		mv, ap, _ := cxDNSCount(c, vms)
		if s.DNS.Auto {
			bits = append(bits, fmt.Sprintf("DNS records on %s changed at cutover where approved (%d of %d), else waiting for you", s.DNS.Server, ap, mv))
		} else {
			bits = append(bits, "DNS records on "+s.DNS.Server+" changed when you approve each cutover")
		}
	}
	if len(svc) > 0 {
		bits = append(bits, "services restarted on "+strings.Join(svc, ", "))
	}
	if len(cmd) > 0 {
		bits = append(bits, "a command runs in "+strings.Join(cmd, ", "))
	}
	if s.PreScript != "" {
		bits = append(bits, "before each cutover: "+s.PreScript)
	}
	if s.PostScript != "" {
		bits = append(bits, "after each cutover: "+s.PostScript)
	}
	return strings.Join(bits, "; ")
}

// missingSwitches is nwMissingSwitches.
func (m *NewMigration) missingSwitches() []nwNetwork {
	list := m.switchList()
	if len(list) == 0 && !m.switchesRead() {
		return nil
	}
	names := map[string]bool{}
	for _, s := range list {
		names[strings.ToLower(s.Name)] = true
	}
	var out []nwNetwork
	for _, n := range m.networks() {
		if mp := m.mapOf(n); mp.Set && mp.Sw != "" && !names[strings.ToLower(mp.Sw)] {
			out = append(out, n)
		}
	}
	return out
}

// freeFor is nwFreeFor: the volume that holds path.
func (m *NewMigration) freeFor(path string) *NwVolume {
	var best *NwVolume
	bestLen := 0
	lp := strings.ToLower(path)
	st := m.storage()
	for _, vols := range [][]NwVolume{st.Volumes, st.Drives} {
		for i := range vols {
			p := strings.TrimRight(strings.ToLower(vols[i].Path), `\`)
			if p != "" && strings.HasPrefix(lp, p) && len(p) > bestLen {
				best, bestLen = &vols[i], len(p)
			}
		}
	}
	return best
}

// sameVol is nwSameVol: the host's default folder and the drive it is on are
// two entries for the same space (rule 658).
func sameVol(a, b *NwVolume) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Path == b.Path {
		return true
	}
	drive := func(v *NwVolume) string { return strings.ToLower(v.Path[:minInt(2, len(v.Path))]) }
	return !a.CSV && !b.CSV && drive(a) == drive(b)
}

// cfgNeedOf is nwCfgNeed: what the new VMs' own files can take, 2 GB each and
// their memory (rule 653).
func cfgNeedOf(picked []NwVM) float64 {
	need := 0.0
	for _, vm := range picked {
		need += 2<<30 + float64(vm.MemoryMB)*(1<<20)
	}
	return need
}

// cfgBeside is nwCfgBeside: the drive of the disks takes the VMs' own files
// too when the host's default drive has no room for them.
func (m *NewMigration) cfgBeside(root string) string {
	// The default disk folder counts as a volume on this host: the VMs go
	// beside it, not into it.
	if len(root) >= 2 {
		sub := m.freeFor(root + `\`)
		for _, d := range m.storage().Drives {
			if strings.EqualFold(d.Path, root[:2]+`\`) && sub != nil && !sub.CSV && sub.SizeBytes == d.SizeBytes {
				root = root[:2]
				break
			}
		}
	}
	def := m.storage().VMPath
	at, here, picked := m.freeFor(def), m.freeFor(root+`\`), m.pickedVMs()
	if def == "" || at == nil || here == nil || sameVol(at, here) || len(picked) == 0 || at.FreeBytes >= cfgNeedOf(picked) || here.FreeBytes <= at.FreeBytes {
		return ""
	}
	return root + `\Hyper-V\VMs`
}

func (m *NewMigration) offlineVMs() []NwVM {
	var out []NwVM
	for _, vm := range m.pickedVMs() {
		if m.methods[vm.ID] == "offline" {
			out = append(out, vm)
		}
	}
	return out
}

func (m *NewMigration) vddkReady() bool { return m.vddk != nil && m.vddk.Ready }

// vddkLoad is nwVddkLoad.
func (m *NewMigration) vddkLoad(force bool) {
	if m.vddkAsked && !force {
		return
	}
	m.vddkAsked = true
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var out struct {
			VDDK NwVddk `json:"vddk"`
		}
		err := api.Get(ctx, "/api/vddk", &out)
		m.post(func() {
			v := out.VDDK
			if err != nil {
				v = NwVddk{err: err.Error()}
			}
			m.vddk = &v
			if m.vddkFolder == "" && v.Folder != "" {
				m.vddkFolder = v.Folder
			}
			m.rerender()
		})
	}()
}

// vddkSave is nwVddkSave.
func (m *NewMigration) vddkSave() {
	folder := strings.TrimSpace(m.vddkFolder)
	if folder == "" {
		m.vddkMsg = "Choose the folder you extracted the Windows VDDK download into."
		m.rerender()
		return
	}
	m.vddkBusy, m.vddkMsg = true, "Checking the signatures in "+folder+"…"
	m.rerender()
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			VDDK NwVddk `json:"vddk"`
		}
		err := api.Post(ctx, "/api/vddk", map[string]any{"folder": folder}, &out)
		m.post(func() {
			m.vddkBusy = false
			if err != nil {
				m.vddkMsg = err.Error()
			} else {
				v := out.VDDK
				m.vddk, m.vddkMsg = &v, v.Message
			}
			m.rerender()
		})
	}()
}

// rerender draws the step again and lays the window out.
func (m *NewMigration) rerender() {
	m.render()
	m.relayout()
}

var nwOnCSV = regexp.MustCompile(`(?i)^[A-Za-z]:\\ClusterStorage\\[^\\]+`)

// nwOldStore is a volume of the old side whose first copies wait for space.
type nwOldStore struct {
	NwStore
	keep, grow float64
	vms        []string
}

// oldSpace is nwOldSpace: what the first copy of a running VM waits for on its
// old side, worked out from the last read as pgGuard.Admit does (prodguard.go):
// the space kept free there plus what the snapshot may grow by (rule 642).
func (m *NewMigration) oldSpace(picked []NwVM) []*nwOldStore {
	set := m.st.Production.settings()
	if set == nil || m.inv.Inventory == nil {
		return nil
	}
	const gb = 1 << 30
	stores := map[string]NwStore{}
	for _, d := range m.inv.Inventory.Datastores {
		stores[d.Datacenter+"|"+d.Name] = d
		if _, ok := stores["|"+d.Name]; !ok {
			stores["|"+d.Name] = d
		}
	}
	by := map[string]*nwOldStore{}
	var out []*nwOldStore
	for _, vm := range picked {
		if vm.PowerState == "poweredOff" || m.methods[vm.ID] == "offline" {
			continue
		}
		all, at := 0.0, map[string]float64{}
		var names []string
		for _, d := range vm.Disks {
			if d.Datastore == "" {
				continue
			}
			if _, ok := at[d.Datastore]; !ok {
				names = append(names, d.Datastore)
			}
			all += d.Bytes
			at[d.Datastore] += d.Bytes
		}
		for _, name := range names {
			d, ok := stores[vm.Datacenter+"|"+name]
			if !ok {
				d = stores["|"+name]
			}
			if d.CapacityBytes <= 0 {
				continue
			}
			bytes, grow := at[name], 0.0
			if vm.Source == "hyperv" && vm.UsedBytes > 0 && all > 0 {
				bytes = math.Min(bytes, vm.UsedBytes*bytes/all)
			}
			if bytes > 0 {
				grow = math.Max(bytes/100*float64(set.GrowthPercent), math.Min(float64(set.GrowthMinGB)*gb, d.CapacityBytes/4))
			}
			keep := math.Min(math.Max(d.CapacityBytes/100*float64(set.ReservePercent), float64(set.ReserveGB)*gb), d.CapacityBytes/2)
			if d.FreeBytes-grow >= keep {
				continue
			}
			b := by[name]
			if b == nil {
				b = &nwOldStore{NwStore: d, keep: keep}
				by[name], out = b, append(out, b)
			}
			b.grow = math.Max(b.grow, grow)
			b.vms = append(b.vms, vm.Name)
		}
	}
	return out
}

// checks is nwChecks for VMs moved to this Hyper-V host.
func (m *NewMigration) checks() []nwChk {
	v := m.st.VMware
	var list []nwChk
	add := func(s, t, fix string, vm *NwVM) { list = append(list, nwChk{S: s, T: t, Fix: fix, VM: vm}) }
	picked, used := m.pickedVMs(), m.inPlans()
	if len(picked) == 0 {
		add("block", "Select at least one available VM in What.", "what", nil)
	}
	comp := m.st.ComputerName
	if m.remote() {
		hvr := m.hvr()
		if hvr == nil {
			add("block", "Connect to the Hyper-V host or cluster (in Where).", "where", nil)
		} else {
			if hvr.Info.Supported {
				node := m.node
				if node == "" {
					node = hvr.Info.Computer
				}
				add("ok", "This computer ("+comp+") runs the migration and is connected to "+m.hvrName()+m.hvSignedIn(hvr)+". The VMs are created on "+node+". Keep this application open here.", "", nil)
			} else {
				t := hvr.Info.Support
				if t == "" {
					t = "That host cannot receive the VMs."
				}
				add("block", t, "where", nil)
			}
			// That Windows has no virtual TPM; the note after the cutover would be
			// too late (rule 625).
			if b := hvr.Info.Build; b > 0 && b < 14393 {
				var tpm []NwVM
				for _, vm := range picked {
					if f := strings.ToLower(vm.Firmware); vm.VTPM && (f == "efi" || f == "uefi") {
						tpm = append(tpm, vm)
					}
				}
				if len(tpm) > 0 {
					add("warn", nwNames(tpm)+" "+nwIt(len(tpm), "has", "have")+" a virtual TPM, and "+m.hvrName()+" can't give a VM one: that needs Windows Server 2016 or later. If BitLocker is on inside, Windows asks for its recovery key when the new VM starts. Save the recovery keys and suspend BitLocker first (Prepare and fix up), or choose a newer host in Where.", "where", nil)
				}
			}
			names := map[string]bool{}
			for _, n := range hvr.Info.VMs {
				names[strings.ToLower(n)] = true
			}
			var taken []NwVM
			for _, vm := range picked {
				// The VM an earlier cutover made is the moved server: "Already cut
				// over by" below says so, and it must never be removed.
				_, inPlan := used[vm.ID]
				if names[strings.ToLower(vm.Name)] && !inPlan && m.cutOverBy(vm) == "" {
					// The VM there may be what a rolled back move left; only the
					// person can tell it from another server (rule 616).
					var past AfterCutover
					past.Rollback.Records = m.st.VMware.Rollback.Records
					if rb := past.rbFor(vm.Name); rb != nil && rb.State == "done" && rb.New.ID != "" {
						since := FmtWhen(rb.Finished, m.Now(), false)
						if since == "" {
							since = "the roll back"
						}
						add("block", vm.Name+" was moved before and rolled back, and "+m.hvrName()+" has a VM of that name. If it is the new VM that move left there, turned off since "+since+", delete it in Hyper-V Manager and read the host again in Where. If it is another server, take "+vm.Name+" out in What.", "what", nil)
						continue
					}
					taken = append(taken, vm)
				}
			}
			if len(taken) > 0 {
				add("block", nwNames(taken)+" already "+nwIt(len(taken), "exists", "exist")+" on "+m.hvrName()+". Take "+nwIt(len(taken), "it", "them")+" out in What, or, if "+nwIt(len(taken), "the VM there is another server", "the VMs there are other servers")+", rename "+nwIt(len(taken), "that one", "those")+" first.", "what", nil)
			}
		}
	} else {
		if v.HyperVHere {
			add("ok", "This computer ("+comp+") is a Hyper-V host: the VMs are created here.", "", nil)
		} else {
			add("block", "This computer ("+comp+") is not a Hyper-V host. Run this application on the Hyper-V host that will run the VMs, or choose Another Hyper-V host or cluster in Where.", "", nil)
		}
		if m.stRead && !m.st.IsAdministrator {
			add("warn", "This application is not running as administrator. Creating VMs needs administrator rights.", "", nil)
		}
	}
	if m.invType() == "vmware" {
		srv := v.Server
		if srv == "" {
			srv = "vCenter"
		}
		if v.CanPrepare || v.CanCopy {
			add("ok", "Signed in to "+srv+" in this session.", "", nil)
		} else {
			add("block", "Sign in to "+srv+" again: the password is kept only while this application runs, and copying needs it.", "vcpass", nil)
		}
	}
	// Without change tracking the final copy reads everything while the VM is
	// off: known before Start, never first at the cutover (rule 628).
	if t := wholeReadText(m.pickedVMs(), m.methods); t != "" {
		add("warn", t, "", nil)
	}
	if src := m.sourceHosts(); src != nil {
		switch {
		case src.busy:
			add("block", "Checking whether this computer can read the VMs' disks on their Hyper-V host…", "", nil)
		case src.err != "":
			add("unknown", "Whether this computer can read the VMs' disks on their Hyper-V host was not checked: "+src.err, "", nil)
		default:
			for _, h := range src.Hosts {
				if h.Error != "" {
					add("block", h.Error, "recheck", nil)
				} else {
					add("ok", "This computer reads the VMs' disks on "+h.Host+" over file sharing (TCP 445).", "", nil)
				}
			}
			if t := src.Target; t != nil {
				if t.Error != "" {
					add("block", t.Error, "recheck", nil)
				} else {
					add("ok", "This computer writes the copies to "+t.Host+" over file sharing (TCP 445).", "", nil)
				}
			}
		}
	}
	var unmapped, lost []string
	anySw, offKept := false, false
	for _, n := range m.networks() {
		mp := m.mapOf(n)
		if !mp.Set {
			unmapped = append(unmapped, n.Name)
		} else if mp.Sw != "" {
			anySw = true
		} else if n.Name != vmUnconnectedNet {
			lost, offKept = append(lost, n.Name), offKept || mp.Kept
		}
	}
	missing := m.missingSwitches()
	if len(unmapped)+len(missing) > 0 && m.noSwitches() {
		add("block", m.noSwitchText(), "where", nil)
	} else if len(unmapped) > 0 {
		add("block", "Choose a switch for "+strings.Join(unmapped, ", ")+" (in Where).", "where", nil)
	}
	if len(missing) > 0 && len(m.switchList()) > 0 {
		var parts []string
		for _, n := range missing {
			parts = append(parts, n.Name+" maps to switch "+m.mapOf(n).Sw)
		}
		add("block", strings.Join(parts, "; ")+", which "+m.hostName()+" does not have. Choose one of its switches in Where.", "where", nil)
	}
	if len(unmapped) == 0 && len(missing) == 0 {
		if anySw && len(m.switchList()) == 0 {
			add("unknown", "The host switch list is unavailable. Verify the selected switches in Where.", "where", nil)
		} else if len(lost) > 0 {
			// A connected VM can end up without a network by a choice kept from
			// an earlier plan, so that is never only a green line (rule 574).
			as := ""
			if offKept {
				as = ", as in an earlier plan"
			}
			add("warn", strings.Join(lost, ", ")+nwIt(len(lost), " is", " are")+" set to Not connected"+as+". After the cutover the new VMs have no network there. Choose a switch in Where if they need one.", "where", nil)
		} else {
			add("ok", "Every network has a switch "+m.hostName()+" has. Adapters that are not connected now stay that way.", "", nil)
		}
	}
	for _, n := range m.networks() {
		n := n
		m.mapOf(n)
		if t := m.oldVLANText(n); t != "" {
			list = append(list, nwChk{S: "warn", T: t + " With the wrong VLAN the new VMs have no network after the cutover.", Fix: "vlan", Net: &n})
		}
	}
	for _, vm := range picked {
		if vm.Source == "hyperv" && len(vm.NotCarried) > 0 {
			add("warn", vm.Name+": the new VM does not get "+strings.Join(vm.NotCarried, ", ")+", because that depends on the new host. Set it in Hyper-V Manager after the cutover.", "", nil)
		}
	}
	if m.plansFull() {
		add("block", "There are already 20 migrations with VMs, the most this application keeps. Delete one whose VMs are all cut over, then come back: this setup stays filled in.", "plans", nil)
	}
	if m.cluster {
		if nwOnCSV.MatchString(m.copyRoot) && nwOnCSV.MatchString(m.vmFolder) {
			add("ok", "The copied disks folder and the VM configuration folder are both on a Cluster Shared Volume, so the VMs can be highly available.", "", nil)
		} else {
			add("block", `High availability needs the copied disks folder and the VM configuration folder both on a Cluster Shared Volume (C:\ClusterStorage\...).`, "", nil)
		}
	}
	if m.remote() && (nwSystemFolder(m.copyRoot) || nwSystemFolder(m.vmFolder)) {
		add("block", "A folder chosen in Where is inside a system folder of "+m.hvrName()+", and no copy may go there. Choose another one.", "where", nil)
	}
	usedB := m.usedBytes()
	need := usedB * 1.05
	root := m.copyRoot
	if root == "" {
		root = m.storage().VHDPath
	}
	vol := m.freeFor(root)
	if vol == nil {
		where := m.copyRoot
		if where == "" {
			where = "the host's default folder"
		}
		add("unknown", "Free space in "+where+" is checked when each copy starts. The chosen VMs hold about "+BytesShort(usedB)+".", "", nil)
	} else if vol.FreeBytes < need {
		add("block", "Not enough space: the chosen VMs hold about "+BytesShort(usedB)+" and "+vol.Path+" has "+BytesShort(vol.FreeBytes)+" free.", "", nil)
	} else {
		add("ok", "Space: the chosen VMs hold about "+BytesShort(usedB)+" and "+vol.Path+" has "+BytesShort(vol.FreeBytes)+" free.", "", nil)
	}
	// The new VMs' own files may go to another drive than the disks (rule
	// 653): a full one failed the cutover with the old server off.
	cfgAt := m.vmFolder
	if cfgAt == "" {
		cfgAt = m.storage().VMPath
	}
	cfg := m.freeFor(cfgAt)
	if len(picked) > 0 && cfg != nil && !sameVol(cfg, vol) {
		const least = 2 << 30
		cfgNeed := cfgNeedOf(picked)
		if cfg.FreeBytes < cfgNeed {
			state, say := "warn", "Little space"
			if cfg.FreeBytes < least {
				state, say = "block", "Not enough space"
			}
			add(state, say+" for the VM configuration: "+cfg.Path+" has "+BytesShort(cfg.FreeBytes)+" free, and the new VMs keep their settings and memory there, in "+cfgAt+". That can take up to "+BytesShort(cfgNeed)+". Choose a VM configuration folder on a drive with more room in Where.", "where", nil)
		}
	}
	// Hyper-V creates no VM while the host's system drive is full, whatever
	// drive the VM goes to.
	sysAt := m.storage().SystemDrive
	if h := m.hvr(); m.remote() {
		sysAt = ""
		if h != nil {
			sysAt = h.Info.SystemDrive
		}
	}
	if sysAt != "" && len(picked) > 0 {
		sys := m.freeFor(sysAt)
		if sys != nil && sys.FreeBytes < 1<<30 && !sameVol(sys, vol) && !sameVol(sys, cfg) {
			add("block", "Not enough space on the system drive of "+m.hostName()+": "+sys.Path+" has "+BytesShort(sys.FreeBytes)+" free. Hyper-V needs about 1 GB there to create a VM, whatever drive the VM is on. Free some space there, then choose Read again in Where.", "where", nil)
		}
	}
	for _, b := range m.oldSpace(picked) {
		w := " wait"
		if len(b.vms) == 1 {
			w = " waits"
		}
		add("warn", sixNames(b.vms)+w+" for space on the old side: "+b.Name+" has "+BytesShort(b.FreeBytes)+" of "+BytesShort(b.CapacityBytes)+" free. "+BytesShort(b.keep)+" is kept free for production, and the snapshot of a running VM may grow by "+BytesShort(b.grow)+". The copy starts once there is room. Free some space there, or lower the space kept free in Settings.", "space", nil)
	}
	// An older host gives no virtual TPM at all, and its note above says so.
	if h := m.hvr(); !m.remote() || h == nil || h.Info.Build <= 0 || h.Info.Build >= 14393 {
		if t := tpmText(picked, false); t != "" {
			add("warn", t, "bitlocker", nil)
		}
	}
	var dup, snaps, enc, unknown, home []NwVM
	for _, vm := range picked {
		if _, ok := used[vm.ID]; ok {
			dup = append(dup, vm)
		}
		if nwIsVMware(vm) && len(vm.Snapshots) > 0 {
			snaps = append(snaps, vm)
		}
		switch {
		case nwDecryptable(vm):
			enc = append(enc, vm)
		case nwDisksEncrypted(vm):
			unknown = append(unknown, vm)
		}
		if vm.Encrypted && nwIsVMware(vm) && !nwDisksEncrypted(vm) {
			home = append(home, vm)
		}
	}
	if n := len(dup); n > 0 {
		add("block", nwNames(dup)+" "+nwIt(n, "is", "are")+" already in another migration. Take "+nwIt(n, "it", "them")+" out in What.", "what", nil)
	}
	// A setup saved earlier can still hold a VM that was moved since (rule 613).
	var gone []string
	for _, vm := range picked {
		if _, ok := used[vm.ID]; !ok {
			if by := m.cutOverBy(vm); by != "" {
				gone = append(gone, vm.Name+": "+by)
			}
		}
	}
	if n := len(gone); n > 0 {
		add("block", strings.Join(gone, " ")+" Take "+nwIt(n, "it", "them")+" out in What.", "what", nil)
	}
	if n := len(snaps); n > 0 {
		add("block", plural(n, "VM")+" "+nwIt(n, "has", "have")+" VMware snapshots, and copies refuse a VM with snapshots: "+nwNames(snaps)+".", "snapshots", nil)
	}
	if n := len(enc); n > 0 {
		add("block", plural(n, "VM")+" "+nwIt(n, "has", "have")+" disks encrypted with vSphere VM Encryption, which no other platform can read: "+nwNames(enc)+". Decrypt "+nwIt(n, "it", "them")+" here; Start is ready as soon as the decryption finishes.", "decrypt", nil)
	}
	if n := len(unknown); n > 0 {
		add("block", "This inventory does not say whether the disks of "+nwNames(unknown)+" or only "+nwIt(n, "its", "their")+" own files are encrypted. Read vCenter again in What.", "reread", nil)
	}
	var vtOff, vtLive, homeOff []NwVM
	for _, vm := range home {
		switch {
		case !nwNeedsOffline(vm):
			homeOff = append(homeOff, vm)
		case m.methods[vm.ID] == "offline":
			vtOff = append(vtOff, vm)
		default:
			vtLive = append(vtLive, vm)
		}
	}
	if n := len(homeOff); n > 0 {
		add("ok", nwNames(homeOff)+": only the VM's own files are encrypted (for its virtual TPM) and "+nwIt(n, "it is", "they are")+" turned off, so the disks copy as they are.", "", nil)
	}
	if n := len(vtLive); n > 0 {
		m.vddkLoad(false)
		it, its := nwIt(n, "it", "them"), nwIt(n, "its", "their")
		switch {
		case m.vddkReady():
			ver := ""
			if m.vddk.Version != "" {
				ver = " " + m.vddk.Version
			}
			add("ok", nwNames(vtLive)+" "+nwIt(n, "has", "have")+" a virtual TPM, so vSphere will not export "+it+" while running; VDDK"+ver+" reads "+it+" instead. If the vCenter account is not an administrator, its role needs Cryptographic operations > Direct Access, and this host must reach each ESXi host on port 902.", "", nil)
		case m.vddk == nil:
			add("block", "Checking whether VDDK is set up, which "+nwNames(vtLive)+" need"+nwIt(n, "s", "")+" to be copied while running…", "", nil)
		default:
			add("block", nwNames(vtLive)+" "+nwIt(n, "runs", "run")+" with a virtual TPM, so "+its+" own files are encrypted. vSphere will not export an encrypted VM and the ESXi host locks a running disk, so "+nwIt(n, "it", "they")+" cannot be copied while running without VDDK. Choose one: set up VDDK below to copy "+it+" live like the others, or copy "+it+" at the cutover while shut down. The other VMs are not affected.", "vtpm", nil)
		}
	}
	if n := len(vtOff); n > 0 {
		gb := 0.0
		for _, vm := range vtOff {
			gb += vm.UsedBytes
		}
		its := nwIt(n, "its", "their")
		add("ok", nwNames(vtOff)+": copied at "+its+" cutover, while shut down (about "+BytesShort(gb)+" in all). Each one is off for as long as its whole copy takes, and has no test cutover before then. Schedule "+its+" wave in a maintenance window.", "vtpmoff", nil)
	}
	if m.cx != nil {
		inv := m.pickedInv()
		s := m.cx.Settings(inv)
		switch {
		case s.Error != "":
			add("block", "Cutover actions: "+s.Error+".", "cutover", nil)
		case !s.Empty:
			newAddr := false
			for _, x := range s.VMs {
				if x.Address != "" {
					newAddr = true
				}
			}
			mv, ap, auto := cxDNSCount(m.cx, inv)
			switch {
			case newAddr && !(m.opts.FixUp && m.opts.StartVMs):
				add("block", "Cutover actions give VMs a new address, which the fix-up puts on: tick Start and Fix up in How.", "cutover", nil)
			case mv > 0 && auto && ap < mv:
				add("warn", fmt.Sprintf("DNS records of %d of %d VMs with a new address are not approved yet: their cutovers wait for you to review the changes. Preview and approve them in How to have them changed by themselves.", mv-ap, mv), "cutover", nil)
			default:
				add("ok", "Cutover actions: "+cxSummary(m.cx, inv)+".", "", nil)
			}
		}
	}
	for i := range picked {
		vm := &picked[i]
		rd := nwPhysicalRdms(*vm)
		if len(rd) == 0 {
			continue
		}
		var labels []string
		for _, d := range rd {
			labels = append(labels, d.Label+" ("+BytesShort(d.Bytes)+")")
		}
		lt := strings.Join(labels, ", ")
		c := m.rdm[vm.ID]
		if c == nil || c.Mode != "leave" {
			add("block", vm.Name+" has physical-mode raw device mappings: "+lt+". vSphere cannot snapshot or export their LUNs, so choose how they move. Its other disks are copied either way.", "rdm", vm)
			continue
		}
		var given []string
		for _, d := range rd {
			if strings.TrimSpace(c.PT[d.Label]) != "" {
				given = append(given, "host disk "+c.PT[d.Label]+" for "+d.Label)
			}
		}
		t := vm.Name + ": " + lt + " " + nwIt(len(rd), "is", "are") + " left out of the copy. "
		if len(given) > 0 {
			t += "At cutover the Hyper-V VM gets " + strings.Join(given, ", ") + "; each must be the same LUN, offline on the host and not its boot disk, or the cutover stops before the VM is made. "
		}
		s := "ok"
		if len(given) < len(rd) {
			s = "warn"
			t += "Without a host disk number the data is not on the new VM: present the LUN to the host and attach it after the cutover, or to Windows inside the VM over iSCSI."
		}
		add(s, strings.TrimSpace(t), "rdmleave", vm)
	}
	if n := len(m.rdmAgent); n > 0 {
		add("ok", strings.Join(m.rdmAgent, ", ")+" "+nwIt(n, "was", "were")+" taken out of this migration to be replicated with the agent, which copies the LUN's data into a virtual disk from inside Windows.", "rdmagent", nil)
	}
	off := 0
	for _, vm := range picked {
		if vm.PowerState != "poweredOn" {
			off++
		}
	}
	if off > 0 {
		add("ok", plural(off, "VM")+" "+nwIt(off, "is", "are")+" turned off: "+nwIt(off, "it is copied as it is.", "they are copied as they are."), "", nil)
	}
	return list
}

// reviewChecks is nwReviewChecks.
func (m *NewMigration) reviewChecks() []nwChk {
	var rows []nwChk
	switch {
	case m.isBatchPlan():
		rows = m.checks()
	case m.srvEnd():
		rows = m.srvChecks()
	default:
		rows = m.taskChecks()
	}
	if m.reviewErr != "" {
		rows = append(rows, nwChk{S: "block", T: m.reviewErr, Fix: "retry"})
	}
	if m.hostNotRead != "" && m.remote() && m.isBatchPlan() {
		rows = append(rows, nwChk{S: "warn", T: m.hostNotRead, Fix: "recheck"})
	}
	if m.rechecking {
		rows = append(rows, nwChk{S: "block", T: "Wait for the latest checks before starting."})
	}
	return nwSortChecks(rows)
}

// reviewCounts is nwReviewCounts.
func reviewCounts(rows []nwChk) string {
	n := map[string]int{}
	for _, c := range rows {
		n[c.S]++
	}
	t := "Nothing to fix"
	if n["block"] > 0 {
		t = plural(n["block"], "check") + " to fix"
	}
	t += ", " + plural(n["warn"], "note")
	if n["unknown"] > 0 {
		t += ", " + strconv.Itoa(n["unknown"]) + " not checked"
	}
	return t + ", " + strconv.Itoa(n["ok"]) + " passed"
}

// nwFix is one fix Fix all may run (nwSafeFixes).
type nwFix struct{ ID, Label string }

// safeFixes is nwSafeFixes: none of them stops a VM or loses data.
func (m *NewMigration) safeFixes(checks []nwChk) []nwFix {
	var out []nwFix
	has := func(fix string) bool {
		for _, c := range checks {
			if c.S == "block" && c.Fix == fix {
				return true
			}
		}
		return false
	}
	if has("snapshots") {
		out = append(out, nwFix{"snapshots", "remove VMware snapshots (the VMs keep running)"})
	}
	if has("vtpm") && strings.TrimSpace(m.vddkFolder) != "" && !m.vddkReady() {
		out = append(out, nwFix{"vddk", "check and save the VDDK folder"})
	}
	return out
}

func (m *NewMigration) locked() bool { return m.st.VMware.Running || m.st.runs.any() }

// fixAll is nwFixAll.
func (m *NewMigration) fixAll() {
	safe := m.safeFixes(m.checks())
	if len(safe) == 0 || m.locked() {
		return
	}
	for _, f := range safe {
		if f.ID == "vddk" {
			m.vddkSave()
		}
	}
	for _, f := range safe {
		if f.ID == "snapshots" {
			m.removeSnapshots()
		}
	}
}

// reviewScope is nwReviewScope.
func (m *NewMigration) reviewScope() string {
	if m.srvEnd() {
		if m.target == "here" {
			return "Uses the server list and local host settings."
		}
		return "Recheck reads the server list and receiver again. Confirm disk choices before starting."
	}
	if m.isBatchPlan() {
		return "Uses the current VM inventory and plan list. Read the source again in What to refresh inventory."
	}
	return "Checks the plan and available inventory. Run the workload checks in its tool before moving data."
}

// planName is nw.name, filled the first time Review shows.
func (m *NewMigration) planName() string { return strings.TrimSpace(m.name) }

// reviewWhy is nwWhyNot(4).
func (m *NewMigration) reviewWhy() string {
	for _, c := range m.reviewChecks() {
		if c.S == "block" {
			return c.T
		}
	}
	if m.planName() == "" {
		return "Name the migration."
	}
	if m.needBox() && !(m.confirmed && m.confirmedFor == m.planName()) {
		return `Tick "I understand" to start ` + m.planName() + "."
	}
	return ""
}

// confirmStyle is cfmStyle: tick unless Help > Settings chose none or prompt.
// Typed counts as tick here: each ConfirmTick given its Expected name shows
// the typed field itself while ui.ConfirmStyle is typed.
func (m *NewMigration) confirmStyle() string {
	switch s := m.st.UI.ConfirmStyle; s {
	case "none", "prompt":
		return s
	}
	return "tick"
}

// needBox says whether a confirmation shows its box or typed field: neither
// "Don't ask" nor "Ask in a dialog" does.
func (m *NewMigration) needBox() bool {
	return m.confirmStyle() == "tick" && ui.ConfirmStyle != "none" && ui.ConfirmStyle != "prompt"
}

// summaryRows is the review's summary (What, Where, Networks, How, When).
func (m *NewMigration) summaryRows() [][3]string {
	picked := m.pickedVMs()
	server := ""
	if m.inv != nil {
		server = m.inv.Inventory.Server
	}
	var names []string
	for i, vm := range picked {
		if i == 12 {
			break
		}
		names = append(names, vm.Name)
	}
	what := plural(len(picked), "VM") + " from " + server + ": " + strings.Join(names, ", ")
	if len(picked) > 12 {
		what += " and " + strconv.Itoa(len(picked)-12) + " more"
	}
	what += " (about " + BytesShort(m.usedBytes()) + ")"
	where := "This Hyper-V host (" + m.st.ComputerName + ")"
	if m.remote() {
		where = "Hyper-V host " + m.node
		if h := m.hvr(); h != nil && h.Info.Cluster != "" {
			where += " in cluster " + h.Info.Cluster
		}
		where += ", run from this computer (" + m.st.ComputerName + ")"
	}
	if m.cluster {
		where += ", highly available in its cluster"
	}
	cr, vf := m.copyRoot, m.vmFolder
	if cr == "" {
		cr = "the host's default folder"
	}
	if vf == "" {
		vf = "the host's default folder"
	}
	where += ". Disks in " + cr + "; VMs in " + vf + "."
	var nets []string
	for _, n := range m.networks() {
		mp := m.mapOf(n)
		if n.Name == vmUnconnectedNet && mp.Set && mp.Sw == "" {
			nets = append(nets, n.Name+" stay that way")
			continue
		}
		sw := "?"
		if mp.Set {
			sw = mp.Sw
			if sw == "" {
				sw = "not connected"
			}
		}
		t := n.Name + " to " + sw
		if mp.VLAN != "" {
			t += " VLAN " + mp.VLAN
		}
		nets = append(nets, t)
	}
	netText := strings.Join(nets, "; ")
	if netText == "" {
		netText = "None"
	}
	o := m.opts
	how := ""
	if md := ModeByID(m.method); md != nil {
		how = md.Name
	}
	how += ": sync every " + mpDuration(float64(o.SyncMinutes*60)) + ", " + strconv.Itoa(o.Concurrency) + " at once"
	if nwNum(o.BizMbps) != 0 || nwNum(o.OffMbps) != 0 {
		how += ", bandwidth limited"
	}
	if o.KeepMac {
		how += ", MAC addresses kept"
	}
	var pv []PickVM
	media := false
	for _, vm := range picked {
		pv = append(pv, vm.PickVM)
		if len(vm.MediaImages) > 0 {
			media = true
		}
	}
	if fit := m.identityFits(); o.KeepIdentity && fit > 0 {
		how += ", BIOS UUID and serial number kept"
		if fit < len(picked) {
			how += " for " + plural(fit, "VM")
		}
	}
	vmw, hv := m.invType() == "vmware", m.invType() == "hyperv"
	if o.StartVMs {
		how += ", new VMs started"
	}
	if o.EjectMedia && vmw && media {
		how += ", CD/DVD images ejected before copying"
	}
	if o.DisconnectSource && vmw {
		how += ", old adapters disconnected after cutover"
	}
	if vmw || hv {
		how += oldNameText(o)
	}
	if o.FixUp && o.StartVMs && (vmw || hv) {
		if !o.NoFixUpOffline || m.st.VMware.GuestAuto.HasPassword {
			how += ", IP settings put back automatically"
		} else {
			how += ", IP settings not put back until you enter a guest administrator account"
		}
	}
	if off := m.offlineVMs(); len(off) > 0 {
		how += ", " + plural(len(off), "VM") + " copied at cutover while shut down (" + nwNames(off) + ")"
	}
	how += "."
	rows := [][3]string{{"What", what, "0"}, {"Where", where, "1"}, {"Networks", netText, "1"}, {"How", how, "2"}}
	if s := m.sizesText(picked); s != "" {
		rows = append(rows, [3]string{"Size on Hyper-V", s, "2"})
	}
	cx := "None"
	if m.cx != nil {
		cx = cxSummary(m.cx, m.pickedInv())
	}
	rows = append(rows, [3]string{"Cutover actions", cx, "2"})
	when := "First copies now. "
	if m.startMode == "at" {
		when = "First copies at " + m.whenText(m.startAt) + ". "
	}
	var ws []string
	for _, w := range m.waveList() {
		n := 0
		for _, vm := range picked {
			if m.waveOf(vm.ID) == w {
				n++
			}
		}
		c := m.cut[w]
		cut := "cut over when you press Cut over"
		if c != nil && c.Mode == "at" {
			cut = "cut over at " + m.whenText(c.At)
		}
		ws = append(ws, fmt.Sprintf("Wave %d (%d): %s", w, n, cut))
	}
	when += strings.Join(ws, "; ") + "."
	rows = append(rows, [3]string{"When", when, "3"})
	return rows
}

// identityFits is nwIdentityFits.
func (m *NewMigration) identityFits() int {
	n := 0
	for _, vm := range m.pickedVMs() {
		if IdentityWhy(vm.PickVM) == "" {
			n++
		}
	}
	return n
}

// whenText is fmtWhen of a typed local time.
func (m *NewMigration) whenText(s string) string {
	at, ok := parseLocal(s, time.Local)
	if !ok {
		return s
	}
	return FmtWhen(at.UTC().Format(time.RFC3339), m.Now(), false)
}

func nwNum(s string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f
}

// renderReview is renderNwReview for VMs moved to this Hyper-V host.
func (m *NewMigration) renderReview() {
	m.fillName(func() string {
		return freePlanName("Migration "+m.Now().Format("2006-01-02"), m.planNames())
	})
	m.heading("Check and start")
	m.summary(m.summaryRows())

	m.heading("Checks")
	checks := m.reviewChecks()
	m.reviewHeader(checks)
	shown := 0
	list := ui.VBox(3.5)
	for _, c := range checks {
		if m.issuesOnly && c.S == "ok" {
			continue
		}
		shown++
		list.Children = append(list.Children, m.checkRow(c))
	}
	if shown == 0 && m.issuesOnly {
		m.add(formHelp("No issues to show. Clear Hide passed checks to see all results."))
	} else {
		m.add(mvTopPx(5.6, list))
	}

	m.heading("Dry run")
	m.add(DryRunPanel(m.api, m.post, func() *ui.Ctx { return m.ctx }, &m.dry, DryOpts{Body: m.dryBody}, m.rerender))
	if bp := m.batchPanel(); bp != nil {
		m.add(bp)
	}

	m.preflightRow()

	name := m.nameField()
	name.FixedW = 0
	m.add(ui.VBox(4, pageField("Name of this migration", upTo(520, name)), formHelp("Shown in the status and in Migration plans.")))
	if m.needBox() {
		if m.confirmedFor != m.planName() {
			m.confirmed = false
		}
		tick := ui.NewConfirmTick("I understand Start creates the migration "+m.planName()+" and schedules its timed cutovers", func(on bool) {
			m.confirmed, m.confirmedFor = on, m.planName()
			m.renderNav()
		})
		typedAs(tick, m.planName(), "Type the migration name to confirm")
		tick.Checked = m.confirmed
		m.tick = tick
		m.add(tick)
	}
	m.note("Start saves the network map and waves, creates the migration and schedules the timed cutovers. Copies only read the VMs; nothing is shut down until a cutover.")
}

// nameTaken says that a plan already has the name Review shows (rule 723).
func (m *NewMigration) nameTaken() bool {
	if m.busy || m.planID != "" {
		return false
	}
	for _, n := range m.planNames() {
		if strings.EqualFold(n, m.name) {
			return true
		}
	}
	return false
}

// planNames are the names of every plan, from both lists of plans.
func (m *NewMigration) planNames() []string {
	var out []string
	for _, p := range m.allPlans() {
		out = append(out, p.Name)
	}
	if m.plans != nil {
		for _, p := range m.plans.Plans {
			out = append(out, p.Name)
		}
	}
	return out
}

// fillName is nwFillName: a name the wizard gave is made again when the
// choices change or a plan got it meanwhile; a typed one stays.
func (m *NewMigration) fillName(name func() string) {
	key := m.source + "|" + m.target + "|" + m.method + "|"
	for _, vm := range m.pickedVMs() {
		key += vm.ID + ","
	}
	if m.name != "" && !(m.name == m.autoName && (m.autoKey != key || m.nameTaken())) {
		return
	}
	m.name = name()
	m.autoName, m.autoKey = m.name, key
}

// nameField keeps one text field for the name so typing is never interrupted.
func (m *NewMigration) nameField() *ui.TextField {
	if m.nameF == nil {
		m.nameF = formInput("", 480)
		m.nameF.OnChange = func(s string) {
			m.name, m.errText = s, ""
			if m.tick != nil {
				m.tick.Text = "I understand Start creates the migration " + strings.TrimSpace(s) + " and schedules its timed cutovers"
				if !m.isBatchPlan() {
					m.tick.Text = m.taskTickText(strings.TrimSpace(s))
				}
				m.tick.Expected = strings.TrimSpace(s)
				if m.confirmedFor != strings.TrimSpace(s) {
					m.tick.Checked, m.confirmed = false, false
				}
			}
			m.nameTyped()
		}
	}
	if m.nameF.Value != m.name {
		m.nameF.SetValue(m.name)
	}
	return m.nameF
}

// nameTyped is nwRefreshSimpleReview: the checks of a review that has one
// about the plan's name follow what is typed. The field stays the same one,
// so typing goes on.
func (m *NewMigration) nameTyped() {
	if m.step == 4 && !m.isBatchPlan() {
		m.render()
	}
	m.renderNav()
	m.relayout()
}

// reviewHeader is nwReviewHeader.
func (m *NewMigration) reviewHeader(checks []nwChk) {
	count := ui.Text(reviewCounts(checks), 12.5, ui.WeightSemibold, ui.ToneText)
	hide := nwCheck("Hide passed checks", m.issuesOnly, func(on bool) { m.issuesOnly = on; m.rerender() })
	save := ui.SecondaryButton("Save checklist", "", m.saveChecklist)
	save.Disabled = m.rechecking || m.savingChecks || m.busy
	rt := "Recheck"
	if m.rechecking {
		rt = "Checking..."
	}
	re := ui.SecondaryButton(rt, "", m.recheck)
	re.Disabled = m.rechecking || m.busy
	safe := m.safeFixes(checks)
	ft := "Fix all"
	if len(safe) > 0 {
		ft += " (" + strconv.Itoa(len(safe)) + ")"
	}
	fa := ui.SecondaryButton(ft, "", m.fixAll)
	fa.Disabled = len(safe) == 0 || m.locked() || m.vddkBusy || m.rechecking
	fa.Tooltip = "Review eligible fixes below. Snapshot removal still needs confirmation."
	fa.Hidden = !m.isBatchPlan()
	row := ui.HBox(6.3, count, ui.Spacer(), hide, save, re, fa)
	row.Align, row.Wrap, row.RowGap = ui.AlignCenter, true, 4.2
	m.add(row)
	var notes []string
	if len(safe) > 0 {
		var l []string
		for _, f := range safe {
			l = append(l, f.Label)
		}
		notes = append(notes, "Fix all: "+strings.Join(l, ", ")+".")
	} else if m.isBatchPlan() {
		for _, c := range checks {
			if c.S == "block" {
				notes = append(notes, "Use the controls beside each failed check.")
				break
			}
		}
	}
	scope := m.reviewScope()
	if m.recheckedAt != "" {
		scope += " Results checked again at " + m.recheckedAt + "."
	}
	for _, n := range append(notes, scope) {
		m.add(formHelp(n))
	}
	if m.checkMsg != "" {
		l := formHelp(m.checkMsg)
		if m.checkMsgBad {
			l.Tone = ui.ToneBad
		}
		m.add(l)
	}
}

// dashedBox is a box with a dashed line around it.
type dashedBox struct {
	ui.Box
	ink string
}

func (d *dashedBox) Paint(x *ui.Ctx, c ui.Canvas) {
	d.Box.Paint(x, c)
	ui.DashedBorder(c, d.Bounds, 7, 1, checkTint(x.Theme, ui.Hex(d.ink), ui.TwinText))
}

// foldLine is a summary of its own line: Details, opening a drawer.
func foldLine(open func()) ui.Widget {
	return ui.HBox(0, foldText("Details", 12, false, "#1f5fbf", open), ui.Spacer())
}

// checkRow is one check: its label, first sentence, Details and its fix.
func (m *NewMigration) checkRow(c nwChk) (out ui.Widget) {
	look := map[string][2]string{"block": {"#fdecec", "#8f2f2f"}, "warn": {"#fff4e2", "#8a5610"}, "ok": {"#e9f6ee", "#1d6b43"}}[c.S]
	if look[0] == "" {
		look = [2]string{"#f1f4f8", "#334156"}
	}
	label := bodyText(strings.ToUpper(nwCheckLabels[c.S]), 11, ui.WeightBold, look[1])
	label.Wrap, label.MinW = false, 34
	head, rest := nwCheckLine(c.T)
	full := c.T
	if c.More != "" {
		rest, full = c.More, c.More
	}
	text := bodyText(head, 12.5, ui.WeightNormal, look[1])
	ink := func(x *ui.Ctx) ui.Color { return checkTint(x.Theme, ui.Hex(look[1]), ui.TwinText) }
	label.ColorFn, text.ColorFn = ink, ink
	line := ui.HBox(7, label, grow(text))
	line.Align = ui.AlignCenter
	if fix := m.fixFor(c); fix != nil {
		if _, button := fix.(*ui.Button); button {
			line.Children = append(line.Children, fix)
		} else {
			defer func() {
				b := out.Base()
				if d, ok := out.(*dashedBox); ok {
					b = d.Children[0].Base()
				}
				b.Children = append(b.Children, fix)
			}()
		}
	}
	kids := []ui.Widget{line}
	if rest != "" {
		kids = append(kids, foldLine(func() {
			if m.ctx == nil {
				return
			}
			l := ui.Text(full, 12.5, ui.WeightNormal, ui.ToneText)
			l.Wrap = true
			ui.NewDrawer(nwCheckLabels[c.S]+": "+head, l).Open(m.ctx)
		}))
	}
	row := ui.VBox(4.2, kids...)
	row.StyleFn = func(x *ui.Ctx) ui.Style {
		st := ui.Style{Radius: 7, Background: checkTint(x.Theme, ui.Hex(look[0]), ui.TwinFill), Padding: ui.Insets{Top: 6 * x.Sp(), Right: 9 * x.Sp(), Bottom: 6 * x.Sp(), Left: 9 * x.Sp()}}
		return st
	}
	if c.S == "unknown" {
		// .nw-check.unknown: a dashed line around it.
		d := &dashedBox{ink: look[1]}
		d.Axis = ui.AxisColumn
		d.Children = []ui.Widget{row}
		return d
	}
	return row
}

// fixFor is the control beside a check (renderNwReview's per-check fixes).
func (m *NewMigration) fixFor(c nwChk) ui.Widget {
	step := map[string][2]string{"what": {"0", "Review source"}, "where": {"1", "Review destination"}, "how": {"2", "Review options"}, "when": {"3", "Review schedule"}}
	btn := func(t string, fn func()) *ui.Button { return ui.SecondaryButton(t, "", fn) }
	to := func(i int) func() { return func() { m.goStep(i) } }
	switch c.Fix {
	case "how":
		return btn("Review options", to(2))
	case "plan", "name":
		return ui.NewLinkButton("Review plan", func() { m.revealPlanField(c.Fix) })
	case "what", "when":
		s := step[c.Fix]
		i, _ := strconv.Atoi(s[0])
		return btn(s[1], to(i))
	case "where":
		if !m.isBatchPlan() {
			return btn("Review destination", to(1))
		}
		if strings.Contains(strings.ToLower(c.T), "switch") {
			return btn("Choose the switch in Where", func() { m.goStep(1); m.revealNetworks() })
		}
		label := "Open Where"
		if strings.HasPrefix(c.T, "Not enough space for") || strings.HasPrefix(c.T, "Little space for") {
			label = "Choose the folder in Where"
		} else if strings.HasPrefix(c.T, "Connect to") {
			label = "Connect in Where"
		}
		return btn(label, to(1))
	case "vlan":
		if c.Net == nil {
			return nil
		}
		if _, _, ok := m.oldVLAN(*c.Net); !ok {
			return nil
		}
		return ui.HBox(8, m.oldVLANButton(*c.Net), btn("Review destination", to(1)))
	case "plans":
		return btn("Show the migrations", func() {
			if m.OpenTool != nil {
				m.OpenTool("servers")
			}
		})
	case "sqlac":
		return sqClosingButton(func() *ui.Ctx { return m.ctx }, m.api, m.post, m.sqlClosing(), m.sq == nil || m.sq.Reading, func(err error) {
			if err != nil {
				m.reviewErr = err.Error()
				m.rerender()
				return
			}
			m.o().reading["sql"] = true
			m.loadSQL()
		})
	case "vcpass":
		return btn("Sign in again", to(0))
	case "reread":
		return btn("Read vCenter again", to(0))
	case "cutover":
		return btn("Change cutover actions in How", to(2))
	case "recheck":
		return btn("Check again", m.recheck)
	case "retry":
		return btn("Recheck", m.recheck)
	case "space":
		return btn("Production protection settings", func() {
			if m.OpenSettings != nil {
				m.OpenSettings("production")
			}
		})
	case "bitlocker":
		return btn("Save BitLocker keys", func() {
			for _, vm := range m.pickedVMs() {
				if hasTPM(vm) && m.GuestFor != nil {
					computer := vm.GuestHostName
					if computer == "" {
						computer = vm.IPAddress
					}
					if computer == "" {
						computer = vm.Name
					}
					m.GuestFor(vm.Name, computer)
					return
				}
			}
		})
	case "snapshots":
		b := btn("Remove snapshots on these VMs…", m.removeSnapshots)
		b.Disabled = m.locked()
		return b
	case "decrypt":
		n := 0
		for _, vm := range m.pickedVMs() {
			if nwDecryptable(vm) {
				n++
			}
		}
		b := btn("Decrypt "+plural(n, "VM")+"…", m.decrypt)
		b.Disabled = m.locked() || !m.st.VMware.CanPrepare
		return b
	case "vtpm":
		return m.vtpmFix()
	case "rdm":
		if c.VM == nil {
			return nil
		}
		id, name := c.VM.ID, c.VM.Name
		r := ui.HBox(8,
			btn("Leave them out and pass the LUN through", func() {
				pt := map[string]string{}
				if old := m.rdm[id]; old != nil && old.PT != nil {
					pt = old.PT
				}
				m.rdm[id] = &nwRdm{Mode: "leave", PT: pt}
				m.rerender()
			}),
			btn("Replicate it with the agent instead", func() {
				delete(m.picks, id)
				delete(m.rdm, id)
				for _, n := range m.rdmAgent {
					if n == name {
						m.rerender()
						return
					}
				}
				m.rdmAgent = append(m.rdmAgent, name)
				m.rerender()
			}))
		r.Wrap, r.RowGap = true, 6
		return r
	case "rdmleave":
		if c.VM == nil {
			return nil
		}
		vm := *c.VM
		ch := m.rdm[vm.ID]
		box := ui.VBox(6)
		for _, d := range nwPhysicalRdms(vm) {
			label := d.Label
			f := formInput("", 120)
			f.SetValue(ch.PT[label])
			f.OnChange = func(s string) {
				clean := strings.Map(func(r rune) rune {
					if r >= '0' && r <= '9' {
						return r
					}
					return -1
				}, s)
				if len(clean) > 4 {
					clean = clean[:4]
				}
				ch.PT[label] = clean
			}
			where := "this host"
			if m.remote() {
				where = m.node
				if where == "" {
					where = "the Hyper-V node"
				}
			}
			box.Children = append(box.Children, pageField("Host disk number for "+label+" (optional)", f), formHelp("The number Disk Management shows for the LUN on "+where+"."))
		}
		id := vm.ID
		box.Children = append(box.Children, ui.NewLinkButton("Choose again", func() { delete(m.rdm, id); m.rerender() }))
		return box
	case "rdmagent":
		if m.OpenTool == nil {
			return nil
		}
		return btn("Open Replicate servers", func() { m.OpenTool("replicate") })
	case "vtpmoff":
		return ui.NewLinkButton("Copy them while they run instead", func() {
			for _, vm := range m.pickedVMs() {
				delete(m.methods, vm.ID)
			}
			m.rerender()
		})
	}
	return nil
}

// vtpmFix is the VDDK folder and the copy-at-cutover choice.
func (m *NewMigration) vtpmFix() ui.Widget {
	f := formInput(`C:\VDDK\VMware-vix-disklib-8.0.3`, 0)
	f.SetValue(m.vddkFolder)
	f.OnChange = func(s string) { m.vddkFolder = s }
	note := formHelp("")
	browse := PathBrowse(m.api, m.Post, f, note, PathPick{Title: `Choose the folder you extracted the Windows VDDK download into (it holds bin\vixDiskLib.dll).`})
	st := "Check and save"
	if m.vddkBusy {
		st = "Checking…"
	}
	save := ui.SecondaryButton(st, "", m.vddkSave)
	save.Disabled = m.vddkBusy
	row := ui.HBox(8, grow(f), browse, save)
	row.Align = ui.AlignCenter
	kids := []ui.Widget{pageField("VDDK folder (copies them while they run)", row), formHelp("VMware does not let this application include VDDK: download VDDK 7.0.3, 8 or 9 for Windows from Broadcom, extract it on this computer and choose its folder. Saved for every copy, as in Help > Settings."), note}
	msg := m.vddkMsg
	if msg == "" && m.vddk != nil && m.vddk.Folder != "" && !m.vddk.Ready {
		msg = m.vddk.Message
	}
	if msg != "" {
		l := formHelp(msg)
		if !m.vddkReady() {
			l.Tone = ui.ToneBad
		}
		kids = append(kids, l)
	}
	cnt := 0
	for _, vm := range m.pickedVMs() {
		if nwNeedsOffline(vm) && m.methods[vm.ID] != "offline" {
			cnt++
		}
	}
	what := "these " + strconv.Itoa(cnt)
	them := "them"
	if cnt == 1 {
		what, them = "it", "it"
	}
	off := ui.SecondaryButton("Copy "+what+" at cutover, while shut down", "", func() {
		for _, vm := range m.pickedVMs() {
			if nwNeedsOffline(vm) {
				m.methods[vm.ID] = "offline"
			}
		}
		m.rerender()
	})
	or := ui.HBox(8, off, formHelp("Or take "+them+" out in What."))
	or.Align = ui.AlignCenter
	kids = append(kids, or)
	return ui.VBox(6, kids...)
}

// prepareConfirm is openMigrateDialog for /api/vmware/prepare.
func (m *NewMigration) prepareConfirm(title, button, alert string, paras, lines []string, understand string, body map[string]any, running string) {
	if m.ctx == nil {
		return
	}
	var kids []ui.Widget
	if alert != "" {
		a := ui.Text(alert, 12.5, ui.WeightSemibold, ui.ToneBad)
		a.Wrap = true
		nb := &NoteBox{Fill: ui.Hex("#fff1f0"), Line: ui.Hex("#f3b4ae"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
		nb.Children = []ui.Widget{a}
		kids = append(kids, nb)
	}
	for _, p := range paras {
		kids = append(kids, formHelp(p))
	}
	for _, l := range lines {
		kids = append(kids, ui.Text("• "+l, 12.5, ui.WeightNormal, ui.ToneText))
	}
	tick := typedAs(ui.NewConfirmTick(understand, nil), bodyExpected(body), "")
	var closeFn, failed func()
	status := newRefusalLine(m.ctx, m.api, m.post, func() { closeFn() })
	kids = append(kids, tick, status)
	run := ui.PrimaryButton(button, nil)
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer(title, ui.VBox(12, kids...), run, cancel).Confirm(640)
	tick.OnChange = func(on bool) { run.Disabled = !on; m.relayout() }
	cancel.OnClick = func() { closeFn() }
	run.OnClick = func() {
		if !tick.Checked {
			return
		}
		ready := confirmSending(d, tick, run, cancel)
		status.Clear()
		api := m.api
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 2*time.Minute)
			defer c()
			err := api.Post(ctx, "/api/vmware/prepare", body, nil)
			m.post(func() {
				ready()
				if err != nil {
					status.Show(err)
					failed()
					m.relayout()
					return
				}
				closeFn()
				m.st.VMware.Running, m.st.VMware.Action, m.st.VMware.Message = true, "prepare", running
				m.rerender()
			})
			m.load(false)
		}()
	}
	startConfirm(d, m.ctx, tick, run, false, &closeFn, &failed)
	m.lastConfirm = &planConfirmUI{tick: tick, run: run}
}

func nwCountText(n int) string {
	if n == 1 {
		return "1 VM"
	}
	return strconv.Itoa(n) + " VMs"
}

// removeSnapshots is nwRemoveSnapshots.
func (m *NewMigration) removeSnapshots() {
	var items []map[string]any
	var lines []string
	for _, vm := range m.pickedVMs() {
		if nwIsVMware(vm) && len(vm.Snapshots) > 0 {
			items = append(items, map[string]any{"vmId": vm.ID, "steps": map[string]bool{"snapshots": true, "shutdown": false, "removeTpm": false, "decrypt": false}})
			lines = append(lines, vm.Name+": "+plural(len(vm.Snapshots), "snapshot"))
		}
	}
	if len(items) == 0 {
		return
	}
	label := nwCountText(len(items))
	m.prepareConfirm("Remove snapshots on "+label, "Remove snapshots on "+label,
		"Removing snapshots merges them into the disks; the VMs keep running. You cannot go back to a removed snapshot.",
		[]string{"vSphere does this on one VM after another and saves each VM's settings first. When it finishes, the inventory is read again."},
		lines, "I understand every snapshot of "+label+" is removed in vSphere",
		map[string]any{"items": items, "confirm": label}, "Removing snapshots on "+label+", one at a time.")
}

// decrypt is nwDecrypt.
func (m *NewMigration) decrypt() {
	if m.locked() {
		return
	}
	var items []map[string]any
	var lines, noTools []string
	bytes, tpm := 0.0, 0
	for _, vm := range m.pickedVMs() {
		if !nwDecryptable(vm) {
			continue
		}
		st := map[string]bool{"snapshots": len(vm.Snapshots) > 0 || vm.ConsolidationNeeded, "shutdown": vm.PowerState == "poweredOn", "removeTpm": vm.VTPM, "decrypt": true}
		items = append(items, map[string]any{"vmId": vm.ID, "steps": st})
		var bits []string
		if st["snapshots"] {
			bits = append(bits, "delete "+plural(len(vm.Snapshots), "snapshot"))
		}
		if st["shutdown"] {
			bits = append(bits, "shut down")
			if !vm.ToolsRunning {
				noTools = append(noTools, vm.Name)
			}
		}
		if st["removeTpm"] {
			bits = append(bits, "remove the virtual TPM")
			tpm++
		}
		bits = append(bits, "decrypt")
		n, size := 0, 0.0
		for _, d := range vm.Disks {
			if d.Encrypted {
				n++
				size += d.Bytes
			}
		}
		bytes += size
		sz := ""
		if size > 0 {
			sz = ", " + BytesShort(size)
		}
		lines = append(lines, vm.Name+": "+strings.Join(bits, ", ")+" ("+plural(n, "encrypted disk")+sz+")")
	}
	if len(items) == 0 {
		return
	}
	label := plural(len(items), "VM")
	paras := []string{
		"Decrypting turns off vSphere VM Encryption, so the disks can be copied to Hyper-V like any other disk. vSphere does it on one VM after another; each VM's settings are saved first.",
		"Each VM is shut down through VMware Tools (never forced) and stays off afterwards: vSphere decrypts only a powered-off VM. Start it again in vSphere when its decryption is done if it must keep running until the cutover; the copies work either way.",
		"vSphere rewrites every encrypted disk in place, so it takes about as long as copying them: " + BytesShort(bytes) + " here, often 10 to 30 minutes per 100 GB depending on the storage. The key provider must be online, and the VM storage policy must then be one without encryption.",
		"Progress shows under the checks. Stop skips the VMs not started yet; a VM being decrypted always finishes.",
	}
	if n := len(noTools); n > 0 {
		paras = append(paras, "VMware Tools is not running in "+strings.Join(noTools, ", ")+", so "+nwIt(n, "it", "they")+" cannot be shut down cleanly: shut "+nwIt(n, "it", "them")+" down from inside the guest first, or "+nwIt(n, "it", "they")+" will fail and the rest go on.")
	}
	alert := ""
	if tpm > 0 {
		alert = "Removing the virtual TPM: if Windows uses BitLocker with the TPM, it asks for the recovery key at the next start. Make sure you have the recovery keys (or BitLocker is suspended) before you go on."
	}
	m.prepareConfirm("Decrypt "+label, "Decrypt "+label, alert, paras, lines,
		"I understand: "+nwIt(len(items), "this VM is", "these VMs are")+" shut down and decrypted, which takes a while",
		map[string]any{"items": items, "confirm": nwCountText(len(items))}, "Decrypting "+label+", one at a time.")
}

// saveChecklist is nwSaveChecklist: only the review text is exported.
func (m *NewMigration) saveChecklist() {
	if m.step != 4 || m.savingChecks || m.rechecking || m.busy {
		return
	}
	checks := m.reviewChecks()
	name := m.planName()
	if m.srvEnd() {
		name = m.srvPlanSummary()
	} else if !m.isBatchPlan() {
		name = m.taskPlan().Name
	}
	if name == "" {
		name = "New migration"
	}
	lines := []string{"Migration readiness", m.Now().UTC().Format(time.RFC3339), "Plan   " + name,
		"What   " + m.taskSummary(0), "Where   " + m.taskSummary(1), "How   " + m.taskSummary(2), m.reviewScope(), reviewCounts(checks), ""}
	labels := map[string]string{"block": "Error", "warn": "Warning", "unknown": "Not checked", "ok": "Passed"}
	for _, c := range checks {
		lines = append(lines, labels[c.S]+"   "+c.T, "")
	}
	m.savingChecks, m.checkMsg = true, ""
	m.rerender()
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var out struct {
			Path      string `json:"path"`
			Cancelled bool   `json:"cancelled"`
		}
		err := api.Post(ctx, "/api/savetext", map[string]any{"name": "Migration readiness", "text": strings.Join(lines, "\r\n")}, &out)
		m.post(func() {
			m.savingChecks = false
			switch {
			case err != nil:
				m.checkMsg, m.checkMsgBad = err.Error(), true
			case out.Cancelled:
			default:
				p := out.Path
				if p == "" {
					p = "the selected file"
				}
				m.checkMsg, m.checkMsgBad = "Checklist saved to "+p+".", false
			}
			m.rerender()
		})
	}()
}

// recheck is nwRecheck: the plans, switches and state read again.
func (m *NewMigration) recheck() {
	if m.step != 4 || m.busy || m.rechecking {
		return
	}
	if m.srvEnd() {
		m.srvRecheck()
		return
	}
	m.rechecking, m.reviewErr, m.recheckedAt, m.confirmed = true, "", "", false
	m.hostNotRead = ""
	m.sqFolder, m.srcHosts, m.spare = nil, nil, nil
	m.rerender()
	if !m.isBatchPlan() {
		m.asLoad(func(err error) {
			m.rechecking = false
			if err != nil {
				m.reviewErr = "Could not refresh the server list. Recheck before starting."
				return
			}
			m.recheckedAt = clockOf(m.Now(), true)
			m.load(false)
		})
		return
	}
	m.vddkLoad(true)
	api := m.api
	// The new host's switches, free space and nodes come from its last read,
	// so a Recheck reads it again.
	host, user, name := "", "", m.hvrName()
	if h := m.hvr(); h != nil && m.remote() {
		host, user = h.Host, h.User
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var ps struct {
			PlansState
			Switches []NwSwitch `json:"switches"`
		}
		msg := ""
		var st NwState
		if err := api.Get(ctx, "/api/plans?switches=1", &ps); err != nil {
			msg = "Could not refresh the migration plans. Recheck before starting."
		}
		notRead, read := "", false
		if msg == "" && host != "" {
			if err := api.Post(ctx, "/api/hvremote/connect", map[string]any{"host": host, "user": user, "password": ""}, nil); err != nil {
				notRead = name + " was not read again, so its switches and free space are from its last read. " + err.Error()
			}
		}
		for until := time.Now().Add(5 * time.Minute); msg == ""; time.Sleep(time.Second) {
			ask, done := context.WithTimeout(context.Background(), 60*time.Second)
			st = NwState{}
			err := api.Get(ask, "/api/state", &st)
			done()
			if err != nil {
				msg = "Could not refresh the application state. Recheck before starting."
				break
			}
			v := st.VMware
			read = true
			if host != "" && notRead == "" {
				if v.Running && v.Action == "hvconnect" && time.Now().Before(until) {
					continue
				}
				if r := v.HvRemote; r == nil || r.Failed || !r.Connected || r.Info == nil {
					msg = name + " could not be read again."
					if r != nil && r.Message != "" {
						msg += " " + r.Message
					}
					msg += " Recheck before starting."
				}
			}
			break
		}
		m.post(func() {
			m.rechecking, m.reviewErr, m.hostNotRead = false, msg, notRead
			if read {
				p := ps.PlansState
				m.plans, m.switches, m.switchesGot, m.st, m.stRead = &p, ps.Switches, true, st, true
			}
			if msg == "" {
				m.recheckedAt = clockOf(m.Now(), true)
			}
			m.rerender()
		})
	}()
}

// startAsk is nwStartAsk: the prompt style asks in a window first.
func (m *NewMigration) startAsk() {
	if m.srvEnd() {
		m.srvStartAsk()
		return
	}
	if !m.isBatchPlan() {
		if m.busy || m.whyNot(4) != "" {
			return
		}
		cfmAsk(m.ctx, "Create plan "+m.taskPlan().Name, []string{"Start saves this plan in Jobs so you can run, monitor and manage it there.", m.taskNames()}, "Start", m.startTask)
		return
	}
	if m.busy || m.reviewWhy() != "" {
		return
	}
	if m.confirmStyle() != "prompt" || m.ctx == nil {
		m.start()
		return
	}
	names := nwNames(m.pickedVMs())
	cfmAskAlways(m.ctx, "Start "+m.planName(), []string{
		"Start saves the network map and waves, creates the migration and schedules the timed cutovers. Copies only read the VMs; nothing is shut down until a cutover.",
		nwIt(len(m.pickedVMs()), "This changes: ", "This changes all "+strconv.Itoa(len(m.pickedVMs()))+": ") + names + ".",
	}, "Start", m.start)
}

// startSettings is nwStart's settings.
func (m *NewMigration) startSettings(picked []NwVM) map[string]any {
	o := m.opts
	vmw := m.invType() == "vmware"
	keepID := o.KeepIdentity && m.identityFits() > 0
	s := map[string]any{
		"syncMinutes": o.SyncMinutes, "concurrency": o.Concurrency,
		"copyRoot": strings.TrimSpace(m.copyRoot), "vmFolder": strings.TrimSpace(m.vmFolder),
		"testSwitch": o.TestSwitch, "keepMac": o.KeepMac, "newIdentity": !keepID, "keepIdentity": keepID,
		"keepTimeSync": !o.TimeSyncOff, "trustRoleCBT": !o.RoleFullRead, "skipRoleGate": !o.RoleGate,
		"startVms": o.StartVMs, "cluster": m.cluster, "quiesce": vmw && o.Quiesce,
		"disconnectSource": vmw && o.DisconnectSource, "keepSourceName": !o.MarkSource,
		"renameAfterHours": 0, "ejectMedia": vmw && o.EjectMedia,
		"fixUp":        (vmw || m.invType() == "hyperv") && o.StartVMs && o.FixUp,
		"fixUpOffline": !o.NoFixUpOffline,
		"throttle":     map[string]any{"businessMbps": nwNum(o.BizMbps), "limitMbps": nwNum(o.OffMbps), "businessStart": o.BizStart, "businessEnd": o.BizEnd},
	}
	if o.MarkSource {
		s["renameAfterHours"] = o.RenameAfterHours
	}
	if o.WaveConc > 0 {
		conc := o.WaveConc
		if o.Concurrency < conc {
			conc = o.Concurrency
		}
		var waves []map[string]any
		seen := map[int]bool{}
		for _, vm := range picked {
			w := m.waveOf(vm.ID)
			if !seen[w] {
				seen[w] = true
				waves = append(waves, map[string]any{"wave": w, "concurrency": conc, "throttle": map[string]any{"limitMbps": 0, "businessMbps": 0, "businessStart": 0, "businessEnd": 0}})
			}
		}
		s["waves"] = waves
	}
	if m.startMode == "at" {
		if at, ok := parseLocal(m.startAt, time.Local); ok {
			s["startAt"] = at.UTC().Format(time.RFC3339)
		}
	}
	if m.remote() {
		s["remoteHost"], s["node"] = "", m.node
		if h := m.hvr(); h != nil {
			s["remoteHost"] = h.Host
		}
	}
	if m.cx != nil {
		if cs := m.cx.Settings(m.pickedInv()); !cs.Empty && cs.Error == "" {
			s["cutoverActions"] = cs
		}
	}
	return s
}

// planForStart is vmPlan with the network map and waves nwStart saves.
func (m *NewMigration) planForStart(picked []NwVM) map[string]any {
	if m.planRaw == nil {
		return nil
	}
	b, _ := json.Marshal(m.planRaw)
	var p map[string]any
	_ = readJSON(b, &p)
	nets := jvList(p["networks"])
	for _, n := range m.networks() {
		mp := m.mapOf(n)
		var e map[string]any
		for _, x := range nets {
			if xm, ok := x.(map[string]any); ok && xm["source"] == n.Name {
				e = xm
			}
		}
		if e == nil {
			e = map[string]any{"source": n.Name, "sourceVlan": n.VLAN, "targetName": "", "targetVlan": ""}
			nets = append(nets, e)
		}
		e["targetName"], e["targetVlan"] = mp.Sw, strings.TrimSpace(mp.VLAN)
		setNotConnected(e, mp.Set && mp.Sw == "")
	}
	p["networks"] = nets
	vms := jvList(p["vms"])
	for _, vm := range picked {
		w := m.waveOf(vm.ID)
		var e map[string]any
		for _, x := range vms {
			if xm, ok := x.(map[string]any); ok && xm["id"] == vm.ID {
				e = xm
			}
		}
		if e == nil {
			e = map[string]any{"id": vm.ID, "name": vm.Name, "wave": 0, "hold": false, "exclude": false, "notes": ""}
			vms = append(vms, e)
		}
		ew, _ := e["wave"].(float64)
		if iw, ok := e["wave"].(int); ok {
			ew = float64(iw)
		}
		if int(ew) != w || e["hold"] == true || e["exclude"] == true {
			e["wave"], e["hold"], e["exclude"], e["manual"] = w, false, false, true
		}
	}
	p["vms"] = vms
	return p
}

// start is nwStart: save the map and waves, create the plan, schedule the
// timed cutovers.
func (m *NewMigration) start() {
	if m.busy || m.reviewWhy() != "" {
		return
	}
	picked := m.pickedVMs()
	var ids []string
	for _, vm := range picked {
		ids = append(ids, vm.ID)
	}
	settings := m.startSettings(picked)
	plan := m.planForStart(picked)
	name := m.planName()
	methods := map[string]string{}
	for _, vm := range m.offlineVMs() {
		methods[vm.ID] = "offline"
	}
	rdms := map[string]any{}
	for _, vm := range picked {
		c := m.rdm[vm.ID]
		if c == nil || c.Mode != "leave" || len(nwPhysicalRdms(vm)) == 0 {
			continue
		}
		pt := map[string]int{}
		for l, v := range c.PT {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				pt[l] = n
			}
		}
		rdms[vm.ID] = map[string]any{"mode": "leave", "passThrough": pt}
	}
	sizes := map[string]*VMSize{}
	for _, vm := range picked {
		if s := m.sizes[vm.ID]; s != nil {
			sizes[vm.ID] = s
		}
	}
	type timed struct {
		wave int
		ids  []string
		at   string
	}
	var cuts []timed
	for _, w := range m.waveList() {
		c := m.cut[w]
		if c == nil || c.Mode != "at" {
			continue
		}
		at, ok := parseLocal(c.At, time.Local)
		if !ok {
			continue
		}
		t := timed{wave: w, at: at.UTC().Format(time.RFC3339)}
		for _, vm := range picked {
			if m.waveOf(vm.ID) == w {
				t.ids = append(t.ids, vm.ID)
			}
		}
		cuts = append(cuts, t)
	}
	m.busy, m.errText = true, ""
	m.renderNav()
	m.relayout()
	api := m.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		fail := func(t string) {
			m.post(func() {
				m.busy, m.errText = false, t
				m.rerender()
			})
		}
		if plan != nil {
			var out struct {
				Plan json.RawMessage `json:"plan"`
			}
			if err := api.Post(ctx, "/api/vmware/plan", map[string]any{"plan": plan}, &out); err != nil {
				fail("The network map and waves were not saved: " + err.Error())
				return
			}
			m.post(func() { m.setPlan(out.Plan) })
		}
		var created struct {
			ID string `json:"id"`
		}
		body := map[string]any{"action": "create", "name": name, "settings": settings, "vmIds": ids, "methods": methods, "rdms": rdms, "sizes": sizes}
		if err := api.Post(ctx, "/api/plans", body, &created); err != nil {
			fail(err.Error())
			return
		}
		var errs []string
		for _, c := range cuts {
			if err := api.Post(ctx, "/api/plans", map[string]any{"action": "cutover", "id": created.ID, "vmIds": c.ids, "at": c.at, "confirm": name}, nil); err != nil {
				errs = append(errs, fmt.Sprintf("the cutover of wave %d was not scheduled: %s", c.wave, err.Error()))
			}
		}
		m.post(func() {
			m.busy, m.planID = false, created.ID
			m.errText = ""
			if len(errs) > 0 {
				m.errText = "Created, but " + strings.Join(errs, " ")
			}
			m.step, m.reached = 5, 5
			m.draftDone()
			m.load(true)
			m.rerender()
		})
	}()
}

// pfVMs is the picked VMs as the optional checks read them, the ones whose
// name suggests a domain controller or SQL Server first.
func (m *NewMigration) pfVMs() []PfVM {
	var likely, rest []PfVM
	for _, vm := range m.pickedVMs() {
		comp := vm.GuestHostName
		if comp == "" {
			comp = vm.IPAddress
		}
		v := PfVM{ID: vm.ID, Name: vm.Name, Source: vm.Source, Computer: comp, Windows: PfWindows(vm.GuestOSRunning, vm.GuestOS, vm.GuestID, vm.Template), Preflight: vm.Preflight, Readiness: nwReadiness(vm).Findings}
		if !v.Windows {
			continue
		}
		if PfLikely(v) != "" {
			likely = append(likely, v)
		} else {
			rest = append(rest, v)
		}
	}
	return append(likely, rest...)
}

// preflightRow is the page's Optional: check domain controllers and SQL
// Servers first fold, as a line whose button opens the checks in a right-side
// drawer (rule 330).
func (m *NewMigration) preflightRow() {
	vms := m.pfVMs()
	if len(vms) == 0 {
		return
	}
	likelyOpen := false
	for _, v := range vms {
		if v.Preflight == nil && PfLikely(v) != "" {
			likelyOpen = true
		}
	}
	open := foldText(m.preflightTitle(), 13, true, "#1b2942", m.openPreflight)
	row := ui.VBox(4, ui.HBox(0, open, ui.Spacer()))
	row.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Top: 4, Bottom: 4}} }
	if likelyOpen {
		row.Children = append(row.Children, mpNote("Some VMs are named like a domain controller or SQL Server and were not checked yet.", ui.ToneWarn))
	}
	m.add(row)
}

// preflightTitle is the fold's name, with how many VMs were checked.
func (m *NewMigration) preflightTitle() string {
	vms, checked := m.pfVMs(), 0
	for _, v := range vms {
		if v.Preflight != nil {
			checked++
		}
	}
	return "Optional: check domain controllers and SQL Servers first (" + plural(checked, "VM") + " of " + strconv.Itoa(len(vms)) + " checked)"
}

func (m *NewMigration) openPreflight() {
	if m.ctx == nil {
		return
	}
	state := func() (PfState, SignInState) {
		return m.st.VMware.Preflight, SignInState{ComputerName: m.st.ComputerName, SignedInAccount: m.st.SignedInAccount}
	}
	m.pf = NewPreflightPanel(m.api, m.post, m.pfVMs(), state, m.relayout, m.Now)
	d := ui.NewDrawer(m.preflightTitle(), m.pf)
	d.Kind = ui.DrawerFold
	d.OnClose = func() { m.pf = nil; m.rerender() }
	m.pfClose = d.Open(m.ctx)
}

// revealNetworks shows Where's first switch and puts the keyboard there:
// the networks stand at the bottom of that page.
func (m *NewMigration) revealNetworks() {
	if m.ctx == nil {
		return
	}
	m.scroll.Layout(m.ctx, m.scroll.Bounds)
	var sel ui.Widget
	ui.Walk(m.scroll, func(w ui.Widget) bool {
		if s, ok := w.(*ui.Select); ok && sel == nil && strings.HasPrefix(s.Label, "Switch for ") {
			sel = s
		}
		return sel == nil
	})
	if sel == nil {
		return
	}
	b := sel.Base().Bounds
	mid := b.Y - m.scroll.Bounds.Y + m.scroll.Offset - (m.scroll.Bounds.H-b.H)/2
	m.scroll.ScrollTo(m.ctx, math.Max(0, mid), math.Max(0, mid)+m.scroll.Bounds.H)
	m.ctx.Focus(sel)
	m.relayout()
}

// revealPlanField is nwReviewLink's Review plan: focus the plan's name or
// its picker and scroll it into view.
func (m *NewMigration) revealPlanField(fix string) {
	if m.ctx == nil {
		return
	}
	var w ui.Widget
	if m.srvEnd() {
		if fix == "name" {
			w = m.srv().w.planName
		} else if m.srv().w.planPick != nil {
			w = m.srv().w.planPick
		}
	} else if fix == "name" && m.nameF != nil {
		w = m.nameF
	}
	if w == nil {
		return
	}
	b := w.Base().Bounds
	top := b.Y - m.scroll.Bounds.Y + m.scroll.Offset
	m.scroll.ScrollTo(m.ctx, top-12, top+b.H+12)
	m.ctx.Focus(w)
	m.relayout()
}

// oldNameText is nwOldNameText: what happens to the old VM's name.
func oldNameText(o nwOpts) string {
	switch {
	case !o.MarkSource:
		return ", old VM keeps its name"
	case o.RenameAfterHours > 0:
		return ", old VM renamed MIGRATED " + RenameWindowText(o.RenameAfterHours) + " after cutover"
	}
	return ", old VM renamed MIGRATED after cutover"
}

// sizesText is Review's line "Size on Hyper-V": the changed sizes (rule 622).
func (m *NewMigration) sizesText(picked []NwVM) string {
	var out []string
	n := 0
	for _, vm := range picked {
		s := m.sizes[vm.ID]
		if s == nil {
			continue
		}
		if n++; n <= 6 {
			out = append(out, vm.Name+": "+sizeTextWas(s, nwSizeOf(vm).Dynamic))
		}
	}
	if n == 0 {
		return ""
	}
	text := strings.Join(out, "; ")
	if n > 6 {
		text += "; and " + plural(n-6, "more VM")
	}
	if n < len(picked) {
		text += ". The others stay as they are now"
	}
	return text + "."
}

// wholeReadText is Review's sentence about the VMs that Hyper-V keeps no
// change tracking for: it needs configuration version 6.2.
func wholeReadText(picked []NwVM, methods map[string]string) string {
	used := func(vm NwVM) float64 {
		if vm.UsedBytes > 0 {
			return vm.UsedBytes
		}
		return vm.ProvisionedBytes
	}
	var names []string
	var big NwVM
	for _, vm := range picked {
		n := leadingFloat(vm.ConfigVersion)
		if vm.Source != "hyperv" || n <= 0 || n >= 6.2 || methods[vm.ID] == "offline" {
			continue
		}
		if len(names) == 0 || used(vm) > used(big) {
			big = vm
		}
		names = append(names, vm.Name)
	}
	if len(names) == 0 {
		return ""
	}
	one := len(names)
	return strings.Join(names, ", ") + ": Hyper-V keeps no change tracking for " + nwIt(one, "this VM", "these VMs") +
		" (that needs Windows Server 2016 or later), so every sync and the final copy at the cutover read the whole disks. " +
		nwIt(one, "It is", "Each one is") + " off for that long: at 100 MB a second about " +
		mpDuration(math.Max(60, math.Round(used(big)/1e8))) + " for " + big.Name + " (" + BytesShort(used(big)) +
		"), plus the checks and the start. Plan the cutover in a maintenance window."
}

// leadingFloat is the page's parseFloat; 0 without a number.
func leadingFloat(s string) float64 {
	s = strings.TrimSpace(s)
	for i := len(s); i > 0; i-- {
		if n, err := strconv.ParseFloat(s[:i], 64); err == nil {
			return n
		}
	}
	return 0
}
