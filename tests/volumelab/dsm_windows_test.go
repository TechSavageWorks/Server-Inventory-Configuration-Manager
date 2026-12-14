//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"fmt"
	"math/bits"
	"os"
	"testing"
	"time"
)

const storageDSM = 0x2d9404

func validDsmInfo(b []byte) bool {
	if len(b) != 32 {
		return false
	}
	shape, count, size := le.Uint32(b[16:]), le.Uint32(b[20:]), le.Uint64(b[24:])
	switch shape {
	case 0:
		return le.Uint64(b[8:]) == 0 && count == 0 && size == 0
	case 1:
		return count == 0 && size == 0
	case 2, 3:
		align := uint64(512)
		if shape == 3 {
			align = 4096
		}
		input := le.Uint32(b)
		return le.Uint32(b[8:]) == 1 && le.Uint32(b[12:])&1 == 0 && count > 0 && count <= 64 &&
			input >= 32+count*16 && input <= 4096 && size >= align*uint64(count) && size <= scratchBytes && size%align == 0
	}
	return false
}

// Generate normal NTFS activity. No raw trim is sent. Only newly created,
// verified fixtures on this exact scratch volume are eligible for removal.
func deleteFixtures(t *testing.T, epoch string, v *volume) (func(), []byte) {
	t.Helper()
	stride := 65536
	if v != nil {
		stride = 32768
	}
	wantMap := make([]byte, mapBytes)
	var names []string
	for i := 1; i <= 4; i++ {
		path := fmt.Sprintf("X:\\SIMM909-%s-delete-%d.bin", epoch, i)
		b := pattern(i*stride, 911+i)
		copy(b, epoch)
		saveNew(t, path, b)
		if v != nil {
			offset := fixtureOffset(t, v.h, path, len(b))
			for at := offset; at < offset+len(b); at += pageBytes {
				p := at / pageBytes
				if pageChanged(wantMap, p) {
					t.Fatal("overlapping fixtures")
				}
				wantMap[p/8] |= 1 << (p % 8)
			}
		}
		names = append(names, path)
	}
	return func() {
		for i, path := range names {
			want := pattern((i+1)*stride, 912+i)
			copy(want, epoch)
			st, err := os.Lstat(path)
			fail(t, err)
			if !st.Mode().IsRegular() || st.Size() != int64(len(want)) {
				t.Fatal("unexpected delete fixture")
			}
			data, err := os.ReadFile(path)
			fail(t, err)
			if !bytes.Equal(data, want) {
				t.Fatal("fixture changed before deletion")
			}
			fail(t, os.Remove(path))
		}
	}, wantMap
}

func TestNTFSDeleteProbe(t *testing.T) {
	id := trial(t, "SIMM909-SRC")
	checkNTFS(t)
	v := openSource(t)
	waitDisarmed(t, v)
	remove, _ := deleteFixtures(t, id, nil)
	waitDisarmed(t, v)
	v.reject(t, encode(v.key, dsmSummary, 0), replyBytes+32)
	v.do(t, armPoints, 0)
	v.reject(t, encode(v.key, beginTrim, 0), replyBytes)
	v.reject(t, encode(v.key, dsmSummary, 0), replyBytes+32)
	remove()
	end := time.Now().Add(30 * time.Second)
	var st reply
	for {
		st = v.do(t, query, 0)
		if st.mode == lost && st.pending == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("no settled request after deletion: %s", st)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if st.loss != 6 || st.detail != storageDSM || st.ack != 0 || st.identity != v.key {
		t.Fatalf("unexpected loss: %s", st)
	}
	v.logControls(t)
	for _, action := range []uint32{peek, seal, readDirty, markPoint, readTrim} {
		v.reject(t, encode(v.key, action, 0), replyBytes+chunkBytes)
	}
	v.reject(t, encode(v.key, dsmSummary, 1), replyBytes+32)
	v.reject(t, encode(v.key, dsmSummary, 0), replyBytes+31)
	other := openSource(t)
	other.reject(t, encode(v.key, dsmSummary, 0), replyBytes+32)
	other.close()
	b := v.do(t, dsmSummary, 0).payload
	if !bytes.Equal(b, v.do(t, dsmSummary, 0).payload) {
		t.Fatal("first loss changed")
	}
	t.Logf("DSM after NTFS delete: input=%d output=%d action=%#x flags=%#x shape=%d ranges=%d bytes=%d at tail=%d, no seal", le.Uint32(b), le.Uint32(b[4:]), le.Uint32(b[8:]), le.Uint32(b[12:]), le.Uint32(b[16:]), le.Uint32(b[20:]), le.Uint64(b[24:]), st.tail)
	v.do(t, reset, 0)
	v.reject(t, encode(v.key, dsmSummary, 0), replyBytes+32)
	if le.Uint32(b[16:]) < 2 {
		t.Fatal("unclassified storage request")
	}
}

func countTrim(bitmap []byte) int {
	var n int
	for _, b := range bitmap {
		n += bits.OnesCount8(b)
	}
	return n
}

func validTrimMap(r reply) bool {
	b := r.payload
	if r.mode != sealed || r.pending != 0 || r.tail != r.ack || r.tail == 0 || len(b) != 16+mapBytes || le.Uint64(b) >= r.tail {
		return false
	}
	requests, pages := le.Uint32(b[8:]), le.Uint32(b[12:])
	n := countTrim(b[16:])
	return requests > 0 && requests <= pages && pages <= maxTrimPages && n > 0 && n <= int(pages)
}

func lockedTrim(t *testing.T, v *volume, end reply) []byte {
	t.Helper()
	v.reject(t, encode(v.key, readDirty, 0), replyBytes+chunkBytes)
	v.reject(t, encode(v.key, readTrim, 1), replyBytes+chunkBytes)
	v.reject(t, encode(v.key, readTrim, 0), replyBytes+16+mapBytes-1)
	m := v.do(t, readTrim, 0)
	if m.tail != end.tail || m.ack != end.ack || !bytes.Equal(m.payload, v.do(t, readTrim, 0).payload) {
		t.Fatal("trim map changed")
	}
	b := m.payload
	t.Logf("locked at %d, last trim completion after %d, %d requests, %d pages submitted, %d distinct", end.tail, le.Uint64(b), le.Uint32(b[8:]), le.Uint32(b[12:]), countTrim(b[16:]))
	return b
}

func TestNTFSTrimPoint(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	checkNTFS(t)
	v := openSource(t)
	waitDisarmed(t, v)
	remove, want := deleteFixtures(t, epoch, v)
	v.close()
	v, b := prepareNTFSMode(t, epoch, armTrimPoints)
	in := beginNTFS(t, epoch, "points", b.at, b.data, b.digest)
	remove()
	// NTFS may defer the control. The time limit does not prove completion.
	// Require the actual map, an independently known extent and a new flush.
	end := time.Now().Add(25 * time.Second)
	for time.Now().Before(end) {
		state := v.do(t, query, 0)
		if state.mode != active {
			t.Fatalf("deletion capture failed: %s", state)
		}
		time.Sleep(150 * time.Millisecond)
	}
	v.reject(t, encode(v.key, readTrim, 0), replyBytes+chunkBytes)
	other := openSource(t)
	other.reject(t, encode(v.key, readTrim, 0), replyBytes+chunkBytes)
	other.close()
	lockForPoint(t, v)
	terminal := in.pointEnd(t, v)
	_ = checkPointTrace(t, in, b.data, terminal, nil)
	m := lockedTrim(t, v, terminal)
	if !bytes.Equal(m[16:], want) || countTrim(want) != 80 {
		t.Fatal("map does not match the exact deleted file extents")
	}
	got := readChanged(t, v.h, m[16:], b.data)
	if len(got) != 80*pageBytes {
		t.Fatal("unexpected reread size")
	}
	sum := scanNTFS(t, v.h, b.data, true)
	v.do(t, reset, 0)
	v.reject(t, encode(v.key, readTrim, 0), replyBytes+chunkBytes)
	unlockNTFS(t, v.h)
	t.Logf("80 deleted pages independently matched and reread under lock, full partition SHA256=%x", sum)
}
