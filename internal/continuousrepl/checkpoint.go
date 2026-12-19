// Package continuousrepl implements an isolated protocol and file-backed test
// stream. It has no capture, transport, service or application integration.
package continuousrepl

import (
	"errors"
	"fmt"
)

// Phase describes whether a verified seed is available for replay.
type Phase string

const (
	Seeding           Phase = "seeding"
	Streaming         Phase = "streaming"
	ReconcileRequired Phase = "reconcile-required"
)

var (
	ErrCheckpoint = errors.New("invalid continuous replication checkpoint")
	ErrEpoch      = errors.New("continuous replication epoch mismatch")
	ErrSequence   = errors.New("continuous replication sequence mismatch")
	ErrPhase      = errors.New("continuous replication phase does not permit operation")
)

// Checkpoint is metadata only. Captured is the highest contiguous sequence
// retained in a durable source queue. Applied is the highest contiguous
// sequence durably committed at the target. The caller must persist each
// transition and its associated data before advertising it. Neither counter
// proves an application-consistent recovery point. The type itself is not a
// storage engine; callers must serialize access and provide durability.
type Checkpoint struct {
	Epoch    string
	Phase    Phase
	Captured uint64
	Applied  uint64
}

// NewCheckpoint starts a fresh seed with a unique, caller-generated epoch.
// The consistent baseline must correspond to sequence zero. A new epoch
// must never be reused to resume a previous source or target.
func NewCheckpoint(epoch string) (Checkpoint, error) {
	c := Checkpoint{Epoch: epoch, Phase: Seeding}
	if err := c.Validate(); err != nil {
		return Checkpoint{}, err
	}
	return c, nil
}

// Validate rejects structurally invalid persisted state. It cannot establish
// integrity or authenticity; those require verified storage and peer binding.
func (c Checkpoint) Validate() error {
	if len(c.Epoch) != 32 {
		return ErrCheckpoint
	}
	for _, ch := range c.Epoch {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return ErrCheckpoint
		}
	}
	if c.Epoch == "00000000000000000000000000000000" || c.Applied > c.Captured {
		return ErrCheckpoint
	}
	switch c.Phase {
	case Seeding:
		if c.Applied != 0 {
			return ErrCheckpoint
		}
	case Streaming, ReconcileRequired:
	default:
		return ErrCheckpoint
	}
	return nil
}

func (c Checkpoint) check(epoch string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if epoch != c.Epoch {
		return ErrEpoch
	}
	return nil
}

// RecordCaptured records one newly retained event, not a replay. A duplicate,
// skipped sequence or overflow is unsafe and latches reconciliation. The
// returned checkpoint MUST be persisted even when ErrSequence is returned.
func (c Checkpoint) RecordCaptured(epoch string, sequence uint64) (Checkpoint, error) {
	if err := c.check(epoch); err != nil {
		return c, err
	}
	if c.Phase == ReconcileRequired {
		return c, ErrPhase
	}
	if sequence <= c.Captured || sequence-c.Captured != 1 {
		c.Phase = ReconcileRequired
		return c, fmt.Errorf("%w: captured=%d, received=%d", ErrSequence, c.Captured, sequence)
	}
	c.Captured = sequence
	return c, nil
}

// ConfirmSeed records the external verification of a durable, consistent
// baseline for this epoch. It does not verify the baseline itself.
func (c Checkpoint) ConfirmSeed(epoch string) (Checkpoint, error) {
	if err := c.check(epoch); err != nil {
		return c, err
	}
	if c.Phase != Seeding {
		return c, ErrPhase
	}
	c.Phase = Streaming
	return c, nil
}

// Acknowledge records a cumulative acknowledgment from a durably committed
// target. The receiver must verify contiguous replay before acknowledging.
// Duplicate acknowledgments are harmless; regressions and future positions
// are rejected without advancing the checkpoint.
func (c Checkpoint) Acknowledge(epoch string, sequence uint64) (Checkpoint, error) {
	if err := c.check(epoch); err != nil {
		return c, err
	}
	if c.Phase != Streaming {
		return c, ErrPhase
	}
	if sequence < c.Applied || sequence > c.Captured {
		return c, ErrSequence
	}
	c.Applied = sequence
	return c, nil
}

// MarkCaptureLost blocks replay when capture continuity is not provable.
// Only a newly seeded epoch can recover; there is no clear-error shortcut.
func (c Checkpoint) MarkCaptureLost(epoch string) (Checkpoint, error) {
	if err := c.check(epoch); err != nil {
		return c, err
	}
	c.Phase = ReconcileRequired
	return c, nil
}
