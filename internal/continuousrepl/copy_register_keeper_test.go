package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

// A test-only owner in a separate temporary directory. Trust this
// directory against rollback. Its own signed history starts with one
// independently pinned enrollment marker. Each subsequent entry commits
// one replacement of the registered role point. No latest point survives
// in memory between calls. This models cooperative exclusion only.
type testKeeper struct {
	Dir   string
	Key   ed25519.PrivateKey
	First GuardPoint
}

func makeKeeper(t *testing.T, r *RoleRegister) testKeeper {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	dir := t.TempDir()
	root := sha256.Sum256(append([]byte("registered-copy-test/v1"), r.Pinned...))
	log, err := accessGuard(dir, key, GuardPoint{}, root)
	requireOK(t, err)
	pin, err := log.Point()
	requireOK(t, err)
	requireOK(t, log.Close())
	return testKeeper{dir, key, pin}
}

func keeperPoint(g *GuardLog) GuardPoint {
	if g.point.Index == 1 {
		return GuardPoint{}
	}
	return GuardPoint{g.point.Index - 1, g.state}
}

func (k testKeeper) current() (GuardPoint, error) {
	g, err := OpenGuardLog(k.Dir, k.Key, k.First)
	if err != nil {
		return GuardPoint{}, err
	}
	return keeperPoint(g), g.Close()
}

// The same exclusive open spans the compare and replacement. Do not
// report success until the exact new point has synced and read back.
func (k testKeeper) replace(old, next GuardPoint, stop string) (err error) {
	g, err := OpenGuardLog(k.Dir, k.Key, k.First)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, g.Close()) }()
	if keeperPoint(g) != old || next.Index != old.Index+1 || next.Digest == [32]byte{} || next.Digest == old.Digest {
		return ErrWriterPin
	}
	switch stop {
	case "before":
		os.Exit(43)
	case "partial":
		raw := signedGuardEntry(k.Key, g.point, next.Digest)
		if e := g.store.writeAndSync(int64(g.point.Index)*guardEntry, raw[:guardBody], nil); e != nil {
			return e
		}
		os.Exit(43)
	case "committed", "":
	default:
		return ErrCheckpoint
	}
	if err = g.append(next.Digest); err != nil {
		return err
	}
	if keeperPoint(g) != next {
		return ErrWriterPin
	}
	if stop == "committed" {
		os.Exit(43)
	}
	return nil
}

func (k testKeeper) advance(old, next GuardPoint) error {
	return k.replace(old, next, "")
}

type keeperExit struct {
	Keeper testKeeper
	Stop   string
	Change roleExchange
}

const keeperChild = "SIMM_TEST_KEEPER_EXIT"

func (v keeperExit) interrupt(t *testing.T) {
	t.Helper()
	exe, err := os.Executable()
	requireOK(t, err)
	input, err := json.Marshal(v)
	requireOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestRegisteredKeeperExit$")
	cmd.Env = append(os.Environ(), keeperChild+"=1")
	cmd.Dir = t.TempDir()
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 43 {
		t.Fatalf("expected controlled owner exit, got %v %s", err, out)
	}
}

func TestRegisteredKeeperExit(t *testing.T) {
	if os.Getenv(keeperChild) == "1" {
		var v keeperExit
		requireOK(t, json.NewDecoder(os.Stdin).Decode(&v))
		requireOK(t, v.Keeper.replace(v.Change.Old, v.Change.Next, v.Stop))
		t.Fatal("missing owner interruption")
	}
	for _, stop := range []string{"before", "partial", "committed"} {
		for i, action := range []string{"enroll", "release", "accept", "capture", "confirm"} {
			t.Run(action+"/"+stop, func(t *testing.T) {
				keeperInterruption(t, uint64(i+1), stop)
			})
		}
	}
}

// Interrupt the independent owner, then close the copy controller and
// application supervisor too. The test retains the proposal for comparison
// only. Recovery must read the actual result from the separate directory.
func keeperInterruption(t *testing.T, step uint64, stop string) {
	t.Helper()
	ctx := context.Background()
	r := newRegister(t)
	k := makeKeeper(t, r)
	r.Current = k.current
	var attempt roleExchange
	r.Advance = func(old, next GuardPoint) error {
		if next.Index != step {
			return k.advance(old, next)
		}
		if attempt != (roleExchange{}) {
			t.Fatal("repeated transition")
		}
		attempt = roleExchange{old, next}
		keeperExit{k, stop, attempt}.interrupt(t)
		return io.ErrUnexpectedEOF
	}
	x := newStoppedCopies(t, r)
	first, err := r.InitialGrant(x.config)
	requireOK(t, err)
	peer, err := first.Switched()
	requireOK(t, err)
	w := x.change(t)
	final, err := peer.Updated(w.want)
	requireOK(t, err)
	child := childCopies(t, w)
	accept := ed25519.Sign(x.keys[1], peer.AcceptBytes())
	calls := 0
	a, g, err := CreateRegisteredCopies(x.config, x.sites, *r)
	if step > 1 {
		requireOK(t, err)
		keep(t, a)
		if g != first {
			t.Fatal("enrollment changed")
		}
		g, err = a.Release(first, x.sites, ed25519.Sign(x.keys[0], first.ReleaseBytes()))
	}
	if step > 2 {
		requireOK(t, err)
		if g != peer {
			t.Fatal("wrong destination")
		}
		err = a.Accept(peer, x.sites, accept)
	}
	x.control, x.grant = a, peer
	if step > 3 {
		requireOK(t, err)
		err = captureCopy(x, w, &calls)
	}
	if step > 4 {
		requireOK(t, err)
		requireOK(t, a.Stage(ctx, peer, child, w.signature))
		requireOK(t, a.Publish(peer, child))
		g, err = a.Confirm(peer, child)
	}
	requireError(t, err, io.ErrUnexpectedEOF)
	requireError(t, err, ErrReconcile)
	if step == 1 && a != nil || (step == 1 || step == 2 || step == 5) && g != (CopyGrant{}) {
		t.Fatal("received authority after a lost acknowledgement", step)
	}
	wantCalls := 0
	if step == 5 {
		wantCalls = 1
	}
	if attempt.Next.Index != step || calls != wantCalls || x.grants != calls {
		t.Fatal("ambiguous writer result", step, calls, x.grants)
	}
	if a != nil {
		requireOK(t, a.Close())
	}
	x.reopenOwner(t)
	x.config.Guard = x.owner
	r.Advance = k.advance
	path := guardPath(k.Dir, 0)
	before, err := os.ReadFile(path)
	requireOK(t, err)
	wantBytes := int(step) * guardEntry // one root and the preceding transitions
	switch stop {
	case "partial":
		wantBytes += guardBody
	case "committed":
		wantBytes += guardEntry
	}
	if len(before) != wantBytes {
		t.Fatal("wrong stop offset", len(before), wantBytes)
	}
	a, err = OpenRegisteredCopies(x.config, *r)
	if stop != "committed" {
		if a != nil {
			t.Fatal("opened unacknowledged role")
		}
		requireError(t, err, ErrWriterPin)
		at, e := k.current()
		if stop == "partial" {
			requireError(t, e, ErrWriterPin)
		} else {
			requireOK(t, e)
			if at != attempt.Old {
				t.Fatal("replaced prior tip")
			}
		}
		after, e := os.ReadFile(path)
		requireOK(t, e)
		if !bytes.Equal(before, after) {
			t.Fatal("rewrote incomplete evidence")
		}
		return
	}
	requireOK(t, err)
	keep(t, a)
	x.control = a
	if rolePoint(t, r, step) != attempt.Next {
		t.Fatal("wrong durable result")
	}
	requireError(t, k.advance(attempt.Old, attempt.Next), ErrWriterPin)
	if step == 1 {
		requireOK(t, a.Check(first, x.sites))
		return
	}
	requireError(t, a.Check(first, x.sites), ErrWriterPin)
	switch step {
	case 2:
		requireError(t, a.Check(peer, x.sites), ErrWriterPin)
		requireOK(t, a.Accept(peer, x.sites, accept))
		requireOK(t, a.Check(peer, x.sites))
	case 3:
		requireError(t, a.Accept(peer, x.sites, accept), ErrWriterPin)
		requireOK(t, a.Check(peer, x.sites))
	case 4, 5:
		requireError(t, captureCopy(x, w, &calls), ErrWriterPin)
		if step == 4 {
			requireError(t, a.Stage(ctx, peer, child, w.signature), ErrWriterPin)
			x.position(t, 0, 2)
		} else {
			requireOK(t, a.Check(final, child))
			_, err = a.Confirm(peer, child)
			requireError(t, err, ErrWriterPin)
		}
		if calls != wantCalls || x.grants != calls {
			t.Fatal("second writer", calls)
		}
	}
}
