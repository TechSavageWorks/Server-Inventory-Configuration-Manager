package continuousrepl

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func selectorIDs(t *testing.T) (Stream, Stream) {
	a := measured(t, 90, []byte("0000"))
	b := measured(t, 94, []byte("1234"))
	b.Epoch = otherEpoch
	return a, b
}

func stagedPair(t *testing.T, dir string, id Stream, image string) (*BufferedSource, *Target) {
	t.Helper()
	requireOK(t, os.Mkdir(dir, 0700))
	b := newBuffered(t, dir, id, 2*(frameHeader+5), 128)
	dst, err := CreateTarget(dir, id, 2*(frameHeader+5))
	requireOK(t, err)
	keep(t, dst)
	proof, err := dst.InstallSeed(id, bytes.NewBufferString(image))
	requireOK(t, err)
	requireOK(t, b.ConfirmSeed(proof))
	return b, dst
}

func selectorFixture(t *testing.T, image string) (string, *EpochSelector, Stream, Stream, Record) {
	t.Helper()
	return budgetFixture(t, image, 64<<10)
}

func budgetFixture(t *testing.T, image string, budget int64) (string, *EpochSelector, Stream, Stream, Record) {
	t.Helper()
	dir := t.TempDir()
	a, b := selectorIDs(t)
	q, dst := stagedPair(t, filepath.Join(dir, OriginalSlot), a, "0000")
	p := a.Boundary()
	var last Record
	for i := byte(0); i < 3; i++ {
		p = produce(t, q, p, []byte{0, 0, 0, i, '1' + i})
		requireOK(t, q.CatchUp())
		if i == 2 {
			r, _, err := q.prefix(3)
			requireOK(t, err)
			refused(t, dst, r, ErrTargetFull)
			break
		}
		var err error
		last, err = q.Next()
		requireOK(t, err)
		ack := apply(t, dst, last)
		if i == 0 {
			requireOK(t, q.Acknowledge(ack))
		}
	}
	// The second record's receipt was lost. A third is queued and a fourth
	// is only in the input ring.
	produce(t, q, p, []byte{0, 0, 0, 3, '4'})
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	s, err := CreateSelector(dir, a, budget)
	requireOK(t, err)
	keep(t, s)
	if image != "" {
		b = measured(t, 94, []byte(image))
		b.Epoch = otherEpoch
		requireOK(t, s.Stage(b, SlotLimits{82, 128, 82}, bytes.NewBufferString(image)))
	}
	return dir, s, a, b, last
}

func reopenSelector(t *testing.T, dir string, a Stream) *EpochSelector {
	t.Helper()
	s, err := OpenSelector(dir, a)
	requireOK(t, err)
	keep(t, s)
	return s
}

func requireActive(t *testing.T, s *EpochSelector, want Stream) {
	t.Helper()
	id, q, dst, err := s.OpenActive()
	requireOK(t, err)
	defer q.Close()
	defer dst.Close()
	if id != want {
		t.Fatalf("selected %s, want %s", id.Epoch, want.Epoch)
	}
	if want.Epoch == testEpoch {
		head, err := q.InputHead()
		requireOK(t, err)
		if head.Cursor != 94 || q.state.Captured != 3 || q.state.Applied != 1 || dst.state.Applied != 2 {
			t.Fatal("lost original pending changes")
		}
	}
}

func TestSelectorSwitchAndStaleDelivery(t *testing.T) {
	dir, s, a, b, last := selectorFixture(t, "1234")
	if _, err := OpenSelector(dir, a); err == nil {
		t.Fatal("second selector")
	}
	oldPath := filepath.Join(dir, OriginalSlot, "target.crq")
	before, err := os.ReadFile(oldPath)
	requireOK(t, err)
	_, q, dst, err := s.OpenActive()
	requireOK(t, err)
	if s.Switch(b) == nil {
		t.Fatal("switched with active handles")
	}
	requireOK(t, q.SetPaused(a, 1, true))
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	requireError(t, s.Switch(b), ErrPaused)
	_, q, dst, err = s.OpenActive()
	requireOK(t, err)
	requireOK(t, q.SetPaused(a, 2, false))
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	requireOK(t, s.Switch(b))
	requireOK(t, s.Close())
	s = reopenSelector(t, dir, a)
	requireOK(t, s.Switch(b))
	requireError(t, s.Switch(a), ErrEpoch)
	id, q, dst, err := s.OpenActive()
	requireOK(t, err)
	keep(t, q)
	keep(t, dst)
	if id != b {
		t.Fatal("wrong epoch")
	}
	refused(t, dst, last, ErrEpoch)
	requireError(t, q.Acknowledge(last.receipt()), ErrEpoch)
	requireError(t, q.ConfirmSeed(SeedReceipt{a}), ErrEpoch)
	produce(t, q, b.Boundary(), []byte{0, 0, 0, 1, 'X'})
	requireOK(t, q.CatchUp())
	r, err := q.Next()
	requireOK(t, err)
	requireOK(t, q.Acknowledge(apply(t, dst, r)))
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	requireOK(t, s.Close())
	s = reopenSelector(t, dir, a)
	requireActive(t, s, b)
	checkImage(t, filepath.Join(dir, ReplacementSlot), []byte("1234"), []byte("1X34"), 1)
	after, err := os.ReadFile(oldPath)
	requireOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("modified previous target")
	}
	old, err := OpenBufferedSource(filepath.Join(dir, OriginalSlot), a)
	requireOK(t, err)
	keep(t, old)
	r, err = old.Next()
	requireOK(t, err)
	if r.receipt() != last.receipt() || old.head().Cursor != 94 {
		t.Fatal("discarded old input")
	}
}

func TestSelectorRejectsUnsafeSwitch(t *testing.T) {
	dir, s, a, b, _ := selectorFixture(t, "1230")
	requireError(t, s.Switch(b), ErrSeed)
	for _, cursor := range []uint64{93, 95} {
		bad := b
		bad.Seed.Cursor = cursor
		requireError(t, s.Switch(bad), ErrSequence)
	}
	bad := b
	bad.Job = "other"
	requireError(t, s.Switch(bad), ErrStream)
	bad = b
	bad.Volume = "other"
	requireError(t, s.Switch(bad), ErrStream)
	requireOK(t, s.Close())
	requireActive(t, reopenSelector(t, dir, a), a)
}

func TestSelectorPublicationFailures(t *testing.T) {
	for _, stage := range []string{"write", "partial", "sync", "rename", "directory", "confirm-write", "confirm-sync"} {
		t.Run(stage, func(t *testing.T) {
			dir, s, a, b, _ := selectorFixture(t, "1234")
			s.wrap = func(f journalFile) journalFile {
				fault := &faultFile{journalFile: f, err: syscall.ENOSPC}
				switch stage {
				case "write":
					fault.failWrite = 1
				case "partial":
					fault.failWrite = 1
					fault.partial = 12
				case "sync":
					fault.failSync = 1
				}
				return fault
			}
			if stage == "rename" {
				s.rename = func(string, string) error { return syscall.ENOSPC }
			}
			if stage == "directory" {
				s.flush = func(string) error { return syscall.ENOSPC }
			}
			if stage == "confirm-write" {
				s.lock = &faultFile{journalFile: s.lock, failWrite: 1, err: syscall.ENOSPC}
			}
			if stage == "confirm-sync" {
				s.lock = &faultFile{journalFile: s.lock, failSync: 1, err: syscall.ENOSPC}
			}
			requireError(t, s.Switch(b), syscall.ENOSPC)
			_, _, _, err := s.OpenActive()
			requireError(t, err, syscall.ENOSPC)
			requireOK(t, s.Close())
			s = reopenSelector(t, dir, a)
			want := a
			if stage == "directory" || stage == "confirm-write" || stage == "confirm-sync" {
				want = b
			}
			requireActive(t, s, want)
			requireOK(t, s.Switch(b))
			requireActive(t, s, b)
		})
	}
}

func TestSelectorProcessExit(t *testing.T) {
	const key = "SIMM_TEST_SELECTION_EXIT"
	if stage := os.Getenv(key); stage != "" {
		a, b := selectorIDs(t)
		s := reopenSelector(t, ".", a)
		switch stage {
		case "staged":
			s.wrap = func(f journalFile) journalFile { return &crashAfterSync{f, 1} }
		case "renamed":
			s.flush = func(string) error { os.Exit(42); return nil }
		case "flushed":
			s.flush = func(dir string) error { requireOK(t, syncDirectory(dir)); os.Exit(42); return nil }
		}
		t.Fatalf("did not exit: %v", s.Switch(b))
	}
	for _, stage := range []string{"staged", "renamed", "flushed"} {
		t.Run(stage, func(t *testing.T) {
			dir, s, a, b, _ := budgetFixture(t, "1234", equalSlotBudget)
			requireOK(t, s.Close())
			exe, err := os.Executable()
			requireOK(t, err)
			attempts := 1
			if stage == "staged" {
				attempts = 3
			}
			for i := 0; i < attempts; i++ {
				cmd := exec.Command(exe, "-test.run=^TestSelectorProcessExit$")
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), key+"="+stage)
				out, err := cmd.CombinedOutput()
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 42 {
					t.Fatalf("child: %v %s", err, out)
				}
				if stage == "staged" {
					entries, err := os.ReadDir(dir)
					requireOK(t, err)
					info, err := os.Stat(filepath.Join(dir, "selection.tmp"))
					requireOK(t, err)
					if len(entries) != 5 || info.Size() > headerSize {
						t.Fatal("publication exceeded the single scratch page")
					}
				}
			}
			s = reopenSelector(t, dir, a)
			want := b
			if stage == "staged" {
				want = a
			}
			requireActive(t, s, want)
			requireOK(t, s.Switch(b))
			requireActive(t, s, b)
		})
	}
}

func TestSelectorDamageNeverFallsBack(t *testing.T) {
	for _, stage := range []string{"missing", "corrupt", "truncated", "target", "input", "rollback", "torn-confirmation"} {
		t.Run(stage, func(t *testing.T) {
			dir, s, a, b, _ := selectorFixture(t, "1234")
			prior, err := os.ReadFile(s.path())
			requireOK(t, err)
			requireOK(t, s.Switch(b))
			requireOK(t, s.Close())
			path := s.path()
			switch stage {
			case "rollback":
				requireOK(t, os.WriteFile(path, prior, 0600))
			case "torn-confirmation":
				requireOK(t, os.Truncate(filepath.Join(dir, "selector.lock"), 12))
			case "missing":
				requireOK(t, os.Remove(path))
			case "truncated":
				requireOK(t, os.Truncate(path, 8))
			default:
				if stage == "target" {
					path = filepath.Join(dir, ReplacementSlot, "target.crq")
				}
				if stage == "input" {
					path = filepath.Join(dir, ReplacementSlot, "capture.head")
				}
				data, err := os.ReadFile(path)
				requireOK(t, err)
				data[len(data)-1] ^= 1
				requireOK(t, os.WriteFile(path, data, 0600))
			}
			got, err := OpenSelector(dir, a)
			requireError(t, err, ErrReconcile)
			if got != nil {
				t.Fatal("opened stale pair")
			}
		})
	}
}

func TestSelectorInterruptedSeed(t *testing.T) {
	for _, stage := range []string{"seed-write", "seed-sync", "header-write", "header-sync", "source-write", "source-sync"} {
		t.Run(stage, func(t *testing.T) {
			dir, s, a, b, _ := selectorFixture(t, "")
			slot := filepath.Join(dir, ReplacementSlot)
			requireOK(t, os.Mkdir(slot, 0700))
			q := newBuffered(t, slot, b, 128, 128)
			dst, err := CreateTarget(slot, b, 128)
			requireOK(t, err)
			keep(t, dst)
			f := &faultFile{journalFile: dst.file, err: syscall.ENOSPC}
			switch stage {
			case "seed-write":
				f.failWrite = 1
				f.partial = 2
			case "seed-sync":
				f.failSync = 1
			case "header-write":
				f.failWrite = 2
			case "header-sync":
				f.failSync = 2
			case "source-write":
				q.file = &faultFile{journalFile: q.file, failWrite: 1, err: syscall.ENOSPC}
			case "source-sync":
				q.file = &faultFile{journalFile: q.file, failSync: 1, err: syscall.ENOSPC}
			}
			dst.file = f
			proof, err := dst.InstallSeed(b, bytes.NewBufferString("1234"))
			if err == nil {
				err = q.ConfirmSeed(proof)
			}
			requireError(t, err, syscall.ENOSPC)
			requireOK(t, q.Close())
			requireOK(t, dst.Close())
			requireOK(t, s.Close())
			s = reopenSelector(t, dir, a)
			requireActive(t, s, a)
			if stage != "source-sync" {
				requireError(t, s.Switch(b), ErrPhase)
			}
			requireOK(t, s.Stage(b, SlotLimits{128, 128, 128}, bytes.NewBufferString("1234")))
			requireOK(t, s.Switch(b))
			requireActive(t, s, b)
		})
	}
}

func TestSelectorRefusesAdvancedReplacementAndMalformedPatches(t *testing.T) {
	for _, stage := range []string{"advanced", "paused", "short", "outside"} {
		t.Run(stage, func(t *testing.T) {
			image := "1234"
			if stage == "outside" || stage == "short" {
				image = ""
			}
			dir, s, a, b, _ := selectorFixture(t, image)
			want := ErrPhase
			switch stage {
			case "advanced", "paused":
				fresh := resumeBuffered(t, filepath.Join(dir, ReplacementSlot), b)
				if stage == "advanced" {
					produce(t, fresh, b.Boundary(), []byte{0, 0, 0, 0, 'x'})
				} else {
					requireOK(t, fresh.SetPaused(b, 1, true))
					want = ErrPaused
				}
				requireOK(t, fresh.Close())
			default:
				_, q, dst, err := s.OpenActive()
				requireOK(t, err)
				patch := []byte{0, 0, 0, 4, 'x'}
				if stage == "short" {
					patch = patch[:3]
				}
				produce(t, q, q.head(), patch)
				requireOK(t, q.Close())
				requireOK(t, dst.Close())
				requireError(t, s.Switch(b), ErrSequence)
				b.Seed.Cursor++
				current, target := stagedPair(t, filepath.Join(dir, ReplacementSlot), b, "1234")
				requireOK(t, current.Close())
				requireOK(t, target.Close())
				want = ErrPayload
			}
			requireError(t, s.Switch(b), want)
			id, q, dst, err := s.OpenActive()
			requireOK(t, err)
			requireOK(t, q.Close())
			requireOK(t, dst.Close())
			if id != a {
				t.Fatal("selected unsafe candidate")
			}
		})
	}
}
