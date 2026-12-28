//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	cr "serverinventory/internal/continuousrepl"
	lab "serverinventory/tests/volumelab"
)

// This downstream application runs on a clean disposable OS only. Use the
// system ESE engine in a separate process so that closing the supervisor's
// journals cannot accidentally terminate or flush an ESE transaction.
const (
	indexGroup  = 8
	indexSlot   = 96
	indexImage  = indexSlot * pairAdvance
	indexBefore = "index stopped inside first half of transaction"
	indexAfter  = "index committed, stopped with extra unfinished insert"
)

// ESE is opened only in a worker with the validated, private test directory
// as its working directory. It never receives a database path on stdin.
func indexDir(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	trialOK(t, err)
	relative, err := filepath.Rel(os.TempDir(), dir)
	trialOK(t, err)
	if !regexp.MustCompile("^TestVolumeApplicationIndex[0-9]+\\\\[0-9]{3}\\\\index$").MatchString(relative) {
		t.Fatal("unexpected index working directory")
	}
	for path := dir; ; path = filepath.Dir(path) {
		w, err := windows.UTF16PtrFromString(path)
		trialOK(t, err)
		attrs, err := windows.GetFileAttributes(w)
		trialOK(t, err)
		if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || attrs&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
			t.Fatal("unexpected index folder")
		}
		if strings.EqualFold(path, os.TempDir()) {
			break
		}
		if filepath.Dir(path) == path {
			t.Fatal("unexpected index root")
		}
	}
	return dir
}

func indexRows(t *testing.T, epoch string, data []byte, n int) [][]byte {
	t.Helper()
	if n < 0 || n > pairAdvance || n%indexGroup != 0 || len(data) != indexImage || !bytes.Equal(data[n*indexSlot:], make([]byte, indexImage-n*indexSlot)) {
		t.Fatal("unexpected event boundary or trailing data")
	}
	rows := make([][]byte, n)
	for i := range rows {
		row := bytes.TrimRight(data[i*indexSlot:(i+1)*indexSlot], "\x00")
		if !bytes.Equal(row, eventBytes(epoch, i+1)) {
			t.Fatal("unexpected index input")
		}
		rows[i] = row
	}
	return rows
}

func indexChild(t *testing.T, epoch, step string) {
	t.Helper()
	dir := indexDir(t)
	n, err := strconv.Atoi(os.Getenv("SIMM_INDEX_COUNT"))
	trialOK(t, err)
	if step == "create" && n != 0 || step == "check" && n != pairAdvance || step != "create" && n < indexGroup {
		t.Fatal("invalid transaction step")
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, indexImage+1))
	trialOK(t, err)
	rows := indexRows(t, epoch, data, n)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	x := openEventIndex(t, dir, step == "create")
	stop := func(msg string, code int) {
		written, err := os.Stdout.WriteString(msg + "\n")
		trialOK(t, err)
		if written != len(msg)+1 {
			t.Fatal("incomplete worker marker")
		}
		// Deliberately skip all cleanup. The next child must perform
		// recovery before it can validate or apply any further events.
		os.Exit(code)
	}
	switch step {
	case "before", "after":
		if !x.matches(rows[:n-indexGroup]) {
			t.Fatal("unexpected prefix before transaction")
		}
		if step == "before" {
			x.insert(rows[n-indexGroup : n-indexGroup/2])
			if !x.matches(rows[:n-indexGroup/2]) {
				t.Fatal("unfinished batch was not visible")
			}
			stop(indexBefore, 83)
		}
		x.insert(rows[n-indexGroup:])
		x.commit()
		x.insert([][]byte{eventBytes(epoch, n+1)})
		if !x.matches(append(rows, eventBytes(epoch, n+1))) {
			t.Fatal("unexpected committed prefix or unfinished event")
		}
		stop(indexAfter, 84)
	case "retry":
		// Replaying a group must find its exact committed prefix.
		// A duplicate and an altered row must both fail inspection.
		if !x.matches(rows) {
			t.Fatal("retry did not recover exactly one committed batch")
		}
		wrong := append([][]byte(nil), rows...)
		wrong[n-1] = eventBytes(epoch, n)
		wrong[n-1][len(wrong[n-1])-1] = ' '
		if x.matches(wrong) {
			t.Fatal("accepted a changed row")
		}
		x.insert([][]byte{rows[n-indexGroup]})
		if x.matches(append(rows, eventBytes(epoch, n+1))) {
			t.Fatal("accepted a duplicate in place of the next event")
		}
		p := x.proc("JetRollback")
		p.ok(p.Call(x.session, 0))
	case "create", "check":
	default:
		t.Fatal("unexpected worker operation")
	}
	if !x.matches(rows) {
		t.Fatal("unexpected final index")
	}
	x.close()
	_, err = os.Stdout.WriteString("verified " + step + " " + strconv.Itoa(n) + "\n")
	trialOK(t, err)
}

func indexRun(t *testing.T, dir, step string, n int, data []byte) {
	t.Helper()
	exe, err := os.Executable()
	trialOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestVolumeApplicationIndex$", "-test.timeout=55s")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = bytes.NewReader(data)
	cmd.Env = append(os.Environ(), "SIMM_INDEX_STEP="+step, "SIMM_INDEX_COUNT="+strconv.Itoa(n))
	out, err := cmd.CombinedOutput()
	trialOK(t, ctx.Err())
	if step == "before" || step == "after" {
		code, msg := 83, indexBefore
		if step == "after" {
			code, msg = 84, indexAfter
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != code || string(out) != msg+"\n" {
			t.Fatalf("expected %s exit at %d, got %v: %.2048s", step, n, err, out)
		}
		return
	}
	if err != nil || string(out) != "verified "+step+" "+strconv.Itoa(n)+"\nPASS\n" {
		t.Fatalf("index %s at %d: %v: %.2048s", step, n, err, out)
	}
}

// Each record updates exactly one fixed-size slot. Both journals are
// file-backed and local to this isolated replay. No network or volume
// journal is modified here.
func replayIndex(t *testing.T, epoch string, events []byte) {
	t.Helper()
	started := time.Now()
	_, err := checkEvents(events, epoch, pairAdvance, false)
	trialOK(t, err)
	whole := make([]byte, indexImage)
	for i, line := range bytes.SplitAfter(events, []byte{'\n'}) {
		if len(line) == 0 && i == pairAdvance {
			break
		}
		if len(line) == 0 || len(line) > indexSlot || i >= pairAdvance {
			t.Fatal("unexpected event size")
		}
		copy(whole[i*indexSlot:], line)
	}
	indexRows(t, epoch, whole, pairAdvance)
	blank := make([]byte, indexImage)
	dir, folder := t.TempDir(), filepath.Join(t.TempDir(), "index")
	volumeLedgerDir(t, folder, true)
	indexRun(t, folder, "create", 0, blank)
	seed, err := cr.MeasureSeed(0, bytes.NewReader(blank))
	trialOK(t, err)
	var nonce [16]byte
	_, err = rand.Read(nonce[:])
	trialOK(t, err)
	id := cr.Stream{Job: "SIMM909-index", Volume: "private-events", Epoch: hex.EncodeToString(nonce[:]), Seed: seed}
	if id.Epoch == epoch || id.Epoch == *labEpoch {
		t.Fatal("reused epoch")
	}
	const payload = indexSlot + 4
	const stored = payload + 4 + sha256.Size
	const capacity = indexGroup * stored
	q, err := cr.CreateBufferedSource(dir, id, capacity, capacity)
	trialOK(t, err)
	defer func() {
		if err := q.Close(); err != nil {
			t.Error(err)
		}
	}()
	dst, err := cr.CreateTarget(dir, id, pairAdvance*stored)
	trialOK(t, err)
	defer func() {
		if err := dst.Close(); err != nil {
			t.Error(err)
		}
	}()
	receipt, err := dst.InstallSeed(id, bytes.NewReader(blank))
	trialOK(t, err)
	trialOK(t, q.ConfirmSeed(receipt))
	tip := id.Boundary()
	var generation uint64
	backlog := func(input, outstanding uint64, paused bool) {
		t.Helper()
		b, err := q.Backlog()
		trialOK(t, err)
		if b.Head != tip || b.Paused != paused || b.PauseGeneration != generation ||
			b.Capture.Records != input || b.Delivery.Records != outstanding || b.PayloadBytes() != int64(input+outstanding)*payload ||
			b.Capture.StoredBytes != int64(input)*stored || b.Delivery.StoredBytes != int64(outstanding)*stored ||
			b.Capture.CapacityBytes != capacity || b.Delivery.CapacityBytes != capacity {
			t.Fatal("unexpected index backlog")
		}
	}
	reopen := func() {
		t.Helper()
		trialOK(t, q.Close())
		trialOK(t, dst.Close())
		next, err := cr.OpenBufferedSource(dir, id)
		trialOK(t, err)
		q = next
		target, err := cr.OpenTarget(dir, id)
		trialOK(t, err)
		dst = target
	}
	pause := func() {
		generation++
		trialOK(t, q.SetPaused(id, generation, true))
		trialOK(t, dst.SetPaused(id, generation, true))
	}
	group := make([]int, indexGroup)
	for i := range group {
		group[i] = payload
	}
	attempts := 0
	for n := indexGroup; n <= pairAdvance; n += indexGroup {
		makeRecord := func(index int) []byte {
			offset := (n - indexGroup + index) * indexSlot
			return append(binary.BigEndian.AppendUint32(nil, uint32(offset)), whole[offset:offset+indexSlot]...)
		}
		tip, err = q.CaptureBatch(tip, group, func(i int) ([]byte, error) { return makeRecord(i), nil })
		trialOK(t, err)
		backlog(indexGroup, 0, false)
		_, err = q.Capture(tip, payload, func() ([]byte, error) { t.Fatal("read past full input ring"); return nil, nil })
		if !errors.Is(err, cr.ErrInputFull) {
			t.Fatal("full index input did not apply backpressure")
		}
		var original []byte
		for _, step := range []string{"before", "after", "retry"} {
			count, err := q.DrainGroups(context.Background(), func(_ context.Context, records []cr.Record) ([]byte, error) {
				attempts++
				if len(records) != indexGroup {
					t.Fatal("unexpected index group")
				}
				for i, record := range records {
					if record.Sequence != uint64(n-indexGroup+i+1) || record.Stream != id || !bytes.Equal(makeRecord(i), record.Payload) {
						t.Fatal("index replay changed")
					}
				}
				ack, err := dst.ApplyGroup(records)
				trialOK(t, err)
				raw, err := ack.MarshalBinary()
				trialOK(t, err)
				if step == "before" {
					original = bytes.Clone(raw)
				} else if !bytes.Equal(raw, original) {
					t.Fatal("index receipt changed on replay")
				}
				image, point, err := dst.FixtureImage()
				trialOK(t, err)
				if point != tip {
					t.Fatal("unexpected event image cursor")
				}
				indexRows(t, epoch, image, n)
				backlog(0, indexGroup, false)
				indexRun(t, folder, step, n, image)
				if step == "retry" {
					return raw, nil
				}
				return nil, io.ErrUnexpectedEOF
			})
			if step == "retry" {
				trialOK(t, err)
				if count != indexGroup {
					t.Fatal("incomplete index receipt")
				}
				backlog(0, 0, false)
				continue
			}
			if !errors.Is(err, io.ErrUnexpectedEOF) || count != 0 {
				t.Fatal("lost receipt released the backlog")
			}
			pause()
			backlog(0, indexGroup, true)
			reopen()
			backlog(0, indexGroup, true)
			trialOK(t, dst.CheckFrozenTarget(tip, generation))
			if !errors.Is(q.CheckFrozenSource(tip, generation), cr.ErrSequence) {
				t.Fatal("released an unconfirmed event boundary")
			}
			generation++
			trialOK(t, dst.SetPaused(id, generation, false))
			trialOK(t, q.SetPaused(id, generation, false))
			backlog(0, indexGroup, false)
		}
		t.Logf("index boundary=%d attempts=%d lost=2 reopens=2 pending=0", n, attempts)
	}
	if tip.Cursor != pairAdvance || generation != 16 || attempts != 12 {
		t.Fatal("unexpected recovery counters")
	}
	pause()
	reopen()
	backlog(0, 0, true)
	want := cr.FrozenFixture{Tip: tip, PauseGeneration: generation, ImageDigest: sha256.Sum256(whole)}
	trialOK(t, q.InspectFrozen(dst, want, func(image []byte) error {
		indexRun(t, folder, "check", pairAdvance, image)
		return nil
	}))
	t.Logf("ESE verified events=%d bytes=%d sha256=%x groups=4 attempts=%d exits=8 journal_reopens=9 duplicate_checks=4 full_input=4 peak_bytes=%d elapsed_ns=%d",
		pairAdvance, len(events), sha256.Sum256(events), attempts, indexGroup*payload, time.Since(started).Nanoseconds())
}

// Reuse the audited application return. The original source reads the
// received event range, never its own independently generated reference.
// The original receiver reads its export from the two agreeing mounts.
func TestVolumeApplicationIndex(t *testing.T) {
	tx := os.Getenv("SIMM_INDEX_RETURN")
	if tx == "" {
		t.Skip("requires a completed, independent private application return")
	}
	epoch := os.Getenv("SIMM_VOLUME_TRIAL")
	guest := os.Getenv("SIMM_VOLUME_LAB")
	trialOK(t, lab.CheckGuest(guest))
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		!regexp.MustCompile("^[0-9a-f]{32}$").MatchString(epoch) || tx != os.Getenv("SIMM_APPLICATION_RETURN") ||
		*labPin != "" || *labSender != "" || *labDestination != "" {
		t.Fatal("unexpected application index context")
	}
	appReturnDir(t, epoch, tx)
	if step := os.Getenv("SIMM_INDEX_STEP"); step != "" {
		if *labEpoch != "" || *labRole != "" || *labStage != "" {
			t.Fatal("unexpected worker flags")
		}
		indexChild(t, epoch, step)
		return
	}
	sending := guest == "SIMM909-DST"
	if *labStage != "joint-return-reopen" || *labEpoch != tx || sending && *labRole != "source" || !sending && *labRole != "target" ||
		os.Getenv("SIMM_INDEX_COUNT") != "" {
		t.Fatal("expected an isolated application return reopen")
	}
	withReturnedEvents(t, epoch, tx, sending, func(events []byte) { replayIndex(t, epoch, events) })
}

func withReturnedEvents(t *testing.T, epoch, tx string, sending bool, consume func([]byte)) {
	t.Helper()
	a := newReturnAudit(t, sending)
	plan := a.applicationTrial(t, sending)
	plan.transfer(t, sending, true)
	var events []byte
	if sending {
		app := readAppReturn(t, appReturnDir(t, epoch, tx))
		verifyReport(t, epoch, pairAdvance, app.events, app.report, false)
		events = app.events
	} else {
		target, err := cr.OpenTarget(trialDir(t, false), plan.id)
		trialOK(t, err)
		defer target.Close()
		data, point, err := target.FixtureImage()
		trialOK(t, err)
		trialOK(t, target.CheckFrozenTarget(plan.trace(nil), 3))
		trialOK(t, target.Close())
		if point != plan.trace(nil) || len(data) != len(plan.seed) || plan.eventStart <= 0 || plan.eventEnd <= plan.eventStart || plan.eventEnd >= len(data) {
			t.Fatal("received index range mismatch")
		}
		events = data[plan.eventStart:plan.eventEnd:plan.eventEnd]
	}
	consume(events)
	again := newReturnAudit(t, sending)
	if again.id != a.id || !bytes.Equal(again.reference, a.reference) || again.applicationTrial(t, sending).id != plan.id {
		t.Fatal("return evidence changed during ESE replay")
	}
}
