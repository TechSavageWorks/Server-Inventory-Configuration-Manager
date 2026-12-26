//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

func verifiedLedgerTool(t *testing.T, name, hash string) string {
	t.Helper()
	if !regexp.MustCompile("^simm-volume-[0-9]{3,5}[.]test[.]exe$").MatchString(name) {
		t.Fatal("unexpected ledger process")
	}
	path := filepath.Join("C:\\SIMM909", name)
	info, err := os.Lstat(path)
	fail(t, err)
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 128<<20 {
		t.Fatal("unexpected ledger test image")
	}
	f, err := os.Open(path)
	fail(t, err)
	sum := sha256.New()
	_, err = io.Copy(sum, f)
	fail(t, errors.Join(err, f.Close()))
	if !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), hash) {
		t.Fatal("ledger tool hash mismatch")
	}
	return path
}

func ledgerActor(t *testing.T, ctx context.Context, step string, read func(<-chan struct{})) {
	t.Helper()
	crash := CrashTrial(os.Getenv("SIMM_POINT_WIRE"))
	if step != "update" && step != "final" && !(step == "recover" && crash) {
		t.Fatal("unexpected ledger process")
	}
	runLedgerActor(t, ctx, step, false, read)
}

func runLedgerActor(t *testing.T, ctx context.Context, step string, joint bool, read func(<-chan struct{})) {
	t.Helper()
	name, variable := "TestVolumeLedgerWriter", "SIMM_LEDGER_STEP"
	crash := CrashTrial(os.Getenv("SIMM_POINT_WIRE"))
	if joint {
		if (step != "update" && step != "interrupt" && step != "recover") || read == nil || os.Getenv("SIMM_POINT_WIRE") != "" {
			t.Fatal("unexpected joint process")
		}
		name, variable = "TestVolumePairWriter", "SIMM_JOINT_STEP"
	}
	path := verifiedLedgerTool(t, os.Getenv("SIMM_LEDGER_WRITER"), os.Getenv("SIMM_LEDGER_HASH"))
	c, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(c, path, "-test.v", "-test.timeout=4m", "-test.run=^"+name+"$")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Dir = filepath.Dir(path)
	cmd.Env = append(os.Environ(), variable+"="+step)
	if joint && (step == "interrupt" || step == "recover") {
		cmd.Env = append(cmd.Env, "SIMM_JOINT_FAULT=rollback")
	}
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	fail(t, cmd.Start())
	done := make(chan struct{})
	var err error
	go func() { err = cmd.Wait(); close(done) }()
	defer func() { <-done; t.Logf("SQLite %s: %s", step, log.String()) }()
	if read != nil {
		read(done)
	}
	<-done
	if joint && step == "interrupt" {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 79 || c.Err() != nil ||
			!strings.Contains(log.String(), "both uncommitted accounts flushed before transfer 17") {
			t.Fatalf("unexpected joint interruption: %v", err)
		}
		return
	}
	if crash && step == "update" {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 78 || !strings.Contains(log.String(), "interrupted transfer 49 with dirty pages flushed") || c.Err() != nil {
			t.Fatalf("unexpected writer termination: %v", err)
		}
		return
	}
	fail(t, err)
	if !strings.Contains(log.String(), "--- PASS: "+name+" ") || strings.Contains(log.String(), "--- SKIP:") {
		t.Fatal("ledger writer was skipped")
	}
}

func ledgerDigest(b []byte) string {
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:])
}

// The two VSS observations bracket the capture. Do not pass through a
// snapshot transition while armed. Check exact database bytes on both
// sides of each interval and require an independent final volume read.
func runLedgerPoint(t *testing.T, ctx context.Context, epoch string, remove bool) {
	t.Helper()
	pipeline := os.Getenv("SIMM_LEDGER_PIPELINE")
	if pipeline != "" && (pipeline != "1" || os.Getenv("SIMM_POINT_WIRE") != "live-hold" || !remove) {
		t.Fatal("provisional delivery requires a held-writer trial")
	}
	reopen := os.Getenv("SIMM_LEDGER_REOPEN")
	if reopen != "" && (pipeline != "1" || reopen != "exit") {
		t.Fatal("expected provisional delivery before owner exit")
	}
	checkNTFS(t)
	v := openSource(t)
	waitDisarmed(t, v)
	dir := filepath.Join("X:\\", "SIMM909-"+epoch)
	path := filepath.Join(dir, "live.db")
	read := inputFiles(t, filepath.Join(os.TempDir(), "simm909-"+epoch+"-ledger"))
	seed := read("seed.db", LedgerSize)
	first, err := DecodeLedgerLog(epoch, read("writer.log", 4096), LedgerFirst)
	fail(t, err)
	if len(seed) != LedgerSize || sha256.Sum256(seed) != first[0].Digest || !bytes.Equal(seed, inputFiles(t, dir)("live.db", LedgerSize)) {
		t.Fatal("seed differs from held transaction")
	}
	mode, action := "ledger", uint32(armPoints)
	if remove {
		mode, action = "delete", armTrimPoints
		switch os.Getenv("SIMM_POINT_WIRE") {
		case "live-crash":
			mode = "crash"
		case "live-hold":
			mode = "hold"
		}
	}
	v, b := monitoredFixture(t, v, path, seed, action)
	in := beginNTFS(t, epoch, mode, b.at, b.data, b.digest)
	in.continuation = b.layout.Continuation
	view, err := b.layout.view(LedgerSize)
	fail(t, err)
	t.Logf("ledger pages in file order (byte offsets) %v", view.starts)
	link := in.connectPoint(t, ctx)
	start := time.Now()
	stream := func(done <-chan struct{}) { in.concurrentPoint(t, ctx, v, link, done, false, LedgerSize) }
	ledgerActor(t, ctx, "update", stream)
	var crash *LedgerCrash
	if in.pointSeed().interrupted() {
		partial, err := DecodeLedgerLog(epoch, read("writer.log", 4096), LedgerInterrupted)
		fail(t, err)
		crash = in.interruption(t, v, path, partial[len(partial)-1].Digest)
		if mode == "hold" {
			in.holdWriter(t, ctx, v, link, *crash)
		}
		previous, confirmed, fragments := in.Tip.Cursor, link.confirmed, link.fileFrames
		ledgerActor(t, ctx, "recover", stream)
		if in.Tip.Cursor <= previous || link.confirmed <= confirmed || link.fileFrames <= fragments {
			t.Fatal("capture or application transfer stopped across writer restart")
		}
	}
	events, err := DecodeLedgerLog(epoch, read("writer.log", 4096), LedgerBoundary)
	fail(t, err)
	current := inputFiles(t, dir)("live.db", LedgerSize)
	var journal []byte
	var rollback LedgerSidecar
	if remove {
		noRollbackJournal(t, path)
	} else {
		journal = inputFiles(t, dir)("live.db-journal", 128<<10)
		if !ColdLedgerJournal(journal) {
			t.Fatal("expected a complete invalidated persistent rollback journal")
		}
		rollback = LedgerSidecar{extentMap: fixtureExtent(t, v.h, path+"-journal", len(journal), LedgerSize), Size: len(journal), Digest: sha256.Sum256(journal)}
		if !rollback.valid(b.layout) {
			t.Fatal("wrong rollback extent")
		}
	}
	if len(current) != LedgerSize || events[0] != first[0] || sha256.Sum256(current) != events[len(events)-1].Digest || fixtureExtent(t, v.h, path, LedgerSize, LedgerSize) != b.layout {
		t.Fatal("ledger extent or committed image changed")
	}
	lockForPoint(t, v)
	end := in.pointEnd(t, v)
	result := checkPointTrace(t, in, b.data, end, [][]byte{current})
	result.Crash = crash
	if remove {
		in.finishTrim(t, v, end, b.data, &result)
	} else {
		mapping, err := rollback.view(rollback.Size)
		fail(t, err)
		if !bytes.Equal(mapping.image(b.data), journal) {
			t.Fatal("rollback bytes differ from locked image")
		}
		result.Journal = &rollback
		result.After = scanNTFS(t, v.h, b.data, true)
	}
	v.do(t, reset, 0)
	unlockNTFS(t, v.h)
	v.close()
	t.Logf("locked ledger after %s, %d input commits, peak sampled ring %d, outstanding %d, SHA256=%x", time.Since(start), in.commits, in.peak, result.Tip.Cursor-link.last.Cursor, result.After)

	// Reopen the same database at 64 and hold a real competing writer
	// out across the snapshot. Release it and commit 65 before accepting.
	var provisional func(<-chan struct{})
	if pipeline == "1" {
		provisional = func(done <-chan struct{}) {
			in.duringSnapshot(t, ctx, link, result, done)
			if reopen == "exit" {
				in.reopenRetained(t)
			}
		}
	}
	ledgerActor(t, ctx, "final", provisional)
	raw := read("writer.log", 4096)
	next := inputFiles(t, dir)("live.db", LedgerSize)
	if remove {
		noRollbackJournal(t, path)
		noRollbackJournal(t, filepath.Join(os.TempDir(), "simm909-"+epoch+"-ledger", "final.db"))
	} else if !bytes.Equal(journal, read("final.db-journal", 128<<10)) {
		t.Fatal("shadow rollback journal differs")
	}
	evidence := thawEvidence{events, current, read("final.db", LedgerSize), next, raw}
	if reopen == "exit" {
		in.rejectBadThaw(t, result, evidence)
	}
	result.LedgerLog, err = evidence.verifiedLog(result)
	fail(t, err)
	in.deliverPoint(t, ctx, link, result)
	t.Logf("verified sender after %s, age of transaction %d at confirmation %s, post-thaw %d excluded", time.Since(start), LedgerBoundary, time.Since(events[len(events)-1].UTC), LedgerNext)
}

// The snapshot, writer history and separately read database must all
// agree with the locked candidate before its terminal group can leave.
type thawEvidence struct {
	events                     []LedgerEvent
	current, shadow, next, log []byte
}

func (e thawEvidence) verifiedLog(s PointSeal) (string, error) {
	all, err := DecodeLedgerLog(s.Seed.Stream.Epoch, e.log, LedgerNext)
	if err != nil || len(e.events) != len(all)-1 || s.LedgerLog != "" || len(e.current) != LedgerSize || len(e.next) != LedgerSize ||
		!bytes.Equal(e.current, e.shadow) || bytes.Equal(e.next, e.current) || sha256.Sum256(e.current) != s.File ||
		s.File != all[len(all)-2].Digest || sha256.Sum256(e.next) != all[len(all)-1].Digest {
		return "", cr.ErrReconcile
	}
	for i, event := range e.events {
		if event != all[i] {
			return "", cr.ErrReconcile
		}
	}
	return ledgerDigest(e.log), nil
}

func noRollbackJournal(t *testing.T, database string) {
	t.Helper()
	if _, err := os.Lstat(database + "-journal"); !os.IsNotExist(err) {
		t.Fatal("unexpected rollback journal")
	}
}

// Send only the receiver's own ordered database images over an anonymous
// local pipe. The independent application process reads its own copy of
// the writer log. It receives no paths or SQL from the replay process.
func inspectLedgerHistory(t *testing.T, s PointSeal, images []byte) {
	t.Helper()
	assertGuest(t, "SIMM909-DST")
	if os.Getenv("SIMM_LEDGER_HISTORY") != "verify" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		os.Getenv("SIMM_LEDGER_STEP") != "" || filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" ||
		os.Getenv("SIMM_VOLUME_TRIAL") != s.Seed.Stream.Epoch || !s.Seed.ledger() ||
		len(images) != (LedgerBoundary-LedgerFirst+1)*LedgerSize {
		t.Fatal("incomplete or unexpected database history")
	}
	exe := verifiedLedgerTool(t, os.Getenv("SIMM_LEDGER_INSPECTOR"), os.Getenv("SIMM_LEDGER_HASH"))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.v", "-test.timeout=110s", "-test.run=^TestVolumeLedgerReceipt$")
	cmd.Env = append(os.Environ(), "SIMM_LEDGER_STEP=history")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stdin = bytes.NewReader(images)
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("--- PASS: TestVolumeLedgerReceipt ")) ||
		!bytes.Contains(out, []byte("SQLite opened 49 independent images")) ||
		!bytes.Contains(out, []byte("verified 49 next commits")) || bytes.Contains(out, []byte("--- SKIP:")) {
		t.Fatalf("application history failed: %v: %.1200s", err, out)
	}
	t.Logf("independent application history: %s", out)
}

// Verify the receiver's own history against hashes supplied separately
// after both peers paused. Neither snapshot database goes to the receiver.
func replayLedger(t *testing.T, s PointSeal, records []cr.Record, seed io.Reader) {
	t.Helper()
	epoch := s.Tip.Stream.Epoch
	base := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch)
	raw := inputFiles(t, base+"-ntfs-seed")("writer.log", 4096)
	if ledgerDigest(raw) != s.LedgerLog {
		t.Fatal("unbound writer log")
	}
	events, err := DecodeLedgerLog(epoch, raw, LedgerNext)
	fail(t, err)
	for _, part := range [][]byte{raw, raw[32:], raw[len(raw)/2:], raw[len(raw)-1:]} {
		part[0] ^= 1
		_, err := DecodeLedgerLog(epoch, raw, LedgerNext)
		part[0] ^= 1
		if !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("changed ledger history accepted")
		}
	}
	if _, err = DecodeLedgerLog(epoch, raw[:len(raw)-ledgerEntry], LedgerNext); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("missing post-thaw witness")
	}
	order := map[[32]byte]int{}
	for _, e := range events {
		order[e.Digest] = e.Sequence
	}
	image := make([]byte, scratchBytes)
	_, err = io.ReadFull(seed, image)
	fail(t, err)
	var extra [1]byte
	if n, err := seed.Read(extra[:]); n != 0 || err != io.EOF || sha256.Sum256(image) != s.Seed.Before {
		t.Fatal("ledger seed size or digest changed")
	}
	h := sha256.New()
	_, _ = h.Write(image)
	_, _ = h.Write(make([]byte, 8))
	if !bytes.Equal(h.Sum(nil), s.Tip.Stream.Seed.Digest[:]) {
		t.Fatal("ledger seed not bound to journal")
	}
	view, err := s.Seed.view(LedgerSize)
	fail(t, err)
	t.Logf("receiver ledger pages in file order (byte offsets) %v", view.starts)
	frozen := view.image(image)
	if order[sha256.Sum256(frozen)] != LedgerFirst {
		t.Fatal("wrong seed transaction")
	}
	var images []byte
	if os.Getenv("SIMM_LEDGER_HISTORY") != "" {
		images = append(make([]byte, 0, (LedgerBoundary-LedgerFirst+1)*LedgerSize), frozen...)
	}
	var matched int
	last := LedgerFirst
	var hot, rollback []byte
	for _, r := range records {
		at := int(binary.BigEndian.Uint32(r.Payload))
		data := r.Payload[4:]
		if at != scratchBytes {
			copy(image[at:], data)
		}
		if w := s.Crash; w != nil && r.Sequence == w.Cursor {
			j := w.Journal
			hot = view.image(image)
			mapping, err := j.view(j.Size)
			fail(t, err)
			rollback = mapping.image(image)
			if r.Digest != w.Chain || order[w.Committed] != LedgerInterrupted || order[w.Database] != 0 || !w.Matches(hot, rollback) {
				t.Fatal("uncommitted database or rollback journal differs at interruption")
			}
		}
		if at != scratchBytes {
			continue
		}
		if (s.Trim != nil && r.Sequence > s.Trim.DriverTail) || binary.BigEndian.Uint64(data)&untrustedFlush != 0 {
			continue
		}
		observed := view.image(image)
		n := order[sha256.Sum256(observed)]
		if n == 0 {
			continue
		}
		if n < last || n >= LedgerNext {
			t.Fatal("inverted or post-thaw transaction in recovery")
		}
		if n > last {
			if images != nil {
				if n != last+1 {
					t.Fatalf("missing clean database image for transfer %d", last+1)
				}
				images = append(images, observed...)
			}
			matched++
			last = n
		}
	}
	file := view.image(image)
	if last != LedgerBoundary || sha256.Sum256(file) != s.File || sha256.Sum256(image) != s.After {
		t.Fatal("ledger transaction or full image mismatch")
	}
	// This is a regular file on the receiver's disposable OS disk. No
	// raw write or filesystem mount is attempted.
	f, err := os.CreateTemp(t.TempDir(), "ledger-image-*.bin")
	fail(t, err)
	_, err = f.Write(image)
	if err == nil {
		err = f.Sync()
	}
	fail(t, errors.Join(err, f.Close()))
	check, err := os.Open(f.Name())
	fail(t, err)
	defer check.Close()
	h.Reset()
	size, err := io.Copy(h, check)
	fail(t, err)
	recovered, err := view.read(check)
	fail(t, err)
	if size != scratchBytes || !bytes.Equal(h.Sum(nil), s.After[:]) || !bytes.Equal(recovered, file) {
		t.Fatal("reopened ledger replica changed")
	}
	dest := filepath.Join(base+"-target", "recovered.db")
	if s.Crash != nil {
		if !s.Crash.Matches(hot, rollback) {
			t.Fatal("missing interrupted files")
		}
		if s.Seed.Stream.Volume == "ntfs-hold" {
			checkPriorRecovery(t, base+"-ntfs-seed", s)
			dst := inputFiles(t, base+"-target")
			if !s.Crash.Matches(dst("hot.db", LedgerSize), dst("hot.db-journal", 128<<10)) {
				t.Fatal("receiver did not preserve its early recovery")
			}
		}
		preserveInterrupted(t, base+"-target", hot, rollback)
		t.Logf("reconstructed interrupted transfer from prefix %d, %d-byte hot journal, prior SHA256=%x", s.Crash.Cursor, len(rollback), s.Crash.Committed)
	}
	if s.Trim != nil {
		noRollbackJournal(t, dest)
		t.Logf("verified %d locked pages after driver tail %d, no rollback journal", s.Trim.Pages, s.Trim.DriverTail)
	} else {
		j := s.Journal
		mapping, err := j.view(j.Size)
		fail(t, err)
		rollback, err := mapping.read(check)
		fail(t, err)
		if !ColdLedgerJournal(rollback) || sha256.Sum256(rollback) != j.Digest {
			t.Fatal("incorrect or active SQLite rollback journal")
		}
		if _, err := os.Lstat(dest + "-journal"); os.IsNotExist(err) {
			saveNew(t, dest+"-journal", rollback)
		} else {
			fail(t, err)
		}
		if !bytes.Equal(inputFiles(t, base+"-target")("recovered.db-journal", 128<<10), rollback) {
			t.Fatal("recovered rollback journal differs")
		}
		t.Logf("reconstructed cold SQLite rollback journal of %d bytes, SHA256=%x", j.Size, j.Digest)
	}
	if _, err := os.Lstat(dest); os.IsNotExist(err) {
		saveNew(t, dest, recovered)
	} else {
		fail(t, err)
	}
	if !bytes.Equal(inputFiles(t, base+"-target")("recovered.db", LedgerSize), recovered) {
		t.Fatal("recovered database differs")
	}
	if os.Getenv("SIMM_LEDGER_MOUNT") != "" {
		verifyMountedLedger(t, s, image)
	}
	if images != nil {
		inspectLedgerHistory(t, s, images)
	}
	t.Logf("cursor %d, observed %d/%d transaction images at clean flushes, locked transaction %d, %d disputed flushes, partition SHA256=%x", s.Tip.Cursor, matched, LedgerBoundary-LedgerFirst, last, s.Uncertain, s.After)
}
