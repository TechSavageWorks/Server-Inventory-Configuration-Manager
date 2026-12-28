package continuousrepl_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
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

// A single private loopback peer for this fixture only. Echoing a request
// hash lets the test detect a partial or wrong reply. It is not a production
// receipt. The writer keeps the complete stopped files throughout.
func chunkPeer(store *cr.ChunkStore) *httptest.Server {
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q cr.ChunkRequest
		header := r.Header.Get("Fixture-Request")
		if r.Method != http.MethodPost || len(header) > 1024 || json.Unmarshal([]byte(header), &q) != nil ||
			r.ContentLength < 0 || r.ContentLength > cr.ChunkBytes {
			http.Error(w, "invalid fixture request", http.StatusBadRequest)
			return
		}
		body := make([]byte, r.ContentLength)
		if _, err := io.ReadFull(r.Body, body); err != nil {
			http.Error(w, "interrupted input", http.StatusBadRequest)
			return
		}
		if err := store.Apply(r.Context(), q, body); err != nil {
			if errors.Is(err, cr.ErrPayload) {
				http.Error(w, "bad payload", http.StatusUnprocessableEntity)
			} else {
				http.Error(w, "receiver refused block", http.StatusConflict)
			}
			return
		}
		receipt := sha256.Sum256([]byte(header))
		if r.URL.Path == "/lost" {
			w.Header().Set("Content-Length", strconv.Itoa(len(receipt)+1))
		}
		w.Write(receipt[:])
	}))
}

func sendChunk(t *testing.T, srv *httptest.Server, q cr.ChunkRequest, data []byte, mode string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := json.Marshal(q)
	check(t, err)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/"+mode, bytes.NewReader(data))
	check(t, err)
	req.Header.Set("Fixture-Request", string(raw))
	resp, err := srv.Client().Do(req)
	check(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, sha256.Size+2))
	if mode == "short" {
		check(t, err)
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatal("accepted short block", resp.Status)
		}
		return
	}
	expected := sha256.Sum256(raw)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, expected[:]) {
		t.Fatal("wrong receipt", resp.Status, err)
	}
	if mode == "lost" {
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal("lost reply appeared complete", err)
		}
		return
	}
	check(t, err)
}

func resumeChunks(t *testing.T, dir string, plan cr.ChunkPlan) *cr.ChunkStore {
	t.Helper()
	s, err := cr.OpenChunkStore(context.Background(), dir, plan)
	check(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}

// Simulate an interrupted write of the next uncommitted block on a closed
// temporary receiver. Leave every confirmed byte and its receipt intact.
func partialChunk(t *testing.T, dir string, total, accepted int64) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, "chunks.bin"), os.O_RDWR, 0)
	check(t, err)
	defer f.Close()
	stat, err := f.Stat()
	check(t, err)
	if total <= accepted || stat.Size() <= total {
		t.Fatal("no uncommitted suffix")
	}
	n := int64(4093)
	if n > total-accepted {
		n = total - accepted
	}
	written, err := f.WriteAt(bytes.Repeat([]byte{0xa5}, int(n)), stat.Size()-total+accepted)
	check(t, err)
	if int64(written) != n {
		t.Fatal("short simulated damage")
	}
	check(t, f.Sync())
}

// Interrupt the middle request, then lose the reply after successful
// application. Reopen with partial data in the following block. The exact
// retry must succeed before the sender moves on.
func transferChunks(t *testing.T, dir string, plan cr.ChunkPlan, files []cr.ChunkFile, onDisconnect func(int)) (*cr.ChunkStore, int64) {
	t.Helper()
	ctx := context.Background()
	store, err := cr.CreateChunkStore(ctx, dir, plan)
	check(t, err)
	initial := store
	t.Cleanup(func() { initial.Close() })
	srv := chunkPeer(store)
	defer func() { srv.Close() }()
	buf := make([]byte, cr.ChunkBytes)
	var attempted, accepted int64
	interrupted := false
	for i := 1; i <= plan.Count(); i++ {
		q, more, err := store.Next()
		check(t, err)
		if !more || q.Number != i {
			t.Fatal("request order", i, q.Number)
		}
		b := buf[:q.Length]
		check(t, plan.Read(ctx, files, q, b))
		if i == plan.Count()/2 {
			sendChunk(t, srv, q, b[:len(b)/2], "short")
			attempted += int64(len(b) / 2)
			repeat, more, err := store.Next()
			check(t, err)
			if !more || repeat != q {
				t.Fatal("short request advanced the receiver")
			}
			sendChunk(t, srv, q, b, "lost")
			attempted += int64(q.Length)
			srv.Close()
			check(t, store.Close())
			partialChunk(t, dir, plan.Bytes(), accepted+int64(q.Length))
			if onDisconnect != nil {
				onDisconnect(i + 1)
			}
			store = resumeChunks(t, dir, plan)
			next, more, err := store.Next()
			check(t, err)
			if !more || next.Number != i+1 {
				t.Fatal("missing committed block after reopen")
			}
			srv = chunkPeer(store)
			interrupted = true
		}
		sendChunk(t, srv, q, b, "normal")
		attempted += int64(q.Length)
		accepted += int64(q.Length)
	}
	if _, more, e := store.Next(); e != nil || more || !interrupted || accepted != plan.Bytes() {
		t.Fatal("incomplete interrupted transfer", accepted, plan.Bytes(), e)
	}
	return store, attempted
}
