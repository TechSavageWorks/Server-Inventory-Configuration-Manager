package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// snapFake serves files of a folder as if it were a shadow copy, through the
// agent's own stream code.
type snapFake struct {
	root  string
	sent  int64
	opens int
}

func (f *snapFake) SnapOpen(ctx context.Context, drive string) (string, error) {
	f.opens++
	return "s1", nil
}
func (f *snapFake) SnapClose(ctx context.Context, id string) error { return nil }
func (f *snapFake) SnapLinks(ctx context.Context, id string) ([]replSnapLink, error) {
	return replScanSnapLinks(ctx, f.root)
}
func (f *snapFake) SnapFile(ctx context.Context, id, rel string, hashes []byte, apply func(int64, []byte) error) (int64, time.Time, error) {
	file, err := os.Open(replSnapJoin(f.root, rel))
	if err != nil {
		return 0, time.Time{}, errReplSnapGone
	}
	defer file.Close()
	info, _ := file.Stat()
	recorder := httptest.NewRecorder()
	replSnapStream(recorder, file, info, hashes, true)
	size, modified, err := replSnapReadStream(recorder.Result(), func(offset int64, data []byte) error {
		f.sent += int64(len(data))
		return apply(offset, data)
	})
	return size, modified, err
}

func TestInUseFilesAreCopiedFromAShadowCopyAndOnlyChangesTravel(t *testing.T) {
	source, dest, cache := t.TempDir(), t.TempDir(), t.TempDir()
	data := bytes.Repeat([]byte("database page "), (3*replSnapChunk)/14+100)
	os.MkdirAll(filepath.Join(source, "SQL"), 0700)
	os.WriteFile(filepath.Join(source, "SQL", "app.mdf"), data, 0600)
	log := robocopyLog(`D:\SQL\app.mdf`, `D:\SQL\gone.ldf`)
	inUse := vsInUsePaths(log, `D:\`)
	if len(inUse) != 2 || inUse[0] != `SQL\app.mdf` {
		t.Fatalf("in-use files = %v", inUse)
	}
	fake := &snapFake{root: source}
	result := vsSnapCopy(context.Background(), fake, "D", dest, cache, inUse, func(string) {})
	if result.Err != nil || len(result.Copied) != 1 || len(result.Gone) != 1 || !vsSnapCovered(inUse, result) {
		t.Fatalf("first copy: %+v", result)
	}
	got, _ := os.ReadFile(filepath.Join(dest, "SQL", "app.mdf"))
	if !bytes.Equal(got, data) {
		t.Fatal("the copy differs from the source")
	}
	// One page changes: only its chunk travels the second time.
	data[replSnapChunk+10] ^= 0xff
	os.WriteFile(filepath.Join(source, "SQL", "app.mdf"), data[:len(data)-50], 0600)
	fake.sent = 0
	result = vsSnapCopy(context.Background(), fake, "D", dest, cache, []string{`SQL\app.mdf`}, func(string) {})
	got, _ = os.ReadFile(filepath.Join(dest, "SQL", "app.mdf"))
	if !bytes.Equal(got, data[:len(data)-50]) || len(result.Copied) != 1 {
		t.Fatalf("second copy differs: %+v", result)
	}
	if fake.sent > 2*replSnapChunk {
		t.Fatalf("second copy sent %d bytes, want only the changed chunks", fake.sent)
	}
	if list := vsSnapList([]string{`SQL\app.mdf`}, nil, vsSnapResult{Gone: []string{`SQL\gone.ldf`}}); len(list) != 1 {
		t.Fatalf("kept list = %v", list)
	}
	for _, bad := range []string{`..\x`, `C:\x`, `a\*.mdf`, `\\server\share`} {
		if _, err := replSnapRelPath(bad); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
}

func robocopyLog(paths ...string) string {
	out := ""
	for _, p := range paths {
		out += "2026/12/08 20:40:01 ERROR 32 (0x00000020) Copying File " + p + "\r\nThe process cannot access the file because it is being used by another process.\r\n"
	}
	return out
}

func TestShadowCopyOfInUseFilesReportsItsProgress(t *testing.T) {
	source, dest, cache := t.TempDir(), t.TempDir(), t.TempDir()
	data := bytes.Repeat([]byte("x"), 2*replSnapChunk+7)
	os.WriteFile(filepath.Join(source, "a.mdf"), data, 0600)
	os.WriteFile(filepath.Join(source, "b.ldf"), data[:10], 0600)
	var seen []vsSnapProgress
	result := vsSnapCopyProgress(context.Background(), &snapFake{root: source}, "D", dest, cache, []string{"a.mdf", "b.ldf"}, func(string) {}, func(p vsSnapProgress) { seen = append(seen, p) })
	if len(result.Copied) != 2 || len(seen) < 2 {
		t.Fatalf("copied %v, progress %+v", result.Copied, seen)
	}
	last := seen[len(seen)-1]
	if seen[0].File != 1 || seen[0].Files != 2 || last.File != 2 || last.Name != "b.ldf" || last.Sent > int64(len(data))+10 || last.Sent < int64(len(data)) {
		t.Fatalf("progress = %+v", seen)
	}
}

// A file that barely changed is still counted as it is read, not only by
// the chunks that differ, so its speed is the read speed.
func TestUnchangedChunksCountAsReadProgress(t *testing.T) {
	source, dest, cache := t.TempDir(), t.TempDir(), t.TempDir()
	data := bytes.Repeat([]byte("log record "), (20*replSnapChunk)/11)
	os.WriteFile(filepath.Join(source, "P_ROD_log.ldf"), data, 0600)
	fake := &snapFake{root: source}
	if r := vsSnapCopy(context.Background(), fake, "D", dest, cache, []string{"P_ROD_log.ldf"}, func(string) {}); r.Err != nil {
		t.Fatal(r.Err)
	}
	data[5*replSnapChunk] ^= 1
	os.WriteFile(filepath.Join(source, "P_ROD_log.ldf"), data, 0600)
	fake.sent = 0
	var read int64
	sent, err := vsSnapCopyFileProgress(context.Background(), fake, "s1", "P_ROD_log.ldf", filepath.Join(dest, "P_ROD_log.ldf"), cache, func(n int64) { read += n })
	if err != nil || sent != replSnapChunk || fake.sent != replSnapChunk {
		t.Fatalf("sent %d (fake %d), err %v", sent, fake.sent, err)
	}
	if read != int64(len(data)) {
		t.Fatalf("progress counted %d of %d bytes", read, len(data))
	}
	got, _ := os.ReadFile(filepath.Join(dest, "P_ROD_log.ldf"))
	if !bytes.Equal(got, data) {
		t.Fatal("the copy differs from the source")
	}
}

// An agent sends skip frames only to a console that asks for them: older
// consoles refuse them as a bad chunk.
func TestSnapStreamSendsSkipFramesOnlyWhenAsked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	data := bytes.Repeat([]byte{7}, replSnapChunk)
	os.WriteFile(path, data, 0600)
	sum := sha256.Sum256(data)
	for _, skips := range []bool{false, true} {
		file, _ := os.Open(path)
		info, _ := file.Stat()
		recorder := httptest.NewRecorder()
		replSnapStream(recorder, file, info, sum[:], skips)
		file.Close()
		body := recorder.Body.Bytes()
		found := false
		for i := 0; i+12 <= len(body); i += 12 {
			if binary.BigEndian.Uint64(body[i:i+8]) == replSnapSkip {
				found = true
			}
		}
		if found != skips {
			t.Fatalf("skips=%v: skip frame sent=%v", skips, found)
		}
	}
}

type trackingSourceFile struct {
	*os.File
	offset    int64
	stopAfter int64
	read      int64
	onReadAt  func(off int64, n int)
}

func (f *trackingSourceFile) Seek(offset int64, whence int) (int64, error) {
	pos, err := f.File.Seek(offset, whence)
	if err == nil {
		f.offset = pos
	}
	return pos, err
}

func (f *trackingSourceFile) Read(p []byte) (int, error) {
	if f.stopAfter > 0 && f.read >= f.stopAfter {
		return 0, errors.New("injected stream interruption")
	}
	want := len(p)
	if f.stopAfter > 0 && f.read+int64(want) > f.stopAfter {
		want = int(f.stopAfter - f.read)
	}
	n, err := f.File.Read(p[:want])
	if n > 0 {
		if f.onReadAt != nil {
			f.onReadAt(f.offset, n)
		}
		f.offset += int64(n)
		f.read += int64(n)
	}
	return n, err
}

func TestInUseFileCopyResumesFromConfirmedOffsetWithoutRereadingEarlierChunks(t *testing.T) {
	source, destDir, cache := t.TempDir(), t.TempDir(), t.TempDir()
	const totalChunks = 5
	data := make([]byte, totalChunks*replSnapChunk)
	for i := range data {
		data[i] = byte((i/replSnapChunk)*31 + i%251)
	}
	srcDir := filepath.Join(source, "MSSQL")
	if err := os.MkdirAll(srcDir, 0700); err != nil {
		t.Fatal(err)
	}
	srcPath := filepath.Join(srcDir, "P_ROD_log.ldf")
	if err := os.WriteFile(srcPath, data, 0600); err != nil {
		t.Fatal(err)
	}

	prevOpener := replSnapOpener
	replSnapOpener = func(drive string) (string, func(), error) { return source, func() {}, nil }
	t.Cleanup(func() { replSnapOpener = prevOpener })

	var mu sync.Mutex
	var stopAfter atomic.Int64
	var minReadOffset atomic.Int64
	var readBytes atomic.Int64
	var snapReqs []replSnapRequest
	prevOpenFile := replSnapOpenFile
	replSnapOpenFile = func(path string) (replSnapSourceFile, os.FileInfo, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, nil, err
		}
		info, err := f.Stat()
		if err != nil || info.IsDir() {
			f.Close()
			if err == nil {
				err = errors.New("not a file")
			}
			return nil, nil, err
		}
		tf := &trackingSourceFile{
			File:      f,
			stopAfter: stopAfter.Load(),
			onReadAt: func(off int64, n int) {
				readBytes.Add(int64(n))
				for {
					cur := minReadOffset.Load()
					if cur >= 0 && cur <= off {
						break
					}
					if minReadOffset.CompareAndSwap(cur, off) {
						break
					}
				}
			},
		}
		return tf, info, nil
	}
	t.Cleanup(func() { replSnapOpenFile = prevOpenFile })

	var destHashOffsets []int64
	prevHashFrom := vsHashFileFromFn
	vsHashFileFromFn = func(file *os.File, offset int64) ([]byte, error) {
		destHashOffsets = append(destHashOffsets, offset)
		return prevHashFrom(file, offset)
	}
	t.Cleanup(func() { vsHashFileFromFn = prevHashFrom })

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := strings.TrimPrefix(r.URL.Path, replAgentPath)
		if action == "snapfile" {
			raw, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(raw))
			var req replSnapRequest
			if json.Unmarshal(raw, &req) == nil {
				mu.Lock()
				snapReqs = append(snapReqs, req)
				mu.Unlock()
			}
		}
		if !replServeSnap(w, r, action) {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	client := &replAgentClient{address: u.Host, key: "test-key", client: srv.Client()}

	ctx := context.Background()
	snapID, err := client.SnapOpen(ctx, "D")
	if err != nil {
		t.Fatal(err)
	}
	defer client.SnapClose(ctx, snapID)

	const cutAt = int64(3 * replSnapChunk)
	dest := filepath.Join(destDir, "P_ROD_log.ldf")

	// Call 1: interrupt after 3 confirmed chunks (12 MiB).
	stopAfter.Store(cutAt)
	minReadOffset.Store(-1)
	sent1, err := vsSnapCopyFile(ctx, client, snapID, `MSSQL\P_ROD_log.ldf`, dest, cache)
	if err == nil {
		t.Fatal("expected mid-file interruption error on first call")
	}
	if sent1 != cutAt {
		t.Fatalf("first call sent %d bytes, want %d", sent1, cutAt)
	}
	partPath := vsSnapPartFile(cache, dest)
	rawPart, err := os.ReadFile(partPath)
	if err != nil {
		t.Fatalf("partial checkpoint missing after stop: %v", err)
	}
	var partial vsSnapPartial
	if err := json.Unmarshal(rawPart, &partial); err != nil || partial.Offset != cutAt {
		t.Fatalf("partial checkpoint = %s, want offset %d", rawPart, cutAt)
	}

	// Call 2: resume cleanly; neither source nor destination should re-read [0..12 MiB).
	stopAfter.Store(0)
	minReadOffset.Store(-1)
	readBytes.Store(0)
	destHashOffsets = nil
	sent2, err := vsSnapCopyFile(ctx, client, snapID, `MSSQL\P_ROD_log.ldf`, dest, cache)
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	wantRemain := int64(len(data)) - cutAt
	if sent2 != wantRemain {
		t.Fatalf("resume sent %d bytes, want only remaining %d", sent2, wantRemain)
	}
	if minReadOffset.Load() < cutAt || readBytes.Load() != wantRemain {
		t.Fatalf("agent re-read earlier chunks: minReadOffset=%d readBytes=%d, want >=%d and ==%d", minReadOffset.Load(), readBytes.Load(), cutAt, wantRemain)
	}
	if len(destHashOffsets) != 0 {
		t.Fatalf("console re-hashed destination tail despite matching length: %v", destHashOffsets)
	}
	mu.Lock()
	lastReq := snapReqs[len(snapReqs)-1]
	mu.Unlock()
	if lastReq.Offset != cutAt || lastReq.Hashes != "" {
		t.Fatalf("resume request = %+v, want Offset=%d and empty prefix Hashes", lastReq, cutAt)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("resumed file differs from source (err=%v len=%d)", err, len(got))
	}
	if _, err := os.Stat(partPath); !os.IsNotExist(err) {
		t.Fatalf("partial checkpoint not removed after completion, err=%v", err)
	}

	// Verify vsHashFileFrom path when a destination holds an unconfirmed tail beyond Offset:
	// only [cutAt .. EOF) is hashed, never [0 .. cutAt).
	if err := os.Remove(vsSnapHashFile(cache, dest)); err != nil {
		t.Fatal(err)
	}
	infoAfter, _ := os.Stat(dest)
	partial.Offset = cutAt
	partial.DestSize = infoAfter.Size()
	partial.DestModified = infoAfter.ModTime().UTC()
	partBytes, _ := json.Marshal(partial)
	if err := os.WriteFile(partPath, partBytes, 0600); err != nil {
		t.Fatal(err)
	}
	destHashOffsets = nil
	minReadOffset.Store(-1)
	readBytes.Store(0)
	sent3, err := vsSnapCopyFile(ctx, client, snapID, `MSSQL\P_ROD_log.ldf`, dest, cache)
	if err != nil || sent3 != 0 {
		t.Fatalf("tail-hashed resume sent=%d err=%v", sent3, err)
	}
	if len(destHashOffsets) != 1 || destHashOffsets[0] != cutAt {
		t.Fatalf("expected console to hash only tail at %d, got offsets %v", cutAt, destHashOffsets)
	}
	if minReadOffset.Load() < cutAt || readBytes.Load() != wantRemain {
		t.Fatalf("agent read earlier chunks on tail-hashed resume: minReadOffset=%d readBytes=%d", minReadOffset.Load(), readBytes.Load())
	}
}

func TestInUseFileCopyUsesIdleTimeoutInsteadOfTotalTimeout(t *testing.T) {
	prevIdle := replSnapStreamIdle
	replSnapStreamIdle = 200 * time.Millisecond
	t.Cleanup(func() { replSnapStreamIdle = prevIdle })

	const totalChunks = 4
	data := bytes.Repeat([]byte("idle-check-data!"), (totalChunks*replSnapChunk)/16)
	modified := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)

	var mode atomic.Int32 // 0=active slow > idle total, 1=stalled after 2 chunks, 2=fast finish from offset
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := strings.TrimPrefix(r.URL.Path, replAgentPath)
		switch action {
		case "snapopen":
			vmReceiverJSON(w, map[string]string{"id": "idle-1"})
		case "snapclose":
			vmReceiverJSON(w, map[string]bool{"ok": true})
		case "snapfile":
			var req replSnapRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("X-Snap-Size", strconv.Itoa(len(data)))
			w.Header().Set("X-Snap-Modified", modified.Format(time.RFC3339Nano))
			w.Header().Set("X-Snap-Chunk", strconv.Itoa(replSnapChunk))
			w.Header().Set("X-Snap-Offset", strconv.FormatInt(req.Offset, 10))
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			if flusher != nil {
				flusher.Flush()
			}
			writeChunk := func(idx int) bool {
				var frame [12]byte
				off := idx * replSnapChunk
				binary.BigEndian.PutUint64(frame[:8], uint64(off))
				binary.BigEndian.PutUint32(frame[8:], uint32(replSnapChunk))
				if _, err := w.Write(frame[:]); err != nil {
					return false
				}
				if _, err := w.Write(data[off : off+replSnapChunk]); err != nil {
					return false
				}
				if flusher != nil {
					flusher.Flush()
				}
				return true
			}
			startIdx := int(req.Offset / replSnapChunk)
			switch mode.Load() {
			case 0:
				for i := startIdx; i < totalChunks; i++ {
					time.Sleep(75 * time.Millisecond) // 4 * 75ms = 300ms total > 200ms idle timeout
					if !writeChunk(i) {
						return
					}
				}
			case 1:
				for i := startIdx; i < 2; i++ {
					if !writeChunk(i) {
						return
					}
				}
				select {
				case <-r.Context().Done():
					return
				case <-time.After(500 * time.Millisecond):
					return
				}
			case 2:
				for i := startIdx; i < totalChunks; i++ {
					if !writeChunk(i) {
						return
					}
				}
			}
			var endFrame [12]byte
			binary.BigEndian.PutUint64(endFrame[:8], replSnapEnd)
			_, _ = w.Write(endFrame[:])
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	client := &replAgentClient{address: u.Host, key: "test-key", client: srv.Client()}

	ctx := context.Background()
	destActive := filepath.Join(t.TempDir(), "active.ldf")
	mode.Store(0)
	sent, err := vsSnapCopyFile(ctx, client, "idle-1", "active.ldf", destActive, t.TempDir())
	if err != nil || sent != int64(len(data)) {
		t.Fatalf("active stream taking longer than idle timeout should succeed: sent=%d err=%v", sent, err)
	}

	destStall := filepath.Join(t.TempDir(), "stall.ldf")
	cacheStall := t.TempDir()
	mode.Store(1)
	sent1, err := vsSnapCopyFile(ctx, client, "idle-1", "stall.ldf", destStall, cacheStall)
	if !errors.Is(err, errReplSnapIdleTimeout) {
		t.Fatalf("stalled stream err = %v, want errReplSnapIdleTimeout", err)
	}
	if sent1 != 2*replSnapChunk {
		t.Fatalf("stalled sent = %d, want 2 chunks (%d)", sent1, 2*replSnapChunk)
	}

	mode.Store(2)
	sent2, err := vsSnapCopyFile(ctx, client, "idle-1", "stall.ldf", destStall, cacheStall)
	if err != nil || sent2 != 2*replSnapChunk {
		t.Fatalf("resume after idle timeout failed: sent=%d err=%v", sent2, err)
	}
	got, _ := os.ReadFile(destStall)
	if !bytes.Equal(got, data) {
		t.Fatal("file after idle-timeout resume differs from source")
	}
}

func TestSnapClientReusesSingleTransportAcrossShadowCopyRequests(t *testing.T) {
	baseTransport := &http.Transport{ResponseHeaderTimeout: 30 * time.Second}
	client := &replAgentClient{
		address: "127.0.0.1:44390",
		key:     "test-key",
		client:  &http.Client{Transport: baseTransport, Timeout: 30 * time.Second},
	}
	first := client.snapClient()
	second := client.snapClient()
	if first != second {
		t.Fatal("snapClient must reuse the same cached http.Client across shadow-copy requests")
	}
	if first.Transport == baseTransport {
		t.Fatal("snapClient must clone the base transport so the base ResponseHeaderTimeout is preserved")
	}
	if tr, ok := first.Transport.(*http.Transport); !ok || tr.ResponseHeaderTimeout != 0 {
		t.Fatalf("snapClient transport ResponseHeaderTimeout = %v, want 0", first.Transport)
	}
	if baseTransport.ResponseHeaderTimeout != 30*time.Second {
		t.Fatalf("base transport ResponseHeaderTimeout mutated to %v", baseTransport.ResponseHeaderTimeout)
	}
}

func TestInUseFileCopyResetsOffsetWhenSourceChangedBetweenSnapshots(t *testing.T) {
	source, destDir, cache := t.TempDir(), t.TempDir(), t.TempDir()
	data := bytes.Repeat([]byte("page-v1!"), (4*replSnapChunk)/8)
	srcPath := filepath.Join(source, "changed.ldf")
	if err := os.WriteFile(srcPath, data, 0600); err != nil {
		t.Fatal(err)
	}

	prevOpener := replSnapOpener
	replSnapOpener = func(drive string) (string, func(), error) { return source, func() {}, nil }
	t.Cleanup(func() { replSnapOpener = prevOpener })

	var stopAfter atomic.Int64
	prevOpenFile := replSnapOpenFile
	replSnapOpenFile = func(path string) (replSnapSourceFile, os.FileInfo, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, nil, err
		}
		info, _ := f.Stat()
		return &trackingSourceFile{File: f, stopAfter: stopAfter.Load()}, info, nil
	}
	t.Cleanup(func() { replSnapOpenFile = prevOpenFile })

	var gotStartOffsets []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := strings.TrimPrefix(r.URL.Path, replAgentPath)
		if action == "snapfile" {
			rec := httptest.NewRecorder()
			if replServeSnap(rec, r, action) {
				gotStartOffsets = append(gotStartOffsets, rec.Header().Get("X-Snap-Offset"))
				for k, vals := range rec.Header() {
					w.Header()[k] = vals
				}
				w.WriteHeader(rec.Code)
				_, _ = w.Write(rec.Body.Bytes())
				return
			}
		}
		if !replServeSnap(w, r, action) {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	client := &replAgentClient{address: u.Host, key: "test-key", client: srv.Client()}

	ctx := context.Background()
	snapID, err := client.SnapOpen(ctx, "D")
	if err != nil {
		t.Fatal(err)
	}
	defer client.SnapClose(ctx, snapID)

	dest := filepath.Join(destDir, "changed.ldf")
	stopAfter.Store(replSnapChunk)
	if _, err := vsSnapCopyFile(ctx, client, snapID, "changed.ldf", dest, cache); err == nil {
		t.Fatal("expected cut after chunk 0")
	}

	// Simulate a later VSS snapshot where page 0 and mtime changed.
	stopAfter.Store(0)
	updatedData := append([]byte(nil), data...)
	updatedData[42] ^= 0xff
	if err := os.WriteFile(srcPath, updatedData, 0600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().UTC().Add(time.Minute)
	_ = os.Chtimes(srcPath, future, future)

	if _, err := vsSnapCopyFile(ctx, client, snapID, "changed.ldf", dest, cache); err != nil {
		t.Fatalf("resume after source change failed: %v", err)
	}
	if len(gotStartOffsets) < 2 || gotStartOffsets[len(gotStartOffsets)-1] != "0" {
		t.Fatalf("expected agent to reset X-Snap-Offset to 0 when source changed, got %v", gotStartOffsets)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, updatedData) {
		t.Fatal("chunk 0 update was missed after source changed between snapshots")
	}
}

func TestReplPinnedClientSetsIdleConnTimeoutUnderServerIdleTimeout(t *testing.T) {
	c, err := replPinnedClient(strings.Repeat("a", 64), 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected transport type %T", c.Transport)
	}
	if tr.IdleConnTimeout <= 0 || tr.IdleConnTimeout >= 2*time.Minute {
		t.Fatalf("IdleConnTimeout = %v, want > 0 and < 2m", tr.IdleConnTimeout)
	}
	if tr.DialContext == nil {
		t.Fatal("DialContext is nil (no TCP keepalive configured)")
	}
}

func TestSnapPostRetriesOnceAfterStaleSocketReset(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		vmReceiverJSON(w, map[string]string{"id": "snap-retried"})
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	client := &replAgentClient{address: u.Host, key: "test-key", client: srv.Client()}

	id, err := client.SnapOpen(context.Background(), "C")
	if err != nil {
		t.Fatalf("SnapOpen did not recover from forced connection close: %v", err)
	}
	if id != "snap-retried" {
		t.Fatalf("id = %q, want snap-retried", id)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
}

func TestSnapOpenAndSnapLinksStreamKeepalivesDuringLongOperations(t *testing.T) {
	prevKeepalive := replSnapLinksKeepalive
	prevIdle := replSnapStreamIdle
	replSnapLinksKeepalive = 30 * time.Millisecond
	replSnapStreamIdle = 250 * time.Millisecond
	t.Cleanup(func() {
		replSnapLinksKeepalive = prevKeepalive
		replSnapStreamIdle = prevIdle
	})

	root := t.TempDir()
	prevOpener := replSnapOpener
	replSnapOpener = func(drive string) (string, func(), error) {
		// Longer than replSnapStreamIdle (250ms) to prove keepalives keep snapopen alive.
		time.Sleep(400 * time.Millisecond)
		return root, func() {}, nil
	}
	t.Cleanup(func() { replSnapOpener = prevOpener })

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := strings.TrimPrefix(r.URL.Path, replAgentPath)
		if action == "snaplinks" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte(`{"links":[`))
			if flusher != nil {
				flusher.Flush()
			}
			for i := 0; i < 6; i++ {
				time.Sleep(60 * time.Millisecond)
				_, _ = w.Write([]byte("\n"))
				if flusher != nil {
					flusher.Flush()
				}
			}
			_, _ = w.Write([]byte(`{"path":"Users\\All Users","kind":"junction","target":"\\??\\C:\\ProgramData","dir":true}]}`))
			if flusher != nil {
				flusher.Flush()
			}
			return
		}
		if !replServeSnap(w, r, action) {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	client := &replAgentClient{address: u.Host, key: "test-key", client: srv.Client()}

	ctx := context.Background()
	id, err := client.SnapOpen(ctx, "C")
	if err != nil {
		t.Fatalf("SnapOpen with slow VSS + keepalives failed: %v", err)
	}
	defer client.SnapClose(ctx, id)

	links, err := client.SnapLinks(ctx, id)
	if err != nil {
		t.Fatalf("SnapLinks with keepalive flushes failed: %v", err)
	}
	if len(links) != 1 || links[0].Path != `Users\All Users` || links[0].Kind != "junction" {
		t.Fatalf("links = %+v", links)
	}
}

func TestShadowCopyReportsPerFileProgressAndVerifiedTotalBytes(t *testing.T) {
	source, destDir, cache := t.TempDir(), t.TempDir(), t.TempDir()
	aData := make([]byte, 3*replSnapChunk)
	for i := range aData {
		aData[i] = byte((i/replSnapChunk)*17 + i%251)
	}
	bData := make([]byte, 2*replSnapChunk+123)
	for i := range bData {
		bData[i] = byte((i/replSnapChunk)*29 + i%241)
	}
	if err := os.MkdirAll(filepath.Join(source, "SQL"), 0700); err != nil {
		t.Fatal(err)
	}
	aSrc := filepath.Join(source, "SQL", "a.mdf")
	bSrc := filepath.Join(source, "SQL", "b.ldf")
	if err := os.WriteFile(aSrc, aData, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bSrc, bData, 0600); err != nil {
		t.Fatal(err)
	}

	prevOpener := replSnapOpener
	replSnapOpener = func(drive string) (string, func(), error) { return source, func() {}, nil }
	t.Cleanup(func() { replSnapOpener = prevOpener })

	var stopAfter atomic.Int64
	prevOpenFile := replSnapOpenFile
	replSnapOpenFile = func(path string) (replSnapSourceFile, os.FileInfo, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, nil, err
		}
		info, err := f.Stat()
		if err != nil || info.IsDir() {
			f.Close()
			if err == nil {
				err = errors.New("not a file")
			}
			return nil, nil, err
		}
		return &trackingSourceFile{File: f, stopAfter: stopAfter.Load()}, info, nil
	}
	t.Cleanup(func() { replSnapOpenFile = prevOpenFile })

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := strings.TrimPrefix(r.URL.Path, replAgentPath)
		if !replServeSnap(w, r, action) {
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	client := &replAgentClient{address: u.Host, key: "test-key", client: srv.Client()}

	ctx := context.Background()
	files := []string{`SQL\a.mdf`, `SQL\b.ldf`}
	wantTotal := int64(len(aData) + len(bData))

	// 1. Initial copy: FileDone/FileSize reported for each file and TotalBytes == sum of both sizes.
	var seen []vsSnapProgress
	res1 := vsSnapCopyProgress(ctx, client, "D", destDir, cache, files, func(string) {}, func(p vsSnapProgress) {
		seen = append(seen, p)
	})
	if res1.Err != nil || len(res1.Copied) != 2 || len(res1.Failed) != 0 {
		t.Fatalf("initial copy failed: %+v", res1)
	}
	if res1.TotalBytes != wantTotal || res1.Bytes != wantTotal {
		t.Fatalf("initial bytes: TotalBytes=%d Bytes=%d, want %d", res1.TotalBytes, res1.Bytes, wantTotal)
	}
	var sawASize, sawBComplete bool
	for _, p := range seen {
		if p.File == 1 && p.Files == 2 && p.FileSize == int64(len(aData)) && p.FileDone == int64(len(aData)) {
			sawASize = true
		}
		if p.File == 2 && p.Files == 2 && p.FileSize == int64(len(bData)) && p.FileDone == int64(len(bData)) {
			sawBComplete = true
		}
	}
	if !sawASize || !sawBComplete {
		t.Fatalf("missing per-file progress completion events: %+v", seen)
	}

	// 2. Delta copy: only 1 chunk of a.mdf changed, 0 bytes of b.ldf changed.
	// Bytes tracks delta transferred (1 chunk), while TotalBytes still equals full verified size of both files.
	aData[replSnapChunk+5] ^= 0xff
	if err := os.WriteFile(aSrc, aData, 0600); err != nil {
		t.Fatal(err)
	}
	seen = nil
	res2 := vsSnapCopyProgress(ctx, client, "D", destDir, cache, files, func(string) {}, func(p vsSnapProgress) {
		seen = append(seen, p)
	})
	if res2.Err != nil || len(res2.Copied) != 2 || res2.Bytes != replSnapChunk || res2.TotalBytes != wantTotal {
		t.Fatalf("delta copy = %+v, want Bytes=%d TotalBytes=%d", res2, replSnapChunk, wantTotal)
	}
	if last := seen[len(seen)-1]; last.File != 2 || last.FileSize != int64(len(bData)) || last.FileDone != int64(len(bData)) {
		t.Fatalf("delta final progress = %+v, want FileDone==FileSize==%d", last, len(bData))
	}

	// 3. Resumed transfer: interrupt a fresh 5-chunk file after 2 chunks (8 MiB), then resume.
	bigData := make([]byte, 5*replSnapChunk)
	for i := range bigData {
		bigData[i] = byte((i/replSnapChunk)*13 + i%239)
	}
	bigSrc := filepath.Join(source, "SQL", "big.mdf")
	if err := os.WriteFile(bigSrc, bigData, 0600); err != nil {
		t.Fatal(err)
	}
	const cutAt = int64(2 * replSnapChunk)
	stopAfter.Store(cutAt)
	snapID, err := client.SnapOpen(ctx, "D")
	if err != nil {
		t.Fatal(err)
	}
	defer client.SnapClose(ctx, snapID)
	bigDest := replSnapJoin(destDir, `SQL\big.mdf`)
	if _, err := vsSnapCopyFile(ctx, client, snapID, `SQL\big.mdf`, bigDest, cache); err == nil {
		t.Fatal("expected interrupted transfer before resume")
	}

	stopAfter.Store(0)
	seen = nil
	res3 := vsSnapCopyWithID(ctx, client, snapID, destDir, cache, []string{`SQL\big.mdf`}, func(string) {}, func(p vsSnapProgress) {
		seen = append(seen, p)
	})
	if res3.Err != nil || len(res3.Copied) != 1 || res3.Bytes != int64(len(bigData))-cutAt || res3.TotalBytes != int64(len(bigData)) {
		t.Fatalf("resumed copy = %+v, want Bytes=%d TotalBytes=%d", res3, int64(len(bigData))-cutAt, len(bigData))
	}
	var sawResumeHeader, sawResumeDone bool
	for _, p := range seen {
		if p.FileSize == int64(len(bigData)) && p.FileDone == cutAt && p.Sent == 0 {
			sawResumeHeader = true
		}
		if p.FileSize == int64(len(bigData)) && p.FileDone == int64(len(bigData)) && p.Sent == int64(len(bigData))-cutAt {
			sawResumeDone = true
		}
	}
	if !sawResumeHeader || !sawResumeDone {
		t.Fatalf("resumed progress missing header offset (%v) or completion (%v): %+v", sawResumeHeader, sawResumeDone, seen)
	}
}

func TestSnapTableEvictsIdleSameDriveAndReapsUnlocked(t *testing.T) {
	root := t.TempDir()
	var mu sync.Mutex
	released := map[string]int{}
	order := []string{}
	seq := 0
	prevOpener := replSnapOpener
	replSnapOpener = func(drive string) (string, func(), error) {
		mu.Lock()
		seq++
		tag := drive + "#" + strconv.Itoa(seq)
		order = append(order, "open:"+tag)
		mu.Unlock()
		return root, func() {
			mu.Lock()
			released[tag]++
			order = append(order, "release:"+tag)
			mu.Unlock()
		}, nil
	}
	t.Cleanup(func() { replSnapOpener = prevOpener })

	tbl := &replSnapTable{}

	// 1. Open D#1 and C#2 (both idle), then open D again -> D#1 must be released BEFORE D#3 opens,
	// while C#2 stays open.
	idD1, err := tbl.open("D")
	if err != nil {
		t.Fatal(err)
	}
	idC2, err := tbl.open("C")
	if err != nil {
		t.Fatal(err)
	}
	idD3, err := tbl.open("d") // case-insensitive drive match
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if released["D#1"] != 1 || released["C#2"] != 0 || released["D#3"] != 0 {
		mu.Unlock()
		t.Fatalf("expected D#1 evicted and C#2 kept, got released=%v order=%v", released, order)
	}
	var relIdx, open3Idx = -1, -1
	for i, ev := range order {
		if ev == "release:D#1" {
			relIdx = i
		}
		if ev == "open:D#3" {
			open3Idx = i
		}
	}
	mu.Unlock()
	if relIdx < 0 || open3Idx < 0 || relIdx > open3Idx {
		t.Fatalf("idle D#1 must be released before D#3 opens: order=%v", order)
	}
	if _, done := tbl.take(idD1); done != nil {
		t.Fatal("evicted D#1 session should no longer be retrievable")
	}

	// 2. A busy session on D#3 must NOT be evicted when another open("D") runs.
	sess, doneD3 := tbl.take(idD3)
	if sess == nil {
		t.Fatal("D#3 missing")
	}
	idD4, err := tbl.open("D")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if released["D#3"] != 0 {
		mu.Unlock()
		t.Fatalf("busy D#3 was evicted prematurely: released=%v", released)
	}
	mu.Unlock()
	doneD3()

	// 3. Reap must call release() OUTSIDE t.mu (re-entering tbl.activeCount inside release must not deadlock).
	var reentered atomic.Bool
	tbl.mu.Lock()
	tbl.sessions[idC2].used = time.Now().Add(-replSnapIdle - time.Minute)
	tbl.sessions[idC2].release = func() {
		_ = tbl.activeCount() // would deadlock if t.mu were held during release!
		reentered.Store(true)
	}
	tbl.mu.Unlock()

	tbl.reap(time.Now())
	if !reentered.Load() {
		t.Fatal("expired C#2 session was not reaped")
	}
	if got := tbl.activeCount(); got != 2 {
		t.Fatalf("activeCount after reaping C#2 = %d, want 2 (D#3, D#4)", got)
	}

	// 4. closeAll releases every remaining session outside t.mu.
	_ = idD4
	tbl.closeAll()
	if got := tbl.activeCount(); got != 0 {
		t.Fatalf("activeCount after closeAll = %d, want 0", got)
	}
	mu.Lock()
	if released["D#3"] != 1 || released["D#4"] != 1 {
		mu.Unlock()
		t.Fatalf("closeAll did not release remaining sessions: %v", released)
	}
	mu.Unlock()
}

func TestSnapStreamHonorsContextCancel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.bin")
	data := bytes.Repeat([]byte("a"), 3*replSnapChunk)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, _ := f.Stat()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already canceled before first chunk read
	rec := httptest.NewRecorder()
	replSnapStreamCtx(ctx, rec, f, info, 0, 0, nil, true)
	if rec.Body.Len() != 0 {
		t.Fatalf("canceled stream wrote %d body bytes, want 0", rec.Body.Len())
	}
}

// Windows writes a changed setting to the logs beside a registry file first,
// so the three always come from the same shadow copy (rule 483).
func TestRegistryFilesTravelWithTheirLogs(t *testing.T) {
	config := `Windows\System32\config\`
	list := func(files ...string) string {
		all, own := vsWithHiveLogs(files)
		if own != len(files) {
			t.Fatalf("own = %d of %v", own, files)
		}
		return strings.Join(all[own:], "|")
	}
	for _, c := range []struct{ in, more string }{
		{config + "SYSTEM", config + "SYSTEM.LOG1|" + config + "SYSTEM.LOG2"},
		{config + "software.LOG2", config + "software|" + config + "software.LOG1"},
		{`Users\ann\NTUSER.DAT`, `Users\ann\NTUSER.DAT.LOG1|Users\ann\NTUSER.DAT.LOG2`},
		{`SQL\app.LOG1`, ""},
		{`SQL\app.mdf`, ""},
		{config + `systemprofile\notes`, ""},
	} {
		if got := list(c.in); got != c.more {
			t.Errorf("%s brings %q, want %q", c.in, got, c.more)
		}
	}
	if got := list(config+"SAM", config+"SAM.LOG1", config+"SAM.LOG2"); got != "" {
		t.Errorf("copied twice: %s", got)
	}

	source, dest := t.TempDir(), t.TempDir()
	for _, root := range []string{source, dest} {
		os.MkdirAll(filepath.Join(root, "Windows", "System32", "config"), 0700)
	}
	for _, name := range []string{"SYSTEM", "SYSTEM.LOG1"} {
		os.WriteFile(replSnapJoin(source, config+name), []byte("new "+name), 0600)
		os.WriteFile(replSnapJoin(dest, config+name), []byte("old "+name), 0600)
	}
	result := vsSnapCopy(context.Background(), &snapFake{root: source}, "C", dest, t.TempDir(), []string{config + "SYSTEM"}, func(string) {})
	if result.Err != nil || len(result.Failed) != 0 || len(result.Gone) != 0 || len(result.Copied) != 2 {
		t.Fatalf("%+v", result)
	}
	if got, _ := os.ReadFile(replSnapJoin(dest, config+"SYSTEM.LOG1")); string(got) != "new SYSTEM.LOG1" {
		t.Fatalf("the log stayed behind: %s", got)
	}
}

// lostSnap is an agent that stops for a while in the middle of a list.
type lostSnap struct {
	snapFake
	asked, silentFrom, silentFor int
}

func (f *lostSnap) SnapFile(ctx context.Context, id, rel string, hashes []byte, apply func(int64, []byte) error) (int64, time.Time, error) {
	f.asked++
	if f.asked >= f.silentFrom && f.asked < f.silentFrom+f.silentFor {
		return 0, time.Time{}, fmt.Errorf("Post: %w", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no answer")})
	}
	return f.snapFake.SnapFile(ctx, id, rel, hashes, apply)
}

// Rule 535: an agent that stops in the middle of a list of files in use ends
// the copy after a minute, and nothing counts as copied; a short silence does
// not lose a file.
func TestAStoppedAgentEndsTheShadowCopyList(t *testing.T) {
	wait, retry := vsSnapLostWait, vsSnapLostRetry
	defer func() { vsSnapLostWait, vsSnapLostRetry = wait, retry }()
	vsSnapLostRetry = 5 * time.Millisecond
	source := t.TempDir()
	files := []string{}
	for i := 0; i < 50; i++ {
		name := fmt.Sprintf("f%02d.dat", i)
		files = append(files, name)
		os.WriteFile(filepath.Join(source, name), []byte(name), 0600)
	}
	vsSnapLostWait = 60 * time.Millisecond
	gone := &lostSnap{snapFake: snapFake{root: source}, silentFrom: 4, silentFor: 1 << 30}
	waited, last := false, 0
	result := vsSnapCopyWithID(context.Background(), gone, "s1", t.TempDir(), t.TempDir(), files, func(string) {}, func(at vsSnapProgress) {
		waited, last = waited || at.Waiting, at.File
	})
	if len(result.Copied) != 3 || len(result.Failed) != 47 || vsSnapCovered(files, result) || !waited || last != 4 || gone.asked > 40 {
		t.Fatalf("copied %d, failed %d, waited %v, file %d, asked %d", len(result.Copied), len(result.Failed), waited, last, gone.asked)
	}
	if !strings.Contains(result.Failed[46], "stopped answering") {
		t.Fatal(result.Failed[46])
	}
	vsSnapLostWait = time.Minute
	back := &lostSnap{snapFake: snapFake{root: source}, silentFrom: 4, silentFor: 5}
	if result = vsSnapCopyWithID(context.Background(), back, "s1", t.TempDir(), t.TempDir(), files, func(string) {}, nil); len(result.Copied) != 50 || !vsSnapCovered(files, result) {
		t.Fatalf("a short silence lost files: %+v", result.Failed)
	}
}

// cutSnap is an agent whose connection ends in the middle of each of the first
// answers.
type cutSnap struct {
	snapFake
	cuts int
	err  error
}

func (f *cutSnap) SnapFile(ctx context.Context, id, rel string, hashes []byte, apply func(int64, []byte) error) (int64, time.Time, error) {
	if f.cuts > 0 {
		f.cuts--
		return 0, time.Time{}, f.err
	}
	return f.snapFake.SnapFile(ctx, id, rel, hashes, apply)
}

// Rule 713: a connection that ends before or in the middle of a file is made
// again; only one that always ends fails the file.
func TestAShadowCopyGoesOnAfterItsConnectionEnded(t *testing.T) {
	source := t.TempDir()
	os.WriteFile(filepath.Join(source, "a.mdf"), []byte("all of it"), 0600)
	for _, err := range []error{errReplSnapCut, fmt.Errorf("Post: %w", &net.OpError{Op: "read", Net: "tcp", Err: errors.New("wsarecv: no answer")})} {
		dest := t.TempDir()
		copied := vsSnapCopyWithID(context.Background(), &cutSnap{snapFake: snapFake{root: source}, cuts: 4, err: err}, "s1", dest, t.TempDir(), []string{"a.mdf"}, func(string) {}, nil)
		if raw, _ := os.ReadFile(filepath.Join(dest, "a.mdf")); len(copied.Copied) != 1 || string(raw) != "all of it" {
			t.Fatalf("%v: %+v %q", err, copied, raw)
		}
		failed := vsSnapCopyWithID(context.Background(), &cutSnap{snapFake: snapFake{root: source}, cuts: 1000, err: err}, "s1", t.TempDir(), t.TempDir(), []string{"a.mdf"}, func(string) {}, nil)
		if len(failed.Failed) != 1 || len(failed.Copied) != 0 || !strings.Contains(failed.Failed[0], "ended again and again") {
			t.Fatalf("%v: %+v", err, failed)
		}
	}
}
