//go:build windows

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestUpdateHoldsShortTempFolderByItsActualName(t *testing.T) {
	// Windows sometimes puts a shortened user directory into TEMP.
	// Some volumes disable short names, so also check a read-only system folder.
	dir := filepath.Join(t.TempDir(), "Windows update fixture directory")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, long := range []string{dir, os.Getenv("ProgramFiles")} {
		if long == "" {
			continue
		}
		p, err := windows.UTF16PtrFromString(long)
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]uint16, 32768)
		n, err := windows.GetShortPathName(p, &buf[0], uint32(len(buf)))
		if err != nil || n == 0 || n >= uint32(len(buf)) {
			continue
		}
		short := windows.UTF16ToString(buf[:n])
		if !strings.Contains(short, "~") || strings.EqualFold(short, long) {
			continue
		}
		held, err := holdLocalFolder(short)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		actual, err := held.file.Stat()
		if err != nil {
			t.Fatal(err)
		}
		folderInfo, err := os.Stat(long)
		if err != nil || !os.SameFile(actual, folderInfo) {
			t.Fatal("short folder name did not identify the held directory", err)
		}
		if localFileAt(windows.Handle(held.file.Fd()), short+"-other", true) == nil {
			t.Fatal("accepted an unrelated directory")
		}
		full, err := filepath.EvalSymlinks(long)
		if err != nil {
			t.Fatal(err)
		}
		want := winLongPath(filepath.Join(full, "approved program.exe"))
		if !matchesShortDirectory(want, filepath.Join(short, "approved program.exe"), false) ||
			matchesShortDirectory(want, filepath.Join(short, "APPROV~1.EXE"), false) ||
			matchesShortDirectory(want, filepath.Join(short, "unrelated.exe"), false) {
			t.Fatal("only the parent folder spelling may be expanded")
		}
		return
	}
	t.Skip("no Windows short name available on the test machine")
}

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
	if f, err := createUpdateFile(&heldLocalPath{}, temp, true); err == nil {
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
	held, err := holdLocalPath(path, false, windows.GENERIC_READ, windows.FILE_SHARE_READ)
	if err != nil || !held.followed {
		t.Fatal("a linked application could not be updated", err)
	}
	held.Close()
	useStrictSecurity(t)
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
	// An application kept behind a folder link still updates in place.
	log := filepath.Join(alias, "fixture.log")
	source, err := holdLocalPath(log, false, windows.GENERIC_READ, windows.FILE_SHARE_READ)
	if err != nil || !source.followed {
		t.Fatal("a redirected application folder was refused", err)
	}
	sum, err := updateFileDigest(source.file, 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeUpdateCopy(&verifiedUpdate{source, sum, 7}, filepath.Join(alias, "app.exe"), true); err != nil {
		t.Fatal("the update was not written through the link", err)
	}
	source.Close()
	if got, err := os.ReadFile(filepath.Join(dir, "app.exe")); err != nil || string(got) != "fixture" {
		t.Fatal("wrong bytes behind the link", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatal("a temporary file was left behind")
	}
	useStrictSecurity(t)
	if held, err := holdLocalFolder(alias); err == nil {
		held.Close()
		t.Fatal("redirected staging folder was accepted")
	}
}
