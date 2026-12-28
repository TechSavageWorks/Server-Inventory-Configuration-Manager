package continuousrepl

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

var allocationLimits = SlotLimits{101, 157, 211}

func checkFootprint(t *testing.T, dir string, budget int64) {
	t.Helper()
	var total int64
	requireOK(t, filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return err
	}))
	if total > budget {
		t.Fatalf("allocated %d logical bytes, budget %d", total, budget)
	}
}

func resumeAllocation(t *testing.T, dir string, a, b Stream, unchanged func()) {
	t.Helper()
	checkFootprint(t, dir, pairedBudget)
	s := reopenSelector(t, dir, a)
	requireActive(t, s, a)
	unchanged()
	requireOK(t, s.Stage(b, allocationLimits, bytes.NewBufferString("1234")))
	unchanged()
	requireOK(t, s.Close())
	checkFootprint(t, dir, pairedBudget)
	s = reopenSelector(t, dir, a)
	requireOK(t, s.Stage(b, allocationLimits, unreadSeed{t}))
	requireOK(t, s.Switch(b))
	requireActive(t, s, b)
	requireOK(t, s.Close())
	checkFootprint(t, dir, pairedBudget)
}

func TestAllocationDiskFull(t *testing.T) {
	parallelFileTrial(t)
	for _, name := range []string{"source.crq", "capture.crq", "capture.head", "target.crq"} {
		for _, point := range []string{"create", "empty", "write", "partial", "sync"} {
			t.Run(name+"/"+point, func(t *testing.T) {
				dir, s, a, b, _ := budgetFixture(t, "", pairedBudget)
				unchanged := unchangedOriginal(t, dir)
				s.openAllocation = func(path string, create bool) (*os.File, error) {
					if filepath.Base(path) == name {
						switch point {
						case "create":
							return nil, syscall.ENOSPC
						case "empty":
							f, err := openExclusive(path, create)
							requireOK(t, err)
							requireOK(t, f.Close())
							return nil, syscall.ENOSPC
						}
					}
					return openExclusive(path, create)
				}
				s.wrapAllocation = func(file string, f journalFile) journalFile {
					if file != name {
						return f
					}
					fault := &faultFile{journalFile: f, err: syscall.ENOSPC}
					switch point {
					case "write":
						fault.failWrite = 1
					case "partial":
						fault.failWrite, fault.partial = 1, 13
					case "sync":
						fault.failSync = 1
					}
					return fault
				}
				requireError(t, s.Stage(b, allocationLimits, unreadSeed{t}), syscall.ENOSPC)
				requireOK(t, s.Close())
				resumeAllocation(t, dir, a, b, unchanged)
			})
		}
	}
	t.Run("mkdir", func(t *testing.T) {
		dir, s, a, b, _ := budgetFixture(t, "", pairedBudget)
		unchanged := unchangedOriginal(t, dir)
		s.mkdir = func(string, os.FileMode) error { return syscall.ENOSPC }
		requireError(t, s.Stage(b, allocationLimits, unreadSeed{t}), syscall.ENOSPC)
		requireOK(t, s.Close())
		resumeAllocation(t, dir, a, b, unchanged)
	})
}

func TestAllocationReceiptFailure(t *testing.T) {
	parallelFileTrial(t)
	for n := 1; n <= 6; n++ {
		for _, point := range []string{"partial", "rename", "flush"} {
			t.Run(fmt.Sprintf("step%d/%s", n, point), func(t *testing.T) {
				dir, s, a, b, _ := budgetFixture(t, "", pairedBudget)
				unchanged := unchangedOriginal(t, dir)
				calls := 0
				s.wrap = func(f journalFile) journalFile {
					calls++
					if calls == n && point == "partial" {
						return &faultFile{journalFile: f, failWrite: 1, partial: 7, err: syscall.ENOSPC}
					}
					return f
				}
				s.rename = func(from, to string) error {
					if calls == n && point == "rename" {
						return syscall.ENOSPC
					}
					return os.Rename(from, to)
				}
				s.flush = func(path string) error {
					if calls == n && point == "flush" {
						return syscall.ENOSPC
					}
					return syncDirectory(path)
				}
				requireError(t, s.Stage(b, allocationLimits, unreadSeed{t}), syscall.ENOSPC)
				requireOK(t, s.Close())
				resumeAllocation(t, dir, a, b, unchanged)
			})
		}
	}
}

func TestAllocationProcessExit(t *testing.T) {
	const key = "SIMM_TEST_ALLOCATION_EXIT"
	if point := os.Getenv(key); point != "" {
		a, b := selectorIDs(t)
		s := reopenSelector(t, ".", a)
		s.mkdir = func(path string, mode os.FileMode) error {
			err := os.Mkdir(path, mode)
			if err == nil && point == "mkdir" {
				os.Exit(42)
			}
			return err
		}
		s.wrapAllocation = func(name string, f journalFile) journalFile {
			if point == name {
				return &crashAfterSync{f, 1}
			}
			return f
		}
		count := 0
		s.wrap = func(f journalFile) journalFile {
			count++
			if count == 6 && point == "receipt" {
				return &crashAfterSync{f, 1}
			}
			return f
		}
		t.Fatalf("no interruption: %v", s.Stage(b, allocationLimits, unreadSeed{t}))
	}
	for _, point := range []string{"mkdir", "source.crq", "capture.crq", "capture.head", "target.crq", "receipt"} {
		t.Run(point, func(t *testing.T) {
			dir, s, a, b, _ := budgetFixture(t, "", pairedBudget)
			unchanged := unchangedOriginal(t, dir)
			requireOK(t, s.Close())
			exe, err := os.Executable()
			requireOK(t, err)
			cmd := exec.Command(exe, "-test.run=^TestAllocationProcessExit$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), key+"="+point)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child: %v %s", err, out)
			}
			resumeAllocation(t, dir, a, b, unchanged)
		})
	}
}

// Interrupt the last file, leaving a committed queue, input and capture head.
func partialSlot(t *testing.T) (string, *EpochSelector, Stream, Stream, func()) {
	t.Helper()
	dir, s, a, b, _ := budgetFixture(t, "", pairedBudget)
	unchanged := unchangedOriginal(t, dir)
	s.wrapAllocation = func(name string, f journalFile) journalFile {
		if name == "target.crq" {
			return &faultFile{journalFile: f, failWrite: 1, partial: 9, err: syscall.ENOSPC}
		}
		return f
	}
	requireError(t, s.Stage(b, allocationLimits, unreadSeed{t}), syscall.ENOSPC)
	requireOK(t, s.Close())
	return dir, reopenSelector(t, dir, a), a, b, unchanged
}

func TestAllocationRequiresExactRetry(t *testing.T) {
	dir, s, a, b, unchanged := partialSlot(t)
	wrong := b
	wrong.Epoch = "0123456789abcdef0123456789abcdef"
	requireError(t, s.Stage(wrong, allocationLimits, unreadSeed{t}), ErrReconcile)
	wrong = b
	wrong.Seed.Digest[0] ^= 1
	requireError(t, s.Stage(wrong, allocationLimits, unreadSeed{t}), ErrReconcile)
	requireError(t, s.Stage(b, SlotLimits{100, 157, 211}, unreadSeed{t}), ErrReconcile)
	requireError(t, s.Stage(b, SlotLimits{102, 157, 211}, unreadSeed{t}), ErrBudget)
	unchanged()
	_, q, dst, err := s.OpenActive()
	requireOK(t, err)
	requireOK(t, q.SetPaused(a, 1, true))
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	requireError(t, s.Stage(b, allocationLimits, unreadSeed{t}), ErrPaused)
	_, q, dst, err = s.OpenActive()
	requireOK(t, err)
	requireOK(t, q.SetPaused(a, 2, false))
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	// The deliberate pause and resume changed the original generation.
	unchanged = unchangedOriginal(t, dir)
	requireOK(t, s.Close())
	resumeAllocation(t, dir, a, b, unchanged)
}

func TestAllocationPreservesEvidence(t *testing.T) {
	for _, damage := range []string{"missing", "committed", "partial", "short", "foreign", "receipt", "no-receipt", "redirect"} {
		t.Run(damage, func(t *testing.T) {
			dir, s, a, b, unchanged := partialSlot(t)
			slot := filepath.Join(dir, ReplacementSlot)
			path := filepath.Join(slot, "target.crq")
			switch damage {
			case "missing":
				path = filepath.Join(slot, "capture.head")
				requireOK(t, os.Remove(path))
			case "committed":
				path = filepath.Join(slot, "source.crq")
				requireOK(t, os.WriteFile(path, make([]byte, 4096+101), 0600))
			case "partial":
				data, err := os.ReadFile(path)
				requireOK(t, err)
				data[0] ^= 1
				requireOK(t, os.WriteFile(path, data, 0600))
			case "short":
				requireOK(t, os.Truncate(path, 1))
			case "foreign":
				path = filepath.Join(slot, "unknown")
				requireOK(t, os.WriteFile(path, []byte("preserve"), 0600))
			case "receipt", "no-receipt":
				path = filepath.Join(dir, "allocation.crs")
				if damage == "no-receipt" {
					requireOK(t, os.Remove(path))
				} else {
					data, err := os.ReadFile(path)
					requireOK(t, err)
					data[1] ^= 1
					requireOK(t, os.WriteFile(path, data, 0600))
				}
			case "redirect":
				requireOK(t, os.Remove(path))
				requireOK(t, os.Mkdir(path, 0700))
			}
			before, readErr := os.ReadFile(path)
			requireError(t, s.Stage(b, allocationLimits, unreadSeed{t}), ErrReconcile)
			after, err := os.ReadFile(path)
			if !bytes.Equal(before, after) || (readErr == nil) != (err == nil) || os.IsNotExist(readErr) != os.IsNotExist(err) {
				t.Fatal("changed damaged or missing evidence")
			}
			requireActive(t, s, a)
			unchanged()
		})
	}
}

func TestAllocationStaleCursor(t *testing.T) {
	dir, s, a, b, _ := partialSlot(t)
	_, q, dst, err := s.OpenActive()
	requireOK(t, err)
	tip := produce(t, q, q.head(), []byte{0, 0, 0, 0, 'x'})
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	requireOK(t, s.Close())
	s = reopenSelector(t, dir, a)
	unchanged := unchangedOriginal(t, dir)
	requireError(t, s.Stage(b, allocationLimits, unreadSeed{t}), ErrSequence)
	requireError(t, s.Switch(b), ErrSequence)
	b.Seed.Cursor = tip.Cursor
	requireError(t, s.Stage(b, allocationLimits, unreadSeed{t}), ErrReconcile)
	unchanged()
}

func TestAllocationCannotBypassReceipt(t *testing.T) {
	dir, s, a, b, _ := budgetFixture(t, "", pairedBudget)
	unchanged := unchangedOriginal(t, dir)
	s.mkdir = func(string, os.FileMode) error { return syscall.ENOSPC }
	requireError(t, s.Stage(b, allocationLimits, unreadSeed{t}), syscall.ENOSPC)
	requireOK(t, s.Close())
	// Even a fully seeded pair placed here by a different owner cannot
	// turn an unfinished allocation into a successful switch.
	q, dst := stagedPair(t, filepath.Join(dir, ReplacementSlot), b, "1234")
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	s = reopenSelector(t, dir, a)
	requireError(t, s.Switch(b), ErrReconcile)
	requireError(t, s.Stage(b, allocationLimits, unreadSeed{t}), ErrReconcile)
	requireActive(t, s, a)
	unchanged()
}

func TestAllocationMissingDirectory(t *testing.T) {
	dir, s, a, b, _ := budgetFixture(t, "", pairedBudget)
	requireOK(t, s.Stage(b, allocationLimits, bytes.NewBufferString("1234")))
	requireOK(t, s.Close())
	slot := filepath.Join(dir, ReplacementSlot)
	requireOK(t, os.Rename(slot, filepath.Join(t.TempDir(), "retained")))
	s = reopenSelector(t, dir, a)
	if err := s.Stage(b, allocationLimits, unreadSeed{t}); err == nil {
		t.Fatal("rebuilt missing replacement")
	}
	if _, err := os.Stat(slot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recreated missing slot: %v", err)
	}
	requireActive(t, s, a)
}
