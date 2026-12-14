//go:build windows && amd64 && simm_repl_lab

package main

// A deliberately small transactional workload for the disposable guests.
// All SQL is fixed by the test. No CLI database, query, driver or real
// application path is accepted. Use Windows SQLite by default. The paired
// volume lab handles its Server 2016 image separately.
import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	ledgerBytes = 3 * 4096
	ledgerSeed  = 16
	ledgerFinal = 64
	ledgerBusy  = 5
)

var (
	ledgerDLL      = windows.NewLazySystemDLL("winsqlite3.dll")
	loadLedgerDLL  = ledgerDLL.Load
	ledgerOpen     = ledgerDLL.NewProc("sqlite3_open_v2")
	ledgerExec     = ledgerDLL.NewProc("sqlite3_exec")
	ledgerPrepare  = ledgerDLL.NewProc("sqlite3_prepare_v2")
	ledgerStep     = ledgerDLL.NewProc("sqlite3_step")
	ledgerInt      = ledgerDLL.NewProc("sqlite3_column_int")
	ledgerFinalize = ledgerDLL.NewProc("sqlite3_finalize")
	ledgerClose    = ledgerDLL.NewProc("sqlite3_close")
)

type trialLedger uintptr

func ledgerResult(rc uintptr) error {
	if rc != 0 {
		return fmt.Errorf("SQLite status %d", rc)
	}
	return nil
}

func openTrialLedger(path string, mode uintptr) (trialLedger, error) {
	if err := loadLedgerDLL(); err != nil {
		return 0, err
	}
	name, err := windows.BytePtrFromString(path)
	if err != nil {
		return 0, err
	}
	var db trialLedger
	rc, _, _ := ledgerOpen.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&db)), mode, 0)
	if rc != 0 && db != 0 {
		_ = db.close()
		db = 0
	}
	return db, ledgerResult(rc)
}

func (db trialLedger) close() error {
	rc, _, _ := ledgerClose.Call(uintptr(db))
	return ledgerResult(rc)
}

func (db trialLedger) exec(sql string) error {
	statement, err := windows.BytePtrFromString(sql)
	if err != nil {
		return err
	}
	rc, _, _ := ledgerExec.Call(uintptr(db), uintptr(unsafe.Pointer(statement)), 0, 0, 0)
	return ledgerResult(rc)
}

// Require a single true scalar. An intact page structure alone cannot
// establish the expected transfer history or conservation of balances.
func (db trialLedger) check(epoch string, n int) error {
	total := 0
	for i := 1; i <= n; i++ {
		total += 1 + i*17%53
	}
	query := fmt.Sprintf(`SELECT
 (SELECT count(*) FROM pragma_integrity_check WHERE integrity_check='ok')=1
 AND (SELECT count(*) FROM accounts)=2
 AND (SELECT count(*) FROM accounts WHERE epoch='%s')=2
 AND (SELECT balance FROM accounts WHERE id=1)=%d
 AND (SELECT balance FROM accounts WHERE id=2)=%d
 AND (SELECT count(*) FROM transfers)=%d
 AND NOT EXISTS (SELECT 1 FROM transfers WHERE seq<1 OR seq>%d OR amount<>1+(seq*17)%%53)`, epoch, 100000-total, 100000+total, n, n)
	sql, err := windows.BytePtrFromString(query)
	if err != nil {
		return err
	}
	var stmt uintptr
	rc, _, _ := ledgerPrepare.Call(uintptr(db), uintptr(unsafe.Pointer(sql)), ^uintptr(0), uintptr(unsafe.Pointer(&stmt)), 0)
	if rc != 0 {
		return ledgerResult(rc)
	}
	defer ledgerFinalize.Call(stmt)
	if rc, _, _ = ledgerStep.Call(stmt); rc != 100 {
		return fmt.Errorf("expected ledger row, status %d", rc)
	}
	value, _, _ := ledgerInt.Call(stmt, 0)
	if rc, _, _ = ledgerStep.Call(stmt); rc != 101 || value != 1 {
		return fmt.Errorf("ledger invariant failed at transfer %d", n)
	}
	return nil
}

func (db trialLedger) transfer(n int) error {
	amount := 1 + n*17%53
	return db.exec(fmt.Sprintf("BEGIN IMMEDIATE; UPDATE accounts SET balance=balance-%d WHERE id=1; UPDATE accounts SET balance=balance+%d WHERE id=2; INSERT INTO transfers VALUES(%d,%d); COMMIT;", amount, amount, n, amount))
}

func newTrialLedger(t *testing.T, dir, epoch string) trialLedger {
	t.Helper()
	path := filepath.Join(dir, "live.db")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	trialOK(t, err)
	trialOK(t, f.Close())
	db, err := openTrialLedger(path, 2) // SQLITE_OPEN_READWRITE without CREATE
	trialOK(t, err)
	t.Cleanup(func() { trialOK(t, db.close()) })
	trialOK(t, db.exec(fmt.Sprintf(`PRAGMA page_size=4096;
PRAGMA journal_mode=DELETE;
PRAGMA synchronous=FULL;
CREATE TABLE accounts(id INTEGER PRIMARY KEY,balance INTEGER NOT NULL CHECK(balance>=0),epoch TEXT NOT NULL);
INSERT INTO accounts VALUES(1,100000,'%s'),(2,100000,'%s');
CREATE TABLE transfers(seq INTEGER PRIMARY KEY,amount INTEGER NOT NULL CHECK(amount>0));`, epoch, epoch)))
	for n := 1; n <= ledgerSeed; n++ {
		trialOK(t, db.transfer(n))
	}
	trialOK(t, db.check(epoch, ledgerSeed))
	return db
}

// Hold SQLite's writer reservation through snapshot and independent checks.
// The second connection must be refused by SQLite, even when replication
// is paused. ROLLBACK releases the reservation without changing the bytes.
func freezeLedger(t *testing.T, db trialLedger, dir string) {
	t.Helper()
	trialOK(t, db.exec("BEGIN IMMEDIATE"))
	other, err := openTrialLedger(filepath.Join(dir, "live.db"), 2)
	trialOK(t, err)
	defer other.close()
	sql, err := windows.BytePtrFromString("BEGIN IMMEDIATE")
	trialOK(t, err)
	rc, _, _ := ledgerExec.Call(uintptr(other), uintptr(unsafe.Pointer(sql)), 0, 0, 0)
	if rc != ledgerBusy {
		t.Fatalf("competing writer returned %d, want SQLITE_BUSY", rc)
	}
}

func readLedger(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != ledgerBytes {
		return nil, errors.New("unexpected ledger size or type")
	}
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if _, err = os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("ledger sidecar or uncertain state")
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) != ledgerBytes {
		return nil, errors.New("incomplete ledger image")
	}
	return data, nil
}

func checkLedgerFile(t *testing.T, path, epoch string, n int) []byte {
	t.Helper()
	image, err := readLedger(path)
	trialOK(t, err)
	db, err := openTrialLedger(path, 1) // SQLITE_OPEN_READONLY
	trialOK(t, err)
	err = db.check(epoch, n)
	trialOK(t, errors.Join(err, db.close()))
	return image
}

func TestContinuousReplicationLedgerFixture(t *testing.T) {
	const epoch = "0123456789abcdef0123456789abcdef"
	dir := t.TempDir()
	db := newTrialLedger(t, dir, epoch)
	path := filepath.Join(dir, "live.db")
	freezeLedger(t, db, dir)
	before := checkLedgerFile(t, path, epoch, ledgerSeed)
	trialOK(t, db.exec("ROLLBACK"))
	for i := ledgerSeed + 1; i <= ledgerFinal; i++ {
		trialOK(t, db.transfer(i))
	}
	after := checkLedgerFile(t, path, epoch, ledgerFinal)
	writeLedgerFile(t, dir, "recovered.db", after)
	rehearseLedger(t, dir, epoch, sha256.Sum256(after))
	if !bytes.Equal(checkLedgerFile(t, filepath.Join(dir, "recovered.db"), epoch, ledgerFinal), after) {
		t.Fatal("rehearsal changed the verified recovery point")
	}
	if bytes.Equal(before, after) || db.check(epoch, ledgerFinal-1) == nil || db.check("wrong", ledgerFinal) == nil {
		t.Fatal("accepted stale or unrelated database")
	}
	// A committed debit with no matching credit is a valid SQLite file.
	trialOK(t, db.exec("UPDATE accounts SET balance=balance-1 WHERE id=1"))
	if db.check(epoch, ledgerFinal) == nil {
		t.Fatal("accepted a missing credit")
	}
	trialOK(t, os.WriteFile(path+"-wal", nil, 0600))
	if _, err := readLedger(path); err == nil {
		t.Fatal("accepted a detached sidecar")
	}
	t.Logf("ledger seed=%x final=%x", sha256.Sum256(before), sha256.Sum256(after))
}
