//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"testing"
	"time"

	lab "serverinventory/tests/volumelab"
)

// Require a new page-one write only for the closed private continuations.
// A WAL transaction inserting a row into an existing page can otherwise
// leave the old header (including its version) untouched.
// https://www.sqlite.org/pragma.html#pragma_user_version
func catalogGeneration(n int) int {
	if n == pairAdvance || n == pairReturn {
		return n
	}
	return 0
}

// The independent expected bytes may be constructed only from a private
// continuation. The actual returned database is never normalized.
// https://www.sqlite.org/fileformat.html#write_library_version_number_and_version_valid_for_number
func catalogExpectation(data []byte, from, to uint32, n int) ([]byte, error) {
	const page = 4096
	get := binary.BigEndian.Uint32
	if catalogGeneration(n) == 0 || len(data) != 2*page || string(data[:16]) != "SQLite format 3\x00" ||
		binary.BigEndian.Uint16(data[16:18]) != page || data[18] != 2 || data[19] != 2 ||
		get(data[24:]) == 0 || get(data[24:]) != get(data[92:]) || get(data[28:]) != uint32(len(data)/page) ||
		get(data[60:]) != uint32(n) || from < 3000000 || from >= 4000000 || get(data[96:]) != from ||
		to < 3000000 || to >= 4000000 {
		return nil, errJointMismatch
	}
	if from == to {
		return data, nil
	}
	want := bytes.Clone(data)
	binary.BigEndian.PutUint32(want[96:100], to)
	return want, nil
}

// Exercise the same checks on a real closed file even on matching builds.
// Compare every other byte. Never write a synthetic version to a file.
func checkCatalogExpectation(t *testing.T, data []byte, local uint32) {
	t.Helper()
	before := bytes.Clone(data)
	other := local ^ 1
	projected, err := catalogExpectation(data, local, other, pairAdvance)
	trialOK(t, err)
	if !bytes.Equal(data, before) || bytes.Equal(projected, before) ||
		!bytes.Equal(before[:96], projected[:96]) || !bytes.Equal(before[100:], projected[100:]) ||
		binary.BigEndian.Uint32(projected[96:100]) != other {
		t.Fatal("catalog comparison changed unrelated bytes")
	}
	restored, err := catalogExpectation(projected, other, local, pairAdvance)
	trialOK(t, err)
	if !bytes.Equal(restored, before) {
		t.Fatal("writer comparison did not round trip")
	}
	refuse := func(b []byte, from, to uint32, n int) {
		t.Helper()
		if _, err := catalogExpectation(b, from, to, n); !errors.Is(err, errJointMismatch) {
			t.Fatal("accepted altered catalog writer, size or generation")
		}
	}
	for _, i := range []int{0, 16, 18, 19, 24, 28, 60, 92, 96} {
		bad := bytes.Clone(data)
		bad[i] ^= 1
		refuse(bad, local, other, pairAdvance)
	}
	refuse(data[:len(data)-1], local, other, pairAdvance)
	refuse(data, other, local, pairAdvance)
	refuse(data, local, 0, pairAdvance)
	refuse(data, local, other, lab.JointFinal)
	refuse(data, local, other, pairReturn)
	bad := bytes.Clone(data)
	bad[len(bad)-1] ^= 1
	changed, err := catalogExpectation(bad, local, other, pairAdvance)
	trialOK(t, err)
	if bytes.Equal(changed, projected) || !bytes.Equal(data, before) {
		t.Fatal("catalog payload edit lost during writer comparison")
	}
	t.Log("closed catalog writer, size, generation and independent payload checks passed")
}

func checkCatalog(db trialLedger, epoch string, n int) error {
	q := fmt.Sprintf("SELECT count(*)=%d AND count(DISTINCT seq)=%d AND min(seq)=1 AND max(seq)=%d AND sum(epoch='%s' AND units=1+(seq*17)%%53 AND payload IS NULL)=%d FROM inventory", n, n, n, epoch, n)
	return errors.Join(db.jointScalar("PRAGMA integrity_check", "ok"), db.jointScalar(q, "1"),
		db.jointScalar("PRAGMA user_version", fmt.Sprint(catalogGeneration(n))))
}

func catalogDB(t *testing.T, dir string, create bool) trialLedger {
	t.Helper()
	path := filepath.Join(dir, "catalog.db")
	if create {
		writeLedgerFile(t, dir, "catalog.db", nil)
	} else {
		jointArtifact(t, dir, "catalog.db", 1<<20)
	}
	db, err := openTrialLedger(path, 2)
	trialOK(t, err)
	t.Cleanup(func() { trialOK(t, db.close()) })
	if create {
		trialOK(t, db.exec("PRAGMA page_size=4096"))
		trialOK(t, db.jointScalar("PRAGMA journal_mode=WAL", "wal"))
		trialOK(t, db.exec("CREATE TABLE inventory(seq INTEGER PRIMARY KEY,epoch TEXT NOT NULL,units INTEGER NOT NULL,payload BLOB)"))
	}
	trialOK(t, db.jointScalar("PRAGMA journal_mode", "wal"))
	trialOK(t, db.jointScalar("PRAGMA page_size", "4096"))
	trialOK(t, db.exec("PRAGMA synchronous=FULL; PRAGMA wal_autocheckpoint=0;"))
	trialOK(t, db.jointScalar("PRAGMA synchronous", "2"))
	trialOK(t, db.jointScalar("PRAGMA wal_autocheckpoint", "0"))
	return db
}

func commitCatalog(t *testing.T, db trialLedger, epoch string, first, last int) {
	t.Helper()
	for i := first; i <= last; i++ {
		mark := ""
		if generation := catalogGeneration(i); generation != 0 {
			mark = fmt.Sprintf("PRAGMA user_version=%d; ", generation)
		}
		trialOK(t, db.exec(fmt.Sprintf("BEGIN IMMEDIATE; INSERT INTO inventory VALUES(%d,'%s',%d,NULL); %sCOMMIT", i, epoch, 1+i*17%53, mark)))
	}
	trialOK(t, checkCatalog(db, epoch, last))
}

// Count the commit markers, including the exact point after which only
// spilled, uncommitted pages are allowed. SQLite itself verifies recovery.
func catalogWAL(wal []byte) (int, error) {
	const frame = 24 + 4096
	get := binary.BigEndian.Uint32
	if len(wal) < 32+frame || (len(wal)-32)%frame != 0 || get(wal[:4])&^1 != 0x377f0682 || get(wal[8:12]) != 4096 {
		return 0, errJointMismatch
	}
	commits, tail := 0, 0
	for b := wal[32:]; len(b) > 0; b = b[frame:] {
		if get(b[:4]) == 0 || !bytes.Equal(b[8:16], wal[16:24]) {
			return 0, errJointMismatch
		}
		tail++
		if get(b[4:8]) != 0 {
			commits++
			tail = 0
		}
	}
	if commits != lab.JointFinal-lab.JointSeed || tail == 0 {
		return 0, errJointMismatch
	}
	return tail, nil
}

const catalogExit = "reader retained 8, writer committed 24, flushed uncommitted catalog pages"

func TestVolumePairCatalogWriter(t *testing.T) {
	if os.Getenv("SIMM_CATALOG_CHILD") != "spill" {
		t.Skip("requires the supervised disposable catalog writer")
	}
	trialOK(t, lab.CheckGuest("SIMM909-SRC"))
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	step := os.Getenv("SIMM_JOINT_STEP")
	fault := os.Getenv("SIMM_JOINT_FAULT")
	if !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(epoch) || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || *labStage != "" || *labRole != "" || *labEpoch != "" ||
		os.Getenv("SIMM_JOINT_WORKLOAD") != "reports" || !((step == "update" && fault == "") || (step == "recover" && fault == "rollback")) {
		t.Fatal("unexpected catalog child scope")
	}
	root := volumeMemberRoot(t, epoch, false) + "-apps"
	volumeLedgerDir(t, volumeMemberRoot(t, epoch, true)+"-apps", false)
	checkAppFolder(t, root, []string{"catalog.db"})
	writer := catalogDB(t, root, false)
	reader, err := openTrialLedger(filepath.Join(root, "catalog.db"), 1)
	trialOK(t, err)
	t.Cleanup(func() { trialOK(t, reader.close()) })
	trialOK(t, reader.exec("BEGIN"))
	trialOK(t, checkCatalog(reader, epoch, lab.JointSeed))
	commitCatalog(t, writer, epoch, lab.JointSeed+1, lab.JointFinal)
	trialOK(t, checkCatalog(reader, epoch, lab.JointSeed))
	wal := func() []byte { return jointArtifact(t, root, "catalog.db-wal", 1<<20) }
	before := wal()
	flush := ledgerDLL.NewProc("sqlite3_db_cacheflush")
	trialOK(t, flush.Find())
	trialOK(t, writer.exec(fmt.Sprintf("BEGIN IMMEDIATE; INSERT INTO inventory VALUES(25,'%s',2,zeroblob(32768))", epoch)))
	rc, _, _ := flush.Call(uintptr(writer))
	trialOK(t, ledgerResult(rc))
	dirty := wal()
	tail, err := catalogWAL(dirty)
	trialOK(t, err)
	if !bytes.HasPrefix(dirty, before) || len(dirty)-len(before) != tail*(4096+24) {
		t.Fatal("the WAL did not grow by the exact uncommitted suffix")
	}
	trialOK(t, checkCatalog(reader, epoch, lab.JointSeed))
	_, err = os.Stdout.WriteString(catalogExit + "\n")
	trialOK(t, err)
	os.Exit(81) // Skip both closes, including the last-connection checkpoint.
}

func spillCatalog(t *testing.T) {
	t.Helper()
	exe, err := os.Executable()
	trialOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestVolumePairCatalogWriter$", "-test.timeout=25s")
	cmd.Env = append(os.Environ(), "SIMM_CATALOG_CHILD=spill")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	var status *exec.ExitError
	if !errors.As(err, &status) || status.ExitCode() != 81 || string(out) != catalogExit+"\n" {
		t.Fatalf("catalog writer did not exit at the requested boundary: %v, %.550s", err, out)
	}
}

// Rebuild the WAL index locally. Never open the dirty original with
// SQLite, even for a read, since doing so may recover or checkpoint it.
func recoverCatalog(t *testing.T, epoch string, main, wal []byte, n int, extend bool) []byte {
	t.Helper()
	base := t.TempDir()
	writeLedgerFile(t, base, "catalog.db", main)
	db := catalogDB(t, base, false)
	trialOK(t, checkCatalog(db, epoch, lab.JointSeed))
	if n == lab.JointSeed {
		if len(wal) != 0 || extend {
			t.Fatal("unexpected seed suffix")
		}
		return nil
	}
	if !errors.Is(checkCatalog(db, epoch, n), errJointMismatch) {
		t.Fatal("main database alone accepted")
	}
	tail, err := catalogWAL(wal)
	trialOK(t, err)
	for _, bad := range [][]byte{wal[:len(wal)-1], wal[:len(wal)-tail*(4096+24)]} {
		if _, err := catalogWAL(bad); err == nil {
			t.Fatal("truncated catalog history accepted")
		}
	}
	// A full-length WAL with a damaged first frame still passes the
	// structural checks. SQLite must not recover any later commit.
	damaged := bytes.Clone(wal)
	damaged[32+24+64] ^= 1
	_, err = catalogWAL(damaged)
	trialOK(t, err)
	badDir := t.TempDir()
	writeLedgerFile(t, badDir, "catalog.db", main)
	writeLedgerFile(t, badDir, "catalog.db-wal", damaged)
	fallback := catalogDB(t, badDir, false)
	trialOK(t, checkCatalog(fallback, epoch, lab.JointSeed))
	if !errors.Is(checkCatalog(fallback, epoch, n), errJointMismatch) {
		t.Fatal("corrupt WAL retained a later commit")
	}
	var continued []byte
	if !t.Run("rebuild-index", func(t *testing.T) {
		dir := t.TempDir()
		path := writeLedgerFile(t, dir, "catalog.db", main)
		writeLedgerFile(t, dir, "catalog.db-wal", wal)
		copyDB, err := openTrialLedger(path, 2)
		trialOK(t, err)
		defer func() {
			if copyDB != 0 {
				trialOK(t, copyDB.close())
			}
		}()
		trialOK(t, checkCatalog(copyDB, epoch, n))
		if !errors.Is(checkCatalog(copyDB, epoch, n+1), errJointMismatch) {
			t.Fatal("uncommitted insert accepted")
		}
		expected := n
		if extend {
			trialOK(t, copyDB.exec("PRAGMA synchronous=FULL"))
			commitCatalog(t, copyDB, epoch, n+1, pairAdvance)
			expected = pairAdvance
		}
		trialOK(t, copyDB.close())
		copyDB = 0
		if extend {
			// The private last close must leave a standalone database.
			// Do not ship the transient index or an outstanding WAL.
			checkAppFolder(t, dir, []string{"catalog.db"})
			continued = jointArtifact(t, dir, "catalog.db", 1<<20)
		}
		reopened := catalogDB(t, dir, false)
		trialOK(t, checkCatalog(reopened, epoch, expected))
	}) {
		t.FailNow()
	}
	t.Logf("isolated catalog recovered 24 from 8 with %d uncommitted WAL frames excluded", tail)
	return continued
}
