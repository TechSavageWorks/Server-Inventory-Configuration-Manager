//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"golang.org/x/sys/windows"
	lab "serverinventory/tests/volumelab"
)

const (
	pairAdvance = lab.JointFinal + 8
	pairReturn  = pairAdvance + 1
	pairRow     = 2 * sha256.Size
)

// Positions 1..24 must still match the independent source history.
// Positions 25..32 come only from the isolated receiver. Use distinct
// amounts above the original generator's range so a stale replay cannot
// accidentally predict a receipt. Position 33 belongs to the return run.
type jointOrders [pairAdvance - lab.JointFinal]byte

func (orders jointOrders) valid() bool {
	var seen [256]bool
	for _, a := range orders {
		if a <= 53 || seen[a] {
			return false
		}
		seen[a] = true
	}
	return true
}

func (orders jointOrders) amount(n int) int {
	if n <= lab.JointFinal {
		return 1 + n*17%53
	}
	if n == pairReturn {
		return 256
	}
	return int(orders[n-lab.JointFinal-1])
}

func (orders jointOrders) inspect(t *testing.T, pair jointFiles, epoch string, n int) jointWitness {
	t.Helper()
	if !orders.valid() || n <= lab.JointFinal || n > pairReturn {
		t.Fatal("wrong private commit")
	}
	// All amounts are bounded integers. Check each exact sequence and
	// balance in both files after every commit and after each new boot.
	expr := "CASE seq"
	total := 0
	for i := 1; i <= n; i++ {
		a := orders.amount(i)
		total += a
		expr += fmt.Sprintf(" WHEN %d THEN %d", i, a)
	}
	expr += " ELSE 0 END"
	var w jointWitness
	for i, path := range pair {
		data, err := readLedger(path)
		trialOK(t, err)
		db, err := openTrialLedger(path, 1)
		trialOK(t, err)
		query := fmt.Sprintf(`SELECT
   (SELECT count(*) FROM account)=1 AND
   (SELECT count(*) FROM account WHERE role=%d AND epoch='%s' AND balance=%d)=1 AND
   (SELECT count(*) FROM transfers)=%d AND NOT EXISTS
   (SELECT 1 FROM transfers WHERE seq<1 OR seq>%d OR amount<>%s)`,
			i, epoch, 100000+(2*i-1)*total, n, n, expr)
		trialOK(t, errors.Join(db.jointScalar("PRAGMA integrity_check", "ok"), db.jointScalar(query, "1"), db.close()))
		w[i] = sha256.Sum256(data)
	}
	verifyJoinedCount(t, pair, n)
	return w
}

// Keep the raw digests of all private commits. Only the additional
// comparison series can project the writer field back to the source
// format. The stopped application and its recovered files stay exact.
type jointWriters struct {
	source, local uint32
}

func (v jointWriters) comparison(t *testing.T, pair jointFiles, raw jointWitness, dir string, n int) jointWitness {
	t.Helper()
	var row jointWitness
	for i, path := range pair {
		data, err := readLedger(path)
		trialOK(t, err)
		got, ok := jointContinuedDigest(data, v.source, v.local)
		if !ok || sha256.Sum256(data) != raw[i] || (v.source == v.local) != (got == raw[i]) {
			t.Fatal("unexpected new writer or private file changed")
		}
		if jointContinuedCommit(data, v.source, v.local+1, got) {
			t.Fatal("accepted a different local writer")
		}
		// Keep every unmodified new file for independent verification
		// in this guest. Nothing except the return summary crosses over.
		writeLedgerFile(t, dir, fmt.Sprintf("copy-%02d-%d.db", n, i), data)
		// Never mask other fields, including both neighbors.
		for _, index := range []int{95, 100, len(data) - 1} {
			changed := bytes.Clone(data)
			changed[index] ^= 1
			if jointContinuedCommit(changed, v.source, v.local, got) {
				t.Fatal("ignored a change outside the new writer field")
			}
		}
		row[i] = got
	}
	return row
}

func (orders jointOrders) apply(t *testing.T, pair jointFiles, db trialLedger, dir, epoch string, n int) jointWitness {
	t.Helper()
	a := orders.amount(n)
	trialOK(t, db.exec(fmt.Sprintf(`BEGIN IMMEDIATE;
   UPDATE main.account SET balance=balance-%d;
   INSERT INTO main.transfers VALUES(%d,%d);
   UPDATE peer.account SET balance=balance+%d;
   INSERT INTO peer.transfers VALUES(%d,%d);
   COMMIT;`, a, n, a, a, n, a)))
	w := orders.inspect(t, pair, epoch, n)
	writeLedgerFile(t, dir, fmt.Sprintf("commit-%02d.bin", n), w.bytes())
	// Test rollback of a partially applied retry on the same connection.
	if n == pairAdvance {
		trialOK(t, db.exec("BEGIN IMMEDIATE; UPDATE main.account SET balance=balance-1;"))
		if db.exec("INSERT INTO peer.transfers VALUES(32,1)") == nil {
			t.Fatal("duplicate credit accepted")
		}
		ext := ledgerDLL.NewProc("sqlite3_extended_errcode")
		trialOK(t, ext.Find())
		code, _, _ := ext.Call(uintptr(db))
		if code != 1555 {
			t.Fatal("retry was not a primary-key conflict")
		}
		trialOK(t, db.exec("ROLLBACK"))
		if orders.inspect(t, pair, epoch, n) != w {
			t.Fatal("retry changed a completed pair")
		}
	}
	return w
}

// Bind the receiver's eight new amounts and both file hashes per
// commit to the original proof. No query, path or database is sent.
func (orders jointOrders) witness(anchor [sha256.Size]byte, rows []byte) string {
	if !orders.valid() || len(rows) != (pairAdvance-lab.JointFinal)*pairRow || anchor == ([sha256.Size]byte{}) {
		return ""
	}
	h := sha256.New()
	h.Write([]byte("SIMM909 disposable joint continuation 25-32\x00"))
	h.Write(anchor[:])
	h.Write(orders[:])
	h.Write(rows)
	return hex.EncodeToString(h.Sum(nil))
}

func (orders jointOrders) requireWitness(t *testing.T, anchor [sha256.Size]byte, rows []byte, expected string) {
	t.Helper()
	if expected == "" || orders.witness(anchor, rows) != expected {
		t.Fatal("different return history or recovery point")
	}
	duplicate := orders
	duplicate[1] = duplicate[0]
	if duplicate.witness(anchor, rows) != "" {
		t.Fatal("duplicated order accepted")
	}
	for n := range orders {
		swapped := orders
		j := (n + 1) % len(orders)
		swapped[n], swapped[j] = swapped[j], swapped[n]
		if swapped.witness(anchor, rows) == expected {
			t.Fatal("changed order of returned amounts")
		}
	}
	wrong := anchor
	wrong[0] ^= 1
	if orders.witness(wrong, rows) == expected || orders.witness(anchor, rows[1:]) != "" {
		t.Fatal("accepted another epoch or shortened history")
	}
	for i := 0; i < len(rows); i += pairRow {
		ch := bytes.Clone(rows)
		copy(ch[i:i+sha256.Size], rows[i+sha256.Size:i+pairRow])
		copy(ch[i+sha256.Size:i+pairRow], rows[i:i+sha256.Size])
		if orders.witness(anchor, ch) == expected {
			t.Fatal("accepted a reversed transfer")
		}
		for _, at := range []int{i, i + sha256.Size} {
			ch = bytes.Clone(rows)
			ch[at] ^= 1
			if orders.witness(anchor, ch) == expected {
				t.Fatal("changed returned account was accepted")
			}
		}
	}
}

// Rehearsal copies stay on the disposable system disk. The existing
// source pair and verified receiver result always remain at transfer 24.
func (orders jointOrders) run(t *testing.T, dir, epoch string, originals jointFiles, originalHashes jointWitness, anchor [32]byte, receipt string, returning bool, writers jointWriters) bool {
	t.Helper()
	var copies jointFiles
	for i, name := range [2]string{"debit.db", "credit.db"} {
		data, err := readLedger(originals[i])
		trialOK(t, err)
		if sha256.Sum256(data) != originalHashes[i] {
			t.Fatal("original changed while preparing private handoff")
		}
		copies[i] = writeLedgerFile(t, dir, name, data)
	}
	db := copies.open(t)
	writeLedgerFile(t, dir, "orders.bin", orders[:])
	var rows []byte
	for n := lab.JointFinal + 1; n <= pairAdvance; n++ {
		raw := orders.apply(t, copies, db, dir, epoch, n)
		w := writers.comparison(t, copies, raw, dir, n)
		rows = append(rows, w.bytes()...)
	}
	writeLedgerFile(t, dir, "comparison.bin", rows)
	if returning || receipt != "" {
		if receipt == "" || orders.witness(anchor, rows) != receipt {
			return false
		}
		orders.requireWitness(t, anchor, rows, receipt)
	}
	if returning {
		if writers.source != writers.local {
			t.Fatal("only the original runtime can accept a return")
		}
		orders.apply(t, copies, db, dir, epoch, pairReturn)
	}
	return true
}

func (orders jointOrders) read(t *testing.T, dir, epoch string, final int) ([]byte, jointWitness) {
	t.Helper()
	volumeLedgerDir(t, dir, false)
	entries, err := os.ReadDir(dir)
	trialOK(t, err)
	const copies = 2 * (pairAdvance - lab.JointFinal)
	if final != pairAdvance && final != pairReturn || len(entries) != 4+copies+final-lab.JointFinal || !bytes.Equal(orders[:], jointArtifact(t, dir, "orders.bin", int64(len(orders)))) {
		t.Fatal("wrong private pair file set")
	}
	files := jointFiles{filepath.Join(dir, "debit.db"), filepath.Join(dir, "credit.db")}
	end := orders.inspect(t, files, epoch, final)
	var rows []byte
	seen := make(map[[32]byte]bool)
	for n := lab.JointFinal + 1; n <= final; n++ {
		row := jointArtifact(t, dir, fmt.Sprintf("commit-%02d.bin", n), pairRow)
		if len(row) != pairRow {
			t.Fatal("incomplete transfer record")
		}
		for leg := range end {
			var hash [32]byte
			copy(hash[:], row[leg*sha256.Size:(leg+1)*sha256.Size])
			if seen[hash] || hash == ([32]byte{}) {
				t.Fatal("missing or repeated private commit")
			}
			if n <= pairAdvance {
				saved, err := readLedger(filepath.Join(dir, fmt.Sprintf("copy-%02d-%d.db", n, leg)))
				trialOK(t, err)
				if sha256.Sum256(saved) != hash {
					t.Fatal("changed private database evidence")
				}
			}
			seen[hash] = true
		}
		rows = append(rows, row...)
	}
	if !bytes.Equal(rows[len(rows)-pairRow:], end.bytes()) {
		t.Fatal("last row and either stored account differ")
	}
	return rows, end
}

func TestVolumePairLedgerHandoff(t *testing.T) {
	step := os.Getenv("SIMM_JOINT_HANDOFF")
	if step == "" {
		t.Skip("requires a supervised offline two-volume rehearsal")
	}
	receiver := step == "receiver-continue" || step == "receiver-verify"
	if !receiver && step != "source-stop" && step != "source-return" && step != "source-verify" {
		t.Fatal("unknown rehearsal step")
	}
	peer := "SIMM909-DST"
	if receiver {
		peer = "SIMM909-SRC"
	}
	if os.Getenv("SIMM_SWITCH_OFF") != peer || os.Getenv("SIMM_JOINT_INPUTS") != "" || *labRole != "" || *labStage != "" || *labEpoch != "" {
		t.Fatal("unexpected peer or network role")
	}
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	staged, proof := jointReference(t, epoch, receiver)
	anchor := sha256.Sum256(jointArtifact(t, staged, "joint.proof", lab.JointProofLimit))
	seal := os.Getenv("SIMM_SWITCH_SEAL")
	receipt := os.Getenv("SIMM_SWITCH_RECEIPT")
	if hex.EncodeToString(anchor[:]) != seal || (step == "source-stop" || step == "receiver-continue") != (receipt == "") ||
		(receipt != "" && !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(receipt)) {
		t.Fatal("missing, mistimed or unexpected proof")
	}
	var orders jointOrders
	claims := os.Getenv("SIMM_SWITCH_ORDERS")
	if receipt == "" {
		if claims != "" {
			t.Fatal("premature receiver instructions")
		}
		if receiver {
			for attempts := 0; attempts < 256 && !orders.valid(); attempts++ {
				_, err := rand.Read(orders[:])
				trialOK(t, err)
				for i, v := range orders {
					orders[i] = 54 + v%202
				}
			}
			if !orders.valid() {
				t.Fatal("order generation failed")
			}
		}
	} else {
		data, err := hex.DecodeString(claims)
		if err != nil || len(data) != len(orders) || hex.EncodeToString(data) != claims {
			t.Fatal("missing return operations")
		}
		copy(orders[:], data)
		if !orders.valid() {
			t.Fatal("invalid returned amounts")
		}
	}
	base := filepath.Join(os.TempDir(), "simm909-"+epoch)
	var original jointFiles
	if receiver {
		original = snapshotJoint(filepath.Join(base+"-target", "verified"), "final")
	} else {
		for i := range original {
			original[i] = filepath.Join(volumeMemberRoot(t, epoch, i == 1), "live.db")
		}
	}
	initial := jointWitness{proof.Members[0].File, proof.Members[1].File}
	trialOK(t, loadLedgerDLL())
	version := ledgerDLL.NewProc("sqlite3_libversion_number")
	trialOK(t, version.Find())
	local, _, _ := version.Call()
	data, err := readLedger(original[0])
	trialOK(t, err)
	writers := jointWriters{jointWriterVersion(data), uint32(local)}
	if writers.source == 0 || writers.local == 0 || !receiver && writers.source != writers.local {
		t.Fatal("unexpected original or local SQLite writer")
	}
	check := func() {
		t.Helper()
		if sha256.Sum256(jointArtifact(t, staged, "joint.proof", lab.JointProofLimit)) != anchor {
			t.Fatal("original proof changed")
		}
		trialOK(t, proof.CheckHistory(jointArtifact(t, staged, "commits.bin", lab.JointHistorySize)))
		if receiver {
			trialOK(t, proof.CheckStage(staged))
			trialOK(t, proof.CheckReceipts(base+"-target"))
			if sha256.Sum256(jointArtifact(t, filepath.Dir(original[0]), "joint.proof", lab.JointProofLimit)) != anchor {
				t.Fatal("published pair uses another reference")
			}
		} else {
			trialOK(t, proof.CheckInputs(staged, 2))
		}
		if original.require(t, epoch, lab.JointFinal) != initial {
			t.Fatal("stopped application differs from the original point")
		}
		for _, path := range original {
			data, err := readLedger(path)
			trialOK(t, err)
			if jointWriterVersion(data) != writers.source {
				t.Fatal("original files must have the same verified writer")
			}
		}
	}
	check()
	t.Logf("source writer %d, local runtime %d, original accounts exact", writers.source, writers.local)
	dir := base + "-joint-handoff"
	verify := step == "source-verify" || step == "receiver-verify"
	if !verify {
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Fatal("private return location is occupied")
		}
	}
	if step == "source-stop" {
		t.Log("source stopped with both exact original members at 24")
		return
	}
	final := pairAdvance
	if !receiver {
		final = pairReturn
	}
	if step == "source-return" {
		// Same final balances and member counts, different valid SQL
		// history. Exercise the real admission decision on throwaway
		// copies before allowing the intended eight operations through.
		reordered := orders
		last := len(orders) - 1
		reordered[0], reordered[last] = reordered[last], reordered[0]
		rejected := t.TempDir()
		if !t.Run("reordered", func(t *testing.T) {
			if reordered.run(t, rejected, epoch, original, initial, anchor, receipt, true, writers) {
				t.Fatal("reordered history admitted")
			}
		}) {
			t.Fatal("invalid return check failed")
		}
		// A completed but rejected candidate must still be at 32.
		reordered.read(t, rejected, epoch, pairAdvance)
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Fatal("a rejected history was published")
		}
		check()
		t.Log("reordered return with balanced accounts withheld before 33")
	}
	// Closing the child test closes both SQLite handles before any
	// attempt to publish. A failed replay cannot expose a partial pair.
	work := filepath.Join(t.TempDir(), "candidate")
	volumeLedgerDir(t, work, true)
	if !t.Run("private", func(t *testing.T) {
		if !orders.run(t, work, epoch, original, initial, anchor, receipt, !receiver, writers) {
			t.Fatal("unexpected return history")
		}
	}) {
		t.Fatal("continuation failed")
	}
	rows, want := orders.read(t, work, epoch, final)
	const size = (pairAdvance - lab.JointFinal) * pairRow
	prefix := jointArtifact(t, work, "comparison.bin", size)
	if len(prefix) != size || (writers.local == writers.source) != bytes.Equal(prefix, rows[:size]) {
		t.Fatal("wrong new comparison series")
	}
	if step == "receiver-continue" {
		receipt = orders.witness(anchor, prefix)
	}
	orders.requireWitness(t, anchor, prefix, receipt)
	check()
	if !verify {
		from, err := windows.UTF16PtrFromString(work)
		trialOK(t, err)
		to, err := windows.UTF16PtrFromString(dir)
		trialOK(t, err)
		trialOK(t, windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH))
	}
	stored, got := orders.read(t, dir, epoch, final)
	if !bytes.Equal(rows, stored) || got != want || !bytes.Equal(prefix, jointArtifact(t, dir, "comparison.bin", size)) {
		t.Fatal("stored private history diverged")
	}
	check()
	t.Logf("%s original pair 24, eight exact returned transactions, private final %d, return witness %s", step, final, receipt)
}
