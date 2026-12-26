package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"os"
)

// ChunkReplica pairs the signed metadata streams with their separate
// chunk file. Keep one supervisor and use these methods for data checks.
// A standalone inspection of the small FileSet verifies only an index.
type ChunkReplica struct {
	Index     FileSet
	Signature []byte // separate authorization of the application contents
	Sources   []*BufferedSource
	Targets   []*Target
	Store     *ChunkStore
}

// Publish remeasures the complete stopped writer before and after
// validating the receiver. A retry after a lost local commit repeats
// those checks. Do not change or release the source during publication.
func (r ChunkReplica) Publish(ctx context.Context, g *GuardedFiles, writer []ChunkFile, validate func([]ChunkFile) error) error {
	s, err := r.ready(ctx, g, validate)
	if err != nil {
		return err
	}
	if len(writer) != len(r.Index.files) {
		return ErrCheckpoint
	}
	writer = append([]ChunkFile(nil), writer...)
	return g.Publish(r.Index, r.Sources, r.Targets, func(metadata []FixtureFile) error {
		if err := s.plan.checkWriter(ctx, writer, metadata); err != nil {
			return err
		}
		return s.inspect(ctx, validate, func() error {
			return s.plan.checkWriter(ctx, writer, metadata)
		})
	})
}

// Inspect rechecks both authorities, the signed index, all paused journal
// pairs and the full chunk file. Validation runs outside the journal locks.
// Its readers are scoped to the callback. Use only temporary copies for
// application recovery. Never promote or expose an image from a callback.
func (r ChunkReplica) Inspect(ctx context.Context, g *GuardedFiles, validate func([]ChunkFile) error) error {
	s, err := r.ready(ctx, g, validate)
	if err != nil {
		return err
	}
	return g.Inspect(r.Index, r.Sources, r.Targets, func([]FixtureFile) error {
		return s.inspect(ctx, validate, nil)
	})
}

func (r ChunkReplica) ready(ctx context.Context, g *GuardedFiles, validate func([]ChunkFile) error) (*chunkStorage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if validate == nil {
		return nil, ErrCheckpoint
	}
	return r.signedPlan(ctx, g)
}

func (r ChunkReplica) signedPlan(ctx context.Context, g *GuardedFiles) (*chunkStorage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if g == nil || g.local == nil || g.local.witness == nil || g.exchange == nil || r.Store == nil || r.Store.chunkStorage == nil || r.Store.plan.pin != r.Index.pin {
		return nil, ErrCheckpoint
	}
	s := r.Store.chunkStorage
	if !ed25519.Verify(g.local.key[:], s.plan.SigningBytes(), r.Signature) {
		return nil, ErrWriterPin
	}
	return s, nil
}

func (p ChunkPlan) checkWriter(ctx context.Context, writer []ChunkFile, metadata []FixtureFile) error {
	actual, err := measureChunks(ctx, writer, p.large)
	if err != nil {
		return err
	}
	if len(actual) != len(metadata) {
		return ErrReconcile
	}
	for i, f := range metadata {
		got := actual[i]
		if got.Name != f.Name || got.ID != f.ID || !bytes.Equal(got.Data, f.Data) {
			return ErrReconcile
		}
	}
	return nil
}

// Do not expose an underlying file or a reader spanning adjacent members.
type chunkView struct {
	ctx    context.Context
	s      *chunkStorage
	active *bool // protected by s.j.mu
	first  int   // index of the first block of this member
	size   int64
}

func (v *chunkView) ReadAt(dst []byte, off int64) (int, error) {
	s := v.s
	s.j.mu.Lock()
	defer s.j.mu.Unlock()
	if !*v.active || s.j.file == nil {
		return 0, os.ErrClosed
	}
	if s.j.failed != nil {
		return 0, s.j.failed
	}
	if err := v.ctx.Err(); err != nil {
		return 0, err
	}
	if off < 0 {
		return 0, ErrPayload
	}
	if len(dst) == 0 {
		return 0, nil
	}
	if off >= v.size {
		return 0, io.EOF
	}
	var end error
	if int64(len(dst)) > v.size-off {
		dst = dst[:v.size-off]
		end = io.EOF
	}
	// An individual read can be wrong even when both surrounding
	// measurements are correct. Return only bytes from a verified block.
	// Reuse the same locked buffer for small and overlapping reads.
	n := 0
	for n < len(dst) {
		if err := v.ctx.Err(); err != nil {
			return n, err
		}
		part := s.plan.parts[v.first+int(off/ChunkBytes)]
		if s.viewPart != part.Number {
			if err := s.verifyPart(part); err != nil {
				return n, err
			}
			s.viewPart = part.Number
		}
		k := copy(dst[n:], s.scratch[off-part.Offset:part.Length])
		off += int64(k)
		n += k
	}
	return n, end
}

func (s *chunkStorage) complete(ctx context.Context) error {
	s.j.mu.Lock()
	defer s.j.mu.Unlock()
	if s.done != len(s.plan.parts) {
		return ErrSequence
	}
	return s.verify(ctx)
}

func (s *chunkStorage) inspect(ctx context.Context, validate func([]ChunkFile) error, after func() error) error {
	if err := s.complete(ctx); err != nil {
		return err
	}
	active := true
	files := make([]ChunkFile, len(s.plan.files))
	views := make([]chunkView, len(files))
	first := 0
	for i, f := range s.plan.files {
		views[i] = chunkView{ctx, s, &active, first, f.Size}
		files[i] = ChunkFile{f.Name, f.ID, f.Size, &views[i]}
		first += int((f.Size + ChunkBytes - 1) / ChunkBytes)
	}
	err := func() error {
		defer func() {
			s.j.mu.Lock()
			active = false
			s.j.mu.Unlock()
		}()
		return validate(files)
	}()
	if err != nil {
		return errors.Join(ErrReconcile, err)
	}
	for i, f := range s.plan.files {
		got := files[i]
		if got.Name != f.Name || got.ID != f.ID || got.Size != f.Size || got.Content != &views[i] {
			return ErrReconcile
		}
	}
	if after != nil {
		if err := after(); err != nil {
			return err
		}
	}
	return s.complete(ctx)
}
