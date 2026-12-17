package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"os"
	"runtime"
	"testing"
	"time"
)

// Construct the expected bytes independently of the writer, inventory
// and block digests. The first byte of a page is part of its position.
func checkDeltaMember(unit int64, files []ChunkFile) ([32]byte, error) {
	size, edge := 5*unit, 4*unit
	if len(files) != 1 || files[0].ID != 1 || files[0].Name != "ledger" || files[0].Size != size {
		return [32]byte{}, ErrCheckpoint
	}
	r := files[0].Content
	h := sha256.New()
	want, actual := referencePage(1), make([]byte, 65536)
	last := want[65535]
	for offset := int64(0); offset < size; offset += 65536 {
		binary.BigEndian.PutUint64(want, uint64(offset))
		want[65535] = last
		if offset == edge {
			want[0] ^= 1
		}
		if offset+65536 == edge || offset+65536 == size {
			want[65535] ^= 1
		}
		if n, e := r.ReadAt(actual, offset); e != nil || n != len(actual) || !bytes.Equal(actual, want) {
			return [32]byte{}, ErrReconcile
		}
		h.Write(actual)
	}
	// Cross each boundary in one read. The last probe straddles EOF.
	for _, at := range []int64{2 * unit, edge, size} {
		var b, expected [16]byte
		copy(expected[:8], want[65528:])
		expected[7] = last
		binary.BigEndian.PutUint64(expected[8:], uint64(at))
		if at == edge {
			expected[7] ^= 1
			expected[8] ^= 1
		}
		n, e := r.ReadAt(b[:], at-8)
		if at == size {
			expected[7] ^= 1
			if n != 8 || e != io.EOF || !bytes.Equal(b[:8], expected[:8]) {
				return [32]byte{}, ErrReconcile
			}
		} else if n != len(b) || e != nil || b != expected {
			return [32]byte{}, ErrReconcile
		}
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum, nil
}

func deltaMembers(unit int64) (before, after []ChunkFile) {
	size := 5 * unit
	f := generatedMember("ledger", 1, size, -1)
	g := f
	g.Content = chunkReadFunc(func(buf []byte, off int64) (int, error) {
		n, e := f.Content.ReadAt(buf, off)
		for _, edit := range []int64{4*unit - 1, 4 * unit, size - 1} {
			if off <= edit && edit-off < int64(n) {
				buf[edit-off] ^= 1
			}
		}
		return n, e
	})
	return []ChunkFile{f}, []ChunkFile{g}
}

func TestLargeDeltaOracle(t *testing.T) {
	const unit int64 = 1 << 20
	base, changes := deltaMembers(unit)
	_, err := checkDeltaMember(unit, base)
	requireError(t, err, ErrReconcile)
	for _, offset := range []int64{2 * unit, 4*unit - 1, 4 * unit, 5*unit - 1} {
		bad := changes[0]
		bad.Content = chunkReadFunc(func(b []byte, off int64) (int, error) {
			n, e := changes[0].Content.ReadAt(b, off)
			if off <= offset && offset-off < int64(n) {
				b[offset-off] ^= 1
			}
			return n, e
		})
		_, err = checkDeltaMember(unit, []ChunkFile{bad})
		requireError(t, err, ErrReconcile)
	}
}

// Use two complete temporary stores. Only the generated source and
// scratch buffers are windowed. Use 2 MiB per unit in CI so the edits
// at the boundary and tail fall in distinct blocks. The explicit trial
// needs over 10 GiB of private temporary space.
func TestLargeChunkDelta(t *testing.T) {
	unit := int64(2 << 20)
	switch os.Getenv("SIMM_LARGE_DELTA_GIB") {
	case "":
	case "5":
		unit = 1 << 30
	default:
		t.Fatal("expected SIMM_LARGE_DELTA_GIB to be unset or 5")
	}
	size, edge := 5*unit, 4*unit
	start := time.Now()
	ctx := context.Background()
	before, after := deltaMembers(unit)
	src := &trafficReader{ReaderAt: after[0].Content}
	after[0].Content = src
	metadata, err := MeasureLargeChunks(ctx, before)
	requireOK(t, err)
	set, err := FreezeFiles("archive", [16]byte{1}, FileStop{17, metadata})
	requireOK(t, err)
	p, err := set.LargeChunks()
	requireOK(t, err)
	t.Logf("parent measured bytes=%d elapsed=%v", size, time.Since(start))
	x := stageDelta(t, before, after, set, p)
	plan := x.next.Store.plan
	if !plan.large || plan.Bytes() != size || src.read != size {
		t.Fatal(plan.Bytes(), src.read)
	}
	for _, s := range []*ChunkStore{x.base.Store, x.next.Store} {
		info, e := s.j.file.(*os.File).Stat()
		requireOK(t, e)
		if info.Size() != size+chunkHeader {
			t.Fatal(info.Size())
		}
	}
	d, err := x.next.Delta(ctx, x.guard, x.base)
	requireOK(t, err)
	t.Logf("base verified stores=%d elapsed=%v", 2*(size+chunkHeader), time.Since(start))
	// Isolate reads and writes during Copy from eligibility, reopen scans
	// and final publication. Measure the sender's complete reads separately.
	var parent, receiver *trafficFile
	var baseRead, targetRead, targetWrite int64
	attach := func() {
		parent = &trafficFile{journalFile: x.base.Store.j.file}
		receiver = &trafficFile{journalFile: x.next.Store.j.file}
		x.base.Store.j.file, x.next.Store.j.file = parent, receiver
	}
	countIO := func() {
		if parent.written != 0 {
			t.Fatal("changed the parent")
		}
		baseRead += parent.read
		targetRead += receiver.read
		targetWrite += receiver.written
	}
	attach()
	var wire, retry, reused, reconfirmed int64
	send := fetchFrom(plan, after)
	offsets := []int64{edge - ChunkBytes, edge, edge, size - ChunkBytes}
	fetch := func(ctx context.Context, q ChunkRequest) ([]byte, error) {
		if len(offsets) == 0 || q.File != 0 || q.Offset != offsets[0] || q.Length != ChunkBytes {
			return nil, ErrSequence
		}
		raw, e := send(ctx, q)
		if e != nil {
			return nil, e
		}
		if len(offsets) == 2 {
			retry += int64(len(raw))
		}
		offsets = offsets[1:]
		wire += int64(len(raw))
		return raw, nil
	}
	var lost ChunkRequest
	var heap uint64
	for off := int64(0); off < size; off += ChunkBytes {
		q, ok, e := x.next.Store.Next()
		requireOK(t, e)
		if !ok || q.Offset != off || q.Length != ChunkBytes {
			t.Fatal(off, q)
		}
		if off == edge {
			// Lose the previous response. Partially write the next request
			// and interrupt the session before its receipt can be recorded.
			x.next.Store.j.file = &faultFile{journalFile: receiver, failWrite: 1, partial: 7, err: io.ErrShortWrite}
			_, e = d.Copy(ctx, q, fetch)
			requireError(t, e, io.ErrShortWrite)
			_, _, e = x.next.Store.Next()
			requireError(t, e, ErrReconcile)
			countIO()
			d = x.reopenDelta(t)
			attach()
			origin, e := d.Copy(ctx, lost, nil)
			requireOK(t, e)
			if origin != ChunkReconfirmed {
				t.Fatal(origin)
			}
			reconfirmed += int64(lost.Length)
			again, more, e := x.next.Store.Next()
			requireOK(t, e)
			if !more || again != q {
				t.Fatal("resumed at different block", again)
			}
		}
		origin, e := d.Copy(ctx, q, fetch)
		requireOK(t, e)
		if off == edge-ChunkBytes || off == edge || off == size-ChunkBytes {
			if origin != ChunkFetched {
				t.Fatal(q, origin)
			}
			if off == edge-ChunkBytes {
				lost = q
			}
		} else {
			if origin != ChunkReused {
				t.Fatal(q, origin)
			}
			reused += int64(q.Length)
		}
		if q.Number%128 == 0 || (off+ChunkBytes)%unit == 0 {
			var mem runtime.MemStats
			runtime.ReadMemStats(&mem)
			if mem.HeapAlloc > heap {
				heap = mem.HeapAlloc
			}
		}
		if (off+ChunkBytes)%unit == 0 {
			t.Logf("progress=%d wire=%d reused=%d elapsed=%v", off+ChunkBytes, wire, reused, time.Since(start))
		}
	}
	countIO()
	if len(offsets) != 0 || retry != ChunkBytes || wire != 4*ChunkBytes || src.read != size+wire || reconfirmed != ChunkBytes ||
		reused != size-3*ChunkBytes || baseRead != reused || targetRead != size+reconfirmed || targetWrite != size+7 {
		t.Fatalf("traffic wire=%d retry=%d sender=%d reused=%d reconfirmed=%d parent=%d receiver=%d written=%d", wire, retry, src.read, reused, reconfirmed, baseRead, targetRead, targetWrite)
	}
	var sum [32]byte
	checks := 0
	check := func(got []ChunkFile) error {
		digest, e := checkDeltaMember(unit, got)
		if e != nil {
			return e
		}
		if checks > 0 && digest != sum {
			return ErrReconcile
		}
		sum = digest
		checks++
		t.Logf("checked=%d bytes=%d hash=%x elapsed=%v", checks, size, sum, time.Since(start))
		return nil
	}
	requireOK(t, x.next.Publish(ctx, x.guard, after, check))
	at := x.point(t, 5)
	requireOK(t, x.next.Store.Close())
	requireOK(t, x.base.Store.Close())
	seedPairs{x.next.Sources, x.next.Targets}.close(t)
	x.reopen(t, at)
	pairs := filePairs(t, x.pairsDir, x.next.Index, false)
	x.next.Sources, x.next.Targets = pairs.q, pairs.d
	x.next.Store, err = OpenChunkStore(ctx, x.newDir, plan)
	requireOK(t, err)
	keep(t, x.next.Store)
	requireOK(t, x.next.Inspect(ctx, x.guard, check))
	if checks != 2 || src.read != 3*size+wire {
		t.Fatal(checks, src.read)
	}
	t.Logf("large_delta bytes=%d blocks=%d unique=%d wire=%d retry=%d reused=%d reconfirmed=%d parent_copy_read=%d target_copy_read=%d target_copy_write=%d sender_total=%d checks=%d hash=%x copy_heap_sample_max=%d elapsed_ns=%d", size, plan.Count(), wire-retry, wire, retry, reused, reconfirmed, baseRead, targetRead, targetWrite, src.read, checks, sum, heap, time.Since(start).Nanoseconds())
}
