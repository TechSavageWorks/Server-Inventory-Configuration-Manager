package continuousrepl

import (
	"context"
	"encoding/binary"
	"io"
	"os"
	"testing"
)

// Each 64 KiB page carries its absolute 64-bit position. A large fixture
// needs only the repeating body and the location of one optional change.
const generatedPage = 64 << 10

type generatedFile struct {
	size, flip int64
	body       []byte
}

func generatedMember(label string, id uint64, size, flip int64) ChunkFile {
	f := &generatedFile{size: size, flip: flip, body: make([]byte, generatedPage)}
	for i := range f.body {
		f.body[i] = byte(uint64(i)*91 + id*47 + uint64(i>>8))
	}
	return ChunkFile{label, id, size, f}
}

func (f *generatedFile) ReadAt(dst []byte, off int64) (int, error) {
	if off < 0 {
		return 0, ErrPayload
	}
	if len(dst) == 0 {
		return 0, nil
	}
	if off >= f.size {
		return 0, io.EOF
	}
	var end error
	if int64(len(dst)) > f.size-off {
		dst = dst[:f.size-off]
		end = io.EOF
	}
	n := 0
	for n < len(dst) {
		pos := off + int64(n)
		idx := pos % generatedPage
		if idx < 8 {
			var marker [8]byte
			binary.BigEndian.PutUint64(marker[:], uint64(pos-idx))
			n += copy(dst[n:], marker[idx:])
		} else {
			n += copy(dst[n:], f.body[idx:])
		}
	}
	if off <= f.flip && f.flip-off < int64(n) {
		dst[f.flip-off] ^= 1
	}
	return n, end
}

type trafficReader struct {
	io.ReaderAt
	read int64
}

func (r *trafficReader) ReadAt(buf []byte, off int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(buf, off)
	r.read += int64(n)
	return n, err
}

// Count actual I/O through the handles in the copy phase. Metadata
// includes progress pages and the one-byte exact-length probes.
type trafficFile struct {
	journalFile
	read, written, metadata int64
}

func (s *trafficFile) ReadAt(buf []byte, off int64) (int, error) {
	n, err := s.journalFile.ReadAt(buf, off)
	if off == 0 || len(buf) == 2 && err == io.EOF {
		s.metadata += int64(n)
	} else {
		s.read += int64(n)
	}
	return n, err
}
func (s *trafficFile) WriteAt(buf []byte, off int64) (int, error) {
	n, err := s.journalFile.WriteAt(buf, off)
	if off != 0 {
		s.written += int64(n)
	}
	return n, err
}

func TestChunkDeltaTraffic(t *testing.T) {
	size := int64(4 * ChunkBytes)
	if os.Getenv("SIMM_DELTA_256_MIB") == "1" {
		size = MaxChunkSetBytes
	}
	for _, retry := range []bool{false, true} {
		name := "lost-reply"
		if retry {
			name = "disconnect-and-lost-reply"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			before := []ChunkFile{generatedMember("ledger", 1, size/2, -1), generatedMember("notes", 2, size/2, -1)}
			after := []ChunkFile{before[0], generatedMember("notes", 2, size/2, size/4+17)}
			x := prepareDelta(t, before, after)
			src := &trafficFile{journalFile: x.base.Store.j.file}
			dst := &trafficFile{journalFile: x.next.Store.j.file}
			x.base.Store.j.file, x.next.Store.j.file = src, dst
			d, err := x.next.Delta(ctx, x.guard, x.base)
			requireOK(t, err)
			if src.read != size || dst.read != 0 {
				t.Fatal("initial verification", src.read, dst.read)
			}
			writer := append([]ChunkFile(nil), after...)
			var readers []*trafficReader
			for i, f := range writer {
				r := &trafficReader{ReaderAt: f.Content}
				writer[i].Content = r
				readers = append(readers, r)
			}
			send := fetchFrom(x.next.Store.plan, writer)
			var sent, retried, reused, reconfirmed int64
			fetch := func(ctx context.Context, req ChunkRequest) ([]byte, error) {
				if req.File != 1 || req.Offset != size/4 {
					return nil, ErrSequence
				}
				raw, err := send(ctx, req)
				if err != nil {
					return nil, err
				}
				if sent != 0 {
					retried += int64(len(raw))
				}
				sent += int64(len(raw))
				if retry && retried == 0 {
					return nil, io.ErrUnexpectedEOF
				}
				return raw, nil
			}
			for {
				q, ok, err := x.next.Store.Next()
				requireOK(t, err)
				if !ok {
					break
				}
				origin, err := d.Copy(ctx, q, fetch)
				if err != nil && retry && sent == ChunkBytes && retried == 0 {
					requireError(t, err, io.ErrUnexpectedEOF)
					requireError(t, x.next.Publish(ctx, x.guard, after, sameChunkFiles(after)), ErrSequence)
					origin, err = d.Copy(ctx, q, fetch)
				}
				requireOK(t, err)
				switch origin {
				case ChunkReused:
					reused += int64(q.Length)
				case ChunkFetched:
					// Lose the reply after committing. Retry from the same
					// signed request without transferring the body again.
					got, err := d.Copy(ctx, q, fetch)
					requireOK(t, err)
					if got != ChunkReconfirmed {
						t.Fatal(got)
					}
					reconfirmed += int64(q.Length)
				default:
					t.Fatal(origin)
				}
			}
			wantRetry := int64(0)
			if retry {
				wantRetry = ChunkBytes
			}
			remote := readers[0].read + readers[1].read
			if remote != sent || sent != ChunkBytes+wantRetry || retried != wantRetry || reconfirmed != ChunkBytes ||
				reused != size-ChunkBytes || src.read != size+reused || src.written != 0 ||
				dst.written != size || dst.read != size+reconfirmed {
				t.Fatalf("inconsistent traffic writer=%d sent=%d retried=%d reused=%d reconfirmed=%d parent=%+v target=%+v", remote, sent, retried, reused, reconfirmed, src, dst)
			}
			x.reopenDelta(t)
			x.publish(t, after)
			t.Logf("delta bytes=%d writer_read=%d link=%d retry_link=%d reconfirmed=%d reused=%d parent_read=%d target_read=%d target_write=%d metadata_read=%d", size, remote, sent, retried, reconfirmed, reused, src.read, dst.read, dst.written, src.metadata+dst.metadata)
		})
	}
}
