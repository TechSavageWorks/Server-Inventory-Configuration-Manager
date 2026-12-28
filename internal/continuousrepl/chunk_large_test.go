package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLargeChunkBounds(t *testing.T) {
	ctx := context.Background()
	never := chunkReadFunc(func([]byte, int64) (int, error) { t.Fatal("read invalid inventory"); return 0, nil })
	first := ChunkFile{"a", 1, 1, never}
	for _, size := range []int64{MaxLargeChunkSetBytes, MaxLargeChunkSetBytes + 1, math.MaxInt64} {
		_, err := MeasureLargeChunks(ctx, []ChunkFile{first, {"b", 2, size, never}})
		requireError(t, err, ErrBudget)
	}
	_, err := MeasureChunks(ctx, []ChunkFile{first, {"b", 2, MaxChunkSetBytes, never}})
	requireError(t, err, ErrBudget)
	if MaxChunkSetBytes != 256<<20 || maxFixtureImage != 8<<20 {
		t.Fatal("small budgets changed")
	}
	bad := func(format string, size uint64, digests int) FileSet {
		data := binary.BigEndian.AppendUint64([]byte(format), size)
		f := FixtureFile{"a", 1, append(data, make([]byte, sha256.Size*digests)...)}
		s, e := FreezeFiles("invalid", [16]byte{1}, FileStop{0, []FixtureFile{f}})
		requireOK(t, e)
		return s
	}
	for _, n := range []uint64{uint64(MaxLargeChunkSetBytes) + 1, math.MaxUint64} {
		_, err := bad(largeChunkFormat, n, 0).LargeChunks()
		requireError(t, err, ErrBudget)
	}
	_, err = bad(chunkFormat, MaxChunkSetBytes+1, 257).Chunks()
	requireError(t, err, ErrBudget)
	_, err = bad(largeChunkFormat, uint64(MaxLargeChunkSetBytes), 10239).LargeChunks()
	requireError(t, err, ErrPayload)
	p, err := bad(largeChunkFormat, uint64(MaxLargeChunkSetBytes), 10240).LargeChunks()
	requireOK(t, err)
	for i, part := range p.parts {
		want := int64(i) * ChunkBytes
		if part.Offset != want || part.start != want || part.Length != ChunkBytes {
			t.Fatal(i, part)
		}
	}
	if p.Bytes() != MaxLargeChunkSetBytes || p.Count() != 10240 {
		t.Fatal(p.Bytes(), p.Count())
	}
}

func TestLargeChunkFormatSeparation(t *testing.T) {
	ctx := context.Background()
	files, _ := chunkCollection(7, 13)
	normal, p := testChunkIndex(t, files)
	m, err := MeasureLargeChunks(ctx, files)
	requireOK(t, err)
	wide, err := FreezeFiles("archive", [16]byte{1}, FileStop{17, m})
	requireOK(t, err)
	q, err := wide.LargeChunks()
	requireOK(t, err)
	if q.pin == p.pin || bytes.Equal(p.SigningBytes(), q.SigningBytes()) {
		t.Fatal("equivalent formats")
	}
	_, err = wide.Chunks()
	requireError(t, err, ErrPayload)
	_, err = normal.LargeChunks()
	requireError(t, err, ErrPayload)
	m[1] = normal.views(normal.images[1])[1]
	mixed, err := FreezeFiles("archive", [16]byte{1}, FileStop{17, m})
	requireOK(t, err)
	_, err = mixed.LargeChunks()
	requireError(t, err, ErrPayload)
	_, err = mixed.Chunks()
	requireError(t, err, ErrPayload)
	x := guardForIndex(t, wide)
	g := x.guard
	requireOK(t, g.Stage(ctx, wide, x.original.q, x.original.d))
	s, err := CreateChunkStore(ctx, t.TempDir(), q)
	requireOK(t, err)
	keep(t, s)
	r := ChunkReplica{wide, ed25519.Sign(x.writer, q.SigningBytes()), x.original.q, x.original.d, s}
	fillChunks(t, r.Store, files)
	// Sign the exact same pin with the same writer, but in the old domain.
	wrong := r
	other := q
	other.large = false
	wrong.Signature = ed25519.Sign(x.writer, other.SigningBytes())
	requireError(t, wrong.Publish(ctx, g, files, sameChunkFiles(files)), ErrWriterPin)
	requireOK(t, r.Publish(ctx, g, files, sameChunkFiles(files)))
	path := filepath.Dir(r.Store.j.file.(*os.File).Name())
	requireOK(t, r.Store.Close())
	_, err = OpenChunkStore(ctx, path, p)
	requireError(t, err, ErrReconcile)
}

func referencePage(id uint64) []byte {
	expected := make([]byte, 65536)
	for hi := 0; hi < 256; hi++ {
		value := byte(47*id + uint64(hi))
		for lo := 0; lo < 256; lo++ {
			expected[hi*256+lo] = value
			value += 91
		}
	}
	return expected
}

// Independently construct each expected page, without using generatedFile,
// the sender's reader, block hashes, or the receiver's metadata as truth.
// Hash the concatenated payload as a second, reproducible whole-set check.
func verifyGenerated(total int64, files []ChunkFile) ([32]byte, error) {
	h := sha256.New()
	names := []string{"accounts", "empty", "transactions"}
	sizes := []int64{total - ChunkBytes - 13, 0, ChunkBytes + 13}
	if len(files) != len(names) {
		return [32]byte{}, ErrCheckpoint
	}
	buf := make([]byte, 65536)
	for i, f := range files {
		id := uint64(i + 1)
		if f.Name != names[i] || f.ID != id || f.Size != sizes[i] {
			return [32]byte{}, ErrCheckpoint
		}
		expected := referencePage(id)
		for off := int64(0); off < f.Size; off += 65536 {
			n := int64(len(buf))
			if f.Size-off < n {
				n = f.Size - off
			}
			binary.BigEndian.PutUint64(expected, uint64(off))
			got, e := f.Content.ReadAt(buf[:n], off)
			if e != nil || int64(got) != n || !bytes.Equal(buf[:n], expected[:n]) {
				return [32]byte{}, ErrReconcile
			}
			h.Write(buf[:n])
		}
		if n, e := f.Content.ReadAt(buf[:1], f.Size); n != 0 || e != io.EOF {
			return [32]byte{}, ErrReconcile
		}
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum, nil
}

func TestLargeChunkIndependentCheck(t *testing.T) {
	const total = 3*ChunkBytes + 43
	files := []ChunkFile{generatedMember("accounts", 1, total-ChunkBytes-13, -1), generatedMember("empty", 2, 0, -1), generatedMember("transactions", 3, ChunkBytes+13, -1)}
	_, err := verifyGenerated(total, files)
	requireOK(t, err)
	for _, off := range []int64{0, 65535, 65536, ChunkBytes + 2, files[0].Size - 1} {
		files[0] = generatedMember("accounts", 1, files[0].Size, off)
		_, err = verifyGenerated(total, files)
		requireError(t, err, ErrReconcile)
	}
}

func TestLargeChunkTransfer(t *testing.T) {
	// Standard CI exercises the full protocol with a small inventory.
	// Opt in explicitly for one large set per invocation and allow the
	// entire receiver plus working space under the private temp directory.
	total := int64(3*ChunkBytes + 43)
	switch os.Getenv("SIMM_LARGE_CHUNK_GIB") {
	case "":
	case "1":
		total = 1 << 30
	case "4":
		total = 4 << 30
	case "10":
		total = 10 << 30
	default:
		t.Fatal("expected SIMM_LARGE_CHUNK_GIB to be unset, 1, 4 or 10")
	}
	start := time.Now()
	ctx := context.Background()
	files := []ChunkFile{generatedMember("accounts", 1, total-ChunkBytes-13, -1), generatedMember("empty", 2, 0, -1), generatedMember("transactions", 3, ChunkBytes+13, -1)}
	m, err := MeasureLargeChunks(ctx, files)
	requireOK(t, err)
	index, err := FreezeFiles("scale", [16]byte{9}, FileStop{11, m})
	requireOK(t, err)
	p, err := index.LargeChunks()
	requireOK(t, err)
	if p.Bytes() != total {
		t.Fatal(p.Bytes())
	}
	g, r := guardedReplica(t, index, p)
	path := r.Store.j.file.(*os.File).Name()
	info, err := os.Stat(path)
	requireOK(t, err)
	if info.Size() != total+chunkHeader {
		t.Fatal(info.Size())
	}
	reopen := func() {
		t.Helper()
		requireOK(t, r.Store.Close())
		r.Store, err = OpenChunkStore(ctx, filepath.Dir(path), p)
		requireOK(t, err)
		keep(t, r.Store)
	}
	var heap uint64
	sample := func() {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		if heap < m.HeapAlloc {
			heap = m.HeapAlloc
		}
	}
	sample()
	t.Logf("measured bytes=%d blocks=%d signed_pin=%x elapsed=%v", total, p.Count(), index.pin, time.Since(start))
	data := make([]byte, ChunkBytes)
	var moved int64
	for i, part := range p.parts {
		q, ok, e := r.Store.Next()
		requireOK(t, e)
		if !ok || q != part.ChunkRequest || part.start != moved {
			t.Fatal(i, moved, q)
		}
		buf := data[:q.Length]
		requireOK(t, p.Read(ctx, files, q, buf))
		if i == p.Count()/2 {
			// Write a short prefix without committing a receipt. A
			// fresh opener must still require the entire request.
			requireOK(t, writeAt(r.Store.j.file, buf[:7], chunkHeader+moved))
			requireOK(t, r.Store.j.file.Sync())
			reopen()
			next, ok, e := r.Store.Next()
			requireOK(t, e)
			if !ok || next != q {
				t.Fatal("resumed at different block", next)
			}
		}
		requireOK(t, r.Store.Apply(ctx, q, buf))
		moved += int64(q.Length)
		if i%128 == 0 {
			sample()
		}
		if moved%(1<<30) == 0 || moved == total {
			t.Logf("received bytes=%d block=%d heap_sample_max=%d elapsed=%v", moved, q.Number, heap, time.Since(start))
		}
	}
	if moved != total {
		t.Fatal(moved)
	}
	var sum [32]byte
	checks := 0
	check := func(got []ChunkFile) error {
		digest, e := verifyGenerated(total, got)
		if e != nil {
			return e
		}
		if checks > 0 && digest != sum {
			return ErrReconcile
		}
		sum = digest
		// Cross a block and page boundary on both sides of 2 and 4 GiB.
		for _, b := range []int64{2 << 30, 4 << 30} {
			if b+8 > got[0].Size {
				continue
			}
			var v [16]byte
			n, e := got[0].Content.ReadAt(v[:], b-8)
			if e != nil || n != len(v) || binary.BigEndian.Uint64(v[8:]) != uint64(b) {
				return ErrReconcile
			}
		}
		checks++
		sample()
		t.Logf("full_check=%d bytes=%d hash=%x elapsed=%v", checks, total, sum, time.Since(start))
		return nil
	}
	requireOK(t, r.Publish(ctx, g, files, check))
	reopen()
	requireOK(t, r.Inspect(ctx, g, check))
	if checks != 2 {
		t.Fatal(checks)
	}
	sample()
	t.Logf("scale bytes=%d blocks=%d receiver_bytes=%d wire_bytes=%d staged_prefix=7 checks=%d hash=%x heap_sample_max=%d elapsed_ns=%d", total, p.Count(), info.Size(), moved, checks, sum, heap, time.Since(start).Nanoseconds())
}
