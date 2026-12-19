package continuousrepl

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
)

const testEpoch = "1234567890abcdef1234567890abcdef"
const otherEpoch = "abcdef1234567890abcdef1234567890"

func TestSeedAndAcknowledge(t *testing.T) {
	c, err := NewCheckpoint(testEpoch)
	if err != nil {
		t.Fatal(err)
	}
	for i := uint64(1); i <= 3; i++ {
		c, err = c.RecordCaptured(testEpoch, i)
		if err != nil {
			t.Fatal(err)
		}
	}
	if got, err := c.Acknowledge(testEpoch, 1); !errors.Is(err, ErrPhase) || got != c {
		t.Fatalf("ack before seed: %+v %v", got, err)
	}
	c, err = c.ConfirmSeed(testEpoch)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Acknowledge(otherEpoch, 2); !errors.Is(err, ErrEpoch) || got != c {
		t.Fatalf("cross-epoch ack: %+v %v", got, err)
	}
	if got, err := c.Acknowledge(testEpoch, 4); !errors.Is(err, ErrSequence) || got != c {
		t.Fatalf("future ack: %+v %v", got, err)
	}
	c, err = c.Acknowledge(testEpoch, 2)
	if err != nil || c.Applied != 2 || c.Captured != 3 {
		t.Fatalf("valid ack: %+v %v", c, err)
	}
	if got, err := c.Acknowledge(testEpoch, 2); err != nil || got != c {
		t.Fatalf("duplicate ack: %+v %v", got, err)
	}
	if got, err := c.Acknowledge(testEpoch, 1); !errors.Is(err, ErrSequence) || got != c {
		t.Fatalf("regressed ack: %+v %v", got, err)
	}
}

func TestCaptureGapLatchesReconciliation(t *testing.T) {
	for _, seq := range []uint64{0, 1, 3, math.MaxUint64} {
		c := Checkpoint{Epoch: testEpoch, Phase: Streaming, Captured: 1, Applied: 1}
		got, err := c.RecordCaptured(testEpoch, seq)
		if !errors.Is(err, ErrSequence) || got.Phase != ReconcileRequired || got.Captured != c.Captured || got.Applied != c.Applied {
			t.Fatalf("sequence %d: %+v %v", seq, got, err)
		}
		if next, err := got.RecordCaptured(testEpoch, 2); !errors.Is(err, ErrPhase) || next != got {
			t.Fatalf("capture after gap: %+v %v", next, err)
		}
		if next, err := got.Acknowledge(testEpoch, 1); !errors.Is(err, ErrPhase) || next != got {
			t.Fatalf("ack after gap: %+v %v", next, err)
		}
		if next, err := got.ConfirmSeed(testEpoch); !errors.Is(err, ErrPhase) || next != got {
			t.Fatalf("seed after gap: %+v %v", next, err)
		}
	}
	c := Checkpoint{Epoch: testEpoch, Phase: Streaming, Captured: math.MaxUint64}
	if got, err := c.RecordCaptured(testEpoch, 0); !errors.Is(err, ErrSequence) || got.Phase != ReconcileRequired {
		t.Fatalf("overflow: %+v %v", got, err)
	}
}

func TestRestartCheckpointValidation(t *testing.T) {
	c := Checkpoint{Epoch: testEpoch, Phase: Streaming, Captured: 5, Applied: 3}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var restored Checkpoint
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored != c || restored.Validate() != nil {
		t.Fatalf("restored: %+v", restored)
	}
	restored, err = restored.MarkCaptureLost(testEpoch)
	if err != nil || restored.Phase != ReconcileRequired {
		t.Fatalf("lost capture: %+v %v", restored, err)
	}
	for _, invalid := range []Checkpoint{
		{},
		{Epoch: testEpoch, Phase: "unknown"},
		{Epoch: testEpoch, Phase: Seeding, Captured: 2, Applied: 1},
		{Epoch: testEpoch, Phase: Streaming, Captured: 1, Applied: 2},
		{Epoch: "00000000000000000000000000000000", Phase: Seeding},
		{Epoch: "1234567890ABCDEF1234567890ABCDEF", Phase: Seeding},
	} {
		if !errors.Is(invalid.Validate(), ErrCheckpoint) {
			t.Fatalf("accepted invalid state: %+v", invalid)
		}
		if got, err := invalid.Acknowledge(testEpoch, 0); !errors.Is(err, ErrCheckpoint) || got != invalid {
			t.Fatalf("transition from invalid state: %+v %v", got, err)
		}
	}
}
