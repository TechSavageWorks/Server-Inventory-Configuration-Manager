//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	cr "serverinventory/internal/continuousrepl"
)

// Keep an actual admitted prefix. Its continuous history cannot be
// extended by the post-gap seed, even if the only change is a single page.
func lostPrefix(t *testing.T, epoch string) cr.Position {
	t.Helper()
	stamp := sha256.Sum256([]byte("abandoned:" + epoch))
	old, _, err := Reference(hex.EncodeToString(stamp[:16]))
	fail(t, err)
	first, err := old.Stream.Boundary().Advance(append(make([]byte, 4), pattern(pageBytes, 0)...))
	fail(t, err)
	return first
}

func fullWindow(t *testing.T, v *volume, dir string, old cr.Position) reply {
	t.Helper()
	fail(t, os.Mkdir(dir, 0700))
	id := old.Stream
	saveNew(t, filepath.Join(dir, "seed.bin"), lockedSeed(t, v, id))
	q, err := cr.CreateBufferedSource(dir, id, 64<<10, 1<<20)
	fail(t, err)
	defer q.Close()
	fail(t, q.SetPaused(id, 1, true))
	v.do(t, armRawPoints, 0)
	fail(t, rawIO(v.h, rawBase, pattern(pageBytes, 0), true))
	tip := captureRecord(t, v, q, id.Boundary(), v.do(t, peek, 0), Records, active)
	if tip != old {
		t.Fatal("independent prefix mismatch")
	}
	v.reject(t, encode(v.key, rearmDirty, 1), replyBytes)
	for i := 1; i <= depth+1; i++ {
		fail(t, rawIO(v.h, rawBase, pattern(pageBytes, i), true))
	}
	stopped := v.require(t, lost)
	if stopped.loss != 1 || stopped.ack != 1 || stopped.tail != depth+1 {
		t.Fatalf("expected a full ring at the prefix: %s", stopped)
	}
	v.reject(t, encode(v.key, ack, 2), replyBytes)
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	fail(t, q.Close())
	pausedPrefix(t, dir, tip)
	if _, err = SealedSeed(dir, old); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("old stream had a seal")
	}
	return stopped
}

func independentReader(t *testing.T) *volume {
	t.Helper()
	v := &volume{h: windows.InvalidHandle, ctrl: windows.InvalidHandle}
	t.Cleanup(v.close)
	v.openReader(t)
	return v
}

// A write into a page already marked dirty does not change the bitmap.
// The old sample and even a correctly guessed new count must both fail.
func changedPage(t *testing.T, v *volume) uint64 {
	t.Helper()
	const before = depth + 2
	reject := func(n uint64) { v.reject(t, encode(v.key, rearmDirty, n), replyBytes) }
	reject(0)
	reject(before)
	v.reject(t, encode(v.key, readDirty, 0), replyBytes+8+mapBytes-1)
	reject(before)
	first := v.do(t, readDirty, 0)
	mask := make([]byte, mapBytes)
	mask[rawBase/pageBytes/8] = 1
	if le.Uint64(first.payload) != before || !bytes.Equal(first.payload[8:], mask) {
		t.Fatal("wrong initial map or count")
	}
	_, last := WriterBlock(1)
	block := aligned(pageBytes)
	if copy(block, last) != len(block) {
		t.Fatal("wrong marker length")
	}
	fail(t, rawIO(v.h, rawBase, block, true))
	fail(t, windows.FlushFileBuffers(v.h))
	reject(before)
	reject(before + 1)
	latest := v.do(t, readDirty, 0)
	count := le.Uint64(latest.payload)
	if count != before+1 || !bytes.Equal(latest.payload[8:], first.payload[8:]) {
		t.Fatal("expected a new write to the same page")
	}
	reject(before)
	reject(count + 1)
	v.reject(t, encode(v.key, rearmDirty, count), replyBytes-1)
	peer := independentReader(t)
	peer.reject(t, encode(v.key, rearmDirty, count), replyBytes)
	peer.close()
	v.require(t, lost)
	return count
}

func TestRearmedCapture(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	old := lostPrefix(t, epoch)
	want, image, err := RearmReference(epoch)
	fail(t, err)
	if want.Stream.Seed == old.Stream.Seed || old.Stream.Epoch == epoch {
		t.Fatal("replacement must be distinct")
	}
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-source")
	abandoned := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-lost")
	v := openRaw(t)
	stopped := fullWindow(t, v, abandoned, old)
	start := time.Now()
	count := changedPage(t, v)
	// Check the entire replicated range against a separate computation.
	// The original locked volume handle remains open across the change.
	got := aligned(WindowSize)
	fail(t, rawIO(v.h, rawBase, got, false))
	seed := append(bytes.Clone(got), make([]byte, 8)...)
	measured, err := cr.MeasureSeed(0, bytes.NewReader(seed))
	fail(t, err)
	if measured != want.Stream.Seed || !bytes.Equal(seed, rawSeed(want.Stream.Volume)) {
		t.Fatal("wrong replacement bytes")
	}
	fail(t, os.Mkdir(dir, 0700))
	saveNew(t, filepath.Join(dir, "seed.bin"), seed)
	q, err := cr.CreateBufferedSource(dir, want.Stream, 64<<10, 1<<20)
	fail(t, err)
	defer q.Close()
	fail(t, q.SetPaused(want.Stream, 1, true))
	next := v.do(t, rearmDirty, count)
	if next.ack != 0 || next.pending != 0 || next.detail != 0 {
		t.Fatal("new window inherited state")
	}
	restarted := time.Since(start)
	v.reject(t, encode(stopped.identity, rearmDirty, count), replyBytes)
	v.reject(t, encode(stopped.identity, ack, 1), replyBytes)
	v.reject(t, encode(v.key, rearmDirty, count), replyBytes)
	if _, err = SealedSeed(dir, want); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("premature replacement seal")
	}
	completePaused(t, true, dir, v, q, want, image)
	if _, err = SealedSeed(abandoned, want); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("abandoned journal became deliverable")
	}
	checked, err := SealedSeed(dir, want)
	fail(t, err)
	if !bytes.Equal(checked, seed) {
		t.Fatal("published a different seed")
	}
	t.Logf("full ring at %d, sampled %d writes, fresh strict epoch in %s, old prefix unsealed", stopped.ack, count, restarted)
}

// Loss can survive owner exit. The hint and permission to rearm cannot.
func TestRearmAfterOwnerExit(t *testing.T) {
	v := openRaw(t)
	v.do(t, arm, 0)
	for i := 0; i <= depth; i++ {
		fail(t, rawIO(v.h, rawBase, pattern(pageBytes, i), true))
	}
	r := v.do(t, readDirty, 0)
	peer := independentReader(t)
	fail(t, windows.CloseHandle(v.ctrl))
	v.ctrl = windows.InvalidHandle
	peer.require(t, lost)
	peer.reject(t, encode(peer.key, rearmDirty, le.Uint64(r.payload)), replyBytes)
	peer.reject(t, encode(peer.key, readDirty, 0), replyBytes+chunkBytes)
	peer.do(t, reset, 0)
	peer.require(t, off)
}

// Never infer which overlap won. Require two complete, identical reads
// after the writer stops. The old prefix stays unusable even if the bytes
// now happen to match one writer exactly.
func TestOverlapRearm(t *testing.T) {
	v := openRawMode(t, true)
	const size = 128 << 10
	read := func() []byte {
		op := &pendingIO{block: aligned(size)}
		op.begin(v.h, rawBase, false)
		fail(t, op.finish(v.h))
		return op.block
	}
	for i := 0; i < 32; i++ {
		v.do(t, arm, 0)
		a, b := &pendingIO{block: pattern(size, 2*i+1)}, &pendingIO{block: pattern(size, 2*i+2)}
		a.begin(v.h, rawBase, true)
		b.begin(v.h, rawBase, true)
		fail(t, errors.Join(a.finish(v.h), b.finish(v.h)))
		state := v.do(t, query, 0)
		if state.mode == active {
			for j := uint64(0); j < state.tail; j++ {
				v.receive(t)
			}
			v.do(t, seal, 0)
			v.do(t, reset, 0)
			continue
		}
		if state.mode != lost || state.loss != 3 || state.pending != 0 {
			t.Fatalf("unexpected conflict %s", state)
		}
		v.reject(t, encode(v.key, seal, 0), replyBytes)
		fail(t, windows.FlushFileBuffers(v.h))
		m := v.do(t, readDirty, 0)
		if le.Uint64(m.payload) != 2 {
			t.Fatal("lost overlap not counted")
		}
		for j := 0; j < mapBytes*8; j++ {
			if pageChanged(m.payload[8:], j) != (j >= rawBase/pageBytes && j < (rawBase+size)/pageBytes) {
				t.Fatal("wrong dirty range")
			}
		}
		image := read()
		if !bytes.Equal(image, read()) {
			t.Fatal("inconsistent locked re-read")
		}
		for j := 0; j < len(image); j += sector {
			part := image[j : j+sector]
			if !bytes.Equal(part, a.block[j:j+sector]) && !bytes.Equal(part, b.block[j:j+sector]) {
				t.Fatal("unexpected sector after conflicting writes")
			}
		}
		v.do(t, rearmDirty, 2)
		next := &pendingIO{block: pattern(pageBytes, 75)}
		next.begin(v.h, rawBase, true)
		fail(t, next.finish(v.h))
		fail(t, windows.FlushFileBuffers(v.h))
		first := v.do(t, peek, 0)
		if first.seq != 1 || first.offset != rawBase || !bytes.Equal(first.payload, next.block) {
			t.Fatal("stale first slot")
		}
		v.reject(t, encode(state.identity, ack, 1), replyBytes)
		v.receive(t)
		flush := v.receive(t)
		if flush.seq != 2 || flush.flags != firstFlag|lastFlag|flushFlag {
			t.Fatal("missing replacement flush")
		}
		v.do(t, seal, 0)
		copy(image, next.block)
		if !bytes.Equal(image, read()) {
			t.Fatal("replacement replay mismatch")
		}
		v.do(t, reset, 0)
		v.require(t, off)
		t.Logf("conflicting pair %d, verified %d locked bytes and replayed new write and flush", i+1, size)
		return
	}
	t.Fatal("no overlapping writes observed")
}

// Hold the volume lock for the entire experiment. Only this test writer
// can change the replicated page. Exercise both forced orders, then race
// the writer and reader. Never count the forced controls as race outcomes.
func TestRearmWriteRace(t *testing.T) {
	v := openRaw(t)
	checkPage := func(want []byte) {
		t.Helper()
		got := aligned(pageBytes)
		fail(t, rawIO(v.h, rawBase, got, false))
		if !bytes.Equal(got, want) {
			t.Fatal("locked page differs from independent writer")
		}
	}
	const trials = 32
	var before, after int
	for i := 0; i < trials+2; i++ {
		v.do(t, arm, 0)
		original := pattern(pageBytes, i*2)
		for j := 0; j <= depth; j++ {
			fail(t, rawIO(v.h, rawBase, original, true))
		}
		fail(t, windows.FlushFileBuffers(v.h))
		sample := v.do(t, readDirty, 0)
		count := le.Uint64(sample.payload)
		if sample.loss != 1 || count != depth+1 || sample.ack != 0 || sample.tail != depth {
			t.Fatalf("wrong starting gap %s", sample)
		}
		checkPage(original)
		_, refused := v.request(rearmDirty, count-1)
		if refused == nil {
			t.Fatal("accepted stale control")
		}
		changed := pattern(pageBytes, i*2+1)
		if bytes.Equal(changed, original) {
			t.Fatal("writer values must differ")
		}
		// The writer has no access to the reader's control key.
		h := v.h
		write := func() error { return rawIO(h, rawBase, changed, true) }
		var err error
		switch i {
		case 0:
			fail(t, write())
			_, err = v.request(rearmDirty, count)
		case 1:
			_, err = v.request(rearmDirty, count)
			fail(t, write())
		default:
			ready, goNow := make(chan struct{}), make(chan struct{})
			done := make(chan error, 1)
			go func() {
				close(ready)
				<-goNow
				done <- write()
			}()
			<-ready
			close(goNow)
			if i%2 == 0 {
				runtime.Gosched()
			}
			_, err = v.request(rearmDirty, count)
			fail(t, <-done)
		}
		if (i == 0 && err == nil) || (i == 1 && err != nil) {
			t.Fatal("forced order failed")
		}
		var expected uint64
		if err != nil {
			// The writer entered first. A new complete read is required.
			if !errors.Is(err, refused) {
				t.Fatalf("unexpected rearm error: %v", err)
			}
			fail(t, windows.FlushFileBuffers(h))
			next := v.do(t, readDirty, 0)
			if next.identity != sample.identity || le.Uint64(next.payload) != count+1 || !bytes.Equal(next.payload[8:], sample.payload[8:]) {
				t.Fatal("unaccounted write before restart")
			}
			checkPage(changed)
			v.do(t, rearmDirty, count+1)
			if i >= 2 {
				before++
			}
		} else {
			// The new window started first. Its first slot must be this write.
			record := v.do(t, peek, 0)
			if record.seq != 1 || record.tail != 1 || record.ack != 0 || record.offset != rawBase || !bytes.Equal(record.payload, changed) {
				t.Fatal("unaccounted write after restart")
			}
			v.reject(t, encode(sample.identity, ack, 1), replyBytes)
			v.receive(t)
			expected = 1
			if i >= 2 {
				after++
			}
		}
		fail(t, windows.FlushFileBuffers(h))
		v.do(t, seal, 0)
		flush := v.receive(t)
		if flush.flags != firstFlag|lastFlag|flushFlag || flush.seq != expected+1 || flush.tail != flush.seq {
			t.Fatal("wrong flush boundary after restart")
		}
		checkPage(changed)
		v.do(t, reset, 0)
		v.require(t, off)
	}
	if before+after != trials {
		t.Fatal("missing race outcome")
	}
	t.Logf("verified both forced orders, races=%d writeFirst=%d rearmFirst=%d", trials, before, after)
}
