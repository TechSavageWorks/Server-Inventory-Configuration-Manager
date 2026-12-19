package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

type chunkReadFunc func([]byte, int64) (int, error)

func (f chunkReadFunc) ReadAt(b []byte, off int64) (int, error) { return f(b, off) }

func testChunkIndex(t *testing.T, files []ChunkFile) (FileSet, ChunkPlan) {
	t.Helper()
	m, err := MeasureChunks(context.Background(), files)
	requireOK(t, err)
	s, err := FreezeFiles("archive", [16]byte{1}, FileStop{17, m})
	requireOK(t, err)
	plan, err := s.Chunks()
	requireOK(t, err)
	return s, plan
}

func chunkCollection(sizes ...int) ([]ChunkFile, [][]byte) {
	var files []ChunkFile
	var values [][]byte
	for i, n := range sizes {
		data := make([]byte, n)
		for j := range data {
			data[j] = byte((i+1)*37 + j*7 + (j >> 20))
		}
		files = append(files, ChunkFile{string(rune('a' + i)), uint64(30 + i), int64(n), bytes.NewReader(data)})
		values = append(values, data)
	}
	return files, values
}

func guardedReplica(t *testing.T, s FileSet, p ChunkPlan) (*GuardedFiles, ChunkReplica) {
	t.Helper()
	pub, writer, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	a, err := CreateFileAuthority(t.TempDir(), pub, s, ed25519.Sign(writer, s.SigningBytes()))
	requireOK(t, err)
	keep(t, a)
	pin, key, err := ed25519.GenerateKey(nil)
	requireOK(t, err)
	log, err := CreateGuardLog(t.TempDir(), key, a, s)
	requireOK(t, err)
	keep(t, log)
	_, err = log.Point()
	requireOK(t, err)
	g, err := GuardFiles(a, log, pin)
	requireOK(t, err)
	pairs := filePairs(t, t.TempDir(), s, true)
	ctx := context.Background()
	requireOK(t, g.Stage(ctx, s, pairs.q, pairs.d))
	store, err := CreateChunkStore(ctx, t.TempDir(), p)
	requireOK(t, err)
	keep(t, store)
	return g, ChunkReplica{s, ed25519.Sign(writer, p.SigningBytes()), pairs.q, pairs.d, store}
}

func fillChunks(t *testing.T, store *ChunkStore, files []ChunkFile) {
	t.Helper()
	buf := make([]byte, ChunkBytes)
	for {
		q, more, err := store.Next()
		requireOK(t, err)
		if !more {
			return
		}
		requireOK(t, store.plan.Read(context.Background(), files, q, buf[:q.Length]))
		requireOK(t, store.Apply(context.Background(), q, buf[:q.Length]))
	}
}

func TestChunkReplica(t *testing.T) {
	ctx := context.Background()
	files, values := chunkCollection(ChunkBytes+13, 0, 2*ChunkBytes, 1)
	s, plan := testChunkIndex(t, files)
	g, r := guardedReplica(t, s, plan)
	if plan.Count() != 5 || plan.Bytes() != 3*ChunkBytes+14 || bytes.Equal(s.SigningBytes(), plan.SigningBytes()) {
		t.Fatal("incorrect number of chunks, bytes or signing domain")
	}
	never := func([]ChunkFile) error { t.Fatal("used incomplete data"); return nil }
	requireError(t, r.Inspect(ctx, g, never), ErrWriterPin)
	requireError(t, r.Publish(ctx, g, files, never), ErrSequence)
	other := r
	other.Signature = nil
	requireError(t, other.Publish(ctx, g, files, never), ErrWriterPin)
	fillChunks(t, r.Store, files)
	if _, more, err := r.Store.Next(); err != nil || more {
		t.Fatal(more, err)
	}
	var expired io.ReaderAt
	validate := func(got []ChunkFile) error {
		if len(got) != len(files) {
			t.Fatal(len(got))
		}
		// A callback may check progress. No journal mutex is held.
		_, more, err := r.Store.Next()
		requireOK(t, err)
		if more {
			t.Fatal("still pending")
		}
		for i, f := range got {
			if f.Name != files[i].Name || f.ID != files[i].ID || f.Size != files[i].Size {
				t.Fatal("metadata", i)
			}
			buf := make([]byte, f.Size+1)
			n, e := f.Content.ReadAt(buf, 0)
			if n != len(values[i]) || e != io.EOF || !bytes.Equal(buf[:n], values[i]) || buf[n] != 0 {
				t.Fatal("crossed file boundary", i, n, e)
			}
			_, e = f.Content.ReadAt(buf, -1)
			requireError(t, e, ErrPayload)
		}
		expired = got[0].Content
		return nil
	}
	values[0][0]++
	requireError(t, r.Publish(ctx, g, files, never), ErrReconcile)
	values[0][0]--
	requireError(t, r.Publish(ctx, g, files, func(got []ChunkFile) error {
		got[1].Content = got[0].Content
		return nil
	}), ErrReconcile)
	requireError(t, r.Publish(ctx, g, files, func(got []ChunkFile) error {
		values[0][0]++
		return nil
	}), ErrReconcile)
	values[0][0]--
	requireOK(t, r.Publish(ctx, g, files, validate))
	_, err := expired.ReadAt(make([]byte, 1), 0)
	requireError(t, err, os.ErrClosed)
	requireOK(t, r.Inspect(ctx, g, validate))
	_, err = expired.ReadAt(make([]byte, 1), 0)
	requireError(t, err, os.ErrClosed)
	other = r
	other.Signature = bytes.Clone(r.Signature)
	other.Signature[0]++
	requireError(t, other.Inspect(ctx, g, never), ErrWriterPin)
	requireError(t, r.Inspect(ctx, g, func([]ChunkFile) error { return io.ErrClosedPipe }), io.ErrClosedPipe)
	requireError(t, r.Inspect(ctx, g, func([]ChunkFile) error {
		return g.Reserve(s, [16]byte{2})
	}), ErrWriterPin)
	requireError(t, r.Inspect(ctx, g, never), ErrWriterPin)
}

func TestChunkEmptyFile(t *testing.T) {
	ctx := context.Background()
	files, _ := chunkCollection(0)
	s, p := testChunkIndex(t, files)
	g, r := guardedReplica(t, s, p)
	if p.Bytes() != 0 || p.Count() != 0 {
		t.Fatal("empty file consumed a chunk")
	}
	requireOK(t, r.Publish(ctx, g, files, func(got []ChunkFile) error {
		if len(got) != 1 || got[0].Size != 0 {
			t.Fatal("lost empty member")
		}
		_, err := got[0].Content.ReadAt(make([]byte, 1), 0)
		requireError(t, err, io.EOF)
		return nil
	}))
}

func TestChunkRequestOrdering(t *testing.T) {
	ctx := context.Background()
	files, values := chunkCollection(5, 3, 8)
	_, plan := testChunkIndex(t, files)
	dir := t.TempDir()
	store, err := CreateChunkStore(ctx, dir, plan)
	requireOK(t, err)
	keep(t, store)
	if _, err = CreateChunkStore(ctx, dir, plan); err == nil {
		t.Fatal("replaced an existing file")
	}
	if _, err = OpenChunkStore(ctx, dir, plan); err == nil {
		t.Fatal("two owners")
	}
	first := plan.parts[0].ChunkRequest
	last := plan.parts[2].ChunkRequest
	q, ok, err := store.Next()
	requireOK(t, err)
	if !ok || q != first {
		t.Fatal(q)
	}
	requireError(t, store.Apply(ctx, last, values[2]), ErrSequence)
	for _, field := range []string{"set", "number", "file", "offset", "length", "digest", "data", "short"} {
		t.Run(field, func(t *testing.T) {
			bad := first
			payload := bytes.Clone(values[0])
			want := error(ErrPayload)
			switch field {
			case "set":
				bad.Set[0]++
				want = ErrEpoch
			case "number":
				bad.Number = -1
				want = ErrSequence
			case "file":
				bad.File = math.MaxInt
			case "offset":
				bad.Offset = math.MaxInt64
			case "length":
				bad.Length = math.MaxInt
			case "digest":
				bad.Digest[0]++
			case "data":
				payload[0]++
			case "short":
				payload = payload[:4]
			}
			if bad != first {
				requireError(t, plan.Read(ctx, files, bad, payload), want)
			}
			requireError(t, store.Apply(ctx, bad, payload), want)
			if next, ok, e := store.Next(); e != nil || !ok || next != first {
				t.Fatal("advanced on refusal")
			}
		})
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	requireError(t, store.Apply(canceled, first, values[0]), context.Canceled)
	requireOK(t, store.Apply(ctx, first, values[0]))
	requireOK(t, store.Close())
	store, err = OpenChunkStore(ctx, dir, plan)
	requireOK(t, err)
	keep(t, store)
	requireOK(t, store.Apply(ctx, first, values[0]))
	fillChunks(t, store, files)
	requireError(t, store.Apply(ctx, first, values[0]), ErrSequence)
	requireOK(t, store.Apply(ctx, last, values[2]))
	requireOK(t, store.Close())
	_, _, err = store.Next()
	requireError(t, err, os.ErrClosed)
	values[0][0]++
	_, other := testChunkIndex(t, files)
	_, err = OpenChunkStore(ctx, dir, other)
	requireError(t, err, ErrReconcile)
}

func TestChunkInputBounds(t *testing.T) {
	ctx := context.Background()
	never := chunkReadFunc(func([]byte, int64) (int, error) { t.Fatal("read before validating all metadata"); return 0, nil })
	first := ChunkFile{"a", 1, 1, never}
	for _, bad := range []ChunkFile{
		{"a", 2, 1, never}, {"b", 1, 1, never}, {"b", 0, 1, never}, {"b", 2, -1, never}, {"../bad", 2, 1, never},
		{"b", 2, MaxChunkSetBytes, never}, {"b", 2, math.MaxInt64, never}, {"b", 2, 1, nil},
	} {
		if _, err := MeasureChunks(ctx, []ChunkFile{first, bad}); err == nil {
			t.Fatal("accepted bad input", bad.Name)
		}
	}
	_, err := MeasureChunks(ctx, make([]ChunkFile, maxSetFiles+1))
	requireError(t, err, ErrBudget)
	_, err = MeasureChunks(ctx, nil)
	requireError(t, err, ErrCheckpoint)
	empty := ChunkPlan{}
	if empty.SigningBytes() != nil {
		t.Fatal("invalid plan was signable")
	}
	_, err = CreateChunkStore(ctx, t.TempDir(), empty)
	requireError(t, err, ErrCheckpoint)
	for _, length := range []int64{1, 3} {
		_, err := MeasureChunks(ctx, []ChunkFile{{"x", 1, length, bytes.NewReader([]byte("ab"))}})
		requireError(t, err, ErrReconcile)
	}
	canceled, cancel := context.WithCancel(ctx)
	f := ChunkFile{"a", 1, 1, chunkReadFunc(func(b []byte, off int64) (int, error) {
		if off > 0 {
			return 0, io.EOF
		}
		cancel()
		return 1, nil
	})}
	_, err = MeasureChunks(canceled, []ChunkFile{f})
	requireError(t, err, context.Canceled)
	_, err = MeasureChunks(canceled, []ChunkFile{first})
	requireError(t, err, context.Canceled)
	for _, size := range []uint64{0, 1, ChunkBytes + 1, MaxChunkSetBytes + 1, math.MaxUint64} {
		data := binary.BigEndian.AppendUint64([]byte(chunkFormat), size)
		if size == 0 {
			data = append(data, 1)
		}
		s, err := FreezeFiles("bad", [16]byte{1}, FileStop{1, []FixtureFile{{"x", 1, data}}})
		requireOK(t, err)
		if _, err = s.Chunks(); err == nil {
			t.Fatal("accepted invalid manifest", size)
		}
	}
	files, values := chunkCollection(7)
	_, plan := testChunkIndex(t, files)
	req := plan.parts[0].ChunkRequest
	if req.Digest != sha256.Sum256(values[0]) {
		t.Fatal("digest")
	}
	buf := make([]byte, 7)
	values[0][0]++
	requireError(t, plan.Read(ctx, files, req, buf), ErrReconcile)
	values[0][0]--
	files[0].ID++
	requireError(t, plan.Read(ctx, files, req, buf), ErrReconcile)
	files[0].ID--
	files[0].Content = bytes.NewReader(append(values[0], 1))
	requireError(t, plan.Read(ctx, files, req, buf), ErrReconcile)
}

// The seed index stays small while the actual data exceeds the legacy
// image limit. Exit after syncing either the next block or its receipt.
// Only the second exit can advance the resumed request.
func TestChunkProcessExit(t *testing.T) {
	const variable = "SIMM_TEST_CHUNK_SYNC"
	ctx := context.Background()
	files, values := chunkCollection(maxFixtureImage+1, 0, 19)
	_, plan := testChunkIndex(t, files)
	if plan.Bytes() <= maxFixtureImage {
		t.Fatal("small test data")
	}
	if at := os.Getenv(variable); at != "" {
		store, err := OpenChunkStore(ctx, ".", plan)
		requireOK(t, err)
		steps := 1
		if at == "receipt" {
			steps = 2
		}
		store.j.file = &crashAfterSync{store.j.file, steps}
		request, more, err := store.Next()
		requireOK(t, err)
		if !more || request.Number != 2 {
			t.Fatal(request, more)
		}
		buf := make([]byte, request.Length)
		requireOK(t, plan.Read(ctx, files, request, buf))
		t.Fatal(store.Apply(ctx, request, buf))
	}
	exe, err := os.Executable()
	requireOK(t, err)
	dir := t.TempDir()
	store, err := CreateChunkStore(ctx, dir, plan)
	requireOK(t, err)
	keep(t, store)
	requireOK(t, store.Apply(ctx, plan.parts[0].ChunkRequest, values[0][:ChunkBytes]))
	for i, at := range []string{"payload", "receipt"} {
		requireOK(t, store.Close())
		cmd := exec.Command(exe, "-test.run=^TestChunkProcessExit$")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), variable+"="+at)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 42 {
			t.Fatalf("%s child %v: %s", at, err, out)
		}
		store, err = OpenChunkStore(ctx, dir, plan)
		requireOK(t, err)
		keep(t, store)
		q, more, err := store.Next()
		requireOK(t, err)
		if !more || q.Number != 2+i {
			t.Fatalf("%s next %d", at, q.Number)
		}
	}
	requireOK(t, store.Apply(ctx, plan.parts[1].ChunkRequest, values[0][ChunkBytes:2*ChunkBytes]))
	fillChunks(t, store, files)
	requireOK(t, store.complete(ctx))
}

func TestChunkInterruptedCommit(t *testing.T) {
	ctx := context.Background()
	files, values := chunkCollection(57, 91)
	_, plan := testChunkIndex(t, files)
	for _, mode := range []string{"data", "partial", "short", "data-sync", "page", "page-torn", "page-sync"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			store, err := CreateChunkStore(ctx, dir, plan)
			requireOK(t, err)
			keep(t, store)
			requireOK(t, store.Apply(ctx, plan.parts[0].ChunkRequest, values[0]))
			f := &faultFile{journalFile: store.j.file, err: io.ErrClosedPipe}
			switch mode {
			case "data":
				f.failWrite = 1
			case "partial":
				f.failWrite = 1
				f.partial = 5
			case "short":
				f.failWrite = 1
				f.partial = 7
				f.err = nil
			case "data-sync":
				f.failSync = 1
			case "page":
				f.failWrite = 2
			case "page-torn":
				f.failWrite = 2
				f.partial = 48
			case "page-sync":
				f.failSync = 2
			}
			store.j.file = f
			last := plan.parts[1].ChunkRequest
			err = store.Apply(ctx, last, values[1])
			requireError(t, err, ErrReconcile)
			if mode == "short" {
				requireError(t, err, io.ErrShortWrite)
			} else {
				requireError(t, err, io.ErrClosedPipe)
			}
			_, _, err = store.Next()
			requireError(t, err, ErrReconcile)
			requireOK(t, store.Close())
			store, err = OpenChunkStore(ctx, dir, plan)
			if mode == "page-torn" {
				requireError(t, err, ErrReconcile)
				return
			}
			requireOK(t, err)
			keep(t, store)
			q, more, err := store.Next()
			requireOK(t, err)
			if more != (mode != "page-sync") || more && q != last {
				t.Fatal("wrong recovered receipt", q, more)
			}
			requireOK(t, store.Apply(ctx, last, values[1]))
			requireOK(t, store.complete(ctx))
		})
	}
}

func TestChunkStorageChange(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"before", "during", "final-source", "header", "longer", "shorter", "reopen", "ignored-read"} {
		t.Run(mode, func(t *testing.T) {
			files, values := chunkCollection(8)
			index, plan := testChunkIndex(t, files)
			g, r := guardedReplica(t, index, plan)
			fillChunks(t, r.Store, files)
			file := r.Store.j.file.(*os.File)
			path := file.Name()
			change := func() {
				requireOK(t, writeAt(file, []byte{values[0][0] ^ 1}, chunkHeader))
			}
			switch mode {
			case "before":
				change()
			case "header":
				requireOK(t, writeAt(file, []byte{0}, 0))
			case "longer":
				requireOK(t, writeAt(file, []byte{5}, chunkHeader+8))
			case "shorter":
				requireOK(t, file.Truncate(chunkHeader+7))
			case "reopen":
				change()
				requireOK(t, r.Store.Close())
				_, err := OpenChunkStore(ctx, filepath.Dir(path), plan)
				requireError(t, err, ErrReconcile)
				return
			case "final-source":
				original := files[0].Content
				reads := 0
				files[0].Content = chunkReadFunc(func(b []byte, off int64) (int, error) {
					if off == 0 {
						reads++
						if reads == 2 {
							change()
						}
					}
					return original.ReadAt(b, off)
				})
			}
			called := false
			err := r.Publish(ctx, g, files, func(v []ChunkFile) error {
				called = true
				if mode == "during" {
					change()
				}
				if mode == "ignored-read" {
					requireOK(t, file.Truncate(chunkHeader+1))
					_, e := v[0].Content.ReadAt(make([]byte, 8), 0)
					requireError(t, e, ErrReconcile)
					requireOK(t, writeAt(file, values[0], chunkHeader))
				}
				return nil
			})
			requireError(t, err, ErrReconcile)
			if called != (mode == "during" || mode == "final-source" || mode == "ignored-read") {
				t.Fatal("wrong validation boundary")
			}
			if _, _, err := r.Store.Next(); !errors.Is(err, ErrReconcile) {
				t.Fatal("did not retire handle", err)
			}
			requireError(t, r.Inspect(ctx, g, func([]ChunkFile) error { t.Fatal("published damaged data"); return nil }), ErrWriterPin)
		})
	}
}

// A canceled read or verification has no authority to publish. Once
// writing starts, finish both syncs even if the request is canceled.
func TestChunkCancellation(t *testing.T) {
	ctx := context.Background()
	files, values := chunkCollection(73, 29)
	index, plan := testChunkIndex(t, files)
	g, r := guardedReplica(t, index, plan)
	first := plan.parts[0].ChunkRequest
	stop, cancel := context.WithCancel(ctx)
	defer cancel()
	inputs := append([]ChunkFile(nil), files...)
	inputs[0].Content = chunkReadFunc(func(b []byte, off int64) (int, error) {
		cancel()
		return files[0].Content.ReadAt(b, off)
	})
	requireError(t, plan.Read(stop, inputs, first, make([]byte, first.Length)), context.Canceled)
	never := func([]ChunkFile) error { t.Fatal("canceled validator"); return nil }
	requireError(t, r.Publish(stop, g, files, never), context.Canceled)
	requireError(t, r.Store.Apply(stop, first, values[0]), context.Canceled)
	q, more, err := r.Store.Next()
	requireOK(t, err)
	if !more || q != first {
		t.Fatal("canceled input advanced")
	}
	committing, interrupt := context.WithCancel(ctx)
	defer interrupt()
	f := r.Store.j.file
	r.Store.j.file = cancelOnSync{f, interrupt}
	requireOK(t, r.Store.Apply(committing, q, values[0]))
	requireError(t, committing.Err(), context.Canceled)
	r.Store.j.file = f
	path := f.(*os.File).Name()
	requireOK(t, r.Store.Close())
	r.Store, err = OpenChunkStore(ctx, filepath.Dir(path), plan)
	requireOK(t, err)
	keep(t, r.Store)
	q, more, err = r.Store.Next()
	requireOK(t, err)
	if !more || q != plan.parts[1].ChunkRequest {
		t.Fatal("lost a committed receipt")
	}
	requireOK(t, r.Store.Apply(ctx, first, values[0]))
	requireOK(t, r.Store.Apply(ctx, q, values[1]))
	validating, halt := context.WithCancel(ctx)
	defer halt()
	err = r.Publish(validating, g, files, func(v []ChunkFile) error {
		halt()
		_, e := v[0].Content.ReadAt(make([]byte, 1), 0)
		requireError(t, e, context.Canceled)
		return nil // even if the validator ignores the error
	})
	requireError(t, err, context.Canceled)
	requireError(t, r.Inspect(ctx, g, never), ErrWriterPin)
	requireOK(t, r.Publish(ctx, g, files, func([]ChunkFile) error { return nil }))
}
