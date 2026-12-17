package continuousrepl

import "context"

// ChunkOrigin describes a successful Copy. Count actual bytes crossing the
// link inside the fetcher, including short reads and failed attempts.
type ChunkOrigin uint8

const (
	ChunkFetched ChunkOrigin = iota + 1
	ChunkReused
	ChunkReconfirmed // the last receipt already committed, verified again
)

// ChunkDelta fills a separate store for a prepared successor. Keep both
// stores open and the parent immutable. Share one delta among retries.
// After closing either store, reopen and build a fresh delta.
type ChunkDelta struct {
	guard   *GuardedFiles
	index   FileSet
	parent  *chunkStorage
	target  *ChunkStore
	reuse   []int // one-based parent block or zero for an actual fetch
	gate    chan struct{}
	scratch []byte
}

// Delta checks the writer's two data signatures and the exact parent
// committed by the prepared index. The previous set is no longer current.
// It is usable only as a source of authenticated bytes. Always run the
// normal stopped Publish and Inspect checks after copying.
func (r ChunkReplica) Delta(ctx context.Context, g *GuardedFiles, parent ChunkReplica) (*ChunkDelta, error) {
	next, err := r.signedPlan(ctx, g)
	if err != nil {
		return nil, err
	}
	old, err := parent.signedPlan(ctx, g)
	if err != nil {
		return nil, err
	}
	if old == next || old.plan.pin != r.Index.anchor.Parent ||
		parent.Index.anchor.Job != r.Index.anchor.Job || parent.Index.anchor.Cursor >= r.Index.anchor.Cursor {
		return nil, ErrEpoch
	}
	d := &ChunkDelta{guard: g, index: r.Index, parent: old, target: &ChunkStore{next}, gate: make(chan struct{}, 1)}
	if err := d.prepared(ctx); err != nil {
		return nil, err
	}
	// Reject an incomplete or damaged base, including parts that would
	// otherwise be skipped. Reopen also verifies the destination prefix.
	if err := old.complete(ctx); err != nil {
		return nil, err
	}
	next.j.mu.Lock()
	err = next.verify(ctx)
	next.j.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if err := d.prepared(ctx); err != nil {
		return nil, err
	}

	type location struct {
		id     uint64
		offset int64
	}
	blocks := make(map[location]int, len(old.plan.parts))
	for _, part := range old.plan.parts {
		blocks[location{old.plan.files[part.File].ID, part.Offset}] = part.Number
	}
	d.reuse = make([]int, len(next.plan.parts))
	for i, part := range next.plan.parts {
		file := next.plan.files[part.File]
		n := blocks[location{file.ID, part.Offset}]
		if n == 0 {
			continue
		}
		src := old.plan.parts[n-1]
		if old.plan.files[src.File].Name == file.Name && src.Length == part.Length && src.Digest == part.Digest {
			d.reuse[i] = n
		}
	}
	d.scratch = make([]byte, ChunkBytes)
	return d, nil
}

func (d *ChunkDelta) prepared(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a := d.guard.local
	if err := a.witness.compare(a.word(filePrepared, d.index.pin, [16]byte{}), nil); err != nil {
		return err
	}
	if err := d.guard.check(d.index, filePrepared); err != nil {
		return err
	}
	return ctx.Err()
}

// Copy accepts the next request or the exact last receipt. It serializes
// retries without holding any journal lock across fetch. The fetcher must
// supply the exact block, stable until Copy returns, and must not reenter
// Copy. Discard an uncertain reply and query Next or retry the same request.
func (d *ChunkDelta) Copy(ctx context.Context, req ChunkRequest, fetch func(context.Context, ChunkRequest) ([]byte, error)) (ChunkOrigin, error) {
	if d == nil || d.gate == nil {
		return 0, ErrCheckpoint
	}
	part, err := d.target.plan.part(req)
	if err != nil {
		return 0, err
	}
	select {
	case d.gate <- struct{}{}:
		defer func() { <-d.gate }()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	if err := d.prepared(ctx); err != nil {
		return 0, err
	}
	retry, err := d.target.received(part)
	if err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if retry {
		return ChunkReconfirmed, nil
	}

	var data []byte
	origin := ChunkFetched
	if n := d.reuse[req.Number-1]; n != 0 {
		origin = ChunkReused
		data = d.scratch[:req.Length]
		if err := d.parent.copyVerified(n, data); err != nil {
			return 0, err
		}
	} else {
		if fetch == nil {
			return 0, ErrCheckpoint
		}
		data, err = fetch(ctx, req)
		if err != nil {
			return 0, err
		}
	}
	if err := d.prepared(ctx); err != nil {
		return 0, err
	}
	if err := d.target.Apply(ctx, req, data); err != nil {
		return 0, err
	}
	return origin, nil
}

func (s *chunkStorage) received(part chunkPart) (bool, error) {
	s.j.mu.Lock()
	defer s.j.mu.Unlock()
	if err := s.check(); err != nil {
		return false, err
	}
	switch part.Number {
	case s.done + 1:
		return false, nil
	case s.done:
		return true, s.verifyPart(part)
	default:
		return false, ErrSequence
	}
}

// Read the exact bytes being reused, even if a previous inspection cached
// this block. Apply checks them independently against the new manifest.
func (s *chunkStorage) copyVerified(n int, dst []byte) error {
	s.j.mu.Lock()
	defer s.j.mu.Unlock()
	if err := s.check(); err != nil {
		return err
	}
	if err := s.verifyPart(s.plan.parts[n-1]); err != nil {
		return err
	}
	copy(dst, s.scratch[:len(dst)])
	return nil
}
