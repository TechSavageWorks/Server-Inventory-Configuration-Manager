package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// Compare every persisted byte, including slack, before delivery and after
// retry. Capture two changes behind an already queued and an input-only one.
// The second new header straddles the end of the 128-byte input ring.
func TestCaptureBatchCompatibility(t *testing.T) {
	run := func(group bool) [][]byte {
		dir := t.TempDir()
		id, _ := selectorIDs(t)
		q := newBuffered(t, dir, id, 82, 128)
		dst, err := CreateTarget(dir, id, 164)
		requireOK(t, err)
		keep(t, dst)
		seed, err := dst.InstallSeed(id, bytes.NewBufferString("0000"))
		requireOK(t, err)
		requireOK(t, q.ConfirmSeed(seed))
		tip := produce(t, q, id.Boundary(), []byte{0, 0, 0, 0, '1'})
		requireOK(t, q.CatchUp())
		tip = produce(t, q, tip, []byte{0, 0, 0, 1, '2'})
		requireOK(t, q.SetPaused(id, 1, true))
		requireOK(t, dst.SetPaused(id, 1, true))
		data, head := &faultFile{journalFile: q.input.file}, &faultFile{journalFile: q.fence.file}
		q.input.file, q.fence.file = data, head
		if group {
			sizes := []int{5, 5}
			buf := make([]byte, 5)
			tip, err = q.CaptureBatch(tip, sizes, func(i int) ([]byte, error) {
				sizes[1] = 1 // cannot change the admitted length
				buf[3], buf[4] = byte(i+2), byte('3'+i)
				return buf, nil
			})
			requireOK(t, err)
			buf[4] = '!'
			if data.syncs != 2 || head.syncs != 2 || data.writes != 3 {
				t.Fatal("expected two split data writes, one header and four total syncs")
			}
		} else {
			tip = produce(t, q, tip, []byte{0, 0, 0, 2, '3'})
			tip = produce(t, q, tip, []byte{0, 0, 0, 3, '4'})
			if data.syncs+head.syncs != 10 {
				t.Fatal("unexpected single-record flush count")
			}
		}
		var files [][]byte
		save := func() {
			requireOK(t, q.Close())
			requireOK(t, dst.Close())
			for _, name := range []string{"capture.head", "capture.crq", "source.crq", "target.crq"} {
				b, err := os.ReadFile(filepath.Join(dir, name))
				requireOK(t, err)
				files = append(files, b)
			}
		}
		save()
		q = resumeBuffered(t, dir, id)
		dst, err = OpenTarget(dir, id)
		requireOK(t, err)
		keep(t, dst)
		got, err := q.InputHead()
		requireOK(t, err)
		if got != tip || tip.Cursor != 94 || progress(t, q.journal).DeferredThrough != 94 {
			t.Fatal("incorrect deferred input")
		}
		_, err = q.Next()
		requireError(t, err, ErrPaused)
		requireOK(t, dst.SetPaused(id, 2, false))
		requireOK(t, q.SetPaused(id, 2, false))
		first := true
		send := func(_ context.Context, r Record) ([]byte, error) {
			receipt := apply(t, dst, r)
			if first {
				first = false
				return nil, io.ErrUnexpectedEOF
			}
			return receipt.MarshalBinary()
		}
		n, err := q.Drain(context.Background(), send)
		requireError(t, err, io.ErrUnexpectedEOF)
		if n != 0 {
			t.Fatal("lost reply acknowledged")
		}
		n, err = q.Drain(context.Background(), send)
		requireOK(t, err)
		if n != 4 || progress(t, q.journal).AppliedCursor != 94 || q.input.state.Used != 0 {
			t.Fatal("incorrect replay count")
		}
		save()
		checkImage(t, dir, []byte("0000"), []byte("1234"), 4)
		return files
	}
	single, grouped := run(false), run(true)
	for i := range single {
		if !bytes.Equal(single[i], grouped[i]) {
			t.Fatalf("group changed persisted bytes at index %d", i)
		}
	}
}

func TestCaptureBatchAdmission(t *testing.T) {
	dir := t.TempDir()
	q := newBuffered(t, dir, testID, 41, 82)
	p := testID.Boundary()
	f := &faultFile{journalFile: q.fence.file}
	q.fence.file = f
	noRead := func(int) ([]byte, error) { t.Fatal("producer called before admission"); return nil, nil }
	for _, sizes := range [][]int{nil, {0}, {-1}, {maxPayload + 1}, {5, 6}, {5, 5, 1}, make([]int, MaxCaptureBatch+1)} {
		_, err := q.CaptureBatch(p, sizes, noRead)
		requireError(t, err, ErrPayload)
	}
	_, err := q.CaptureBatch(p, []int{1}, nil)
	requireError(t, err, ErrPayload)
	wrong := p
	wrong.Stream.Epoch = otherEpoch
	_, err = q.CaptureBatch(wrong, []int{1}, noRead)
	requireError(t, err, ErrEpoch)
	wrong = p
	wrong.Digest[0]++
	_, err = q.CaptureBatch(wrong, []int{1}, noRead)
	requireError(t, err, ErrSequence)
	if f.writes != 0 {
		t.Fatal("rejected input changed the fence")
	}
	// The delivery queue need fit just one record. Capture during seeding.
	tip, err := q.CaptureBatch(p, []int{5, 5}, func(i int) ([]byte, error) { return bytes.Repeat([]byte{byte(i)}, 5), nil })
	requireOK(t, err)
	_, err = q.CaptureBatch(tip, []int{1}, noRead)
	requireError(t, err, ErrInputFull)
	_, err = q.CaptureBatch(p, []int{1}, noRead)
	requireError(t, err, ErrSequence)
	if f.writes != 2 {
		t.Fatal("refusal mutated the committed fence")
	}
	requireOK(t, q.Close())
	q = resumeBuffered(t, dir, testID)
	got, err := q.InputHead()
	requireOK(t, err)
	if got != tip || got.Cursor != 2 {
		t.Fatal("full ring lost committed input")
	}
	requireError(t, q.CatchUp(), ErrFull)
	large := newBuffered(t, t.TempDir(), testID, maxPayload+frameHeader, 2*maxPayload)
	_, err = large.CaptureBatch(p, []int{maxPayload, 1}, noRead)
	requireError(t, err, ErrPayload)
	id := testID
	id.Seed.Cursor = math.MaxUint64 - 1
	last := newBuffered(t, t.TempDir(), id, 82, 82)
	_, err = last.CaptureBatch(id.Boundary(), []int{1, 1}, noRead)
	requireError(t, err, ErrSequence)
}

func TestCaptureBatchMaxRecords(t *testing.T) {
	const size = frameHeader + 1
	q := newBuffered(t, t.TempDir(), testID, size, MaxCaptureBatch*size+size)
	sizes := make([]int, MaxCaptureBatch+1)
	for i := range sizes {
		sizes[i] = 1
	}
	read := func(i int) ([]byte, error) { return []byte{byte(i)}, nil }
	_, err := q.CaptureBatch(testID.Boundary(), sizes, read)
	requireError(t, err, ErrPayload)
	tip, err := q.CaptureBatch(testID.Boundary(), sizes[:MaxCaptureBatch], read)
	requireOK(t, err)
	if tip.Cursor != MaxCaptureBatch || q.input.state.Used != MaxCaptureBatch*size {
		t.Fatal("incomplete maximum group")
	}
}

func TestCaptureBatchFenceRefusal(t *testing.T) {
	for _, syncFail := range []bool{false, true} {
		dir := t.TempDir()
		q := newBuffered(t, dir, testID, 41, 128)
		head := produce(t, q, testID.Boundary(), []byte{1})
		f := &faultFile{journalFile: q.fence.file, err: syscall.ENOSPC}
		if syncFail {
			f.failSync = 1
		} else {
			f.failWrite = 1
		}
		q.fence.file = f
		_, err := q.CaptureBatch(head, []int{1, 1}, func(int) ([]byte, error) {
			t.Fatal("read before durable invalidation")
			return nil, nil
		})
		requireError(t, err, syscall.ENOSPC)
		_, err = q.InputHead()
		requireError(t, err, syscall.ENOSPC)
		requireOK(t, q.Close())
		q, err = OpenBufferedSource(dir, testID)
		if syncFail {
			// The injected Sync error left the zero marker on this file.
			requireError(t, err, ErrReconcile)
			continue
		}
		requireOK(t, err)
		keep(t, q)
		got, err := q.InputHead()
		requireOK(t, err)
		if got != head {
			t.Fatal("failed admission changed prior input")
		}
	}
}

func TestCaptureBatchDuringSend(t *testing.T) {
	dir := t.TempDir()
	q := newBuffered(t, dir, testID, 41, 128)
	dst, err := CreateTarget(dir, testID, 3*41)
	requireOK(t, err)
	keep(t, dst)
	requireOK(t, q.ConfirmSeed(installEmpty(t, dst)))
	head := produce(t, q, testID.Boundary(), []byte{1})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	receipt := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		n, err := q.Drain(ctx, func(ctx context.Context, r Record) ([]byte, error) {
			a, err := dst.Apply(r)
			if err != nil {
				return nil, err
			}
			close(receipt)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return a.MarshalBinary()
			}
		})
		if n != 0 {
			err = errors.New("paused sender accepted the receipt")
		}
		done <- err
	}()
	select {
	case <-receipt:
	case err = <-done:
		t.Fatalf("missing send: %v", err)
	}
	requireOK(t, q.SetPaused(testID, 1, true))
	head, err = q.CaptureBatch(head, []int{1, 1}, func(i int) ([]byte, error) {
		return []byte{byte(i + 2)}, nil
	})
	requireOK(t, err)
	close(release)
	requireError(t, <-done, ErrPaused)
	requireOK(t, q.Close())
	q = resumeBuffered(t, dir, testID)
	p := progress(t, q.journal)
	if !p.Paused || p.Applied != 0 || p.PauseGeneration != 1 || p.DeferredThrough != 3 {
		t.Fatal("lost Pause, outstanding receipt or input group")
	}
	requireOK(t, q.SetPaused(testID, 2, false))
	n, err := q.Drain(ctx, func(_ context.Context, r Record) ([]byte, error) {
		return apply(t, dst, r).MarshalBinary()
	})
	requireOK(t, err)
	if n != 3 || dst.state.Tail != head.Digest || dst.state.Applied != 3 {
		t.Fatal("replay after Resume lost delivery order")
	}
}

func TestCaptureBatchFailures(t *testing.T) {
	for _, phase := range []string{"read", "short", "panic", "data", "data-sync", "header", "header-sync", "rearm", "rearm-sync"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			q := newBuffered(t, dir, testID, 41, 128)
			p := produce(t, q, testID.Boundary(), []byte{1})
			f := &faultFile{journalFile: q.input.file, err: syscall.ENOSPC}
			h := &faultFile{journalFile: q.fence.file, err: syscall.ENOSPC}
			q.input.file, q.fence.file = f, h
			switch phase {
			case "data":
				f.failWrite, f.partial = 1, 40
			case "data-sync":
				f.failSync = 1
			case "header":
				f.failWrite, f.partial = 2, 17
			case "header-sync":
				f.failSync = 2
			case "rearm":
				h.failWrite, h.partial = 2, 16
			case "rearm-sync":
				h.failSync = 2
			}
			func() {
				if phase == "panic" {
					defer func() {
						if recover() != "stopped writer" {
							t.Fatal("missing producer panic")
						}
					}()
				}
				_, err := q.CaptureBatch(p, []int{1, 1}, func(i int) ([]byte, error) {
					if i == 1 {
						switch phase {
						case "panic":
							panic("stopped writer")
						case "short":
							return nil, nil
						case "read":
							return nil, io.ErrUnexpectedEOF
						}
					}
					return []byte{byte(2 + i)}, nil
				})
				requireError(t, err, ErrReconcile)
			}()
			_, err := q.InputHead()
			requireError(t, err, ErrReconcile)
			requireOK(t, q.Close())
			q, err = OpenBufferedSource(dir, testID)
			if err == nil {
				// A failed final Sync may leave the complete head readable.
				keep(t, q)
				got, err := q.InputHead()
				requireOK(t, err)
				if phase != "rearm-sync" || got.Cursor != 3 {
					t.Fatal("partial group became readable")
				}
			} else if !errors.Is(err, ErrReconcile) && !errors.Is(err, ErrCheckpoint) {
				t.Fatalf("unexpected recovery error: %v", err)
			}
		})
	}
}

func TestCaptureBatchProcessExit(t *testing.T) {
	const key = "SIMM_TEST_BATCH_EXIT"
	if phase := os.Getenv(key); phase != "" {
		q := resumeBuffered(t, ".", testID)
		switch phase {
		case "invalidate":
			q.fence.file = &crashAfterSync{q.fence.file, 1}
		case "data":
			q.input.file = &crashAfterSync{q.input.file, 1}
		case "header":
			q.input.file = &crashAfterSync{q.input.file, 2}
		case "publish":
			q.fence.file = &crashAfterSync{q.fence.file, 2}
		}
		_, err := q.CaptureBatch(testID.Boundary(), []int{1, 1, 1}, func(i int) ([]byte, error) {
			if phase == "read" && i == 1 {
				os.Exit(42)
			}
			return []byte{byte(i)}, nil
		})
		t.Fatalf("missed exit: %v", err)
	}
	for _, phase := range []string{"invalidate", "read", "data", "header", "publish"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			q := newBuffered(t, dir, testID, 41, 128)
			requireOK(t, q.Close())
			exe, err := os.Executable()
			requireOK(t, err)
			cmd := exec.Command(exe, "-test.run=^TestCaptureBatchProcessExit$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), key+"="+phase)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child %v: %s", err, out)
			}
			q, err = OpenBufferedSource(dir, testID)
			if phase != "publish" {
				requireError(t, err, ErrReconcile)
				return
			}
			requireOK(t, err)
			keep(t, q)
			p := testID.Boundary()
			for i := 0; i < 3; i++ {
				p, err = p.Advance([]byte{byte(i)})
				requireOK(t, err)
			}
			got, err := q.InputHead()
			requireOK(t, err)
			if got != p || progress(t, q.journal).DeferredThrough != p.Cursor {
				t.Fatal("committed group did not survive restart")
			}
		})
	}
}
