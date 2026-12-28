package continuousrepl

import (
	"context"
	"time"
)

// GroupObservation holds one complete fixed-backlog drain. Keep each run's
// timing and group boundaries together. Rate is the rate used in that run.
type GroupObservation struct {
	Rate    int64
	Stats   DrainStats
	Samples []GroupSample
}

// MaxGroupObservations bounds the number of complete schedules evaluated.
// Never silently discard observations to fit this limit.
const MaxGroupObservations = 128

// GroupTimingRange reports the fastest and slowest modeled finish at the
// proposed rate. Possible means a rate exists that meets the goal for every
// observation. MinimumRate is the lowest such whole rate, zero if impossible.
type GroupTimingRange struct {
	Fastest, Slowest time.Duration
	Possible         bool
	MinimumRate      int64
}

// FromHistory compares complete observations of the same ordered workload,
// queue and retry. As in FromDrain, all records must be ready at Resume.
// Each run may have its own grouping, measured delays and original rate.
// Supply the whole range of conditions of interest. To allow a time margin,
// reduce Goal first. This estimates only the supplied cases. It cannot bound
// future delays, establish workload identity or change the running rate.
func (s GroupSchedule) FromHistory(ctx context.Context, records []TimedRecord, history []GroupObservation) (GroupTimingRange, error) {
	if err := ctx.Err(); err != nil {
		return GroupTimingRange{}, err
	}
	if len(history) == 0 {
		return GroupTimingRange{}, ErrCheckpoint
	}
	if len(history) > MaxGroupObservations {
		return GroupTimingRange{}, ErrBudget
	}
	out := GroupTimingRange{Possible: true}
	for i, h := range history {
		g, err := s.FromDrain(ctx, records, h.Samples, h.Rate, h.Stats)
		if err != nil {
			return GroupTimingRange{}, err
		}
		if i == 0 || g.Finish < out.Fastest {
			out.Fastest = g.Finish
		}
		if g.Finish > out.Slowest {
			out.Slowest = g.Finish
		}
		// Each fixed trace has a monotone rate threshold. Their maximum
		// meets every trace. Rounding per group means the slowest trace at
		// the proposed rate need not determine that threshold.
		if g.MinimumRate > out.MinimumRate {
			out.MinimumRate = g.MinimumRate
		}
		if !g.Possible {
			// Continue validating later samples and computing the range.
			out.Possible = false
		}
	}
	if !out.Possible {
		out.MinimumRate = 0
	}
	return out, nil
}
