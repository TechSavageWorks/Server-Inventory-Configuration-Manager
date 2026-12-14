//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

// A synthetic transfer is one SQLite transaction across two attached,
// on-disk databases. Only the supervisor creates shadow sets. This writer
// never opens a filter handle or accepts a path, SQL or snapshot ID.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	lab "serverinventory/tests/volumelab"
)

type jointResult struct {
	value [16]byte
	rows  uint32
}

var errJointMismatch = errors.New("joint ledger check failed")

// Accept one non-NULL scalar. PRAGMA integrity_check works on older
// SQLite releases without the table-valued pragma functions.
var jointRow = windows.NewCallback(func(r *jointResult, n uintptr, values **byte, _ **byte) uintptr {
	if n != 1 || values == nil || *values == nil || r.rows != 0 {
		return 1
	}
	value := windows.BytePtrToString(*values)
	if len(value) >= len(r.value) {
		return 1
	}
	copy(r.value[:], value)
	r.rows++
	return 0
})

func (db trialLedger) jointScalar(sql, want string) error {
	query, err := windows.BytePtrFromString(sql)
	if err != nil {
		return err
	}
	var r jointResult
	rc, _, _ := ledgerExec.Call(uintptr(db), uintptr(unsafe.Pointer(query)), jointRow, uintptr(unsafe.Pointer(&r)), 0)
	if rc != 0 {
		return ledgerResult(rc)
	}
	if r.rows != 1 || windows.ByteSliceToString(r.value[:]) != want {
		return errJointMismatch
	}
	return nil
}

type jointFiles [2]string
type jointWitness [2][32]byte

func (w jointWitness) bytes() []byte {
	return append(bytes.Clone(w[0][:]), w[1][:]...)
}

func snapshotJoint(dir, stage string) jointFiles {
	return jointFiles{filepath.Join(dir, stage+"-X.db"), filepath.Join(dir, stage+"-Y.db")}
}

func checkJointMember(path, epoch string, leg, count int) ([32]byte, error) {
	data, err := readLedger(path)
	if err != nil {
		return [32]byte{}, err
	}
	db, err := openTrialLedger(path, 1)
	if err != nil {
		return [32]byte{}, err
	}
	total := 0
	for seq := 1; seq <= count; seq++ {
		total += 1 + (seq*17)%53
	}
	// The role, exact sequence of amounts and signed balance must match
	// the same externally selected commit on both volumes.
	query := fmt.Sprintf(`SELECT
      (SELECT count(*) FROM account)=1 AND
      (SELECT count(*) FROM account WHERE role=%d AND epoch='%s' AND balance=%d)=1 AND
      (SELECT count(*) FROM transfers)=%d AND NOT EXISTS
      (SELECT 1 FROM transfers WHERE seq<1 OR seq>%d OR amount<>1+(seq*17)%%53)`,
		leg, epoch, 100000+(2*leg-1)*total, count, count)
	err = errors.Join(db.jointScalar("PRAGMA integrity_check", "ok"), db.jointScalar(query, "1"), db.close())
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(data), nil
}

func (f jointFiles) check(epoch string, count int) (jointWitness, error) {
	var w jointWitness
	for i, path := range f {
		digest, err := checkJointMember(path, epoch, i, count)
		if err != nil {
			return jointWitness{}, fmt.Errorf("member %d commit %d: %w", i, count, err)
		}
		w[i] = digest
	}
	return w, nil
}

func (f jointFiles) require(t *testing.T, epoch string, n int) jointWitness {
	t.Helper()
	w, err := f.check(epoch, n)
	trialOK(t, err)
	return w
}

func (f jointFiles) open(t *testing.T) trialLedger {
	t.Helper()
	db, err := openTrialLedger(f[0], 2)
	trialOK(t, err)
	t.Cleanup(func() { trialOK(t, db.close()) })
	// SQLite inherits the open flags from main. Both files already
	// exist and only fixed scratch paths with a hex trial ID reach SQL.
	trialOK(t, db.exec("ATTACH DATABASE '"+f[1]+"' AS peer"))
	for _, schema := range []string{"main", "peer"} {
		prefix := "PRAGMA " + schema + "."
		trialOK(t, db.jointScalar(prefix+"journal_mode=DELETE", "delete"))
		trialOK(t, db.exec(prefix+"synchronous=FULL"))
		trialOK(t, db.jointScalar(prefix+"synchronous", "2"))
		trialOK(t, db.jointScalar(prefix+"page_size", "4096"))
	}
	return db
}

func (f jointFiles) create(t *testing.T, epoch string) {
	t.Helper()
	for i, path := range f {
		writeLedgerFile(t, filepath.Dir(path), "live.db", nil)
		db, err := openTrialLedger(path, 2)
		trialOK(t, err)
		err = db.exec(fmt.Sprintf(`PRAGMA page_size=4096;
            PRAGMA journal_mode=DELETE;
            PRAGMA synchronous=FULL;
            CREATE TABLE account(role INTEGER PRIMARY KEY,epoch TEXT NOT NULL,balance INTEGER NOT NULL CHECK(balance>=0));
            CREATE TABLE transfers(seq INTEGER PRIMARY KEY,amount INTEGER NOT NULL CHECK(amount>0));
            INSERT INTO account VALUES(%d,'%s',100000);`, i, epoch))
		trialOK(t, errors.Join(err, db.close()))
	}
}

func (f jointFiles) transfer(t *testing.T, db trialLedger, epoch, dir string, first, last int) {
	t.Helper()
	for n := first; n <= last; n++ {
		a := 1 + (n*17)%53
		trialOK(t, db.exec(fmt.Sprintf(`BEGIN IMMEDIATE;
          UPDATE main.account SET balance=balance-%d;
          INSERT INTO main.transfers VALUES(%d,%d);
          UPDATE peer.account SET balance=balance+%d;
          INSERT INTO peer.transfers VALUES(%d,%d);
          COMMIT;`, a, n, a, a, n, a)))
		w := f.require(t, epoch, n)
		writeLedgerFile(t, dir, fmt.Sprintf("commit-%02d.bin", n), w.bytes())
		if n == first {
			trialOK(t, db.exec("BEGIN IMMEDIATE; UPDATE main.account SET balance=balance-1; ROLLBACK;"))
			if f.require(t, epoch, n) != w {
				t.Fatal("debit-only rollback changed a commit")
			}
		}
	}
}

func (f jointFiles) confirm(t *testing.T, epoch, dir string, n int) jointWitness {
	t.Helper()
	w := f.require(t, epoch, n)
	b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("commit-%02d.bin", n)))
	trialOK(t, err)
	if !bytes.Equal(w.bytes(), b) {
		t.Fatal("wrong paired commit witness")
	}
	return w
}

func (f jointFiles) hold(t *testing.T, db trialLedger, epoch, dir, stage string, n int) {
	t.Helper()
	start := time.Now()
	trialOK(t, db.exec("BEGIN IMMEDIATE"))
	for _, path := range f {
		other, err := openTrialLedger(path, 2)
		trialOK(t, err)
		sql, err := windows.BytePtrFromString("BEGIN IMMEDIATE")
		trialOK(t, err)
		rc, _, _ := ledgerExec.Call(uintptr(other), uintptr(unsafe.Pointer(sql)), 0, 0, 0)
		trialOK(t, other.close())
		if rc != ledgerBusy {
			t.Fatalf("competing writer returned %d", rc)
		}
	}
	before := f.confirm(t, epoch, dir, n)
	ledgerGate(t, context.Background(), dir, stage)
	if snapshotJoint(dir, stage).require(t, epoch, n) != before || f.require(t, epoch, n) != before {
		t.Fatal("held source and joint shadow differ")
	}
	trialOK(t, db.exec("ROLLBACK"))
	t.Logf("%s verified both images at commit %d with both competing writers refused during %s", stage, n, time.Since(start))
}

func TestVolumePairWriter(t *testing.T) {
	step := os.Getenv("SIMM_JOINT_STEP")
	if step == "" {
		t.Skip("requires the disposable two-volume supervisor")
	}
	trialOK(t, lab.CheckGuest("SIMM909-SRC"))
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	if !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(epoch) || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || *labStage != "" || *labRole != "" || *labEpoch != "" ||
		(step != "seed" && step != "update" && step != "final" && step != "inspect") {
		t.Fatal("unexpected joint writer scope")
	}
	dir := filepath.Join(os.TempDir(), "simm909-"+epoch+"-joint")
	volumeLedgerDir(t, dir, step == "seed")
	var f jointFiles
	for i := range f {
		root := volumeMemberRoot(t, epoch, i == 1)
		volumeLedgerDir(t, root, step == "seed")
		f[i] = filepath.Join(root, "live.db")
	}
	switch step {
	case "seed":
		f.create(t, epoch)
		db := f.open(t)
		f.transfer(t, db, epoch, dir, 1, lab.JointSeed)
		f.hold(t, db, epoch, dir, "seed", lab.JointSeed)
	case "update":
		f.confirm(t, epoch, dir, lab.JointSeed)
		db := f.open(t)
		f.transfer(t, db, epoch, dir, lab.JointSeed+1, lab.JointFinal)
	case "final":
		f.confirm(t, epoch, dir, lab.JointFinal)
		f.hold(t, f.open(t), epoch, dir, "final", lab.JointFinal)
	case "inspect":
		seed, final := snapshotJoint(dir, "seed"), snapshotJoint(dir, "final")
		seed.confirm(t, epoch, dir, lab.JointSeed)
		if final.confirm(t, epoch, dir, lab.JointFinal) != f.require(t, epoch, lab.JointFinal) {
			t.Fatal("live bytes changed after thaw")
		}
		for _, bad := range []jointFiles{{seed[0], final[1]}, {final[0], seed[1]}, {final[1], final[0]}} {
			for _, n := range []int{lab.JointSeed, lab.JointFinal} {
				if _, err := bad.check(epoch, n); !errors.Is(err, errJointMismatch) {
					t.Fatalf("expected a stale member or reversed accounts, got %v", err)
				}
			}
		}
		t.Log("both consistent sets reopened, mixed versions and swapped roles refused")
	}
}
