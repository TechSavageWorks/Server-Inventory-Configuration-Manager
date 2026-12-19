package continuousrepl

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"
)

// Keep timing thresholds out of CI. The short run checks the exact same
// admission, cancellation and retry invariants as the longer measurements.
func TestPauseUnderRetainedLoad(t *testing.T) {
	exerciseLoad(t, 384, 2048, 0, 32<<20, 6, time.Millisecond)
}

// Run with -run '^$' -bench '^BenchmarkPauseUnderRetainedLoad$' -benchtime=1x.
// The three offered rates are below, at and above the pacing limit before
// acknowledgements, retries, journal work and the deliberate holds.
func BenchmarkPauseUnderRetainedLoad(b *testing.B) {
	for _, rate := range []int{128, 256, 512} {
		b.Run(fmt.Sprintf("%d-per-second", rate), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				s := exerciseLoad(b, 3072, 32<<10, rate, 8<<20, 24, 50*time.Millisecond)
				b.ReportMetric(s.elapsed.Seconds(), "finish-s")
				b.ReportMetric(s.oldest.Seconds(), "oldest-s")
				b.ReportMetric(float64(s.maxPause.Microseconds()), "max-source-us")
				b.ReportMetric(float64(s.maxBoth.Microseconds()), "max-both-us")
				b.ReportMetric(float64(s.heap), "sample-heap-B")
				b.ReportMetric(float64(s.refused), "writer-full")
				b.ReportMetric(float64(s.peak), "peak-due")
			}
		})
	}
}

type loadSample struct {
	elapsed, maxPause, maxBoth, oldest time.Duration
	heap                               uint64
	refused, peak                      int
}

type loadStop struct {
	source, both, stop time.Duration
	retry              []byte
	held               uint64
}

// One delivery owner stops inside an unlocked wait or after target
// commit. The controller can still pause both journals. It cancels the
// wait or releases the late reply, then joins before resuming delivery.
func holdDelivery(t testing.TB, parent context.Context, q *BufferedSource, dst *Target, id Stream,
	rate int64, generation uint64, inFlight bool, delay time.Duration) loadStop {
	t.Helper()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithCancel(parent)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var s DrainStats
	var failed error
	var proof []byte
	go func() {
		defer close(done)
		s, failed = q.drainGroupsPaced(ctx, rate, func(ctx context.Context, g []Record) ([]byte, error) {
			if !inFlight {
				return nil, ErrPhase
			}
			raw, e := groupPost(dst)(ctx, g)
			if e != nil {
				return nil, e
			}
			proof = bytes.Clone(raw)
			close(entered)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return raw, nil
			}
		}, func(ctx context.Context, d time.Duration) error {
			if inFlight {
				return waitPayload(ctx, d)
			}
			close(entered)
			// A deliberately long timer makes cancellation observable even
			// on a host where the ordinary payload delay would be tiny.
			return waitPayload(ctx, time.Hour)
		})
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-entered:
	case <-done:
		t.Fatal("interrupted before hold", failed)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var sample loadStop
	start := time.Now()
	check(q.SetPaused(id, generation, true))
	sample.source = time.Since(start)
	check(dst.SetPaused(id, generation, true))
	sample.both = time.Since(start)
	check(waitPayload(parent, delay))
	start = time.Now()
	want := context.Canceled
	if inFlight {
		want = ErrPaused
		close(release)
	} else {
		cancel()
	}
	<-done
	sample.stop = time.Since(start)
	state, e := q.Backlog()
	check(e)
	if !errors.Is(failed, want) || s.ConfirmedBytes != 0 || s.ConfirmedRecords != 0 || !state.Paused ||
		state.Delivery.Records == 0 || inFlight != (len(proof) > 0) || inFlight != (s.AttemptedBytes > 0) ||
		inFlight && s.AttemptedBytes != uint64(state.Delivery.PayloadBytes) {
		t.Fatal("incorrect held exchange", s, failed, state)
	}
	sample.retry = proof
	sample.held = state.Delivery.Records
	check(dst.SetPaused(id, generation+1, false))
	check(q.SetPaused(id, generation+1, false))
	return sample
}

func exerciseLoad(t testing.TB, count, size, offer int, rate int64, stops int, delay time.Duration) loadSample {
	t.Helper()
	const width, depth = 8, 32
	const extent = 1 << 20
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	image := make([]byte, extent)
	id := testID
	var e error
	id.Seed, e = MeasureSeed(8192, bytes.NewReader(image))
	check(e)
	dir := t.TempDir()
	frame := int64(frameHeader + size)
	log, e := CreateRetentionLog(dir, id, 2*depth*frame)
	check(e)
	defer log.Close()
	q, e := CreateBufferedSource(dir, id, width*frame, depth*frame)
	check(e)
	defer q.Close()
	dst, e := CreateTarget(dir, id, int64(count)*frame)
	check(e)
	defer dst.Close()
	seed, e := dst.InstallSeed(id, bytes.NewReader(image))
	check(e)
	check(q.ConfirmSeed(seed))
	// The scheduled arrival time never moves forward when an offer has
	// to wait. Only one outstanding offer lives outside the bounded log.
	start := time.Now()
	due := func(i int) time.Time {
		if offer == 0 {
			return start
		}
		return start.Add(time.Duration(i) * time.Second / time.Duration(offer))
	}
	var workers sync.WaitGroup
	var written int
	writer := id.Boundary()
	var full int
	failure := make(chan error, 2)
	launch := func(f func() error) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if err := f(); err != nil {
				failure <- err
				cancel()
			}
		}()
	}
	defer func() { cancel(); workers.Wait() }()
	launch(func() error {
		for i := 0; i < count; i++ {
			if d := time.Until(due(i)); d > 0 {
				if e := waitPayload(ctx, d); e != nil {
					return e
				}
			}
			b := backlogPatch(i, size, extent)
			want, e := writer.Advance(b)
			if e != nil {
				return e
			}
			for {
				if e := ctx.Err(); e != nil {
					return e
				}
				got, e := log.Append(writer, b)
				if errors.Is(e, ErrRetentionFull) {
					full++
					if e := waitPayload(ctx, time.Millisecond); e != nil {
						return e
					}
					continue
				}
				if e != nil {
					return e
				}
				if got != want {
					return ErrSequence
				}
				break
			}
			writer = want
			written++
			copy(image[binary.BigEndian.Uint32(b):], b[4:])
		}
		return nil
	})
	launch(func() error {
		for copied := 0; copied < count; {
			n, e := log.Replay(ctx, q)
			if e != nil && !errors.Is(e, ErrIntakeBusy) && !errors.Is(e, ErrInputFull) {
				return e
			}
			if n == 0 {
				if e := waitPayload(ctx, time.Millisecond); e != nil {
					return e
				}
			}
			copied += int(n)
		}
		return nil
	})
	var totals loadSample
	// Go shortens benchmark output after ten lines. Keep a column for
	// each measurement so every stop survives in the test record.
	var sourceNS, bothNS, stopNS []int64
	var boundaries []int
	var held loadStop
	var confirmed, paused, dueCount int
	var accepted uint64
	var nextHeap time.Time
	for confirmed < count {
		select {
		case err := <-failure:
			t.Fatal(err)
		default:
		}
		check(ctx.Err())
		state, e := q.Backlog()
		check(e)
		if state.Head.Cursor != id.Seed.Cursor+uint64(confirmed)+state.Records() || state.Paused || state.PauseGeneration != uint64(2*paused) || state.Records() > depth+width {
			t.Fatal("lost interval", state, confirmed)
		}
		now := time.Now()
		for dueCount < count && !now.Before(due(dueCount)) {
			dueCount++
		}
		if n := dueCount - confirmed; n > totals.peak {
			totals.peak = n
		}
		if offer > 0 && now.After(nextHeap) {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > totals.heap {
				totals.heap = m.HeapAlloc
			}
			nextHeap = now.Add(100 * time.Millisecond)
		}
		if state.Records() == 0 {
			check(waitPayload(ctx, time.Millisecond))
			continue
		}
		if paused < stops && confirmed >= paused*count/stops {
			inFlight := paused%2 != 0
			held = holdDelivery(t, ctx, q, dst, id, rate, uint64(2*paused+1), inFlight, delay)
			if held.source > totals.maxPause {
				totals.maxPause = held.source
			}
			if held.both > totals.maxBoth {
				totals.maxBoth = held.both
			}
			sourceNS = append(sourceNS, held.source.Nanoseconds())
			bothNS = append(bothNS, held.both.Nanoseconds())
			stopNS = append(stopNS, held.stop.Nanoseconds())
			boundaries = append(boundaries, confirmed)
			paused++
		}
		sent := confirmed
		stats, e := q.DrainGroupsPaced(ctx, rate, func(ctx context.Context, g []Record) ([]byte, error) {
			for _, r := range g {
				if r.Sequence != uint64(sent+1) || !bytes.Equal(r.Payload, backlogPatch(sent, size, extent)) {
					return nil, ErrPayload
				}
				sent++
			}
			raw, e := groupPost(dst)(ctx, g)
			if e == nil && held.held != 0 {
				if uint64(len(g)) != held.held || held.retry != nil && !bytes.Equal(raw, held.retry) {
					return nil, ErrReconcile
				}
				held = loadStop{}
			}
			return raw, e
		})
		check(e)
		if stats.ConfirmedRecords != uint64(sent-confirmed) || stats.ConfirmedBytes != stats.AttemptedBytes || held.held != 0 {
			t.Fatal("invalid retry", stats)
		}
		// Observing after the entire pass overestimates the age of
		// the first confirmation by the rest of this bounded drain.
		if age := time.Since(due(confirmed)); age > totals.oldest {
			totals.oldest = age
		}
		confirmed = sent
		accepted += stats.ConfirmedBytes
	}
	totals.elapsed = time.Since(start)
	workers.Wait()
	select {
	case err := <-failure:
		t.Fatal(err)
	default:
	}
	totals.refused = full
	r, e := log.Backlog()
	check(e)
	s, e := q.Backlog()
	check(e)
	p, e := dst.Progress()
	check(e)
	actual, tip, e := dst.FixtureImage()
	check(e)
	if written != count || confirmed != count || paused != stops || accepted != uint64(count*size) || r.Head != writer || r.Released != writer ||
		r.Stored.Records != 0 || s.Records() != 0 || s.Head != writer || s.Paused || p.Paused || p.Pending ||
		p.StoredBytes != p.CapacityBytes || s.PauseGeneration != uint64(2*stops) || p.PauseGeneration != s.PauseGeneration ||
		tip != writer || !bytes.Equal(image, actual) {
		t.Fatal("did not reach exact final state", confirmed, paused, s, p)
	}
	t.Logf("through=%v (alternating timer and receipt)", boundaries)
	t.Logf("source_ns=%v", sourceNS)
	t.Logf("both_ns=%v", bothNS)
	t.Logf("stop_ns=%v", stopNS)
	t.Logf("offers=%d records=%d confirmed=%d stops=%d finish_ns=%d oldest_ns=%d full=%d peak_due=%d heap=%d", offer, count, accepted, stops, totals.elapsed, totals.oldest, full, totals.peak, totals.heap)
	return totals
}
