//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Pin a candidate at an acknowledged, uncontested, complete flush.
// The point and any seal become stale if a later request arrives.
func flushPoint(t *testing.T, v *volume, prev uint64, uncertain uint32) uint64 {
	t.Helper()
	fail(t, windows.FlushFileBuffers(v.h))
	next := prev + 1
	v.reject(t, encode(v.key, markPoint, next), replyBytes)
	r := v.receive(t)
	if r.seq != next || r.flags != firstFlag|lastFlag|flushFlag || r.detail != 0x200 || r.offset != 0 || len(r.payload) != 0 {
		t.Fatalf("expected a clean terminal flush %s", r)
	}
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	v.reject(t, encode(v.key, markPoint, prev), replyBytes)
	v.reject(t, encode(v.key, markPoint, next+1), replyBytes)
	for i := 0; i < 2; i++ {
		good, err := v.request(markPoint, next)
		if err != nil {
			t.Fatalf("mark rejected after %s, current %s: %v", r, v.do(t, query, 0), err)
		}
		if good.mode != active || good.pending != 0 || good.ack != next || good.tail != next || good.detail != uncertain {
			t.Fatalf("inconsistent recovery point %s", good)
		}
	}
	return next
}

// Postmortem only. Require a fresh reader and a demonstrably lost
// generation. No previously collected prefix becomes evidence.
func TestAbandonPoint(t *testing.T) {
	trial(t, "SIMM909-SRC")
	if os.Getenv("SIMM_NTFS_MODE") != "" {
		checkNTFS(t)
	}
	v := openSource(t)
	gap := v.require(t, lost)
	t.Logf("discarding lost epoch %s", gap)
	for _, op := range []uint32{seal, peek, armPoints, readDirty} {
		v.reject(t, encode(v.key, op, 0), replyBytes+chunkBytes)
	}
	v.reject(t, encode(v.key, markPoint, gap.tail), replyBytes)
	v.reject(t, encode(v.key, ack, gap.ack+1), replyBytes)
	v.do(t, reset, 0)
	v.require(t, off)
}

func TestRawPointGate(t *testing.T) {
	v := openRaw(t)
	// This guest's raw handle emits a stack flag which is not eligible
	// in NTFS mode. The local flush must still complete successfully.
	v.do(t, armPoints, 0)
	fail(t, windows.FlushFileBuffers(v.h))
	if bad := v.require(t, lost); bad.loss != 10 || bad.detail != 0x200 || bad.tail != 0 {
		t.Fatalf("wrong flush accepted %s", bad)
	}
	v.reject(t, encode(v.key, markPoint, 1), replyBytes)
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	v.do(t, reset, 0)
	original := v.key
	v.reject(t, encode(original, armRawPoints, 1), replyBytes)
	v.reject(t, encode(original, markPoint, 0), replyBytes)
	v.do(t, armRawPoints, 0)
	v.reject(t, encode(v.key, markPoint, 0), replyBytes)
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	seq := flushPoint(t, v, 0, 0)
	v.reject(t, encode(original, markPoint, seq), replyBytes)
	want := pattern(4096, 72)
	fail(t, rawIO(v.h, rawBase, want, true))
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	if got := v.receive(t); got.seq != seq+1 || !bytes.Equal(got.payload, want) {
		t.Fatalf("wrong post-point write %s", got)
	}
	v.reject(t, encode(v.key, markPoint, seq), replyBytes)
	v.reject(t, encode(v.key, markPoint, seq+1), replyBytes)
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	final := flushPoint(t, v, seq+1, 0)
	v.do(t, seal, 0)
	v.reject(t, encode(v.key, markPoint, final), replyBytes)
	v.do(t, reset, 0)
	// A later epoch, even with the same sequence, cannot reuse a point.
	for _, op := range []uint32{arm, armParallelFlushes, armRawPoints} {
		v.do(t, op, 0)
		fail(t, windows.FlushFileBuffers(v.h))
		v.receive(t)
		if op == armRawPoints {
			v.reject(t, encode(v.key, seal, 0), replyBytes)
			v.do(t, markPoint, 1)
		} else {
			v.reject(t, encode(v.key, markPoint, 1), replyBytes)
		}
		v.do(t, seal, 0)
		v.do(t, reset, 0)
	}
}

// A single writer issues a real flush before reaping the asynchronous
// write. Never count a serialized pair as evidence of actual overlap.
func TestRawPointRaces(t *testing.T) {
	testRawPointOrder(t, false)
}

func TestRawPointReverse(t *testing.T) {
	testRawPointOrder(t, true)
}

// Observe the reservation before submitting the write. A query is only
// evidence of arrival. The flush may finish by the time the write reaches
// the device. Only the observer's final flag counts as a real overlap.
func flushThenWrite(v *volume, cursor uint64, w *pendingIO) error {
	done := make(chan error, 1)
	go func(h windows.Handle) { done <- windows.FlushFileBuffers(h) }(v.h)
	end := time.Now().Add(5 * time.Second)
	for {
		r, err := v.request(query, 0)
		if err != nil || r.identity != v.key || r.mode != active || r.ack != cursor || r.tail > cursor+1 || time.Now().After(end) {
			return errors.Join(err, <-done, errors.New("expected initial flush reservation"))
		}
		if r.tail == cursor+1 {
			break
		}
		runtime.Gosched()
	}
	w.begin(v.h, rawBase, true)
	return errors.Join(w.finish(v.h), <-done)
}

func testRawPointOrder(t *testing.T, reverse bool) {
	t.Helper()
	v := openRawMode(t, true)
	v.do(t, armRawPoints, 0)
	const size = 256 << 10
	var uncertain uint32
	var cursor uint64
	for trial := 0; trial < 32; trial++ {
		w := &pendingIO{block: pattern(size, trial+1)}
		if reverse {
			fail(t, flushThenWrite(v, cursor, w))
		} else {
			w.begin(v.h, rawBase, true)
			err := windows.FlushFileBuffers(v.h)
			fail(t, errors.Join(err, w.finish(v.h)))
		}
		state := v.require(t, active)
		if state.ack != cursor || state.tail <= cursor+1 {
			t.Fatalf("missing write and flush %s", state)
		}
		seen := 0
		wantFlush := state.tail
		if reverse {
			wantFlush = cursor + 1
		}
		gotFlush := false
		var raced bool
		for cursor < state.tail {
			r := v.receive(t)
			cursor++
			if r.seq != cursor {
				t.Fatal("missing fragment")
			}
			if r.flags&flushFlag != 0 {
				if gotFlush || r.flags&^uncertainFlag != flushFlag|firstFlag|lastFlag || r.detail != 0x200 || r.seq != wantFlush || len(r.payload) != 0 || r.offset != 0 {
					t.Fatalf("unexpected flush %s", r)
				}
				gotFlush = true
				raced = r.flags&uncertainFlag != 0
			} else {
				if r.flags&dataFlag == 0 || r.flags&uncertainFlag != 0 || r.offset != uint64(rawBase+seen) ||
					len(r.payload) == 0 || len(r.payload) > size-seen || !bytes.Equal(r.payload, w.block[seen:seen+len(r.payload)]) {
					t.Fatalf("unexpected write %s", r)
				}
				seen += len(r.payload)
			}
		}
		if seen != size || !gotFlush {
			t.Fatal("incomplete replay")
		}
		if raced {
			uncertain++
		}
		if raced || reverse {
			v.reject(t, encode(v.key, markPoint, cursor), replyBytes)
			v.reject(t, encode(v.key, seal, 0), replyBytes)
		}
		cursor = flushPoint(t, v, cursor, uncertain)
		d := &pendingIO{block: aligned(size)}
		d.begin(v.h, rawBase, false)
		fail(t, d.finish(v.h))
		if !bytes.Equal(d.block, w.block) {
			t.Fatal("independent disk mismatch")
		}
	}
	end := v.do(t, seal, 0)
	if end.mode != sealed || end.tail != cursor || end.ack != cursor || end.detail != uncertain {
		t.Fatalf("wrong terminal point %s", end)
	}
	v.do(t, reset, 0)
	t.Logf("flush first=%t, 32 writes, %d contested flushes, 32 later clean points, %d records", reverse, uncertain, cursor)
	if uncertain == 0 {
		t.Fatal("no observed write/flush overlap")
	}
}
