package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

type seedPairs struct {
	q []*BufferedSource
	d []*Target
}

func filePairs(t *testing.T, root string, s FileSet, create bool) seedPairs {
	t.Helper()
	var p seedPairs
	ids, _ := s.Seeds()
	for _, id := range ids {
		dir := filepath.Join(root, id.Volume)
		var q *BufferedSource
		var d *Target
		var err error
		if create {
			requireOK(t, os.Mkdir(dir, 0700))
			q = newBuffered(t, dir, id, 1024, 1024)
			d, err = CreateTarget(dir, id, 1024)
		} else {
			q = resumeBuffered(t, dir, id)
			d, err = OpenTarget(dir, id)
		}
		requireOK(t, err)
		keep(t, d)
		p.q, p.d = append(p.q, q), append(p.d, d)
	}
	return p
}

func (p seedPairs) close(t *testing.T) {
	t.Helper()
	for i := range p.q {
		requireOK(t, p.q[i].Close())
		requireOK(t, p.d[i].Close())
	}
}

func matchFiles(want []FixtureFile) func([]FixtureFile) error {
	return func(got []FixtureFile) error {
		if len(got) != len(want) {
			return ErrReconcile
		}
		for i, f := range got {
			if f.ID != want[i].ID || f.Name != want[i].Name || !bytes.Equal(f.Data, want[i].Data) ||
				cap(f.Data) != len(f.Data) {
				return ErrReconcile
			}
		}
		return nil
	}
}

func startFileAuthority(t *testing.T, dir string, s FileSet, key ed25519.PrivateKey) (*FileAuthority, seedPairs) {
	t.Helper()
	pub := key.Public().(ed25519.PublicKey)
	a, err := CreateFileAuthority(dir, pub, s, ed25519.Sign(key, s.SigningBytes()))
	requireOK(t, err)
	keep(t, a)
	pub[0]++ // keep a private copy of the pinned key
	p := filePairs(t, t.TempDir(), s, true)
	validate := matchFiles(s.views(s.images[1]))
	requireError(t, a.Inspect(s, p.q, p.d, validate), ErrWriterPin)
	requireOK(t, a.Stage(context.Background(), s, p.q, p.d))
	requireOK(t, a.Publish(s, p.q, p.d, validate))
	requireOK(t, a.Inspect(s, p.q, p.d, validate))
	return a, p
}

func TestFileAuthoritySignedReplacement(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	pub, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	other, otherKey, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	first, changes, stop := sampleFiles(t)
	oldSig := ed25519.Sign(key, first.SigningBytes())
	for _, wrong := range []ed25519.PublicKey{nil, pub[:31], other, make([]byte, 32)} {
		_, err := CreateFileAuthority(dir, wrong, first, oldSig)
		requireError(t, err, ErrWriterPin)
	}
	a, old := startFileAuthority(t, dir, first, key)
	_, err = OpenFileAuthority(dir, pub)
	requireError(t, err, ErrWriterPin)
	op := [16]byte{2}
	requireError(t, a.Reserve(first, first.Anchor().Operation), ErrCheckpoint)
	requireOK(t, a.Reserve(first, op))
	requireError(t, a.Reserve(first, op), ErrWriterPin)
	never := func([]FixtureFile) error { t.Fatal("released unverified files"); return nil }
	requireError(t, a.Inspect(first, old.q, old.d, never), ErrWriterPin)
	next, err := first.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	sig := ed25519.Sign(key, next.SigningBytes())
	_, err = CreateFileAuthority(t.TempDir(), pub, next, sig)
	requireError(t, err, ErrWriterPin)
	fresh := filePairs(t, t.TempDir(), next, true)
	requireError(t, a.Stage(ctx, next, fresh.q, fresh.d), ErrWriterPin)
	requireError(t, a.Publish(next, fresh.q, fresh.d, never), ErrWriterPin)
	for _, bad := range [][]byte{nil, sig[:63], oldSig, ed25519.Sign(otherKey, next.SigningBytes())} {
		requireError(t, a.Prepare(next, bad), ErrWriterPin)
	}
	wrongOp, err := first.Replace(ctx, [16]byte{3}, changes, stop)
	requireOK(t, err)
	requireError(t, a.Prepare(wrongOp, ed25519.Sign(key, wrongOp.SigningBytes())), ErrWriterPin)
	requireOK(t, a.Prepare(next, sig))
	requireOK(t, a.Close())
	a, err = OpenFileAuthority(dir, other)
	requireOK(t, err)
	requireError(t, a.Prepare(next, ed25519.Sign(otherKey, next.SigningBytes())), ErrWriterPin)
	requireError(t, a.Stage(ctx, next, fresh.q, fresh.d), ErrWriterPin)
	requireOK(t, a.Close())
	a, err = OpenFileAuthority(dir, pub)
	requireOK(t, err)
	keep(t, a)
	// Even a second valid signature on a different history with all
	// identical final bytes cannot replace the prepared successor.
	changes[0].Data[0]++
	fork, err := first.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	requireError(t, a.Prepare(fork, sig), ErrWriterPin)
	requireError(t, a.Prepare(fork, ed25519.Sign(key, fork.SigningBytes())), ErrWriterPin)
	requireError(t, a.Stage(ctx, fork, fresh.q, fresh.d), ErrWriterPin)
	for _, edit := range []func(*FileAnchor){
		func(h *FileAnchor) { h.LastID++ }, func(h *FileAnchor) { h.Cursor++ },
		func(h *FileAnchor) { h.Job = "other" }, func(h *FileAnchor) { h.Operation[1]++ },
		func(h *FileAnchor) { h.Parent[0]++ }, func(h *FileAnchor) { h.History[2]++ },
	} {
		h := next.Anchor()
		edit(&h)
		_, err := RestoreFiles(pub, h, stop.Files, sig)
		requireError(t, err, ErrWriterPin)
	}
	stop.Files[2].Data[0]++
	_, err = RestoreFiles(pub, next.Anchor(), stop.Files, sig)
	requireError(t, err, ErrWriterPin)
	stop.Files[2].Data[0]--
	restored, err := RestoreFiles(pub, next.Anchor(), stop.Files, sig)
	requireOK(t, err)
	requireOK(t, a.Prepare(restored, sig))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	requireError(t, a.Stage(canceled, restored, fresh.q, fresh.d), context.Canceled)
	mixed := []*Target{fresh.d[0], old.d[1]}
	requireError(t, a.Stage(ctx, restored, fresh.q, mixed), ErrEpoch)
	if fresh.d[0].state.Phase != Seeding {
		t.Fatal("touched first target before checking second")
	}
	requireOK(t, a.Stage(ctx, restored, fresh.q, fresh.d))
	requireOK(t, a.Stage(ctx, restored, fresh.q, fresh.d))
	requireError(t, a.Publish(restored, fresh.q, mixed, never), ErrEpoch)
	requireError(t, a.Publish(restored, fresh.q, fresh.d, nil), ErrCheckpoint)
	for _, reject := range []func([]FixtureFile) error{
		func([]FixtureFile) error { return io.ErrClosedPipe },
		func(f []FixtureFile) error { f[1].ID++; return nil },
		func(f []FixtureFile) error { f[0].Data = bytes.Clone(f[0].Data); return nil },
		func(f []FixtureFile) error { f[2].Data[1]++; return nil },
	} {
		requireError(t, a.Publish(restored, fresh.q, fresh.d, reject), ErrReconcile)
		requireError(t, a.Inspect(restored, fresh.q, fresh.d, never), ErrWriterPin)
		requireError(t, a.Inspect(first, old.q, old.d, never), ErrWriterPin)
	}
	requireOK(t, a.Publish(restored, fresh.q, fresh.d, matchFiles(stop.Files)))
	requireError(t, a.Publish(restored, fresh.q, fresh.d, never), ErrWriterPin)
	requireError(t, a.Inspect(first, old.q, old.d, never), ErrWriterPin)
	requireError(t, a.Inspect(restored, fresh.q, mixed, never), ErrEpoch)
	requireOK(t, a.Inspect(restored, fresh.q, fresh.d, matchFiles(stop.Files)))
	// A writer reservation inside validation invalidates the observation.
	err = a.Inspect(restored, fresh.q, fresh.d, func(files []FixtureFile) error {
		requireOK(t, matchFiles(stop.Files)(files))
		return a.Reserve(restored, [16]byte{4})
	})
	requireError(t, err, ErrWriterPin)
}

func TestFileAuthorityEmptySet(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	first, err := FreezeFiles("empty", [16]byte{1}, FileStop{})
	requireOK(t, err)
	a, old := startFileAuthority(t, t.TempDir(), first, key)
	op := [16]byte{2}
	requireOK(t, a.Reserve(first, op))
	stop := FileStop{1, []FixtureFile{{"wal", 1, nil}}}
	next, err := first.Replace(context.Background(), op, []FileChange{{1, CreateFile, "wal", 1, 0, nil}}, stop)
	requireOK(t, err)
	requireOK(t, a.Prepare(next, ed25519.Sign(key, next.SigningBytes())))
	fresh := filePairs(t, t.TempDir(), next, true)
	requireOK(t, a.Stage(context.Background(), next, fresh.q, fresh.d))
	mixed := []*Target{fresh.d[0], old.d[1]}
	requireError(t, a.Publish(next, fresh.q, mixed, matchFiles(stop.Files)), ErrEpoch)
	requireOK(t, a.Publish(next, fresh.q, fresh.d, matchFiles(stop.Files)))
	requireOK(t, a.Inspect(next, fresh.q, fresh.d, matchFiles(stop.Files)))
}

func TestFileAuthorityPublicationFault(t *testing.T) {
	for _, mode := range []string{"torn", "sync", "after-close"} {
		t.Run(mode, func(t *testing.T) {
			pub, key, err := ed25519.GenerateKey(nil)
			requireOK(t, err)
			dir := t.TempDir()
			first, changes, stop := sampleFiles(t)
			a, old := startFileAuthority(t, dir, first, key)
			op := [16]byte{2}
			requireOK(t, a.Reserve(first, op))
			next, err := first.Replace(context.Background(), op, changes, stop)
			requireOK(t, err)
			sig := ed25519.Sign(key, next.SigningBytes())
			requireOK(t, a.Prepare(next, sig))
			p := filePairs(t, t.TempDir(), next, true)
			requireOK(t, a.Stage(context.Background(), next, p.q, p.d))
			validate := matchFiles(stop.Files)
			f := &faultFile{journalFile: a.witness.store.file, err: io.ErrClosedPipe}
			switch mode {
			case "torn":
				f.failWrite, f.partial = 1, 32
			case "sync":
				f.failSync = 1
			case "after-close":
				validate = func([]FixtureFile) error { return a.Close() }
			}
			a.witness.store.file = f
			err = a.Publish(next, p.q, p.d, validate)
			requireError(t, err, ErrWriterPin)
			if mode == "after-close" && !errors.Is(err, os.ErrClosed) {
				t.Fatal(err)
			}
			requireError(t, a.Inspect(next, p.q, p.d, matchFiles(stop.Files)), ErrWriterPin)
			requireOK(t, a.Close())
			a, err = OpenFileAuthority(dir, pub)
			if mode == "torn" {
				requireError(t, err, ErrWriterPin)
				return
			}
			requireOK(t, err)
			keep(t, a)
			requireError(t, a.Inspect(first, old.q, old.d, matchFiles(nil)), ErrWriterPin)
			if mode == "after-close" {
				requireOK(t, a.Prepare(next, sig))
				requireOK(t, a.Publish(next, p.q, p.d, matchFiles(stop.Files)))
			}
			requireOK(t, a.Inspect(next, p.q, p.d, matchFiles(stop.Files)))
		})
	}
}

// Race two valid successors, then overlap two attempts to publish the
// winner. A callback may inspect the pending state without a lock cycle.
func TestFileAuthorityConcurrentReplacement(t *testing.T) {
	ctx := context.Background()
	_, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	first, changes, stop := sampleFiles(t)
	a, _ := startFileAuthority(t, t.TempDir(), first, key)
	op := [16]byte{2}
	requireOK(t, a.Reserve(first, op))
	one, err := first.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	changes[0].Data[0]++
	two, err := first.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	type result struct {
		set FileSet
		err error
	}
	ch := make(chan result, 2)
	for _, s := range []FileSet{one, two} {
		go func(s FileSet) {
			ch <- result{s, a.Prepare(s, ed25519.Sign(key, s.SigningBytes()))}
		}(s)
	}
	winner, other := <-ch, <-ch
	if winner.err != nil {
		winner, other = other, winner
	}
	requireOK(t, winner.err)
	requireError(t, other.err, ErrWriterPin)
	s := winner.set
	p := filePairs(t, t.TempDir(), s, true)
	// Cancel in the target sync, after the index bytes have reached the
	// file. Its receipt is durable but the source has not yet confirmed it.
	stopped, cancel := context.WithCancel(ctx)
	defer cancel()
	p.d[0].file = cancelOnSync{p.d[0].file, cancel}
	requireError(t, a.Stage(stopped, s, p.q, p.d), context.Canceled)
	if p.d[0].state.Phase != Streaming || p.q[0].state.Phase != Seeding || p.d[1].state.Phase != Seeding {
		t.Fatal("went beyond cancelled receipt")
	}
	requireOK(t, a.Stage(ctx, s, p.q, p.d))
	check := matchFiles(stop.Files)
	// The first attempt completes validation only after another caller
	// has already published. Its original comparison must now fail.
	var nested error
	err = a.Publish(s, p.q, p.d, func(files []FixtureFile) error {
		if err := check(files); err != nil {
			return err
		}
		nested = a.Publish(s, p.q, p.d, check)
		return nested
	})
	requireOK(t, nested)
	requireError(t, err, ErrWriterPin)
	requireOK(t, a.Inspect(s, p.q, p.d, check))
	requireError(t, a.Inspect(other.set, p.q, p.d, check), ErrWriterPin)
}

func TestFileStageRefusesDivergence(t *testing.T) {
	ctx := context.Background()
	pub, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	first, _, _ := sampleFiles(t)
	dir := t.TempDir()
	sig := ed25519.Sign(key, first.SigningBytes())
	a, err := CreateFileAuthority(dir, pub, first, sig)
	requireOK(t, err)
	keep(t, a)
	_, err = CreateFileAuthority(dir, pub, first, sig)
	requireError(t, err, ErrWriterPin)
	requireError(t, a.Stage(ctx, FileSet{}, nil, nil), ErrCheckpoint)
	for _, mode := range []string{"resumed", "captured", "damaged", "target-only-pause", "closed", "missing"} {
		t.Run(mode, func(t *testing.T) {
			p := filePairs(t, t.TempDir(), first, true)
			id := first.group.members[1].Tip.Stream
			q, dst := p.q[1], p.d[1]
			want := ErrPaused
			switch mode {
			case "resumed":
				requireOK(t, a.Stage(ctx, first, p.q, p.d))
				requireOK(t, dst.SetPaused(id, 2, false))
				requireOK(t, dst.SetPaused(id, 3, true))
			case "captured":
				produce(t, q, id.Boundary(), []byte{0, 0, 0, 1, 'x'})
				want = ErrSequence
			case "damaged":
				requireOK(t, a.Stage(ctx, first, p.q, p.d))
				requireOK(t, writeAt(dst.file, []byte{'!'}, headerSize))
				want = ErrReconcile
			case "target-only-pause":
				_, err := dst.InstallSeed(id, bytes.NewReader(first.images[1]))
				requireOK(t, err)
				requireOK(t, dst.SetPaused(id, 1, true))
				want = ErrReconcile
			case "closed":
				requireOK(t, dst.Close())
				want = os.ErrClosed
			case "missing":
				p.q[1] = nil
				want = ErrCheckpoint
			}
			requireError(t, a.Stage(ctx, first, p.q, p.d), want)
			if err := a.Publish(first, p.q, p.d, matchFiles(first.views(first.images[1]))); err == nil {
				t.Fatal("published divergent journals")
			}
		})
	}
}
