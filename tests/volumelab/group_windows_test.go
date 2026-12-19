//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"errors"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// The first peek bounds this group. Never wait for another completion to
// enlarge it, skip an unfinished request, or advance the driver's head while
// the durable input log still has only part of the group.
func peekGroup(t *testing.T, v *volume, first reply, base, limit uint64, mode uint32) [][]byte {
	t.Helper()
	p, err := observedPatch(first, base+1, base, limit, mode)
	fail(t, err)
	parts := [][]byte{p}
	for seq := base + 2; seq <= first.tail && len(parts) < cr.MaxCaptureBatch; seq++ {
		r := v.do(t, peekAt, seq)
		if r.seq == 0 {
			break
		}
		p, err = observedPatch(r, seq, base, limit, mode)
		fail(t, err)
		parts = append(parts, p)
	}
	return parts
}

func groupSizes(parts [][]byte) []int {
	sizes := make([]int, len(parts))
	for i, data := range parts {
		sizes[i] = len(data)
	}
	return sizes
}

func captureGroup(t *testing.T, v *volume, q *cr.BufferedSource, tip cr.Position, first reply, limit uint64, mode uint32) cr.Position {
	t.Helper()
	base := tip.Cursor
	parts := peekGroup(t, v, first, base, limit, mode)
	next, err := admitGroup(t, v, q, tip, parts, limit, mode)
	fail(t, err)
	return next
}

func admitGroup(t *testing.T, v *volume, q *cr.BufferedSource, tip cr.Position, parts [][]byte, limit uint64, mode uint32) (cr.Position, error) {
	t.Helper()
	next, err := persistGroup(t, v, q, tip, parts, limit, mode)
	if err != nil {
		return tip, err
	}
	// No cumulative skip. The existing one-record receipt contract still
	// applies even after the journal has committed the entire batch.
	for seq := tip.Cursor + 1; seq <= next.Cursor; seq++ {
		if r := v.do(t, ack, seq); r.ack != seq || r.mode != mode {
			t.Fatal("driver receipt mismatch after group commit")
		}
	}
	return next, nil
}

// Leave receipts to the caller. The power test interrupts the same path
// after durable admission but before the last kernel acknowledgment.
func persistGroup(t *testing.T, v *volume, q *cr.BufferedSource, tip cr.Position, parts [][]byte, limit uint64, mode uint32) (cr.Position, error) {
	t.Helper()
	base := tip.Cursor
	var entered bool
	next, err := q.CaptureBatch(tip, groupSizes(parts), func(i int) ([]byte, error) {
		entered = true
		seq := base + uint64(i) + 1
		again, err := observedPatch(v.do(t, peekAt, seq), seq, base, limit, mode)
		if err != nil || !bytes.Equal(parts[i], again) {
			return nil, cr.ErrReconcile
		}
		return again, nil
	})
	if errors.Is(err, cr.ErrInputFull) && entered {
		t.Fatal("full input after a partial read")
	}
	if err != nil {
		return tip, err
	}
	if next.Cursor != base+uint64(len(parts)) {
		t.Fatal("incomplete batch commit")
	}
	return next, nil
}

func TestRawLookAhead(t *testing.T) {
	v := openRaw(t)
	const size = replyBytes + chunkBytes
	const last = cr.MaxCaptureBatch + 1
	v.reject(t, encode(v.key, peekAt, 1), size)
	v.do(t, arm, 0)
	for i := 1; i <= last; i++ {
		fail(t, rawIO(v.h, rawBase, pattern(sector, i), true))
	}
	if r := v.require(t, active); r.tail != last {
		t.Fatalf("unexpected look-ahead fixture %s", r)
	}
	v.reject(t, encode(v.key, peekAt, 0), size)
	v.reject(t, encode(v.key, peekAt, 2), size)
	v.reject(t, encode(v.key, peekAt, 1), replyBytes)
	v.reject(t, encode(v.key, peekAt, 2), size)
	for i := 1; i < last; i++ {
		r := v.do(t, peekAt, uint64(i))
		if r.seq != uint64(i) || r.ack != 0 || r.offset != rawBase || !bytes.Equal(r.payload, pattern(sector, i)) {
			t.Fatalf("wrong record at %d: %s", i, r)
		}
	}
	v.reject(t, encode(v.key, peekAt, last), size)
	v.reject(t, encode(v.key, ack, 2), replyBytes)
	v.do(t, seal, 0)
	if r := v.receive(t); r.seq != 1 {
		t.Fatal("look-ahead moved the head")
	}
	v.reject(t, encode(v.key, peekAt, 1), size)
	v.reject(t, encode(v.key, peekAt, last+1), size)
	if r := v.do(t, peekAt, last); r.seq != last || r.ack != 1 || !bytes.Equal(r.payload, pattern(sector, last)) {
		t.Fatal("look-ahead did not move with the first receipt")
	}
	for i := 2; i <= last; i++ {
		if r := v.receive(t); r.seq != uint64(i) || !bytes.Equal(r.payload, pattern(sector, i)) {
			t.Fatal("look-ahead changed a later record")
		}
	}
	v.do(t, reset, 0)
	v.require(t, off)
}

// Capacity is sufficient for the pair alone. After the first record there
// is still space for either member, but not for a complete group of two.
func TestCaptureBatchPressure(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	want, _, err := Reference(epoch)
	fail(t, err)
	v := openRaw(t)
	lockedSeed(t, v, want.Stream)
	dir := t.TempDir()
	q, err := cr.CreateBufferedSource(dir, want.Stream, 64<<10, 4096+8192+2*(4+36))
	fail(t, err)
	defer q.Close()
	fail(t, q.SetPaused(want.Stream, 1, true))
	v.do(t, arm, 0)
	for i := 0; i < 3; i++ {
		fail(t, writeBlock(v.h, i))
	}
	tip := captureRecord(t, v, q, want.Stream.Boundary(), v.do(t, peek, 0), Records, active)
	parts := peekGroup(t, v, v.do(t, peek, 0), tip.Cursor, Records, active)
	if len(parts) != 2 {
		t.Fatal("expected two unacknowledged writes")
	}
	_, err = q.CaptureBatch(tip, groupSizes(parts), func(int) ([]byte, error) {
		t.Fatal("pre-admission refusal still called the reader")
		return nil, nil
	})
	if !errors.Is(err, cr.ErrInputFull) {
		t.Fatalf("expected full journal: %v", err)
	}
	fail(t, q.Close())
	pausedPrefix(t, dir, tip)
	again := peekGroup(t, v, v.do(t, peek, 0), tip.Cursor, Records, active)
	if len(again) != 2 || !bytes.Equal(again[0], parts[0]) || !bytes.Equal(again[1], parts[1]) {
		t.Fatal("refused group changed the driver queue")
	}
	// Simulate a failed consumer after both peeks, before either receipt.
	v.close()
	reader := openSource(t)
	r := reader.require(t, lost)
	if r.ack != 1 || r.tail != 3 || r.loss != 7 {
		t.Fatalf("unreported gap %s", r)
	}
	reader.reject(t, encode(reader.key, peekAt, 2), replyBytes+chunkBytes)
	reader.reject(t, encode(reader.key, ack, 2), replyBytes)
	reader.do(t, reset, 0)
	t.Log("batch refused before callback, both slots unchanged, reader loss kept the prefix at one")
}
