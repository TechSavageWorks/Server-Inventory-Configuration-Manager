package continuousrepl

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The supervisor retains the minimum in the parent. Each independent
// process exits after the selected file sync, before returning a reply.
// The keys and files are generated for this fixture alone.
func TestGuardedFilesProcessExit(t *testing.T) {
	const env = "SIMM_TEST_GUARD_EXIT"
	type input struct {
		Local, Log string
		Minimum    GuardPoint
		Writer     ed25519.PublicKey
		Signer     ed25519.PrivateKey
		Signature  []byte
	}
	ctx := context.Background()
	first, changes, stop := sampleFiles(t)
	op := [16]byte{2}
	next, err := first.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	validate := matchFiles(stop.Files)
	if stage := os.Getenv(env); stage != "" {
		var in input
		raw, err := os.ReadFile("guard-input")
		requireOK(t, err)
		requireOK(t, json.Unmarshal(raw, &in))
		local, err := OpenFileAuthority(in.Local, in.Writer)
		requireOK(t, err)
		log, err := OpenGuardLog(in.Log, in.Signer, in.Minimum)
		requireOK(t, err)
		g, err := GuardFiles(local, log, in.Signer.Public().(ed25519.PublicKey))
		requireOK(t, err)
		interrupt := func(j *journal) { j.file = &crashAfterSync{j.file, 1} }
		switch stage {
		case "reserve-log", "reserve-local":
			if stage == "reserve-log" {
				interrupt(log.store)
			} else {
				interrupt(local.witness.store)
			}
			err = g.Reserve(first, op)
		case "prepare-log", "prepare-local":
			if stage == "prepare-log" {
				interrupt(log.store)
			} else {
				interrupt(local.witness.store)
			}
			err = g.Prepare(next, in.Signature)
		case "publish-local", "publish-log":
			p := filePairs(t, ".", next, false)
			if stage == "publish-log" {
				interrupt(log.store)
			} else {
				interrupt(local.witness.store)
			}
			err = g.Publish(next, p.q, p.d, validate)
		}
		t.Fatalf("missed exit %q: %v", stage, err)
	}
	exe, err := os.Executable()
	requireOK(t, err)
	for _, step := range []string{"reserve-log", "reserve-local", "prepare-log", "prepare-local", "publish-local", "publish-log"} {
		t.Run(step, func(t *testing.T) {
			x := makeGuard(t)
			x.publishFirst(t)
			dir := t.TempDir()
			sig := ed25519.Sign(x.writer, next.SigningBytes())
			floor := x.point(t, 2)
			reserving := step == "reserve-log" || step == "reserve-local"
			publishing := step == "publish-log" || step == "publish-local"
			if !reserving {
				requireOK(t, x.guard.Reserve(x.first, op))
				floor = x.point(t, 3)
			}
			if publishing {
				requireOK(t, x.guard.Prepare(next, sig))
				p := filePairs(t, dir, next, true)
				requireOK(t, x.guard.Stage(ctx, next, p.q, p.d))
				p.close(t)
				floor = x.point(t, 4)
			}
			requireOK(t, x.authority.Close())
			requireOK(t, x.log.Close())
			raw, err := json.Marshal(input{x.home, x.remote, floor, x.writer.Public().(ed25519.PublicKey), x.signer, sig})
			requireOK(t, err)
			requireOK(t, os.WriteFile(filepath.Join(dir, "guard-input"), raw, 0600))
			cmd := exec.Command(exe, "-test.run=^TestGuardedFilesProcessExit$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), env+"="+step)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("%v: %s", err, out)
			}
			x.reopen(t, floor)
			never := func([]FixtureFile) error { t.Fatal("released an unconfirmed copy"); return nil }
			requireError(t, x.guard.Inspect(first, x.original.q, x.original.d, never), ErrWriterPin)
			requireError(t, x.guard.Reserve(first, op), ErrWriterPin)
			if reserving {
				// The writer never received permission. No retry can grant it.
				x.point(t, 3)
				return
			}
			p := filePairs(t, dir, next, !publishing)
			if step != "publish-log" {
				requireError(t, x.guard.Inspect(next, p.q, p.d, never), ErrWriterPin)
				if !publishing {
					requireOK(t, x.guard.Prepare(next, sig))
					requireOK(t, x.guard.Stage(ctx, next, p.q, p.d))
				}
				requireOK(t, x.guard.Publish(next, p.q, p.d, validate))
			}
			requireOK(t, x.guard.Inspect(next, p.q, p.d, validate))
			x.point(t, 5)
		})
	}
}
