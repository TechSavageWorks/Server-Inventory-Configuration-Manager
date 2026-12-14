package continuousrepl

// FrozenPair is a fixed, ordered two-volume witness from one cooperative
// writer. Both baselines belong to the same job and seed epoch. Each volume
// retains its own cursor, chain and image digest. The writer must remain
// frozen across the source checks and the entire target inspection.
type FrozenPair [2]FrozenFixture

// CheckSources verifies that both durable capture heads have been fully
// delivered and confirmed. Across guests call it before and after the
// receiver checks, using the same independently held pair.
func (p FrozenPair) CheckSources(sources [2]*BufferedSource) error {
	g, err := NewFrozenGroup(p[:])
	if err != nil {
		return err
	}
	return g.CheckSources(sources[:])
}

// CheckTargets checks only the two paused receipts. It does not verify
// image bytes, application consistency, or source confirmation.
func (p FrozenPair) CheckTargets(targets [2]*Target) error {
	g, err := NewFrozenGroup(p[:])
	if err != nil {
		return err
	}
	return g.CheckTargets(targets[:])
}

// InspectTargets verifies an independently supplied writer witness and
// requires a cross-volume application check. Both images are private
// reconstructions. No journal lock is held across the callback, and no
// cursor, Pause state or promotion decision is changed by inspection.
func (p FrozenPair) InspectTargets(targets [2]*Target, validate func([2][]byte) error) error {
	if validate == nil {
		return ErrCheckpoint
	}
	g, err := NewFrozenGroup(p[:])
	if err != nil {
		return err
	}
	return g.InspectTargets(targets[:], func(images [][]byte) error {
		return validate([2][]byte{images[0], images[1]})
	})
}
