package continuousrepl

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Exit immediately after each real file sync, before the initiating call
// returns. Each child resumes the preceding interrupted stage. The parent
// holds the private signing key and independent writer evidence. A process
// exit exercises restart ordering, not power-loss durability.
func TestFileAuthorityExit(t *testing.T) {
	const variable = "SIMM_TEST_FILE_STAGE"
	first, changes, stop := sampleFiles(t)
	ctx := context.Background()
	op := [16]byte{2}
	next, err := first.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	validate := matchFiles(stop.Files)
	if step := os.Getenv(variable); step != "" {
		pub, err := os.ReadFile("public")
		requireOK(t, err)
		sig, err := os.ReadFile("signature")
		requireOK(t, err)
		a, err := OpenFileAuthority("authority", pub)
		requireOK(t, err)
		interrupt := func(j *journal, syncs int) {
			j.file = &crashAfterSync{j.file, syncs}
		}
		switch step {
		case "reserve":
			interrupt(a.witness.store, 1)
			err = a.Reserve(first, op)
		case "prepare":
			interrupt(a.witness.store, 1)
			err = a.Prepare(next, sig)
		case "publish":
			p := filePairs(t, "candidate", next, false)
			interrupt(a.witness.store, 1)
			err = a.Publish(next, p.q, p.d, validate)
		default:
			p := filePairs(t, "candidate", next, false)
			idx := int(step[0] - '0')
			switch step[1:] {
			case "-bytes", "-target-pause":
				interrupt(p.d[idx].journal, 1)
			case "-receipt":
				interrupt(p.d[idx].journal, 2)
			case "-confirmation", "-source-pause":
				interrupt(p.q[idx].journal, 1)
			}
			err = a.Stage(ctx, next, p.q, p.d)
		}
		t.Fatalf("did not interrupt %s: %v", step, err)
	}

	pub, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	root := t.TempDir()
	dir := filepath.Join(root, "authority")
	candidate := filepath.Join(root, "candidate")
	requireOK(t, os.Mkdir(dir, 0700))
	requireOK(t, os.Mkdir(candidate, 0700))
	sig := ed25519.Sign(key, next.SigningBytes())
	requireOK(t, os.WriteFile(filepath.Join(root, "public"), pub, 0600))
	requireOK(t, os.WriteFile(filepath.Join(root, "signature"), sig, 0600))
	a, old := startFileAuthority(t, dir, first, key)
	requireOK(t, a.Close())
	exe, err := os.Executable()
	requireOK(t, err)
	never := func([]FixtureFile) error { t.Fatal("published before switch"); return nil }
	for _, step := range []string{"reserve", "prepare",
		"0-bytes", "0-receipt", "0-confirmation", "0-source-pause", "0-target-pause",
		"1-bytes", "1-receipt", "1-confirmation", "1-source-pause", "1-target-pause", "publish"} {
		t.Logf("interrupt after %s", step)
		func() {
			cmd := exec.Command(exe, "-test.run=^TestFileAuthorityExit$")
			cmd.Dir = root
			cmd.Env = append(os.Environ(), variable+"="+step)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child %v: %s", err, out)
			}
			a, err := OpenFileAuthority(dir, pub)
			requireOK(t, err)
			defer func() { requireOK(t, a.Close()) }()
			requireError(t, a.Inspect(first, old.q, old.d, never), ErrWriterPin)
			requireError(t, a.Reserve(first, op), ErrWriterPin)
			if step == "reserve" {
				requireError(t, a.Publish(next, nil, nil, never), ErrWriterPin)
				return
			}
			s, err := RestoreFiles(pub, next.Anchor(), stop.Files, sig)
			requireOK(t, err)
			p := filePairs(t, candidate, s, step == "prepare")
			defer p.close(t)
			if step == "publish" {
				requireOK(t, a.Inspect(s, p.q, p.d, validate))
				requireError(t, a.Publish(s, p.q, p.d, never), ErrWriterPin)
				return
			}
			requireError(t, a.Inspect(s, p.q, p.d, never), ErrWriterPin)
			requireOK(t, a.Prepare(s, sig))
			if step == "1-target-pause" {
				requireOK(t, a.Stage(ctx, s, p.q, p.d))
			} else if err := a.Publish(s, p.q, p.d, never); err == nil {
				t.Fatal("published incomplete seeds")
			}
		}()
	}
}

func TestFileAuthorityShortSeed(t *testing.T) {
	ctx := context.Background()
	pub, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	dir, candidate := t.TempDir(), t.TempDir()
	first, changes, stop := sampleFiles(t)
	a, old := startFileAuthority(t, dir, first, key)
	op := [16]byte{2}
	requireOK(t, a.Reserve(first, op))
	next, err := first.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	requireOK(t, a.Prepare(next, ed25519.Sign(key, next.SigningBytes())))
	p := filePairs(t, candidate, next, true)
	p.d[1].file = &faultFile{journalFile: p.d[1].file, failWrite: 1, partial: 4, err: io.ErrClosedPipe}
	requireError(t, a.Stage(ctx, next, p.q, p.d), io.ErrClosedPipe)
	requireError(t, a.Stage(ctx, next, p.q, p.d), io.ErrClosedPipe)
	requireError(t, a.Inspect(first, old.q, old.d, matchFiles(nil)), ErrWriterPin)
	requireOK(t, a.Close())
	p.close(t)
	a, err = OpenFileAuthority(dir, pub)
	requireOK(t, err)
	keep(t, a)
	p = filePairs(t, candidate, next, false)
	requireOK(t, next.group.members[0].Tip.Stream.check(p.q[0].state.ID))
	if !p.q[0].state.Paused || !p.d[0].state.Paused || p.d[1].state.Phase != Seeding {
		t.Fatal("wrong restart boundary")
	}
	requireOK(t, a.Stage(ctx, next, p.q, p.d))
	requireOK(t, a.Publish(next, p.q, p.d, matchFiles(stop.Files)))
	requireOK(t, a.Inspect(next, p.q, p.d, matchFiles(stop.Files)))
	// Damage to the new contents must not select the retained pair.
	requireOK(t, writeAt(p.d[1].file, []byte{'!'}, headerSize))
	requireError(t, a.Inspect(next, p.q, p.d, matchFiles(stop.Files)), ErrReconcile)
	requireError(t, a.Inspect(first, old.q, old.d, matchFiles(nil)), ErrWriterPin)
}
