package continuousrepl

import (
	"math"
	"math/bits"
	"time"
)

// AdaptiveLimits applies only to the isolated group owner. Maximum is
// the aggregate ceiling for logical payload bytes per second, including
// retries. Minimum is the lowest pacing setting, never a throughput
// guarantee. The per-group targets describe storage and receipt budgets
// at Maximum, excluding pacing and idle time. They scale with the group
// interval at a lower rate. Choose them with the group size in mind.
type AdaptiveLimits struct {
	Minimum, Maximum              int64
	StorageTarget, ResponseTarget time.Duration
}

func (p AdaptiveLimits) valid() bool {
	return p.Minimum > 0 && p.Maximum >= p.Minimum && p.StorageTarget > 0 && p.ResponseTarget > 0
}

type feedback struct {
	rate             int64
	mean             GroupDelay
	sampled          bool
	good, slow, hold int
	recovery         *recoveryWindow
}

// Keep the same allowed share of the group interval at a lower rate.
// A fixed cost just over budget at the ceiling should not continue to
// drive the rate down when each group is already paced further apart.
// Compute floor(target * ceiling / rate) with a 128-bit product and
// saturate the duration if the quotient does not fit.
func serviceBudget(target time.Duration, ceiling, rate int64) time.Duration {
	hi, lo := bits.Mul64(uint64(target), uint64(ceiling))
	if hi >= uint64(rate) {
		return math.MaxInt64
	}
	ns, _ := bits.Div64(hi, lo, uint64(rate))
	if ns > math.MaxInt64 {
		return math.MaxInt64
	}
	return time.Duration(ns)
}

func quietService(v, target time.Duration) bool { return v < target-target/4 }

// Smooth the two disjoint costs independently. A fast acknowledgement
// cannot mask a slow sync (or vice versa). Durations are nonnegative,
// so a difference is safe even at the largest representable value.
func (f *feedback) observe(p AdaptiveLimits, d GroupDelay, failed, queued bool) {
	// Keep the full timing in AdaptiveStep, but bound one outlier's
	// influence on later turns. This comparison also proves the
	// multiplication cannot overflow.
	clip := func(v, target time.Duration) time.Duration {
		if v/4 >= target {
			return 4 * target
		}
		return v
	}
	storage := serviceBudget(p.StorageTarget, p.Maximum, f.rate)
	response := serviceBudget(p.ResponseTarget, p.Maximum, f.rate)
	d.Storage = clip(d.Storage, storage)
	d.Response = clip(d.Response, response)
	if !f.sampled {
		f.mean = d
		f.sampled = true
	} else {
		update := func(old, next time.Duration) time.Duration {
			step := (next - old) / 4
			if step == 0 {
				return next
			}
			return old + step
		}
		f.mean.Storage = update(f.mean.Storage, d.Storage)
		f.mean.Response = update(f.mean.Response, d.Response)
	}
	if f.hold > 0 {
		f.hold--
	}
	var earlyLimit int64
	if f.recovery != nil {
		earlyLimit = f.recovery.probe(f, p, d, failed, queued)
	}
	// Errors reduce the next rate immediately. Otherwise require two
	// successive high readings with high averages. Use a lower threshold
	// for increases. By default require four healthy groups with more
	// input. Both policies observe the same hold after a cut.
	switch {
	case failed:
	case d.Storage > storage && f.mean.Storage > storage || d.Response > response && f.mean.Response > response:
		f.good = 0
		if f.hold > 0 {
			return
		}
		f.slow++
		if f.slow < 2 {
			return
		}
	default:
		f.slow = 0
		if f.hold > 0 || !quietService(f.mean.Storage, storage) || !quietService(f.mean.Response, response) {
			f.good = 0
			return
		}
		// Filling capture in batches can empty it every fourth group
		// (or sooner). A quiet boundary neither earns a higher rate nor
		// erases prior healthy service. Latency or failure still resets it.
		if !queued {
			return
		}
		f.good++
		if f.good == 4 || earlyLimit != 0 {
			if f.recovery != nil {
				f.recovery.healthy = 0
			}
			// Add at most one eighth of the range, rounded up, with
			// saturation before addition even for a MaxInt64 ceiling.
			step := (p.Maximum - p.Minimum) / 8
			if (p.Maximum-p.Minimum)%8 != 0 {
				step++
			}
			next := p.Maximum
			if f.rate < p.Maximum-step {
				next = f.rate + step
			}
			if f.good < 4 && next > earlyLimit {
				next = earlyLimit
			}
			f.good = 0
			// Do not probe a new rate already above budget at the observed
			// cost. This also handles very small integer rate ranges.
			if f.mean.Storage <= serviceBudget(p.StorageTarget, p.Maximum, next) && f.mean.Response <= serviceBudget(p.ResponseTarget, p.Maximum, next) {
				f.rate = next
			}
		}
		return
	}
	f.slow, f.good, f.hold = 0, 0, 4
	f.rate -= 1 + (f.rate-1)/4
	if f.rate < p.Minimum {
		f.rate = p.Minimum
	}
}

// Charge a full first group. On a busy link subtract only measured work
// after the last dispatch and preparation of this attempt. Both are
// disjoint and between dispatches. Discard any surplus, including long
// stalls. No accumulated credit, burst on startup or multiplication by
// the number of sources. Every inter-dispatch interval still covers the
// new group's charge at its chosen rate.
type groupMeter struct {
	active  bool
	service time.Duration
}

func (m *groupMeter) charge(size, rate int64, preparation time.Duration) time.Duration {
	d := groupWait(size, rate)
	if !m.active {
		return d
	}
	service := m.service
	*m = groupMeter{}
	if service >= d || preparation >= d-service {
		return 0
	}
	return d - service - preparation
}
