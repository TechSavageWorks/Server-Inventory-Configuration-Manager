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
