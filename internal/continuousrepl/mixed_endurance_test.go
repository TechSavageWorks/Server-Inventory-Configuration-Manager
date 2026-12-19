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

// Keep the whole stopped pair from the preceding round as the next
// immutable baseline. Each round deliberately uses a fresh bounded epoch.
type mixedEpoch struct {
	streams  []*mixedStream
	base     FrozenGroup
	owner    *WriterWitness
	dir      string
	op       [16]byte
	dispatch func(int64)
}

type mixedRound struct {
	mixedEpoch
	elapsed, wait, storage, response time.Duration
	lags                             []time.Duration
	tried, retried, confirmed        int64
	minRate                          int64
	changes                          int
	heap                             uint64
}

func (r *mixedRound) sample() {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	if mem.HeapAlloc > r.heap {
		r.heap = mem.HeapAlloc
	}
}

func (r *mixedEpoch) begin(t *testing.T) {
	t.Helper()
	var members []FrozenFixture
	for _, s := range r.streams {
		members = append(members, FrozenFixture{s.tip, s.generation, sha256.Sum256(s.trace.Image)})
	}
	var err error
	r.base, err = NewFrozenGroup(members)
	requireOK(t, err)
	r.dir = t.TempDir()
	r.owner, err = CreateWriterWitness(r.dir, r.base)
	requireOK(t, err)
	keep(t, r.owner)
	copy(r.op[:], r.streams[0].tip.Digest[:16])
	requireOK(t, r.owner.Reserve(r.base, r.op))
	for _, s := range r.streams {
		s.feed(t)
	}
}

func (r *mixedRound) drain(t *testing.T, round, groups int, ceiling int64) {
	t.Helper()
	ids := []Stream{r.streams[0].id, r.streams[1].id}
	limits := AdaptiveLimits{ceiling / 4, ceiling, 25 * time.Millisecond, 20 * time.Millisecond}
	owner, err := NewAdaptiveGroups(ids, limits)
	requireOK(t, err)
	r.minRate = ceiling
	faults := []error{io.ErrClosedPipe, io.ErrShortWrite, io.ErrUnexpectedEOF, context.Canceled, ErrPaused, ErrPayload}
	sources := make([]*BufferedSource, len(ids))
	start := time.Now()
	// Each stream rotates through all six failures, one per equally
	// sized window. One stream can never use the other's next turn.
	for turn := 0; turn < 2*(groups+len(faults)); turn++ {
		lane := turn % 2
		s := r.streams[lane]
		for i, m := range r.streams {
			sources[i] = m.Source
		}
		group := s.confirmed / mixedWidth
		stride := groups / len(faults)
		var fault error
		if !s.retry && group%stride == 0 {
			fault = faults[(group/stride+round+lane)%len(faults)]
		}
		step := r.turn(t, owner, sources, lane, fault, limits)
		if step.NextRate < r.minRate {
			r.minRate = step.NextRate
		}
		if step.NextRate != step.Rate {
			r.changes++
		}
		r.tried += step.AttemptedBytes
		r.retried += step.RetriedBytes
		r.confirmed += step.ConfirmedBytes
		r.wait += step.Waiting
		r.storage += step.Delay.Storage
		r.response += step.Delay.Response
		if fault == nil {
			now := time.Now()
			for _, at := range s.arrival[s.confirmed-mixedWidth : s.confirmed] {
				r.lags = append(r.lags, now.Sub(at))
			}
		}
		if turn%8 == 0 {
			r.sample()
		}
	}
	r.elapsed = time.Since(start)
	step, err := owner.Step(context.Background(), sources, func(context.Context, []Record) ([]byte, time.Duration, error) {
		t.Fatal("delivery beyond the stop")
		return nil, 0, nil
	})
	requireOK(t, err)
	size := int64(mixedWidth * (r.streams[0].average + r.streams[1].average))
	if step.Index != -1 || r.confirmed != int64(groups)*size || r.retried != int64(len(faults))*size ||
		r.tried != r.confirmed+r.retried || r.elapsed < time.Duration(r.tried)*time.Second/time.Duration(ceiling) ||
		r.wait+r.storage+r.response > r.elapsed || len(r.lags) != 2*groups*mixedWidth || r.changes == 0 {
		t.Fatal("wrong aggregate", r.confirmed, r.retried, r.tried, r.elapsed, r.changes)
	}
}

// Each turn dispatches one complete group. Cross-check the receiver
// and both source rings after every failure before retrying.
func (r *mixedEpoch) turn(t *testing.T, owner *AdaptiveGroups, sources []*BufferedSource, lane int, fault error, limits AdaptiveLimits) AdaptiveStep {
	t.Helper()
	s := r.streams[lane]
	amount := int64(mixedWidth * s.average)
	ctx, cancel := context.WithCancel(context.Background())
	step, err := owner.Step(ctx, sources, func(ctx context.Context, g []Record) ([]byte, time.Duration, error) {
		if r.dispatch != nil {
			r.dispatch(amount)
		}
		return s.exchange(t, ctx, cancel, g, fault)
	})
	cancel()
	if step.Index != lane || step.AttemptedBytes != amount || step.NextRate > limits.Maximum || step.NextRate < limits.Minimum ||
		s.retry && step.RetriedBytes != amount || !s.retry && step.RetriedBytes != 0 {
		t.Fatal("wrong turn", lane, step, err)
	}
	if fault != nil {
		requireError(t, err, fault)
		if step.ConfirmedRecords != 0 || step.ConfirmedBytes != 0 {
			t.Fatal("premature confirmation", step)
		}
		s.retry = true
		s.reopen(t)
		b, e := s.Source.Backlog()
		requireOK(t, e)
		p, e := s.Target.Progress()
		requireOK(t, e)
		applied := s.confirmed
		if fault != io.ErrClosedPipe && fault != io.ErrShortWrite {
			applied += mixedWidth
		}
		if b.Delivery.Records != mixedWidth || b.Paused != (fault == ErrPaused) || p.Paused != b.Paused ||
			p.Applied != uint64(applied) || p.Pending != (fault == io.ErrShortWrite) {
			t.Fatal("lost held group", fault, b, p)
		}
		if fault == ErrPaused {
			s.pause(t, false)
		}
	} else {
		requireOK(t, err)
		if step.ConfirmedRecords != mixedWidth || step.ConfirmedBytes != amount {
			t.Fatal("partial group", step)
		}
		s.confirmed += mixedWidth
		s.retry = false
	}
	return step
}

func (r *mixedEpoch) stop(t *testing.T) ([][]byte, []byte) {
	t.Helper()
	ctx := context.Background()
	var next []FrozenFixture
	var traces []FixtureTrace
	var pairs []InitialSync
	for _, s := range r.streams {
		next = append(next, s.inspect(t, ctx))
		traces = append(traces, s.trace)
		pairs = append(pairs, s.InitialSync)
	}
	pair, err := NewFrozenGroup(next)
	requireOK(t, err)
	pin, err := pair.WriterPinFromTrace(ctx, r.base, traces)
	requireOK(t, err)
	requireOK(t, r.owner.Commit(r.base, pair, r.op))
	requireOK(t, r.owner.Close())
	witness, err := OpenWriterWitness(r.dir)
	requireOK(t, err)
	keep(t, witness)
	read := func() ([]byte, error) {
		return witness.ReadPin(func() ([]byte, error) { return bytes.Clone(pin), nil })
	}
	result := make([][]byte, len(r.streams))
	requireOK(t, pair.InspectInitial(ctx, pairs, traces, read, func(images [][]byte) error {
		for i, s := range r.streams {
			if !bytes.Equal(s.image, images[i]) {
				return ErrReconcile
			}
			result[i] = bytes.Clone(images[i])
		}
		return nil
	}))
	return result, pin
}

// Commit the actual recovered images as one changed member. Exercise a
// dropped response, reopen and reuse of the untouched reference member.
func mixedDelta(t *testing.T, old, next [2][]byte) {
	t.Helper()
	files := func(images [2][]byte) []ChunkFile {
		data := bytes.Join(images[:], nil)
		return []ChunkFile{{"pair", 1, int64(len(data)), bytes.NewReader(data)}, generatedMember("reference", 2, ChunkBytes, -1)}
	}
	before, after := files(old), files(next)
	x := prepareDelta(t, before, after)
	ctx := context.Background()
	d, err := x.next.Delta(ctx, x.guard, x.base)
	requireOK(t, err)
	plan := x.next.Store.plan
	if plan.Count() != 2 {
		t.Fatal(plan.Count())
	}
	a, b := plan.parts[0].ChunkRequest, plan.parts[1].ChunkRequest
	origin, err := d.Copy(ctx, a, fetchFrom(plan, after))
	requireOK(t, err)
	if origin != ChunkFetched {
		t.Fatal("unchanged pair")
	}
	d = x.reopenDelta(t)
	origin, err = d.Copy(ctx, a, nil)
	requireOK(t, err)
	if origin != ChunkReconfirmed {
		t.Fatal("lost receipt")
	}
	origin, err = d.Copy(ctx, b, nil)
	requireOK(t, err)
	if origin != ChunkReused {
		t.Fatal("lost reference")
	}
	x.publish(t, after)
}

func mixedRoles(t *testing.T) {
	t.Helper()
	x := newCopyFixture(t)
	x.flip(t)
	x.write(t)
	x.flip(t)
	x.write(t)
	if x.grant.Site != 0 || x.grant.Revision != 5 || x.grants != 2 {
		t.Fatal("wrong handoff")
	}
	at := x.position(t, 1, 5)
	requireOK(t, x.control.Close())
	x.audit(t, at)
}

// Normal CI exercises one small round. Use an explicit wall-clock target
// for sustained runs. Complete the last round even if it crosses the limit.
func TestMixedStreamEndurance(t *testing.T) {
	var duration time.Duration
	switch os.Getenv("SIMM_ENDURANCE_MINUTES") {
	case "":
	case "1":
		duration = time.Minute
	case "60":
		duration = time.Hour
	case "90":
		duration = 90 * time.Minute
	default:
		t.Fatal("expected SIMM_ENDURANCE_MINUTES unset, 1, 60 or 90")
	}
	groups, average := 12, 1024
	if duration > 0 {
		groups, average = 36, 16<<10
	}
	start := time.Now()
	var chain [32]byte
	var total, resent int64
	var peak uint64
	var longest time.Duration
	pair := [2][]byte{bytes.Repeat([]byte{'a'}, ChunkBytes/2), bytes.Repeat([]byte{'b'}, ChunkBytes/2)}
	for round := 1; ; round++ {
		if !t.Run(fmt.Sprintf("round-%06d", round), func(t *testing.T) {
			began := time.Now()
			r := new(mixedRound)
			r.streams = make([]*mixedStream, len(pair))
			for i, old := range pair {
				// Alternate which stream has the larger charge.
				size := average * (1 + (round+i)%2)
				r.streams[i] = startMixed(t, old, round, i, groups, size)
			}
			r.begin(t)
			ceiling := int64((4 + 2*(round%3)) << 20)
			r.drain(t, round, groups, ceiling)
			images, pin := r.stop(t)
			next := [2][]byte{images[0], images[1]}
			r.sample()
			mixedDelta(t, pair, next)
			mixedRoles(t)
			r.sample()
			pair = next
			chain = sha256.Sum256(append(chain[:], pin...))
			total += r.confirmed
			resent += r.retried
			if r.heap > peak {
				peak = r.heap
			}
			sort.Slice(r.lags, func(i, j int) bool { return r.lags[i] < r.lags[j] })
			oldest := r.lags[len(r.lags)-1]
			if oldest > longest {
				longest = oldest
			}
			p95 := r.lags[(95*len(r.lags)+99)/100-1]
			a, b := r.streams[0], r.streams[1]
			if a.reopens+b.reopens != 16 || a.tip.Cursor != b.tip.Cursor || a.tip.Cursor != 9000+uint64(round*groups*mixedWidth) {
				t.Fatal(a.tip, b.tip, a.reopens, b.reopens)
			}
			t.Logf("mixed round=%d cursor=%d records=%d confirmed=%d attempts=%d retries=%d peak_a=%d peak_b=%d full=%d reopens=%d cap=%d minimum=%d adjustments=%d wait_ns=%d storage_ns=%d response_ns=%d drain_ns=%d p95_ns=%d worst_ns=%d heap_sample=%d duration_ns=%d chain=%x",
				round, a.tip.Cursor, len(r.lags), r.confirmed, r.tried, r.retried, a.peak, b.peak, a.blocked+b.blocked, a.reopens+b.reopens,
				ceiling, r.minRate, r.changes, r.wait.Nanoseconds(), r.storage.Nanoseconds(), r.response.Nanoseconds(), r.elapsed.Nanoseconds(), p95.Nanoseconds(), oldest.Nanoseconds(), r.heap, time.Since(began).Nanoseconds(), chain)
		}) {
			t.FailNow()
		}
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		if peak < mem.HeapAlloc {
			peak = mem.HeapAlloc
		}
		elapsed := time.Since(start)
		t.Logf("progress rounds=%d elapsed_ns=%d confirmed=%d retried=%d worst_ns=%d heap_sample_max=%d heap_now=%d sys=%d gc=%d goroutines=%d chain=%x",
			round, elapsed.Nanoseconds(), total, resent, longest.Nanoseconds(), peak, mem.HeapAlloc, mem.Sys, mem.NumGC, runtime.NumGoroutine(), chain)
		if elapsed >= duration {
			return
		}
	}
}
