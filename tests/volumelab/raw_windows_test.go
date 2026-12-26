//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	rawBase  = 8 << 20
	rawLimit = rawBase + 4<<20
	sector   = 512
)

// Raw writes are limited to a 4 MiB window in the unformatted test
// partition. Never apply this helper to an existing filesystem.
func openRaw(t *testing.T) *volume {
	t.Helper()
	return openRawMode(t, false)
}

func openRawMode(t *testing.T, async bool) *volume {
	t.Helper()
	return openRawMember(t, async, false)
}

func openRawMember(t *testing.T, async, second bool) *volume {
	t.Helper()
	assertGuest(t, "SIMM909-SRC")
	root := "X:\\"
	if second {
		root = "Y:\\"
	}
	var fs, label [128]uint16
	var serial, component, flags uint32
	err := windows.GetVolumeInformation(windows.StringToUTF16Ptr(root), &label[0], uint32(len(label)), &serial, &component, &flags, &fs[0], uint32(len(fs)))
	if err != windows.ERROR_UNRECOGNIZED_VOLUME {
		t.Fatalf("expected RAW partition, got %q %v", windows.UTF16ToString(fs[:]), err)
	}
	v := openMember(t, async, true, second)
	v.require(t, off)
	_, err = volumeCtl(v.h, lockVolume, nil, async)
	fail(t, err)
	t.Cleanup(func() {
		if v.h != windows.InvalidHandle {
			if _, err := volumeCtl(v.h, unlockVolume, nil, async); err != nil {
				t.Error(err)
			}
		}
	})
	return v
}

func aligned(n int) []byte {
	storage := make([]byte, n+4095)
	at := int(-uintptr(unsafe.Pointer(&storage[0])) & 4095)
	return storage[at : at+n]
}

func rawIO(h windows.Handle, offset int, b []byte, write bool) error {
	if offset < rawBase || offset >= rawLimit || len(b) == 0 || len(b) > rawLimit-offset ||
		len(b)%sector != 0 || offset%sector != 0 {
		return fmt.Errorf("outside raw fixture")
	}
	pos, err := windows.SetFilePointer(h, int32(offset), nil, windows.FILE_BEGIN)
	if err != nil || pos != uint32(offset) {
		return fmt.Errorf("seek %d: %d %v", offset, pos, err)
	}
	var n uint32
	if write {
		err = windows.WriteFile(h, b, &n, nil)
	} else {
		err = windows.ReadFile(h, b, &n, nil)
	}
	if err != nil || n != uint32(len(b)) {
		return fmt.Errorf("raw I/O write=%t offset=%d done=%d/%d: %v", write, offset, n, len(b), err)
	}
	return nil
}

func pattern(size, tag int) []byte {
	p := aligned(size)
	for i := range p {
		p[i] = byte((i * 41) ^ (i >> 8) ^ (tag * 179) ^ (tag >> 3))
	}
	return p
}

func (v *volume) receive(t *testing.T) reply {
	t.Helper()
	r := v.do(t, peek, 0)
	if r.seq == 0 {
		t.Fatalf("expected completed record %s", r)
	}
	again := v.do(t, peek, 0)
	if r.seq != again.seq || r.offset != again.offset || r.flags != again.flags || !bytes.Equal(again.payload, r.payload) {
		t.Fatal("peek changed before acknowledgement")
	}
	a := v.do(t, ack, r.seq)
	b := v.do(t, ack, r.seq)
	if a.ack != r.seq || b.ack != a.ack {
		t.Fatal("receipt was not idempotent")
	}
	return r
}

func TestRawTrace(t *testing.T) {
	v := openRaw(t)
	pre := pattern(4096, 0)
	fail(t, rawIO(v.h, rawBase, pre, true))
	fail(t, windows.FlushFileBuffers(v.h))
	before := aligned(128 << 10)
	fail(t, rawIO(v.h, rawBase, before, false))
	want := bytes.Clone(before)
	replay := bytes.Clone(before)

	v.do(t, arm, 0)
	// Separate reference writer. Include serial overlap, a sector-sized
	// write, a split request, and a partial last chunk.
	ops := []struct{ at, n int }{
		{0, 4096}, {2048, 512}, {8192, 32768}, {512, 17408}, {64000, sector}, {0, 65536},
	}
	var samples [][]byte
	for i, w := range ops {
		b := pattern(w.n, i+1)
		samples = append(samples, bytes.Clone(b))
		fail(t, rawIO(v.h, rawBase+w.at, b, true))
		clearBytes(b) // an MDL is no longer owned by the driver after return
		copy(want[w.at:], samples[i])
		fail(t, windows.FlushFileBuffers(v.h))
		v.require(t, active)
	}
	v.do(t, seal, 0)
	state := v.require(t, sealed)
	if state.tail == 0 {
		t.Fatal("empty capture")
	}
	v.reject(t, encode(v.key, reset, 0), replyBytes)
	v.reject(t, encode(v.key, peek, 0), replyBytes)
	v.reject(t, encode(v.key, ack, 1), replyBytes)
	v.reject(t, encode(v.key, ack, 2), replyBytes)
	var op, seen, flushes int
	for n := uint64(1); n <= state.tail; n++ {
		r := v.receive(t)
		if r.seq != n || op >= len(ops) {
			t.Fatalf("unexpected record %s", r)
		}
		w := ops[op]
		if r.flags&flushFlag != 0 {
			if r.flags != flushFlag|firstFlag|lastFlag || len(r.payload) != 0 || r.offset != 0 || seen != w.n {
				t.Fatalf("flush out of order %s", r)
			}
			flushes++
			op++
			seen = 0
			continue
		}
		if r.flags&dataFlag == 0 || r.offset != uint64(rawBase+w.at+seen) || len(r.payload) == 0 || len(r.payload) > w.n-seen ||
			!bytes.Equal(r.payload, samples[op][seen:seen+len(r.payload)]) {
			t.Fatalf("write %d at %d: %s", op, seen, r)
		}
		if (r.flags&firstFlag != 0) != (seen == 0) || (r.flags&lastFlag != 0) != (seen+len(r.payload) == w.n) {
			t.Fatalf("bad fragment boundary %s", r)
		}
		copy(replay[w.at+seen:], r.payload)
		seen += len(r.payload)
	}
	if op != len(ops) || flushes != op || !bytes.Equal(want, replay) {
		t.Fatalf("writer mismatch %d flushes", flushes)
	}
	got := aligned(len(want))
	fail(t, rawIO(v.h, rawBase, got, false))
	if !bytes.Equal(got, want) {
		t.Fatal("direct readback disagrees with independent writer")
	}
	if v.do(t, peek, 0).seq != 0 {
		t.Fatal("remnant at empty head")
	}
	v.do(t, reset, 0)
	v.require(t, off)
	t.Logf("writes=%d flushes=%d slots=%d independently replayed SHA256=%x", op, flushes, state.tail, sha256.Sum256(replay))
}

func clearBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
