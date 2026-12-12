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
	if t == nil || validate == nil {
		return ErrCheckpoint
	}
	if err := b.frozenBoundary(t, want); err != nil {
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
	return b.frozenBoundary(t, want)
}

func (b *BufferedSource) frozenBoundary(t *Target, want FrozenFixture) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, j := range []*journal{b.journal, b.input, t.journal} {
		if err := j.check(want.Tip.Stream); err != nil {
			return err
		}
		if j.state.Phase != Streaming || j.state.Pending != nil {
			return ErrPhase
		}
	}
	for _, j := range []*journal{b.journal, t.journal} {
		if !j.state.Paused || j.state.PauseGeneration != want.PauseGeneration {
			return ErrPaused
		}
	}
	if b.head() != want.Tip || b.input.state.Used != 0 || b.state.Used != 0 ||
		b.state.Deferred != nil || b.input.state.Applied != b.input.state.Captured ||
		b.input.state.Captured != b.state.Captured || b.state.Captured != b.state.Applied ||
		t.state.Applied != b.state.Applied || b.state.Tail != want.Tip.Digest ||
		t.state.Tail != want.Tip.Digest {
		return ErrSequence
	}
	if err := verifyWrite(b.fence.file, want.Tip.Digest[:], 0); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}
