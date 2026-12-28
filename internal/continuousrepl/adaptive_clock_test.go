package continuousrepl

import (
	"os"
	"testing"
	"time"
)

// This is a clock model using the same meter and feedback as Step.
// No journal or wire bytes are moved here. The rotation and load tests
// separately check real journals. Each of four independent writers
// offers one 256 KiB group per interval. A trace index represents any
// demand that has not yet fit the 13-group per-stream budget.
func TestAdaptiveClockStudy(t *testing.T) {
	span := time.Minute
	if os.Getenv("SIMM_ADAPTIVE_DAY") == "1" {
		span = 24 * time.Hour
	}
	for _, mib := range []int{4, 8, 16} {
		var times [3]time.Duration
		for i, mode := range []string{"fixed", "credit", "adaptive"} {
			times[i] = modelLink(t, mode, span, mib)
		}
		if mib >= 8 && !(times[1] < times[2] && times[2] < times[0]) {
			t.Fatal("unexpected modeled cost order", mib, times)
		}
	}
}

func modelLink(t *testing.T, mode string, span time.Duration, mib int) time.Duration {
	const streams = 4
	const size = 256 << 10
	const depth = 13
	const prep = 6 * time.Millisecond
	p := AdaptiveLimits{linkRate / 4, linkRate, 25 * time.Millisecond, 6 * time.Millisecond}
	interval := time.Second / time.Duration(mib)
	total := int(span / interval)
	realStart := time.Now()
	var f [streams]feedback
	var ack, dispatches [streams]int
	var retry [streams]bool
	for i := range f {
		f[i].rate = p.Maximum
	}
	var meter groupMeter
	var peak, stored, confirmed, next, attempts, lost, changes int
	var now, last, oldest time.Duration
	for confirmed < total*streams {
		due := int(now/interval) + 1
		if due > total {
			due = total
		}
		queued, ready, index := 0, 0, -1
		for j := 0; j < streams; j++ {
			i := (next + j) % streams
			n := due - ack[i]
			if n < 0 {
				t.Fatal("early arrival")
			}
			queued += n
			if n > depth {
				n = depth
			}
			ready += n
			if n > 0 && index < 0 {
				index = i
			}
		}
		if queued > peak {
			peak = queued
		}
		if ready > stored {
			stored = ready
		}
		if index < 0 {
			if due == total {
				t.Fatal("lost scheduled work")
			}
			now = time.Duration(due) * interval
			meter = groupMeter{}
			continue
		}
		i := index
		next = (i + 1) % streams
		a := &f[i]
		if mode == "fixed" {
			meter = groupMeter{}
		}
		now += prep + meter.charge(size, a.rate, prep)
		if now-last < groupWait(size, a.rate) || a.rate < p.Minimum || a.rate > p.Maximum {
			t.Fatal("broken shared ceiling")
		}
		last = now
		attempts++
		dispatches[i]++
		// Repeated slow storage on the first peer, long replies and an
		// uncertain receipt on the second, a single stall per period on
		// the third. The fourth stays healthy throughout.
		pos := ack[i] % 192
		cost := GroupDelay{Storage: prep + 8*time.Millisecond, Response: 3 * time.Millisecond}
		if i == 0 && pos >= 8 && pos < 20 {
			cost.Storage += 60 * time.Millisecond
		}
		if i == 1 && pos >= 24 && pos < 36 {
			cost.Response += 40 * time.Millisecond
		}
		if i == 2 && pos == 40 {
			cost.Storage += 2 * time.Second
		}
		now += cost.Storage - prep + cost.Response
		meter = groupMeter{true, cost.Storage - prep + cost.Response}
		failed := i == 1 && pos == 7 && !retry[i]
		if mode == "adaptive" {
			previous := a.rate
			a.observe(p, cost, failed, due-ack[i] > 1)
			if previous != a.rate {
				changes++
			}
			if i == 3 && a.rate != p.Maximum {
				t.Fatal("healthy peer rate changed")
			}
		}
		retry[i] = failed
		if failed {
			lost++
			continue
		}
		if lag := now - time.Duration(ack[i])*interval; lag > oldest {
			oldest = lag
		}
		ack[i]++
		confirmed++
	}
	if stored > streams*depth || lost != (total+184)/192 || confirmed+lost != attempts || confirmed != streams*total ||
		mib == 16 && (stored != streams*depth || peak <= stored || now <= span) || mode == "adaptive" && changes == 0 {
		t.Fatal(ack, lost, attempts, stored, peak, changes)
	}
	for i, n := range ack {
		expected := total
		if i == 1 {
			expected += lost
		}
		if n != total || retry[i] || dispatches[i] != expected {
			t.Fatal("starved", ack, dispatches)
		}
	}
	t.Logf("model mode=%s offer_mib=%d span=%v groups=%d retry_groups=%d turns=%d changes=%d resident_groups=%d peak_due=%d virtual_finish=%v oldest=%v real_ns=%d", mode, mib, span, confirmed, lost, attempts, changes, stored, peak, now, oldest, time.Since(realStart).Nanoseconds())
	return now
}
