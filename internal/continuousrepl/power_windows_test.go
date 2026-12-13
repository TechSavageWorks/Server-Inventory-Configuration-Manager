//go:build windows && simm_repl_lab

package continuousrepl

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Stop at an actual sync, after writing the intention and payload but
// before publishing the checkpoint. Never simulate success on a failed sync.
type stopAfterData struct {
	journalFile
	syncs int
	stop  func()
}

func (f *stopAfterData) Sync() error {
	if err := f.journalFile.Sync(); err != nil {
		return err
	}
	f.syncs++
	if f.syncs == 2 {
		f.stop()
	}
	return nil
}

func powerStream(t *testing.T, epoch string) Stream {
	t.Helper()
	id := measured(t, 90, []byte("0000"))
	id.Epoch = epoch
	return id
}

// Each guest has an independent synthetic pair, with no network activity.
// The source trial interrupts intake after a real writer flush. The target
// trial interrupts Apply after its frame flush but before its receipt.
func armPowerTrial(t *testing.T, dir string, id Stream, side string, stop func()) {
	t.Helper()
	q, dst := stagedPair(t, dir, id, "0000")
	tip := produce(t, q, id.Boundary(), []byte{0, 0, 0, 0, 'X'})
	requireOK(t, q.CatchUp())
	r, err := q.Next()
	requireOK(t, err)
	if side == "target" {
		dst.file = &stopAfterData{journalFile: dst.file, stop: stop}
		_, err = dst.Apply(r)
		t.Fatalf("target returned before interruption: %v", err)
	}
	requireOK(t, q.Acknowledge(apply(t, dst, r)))
	f, err := os.OpenFile(filepath.Join(dir, "writer.bin"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	requireOK(t, err)
	defer f.Close()
	requireOK(t, writeAt(f, []byte("X000"), 0))
	requireOK(t, f.Sync())
	_, err = q.Capture(tip, 5, func() ([]byte, error) {
		// This durable external write has no committed input record yet.
		requireOK(t, writeAt(f, []byte("Y"), 1))
		requireOK(t, f.Sync())
		requireOK(t, f.Close())
		stop()
		return nil, ErrReconcile
	})
	t.Fatalf("source returned before interruption: %v", err)
}

func checkPowerTrial(t *testing.T, dir string, id Stream, side string) {
	t.Helper()
	// A successful retry by itself would not prove that the first flush
	// persisted the data. Check the bytes before opening either endpoint.
	change := []byte{0, 0, 0, 0, 'X'}
	want, record, err := id.Boundary().advance(change)
	requireOK(t, err)
	raw, err := os.ReadFile(filepath.Join(dir, "target.crq"))
	requireOK(t, err)
	if len(raw) < headerSize || !bytes.Equal(raw[headerSize:], append([]byte("0000"), record.frame()...)) {
		t.Fatal("expected exactly one flushed frame before recovery")
	}
	dst, err := OpenTarget(dir, id)
	requireOK(t, err)
	keep(t, dst)
	if side == "source" {
		writer, err := os.ReadFile(filepath.Join(dir, "writer.bin"))
		requireOK(t, err)
		fence, err := os.ReadFile(filepath.Join(dir, "capture.head"))
		requireOK(t, err)
		if string(writer) != "XY00" || !bytes.Equal(fence, make([]byte, 32)) {
			t.Fatal("missing independent writer change or invalidation")
		}
		for i := 0; i < 2; i++ {
			q, err := OpenBufferedSource(dir, id)
			if q != nil || !errors.Is(err, ErrReconcile) {
				t.Fatalf("unguarded producer resumed: %v", err)
			}
		}
		t.Log("writer XY00, old epoch refused twice, full reconciliation required")
	} else {
		q := resumeBuffered(t, dir, id)
		before := progress(t, dst.journal)
		if !before.Pending || before.Applied != 0 || progress(t, q.journal).Applied != 0 {
			t.Fatal("unpublished data was acknowledged")
		}
		_, _, err := dst.FixtureImage()
		requireError(t, err, ErrPhase)
		r, err := q.Next()
		requireOK(t, err)
		if r.Sequence != 1 || r.Digest != record.Digest || !bytes.Equal(r.Payload, change) {
			t.Fatal("source did not retain the exact change")
		}
		receipt := apply(t, dst, r)
		if apply(t, dst, r) != receipt {
			t.Fatal("inconsistent duplicate receipt")
		}
		requireOK(t, q.Acknowledge(receipt))
		requireOK(t, q.Close())
		p := progress(t, resumeBuffered(t, dir, id).journal)
		if p.StoredBytes != 0 || p.AppliedCursor != 91 || p.CapturedCursor != 91 || p.Pending {
			t.Fatal("receipt did not survive reopen")
		}
		t.Log("unpublished target refused, exact replay and duplicate settled at 91")
	}
	requireOK(t, dst.Close())
	dst, err = OpenTarget(dir, id)
	requireOK(t, err)
	keep(t, dst)
	image, got, err := dst.FixtureImage()
	requireOK(t, err)
	if got != want || string(image) != "X000" {
		t.Fatal("incorrect recovered image or chain")
	}
	requireOK(t, dst.Close())
	checkImage(t, dir, []byte("0000"), []byte("X000"), 1)
}

// A process exit checks both test boundaries without issuing any VM command.
func TestPowerLossProcessFixture(t *testing.T) {
	const key = "SIMM_TEST_POWER_CHILD"
	id := powerStream(t, testEpoch)
	if side := os.Getenv(key); side == "source" || side == "target" {
		armPowerTrial(t, "fixture", id, side, func() { os.Exit(42) })
		return
	}
	for _, side := range []string{"source", "target"} {
		t.Run(side, func(t *testing.T) {
			dir := t.TempDir()
			exe, err := os.Executable()
			requireOK(t, err)
			cmd := exec.Command(exe, "-test.run=^TestPowerLossProcessFixture$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), key+"="+side)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("boundary not reached: %v %s", err, output)
			}
			checkPowerTrial(t, filepath.Join(dir, "fixture"), id, side)
		})
	}
}

// On arm the external operator must observe the marker and the live process,
// power off only this guest and prove a different boot before running check.
// A timeout or a clean exit is never evidence of a power interruption.
func TestLabNTFSInterruptedWrite(t *testing.T) {
	side := os.Getenv("SIMM_LAB_POWER")
	if side == "" {
		t.Skip("requires an operator-controlled disposable guest")
	}
	phase, epoch := os.Getenv("SIMM_LAB_PHASE"), os.Getenv("SIMM_LAB_CASE")
	if _, err := NewCheckpoint(epoch); err != nil || (side != "source" && side != "target") || (phase != "arm" && phase != "check") {
		t.Fatal("expected a fresh case, source or target, and arm or check")
	}
	if labFreeSpace(t) < 8*labMiB {
		t.Fatal("insufficient disposable space")
	}
	dir := filepath.Join(os.TempDir(), "simm909-"+epoch+"-"+side)
	id := powerStream(t, epoch)
	ready := filepath.Join(dir, "cut.ready")
	if phase == "arm" {
		armPowerTrial(t, dir, id, side, func() {
			f, err := os.OpenFile(ready, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			requireOK(t, err)
			requireOK(t, writeAt(f, []byte(epoch), 0))
			requireOK(t, f.Sync())
			requireOK(t, f.Close())
			time.Sleep(2 * time.Minute)
			requireOK(t, os.Remove(ready))
			t.Fatal("power interruption not observed")
		})
		return
	}
	info, err := os.Lstat(dir)
	requireOK(t, err)
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("expected an existing power trial directory")
	}
	marker, err := os.ReadFile(ready)
	requireOK(t, err)
	if string(marker) != epoch {
		t.Fatal("power trial not armed")
	}
	checkPowerTrial(t, dir, id, side)
}
