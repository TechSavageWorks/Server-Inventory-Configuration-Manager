package screens

import (
	"strings"
	"testing"
)

func TestIPMaskAndReip(t *testing.T) {
	if x := IPMaskParse("10.0.20.15 255.255.255.0"); x == nil || x.CIDR != "10.0.20.15/24" {
		t.Fatal(x)
	}
	if x := IPMaskParse("10.0.20.15 / 255.255.255.0 (/24)"); x == nil || x.Prefix != 24 {
		t.Fatal("round trip")
	}
	if IPMaskParse("10.0.20.15 255.0.255.0") != nil || IPMaskParse("10.0.20.300/24") != nil {
		t.Fatal("bad masks pass")
	}
	if IPMaskText("10.0.20.15/24") != "10.0.20.15 / 255.255.255.0 (/24)" || IPMaskOf(20) != "255.255.240.0" {
		t.Fatal(IPMaskText("10.0.20.15/24"))
	}
	c := NewCx()
	c.Reip = &CxReip{Name: "Datacenter B", Rules: []ReipRule{{From: "10.1.20.0 255.255.255.0", To: "172.16.40.0 255.255.255.0", Gateway: "172.16.40.1", DNS: "172.16.0.10, 172.16.0.11"}}}
	app := InvVM{ID: "vm-1", Name: "APP01", NICs: []InvNIC{{StaticAddresses: []string{"10.1.20.15/24"}, DNSServers: []string{"10.1.0.10"}, DNSSuffix: "corp.example.com"}}}
	gw := InvVM{ID: "vm-2", Name: "GW01", NICs: []InvNIC{{IPAddresses: []string{"10.1.20.1"}}}}
	other := InvVM{ID: "vm-3", Name: "FS01", NICs: []InvNIC{{IPAddresses: []string{"192.0.2.10"}}}}
	lin := InvVM{ID: "vm-4", Name: "WEB01", GuestOS: "Ubuntu Linux (64-bit)"}
	if r := c.Resolve(app); r == nil || r.From != "rule" || r.Addr != "172.16.40.15/24" {
		t.Fatalf("%+v", r)
	}
	if r := c.Resolve(gw); r == nil || r.Why != "172.16.40.1 is the rule's gateway" {
		t.Fatalf("%+v", r)
	}
	if r := c.Resolve(other); r == nil || r.Why != "its address is in no rule's source subnet" {
		t.Fatalf("%+v", r)
	}
	if r := c.Resolve(lin); r == nil || r.Why != "no IPv4 address was recorded for it" || !lin.IsLinux() {
		t.Fatalf("%+v", r)
	}
	c.VMs["vm-3"] = &CxVM{Address: "192.0.2.50 255.255.255.0", Gateway: "192.0.2.1", Services: "W3SVC, WAS", Command: "iisreset", CmdMinutes: "5"}
	c.VMs["vm-4"] = &CxVM{Services: "nginx", Command: "true"}
	c.DNS = CxDNS{Enabled: true, Approved: map[string]string{"vm-1": "h1", "vm-2": "h2"}}
	vms := []InvVM{app, gw, other, lin}
	s := c.Settings(vms)
	if s.Error != "Name the Windows DNS server whose records change" || s.Empty {
		t.Fatal(s.Error)
	}
	if len(s.VMs) != 1 || s.VMs[0].Address != "192.0.2.50/24" || s.VMs[0].Command != "iisreset" || s.VMs[0].CommandMinutes != 5 || len(s.VMs[0].Services) != 2 {
		t.Fatalf("%+v", s.VMs)
	}
	if s.DNS.Approved["vm-1"] != "h1" || s.DNS.Approved["vm-2"] != "" || s.Reip == nil || s.Reip.Rules[0].From != "10.1.20.0/24" {
		t.Fatalf("%+v", s.DNS.Approved)
	}
	if m := c.Moving(vms); len(m) != 2 {
		t.Fatal(len(m))
	}
	srv, zone, _, why := CxGuess(vms)
	if srv != "10.1.0.10" || zone != "corp.example.com" || !strings.Contains(why, "DNS suffix") {
		t.Fatal(srv, zone)
	}
	var errs []string
	if RulesOut([]ReipRule{{From: "10.1.20.0", To: "x"}}, &errs); len(errs) != 1 || !strings.HasPrefix(errs[0], "Re-IP rule 1: type the source subnet") {
		t.Fatal(errs)
	}
}
