package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Use a writer's absolute cursors, including a nonzero seed. The synthetic
// first byte of the image tracks the number of changes since the seed.
func retainedChanges(t *testing.T, after Position, n int) (Position, []int, func(context.Context, uint64) ([]byte, error)) {
	t.Helper()
	read := func(_ context.Context, cursor uint64) ([]byte, error) {
		return []byte{0, 0, 0, 0, byte(cursor - after.Stream.Seed.Cursor)}, nil
	}
	sizes := make([]int, n)
	tip := after
	for i := range sizes {
		p, err := read(context.Background(), tip.Cursor+1)
		requireOK(t, err)
		sizes[i] = len(p)
		tip, err = tip.Advance(p)
		requireOK(t, err)
	}
	return tip, sizes, read
}

func TestRetainedAdmission(t *testing.T) {
	const frame = frameHeader + 5
	ctx := context.Background()
	id, _ := selectorIDs(t)
	q := newBuffered(t, t.TempDir(), id, frame, 2*frame)
	fence := &faultFile{journalFile: q.fence.file}
	q.fence.file = fence
	start := id.Boundary()
	end, sizes, read := retainedChanges(t, start, 2)
	never := func(context.Context, uint64) ([]byte, error) { t.Fatal("read before admission"); return nil, nil }
	for _, invalid := range [][]int{nil, {-1}, {0}, {5, 6}, {5, 5, 5}, make([]int, MaxCaptureBatch+1)} {
		_, err := q.CaptureRetained(ctx, start, end, invalid, never)
		requireError(t, err, ErrPayload)
	}
	_, err := q.CaptureRetained(ctx, start, end, sizes, nil)
	requireError(t, err, ErrPayload)
	wrong := end
	wrong.Stream.Epoch = otherEpoch
	_, err = q.CaptureRetained(ctx, start, wrong, sizes, never)
	requireError(t, err, ErrEpoch)
	wrong = end
	wrong.Digest = [32]byte{}
	_, err = q.CaptureRetained(ctx, start, wrong, sizes, never)
	requireError(t, err, ErrSequence)
	_, err = q.CaptureRetained(ctx, start, end, sizes[:1], never)
	requireError(t, err, ErrSequence)
	expired, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	_, err = q.CaptureRetained(expired, start, end, sizes, never)
	requireError(t, err, context.DeadlineExceeded)
	q.mu.Lock()
	_, err = q.CaptureRetained(ctx, start, end, sizes, never)
	q.mu.Unlock()
	requireError(t, err, ErrIntakeBusy)
	if fence.writes != 0 {
		t.Fatal("failed admission touched the fence")
	}

	// A reader can reuse its buffer and change the caller's size slice.
	buf := make([]byte, 5)
	got, err := q.CaptureRetained(ctx, start, end, sizes, func(ctx context.Context, cursor uint64) ([]byte, error) {
		sizes[1] = 1
		p, err := read(ctx, cursor)
		copy(buf, p)
		return buf, err
	})
	requireOK(t, err)
	buf[4]++
	if got != end || fence.writes != 2 {
		t.Fatal("wrong retained boundary or fence count")
	}
	next, sizes, _ := retainedChanges(t, end, 1)
	_, err = q.CaptureRetained(ctx, end, next, sizes, never)
	requireError(t, err, ErrInputFull)
	_, err = q.CaptureRetained(ctx, start, end, []int{5, 5}, never)
	requireError(t, err, ErrSequence)
	checkGroupBacklog(t, q, end, 2, 0, 0)

	id.Seed.Cursor = math.MaxUint64 - 1
	last := newBuffered(t, t.TempDir(), id, 2*frame, 2*frame)
	start = id.Boundary()
	_, err = last.CaptureRetained(ctx, start, start, []int{5, 5}, never)
	requireError(t, err, ErrSequence)
	end, sizes, read = retainedChanges(t, start, 1)
	got, err = last.CaptureRetained(ctx, start, end, sizes, read)
	requireOK(t, err)
	if got != end || got.Cursor != math.MaxUint64 {
		t.Fatal("lost last representable record")
	}
}

// A partial read has no side effects. Reopen on the original boundary,
// then replay the independent log. The original CaptureBatch path still
// invalidates its fence before allowing any writer callback.
func TestRetainedRetry(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want error
	}{
		{"short", ErrPayload}, {"fork", ErrSequence}, {"error", io.ErrUnexpectedEOF},
		{"cancel", context.Canceled}, {"busy", ErrIntakeBusy}, {"close", os.ErrClosed},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir, id, q, dst := groupPair(t, 128, 8192)
			start := id.Boundary()
			end, sizes, read := retainedChanges(t, start, MaxCaptureBatch)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fence := &faultFile{journalFile: q.fence.file}
			q.fence.file = fence
			got, err := q.CaptureRetained(ctx, start, end, sizes, func(ctx context.Context, cursor uint64) ([]byte, error) {
				p, err := read(ctx, cursor)
				if cursor == end.Cursor {
					switch tc.mode {
					case "short":
						return p[:4], nil
					case "fork":
						p[4]++
					case "error":
						return nil, io.ErrUnexpectedEOF
					case "cancel":
						cancel()
						return nil, nil // cancellation wins over a short result
					case "busy":
						q.mu.Lock()
					case "close":
						requireOK(t, q.Close())
					}
				}
				return p, err
			})
			if tc.mode == "busy" {
				q.mu.Unlock()
			}
			requireError(t, err, tc.want)
			if got != (Position{}) || fence.writes != 0 {
				t.Fatal("staged input changed the durable head")
			}
			requireOK(t, q.Close())
			q = resumeBuffered(t, dir, id)
			checkGroupBacklog(t, q, start, 0, 0, 0)
			got, err = q.CaptureRetained(context.Background(), start, end, sizes, read)
			requireOK(t, err)
			if got != end {
				t.Fatal("retry changed the writer's history")
			}
			n, err := q.DrainGroups(context.Background(), groupPost(dst))
			requireOK(t, err)
			if n != MaxCaptureBatch {
				t.Fatal("incomplete retry")
			}
			verifyGroupImage(t, dst, end)
		})
	}
}

// Stall the second read. Pause, cancel a reply after apply, resume and
// confirm the exact retry while the producer is still blocked. Then either
// stop the reader or allow intake to finish during a second Pause.
func TestRetainedDuringRecovery(t *testing.T) {
	for _, mode := range []string{"cancel", "finish"} {
		t.Run(mode, func(t *testing.T) {
			dir, id, q, dst := groupPair(t, 82, 8192)
			start := groupChanges(t, q, id.Boundary(), 2)
			end, sizes, read := retainedChanges(t, start, 2)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			held, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			defer func() { cancel(); <-done }()
			var got Position
			var failure error
			go func() {
				defer close(done)
				got, failure = q.CaptureRetained(ctx, start, end, sizes, func(ctx context.Context, cursor uint64) ([]byte, error) {
					if cursor == end.Cursor {
						close(held)
						select {
						case <-ctx.Done():
							return nil, ctx.Err()
						case <-release:
						}
					}
					return read(ctx, cursor)
				})
			}()
			select {
			case <-held:
			case <-done:
				t.Fatal("staging stopped early", failure)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			_, err := q.CaptureRetained(ctx, start, end, sizes, func(context.Context, uint64) ([]byte, error) {
				t.Fatal("started a second reader")
				return nil, nil
			})
			requireError(t, err, ErrIntakeBusy)
			samples, err := TryBacklogs([]Stream{id}, []*BufferedSource{q})
			requireOK(t, err)
			if len(samples) != 1 || samples[0].Head != start || samples[0].Records() != 2 {
				t.Fatal("staging appeared in the committed backlog")
			}

			delivery, stop := context.WithCancel(ctx)
			defer stop()
			var proof []byte
			stats, err := q.DrainGroupsPaced(delivery, 1<<20, func(ctx context.Context, group []Record) ([]byte, error) {
				raw, e := groupPost(dst)(ctx, group)
				requireOK(t, e)
				proof = bytes.Clone(raw)
				requireOK(t, q.SetPaused(id, 1, true))
				stop()
				requireOK(t, dst.SetPaused(id, 1, true))
				return raw, nil
			})
			requireError(t, err, context.Canceled)
			if stats.AttemptedBytes != 10 || stats.ConfirmedRecords != 0 || stats.FinalBacklog != 2 {
				t.Fatal(stats)
			}
			requireOK(t, dst.SetPaused(id, 2, false))
			requireOK(t, q.SetPaused(id, 2, false))
			stats, err = q.DrainGroupsPaced(ctx, 1<<20, func(ctx context.Context, group []Record) ([]byte, error) {
				raw, e := groupPost(dst)(ctx, group)
				if !bytes.Equal(proof, raw) {
					t.Fatal("retry changed the receipt")
				}
				return raw, e
			})
			requireOK(t, err)
			if stats.ConfirmedBytes != 10 || stats.FinalBacklog != 0 {
				t.Fatal(stats)
			}
			requireOK(t, q.SetPaused(id, 3, true))
			requireOK(t, dst.SetPaused(id, 3, true))
			requireOK(t, ctx.Err())
			if mode == "cancel" {
				cancel()
			} else {
				close(release)
			}
			<-done
			requireOK(t, q.Close())
			q = resumeBuffered(t, dir, id)
			if mode == "cancel" {
				requireError(t, failure, context.Canceled)
				checkGroupBacklog(t, q, start, 0, 0, 3)
				got, failure = q.CaptureRetained(context.Background(), start, end, sizes, read)
			}
			requireOK(t, failure)
			if got != end {
				t.Fatal("wrong input head after recovery")
			}
			checkGroupBacklog(t, q, end, 2, 0, 3)
			requireOK(t, dst.SetPaused(id, 4, false))
			requireOK(t, q.SetPaused(id, 4, false))
			n, err := q.DrainGroups(context.Background(), groupPost(dst))
			requireOK(t, err)
			if n != 2 {
				t.Fatal("lost retained input")
			}
			verifyGroupImage(t, dst, end)
		})
	}
}

type cancelOnSync struct {
	journalFile
	cancel context.CancelFunc
}

func (f cancelOnSync) Sync() error {
	f.cancel()
	return f.journalFile.Sync()
}

func TestRetainedPublication(t *testing.T) {
	for _, mode := range []string{"moved", "cancel-during-sync", "data-failure"} {
		t.Run(mode, func(t *testing.T) {
			dir, id, q, _ := groupPair(t, 82, 8192)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			start := id.Boundary()
			end, sizes, read := retainedChanges(t, start, 2)
			if mode == "cancel-during-sync" {
				q.fence.file = cancelOnSync{q.fence.file, cancel}
			} else if mode == "data-failure" {
				q.input.file = &faultFile{journalFile: q.input.file, failWrite: 1, partial: 4, err: io.ErrShortWrite}
			}
			var moved Position
			got, err := q.CaptureRetained(ctx, start, end, sizes, func(ctx context.Context, cursor uint64) ([]byte, error) {
				if mode == "moved" && cursor == end.Cursor {
					moved = produce(t, q, start, []byte{0, 0, 0, 0, 9})
				}
				return read(ctx, cursor)
			})
			requireOK(t, q.Close())
			switch mode {
			case "moved":
				requireError(t, err, ErrSequence)
				checkGroupBacklog(t, resumeBuffered(t, dir, id), moved, 1, 0, 0)
			case "cancel-during-sync":
				requireError(t, ctx.Err(), context.Canceled)
				requireOK(t, err)
				if got != end {
					t.Fatal("lost published position")
				}
				checkGroupBacklog(t, resumeBuffered(t, dir, id), end, 2, 0, 0)
			case "data-failure":
				requireError(t, err, ErrReconcile)
				requireError(t, err, io.ErrShortWrite)
				_, err = OpenBufferedSource(dir, id)
				requireError(t, err, ErrReconcile)
			}
		})
	}
}

// A reader exit during staging must leave the original head replayable.
// After fence invalidation the usual reconciliation rules apply, even
// when the writer still has a complete, independent copy of the input.
func TestRetainedProcessExit(t *testing.T) {
	const key = "SIMM_TEST_RETAINED_EXIT"
	capture := func(t *testing.T, q *BufferedSource, log *fixtureLog, phase string) (Position, error) {
		start := log.Tip.Stream.Boundary()
		return q.CaptureRetained(context.Background(), start, log.Tip, []int{5, 5, 5}, func(_ context.Context, cursor uint64) ([]byte, error) {
			if phase == "read" && cursor == start.Cursor+2 {
				os.Exit(42)
			}
			if phase == "duplicate" {
				t.Fatal("already committed input read twice")
			}
			return log.Change(cursor)
		})
	}
	if phase := os.Getenv(key); phase != "" {
		log := loadLog(t, ".")
		q := resumeBuffered(t, ".", log.Tip.Stream)
		switch phase {
		case "invalidate":
			q.fence.file = &crashAfterSync{q.fence.file, 1}
		case "data":
			q.input.file = &crashAfterSync{q.input.file, 1}
		case "checkpoint":
			q.input.file = &crashAfterSync{q.input.file, 2}
		case "published":
			q.fence.file = &crashAfterSync{q.fence.file, 2}
		}
		_, err := capture(t, q, log, phase)
		t.Fatalf("missed exit during %s: %v", phase, err)
	}
	for _, phase := range []string{"read", "invalidate", "data", "checkpoint", "published"} {
		t.Run(phase, func(t *testing.T) {
			dir, id, q, dst := groupPair(t, 82, 8192)
			log := newLog(id)
			for i := byte(1); i <= 3; i++ {
				log.add(t, []byte{0, 0, 0, 0, i})
			}
			log.persist(t, dir)
			requireOK(t, q.Close())
			exe, err := os.Executable()
			requireOK(t, err)
			cmd := exec.Command(exe, "-test.run=^TestRetainedProcessExit$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), key+"="+phase)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child %v: %s", err, out)
			}
			q, err = OpenBufferedSource(dir, id)
			if phase != "read" && phase != "published" {
				requireError(t, err, ErrReconcile)
				return
			}
			requireOK(t, err)
			keep(t, q)
			if phase == "read" {
				checkGroupBacklog(t, q, id.Boundary(), 0, 0, 0)
				got, err := capture(t, q, loadLog(t, dir), "")
				requireOK(t, err)
				if got != log.Tip {
					t.Fatal("wrong replay position")
				}
			} else {
				_, err = capture(t, q, loadLog(t, dir), "duplicate")
				requireError(t, err, ErrSequence)
			}
			checkGroupBacklog(t, q, log.Tip, 3, 0, 0)
			n, err := q.DrainGroups(context.Background(), groupPost(dst))
			requireOK(t, err)
			if n != 3 {
				t.Fatal("lost or duplicate input")
			}
			verifyGroupImage(t, dst, log.Tip)
		})
	}
}
