package continuousrepl

import "time"

// AdaptiveLimits applies only to the isolated group owner. Maximum is
// the aggregate ceiling for logical payload bytes per second, including
// retries. Minimum is the lowest pacing setting, never a throughput
// guarantee. The two per-group latency budgets exclude pacing and idle
// time. Choose them with the delivery ring and group size in mind.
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
}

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
	d.Storage = clip(d.Storage, p.StorageTarget)
	d.Response = clip(d.Response, p.ResponseTarget)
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
	// Errors reduce the next rate immediately. Otherwise require two
	// successive high readings with high averages. Use a lower threshold
	// for increases, require four healthy groups with more input and
	// hold after a cut.
	quiet := func(v, target time.Duration) bool { return v < target-target/4 }
	switch {
	case failed:
	case d.Storage > p.StorageTarget && f.mean.Storage > p.StorageTarget ||
		d.Response > p.ResponseTarget && f.mean.Response > p.ResponseTarget:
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
		if f.hold > 0 || !quiet(f.mean.Storage, p.StorageTarget) || !quiet(f.mean.Response, p.ResponseTarget) {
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
		if f.good == 4 {
			f.good = 0
			// Add at most one eighth of the range, rounded up, with
			// saturation before addition even for a MaxInt64 ceiling.
			step := (p.Maximum - p.Minimum) / 8
			if (p.Maximum-p.Minimum)%8 != 0 {
				step++
			}
			if f.rate >= p.Maximum-step {
				f.rate = p.Maximum
			} else {
				f.rate += step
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
