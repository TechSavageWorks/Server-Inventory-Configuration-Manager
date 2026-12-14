package continuousrepl

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Fill the current target. Leave the second receipt lost, the third change
// queued and the fourth in the input ring only. Each batch replaces all bytes.
func fillGeneration(t *testing.T, s *EpochSelector, id Stream, image string) diskState {
	t.Helper()
	active, q, dst, err := s.OpenActive()
	requireOK(t, err)
	defer q.Close()
	defer dst.Close()
	if id != active {
		t.Fatal("wrong generation")
	}
	tip := id.Boundary()
	for i := 0; i < 4; i++ {
		tip = produce(t, q, tip, []byte{0, 0, 0, byte(i), image[i]})
		if i == 3 {
			break
		}
		requireOK(t, q.CatchUp())
		if i == 2 {
			continue
		}
		r, err := q.Next()
		requireOK(t, err)
		proof := apply(t, dst, r)
		if i == 0 {
			requireOK(t, q.Acknowledge(proof))
		}
	}
	return q.state
}

// The first reopen commits the input-only suffix. Establish that commitment
// before asking whether a later failed allocation changed the original slot.
func reopenFullGeneration(t *testing.T, s *EpochSelector, id Stream) Position {
	t.Helper()
	active, q, dst, err := s.OpenActive()
	requireOK(t, err)
	defer q.Close()
	defer dst.Close()
	head, err := q.InputHead()
	requireOK(t, err)
	p, err := q.Progress()
	requireOK(t, err)
	if active != id || head.Stream != id || head.Cursor != id.Seed.Cursor+4 ||
		p.Captured != 3 || p.Applied != 1 || dst.state.Applied != 2 ||
		p.DeferredThrough != head.Cursor || q.state.Deferred.Digest != head.Digest {
		t.Fatalf("lost pending input or receipt on reopen: %+v", p)
	}
	return head
}

func TestRollingInputOnlyReopen(t *testing.T) {
	dir := t.TempDir()
	id, _ := selectorIDs(t)
	slot := filepath.Join(dir, OriginalSlot)
	q, dst := stagedPair(t, slot, id, "0000")
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	s, err := CreateSelector(dir, id, equalSlotBudget)
	requireOK(t, err)
	keep(t, s)
	state := fillGeneration(t, s, id, "1234")
	if state.Deferred != nil {
		t.Fatal("fourth change must still be in the input ring only")
	}
	path := filepath.Join(slot, "source.crq")
	want, err := os.ReadFile(path)
	requireOK(t, err)
	head := reopenFullGeneration(t, s, id)
	state.Deferred = &frontier{head.Cursor, head.Digest}
	page, err := state.page()
	requireOK(t, err)
	copy(want[:headerSize], page)
	got, err := os.ReadFile(path)
	requireOK(t, err)
	if !bytes.Equal(got, want) {
		t.Fatal("first reopen changed more than the deferred commitment")
	}
	unchanged := unchangedOriginal(t, dir)
	reopenFullGeneration(t, s, id)
	unchanged()
}

func TestRollingHistory(t *testing.T) {
	dir, s, a, _, _ := budgetFixture(t, "", equalSlotBudget)
	previous := a
	image := "1234"
	for i := 1; i <= 12; i++ {
		if i > 1 {
			image = string(bytes.Repeat([]byte{byte(65 + i)}, 4))
			fillGeneration(t, s, previous, image)
		}
		last := filepath.Join(dir, s.choice.slot(), "target.crq")
		before, err := os.ReadFile(last)
		requireOK(t, err)
		id, err := s.RollIfFull()
		requireOK(t, err)
		if id.Epoch == previous.Epoch || id.Seed.Cursor != previous.Seed.Cursor+4 || s.choice.Generation != uint64(i) {
			t.Fatalf("generation %d: %+v", i, id)
		}
		after, err := os.ReadFile(last)
		requireOK(t, err)
		if !bytes.Equal(before, after) {
			t.Fatal("retired target changed too soon")
		}
		requireOK(t, s.Close())
		checkFootprint(t, dir, equalSlotBudget)
		s = reopenSelector(t, dir, a)
		checkImage(t, filepath.Join(dir, s.choice.slot()), []byte(image), []byte(image), 0)
		retry, err := s.RollIfFull()
		requireOK(t, err)
		if retry != id {
			t.Fatal("retry rolled twice")
		}
		requireOK(t, s.Switch(id))
		previous = id
	}
}

func TestRollingCleanupRestart(t *testing.T) {
	for _, point := range []string{"source.crq", "capture.crq", "capture.head", "target.crq", OriginalSlot, "plan", "allocation", "switch", "confirm"} {
		t.Run(point, func(t *testing.T) {
			dir, s, a, _, _ := budgetFixture(t, "", equalSlotBudget)
			id, err := s.RollIfFull()
			requireOK(t, err)
			fillGeneration(t, s, id, "5678")
			s.remove = func(path string) error {
				if err := os.Remove(path); err != nil {
					return err
				}
				if filepath.Base(path) == point {
					return syscall.ENOSPC
				}
				return nil
			}
			s.rename = func(from, to string) error {
				if point == "switch" && to == s.path() {
					return syscall.ENOSPC
				}
				if point == "plan" {
					data, err := os.ReadFile(from)
					requireOK(t, err)
					if data[0] == planned {
						return syscall.ENOSPC
					}
				}
				return os.Rename(from, to)
			}
			if point == "allocation" {
				s.wrapAllocation = func(name string, f journalFile) journalFile {
					return &faultFile{journalFile: f, failWrite: 1, partial: 9, err: syscall.ENOSPC}
				}
			}
			if point == "confirm" {
				s.lock = &faultFile{journalFile: s.lock, failWrite: 1, err: syscall.ENOSPC}
			}
			_, err = s.RollIfFull()
			requireError(t, err, syscall.ENOSPC)
			requireOK(t, s.Close())
			s = reopenSelector(t, dir, a)
			if point != "confirm" {
				requireActive(t, s, id)
			}
			got, err := s.RollIfFull()
			requireOK(t, err)
			if got.Seed.Cursor != 98 || s.choice.Generation != 2 {
				t.Fatal("lost or repeated generation")
			}
			checkImage(t, filepath.Join(dir, OriginalSlot), []byte("5678"), []byte("5678"), 0)
			requireOK(t, s.Close())
			checkFootprint(t, dir, equalSlotBudget)
		})
	}
}

func TestRollingCleanupGuards(t *testing.T) {
	for _, point := range []string{"missing", "foreign", "modified", "active", "paused", "manual", "receipt"} {
		t.Run(point, func(t *testing.T) {
			dir, s, a, _, _ := selectorFixture(t, "")
			if point == "manual" {
				_, b := selectorIDs(t)
				requireOK(t, s.Stage(b, SlotLimits{82, 128, 82}, bytes.NewBufferString("1234")))
				requireOK(t, s.Switch(b))
				_, err := s.RollIfFull()
				requireError(t, err, ErrPhase)
				return
			}
			id, err := s.RollIfFull()
			requireOK(t, err)
			fillGeneration(t, s, id, "5678")
			old := filepath.Join(dir, OriginalSlot)
			switch point {
			case "missing":
				requireOK(t, os.Remove(filepath.Join(old, "source.crq")))
			case "foreign":
				requireOK(t, os.WriteFile(filepath.Join(old, "foreign"), []byte("keep"), 0600))
			case "modified":
				requireOK(t, os.WriteFile(filepath.Join(old, "target.crq"), []byte("changed"), 0600))
			case "active":
				requireOK(t, os.Truncate(filepath.Join(dir, ReplacementSlot, "capture.head"), 5))
			case "paused":
				_, q, dst, err := s.OpenActive()
				requireOK(t, err)
				requireOK(t, q.SetPaused(id, 1, true))
				requireOK(t, q.Close())
				requireOK(t, dst.Close())
			case "receipt":
				requireOK(t, os.Truncate(filepath.Join(dir, "allocation.crs"), 1))
			}
			s.remove = func(string) error { t.Fatal("attempted unsafe cleanup"); return nil }
			if _, err = s.RollIfFull(); err == nil {
				t.Fatal("unsafe rollover")
			}
			if a != s.choice.Original || s.choice.Active != id {
				t.Fatal("changed selection")
			}
		})
	}
}

func TestRollingRefusesStaleDecision(t *testing.T) {
	dir, s, a, _, _ := budgetFixture(t, "", equalSlotBudget)
	id, err := s.RollIfFull()
	requireOK(t, err)
	first, err := os.ReadFile(s.path())
	requireOK(t, err)
	fillGeneration(t, s, id, "5678")
	_, err = s.RollIfFull()
	requireOK(t, err)
	requireOK(t, s.Close())
	requireOK(t, os.WriteFile(s.path(), first, 0600))
	_, err = OpenSelector(dir, a)
	requireError(t, err, ErrReconcile)
}

func TestRollingFrameDoesNotFit(t *testing.T) {
	dir := t.TempDir()
	a, _ := selectorIDs(t)
	path := filepath.Join(dir, OriginalSlot)
	requireOK(t, os.Mkdir(path, 0700))
	q := newBuffered(t, path, a, 128, 128)
	dst, err := CreateTarget(path, a, 82)
	requireOK(t, err)
	keep(t, dst)
	proof, err := dst.InstallSeed(a, bytes.NewBufferString("0000"))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	tip := produce(t, q, a.Boundary(), []byte{0, 0, 0, 0, '1'})
	requireOK(t, q.CatchUp())
	r, err := q.Next()
	requireOK(t, err)
	apply(t, dst, r) // Lost receipt. A duplicate still fits, the next frame does not.
	produce(t, q, tip, []byte{0, 0, 0, 1, '2', '3', '4'})
	requireOK(t, q.CatchUp())
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	s, err := CreateSelector(dir, a, 64<<10)
	requireOK(t, err)
	keep(t, s)
	id, err := s.RollIfFull()
	requireOK(t, err)
	if id.Seed.Cursor != 92 {
		t.Fatal("missed blocked frame")
	}
	checkImage(t, filepath.Join(dir, ReplacementSlot), []byte("1234"), []byte("1234"), 0)
}
