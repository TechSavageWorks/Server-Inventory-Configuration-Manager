package continuousrepl

import (
	"bytes"
	"context"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func retainedLog(t *testing.T, dir string, id Stream, capacity int64) *RetentionLog {
	t.Helper()
	r, err := CreateRetentionLog(dir, id, capacity)
	requireOK(t, err)
	keep(t, r)
	return r
}

func reopenLog(t *testing.T, dir string, tip Position, offer []byte) *RetentionLog {
	t.Helper()
	r, err := OpenRetentionLog(dir, tip, offer)
	requireOK(t, err)
	keep(t, r)
	return r
}

func retainChange(t *testing.T, r *RetentionLog, after Position, p []byte) Position {
	t.Helper()
	want, err := after.Advance(p)
	requireOK(t, err)
	got, err := r.Append(after, p)
	requireOK(t, err)
	if got != want {
		t.Fatal("retention changed the writer position")
	}
	return want
}

func checkRetention(t *testing.T, r *RetentionLog, from, through Position, payload, capacity int64) {
	t.Helper()
	s, err := r.Backlog()
	requireOK(t, err)
	n := through.Cursor - from.Cursor
	if s.Released != from || s.Head != through || s.Stored != (RingBacklog{n, payload, payload + int64(n)*frameHeader, capacity}) {
		t.Fatalf("incorrect writer backlog: %+v", s)
	}
}

func releaseCount(t *testing.T, r *RetentionLog, b *BufferedSource, want uint64) {
	t.Helper()
	n, err := r.Replay(context.Background(), b)
	requireOK(t, err)
	if n != want {
		t.Fatalf("released %d, want %d", n, want)
	}
}

func retainedPayload(i int) []byte { return []byte{0, 0, 0, 0, byte(i)} }

// Keep all three rings full across a lost reply, Pause and reopen. The
// unaccepted eighth change stays with the writer until log space is free.
func TestRetentionPressure(t *testing.T) {
	const size = frameHeader + 5
	dir, logDir := t.TempDir(), t.TempDir()
	id, _ := selectorIDs(t)
	q := newBuffered(t, dir, id, 2*size, 2*size)
	d, err := CreateTarget(dir, id, 8*size)
	requireOK(t, err)
	keep(t, d)
	seed, err := d.InstallSeed(id, bytes.NewBufferString("0000"))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(seed))
	r := retainedLog(t, logDir, id, 3*size)
	tips := []Position{id.Boundary()}
	offer := func(i int) {
		data := retainedPayload(i)
		p := retainChange(t, r, tips[i-1], data)
		tips = append(tips, p)
		data[4] ^= 255
	}
	releaseCount(t, r, q, 0)
	for i := 1; i <= 3; i++ {
		offer(i)
	}
	releaseCount(t, r, q, 2)
	var lost []byte
	ctx := context.Background()
	n, err := q.DrainGroups(ctx, func(ctx context.Context, records []Record) ([]byte, error) {
		lost, err = groupPost(d)(ctx, records)
		requireOK(t, err)
		return nil, io.ErrUnexpectedEOF
	})
	requireError(t, err, io.ErrUnexpectedEOF)
	if n != 0 || len(lost) == 0 {
		t.Fatal("lost receipt counted")
	}
	requireOK(t, q.SetPaused(id, 1, true))
	requireOK(t, d.SetPaused(id, 1, true))
	offer(4)
	releaseCount(t, r, q, 2)
	for i := 5; i <= 7; i++ {
		offer(i)
	}
	full := func() {
		_, err = r.Append(tips[7], retainedPayload(8))
		requireError(t, err, ErrRetentionFull)
		_, err = r.Replay(ctx, q)
		requireError(t, err, ErrInputFull)
		checkRetention(t, r, tips[4], tips[7], 15, 3*size)
		checkGroupBacklog(t, q, tips[4], 2, 2, 1)
	}
	full()
	requireOK(t, r.Close())
	requireOK(t, q.Close())
	requireOK(t, d.Close())
	q = resumeBuffered(t, dir, id)
	d, err = OpenTarget(dir, id)
	requireOK(t, err)
	keep(t, d)
	r = reopenLog(t, logDir, tips[7], retainedPayload(8))
	full()
	requireOK(t, d.SetPaused(id, 2, false))
	requireOK(t, q.SetPaused(id, 2, false))
	calls := 0
	n, err = q.DrainGroups(ctx, func(ctx context.Context, records []Record) ([]byte, error) {
		calls++
		raw, e := groupPost(d)(ctx, records)
		if calls == 1 && !bytes.Equal(raw, lost) {
			t.Fatal("changed duplicate reply")
		}
		return raw, e
	})
	requireOK(t, err)
	if n != 4 || calls != 2 {
		t.Fatal("unexpected retry")
	}
	releaseCount(t, r, q, 2)
	offer(8)
	checkRetention(t, r, tips[6], tips[8], 10, 3*size)
	for i := 0; i < 2; i++ {
		n, err = q.DrainGroups(ctx, groupPost(d))
		requireOK(t, err)
		if n != 2 {
			t.Fatal(n)
		}
		releaseCount(t, r, q, uint64(2*(1-i)))
	}
	// A lost writer response after capture cannot recreate the last frame.
	retainChange(t, r, tips[7], retainedPayload(8))
	checkRetention(t, r, tips[8], tips[8], 0, 3*size)
	verifyGroupImage(t, d, tips[8])
	checkGroupBacklog(t, q, tips[8], 0, 0, 2)
	requireOK(t, d.Close())
	d, err = OpenTarget(dir, id)
	requireOK(t, err)
	keep(t, d)
	verifyGroupImage(t, d, tips[8])
}

func TestRetentionLoss(t *testing.T) {
	dir, id, q, _ := groupPair(t, 8192, 8192)
	logDir := t.TempDir()
	p := id.Boundary()
	r := retainedLog(t, logDir, id, 8192)
	old := retainChange(t, r, p, retainedPayload(1))
	requireOK(t, r.Close())
	path := filepath.Join(logDir, retentionRole+".crq")
	saved, err := os.ReadFile(path)
	requireOK(t, err)
	r = reopenLog(t, logDir, old, nil)
	next := retainChange(t, r, old, retainedPayload(2))
	requireOK(t, r.Close())
	// Both an older, intact log and a damaged last frame must be refused.
	for _, stale := range []Position{p, old, {Stream: id, Cursor: next.Cursor, Digest: old.Digest}} {
		_, err := OpenRetentionLog(logDir, stale, nil)
		requireError(t, err, ErrReconcile)
	}
	current, err := os.ReadFile(path)
	requireOK(t, err)
	current[headerSize+2*(frameHeader+5)-1] ^= 1
	for _, contents := range [][]byte{current, saved, saved[:headerSize-1]} {
		requireOK(t, os.WriteFile(path, contents, 0600))
		_, err := OpenRetentionLog(logDir, next, nil)
		requireError(t, err, ErrReconcile)
	}
	_, err = OpenRetentionLog(dir, next, nil)
	requireError(t, err, ErrReconcile)

	logDir = t.TempDir()
	r = retainedLog(t, logDir, id, frameHeader+5)
	retainChange(t, r, p, retainedPayload(1))
	_, err = r.Append(old, retainedPayload(2))
	requireError(t, err, ErrRetentionFull)
	requireOK(t, r.MarkLost(id))
	_, err = r.Backlog()
	requireError(t, err, ErrReconcile)
	_, err = r.Replay(context.Background(), q)
	requireError(t, err, ErrReconcile)
	requireOK(t, r.Close())
	_, err = OpenRetentionLog(logDir, old, nil)
	requireError(t, err, ErrReconcile)
	checkGroupBacklog(t, q, p, 0, 0, 0)
}

func TestRetentionBoundaries(t *testing.T) {
	_, id, q, d := groupPair(t, 8192, 8192)
	dir := t.TempDir()
	for _, limit := range []int64{0, frameHeader, maxCapacity + 1} {
		_, err := CreateRetentionLog(dir, id, limit)
		requireError(t, err, ErrCheckpoint)
	}
	r := retainedLog(t, dir, id, 8192)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := r.Replay(ctx, q)
	requireError(t, err, context.Canceled)
	ctx = context.Background()
	_, err = r.Replay(ctx, nil)
	requireError(t, err, ErrCheckpoint)
	r.replay.Lock()
	_, err = r.Replay(ctx, q)
	r.replay.Unlock()
	requireError(t, err, ErrIntakeBusy)
	q.mu.Lock()
	_, err = r.Replay(ctx, q)
	q.mu.Unlock()
	requireError(t, err, ErrIntakeBusy)
	tip := id.Boundary()
	_, err = r.Append(tip, make([]byte, 8192))
	requireError(t, err, ErrPayload)
	_, err = r.Append(tip, nil)
	requireError(t, err, ErrPayload)
	bad := id
	bad.Epoch = otherEpoch
	_, err = r.Append(bad.Boundary(), retainedPayload(1))
	requireError(t, err, ErrEpoch)
	for i := 1; i <= MaxCaptureBatch+1; i++ {
		tip = retainChange(t, r, tip, retainedPayload(i))
	}
	_, err = r.Append(id.Boundary(), retainedPayload(1))
	requireError(t, err, ErrSequence)
	releaseCount(t, r, q, MaxCaptureBatch)
	releaseCount(t, r, q, 1)
	n, err := q.DrainGroups(ctx, groupPost(d))
	requireOK(t, err)
	if n != MaxCaptureBatch+1 {
		t.Fatal(n)
	}
	verifyGroupImage(t, d, tip)
	requireOK(t, r.Close())
	_, err = r.Backlog()
	requireError(t, err, os.ErrClosed)
	r = reopenLog(t, dir, tip, nil)
	releaseCount(t, r, q, 0)
	_, _, stale, _ := groupPair(t, 8192, 8192)
	_, err = r.Replay(ctx, stale)
	requireError(t, err, ErrReconcile)

	last := measured(t, math.MaxUint64-1, []byte("0000"))
	r = retainedLog(t, t.TempDir(), last, 8192)
	tip = retainChange(t, r, last.Boundary(), retainedPayload(1))
	_, err = r.Append(tip, retainedPayload(2))
	requireError(t, err, ErrSequence)
	checkRetention(t, r, last.Boundary(), tip, 5, 8192)
}

// Walk the frame start through every residue. Both headers and payloads
// must remain recoverable when split by the physical end of the log.
func TestRetentionWrap(t *testing.T) {
	const frame = frameHeader + 5
	const capacity = 2*frame + 1
	dir, id, q, d := groupPair(t, frame, capacity*frame)
	r := retainedLog(t, dir, id, capacity)
	tip := id.Boundary()
	starts := make(map[int64]bool)
	for i := 1; i <= capacity; i++ {
		starts[r.log.state.Start] = true
		before := tip
		tip = retainChange(t, r, tip, retainedPayload(i))
		requireOK(t, r.Close())
		r = reopenLog(t, dir, tip, nil)
		checkRetention(t, r, before, tip, 5, capacity)
		releaseCount(t, r, q, 1)
	}
	if len(starts) != capacity {
		t.Fatal("did not cover the whole ring")
	}
	n, err := q.DrainGroups(context.Background(), groupPost(d))
	requireOK(t, err)
	if n != capacity {
		t.Fatal(n)
	}
	verifyGroupImage(t, d, tip)
}

func TestRetentionByteLimits(t *testing.T) {
	const maximum = frameHeader + maxPayload
	id, _ := selectorIDs(t)
	dir := t.TempDir()
	r := retainedLog(t, dir, id, 2*maximum)
	start := id.Boundary()
	first := retainChange(t, r, start, make([]byte, maxPayload))
	tip := retainChange(t, r, first, retainedPayload(2))
	tooSmall := newBuffered(t, t.TempDir(), id, maximum-1, 2*maximum)
	_, err := r.Replay(context.Background(), tooSmall)
	requireError(t, err, ErrPayload)
	checkRetention(t, r, start, tip, maxPayload+5, 2*maximum)
	q := newBuffered(t, dir, id, maximum, 2*maximum)
	releaseCount(t, r, q, 1)
	checkRetention(t, r, first, tip, 5, 2*maximum)
	releaseCount(t, r, q, 1)
	requireOK(t, q.Close())
	q = resumeBuffered(t, dir, id)
	got, err := q.InputHead()
	requireOK(t, err)
	if got != tip {
		t.Fatal("incorrect head after a full-size frame")
	}
}
