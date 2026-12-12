package continuousrepl

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// Compute expected charges independently of the reservation code. Each
// original fixture has a full two-frame target and a four-byte seed.
const (
	originalBudget  = 5*4096 + 2*32 + 33 + 4 + 82 + 128 + 82
	equalSlotBudget = originalBudget + 3*4096 + 32 + 4 + 82 + 128 + 82
	pairedBudget    = originalBudget + 3*4096 + 32 + 4 + 101 + 157 + 211
)

type unreadSeed struct{ t *testing.T }

func (r unreadSeed) Read([]byte) (int, error) {
	r.t.Fatal("unexpected seed read")
	return 0, io.EOF
}

// Include the input-only suffix, pending delivery, old history and decision.
// Windows holds selector.lock without sharing while the selector is open.
func unchangedOriginal(t *testing.T, dir string) func() {
	t.Helper()
	before := make(map[string][]byte)
	for _, name := range []string{"source.crq", "capture.crq", "capture.head", "target.crq", "active.crs"} {
		path := filepath.Join(dir, OriginalSlot, name)
		if name == "active.crs" {
			path = filepath.Join(dir, name)
		}
		raw, err := os.ReadFile(path)
		requireOK(t, err)
		before[path] = raw
	}
	return func() {
		t.Helper()
		for path, want := range before {
			raw, err := os.ReadFile(path)
			requireOK(t, err)
			if !bytes.Equal(raw, want) {
				t.Fatalf("changed %s", path)
			}
		}
	}
}

func TestSelectorBudgetAdmission(t *testing.T) {
	dir, s, a, b, _ := budgetFixture(t, "", pairedBudget)
	unchanged := unchangedOriginal(t, dir)
	requireOK(t, s.Close())
	s = reopenSelector(t, dir, a)
	for _, limits := range []SlotLimits{
		{102, 157, 211}, {101, 158, 211}, {101, 157, 212},
		{maxCapacity, maxCapacity, maxCapacity},
	} {
		requireError(t, s.Stage(b, limits, unreadSeed{t}), ErrBudget)
	}
	for _, limits := range []SlotLimits{
		{frameHeader, 157, 211}, {101, -1, 211}, {101, 157, math.MaxInt64},
	} {
		requireError(t, s.Stage(b, limits, unreadSeed{t}), ErrCheckpoint)
	}
	if _, err := os.Stat(filepath.Join(dir, ReplacementSlot)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refusal created replacement: %v", err)
	}
	unchanged()
	requireActive(t, s, a)

	limits := SlotLimits{101, 157, 211}
	requireOK(t, s.Stage(b, limits, bytes.NewBufferString("1234")))
	unchanged()
	requireOK(t, s.Close())
	s = reopenSelector(t, dir, a)
	requireOK(t, s.Stage(b, limits, unreadSeed{t}))
	requireOK(t, s.Switch(b))
	requireError(t, s.Stage(b, limits, unreadSeed{t}), ErrPhase)
	requireOK(t, s.Close())
	s = reopenSelector(t, dir, a)
	requireActive(t, s, b)
	if s.choice.Budget != pairedBudget || s.choice.ReplacementLimits != limits {
		t.Fatal("lost storage limits on switch or restart")
	}
}

func TestSelectorBudgetIncludesUnusedOriginalHistory(t *testing.T) {
	dir := t.TempDir()
	a, _ := selectorIDs(t)
	q, dst := stagedPair(t, filepath.Join(dir, OriginalSlot), a, "0000")
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	for _, budget := range []int64{math.MinInt64, 0, originalBudget - 1} {
		s, err := CreateSelector(dir, a, budget)
		requireError(t, err, ErrBudget)
		if s != nil {
			t.Fatal("opened over-budget selector")
		}
	}
	// A refusal must leave no lock or decision that prevents retry.
	s, err := CreateSelector(dir, a, originalBudget)
	requireOK(t, err)
	keep(t, s)
	b := a
	b.Epoch = otherEpoch
	requireError(t, s.Stage(b, SlotLimits{82, 128, 82}, unreadSeed{t}), ErrBudget)
}

func TestSelectorBudgetInterruptedStage(t *testing.T) {
	dir, s, a, b, _ := budgetFixture(t, "", pairedBudget)
	unchanged := unchangedOriginal(t, dir)
	limits := SlotLimits{101, 157, 211}
	requireError(t, s.Stage(b, limits, bytes.NewBufferString("12")), io.ErrUnexpectedEOF)
	unchanged()
	requireOK(t, s.Close())
	s = reopenSelector(t, dir, a)
	requireActive(t, s, a)
	requireError(t, s.Switch(b), ErrPhase)
	requireError(t, s.Stage(b, SlotLimits{101, 157, 210}, unreadSeed{t}), ErrCheckpoint)
	requireError(t, s.Stage(b, SlotLimits{101, 157, 212}, unreadSeed{t}), ErrBudget)
	other := b
	other.Epoch = "0123456789abcdef0123456789abcdef"
	requireError(t, s.Stage(other, limits, unreadSeed{t}), ErrEpoch)
	unchanged()
	requireOK(t, s.Stage(b, limits, bytes.NewBufferString("1234")))
	requireOK(t, s.Switch(b))
	requireActive(t, s, b)
}

func TestSelectorBudgetSeparateStaging(t *testing.T) {
	// A separately created pair might fit on disk now but exceed the
	// reservation as its empty history fills. Reject it at selection too.
	dir, s, a, b, _ := budgetFixture(t, "", equalSlotBudget-1)
	unchanged := unchangedOriginal(t, dir)
	q, dst := stagedPair(t, filepath.Join(dir, ReplacementSlot), b, "1234")
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	requireError(t, s.Switch(b), ErrBudget)
	requireOK(t, s.Close())
	s = reopenSelector(t, dir, a)
	requireError(t, s.Switch(b), ErrBudget)
	unchanged()
	requireActive(t, s, a)
}

func TestSelectorStageGuards(t *testing.T) {
	dir, s, a, b, _ := budgetFixture(t, "", pairedBudget)
	limits := SlotLimits{101, 157, 211}
	stale := b
	stale.Seed.Cursor--
	requireError(t, s.Stage(stale, limits, unreadSeed{t}), ErrSequence)
	requireError(t, s.Stage(a, limits, unreadSeed{t}), ErrEpoch)
	requireError(t, s.Stage(b, limits, nil), ErrSeed)
	_, q, dst, err := s.OpenActive()
	requireOK(t, err)
	requireOK(t, q.SetPaused(a, 1, true))
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	requireError(t, s.Stage(b, limits, unreadSeed{t}), ErrPaused)
	_, q, dst, err = s.OpenActive()
	requireOK(t, err)
	requireOK(t, q.SetPaused(a, 2, false))
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	unchanged := unchangedOriginal(t, dir)
	requireOK(t, s.Stage(b, limits, bytes.NewBufferString("1234")))
	path := filepath.Join(dir, ReplacementSlot, "capture.head")
	requireOK(t, os.Remove(path))
	requireError(t, s.Stage(b, limits, unreadSeed{t}), ErrCheckpoint)
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recreated missing capture head: %v", err)
	}
	unchanged()
	requireActive(t, s, a)
}

func TestSelectorBudgetDamagedDecision(t *testing.T) {
	for _, damage := range []string{"legacy", "underfunded", "changed-capacity"} {
		t.Run(damage, func(t *testing.T) {
			dir, s, a, b, _ := selectorFixture(t, "1234")
			requireOK(t, s.Switch(b))
			c := s.choice
			switch damage {
			case "legacy":
				c.OriginalLimits, c.ReplacementLimits, c.Budget = SlotLimits{}, SlotLimits{}, 0
			case "underfunded":
				c.Budget = originalBudget
			case "changed-capacity":
				c.ReplacementLimits.History++
			}
			// Inject a checksummed but inconsistent record. Even if the
			// publication readback fails, the rename has already happened.
			err := s.publish(c)
			if damage == "changed-capacity" {
				requireOK(t, err)
			} else {
				requireError(t, err, ErrReconcile)
			}
			requireOK(t, s.Close())
			_, err = OpenSelector(dir, a)
			requireError(t, err, ErrReconcile)
		})
	}
}
