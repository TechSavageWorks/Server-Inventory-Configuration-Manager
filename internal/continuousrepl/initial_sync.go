package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
)

// InitialSync joins three existing private fixtures for one cooperative
// epoch. The writer takes the immutable baseline and absolute cursor
// together, retains its own trace separately and appends every subsequent
// change to Writer. Replay into Source can run while the seed is copied.
// Keep one seed owner. Begin delivery only after CopySeed succeeds.
type InitialSync struct {
	Writer *RetentionLog
	Source *BufferedSource
	Target *Target
}

func (s InitialSync) valid() bool {
	return s.Writer != nil && s.Writer.log != nil && s.Source != nil && s.Source.sourceQueue != nil &&
		s.Source.journal != nil && s.Source.input != nil && s.Source.fence != nil && s.Target != nil && s.Target.journal != nil
}

// Check the stored checkpoint and exact extent, including on an open
// handle. An intact memory checkpoint can outlive an incomplete file.
// The caller holds the owner lock. Never use this for a pending append.
func initialPage(j *journal) error {
	if j.state.Pending != nil {
		return ErrPhase
	}
	page, err := j.state.page()
	if err != nil {
		return err
	}
	var actual [headerSize]byte
	if err := chunkRead(j.file, actual[:], 0); err != nil || !bytes.Equal(actual[:], page) {
		return errors.Join(ErrReconcile, err)
	}
	size := j.state.initialSize()
	if j.state.Role == targetRole {
		size += j.state.Used
	}
	return checkSeedLength(j.file, size)
}

// Both source rings and the independent capture head share b.mu.
func initialSourcePages(b *BufferedSource) error {
	if err := b.input.check(b.state.ID); err != nil {
		return err
	}
	if err := initialPage(b.journal); err != nil {
		return err
	}
	if err := initialPage(b.input); err != nil {
		return err
	}
	tip := b.head()
	if err := verifyWrite(b.fence.file, tip.Digest[:], 0); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	return checkSeedLength(b.fence.file, int64(len(tip.Digest)))
}

// Check one component at a time so retention and capture can continue
// while installing the immutable baseline. Recheck before confirmation.
func (s InitialSync) seedPhases(id Stream) (Phase, Phase, error) {
	checkWriter := func() error {
		j := s.Writer.log
		j.mu.Lock()
		defer j.mu.Unlock()
		if err := j.streaming(id); err != nil {
			return err
		}
		if _, err := ringBacklog(j.state); err != nil {
			return err
		}
		return initialPage(j)
	}
	if err := checkWriter(); err != nil {
		return "", "", err
	}
	phase := func(j *journal) (Phase, error) {
		j.mu.Lock()
		defer j.mu.Unlock()
		if err := j.check(id); err != nil {
			return "", err
		}
		if j.state.Paused {
			return "", ErrPaused
		}
		if j.state.Applied != 0 || j.state.Pending != nil {
			return "", ErrPhase
		}
		if j == s.Source.journal {
			return j.state.Phase, initialSourcePages(s.Source)
		}
		return j.state.Phase, initialPage(j)
	}
	src, err := phase(s.Source.journal)
	if err != nil {
		return "", "", err
	}
	dst, err := phase(s.Target.journal)
	return src, dst, err
}

// CopySeed retries an incomplete transfer from byte zero. If the target
// already committed the seed, reverify it and recover its exact receipt.
// A repeated call may omit snapshot in that case. This grants no writer
// access and makes no claim about whether capture has caught up.
func (s InitialSync) CopySeed(ctx context.Context, id Stream, snapshot io.Reader) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.valid() {
		return ErrCheckpoint
	}
	if err := id.validate(); err != nil {
		return err
	}
	if id.Seed.Bytes > maxFixtureImage {
		return ErrBudget
	}
	src, dst, err := s.seedPhases(id)
	if err != nil {
		return err
	}
	var receipt SeedReceipt
	switch dst {
	case Seeding:
		if src != Seeding {
			return ErrReconcile
		}
		if snapshot == nil {
			return ErrSeed
		}
		receipt, err = s.Target.InstallSeed(id, seedInput{ctx, snapshot})
	case Streaming:
		receipt, err = s.Target.SeedReceipt()
	default:
		return ErrPhase
	}
	if err != nil {
		return err
	}
	if _, dst, err = s.seedPhases(id); err != nil {
		return err
	}
	if dst != Streaming {
		return ErrReconcile
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return s.Source.ConfirmSeed(receipt)
}

// Cancellation is observed between reads. A blocked provider must arrange
// its own interruption. Reopen after any uncertain write or sync.
type seedInput struct {
	ctx context.Context
	r   io.Reader
}

func (s seedInput) Read(dst []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.Read(dst)
}

// InspectStopped requires a trusted frozen boundary and the independent
// writer's immutable trace from the original seed, including overwritten
// writes. Keep the writer stopped and retain that evidence through both
// checks. Neither the source nor the receiver may supply the witness.
// An interrupted or saturated producer that lost data must report loss.
func (s InitialSync) InspectStopped(ctx context.Context, want FrozenFixture, trace FixtureTrace, validate func([]byte) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.valid() || validate == nil {
		return ErrCheckpoint
	}
	if err := s.stoppedHistory(ctx, want, trace); err != nil {
		return err
	}
	if err := s.Source.InspectFrozen(s.Target, want, validate); err != nil {
		return err
	}
	return s.stoppedHistory(ctx, want, trace)
}

// Check the writer, stored history and durable source confirmations at
// one observation. Callers bind the handles and check the application
// images between two observations. The writer must remain stopped.
func (s InitialSync) stoppedHistory(ctx context.Context, want FrozenFixture, trace FixtureTrace) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := want.Tip.Stream
	if err := id.validate(); err != nil {
		return err
	}
	if id.Seed.Bytes > maxFixtureImage {
		return ErrBudget
	}
	if trace.From != id.Boundary() || int64(len(trace.Image)) != id.Seed.Bytes || sha256.Sum256(trace.Image) != id.Seed.Digest {
		return ErrSeed
	}
	if want.Tip.Cursor < trace.From.Cursor || want.Tip.Cursor-trace.From.Cursor != uint64(len(trace.Changes)) {
		return ErrSequence
	}
	if err := s.releasedThrough(want.Tip); err != nil {
		return err
	}
	if err := s.checkTrace(ctx, want, trace); err != nil {
		return err
	}
	if err := s.checkSource(want); err != nil {
		return err
	}
	return s.releasedThrough(want.Tip)
}

func (s InitialSync) checkSource(want FrozenFixture) error {
	b := s.Source
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.frozenSource(want.Tip, want.PauseGeneration); err != nil {
		return err
	}
	return initialSourcePages(b)
}

func (s InitialSync) releasedThrough(tip Position) error {
	j := s.Writer.log
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.streaming(tip.Stream); err != nil {
		return err
	}
	v := j.state
	if v.Pending != nil || v.Used != 0 || v.Applied != v.Captured || retentionHead(v) != tip || v.Before != tip.Digest {
		return ErrReconcile
	}
	return initialPage(j)
}

// InspectFrozen reconstructs and checks the application image. Verify the
// actual ordered frames too. Final byte equality alone misses overwritten
// or compensating changes. No user callback runs under the target lock.
func (s InitialSync) checkTrace(ctx context.Context, want FrozenFixture, trace FixtureTrace) error {
	t := s.Target
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.frozenTarget(want); err != nil {
		return err
	}
	if err := initialPage(t.journal); err != nil {
		return err
	}
	if err := t.verifySeed(); err != nil {
		return err
	}
	if sha256.Sum256(trace.Image) != want.Tip.Stream.Seed.Digest {
		return ErrSeed
	}
	tip := trace.From
	_, n, err := t.scan(t.state.Captured, func(r Record) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		change := trace.Changes[r.Sequence-1]
		if !bytes.Equal(change, r.Payload) {
			return ErrSequence
		}
		next, err := tip.Advance(change)
		if err != nil {
			return err
		}
		tip = next
		return nil
	})
	if err != nil {
		return err
	}
	if tip != want.Tip || n != t.state.Used {
		return ErrSequence
	}
	return ctx.Err()
}
