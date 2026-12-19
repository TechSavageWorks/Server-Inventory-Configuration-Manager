//go:build simm_repl_lab

package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"testing"
	"time"
)

// Submit Pause while a batch holds the journal lock, with an earlier
// durable receipt still in flight. Synchronize on callback entry instead
// of guessing when a writer or a network operation is about to run.
func pauseDuringAdmission(t *testing.T, q *BufferedSource, tip Position, records [][]byte, index int, delay time.Duration) (Position, time.Time, time.Duration, time.Duration) {
	t.Helper()
	clock, hz := admissionClock(t)
	want := tip
	sizes := make([]int, len(records))
	for i, payload := range records {
		var err error
		want, err = want.Advance(payload)
		requireOK(t, err)
		sizes[i] = len(payload)
	}
	type captureResult struct {
		head Position
		err  error
	}
	type pauseResult struct {
		end time.Time
		err error
	}
	reading := make(chan struct{})
	release := make(chan struct{})
	captured := make(chan captureResult, 1)
	go func() {
		head, err := q.CaptureBatch(tip, sizes, func(i int) ([]byte, error) {
			if i == index {
				close(reading)
				<-release
			}
			return records[i], nil
		})
		captured <- captureResult{head, err}
	}()
	select {
	case <-reading:
	case r := <-captured:
		t.Fatalf("batch ended before hold: %v", r.err)
	}
	// The writer is held inside the read callback. Observe it before
	// starting the Pause timer so the observer cannot skew that measure.
	probe := make(chan error, 1)
	before, ok := clock()
	if !ok {
		close(release)
		<-captured
		t.Fatal("missing observation start tick")
	}
	go func() {
		v, err := TryBacklogs([]Stream{tip.Stream}, []*BufferedSource{q})
		if v != nil {
			err = ErrCheckpoint
		}
		probe <- err
	}()
	select {
	case err := <-probe:
		after, success := clock()
		if err != ErrBacklogBusy {
			close(release)
			<-captured
			t.Fatalf("expected an unavailable sample during admission: %v", err)
		}
		if !success || after <= before {
			close(release)
			<-captured
			t.Fatal("missing or unresolved busy observation interval")
		}
		t.Logf("busy observation before Pause ticks=%d frequency_hz=%d", after-before, hz)
	case <-time.After(5 * time.Second):
		close(release)
		<-captured
		t.Fatal("backlog observation waited for a blocked read")
	}
	requested := make(chan time.Time)
	paused := make(chan pauseResult, 1)
	go func() {
		requested <- time.Now()
		err := q.SetPaused(tip.Stream, 1, true)
		paused <- pauseResult{time.Now(), err}
	}()
	start := <-requested
	timer := time.NewTimer(delay)
	select {
	case <-timer.C:
	case p := <-paused:
		timer.Stop()
		close(release)
		<-captured
		t.Fatalf("Pause returned before admission completed: %v", p.err)
	}
	resumed := time.Now()
	close(release)
	c, p := <-captured, <-paused
	requireOK(t, c.err)
	requireOK(t, p.err)
	if c.head != want || p.end.Before(resumed) {
		t.Fatal("incomplete batch or early pause")
	}
	return c.head, start, p.end.Sub(start), p.end.Sub(resumed)
}

func TestLabPauseDuringAdmission(t *testing.T) {
	for _, delay := range []time.Duration{50 * time.Millisecond, 250 * time.Millisecond, time.Second} {
		for _, index := range []int{0, MaxCaptureBatch - 2} {
			for _, resume := range []bool{false, true} {
				name := fmt.Sprintf("ms-%d/hold-%d/resume-%t", delay.Milliseconds(), index, resume)
				t.Run(name, func(t *testing.T) { admissionTrial(t, delay, index, resume) })
			}
		}
	}
}

func admissionTrial(t *testing.T, delay time.Duration, index int, resume bool) {
	const queue, input = 4, MaxCaptureBatch
	const count = queue + input
	const page = 4096
	const payload, frame = page + 4, page + 4 + frameHeader
	const rate = 512 << 10
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	dir := t.TempDir()
	seed := make([]byte, 16*page)
	image := bytes.Clone(seed)
	id := measured(t, 7501, seed)
	q := newBuffered(t, dir, id, queue*frame, input*frame)
	dst, err := CreateTarget(dir, id, count*frame)
	requireOK(t, err)
	keep(t, dst)
	anchor, err := dst.InstallSeed(id, bytes.NewReader(seed))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(anchor))
	var records [count][]byte
	for i := range records {
		off := (i * 2053) % (len(seed) - page + 1)
		records[i] = binary.BigEndian.AppendUint32(nil, uint32(off))
		records[i] = append(records[i], bytes.Repeat([]byte{byte(i + 1)}, page)...)
		copy(image[off:], records[i][4:])
	}
	tip := id.Boundary()
	begin := time.Now()
	for _, data := range records[:queue] {
		tip = produce(t, q, tip, data)
	}
	// A pause does not cancel an admitted change or free queue space.
	full := func(gen uint64, paused bool) {
		t.Helper()
		b, err := q.Backlog()
		requireOK(t, err)
		view, err := TryBacklogs([]Stream{id}, []*BufferedSource{q})
		requireOK(t, err)
		if len(view) != 1 || view[0] != b {
			t.Fatal("full backlog observation changed")
		}
		if b.Head != tip || b.Paused != paused || b.PauseGeneration != gen ||
			b.Capture != (RingBacklog{input, input * payload, input * frame, input * frame}) ||
			b.Delivery != (RingBacklog{queue, queue * payload, queue * frame, queue * frame}) {
			t.Fatalf("unexpected full backlog: %+v", b)
		}
	}
	var local, after, paired time.Duration
	var held []byte
	first, err := q.DrainPaced(ctx, rate, func(_ context.Context, r Record) ([]byte, error) {
		if held != nil || r.Sequence != 1 || !bytes.Equal(r.Payload, records[0]) {
			t.Fatal("unexpected first delivery")
		}
		raw, err := apply(t, dst, r).MarshalBinary()
		requireOK(t, err)
		held = bytes.Clone(raw)
		var start time.Time
		tip, start, local, after = pauseDuringAdmission(t, q, tip, records[queue:count-1], index, delay)
		requireOK(t, dst.SetPaused(id, 1, true))
		paired = time.Since(start)
		tip = produce(t, q, tip, records[count-1])
		full(1, true)
		requireError(t, q.CatchUp(), ErrFull)
		_, err = q.Capture(tip, payload, func() ([]byte, error) {
			t.Fatal("read an unreserved change")
			return nil, nil
		})
		requireError(t, err, ErrInputFull)
		requireError(t, q.CheckFrozenSource(tip, 1), ErrSequence)
		full(1, true)
		if resume {
			requireOK(t, dst.SetPaused(id, 2, false))
			requireOK(t, q.SetPaused(id, 2, false))
		}
		// This reply belongs to the drain that preceded the Pause.
		return raw, nil
	})
	requireError(t, err, ErrPaused)
	if first.InitialBacklog != queue || first.FinalBacklog != count || first.AttemptedBytes != payload ||
		first.ConfirmedRecords != 0 || first.ConfirmedBytes != 0 || len(held) == 0 {
		t.Fatal(first)
	}
	generation := uint64(1)
	if resume {
		generation = 2
	}
	full(generation, !resume)
	reopen := func() {
		t.Helper()
		requireOK(t, q.Close())
		requireOK(t, dst.Close())
		q = resumeBuffered(t, dir, id)
		dst, err = OpenTarget(dir, id)
		requireOK(t, err)
		keep(t, dst)
	}
	reopen()
	full(generation, !resume)
	if !resume {
		n, err := q.Drain(ctx, func(context.Context, Record) ([]byte, error) {
			t.Fatal("delivered during durable Pause")
			return nil, nil
		})
		requireError(t, err, ErrPaused)
		if n != 0 {
			t.Fatal("released while paused")
		}
		requireOK(t, dst.SetPaused(id, 2, false))
		requireOK(t, q.SetPaused(id, 2, false))
	}
	full(2, false)
	requireError(t, q.SetPaused(id, 1, true), ErrSequence)
	requireError(t, dst.SetPaused(id, 1, true), ErrSequence)
	sent := 0
	second, err := q.DrainPaced(ctx, rate, func(_ context.Context, r Record) ([]byte, error) {
		if sent >= count || r.Sequence != uint64(sent+1) || !bytes.Equal(r.Payload, records[sent]) {
			t.Fatal("replay order or contents changed")
		}
		raw, err := apply(t, dst, r).MarshalBinary()
		requireOK(t, err)
		if sent == 0 && !bytes.Equal(raw, held) {
			t.Fatal("receipt changed at retry")
		}
		sent++
		return raw, nil
	})
	requireOK(t, err)
	if sent != count || second.InitialBacklog != count || second.FinalBacklog != 0 ||
		second.ConfirmedRecords != count || second.ConfirmedBytes != count*payload ||
		second.AttemptedBytes != second.ConfirmedBytes || second.Waiting <= 0 {
		t.Fatal(second)
	}
	through := time.Since(begin)
	requireOK(t, q.SetPaused(id, 3, true))
	requireOK(t, dst.SetPaused(id, 3, true))
	reopen()
	b, err := q.Backlog()
	requireOK(t, err)
	if b.Records() != 0 || b.PayloadBytes() != 0 || b.Head != tip || !b.Paused || b.PauseGeneration != 3 {
		t.Fatal(b)
	}
	witness := FrozenFixture{Tip: tip, PauseGeneration: 3, ImageDigest: sha256.Sum256(image)}
	requireOK(t, q.InspectFrozen(dst, witness, func(p []byte) error {
		if !bytes.Equal(image, p) {
			return ErrPayload
		}
		return nil
	}))
	t.Logf("pause hold_ns=%d local_ns=%d after_release_ns=%d paired_ns=%d replay_ns=%d through_ns=%d records=%d attempts=%d backlog_bytes=%d",
		delay.Nanoseconds(), local.Nanoseconds(), after.Nanoseconds(), paired.Nanoseconds(),
		second.Elapsed.Nanoseconds(), through.Nanoseconds(), sent, sent+1, count*payload)
	if after > 10*time.Second || second.Elapsed > 45*time.Second {
		t.Fatal("exceeded private post-release or replay budget")
	}
}
