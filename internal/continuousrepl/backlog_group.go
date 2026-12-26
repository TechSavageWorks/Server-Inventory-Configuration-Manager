package continuousrepl

import "errors"

// ErrBacklogBusy means that a journal was in use or its counters moved
// during the observation. Skip the sample. Never treat it as zero backlog
// or a request to replay, pause or replace the stream.
var ErrBacklogBusy = errors.New("replication backlog sample unavailable")

// TryBacklogs samples one or more local sources in the caller's stream
// order. It never waits for a producer callback or holds two journal
// locks. Return all members or none, including on a closed journal.
//
// Each member retains its own Pause state. While a Pause is being applied,
// members can legitimately disagree. These counters cannot authorize a
// recovery point. Use a FrozenGroup with independent witnesses for that.
func TryBacklogs(want []Stream, sources []*BufferedSource) ([]SourceBacklog, error) {
	if len(want) == 0 || len(want) != len(sources) {
		return nil, ErrCheckpoint
	}
	seen := make(map[string]bool, len(want))
	for i, id := range want {
		if err := id.validate(); err != nil {
			return nil, err
		}
		if id.Job != want[0].Job || seen[id.Volume] {
			return nil, ErrStream
		}
		if id.Epoch != want[0].Epoch {
			return nil, ErrEpoch
		}
		seen[id.Volume] = true
		b := sources[i]
		if b == nil || b.sourceQueue == nil || b.journal == nil || b.input == nil || b.fence == nil {
			return nil, ErrCheckpoint
		}
	}
	return sampleBacklogs(want, func(i int) (SourceBacklog, error) {
		b := sources[i]
		if !b.mu.TryLock() {
			return SourceBacklog{}, ErrBacklogBusy
		}
		defer b.mu.Unlock()
		return b.backlogLocked()
	})
}

// A successful second observation on the same handle cannot hide a new
// capture (Head advances), a transfer (capture count falls), a durable
// receipt (delivery count falls) or a Pause transition (generation rises).
// Thus every result held when the last source was read. Never spin on a
// busy journal and never combine an earlier observation with a fresh one.
func sampleBacklogs(want []Stream, read func(int) (SourceBacklog, error)) ([]SourceBacklog, error) {
	samples := make([]SourceBacklog, len(want))
	for i, id := range want {
		s, err := read(i)
		if err != nil {
			return nil, err
		}
		if err := id.check(s.Head.Stream); err != nil {
			return nil, err
		}
		samples[i] = s
	}
	for i := len(want) - 2; i >= 0; i-- {
		s, err := read(i)
		if err != nil {
			return nil, err
		}
		if s != samples[i] {
			return nil, ErrBacklogBusy
		}
	}
	return samples, nil
}
