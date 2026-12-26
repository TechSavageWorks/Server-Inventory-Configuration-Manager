package continuousrepl_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Keep the exact stopped parent across subtests, including the switches
// to a new guard segment. Only the fixture's temporary directory names
// come from the caller. No application filename is used as a path here.
type stockDelta struct {
	root, dir         string
	anchor            cr.FileAnchor
	indexSig, dataSig []byte
}

func TestSQLiteIncrementalRecovery(t *testing.T) {
	rows := 16384
	switch os.Getenv("SIMM_SQLITE_DELTA_ROWS") {
	case "":
	case "393216":
		rows = 393216
	default:
		t.Fatal("expected SIMM_SQLITE_DELTA_ROWS unset or 393216")
	}
	// Two consecutive batches each add more than a block of WAL.
	// A later writer reuses the same name with a new lifetime ID.
	exerciseChunkedStock(t, rows, 128, &stockHandoffs{
		changes: &stockDelta{root: t.TempDir()},
	})
}

func (d *stockDelta) directory(t *testing.T, step int) string {
	t.Helper()
	if d == nil {
		return t.TempDir()
	}
	dir := filepath.Join(d.root, strconv.Itoa(step))
	check(t, os.Mkdir(dir, 0700))
	return dir
}

// Build the expected request order from chunked.py's stopped writer
// hashes. Do not ask the receiver or its delta plan what should be local.
type stockBlock struct {
	id     uint64
	name   string
	file   int
	offset int64
	size   int
	digest [sha256.Size]byte
}

func stockBlocks(t *testing.T, index []cr.FixtureFile) []stockBlock {
	t.Helper()
	const block = 1 << 20
	const prefix = "continuousrepl/chunks/v1"
	var list []stockBlock
	for i, f := range index {
		if len(f.Data) < len(prefix)+8 || !bytes.HasPrefix(f.Data, []byte(prefix)) {
			t.Fatal("bad writer index")
		}
		raw := f.Data[len(prefix):]
		n := binary.BigEndian.Uint64(raw)
		if n > 256*block || uint64(len(raw)-8) != (n+block-1)/block*sha256.Size {
			t.Fatal("bad writer extent")
		}
		for off := uint64(0); off < n; off += block {
			part := stockBlock{file: i, id: f.ID, name: f.Name, offset: int64(off), size: block}
			if n-off < block {
				part.size = int(n - off)
			}
			start := 8 + off/block*sha256.Size
			copy(part.digest[:], raw[start:start+sha256.Size])
			list = append(list, part)
		}
	}
	return list
}

// This private test peer serves only verified requests against the one
// signed, immutable writer plan. Return half of the first changed block
// with the original Content-Length, before the receiver can commit it.
func stockPeer(plan cr.ChunkPlan, files []cr.ChunkFile) *httptest.Server {
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q cr.ChunkRequest
		header := r.Header.Get("Fixture-Request")
		if r.Method != http.MethodPost || len(header) > 1024 || json.Unmarshal([]byte(header), &q) != nil ||
			q.Length < 1 || q.Length > cr.ChunkBytes {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		b := make([]byte, q.Length)
		if err := plan.Read(r.Context(), files, q, b); err != nil {
			http.Error(w, "writer refused request", http.StatusConflict)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		if r.URL.Path == "/short" {
			b = b[:len(b)/2]
		}
		w.Write(b)
	}))
}

type stockLink struct {
	peer    *httptest.Server
	short   bool
	calls   int
	payload int64
}

func (l *stockLink) fetch(ctx context.Context, q cr.ChunkRequest) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	path := "/complete"
	if l.short {
		path = "/short"
	}
	header, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.peer.URL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Fixture-Request", string(header))
	l.calls++
	resp, err := l.peer.Client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength != int64(q.Length) {
		return nil, fmt.Errorf("unexpected block response %d length %d", resp.StatusCode, resp.ContentLength)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(q.Length)+1))
	l.payload += int64(len(b))
	return b, err
}

// A successful SQLite recovery cannot detect every change to a stopped
// file (for example, bytes belonging to an uncommitted transaction).
// Check each original byte in unaligned reads before SQLite opens a copy.
func sameStockFiles(want, got []cr.ChunkFile) error {
	if len(got) != len(want) {
		return cr.ErrReconcile
	}
	a, b := make([]byte, 65537), make([]byte, 65537)
	for i, w := range want {
		f := got[i]
		if w.ID != f.ID || w.Name != f.Name || w.Size != f.Size {
			return cr.ErrReconcile
		}
		for off := int64(0); off < w.Size; {
			length := int64(len(a))
			if w.Size-off < length {
				length = w.Size - off
			}
			if n, e := w.Content.ReadAt(a[:length], off); int64(n) != length || e != nil {
				return errors.Join(cr.ErrReconcile, e)
			}
			if n, e := f.Content.ReadAt(b[:length], off); int64(n) != length || e != nil {
				return errors.Join(cr.ErrReconcile, e)
			}
			if !bytes.Equal(a[:length], b[:length]) {
				return cr.ErrReconcile
			}
			off += length
		}
		if n, e := f.Content.ReadAt(b[:1], w.Size); n != 0 || e != io.EOF {
			return cr.ErrReconcile
		}
	}
	return nil
}

type stockTransfer struct {
	guard    *stockGuard
	receiver *cr.ChunkReplica
	floor    cr.GuardPoint
	reopen   func(cr.GuardPoint)
	plan     cr.ChunkPlan
	writer   []cr.ChunkFile
}

// Both original signatures, the exact writer index and the complete
// previous store are required again after every interruption.
func (d *stockDelta) copy(t *testing.T, step int, dir string, x stockTransfer, before, after []cr.FixtureFile) int64 {
	t.Helper()
	ctx := context.Background()
	r := x.receiver
	store, err := cr.CreateChunkStore(ctx, dir, x.plan)
	check(t, err)
	t.Cleanup(func() { store.Close() })
	r.Store = store
	var parent cr.ChunkReplica
	bind := func(restart bool) *cr.ChunkDelta {
		t.Helper()
		if restart {
			check(t, parent.Store.Close())
			x.reopen(x.floor)
		}
		base, e := cr.RestoreFiles(x.guard.pub, d.anchor, before, d.indexSig)
		check(t, e)
		p, e := base.Chunks()
		check(t, e)
		parent = cr.ChunkReplica{Index: base, Signature: d.dataSig, Store: resumeChunks(t, d.dir, p)}
		delta, e := r.Delta(ctx, x.guard.g, parent)
		check(t, e)
		return delta
	}
	delta := bind(false)
	link := stockLink{peer: stockPeer(x.plan, x.writer)}
	defer link.peer.Close()
	local := make(map[stockBlock]bool)
	for _, p := range stockBlocks(t, before) {
		local[p] = true
	}
	blocks := stockBlocks(t, after)
	if len(blocks) != x.plan.Count() || len(blocks) == 0 {
		t.Fatal("wrong block count")
	}
	var reused, unique, short, confirmed, dbLocal, walLocal int64
	fetched := 0
	for i, p := range blocks {
		q, more, e := r.Store.Next()
		check(t, e)
		if !more || q.Number != i+1 || q.File != p.file || q.Offset != p.offset || q.Length != p.size || q.Digest != p.digest {
			t.Fatal("unexpected request", i, q)
		}
		n := int64(p.size)
		want := cr.ChunkFetched
		if local[p] {
			want = cr.ChunkReused
			reused += n
			if p.file == 0 {
				dbLocal += n
			} else {
				walLocal += n
			}
		} else {
			if fetched == 0 {
				link.short = true
				origin, e := delta.Copy(ctx, q, link.fetch)
				link.short = false
				short = n / 2
				if !errors.Is(e, io.ErrUnexpectedEOF) || origin != 0 || link.payload != short || link.calls != 1 {
					t.Fatal("unexpected interrupted fetch", origin, e, link)
				}
				delta = bind(true)
				again, pending, e := r.Store.Next()
				check(t, e)
				if !pending || again != q {
					t.Fatal("short response advanced the receiver")
				}
				never := func([]cr.ChunkFile) error { t.Fatal("released incomplete data"); return nil }
				if e := r.Publish(ctx, x.guard.g, x.writer, never); !errors.Is(e, cr.ErrSequence) {
					t.Fatal("incomplete store reached publication", e)
				}
			}
			fetched++
			unique += n
		}
		origin, e := delta.Copy(ctx, q, link.fetch)
		check(t, e)
		if origin != want || link.payload != unique+short {
			t.Fatal("wrong block source or link traffic", i, origin, want, link.payload, unique, short)
		}
		if confirmed == 0 && (origin == cr.ChunkFetched || i == len(blocks)-1) {
			// Drop one durable receipt, even on a local-only stop. The
			// exact retry must recheck the committed block without I/O
			// on the link. No fetcher is available for that retry.
			delta = bind(true)
			again, e := delta.Copy(ctx, q, nil)
			check(t, e)
			if again != cr.ChunkReconfirmed {
				t.Fatal("missing durable receipt", again)
			}
			confirmed = n
		}
	}
	calls := fetched
	if fetched > 0 {
		calls++
	}
	if _, more, e := r.Store.Next(); e != nil || more || reused+unique != x.plan.Bytes() || confirmed == 0 || link.calls != calls {
		t.Fatal("incomplete incremental copy", e, more, unique, reused, link.calls, calls)
	}
	walID := x.checkWAL(t, d.anchor.LastID, before, after, dbLocal, walLocal, unique)
	t.Logf("incremental step=%d segment=%d size=%d blocks=%d calls=%d unique=%d short=%d wire=%d db_local=%d wal_local=%d wal_id=%d reconfirmed=%d",
		step, x.guard.segment, x.plan.Bytes(), len(blocks), link.calls, unique, short, link.payload, dbLocal, walLocal, walID, confirmed)
	return link.payload
}

func (x stockTransfer) checkWAL(t *testing.T, lastID uint64, before, after []cr.FixtureFile, dbLocal, walLocal, unique int64) uint64 {
	t.Helper()
	// Writes leave the main database unchanged until checkpoint.
	// WAL growth preserves at least one full block, and a recreated
	// log cannot borrow a block from the lifetime that was removed.
	var walID uint64
	if len(after) == 2 {
		walID = after[1].ID
		if x.writer[1].Size > 0 {
			if dbLocal != x.writer[0].Size || unique == 0 ||
				len(before) == 2 && walLocal < cr.ChunkBytes ||
				len(before) == 1 && (walID <= lastID || walLocal != 0) {
				t.Fatal("wrong WAL lifetime or reuse", walID, dbLocal, walLocal, unique)
			}
		}
	} else if len(before) == 2 && len(before[1].Data) == len("continuousrepl/chunks/v1")+8 && unique != 0 {
		t.Fatal("closing an empty WAL should require no payload")
	}
	return walID
}
