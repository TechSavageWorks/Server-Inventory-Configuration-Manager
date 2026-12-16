package continuousrepl

import (
	"bytes"
	"context"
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
	var state [2]seedStage
	for i, m := range s.group.members {
		p, err := checkSeedStage(m.Tip, sources[i], targets[i])
		if err != nil {
			return err
		}
		state[i] = p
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

func checkSeedStage(tip Position, q *BufferedSource, t *Target) (seedStage, error) {
	if q == nil || q.sourceQueue == nil || q.journal == nil || q.input == nil || q.fence == nil ||
		t == nil || t.journal == nil {
		return seedStage{}, ErrCheckpoint
	}
	head, err := q.InputHead()
	if err != nil {
		return seedStage{}, err
	}
	if head != tip {
		return seedStage{}, ErrSequence
	}
	read := func(j *journal) (diskState, error) {
		j.mu.Lock()
		defer j.mu.Unlock()
		if err := j.check(tip.Stream); err != nil {
			return diskState{}, err
		}
		s := j.state
		if s.Pending != nil || s.Deferred != nil || s.Captured != 0 || s.Applied != 0 ||
			s.Used != 0 || s.Tail != tip.Digest {
			return diskState{}, ErrSequence
		}
		if s.PauseGeneration > 1 || s.Paused && s.Phase != Streaming {
			return diskState{}, ErrPaused
		}
		if j == t.journal && s.Phase == Streaming {
			if err := j.verifySeed(); err != nil {
				return diskState{}, err
			}
		}
		return s, nil
	}
	src, err := read(q.journal)
	if err != nil {
		return seedStage{}, err
	}
	dst, err := read(t.journal)
	if err != nil {
		return seedStage{}, err
	}
	if src.Phase == Streaming && dst.Phase != Streaming || dst.Paused && !src.Paused {
		return seedStage{}, ErrReconcile
	}
	return seedStage{src.Phase, dst.Phase}, nil
}
