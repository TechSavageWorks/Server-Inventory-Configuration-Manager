package screens

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Start VMs from copies (#vmViewFailover) reads GET /api/repl/failover:
// the copies this Hyper-V host received, its virtual switches and the VMs
// started from them. These are the fields the page reads.

// FvState is /api/repl/failover.
type FvState struct {
	Folder    string     `json:"folder"`
	HyperV    *bool      `json:"hyperV"`
	Error     string     `json:"error"`
	Copies    []FvCopy   `json:"copies"`
	Switches  []FvSwitch `json:"switches"`
	Failovers []FvRun    `json:"failovers"`
}

// FvCopy is one received disk copy.
type FvCopy struct {
	Name          string     `json:"name"`
	Size          float64    `json:"size"`
	Generation    int        `json:"generation"`
	RecoveryPoint string     `json:"recoveryPoint"`
	Verified      bool       `json:"verified"`
	Busy          bool       `json:"busy"`
	Held          string     `json:"held"`
	Complete      bool       `json:"complete"`
	Round         string     `json:"round"`
	Job           string     `json:"job"`
	Machine       *FvMachine `json:"machine"`
}

// FvMachine is the source computer's shape, sent by the replication agent.
type FvMachine struct {
	Name      string   `json:"name"`
	CPUs      int      `json:"cpus"`
	MemoryMB  float64  `json:"memoryMB"`
	Firmware  string   `json:"firmware"`
	Adapters  int      `json:"adapters"`
	Addresses []string `json:"addresses"`
}

// FvSwitch is a Hyper-V virtual switch of the host.
type FvSwitch struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// FvRun is a VM started from copies.
type FvRun struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Mode          string   `json:"mode"`
	Copies        []string `json:"copies"`
	RecoveryPoint string   `json:"recoveryPoint"`
	Started       string   `json:"started"`
	NotStarted    bool     `json:"notStarted"` // made, not started by the application
	VMID          string   `json:"vmId"`
}

// FvInventory is the part of GET /api/vmware/inventory the page uses to
// fill a production VM's shape and networks (vmInventory and vmPlan).
type FvInventory struct {
	Inventory *struct {
		VMs []struct {
			Name       string  `json:"name"`
			CPUs       int     `json:"cpus"`
			MemoryMb   float64 `json:"memoryMb"`
			Firmware   string  `json:"firmware"`
			Datacenter string  `json:"datacenter"`
			Nics       []struct {
				Network     string   `json:"network"`
				IPAddresses []string `json:"ipAddresses"`
			} `json:"nics"`
		} `json:"vms"`
		Networks []struct {
			Name       string `json:"name"`
			Datacenter string `json:"datacenter"`
			Vlan       any    `json:"vlan"`
		} `json:"networks"`
	} `json:"inventory"`
	Plan *struct {
		Networks []struct {
			Source     string `json:"source"`
			TargetName string `json:"targetName"`
			TargetVlan any    `json:"targetVlan"`
			SourceVlan any    `json:"sourceVlan"`
		} `json:"networks"`
	} `json:"plan"`
}

// FvSource is fvSourceOf's answer.
type FvSource struct {
	Name       string
	CPUs       int
	MemoryMB   float64
	Generation int
	Adapters   int
	From       string
}

// FvNet is where one adapter goes (fvNetworkOf).
type FvNet struct {
	Network, Switch, How string
	Vlan                 int
	More                 []FvNet
}

var fvDiskSuffix = regexp.MustCompile(`(?i)[-_ ]?disk[-_ ]?\d+\.vhdx$`)
var fvVhdx = regexp.MustCompile(`(?i)\.vhdx$`)

// FvBaseName is a copy's name without its disk number and extension.
func FvBaseName(name string) string {
	return fvVhdx.ReplaceAllString(fvDiskSuffix.ReplaceAllString(name, ""), "")
}

// FvCopyWhy is fvCopyWhy: why a copy can't be ticked now, or "".
func FvCopyWhy(c FvCopy) string {
	if c.Busy {
		return "being received now. It unlocks by itself when this round finishes"
	}
	if c.Held != "" {
		return "in use: " + c.Held
	}
	if !c.Complete {
		return "the last round into it did not finish (it was stopped or the sender lost its connection). It unlocks by itself when the next round finishes; check the job in Replicate servers if it does not"
	}
	return ""
}

// FvVlanNumber is fvVlanNumber: 1 to 4094, else 0.
func FvVlanNumber(v any) int {
	var t string
	switch x := v.(type) {
	case nil:
		return 0
	case string:
		t = strings.TrimSpace(x)
	case float64:
		t = strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		t = x.String()
	default:
		t = fmt.Sprint(x)
	}
	if len(t) < 1 || len(t) > 4 {
		return 0
	}
	n, err := strconv.Atoi(t)
	if err != nil || n < 1 || n > 4094 || strings.ContainsAny(t, "+-") {
		return 0
	}
	return n
}

// fvIPv4 is fvIPv4Number: the address as a number, or -1.
func fvIPv4(ip string) float64 {
	parts := strings.Split(strings.TrimSpace(ip), ".")
	if len(parts) != 4 {
		return -1
	}
	v := 0.0
	for _, p := range parts {
		if len(p) < 1 || len(p) > 3 {
			return -1
		}
		n, err := strconv.Atoi(p)
		if err != nil || n > 255 || n < 0 {
			return -1
		}
		v = v*256 + float64(n)
	}
	return v
}

// FvSameSubnet is fvSameSubnet: whether ip is in cidr's subnet (a plain
// address counts as /24).
func FvSameSubnet(ip, cidr string) bool {
	parts := strings.Split(cidr, "/")
	a, b := fvIPv4(ip), fvIPv4(parts[0])
	if a < 0 || b < 0 {
		return false
	}
	p := 24
	if len(parts) > 1 {
		n, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil {
			return false
		}
		p = n
	}
	if p < 8 || p > 32 {
		return false
	}
	size := math.Pow(2, float64(32-p))
	return math.Floor(a/size) == math.Floor(b/size)
}

// fvSourceOf is fvSourceOf: the source computer's shape, from the copy
// record, else from the inventory by name.
func fvSourceOf(c *FvCopy, inv *FvInventory) *FvSource {
	if c == nil {
		return nil
	}
	if m := c.Machine; m != nil && (m.CPUs > 0 || m.MemoryMB > 0) {
		gen := 0
		switch m.Firmware {
		case "uefi":
			gen = 2
		case "bios":
			gen = 1
		}
		who := m.Name
		if who == "" {
			who = "the source"
		}
		return &FvSource{Name: m.Name, CPUs: m.CPUs, MemoryMB: m.MemoryMB, Generation: gen, Adapters: m.Adapters, From: "the replication agent on " + who}
	}
	if inv == nil || inv.Inventory == nil {
		return nil
	}
	base := strings.ToLower(FvBaseName(c.Name))
	var found *FvSource
	for _, vm := range inv.Inventory.VMs {
		if strings.ToLower(vm.Name) == base {
			gen := 1
			if strings.Contains(strings.ToLower(vm.Firmware), "efi") {
				gen = 2
			}
			found = &FvSource{Name: vm.Name, CPUs: vm.CPUs, MemoryMB: vm.MemoryMb, Generation: gen, Adapters: len(vm.Nics), From: "vCenter"}
		}
	}
	return found
}

// fvInventoryVM is fvInventoryVm: the inventory VM a copy came from.
func fvInventoryVM(c *FvCopy, inv *FvInventory) int {
	if c == nil || inv == nil || inv.Inventory == nil {
		return -1
	}
	var names []string
	if c.Machine != nil && c.Machine.Name != "" {
		names = append(names, strings.ToLower(c.Machine.Name))
	}
	names = append(names, strings.ToLower(FvBaseName(c.Name)))
	for i, vm := range inv.Inventory.VMs {
		n := strings.ToLower(vm.Name)
		for _, x := range names {
			if x != "" && (n == x || strings.Split(n, ".")[0] == x) {
				return i
			}
		}
	}
	return -1
}

// vmSwitchFor is vmSwitchFor: the plan's switch for a network, else a host
// switch of the same name, else the only one.
func vmSwitchFor(network string, inv *FvInventory, hostSwitches []string) string {
	if inv != nil && inv.Plan != nil {
		for _, m := range inv.Plan.Networks {
			if m.Source == network {
				if n := strings.TrimSpace(m.TargetName); n != "" {
					return n
				}
				break
			}
		}
	}
	for _, s := range hostSwitches {
		if strings.EqualFold(s, network) {
			return s
		}
	}
	if len(hostSwitches) == 1 {
		return hostSwitches[0]
	}
	return ""
}

// fvNetworkOf is fvNetworkOf: where each adapter of a production VM goes.
func fvNetworkOf(c *FvCopy, inv *FvInventory, switches []FvSwitch) *FvNet {
	if c == nil || inv == nil || inv.Inventory == nil {
		return nil
	}
	type find struct{ network, how string }
	var found []*find
	vi := fvInventoryVM(c, inv)
	dc := ""
	if vi >= 0 {
		vm := inv.Inventory.VMs[vi]
		dc = vm.Datacenter
		for i, nic := range vm.Nics {
			if nic.Network == "" {
				found = append(found, nil)
				continue
			}
			how := "VMware port group " + nic.Network + " of " + vm.Name
			if len(vm.Nics) > 1 {
				how += " adapter " + strconv.Itoa(i+1)
			}
			found = append(found, &find{nic.Network, how + " (Discovery)"})
		}
	}
	hasAny := func() bool {
		for _, f := range found {
			if f != nil {
				return true
			}
		}
		return false
	}
	if !hasAny() && c.Machine != nil {
		found = nil
		seen := map[string]bool{}
		for _, ip := range c.Machine.Addresses {
			if fvIPv4(ip) < 0 {
				continue
			}
			count := map[string]int{}
			var order []string
			for _, v := range inv.Inventory.VMs {
				for _, n := range v.Nics {
					if n.Network == "" {
						continue
					}
					for _, a := range n.IPAddresses {
						if FvSameSubnet(ip, a) {
							if count[n.Network] == 0 {
								order = append(order, n.Network)
							}
							count[n.Network]++
							break
						}
					}
				}
			}
			best := ""
			for _, k := range order {
				if best == "" || count[k] > count[best] {
					best = k
				}
			}
			if best != "" && !seen[best] {
				seen[best] = true
				found = append(found, &find{best, "the subnet of " + ip + ", which VMs on VMware port group " + best + " use"})
			}
		}
	}
	if !hasAny() {
		return nil
	}
	var names, ext []string
	for _, s := range switches {
		names = append(names, s.Name)
		if strings.Contains(strings.ToLower(s.Type), "external") {
			ext = append(ext, s.Name)
		}
	}
	pool := names
	if len(ext) > 0 {
		pool = ext
	}
	resolve := func(f *find) FvNet {
		if f == nil {
			return FvNet{}
		}
		out := FvNet{Network: f.network, How: f.how}
		var tName string
		var tVlan, sVlan any
		mapped := false
		if inv.Plan != nil {
			for _, m := range inv.Plan.Networks {
				if m.Source == f.network {
					tName, tVlan, sVlan, mapped = m.TargetName, m.TargetVlan, m.SourceVlan, true
					break
				}
			}
		}
		var invVlan any
		for _, n := range inv.Inventory.Networks {
			if n.Name == f.network && (dc == "" || n.Datacenter == "" || n.Datacenter == dc) {
				invVlan = n.Vlan
				break
			}
		}
		out.Vlan = FvVlanNumber(tVlan)
		if out.Vlan == 0 {
			out.Vlan = FvVlanNumber(sVlan)
		}
		if out.Vlan == 0 {
			out.Vlan = FvVlanNumber(invVlan)
		}
		if pick := vmSwitchFor(f.network, inv, pool); pick != "" {
			for _, n := range names {
				if n == pick {
					out.Switch = pick
				}
			}
		}
		if out.Switch == "" && mapped && strings.TrimSpace(tName) != "" {
			out.How += "; the plan maps it to " + tName + ", which this host does not have"
		}
		if mapped && (strings.TrimSpace(tName) != "" || FvVlanNumber(tVlan) > 0 || strings.TrimSpace(fmt.Sprint(fvNZ(tVlan))) != "") {
			out.How += " and the migration plan's network map"
		}
		return out
	}
	first := resolve(found[0])
	for _, f := range found[1:] {
		first.More = append(first.More, resolve(f))
	}
	return &first
}

func fvNZ(v any) any {
	if v == nil {
		return ""
	}
	return v
}

// FvGenText is the firmware words of a copy.
func FvGenText(g int) string {
	switch g {
	case 2:
		return "UEFI"
	case 1:
		return "BIOS"
	}
	return "firmware known once finished"
}
