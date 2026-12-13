//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"golang.org/x/sys/windows"
	"testing"
)

func TestOwnerExit(t *testing.T) {
	owner := openSource(t)
	owner.require(t, off)
	other := openSource(t)
	owner.do(t, arm, 0)
	other.key = owner.key
	for _, op := range []uint32{peek, ack, seal, reset} {
		other.reject(t, encode(other.key, op, 0), replyBytes+chunkBytes)
	}
	owner.close()
	gap := other.require(t, lost)
	if gap.loss != 7 {
		t.Fatalf("expected owner loss, got %s", gap)
	}
	other.reject(t, encode(other.key, peek, 0), replyBytes+chunkBytes)
	other.do(t, reset, 0)
	other.require(t, off)
	t.Logf("orphaned session invalidated %s", gap)
}

func TestRawOverflow(t *testing.T) {
	v := openRaw(t)
	v.do(t, arm, 0)
	// Saturate a consumer that never acknowledges. The last request
	// spans two slots, but there is room for only one.
	b := aligned(4096)
	for i := 0; i < depth-1; i++ {
		le.PutUint32(b, uint32(i))
		fail(t, rawIO(v.h, rawBase, b, true))
	}
	full := v.require(t, active)
	if full.tail != depth-1 {
		t.Fatalf("expected one free slot %s", full)
	}
	old := v.key
	fail(t, rawIO(v.h, rawBase, pattern(chunkBytes+sector, 271), true))
	bad := v.require(t, lost)
	if bad.loss != 1 || bad.tail != full.tail || bad.detail != 2 {
		t.Fatalf("partial reservation or wrong loss %s", bad)
	}
	for _, op := range []uint32{peek, arm, seal} {
		v.reject(t, encode(v.key, op, 0), replyBytes+chunkBytes)
	}
	v.reject(t, encode(v.key, ack, 1), replyBytes)
	last := pattern(4096, 300)
	fail(t, rawIO(v.h, rawBase, last, true))
	fail(t, windows.FlushFileBuffers(v.h))
	fail(t, rawIO(v.h, rawBase, b, false))
	if !bytes.Equal(last, b) || v.require(t, lost).loss != 1 {
		t.Fatal("lost the final local write or cleared the gap")
	}
	v.do(t, reset, 0)
	// Explicitly take a new baseline under the volume lock.
	fail(t, rawIO(v.h, rawBase, b, false))
	if !bytes.Equal(last, b) {
		t.Fatal("baseline mismatch")
	}
	v.do(t, arm, 0)
	v.reject(t, encode(old, peek, 0), replyBytes+chunkBytes)
	b[0] ^= 1
	fail(t, rawIO(v.h, rawBase, b, true))
	v.do(t, seal, 0)
	r := v.receive(t)
	if r.seq != 1 || !bytes.Equal(r.payload, b) {
		t.Fatal("bad reseed")
	}
	v.do(t, reset, 0)
	t.Logf("local writes continued after %s, fresh epoch=%d", bad, v.key.epoch)
}

func TestRawWrap(t *testing.T) {
	v := openRaw(t)
	v.do(t, arm, 0)
	n := depth*3 + 17
	for i := 0; i < n; i++ {
		size := 4096
		if i%7 == 0 {
			size = 2*chunkBytes + sector
		}
		offset := rawBase + (i%15)*sector
		b := pattern(size, i)
		fail(t, rawIO(v.h, offset, b, true))
		for p := 0; p < size; {
			r := v.receive(t)
			if r.flags&dataFlag == 0 || r.offset != uint64(offset+p) || len(r.payload) == 0 || len(r.payload) > size-p ||
				!bytes.Equal(b[p:p+len(r.payload)], r.payload) {
				t.Fatalf("bad fragment %s", r)
			}
			p += len(r.payload)
		}
	}
	v.do(t, seal, 0)
	final := v.require(t, sealed)
	if final.ack != final.tail || final.tail < depth*3 {
		t.Fatalf("no wrap %s", final)
	}
	v.do(t, reset, 0)
	t.Logf("writes=%d, %s", n, final)
}
