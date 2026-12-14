//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	cr "serverinventory/internal/continuousrepl"
)

func pairedJournal(dir string, leg int) string {
	return filepath.Join(dir, jointName(leg)+"-target", "target.crq")
}

func pairedJournalHash(t *testing.T, dir string, leg int) [sha256.Size]byte {
	t.Helper()
	path := pairedJournal(dir, leg)
	info, err := os.Lstat(path)
	fail(t, err)
	const seedEnd = 4096 + scratchBytes + 8
	if !info.Mode().IsRegular() || info.Size() <= seedEnd || info.Size() > seedEnd+NTFSHistory {
		t.Fatal("unexpected closed target length")
	}
	f, err := os.Open(path)
	fail(t, err)
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, info.Size()+1))
	fail(t, errors.Join(err, f.Close()))
	if n != info.Size() {
		t.Fatal("closed target changed length")
	}
	var sum [sha256.Size]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

// Independently parse a clean, previously delivered journal. Do not copy
// its header as a substitute for installing the seed and applying records.
func writePrivateLeg(t *testing.T, good, tmp string, leg int, m PointSeal, short bool) cr.Position {
	t.Helper()
	records, seed := receivedFramesAt(t, filepath.Join(good, jointName(leg)), m.Tip, 3)
	if len(records) < 2 || m.Tip.Cursor != uint64(len(records)) {
		t.Fatal("expected a complete zero-based stream")
	}
	if short {
		// A perfectly readable receipt, paused at the same generation, but
		// from before the final marker or at the interrupted writer.
		n := m.Tip.Cursor - 1
		if m.Crash != nil {
			n = m.Crash.Cursor
		}
		if n == 0 || n >= m.Tip.Cursor {
			t.Fatal("invalid earlier prefix")
		}
		records = records[:n]
	}
	id := m.Tip.Stream
	dst := filepath.Dir(pairedJournal(tmp, leg))
	fail(t, os.Mkdir(dst, 0700))
	target, err := cr.CreateTarget(dst, id, NTFSHistory)
	fail(t, err)
	defer target.Close()
	_, err = target.InstallSeed(id, io.MultiReader(seed, bytes.NewReader(make([]byte, 8))))
	fail(t, errors.Join(err, seed.Close()))
	fail(t, target.SetPaused(id, 1, true))
	fail(t, target.SetPaused(id, 2, false))
	cursor := id.Boundary()
	for _, r := range records {
		cursor, err = cursor.Advance(r.Payload)
		fail(t, err)
		if cursor.Digest != r.Digest || cursor.Cursor != r.Sequence {
			t.Fatal("record differs from the observed chain")
		}
		_, err = target.Apply(r)
		fail(t, err)
	}
	fail(t, target.SetPaused(id, 3, true))
	fail(t, target.CheckFrozenTarget(cursor, 3))
	fail(t, target.Close())
	if (cursor == m.Tip) == short {
		t.Fatal("wrong journal boundary")
	}
	return cursor
}

func checkPrivatePair(t *testing.T, proof JointProof, good, old string, prefix [2]cr.Position, mask int) {
	t.Helper()
	var pair [2]*cr.Target
	for leg, m := range proof.Members {
		base, want := good, m.Tip
		if mask&(1<<leg) != 0 {
			base, want = old, prefix[leg]
		}
		target, err := cr.OpenTarget(filepath.Dir(pairedJournal(base, leg)), m.Tip.Stream)
		fail(t, err)
		defer target.Close()
		fail(t, target.CheckFrozenTarget(want, 3))
		pair[leg] = target
	}
	err := proof.Pair().CheckTargets(pair)
	if mask == 0 {
		fail(t, err)
	} else if !errors.Is(err, cr.ErrSequence) {
		t.Fatalf("stale combination %d, expected sequence refusal, got %v", mask, err)
	}
}

// Change just one byte halfway through the seed of a new private test
// file. No path supplied by the caller or saved receiver can be edited.
func changePrivateSeed(t *testing.T, dir string, leg int, id cr.Stream) {
	t.Helper()
	path := pairedJournal(dir, leg)
	for _, p := range []string{dir, filepath.Dir(path), path} {
		info, err := os.Lstat(p)
		fail(t, err)
		if info.Mode()&os.ModeSymlink != 0 || p == path && !info.Mode().IsRegular() || p != path && !info.IsDir() {
			t.Fatal("unexpected private workspace")
		}
	}
	owner := filepath.Dir(filepath.Dir(dir))
	if filepath.Dir(owner) != filepath.Clean(os.TempDir()) || !strings.HasPrefix(filepath.Base(owner), t.Name()) || filepath.Base(dir) != "earlier" {
		t.Fatal("unexpected earlier workspace")
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	fail(t, err)
	defer f.Close()
	var b [1]byte
	const at = 4096 + scratchBytes/2
	_, err = f.ReadAt(b[:], at)
	fail(t, err)
	b[0] ^= 1
	_, err = f.WriteAt(b[:], at)
	fail(t, err)
	fail(t, errors.Join(f.Sync(), f.Close()))
	unexpected, err := cr.OpenTarget(filepath.Dir(path), id)
	if unexpected != nil {
		_ = unexpected.Close()
		t.Fatal("changed seed reopened")
	}
	if !errors.Is(err, cr.ErrReconcile) || !errors.Is(err, cr.ErrSeed) {
		t.Fatalf("wrong seed refusal %v", err)
	}
}

func TestVolumePairLedgerRebuild(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		os.Getenv("SIMM_JOINT_INPUTS") != "" || os.Getenv("SIMM_LEDGER_MOUNT") != "" || os.Getenv("SIMM_JOINT_STATES") != "" {
		t.Fatal("requires the offline disposable receiver")
	}
	var free uint64
	fail(t, windows.GetDiskFreeSpaceEx(windows.StringToUTF16Ptr(os.TempDir()), &free, nil, nil))
	if free < 4<<30 {
		t.Fatal("insufficient space for private journals")
	}
	proof := checkJointSeedReceipt(t, "SIMM909-DST", epoch, 2)
	good := transferRoot(epoch, "target")
	fail(t, proof.CheckReceipts(good))
	root := t.TempDir()
	old := filepath.Join(root, "earlier")
	fresh := filepath.Join(root, "rebuilt")
	fail(t, os.Mkdir(old, 0700))
	var expected [2][32]byte
	var prefix [2]cr.Position
	for leg, m := range proof.Members {
		expected[leg] = pairedJournalHash(t, good, leg)
		prefix[leg] = writePrivateLeg(t, good, old, leg, m, true)
	}
	for mask := 0; mask < 4; mask++ {
		checkPrivatePair(t, proof, good, old, prefix, mask)
	}
	for leg, m := range proof.Members {
		changePrivateSeed(t, old, leg, m.Tip.Stream)
	}
	start := time.Now()
	fail(t, os.Mkdir(fresh, 0700))
	for leg, m := range proof.Members {
		writePrivateLeg(t, good, fresh, leg, m, false)
		if leg == 0 && !errors.Is(proof.CheckReceipts(fresh), os.ErrNotExist) {
			t.Fatal("incomplete rebuild did not report missing peer")
		}
	}
	fail(t, proof.CheckReceipts(fresh))
	for leg := range proof.Members {
		if pairedJournalHash(t, fresh, leg) != expected[leg] || pairedJournalHash(t, good, leg) != expected[leg] {
			t.Fatal("rebuilt or original journal changed")
		}
	}
	fail(t, proof.CheckReceipts(good))
	fail(t, proof.CheckStage(transferRoot(epoch, "joint")+"-seed"))
	t.Logf("earlier receipts %d/%d rejected in three combinations, two damaged seeds refused, exact paired rebuild and original verification in %s", prefix[0].Cursor, prefix[1].Cursor, time.Since(start))
}
