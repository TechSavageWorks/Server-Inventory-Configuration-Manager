package continuousrepl

import (
	"crypto/sha256"
	"errors"
)

// FrozenGroup holds a private copy of the complete, ordered membership
// supplied by the frozen writer. The caller must obtain this list and
// each digest independently of the receiver. Keep the writer frozen
// until the final source check. Inspection never authorizes promotion.
type FrozenGroup struct {
	members []FrozenFixture
}

// NewFrozenGroup binds at least two distinct volumes of a single job,
// seed epoch and Pause generation. Positions are local to each volume.
func NewFrozenGroup(expected []FrozenFixture) (FrozenGroup, error) {
	if len(expected) < 2 {
		return FrozenGroup{}, ErrCheckpoint
	}
	members := append([]FrozenFixture(nil), expected...)
	for _, member := range members {
		tip := member.Tip
		if err := tip.Stream.validate(); err != nil {
			return FrozenGroup{}, err
		}
		if tip.Cursor < tip.Stream.Seed.Cursor || tip.Digest == [32]byte{} || member.ImageDigest == [32]byte{} {
			return FrozenGroup{}, ErrCheckpoint
		}
	}
	first := members[0]
	seen := make(map[string]bool, len(members))
	for _, member := range members {
		id := member.Tip.Stream
		if id.Job != first.Tip.Stream.Job || seen[id.Volume] {
			return FrozenGroup{}, ErrStream
		}
		seen[id.Volume] = true
		if id.Epoch != first.Tip.Stream.Epoch {
			return FrozenGroup{}, ErrEpoch
		}
		if member.PauseGeneration != first.PauseGeneration {
			return FrozenGroup{}, ErrPaused
		}
	}
	if first.PauseGeneration == 0 {
		return FrozenGroup{}, ErrPaused
	}
	return FrozenGroup{members: members}, nil
}

// Recheck the preceding members in reverse order. On the same open
// handles a captured position cannot rewind, Resume consumes a new
// generation and a closed handle cannot recover. Thus the last forward
// observation is bracketed by matching checks of every other member.
// No check holds a journal lock while acquiring another.
func (g FrozenGroup) bracket(count int, check func(int, FrozenFixture) error) error {
	if count < 2 || count != len(g.members) {
		return ErrCheckpoint
	}
	for i, m := range g.members {
		if err := check(i, m); err != nil {
			return err
		}
	}
	for i := count - 2; i >= 0; i-- {
		if err := check(i, g.members[i]); err != nil {
			return err
		}
	}
	return nil
}

// CheckSources checks durable capture, delivery and confirmation on
// every member. Across guests run it before and after InspectTargets.
func (g FrozenGroup) CheckSources(sources []*BufferedSource) error {
	return g.bracket(len(sources), func(i int, m FrozenFixture) error {
		s := sources[i]
		if s == nil || s.sourceQueue == nil || s.journal == nil || s.input == nil || s.fence == nil {
			return ErrCheckpoint
		}
		return s.CheckFrozenSource(m.Tip, m.PauseGeneration)
	})
}

// CheckTargets validates paused receipts only. In particular, this
// check alone cannot establish application consistency.
func (g FrozenGroup) CheckTargets(targets []*Target) error {
	return g.bracket(len(targets), func(i int, m FrozenFixture) error {
		return targets[i].CheckFrozenTarget(m.Tip, m.PauseGeneration)
	})
}

// Enforce the existing two-image memory budget across the entire
// synthetic group. Larger streams can still check their receipts.
func (g FrozenGroup) imageBudget() error {
	remaining := int64(2 * maxFixtureImage)
	for _, m := range g.members {
		size := m.Tip.Stream.Seed.Bytes
		if size > maxFixtureImage || size > remaining {
			return ErrSeed
		}
		remaining -= size
	}
	return nil
}

// InspectTargets requires a read-only cross-volume application check.
// Only the fixture bytes are materialized. The validator runs outside
// all journal locks and must finish using the images before it returns.
func (g FrozenGroup) InspectTargets(targets []*Target, validate func([][]byte) error) error {
	if validate == nil || len(targets) != len(g.members) {
		return ErrCheckpoint
	}
	// A callback can still access its caller's slices. Retain the same
	// handles and original image headers for the post-validation checks.
	targets = append([]*Target(nil), targets...)
	if err := g.CheckTargets(targets); err != nil {
		return err
	}
	if err := g.imageBudget(); err != nil {
		return err
	}
	images := make([][]byte, len(g.members))
	for i, m := range g.members {
		image, tip, err := targets[i].FixtureImage()
		if err != nil {
			return err
		}
		if tip != m.Tip || sha256.Sum256(image) != m.ImageDigest {
			return ErrReconcile
		}
		images[i] = image
	}
	views := append([][]byte(nil), images...)
	if err := validate(views); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	for i, image := range images {
		if len(views[i]) != len(image) || len(image) != 0 && &views[i][0] != &image[0] ||
			sha256.Sum256(image) != g.members[i].ImageDigest {
			return ErrReconcile
		}
	}
	return g.CheckTargets(targets)
}

// Inspect checks both sides when they are available to one supervisor.
// All source confirmations must still hold after the application check.
func (g FrozenGroup) Inspect(sources []*BufferedSource, targets []*Target, validate func([][]byte) error) error {
	if validate == nil || len(sources) != len(g.members) || len(targets) != len(g.members) {
		return ErrCheckpoint
	}
	sources = append([]*BufferedSource(nil), sources...)
	if err := g.CheckSources(sources); err != nil {
		return err
	}
	if err := g.InspectTargets(targets, validate); err != nil {
		return err
	}
	return g.CheckSources(sources)
}
