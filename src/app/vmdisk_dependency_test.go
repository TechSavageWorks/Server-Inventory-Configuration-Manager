package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiskBackingNamesAreRelative(t *testing.T) {
	useStrictSecurity(t)
	for _, bad := range []string{"", "/other.raw", "../other.raw", "next\\..\\other.raw", "X:\\other.raw", "X:relative.raw", "\\\\server\\share\\base.raw", "\\\\?\\C:\\base.raw", "folder/base.raw:stream", "base.raw.", "NUL", "LPT1.txt", "CONIN$", "a\x00b", "http://example.invalid/base"} {
		if vmLocalBackingName(bad) {
			t.Errorf("accepted %q", bad)
		}
		if err := (&qcow2Image{backing: bad}).openBacking(0); err == nil {
			t.Errorf("did not refuse %q", bad)
		}
	}
	for _, good := range []string{"base.raw", "files/base.raw", "sub\\base.qcow2", "./base.raw", "A disk.img"} {
		if !vmLocalBackingName(good) {
			t.Errorf("refused %q", good)
		}
	}
}

func TestDiskDependencyReadsRegularFilesOnly(t *testing.T) {
	folder := t.TempDir()
	dir := filepath.Join(folder, "disks")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "base.raw")
	if err := os.WriteFile(file, make([]byte, 1024), 0600); err != nil {
		t.Fatal(err)
	}
	image, err := openDiskImageDepth(file, vmDiskFormatRaw, 1)
	if err != nil {
		t.Fatal(err)
	}
	if image.Size() != 1024 {
		t.Errorf("size %d", image.Size())
	}
	image.Close()
	if _, err := openDiskDependency(dir); err == nil {
		t.Error("accepted directory")
	}
	if err := os.Link(file, filepath.Join(dir, "link.raw")); err == nil {
		if _, err := openDiskDependency(file); err == nil {
			t.Error("accepted a file with additional links")
		}
	}
	if err := os.Symlink(dir, filepath.Join(folder, "link")); err == nil {
		if _, err := openDiskDependency(filepath.Join(folder, "link", "base.raw")); err == nil {
			t.Error("accepted a linked folder")
		}
	}
}
