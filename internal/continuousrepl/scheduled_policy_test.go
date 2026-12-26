package continuousrepl

import (
	"testing"
	"time"
)

// The original schedule lets wall time alone determine how much work is
// due on resumption. Reverse the policy order without changing that clock,
// or select one policy for a matched eight-rotation backlog.
func scheduledPolicy(t *testing.T, policy string, round int) (bool, *scheduledComparison) {
	t.Helper()
	switch policy {
	case "":
		return round%2 != 0, nil
	case "reverse":
		return round%2 == 0, nil
	case "fixed", "adaptive", "recovery":
		return policy != "fixed", &scheduledComparison{policy: policy}
	default:
		t.Fatal("expected SIMM_SCHEDULED_POLICY unset, reverse, fixed, adaptive or recovery")
		return false, nil
	}
}

type scheduledComparison struct {
	policy                      string
	reading, dispatch, previous time.Time
	last                        [scheduledStreams]time.Time
	turns                       [scheduledStreams]int
	maxGap, resumeGap           time.Duration
}

const beforeOutage = 2
const outageOffers = 8
const onResume = beforeOutage + outageOffers

// For a matched comparison, keep the first two deadlines. Start the
// next eight one interval apart at the stop. After that, start offering
// again one interval after resumption. Count every real wait and overrun.
func (r *scheduledRound) matchedDeadline(n int) time.Time {
	if n < beforeOutage {
		return r.first.Add(time.Duration(n) * r.interval)
	}
	if n < onResume || r.resumed.IsZero() {
		return r.stopped.Add(time.Duration(n-beforeOutage+1) * r.interval)
	}
	return r.resumed.Add(time.Duration(n-onResume+1) * r.interval)
}

func (r *scheduledRound) matchedCount(now time.Time) int {
	var n, limit int
	switch {
	case r.stopped.IsZero():
		n, limit = 1+int(now.Sub(r.first)/r.interval), beforeOutage
	case r.resumed.IsZero():
		n, limit = beforeOutage+int(now.Sub(r.stopped)/r.interval), onResume
	default:
		n, limit = onResume+int(now.Sub(r.resumed)/r.interval), r.groups
	}
	if n > limit {
		return limit
	}
	return n
}

// Save the original monotonic reading immediately before each call to
// the sender. Check that particular group's charge, including retries,
// before averaging or subtracting any delays.
func (c *scheduledComparison) start(r *scheduledRound) {
	c.previous = r.first
	r.link.now = func() time.Time {
		c.reading = time.Now()
		return c.reading
	}
}

func (c *scheduledComparison) record(t *testing.T, step AdaptiveStep, resumed time.Time) {
	t.Helper()
	i := step.Index
	if c.dispatch.Sub(c.previous) < groupWait(step.AttemptedBytes, step.Rate) {
		t.Fatal("short inter-dispatch interval", i, step, c.dispatch.Sub(c.previous))
	}
	if !c.last[i].IsZero() {
		gap := c.dispatch.Sub(c.last[i])
		if gap > c.maxGap {
			c.maxGap = gap
		}
		if !resumed.IsZero() && !c.last[i].Before(resumed) && gap > c.resumeGap {
			c.resumeGap = gap
		}
	}
	c.previous, c.last[i] = c.dispatch, c.dispatch
	c.turns[i]++
}

func (c *scheduledComparison) report(t *testing.T, r *scheduledRound, round int) {
	t.Helper()
	for _, n := range c.turns {
		if n != r.groups+6 {
			t.Fatal("unequal turn count", c.turns)
		}
	}
	// report runs after scheduledLatency sorted all three slices.
	p99 := func(x []time.Duration) int64 { return x[(99*len(x)+99)/100-1].Nanoseconds() }
	t.Logf("matched policy=%s round=%d turns_per_stream=%d max_gap_ns=%d resume_gap_ns=%d admission99_ns=%d durable99_ns=%d total99_ns=%d stop_ns=%d resume_ns=%d last_due_ns=%d",
		c.policy, round, c.turns[0], c.maxGap.Nanoseconds(), c.resumeGap.Nanoseconds(), p99(r.admission), p99(r.lags), p99(r.totalLag), r.stopped.Sub(r.first).Nanoseconds(), r.resumed.Sub(r.first).Nanoseconds(), r.deadline(r.groups-1).Sub(r.first).Nanoseconds())
}

func TestMatchedStreamDeadlines(t *testing.T) {
	first := time.Unix(1000, 0)
	r := scheduledRound{first: first, interval: time.Millisecond, groups: 48, comparison: &scheduledComparison{}}
	check := func(count int, at time.Time) {
		t.Helper()
		if r.scheduled(at) != count {
			t.Fatal(count, at, r.scheduled(at))
		}
	}
	check(1, first)
	check(2, first.Add(time.Hour))
	r.stopped = first.Add(time.Hour)
	check(2, r.stopped)
	for n := beforeOutage; n < onResume; n++ {
		at := r.deadline(n)
		check(n, at.Add(-1))
		check(n+1, at)
	}
	check(onResume, r.stopped.Add(time.Hour))
	r.resumed = r.stopped.Add(time.Hour)
	check(onResume, r.resumed)
	for n := onResume; n < r.groups; n++ {
		at := r.deadline(n)
		check(n, at.Add(-1))
		check(n+1, at)
	}
	check(r.groups, r.resumed.Add(time.Hour))
}
