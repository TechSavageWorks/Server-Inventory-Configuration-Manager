//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	cr "serverinventory/internal/continuousrepl"
)

const jointStop = "SIMM_JOINT_PUBLISH_STOP"

var jointNames = [...]string{"seed-X.db", "seed-Y.db", "final-X.db", "final-Y.db", "joint.proof"}

type jointOutput struct {
	root  string
	proof JointProof
	files [len(jointNames)][]byte
}

// A partial, modified or extended directory can never stand in for the
// complete set, even if the marker itself survived intact.
func (o *jointOutput) verify(dir string, n int) error {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return cr.ErrReconcile
	}
	entries, err := os.ReadDir(dir)
	if err != nil || n < 1 || n > len(o.files) || len(entries) != n {
		return cr.ErrReconcile
	}
	for i, expected := range o.files[:n] {
		path := filepath.Join(dir, jointNames[i])
		info, err = os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(expected)) {
			return cr.ErrReconcile
		}
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(expected, data) {
			return cr.ErrReconcile
		}
	}
	return nil
}

func (o *jointOutput) current() error {
	if err := o.proof.CheckReceipts(o.root); err != nil {
		return err
	}
	epoch := o.proof.Members[0].Tip.Stream.Epoch
	dir := transferRoot(epoch, "joint-seed")
	if err := o.proof.CheckStage(dir); err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "joint.proof"))
	if err != nil || !bytes.Equal(raw, o.files[len(o.files)-1]) {
		return cr.ErrReconcile
	}
	return nil
}

// Use one same-parent rename without replacement or a copy fallback.
// A stopped process can leave a private sibling. Never adopt a sibling,
// replace another publisher's directory or infer a receipt from a name.
func (o *jointOutput) publish(t *testing.T, root string, after func(int)) error {
	t.Helper()
	assertGuest(t, "SIMM909-DST")
	if err := o.current(); err != nil {
		return err
	}
	final := filepath.Join(root, "verified")
	if _, err := os.Lstat(final); err == nil {
		if err = o.verify(final, len(o.files)); err != nil {
			return err
		}
		return o.current()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir, err := os.MkdirTemp(root, ".joint-")
	if err != nil {
		return err
	}
	for i, b := range o.files {
		saveNew(t, filepath.Join(dir, jointNames[i]), b)
		if after != nil {
			after(i + 1)
		}
	}
	if err = o.verify(dir, len(o.files)); err != nil {
		return err
	}
	if err = o.current(); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(final)
	if err != nil {
		return err
	}
	if err = windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return err
	}
	if after != nil {
		after(len(o.files) + 1)
	}
	if err = o.verify(final, len(o.files)); err != nil {
		return err
	}
	return o.current()
}

// Only this child exits abruptly. It replays both closed journals into
// memory and may write to a fresh test directory in the receiver guest.
func TestVolumePairLedgerPublish(t *testing.T) {
	epoch := trial(t, "SIMM909-DST")
	if filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" {
		t.Fatal("expected private receiver temp")
	}
	out := reconstructJoint(t, epoch)
	if flag := os.Getenv(jointStop); flag != "" {
		stop, err := strconv.Atoi(flag)
		fail(t, err)
		dir, err := os.Getwd()
		fail(t, err)
		files, err := os.ReadDir(dir)
		fail(t, err)
		if stop < 1 || stop > len(jointNames)+1 || filepath.Dir(filepath.Dir(dir)) != filepath.Clean(os.TempDir()) ||
			!strings.HasPrefix(filepath.Base(filepath.Dir(dir)), t.Name()) || len(files) != 0 {
			t.Fatal("unexpected child scope")
		}
		fail(t, out.publish(t, dir, func(n int) {
			if n == stop {
				os.Exit(80 + n)
			}
		}))
		t.Fatal("missed publication stop")
	}
	exe, err := os.Executable()
	fail(t, err)
	for n := 1; n <= len(jointNames)+1; n++ {
		parent := t.TempDir()
		final := filepath.Join(parent, "verified")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestVolumePairLedgerPublish$", "-test.count=1")
		cmd.Env = append(os.Environ(), jointStop+"="+strconv.Itoa(n))
		cmd.Dir = parent
		log, err := cmd.CombinedOutput()
		cancel()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 80+n {
			t.Fatalf("wrong exit %d: %v %s", n, err, log)
		}
		siblings, err := filepath.Glob(filepath.Join(parent, ".joint-*"))
		fail(t, err)
		if n <= len(jointNames) {
			if _, err = os.Lstat(final); !errors.Is(err, os.ErrNotExist) || len(siblings) != 1 {
				t.Fatal("published a partial set")
			}
			fail(t, out.verify(siblings[0], n))
		} else {
			if len(siblings) != 0 {
				t.Fatal("rename left a pending set")
			}
			fail(t, out.verify(final, len(jointNames)))
		}
		fail(t, out.publish(t, parent, nil))
		fail(t, out.verify(final, len(jointNames)))
		if n <= len(jointNames) {
			fail(t, out.verify(siblings[0], n))
		}
		// Reopening a matching publication is safe. Verify the same
		// directory was left in place even after an exit past the rename.
		before, err := os.Lstat(final)
		fail(t, err)
		fail(t, out.publish(t, parent, nil))
		after, err := os.Lstat(final)
		fail(t, err)
		if !os.SameFile(before, after) {
			t.Fatal("retry replaced the directory")
		}
	}
	for change := 0; change <= len(jointNames); change++ {
		parent := t.TempDir()
		final := filepath.Join(parent, "verified")
		fail(t, os.Mkdir(final, 0700))
		bad := out
		for i, b := range bad.files {
			if i == change {
				b = bytes.Clone(b)
				b[len(b)-1] ^= 1
				bad.files[i] = b
			}
			saveNew(t, filepath.Join(final, jointNames[i]), b)
		}
		if change == len(jointNames) {
			saveNew(t, filepath.Join(final, "final-Y.db-journal"), []byte{1})
		}
		if err := out.publish(t, parent, nil); !errors.Is(err, cr.ErrReconcile) {
			t.Fatal("conflicting publication accepted")
		}
		if change < len(jointNames) {
			fail(t, bad.verify(final, len(jointNames)))
		}
	}
	// Simulate a competing result appearing after the initial absence
	// check. It must remain untouched, even if it appears before rename.
	parent := t.TempDir()
	final := filepath.Join(parent, "verified")
	err = out.publish(t, parent, func(n int) {
		if n == len(jointNames) {
			fail(t, os.Mkdir(final, 0700))
			saveNew(t, filepath.Join(final, "other"), []byte("existing"))
		}
	})
	if err == nil || !bytes.Equal(inputFiles(t, final)("other", 8), []byte("existing")) {
		t.Fatal("overwrote a concurrent result")
	}
	fail(t, out.current())
	t.Log("five incomplete exits, one post-rename exit, six conflicts and a concurrent publisher checked")
}
