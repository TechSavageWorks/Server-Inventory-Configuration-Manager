package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"
	"time"
)

// Run with -run '^$' -bench '^BenchmarkRetainedRecovery$' -benchtime=1x.
// Each sample includes the same held reply and a finite number of offers.
// The custom metrics describe one trial. Compare them to the synthetic
// workload limits in the handoff, outside shared CI timing variability.
func BenchmarkRetainedRecovery(b *testing.B) {
	for _, offer := range []int{0, 8, 32} {
		b.Run(fmt.Sprintf("%d-per-second", offer), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				benchmarkRecovery(b, offer, 64, 64<<10)
			}
		})
	}
}

// BenchmarkSustainedOffers schedules 768 more records in batches of four.
// Run with -benchtime=1x. The 8/s schedule alone lasts 96 seconds. Include
// the four-byte offset when comparing the offered load to the payload rate.
func BenchmarkSustainedOffers(b *testing.B) {
	for _, tc := range []struct{ offer, kib int }{{8, 64}, {16, 64}, {32, 64}, {32, 128}, {32, 192}} {
		b.Run(fmt.Sprintf("%d-KiB-%d-per-second", tc.kib, tc.offer), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				benchmarkRecovery(b, tc.offer, 768, int64(tc.kib)<<10)
			}
		})
	}
}

func benchmarkRecovery(b *testing.B, offer, additional int, rate int64) {
	const (
		width   = 8
		depth   = 64
		initial = width + depth
		payload = 4096 + 4
		frame   = payload + frameHeader
	)
	check := func(err error) {
		b.Helper()
		if err != nil {
			b.Fatal(err)
		}
	}
	total := initial
	if offer != 0 {
		total += additional
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dir := b.TempDir()
	image := make([]byte, 128<<10)
	id := testID
	var err error
	id.Seed, err = MeasureSeed(2026, bytes.NewReader(image))
	check(err)
	q, err := CreateBufferedSource(dir, id, width*frame, depth*frame)
	check(err)
	defer func() { q.Close() }()
	dst, err := CreateTarget(dir, id, int64(total*frame))
	check(err)
	defer func() { dst.Close() }()
	reopen := func() {
		check(q.Close())
		check(dst.Close())
		src, err := OpenBufferedSource(dir, id)
		check(err)
		q = src
		target, err := OpenTarget(dir, id)
		check(err)
		dst = target
	}
	seed, err := dst.InstallSeed(id, bytes.NewReader(image))
	check(err)
	check(q.ConfirmSeed(seed))

	// Preserve a separate log even while admission is refused. The
	// producer's scheduled offer times never move forward on a retry.
	data := make([][]byte, total)
	tips := []Position{id.Boundary()}
	for i := range data {
		off := (i * 2129) % (len(image) - 4096 + 1)
		patch := bytes.Repeat([]byte{byte(i + 1)}, 4096)
		data[i] = append(binary.BigEndian.AppendUint32(nil, uint32(off)), patch...)
		copy(image[off:], patch)
		tip, err := tips[i].Advance(data[i])
		check(err)
		tips = append(tips, tip)
	}
	read := func(_ context.Context, cursor uint64) ([]byte, error) {
		return data[cursor-id.Seed.Cursor-1], nil
	}
	sizes := make([]int, depth)
	for i := range sizes {
		sizes[i] = payload
	}
	capture := func(i, n int) error {
		got, err := q.CaptureRetained(ctx, tips[i], tips[i+n], sizes[:n], read)
		if err == nil && got != tips[i+n] {
			return ErrSequence
		}
		return err
	}
	first := time.Now()
	check(capture(0, width))
	var proof []byte
	var held time.Time
	s, err := q.DrainGroupsPaced(ctx, rate, func(ctx context.Context, group []Record) ([]byte, error) {
		raw, err := groupPost(dst)(ctx, group)
		check(err)
		proof = bytes.Clone(raw)
		held = time.Now()
		benchmarkStalledReader(b, ctx, q, dst, tips[width], tips[initial], sizes)
		check(capture(width, depth))
		return raw, nil
	})
	if !errors.Is(err, ErrPaused) || s.AttemptedBytes != width*payload || s.ConfirmedRecords != 0 || s.FinalBacklog != initial {
		b.Fatal(s, err)
	}
	reopen()
	full, err := q.Backlog()
	check(err)
	if full.Head != tips[initial] || !full.Paused || full.Capture.Records != depth || full.Delivery.Records != width || full.PayloadBytes() != initial*payload {
		b.Fatal("failed to recover both full rings", full)
	}
	check(dst.SetPaused(id, 2, false))
	check(q.SetPaused(id, 2, false))
	start := time.Now()
	due := func(i int) time.Time {
		if i < width {
			return first
		}
		if i < initial {
			return held
		}
		return start.Add(time.Duration((i-initial)/4+1) * 4 * time.Second / time.Duration(offer))
	}
	var intake recoveryOffers
	var failure error
	done := make(chan struct{})
	added := make(chan struct{}, 1)
	go func() {
		defer close(done)
		failure = intake.run(ctx, initial, total, due, capture, added)
	}()
	defer func() { cancel(); <-done }()

	// Observe each durable receipt before the next pacing wait and at
	// the end of each pass. This slightly overestimates the actual age
	// by including preparation of the next group. Sending alone would
	// miss unconfirmed records and waiting outside the capture ring.
	var oldest time.Duration
	confirmed, offered := 0, initial
	peakOutside, peakAll := 0, initial
	observe := func() {
		state, err := q.Backlog()
		check(err)
		captured := int(state.Head.Cursor - id.Seed.Cursor)
		through := captured - int(state.Records())
		if state.Records() > initial || state.PayloadBytes() != int64(state.Records()*payload) ||
			through < confirmed || captured > total || state.Head != tips[captured] {
			b.Fatal("inconsistent backlog", state)
		}
		// The finite schedule keeps advancing even when the producer
		// cannot admit another batch. These are sampled high-water marks.
		now := time.Now()
		for offered < total && !now.Before(due(offered)) {
			offered++
		}
		if captured > offered {
			b.Fatal("captured ahead of schedule", captured, offered)
		}
		if n := offered - captured; n > peakOutside {
			peakOutside = n
		}
		if n := offered - through; n > peakAll {
			peakAll = n
		}
		for confirmed < through {
			if d := now.Sub(due(confirmed)); d > oldest {
				oldest = d
			}
			confirmed++
		}
	}
	attempted := s.AttemptedBytes
	var received uint64
	for confirmed < total {
		before := confirmed
		stats, err := q.drainGroupsPaced(ctx, rate, func(ctx context.Context, group []Record) ([]byte, error) {
			if group[0].Sequence != uint64(confirmed+1) {
				b.Fatal("unexpected delivery order")
			}
			raw, e := groupPost(dst)(ctx, group)
			if confirmed == 0 && !bytes.Equal(raw, proof) {
				b.Fatal("changed retry")
			}
			return raw, e
		}, func(ctx context.Context, d time.Duration) error {
			observe()
			return waitPayload(ctx, d)
		})
		check(err)
		observe()
		if stats.ConfirmedRecords != uint64(confirmed-before) || stats.AttemptedBytes != stats.ConfirmedBytes ||
			stats.Waiting < time.Duration(stats.AttemptedBytes)*time.Second/time.Duration(rate) {
			b.Fatal("inconsistent receipt or pacing", stats)
		}
		attempted += stats.AttemptedBytes
		received += stats.ConfirmedBytes
		if before == 0 {
			if confirmed != initial {
				b.Fatal("drained past the initial head")
			}
			b.ReportMetric(float64(stats.FinalBacklog), "left-after-first")
		}
		if confirmed < total && stats.FinalBacklog == 0 {
			select {
			case <-ctx.Done():
				b.Fatal(ctx.Err())
			case <-added:
			case <-done:
				check(failure)
			}
		}
	}
	elapsed := time.Since(start)
	<-done
	check(failure)
	if attempted != uint64((total+width)*payload) || received != uint64(total*payload) {
		b.Fatal("wrong attempt or receipt count", attempted, received)
	}
	b.ReportMetric(float64(peakOutside), "peak-outside")
	b.ReportMetric(float64(peakAll), "peak-all")
	if offer != 0 {
		b.ReportMetric((elapsed - due(total-1).Sub(start)).Seconds(), "tail-s")
	}
	b.ReportMetric(elapsed.Seconds(), "recovery-s")
	b.ReportMetric(oldest.Seconds(), "oldest-s")
	b.ReportMetric(intake.slowest.Seconds(), "capture-s")
	b.ReportMetric(float64(intake.refusals), "full")
	b.ReportMetric(float64(intake.busy), "busy")
	check(q.SetPaused(id, 3, true))
	check(dst.SetPaused(id, 3, true))
	reopen()
	p, err := dst.Progress()
	check(err)
	if p.StoredBytes != p.CapacityBytes || p.Applied != uint64(total) {
		b.Fatal("history grew on replay", p)
	}
	want := FrozenFixture{Tip: tips[total], PauseGeneration: 3, ImageDigest: sha256.Sum256(image)}
	check(q.InspectFrozen(dst, want, func(got []byte) error {
		if !bytes.Equal(got, image) {
			return ErrReconcile
		}
		return nil
	}))
}

func benchmarkStalledReader(b *testing.B, ctx context.Context, q *BufferedSource, dst *Target, after, through Position, sizes []int) {
	// Keep a cooperative reader blocked while Pause commits. Cancel
	// the read after the hold. Reoffer exactly the same 64 records.
	reader, stop := context.WithCancel(ctx)
	started := make(chan struct{})
	done := make(chan struct{})
	var readErr error
	defer func() { stop(); <-done }()
	go func() {
		defer close(done)
		_, readErr = q.CaptureRetained(reader, after, through, sizes, func(ctx context.Context, _ uint64) ([]byte, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		})
	}()
	select {
	case <-started:
	case <-done:
		b.Fatal("reader did not stall", readErr)
	case <-ctx.Done():
		b.Fatal(ctx.Err())
	}
	begin := time.Now()
	if err := q.SetPaused(after.Stream, 1, true); err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(time.Since(begin).Seconds()*1000, "pause-ms")
	if err := dst.SetPaused(after.Stream, 1, true); err != nil {
		b.Fatal(err)
	}
	if err := waitPayload(ctx, 2*time.Second); err != nil {
		b.Fatal(err)
	}
	begin = time.Now()
	stop()
	<-done
	if !errors.Is(readErr, context.Canceled) {
		b.Fatal("reader did not cancel", readErr)
	}
	b.ReportMetric(time.Since(begin).Seconds()*1000, "cancel-ms")
}

type recoveryOffers struct {
	slowest        time.Duration
	refusals, busy int
}

// Apply backpressure to scheduled batches without losing their original
// offer times. The caller reads these counters only after the writer exits.
func (o *recoveryOffers) run(ctx context.Context, initial, total int, due func(int) time.Time, capture func(int, int) error, added chan<- struct{}) error {
	for i := initial; i < total; i += 4 {
		if err := waitPayload(ctx, time.Until(due(i))); err != nil {
			return err
		}
		for {
			err := capture(i, 4)
			if err == nil {
				break
			}
			switch {
			case errors.Is(err, ErrInputFull):
				o.refusals++
			case errors.Is(err, ErrIntakeBusy):
				o.busy++
			default:
				return err
			}
			if err := waitPayload(ctx, 10*time.Millisecond); err != nil {
				return err
			}
		}
		if d := time.Since(due(i)); d > o.slowest {
			o.slowest = d
		}
		select {
		case added <- struct{}{}:
		default:
		}
	}
	return nil
}
