package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
)

// The last retired pair survives a complete generation. Only automatic
// synthetic switches authorize later reuse. A manual switch leaves this
// empty, so it can never implicitly opt an existing fixture into cleanup.
type retirement struct {
	Previous string
	Receipt  string
	Files    [4]string
}

var retiredNames = [...]string{"source.crq", "capture.crq", "capture.head", "target.crq"}

const reclaiming = allocated + 1

func (c selection) activeLimits() SlotLimits {
	if c.slot() == OriginalSlot {
		return c.OriginalLimits
	}
	return c.ReplacementLimits
}

// RollIfFull is for the synchronous synthetic owner only. Close all pair
// handles first and retry after reopening on uncertain I/O. The return
// value is the active identity, even when no rollover is needed.
func (s *EpochSelector) RollIfFull() (Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return Stream{}, err
	}
	c := s.choice
	if c.Generation == math.MaxUint64 || c.Generation > 0 && c.Retired == (retirement{}) {
		return Stream{}, ErrPhase
	}
	if err := s.confirm(c); err != nil {
		return Stream{}, err
	}
	limits := c.activeLimits()
	q, t, err := s.open()
	if err != nil {
		return Stream{}, err
	}
	next, image, err := rolloverImage(q, t)
	if err == nil && image != nil {
		err = c.Original.replacement(next)
		if err == nil {
			err = c.checkBudget(&limits)
		}
		if err == nil && c.Generation > 0 {
			err = s.prepareSpare(allocationPlan{next, limits})
		}
	}
	if err = errors.Join(err, q.Close(), t.Close()); err != nil {
		return Stream{}, err
	}
	if image == nil {
		return c.Active, nil
	}
	if err = s.stage(next, limits, bytes.NewReader(image)); err != nil {
		return Stream{}, err
	}
	if err = s.switchTo(next, true); err != nil {
		return Stream{}, err
	}
	return next, nil
}

func rolloverImage(q *BufferedSource, t *Target) (Stream, []byte, error) {
	if q.state.Paused || t.state.Paused {
		return Stream{}, nil, ErrPaused
	}
	if q.state.Pending != nil || t.state.Pending != nil {
		return Stream{}, nil, ErrPhase
	}
	// A lost receipt can leave the next *new* frame behind duplicates.
	// An offset patch needs four offset bytes and at least one data byte.
	free := t.state.Capacity - t.state.Used
	if free >= frameHeader+5 {
		if t.state.Applied == q.state.Captured {
			return Stream{}, nil, nil
		}
		r, _, err := q.prefix(t.state.Applied + 1)
		if err != nil || int64(frameHeader+len(r.Payload)) <= free {
			return Stream{}, nil, err
		}
	}
	if q.head().Cursor == q.state.ID.Seed.Cursor {
		return Stream{}, nil, ErrTargetFull
	}
	image, err := syntheticImage(q, t)
	if err != nil {
		return Stream{}, nil, err
	}
	next := q.state.ID
	next.Seed = Seed{Cursor: q.head().Cursor, Bytes: int64(len(image)), Digest: sha256.Sum256(image)}
	// Bind the new identity to the previous epoch and exact boundary.
	// A restart derives the same plan without creating a third copy.
	sum := next.genesis()
	next.Epoch = hex.EncodeToString(sum[:16])
	return next, image, q.state.ID.replacement(next)
}

func fingerprint(r io.ReaderAt, size int64) (string, error) {
	h := sha256.New()
	if _, err := io.CopyN(h, io.NewSectionReader(r, 0, size), size); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *EpochSelector) retirement(q *BufferedSource, t *Target) (retirement, error) {
	got, err := s.readAllocation()
	if err != nil {
		return retirement{}, err
	}
	prev := s.choice.Active.genesis()
	r := retirement{Previous: hex.EncodeToString(prev[:]), Receipt: hex.EncodeToString(got[:])}
	for i, file := range []struct {
		r io.ReaderAt
		n int64
	}{
		{q.file, headerSize + q.state.Capacity},
		{q.input.file, headerSize + q.input.state.Capacity},
		{q.fence.file, sha256.Size},
		{t.file, t.state.dataOffset() + t.state.Used},
	} {
		r.Files[i], err = fingerprint(file.r, file.n)
		if err != nil {
			return retirement{}, err
		}
	}
	return r, nil
}

// Called under the selector and active pair locks. Before unlinking, require
// the exact retired file set. The durable reclaim receipt permits only a
// missing prefix in the ordered removal list after an interruption.
func (s *EpochSelector) prepareSpare(plan allocationPlan) error {
	got, err := s.readAllocation()
	if err != nil {
		return err
	}
	old := s.choice.Retired
	start := hex.EncodeToString(got[:]) == old.Receipt
	if !start && got != s.receipt(plan, reclaiming) {
		// Allocation may already have begun. Its own receipt must match.
		if got[0] < planned || got[0] > allocated || got != s.receipt(plan, got[0]) {
			return ErrReconcile
		}
		return nil
	}
	dir := filepath.Join(s.dir, s.choice.spare())
	prefix, err := validateRetired(dir, old)
	if err != nil {
		return err
	}
	if start {
		if prefix != 0 {
			return ErrReconcile
		}
		if err = s.recordAllocation(plan, reclaiming); err != nil {
			return err
		}
	} else if err = syncDirectory(s.dir); err != nil {
		return err
	}
	if prefix <= len(retiredNames) {
		for _, name := range retiredNames[prefix:] {
			if err = s.remove(filepath.Join(dir, name)); err != nil {
				return err
			}
			if err = syncDirectory(dir); err != nil {
				return err
			}
		}
		if err = s.remove(dir); err != nil {
			return err
		}
	}
	if err = syncDirectory(s.dir); err != nil {
		return err
	}
	return s.recordAllocation(plan, planned)
}

func validateRetired(dir string, old retirement) (int, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return len(retiredNames) + 1, nil
	}
	if err != nil || !info.IsDir() {
		return 0, errors.Join(ErrReconcile, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	n := len(retiredNames) - len(entries)
	if n < 0 {
		return 0, ErrReconcile
	}
	for i := n; i < len(retiredNames); i++ {
		path := filepath.Join(dir, retiredNames[i])
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return 0, errors.Join(ErrReconcile, err)
		}
		f, err := openExclusive(path, false)
		if err != nil {
			return 0, err
		}
		sum, err := fingerprint(f, info.Size())
		if err = errors.Join(err, f.Close()); err != nil || sum != old.Files[i] {
			return 0, errors.Join(ErrReconcile, err)
		}
	}
	return n, nil
}
