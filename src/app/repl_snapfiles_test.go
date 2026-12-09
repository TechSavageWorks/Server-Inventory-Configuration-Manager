package main

import (
	"bytes"
	"context"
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
func (f *snapFake) SnapFile(ctx context.Context, id, rel string, hashes []byte, apply func(int64, []byte) error) (int64, time.Time, error) {
	file, err := os.Open(replSnapJoin(f.root, rel))
	if err != nil {
		return 0, time.Time{}, errReplSnapGone
	}
	defer file.Close()
	info, _ := file.Stat()
	recorder := httptest.NewRecorder()
	replSnapStream(recorder, file, info, hashes)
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
