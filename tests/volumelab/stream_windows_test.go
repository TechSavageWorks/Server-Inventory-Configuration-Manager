//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	cr "serverinventory/internal/continuousrepl"
)

// Exercise the live (unsealed) reader at a fixed rate independent of
// admission. Only this goroutine uses the raw handle while it is running.
func pacedWrites(ctx context.Context, h windows.Handle, count int) error {
	ticker := time.NewTicker(125 * time.Millisecond)
	defer ticker.Stop()
	for i := 0; i < count; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := writeBlock(h, i); err != nil {
				return err
			}
		}
	}
	return nil
}

func pausedPrefix(t *testing.T, dir string, want cr.Position) {
	t.Helper()
	q, err := cr.OpenBufferedSource(dir, want.Stream)
	fail(t, err)
	defer q.Close()
	head, err := q.InputHead()
	fail(t, err)
	progress, err := q.Progress()
	fail(t, err)
	if head != want || !progress.Paused || progress.PauseGeneration != 1 || progress.Applied != 0 {
		t.Fatal("paused journal did not preserve its exact input boundary")
	}
	_, err = q.Drain(context.Background(), func(context.Context, cr.Record) ([]byte, error) {
		t.Fatal("paused input escaped to delivery")
		return nil, nil
	})
	if !errors.Is(err, cr.ErrPaused) {
		t.Fatalf("expected paused delivery: %v", err)
	}
	fail(t, q.Close())
}

// Inspect the sender's completed copy after a guest restart, with no
// peer, driver request or network connection. The original capture was
// paused at generation one and is a different directory.
func TestDeliveredNTFS(t *testing.T) {
	id := trial(t, "SIMM909-SRC")
	base := filepath.Join("C:\\SIMM909Driver", "simm909-"+id)
	seal := inputFiles(t, base+"-ntfs")("image.seal", 4096)
	s, err := DecodeNTFSSeal(id, seal)
	fail(t, err)
	read := inputFiles(t, base+"-source")
	tmp := copyNTFSQueue(t, read("capture.head", 32), read("capture.crq", 4096+NTFSHistory), read("source.crq", 4096+64<<10))
	q, err := cr.OpenBufferedSource(tmp, s.Tip.Stream)
	fail(t, err)
	defer q.Close()
	tip, err := q.InputHead()
	fail(t, err)
	p, err := q.Progress()
	fail(t, err)
	if tip != s.Tip || p.Phase != cr.Streaming || !p.Paused || p.PauseGeneration != 3 ||
		p.CapturedCursor != tip.Cursor || p.AppliedCursor != tip.Cursor || p.StoredBytes != 0 || p.Pending || p.DeferredThrough != 0 {
		t.Fatalf("wrong reopened delivery boundary at %d: %+v", s.Tip.Cursor, p)
	}
	n, err := q.Drain(context.Background(), func(context.Context, cr.Record) ([]byte, error) {
		t.Fatal("restarted sender attempted delivery")
		return nil, nil
	})
	if n != 0 || !errors.Is(err, cr.ErrPaused) {
		t.Fatalf("expected paused sender, got %d and %v", n, err)
	}
	fail(t, q.Close())
	t.Logf("%s sender paused at %d, no backlog, chain=%x", s.Mode, tip.Cursor, tip.Digest)
}

func TestCaptureWhileWriting(t *testing.T) {
	capturePaced(t, false)
}

func TestCaptureBatchWhileWriting(t *testing.T) {
	capturePaced(t, true)
}

func capturePaced(t *testing.T, grouped bool) {
	const writes = 240
	const count = writes + writes/4
	epoch := trial(t, "SIMM909-SRC")
	want, image, err := windowReference(epoch, writes)
	fail(t, err)
	id := want.Stream
	v := openRaw(t)
	lockedSeed(t, v, id)
	dir := t.TempDir()
	q, err := cr.CreateBufferedSource(dir, id, 64<<10, 2<<20)
	fail(t, err)
	defer q.Close()
	fail(t, q.SetPaused(id, 1, true))
	v.do(t, arm, 0)
	tip := id.Boundary()
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	done := make(chan struct{})
	var writerErr error
	go func() {
		defer close(done)
		writerErr = pacedWrites(ctx, v.h, writes)
	}()
	// Join even on t.Fatal, before releasing the exclusive lock or handles.
	defer func() { cancel(); <-done }()
	var high, during, largest, calls uint64
	for tip.Cursor < count {
		fail(t, ctx.Err())
		r := v.do(t, peek, 0)
		if r.seq == 0 {
			select {
			case <-done:
				fail(t, writerErr)
				// A write may have completed after the empty peek.
				if x := v.require(t, active); x.tail != count || x.ack != tip.Cursor {
					t.Fatalf("writer exited with missing data %s", x)
				}
			case <-time.After(5 * time.Millisecond):
			}
			continue
		}
		if n := r.tail - r.ack; n > high {
			high = n
		}
		before := tip.Cursor
		if grouped {
			tip = captureGroup(t, v, q, tip, r, count, active)
		} else {
			tip = captureRecord(t, v, q, tip, r, count, active)
		}
		size := tip.Cursor - before
		calls++
		if size > largest {
			largest = size
		}
		select {
		case <-done:
		default:
			during += size
		}
	}
	<-done
	fail(t, writerErr)
	elapsed := time.Since(start)
	end := v.require(t, active)
	if tip != want || during == 0 || end.tail != count || end.ack != count {
		t.Fatalf("lost a frame or missed the concurrent writer %s", end)
	}
	v.do(t, seal, 0)
	got := aligned(WindowSize)
	fail(t, rawIO(v.h, rawBase, got, false))
	if !bytes.Equal(got, image[:WindowSize]) {
		t.Fatal("direct readback differs from independent writer")
	}
	fail(t, q.Close())
	pausedPrefix(t, dir, want)
	v.do(t, reset, 0)
	t.Logf("grouped=%t commits=%d largest group=%d", grouped, calls, largest)
	t.Logf("%d writes and %d flushes, %d durable receipts during writing, largest observed backlog %d/%d, %s, chain=%x, SHA256=%x",
		writes, count-writes, during, high, depth, elapsed, tip.Digest, sha256.Sum256(got))
}

// Refuse intake with a nondestructive head, then let the independent writer
// completely exhaust the volatile queue. A valid prefix must not be sent.
func TestCapturePressure(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	want, _, err := Reference(epoch)
	fail(t, err)
	id := want.Stream
	v := openRaw(t)
	dir := t.TempDir()
	saveNew(t, filepath.Join(dir, "seed.bin"), lockedSeed(t, v, id))
	// The input can hold the second change alone but not both changes.
	q, err := cr.CreateBufferedSource(dir, id, 64<<10, 4096+4+36)
	fail(t, err)
	defer q.Close()
	fail(t, q.SetPaused(id, 1, true))
	v.do(t, arm, 0)
	fail(t, writeBlock(v.h, 0))
	fail(t, writeBlock(v.h, 1))
	tip := captureRecord(t, v, q, id.Boundary(), v.do(t, peek, 0), Records, active)
	head := v.do(t, peek, 0)
	patch, err := windowPatch(head, 2, Records, active)
	fail(t, err)
	_, err = q.Capture(tip, len(patch), func() ([]byte, error) {
		t.Fatal("input full but producer was called")
		return nil, nil
	})
	if !errors.Is(err, cr.ErrInputFull) {
		t.Fatalf("expected full input: %v", err)
	}
	again, err := windowPatch(v.do(t, peek, 0), 2, Records, active)
	fail(t, err)
	if !bytes.Equal(again, patch) {
		t.Fatal("full journal consumed or changed an uncommitted record")
	}
	var last []byte
	for i := 0; i < depth; i++ {
		last = pattern(4096, i+1)
		fail(t, rawIO(v.h, rawBase, last, true))
	}
	fail(t, windows.FlushFileBuffers(v.h))
	bad := v.require(t, lost)
	if bad.loss != 1 || bad.ack != 1 || bad.tail != 1+depth {
		t.Fatalf("unexpected queue loss %s", bad)
	}
	v.reject(t, encode(v.key, ack, 2), replyBytes)
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	got := aligned(len(last))
	fail(t, rawIO(v.h, rawBase, got, false))
	if !bytes.Equal(got, last) {
		t.Fatal("reader pressure damaged the local write")
	}
	fail(t, q.Close())
	pausedPrefix(t, dir, tip)
	if _, err = SealedSeed(dir, want); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing seal accepted: %v", err)
	}
	saveNew(t, filepath.Join(dir, "sealed.bin"), tip.Digest[:])
	if _, err = SealedSeed(dir, want); !errors.Is(err, cr.ErrReconcile) {
		t.Fatalf("prefix digest accepted as final seal: %v", err)
	}
	v.do(t, reset, 0)
	t.Logf("input full at record 2, local writes preserved, lost window %d/%d, unsealed and prefix-only input refused", bad.ack, bad.tail)
}
