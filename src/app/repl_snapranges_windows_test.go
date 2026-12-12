package main

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestSnapSparseTemporaryWindowsFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "ranges")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Only this disposable file gets the sparse attribute.
	var n uint32
	if err := windows.DeviceIoControl(windows.Handle(f.Fd()), windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil); err != nil {
		t.Skipf("temporary folder does not support sparse files: %v", err)
	}
	for _, pos := range []int64{0, 4*replSnapChunk + 100} {
		if _, err := f.WriteAt([]byte{72}, pos); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Sync(); err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	ranges := replWindowsAllocation(f, info)
	if ranges == nil {
		t.Fatal("failed to query sparse file")
	}
	for i, want := range []bool{false, true, true, true, false} {
		if got, err := ranges.skip(int64(i) * replSnapChunk); got != want || err != nil {
			t.Fatalf("chunk %d: skip=%v err=%v", i, got, err)
		}
	}
}
