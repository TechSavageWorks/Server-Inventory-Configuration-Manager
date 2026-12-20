package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReplMovedNetPlanGivesTheOldAddressOnlyWhenCertain(t *testing.T) {
	old := replStaticIP{Guid: "{OLD}", IPs: []string{"10.47.0.30"}, Masks: []string{"255.255.255.0"}, Gateways: []string{"10.47.0.1"}, DNS: "10.47.0.10"}
	newNIC := replLiveNIC{Guid: "{NEW}", Ethernet: true, Up: true}
	if target, s, why := replMovedNetPlan([]replStaticIP{old}, []replLiveNIC{newNIC}); target != "{NEW}" || s.IPs[0] != "10.47.0.30" || why != "" {
		t.Fatalf("lab case: %q %v %q", target, s, why)
	}
	cases := []struct {
		name   string
		static []replStaticIP
		live   []replLiveNIC
		want   string
	}{
		{"has address", []replStaticIP{old}, []replLiveNIC{{Guid: "{NEW}", Ethernet: true, Up: true, Usable: true}}, "already has an address"},
		{"old was DHCP", nil, []replLiveNIC{newNIC}, "no adapter of the old server"},
		{"static is the live one", []replStaticIP{{Guid: "{new}", IPs: []string{"10.0.0.5"}}}, []replLiveNIC{newNIC}, "no adapter of the old server"},
		{"two old", []replStaticIP{old, {Guid: "{OLD2}", IPs: []string{"10.1.0.5"}}}, []replLiveNIC{newNIC}, "2 adapters with static"},
		{"two new", []replStaticIP{old}, []replLiveNIC{newNIC, {Guid: "{NEW2}", Ethernet: true, Up: true}}, "2 connected adapters"},
		{"cable out", []replStaticIP{old}, []replLiveNIC{{Guid: "{NEW}", Ethernet: true}}, "no connected network adapter"},
	}
	for _, c := range cases {
		if target, _, why := replMovedNetPlan(c.static, c.live); target != "" || !strings.Contains(why, c.want) {
			t.Errorf("%s: target %q, reason %q, want %q", c.name, target, why, c.want)
		}
	}
}

type movedNetPlatform struct {
	*replFakePlatform
	static   []replStaticIP
	live     []replLiveNIC
	set      []string
	restarts int
}

func (p *movedNetPlatform) Uptime() time.Duration { return time.Hour }
func (p *movedNetPlatform) MovedNetState() ([]replStaticIP, []replLiveNIC, error) {
	return p.static, p.live, nil
}
func (p *movedNetPlatform) SetStaticIP(adapter string, s replStaticIP) error {
	p.set = append(p.set, adapter+"="+strings.Join(s.IPs, ","))
	return nil
}
func (p *movedNetPlatform) Restart(string, func(string)) error { p.restarts++; return nil }

func TestReplMovedServerGetsItsAddressBackOnceAndRestarts(t *testing.T) {
	p := &movedNetPlatform{replFakePlatform: &replFakePlatform{},
		static: []replStaticIP{{Guid: "{OLD}", IPs: []string{"10.47.0.30"}, Masks: []string{"255.255.255.0"}}},
		live:   []replLiveNIC{{Guid: "{NEW}", Ethernet: true, Up: true}}}
	a, err := newReplAgent(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	a.restoreMovedNetwork(stop) // not a moved server: nothing happens
	if len(p.set) != 0 {
		t.Fatal("acted on a server that was not moved")
	}
	a.moved = map[string]bool{"j1": true}
	a.restoreMovedNetwork(stop)
	if len(p.set) != 1 || p.set[0] != "{NEW}=10.47.0.30" || p.restarts != 1 {
		t.Fatalf("set %v, restarts %d", p.set, p.restarts)
	}
	raw, err := os.ReadFile(filepath.Join(a.dir, replMovedNetFile))
	if err != nil {
		t.Fatal(err)
	}
	var rec replMovedNetRecord
	if json.Unmarshal(raw, &rec) != nil || rec.Result != "restored" || rec.Adapter != "{NEW}" {
		t.Fatalf("record %s", raw)
	}
	a.restoreMovedNetwork(stop) // at most once, even if the address is lost again
	if len(p.set) != 1 || p.restarts != 1 {
		t.Fatal("acted twice")
	}
}
