package continuousrepl

import (
	"crypto/sha256"
	"errors"
)

// FrozenPair is a fixed, ordered two-volume witness from one cooperative
// writer. Both baselines belong to the same job and seed epoch. Each volume
// retains its own cursor, chain and image digest. The writer must remain
// frozen across the source checks and the entire target inspection.
type FrozenPair [2]FrozenFixture

func (p FrozenPair) valid() error {
	a, b := p[0].Tip.Stream, p[1].Tip.Stream
	for _, m := range p {
		if err := m.Tip.Stream.validate(); err != nil {
			return err
		}
		if m.Tip.Cursor < m.Tip.Stream.Seed.Cursor || m.Tip.Digest == [32]byte{} || m.ImageDigest == [32]byte{} {
			return ErrCheckpoint
		}
	}
	if a.Job != b.Job || a.Volume == b.Volume {
		return ErrStream
	}
	if a.Epoch != b.Epoch {
		return ErrEpoch
	}
	if p[0].PauseGeneration == 0 || p[0].PauseGeneration != p[1].PauseGeneration {
		return ErrPaused
	}
	return nil
}

// Bracket the second observation with two checks of the first. On these
// open journals a changed chain cannot rewind, a Resume consumes a new
// generation, and a closed or failed handle cannot recover in place.
// Thus both checks hold at the middle observation without taking locks
// in an order controlled by the caller.
func (p FrozenPair) bracket(check func(int, FrozenFixture) error) error {
	if err := p.valid(); err != nil {
		return err
	}
	for _, i := range [...]int{0, 1, 0} {
		if err := check(i, p[i]); err != nil {
			return err
		}
	}
	return nil
}

// CheckSources verifies that both durable capture heads have been fully
// delivered and confirmed. Across guests call it before and after the
// receiver checks, using the same independently held pair.
func (p FrozenPair) CheckSources(sources [2]*BufferedSource) error {
	return p.bracket(func(i int, m FrozenFixture) error {
		s := sources[i]
		if s == nil || s.sourceQueue == nil || s.journal == nil || s.input == nil || s.fence == nil {
			return ErrCheckpoint
		}
		return s.CheckFrozenSource(m.Tip, m.PauseGeneration)
	})
}

// CheckTargets checks only the two paused receipts. It does not verify
// image bytes, application consistency, or source confirmation.
func (p FrozenPair) CheckTargets(targets [2]*Target) error {
	return p.bracket(func(i int, m FrozenFixture) error {
		return targets[i].CheckFrozenTarget(m.Tip, m.PauseGeneration)
	})
}

// InspectTargets verifies an independently supplied writer witness and
// requires a cross-volume application check. Both images are private
// reconstructions. No journal lock is held across the callback, and no
// cursor, Pause state or promotion decision is changed by inspection.
func (p FrozenPair) InspectTargets(targets [2]*Target, validate func([2][]byte) error) error {
	if validate == nil {
		return ErrCheckpoint
	}
	if err := p.CheckTargets(targets); err != nil {
		return err
	}
	var images [2][]byte
	for i, m := range p {
		image, tip, err := targets[i].FixtureImage()
		if err != nil {
			return err
		}
		if tip != m.Tip || sha256.Sum256(image) != m.ImageDigest {
			return ErrReconcile
		}
		images[i] = image
	}
	if err := validate(images); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	for i, m := range p {
		if sha256.Sum256(images[i]) != m.ImageDigest {
			return ErrReconcile
		}
	}
	return p.CheckTargets(targets)
}
