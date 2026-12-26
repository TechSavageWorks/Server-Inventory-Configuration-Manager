package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"testing"
	"testing/fstest"
)

func archiveCopy(t *testing.T, dir string, at GuardCursor) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	for i := uint64(0); i <= at.Segment; i++ {
		files[guardPath("", i)] = &fstest.MapFile{Data: guardContents(t, dir, i), Mode: 0400}
	}
	return files
}

func TestGuardArchive(t *testing.T) {
	ctx := context.Background()
	x := makeGuard(t)
	key := x.signer.Public().(ed25519.PublicKey)
	first := GuardCursor{0, x.point(t, 1)}
	requireOK(t, x.log.Close())
	requireOK(t, VerifyGuardArchive(ctx, os.DirFS(x.remote), key, first))
	x.openSegment(t, first)
	x.publishFirst(t)
	at := GuardCursor{0, x.point(t, 2)}
	for i := 0; i < 3; i++ {
		requireOK(t, x.guard.Inspect(x.first, x.original.q, x.original.d, matchFiles(x.first.views(x.first.images[1]))))
		at = x.roll(t, at, x.first)
	}
	// A valid later reservation is acceptable to a live reopen. Exact
	// archive verification must reject it against the older cursor.
	op := [16]byte{2}
	requireOK(t, x.guard.Reserve(x.first, op))
	held := GuardCursor{at.Segment, x.point(t, 3)}
	requireOK(t, x.log.Close())
	files := archiveCopy(t, x.remote, held)
	requireOK(t, VerifyGuardArchive(ctx, files, key, held))
	requireError(t, VerifyGuardArchive(ctx, files, key, at), ErrWriterPin)
	requireError(t, VerifyGuardArchive(ctx, files, key, first), ErrWriterPin)
	requireError(t, VerifyGuardArchive(ctx, files, x.writer.Public().(ed25519.PublicKey), held), ErrWriterPin)
	requireError(t, VerifyGuardArchive(ctx, files, key[:3], held), ErrWriterPin)
	requireError(t, VerifyGuardArchive(ctx, nil, key, held), ErrWriterPin)
	wrong := held
	wrong.Point.Digest[0] ^= 1
	for _, bad := range []GuardCursor{{}, wrong, {3, first.Point}, {4, held.Point}, {3, GuardPoint{Index: maxGuardEntries + 1, Digest: held.Point.Digest}}} {
		requireError(t, VerifyGuardArchive(ctx, files, key, bad), ErrWriterPin)
	}
	x.openSegment(t, at)
	if x.point(t, 3) != held.Point {
		t.Fatal("lost suffix")
	}
	// A valid copy of a pending reservation does not release it.
	requireError(t, x.guard.Reserve(x.first, [16]byte{3}), ErrWriterPin)
	requireOK(t, x.log.Close())
	for i := uint64(0); i <= held.Segment; i++ {
		name := guardPath("", i)
		f := files[name]
		delete(files, name)
		err := VerifyGuardArchive(ctx, files, key, held)
		requireError(t, err, ErrWriterPin)
		requireError(t, err, fs.ErrNotExist)
		files[name] = f
		original := bytes.Clone(f.Data)
		for _, index := range []int{0, 8, 40, guardBody, len(f.Data) - 1} {
			f.Data[index] ^= 1
			before := bytes.Clone(f.Data)
			requireError(t, VerifyGuardArchive(ctx, files, key, held), ErrWriterPin)
			if !bytes.Equal(before, f.Data) {
				t.Fatal("altered evidence")
			}
			f.Data[index] ^= 1
		}
		for _, size := range []int{0, guardEntry, len(original) - 1, len(original) + 1} {
			f.Data = append(bytes.Clone(original), 0)[:size]
			requireError(t, VerifyGuardArchive(ctx, files, key, held), ErrWriterPin)
		}
		f.Data = original
	}
	files["file.guard.4"] = &fstest.MapFile{}
	requireError(t, VerifyGuardArchive(ctx, files, key, held), ErrWriterPin)
	delete(files, "file.guard.4")
	requireOK(t, VerifyGuardArchive(ctx, files, key, held))
}

// A test producer signs even a bad bridge, state, index or link and
// provides a matching cursor. Check those invariants independently of
// the signatures. Also test damage to each handoff signature.
func TestGuardArchiveContinuity(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	at := x.roll(t, GuardCursor{0, x.point(t, 2)}, x.first)
	requireOK(t, x.log.Close())
	key := x.signer.Public().(ed25519.PublicKey)
	for _, mode := range []string{"bridge", "state", "index", "previous", "prepare", "completion", "control"} {
		t.Run(mode, func(t *testing.T) {
			files := archiveCopy(t, x.remote, at)
			old := files["file.guard"].Data
			prefix := sha256.New()
			prefix.Write(old[:2*guardEntry])
			bridge := guardBridge(1, prefix)
			start := sha256.Sum256(bridge)
			var state [32]byte
			copy(state[:], old[guardEntry+40:guardEntry+guardBody])
			if mode == "bridge" {
				start[0] ^= 1
			}
			if mode == "state" {
				state[0] ^= 1
			}
			first := signedGuardEntry(x.signer, GuardPoint{}, start)
			prev := GuardPoint{1, sha256.Sum256(first[:])}
			if mode == "index" {
				prev.Index++
			}
			if mode == "previous" {
				prev.Digest[0] ^= 1
			}
			second := signedGuardEntry(x.signer, prev, state)
			seed := append(first[:], second[:]...)
			files["file.guard.1"].Data = seed
			end := GuardCursor{1, GuardPoint{2, sha256.Sum256(second[:])}}
			copy(old[len(old)-ed25519.SignatureSize:], ed25519.Sign(x.signer, guardCommit(bridge, seed)))
			if mode == "prepare" {
				old[2*guardEntry] ^= 1
			}
			if mode == "completion" {
				old[len(old)-1] ^= 1
			}
			err := VerifyGuardArchive(context.Background(), files, key, end)
			if mode == "control" {
				requireOK(t, err)
				if at != end {
					t.Fatal("changed control")
				}
			} else {
				requireError(t, err, ErrWriterPin)
			}
		})
	}
}

type archiveFault struct {
	fs.FS
	mode           string
	cancel         context.CancelFunc
	opened, closed int
}

func (a *archiveFault) Open(name string) (fs.File, error) {
	f, e := a.FS.Open(name)
	if e != nil {
		return nil, e
	}
	a.opened++
	return &archiveReader{f, a}, nil
}

type archiveReader struct {
	fs.File
	fault *archiveFault
}

func (f *archiveReader) Stat() (fs.FileInfo, error) {
	if f.fault.mode == "stat" {
		return nil, io.ErrClosedPipe
	}
	return f.File.Stat()
}

func (f *archiveReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	switch f.fault.mode {
	case "read":
		return 0, io.ErrClosedPipe
	case "seal", "end":
		if f.fault.mode == "seal" && len(p) > 2*guardEntry+17 {
			p = p[:2*guardEntry+17]
		}
		n, e := f.File.Read(p)
		if e != nil {
			return n, e
		}
		return n, io.ErrClosedPipe
	case "cancel":
		f.fault.cancel()
	case "extra":
		n, e := f.File.Read(p)
		if e == io.EOF && n == 0 {
			p[0] = 1
			return 1, nil
		}
		return n, e
	}
	return f.File.Read(p)
}

func (f *archiveReader) Close() error {
	f.fault.closed++
	e := f.File.Close()
	if f.fault.mode == "close" {
		return errors.Join(io.ErrClosedPipe, e)
	}
	return e
}

func TestGuardArchiveInterrupted(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	at := x.roll(t, GuardCursor{0, x.point(t, 2)}, x.first)
	requireOK(t, x.log.Close())
	key := x.signer.Public().(ed25519.PublicKey)
	for _, mode := range []string{"before", "stat", "read", "seal", "end", "extra", "close", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			source := &archiveFault{FS: archiveCopy(t, x.remote, at), mode: mode, cancel: cancel}
			want := io.ErrClosedPipe
			if mode == "extra" {
				want = ErrReconcile
			}
			if mode == "before" || mode == "cancel" {
				want = context.Canceled
			}
			if mode == "before" {
				cancel()
			}
			requireError(t, VerifyGuardArchive(ctx, source, key, at), want)
			if source.opened != source.closed || source.opened > 1 || (source.opened == 0) != (mode == "before") {
				t.Fatal("incorrect lifetime", source.opened, source.closed)
			}
			requireOK(t, VerifyGuardArchive(context.Background(), source.FS, key, at))
		})
	}
}
