package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"os"
	"sync/atomic"
	"testing"
)

// Compare every byte to the independent writer using unaligned reads.
func sameChunkFiles(want []ChunkFile) func([]ChunkFile) error {
	return func(got []ChunkFile) error {
		if len(got) != len(want) {
			return ErrReconcile
		}
		a, b := make([]byte, 129*1024+5), make([]byte, 129*1024+5)
		for i, f := range got {
			w := want[i]
			if f.ID != w.ID || f.Name != w.Name || f.Size != w.Size {
				return ErrReconcile
			}
			for off := int64(0); off < f.Size; {
				n := int64(len(a))
				if f.Size-off < n {
					n = f.Size - off
				}
				if err := chunkRead(f.Content, a[:n], off); err != nil {
					return err
				}
				if err := chunkRead(w.Content, b[:n], off); err != nil {
					return err
				}
				if !bytes.Equal(a[:n], b[:n]) {
					return ErrReconcile
				}
				off += n
			}
			if err := chunkEOF(f); err != nil {
				return err
			}
		}
		return nil
	}
}

type deltaFixture struct {
	*guardFixture
	base, next               ChunkReplica
	oldDir, newDir, pairsDir string
	preparedPoint            GuardPoint
}

func (x *deltaFixture) reopenDelta(t *testing.T) *ChunkDelta {
	t.Helper()
	ctx := context.Background()
	seedPairs{x.next.Sources, x.next.Targets}.close(t)
	requireOK(t, x.base.Store.Close())
	requireOK(t, x.next.Store.Close())
	x.reopen(t, x.preparedPoint)
	pairs := filePairs(t, x.pairsDir, x.next.Index, false)
	x.next.Sources, x.next.Targets = pairs.q, pairs.d
	var err error
	x.base.Store, err = OpenChunkStore(ctx, x.oldDir, x.base.Store.plan)
	requireOK(t, err)
	keep(t, x.base.Store)
	x.next.Store, err = OpenChunkStore(ctx, x.newDir, x.next.Store.plan)
	requireOK(t, err)
	keep(t, x.next.Store)
	d, err := x.next.Delta(ctx, x.guard, x.base)
	requireOK(t, err)
	return d
}

// Use the existing signed inventory path. Each change replaces one
// member's metadata, not the underlying block data.
func prepareDelta(t *testing.T, before, after []ChunkFile) *deltaFixture {
	t.Helper()
	set, p := testChunkIndex(t, before)
	return stageDelta(t, before, after, set, p)
}

func stageDelta(t *testing.T, before, after []ChunkFile, set FileSet, p ChunkPlan) *deltaFixture {
	t.Helper()
	ctx := context.Background()
	measure, decode := MeasureChunks, FileSet.Chunks
	if p.large {
		measure, decode = MeasureLargeChunks, FileSet.LargeChunks
	}
	x := &deltaFixture{guardFixture: guardForIndex(t, set), oldDir: t.TempDir(), newDir: t.TempDir(), pairsDir: t.TempDir()}
	s, err := CreateChunkStore(ctx, x.oldDir, p)
	requireOK(t, err)
	keep(t, s)
	x.base = ChunkReplica{set, ed25519.Sign(x.writer, p.SigningBytes()), x.original.q, x.original.d, s}
	requireOK(t, x.guard.Stage(ctx, set, x.original.q, x.original.d))
	fillChunks(t, s, before)
	requireOK(t, x.base.Publish(ctx, x.guard, before, sameChunkFiles(before)))
	requireOK(t, x.base.Inspect(ctx, x.guard, sameChunkFiles(before)))
	op := [16]byte{2}
	requireOK(t, x.guard.Reserve(set, op))
	metadata, err := measure(ctx, after)
	requireOK(t, err)
	stop := FileStop{set.anchor.Cursor, metadata}
	var changes []FileChange
	appendChange := func(action FileAction, f FixtureFile, data []byte) {
		stop.Cursor++
		changes = append(changes, FileChange{Cursor: stop.Cursor, Action: action, Name: f.Name, ID: f.ID, Data: data})
	}
	for _, f := range before {
		exists := false
		for _, m := range metadata {
			if m.ID == f.ID {
				exists = true
			}
		}
		if !exists {
			appendChange(DeleteFile, FixtureFile{Name: f.Name, ID: f.ID}, nil)
		}
	}
	for _, m := range metadata {
		if m.ID > set.anchor.LastID {
			appendChange(CreateFile, m, nil)
		} else {
			appendChange(ResizeFile, m, nil)
		}
		appendChange(WriteFile, m, m.Data)
	}
	next, err := set.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	requireOK(t, x.guard.Prepare(next, ed25519.Sign(x.writer, next.SigningBytes())))
	pairs := filePairs(t, x.pairsDir, next, true)
	requireOK(t, x.guard.Stage(ctx, next, pairs.q, pairs.d))
	plan, err := decode(next)
	requireOK(t, err)
	target, err := CreateChunkStore(ctx, x.newDir, plan)
	requireOK(t, err)
	keep(t, target)
	x.preparedPoint = x.point(t, 4)
	x.next = ChunkReplica{next, ed25519.Sign(x.writer, plan.SigningBytes()), pairs.q, pairs.d, target}
	return x
}

func (x *deltaFixture) publish(t *testing.T, want []ChunkFile) {
	t.Helper()
	ctx := context.Background()
	_, more, err := x.next.Store.Next()
	requireOK(t, err)
	if more {
		t.Fatal("incomplete delta")
	}
	requireOK(t, x.next.Publish(ctx, x.guard, want, sameChunkFiles(want)))
	requireOK(t, x.next.Inspect(ctx, x.guard, sameChunkFiles(want)))
	x.point(t, 5)
}

func fetchFrom(p ChunkPlan, files []ChunkFile) func(context.Context, ChunkRequest) ([]byte, error) {
	return func(ctx context.Context, q ChunkRequest) ([]byte, error) {
		data := make([]byte, q.Length)
		return data, p.Read(ctx, files, q, data)
	}
}

func TestChunkDeltaIdentityAndLength(t *testing.T) {
	ctx := context.Background()
	before, original := chunkCollection(0, ChunkBytes+3, 2*ChunkBytes+2, 7, 0, 1)
	after := append([]ChunkFile(nil), before[1:5]...)
	grow := append(bytes.Clone(original[1]), 'x')
	after[0].Content, after[0].Size = bytes.NewReader(grow), int64(len(grow))
	after[1].Content, after[1].Size = bytes.NewReader(original[2][:ChunkBytes+2]), ChunkBytes+2
	after[2].ID = 36 // deletion and recreation with identical bytes
	after = append(after, ChunkFile{"g", 37, 1, bytes.NewReader(original[5])})
	x := prepareDelta(t, before, after)
	d, err := x.next.Delta(ctx, x.guard, x.base)
	requireOK(t, err)
	fetch := fetchFrom(x.next.Store.plan, after)
	for i, want := range []ChunkOrigin{ChunkReused, ChunkFetched, ChunkReused, ChunkFetched, ChunkFetched, ChunkFetched} {
		q, ok, err := x.next.Store.Next()
		requireOK(t, err)
		if !ok || q.Number != i+1 {
			t.Fatal(q)
		}
		got, err := d.Copy(ctx, q, fetch)
		requireOK(t, err)
		if got != want {
			t.Fatalf("origin %d, want %d for %v", got, want, q)
		}
		if i == 1 || i == 2 {
			// Drop the acknowledgement, then retry from a new owner.
			d = x.reopenDelta(t)
			got, err = d.Copy(ctx, q, nil)
			requireOK(t, err)
			if got != ChunkReconfirmed {
				t.Fatal(got)
			}
		}
	}
	last := x.next.Store.plan.parts[5].ChunkRequest
	x.publish(t, after)
	_, err = d.Copy(ctx, last, nil)
	requireError(t, err, ErrWriterPin)
	_, err = x.next.Delta(ctx, x.guard, x.base)
	requireError(t, err, ErrWriterPin)
}

func TestChunkDeltaConcurrentRetry(t *testing.T) {
	before, _ := chunkCollection(19, 11)
	after, _ := chunkCollection(20, 11)
	x := prepareDelta(t, before, after)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := x.reopenDelta(t)
	plan := x.next.Store.plan
	var calls atomic.Int32
	held, release := make(chan struct{}), make(chan struct{})
	fetch := func(ctx context.Context, q ChunkRequest) ([]byte, error) {
		if calls.Add(1) != 1 {
			return nil, ErrSequence
		}
		close(held)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return fetchFrom(plan, after)(ctx, q)
	}
	q := plan.parts[0].ChunkRequest
	type result struct {
		origin ChunkOrigin
		err    error
	}
	results := make(chan result, 12)
	work := func() { v, e := d.Copy(ctx, q, fetch); results <- result{v, e} }
	go work()
	select {
	case <-held:
	case r := <-results:
		t.Fatal(r)
	}
	for i := 1; i < cap(results); i++ {
		go work()
	}
	// No journal lock across the fetch. Cancellation while queued
	// must not consume the request or wait for the held owner.
	got, ok, err := x.next.Store.Next()
	requireOK(t, err)
	if !ok || got != q {
		t.Fatal(got)
	}
	stopped, stop := context.WithCancel(ctx)
	stop()
	_, err = d.Copy(stopped, q, fetch)
	requireError(t, err, context.Canceled)
	close(release)
	counts := map[ChunkOrigin]int{}
	for i := 0; i < cap(results); i++ {
		r := <-results
		requireOK(t, r.err)
		counts[r.origin]++
	}
	if calls.Load() != 1 || counts[ChunkFetched] != 1 || counts[ChunkReconfirmed] != 11 {
		t.Fatal(calls.Load(), counts)
	}
	origin, err := d.Copy(ctx, plan.parts[1].ChunkRequest, nil)
	requireOK(t, err)
	if origin != ChunkReused {
		t.Fatal(origin)
	}
	_, err = d.Copy(ctx, q, fetch)
	requireError(t, err, ErrSequence)
	x.publish(t, after)
}

func TestChunkDeltaRefusals(t *testing.T) {
	ctx := context.Background()
	before, _ := chunkCollection(23, 13)
	after, _ := chunkCollection(23, 19)
	x := prepareDelta(t, before, after)
	next, base := x.next, x.base
	_, err := next.Delta(ctx, x.guard, next)
	requireError(t, err, ErrEpoch)
	// Valid same-writer signature on the wrong parent.
	other := base
	other.Index, err = FreezeFiles(base.Index.anchor.Job, [16]byte{7}, FileStop{15, base.Index.views(base.Index.images[1])})
	requireOK(t, err)
	alt, err := other.Index.Chunks()
	requireOK(t, err)
	other.Store, err = CreateChunkStore(ctx, t.TempDir(), alt)
	requireOK(t, err)
	keep(t, other.Store)
	fillChunks(t, other.Store, before)
	other.Signature = ed25519.Sign(x.writer, alt.SigningBytes())
	_, err = next.Delta(ctx, x.guard, other)
	requireError(t, err, ErrEpoch)
	other = base
	other.Store, err = CreateChunkStore(ctx, t.TempDir(), base.Store.plan)
	requireOK(t, err)
	keep(t, other.Store)
	_, err = next.Delta(ctx, x.guard, other)
	requireError(t, err, ErrSequence)
	other = base
	other.Signature = ed25519.Sign(x.writer, base.Index.SigningBytes())
	_, err = next.Delta(ctx, x.guard, other)
	requireError(t, err, ErrWriterPin)
	wrong := next
	wrong.Signature = base.Signature
	_, err = wrong.Delta(ctx, x.guard, base)
	requireError(t, err, ErrWriterPin)
	wrong.Store = base.Store
	_, err = wrong.Delta(ctx, x.guard, base)
	requireError(t, err, ErrCheckpoint)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = next.Delta(cancelled, x.guard, base)
	requireError(t, err, context.Canceled)
	// Damage a block not eligible for reuse. Never fall back to a
	// partial or silently repaired parent.
	f := base.Store.j.file
	bad := &faultyChunkRead{journalFile: f, offset: chunkHeader + 25, armed: true}
	base.Store.j.file = bad
	_, err = next.Delta(ctx, x.guard, base)
	requireError(t, err, ErrPayload)
	if bad.armed {
		t.Fatal("did not read changed parent block")
	}
	d := x.reopenDelta(t)
	p := x.next.Store.plan
	first, last := p.parts[0].ChunkRequest, p.parts[1].ChunkRequest
	bogus := first
	bogus.Digest[1]++
	_, err = d.Copy(ctx, bogus, nil)
	requireError(t, err, ErrPayload)
	_, err = d.Copy(ctx, last, nil)
	requireError(t, err, ErrSequence)
	_, err = (&ChunkDelta{}).Copy(ctx, first, nil)
	requireError(t, err, ErrCheckpoint)
	// A bad read between attachment and reuse must also be caught.
	x.base.Store.j.file = &faultyChunkRead{journalFile: x.base.Store.j.file, offset: chunkHeader + 3, armed: true}
	_, err = d.Copy(ctx, first, nil)
	requireError(t, err, ErrPayload)
	_, err = d.Copy(ctx, first, nil)
	requireError(t, err, ErrReconcile)
	d = x.reopenDelta(t)
	_, err = d.Copy(ctx, first, nil)
	requireOK(t, err)
	_, err = d.Copy(ctx, last, nil)
	requireError(t, err, ErrCheckpoint)
	fetch := fetchFrom(p, after)
	for _, failure := range []error{io.ErrUnexpectedEOF, ErrPayload, context.Canceled, ErrReconcile} {
		one, cancel := context.WithCancel(ctx)
		_, err = d.Copy(one, last, func(c context.Context, q ChunkRequest) ([]byte, error) {
			raw, e := fetch(c, q)
			if e != nil {
				return nil, e
			}
			switch failure {
			case io.ErrUnexpectedEOF:
				return raw[:7], failure
			case ErrPayload:
				raw[0]++
			case context.Canceled:
				cancel()
			case ErrReconcile:
				broken := append([]ChunkFile(nil), after...)
				broken[1].Content = chunkReadFunc(func([]byte, int64) (int, error) { return 0, io.ErrClosedPipe })
				return fetchFrom(p, broken)(c, q)
			}
			return raw, nil
		})
		cancel()
		requireError(t, err, failure)
		if failure == ErrReconcile && !errors.Is(err, io.ErrClosedPipe) {
			t.Fatal(err)
		}
		q, more, e := x.next.Store.Next()
		requireOK(t, e)
		if !more || q != last {
			t.Fatal(q)
		}
	}
	_, err = d.Copy(ctx, last, fetch)
	requireOK(t, err)
	x.publish(t, after)
}

func TestChunkDeltaRecheck(t *testing.T) {
	ctx := context.Background()
	before, _ := chunkCollection(31, 22)
	after, _ := chunkCollection(32, 22)
	x := prepareDelta(t, before, after)
	original := x.guard.exchange
	calls := 0
	x.guard.exchange = func(req guardRequest) ([]byte, error) {
		calls++
		if calls == 2 {
			return nil, io.ErrUnexpectedEOF
		}
		return original(req)
	}
	_, err := x.next.Delta(ctx, x.guard, x.base)
	requireError(t, err, io.ErrUnexpectedEOF)
	d := x.reopenDelta(t)
	p := x.next.Store.plan
	first := p.parts[0].ChunkRequest
	original = x.guard.exchange
	c, cancel := context.WithCancel(ctx)
	x.guard.exchange = func(req guardRequest) ([]byte, error) {
		response, e := original(req)
		cancel()
		return response, e
	}
	_, err = d.Copy(c, first, func(context.Context, ChunkRequest) ([]byte, error) {
		t.Fatal("fetched after cancellation during confirmation")
		return nil, nil
	})
	requireError(t, err, context.Canceled)
	x.guard.exchange = original
	_, err = d.Copy(ctx, first, fetchFrom(p, after))
	requireOK(t, err)
	x.next.Store.j.file = &faultyChunkRead{journalFile: x.next.Store.j.file, offset: chunkHeader + 1, armed: true}
	_, err = x.next.Delta(ctx, x.guard, x.base)
	requireError(t, err, ErrPayload)
	_, err = d.Copy(ctx, first, nil)
	requireError(t, err, ErrReconcile)
	d = x.reopenDelta(t)
	_, err = d.Copy(ctx, p.parts[1].ChunkRequest, nil)
	requireOK(t, err)
	x.publish(t, after)
}

func TestChunkDeltaInterruptedCommit(t *testing.T) {
	ctx := context.Background()
	before, _ := chunkCollection(17, 11)
	after, _ := chunkCollection(17, 16)
	x := prepareDelta(t, before, after)
	d := x.reopenDelta(t)
	p := x.next.Store.plan
	first, last := p.parts[0].ChunkRequest, p.parts[1].ChunkRequest
	_, err := d.Copy(ctx, first, nil)
	requireOK(t, err)
	// An interrupted block left a plausible prefix without its receipt.
	requireOK(t, writeAt(x.next.Store.j.file, []byte("partial"), chunkHeader+17))
	requireOK(t, x.next.Store.j.file.Sync())
	d = x.reopenDelta(t)
	requireError(t, x.next.Publish(ctx, x.guard, after, sameChunkFiles(after)), ErrSequence)
	fetch := fetchFrom(p, after)
	_, err = d.Copy(ctx, last, func(ctx context.Context, q ChunkRequest) ([]byte, error) {
		data, e := fetch(ctx, q)
		requireOK(t, x.log.Close()) // lose external state check before apply
		return data, e
	})
	requireError(t, err, os.ErrClosed)
	d = x.reopenDelta(t)
	origin, err := d.Copy(ctx, last, fetch)
	requireOK(t, err)
	if origin != ChunkFetched {
		t.Fatal(origin)
	}
	// A lost confirmation cannot authorize a damaged destination.
	x.next.Store.j.file = &faultyChunkRead{journalFile: x.next.Store.j.file, offset: chunkHeader + 20, armed: true}
	_, err = d.Copy(ctx, last, nil)
	requireError(t, err, ErrPayload)
	d = x.reopenDelta(t)
	origin, err = d.Copy(ctx, last, nil)
	requireOK(t, err)
	if origin != ChunkReconfirmed {
		t.Fatal(origin)
	}
	x.publish(t, after)
}
