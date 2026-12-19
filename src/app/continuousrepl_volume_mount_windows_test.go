//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	lab "serverinventory/tests/volumelab"
)

// Both names come from the handles of the receiver's transient VHDs.
// Disallow any other path syntax before building the ATTACH statement.
func mountedJointFiles(t *testing.T, epoch string) jointFiles {
	t.Helper()
	var files jointFiles
	volumes := [2]string{os.Getenv("SIMM_MOUNT_DEBIT"), os.Getenv("SIMM_MOUNT_CREDIT")}
	if strings.EqualFold(volumes[0], volumes[1]) {
		t.Fatal("expected distinct mounts")
	}
	pattern := regexp.MustCompile(`(?i)^\\\\\?\\Volume\{[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\}\\$`)
	for i, root := range volumes {
		if !pattern.MatchString(root) {
			t.Fatal("unexpected paired volume GUID")
		}
		var flags uint32
		var label, fs [128]uint16
		p, err := windows.UTF16PtrFromString(root)
		trialOK(t, err)
		trialOK(t, windows.GetVolumeInformation(p, &label[0], 128, nil, nil, &flags, &fs[0], 128))
		want := [2]string{"SIMM909DRV", "SIMM909PAIR"}[i]
		if windows.UTF16ToString(label[:]) != want || windows.UTF16ToString(fs[:]) != "NTFS" || flags&windows.FILE_READ_ONLY_VOLUME == 0 {
			t.Fatal("expected read-only paired NTFS")
		}
		dir := filepath.Join(root, "SIMM909-"+epoch)
		volumeLedgerDir(t, dir, false)
		files[i] = filepath.Join(dir, "live.db")
	}
	return files
}

func openJoinedRead(t *testing.T, files jointFiles) trialLedger {
	t.Helper()
	if strings.ContainsAny(files[1], "'\x00") {
		t.Fatal("invalid private database path")
	}
	db, err := openTrialLedger(files[0], 1)
	trialOK(t, err)
	ready := false
	defer func() {
		if !ready {
			trialOK(t, db.close())
		}
	}()
	trialOK(t, db.exec("ATTACH DATABASE '"+files[1]+"' AS peer"))
	readOnly := ledgerDLL.NewProc("sqlite3_db_readonly")
	trialOK(t, readOnly.Find())
	for _, schema := range []string{"main", "peer"} {
		key, err := windows.BytePtrFromString(schema)
		trialOK(t, err)
		rc, _, _ := readOnly.Call(uintptr(db), uintptr(unsafe.Pointer(key)))
		if int32(rc) != 1 {
			t.Fatal("SQLite did not identify a read-only database")
		}
	}
	ready = true
	return db
}

func verifyJoinedRead(t *testing.T, files jointFiles) {
	t.Helper()
	verifyJoinedCount(t, files, lab.JointFinal)
}

func verifyJoinedCount(t *testing.T, files jointFiles, n int) {
	t.Helper()
	db := openJoinedRead(t, files)
	defer func() { trialOK(t, db.close()) }()
	trialOK(t, db.exec("BEGIN"))
	trialOK(t, db.jointScalar("PRAGMA main.integrity_check", "ok"))
	trialOK(t, db.jointScalar("PRAGMA peer.integrity_check", "ok"))
	trialOK(t, db.jointScalar(`SELECT
		(SELECT count(*) FROM main.account a JOIN peer.account b ON a.epoch=b.epoch
		   WHERE a.role=0 AND b.role=1 AND a.balance+b.balance=200000)=1
		AND (SELECT count(*) FROM main.transfers a JOIN peer.transfers b
		   ON a.seq=b.seq AND a.amount=b.amount)=`+strconv.Itoa(n), "1"))
	trialOK(t, db.exec("ROLLBACK"))
}

func verifyMountedSeed(t *testing.T, epoch string, proof lab.JointProof) {
	t.Helper()
	files := mountedJointFiles(t, epoch)
	if files.require(t, epoch, lab.JointSeed) != jointWitness(proof.Initial) {
		t.Fatal("initial joined databases differ from source")
	}
	verifyJoinedCount(t, files, lab.JointSeed)
	verifyApps(t, appDirs(t, files, true, false), epoch, lab.JointSeed, proof.Applications[:64], false)
}

// A diagnostic read of the prior point must never substitute for successful
// final receipts. Require the supervisor to hold the complete inputs closed
// to other readers. No files are retained or extended in this mode.
func TestVolumePairEarlierSeed(t *testing.T) {
	if os.Getenv("SIMM_MOUNT_SEED") != "earlier" || os.Getenv("SIMM_LEDGER_MOUNT") != "readonly" {
		t.Skip("requires isolated read-only recovery of the earlier application set")
	}
	epoch, tx := os.Getenv("SIMM_VOLUME_TRIAL"), os.Getenv("SIMM_JOINT_TRANSFER")
	if *labRole != "" || *labStage != "" || *labEpoch != "" || os.Getenv("SIMM_JOINT_INPUTS") != "" ||
		os.Getenv("SIMM_APPLICATION_RETURN") != "" || !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(tx) || tx == epoch {
		t.Fatal("unexpected earlier recovery scope")
	}
	stage, proof := jointReference(t, epoch, true)
	if proof.Applications == "" {
		t.Fatal("earlier recovery requires both workload witnesses")
	}
	check := func() {
		t.Helper()
		trialOK(t, proof.CheckStage(stage))
		base := filepath.Join(os.TempDir(), "simm909-"+epoch+"-target")
		for _, path := range []string{
			filepath.Join(base, "debit-target", "target.crq"),
			filepath.Join(base, "credit-target", "target.crq"),
			filepath.Join(os.TempDir(), "simm909-"+tx+"-target", "target.crq"),
			filepath.Join(stage, "debit.gz"), filepath.Join(stage, "credit.gz"),
		} {
			f, err := os.Open(path)
			if err == nil {
				_ = f.Close()
			}
			if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
				t.Fatal("complete input was not exclusively held")
			}
		}
	}
	check()
	verifyMountedSeed(t, epoch, proof)
	check()
	t.Log("earlier boundary at 8 verified with five transfer inputs unavailable")
}

func TestVolumePairLedgerMounted(t *testing.T) {
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	if os.Getenv("SIMM_LEDGER_MOUNT") != "readonly" || epoch == "" {
		t.Skip("requires both read-only partitions in the disposable receiver")
	}
	if *labRole != "" || *labStage != "" || *labEpoch != "" || os.Getenv("SIMM_JOINT_INPUTS") != "" {
		t.Fatal("unexpected mounted trial scope")
	}
	staged, proof := jointReference(t, epoch, true)
	root := filepath.Join(os.TempDir(), "simm909-"+epoch+"-target")
	switch os.Getenv("SIMM_MOUNT_SEED") {
	case "applications":
		if proof.Applications == "" {
			t.Fatal("expected workload proof")
		}
		trialOK(t, proof.CheckReceipts(root))
		verifyMountedSeed(t, epoch, proof)
		trialOK(t, proof.CheckStage(staged))
		trialOK(t, proof.CheckReceipts(root))
		return
	case "":
	default:
		t.Fatal("unknown mounted stage")
	}
	check := func() jointFiles {
		t.Helper()
		trialOK(t, proof.CheckStage(staged))
		trialOK(t, proof.CheckReceipts(root))
		files := mountedJointFiles(t, epoch)
		if files.require(t, epoch, lab.JointFinal) != (jointWitness{proof.Members[0].File, proof.Members[1].File}) {
			t.Fatal("mounted databases differ from the source")
		}
		verifyJoinedRead(t, files)
		return files
	}
	files := check()
	dirs := appDirs(t, files, proof.Applications != "", false)
	var next appImage
	if proof.Applications != "" {
		next = verifyApps(t, dirs, epoch, lab.JointFinal, proof.Applications[64:], true)
	}
	for _, bad := range []jointFiles{{files[1], files[0]}, {files[0], files[0]}, {files[1], files[1]}} {
		if _, err := bad.check(epoch, lab.JointFinal); !errors.Is(err, errJointMismatch) {
			t.Fatal("unexpected duplicate or reversed mounted files")
		}
	}
	t.Log("read-only joined pair at 24 verified by name, swapped and repeated accounts refused")

	// Exercise independent copies only. The read-only VHDs never receive
	// writes or a promotion marker. The source is still paused at 24.
	dir := t.TempDir()
	var copies jointFiles
	for i, path := range files {
		data, err := readLedger(path)
		trialOK(t, err)
		if sha256.Sum256(data) != proof.Members[i].File {
			t.Fatal("changed mounted file")
		}
		copies[i] = writeLedgerFile(t, dir, [2]string{"debit.db", "credit.db"}[i], data)
	}
	db := copies.open(t)
	copies.transfer(t, db, epoch, dir, lab.JointFinal+1, lab.JointFinal+8)
	last := copies.confirm(t, epoch, dir, lab.JointFinal+8)
	trialOK(t, db.exec("BEGIN IMMEDIATE; UPDATE main.account SET balance=balance-1; UPDATE peer.account SET balance=balance+1"))
	// SQLite's primary-key conflict aborts just this statement. Roll back
	// the whole attached transaction and verify both original hashes.
	extended := ledgerDLL.NewProc("sqlite3_extended_errcode")
	trialOK(t, extended.Find())
	duplicate := db.exec("INSERT INTO peer.transfers VALUES(32,1)")
	code, _, _ := extended.Call(uintptr(db))
	const constraintPrimaryKey = 1555 // SQLITE_CONSTRAINT_PRIMARYKEY
	if duplicate == nil || code != constraintPrimaryKey {
		t.Fatalf("unexpected duplicate result %v, extended status %d", duplicate, code)
	}
	trialOK(t, db.exec("ROLLBACK"))
	if copies.confirm(t, epoch, dir, lab.JointFinal+8) != last || check() != files {
		t.Fatal("duplicate changed a private or mounted account")
	}
	t.Log("private pair advanced to 32 and refused a duplicate, mounted pair retained at 24")
	if transfer := os.Getenv("SIMM_APPLICATION_RETURN"); transfer != "" {
		if proof.Applications == "" || transfer == os.Getenv("SIMM_JOINT_TRANSFER") {
			t.Fatal("expected separate application return")
		}
		keepAppReturn(t, epoch, transfer, next)
	}
}
