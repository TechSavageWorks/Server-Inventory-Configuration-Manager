package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Alter exactly one byte of one read without changing the stored file.
// Both pre-validation and post-validation full reads still match the index.
type faultyChunkRead struct {
	journalFile
	offset int64
	armed  bool
}

func (f *faultyChunkRead) ReadAt(b []byte, off int64) (int, error) {
	n, e := f.journalFile.ReadAt(b, off)
	if f.armed && off <= f.offset && f.offset-off < int64(n) {
		b[f.offset-off] ^= 0x80
		f.armed = false
	}
	return n, e
}

func TestChunkTransientValidationRead(t *testing.T) {
	ctx := context.Background()
	files, values := chunkCollection(3, 0, ChunkBytes+21, 79)
	index, plan := testChunkIndex(t, files)
	g, r := guardedReplica(t, index, plan)
	fillChunks(t, r.Store, files)
	f := r.Store.j.file.(*os.File)
	path := f.Name()
	bad := &faultyChunkRead{journalFile: f, offset: chunkHeader + 3 + ChunkBytes + 1}
	r.Store.j.file = bad

	// Read across the block boundary. The application expects a value
	// different from the signed bytes. A transient fault must never make
	// this stopped state appear to satisfy the application invariant.
	const off = ChunkBytes - 3
	wrong := bytes.Clone(values[2][off : off+8])
	wrong[4] ^= 0x80
	var delivered bool
	err := r.Publish(ctx, g, files, func(v []ChunkFile) error {
		bad.armed = true
		var dst [8]byte
		n, e := v[2].Content.ReadAt(dst[:], off)
		if e != nil {
			return e
		}
		if n != len(dst) || !bytes.Equal(dst[:], wrong) {
			return ErrPayload
		}
		delivered = true
		return nil
	})
	if err == nil || delivered {
		t.Fatal("transient read authorized the wrong application value", err)
	}
	if bad.armed || !errors.Is(err, ErrReconcile) {
		t.Fatal("did not detect altered block", err)
	}
	if _, _, e := r.Store.Next(); !errors.Is(e, ErrReconcile) {
		t.Fatal("did not retire uncertain handle", e)
	}
	requireError(t, r.Inspect(ctx, g, func([]ChunkFile) error { t.Fatal("already current"); return nil }), ErrWriterPin)
	requireOK(t, r.Store.Close())
	r.Store, err = OpenChunkStore(ctx, filepath.Dir(path), plan)
	requireOK(t, err)
	keep(t, r.Store)
	requireOK(t, r.Publish(ctx, g, files, func(v []ChunkFile) error {
		var b [8]byte
		for _, i := range []int{2, 3, 2} {
			start := int64(0)
			if i == 2 {
				start = off
			}
			n, e := v[i].Content.ReadAt(b[:], start)
			if e != nil || n != len(b) || !bytes.Equal(b[:], values[i][start:start+8]) {
				return io.ErrUnexpectedEOF
			}
		}
		return nil
	}))
}
