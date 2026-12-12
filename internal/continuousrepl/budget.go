package continuousrepl

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var ErrBudget = errors.New("replication fixture storage budget exceeded")

// SlotLimits are frame bytes, including frame headers, for one buffered pair.
// Reserve the entire history even when the target currently holds only a seed.
type SlotLimits struct {
	Queue, Input, History int64
}

func limitsOf(q *BufferedSource, t *Target) SlotLimits {
	return SlotLimits{q.state.Capacity, q.input.state.Capacity, t.state.Capacity}
}

func (l SlotLimits) bytes(seed int64) (int64, error) {
	for _, n := range []int64{l.Queue, l.Input, l.History} {
		if n <= frameHeader || n > maxCapacity {
			return 0, ErrCheckpoint
		}
	}
	if seed < 0 || seed > maxCapacity {
		return 0, ErrSeed
	}
	// Each of the four variable amounts is at most 1 TiB. Even two
	// complete slots plus all fixed metadata fit in an int64.
	return 3*headerSize + sha256.Size + seed + l.Queue + l.Input + l.History, nil
}

// Include both selector pages during replacement and the lock commitment.
// The required seed lengths are identical in the two synthetic epochs.
const selectorBytes = 2*headerSize + sha256.Size

func (c selection) checkBudget(replacement *SlotLimits) error {
	n, err := c.OriginalLimits.bytes(c.Original.Seed.Bytes)
	if err != nil {
		return err
	}
	n += selectorBytes
	if replacement != nil {
		extra, err := replacement.bytes(c.Original.Seed.Bytes)
		if err != nil {
			return err
		}
		n += extra
	}
	if n > c.Budget {
		return fmt.Errorf("%w: need %d bytes, limit %d", ErrBudget, n, c.Budget)
	}
	return nil
}

// Stage admits a replacement before creating files or reading the supplied
// snapshot. The caller supplies a previously measured, frozen fixture. Close
// active handles first. The reader must not call back into the selector.
// Staging never selects the replacement. Retry an interrupted seed with the
// same identity and capacities, starting at byte zero.
func (s *EpochSelector) Stage(next Stream, limits SlotLimits, snapshot io.Reader) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.check(); err != nil {
		return err
	}
	if s.choice.slot() != OriginalSlot {
		return ErrPhase
	}
	if err = s.choice.Original.replacement(next); err != nil {
		return err
	}
	if err = s.choice.checkBudget(&limits); err != nil {
		return err
	}
	if snapshot == nil {
		return ErrSeed
	}
	q, t, err := s.openOriginal(next)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close(), t.Close()) }()

	dir := filepath.Join(s.dir, ReplacementSlot)
	fresh, dst, err := s.stageSlot(dir, next, limits)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, fresh.Close(), dst.Close()) }()
	if limitsOf(fresh, dst) != limits {
		return ErrCheckpoint
	}
	if err = checkFresh(fresh, dst); err != nil {
		return err
	}
	var proof SeedReceipt
	if dst.state.Phase == Seeding {
		proof, err = dst.InstallSeed(next, snapshot)
	} else {
		proof, err = dst.SeedReceipt()
	}
	if err != nil {
		return err
	}
	return fresh.ConfirmSeed(proof)
}

func (s *EpochSelector) stageSlot(dir string, next Stream, limits SlotLimits) (*BufferedSource, *Target, error) {
	if err := os.Mkdir(dir, 0700); err != nil {
		if errors.Is(err, os.ErrExist) {
			// Never fill in a missing journal on retry.
			return openSlot(dir, next)
		}
		return nil, nil, err
	}
	if err := syncDirectory(s.dir); err != nil {
		return nil, nil, err
	}
	q, err := CreateBufferedSource(dir, next, limits.Queue, limits.Input)
	if err != nil {
		return nil, nil, err
	}
	t, err := CreateTarget(dir, next, limits.History)
	if err != nil {
		return nil, nil, errors.Join(err, q.Close())
	}
	return q, t, nil
}

func checkFresh(q *BufferedSource, t *Target) error {
	if q.state.Paused || t.state.Paused {
		return ErrPaused
	}
	if q.input.state.Captured != 0 || q.state.Captured != 0 || t.state.Captured != 0 ||
		q.state.Pending != nil || t.state.Pending != nil || q.state.Deferred != nil {
		return ErrPhase
	}
	return nil
}
