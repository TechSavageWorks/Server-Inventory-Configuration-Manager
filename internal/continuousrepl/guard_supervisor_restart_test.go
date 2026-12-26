package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Cursor writes in the second interval acknowledge the switch intent,
// successor, observation, preparation and publication, in that order.
func TestGuardSupervisorCursorFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, fault := range []string{"write", "sync", "torn"} {
		for step := 1; step <= 5; step++ {
			if fault == "torn" && step != 2 {
				continue
			}
			t.Run(fmt.Sprintf("%s-%d", fault, step), func(t *testing.T) {
				x := supervised(t, 5)
				x.replace(t)
				w := x.change(t)
				f := &faultFile{journalFile: x.owner.cursor.file, err: io.ErrClosedPipe}
				if fault == "sync" {
					f.failSync = step
				} else {
					f.failWrite = step
				}
				if fault == "torn" {
					f.partial = 48
				}
				x.owner.cursor.file = f
				_, err := x.owner.Capture(ctx, x.current, w.op, w.observe)
				var next StoppedFiles
				if step == 5 {
					requireOK(t, err)
					next = x.stage(t, w, t.TempDir())
					err = x.owner.Publish(next)
				}
				requireError(t, err, io.ErrClosedPipe)
				_, err = x.owner.Cursor()
				requireError(t, err, io.ErrClosedPipe)
				requireOK(t, x.owner.Close())
				if fault == "torn" || fault == "write" && step >= 3 {
					// Preserve a torn cursor or an unacknowledged signed
					// suffix. Opening must not adopt a plausible newer tip.
					path := filepath.Join(x.cfg.CursorDir, "guard.cursor")
					before, e := os.ReadFile(path)
					requireOK(t, e)
					_, e = OpenGuardSupervisor(x.cfg)
					requireError(t, e, ErrWriterPin)
					after, e := os.ReadFile(path)
					requireOK(t, e)
					if !bytes.Equal(before, after) {
						t.Fatal("changed uncertain evidence")
					}
					return
				}
				x.reopenOwner(t)
				if fault == "sync" && step == 1 || fault == "write" && step == 2 {
					_, err = x.owner.Cursor()
					requireError(t, err, ErrReconcile)
					bad := w.op
					bad[0]++
					_, err = x.owner.Capture(ctx, x.current, bad, w.observe)
					requireError(t, err, ErrWriterPin)
					unverified := x.current
					unverified.Validate = func([]FixtureFile) error { return io.ErrClosedPipe }
					_, err = x.owner.Capture(ctx, unverified, w.op, w.observe)
					requireError(t, err, io.ErrClosedPipe)
				}
				switch step {
				case 1, 2:
					x.replace(t)
				case 3:
					_, err = x.owner.Capture(ctx, x.current, w.op, w.observe)
					requireError(t, err, ErrWriterPin)
					requireError(t, x.owner.RecoverPrepared(w.want, w.signature), ErrWriterPin)
					if x.grants != 1 {
						t.Fatal("grant at uncertain observation")
					}
					return
				case 4:
					_, err = x.owner.Capture(ctx, x.current, w.op, w.observe)
					requireError(t, err, ErrWriterPin)
					requireError(t, x.owner.RecoverPrepared(w.want, w.signature[:63]), ErrWriterPin)
					requireOK(t, x.owner.RecoverPrepared(w.want, w.signature))
					next = x.stage(t, w, t.TempDir())
					requireOK(t, x.owner.Publish(next))
					fallthrough
				case 5:
					requireOK(t, x.owner.Inspect(next))
					requireError(t, x.owner.Inspect(x.current), ErrWriterPin)
				}
				if x.grants != 2 {
					t.Fatal("duplicate or lost grant", x.grants)
				}
				x.audit(t, x.position(t, 1, 5))
			})
		}
	}
}

// Pass only ephemeral fixture inputs to this test's own child process.
type supervisorExitInput struct {
	Local, Remote, Checkpoint, Current, Next string
	Writer, Signer                           ed25519.PrivateKey
	Anchor                                   FileAnchor
	Files                                    []FixtureFile
	Signature                                []byte
	Step                                     int
}

func supervisorExit(t *testing.T) {
	t.Helper()
	var in supervisorExitInput
	requireOK(t, json.NewDecoder(os.Stdin).Decode(&in))
	key := in.Writer.Public().(ed25519.PublicKey)
	index, err := RestoreFiles(key, in.Anchor, in.Files, in.Signature)
	requireOK(t, err)
	local, err := OpenFileAuthority(in.Local, key)
	requireOK(t, err)
	keep(t, local)
	p := filePairs(t, in.Current, index, false)
	cfg := GuardConfig{in.Remote, in.Checkpoint, in.Signer, in.Signer.Public().(ed25519.PublicKey), local}
	owner, err := OpenGuardSupervisor(cfg)
	requireOK(t, err)
	keep(t, owner)
	owner.limit = 5
	owner.cursor.file = &crashAfterSync{owner.cursor.file, in.Step}
	current := StoppedFiles{index, p.q, p.d, matchFiles(in.Files)}
	x := supervisedFixture{guardFixture: &guardFixture{writer: in.Writer}, owner: owner, current: current, cfg: cfg}
	w := x.change(t)
	ctx := context.Background()
	_, err = owner.Capture(ctx, current, w.op, func(c context.Context, f func(FileChange) error) (FileStop, []byte, error) {
		recordGrant(t, ".", w.op)
		return w.observe(c, f)
	})
	requireOK(t, err)
	next := x.stage(t, w, in.Next)
	t.Fatalf("missed exit %d: %v", in.Step, owner.Publish(next))
}

func recordGrant(t *testing.T, dir string, op [16]byte) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, "granted"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	requireOK(t, err)
	_, err = f.Write(op[:])
	requireOK(t, err)
	requireOK(t, f.Sync())
	requireOK(t, f.Close())
}

func TestGuardSupervisorProcessExit(t *testing.T) {
	const variable = "SIMM_TEST_SUPERVISOR_EXIT"
	if os.Getenv(variable) == "1" {
		supervisorExit(t)
		return
	}
	exe, err := os.Executable()
	requireOK(t, err)
	for step := 1; step <= 5; step++ {
		t.Run(fmt.Sprint(step), func(t *testing.T) {
			ctx := context.Background()
			x := supervised(t, 5)
			x.replace(t)
			work := t.TempDir()
			nextDir := t.TempDir()
			current := x.current.Set
			input := supervisorExitInput{x.home, x.remote, x.cfg.CursorDir, x.homePair, nextDir, x.writer, x.signer,
				current.Anchor(), current.views(current.images[1]), ed25519.Sign(x.writer, current.SigningBytes()), step}
			raw, err := json.Marshal(input)
			requireOK(t, err)
			requireOK(t, x.owner.Close())
			requireOK(t, x.authority.Close())
			seedPairs{x.current.Sources, x.current.Targets}.close(t)
			cmd := exec.Command(exe, "-test.run=^TestGuardSupervisorProcessExit$")
			cmd.Dir = work
			cmd.Env = append(os.Environ(), variable+"=1")
			cmd.Stdin = bytes.NewReader(raw)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child %v: %s", err, out)
			}
			x.cfg.Local, err = OpenFileAuthority(x.home, x.writer.Public().(ed25519.PublicKey))
			requireOK(t, err)
			keep(t, x.cfg.Local)
			p := filePairs(t, x.homePair, current, false)
			x.current.Sources, x.current.Targets = p.q, p.d
			x.reopenOwner(t)
			w := x.change(t)
			grant := func(c context.Context, f func(FileChange) error) (FileStop, []byte, error) {
				recordGrant(t, work, w.op)
				return w.observe(c, f)
			}
			_, err = x.owner.Capture(ctx, x.current, w.op, grant)
			if step <= 2 {
				requireOK(t, err)
			} else {
				requireError(t, err, ErrWriterPin)
				if step == 3 {
					// The signed observation and cursor both reached
					// disk but no writer saw a grant. Never try again.
					_, err = os.Stat(filepath.Join(work, "granted"))
					requireError(t, err, os.ErrNotExist)
					x.position(t, 1, 3)
					return
				}
			}
			granted, err := os.ReadFile(filepath.Join(work, "granted"))
			requireOK(t, err)
			if !bytes.Equal(granted, w.op[:]) {
				t.Fatal("unexpected grant")
			}
			if step == 4 {
				requireOK(t, x.owner.RecoverPrepared(w.want, w.signature))
			}
			p = filePairs(t, nextDir, w.want, step != 5)
			next := StoppedFiles{w.want, p.q, p.d, matchFiles(w.stop.Files)}
			if step != 5 {
				requireOK(t, x.owner.Stage(ctx, w.want, p.q, p.d))
				requireOK(t, x.owner.Publish(next))
			}
			requireOK(t, x.owner.Inspect(next))
			requireError(t, x.owner.Inspect(x.current), ErrWriterPin)
			x.audit(t, x.position(t, 1, 5))
		})
	}
}
