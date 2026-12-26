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

func (p *movedNetPlatform) Uptime() time.Duration       { return time.Hour }
func (p *movedNetPlatform) NeedsDomainController() bool { return false }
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
	a.jobs["j1"] = &replJob{spec: replJobSpec{ID: "j1", Name: "APP01"}}
	a.alertMoved("warning", "moved-network", "got its address back")
	p.live = []replLiveNIC{{Guid: "{NEW}", Ethernet: true, Up: true, Usable: true}} // rule 437: it has an address after the restart
	a.restoreMovedNetwork(stop)
	if n := len(a.alerts); n != 1 || !a.alerts[0].Cleared {
		t.Fatalf("the alert stays: %+v", a.alerts)
	}
	p.live = []replLiveNIC{{Guid: "{NEW}", Ethernet: true, Up: true}}
	a.restoreMovedNetwork(stop) // at most once, even if the address is lost again
	if len(p.set) != 1 || p.restarts != 1 {
		t.Fatal("acted twice")
	}
}

type movedNetStart struct {
	movedNetPlatform
	up     time.Duration
	member bool
	upAt   time.Duration // when the new adapter is connected
	dhcpAt time.Duration // when it gets an address by itself, 0 for never
}

func (p *movedNetStart) Uptime() time.Duration       { return p.up }
func (p *movedNetStart) NeedsDomainController() bool { return p.member }
func (p *movedNetStart) MovedNetState() ([]replStaticIP, []replLiveNIC, error) {
	return p.static, []replLiveNIC{{Guid: "{NEW}", Ethernet: true, Up: p.up >= p.upAt, Usable: p.dhcpAt > 0 && p.up >= p.dhcpAt}}, nil
}

// Rule 422: a member server does not wait for startup lines that cannot run.
func TestAMemberServerGetsItsAddressBackEarly(t *testing.T) {
	old := []replStaticIP{{Guid: "{OLD}", IPs: []string{"10.47.0.30"}, Masks: []string{"255.255.255.0"}}}
	for name, c := range map[string]struct {
		start movedNetStart
		want  time.Duration
	}{
		"member":              {movedNetStart{member: true}, time.Minute},
		"slow adapter":        {movedNetStart{member: true, upAt: 100 * time.Second}, 2 * time.Minute},
		"DHCP answers late":   {movedNetStart{member: true, dhcpAt: 55 * time.Second}, 4 * time.Minute},
		"no adapter at all":   {movedNetStart{member: true, upAt: time.Hour}, 4 * time.Minute},
		"workgroup or a DC":   {movedNetStart{}, 4 * time.Minute},
		"agent started later": {movedNetStart{member: true, up: 5 * time.Minute}, 5 * time.Minute},
	} {
		p := c.start
		p.static = old
		if !replMovedNetReady(&p, func(d time.Duration) bool { p.up += d; return true }) || p.up != c.want {
			t.Errorf("%s: acts %s after the start, want %s", name, p.up, c.want)
		}
	}
	p := movedNetStart{member: true}
	if replMovedNetReady(&p, func(time.Duration) bool { return false }) {
		t.Error("acts although the agent stops")
	}
}
