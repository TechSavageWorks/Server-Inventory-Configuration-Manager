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

func TestRawSeal(t *testing.T) {
	v := openRaw(t)
	// A reader that reached the device ACL without write access still
	// cannot issue even a status request.
	readOnly, err := windows.CreateFile(windows.StringToUTF16Ptr("\\\\.\\Simm909VolumeLab"),
		windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	fail(t, err)
	defer windows.CloseHandle(readOnly)
	limited := &volume{ctrl: readOnly, key: v.key}
	limited.reject(t, encode(v.key, query, 0), replyBytes)

	before, after := pattern(4096, 15), pattern(4096, 16)
	v.do(t, arm, 0)
	fail(t, rawIO(v.h, rawBase, before, true))
	fail(t, windows.FlushFileBuffers(v.h))
	if r := v.do(t, seal, 0); r.tail != 2 {
		t.Fatalf("seal %s", r)
	}
	fail(t, rawIO(v.h, rawBase, after, true))
	fail(t, windows.FlushFileBuffers(v.h))
	if r := v.receive(t); r.seq != 1 || !bytes.Equal(r.payload, before) {
		t.Fatal("post-seal write leaked into capture")
	}
	if r := v.receive(t); r.seq != 2 || r.flags&flushFlag == 0 {
		t.Fatal("missing final flush")
	}
	v.reject(t, encode(v.key, ack, 1), replyBytes)
	if r := v.do(t, peek, 0); r.seq != 0 || r.tail != 2 {
		t.Fatal("capture extended beyond seal")
	}
	current := aligned(4096)
	fail(t, rawIO(v.h, rawBase, current, false))
	if !bytes.Equal(current, after) {
		t.Fatal("seal interfered with the local writer")
	}
	v.do(t, reset, 0)
}

func TestRawLargeTransfer(t *testing.T) {
	v := openRaw(t)
	for _, length := range []int{1 << 20, 2 << 20} {
		v.do(t, arm, 0)
		b := pattern(length, 903)
		fail(t, rawIO(v.h, rawBase, b, true))
		got := aligned(length)
		fail(t, rawIO(v.h, rawBase, got, false))
		if !bytes.Equal(got, b) {
			t.Fatal("large local write failed")
		}
		state := v.do(t, query, 0)
		if state.mode == lost {
			if length <= 1<<20 || state.loss != 2 || state.detail <= 1<<20 {
				t.Fatalf("unexpected size gap %s", state)
			}
			v.reject(t, encode(v.key, peek, 0), replyBytes+chunkBytes)
		} else {
			// An upper layer is allowed to split before this filter.
			v.do(t, seal, 0)
			var reconstructed []byte
			for i := uint64(1); i <= state.tail; i++ {
				r := v.receive(t)
				if r.seq != i || r.flags&dataFlag == 0 || r.offset != uint64(rawBase+len(reconstructed)) {
					t.Fatalf("bad large fragment %s", r)
				}
				reconstructed = append(reconstructed, r.payload...)
			}
			if !bytes.Equal(reconstructed, b) {
				t.Fatal("accepted partial large request")
			}
		}
		t.Logf("bytes=%d %s", length, state)
		v.do(t, reset, 0)
	}
}
