package main

import (
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Compare the nodes side by side (rule 192). Built from every computer's
// facts the checks read, existing members included, so no cell is blank
// because a check only reported a difference. Adapters are matched by what
// they do (the cluster network they sit on, iSCSI, management, live
// migration, switch member, spare), never by the new node's port names. A
// value that could not be read says why. Cells that differ from most
// computers are marked, with the step that fixes it where one exists.

// hvCmpView is the comparison sent to the page in the check record.
type hvCmpView struct {
	At        time.Time     `json:"at"`
	Computers []hvCmpColumn `json:"computers"`
	Groups    []hvCmpGroup  `json:"groups"`
	Notes     []string      `json:"notes,omitempty"`
}

type hvCmpColumn struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Existing bool   `json:"existing"`
	Reached  bool   `json:"reached"`
	Error    string `json:"error,omitempty"`
}

type hvCmpGroup struct {
	Title string     `json:"title"`
	Rows  []hvCmpRow `json:"rows"`
}

type hvCmpRow struct {
	Label string      `json:"label"`
	Cells []hvCmpCell `json:"cells"`
}

// hvCmpCell is one computer's value. Missing is the reason it has none;
// Differs marks a value unlike most computers'; FixID and Node name the fix
// (a hvCheckFix) when a step can make it match, Expected the value most
// computers have.
type hvCmpCell struct {
	Value    string `json:"value,omitempty"`
	Missing  string `json:"missing,omitempty"`
	Differs  bool   `json:"differs,omitempty"`
	FixID    string `json:"fixId,omitempty"`
	Node     string `json:"node,omitempty"`
	Expected string `json:"expected,omitempty"`
	// same is what is compared (a value's parts that should match); empty
	// cells are not compared.
	same string
}

// hvCmpPolicyNames are mpclaim's and MSDSM's policy codes in words.
var hvCmpPolicyNames = map[string]string{
	"FOO": "Fail Over Only", "RR": "Round Robin", "RRWS": "Round Robin with Subset",
	"LQD": "Least Queue Depth", "WP": "Weighted Paths", "LB": "Least Blocks", "NONE": "Windows' default",
}

func hvCmpPolicy(code string) string {
	code = strings.TrimSpace(code)
	if name, ok := hvCmpPolicyNames[strings.ToUpper(code)]; ok {
		return name
	}
	return code
}

// hvCmpMPIODisk is one MPIO disk in words: "Microsoft DSM, Round Robin with
// Subset, 4 paths (2 Active/Optimized, 2 Active/Unoptimized)".
func hvCmpMPIODisk(d hvCheckMPIODisk) string {
	parts := []string{}
	if dsm := strings.TrimSpace(d.DSM); dsm != "" {
		parts = append(parts, dsm)
	}
	if d.Policy != "" {
		parts = append(parts, hvCmpPolicy(d.Policy))
	}
	paths := d.Paths
	if paths == 0 {
		paths = len(d.States)
	}
	text := fmt.Sprintf("%d path", paths)
	if paths != 1 {
		text += "s"
	}
	if states := hvCmpCountStates(d.States); states != "" {
		text += " (" + states + ")"
	}
	parts = append(parts, text)
	return strings.Join(parts, ", ")
}

func hvCmpCountStates(states []string) string {
	counts, order := map[string]int{}, []string{}
	for _, state := range states {
		state = strings.TrimSpace(state)
		if state == "" {
			continue
		}
		if counts[state] == 0 {
			order = append(order, state)
		}
		counts[state]++
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := strings.Contains(order[i], "Unoptimized"), strings.Contains(order[j], "Unoptimized")
		if a != b {
			return !a
		}
		return order[i] < order[j]
	})
	out := []string{}
	for _, state := range order {
		out = append(out, fmt.Sprintf("%d %s", counts[state], state))
	}
	return strings.Join(out, ", ")
}

// hvCmpNetwork is an address's network ("10.1.2.0/24") and its prefix.
func hvCmpNetwork(cidr string) (string, int) {
	ip, network, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil || ip.To4() == nil {
		return "", 0
	}
	ones, _ := network.Mask.Size()
	return network.String(), ones
}

var hvCmpMigrationName = regexp.MustCompile(`(?i)migrat|(^|[^a-z])lm([^a-z]|\d|$)|vmotion`)

// hvCmpAdapter is an adapter with the role it was given.
type hvCmpAdapter struct {
	role string
	nic  hvCheckNIC
	host bool
}

// hvCmpRoles gives every adapter of one computer its role.
func hvCmpRoles(facts *hvCheckNode, cluster *hvCheckCluster) []hvCmpAdapter {
	initiators := map[string]bool{}
	for _, s := range facts.ISCSI.Sessions {
		initiators[s.InitiatorIP] = true
	}
	for _, l := range facts.ISCSI.Logins {
		initiators[l.InitiatorIP] = true
	}
	clusterNet := map[string]string{}
	if cluster != nil {
		for _, n := range cluster.Networks {
			if n.Address != "" && n.Name != "" {
				clusterNet[n.Address] = n.Name
			}
		}
	}
	migration := map[string]bool{}
	if facts.Host != nil {
		for _, subnet := range facts.Host.Networks {
			if network, _ := hvCmpNetwork(subnet); network != "" {
				migration[network] = true
			}
		}
	}
	firstIP := func(n hvCheckNIC) (string, string) {
		for _, ip := range n.IPs {
			if network, _ := hvCmpNetwork(ip); network != "" {
				return strings.SplitN(ip, "/", 2)[0], network
			}
		}
		return "", ""
	}
	out := []hvCmpAdapter{}
	iscsi := []hvCmpAdapter{}
	members := map[string][]hvCheckNIC{}
	switchOrder := []string{}
	spares := []hvCheckNIC{}
	for _, n := range facts.Adapters {
		ip, network := firstIP(n)
		switch {
		case n.Switch != "" || n.SwitchBound:
			name := n.Switch
			if name == "" {
				name = "a virtual switch"
			}
			if _, ok := members[name]; !ok {
				switchOrder = append(switchOrder, name)
			}
			members[name] = append(members[name], n)
		case ip != "" && clusterNet[strings.SplitN(network, "/", 2)[0]] != "":
			out = append(out, hvCmpAdapter{role: clusterNet[strings.SplitN(network, "/", 2)[0]], nic: n})
		case ip != "" && initiators[ip]:
			iscsi = append(iscsi, hvCmpAdapter{nic: n})
		case ip != "" && n.Gateway:
			out = append(out, hvCmpAdapter{role: "Management", nic: n})
		case ip != "" && (migration[network] || hvCmpMigrationName.MatchString(n.Name)):
			out = append(out, hvCmpAdapter{role: "Live migration", nic: n})
		case ip != "":
			out = append(out, hvCmpAdapter{role: "Network " + network, nic: n})
		default:
			spares = append(spares, n)
		}
	}
	sort.SliceStable(iscsi, func(i, j int) bool {
		_, a := firstIP(iscsi[i].nic)
		_, b := firstIP(iscsi[j].nic)
		return hvCmpIPLess(a, b)
	})
	for index, a := range iscsi {
		a.role = "iSCSI-" + string(rune('A'+index%26))
		out = append(out, a)
	}
	for _, name := range switchOrder {
		list := members[name]
		sort.SliceStable(list, func(i, j int) bool { return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name) })
		for index, n := range list {
			out = append(out, hvCmpAdapter{role: fmt.Sprintf("%s member %d", name, index+1), nic: n})
		}
	}
	sort.SliceStable(spares, func(i, j int) bool { return strings.ToLower(spares[i].Name) < strings.ToLower(spares[j].Name) })
	spare := 0
	for _, n := range spares {
		if hvCmpMigrationName.MatchString(n.Name) {
			out = append(out, hvCmpAdapter{role: "Spare live migration port", nic: n})
			continue
		}
		spare++
		out = append(out, hvCmpAdapter{role: fmt.Sprintf("Spare port %d", spare), nic: n})
	}
	for _, n := range facts.HostNICs {
		role := "Host adapter " + n.Name
		if n.Gateway || (facts.Reach.Adapter != "" && strings.Contains(strings.ToLower(facts.Reach.Adapter), strings.ToLower(n.Name))) {
			role = "Management host adapter"
		} else if _, network := firstIP(n); network != "" && clusterNet[strings.SplitN(network, "/", 2)[0]] != "" {
			role = clusterNet[strings.SplitN(network, "/", 2)[0]] + " host adapter"
		}
		out = append(out, hvCmpAdapter{role: role, nic: n, host: true})
	}
	seen := map[string]int{}
	for index := range out {
		seen[out[index].role]++
		if count := seen[out[index].role]; count > 1 {
			out[index].role = fmt.Sprintf("%s %d", out[index].role, count)
		}
	}
	return out
}

func hvCmpIPLess(a, b string) bool {
	x, y := net.ParseIP(strings.SplitN(a, "/", 2)[0]).To4(), net.ParseIP(strings.SplitN(b, "/", 2)[0]).To4()
	if x == nil || y == nil {
		return a < b
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	return false
}

// hvCmpNICText is an adapter as the table shows it, and the parts that
// should match on every computer (name, speed, MTU, VLAN, prefix).
func hvCmpNICText(a hvCmpAdapter) (string, string) {
	n := a.nic
	parts := []string{n.Name}
	if n.MAC != "" {
		parts = append(parts, n.MAC)
	}
	prefix := 0
	if len(n.IPs) > 0 {
		addresses := []string{}
		for _, ip := range n.IPs {
			addresses = append(addresses, ipMaskText(ip))
			if _, p := hvCmpNetwork(ip); p > 0 && prefix == 0 {
				prefix = p
			}
		}
		parts = append(parts, strings.Join(addresses, ", "))
	} else if len(n.APIPA) > 0 {
		parts = append(parts, "APIPA "+strings.Join(n.APIPA, ", "))
	} else if !a.host && a.nic.Switch == "" && !a.nic.SwitchBound {
		parts = append(parts, "no address")
	}
	if n.DHCP {
		parts = append(parts, "DHCP")
	}
	if n.SpeedMb > 0 {
		parts = append(parts, hvCmpSpeed(n.SpeedMb))
	}
	mtu := "MTU not read"
	if n.MTU > 0 {
		mtu = "MTU " + strconv.Itoa(n.MTU)
	}
	parts = append(parts, mtu)
	vlan := "untagged"
	if n.VLAN > 0 {
		vlan = "VLAN " + strconv.Itoa(n.VLAN)
	}
	parts = append(parts, vlan)
	if n.Status != "" && !strings.EqualFold(n.Status, "Up") {
		parts = append(parts, n.Status)
	}
	same := fmt.Sprintf("%s|%d|%d|%d|%d|%v", strings.ToLower(n.Name), n.SpeedMb, n.MTU, n.VLAN, prefix, n.DHCP)
	return strings.Join(parts, " · "), same
}

func hvCmpSpeed(mb int) string {
	if mb >= 1000 {
		return strconv.Itoa(mb/1000) + " Gb/s"
	}
	return strconv.Itoa(mb) + " Mb/s"
}

// hvCmpMissing is why a computer has no value for something.
func hvCmpMissing(facts *hvCheckNode, what string, keywords ...string) string {
	for _, warning := range facts.Warnings {
		for _, keyword := range keywords {
			if strings.Contains(strings.ToLower(warning), strings.ToLower(keyword)) {
				return "Not read: " + warning
			}
		}
	}
	return "Not read: the computer gave no " + what
}

// hvCheckCompare builds the comparison from what the checks read.
func hvCheckCompare(in *hvCheckInput) *hvCmpView {
	view := &hvCmpView{At: in.Now}
	names := in.computers()
	if len(names) == 0 {
		return nil
	}
	facts := make([]*hvCheckNode, len(names))
	plan := map[string]bool{}
	for _, node := range in.planNodes() {
		plan[hvCheckKey(node.Name)] = true
	}
	anyReached := false
	for index, name := range names {
		f := in.node(name)
		facts[index] = f
		col := hvCmpColumn{Name: name, Label: hvCheckLabel(name, f), Existing: in.isMember(name) && !plan[hvCheckKey(name)]}
		switch {
		case f == nil:
			col.Error = "Not read: this check did not reach it"
		case !f.Reached:
			col.Error = "Not read: " + hvCheckEmpty(f.Error, "it did not answer")
		default:
			col.Reached = true
			anyReached = true
		}
		view.Computers = append(view.Computers, col)
	}
	if !anyReached {
		return nil
	}
	// row adds one row from a function that gives each reached computer's
	// cell.
	add := func(group *hvCmpGroup, label string, cell func(i int, f *hvCheckNode) hvCmpCell) {
		row := hvCmpRow{Label: label}
		for index, f := range facts {
			if !view.Computers[index].Reached {
				row.Cells = append(row.Cells, hvCmpCell{Missing: view.Computers[index].Error})
				continue
			}
			row.Cells = append(row.Cells, cell(index, f))
		}
		group.Rows = append(group.Rows, row)
	}
	value := func(text, same string) hvCmpCell {
		return hvCmpCell{Value: text, same: same}
	}

	computer := hvCmpGroup{Title: "Computer"}
	add(&computer, "Windows", func(_ int, f *hvCheckNode) hvCmpCell {
		id := f.Identity
		if id.Caption == "" && id.Build == 0 {
			return hvCmpCell{Missing: hvCmpMissing(f, "Windows version", "operating system", "windows")}
		}
		build := strconv.Itoa(id.Build)
		if id.UBR > 0 {
			build += "." + strconv.Itoa(id.UBR)
		}
		return value(strings.TrimSpace(id.Caption+" "+id.DisplayVersion)+", build "+build, build)
	})
	add(&computer, "Latest update", func(_ int, f *hvCheckNode) hvCmpCell {
		if f.Identity.LastUpdate == "" {
			return hvCmpCell{Missing: hvCmpMissing(f, "installed update", "hotfix", "update")}
		}
		return value(strings.TrimSpace(f.Identity.LastUpdate+" "+f.Identity.LastUpdateDate), f.Identity.LastUpdate)
	})
	add(&computer, "Restart pending", func(_ int, f *hvCheckNode) hvCmpCell {
		if f.Identity.PendingRestart {
			return hvCmpCell{Value: "Waiting for a restart", same: "restart", Differs: true, FixID: hvFixRestart}
		}
		return value("No restart pending", "no")
	})
	add(&computer, "Model", func(_ int, f *hvCheckNode) hvCmpCell {
		id := f.Identity
		if id.Model == "" {
			return hvCmpCell{Missing: hvCmpMissing(f, "model", "model", "computer system")}
		}
		text := strings.TrimSpace(id.Manufacturer + " " + id.Model)
		return value(text, strings.ToLower(text))
	})
	add(&computer, "Firmware", func(_ int, f *hvCheckNode) hvCmpCell {
		id := f.Identity
		if id.BIOSVersion == "" {
			return hvCmpCell{Missing: hvCmpMissing(f, "firmware version", "bios", "firmware")}
		}
		text := id.BIOSVersion
		if id.BIOSDate != "" {
			text += " (" + id.BIOSDate + ")"
		}
		return value(text, strings.ToLower(id.BIOSVersion))
	})
	add(&computer, "Processors", func(_ int, f *hvCheckNode) hvCmpCell {
		id := f.Identity
		if id.CPUModel == "" && id.Logical == 0 {
			return hvCmpCell{Missing: hvCmpMissing(f, "processor details", "processor")}
		}
		text := fmt.Sprintf("%s, %d sockets, %d cores, %d logical", strings.TrimSpace(id.CPUModel), id.Sockets, id.Cores, id.Logical)
		return value(text, strings.ToLower(text))
	})
	add(&computer, "Time zone", func(_ int, f *hvCheckNode) hvCmpCell {
		if f.Identity.TimeZone == "" {
			return hvCmpCell{Missing: hvCmpMissing(f, "time zone", "time zone")}
		}
		return hvCmpCell{Value: f.Identity.TimeZone, same: f.Identity.TimeZone, FixID: hvFixTimeZone}
	})
	add(&computer, "Domain", func(_ int, f *hvCheckNode) hvCmpCell {
		if !f.Identity.PartOfDomain {
			return value("Not in a domain", "none")
		}
		return value(f.Identity.Domain, strings.ToLower(f.Identity.Domain))
	})

	adapters := hvCmpGroup{Title: "Network adapters, by what they do"}
	roles := make([]map[string]hvCmpAdapter, len(facts))
	order := []string{}
	known := map[string]bool{}
	for index, f := range facts {
		roles[index] = map[string]hvCmpAdapter{}
		if !view.Computers[index].Reached {
			continue
		}
		for _, a := range hvCmpRoles(f, in.Cluster) {
			roles[index][a.role] = a
			if !known[a.role] {
				known[a.role] = true
				order = append(order, a.role)
			}
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return hvCmpRoleRank(order[i]) < hvCmpRoleRank(order[j]) })
	for _, role := range order {
		role := role
		add(&adapters, role, func(i int, f *hvCheckNode) hvCmpCell {
			a, ok := roles[i][role]
			if !ok {
				if len(f.Adapters) == 0 && len(f.HostNICs) == 0 {
					return hvCmpCell{Missing: hvCmpMissing(f, "network adapters", "adapter")}
				}
				return hvCmpCell{Value: "None", same: "none", FixID: hvFixNetwork}
			}
			text, same := hvCmpNICText(a)
			return hvCmpCell{Value: text, same: same, FixID: hvFixNetwork}
		})
	}

	switches := hvCmpGroup{Title: "Virtual switches"}
	switchNames, seenSwitch := []string{}, map[string]bool{}
	for index, f := range facts {
		if !view.Computers[index].Reached {
			continue
		}
		for _, s := range f.Switches {
			if !seenSwitch[strings.ToLower(s.Name)] {
				seenSwitch[strings.ToLower(s.Name)] = true
				switchNames = append(switchNames, s.Name)
			}
		}
	}
	for _, name := range switchNames {
		name := name
		add(&switches, name, func(_ int, f *hvCheckNode) hvCmpCell {
			for _, s := range f.Switches {
				if !strings.EqualFold(s.Name, name) {
					continue
				}
				kind := hvCheckEmpty(s.Type, "switch")
				if s.Embedded {
					kind = "SET (" + kind + ")"
				}
				members := append([]string(nil), s.Adapters...)
				sort.Strings(members)
				text := fmt.Sprintf("%s, %d members: %s", kind, len(members), hvCheckEmpty(strings.Join(members, ", "), "none"))
				if s.LoadBalancing != "" {
					text += ", load balancing " + s.LoadBalancing
				}
				if s.ManagementOS {
					text += ", shared with the host"
				}
				same := fmt.Sprintf("%s|%v|%d|%s|%v", strings.ToLower(s.Type), s.Embedded, len(members), strings.ToLower(s.LoadBalancing), s.ManagementOS)
				return hvCmpCell{Value: text, same: same, FixID: hvFixNetwork}
			}
			return hvCmpCell{Value: "None", same: "none", FixID: hvFixNetwork}
		})
	}

	storage := hvCmpGroup{Title: "iSCSI and Multipath I/O"}
	add(&storage, "iSCSI initiator name", func(_ int, f *hvCheckNode) hvCmpCell {
		if f.ISCSI.Initiator == "" {
			if !f.ISCSI.ServicePresent {
				return hvCmpCell{Missing: "Not read: the iSCSI service is not on this computer"}
			}
			return hvCmpCell{Missing: "Not read: the iSCSI service is " + hvCheckEmpty(strings.ToLower(f.ISCSI.ServiceStatus), "not running")}
		}
		return hvCmpCell{Value: f.ISCSI.Initiator}
	})
	add(&storage, "iSCSI sessions", func(_ int, f *hvCheckNode) hvCmpCell {
		connected, persistent, targets := 0, 0, map[string]bool{}
		paths := []string{}
		for _, s := range f.ISCSI.Sessions {
			if s.Connected {
				connected++
			}
			if s.Persistent {
				persistent++
			}
			targets[s.Target] = true
			paths = append(paths, s.InitiatorIP+" → "+s.TargetIP)
		}
		if len(f.ISCSI.Sessions) == 0 {
			return hvCmpCell{Value: "No sessions", same: "0|0", FixID: hvFixStorage}
		}
		sort.Strings(paths)
		text := fmt.Sprintf("%d connected to %d target(s), %d persistent: %s", connected, len(targets), persistent, strings.Join(paths, "; "))
		return hvCmpCell{Value: text, same: fmt.Sprintf("%d|%d|%d", connected, len(targets), persistent), FixID: hvFixStorage}
	})
	add(&storage, "Persistent logins", func(_ int, f *hvCheckNode) hvCmpCell {
		return hvCmpCell{Value: strconv.Itoa(len(f.ISCSI.Logins)), same: strconv.Itoa(len(f.ISCSI.Logins)), FixID: hvFixStorage}
	})
	add(&storage, "Multipath I/O default policy", func(_ int, f *hvCheckNode) hvCmpCell {
		if !f.MPIO.Installed {
			return hvCmpCell{Value: "Multipath I/O not installed", same: "off", FixID: hvFixStorage}
		}
		policy := hvCmpPolicy(f.MPIO.Policy)
		if policy == "" {
			policy = "Windows' default"
		}
		return hvCmpCell{Value: policy, same: strings.ToLower(policy), FixID: hvFixStorage}
	})
	most := 0
	for index, f := range facts {
		if view.Computers[index].Reached && len(f.MPIO.Disks) > most {
			most = len(f.MPIO.Disks)
		}
	}
	for disk := 0; disk < most; disk++ {
		disk := disk
		add(&storage, fmt.Sprintf("MPIO disk %d", disk+1), func(_ int, f *hvCheckNode) hvCmpCell {
			if !f.MPIO.Installed {
				return hvCmpCell{Value: "Multipath I/O not installed", same: "off", FixID: hvFixStorage}
			}
			list := append([]hvCheckMPIODisk(nil), f.MPIO.Disks...)
			sort.SliceStable(list, func(i, j int) bool { return hvCmpDiskNumber(list[i].Name) < hvCmpDiskNumber(list[j].Name) })
			if disk >= len(list) {
				return hvCmpCell{Value: "None", same: "none", FixID: hvFixStorage}
			}
			d := list[disk]
			text := hvCmpMPIODisk(d)
			same := strings.ToLower(text)
			if d.Name != "" {
				text = d.Name + ": " + text
			}
			return hvCmpCell{Value: text, same: same, FixID: hvFixStorage}
		})
	}

	host := hvCmpGroup{Title: "Hyper-V settings"}
	hostCell := func(get func(h *hvCheckHost) string) func(int, *hvCheckNode) hvCmpCell {
		return func(_ int, f *hvCheckNode) hvCmpCell {
			if f.Host == nil {
				return hvCmpCell{Missing: hvCmpMissing(f, "Hyper-V settings", "hyper-v", "vmhost")}
			}
			text := get(f.Host)
			return hvCmpCell{Value: hvCheckEmpty(text, "Not set"), same: strings.ToLower(text), FixID: hvFixHostSettings}
		}
	}
	add(&host, "Virtual machine folder", hostCell(func(h *hvCheckHost) string { return h.VMPath }))
	add(&host, "Virtual hard disk folder", hostCell(func(h *hvCheckHost) string { return h.VHDPath }))
	add(&host, "Live migration", hostCell(func(h *hvCheckHost) string {
		if !h.MigrationOn {
			return "Off"
		}
		text := fmt.Sprintf("On, %s, %s, %d at once", hvCheckEmpty(h.Auth, "authentication not read"), hvCheckEmpty(h.Performance, "performance not read"), h.Max)
		if h.UseAnyNetwork {
			text += ", any network"
		}
		return text
	}))
	add(&host, "NUMA spanning", hostCell(func(h *hvCheckHost) string { return h.NUMASpanning }))
	add(&host, "Enhanced session mode", hostCell(func(h *hvCheckHost) string { return h.EnhancedSession }))
	add(&host, "Power plan", hostCell(func(h *hvCheckHost) string {
		if strings.EqualFold(h.PowerPlan, hvHighPerformancePlan) {
			return "High performance"
		}
		return h.PowerPlan
	}))

	certs := hvCmpGroup{Title: "Shielded VM local certificates"}
	add(&certs, "Certificates with a private key", func(_ int, f *hvCheckNode) hvCmpCell {
		prints := []string{}
		for _, c := range f.ShieldedCerts {
			if c.HasPrivateKey {
				prints = append(prints, strings.ToUpper(c.Thumbprint))
			}
		}
		sort.Strings(prints)
		if len(prints) == 0 {
			return hvCmpCell{Value: "None", same: "", FixID: hvFixSVMCerts}
		}
		short := []string{}
		for _, p := range prints {
			if len(p) > 8 {
				p = "…" + p[len(p)-8:]
			}
			short = append(short, p)
		}
		return hvCmpCell{Value: fmt.Sprintf("%d: %s", len(prints), strings.Join(short, ", ")), same: strings.Join(prints, ","), FixID: hvFixSVMCerts}
	})

	for _, g := range []hvCmpGroup{computer, adapters, switches, storage, host, certs} {
		if len(g.Rows) == 0 {
			continue
		}
		for index := range g.Rows {
			hvCmpMark(&g.Rows[index], view.Computers, plan)
		}
		view.Groups = append(view.Groups, g)
	}
	if len(order) == 0 {
		view.Notes = append(view.Notes, "No computer listed its network adapters.")
	}
	return view
}

func hvCmpDiskNumber(name string) int {
	digits := strings.TrimLeft(name, "MPIODisk ")
	n, err := strconv.Atoi(strings.TrimSpace(digits))
	if err != nil {
		return 1 << 20
	}
	return n
}

// hvCmpRoleRank keeps management first, then cluster networks, iSCSI, live
// migration, switch members, host adapters and spares.
func hvCmpRoleRank(role string) int {
	lower := strings.ToLower(role)
	switch {
	case strings.HasPrefix(lower, "management host"):
		return 0
	case strings.HasPrefix(lower, "management"):
		return 1
	case strings.HasPrefix(lower, "iscsi"):
		return 3
	case strings.Contains(lower, "migration") && !strings.HasPrefix(lower, "spare"):
		return 4
	case strings.Contains(lower, " member "):
		return 5
	case strings.HasSuffix(lower, "host adapter") || strings.HasPrefix(lower, "host adapter"):
		return 6
	case strings.HasPrefix(lower, "spare"):
		return 8
	case strings.HasPrefix(lower, "network "):
		return 7
	}
	return 2
}

// hvCmpMark marks cells unlike most computers' compared values. A fix is
// kept only for a differing cell of a computer a step can change: plan
// nodes for network, storage, host settings, restart and time zone; any
// computer for Shielded VM certificates.
func hvCmpMark(row *hvCmpRow, columns []hvCmpColumn, plan map[string]bool) {
	counts := map[string]int{}
	compared := 0
	for _, c := range row.Cells {
		if c.Missing == "" && c.same != "" {
			counts[c.same]++
			compared++
		}
	}
	majority, best := "", 0
	for value, count := range counts {
		if count > best || (count == best && value < majority) {
			majority, best = value, count
		}
	}
	tie := false
	for value, count := range counts {
		if value != majority && count == best {
			tie = true
		}
	}
	majorityText := ""
	for _, c := range row.Cells {
		if c.same == majority && c.Missing == "" {
			majorityText = c.Value
			break
		}
	}
	for index := range row.Cells {
		c := &row.Cells[index]
		restart := c.FixID == hvFixRestart && c.Differs
		differs := compared > 1 && c.Missing == "" && c.same != "" && c.same != majority
		if tie && differs && !restart {
			// No majority: mark every cell that is not the first value
			// listed for an existing node, so at least the odd one shows.
			differs = !hvCmpMatchesExisting(row, columns, index)
		}
		c.Differs = differs || restart
		fix := c.FixID
		c.FixID = ""
		if !c.Differs || fix == "" {
			continue
		}
		name := columns[index].Name
		if fix != hvFixSVMCerts && !plan[hvCheckKey(name)] {
			continue
		}
		c.FixID, c.Node = fix, name
		if fix == hvFixTimeZone {
			c.Expected = majorityText
		}
	}
}

// hvCmpMatchesExisting is true when a cell has the value of the first
// existing member that has one (used only when there is no majority).
func hvCmpMatchesExisting(row *hvCmpRow, columns []hvCmpColumn, index int) bool {
	for i, column := range columns {
		if column.Existing && row.Cells[i].Missing == "" && row.Cells[i].same != "" {
			return row.Cells[index].same == row.Cells[i].same
		}
	}
	return false
}
