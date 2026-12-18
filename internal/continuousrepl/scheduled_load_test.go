package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"testing"
	"time"
)

// Schedule a complete group on each stream at each real deadline. A full
// writer may retain one offer. Later demand is represented only by the
// schedule. Measure blocked time from the deadline, including time spent
// in other streams, separately from the time following durable admission.
type scheduledRound struct {
	mixedRound
	comparison                            *scheduledComparison
	link                                  *AdaptiveGroups
	handles                               []*BufferedSource
	limits                                AdaptiveLimits
	groups, offered                       int
	first                                 time.Time
	interval                              time.Duration
	burst, duePeak, heldPeak, outsidePeak int64
	admission, totalLag                   []time.Duration
	stopped, resumed                      time.Time
	atResume                              int
	prefix, empty                         time.Duration
	early                                 bool
}

const scheduledStreams = 8

func (r *scheduledRound) idle(t *testing.T) {
	t.Helper()
	step, err := r.link.Step(context.Background(), r.handles, func(context.Context, []Record) ([]byte, time.Duration, error) {
		t.Fatal("send outside the scheduled history")
		return nil, 0, nil
	})
	requireOK(t, err)
	if step.Index != -1 {
		t.Fatal(step)
	}
}

// The first eight changes per stream overlap a seed failure and retry.
// Confirm them before starting the timed load. An empty step removes any
// pacing credit. Keep their history in the final ordered inspection.
func (r *scheduledRound) prepare(t *testing.T, images [][]byte, round, groups, unit int, rate, cap int64, adaptive bool) {
	t.Helper()
	r.groups = groups
	r.limits = AdaptiveLimits{cap, cap, 25 * time.Millisecond, 20 * time.Millisecond}
	if adaptive {
		r.limits.Minimum = cap / 4
	}
	r.minRate = cap
	var ids []Stream
	for i, image := range images {
		size := unit * (1 + (i+(round-1)/2)%4)
		s := startMixed(t, image, round, i, groups+1, size)
		s.due = mixedWidth
		r.streams = append(r.streams, s)
		ids = append(ids, s.id)
		r.burst += int64(mixedWidth * size)
	}
	r.interval = time.Duration(r.burst * int64(time.Second) / rate)
	if int64(r.interval)*rate != r.burst*int64(time.Second) || r.interval <= 0 {
		t.Fatal("inexact demand interval")
	}
	var err error
	newLink := NewAdaptiveGroups
	if r.comparison != nil && r.comparison.policy == "recovery" {
		newLink = NewAdaptiveGroupsWithFastRecovery
	}
	r.link, err = newLink(ids, r.limits)
	requireOK(t, err)
	r.begin(t)
	for _, s := range r.streams {
		r.handles = append(r.handles, s.Source)
	}
	for i := range r.streams {
		r.turn(t, r.link, r.handles, i, nil, r.limits)
	}
	r.idle(t)
}

func (r *scheduledRound) deadline(n int) time.Time {
	if r.comparison != nil {
		return r.matchedDeadline(n)
	}
	return r.first.Add(time.Duration(n) * r.interval)
}

func (r *scheduledRound) scheduled(now time.Time) int {
	if r.comparison != nil {
		return r.matchedCount(now)
	}
	n := 1 + int(now.Sub(r.first)/r.interval)
	if n > r.groups {
		return r.groups
	}
	return n
}

// Account for work due even when execution of an earlier group overran
// a deadline. A deadline does not imply a durable write.
func (r *scheduledRound) offer(t *testing.T) {
	t.Helper()
	n := r.scheduled(time.Now())
	if n == r.offered {
		return
	}
	r.offered = n
	for _, s := range r.streams {
		s.due = (1 + n) * mixedWidth
		s.fill(t)
	}
}

func (r *scheduledRound) waitUntil(t *testing.T, at time.Time) {
	t.Helper()
	if delay := time.Until(at); delay > 0 {
		requireOK(t, waitPayload(context.Background(), delay))
	}
	r.offer(t)
}

// Start a link outage after two entirely successful rotations. Continue
// offers at their original deadlines unless the caller explicitly requests
// matched demand. Never discard a journal handle to make room.
func (r *scheduledRound) outage(t *testing.T) {
	t.Helper()
	r.stopped = time.Now()
	resume := r.stopped.Add(outageOffers * r.interval)
	for time.Now().Before(resume) {
		next := resume
		if r.offered < r.groups && r.deadline(r.offered).Before(next) {
			next = r.deadline(r.offered)
		}
		r.waitUntil(t, next)
	}
	if r.comparison != nil {
		r.offer(t)
		if r.offered != onResume {
			t.Fatal("unequal outage demand", r.offered)
		}
		// Before the first new dispatch, four groups are in the
		// writer and two are captured. The delivery ring is empty.
		// Two more groups are due outside the bounded journals.
		for i, s := range r.streams {
			writer, err := s.Writer.Backlog()
			requireOK(t, err)
			src, err := s.Source.Backlog()
			requireOK(t, err)
			if writer.Stored.Records != 4*mixedWidth || src.Capture.Records != 2*mixedWidth || src.Delivery.Records != 0 ||
				s.due-len(s.trace.Changes) != 2*mixedWidth || s.offer == nil || len(s.trace.Changes)-s.confirmed != 6*mixedWidth {
				t.Fatal("unequal restart state", i, writer.Stored.Records, src.Capture.Records, src.Delivery.Records, s.due-len(s.trace.Changes))
			}
		}
	}
	r.resumed = time.Now()
	r.atResume = r.scheduled(r.resumed)
	r.offer(t)
	if r.atResume < onResume || r.confirmed != beforeOutage*r.burst {
		t.Fatal("incomplete outage", r.atResume, r.confirmed)
	}
}

// The only change to admitted bytes during a turn is a refill before
// the call to the receiver. Until that call succeeds the whole attempted
// group is still unconfirmed. Count that high point before subtracting it.
func (r *scheduledRound) account(t *testing.T, step AdaptiveStep, group int) {
	t.Helper()
	now := time.Now()
	due := int64(r.scheduled(now))*r.burst - r.confirmed
	held := step.ConfirmedBytes
	for _, s := range r.streams {
		held += int64((len(s.trace.Changes) - s.confirmed) * s.average)
	}
	if due < held || held < step.AttemptedBytes || held > 7*r.burst {
		t.Fatal("inconsistent outstanding bytes", due, held, step)
	}
	if due > r.duePeak {
		r.duePeak = due
	}
	if held > r.heldPeak {
		r.heldPeak = held
	}
	// Largest observed gap at turn boundaries, not a difference of two peaks.
	if due-held > r.outsidePeak {
		r.outsidePeak = due - held
	}
	r.tried += step.AttemptedBytes
	r.retried += step.RetriedBytes
	r.confirmed += step.ConfirmedBytes
	r.wait += step.Waiting
	r.storage += step.Delay.Storage
	r.response += step.Delay.Response
	if step.NextRate < r.minRate {
		r.minRate = step.NextRate
	}
	if step.NextRate != step.Rate {
		r.changes++
	}
	if step.ConfirmedBytes == 0 {
		return
	}
	s := r.streams[step.Index]
	for _, admitted := range s.arrival[s.confirmed-mixedWidth : s.confirmed] {
		if admitted.Before(r.deadline(group)) || admitted.After(now) {
			t.Fatal("invalid admission time", group)
		}
		r.admission = append(r.admission, admitted.Sub(r.deadline(group)))
		r.lags = append(r.lags, now.Sub(admitted))
		r.totalLag = append(r.totalLag, now.Sub(r.deadline(group)))
	}
}

func (r *scheduledRound) run(t *testing.T, round int) {
	t.Helper()
	faults := []error{io.ErrClosedPipe, io.ErrShortWrite, io.ErrUnexpectedEOF, context.Canceled, ErrPaused, ErrPayload}
	stride := r.groups / len(faults)
	var sent int64
	// Check at dispatch, before any receiver work or reopen could
	// conceal an early send. Warmup traffic has already drained.
	r.dispatch = func(size int64) {
		if r.comparison != nil {
			r.comparison.dispatch = r.comparison.reading
		}
		sent += size
		if elapsed := time.Since(r.first); elapsed < groupWait(sent, r.limits.Maximum) {
			t.Fatal("exceeded aggregate ceiling", sent, elapsed)
		}
	}
	r.first = time.Now()
	if r.comparison != nil {
		r.comparison.start(r)
	}
	for group := 0; group < r.groups; group++ {
		if group == beforeOutage {
			r.outage(t)
		}
		r.waitUntil(t, r.deadline(group))
		// Rotate the same six failures across all lanes. An interrupted
		// rotation must retain its order for the entire next pass.
		repeat := (group+1)%stride == 0
		for {
			for i, s := range r.streams {
				r.offer(t)
				var fault error
				if repeat {
					fault = faults[(group/stride+(round-1)/2+i)%len(faults)]
				}
				step := r.turn(t, r.link, r.handles, i, fault, r.limits)
				r.handles[i] = s.Source
				if r.comparison != nil {
					r.comparison.record(t, step, r.resumed)
				}
				r.account(t, step, group)
			}
			if !repeat {
				break
			}
			repeat = false
		}
		now := time.Now()
		if r.confirmed != int64(group+1)*r.burst {
			t.Fatal("incomplete rotation", group)
		}
		if !r.resumed.IsZero() {
			if group+1 == r.atResume {
				r.prefix = now.Sub(r.resumed)
			}
			if r.empty == 0 && group+1 == r.scheduled(now) {
				r.empty = now.Sub(r.resumed)
				r.early = group+1 < r.groups
			}
		}
		r.sample()
	}
	r.elapsed = time.Since(r.first)
	r.idle(t)
	if sent != r.tried || r.outsidePeak < r.burst || r.retried != int64(len(faults))*r.burst || r.tried != r.confirmed+r.retried ||
		r.wait+r.storage+r.response > r.elapsed || len(r.lags) != len(r.streams)*r.groups*mixedWidth ||
		r.duePeak < 8*r.burst || r.heldPeak <= 6*r.burst || r.prefix <= 0 || r.empty < r.prefix ||
		(r.changes == 0) != (r.limits.Minimum == r.limits.Maximum) {
		t.Fatal("load accounting", r.tried, r.retried, r.confirmed, r.duePeak, r.heldPeak, r.prefix, r.empty, r.changes)
	}
}

func scheduledLatency(values []time.Duration) (p95, worst int64) {
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	return values[(95*len(values)+99)/100-1].Nanoseconds(), values[len(values)-1].Nanoseconds()
}

func (r *scheduledRound) report(t *testing.T, round int, rate int64, hash [32]byte, started time.Time) {
	t.Helper()
	var full, reopens int
	for _, s := range r.streams {
		if s.tip.Cursor != 9000+uint64(round*(r.groups+1)*mixedWidth) || s.reopens != 8 {
			t.Fatal(s.tip, s.reopens)
		}
		full += s.blocked
		reopens += s.reopens
	}
	a, b := scheduledLatency(r.admission)
	c, d := scheduledLatency(r.lags)
	e, f := scheduledLatency(r.totalLag)
	tail := r.elapsed - r.deadline(r.groups-1).Sub(r.first)
	t.Logf("scheduled round=%d streams=%d groups=%d warm_bytes=%d records=%d offer=%d interval_ns=%d cap=%d floor=%d low=%d changes=%d confirmed=%d attempts=%d retried=%d full=%d reopens=%d due_peak=%d held_peak=%d outside_peak=%d outage_ns=%d resume_due=%d prefix_ns=%d empty_ns=%d early=%t tail_ns=%d admission95_ns=%d admission_max_ns=%d durable95_ns=%d durable_max_ns=%d total95_ns=%d total_max_ns=%d wait_ns=%d storage_ns=%d response_ns=%d drain_ns=%d duration_ns=%d heap_sample=%d chain=%x",
		round, len(r.streams), r.groups, r.burst, len(r.lags), rate, r.interval.Nanoseconds(), r.limits.Maximum, r.limits.Minimum, r.minRate, r.changes, r.confirmed, r.tried, r.retried, full, reopens,
		r.duePeak, r.heldPeak, r.outsidePeak, r.resumed.Sub(r.stopped).Nanoseconds(), int64(r.atResume-2)*r.burst, r.prefix.Nanoseconds(), r.empty.Nanoseconds(), r.early, tail.Nanoseconds(), a, b, c, d, e, f, r.wait.Nanoseconds(), r.storage.Nanoseconds(), r.response.Nanoseconds(), r.elapsed.Nanoseconds(), time.Since(started).Nanoseconds(), r.heap, hash)
}

// The timing measurements are descriptive. Assert exact accounting,
// integrity, ordering and the hard ceiling, never a host speed target.
func TestScheduledStreamRecovery(t *testing.T) {
	var duration time.Duration
	rounds, groups, unit, ceiling := 1, 18, 512, int64(2<<20)
	policy := os.Getenv("SIMM_SCHEDULED_POLICY")
	switch os.Getenv("SIMM_SCHEDULED_LOAD") {
	case "":
		if policy == "" {
			parallelFileTrial(t)
		} // Keep explicit timing trials isolated.
	case "scale":
		rounds = 8
	case "1m":
		duration = time.Minute
	case "60m":
		duration = time.Hour
	case "120m":
		duration = 2 * time.Hour
	default:
		t.Fatal("expected SIMM_SCHEDULED_LOAD unset, scale, 1m, 60m or 120m")
	}
	if rounds > 1 || duration != 0 {
		groups, unit, ceiling = 48, 16<<10, 16<<20
	}
	var images [][]byte
	for i := 0; i < scheduledStreams; i++ {
		images = append(images, bytes.Repeat([]byte{byte('a' + i)}, ChunkBytes/2))
	}
	var chain [32]byte
	var confirmed, retried int64
	start := time.Now()
	for round := 1; ; round++ {
		if !t.Run(fmt.Sprintf("epoch-%06d", round), func(t *testing.T) {
			began := time.Now()
			r := new(scheduledRound)
			// By default alternate adaptive and fixed at each offer.
			// Keep the size and fault rotation independent of policy.
			rate := (ceiling / 4) << ((round - 1) / 2 % 4)
			adaptive, comparison := scheduledPolicy(t, policy, round)
			r.comparison = comparison
			r.prepare(t, images, round, groups, unit, rate, ceiling, adaptive)
			r.run(t, round)
			var pin []byte
			images, pin = r.stop(t)
			chain = sha256.Sum256(append(chain[:], pin...))
			confirmed += r.confirmed
			retried += r.retried
			r.sample()
			r.report(t, round, rate, chain, began)
			if comparison != nil {
				comparison.report(t, r, round)
			}
		}) {
			t.FailNow()
		}
		elapsed := time.Since(start)
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		t.Logf("scheduled progress rounds=%d confirmed=%d retried=%d elapsed_ns=%d heap_now=%d gc=%d goroutines=%d chain=%x", round, confirmed, retried, elapsed.Nanoseconds(), mem.HeapAlloc, mem.NumGC, runtime.NumGoroutine(), chain)
		if round >= rounds && elapsed >= duration {
			return
		}
	}
}
