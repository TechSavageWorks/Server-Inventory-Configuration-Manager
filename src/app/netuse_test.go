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
