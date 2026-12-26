//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Each eight-write pattern plus two flushes fills exactly one ring.
// Leave both full while the writer finishes. The driver must preserve
// the next 40 records, including the refused read, with no consumption.
// The target here is a private journal in this guest. The paired NTFS
// test separately measures actual delivery over the private switch.
func TestCaptureBacklogRecovery(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	want, image, err := Reference(epoch)
	fail(t, err)
	id := want.Stream
	v := openRaw(t)
	seed := lockedSeed(t, v, id)
	const payload = 80*512 + 8*4 + 2*12
	const capacity = payload + 10*36
	const windows = 3
	dir := t.TempDir()
	q, err := cr.CreateBufferedSource(dir, id, capacity, capacity)
	fail(t, err)
	defer func() {
		if q != nil {
			fail(t, q.Close())
		}
	}()
	dst, err := cr.CreateTarget(dir, id, windows*2*capacity)
	fail(t, err)
	defer func() {
		if dst != nil {
			fail(t, dst.Close())
		}
	}()
	proof, err := dst.InstallSeed(id, bytes.NewReader(seed))
	fail(t, err)
	fail(t, q.ConfirmSeed(proof))
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pause := func(generation uint64, paused bool) {
		t.Helper()
		fail(t, q.SetPaused(id, generation, paused))
		fail(t, dst.SetPaused(id, generation, paused))
	}
	reopen := func() {
		t.Helper()
		snapshot, err := q.Backlog()
		fail(t, err)
		peer, err := dst.Progress()
		fail(t, err)
		fail(t, q.Close())
		fail(t, dst.Close())
		q, err = cr.OpenBufferedSource(dir, id)
		fail(t, err)
		dst, err = cr.OpenTarget(dir, id)
		fail(t, err)
		current, err := q.Backlog()
		fail(t, err)
		now, err := dst.Progress()
		fail(t, err)
		if current != snapshot || now != peer {
			t.Fatal("backlog or receipt changed after close and reopen")
		}
	}
	pause(1, true)
	v.do(t, arm, 0)
	for i := 0; i < 16; i++ {
		fail(t, writeBlock(v.h, i))
	}
	tip := id.Boundary()
	mode := uint32(active)
	for round, cut := range []uint64{1, 10, 19} {
		gen := uint64(2*round + 1)
		for ring := 0; ring < 2; ring++ {
			for i := 0; i < 10; i++ {
				tip = captureRecord(t, v, q, tip, v.do(t, peek, 0), Records, mode)
			}
			if ring == 0 {
				fail(t, q.CatchUp())
			}
		}
		failIf := func(err, want error) {
			t.Helper()
			if !errors.Is(err, want) {
				t.Fatalf("wanted %v, got %v", want, err)
			}
		}
		failIf(q.CatchUp(), cr.ErrFull)
		full, err := q.Backlog()
		fail(t, err)
		if full.Head != tip || !full.Paused || full.PauseGeneration != gen ||
			full.Capture != full.Delivery || full.Capture.Records != 10 || full.Capture.StoredBytes != capacity ||
			full.Capture.CapacityBytes != capacity || full.PayloadBytes() != 2*payload {
			t.Fatal("wrong paused backlog")
		}
		if round == 0 {
			for i := 16; i < Operations; i++ {
				fail(t, writeBlock(v.h, i))
			}
			head := v.require(t, active)
			if head.ack != 20 || head.tail != Records || head.loss != 0 {
				t.Fatal("writer stalled or lost records")
			}
			first, err := windowPatch(v.do(t, peek, 0), 21, Records, active)
			fail(t, err)
			_, err = q.Capture(tip, len(first), func() ([]byte, error) { t.Fatal("read after refused admission"); return nil, nil })
			failIf(err, cr.ErrInputFull)
			v.do(t, seal, 0)
			mode = sealed
			again, err := windowPatch(v.do(t, peek, 0), 21, Records, sealed)
			fail(t, err)
			if !bytes.Equal(first, again) {
				t.Fatal("refused driver record changed")
			}
			raw := aligned(WindowSize)
			fail(t, rawIO(v.h, rawBase, raw, false))
			if !bytes.Equal(raw, image[:WindowSize]) {
				t.Fatal("local image changed under pressure")
			}
		}
		reopen()
		_, err = q.Drain(ctx, func(context.Context, cr.Record) ([]byte, error) { t.Fatal("paused sender ran"); return nil, nil })
		failIf(err, cr.ErrPaused)
		pause(gen+1, false)
		lost := errors.New("discard durable receipt")
		var discarded []byte
		apply := func(r cr.Record) ([]byte, error) {
			receipt, err := dst.Apply(r)
			if err != nil {
				return nil, err
			}
			return receipt.MarshalBinary()
		}
		n, err := q.Drain(ctx, func(_ context.Context, r cr.Record) ([]byte, error) {
			raw, e := apply(r)
			if e == nil && r.Sequence == uint64(20*round)+cut {
				discarded = raw
				return nil, lost
			}
			return raw, e
		})
		failIf(err, lost)
		if n+1 != cut || len(discarded) == 0 {
			t.Fatal("missed scheduled receipt loss")
		}
		reopen()
		pending, err := q.Backlog()
		fail(t, err)
		if pending.Records() != 20-n || pending.Head != tip {
			t.Fatal("lost reply reclaimed data")
		}
		retried := false
		stats, err := q.DrainPaced(ctx, 512<<10, func(_ context.Context, r cr.Record) ([]byte, error) {
			raw, e := apply(r)
			if e == nil && !retried {
				if !bytes.Equal(raw, discarded) {
					return nil, cr.ErrReconcile
				}
				retried = true
			}
			return raw, e
		})
		fail(t, err)
		if !retried || n+stats.ConfirmedRecords != 20 || stats.InitialBacklog != pending.Records() || stats.FinalBacklog != 0 ||
			stats.ConfirmedBytes != uint64(pending.PayloadBytes()) || stats.AttemptedBytes != stats.ConfirmedBytes {
			t.Fatal("wrong catch-up accounting")
		}
		pause(gen+2, true)
		reopen()
		drained, err := q.Backlog()
		fail(t, err)
		if drained.Records() != 0 || drained.PayloadBytes() != 0 || drained.Head != tip || drained.PauseGeneration != gen+2 || !drained.Paused {
			t.Fatal("incomplete catch-up")
		}
		t.Logf("backlog round=%d full_bytes=%d lost_relative=%d replayed=%d paced_bytes=%d elapsed_ns=%d", round+1, full.PayloadBytes(), cut, stats.ConfirmedRecords, stats.ConfirmedBytes, stats.Elapsed.Nanoseconds())
	}
	got, position, err := dst.FixtureImage()
	fail(t, err)
	state := v.require(t, sealed)
	if position != want || tip != want || state.ack != Records || state.tail != Records || state.loss != 0 || !bytes.Equal(image, got) {
		t.Fatal("sealed pressure history or reconstructed image mismatch")
	}
	v.do(t, reset, 0)
	v.require(t, off)
	t.Log("60 exact records, three full-ring cycles, 40 driver slots held, three retry boundaries and nine reopens")
}
