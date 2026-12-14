//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A separate fixed VHD in the disposable receiver's temporary directory.
// The guest's attached scratch VHDX remains RAW. Only write a newly
// created, still detached file. No raw disk is ever opened for writing.
const (
	mountDiskBytes = 256 << 20
	mountStart     = 24 << 20
)

// Windows SDK virtdisk.h, VHD v1 on amd64. No source or parent.
type vhdStorage struct {
	device uint32
	vendor windows.GUID
}

type vhdCreate struct {
	version, _            uint32
	unique                windows.GUID
	maximum               uint64
	blockSize, sectorSize uint32
	parent, source        *uint16
}

var (
	vhdAPI  = windows.NewLazySystemDLL("virtdisk.dll")
	vhdType = vhdStorage{2, windows.GUID{Data1: 0xec984aec, Data2: 0xa0f9, Data3: 0x47e9, Data4: [8]byte{0x90, 0x1f, 0x71, 0x41, 0x5a, 0x66, 0x34, 0x5b}}}
)

func requireDiskResult(t *testing.T, operation string, status uintptr) {
	t.Helper()
	if status != 0 {
		t.Fatalf("%s: %v", operation, syscall.Errno(status))
	}
}

func fixedDiskFile(t *testing.T, image []byte, want [32]byte) string {
	t.Helper()
	if len(image) != scratchBytes || sha256.Sum256(image) != want || string(image[3:11]) != "NTFS    " ||
		le.Uint16(image[11:]) != sector || image[13] != fixtureCluster/sector || le.Uint32(image[28:]) != mountStart/sector ||
		le.Uint64(image[40:]) != scratchBytes/sector-1 || image[510] != 0x55 || image[511] != 0xaa {
		t.Fatal("not the locked NTFS partition")
	}
	dir := t.TempDir()
	parent := filepath.Dir(dir)
	if filepath.Dir(parent) != filepath.Clean(os.TempDir()) {
		t.Fatal("unexpected temporary VHD folder")
	}
	for _, current := range []string{os.TempDir(), parent, dir} {
		p, err := windows.UTF16PtrFromString(current)
		fail(t, err)
		flags, err := windows.GetFileAttributes(p)
		fail(t, err)
		if flags&windows.FILE_ATTRIBUTE_DIRECTORY == 0 || flags&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			t.Fatal("unexpected VHD directory type")
		}
	}
	path := filepath.Join(dir, "ledger.vhd")
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("expected new VHD")
	}
	name, err := windows.UTF16PtrFromString(path)
	fail(t, err)
	var h windows.Handle
	create := vhdCreate{version: 1, maximum: mountDiskBytes, sectorSize: sector}
	if unsafe.Sizeof(create) != 56 || unsafe.Sizeof(vhdType) != 20 {
		t.Fatal("unexpected virtual disk ABI")
	}
	// VIRTUAL_DISK_ACCESS_CREATE and FULL_PHYSICAL_ALLOCATION.
	code, _, _ := vhdAPI.NewProc("CreateVirtualDisk").Call(uintptr(unsafe.Pointer(&vhdType)), uintptr(unsafe.Pointer(name)), 0x100000, 0, 1, 0, uintptr(unsafe.Pointer(&create)), 0, uintptr(unsafe.Pointer(&h)))
	requireDiskResult(t, "create new fixed VHD", code)
	fail(t, windows.CloseHandle(h))
	info, err := os.Lstat(path)
	fail(t, err)
	if !info.Mode().IsRegular() || info.Size() != mountDiskBytes+sector {
		t.Fatal("not a fixed VHD")
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	fail(t, err)
	defer f.Close()
	actual, err := f.Stat()
	fail(t, err)
	if !os.SameFile(info, actual) {
		t.Fatal("VHD changed")
	}
	var footer [sector]byte
	_, err = f.ReadAt(footer[:], mountDiskBytes)
	fail(t, err)
	if string(footer[:8]) != "conectix" || binary.BigEndian.Uint64(footer[48:]) != mountDiskBytes || binary.BigEndian.Uint32(footer[60:]) != 2 {
		t.Fatal("unexpected fixed VHD footer")
	}
	// An inert MBR describes just the verified data region at the
	// original offset. No boot code, active flag or source disk identity.
	var mbr [sector]byte
	_, err = rand.Read(mbr[440:444])
	fail(t, err)
	if le.Uint32(mbr[440:]) == 0 {
		t.Fatal("missing test disk signature")
	}
	entry := mbr[446:462]
	copy(entry[1:4], []byte{0xfe, 0xff, 0xff})
	entry[4] = 7
	copy(entry[5:8], []byte{0xfe, 0xff, 0xff})
	le.PutUint32(entry[8:], mountStart/sector)
	le.PutUint32(entry[12:], scratchBytes/sector)
	mbr[510], mbr[511] = 0x55, 0xaa
	_, err = f.WriteAt(mbr[:], 0)
	fail(t, err)
	_, err = f.WriteAt(image, mountStart)
	fail(t, err)
	fail(t, f.Sync())
	fail(t, f.Close())
	return path
}

// The only attachment is read-only, without a drive letter and without
// permanent lifetime. Also close the owning handle if any check fails.
func inspectDisk(t *testing.T, path string, member int, inspect func(string)) {
	t.Helper()
	if member < -1 || member > 1 {
		t.Fatal("unexpected read-only inspection role")
	}
	name, err := windows.UTF16PtrFromString(path)
	fail(t, err)
	var h windows.Handle
	open := [2]uint32{1, 1}
	code, _, _ := vhdAPI.NewProc("OpenVirtualDisk").Call(uintptr(unsafe.Pointer(&vhdType)), uintptr(unsafe.Pointer(name)), 0xd0000, 0, uintptr(unsafe.Pointer(&open)), uintptr(unsafe.Pointer(&h)))
	requireDiskResult(t, "open read-only", code)
	defer func() {
		if err := windows.CloseHandle(h); err != nil {
			t.Errorf("close VHD: %v", err)
		}
	}()
	attach := [2]uint32{1, 0}
	const readOnly, noLetter = 1, 2
	code, _, _ = vhdAPI.NewProc("AttachVirtualDisk").Call(uintptr(h), 0, readOnly|noLetter, 0, uintptr(unsafe.Pointer(&attach)), 0)
	requireDiskResult(t, "attach read-only without a drive letter", code)
	defer func() {
		code, _, _ := vhdAPI.NewProc("DetachVirtualDisk").Call(uintptr(h), 0, 0)
		if code != 0 {
			t.Errorf("detach VHD: %v", syscall.Errno(code))
		}
	}()
	var physical [128]uint16
	size := uint32(unsafe.Sizeof(physical))
	code, _, _ = vhdAPI.NewProc("GetVirtualDiskPhysicalPath").Call(uintptr(h), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&physical[0])))
	requireDiskResult(t, "locate attached image", code)
	disk := windows.UTF16ToString(physical[:])
	number, err := strconv.Atoi(strings.TrimPrefix(disk, "\\\\.\\PhysicalDrive"))
	if err != nil || number < 2 || disk != fmt.Sprintf("\\\\.\\PhysicalDrive%d", number) {
		t.Fatal("unexpected attached image identity")
	}
	inspect(mountedRoot(t, path, number, member))
}

// The number comes from the owned VHD handle. Require Windows to map
// the same file and number to exactly the intended read-only partition.
func mountedRoot(t *testing.T, path string, number, member int) string {
	t.Helper()
	const inspect = `$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
$number=[int]$env:SIMM_INSPECT_NUMBER
if ($env:COMPUTERNAME -ne 'SIMM909-DST' -or $number -lt 2 -or (Test-Path 'HKLM:\SYSTEM\CurrentControlSet\Services\SimmVolLab')) {throw 'wrong guest for inspection'}
$label='SIMM909DRV'
if ($env:SIMM_INSPECT_MEMBER -ceq '-1') {
 if ((Get-Disk -Number 1).PartitionStyle -ne 'RAW') {throw 'unexpected scratch disk'}
} else {
 if ($env:SIMM_INSPECT_MEMBER -cnotin '0','1' -or $number -lt 3 -or !(Confirm-SecureBootUEFI) -or
     (Test-Path "$env:SystemRoot\System32\drivers\SimmVolLab.sys") -or $env:SIMM_SCRATCH_GUID -eq $env:SIMM_SECOND_GUID) {throw 'wrong paired guest'}
 if ($env:SIMM_INSPECT_MEMBER -ceq '1') {$label='SIMM909PAIR'}
 foreach ($i in 0,1) {
  $id=@($env:SIMM_SCRATCH_GUID,$env:SIMM_SECOND_GUID)[$i]
  $part=Get-Partition -DriveLetter (@('X','Y')[$i])
  $disk=Get-Disk -Number $part.DiskNumber
  if (!$id -or $part.Guid -ne $id -or $part.IsBoot -or $part.IsSystem -or $part.Size -ne 224MB -or $part.Offset -ne 24MB -or
      $disk.Number -ne ($i+1) -or $disk.IsSystem -or $disk.IsBoot -or $disk.Size -ne 256MB -or $disk.PartitionStyle -ne 'GPT' -or
      (Get-Volume -Partition $part).FileSystem) {throw 'wrong paired scratch layout'}
 }
}
$img=Get-DiskImage -ImagePath $env:SIMM_INSPECT_FILE
if (!$img.Attached -or $img.ImagePath -ne $env:SIMM_INSPECT_FILE -or $img.Number -ne $number) {throw 'wrong VHD attachment'}
$d=Get-Disk -Number $number
if ($d.IsBoot -or $d.IsSystem -or !$d.IsReadOnly -or $d.IsOffline -or $d.PartitionStyle -ne 'MBR' -or $d.Size -ne 256MB) {throw 'expected new read-only virtual disk'}
$p=@(Get-Partition -DiskNumber $number)
if ($p.Count -ne 1 -or $p[0].Offset -ne 24MB -or $p[0].Size -ne 224MB -or $p[0].IsSystem -or $p[0].IsBoot -or $p[0].DriveLetter -match '[A-Za-z]') {throw 'unexpected recovered partition'}
$v=Get-Volume -Partition $p[0]
if ($v.FileSystem -ne 'NTFS' -or $v.FileSystemLabel -cne $label -or !$v.Path -or $v.DriveLetter -match '[A-Za-z]') {throw 'expected named NTFS volume without a letter'}
[Console]::Write($v.Path)`
	sys, err := windows.GetSystemDirectory()
	fail(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(sys, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", inspect)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "SIMM_INSPECT_FILE="+path, "SIMM_INSPECT_NUMBER="+strconv.Itoa(number), "SIMM_INSPECT_MEMBER="+strconv.Itoa(member))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("inspect new VHD: %v: %.500s", err, out)
	}
	root := strings.TrimSpace(string(out))
	if !regexp.MustCompile(`(?i)^\\\\\?\\Volume\{[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\}\\$`).MatchString(root) {
		t.Fatal("missing volume GUID for mounted NTFS")
	}
	return root
}

func diskFileHash(t *testing.T, path string, expected [32]byte) [32]byte {
	t.Helper()
	f, err := os.Open(path)
	fail(t, err)
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.NewSectionReader(f, mountStart, scratchBytes))
	fail(t, err)
	if n != scratchBytes || !bytes.Equal(h.Sum(nil), expected[:]) {
		t.Fatal("VHD partition changed")
	}
	h.Reset()
	n, err = io.Copy(h, f)
	fail(t, err)
	if n != mountDiskBytes+sector {
		t.Fatal("VHD size changed")
	}
	var digest [32]byte
	copy(digest[:], h.Sum(nil))
	return digest
}

func verifyMountedLedger(t *testing.T, s PointSeal, image []byte) {
	t.Helper()
	assertGuest(t, "SIMM909-DST")
	if os.Getenv("SIMM_LEDGER_MOUNT") != "readonly" || os.Getenv("SIMM_LAB_RECOVERY") != "disposable" ||
		filepath.Clean(os.TempDir()) != "C:\\SIMM909Driver" || os.Getenv("SIMM_LEDGER_STEP") != "" ||
		os.Getenv("SIMM_VOLUME_TRIAL") != s.Tip.Stream.Epoch || !s.Seed.ledger() {
		t.Fatal("unexpected mounted check")
	}
	exe := verifiedLedgerTool(t, os.Getenv("SIMM_LEDGER_INSPECTOR"), os.Getenv("SIMM_LEDGER_HASH"))
	path := fixedDiskFile(t, image, s.After)
	before := diskFileHash(t, path, s.After)
	inspectDisk(t, path, -1, func(root string) {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.v", "-test.timeout=40s", "-test.run=^TestVolumeLedgerReceipt$")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		cmd.Env = append(os.Environ(), "SIMM_LEDGER_STEP=mounted", "SIMM_MOUNT_GUID="+root)
		out, err := cmd.CombinedOutput()
		if err != nil || !bytes.Contains(out, []byte("--- PASS: TestVolumeLedgerReceipt ")) ||
			!bytes.Contains(out, []byte("private continuation 65 matched the writer")) ||
			!bytes.Contains(out, []byte("SQLite verified by NTFS name")) || bytes.Contains(out, []byte("--- SKIP:")) {
			t.Fatalf("mounted application verification failed: %v: %.1200s", err, out)
		}
		t.Logf("read-only guest check: %s", out)
	})
	if diskFileHash(t, path, s.After) != before {
		t.Fatal("virtual disk file changed during inspection")
	}
	t.Logf("verified detached read-only NTFS image at %d, complete VHD SHA256 unchanged %x", s.Tip.Cursor, before)
}
