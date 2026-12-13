//go:build windows && simm_repl_lab

package continuousrepl

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// Use TEMP on a new 96 MiB disposable NTFS VHDX. Never fill an arbitrary
// volume. Reserve a fixed amount and request a queue larger than the
// remaining space, leaving room for metadata and journal recovery.
func TestLabNTFSAllocationRecovery(t *testing.T) {
	if os.Getenv("SIMM_LAB_NTFS") != "disposable" {
		t.Skip("requires a dedicated disposable NTFS volume")
	}
	const mib = 1 << 20
	dir, s, a, b, _ := budgetFixture(t, "", 70*mib)
	path, err := windows.UTF16PtrFromString(dir + "\\")
	requireOK(t, err)
	var root [windows.MAX_PATH]uint16
	var label, fs [64]uint16
	requireOK(t, windows.GetVolumePathName(path, &root[0], uint32(len(root))))
	requireOK(t, windows.GetVolumeInformation(&root[0], &label[0], uint32(len(label)), nil, nil, nil, &fs[0], uint32(len(fs))))
	if windows.UTF16ToString(label[:]) != "SIMM909LAB" || windows.UTF16ToString(fs[:]) != "NTFS" {
		t.Fatal("TEMP must point to a disposable NTFS volume labeled SIMM909LAB")
	}
	var free, total uint64
	space := func() {
		t.Helper()
		requireOK(t, windows.GetDiskFreeSpaceEx(path, &free, &total, nil))
	}
	space()
	if total > 96*mib || free < 72*mib {
		t.Fatalf("expected disposable NTFS scratch space, total=%d free=%d", total, free)
	}
	unchanged := unchangedOriginal(t, dir)
	reserve := filepath.Join(dir, "reserve")
	f, err := os.OpenFile(reserve, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	requireOK(t, err)
	defer f.Close()
	requireOK(t, f.Truncate(40*mib))
	requireOK(t, f.Sync())
	requireOK(t, f.Close())
	space()
	if free >= 64*mib || free < 16*mib {
		t.Fatalf("unsafe allocation test precondition, free=%d", free)
	}
	limits := SlotLimits{Queue: 64 * mib, Input: 128, History: 82}
	err = s.Stage(b, limits, unreadSeed{t})
	if !errors.Is(err, windows.ERROR_DISK_FULL) {
		t.Fatalf("expected native disk full, got %v", err)
	}
	t.Logf("volume=%d free=%d queue=%d ERROR_DISK_FULL", total, free, limits.Queue)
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
