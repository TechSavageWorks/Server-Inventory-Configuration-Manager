package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestReIPRulesMapTheHostPartIntoTheTargetSubnet(t *testing.T) {
	rules := []reipRule{
		{From: "10.1.20.0 255.255.255.0", To: "172.16.40.0/255.255.254.0", Gateway: "172.16.40.1", DNSServers: []string{" 172.16.0.10 ", ""}},
		{From: "10.1.30.0/24", To: "10.9.0.0/27"},
	}
	if err := reipCheckRules(rules); err != nil {
		t.Fatal(err)
	}
	if rules[0].From != "10.1.20.0/24" || rules[0].To != "172.16.40.0/23" || len(rules[0].DNSServers) != 1 {
		t.Fatalf("rules were not tidied: %+v", rules[0])
	}
	cases := []struct{ old, want, why string }{
		{"10.1.20.15/24", "172.16.40.15/23", ""},
		{"10.1.20.200", "172.16.40.200/23", ""},
		{"10.1.30.7", "10.9.0.7/27", ""},
		{"10.1.30.77", "", "host part does not fit"},
		{"10.1.30.31", "", "broadcast"},
		{"192.0.2.5", "", ""},
	}
	for _, c := range cases {
		got, _, why := reipMap(rules, c.old)
		if got != c.want || (c.why == "" && why != "") || (c.why != "" && !strings.Contains(why, c.why)) {
			t.Errorf("%s: got %q (%s), want %q (%s)", c.old, got, why, c.want, c.why)
		}
	}
	for _, bad := range [][]reipRule{
		{{From: "10.1.20.0/24", To: "172.16.40.0/24", Gateway: "10.1.20.1"}},
		{{From: "10.1.20.0/24", To: "nonsense"}},
		{{From: "10.1.20.0/24", To: "172.16.40.0/24"}, {From: "10.1.20.9/24", To: "172.16.41.0/24"}},
		{{From: "10.1.20.0/24", To: "172.16.40.0/24", DNSServers: []string{"fe80::1"}}},
	} {
		if err := reipCheckRules(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestCutoverActionsResolveTheRulesPerVM(t *testing.T) {
	s := &cxSettings{
		ReIP: &cxReIP{Name: "DR site", Rules: []reipRule{{From: "10.1.20.0/24", To: "172.16.40.0/24", Gateway: "172.16.40.1", DNSServers: []string{"172.16.0.10"}}}},
		VMs: []cxVM{
			{VMID: "vm-2", Name: "APP02", NIC: 1, Address: "172.16.40.99/24", Gateway: "172.16.40.254"},
			{VMID: "vm-3", Name: "APP03", KeepAddress: true},
			{VMID: "vm-5", Name: "APP05", Services: []string{"W3SVC"}},
		},
	}
	if err := cxCheck(s); err != nil {
		t.Fatal(err)
	}
	if cxEmpty(&cxSettings{ReIP: &cxReIP{Rules: s.ReIP.Rules}}) {
		t.Fatal("rules alone are cutover actions")
	}
	vm := func(id, name string, addresses ...string) vmMachine {
		nics := []vmNIC{{MAC: "00:50:56:00:00:01", IPAddresses: []string{"fe80::1"}}}
		for _, address := range addresses {
			nics = append(nics, vmNIC{MAC: "00:50:56:00:00:02", StaticAddresses: []string{address}})
		}
		return vmMachine{ID: id, Name: name, NICs: nics}
	}
	own, result := cxResolve(s, vm("vm-1", "APP01", "10.1.20.11/24"))
	if result.From != "rule" || own.NIC != 2 || own.Address != "172.16.40.11/24" || own.Gateway != "172.16.40.1" || own.DNSServers[0] != "172.16.0.10" || !strings.Contains(result.Rule, "255.255.255.0") {
		t.Fatalf("rule: %+v %+v", own, result)
	}
	if own, result = cxResolve(s, vm("vm-2", "APP02", "10.1.20.12/24")); result.From != "hand" || own.Address != "172.16.40.99/24" {
		t.Fatalf("hand: %+v %+v", own, result)
	}
	if own, result = cxResolve(s, vm("vm-3", "APP03", "10.1.20.13/24")); own.Address != "" || !strings.Contains(result.Why, "keep") {
		t.Fatalf("keep: %+v %+v", own, result)
	}
	if own, result = cxResolve(s, vm("vm-4", "APP04", "192.0.2.4/24")); own.Address != "" || !strings.Contains(result.Why, "no rule") {
		t.Fatalf("no rule: %+v %+v", own, result)
	}
	if own, result = cxResolve(s, vm("vm-5", "APP05", "10.1.20.15/24")); own.Address != "172.16.40.15/24" || own.Services[0] != "W3SVC" {
		t.Fatalf("own services and a rule: %+v %+v", own, result)
	}
	if _, result = cxResolve(s, vmMachine{ID: "vm-6", Name: "APP06"}); !strings.Contains(result.Why, "no IPv4 address was recorded") {
		t.Fatalf("nothing recorded: %+v", result)
	}
	// A typed address beside "keep" is refused.
	bad := &cxSettings{VMs: []cxVM{{VMID: "x", Name: "X", Address: "10.0.0.5/24", KeepAddress: true}}}
	if err := cxCheck(bad); err == nil {
		t.Fatal("accepted a new address that also keeps the recorded one")
	}
	// The DNS item follows the rule's address.
	m := vm("vm-1", "APP01", "10.1.20.11/24")
	m.NICs[1].DNSSuffix = "corp.example.com"
	m.NICs[0].DNSSuffix = "corp.example.com"
	resolved, _ := cxResolve(s, m)
	item, why := cxDNSItemFor(m, &resolved, cxDNSSettings{Enabled: true, Server: "dc01"})
	if why != "" || item.Old != "10.1.20.11" || item.New != "172.16.40.11" {
		t.Fatalf("dns: %+v %s", item, why)
	}
}

func TestReIPRuleSetsAreSavedAndShared(t *testing.T) {
	store := newReIPStore(t.TempDir())
	saved, err := store.Save(reipSet{Name: "Datacenter B", Rules: []reipRule{{From: "10.1.20.0/24", To: "172.16.40.0/24"}}})
	if err != nil || saved.ID == "" {
		t.Fatalf("save: %v %+v", err, saved)
	}
	if _, err := store.Save(reipSet{Name: "datacenter b", Rules: saved.Rules}); err == nil {
		t.Fatal("two sets with one name")
	}
	saved.Rules = append(saved.Rules, reipRule{From: "10.1.30.0/24", To: "172.16.50.0/24"})
	if _, err := store.Save(saved); err != nil {
		t.Fatal(err)
	}
	list, _ := store.List()
	if len(list) != 1 || len(list[0].Rules) != 2 {
		t.Fatalf("list: %+v", list)
	}
	if err := store.Delete(saved.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ = store.List(); len(list) != 0 {
		t.Fatalf("not deleted: %+v", list)
	}
	if filepath.Base(store.path) != "reip-rules.json" {
		t.Fatal(store.path)
	}
}

func TestReIPRulesNeverGiveTheVMWideAddressToAnotherAdapter(t *testing.T) {
	s := &cxSettings{ReIP: &cxReIP{Name: "DR", Rules: []reipRule{{From: "10.1.20.0/24", To: "172.16.40.0/24", Gateway: "172.16.40.1"}}}}
	// Adapter 1 has no IPv4 address; the VM-wide address belongs to adapter 2.
	vm := vmMachine{ID: "vm-9", Name: "APP09", IPAddress: "10.1.20.15", NICs: []vmNIC{
		{MAC: "00:50:56:00:00:01"},
		{MAC: "00:50:56:00:00:02", IPAddresses: []string{"10.1.20.15"}},
	}}
	own, result := cxResolve(s, vm)
	if own.NIC != 2 || result.NIC != 2 || own.Address != "172.16.40.15/24" {
		t.Fatalf("the rule must go to adapter 2: %+v %+v", own, result)
	}
	// With no adapters recorded the VM-wide address still counts for adapter 1.
	own, _ = cxResolve(s, vmMachine{ID: "vm-10", Name: "APP10", IPAddress: "10.1.20.16"})
	if own.NIC != 1 || own.Address != "172.16.40.16/24" {
		t.Fatalf("no adapters: %+v", own)
	}
}

func TestReIPStoresShareOneLockPerFolder(t *testing.T) {
	dir := t.TempDir()
	if newReIPStore(dir) != newReIPStore(dir) {
		t.Fatal("two requests got two stores of one file")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := newReIPStore(dir).Save(reipSet{Name: fmt.Sprintf("Set %d", i), Rules: []reipRule{{From: "10.1.20.0/24", To: "172.16.40.0/24"}}}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	sets, err := newReIPStore(dir).List()
	if err != nil || len(sets) != 8 {
		t.Fatalf("saves overwrote each other: %d %v", len(sets), err)
	}
}
