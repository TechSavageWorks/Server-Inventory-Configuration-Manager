package main

import (
	"errors"
	"net/netip"
	"sort"
	"strings"
)

// A profile is read on the paired agent from the one adapter that accepted
// the connection. A console can approve its digest, never supply addresses.
type bootAddress struct {
	IP     string `json:"ip"`
	Prefix int    `json:"prefix"`
	Skip   bool   `json:"skip"`
}

type bootRoute struct {
	Gateway string `json:"gateway"`
	Metric  int    `json:"metric"`
}

type bootNetwork struct {
	Addresses []bootAddress `json:"addresses"`
	Routes    []bootRoute   `json:"routes,omitempty"`
	DNS       []string      `json:"dns,omitempty"`
}

var (
	errBootNetwork = errors.New("check the active Windows adapter and its fixed IP addresses, prefixes, gateways and DNS servers. Use manual setup for dynamic or ambiguous settings")
	errBootChanged = errors.New("the network settings no longer match the review. Keep clients blocked and check the active Windows adapter")
	errBootTarget  = errors.New("the new adapter already has different network settings. Check Windows before restoring addresses")
)

func (n bootNetwork) clone() bootNetwork {
	n.Addresses = append([]bootAddress(nil), n.Addresses...)
	n.Routes = append([]bootRoute(nil), n.Routes...)
	n.DNS = append([]string(nil), n.DNS...)
	return n
}

func bootIP(raw string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(raw)
	return ip, err == nil && ip.Zone() == "" && !ip.Is4In6() && ip.IsGlobalUnicast() && (!ip.Is4() || ip.As4()[0] > 0 && ip.As4()[0] < 224)
}

// An on-link IPv4 network or broadcast address cannot identify a host.
// A point-to-point /31 can use either end.
func bootHost(ip netip.Addr, prefix netip.Prefix) bool {
	if !prefix.Contains(ip) {
		return false
	}
	if !ip.Is4() || prefix.Bits() >= 31 {
		return true
	}
	v := ip.As4()
	host := uint32(v[0])<<24 | uint32(v[1])<<16 | uint32(v[2])<<8 | uint32(v[3])
	mask := uint32(0xffffffff) >> prefix.Bits()
	return host&mask != 0 && host&mask != mask
}

// Reject leases, scoped literals, conflicting prefixes, duplicate routes and
// gateways outside the approved subnets. DNS order within a family matters.
func (n *bootNetwork) normalize() error {
	if n == nil || len(n.Addresses) == 0 || len(n.Addresses) > 16 || len(n.Routes) > 2 || len(n.DNS) > 12 {
		return errBootNetwork
	}
	subnets := []netip.Prefix{}
	seen := map[netip.Addr]bool{}
	usable := false
	for i, a := range n.Addresses {
		ip, ok := bootIP(a.IP)
		prefix, e := ip.Prefix(a.Prefix)
		if !ok || e != nil || a.Prefix < 1 || seen[ip] || !bootHost(ip, prefix) {
			return errBootNetwork
		}
		usable = usable || !a.Skip
		n.Addresses[i].IP = ip.String()
		seen[ip] = true
		subnets = append(subnets, prefix)
	}
	if !usable {
		return errBootNetwork
	}
	families := map[bool]bool{}
	for i, g := range n.Routes {
		ip, ok := bootIP(g.Gateway)
		if !ok || seen[ip] || families[ip.Is4()] || g.Metric < 0 || g.Metric > 65535 {
			return errBootNetwork
		}
		onLink := false
		for _, sub := range subnets {
			onLink = onLink || bootHost(ip, sub)
		}
		if !onLink {
			return errBootNetwork
		}
		n.Routes[i].Gateway = ip.String()
		families[ip.Is4()] = true
	}
	dns := map[netip.Addr]bool{}
	for i, s := range n.DNS {
		ip, ok := bootIP(s)
		if !ok || dns[ip] || seen[ip] {
			return errBootNetwork
		}
		dns[ip] = true
		n.DNS[i] = ip.String()
	}
	sort.Slice(n.Addresses, func(i, j int) bool { return n.Addresses[i].IP < n.Addresses[j].IP })
	sort.Slice(n.Routes, func(i, j int) bool { return n.Routes[i].Gateway < n.Routes[j].Gateway })
	sort.SliceStable(n.DNS, func(i, j int) bool { return !strings.Contains(n.DNS[i], ":") && strings.Contains(n.DNS[j], ":") })
	return nil
}

func (n bootNetwork) contains(ip string) bool {
	for _, v := range n.Addresses {
		if v.IP == ip {
			return true
		}
	}
	return false
}

// Only fill missing values. Never remove another address, replace a route,
// change precedence on an alias or overwrite existing DNS settings.
func (n bootNetwork) missing(got bootNetwork) (bootNetwork, error) {
	var add bootNetwork
	want := n.clone()
	if want.normalize() != nil {
		return add, errBootNetwork
	}
	if len(got.Addresses) != 0 {
		got = got.clone()
		if got.normalize() != nil {
			return add, errBootTarget
		}
	} else if len(got.Routes) != 0 {
		return add, errBootTarget
	}
	ips := map[bootAddress]bool{}
	for _, v := range got.Addresses {
		ips[v] = true
	}
	for _, v := range want.Addresses {
		if !ips[v] {
			add.Addresses = append(add.Addresses, v)
		}
		delete(ips, v)
	}
	routes := map[bootRoute]bool{}
	for _, v := range got.Routes {
		routes[v] = true
	}
	for _, v := range want.Routes {
		if !routes[v] {
			add.Routes = append(add.Routes, v)
		}
		delete(routes, v)
	}
	if len(ips) != 0 || len(routes) != 0 {
		return bootNetwork{}, errBootTarget
	}
	if len(got.DNS) == 0 {
		add.DNS = want.DNS
	} else if strings.Join(got.DNS, ",") != strings.Join(want.DNS, ",") {
		return bootNetwork{}, errBootTarget
	}
	return add, nil
}

func (n bootNetwork) empty() bool { return len(n.Addresses)+len(n.Routes)+len(n.DNS) == 0 }
