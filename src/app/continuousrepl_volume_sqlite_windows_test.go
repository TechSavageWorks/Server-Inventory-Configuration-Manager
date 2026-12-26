//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"golang.org/x/sys/windows"
	lab "serverinventory/tests/volumelab"
)

// The 14393.693 Server Core evaluation image lacks winsqlite3.dll.
// The private test directory may contain exactly the x64 DLL from
// https://www.sqlite.org/2026/sqlite-dll-win-x64-3550000.zip.
// No download, PATH lookup, user-provided name or system installation.
const legacySQLite = "C:\\SIMM909\\simm909-sqlite3550000.dll"
const legacySQLiteSize = 3589632

func validLegacySQLite(b []byte) bool {
	return len(b) == legacySQLiteSize && sha256.Sum256(b) == ([sha256.Size]byte{
		0x1f, 0x69, 0x93, 0xa4, 0xeb, 0x45, 0x40, 0x3b, 0x6b, 0xf7, 0x14, 0x5a, 0x1f, 0x08, 0x19, 0x36,
		0x34, 0xae, 0xa2, 0x1b, 0x69, 0xb8, 0x4e, 0xe8, 0xce, 0x5c, 0xe2, 0x86, 0x1e, 0x7a, 0xc9, 0x4d,
	})
}

func init() {
	v := windows.RtlGetVersion()
	if v.BuildNumber != 14393 || v.ProductType != 3 {
		return
	}
	// Resolve only inside a test, after the guest and operation checks.
	var once sync.Once
	var err error
	loadLedgerDLL = func() error {
		once.Do(func() { err = loadServer2016SQLite() })
		return err
	}
}

func loadServer2016SQLite() error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	if _, err = os.Lstat(filepath.Join(system, "winsqlite3.dll")); err == nil {
		return ledgerDLL.Load()
	} else if !os.IsNotExist(err) {
		return err
	}
	if err = lab.CheckGuest("SIMM909-SRC"); err != nil {
		return err
	}
	if os.Getenv("SIMM_LAB_RECOVERY") != "disposable" || filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" {
		return errors.New("legacy SQLite outside the disposable source")
	}
	// Deny write/delete sharing through the load. Refuse links, alternate
	// paths and changed bytes. Keep the original System32 dependency search.
	p, err := windows.UTF16PtrFromString(legacySQLite)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), legacySQLite)
	defer f.Close()
	var path [512]uint16
	n, err := windows.GetFinalPathNameByHandle(h, &path[0], uint32(len(path)), 0)
	if err != nil || n == 0 || n >= uint32(len(path)) || windows.UTF16ToString(path[:n]) != "\\\\?\\"+legacySQLite {
		return errors.New("wrong resolved SQLite location")
	}
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 ||
		info.NumberOfLinks != 1 || info.FileSizeHigh != 0 || info.FileSizeLow != legacySQLiteSize {
		return errors.New("unexpected legacy SQLite file")
	}
	b := make([]byte, legacySQLiteSize)
	if _, err = f.ReadAt(b, 0); err != nil {
		return err
	}
	if !validLegacySQLite(b) {
		return errors.New("changed legacy SQLite file")
	}
	ledgerDLL.Name = legacySQLite
	return ledgerDLL.Load()
}

func TestVolumeLegacySQLite(t *testing.T) {
	if os.Getenv("SIMM_VOLUME_LAB") == "" {
		t.Skip("requires the Server 2016 disposable source")
	}
	trialOK(t, lab.CheckGuest("SIMM909-SRC"))
	if windows.RtlGetVersion().BuildNumber != 14393 || *labRole != "" || *labStage != "" || *labEpoch != "" {
		t.Fatal("unexpected SQLite fixture scope")
	}
	trialOK(t, loadLedgerDLL())
	if ledgerDLL.Name != legacySQLite {
		t.Fatal("wrong SQLite runtime")
	}
	data, err := os.ReadFile(legacySQLite)
	trialOK(t, err)
	if !validLegacySQLite(data) || validLegacySQLite(data[1:]) {
		t.Fatal("wrong length check")
	}
	for _, i := range []int{0, len(data) / 2, len(data) - 1} {
		data[i] ^= 1
		if validLegacySQLite(data) {
			t.Fatal("changed bytes accepted")
		}
		data[i] ^= 1
	}
	for _, name := range []string{"sqlite3_open_v2", "sqlite3_close", "sqlite3_exec", "sqlite3_db_cacheflush", "sqlite3_db_readonly", "sqlite3_extended_errcode"} {
		trialOK(t, ledgerDLL.NewProc(name).Find())
	}
	version := ledgerDLL.NewProc("sqlite3_libversion_number")
	trialOK(t, version.Find())
	got, _, _ := version.Call()
	if got != 3055000 {
		t.Fatal("unexpected SQLite version")
	}
	t.Log("SQLite 3.55.0 on disposable Server 2016, length and three byte changes refused")
}
