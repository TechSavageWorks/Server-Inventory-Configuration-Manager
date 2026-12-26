//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// No intermediate state is mounted, published or returned to the host.
// Pass only copies reconstructed from the two already closed histories
// through the standard input pipe of the verified local SQL inspector.
func TestVolumePairLedgerCombinations(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		os.Getenv("SIMM_JOINT_STATES") != "inspect" || os.Getenv("SIMM_LEDGER_MOUNT") != "" || os.Getenv("SIMM_JOINT_INPUTS") != "" {
		t.Fatal("expected the disposable receiver state supervisor")
	}
	exe := verifiedLedgerTool(t, os.Getenv("SIMM_LEDGER_INSPECTOR"), os.Getenv("SIMM_LEDGER_HASH"))
	proof := checkJointSeedReceipt(t, "SIMM909-DST", epoch, 2)
	var series [2]jointSeries
	actual := checkJointTimeline(t, "SIMM909-DST", epoch, &series)
	if proof.Pair() != actual.Pair() {
		t.Fatal("history differs from baseline")
	}
	var bundle bytes.Buffer
	for _, leg := range series {
		for _, image := range leg {
			bundle.Write(image)
		}
	}
	if bundle.Len() != len(series)*len(series[0])*LedgerSize {
		t.Fatal("missing observed state")
	}
	hash := sha256.Sum256(bundle.Bytes())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.v", "-test.timeout=90s", "-test.run=^TestVolumePairLedgerStates$")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = bytes.NewReader(bundle.Bytes())
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("--- PASS: TestVolumePairLedgerStates ")) ||
		!bytes.Contains(out, []byte("17 matched, 272 mixed, 17 reversed, balanced history substitution refused")) ||
		bytes.Contains(out, []byte("--- SKIP:")) {
		t.Fatalf("paired state inspection failed %v, %.1300s", err, out)
	}
	if sha256.Sum256(bundle.Bytes()) != hash {
		t.Fatal("changed observed states")
	}
	// The child checks both receipts and the exact proof and history again.
	// Reopen the complete journals independently after its private files close.
	fail(t, proof.CheckReceipts(transferRoot(epoch, "target")))
	fail(t, proof.CheckStage(transferRoot(epoch, "joint")+"-seed"))
	t.Logf("34 observed member states, %s", out)
}
