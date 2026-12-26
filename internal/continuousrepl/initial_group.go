package continuousrepl

import "context"

// InspectInitial verifies one application across all initial transfers.
// Supply pairs and independent, immutable traces from the original seeds
// in frozen membership order. Keep all writers stopped through return.
// The same independent, non-reverting pin and read-only validation
// requirements as InspectCurrent apply. Never publish from the callback.
func (g FrozenGroup) InspectInitial(ctx context.Context, pairs []InitialSync, traces []FixtureTrace, latest func() ([]byte, error), validate func([][]byte) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n := len(g.members)
	if n < 2 || len(pairs) != n || len(traces) != n || latest == nil || validate == nil {
		return ErrCheckpoint
	}
	if err := g.imageBudget(); err != nil {
		return err
	}
	// Bind the handles and trace descriptors before either callback.
	// The payloads stay with the writer. Do not copy an entire history.
	pairs = append([]InitialSync(nil), pairs...)
	traces = append([]FixtureTrace(nil), traces...)
	sources := make([]*BufferedSource, n)
	targets := make([]*Target, n)
	for i, p := range pairs {
		if !p.valid() {
			return ErrCheckpoint
		}
		sources[i], targets[i] = p.Source, p.Target
	}
	check := func() error {
		for i, p := range pairs {
			if err := p.stoppedHistory(ctx, g.members[i], traces[i]); err != nil {
				return err
			}
		}
		return ctx.Err()
	}
	// Check every history after the first pin read and before admitting
	// the application. Recheck after the final pin read as well. A prior
	// per-member inspection cannot cover either callback.
	err := g.InspectCurrent(sources, targets, latest, func(images [][]byte) error {
		if err := check(); err != nil {
			return err
		}
		return validate(images)
	})
	if err != nil {
		return err
	}
	return check()
}
