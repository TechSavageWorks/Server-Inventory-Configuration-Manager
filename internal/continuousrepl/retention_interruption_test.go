package continuousrepl

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Lose the process after each sync from writer intent through release.
// The parent knows the last confirmed boundary and one outstanding offer.
// Neither is recovered from the proposed log.
func TestRetentionProcessExit(t *testing.T) {
	const key = "SIMM_TEST_RETENTION_EXIT"
	id, _ := selectorIDs(t)
	p := id.Boundary()
	data := retainedPayload(1)
	tip, err := p.Advance(data)
	requireOK(t, err)
	if phase := os.Getenv(key); phase != "" {
		q := resumeBuffered(t, ".", id)
		r := reopenLog(t, ".", p, nil)
		switch phase {
		case "intent":
			r.log.file = &crashAfterSync{r.log.file, 1}
		case "frame":
			r.log.file = &crashAfterSync{r.log.file, 2}
		case "head":
			r.log.file = &crashAfterSync{r.log.file, 3}
		case "invalidate":
			q.fence.file = &crashAfterSync{q.fence.file, 1}
		case "input":
			q.input.file = &crashAfterSync{q.input.file, 1}
		case "checkpoint":
			q.input.file = &crashAfterSync{q.input.file, 2}
		case "captured":
			q.fence.file = &crashAfterSync{q.fence.file, 2}
		case "released":
			r.log.file = &crashAfterSync{r.log.file, 4}
		}
		retainChange(t, r, p, data)
		releaseCount(t, r, q, 1)
		t.Fatal("missed interruption")
	}
	for _, phase := range []string{"intent", "frame", "head", "invalidate", "input", "checkpoint", "captured", "released"} {
		t.Run(phase, func(t *testing.T) {
			const capacity = 2 * (frameHeader + 5)
			dir, _, q, d := groupPair(t, capacity, 8192)
			requireOK(t, q.Close())
			requireOK(t, retainedLog(t, dir, id, capacity).Close())
			exe, err := os.Executable()
			requireOK(t, err)
			cmd := exec.Command(exe, "-test.run=^TestRetentionProcessExit$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), key+"="+phase)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child %v: %s", err, out)
			}
			for _, wrong := range [][]byte{nil, retainedPayload(2)} {
				_, err := OpenRetentionLog(dir, p, wrong)
				requireError(t, err, ErrReconcile)
			}
			r := reopenLog(t, dir, p, data)
			retainChange(t, r, p, data)
			if phase == "released" {
				checkRetention(t, r, tip, tip, 0, capacity)
			} else {
				checkRetention(t, r, p, tip, 5, capacity)
			}
			q, err = OpenBufferedSource(dir, id)
			switch phase {
			case "invalidate", "input", "checkpoint":
				requireError(t, err, ErrReconcile)
				return
			}
			requireOK(t, err)
			keep(t, q)
			if phase == "captured" || phase == "released" {
				checkGroupBacklog(t, q, tip, 1, 0, 0)
			} else {
				checkGroupBacklog(t, q, p, 0, 0, 0)
			}
			if phase != "released" {
				releaseCount(t, r, q, 1)
			}
			releaseCount(t, r, q, 0)
			checkRetention(t, r, tip, tip, 0, capacity)
			checkGroupBacklog(t, q, tip, 1, 0, 0)
			n, err := q.DrainGroups(context.Background(), groupPost(d))
			requireOK(t, err)
			if n != 1 {
				t.Fatal("duplicate capture")
			}
			verifyGroupImage(t, d, tip)
		})
	}
}

func TestRetentionReleaseFailure(t *testing.T) {
	const capacity = 8192
	for _, mode := range []string{"untouched", "torn", "sync", "conflict", "fence"} {
		t.Run(mode, func(t *testing.T) {
			dir, id, q, _ := groupPair(t, capacity, capacity)
			r := retainedLog(t, dir, id, capacity)
			p := id.Boundary()
			tip := retainChange(t, r, p, retainedPayload(1))
			if mode == "conflict" || mode == "fence" {
				if mode == "conflict" {
					produce(t, q, p, retainedPayload(2))
				} else {
					produce(t, q, p, retainedPayload(1))
					requireOK(t, q.fence.writeAndSync(0, make([]byte, 32), nil))
				}
				_, err := r.Replay(context.Background(), q)
				requireError(t, err, ErrReconcile)
				checkRetention(t, r, p, tip, 5, capacity)
				return
			}
			f := &faultFile{journalFile: r.log.file, err: io.ErrClosedPipe}
			switch mode {
			case "untouched":
				f.failWrite = 1
			case "torn":
				f.failWrite = 1
				f.partial = 32
			case "sync":
				f.failSync = 1
			}
			r.log.file = f
			n, err := r.Replay(context.Background(), q)
			requireError(t, err, io.ErrClosedPipe)
			if n != 0 {
				t.Fatal("reported a release despite failed checkpoint")
			}
			_, err = r.Backlog()
			requireError(t, err, io.ErrClosedPipe)
			requireOK(t, r.Close())
			requireOK(t, q.Close())
			q = resumeBuffered(t, dir, id)
			checkGroupBacklog(t, q, tip, 1, 0, 0)
			if mode == "torn" {
				_, err := OpenRetentionLog(dir, tip, nil)
				requireError(t, err, ErrReconcile)
				return
			}
			r = reopenLog(t, dir, tip, nil)
			if mode == "untouched" {
				releaseCount(t, r, q, 1)
			}
			releaseCount(t, r, q, 0)
			checkRetention(t, r, tip, tip, 0, capacity)
			checkGroupBacklog(t, q, tip, 1, 0, 0)
		})
	}
}

// A short read of the second payload must never release the first record.
// After capture the two journals overlap until the entire prefix is proven.
func TestRetentionShortRead(t *testing.T) {
	const capacity = 8192
	const frame = frameHeader + 5
	for _, phase := range []string{"stage", "release"} {
		t.Run(phase, func(t *testing.T) {
			dir, id, q, d := groupPair(t, capacity, capacity)
			r := retainedLog(t, dir, id, capacity)
			start := id.Boundary()
			tip := start
			for i := 1; i <= 2; i++ {
				next := retainChange(t, r, tip, retainedPayload(i))
				if phase == "release" {
					// Model a process exit after capture and before release.
					produce(t, q, tip, retainedPayload(i))
				}
				tip = next
			}
			reader := &restoreReads{
				journalFile: r.log.file, next: headerSize,
				fault: headerSize + 2*frame - 1, short: true,
			}
			r.log.file = reader
			n, err := r.Replay(context.Background(), q)
			requireError(t, err, ErrReconcile)
			if reader.next != headerSize+2*frame || n != 0 {
				t.Fatalf("expected short final payload, stopped at %d and released %d", reader.next, n)
			}
			_, err = r.Backlog()
			requireError(t, err, ErrReconcile)
			requireOK(t, r.Close())
			requireOK(t, q.Close())
			r = reopenLog(t, dir, tip, nil)
			q = resumeBuffered(t, dir, id)
			checkRetention(t, r, start, tip, 10, capacity)
			if phase == "release" {
				checkGroupBacklog(t, q, tip, 2, 0, 0)
			} else {
				checkGroupBacklog(t, q, start, 0, 0, 0)
			}
			releaseCount(t, r, q, 2)
			releaseCount(t, r, q, 0)
			checkRetention(t, r, tip, tip, 0, capacity)
			n, err = q.DrainGroups(context.Background(), groupPost(d))
			requireOK(t, err)
			p, err := d.Progress()
			requireOK(t, err)
			if n != 2 || p.AppliedCursor != tip.Cursor || p.StoredBytes != 2*frame {
				t.Fatal(n, p)
			}
		})
	}
}

type holdCaptureSync struct {
	journalFile
	entered, resume chan struct{}
	ctx             context.Context
}

func (f *holdCaptureSync) Sync() error {
	if f.entered != nil {
		close(f.entered)
		f.entered = nil
		select {
		case <-f.resume:
		case <-f.ctx.Done():
			return f.ctx.Err()
		}
	}
	return f.journalFile.Sync()
}

func TestRetentionConcurrentAppend(t *testing.T) {
	const capacity = 2 * (frameHeader + 5)
	dir, id, q, d := groupPair(t, capacity, 8192)
	r := retainedLog(t, dir, id, capacity)
	p := id.Boundary()
	first := retainChange(t, r, p, retainedPayload(1))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	entered, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	q.fence.file = &holdCaptureSync{q.fence.file, entered, resume, ctx}
	var n uint64
	var err error
	go func() {
		defer close(done)
		n, err = r.Replay(ctx, q)
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-entered:
	case <-done:
		t.Fatalf("unexpected early stop: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	second := retainChange(t, r, first, retainedPayload(2))
	checkRetention(t, r, p, second, 10, capacity)
	_, e := r.Append(second, retainedPayload(3))
	requireError(t, e, ErrRetentionFull)
	_, e = r.Replay(ctx, q)
	requireError(t, e, ErrIntakeBusy)
	close(resume)
	<-done
	requireOK(t, err)
	if n != 1 {
		t.Fatal(n)
	}
	checkRetention(t, r, first, second, 5, capacity)
	third := retainChange(t, r, second, retainedPayload(3))
	releaseCount(t, r, q, 2)
	checkRetention(t, r, third, third, 0, capacity)
	n, err = q.DrainGroups(ctx, groupPost(d))
	requireOK(t, err)
	if n != 3 {
		t.Fatal(n)
	}
	verifyGroupImage(t, d, third)
}
