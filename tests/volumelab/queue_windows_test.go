//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	cr "serverinventory/internal/continuousrepl"
)

// Only this bounded fixture accepts these offsets. Larger, fragmented or
// unrelated writes require a new trial, even if a partial image looks good.
func windowPatch(r reply, expected, limit uint64, mode uint32) ([]byte, error) {
	return observedPatch(r, expected, expected-1, limit, mode)
}

func observedPatch(r reply, expected, base, limit uint64, mode uint32) ([]byte, error) {
	if (mode != sealed && mode != active) || r.mode != mode || r.loss != 0 || expected == 0 ||
		r.seq != expected || r.tail > limit || (mode == sealed && r.tail != limit) ||
		r.ack != base || expected <= base || expected-base > cr.MaxCaptureBatch ||
		r.flags & ^uint32(throughFlag|firstFlag|lastFlag|dataFlag|flushFlag) != 0 ||
		r.flags&(firstFlag|lastFlag) != firstFlag|lastFlag {
		return nil, cr.ErrReconcile
	}
	if r.flags&flushFlag != 0 {
		if expected%5 != 0 || r.flags&dataFlag != 0 || r.offset != 0 || len(r.payload) != 0 {
			return nil, cr.ErrReconcile
		}
		p := binary.BigEndian.AppendUint32(nil, WindowSize)
		return binary.BigEndian.AppendUint64(p, expected), nil
	}
	if expected%5 == 0 || r.flags&dataFlag == 0 || len(r.payload) == 0 || len(r.payload) > WindowSize ||
		r.offset < rawBase || r.offset > uint64(rawBase+WindowSize-len(r.payload)) ||
		r.offset%sector != 0 || len(r.payload)%sector != 0 {
		return nil, cr.ErrReconcile
	}
	p := binary.BigEndian.AppendUint32(nil, uint32(r.offset-rawBase))
	return append(p, r.payload...), nil
}

func captureRecord(t *testing.T, v *volume, q *cr.BufferedSource, tip cr.Position, r reply, limit uint64, mode uint32) cr.Position {
	t.Helper()
	seq := tip.Cursor + 1
	patch, err := windowPatch(r, seq, limit, mode)
	fail(t, err)
	// The peek is nondestructive. Do not consume from the driver
	// before the independent head and input journal are both durable.
	next, err := q.Capture(tip, len(patch), func() ([]byte, error) {
		again, err := windowPatch(v.do(t, peek, 0), seq, limit, mode)
		if err != nil || !bytes.Equal(patch, again) {
			return nil, cr.ErrReconcile
		}
		return again, nil
	})
	fail(t, err)
	if next.Cursor != seq {
		t.Fatal("durable input sequence mismatch")
	}
	if receipt := v.do(t, ack, seq); receipt.ack != seq || receipt.mode != mode {
		t.Fatal("driver acknowledgement mismatch")
	}
	return next
}

func lockedSeed(t *testing.T, v *volume, id cr.Stream) []byte {
	t.Helper()
	frozen := aligned(WindowSize)
	copy(frozen, Baseline())
	fail(t, rawIO(v.h, rawBase, frozen, true))
	fail(t, windows.FlushFileBuffers(v.h))
	clearBytes(frozen)
	fail(t, rawIO(v.h, rawBase, frozen, false))
	seed := append(bytes.Clone(frozen), make([]byte, 8)...)
	measured, err := cr.MeasureSeed(0, bytes.NewReader(seed))
	fail(t, err)
	if measured != id.Seed {
		t.Fatal("unexpected frozen source bytes")
	}
	return seed
}

func writeBlock(h windows.Handle, i int) error {
	at, value := WriterBlock(i)
	data := aligned(len(value))
	copy(data, value)
	if err := rawIO(h, rawBase+at, data, true); err != nil {
		return err
	}
	if (i+1)%4 == 0 {
		return windows.FlushFileBuffers(h)
	}
	return nil
}

// The writer never waits for a ring consumer or for journal admission.
// Only a complete, sealed, independently verified trial may be delivered.
func TestCapturePausedWindow(t *testing.T) {
	capturePaused(t, false)
}

func TestCaptureBatchPausedWindow(t *testing.T) {
	capturePaused(t, true)
}

func capturePaused(t *testing.T, grouped bool) {
	epoch := trial(t, "SIMM909-SRC")
	want, image, err := Reference(epoch)
	fail(t, err)
	id := want.Stream
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-source")
	fail(t, os.Mkdir(dir, 0700))
	v := openRaw(t)
	seed := lockedSeed(t, v, id)
	saveNew(t, filepath.Join(dir, "seed.bin"), seed)
	q, err := cr.CreateBufferedSource(dir, id, 64<<10, 1<<20)
	fail(t, err)
	defer q.Close()
	fail(t, q.SetPaused(id, 1, true))
	v.do(t, arm, 0)
	completePaused(t, grouped, dir, v, q, want, image)
}

func completePaused(t *testing.T, grouped bool, dir string, v *volume, q *cr.BufferedSource, want cr.Position, image []byte) {
	t.Helper()
	id := want.Stream
	writes := Operations
	if id.Volume == recoveredVolume {
		writes = recoveredWrites
	}
	records := uint64(writes + writes/4)
	if want.Cursor != records {
		t.Fatal("unexpected paused fixture length")
	}
	start := time.Now()
	for i := 0; i < writes; i++ {
		fail(t, writeBlock(v.h, i))
	}
	elapsed := time.Since(start)
	state := v.require(t, active)
	if state.tail != records || state.ack != 0 {
		t.Fatalf("invalid capture window %s", state)
	}
	v.do(t, seal, 0)
	final := aligned(WindowSize)
	fail(t, rawIO(v.h, rawBase, final, false))
	if !bytes.Equal(final, image[:WindowSize]) {
		t.Fatal("writer readback mismatch")
	}
	tip := id.Boundary()
	queued := time.Now()
	calls := 0
	for tip.Cursor < records {
		first := v.do(t, peek, 0)
		if grouped {
			tip = captureGroup(t, v, q, tip, first, records, sealed)
		} else {
			tip = captureRecord(t, v, q, tip, first, records, sealed)
		}
		calls++
	}
	durable := time.Since(queued)
	if tip != want || (grouped && calls != 1) {
		t.Fatal("ordered trace differs from independent writer")
	}
	t.Logf("grouped=%t, durable commits=%d", grouped, calls)
	if _, err := q.Drain(context.Background(), func(context.Context, cr.Record) ([]byte, error) {
		t.Fatal("delivery while paused")
		return nil, nil
	}); !errors.Is(err, cr.ErrPaused) {
		t.Fatalf("pause was not retained: %v", err)
	}
	fail(t, q.Close())
	pausedPrefix(t, dir, tip)
	if end := v.require(t, sealed); end.ack != records || end.tail != records {
		t.Fatalf("incomplete final state %s", end)
	}
	v.do(t, reset, 0)
	saveNew(t, filepath.Join(dir, "sealed.bin"), tip.Digest[:])
	t.Logf("locked seed %x, %d writes, %d flushes, writer=%s durable=%s, paused head=%d chain=%x, volume SHA256=%x",
		id.Seed.Digest, writes, records-uint64(writes), elapsed, durable, tip.Cursor, tip.Digest, sha256.Sum256(final))
}
