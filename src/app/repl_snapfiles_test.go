package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"net/http/httptest"
	"os"
	"path/filepath"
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
