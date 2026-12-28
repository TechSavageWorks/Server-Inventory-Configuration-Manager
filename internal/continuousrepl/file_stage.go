package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"io"
)

// Stage installs a prepared pair of seeds, or resumes the same installation
// after reopening. Allocate fresh private journals for both streams first.
// Keep earlier journals and partial allocations as evidence. Never create
// on open failure. Give one supervisor exclusive use of the new pairs and
// keep the writer stopped. Cancellation is checked between durable steps.
// Stage does not publish anything.
func (a *FileAuthority) Stage(ctx context.Context, s FileSet, sources []*BufferedSource, targets []*Target) error {
	if a == nil || s.pin == [32]byte{} || len(sources) != 2 || len(targets) != 2 {
		return ErrCheckpoint
	}
	sources = append([]*BufferedSource(nil), sources...)
	targets = append([]*Target(nil), targets...)
	if err := ctx.Err(); err != nil {
		return err
	}
	w := a.witness
	prepared := a.word(filePrepared, s.pin, [16]byte{})
	if err := w.compare(prepared, nil); err != nil {
		return err
	}
	// Check every identity and the allowed restart order before touching
	// either pair. A confirmed source needs a confirmed target. Pause the
	// source first. No ordinary records belong to these new seed pairs.
	state, err := s.checkSeedPairs(sources, targets)
	if err != nil {
		return err
	}
	for i, m := range s.group.members {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := m.Tip.Stream
		q, t := sources[i], targets[i]
		if state[i].source == Seeding {
			var receipt SeedReceipt
			var err error
			if state[i].target == Seeding {
				receipt, err = t.InstallSeed(id, bytes.NewReader(s.images[i]))
			} else {
				receipt, err = t.SeedReceipt()
			}
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := q.ConfirmSeed(receipt); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := q.SetPaused(id, m.PauseGeneration, true); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := t.SetPaused(id, m.PauseGeneration, true); err != nil {
			return err
		}
	}
	if _, err := s.checkSeedPairs(sources, targets); err != nil {
		return err
	}
	if err := s.group.CheckSources(sources); err != nil {
		return err
	}
	if err := s.group.CheckTargets(targets); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return w.compare(prepared, nil)
}

type seedStage struct {
	source, target Phase
}

// checkSeedPairs checks the stored state even on handles that have already
// been opened. An earlier receipt cannot attest to a later storage read.
func (s FileSet) checkSeedPairs(sources []*BufferedSource, targets []*Target) ([2]seedStage, error) {
	var state [2]seedStage
	for i, m := range s.group.members {
		p, err := checkSeedStage(m.Tip, sources[i], targets[i])
		if err != nil {
			return state, err
		}
		state[i] = p
	}
	return state, nil
}

// Read across the expected end of each nonempty fixture file. A matching
// prefix alone cannot exclude a truncated ring or unaccounted trailing bytes.
func checkSeedLength(f io.ReaderAt, size int64) error {
	var tail [2]byte
	n, err := f.ReadAt(tail[:], size-1)
	if n != 1 || err != io.EOF {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}

// The caller holds the owning source or target lock. Compare the exact
// checksummed page before advancing or relying on the cached checkpoint.
// Storage uncertainty retires the handle until a full reopen.
func (j *journal) checkSeedPage(tip Position) error {
	if err := j.check(tip.Stream); err != nil {
		return err
	}
	s := j.state
	if s.Pending != nil || s.Deferred != nil || s.Captured != 0 || s.Applied != 0 ||
		s.Used != 0 || s.Tail != tip.Digest {
		return ErrSequence
	}
	if s.PauseGeneration > 1 || s.Paused && s.Phase != Streaming {
		return ErrPaused
	}
	page, err := s.page()
	if err == nil {
		err = verifyWrite(j.file, page, 0)
	}
	if err == nil {
		err = checkSeedLength(j.file, s.initialSize())
	}
	if err != nil {
		j.failed = errors.Join(ErrReconcile, err)
	}
	return j.failed
}

func (q *BufferedSource) checkSeedSource(tip Position) (diskState, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.journal.checkSeedPage(tip); err != nil {
		return diskState{}, err
	}
	if err := q.input.checkSeedPage(tip); err != nil {
		return diskState{}, err
	}
	if q.head() != tip {
		return diskState{}, ErrSequence
	}
	err := verifyWrite(q.fence.file, tip.Digest[:], 0)
	if err == nil {
		err = checkSeedLength(q.fence.file, int64(len(tip.Digest)))
	}
	if err != nil {
		q.failed = errors.Join(ErrReconcile, err)
		return diskState{}, q.failed
	}
	return q.state, nil
}

func checkSeedStage(tip Position, q *BufferedSource, t *Target) (seedStage, error) {
	if q == nil || q.sourceQueue == nil || q.journal == nil || q.input == nil || q.fence == nil ||
		t == nil || t.journal == nil {
		return seedStage{}, ErrCheckpoint
	}
	src, err := q.checkSeedSource(tip)
	if err != nil {
		return seedStage{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.checkSeedPage(tip); err != nil {
		return seedStage{}, err
	}
	dst := t.state
	if src.Phase == Streaming && dst.Phase != Streaming || dst.Paused && !src.Paused {
		return seedStage{}, ErrReconcile
	}
	// Only a still-seeding target may contain a partial copy.
	if dst.Phase == Streaming {
		if err := t.verifySeed(); err != nil {
			t.failed = err
			return seedStage{}, err
		}
	}
	return seedStage{src.Phase, dst.Phase}, nil
}
