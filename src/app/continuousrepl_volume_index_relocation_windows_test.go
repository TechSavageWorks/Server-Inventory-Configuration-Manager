//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	cr "serverinventory/internal/continuousrepl"
	lab "serverinventory/tests/volumelab"
)

const indexSpill = "paired ESE committed 24, stopped with event 25 uncommitted"

// Always in a private directory. On the update path only a worker may
// enter this function. It leaves durable transactions through 24, and a
// visible but uncommitted insert for 25.
func writeEventBoundary(t *testing.T, places indexPaths, epoch string, rows [][]byte, seed bool) {
	t.Helper()
	n := len(rows)
	if places.redirect || places.db == places.logs || places.tmp == places.db || places.tmp == places.logs ||
		(seed && n != lab.JointSeed) || (!seed && (n != lab.JointFinal || os.Getenv("SIMM_INDEX_MOVE_WORKER") != "exit" && os.Getenv("SIMM_INDEX_WRITER") != "split")) {
		t.Fatal("invalid ESE transaction scope")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	x := openIndexPaths(t, places, seed)
	first := lab.JointSeed
	if seed {
		first = 0
	}
	if !x.matches(rows[:first]) {
		t.Fatal("unexpected prior ESE state")
	}
	x.insert(rows[first:])
	x.commit()
	if !x.matches(rows) {
		t.Fatal("unexpected committed ESE state")
	}
	if seed {
		x.close()
		return
	}
	x.insert([][]byte{eventBytes(epoch, n+1)})
	if !x.matches(append(rows, eventBytes(epoch, n+1))) {
		t.Fatal("missing uncommitted event")
	}
	written, err := os.Stdout.WriteString(indexSpill + "\n")
	trialOK(t, err)
	if written != len(indexSpill)+1 {
		t.Fatal("short interruption record")
	}
	os.Exit(85)
}

func rehearsalPaths(t *testing.T, home string, create bool) ([2]string, indexPaths) {
	t.Helper()
	sub, err := filepath.Rel(os.TempDir(), home)
	trialOK(t, err)
	if !regexp.MustCompile("^TestVolumeApplicationIndexRelocation[0-9]+\\\\[0-9]{3}\\\\(original|retained)$").MatchString(sub) {
		t.Fatal("unexpected relocation root")
	}
	root := filepath.Dir(home)
	for _, path := range []string{os.TempDir(), filepath.Dir(root), root} {
		regularIndexPath(t, path, true)
	}
	dirs := [2]string{filepath.Join(home, "data"), filepath.Join(home, "journal")}
	paths := indexPaths{db: dirs[0] + "-ese", logs: dirs[1] + "-ese", tmp: filepath.Join(home, "temporary")}
	for _, dir := range []string{home, paths.db, paths.logs, paths.tmp} {
		volumeLedgerDir(t, dir, create)
		regularIndexPath(t, dir, true)
	}
	return dirs, paths
}

// Rehearse soft recovery on the receiving OS before any two-volume
// qualification. This case does not access a scratch partition. The
// exported event file supplies both the input and an independent witness.
func TestVolumeApplicationIndexRelocation(t *testing.T) {
	tx := os.Getenv("SIMM_INDEX_RELOCATE")
	if tx == "" {
		t.Skip("requires an independent driver-free receiver")
	}
	trialOK(t, lab.CheckGuest("SIMM909-DST"))
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	for _, k := range []string{epoch, tx} {
		_, err := cr.NewCheckpoint(k)
		trialOK(t, err)
	}
	if windows.RtlGetVersion().BuildNumber != 26100 || os.Getenv("SIMM_VOLUME_LAB") != "SIMM909-DST" ||
		os.Getenv("SIMM_LAB_RECOVERY") != "disposable" || filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" ||
		tx == epoch || tx != os.Getenv("SIMM_APPLICATION_RETURN") || *labPin != "" || *labSender != "" || *labDestination != "" {
		t.Fatal("unexpected ESE rehearsal scope")
	}
	for _, key := range []string{"SIMM_INDEX_RETURN", "SIMM_INDEX_STREAM", "SIMM_INDEX_WRITER", "SIMM_INDEX_STEP", "SIMM_JOINT_INDEX", "SIMM_LEDGER_MOUNT", "SIMM_INDEX_COUNT"} {
		if os.Getenv(key) != "" {
			t.Fatal("unexpected concurrent workload")
		}
	}
	if child := os.Getenv("SIMM_INDEX_MOVE_WORKER"); child != "" {
		if child != "exit" || *labStage != "" || *labEpoch != "" || *labRole != "" {
			t.Fatal("unexpected ESE child")
		}
		home, err := os.Getwd()
		trialOK(t, err)
		if filepath.Base(home) != "original" {
			t.Fatal("unexpected worker folder")
		}
		dirs, places := rehearsalPaths(t, home, false)
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<16))
		trialOK(t, err)
		want, err := readVolumeIndex(t, dirs).sum()
		trialOK(t, err)
		if len(b) <= sha256.Size || !bytes.Equal(b[:sha256.Size], want[:]) {
			t.Fatal("unexpected seed witness")
		}
		events, err := checkEvents(b[sha256.Size:], epoch, pairAdvance, false)
		trialOK(t, err)
		rows := bytes.SplitAfter(events, []byte{'\n'})
		writeEventBoundary(t, places, epoch, rows[:lab.JointFinal:lab.JointFinal], false)
		t.Fatal("expected an interrupted transaction")
	}
	if *labStage != "joint-return-reopen" || *labEpoch != tx || *labRole != "source" {
		t.Fatal("only a closed application export can start a rehearsal")
	}
	before := newReturnAudit(t, true)
	plan := before.applicationTrial(t, true)
	plan.transfer(t, true, true)
	read := func() []byte {
		app := readAppReturn(t, appReturnDir(t, epoch, tx))
		verifyReport(t, epoch, pairAdvance, app.events, app.report, false)
		events, err := checkEvents(app.events, epoch, pairAdvance, false)
		trialOK(t, err)
		return events
	}
	events := read()
	rows := bytes.SplitAfter(events, []byte{'\n'})
	if len(rows) != pairAdvance+1 || len(rows[pairAdvance]) != 0 {
		t.Fatal("incomplete events")
	}
	root := t.TempDir()
	home, retained := filepath.Join(root, "original"), filepath.Join(root, "retained")
	dirs, places := rehearsalPaths(t, home, true)
	writeEventBoundary(t, places, epoch, rows[:lab.JointSeed:lab.JointSeed], true)
	checkIndexShutdown(t, places.db, false)
	initial := readVolumeIndex(t, dirs)
	start, err := initial.sum()
	trialOK(t, err)
	exe, err := os.Executable()
	trialOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestVolumeApplicationIndexRelocation$", "-test.timeout=25s")
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "SIMM_INDEX_MOVE_WORKER=exit")
	cmd.Stdin = io.MultiReader(bytes.NewReader(start[:]), bytes.NewReader(events))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	trialOK(t, ctx.Err())
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != 85 || string(out) != indexSpill+"\n" {
		t.Fatalf("unexpected ESE rehearsal exit: %v: %.2048s", err, out)
	}
	checkIndexShutdown(t, places.db, true)
	finish := readVolumeIndex(t, dirs)
	final, err := finish.sum()
	trialOK(t, err)
	crossedIndexSets(t, initial, finish)
	if _, err := os.Lstat(retained); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("destination must be new")
	}
	// Only this test's own two sibling folders under its validated TempDir.
	rehearsalPaths(t, home, false)
	trialOK(t, os.Rename(home, retained))
	old, _ := rehearsalPaths(t, retained, false)
	unchanged := func() {
		t.Helper()
		if _, err := os.Lstat(home); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("original path reappeared")
		}
		now, err := readVolumeIndex(t, old).sum()
		trialOK(t, err)
		if now != final {
			t.Fatal("retained ESE inputs changed")
		}
	}
	unchanged()
	began := time.Now()
	initial.restoreCopies(t, epoch, bytes.Join(rows[:lab.JointSeed], nil), lab.JointSeed, false)
	unchanged()
	partial := bytes.Join(rows[:lab.JointFinal], nil)
	partial = append(partial, rows[lab.JointFinal][:19]...)
	finish.restoreCopies(t, epoch, partial, lab.JointFinal, true)
	elapsed := time.Since(began)
	unchanged()
	after := newReturnAudit(t, true)
	if after.id != before.id || !bytes.Equal(after.reference, before.reference) || after.applicationTrial(t, true).id != plan.id || !bytes.Equal(events, read()) {
		t.Fatal("rehearsal modified its witness")
	}
	t.Logf("ESE relocation verified rows=32 sha256=%x exit=85 original_absent=true elapsed_ns=%d", sha256.Sum256(events), elapsed.Nanoseconds())
}

func (set volumeIndex) restoreCopies(t *testing.T, epoch string, events []byte, n int, extend bool) {
	t.Helper()
	trialOK(t, lab.CheckGuest("SIMM909-DST"))
	if windows.RtlGetVersion().BuildNumber != 26100 || os.Getenv("SIMM_VOLUME_LAB") != "SIMM909-DST" || os.Getenv("SIMM_VOLUME_TRIAL") != epoch || filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" || extend != (n == lab.JointFinal) {
		t.Fatal("unexpected private recovery context")
	}
	set.negativeChecks(t)
	rows := volumeIndexRows(t, epoch, events, n)
	root := t.TempDir()
	if !strings.HasPrefix(root, os.TempDir()+"\\") {
		t.Fatal("unexpected recovery directory")
	}
	places := indexPaths{db: filepath.Join(root, "database"), logs: filepath.Join(root, "logs"), tmp: filepath.Join(root, "temporary"), redirect: true}
	regularIndexPath(t, os.TempDir(), true)
	regularIndexPath(t, filepath.Dir(root), true)
	regularIndexPath(t, root, true)
	for _, dir := range []string{places.db, places.logs, places.tmp} {
		volumeLedgerDir(t, dir, true)
		regularIndexPath(t, dir, true)
	}
	for _, f := range set {
		dir := places.db
		if f.member == 1 {
			dir = places.logs
		}
		writeLedgerFile(t, dir, f.name, f.data)
		if !bytes.Equal(jointArtifact(t, dir, f.name, 8<<20), f.data) {
			t.Fatal("private ESE input changed")
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	checkIndexShutdown(t, places.db, n == lab.JointFinal)
	x := openIndexPaths(t, places, false)
	if !x.matches(rows) {
		t.Fatal("recovered ESE rows differ from captured events")
	}
	if extend {
		for i := n + 1; i <= pairAdvance; i++ {
			rows = append(rows, eventBytes(epoch, i))
		}
		x.insert(rows[n:])
		x.commit()
	}
	x.close()
	checkIndexShutdown(t, places.db, false)
	y := openIndexPaths(t, places, false)
	if !y.matches(rows) {
		t.Fatal("private ESE continuation incomplete")
	}
	y.close()
	checkIndexShutdown(t, places.db, false)
	t.Logf("paired ESE recovered=%d dirty=%t verified after reopen=%d", n, n == lab.JointFinal, len(rows))
}
