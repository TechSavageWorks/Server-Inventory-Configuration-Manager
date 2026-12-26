//go:build windows && simm_repl_lab

package continuousrepl

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

const labMiB = 1 << 20

// Check the actual volume before creating even the first fixture file.
func labFreeSpace(t *testing.T) uint64 {
	t.Helper()
	if os.Getenv("SIMM_LAB_NTFS") != "disposable" {
		t.Skip("requires a dedicated disposable NTFS volume")
	}
	dir := filepath.Clean(os.TempDir())
	path, err := windows.UTF16PtrFromString(strings.TrimRight(dir, "\\") + "\\")
	requireOK(t, err)
	var root [windows.MAX_PATH]uint16
	var label, fs [64]uint16
	requireOK(t, windows.GetVolumePathName(path, &root[0], uint32(len(root))))
	requireOK(t, windows.GetVolumeInformation(&root[0], &label[0], uint32(len(label)), nil, nil, nil, &fs[0], uint32(len(fs))))
	if windows.UTF16ToString(label[:]) != "SIMM909LAB" || windows.UTF16ToString(fs[:]) != "NTFS" {
		t.Fatal("TEMP must point to a disposable NTFS volume labeled SIMM909LAB")
	}
	var free, total uint64
	requireOK(t, windows.GetDiskFreeSpaceEx(path, &free, &total, nil))
	if total > 96*labMiB || total < 72*labMiB {
		t.Fatalf("expected disposable NTFS scratch space, total=%d free=%d", total, free)
	}
	return free
}

func labReserve(t *testing.T, dir string, size int64) string {
	t.Helper()
	reserve := filepath.Join(dir, "reserve")
	f, err := os.OpenFile(reserve, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	requireOK(t, err)
	defer f.Close()
	requireOK(t, f.Truncate(size))
	requireOK(t, f.Sync())
	requireOK(t, f.Close())
	return reserve
}

// Reserve a fixed amount and request a queue larger than the remaining
// space, leaving room for metadata and journal recovery.
func TestLabNTFSAllocationRecovery(t *testing.T) {
	if free := labFreeSpace(t); free < 72*labMiB {
		t.Fatalf("expected fresh volume, free=%d", free)
	}
	dir, s, a, b, _ := budgetFixture(t, "", 70*labMiB)
	unchanged := unchangedOriginal(t, dir)
	reserve := labReserve(t, dir, 40*labMiB)
	free := labFreeSpace(t)
	if free >= 64*labMiB || free < 16*labMiB {
		t.Fatalf("unsafe allocation test precondition, free=%d", free)
	}
	limits := SlotLimits{Queue: 64 * labMiB, Input: 128, History: 82}
	err := s.Stage(b, limits, unreadSeed{t})
	if !errors.Is(err, windows.ERROR_DISK_FULL) {
		t.Fatalf("expected native disk full, got %v", err)
	}
	t.Logf("free=%d queue=%d ERROR_DISK_FULL", free, limits.Queue)
	requireOK(t, s.Close())
	unchanged()
	s = reopenSelector(t, dir, a)
	requireActive(t, s, a)
	requireOK(t, os.Remove(reserve))
	requireOK(t, s.Stage(b, limits, bytes.NewBufferString("1234")))
	unchanged()
	requireOK(t, s.Switch(b))
	requireOK(t, s.Close())
	s = reopenSelector(t, dir, a)
	requireActive(t, s, b)
	checkImage(t, filepath.Join(dir, s.choice.slot()), []byte("1234"), []byte("1234"), 0)
	requireOK(t, s.Close())
}

// Unlike t.TempDir, this unique case survives two independent guest boots.
// The operator supplies a fresh 128-bit case ID and discards the scratch
// VHDX afterward. A retry never initializes or guesses a missing case.
func TestLabNTFSRestart(t *testing.T) {
	free := labFreeSpace(t)
	phase := os.Getenv("SIMM_LAB_PHASE")
	run := os.Getenv("SIMM_LAB_CASE")
	if phase == "" && run == "" {
		t.Skip("requires a multi-boot trial")
	}
	if _, err := NewCheckpoint(run); err != nil {
		t.Fatal("expected a fresh 32-digit lowercase hexadecimal case ID")
	}
	dir := filepath.Join(os.TempDir(), "simm909-"+run)
	id := measured(t, 90, []byte("0000"))
	id.Epoch = run
	const queue = 32 * labMiB
	if phase == "fill" {
		if free < 72*labMiB {
			t.Fatalf("expected fresh volume, free=%d", free)
		}
		requireOK(t, os.Mkdir(dir, 0700))
		slot := filepath.Join(dir, OriginalSlot)
		requireOK(t, os.Mkdir(slot, 0700))
		q := newBuffered(t, slot, id, queue, 128)
		dst, err := CreateTarget(slot, id, 82)
		requireOK(t, err)
		keep(t, dst)
		proof, err := dst.InstallSeed(id, bytes.NewBufferString("0000"))
		requireOK(t, err)
		requireOK(t, q.ConfirmSeed(proof))
		requireOK(t, q.Close())
		requireOK(t, dst.Close())
		s, err := CreateSelector(dir, id, 70*labMiB)
		requireOK(t, err)
		keep(t, s)
		fillGeneration(t, s, id, "1234")
		reopenFullGeneration(t, s, id)
		unchanged := unchangedOriginal(t, dir)
		free = labFreeSpace(t)
		if free < 32*labMiB || free > 64*labMiB {
			t.Fatalf("unexpected initial queue allocation, free=%d", free)
		}
		labReserve(t, dir, int64(free)-20*labMiB)
		free = labFreeSpace(t)
		if free < 16*labMiB || free >= queue {
			t.Fatalf("unsafe reserve, free=%d", free)
		}
		_, err = s.RollIfFull()
		requireError(t, err, windows.ERROR_DISK_FULL)
		requireOK(t, s.Close())
		unchanged()
		t.Logf("ERROR_DISK_FULL free=%d queue=%d original unchanged", free, queue)
		return
	}
	if phase != "resume" && phase != "verify" {
		t.Fatal("expected fill, resume or verify")
	}
	info, err := os.Lstat(dir)
	requireOK(t, err)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("expected existing lab case directory")
	}
	s := reopenSelector(t, dir, id)
	if phase == "resume" {
		reopenFullGeneration(t, s, id)
		unchanged := unchangedOriginal(t, dir)
		_, err := s.RollIfFull()
		requireError(t, err, windows.ERROR_DISK_FULL)
		unchanged()
		requireOK(t, os.Remove(filepath.Join(dir, "reserve")))
		next, err := s.RollIfFull()
		requireOK(t, err)
		if next.Seed.Cursor != 94 || s.choice.Generation != 1 {
			t.Fatal("wrong recovered boundary")
		}
		checkImage(t, filepath.Join(dir, ReplacementSlot), []byte("1234"), []byte("1234"), 0)
		fillGeneration(t, s, next, "5678")
		reopenFullGeneration(t, s, next)
		t.Log("repeated ERROR_DISK_FULL, switched at 94, queued through 98")
	} else {
		if s.choice.Generation != 1 || s.choice.Active.Seed.Cursor != 94 {
			t.Fatal("wrong recovered selector")
		}
		reopenFullGeneration(t, s, s.choice.Active)
		next, err := s.RollIfFull()
		requireOK(t, err)
		if next.Seed.Cursor != 98 || s.choice.Generation != 2 {
			t.Fatal("wrong reuse boundary")
		}
		requireOK(t, s.Close())
		s = reopenSelector(t, dir, id)
		requireActive(t, s, next)
		checkImage(t, filepath.Join(dir, OriginalSlot), []byte("5678"), []byte("5678"), 0)
		again, err := s.RollIfFull()
		requireOK(t, err)
		if again != next {
			t.Fatal("retry rolled twice")
		}
		t.Log("retired slot reused once, reopened image 5678 at cursor 98")
	}
	requireOK(t, s.Close())
}
