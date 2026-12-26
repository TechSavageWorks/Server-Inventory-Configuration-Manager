//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// The sender may be restarted after the first receipt and before any
// credit connection. Neither retrying debit nor treating both as sent is
// a valid interpretation of this paused state.
func TestVolumePairLedgerHalf(t *testing.T) {
	role := os.Getenv("SIMM_VOLUME_LAB")
	if role != "SIMM909-SRC" && role != "SIMM909-DST" {
		t.Skip("requires a paused first leg")
	}
	epoch := trial(t, role)
	p := checkJointSeedReceipt(t, role, epoch, 1)
	staged := transferRoot(epoch, "joint")
	if role == "SIMM909-SRC" {
		fail(t, p.CheckInputs(staged, 1))
		for _, stage := range []int{0, 2} {
			if err := p.CheckInputs(staged, stage); err == nil {
				t.Fatalf("accepted stage %d at interrupted handoff", stage)
			}
		}
		fail(t, p.CheckInputs(staged, 1))
		t.Log("debit confirmed and paused, credit still paused with no confirmed changes")
		return
	}

	root := transferRoot(epoch, "target")
	s := p.Members[0]
	check := func() {
		t.Helper()
		fail(t, p.CheckStage(staged+"-seed"))
		info, err := os.Lstat(root)
		fail(t, err)
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			t.Fatal("unexpected receiver path")
		}
		entries, err := os.ReadDir(root)
		fail(t, err)
		if len(entries) != 1 || entries[0].Name() != "debit-target" || !entries[0].IsDir() || entries[0].Type()&os.ModeSymlink != 0 {
			t.Fatal("unexpected receiver state during partial transfer")
		}
		d, err := cr.OpenTarget(filepath.Join(root, "debit-target"), s.Tip.Stream)
		fail(t, err)
		fail(t, errors.Join(d.CheckFrozenTarget(s.Tip, 3), d.Close()))
		if err = p.CheckReceipts(root); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected missing credit receipt, got %v", err)
		}
	}
	check()
	records, seed := receivedFramesAt(t, filepath.Join(root, "debit"), s.Tip, 3)
	initial, final, digest := replayJoint(t, s, records, seed, make([]byte, scratchBytes+8), filepath.Join(t.TempDir(), "cut"), nil)
	fail(t, seed.Close())
	if digest != p.Images[0] || sha256.Sum256(initial) != p.Initial[0] || sha256.Sum256(final) != s.File {
		t.Fatal("partial receiver replay differs from debit reference")
	}
	check()
	t.Log("only debit is complete, no credit receipt or published application files")
}
