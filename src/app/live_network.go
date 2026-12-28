package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
)

// liveNICChoice is the only editable input. Addresses and DNS must always
// come from the paired source. Never accept network settings from the UI.
type liveNICChoice struct {
	Capture string `json:"capture"`
	MAC     string `json:"mac"`
}

// Saved in a target's drive plan as an immutable slice, replaced on save.
// The offline fix-up uses the very same addresses the operator reviewed.
type liveNICPair struct {
	liveNICChoice
	Settings guestCaptureAdapter `json:"settings"`
}

type liveNICInventory struct {
	Computer string                `json:"computer"`
	Adapters []guestCaptureAdapter `json:"adapters"`
}

func (n liveNICInventory) matches(host string) bool {
	if ffSameServer(n.Computer, host) {
		return true
	}
	for _, nic := range n.Adapters {
		for _, a := range nic.Addresses {
			if a.Address == host && net.ParseIP(host) != nil {
				return true
			}
		}
	}
	return false
}

func liveNICRevision(from, to liveNICInventory) string {
	data, _ := json.Marshal([]liveNICInventory{from, to})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// An explicit plan covers all the source's static IPv4 adapters. An absent
// plan leaves the original automatic matching and DHCP behavior untouched.
func liveNICMap(from, to liveNICInventory, choices []liveNICChoice) ([]liveNICPair, error) {
	if len(choices) == 0 || len(choices) > 64 {
		return nil, errors.New("choose a target adapter for each static IPv4 adapter")
	}
	valid := func(m string) bool {
		h, err := net.ParseMAC(m)
		return err == nil && len(h) == 6 && h[0]&1 == 0 && m != "00-00-00-00-00-00" && guestMACFromVMware(m) == m
	}
	dests := map[string]bool{}
	for _, nic := range to.Adapters {
		if _, dup := dests[nic.MacAddress]; dup {
			dests[nic.MacAddress] = false
		} else {
			dests[nic.MacAddress] = valid(nic.MacAddress) && nic.Status == "Up"
		}
	}
	selected, used := map[string]string{}, map[string]bool{}
	for _, c := range choices {
		if !valid(c.Capture) || selected[c.Capture] != "" || !dests[c.MAC] || used[c.MAC] {
			return nil, errors.New("choose a different connected target adapter for each source. Each MAC address must be unique")
		}
		used[c.MAC], selected[c.Capture] = true, c.MAC
	}
	ips := map[string]bool{}
	var pairs []liveNICPair
	for _, nic := range from.Adapters {
		if !nic.Static {
			continue
		}
		target := selected[nic.MacAddress]
		if target == "" || nic.Dhcp || len(nic.Addresses) == 0 || nic.Status != "Up" {
			return nil, fmt.Errorf("review %s and choose a connected target for each active static IPv4 adapter", nic.Name)
		}
		for _, addr := range nic.Addresses {
			ip := net.ParseIP(addr.Address)
			if addr.Origin != "Manual" || ip.To4() == nil || !ip.IsGlobalUnicast() || addr.PrefixLength < 1 || addr.PrefixLength > 32 || ips[addr.Address] {
				return nil, fmt.Errorf("review the static IPv4 settings on %s", nic.Name)
			}
			ips[addr.Address] = true
			for _, dst := range to.Adapters {
				for _, other := range dst.Addresses {
					if addr.Address == other.Address && target != dst.MacAddress {
						return nil, fmt.Errorf("%s already belongs to %s on the target", addr.Address, dst.Name)
					}
				}
			}
		}
		for _, route := range nic.Gateways {
			if net.ParseIP(route.NextHop).To4() == nil {
				return nil, fmt.Errorf("review the gateway on %s", nic.Name)
			}
		}
		for _, dns := range nic.DnsServers {
			if net.ParseIP(dns) == nil {
				return nil, fmt.Errorf("review the DNS servers on %s", nic.Name)
			}
		}
		pairs = append(pairs, liveNICPair{liveNICChoice{nic.MacAddress, target}, nic})
		delete(selected, nic.MacAddress)
	}
	if len(selected) != 0 {
		return nil, errors.New("source adapters changed. Read the adapters again")
	}
	return pairs, nil
}

func liveNICCheck(pairs []liveNICPair, from, to liveNICInventory) error {
	if len(pairs) == 0 {
		return nil
	}
	choices := make([]liveNICChoice, len(pairs))
	for i, p := range pairs {
		choices[i] = p.liveNICChoice
	}
	reviewed, err := liveNICMap(from, to, choices)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(reviewed, pairs) {
		return errors.New("the source network settings changed. Read the adapters and save your choices again before cutover")
	}
	return nil
}

func liveBootFiles(engine []byte, run, job string, plan *vsPlan, readTarget func() (liveNICInventory, error)) (map[string]string, error) {
	files, err := bhFiles(engine, run)
	if err != nil || plan == nil || job == "" || !strings.EqualFold(plan.Job, job) || len(plan.Network) == 0 {
		return files, err
	}
	to, err := readTarget()
	if err != nil {
		return nil, err
	}
	from := liveNICInventory{}
	for _, p := range plan.Network {
		from.Adapters = append(from.Adapters, p.Settings)
	}
	if err := liveNICCheck(plan.Network, from, to); err != nil {
		return nil, err
	}
	options := guestAutoFixDefaults()
	options.Tools, options.OldPlatform = false, "Other"
	data, err := json.Marshal(map[string]any{"auto": options, "adapters": plan.Network, "liveMapping": true})
	if err != nil {
		return nil, err
	}
	files["Plan.json"] = bhB64(data)
	return files, nil
}
