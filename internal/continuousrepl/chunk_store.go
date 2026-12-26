package continuousrepl

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
)

// ChunkStore holds a fixed private file, a checksummed progress page and
// one reusable readback buffer. Never release the writer on chunk receipts.
// Only a complete, guarded application check can validate the stopped set.
type ChunkStore struct{ *chunkStorage }

type chunkStorage struct {
	j       *journal
	plan    ChunkPlan
	done    int
	scratch []byte
	// Only a verified application read may cache a one-based block
	// number here. All users of scratch hold j.mu or own a new store.
	viewPart int
}

// The version, complete manifest pin and count uniquely locate the next
// byte. The fixed payload area may contain an uncommitted partial block.
// Open verifies every committed block and never trusts the suffix.
const chunkHeader = 8 + 32 + 8 + sha256.Size

func (p ChunkPlan) header(done int) [chunkHeader]byte {
	var b [chunkHeader]byte
	copy(b[:8], "SIMMCH01")
	copy(b[8:40], p.pin[:])
	binary.BigEndian.PutUint64(b[40:48], uint64(done))
	sum := sha256.Sum256(b[:48])
	copy(b[48:], sum[:])
	return b
}

// CreateChunkStore reserves the logical file size for one immutable
// manifest in a new private directory. This is not physical allocation.
func CreateChunkStore(ctx context.Context, dir string, p ChunkPlan) (*ChunkStore, error) {
	return p.open(ctx, dir, true)
}

// OpenChunkStore resumes only a matching, complete progress page. Never
// create on an open error. Retain a torn record for reconciliation.
func OpenChunkStore(ctx context.Context, dir string, p ChunkPlan) (*ChunkStore, error) {
	return p.open(ctx, dir, false)
}

func (p ChunkPlan) open(ctx context.Context, dir string, create bool) (*ChunkStore, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.pin == [32]byte{} || len(p.files) == 0 {
		return nil, ErrCheckpoint
	}
	f, err := openExclusive(filepath.Join(dir, "chunks.bin"), create)
	if err != nil {
		return nil, err
	}
	s := &chunkStorage{j: &journal{file: f}, plan: p, scratch: make([]byte, ChunkBytes)}
	if create {
		err = f.Truncate(chunkHeader + p.total)
		if err == nil {
			page := p.header(0)
			err = s.j.writeAndSync(0, page[:], nil)
		}
	} else {
		var page [chunkHeader]byte
		err = chunkRead(f, page[:], 0)
		if err == nil {
			n := binary.BigEndian.Uint64(page[40:48])
			if n > uint64(len(p.parts)) || page != p.header(int(n)) {
				err = ErrReconcile
			} else {
				s.done = int(n)
			}
		}
	}
	if err == nil {
		err = s.verify(ctx)
	}
	if err == nil && !create {
		err = f.Sync()
	}
	if err == nil {
		err = syncDirectory(dir)
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return &ChunkStore{s}, nil
}

func (s *ChunkStore) Close() error { return s.j.Close() }

func (s *chunkStorage) failed(err error) error {
	s.j.failed = errors.Join(ErrReconcile, err)
	return s.j.failed
}

// The caller owns the open or holds j.mu. Check exact logical size even
// on a live handle. Storage faults retire the handle until a full reopen.
func (s *chunkStorage) check() error {
	if s.j.file == nil {
		return os.ErrClosed
	}
	if s.j.failed != nil {
		return s.j.failed
	}
	var page [chunkHeader]byte
	if err := chunkRead(s.j.file, page[:], 0); err != nil {
		return s.failed(err)
	}
	if page != s.plan.header(s.done) {
		return s.failed(ErrCheckpoint)
	}
	if err := checkSeedLength(s.j.file, chunkHeader+s.plan.total); err != nil {
		return s.failed(err)
	}
	return nil
}

func (s *chunkStorage) verifyPart(part chunkPart) error {
	// Fresh verification for Apply, reopen and both publication checks
	// must always hit storage. Refilling scratch invalidates a view.
	s.viewPart = 0
	buf := s.scratch[:part.Length]
	if err := chunkRead(s.j.file, buf, chunkHeader+part.start); err != nil {
		return s.failed(err)
	}
	if sha256.Sum256(buf) != part.Digest {
		return s.failed(ErrPayload)
	}
	return nil
}

func (s *chunkStorage) verify(ctx context.Context) error {
	if err := s.check(); err != nil {
		return err
	}
	for _, part := range s.plan.parts[:s.done] {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.verifyPart(part); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.check()
}

// Next reports the only new request that may be applied. A false result
// without an error means all blocks have receipts. It does not establish
// that the complete set is current or application-consistent.
func (s *ChunkStore) Next() (ChunkRequest, bool, error) {
	if s == nil || s.chunkStorage == nil {
		return ChunkRequest{}, false, ErrCheckpoint
	}
	s.j.mu.Lock()
	defer s.j.mu.Unlock()
	if err := s.check(); err != nil {
		return ChunkRequest{}, false, err
	}
	if s.done == len(s.plan.parts) {
		return ChunkRequest{}, false, nil
	}
	return s.plan.parts[s.done].ChunkRequest, true, nil
}

// Apply verifies and syncs the block and its readback before committing
// the receipt. Retry only the exact last request after a lost reply.
// Cancellation before the first write leaves the checkpoint alone. Once
// the write starts, finish the ordered commits before returning.
func (s *ChunkStore) Apply(ctx context.Context, req ChunkRequest, data []byte) error {
	if s == nil || s.chunkStorage == nil {
		return ErrCheckpoint
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	part, err := s.plan.part(req)
	if err != nil {
		return err
	}
	if len(data) != req.Length || sha256.Sum256(data) != req.Digest {
		return ErrPayload
	}
	s.j.mu.Lock()
	defer s.j.mu.Unlock()
	if err := s.check(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if req.Number == s.done {
		return s.verifyPart(part)
	}
	if req.Number != s.done+1 {
		return ErrSequence
	}
	if err := writeAt(s.j.file, data, chunkHeader+part.start); err != nil {
		return s.failed(err)
	}
	if err := s.j.file.Sync(); err != nil {
		return s.failed(err)
	}
	if err := s.verifyPart(part); err != nil {
		return err
	}
	page := s.plan.header(req.Number)
	if err := s.j.writeAndSync(0, page[:], nil); err != nil {
		return s.failed(err)
	}
	s.done = req.Number
	return s.check()
}
