package main

import (
	"testing"
	"time"
)

func TestNetworkUseComputesRatesAndKeepsHistory(t *testing.T) {
	var m nuMeter
	t0 := time.Date(2026, 12, 9, 2, 0, 0, 0, time.UTC)
	v := m.Add(t0, []nuCounter{{Name: "Ethernet", LinkBits: 10_000_000_000, In: 1000, Out: 1000}})
	if len(v.History) != 0 || v.InBits != 0 {
		t.Fatalf("the first reading has no rate: %+v", v)
	}
	// 2 seconds later: 500 MB in, 1 MB out.
	v = m.Add(t0.Add(2*time.Second), []nuCounter{{Name: "Ethernet", LinkBits: 10_000_000_000, In: 1000 + 500_000_000, Out: 1000 + 1_000_000}})
	if v.InBits != 2_000_000_000 || v.OutBits != 4_000_000 {
		t.Fatalf("rates %+v", v)
	}
	if v.Adapters[0].Percent != 20 || len(v.History) != 1 {
		t.Fatalf("percent or history %+v", v)
	}
	// Too soon: same view.
	if again := m.Add(t0.Add(2500*time.Millisecond), nil); again.InBits != v.InBits {
		t.Fatal("a reading inside the minimum gap changes nothing")
	}
	// A counter that went back (adapter reset) gives no rate, never a negative one.
	v = m.Add(t0.Add(4*time.Second), []nuCounter{{Name: "Ethernet", LinkBits: 10_000_000_000, In: 10, Out: 10}})
	if v.InBits != 0 || v.OutBits != 0 {
		t.Fatalf("reset counters %+v", v)
	}
	for i := 0; i < nuHistory+10; i++ {
		v = m.Add(t0.Add(time.Duration(6+2*i)*time.Second), []nuCounter{{Name: "Ethernet", LinkBits: 1, In: uint64(100 * i), Out: 0}})
	}
	if len(v.History) != nuHistory {
		t.Fatalf("history %d", len(v.History))
	}
	if v.Adapters[0].Percent != 100 {
		t.Fatal("percent is capped at 100")
	}
}

func TestAggregateNetworkUseSumsSortsCapsAndIgnoresUnreachable(t *testing.T) {
	var agg nuAggregateMeter
	t0 := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	v := agg.AddSnapshot(t0, []nuTargetSummary{
		{ID: "t1", Name: "SCALE-01", LinkBits: 10_000_000_000, InBits: 400_000_000, OutBits: 10_000_000, Reachable: true},
		{ID: "t2", Name: "HV-02", LinkBits: 25_000_000_000, InBits: 1_200_000_000, OutBits: 50_000_000, Reachable: true},
		{ID: "t3", Name: "OLD-03", LinkBits: 10_000_000_000, InBits: 999_000_000, Reachable: true, Unsupported: true, Error: "Update target"},
		{ID: "t4", Name: "DOWN-04", LinkBits: 10_000_000_000, InBits: 999_000_000, Reachable: false, Error: "Offline"},
	})

	if v.Scope != "targets" || v.Error != "" || v.Unsupported {
		t.Fatalf("unexpected aggregate metadata: %+v", v)
	}
	if v.InBits != 1_600_000_000 || v.OutBits != 60_000_000 || v.LinkBits != 35_000_000_000 {
		t.Fatalf("unexpected sums: in=%v out=%v link=%v", v.InBits, v.OutBits, v.LinkBits)
	}
	if len(v.History) != 1 || v.History[0].InBits != 1_600_000_000 {
		t.Fatalf("expected initial history point, got %+v", v.History)
	}
	if len(v.Targets) != 4 || v.Targets[0].ID != "t2" || v.Targets[1].ID != "t1" {
		t.Fatalf("expected busiest reachable target first: %+v", v.Targets)
	}

	// Minimum gap keeps previous snapshot.
	same := agg.AddSnapshot(t0.Add(500*time.Millisecond), []nuTargetSummary{{ID: "t1", Name: "SCALE-01", LinkBits: 1, InBits: 1, Reachable: true}})
	if same.InBits != 1_600_000_000 {
		t.Fatalf("expected nuMinGap to preserve last reading, got %v", same.InBits)
	}

	for i := 1; i < nuHistory+10; i++ {
		v = agg.AddSnapshot(t0.Add(time.Duration(i*2)*time.Second), []nuTargetSummary{
			{ID: "t1", Name: "SCALE-01", LinkBits: 10_000_000_000, InBits: float64(i * 1_000_000), Reachable: true},
		})
	}
	if len(v.History) != nuHistory {
		t.Fatalf("expected history capped at %d, got %d", nuHistory, len(v.History))
	}

	// When all paired targets are older (unsupported), flag Unsupported without panicking.
	vOld := agg.AddSnapshot(t0.Add(10*time.Minute), []nuTargetSummary{
		{ID: "t3", Name: "OLD-03", Reachable: true, Unsupported: true, Error: "Update target"},
	})
	if !vOld.Unsupported || vOld.Error == "" || vOld.LinkBits != 0 {
		t.Fatalf("expected unsupported flag and notice, got %+v", vOld)
	}

	// Panic recovery and empty-adapter handling in nuSample.
	var m nuMeter
	vp := nuSample(&m, t0, func() ([]nuCounter, error) { panic("boom") })
	if vp.Error == "" || vp.Scope != "local" {
		t.Fatalf("expected panic to be caught as local error: %+v", vp)
	}
	ve := nuSample(&m, t0.Add(2*time.Second), func() ([]nuCounter, error) { return nil, nil })
	if ve.Error == "" {
		t.Fatalf("expected empty adapter list error")
	}
}

// Rule 297: PCRODBROCNEW-TA (Windows Server 2025 on Scale HyperCore, VirtIO
// NIC at 10 Gbit/s) showed This computer at 54.6 Kbit/s while D:'s copy ran
// at 657 Mbit/s. The meter now reads every interface row, leaves out the ones
// that carry no traffic of their own and takes the busiest row of each
// physical adapter.
func nuSyntheticTable(step uint64) []nuIfRow {
	mac := []byte{0x7c, 0x4c, 0x58, 0x01, 0x02, 0x03}
	return []nuIfRow{
		// Loopback: huge counters, never a link.
		{Luid: 1, Alias: "Loopback Pseudo-Interface 1", Type: 24, OperStatus: 1, TxLink: 1073741824, RxLink: 1073741824, InOctets: step * 9e9, OutOctets: step * 9e9},
		// ISATAP tunnel and Teredo: up, but tunnels.
		{Luid: 2, Alias: "isatap.example.com", Type: 131, TunnelType: 13, OperStatus: 1, TxLink: 100000, RxLink: 100000, InOctets: step * 5e8},
		{Luid: 3, Alias: "Teredo", Type: 6, TunnelType: 14, OperStatus: 1, TxLink: 100000, RxLink: 100000, InOctets: step * 5e8},
		// A disconnected second NIC.
		{Luid: 4, Alias: "Ethernet 2", Type: 6, OperStatus: 1, MediaConnectState: 2, Phys: []byte{0, 0x15, 0x5d, 9, 9, 9}, TxLink: 1e9, RxLink: 1e9, InOctets: step * 5e8},
		// The VirtIO adapter: its plain octet totals barely move, while the
		// unicast octets carry the 657 Mbit/s copy.
		{Luid: 5, Alias: "Ethernet", Type: 6, OperStatus: 1, MediaConnectState: 1, Flags: 0x01, Phys: mac, TxLink: 10e9, RxLink: 10e9,
			InOctets: 1000 + step*13650, InUcast: 1000 + step*164_250_000, OutOctets: 500 + step*2000, OutUcast: 500 + step*3_000_000},
		// Its WFP filter row: same adapter, same traffic, must not add twice.
		{Luid: 6, Alias: "Ethernet-WFP Native MAC Layer LightWeight Filter-0000", Type: 6, OperStatus: 1, MediaConnectState: 1, Flags: 0x02, Phys: mac, TxLink: 10e9, RxLink: 10e9,
			InOctets: step * 164_250_000, OutOctets: step * 3_000_000},
		// Down adapter.
		{Luid: 7, Alias: "Ethernet 3", Type: 6, OperStatus: 2, TxLink: 1e9, RxLink: 1e9},
	}
}

func TestNetworkUsePicksTrafficAdaptersAndSumsEachOnce(t *testing.T) {
	picked := nuPickCounters(nuSyntheticTable(1))
	if len(picked) != 2 {
		t.Fatalf("only the VirtIO adapter and its filter row carry traffic: %+v", picked)
	}
	if picked[0].Group != picked[1].Group || !picked[1].Filter || picked[0].Filter {
		t.Fatalf("filter row grouped with its adapter: %+v", picked)
	}
	var m nuMeter
	t0 := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	m.Add(t0, nuPickCounters(nuSyntheticTable(1)))
	v := m.Add(t0.Add(2*time.Second), nuPickCounters(nuSyntheticTable(3)))
	// 2 steps of 164,250,000 bytes in 2 seconds = 1,314 Mbit/s.
	if v.InBits != 1_314_000_000 || v.OutBits != 24_000_000 {
		t.Fatalf("the VirtIO adapter's traffic is counted once: in=%v out=%v", v.InBits, v.OutBits)
	}
	if len(v.Adapters) != 1 || v.Adapters[0].Name != "Ethernet" || v.LinkBits != 10e9 {
		t.Fatalf("one adapter named after the miniport, link 10 Gbit/s: %+v", v)
	}
	if v.Adapters[0].Percent < 13 || v.Adapters[0].Percent > 13.2 {
		t.Fatalf("percent of the link %v", v.Adapters[0].Percent)
	}
}

// Rule 368: Server2025, a Hyper-V host with one 1 Gbit/s NIC, showed "0% of
// 252 Gbit/s": every vEthernet (10 Gbit/s each) and WireGuard (100 Gbit/s)
// was added to the link, and their traffic was counted again.
func nuTestRow(luid uint64, alias string, mac byte, flags uint8, link, in uint64) nuIfRow {
	return nuIfRow{Luid: luid, Alias: alias, Type: 6, OperStatus: 1, MediaConnectState: 1, Flags: flags,
		Phys: []byte{0, 0x15, 0x5d, 0, 0, mac}, TxLink: link, RxLink: link, InOctets: in}
}

func nuTestVPN(luid uint64, alias string, ifType uint32, link, in uint64) nuIfRow {
	return nuIfRow{Luid: luid, Alias: alias, Type: ifType, OperStatus: 1, MediaConnectState: 1, TxLink: link, RxLink: link, InOctets: in}
}

func TestNetworkUseCountsOnlyRealLinks(t *testing.T) {
	const mb = 1_000_000
	const hw, filter, connector = 0x01 | 0x04, 0x02, 0x04
	for _, c := range []struct {
		name  string
		rows  func(n uint64) []nuIfRow // counters after n seconds
		link  uint64
		in    float64
		names []string
	}{
		{"Hyper-V host with vEthernets and a VPN", func(n uint64) []nuIfRow {
			return []nuIfRow{
				// vEthernet sharing the NIC's address, busier with VM traffic
				// that never reaches the cable, and with its own filter row.
				nuTestRow(1, "vEthernet (External)", 1, 0, 10e9, n*400*mb),
				nuTestRow(2, "vEthernet (External)-WFP Native MAC Layer LightWeight Filter-0000", 1, filter, 10e9, n*400*mb),
				nuTestRow(3, "Ethernet", 1, hw, 1e9, n*50*mb),
				nuTestRow(4, "Ethernet-WFP Native MAC Layer LightWeight Filter-0000", 1, filter, 1e9, n*50*mb),
				nuTestRow(5, "vEthernet (Default Switch)", 2, 0, 10e9, n*30*mb),
				nuTestRow(6, "vEthernet (Lab)", 3, 0, 10e9, n*30*mb),
				nuTestVPN(7, "wg0", 53, 100e9, n*40*mb),
				nuTestVPN(8, "Office VPN", 23, 100e9, n*40*mb),
			}
		}, 1e9, 400 * mb, []string{"Ethernet"}},
		{"NIC team", func(n uint64) []nuIfRow {
			return []nuIfRow{
				nuTestRow(1, "Team1", 1, 0, 2e9, n*70*mb),
				nuTestRow(2, "NIC1", 1, hw, 1e9, n*40*mb),
				nuTestRow(3, "NIC2", 2, hw, 1e9, n*30*mb),
			}
		}, 2e9, 560 * mb, []string{"NIC1", "NIC2"}},
		{"inside a VM", func(n uint64) []nuIfRow {
			return []nuIfRow{nuTestRow(1, "Ethernet", 1, hw, 10e9, n*50*mb), nuTestVPN(2, "wg0", 53, 100e9, n*50*mb)}
		}, 10e9, 400 * mb, []string{"Ethernet"}},
		{"VM with an accelerated adapter", func(n uint64) []nuIfRow {
			return []nuIfRow{nuTestRow(1, "Ethernet", 1, hw, 40e9, n*50*mb), nuTestRow(2, "Ethernet 2", 1, hw, 40e9, n*49*mb)}
		}, 40e9, 400 * mb, []string{"Ethernet"}},
		{"no hardware row, one with a connector", func(n uint64) []nuIfRow {
			return []nuIfRow{nuTestRow(1, "Ethernet", 1, connector, 10e9, n*50*mb), nuTestRow(2, "vEthernet (NAT)", 2, 0, 10e9, n*50*mb)}
		}, 10e9, 400 * mb, []string{"Ethernet"}},
		{"only a virtual adapter and a VPN", func(n uint64) []nuIfRow {
			return []nuIfRow{nuTestRow(1, "vEthernet (NAT)", 1, 0, 10e9, n*50*mb), nuTestVPN(2, "wg0", 53, 100e9, n*50*mb)}
		}, 10e9, 400 * mb, []string{"vEthernet (NAT)"}},
		{"only a VPN", func(n uint64) []nuIfRow {
			return []nuIfRow{nuTestVPN(1, "wg0", 53, 100e9, n*50*mb)}
		}, 100e9, 400 * mb, []string{"wg0"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var m nuMeter
			t0 := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
			m.Add(t0, nuPickCounters(c.rows(1)))
			v := m.Add(t0.Add(2*time.Second), nuPickCounters(c.rows(3)))
			if v.LinkBits != c.link || v.InBits != c.in {
				t.Fatalf("link %d in %v, want link %d in %v: %+v", v.LinkBits, v.InBits, c.link, c.in, v.Adapters)
			}
			if len(v.Adapters) != len(c.names) {
				t.Fatalf("adapters %+v, want %v", v.Adapters, c.names)
			}
			for i, name := range c.names {
				if v.Adapters[i].Name != name {
					t.Fatalf("adapters %+v, want %v", v.Adapters, c.names)
				}
			}
		})
	}
}

func TestNetworkUseSumsSeparateAdapters(t *testing.T) {
	var m nuMeter
	t0 := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	read := func(n uint64) []nuCounter {
		return nuPickCounters([]nuIfRow{
			{Luid: 10, Alias: "Ethernet", Type: 6, OperStatus: 1, Phys: []byte{1, 2, 3, 4, 5, 6}, TxLink: 10e9, RxLink: 10e9, InOctets: n * 100_000_000},
			{Luid: 11, Alias: "Ethernet 2", Type: 6, OperStatus: 1, Phys: []byte{1, 2, 3, 4, 5, 7}, TxLink: 1e9, RxLink: 1e9, InOctets: n * 25_000_000},
		})
	}
	m.Add(t0, read(1))
	v := m.Add(t0.Add(2*time.Second), read(2))
	if v.InBits != 500_000_000 || v.LinkBits != 11e9 || len(v.Adapters) != 2 || v.Adapters[0].Name != "Ethernet" {
		t.Fatalf("two NICs add up: %+v", v)
	}
}

func TestNetworkUseCounterWrapAndReset(t *testing.T) {
	// A 32-bit counter that wrapped near its top gives the bytes across the wrap.
	if d := nuDelta(0xFFFF0000, 0x10000, 2, 10e9); d != 0x20000 {
		t.Fatalf("32-bit wrap %d", d)
	}
	// A counter that went back from low down is a reset: no rate.
	if d := nuDelta(500_000_000, 10, 2, 10e9); d != 0 {
		t.Fatalf("reset %d", d)
	}
	// A 64-bit counter going back is a reset too.
	if d := nuDelta(1<<40, 5, 2, 10e9); d != 0 {
		t.Fatalf("64-bit reset %d", d)
	}
	var m nuMeter
	t0 := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	c := func(in, out uint64) []nuCounter {
		return []nuCounter{{Key: "luid:5", Name: "Ethernet", LinkBits: 10e9, In: in, Out: out}}
	}
	m.Add(t0, c(1<<40, 1<<40))
	// The adapter restarted (driver reload): In went back, Out kept counting.
	v := m.Add(t0.Add(2*time.Second), c(100, 1<<40+250_000_000))
	if v.InBits != 0 || v.OutBits != 1_000_000_000 {
		t.Fatalf("a reset direction gives no rate, the other keeps its own: %+v", v)
	}
	// The next reading counts from the reset.
	v = m.Add(t0.Add(4*time.Second), c(100+250_000_000, 1<<40+250_000_000))
	if v.InBits != 1_000_000_000 || v.OutBits != 0 {
		t.Fatalf("after reset %+v", v)
	}
}
