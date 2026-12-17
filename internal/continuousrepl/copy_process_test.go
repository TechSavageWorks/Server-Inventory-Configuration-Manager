package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Ephemeral fixture inputs go to this test's child through a pipe only.
// The grant marker lives outside the roles and the application journals.
type roleExitInput struct {
	Local, Log, Cursor    string
	Votes, Current, Child [2]string
	Writer, Signer        ed25519.PrivateKey
	Keys                  [2]ed25519.PrivateKey
	Initial               CopyGrant
	Step, Side            int
}

func (in roleExitInput) open(t *testing.T) (CopyConfig, StoppedCopies) {
	t.Helper()
	first, _, _ := sampleFiles(t)
	local, err := OpenFileAuthority(in.Local, in.Writer.Public().(ed25519.PublicKey))
	requireOK(t, err)
	keep(t, local)
	guard, err := OpenGuardSupervisor(GuardConfig{in.Log, in.Cursor, in.Signer, in.Signer.Public().(ed25519.PublicKey), local})
	requireOK(t, err)
	keep(t, guard)
	cfg := CopyConfig{Guard: guard, Original: first, Dirs: in.Votes}
	for i, k := range in.Keys {
		cfg.Keys[i] = k.Public().(ed25519.PublicKey)
	}
	return cfg, roleExitCopies(t, first, in.Current, false)
}

func roleExitCopies(t *testing.T, set FileSet, dirs [2]string, create bool) StoppedCopies {
	t.Helper()
	var copies StoppedCopies
	for i, dir := range dirs {
		pair := filePairs(t, dir, set, create)
		copies[i] = StoppedFiles{set, pair.q, pair.d, matchFiles(set.views(set.images[1]))}
	}
	return copies
}

func exitAfterRoleSync(t *testing.T) {
	t.Helper()
	var in roleExitInput
	requireOK(t, json.NewDecoder(os.Stdin).Decode(&in))
	cfg, c := in.open(t)
	a, err := OpenCopyAuthority(cfg)
	requireOK(t, err)
	keep(t, a)
	if in.Step <= 6 {
		record := a.floor
		if in.Side < 2 {
			record = a.witnesses[in.Side]
		}
		record.store.file = &crashAfterSync{record.store.file, in.Step}
	}
	g := in.Initial
	// Steps 1 through 4 switch and return with an unchanged application.
	for i := 0; i < 2; i++ {
		next, e := a.Release(g, c, ed25519.Sign(in.Keys[g.Site], g.ReleaseBytes()))
		requireOK(t, e)
		requireOK(t, a.Accept(next, c, ed25519.Sign(in.Keys[next.Site], next.AcceptBytes())))
		g = next
	}
	// Step 5 revokes before the writer runs. Step 6 confirms the signed
	// child only after both complete copies have been published.
	x := supervisedFixture{guardFixture: &guardFixture{writer: in.Writer}, current: c[0], cfg: cfg.Guard.config, owner: cfg.Guard}
	w := x.change(t)
	ctx := context.Background()
	_, err = a.Capture(ctx, g, c, w.op, ed25519.Sign(in.Keys[g.Site], g.WriteBytes(w.op)), func(ctx context.Context, site uint8, base []FixtureFile, f func(FileChange) error) (FileStop, []byte, error) {
		if site != 0 {
			t.Fatal("wrong site")
		}
		requireOK(t, c[0].Validate(base))
		recordGrant(t, ".", w.op)
		if in.Step == 7 {
			os.Exit(42)
		} // just after the one writer saw its grant
		return w.observe(ctx, f)
	})
	requireOK(t, err)
	child := roleExitCopies(t, w.want, in.Child, true)
	requireOK(t, a.Stage(ctx, g, child, w.signature))
	requireOK(t, a.Publish(g, child))
	_, err = a.Confirm(g, child)
	t.Fatalf("missed exit %d/%d: %v", in.Step, in.Side, err)
}

// Run child processes outside the parallel tests. On Unix a child can
// briefly inherit unrelated file locks between fork and exec, blocking
// another test's immediate reopen of its own store.
func TestPlannedRoleProcessExit(t *testing.T) {
	const key = "SIMM_TEST_ROLE_EXIT"
	if os.Getenv(key) == "1" {
		exitAfterRoleSync(t)
		return
	}
	exe, err := os.Executable()
	requireOK(t, err)
	for step := 1; step <= 7; step++ {
		for side := 0; side < 3; side++ {
			if step == 7 && side != 2 {
				continue
			}
			t.Run(fmt.Sprintf("step-%d-record-%d", step, side), func(t *testing.T) {
				x := newCopyFixture(t)
				w := x.change(t)
				in := roleExitInput{Local: x.home, Log: x.remote, Cursor: x.cfg.CursorDir, Votes: x.config.Dirs, Writer: x.writer, Signer: x.signer,
					Keys: x.keys, Initial: x.grant, Step: step, Side: side}
				for i, site := range x.sites {
					path := site.Targets[0].file.(*os.File).Name()
					in.Current[i] = filepath.Dir(filepath.Dir(path))
					in.Child[i] = t.TempDir()
					seedPairs{site.Sources, site.Targets}.close(t)
				}
				raw, e := json.Marshal(in)
				requireOK(t, e)
				requireOK(t, x.control.Close())
				requireOK(t, x.owner.Close())
				requireOK(t, x.authority.Close())
				cmd := exec.Command(exe, "-test.run=^TestPlannedRoleProcessExit$")
				cmd.Dir = t.TempDir()
				cmd.Env = append(os.Environ(), key+"=1")
				cmd.Stdin = bytes.NewReader(raw)
				out, e := cmd.CombinedOutput()
				var exit *exec.ExitError
				if !errors.As(e, &exit) || exit.ExitCode() != 42 {
					t.Fatalf("child %v: %s", e, out)
				}
				marker, e := os.ReadFile(filepath.Join(cmd.Dir, "granted"))
				if step == 6 || step == 7 {
					requireOK(t, e)
					if !bytes.Equal(marker, w.op[:]) {
						t.Fatal("wrong grant")
					}
				} else {
					requireError(t, e, os.ErrNotExist)
				}
				in.check(t, w)
			})
		}
	}
}

func (in roleExitInput) check(t *testing.T, w supervisedChange) {
	t.Helper()
	cfg, c := in.open(t)
	at, e := cfg.Guard.Cursor()
	requireOK(t, e)
	index := uint64(2)
	if in.Step == 6 {
		index = 5
	}
	if in.Step == 7 {
		index = 3
	}
	if at.Segment != 0 || at.Point.Index != index {
		t.Fatal("wrong independent cursor", at)
	}
	a, e := OpenCopyAuthority(cfg)
	if in.Side < 2 {
		// Even two identical fresh votes cannot overrule the supervisor.
		requireError(t, e, ErrWriterPin)
		return
	}
	requireOK(t, e)
	keep(t, a)
	g := in.Initial
	peer, e := g.Switched()
	requireOK(t, e)
	home, e := peer.Switched()
	requireOK(t, e)
	if in.Step <= 4 {
		proposal := peer
		if in.Step >= 3 {
			proposal = home
		}
		sig := ed25519.Sign(in.Keys[proposal.Site], proposal.AcceptBytes())
		if in.Step%2 == 1 {
			// Interrupted after the final release flush. Neither site
			// can run until the independently retained proposal is accepted.
			for _, old := range []CopyGrant{g, peer, home} {
				requireError(t, a.Check(old, c), ErrWriterPin)
			}
			requireOK(t, a.Accept(proposal, c, sig))
		}
		requireError(t, a.Accept(proposal, c, sig), ErrWriterPin)
		requireOK(t, a.Check(proposal, c))
		requireError(t, a.Check(g, c), ErrWriterPin)
		if proposal == home {
			requireError(t, a.Check(peer, c), ErrWriterPin)
		}
		return
	}
	permit := ed25519.Sign(in.Keys[0], home.WriteBytes(w.op))
	_, e = a.Capture(context.Background(), home, c, w.op, permit, func(context.Context, uint8, []FixtureFile, func(FileChange) error) (FileStop, []byte, error) {
		t.Fatal("repeated a writer interval")
		return FileStop{}, nil, nil
	})
	requireError(t, e, ErrWriterPin)
	requireError(t, a.Check(home, c), ErrWriterPin)
	if in.Step == 6 {
		child := roleExitCopies(t, w.want, in.Child, false)
		next, e := home.Updated(w.want)
		requireOK(t, e)
		requireOK(t, a.Check(next, child))
		_, e = a.Confirm(home, child)
		requireError(t, e, ErrWriterPin)
	}
}
