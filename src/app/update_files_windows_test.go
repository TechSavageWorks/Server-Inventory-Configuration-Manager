//go:build windows

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestUpdateLocksFileAndContainingDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Ready")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "fixture.exe")
	if err := os.WriteFile(path, []byte("inert fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	held, err := holdLocalPath(path, false, windows.GENERIC_READ, windows.FILE_SHARE_READ)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if w, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
		w.Close()
		t.Fatal("a second writer was admitted")
	}
	if err := os.Rename(path, path+".moved"); err == nil {
		t.Fatal("file could be renamed during verification")
	}
	if err := os.Rename(dir, dir+".moved"); err == nil {
		t.Fatal("parent could be renamed during verification")
	}
	held.Close()
	if err := os.Rename(dir, dir+".moved"); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateStagingRefusesUnrelatedTemporaryFile(t *testing.T) {
	root := t.TempDir()
	temp := filepath.Join(root, "owned.tmp")
	content := []byte("unrelated")
	if err := os.WriteFile(temp, content, 0600); err != nil {
		t.Fatal(err)
	}
	if f, err := createUpdateFile(temp, true); err == nil {
		f.Close()
		t.Fatal("existing temporary file was reused")
	}
	if got, err := os.ReadFile(temp); err != nil || !bytes.Equal(content, got) {
		t.Fatal("existing file changed", err)
	}
}

func TestUpdateStagingCannotPublishDifferentBytes(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "source")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	held, err := holdLocalPath(path, false, windows.GENERIC_READ, windows.FILE_SHARE_READ)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	temp := filepath.Join(root, "stage")
	if stage, err := stageUpdateCopy(&verifiedUpdate{held, "incorrect", 7}, temp, true); err == nil {
		stage.close()
		t.Fatal("a different copy was accepted")
	}
	if _, err := os.Lstat(temp); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rejected stage was left behind", err)
	}
}

func TestUpdateAndSupportRejectHardLinks(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "fixture.log")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias.log")
	if err := os.Link(path, alias); err != nil {
		t.Skip("hard links unavailable on this drive", err)
	}
	if _, release, err := supportOpen(alias, false); err == nil {
		release()
		t.Fatal("a linked log was eligible")
	}
	if held, err := holdLocalPath(path, false, windows.GENERIC_READ, windows.FILE_SHARE_READ); err == nil {
		held.Close()
		t.Fatal("a linked image was eligible")
	}
}

func TestUpdateAndSupportRejectReparseFolders(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "source")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fixture.log"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "redirect")
	// Junctions, unlike symbolic links, need no special privilege on NTFS.
	if err := os.Mkdir(alias, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := buildNTFSJunctionBuffer(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	ptr, err := windows.UTF16PtrFromString(alias)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(ptr, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	var count uint32
	err = windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &count, nil)
	windows.CloseHandle(h)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(alias)
	if _, release, err := supportOpen(filepath.Join(alias, "fixture.log"), false); err == nil {
		release()
		t.Fatal("a redirected folder was accepted")
	}
	if held, err := holdLocalFolder(alias); err == nil {
		held.Close()
		t.Fatal("redirected staging folder was accepted")
	}
}
