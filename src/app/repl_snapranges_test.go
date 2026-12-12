package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func replSparseTestRanges(values ...int64) []byte {
	b := make([]byte, 8*len(values))
	for i, value := range values {
		binary.LittleEndian.PutUint64(b[i*8:], uint64(value))
	}
	return b
}

func TestSnapSparseConservativeRanges(t *testing.T) {
	const size = 5*replSnapChunk + 39
	f := bytes.NewReader(nil)
	for _, bad := range [][]byte{
		{5}, replSparseTestRanges(-1, 1), replSparseTestRanges(0, 0),
		replSparseTestRanges(0, 20, 12, 5), replSparseTestRanges(size, 1),
		replSparseTestRanges(1, 1<<63-1),
	} {
		if replCheckedAllocation(f, size, bad) != nil {
			t.Fatalf("unsafe range accepted: %x", bad)
		}
	}
	m := replCheckedAllocation(f, size, replSparseTestRanges(replSnapChunk-1, 2, 4*replSnapChunk, 1))
	for i, want := range []bool{false, false, true, true, false, false} {
		skip, err := m.skip(int64(i) * replSnapChunk)
		if err != nil || skip != want {
			t.Fatalf("at chunk %d: skip=%v err=%v", i, skip, err)
		}
	}
	if pos, _ := f.Seek(0, io.SeekCurrent); pos != 4*replSnapChunk {
		t.Fatalf("seek after skipped chunks = %d", pos)
	}
}

func TestSnapSparseTransferMatchesOrdinaryRead(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "sparse")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt([]byte{9}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte{8}, 3*replSnapChunk+5); err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	old := replSnapAllocation
	defer func() { replSnapAllocation = old }()
	// First hole matches the destination. Second one must overwrite old data.
	hashes := make([]byte, sha256.Size*4)
	zero := sha256.Sum256(make([]byte, replSnapChunk))
	copy(hashes[sha256.Size:], zero[:])
	for _, start := range []int64{0, replSnapChunk} {
		stream := func(sparse bool) []byte {
			if _, err := f.Seek(start, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			replSnapAllocation = nil
			if sparse {
				replSnapAllocation = func(file *os.File, st os.FileInfo) *replSparseMap {
					return replCheckedAllocation(file, st.Size(), replSparseTestRanges(0, 1, 3*replSnapChunk+5, 4096))
				}
			}
			rec := httptest.NewRecorder()
			base := int(start / replSnapChunk)
			replSnapStreamAt(rec, f, info, start, base, hashes[base*sha256.Size:], true)
			return rec.Body.Bytes()
		}
		if !bytes.Equal(stream(false), stream(true)) {
			t.Fatalf("sparse response differs from full read at %d", start)
		}
	}
}

func TestSnapHashCheckpointAppendAndRecovery(t *testing.T) {
	var log vsPrefixLog
	path := filepath.Join(t.TempDir(), "file.part.json")
	hashes := bytes.Repeat([]byte{1}, vsInlinePrefix+2*sha256.Size)
	hashes[len(hashes)-1] = 44
	save := func(n int) vsSnapPartial {
		p := vsSnapPartial{Offset: int64(n/sha256.Size) * replSnapChunk}
		if !log.save(path, &p, hashes[:n]) || !bytes.Equal(p.prefix(path), hashes[:n]) {
			t.Fatalf("failed round trip at %d bytes", n)
		}
		return p
	}
	if p := save(vsInlinePrefix); p.Hashes == "" || p.PrefixDigest != "" {
		t.Fatal("expected small inline checkpoint")
	}
	old := save(len(hashes) - sha256.Size)
	current := save(len(hashes))
	if old.PrefixDigest == "" || current.Hashes != "" || !bytes.Equal(old.prefix(path), hashes[:len(hashes)-sha256.Size]) {
		t.Fatal("uncommitted tail invalidated last good checkpoint")
	}
	if err := os.Truncate(path+".sha256", int64(len(hashes)-1)); err != nil || current.prefix(path) != nil {
		t.Fatalf("truncated prefix accepted (%v)", err)
	}
	hashes[0]++
	if err := os.WriteFile(path+".sha256", hashes, 0600); err != nil || current.prefix(path) != nil {
		t.Fatalf("corrupt prefix accepted (%v)", err)
	}
}
