//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	cr "serverinventory/internal/continuousrepl"
)

// Hold only the disposable transfer inputs, read-only and without
// sharing. Closing the test's handles makes all five files available
// again. Never rename, truncate or remove the original journals.
func holdJointInputs(t *testing.T, epoch string) func() {
	t.Helper()
	stage := transferRoot(epoch, "joint-seed")
	good := transferRoot(epoch, "target")
	seed := transferRoot(os.Getenv("SIMM_JOINT_TRANSFER"), "target")
	var handles []windows.Handle
	closeAll := func() {
		for _, h := range handles {
			if err := windows.CloseHandle(h); err != nil {
				t.Error(err)
			}
		}
		handles = nil
	}
	t.Cleanup(closeAll)
	for _, path := range []string{
		pairedJournal(good, 0), pairedJournal(good, 1), filepath.Join(seed, "target.crq"),
		filepath.Join(stage, "debit.gz"), filepath.Join(stage, "credit.gz"),
	} {
		info, err := os.Lstat(path)
		fail(t, err)
		if !info.Mode().IsRegular() {
			t.Fatal("expected a closed transfer file")
		}
		name, err := windows.UTF16PtrFromString(path)
		fail(t, err)
		h, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		fail(t, err)
		handles = append(handles, h)
	}
	return closeAll
}

// Retain a real prefix of each received stream. Only the held seed
// at transaction 8 is common to all applications before the final cut.
// No authority to continue writes or publish a recovery point is supplied.
func TestVolumePairPriorPoint(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		os.Getenv("SIMM_LEDGER_MOUNT") != "readonly" || os.Getenv("SIMM_JOINT_INPUTS") != "" ||
		os.Getenv("SIMM_MOUNT_DEBIT") != "" || os.Getenv("SIMM_MOUNT_CREDIT") != "" || os.Getenv("SIMM_MOUNT_SEED") != "" ||
		os.Getenv("SIMM_APPLICATION_RETURN") != "" || os.Getenv("SIMM_INSPECT_MEMBER") != "" {
		t.Fatal("expected a private receiver and a separate prior point trial")
	}
	var free uint64
	fail(t, windows.GetDiskFreeSpaceEx(windows.StringToUTF16Ptr(os.TempDir()), &free, nil, nil))
	if free < 4<<30 {
		t.Fatal("insufficient space for earlier histories")
	}
	exe := verifiedLedgerTool(t, os.Getenv("SIMM_LEDGER_INSPECTOR"), os.Getenv("SIMM_LEDGER_HASH"))
	proof := checkJointSeedReceipt(t, "SIMM909-DST", epoch, 2)
	if proof.Applications == "" {
		t.Fatal("expected both application snapshots")
	}
	good := transferRoot(epoch, "target")
	old := t.TempDir()
	var before, partial [2][32]byte
	var prefix [2]cr.Position
	for i, m := range proof.Members {
		before[i] = pairedJournalHash(t, good, i)
		prefix[i] = writePrivateLeg(t, good, old, i, m, true)
		partial[i] = pairedJournalHash(t, old, i)
		if partial[i] == before[i] {
			t.Fatal("expected a different prefix")
		}
	}

	release := holdJointInputs(t, epoch)
	begin := time.Now()
	check := func() {
		t.Helper()
		checkPrivatePair(t, proof, old, old, prefix, 3)
		if !errors.Is(proof.CheckReceipts(good), windows.ERROR_SHARING_VIOLATION) {
			t.Fatal("complete journals still available")
		}
	}
	check()
	var disks [2]string
	image := make([]byte, scratchBytes)
	for i, m := range proof.Members {
		_, seed := receivedFramesAt(t, filepath.Join(old, jointName(i)), prefix[i], 3)
		_, err := io.ReadFull(seed, image)
		fail(t, errors.Join(err, seed.Close()))
		disks[i] = fixedDiskFile(t, image, m.Seed.Before)
	}
	inspectJointDisks(t, exe, disks, proof, "earlier", check)
	check()
	for i := range prefix {
		if pairedJournalHash(t, old, i) != partial[i] {
			t.Fatal("earlier journal changed")
		}
	}
	elapsed := time.Since(begin)
	release()
	again := checkJointSeedReceipt(t, "SIMM909-DST", epoch, 2)
	if proof.Pair() != again.Pair() || proof.Applications != again.Applications || proof.Initial != again.Initial {
		t.Fatal("original evidence changed")
	}
	for i := range prefix {
		if pairedJournalHash(t, good, i) != before[i] {
			t.Fatal("complete journal changed")
		}
	}
	t.Logf("prior recovery cursors=%d/%d accepted=8 refused=24 both orders, originals intact elapsed_ns=%d", prefix[0].Cursor, prefix[1].Cursor, elapsed.Nanoseconds())
}
