package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// replTestUsed holds files in use in every way a program can.
type replTestUsed struct {
	t      *testing.T
	ids    map[string]uint64
	files  []*os.File // written
	read   *os.File
	mapped *replTestMapping
}

func replTestFileID(t *testing.T, path string) uint64 {
	t.Helper()
	handle, err := replOpenAttributes(path)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		t.Fatal(err)
	}
	return uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
}

func replTestInUse(t *testing.T, folder string, random func(int) []byte) *replTestUsed {
	t.Helper()
	u := &replTestUsed{t: t, ids: map[string]uint64{}}
	for _, name := range []string{"written.bin", "stream.bin", "read.bin", "mapped.bin", "closed.bin"} {
		path := filepath.Join(folder, name)
		if err := os.WriteFile(path, random(8<<20), 0600); err != nil {
			t.Fatal(err)
		}
		u.ids[name] = replTestFileID(t, path)
	}
	if err := os.WriteFile(filepath.Join(folder, "stream.bin:notes"), random(8<<20), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"written.bin", "stream.bin:notes"} {
		file, err := os.OpenFile(filepath.Join(folder, name), os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		u.files = append(u.files, file)
	}
	var err error
	if u.read, err = os.Open(filepath.Join(folder, "read.bin")); err != nil {
		t.Fatal(err)
	}
	u.mapped = replTestMap(t, filepath.Join(folder, "mapped.bin"))
	t.Cleanup(u.close)
	u.change(0xEE)
	return u
}

func (u *replTestUsed) change(value byte) {
	u.t.Helper()
	data := make([]byte, 64<<10)
	for i := range data {
		data[i] = value
	}
	for _, file := range u.files {
		if _, err := file.WriteAt(data, 4<<20); err != nil {
			u.t.Fatal(err)
		}
		if err := file.Sync(); err != nil {
			u.t.Fatal(err)
		}
	}
	u.mapped.change(value)
}

func (u *replTestUsed) close() {
	for _, file := range u.files {
		file.Close()
	}
	u.read.Close()
	u.mapped.close()
}

// Rule 434: Windows says of each file whether it is in use, without stopping
// anyone from opening it.
func TestWindowsSaysWhichFilesAreInUse(t *testing.T) {
	folder := t.TempDir()
	used := replTestInUse(t, folder, func(n int) []byte { return make([]byte, n) })
	asker, err := newReplUseAsker(filepath.VolumeName(folder) + `\`)
	if err != nil {
		t.Fatal(err)
	}
	defer asker.Close()
	check := func(when string, want func(name string) bool) {
		t.Helper()
		for name, id := range used.ids {
			got, answered := asker.ask(id)
			for i := 0; i < 20 && got && !want(name); i++ {
				time.Sleep(250 * time.Millisecond) // a virus scanner may have it for a moment
				got, answered = asker.ask(id)
			}
			if got != want(name) || !answered {
				t.Errorf("%s, %s: in use %v, answered %v", when, name, got, answered)
			}
		}
	}
	check("open", func(name string) bool { return name != "closed.bin" })
	used.close()
	check("closed", func(string) bool { return false })

	// Nothing of the question stays behind.
	path := filepath.Join(folder, "closed.bin")
	text, _ := windows.UTF16PtrFromString(path)
	alone, err := windows.CreateFile(text, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatalf("a program that wants the file for itself: %v", err)
	}
	if got, _ := asker.ask(used.ids["closed.bin"]); !got {
		t.Error("a file that a program has for itself is not in use")
	}
	windows.CloseHandle(alone)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got, answered := asker.ask(used.ids["closed.bin"]); got || !answered {
		t.Errorf("a removed file: in use %v, answered %v", got, answered)
	}
}
