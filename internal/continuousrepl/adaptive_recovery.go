package continuousrepl

// NewAdaptiveGroupsWithFastRecovery opts a fixed set of streams into
// earlier rate increases after failed attempts. Use this instead of
// NewAdaptiveGroups for the whole epoch. Limits, receipt handling, turn
// order and retry charges are identical. An earlier increase may add load
// if service deteriorates again. It does not guarantee faster completion.
//
// For the next eight attempts on the affected stream, two consecutive
// healthy confirmations with more work can earn the usual bounded step
// after the ordinary hold. An early step cannot exceed the rate before
// the failure. An empty queue or a sample at either full-rate target
// ends this opportunity. A new failure replaces it at the lower rate.
func NewAdaptiveGroupsWithFastRecovery(ids []Stream, p AdaptiveLimits) (*AdaptiveGroups, error) {
	a, err := NewAdaptiveGroups(ids, p)
	if err != nil {
		return nil, err
	}
	for i := range a.states {
		a.states[i].recovery = new(recoveryWindow)
	}
	return a, nil
}

type recoveryWindow struct {
	limit         int64
	left, healthy int
}

// Return zero for the usual controller, or the ceiling on an early
// increase. A latency-only cut never opens the window. Require both the
// latest sample and the smoothed delays to be quiet even at Maximum.
func (w *recoveryWindow) probe(f *feedback, p AdaptiveLimits, d GroupDelay, failed, queued bool) int64 {
	if failed {
		// Two ordinary four-confirmation windows. Consecutive errors
		// cannot retain the original, higher limit or any progress.
		*w = recoveryWindow{limit: f.rate, left: 8}
		return 0
	}
	if w.left == 0 {
		return 0
	}
	if !queued || f.rate >= w.limit || d.Storage >= p.StorageTarget || d.Response >= p.ResponseTarget {
		*w = recoveryWindow{}
		return 0
	}
	w.left--
	if !quietService(d.Storage, p.StorageTarget) || !quietService(d.Response, p.ResponseTarget) ||
		!quietService(f.mean.Storage, p.StorageTarget) || !quietService(f.mean.Response, p.ResponseTarget) {
		w.healthy = 0
		return 0
	}
	w.healthy++
	if w.healthy < 2 || f.hold != 0 {
		return 0
	}
	return w.limit
}
