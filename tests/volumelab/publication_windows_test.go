//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

const publishStop = "SIMM_REBUILD_PUBLISH_STOP"

// The child works from the independent pin and a private
// working directory with a single copy of the closed transport journal.
func interruptedPublication(t *testing.T, p *RebuildTransfer, stop int) {
	t.Helper()
	dir, err := os.Getwd()
	fail(t, err)
	entries, err := os.ReadDir(dir)
	fail(t, err)
	if stop < 1 || stop > len(rebuildFiles)+1 || filepath.Dir(filepath.Dir(dir)) != filepath.Clean(os.TempDir()) ||
		!strings.HasPrefix(filepath.Base(filepath.Dir(dir)), t.Name()) || len(entries) != 1 ||
		entries[0].Name() != "target.crq" || !entries[0].Type().IsRegular() {
		t.Fatal("unexpected publication copy")
	}
	q, err := cr.OpenTarget(dir, p.stream)
	fail(t, err)
	_, err = p.extract(q, filepath.Join(dir, "ready"), func(n int) {
		if stop == n {
			os.Exit(80 + n)
		}
	})
	fail(t, err)
	if stop == len(rebuildFiles)+1 {
		os.Exit(80 + stop)
	}
	t.Fatal("missed the requested interruption")
}

func checkPublishedSubset(t *testing.T, p *RebuildTransfer, dir string, n int) {
	t.Helper()
	files, err := os.ReadDir(dir)
	fail(t, err)
	if len(files) != n {
		t.Fatal("unexpected files in staged set")
	}
	read := inputFiles(t, dir)
	for i := len(rebuildFiles) - n; i < len(rebuildFiles); i++ {
		b := read(rebuildFiles[i], int64(p.lengths[i]))
		if len(b) != p.lengths[i] || sha256.Sum256(b) != p.hashes[i] {
			t.Fatal("staged bytes changed")
		}
	}
}

func TestRebuildTransferPublish(t *testing.T) {
	assertGuest(t, "SIMM909-DST")
	p, _, history := guestTransfer(t)
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" {
		t.Fatal("unexpected publication scratch root")
	}
	if pos := os.Getenv(publishStop); pos != "" {
		stop, err := strconv.Atoi(pos)
		fail(t, err)
		interruptedPublication(t, p, stop)
		return
	}

	const bound = 4096 + RebuildQueueBytes + rebuildLimit
	original := inputFiles(t, history)("target.crq", bound)
	makeCopy := func() string {
		dir := t.TempDir()
		saveNew(t, filepath.Join(dir, "target.crq"), original)
		return dir
	}
	exe, err := os.Executable()
	fail(t, err)
	var expected cr.Position
	for stop := 1; stop <= len(rebuildFiles)+1; stop++ {
		dir := makeCopy()
		final := filepath.Join(dir, "ready")
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestRebuildTransferPublish$", "-test.count=1")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), publishStop+"="+strconv.Itoa(stop))
		log, err := cmd.CombinedOutput()
		cancel()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 80+stop {
			t.Fatalf("interruption %d failed: %v %s", stop, err, log)
		}
		pending, err := filepath.Glob(filepath.Join(dir, ".rebuild-*"))
		fail(t, err)
		if stop <= len(rebuildFiles) {
			if _, err = os.Lstat(final); !errors.Is(err, os.ErrNotExist) || len(pending) != 1 {
				t.Fatal("interrupted publication exposed a set")
			}
			checkPublishedSubset(t, p, pending[0], stop)
		} else if len(pending) != 0 {
			t.Fatal("publication left an extra staged set")
		}

		q, err := cr.OpenTarget(dir, p.stream)
		fail(t, err)
		defer q.Close()
		want, tip, err := p.checkTarget(q)
		fail(t, err)
		if stop == 1 {
			expected = tip
		}
		if tip != expected {
			t.Fatal("different chain after process exit")
		}
		if stop <= len(rebuildFiles) {
			got, err := p.extract(q, final, nil)
			fail(t, err)
			if got != tip {
				t.Fatal("retry changed the chain")
			}
			checkPublishedSubset(t, p, pending[0], stop)
		}
		if _, err = p.extract(q, final, nil); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("published set could be replaced")
		}
		checkPublishedSubset(t, p, final, len(rebuildFiles))
		image, err := p.read(final)
		fail(t, err)
		if !bytes.Equal(image, want) {
			t.Fatal("recovered inputs differ from journal")
		}
		if _, err = q.SeedReceipt(); !errors.Is(err, cr.ErrPaused) {
			t.Fatal("publication exposed a transport receipt")
		}
		fail(t, q.Close())
		if !bytes.Equal(original, inputFiles(t, dir)("target.crq", bound)) {
			t.Fatal("publication changed the journal copy")
		}
	}

	for _, fault := range []string{"changed", "extra", "occupied"} {
		dir := makeCopy()
		q, err := cr.OpenTarget(dir, p.stream)
		fail(t, err)
		defer q.Close()
		final := filepath.Join(dir, "ready")
		sentinel := []byte("preserve")
		injected := false
		_, err = p.extract(q, final, func(n int) {
			if n != len(rebuildFiles) {
				return
			}
			pending, err := filepath.Glob(filepath.Join(dir, ".rebuild-*"))
			fail(t, err)
			if len(pending) != 1 {
				t.Fatal("missing unique staging area")
			}
			switch fault {
			case "changed":
				path := filepath.Join(pending[0], rebuildFiles[0])
				b := inputFiles(t, pending[0])(rebuildFiles[0], 4096)
				b[0] ^= 1
				fail(t, os.WriteFile(path, b, 0600))
			case "extra":
				saveNew(t, filepath.Join(pending[0], "unexpected"), sentinel)
			case "occupied":
				saveNew(t, final, sentinel)
			}
			injected = true
		})
		if !injected || err == nil {
			t.Fatal("published despite a staging conflict")
		}
		if fault == "occupied" {
			if !bytes.Equal(inputFiles(t, dir)("ready", 8), sentinel) {
				t.Fatal("competing file changed")
			}
		} else if _, statErr := os.Lstat(final); !errors.Is(err, cr.ErrReconcile) || !errors.Is(statErr, os.ErrNotExist) {
			t.Fatal("unexpected files published")
		}
		fail(t, q.Close())
	}
	if !bytes.Equal(original, inputFiles(t, history)("target.crq", bound)) {
		t.Fatal("retained journal changed")
	}
	t.Logf("four interrupted staging sets and one completed publication recovered, three conflicts refused, unchanged paused journal at %d, chain=%x", expected.Cursor, expected.Digest)
}
