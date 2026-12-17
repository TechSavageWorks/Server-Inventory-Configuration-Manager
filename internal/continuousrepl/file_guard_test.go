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

type guardFixture struct {
	home, remote   string
	writer, signer ed25519.PrivateKey
	authority      *FileAuthority
	log            *GuardLog
	guard          *GuardedFiles
	first          FileSet
	original       seedPairs
}

func makeGuard(t *testing.T) *guardFixture {
	t.Helper()
	s, _, _ := sampleFiles(t)
	return guardForIndex(t, s)
}

func guardForIndex(t *testing.T, s FileSet) *guardFixture {
	t.Helper()
	x := &guardFixture{home: t.TempDir(), remote: t.TempDir(), first: s}
	pub, writer, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	x.writer = writer
	signerPub, signer, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	x.signer = signer
	x.authority, err = CreateFileAuthority(x.home, pub, x.first, ed25519.Sign(writer, x.first.SigningBytes()))
	requireOK(t, err)
	keep(t, x.authority)
	x.log, err = CreateGuardLog(x.remote, signer, x.authority, x.first)
	requireOK(t, err)
	keep(t, x.log)
	x.guard, err = GuardFiles(x.authority, x.log, signerPub)
	requireOK(t, err)
	signerPub[0]++
	x.original = filePairs(t, t.TempDir(), x.first, true)
	x.point(t, 1)
	return x
}

func (x *guardFixture) point(t *testing.T, n uint64) GuardPoint {
	t.Helper()
	p, err := x.log.Point()
	requireOK(t, err)
	if p.Index != n || p.Digest == [32]byte{} {
		t.Fatalf("point %+v, want %d", p, n)
	}
	return p
}

func (x *guardFixture) publishFirst(t *testing.T) {
	t.Helper()
	p := x.original
	requireOK(t, x.guard.Stage(context.Background(), x.first, p.q, p.d))
	requireOK(t, x.guard.Publish(x.first, p.q, p.d, matchFiles(x.first.views(x.first.images[1]))))
	x.point(t, 2)
}

func (x *guardFixture) reopen(t *testing.T, min GuardPoint) {
	t.Helper()
	requireOK(t, x.log.Close())
	requireOK(t, x.authority.Close())
	a, err := OpenFileAuthority(x.home, x.writer.Public().(ed25519.PublicKey))
	requireOK(t, err)
	keep(t, a)
	log, err := OpenGuardLog(x.remote, x.signer, min)
	requireOK(t, err)
	keep(t, log)
	g, err := GuardFiles(a, log, x.signer.Public().(ed25519.PublicKey))
	requireOK(t, err)
	x.guard, x.authority, x.log = g, a, log
}

func TestGuardedFilesRollback(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	minimum := x.point(t, 2)
	ctx := context.Background()
	// Save the entire old local authority. Its writer signature and both
	// journals will still be valid when it is restored.
	local := filepath.Join(x.home, "writer.witness")
	requireOK(t, x.authority.Close())
	saved, err := os.ReadFile(local)
	requireOK(t, err)
	x.reopen(t, minimum)
	op := [16]byte{2}
	requireOK(t, x.guard.Reserve(x.first, op))
	requireError(t, x.guard.Reserve(x.first, op), ErrWriterPin)
	_, changes, stop := sampleFiles(t)
	next, err := x.first.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	sig := ed25519.Sign(x.writer, next.SigningBytes())
	requireError(t, x.guard.Prepare(next, sig[:63]), ErrWriterPin)
	requireOK(t, x.guard.Prepare(next, sig))
	x.point(t, 4)
	changes[0].Data[0]++
	other, err := x.first.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	requireError(t, x.guard.Prepare(other, ed25519.Sign(x.writer, other.SigningBytes())), ErrWriterPin)
	p := filePairs(t, t.TempDir(), next, true)
	requireOK(t, x.guard.Stage(ctx, next, p.q, p.d))
	validate := matchFiles(stop.Files)
	requireOK(t, x.guard.Publish(next, p.q, p.d, validate))
	x.reopen(t, minimum)
	tip := x.point(t, 5)
	requireOK(t, x.guard.Inspect(next, p.q, p.d, validate))
	requireOK(t, x.authority.Close())
	requireOK(t, os.WriteFile(local, saved, 0600))
	x.reopen(t, tip)
	old := x.original
	// Negative control. The local evidence alone really does still pass.
	requireOK(t, x.authority.Inspect(x.first, old.q, old.d, matchFiles(x.first.views(x.first.images[1]))))
	never := func([]FixtureFile) error { t.Fatal("accepted stale files"); return nil }
	requireError(t, x.guard.Inspect(x.first, old.q, old.d, never), ErrWriterPin)
	requireError(t, x.guard.Inspect(next, p.q, p.d, never), ErrWriterPin)
	requireError(t, x.guard.Reserve(x.first, [16]byte{3}), ErrWriterPin)
	if x.point(t, 5) != tip {
		t.Fatal("rollback changed the log")
	}
}

func TestGuardedFilesFreshReply(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	p := x.original
	validate := matchFiles(x.first.views(x.first.images[1]))
	never := func([]FixtureFile) error { t.Fatal("validated with a stale proof"); return nil }
	original := x.guard.exchange
	var old []byte
	x.guard.exchange = func(req guardRequest) ([]byte, error) {
		sig, err := original(req)
		old = bytes.Clone(sig)
		return sig, err
	}
	requireOK(t, x.guard.Inspect(x.first, p.q, p.d, validate))
	for _, mode := range []string{"replay", "other-job", "write", "repeat", "short", "unavailable", "after"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			x.guard.exchange = func(r guardRequest) ([]byte, error) {
				calls++
				switch mode {
				case "replay":
					return old, nil
				case "other-job":
					r.before[0]++
				case "write":
					r.after[0]++
				case "repeat":
					r.repeat = true
				case "short":
					return old[:63], nil
				case "unavailable":
					return nil, io.ErrClosedPipe
				case "after":
					if calls == 1 {
						return original(r)
					}
					return old, nil
				}
				return ed25519.Sign(x.signer, r.message()), nil
			}
			check := never
			if mode == "after" {
				check = validate
			}
			err := x.guard.Inspect(x.first, p.q, p.d, check)
			requireError(t, err, ErrWriterPin)
			if mode == "unavailable" {
				requireError(t, err, io.ErrClosedPipe)
			}
			if (mode == "after") != (calls == 2) {
				t.Fatal(calls)
			}
		})
	}
	x.guard.exchange = original
	// Neither the independent log nor the local journal locks are held
	// across application validation.
	err := x.guard.Inspect(x.first, p.q, p.d, func([]FixtureFile) error {
		return x.guard.Reserve(x.first, [16]byte{2})
	})
	requireError(t, err, ErrWriterPin)
	x.point(t, 3)
}

func TestGuardedFilesInterruptions(t *testing.T) {
	for _, mode := range []string{"reserve", "prepare", "local-commit", "log-commit", "sync", "partial"} {
		t.Run(mode, func(t *testing.T) {
			x := makeGuard(t)
			x.publishFirst(t)
			low := x.point(t, 2)
			ctx := context.Background()
			failed := func(r guardRequest) ([]byte, error) {
				if r.after == [32]byte{} {
					return x.log.confirm(r)
				}
				if mode != "local-commit" {
					_, err := x.log.confirm(r)
					requireOK(t, err)
				}
				return nil, io.ErrUnexpectedEOF
			}
			never := func([]FixtureFile) error { t.Fatal("exposed a partial or stale set"); return nil }
			op := [16]byte{2}
			if mode == "reserve" {
				x.guard.exchange = failed
				requireError(t, x.guard.Reserve(x.first, op), io.ErrUnexpectedEOF)
				x.reopen(t, low)
				requireError(t, x.guard.Reserve(x.first, op), ErrWriterPin)
				requireError(t, x.guard.Inspect(x.first, x.original.q, x.original.d, never), ErrWriterPin)
				x.point(t, 3)
				return
			}
			requireOK(t, x.guard.Reserve(x.first, op))
			_, changes, stop := sampleFiles(t)
			next, err := x.first.Replace(ctx, op, changes, stop)
			requireOK(t, err)
			sig := ed25519.Sign(x.writer, next.SigningBytes())
			if mode == "prepare" {
				x.guard.exchange = failed
				requireError(t, x.guard.Prepare(next, sig), io.ErrUnexpectedEOF)
				x.reopen(t, low)
				x.point(t, 4)
			}
			requireOK(t, x.guard.Prepare(next, sig))
			requireOK(t, x.guard.Prepare(next, sig))
			p := filePairs(t, t.TempDir(), next, true)
			requireOK(t, x.guard.Stage(ctx, next, p.q, p.d))
			low = x.point(t, 4)
			validate := matchFiles(stop.Files)
			switch mode {
			case "partial", "sync":
				f := &faultFile{journalFile: x.log.store.file, err: io.ErrUnexpectedEOF}
				if mode == "sync" {
					f.failSync = 1
				} else {
					f.failWrite = 1
					f.partial = guardEntry - 1
				}
				x.log.store.file = f
			case "log-commit", "local-commit":
				x.guard.exchange = failed
			}
			err = x.guard.Publish(next, p.q, p.d, validate)
			if mode == "prepare" {
				requireOK(t, err)
			} else {
				requireError(t, err, io.ErrUnexpectedEOF)
			}
			if mode == "partial" || mode == "sync" {
				_, err = x.log.Point()
				requireError(t, err, ErrWriterPin)
			}
			if mode == "partial" {
				requireOK(t, x.log.Close())
				_, err := OpenGuardLog(x.remote, x.signer, low)
				requireError(t, err, ErrWriterPin)
				return
			}
			x.reopen(t, low)
			if mode == "local-commit" {
				requireError(t, x.guard.Inspect(next, p.q, p.d, never), ErrWriterPin)
				requireError(t, x.guard.Publish(next, p.q, p.d, func([]FixtureFile) error { return ErrReconcile }), ErrReconcile)
				x.point(t, 4)
				requireOK(t, x.guard.Publish(next, p.q, p.d, validate))
			}
			requireError(t, x.guard.Publish(next, p.q, p.d, never), ErrWriterPin)
			requireOK(t, x.guard.Inspect(next, p.q, p.d, validate))
			x.point(t, 5)
		})
	}
}

// A valid last entry cannot make an earlier damaged entry acceptable.
// The next request must fail on the same open handle, before any append.
func TestGuardLogDamagedPrefix(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	tip := x.point(t, 2)
	requireOK(t, writeAt(x.log.store.file, []byte{0xff}, 0))
	requireError(t, x.guard.Reserve(x.first, [16]byte{2}), ErrReconcile)
	if x.log.point != tip {
		t.Fatal("advanced beyond damaged evidence")
	}
	_, err := x.log.Point()
	requireError(t, err, ErrReconcile)
}

// Exercise a file spanning a full verification block and a partial
// second block. A signed suffix from a different fork must also fail.
func TestGuardLogLongPrefix(t *testing.T) {
	x := makeGuard(t)
	root := x.point(t, 1)
	for i := 1; i < 256; i++ {
		requireOK(t, x.log.append([32]byte{byte(i)}))
	}
	tip := x.point(t, 256)
	x.reopen(t, root)
	if tip != x.point(t, 256) {
		t.Fatal("wrong reopened prefix")
	}
	requireOK(t, x.log.Close())
	path := filepath.Join(x.remote, "file.guard")
	original, err := os.ReadFile(path)
	requireOK(t, err)
	requireOK(t, os.WriteFile(path, original[:255*guardEntry], 0600))
	x.reopen(t, root)
	requireOK(t, x.log.append([32]byte{42}))
	other := x.point(t, 256)
	if other.Digest == tip.Digest {
		t.Fatal("equal signed tips")
	}
	requireOK(t, x.log.Close())
	_, err = OpenGuardLog(x.remote, x.signer, tip)
	requireError(t, err, ErrWriterPin)
	x.reopen(t, other)
	// Keep length and the last entry intact while replacing the bytes on
	// both sides of the read boundary.
	changed := bytes.Clone(original[(32<<10)-1 : (32<<10)+1])
	changed[0] ^= 1
	changed[1] ^= 1
	requireOK(t, writeAt(x.log.store.file, changed, (32<<10)-1))
	_, err = x.log.Point()
	requireError(t, err, ErrReconcile)
}

func TestGuardLogChain(t *testing.T) {
	x := makeGuard(t)
	origin := x.point(t, 1)
	_, err := OpenGuardLog(x.remote, x.signer, origin)
	requireError(t, err, ErrWriterPin)
	_, err = CreateGuardLog(t.TempDir(), x.writer, x.authority, x.first)
	requireError(t, err, ErrWriterPin)
	_, err = GuardFiles(x.authority, x.log, x.writer.Public().(ed25519.PublicKey))
	requireError(t, err, ErrWriterPin)
	x.publishFirst(t)
	final := x.point(t, 2)
	requireOK(t, x.log.Close())
	path := filepath.Join(x.remote, "file.guard")
	data, err := os.ReadFile(path)
	requireOK(t, err)
	if len(data) != 2*guardEntry {
		t.Fatal(len(data))
	}
	for _, mode := range []string{"empty", "valid-prefix", "extension", "torn", "first", "last", "duplicate", "wrong-floor", "zero-floor", "other-key", "bad-key"} {
		t.Run(mode, func(t *testing.T) {
			raw := bytes.Clone(data)
			floor, key := final, bytes.Clone(x.signer)
			switch mode {
			case "empty":
				raw = nil
			case "valid-prefix":
				raw = raw[:guardEntry]
			case "extension":
				raw = append(raw, 1)
			case "torn":
				raw = raw[:len(raw)-1]
			case "first":
				raw[guardBody]++
			case "last":
				raw[len(raw)-1]++
			case "duplicate":
				copy(raw[guardEntry:], raw[:guardEntry])
			case "wrong-floor":
				floor.Digest[0]++
			case "zero-floor":
				floor = GuardPoint{}
			case "other-key":
				key = x.writer
			case "bad-key":
				key[0]++
			}
			requireOK(t, os.WriteFile(path, raw, 0600))
			_, err := OpenGuardLog(x.remote, key, floor)
			requireError(t, err, ErrWriterPin)
			got, err := os.ReadFile(path)
			requireOK(t, err)
			if !bytes.Equal(got, raw) {
				t.Fatal("open repaired evidence")
			}
		})
	}
	requireOK(t, os.WriteFile(path, data, 0600))
	x.reopen(t, origin)
	f := x.log.store.file
	requireOK(t, writeAt(f, []byte{0}, int64(len(data))))
	_, err = x.log.Point()
	requireError(t, err, ErrReconcile)
	requireError(t, x.guard.Reserve(x.first, [16]byte{2}), ErrWriterPin)
}

func TestGuardedFilesSingleWriter(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	const n = 16
	results := make(chan error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		go func(i int) { <-start; results <- x.guard.Reserve(x.first, [16]byte{byte(i + 2)}) }(i)
	}
	close(start)
	winners := 0
	for i := 0; i < n; i++ {
		err := <-results
		if err == nil {
			winners++
		} else if !errors.Is(err, ErrWriterPin) {
			t.Fatal(err)
		}
	}
	if winners != 1 {
		t.Fatalf("%d permissions", winners)
	}
	x.point(t, 3)
}
