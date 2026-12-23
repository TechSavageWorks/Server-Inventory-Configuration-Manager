package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Rule 432, on real files: one made on the moved server and held open is
// left out, a copied one held open is named, and the others are read.
func TestTheReadAfterTheRestartLeavesOutWhatTheCopyDidNotBring(t *testing.T) {
	dir := t.TempDir()
	moved := time.Now().Add(-time.Hour)
	old := windows.NsecToFiletime(moved.Add(-24 * time.Hour).UnixNano())
	hold := func(name string, copied, open bool) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("12345"), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		if copied {
			h, err := windows.CreateFile(p, windows.FILE_WRITE_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			err = windows.SetFileTime(h, &old, nil, nil)
			windows.CloseHandle(h)
			if err != nil {
				t.Fatal(err)
			}
		}
		if open {
			h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { windows.CloseHandle(h) })
		}
	}
	hold("copied.txt", true, false)
	hold("data.mdf", true, true)
	hold("DumpStack.log.tmp", false, true)
	hold("new.txt", false, false)

	root, at := vsSweepRoot, vsSweepMovedAt.Load()
	vsSweepRoot = func(string) string { return dir }
	vsSweepMovedAt.Store(moved)
	t.Cleanup(func() {
		vsSweepRoot = root
		if at == nil {
			at = time.Time{}
		}
		vsSweepMovedAt.Store(at)
	})
	st := vsSweepStart(vsSweepRequest{Start: true, Drives: []string{"D"}})
	for end := time.Now().Add(10 * time.Second); st.State == "running" && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
		st = vsSweepStart(vsSweepRequest{})
	}
	if st.State != "done" || st.Files != 1 || st.Bytes != 5 || st.Unreadable != 0 || st.InUse != 1 || len(st.Open) != 1 || filepath.Base(st.Open[0]) != "data.mdf" {
		t.Fatalf("%+v", st)
	}
	if state, text := vsSweepCheck(st); state != "pass" {
		t.Fatal(state, text)
	}
}
