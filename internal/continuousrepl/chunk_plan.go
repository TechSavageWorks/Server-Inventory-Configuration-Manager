package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
)

// ChunkFile is a stopped synthetic file, never a path. Supply a stable
// bounded reader for exactly Size bytes, including for an empty file.
// Use the same sorted names and lifetime IDs as the small file fixture.
type ChunkFile struct {
	Name    string
	ID      uint64
	Size    int64
	Content io.ReaderAt
}

const (
	ChunkBytes       = 1 << 20
	MaxChunkSetBytes = 256 << 20
	chunkFormat      = "continuousrepl/chunks/v1"

	// MaxLargeChunkSetBytes applies only to explicit large inventories.
	// At most 10,240 whole blocks plus one tail per file. The compact
	// metadata still fits in the original small FileSet budget.
	MaxLargeChunkSetBytes int64 = 10 << 30
	largeChunkFormat            = "continuousrepl/large-chunks/v1"
)

// ChunkRequest identifies one block in one particular signed index.
// Number is one-based across files. File indexes the ordered inventory
// from zero. Offset is relative to that file.
type ChunkRequest struct {
	Set          [32]byte
	Number, File int
	Offset       int64
	Length       int
	Digest       [32]byte
}

type chunkPart struct {
	ChunkRequest
	start int64 // offset in the concatenated receiver payload
}

type chunkMember struct {
	Name string
	ID   uint64
	Size int64
}

func chunkBounds(large bool) (string, int64) {
	if large {
		return largeChunkFormat, MaxLargeChunkSetBytes
	}
	return chunkFormat, MaxChunkSetBytes
}

// ChunkPlan is immutable. It holds only names, sizes and block hashes.
type ChunkPlan struct {
	pin   [32]byte
	files []chunkMember
	large bool
	parts []chunkPart
	total int64
}

// SigningBytes authorizes the application data named by this index.
// The writer must independently measure and sign both the FileSet and the
// ChunkPlan. A signed small fixture containing index-shaped bytes alone
// must never authorize treating unrelated bytes as application contents.
func (p ChunkPlan) SigningBytes() []byte {
	if p.pin == [32]byte{} {
		return nil
	}
	if p.large {
		return append([]byte("continuousrepl/authorize-large-chunk-data/v1"), p.pin[:]...)
	}
	return append([]byte("continuousrepl/authorize-chunk-data/v1"), p.pin[:]...)
}

func (p ChunkPlan) Bytes() int64 { return p.total }
func (p ChunkPlan) Count() int   { return len(p.parts) }

func chunkEOF(f ChunkFile) error {
	var b [1]byte
	n, err := f.Content.ReadAt(b[:], f.Size)
	if n != 0 || err != io.EOF {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}

func chunkRead(r io.ReaderAt, b []byte, offset int64) error {
	n, err := r.ReadAt(b, offset)
	if n != len(b) || err != nil && err != io.EOF {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}

// MeasureChunks returns a compact inventory for FreezeFiles or Replace.
// The writer signs that FileSet through the ordinary guarded path. These
// are metadata bytes, never the application images. Authenticate and
// verify the actual files through ChunkReplica. Bound every size and
// identity before reading anything. No untrusted name forms a path.
func MeasureChunks(ctx context.Context, files []ChunkFile) ([]FixtureFile, error) {
	return measureChunks(ctx, files, false)
}

// MeasureLargeChunks explicitly opts into bounded 64-bit file sizes. The
// format and signature domain differ even for tiny files. Like the small
// path this reads every byte and requires an immutable stopped inventory.
func MeasureLargeChunks(ctx context.Context, files []ChunkFile) ([]FixtureFile, error) {
	return measureChunks(ctx, files, true)
}

func measureChunks(ctx context.Context, files []ChunkFile, large bool) ([]FixtureFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, ErrCheckpoint
	}
	if len(files) > maxSetFiles {
		return nil, ErrBudget
	}
	files = append([]ChunkFile(nil), files...)
	format, remaining := chunkBounds(large)
	seen := make(map[uint64]bool)
	for i, f := range files {
		if !validFileLabel(f.Name) || i > 0 && files[i-1].Name >= f.Name || f.ID == 0 || seen[f.ID] || f.Size < 0 || f.Content == nil {
			return nil, ErrCheckpoint
		}
		if f.Size > remaining {
			return nil, ErrBudget
		}
		seen[f.ID] = true
		remaining -= f.Size
	}
	out := make([]FixtureFile, 0, len(files))
	buf := make([]byte, ChunkBytes)
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entry := binary.BigEndian.AppendUint64([]byte(format), uint64(f.Size))
		for off := int64(0); off < f.Size; off += ChunkBytes {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			data := buf
			if f.Size-off < ChunkBytes {
				data = buf[:f.Size-off]
			}
			if err := chunkRead(f.Content, data, off); err != nil {
				return nil, err
			}
			digest := sha256.Sum256(data)
			entry = append(entry, digest[:]...)
		}
		if err := chunkEOF(f); err != nil {
			return nil, err
		}
		out = append(out, FixtureFile{f.Name, f.ID, entry})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Chunks decodes only the fixed metadata format. A plan alone establishes
// neither authority nor completion. Each nonempty file needs exactly
// ceil(size / ChunkBytes) digests, including one for a partial last block.
func (s FileSet) Chunks() (ChunkPlan, error) {
	return s.chunks(false)
}

// LargeChunks accepts only the explicit large format. Never try the
// larger budget as a fallback on a failed Chunks call.
func (s FileSet) LargeChunks() (ChunkPlan, error) {
	return s.chunks(true)
}

func (s FileSet) chunks(large bool) (ChunkPlan, error) {
	if s.pin == [32]byte{} || len(s.files) == 0 {
		return ChunkPlan{}, ErrCheckpoint
	}
	p := ChunkPlan{pin: s.pin, large: large}
	format, limit := chunkBounds(large)
	header := len(format) + 8
	for i, f := range s.views(s.images[1]) {
		if len(f.Data) < header || !bytes.HasPrefix(f.Data, []byte(format)) {
			return ChunkPlan{}, ErrPayload
		}
		length := binary.BigEndian.Uint64(f.Data[len(format):header])
		if length > uint64(limit-p.total) {
			return ChunkPlan{}, ErrBudget
		}
		n := int64(length)
		hashes := f.Data[header:]
		if int64(len(hashes)) != ((n+ChunkBytes-1)/ChunkBytes)*sha256.Size {
			return ChunkPlan{}, ErrPayload
		}
		p.files = append(p.files, chunkMember{f.Name, f.ID, n})
		for off := int64(0); off < n; off += ChunkBytes {
			q := ChunkRequest{Set: p.pin, Number: len(p.parts) + 1, File: i, Offset: off, Length: ChunkBytes}
			if n-off < ChunkBytes {
				q.Length = int(n - off)
			}
			copy(q.Digest[:], hashes[:sha256.Size])
			hashes = hashes[sha256.Size:]
			p.parts = append(p.parts, chunkPart{q, p.total + off})
		}
		p.total += n
	}
	return p, nil
}

func (p ChunkPlan) part(req ChunkRequest) (chunkPart, error) {
	if req.Set != p.pin {
		return chunkPart{}, ErrEpoch
	}
	if req.Number <= 0 || req.Number > len(p.parts) {
		return chunkPart{}, ErrSequence
	}
	part := p.parts[req.Number-1]
	if req != part.ChunkRequest {
		return chunkPart{}, ErrPayload
	}
	return part, nil
}

// Read verifies the exact request and stopped file against the plan
// before returning its bytes. A caller must discard dst on any error.
// Keep the entire frozen source through publication, even after a reply.
func (p ChunkPlan) Read(ctx context.Context, files []ChunkFile, req ChunkRequest, dst []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := p.part(req); err != nil {
		return err
	}
	if len(dst) != req.Length || len(files) != len(p.files) {
		return ErrPayload
	}
	f := files[req.File]
	want := p.files[req.File]
	if f.Content == nil || f.Name != want.Name || f.ID != want.ID || f.Size != want.Size {
		return ErrReconcile
	}
	if err := chunkRead(f.Content, dst, req.Offset); err != nil {
		return err
	}
	if sha256.Sum256(dst) != req.Digest {
		return ErrReconcile
	}
	if err := chunkEOF(f); err != nil {
		return err
	}
	return ctx.Err()
}
