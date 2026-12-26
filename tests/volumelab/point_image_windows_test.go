//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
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

// Keep the diagnostic bit inside the synthetic trailer, beyond the
// partition. It changes the record chain. Legacy NTFS and RAW consumers
// must never mistake a contested flush for a completed boundary.
func (in *ntfsInput) patch(r reply, seq, base, tail uint64, mode uint32) ([]byte, error) {
	if r.flags&uncertainFlag == 0 {
		return ntfsPatch(r, seq, base, tail, mode)
	}
	if (in.Mode != "points" && in.Mode != "ledger" && in.Mode != "delete" && in.Mode != "crash" && in.Mode != "hold" && !in.pointSeed().joint()) || r.flags != flushFlag|firstFlag|lastFlag|uncertainFlag {
		return nil, cr.ErrReconcile
	}
	r.flags &^= uncertainFlag
	p, err := ntfsPatch(r, seq, base, tail, mode)
	if err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint64(p[4:], seq|untrustedFlush)
	return p, nil
}

func (in *ntfsInput) pointSeed() PointSeed {
	return PointSeed{Stream: in.Tip.Stream, Before: in.Before, extentMap: extentMap{Offset: in.Offset, Continuation: in.continuation}}
}

func writePoint(t *testing.T, dir, name string, value any) []byte {
	t.Helper()
	return writePointLimit(t, dir, name, value, 4096)
}

func writePointLimit(t *testing.T, dir, name string, value any, limit int64) []byte {
	t.Helper()
	b, err := pointBlob(value)
	fail(t, err)
	tmp := name + ".pending"
	saveNew(t, filepath.Join(dir, tmp), b)
	if !bytes.Equal(b, inputFiles(t, dir)(tmp, limit)) {
		t.Fatal("changed point before publication")
	}
	fail(t, windows.MoveFileEx(windows.StringToUTF16Ptr(filepath.Join(dir, tmp)),
		windows.StringToUTF16Ptr(filepath.Join(dir, name)), windows.MOVEFILE_WRITE_THROUGH))
	return inputFiles(t, dir)(name, limit)
}

// NTFS can submit metadata writes while taking the lock, even after
// the application flushed and closed its file. Flush the locked volume
// itself. Windows requires write access for FlushFileBuffers. Drop that
// access before any extended reads and never issue a direct write.
func lockForPoint(t *testing.T, v *volume) {
	t.Helper()
	h := openScratch(t, false, true, v.second)
	defer windows.CloseHandle(h)
	fail(t, windows.CloseHandle(v.h))
	v.h = windows.InvalidHandle
	pre := v.do(t, query, 0)
	lockNTFS(t, h)
	locked := v.require(t, active)
	fail(t, windows.FlushFileBuffers(h))
	flushed := v.require(t, active)
	t.Logf("volume tails before lock %d, locked %d, flushed %d", pre.tail, locked.tail, flushed.tail)
	if flushed.tail <= locked.tail {
		t.Fatal("no new flush observed under lock")
	}
	p := windows.CurrentProcess()
	fail(t, windows.DuplicateHandle(p, h, p, &v.h, windows.GENERIC_READ, false, 0))
}

// Drain a still-active window after the workload is stopped and the
// volume locked. Any change invalidates this attempt, even after marking.
func (in *ntfsInput) pointEnd(t *testing.T, v *volume) reply {
	t.Helper()
	state := v.require(t, active)
	if state.ack != in.Tip.Cursor || state.tail == 0 || state.tail > maxMixedRecords || state.loss != 0 {
		t.Fatalf("invalid point before drain %s", state)
	}
	for in.Tip.Cursor < state.tail {
		r := v.do(t, peek, 0)
		if r.tail != state.tail || r.seq != in.Tip.Cursor+1 {
			t.Fatalf("point moved %s", r)
		}
		fail(t, in.admit(t, v, r, active))
	}
	last := in.trace[len(in.trace)-1]
	if last.seq != state.tail || last.flags != flushFlag|firstFlag|lastFlag {
		v.reject(t, encode(v.key, markPoint, state.tail), replyBytes)
		t.Fatalf("tail is not a clean flush %s", last)
	}
	v.reject(t, encode(v.key, markPoint, state.tail-1), replyBytes)
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	point := v.do(t, markPoint, state.tail)
	sealedState := v.do(t, seal, 0)
	if point.ack != state.tail || point.tail != point.ack || point.mode != active || point.pending != 0 ||
		sealedState.mode != sealed || sealedState.tail != state.tail || sealedState.ack != state.tail ||
		sealedState.detail != point.detail || sealedState.pending != 0 || uint64(len(in.trace)) != state.tail {
		t.Fatalf("inconsistent seal %s %s", point, sealedState)
	}
	return sealedState
}

// No timing assumption about a flush racing a write. Verify only the
// completed image at a later, unambiguous point. Count file states seen
// at uncontested flushes separately from the independent final check.
func checkPointTrace(t *testing.T, in *ntfsInput, image []byte, end reply, states [][]byte) PointSeal {
	t.Helper()
	tip := in.Tip.Stream.Boundary()
	seed := in.pointSeed()
	view, err := seed.view(seed.size())
	fail(t, err)
	var flushes, uncertain uint32
	seen := make(map[int]bool)
	for i, r := range in.trace {
		if r.seq != uint64(i+1) {
			t.Fatal("missing record")
		}
		patch, err := in.patch(r, r.seq, r.ack, r.tail, active)
		fail(t, err)
		tip, err = tip.Advance(patch)
		fail(t, err)
		if r.flags&flushFlag != 0 {
			flushes++
			if r.flags&uncertainFlag != 0 {
				uncertain++
				if _, err = ntfsPatch(r, r.seq, r.ack, r.tail, active); !errors.Is(err, cr.ErrReconcile) {
					t.Fatal("ordinary reader accepted uncertain flush")
				}
				continue
			}
			file := view.image(image)
			for n, want := range states {
				if bytes.Equal(file, want) {
					seen[n] = true
					break
				}
			}
		} else {
			copy(image[r.offset:], r.payload)
		}
	}
	if uncertain != end.detail || uncertain >= flushes || tip != in.Tip || tip.Cursor != end.tail {
		t.Fatalf("wrong trace %d uncertain of %d, end %s", uncertain, flushes, end)
	}
	file := view.image(image)
	if len(states) > 0 && !bytes.Equal(file, states[len(states)-1]) {
		t.Fatal("last writer state missing")
	}
	t.Logf("verified %d writes/fragments, %d flushes including %d uncertain, %d/%d distinct writer states at uncontested flushes", len(in.trace)-int(flushes), flushes, uncertain, len(seen), len(states))
	return PointSeal{Seed: in.pointSeed(), Tip: tip, File: sha256.Sum256(file), Uncertain: uncertain, Flushes: flushes}
}

func mixedPoint(t *testing.T, epoch string, v *volume, b ntfsBaseline, in *ntfsInput, read func(<-chan struct{})) PointSeal {
	t.Helper()
	want, _ := witness(b.data[b.at:b.at+fileSize], "mixed")
	start := time.Now()
	runWriter(t, "mixed", read)
	t.Logf("independent mixed workload completed in %s", time.Since(start))
	if fileOffset(t, v.h, b.path) != b.at {
		t.Fatal("fixture moved")
	}
	lockForPoint(t, v)
	end := in.pointEnd(t, v)
	result := checkPointTrace(t, in, b.data, end, want)
	result.After = scanNTFS(t, v.h, b.data, true)
	v.do(t, reset, 0)
	unlockNTFS(t, v.h)
	got, err := os.ReadFile(b.path)
	fail(t, err)
	if !bytes.Equal(got, want[len(want)-1]) || sha256.Sum256(got) != result.File || in.Tip.Stream.Epoch != epoch {
		t.Fatal("reopened writer file mismatch")
	}
	t.Logf("point matched independent local writer, complete volume SHA256=%x", result.After)
	return result
}
func TestNTFSPointImage(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	if os.Getenv("SIMM_NTFS_MODE") != "mixed" {
		t.Skip("requires mixed workload")
	}
	v, b := prepareNTFSMode(t, epoch, armPoints)
	in := beginNTFS(t, epoch, "points", b.at, b.data, b.digest)
	finishMixedPoint(t, epoch, v, b, in)
}

func finishMixedPoint(t *testing.T, epoch string, v *volume, b ntfsBaseline, in *ntfsInput) {
	t.Helper()
	result := mixedPoint(t, epoch, v, b, in, func(done <-chan struct{}) { in.live(t, v, done) })
	fail(t, in.q.Close())
	read := inputFiles(t, in.dir)
	// Check the committed, closed input independently before any ordinary
	// reopen can recover deferred state in the sender.
	records, err := decodeInput(in.Tip, read("capture.head", 32), read("capture.crq", 4096+NTFSHistory), NTFSHistory)
	fail(t, err)
	if len(records) != len(in.trace) {
		t.Fatal("partial closed input")
	}
	for i, r := range in.trace {
		p, err := in.patch(r, r.seq, r.ack, r.tail, active)
		fail(t, err)
		if !bytes.Equal(p, records[i].Payload) {
			t.Fatal("stored change mismatch")
		}
	}
	pausedPrefix(t, in.dir, in.Tip)
	marker := writePoint(t, in.dir, "point.seal", result)
	p, err := DecodePointSeal(epoch, marker)
	fail(t, err)
	if p != result {
		t.Fatal("point changed on disk")
	}
	if _, err = DecodeNTFSSeal(epoch, marker); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("legacy reader accepted point")
	}
	t.Logf("paused at %d, uncertain=%d, commits=%d, peak=%d, chain=%x", in.Tip.Cursor, result.Uncertain, in.commits, in.peak, in.Tip.Digest)
}
