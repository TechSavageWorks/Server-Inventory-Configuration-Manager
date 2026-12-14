//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	lab "serverinventory/tests/volumelab"
)

const jointStateCount = lab.JointFinal - lab.JointSeed + 1
const jointStateSize = 2 * jointStateCount * ledgerBytes

// The pipe contains 17 debit files followed by 17 credit files. The
// independent digest table is commit-major, starting at transfer 1.
// Validate the entire bundle before opening any of its pages as SQLite.
func validStateBundle(raw, log []byte) bool {
	if len(raw) != jointStateSize || len(log) != lab.JointHistorySize {
		return false
	}
	for i := 0; i < 2*jointStateCount; i++ {
		n, leg := lab.JointSeed+i%jointStateCount, i/jointStateCount
		start := ((n-1)*2 + leg) * sha256.Size
		h := sha256.Sum256(raw[i*ledgerBytes : (i+1)*ledgerBytes])
		if !bytes.Equal(h[:], log[start:start+sha256.Size]) {
			return false
		}
	}
	return true
}

// Decide from the opened files alone. Only the test oracle knows which
// pair of positions was supplied. A failed query never counts as a refusal.
func checkObservedPair(t *testing.T, f jointFiles, epoch string, want bool, balancedSubstitution bool) {
	t.Helper()
	db := openJoinedRead(t, f)
	defer func() { trialOK(t, db.close()) }()
	trialOK(t, db.exec("BEGIN"))
	common := fmt.Sprintf(`
   (SELECT count(*) FROM main.account)=1 AND
   (SELECT count(*) FROM peer.account)=1 AND
   (SELECT count(*) FROM main.account a JOIN peer.account b ON a.epoch=b.epoch
       WHERE a.epoch='%s' AND a.role=0 AND b.role=1 AND a.balance+b.balance=200000)=1 AND
   NOT EXISTS(SELECT seq,amount FROM main.transfers EXCEPT SELECT seq,amount FROM peer.transfers) AND
   NOT EXISTS(SELECT seq,amount FROM peer.transfers EXCEPT SELECT seq,amount FROM main.transfers)`, epoch)
	if balancedSubstitution {
		for _, schema := range []string{"main", "peer"} {
			trialOK(t, db.jointScalar("PRAGMA "+schema+".integrity_check", "ok"))
		}
		trialOK(t, db.jointScalar("SELECT "+common, "1"))
	}
	// Check the application rule even when the two files agree with each
	// other and the total is conserved.
	exact := common + ` AND
   (SELECT min(seq)=1 AND max(seq)=count(*) AND count(*) BETWEEN 8 AND 24 FROM main.transfers) AND
   NOT EXISTS(SELECT 1 FROM main.transfers WHERE amount<>1+(seq*17)%53) AND
   (SELECT balance FROM main.account)=100000-(SELECT sum(amount) FROM main.transfers)`
	expected := "0"
	if want {
		expected = "1"
	}
	trialOK(t, db.jointScalar("SELECT "+exact, expected))
	trialOK(t, db.exec("ROLLBACK"))
}

func TestVolumePairLedgerStates(t *testing.T) {
	if os.Getenv("SIMM_JOINT_STATES") != "inspect" {
		t.Skip("requires the closed paired receiver")
	}
	if *labRole != "" || *labStage != "" || *labEpoch != "" || os.Getenv("SIMM_LEDGER_MOUNT") != "" || os.Getenv("SIMM_JOINT_INPUTS") != "" {
		t.Fatal("unexpected inspection scope")
	}
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	root, proof := jointReference(t, epoch, true)
	receipts := filepath.Join(os.TempDir(), "simm909-"+epoch+"-target")
	log := jointArtifact(t, root, "commits.bin", lab.JointHistorySize)
	check := func() {
		t.Helper()
		trialOK(t, proof.CheckReceipts(receipts))
		trialOK(t, proof.CheckStage(root))
		trialOK(t, proof.CheckHistory(log))
	}
	check()
	input, err := os.Stdin.Stat()
	trialOK(t, err)
	if input.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal("expected the verified inspector pipe")
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, jointStateSize+1))
	trialOK(t, err)
	if !validStateBundle(raw, log) || validStateBundle(raw[1:], log) || validStateBundle(append(raw, 0), log) {
		t.Fatal("unexpected observed bundle")
	}
	var names [2][jointStateCount]string
	dir := t.TempDir()
	for leg := range names {
		for i := range names[leg] {
			off := (leg*jointStateCount + i) * ledgerBytes
			b := raw[off : off+ledgerBytes]
			b[0] ^= 1
			if validStateBundle(raw, log) {
				t.Fatal("changed observation accepted")
			}
			b[0] ^= 1
			n := lab.JointSeed + i
			file := writeLedgerFile(t, dir, fmt.Sprintf("leg-%d-%02d.db", leg, n), b)
			names[leg][i] = file
			digest, err := checkJointMember(file, epoch, leg, n)
			trialOK(t, err)
			if digest != sha256.Sum256(b) {
				t.Fatal("state changed")
			}
		}
	}
	for i, debit := range names[0] {
		for j, credit := range names[1] {
			checkObservedPair(t, jointFiles{debit, credit}, epoch, i == j, false)
		}
		checkObservedPair(t, jointFiles{names[1][i], debit}, epoch, false, false)
	}
	// Swap the amounts at transfers 1 and 2 in two private copies. Both
	// files remain integral and agree on sequence, total and balances.
	var bad jointFiles
	for leg := range bad {
		for i, file := range names[leg] {
			off := (leg*jointStateCount + i) * ledgerBytes
			data, err := readLedger(file)
			trialOK(t, err)
			if !bytes.Equal(data, raw[off:off+ledgerBytes]) {
				t.Fatal("read changed observed file")
			}
		}
		end := (leg + 1) * jointStateCount * ledgerBytes
		path := writeLedgerFile(t, dir, fmt.Sprintf("changed-%d.db", leg), raw[end-ledgerBytes:end])
		db, err := openTrialLedger(path, 2)
		trialOK(t, err)
		err = db.exec("UPDATE transfers SET amount=CASE seq WHEN 1 THEN 35 WHEN 2 THEN 18 END WHERE seq IN (1,2)")
		trialOK(t, db.close())
		trialOK(t, err)
		bad[leg] = path
	}
	checkObservedPair(t, bad, epoch, false, true)
	check()
	t.Log("17 matched, 272 mixed, 17 reversed, balanced history substitution refused")
}
