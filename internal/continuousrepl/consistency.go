package continuousrepl

import (
	"crypto/sha256"
	"errors"
)

// FrozenFixture is independent evidence from a cooperative synthetic writer.
// The writer must already be stopped. A Pause alone does not stop capture.
type FrozenFixture struct {
	Tip             Position
	PauseGeneration uint64
	ImageDigest     [sha256.Size]byte
}

// InspectFrozen checks one temporary image against an independent writer
// witness and application invariant. It neither quiesces an application nor
// authorizes promotion. Its result is valid only for the observed boundary.
func (b *BufferedSource) InspectFrozen(t *Target, want FrozenFixture, validate func([]byte) error) error {
	if b == nil || t == nil || validate == nil {
		return ErrCheckpoint
	}
	check := func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		t.mu.Lock()
		defer t.mu.Unlock()
		if err := b.frozenSource(want.Tip, want.PauseGeneration); err != nil {
			return err
		}
		return t.frozenTarget(want)
	}
	return t.inspectImage(want, validate, check)
}

// CheckFrozenSource verifies the local producer chain and durable receipts.
// For separate guests, hold the writer frozen and check this source both
// before and after the remote inspection. This does not verify target bytes.
func (b *BufferedSource) CheckFrozenSource(tip Position, generation uint64) error {
	if b == nil {
		return ErrCheckpoint
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.frozenSource(tip, generation)
}

// CheckFrozenTarget compares a separately supplied receipt with the
// current paused journal under its lock. Use it again after closing for
// an independent inspection. Matching a chain authenticates neither
// the caller nor the application state reconstructed from the records.
func (t *Target) CheckFrozenTarget(tip Position, generation uint64) error {
	if t == nil || t.journal == nil {
		return ErrCheckpoint
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.journal.frozenReceipt(tip, generation)
}

// InspectFrozen checks only this target against a separately supplied,
// trusted writer witness. A successful result is local to this observation.
// Never treat a witness from the target itself as evidence of source state.
func (t *Target) InspectFrozen(want FrozenFixture, validate func([]byte) error) error {
	if t == nil || validate == nil {
		return ErrCheckpoint
	}
	return t.inspectImage(want, validate, func() error {
		return t.CheckFrozenTarget(want.Tip, want.PauseGeneration)
	})
}

func (t *Target) inspectImage(want FrozenFixture, validate func([]byte) error, check func() error) error {
	if err := check(); err != nil {
		return err
	}
	image, tip, err := t.FixtureImage()
	if err != nil {
		return err
	}
	if tip != want.Tip || sha256.Sum256(image) != want.ImageDigest {
		return ErrReconcile
	}
	// The independent validator must not hold journal locks. Capture and
	// pause generation can change during a long check, so test them again.
	if err = validate(image); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	if sha256.Sum256(image) != want.ImageDigest {
		return ErrReconcile
	}
	return check()
}

// Caller holds the owning source or target lock.
func (j *journal) frozenReceipt(tip Position, generation uint64) error {
	if err := j.check(tip.Stream); err != nil {
		return err
	}
	s := j.state
	if s.Phase != Streaming || s.Pending != nil {
		return ErrPhase
	}
	if !s.Paused || s.PauseGeneration != generation {
		return ErrPaused
	}
	if tip.Cursor < s.ID.Seed.Cursor || s.Applied != tip.Cursor-s.ID.Seed.Cursor ||
		s.Applied != s.Captured || s.Tail != tip.Digest {
		return ErrSequence
	}
	return nil
}

func (t *Target) frozenTarget(want FrozenFixture) error {
	return t.journal.frozenReceipt(want.Tip, want.PauseGeneration)
}

func (b *BufferedSource) frozenSource(tip Position, generation uint64) error {
	if err := b.journal.frozenReceipt(tip, generation); err != nil {
		return err
	}
	if err := b.input.check(tip.Stream); err != nil {
		return err
	}
	if b.input.state.Phase != Streaming || b.input.state.Pending != nil {
		return ErrPhase
	}
	if b.head() != tip || b.input.state.Used != 0 || b.state.Used != 0 ||
		b.state.Deferred != nil || b.input.state.Applied != b.input.state.Captured ||
		b.input.state.Captured != b.state.Captured {
		return ErrSequence
	}
	if err := verifyWrite(b.fence.file, tip.Digest[:], 0); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}
