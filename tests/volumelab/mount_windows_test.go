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
func withAttachedDisk(t *testing.T, path string, member int, inspect func(mountedDisk)) {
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
	if err != nil || number < 2 || (member >= 0 && number < 3) || disk != fmt.Sprintf("\\\\.\\PhysicalDrive%d", number) {
		t.Fatal("unexpected attached image identity")
	}
	inspect(mountedDisk{path: path, number: number, member: member})
}

// Read the two identities in one Windows storage session. Only report
// roots after validating the complete set, while the handles remain open.
const inspectAttachments = `$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
$phase='identity'
trap { [Console]::Error.Write($phase); exit 1 }
$paths=@($env:SIMM_INSPECT_FILE)
$numbers=@([int]$env:SIMM_INSPECT_NUMBER)
$labels=@('SIMM909DRV','SIMM909PAIR')
if ($env:COMPUTERNAME -cne 'SIMM909-DST' -or $numbers[0] -lt 2 -or
    (Test-Path 'HKLM:\SYSTEM\CurrentControlSet\Services\SimmVolLab')) {throw 'wrong guest for inspection'}
$phase='scratch'
if ($env:SIMM_INSPECT_MEMBER -ceq '-1') {
 if ($env:SIMM_INSPECT_SECOND -or $env:SIMM_INSPECT_SECOND_NUMBER -or
     (Get-Disk -Number 1).PartitionStyle -ne 'RAW') {throw 'unexpected scratch disk'}
} else {
 if ($env:SIMM_INSPECT_MEMBER -cne 'pair' -or $numbers[0] -lt 3 -or
     [int]$env:SIMM_INSPECT_SECOND_NUMBER -lt 3 -or !$env:SIMM_INSPECT_SECOND -or
     $paths[0] -eq $env:SIMM_INSPECT_SECOND -or $numbers[0] -eq [int]$env:SIMM_INSPECT_SECOND_NUMBER -or
     !(Confirm-SecureBootUEFI) -or (Test-Path "$env:SystemRoot\System32\drivers\SimmVolLab.sys") -or
     $env:SIMM_SCRATCH_GUID -eq $env:SIMM_SECOND_GUID) {throw 'wrong paired guest'}
 $paths+=$env:SIMM_INSPECT_SECOND
 $numbers+=[int]$env:SIMM_INSPECT_SECOND_NUMBER
 foreach ($i in 0,1) {
  $id=@($env:SIMM_SCRATCH_GUID,$env:SIMM_SECOND_GUID)[$i]
  $part=@(Get-Partition -DriveLetter (@('X','Y')[$i]))
  if (!$id -or $part.Count -ne 1 -or $part[0].Guid -ne $id -or $part[0].IsBoot -or $part[0].IsSystem -or
      $part[0].Size -ne 224MB -or $part[0].Offset -ne 24MB) {throw 'wrong paired scratch partition'}
  $disk=@(Get-Disk -Number $part[0].DiskNumber)
  $volume=@(Get-Volume -Partition $part[0])
  if ($disk.Count -ne 1 -or $disk[0].Number -ne ($i+1) -or $disk[0].IsSystem -or $disk[0].IsBoot -or
      $disk[0].Size -ne 256MB -or $disk[0].PartitionStyle -ne 'GPT' -or
      $volume.Count -ne 1 -or $volume[0].FileSystem) {throw 'wrong paired scratch layout'}
 }
}
# Collect the temporary disks before the inspector starts reading.
# The later idle check requires nonzero activity on every member.
$phase='counters'
$discovery=[Diagnostics.Stopwatch]::StartNew()
do {
 $rows=@(Get-CimInstance -ClassName Win32_PerfRawData_PerfDisk_PhysicalDisk)
 $ready=$true
 foreach ($number in $numbers) {
  $match=@($rows|Where-Object {($_.Name -split ' ',2)[0] -ceq [string]$number})
  if ($match.Count -gt 1) {throw 'ambiguous disk counter'}
  if (!$match.Count -or !$match[0].Timestamp_PerfTime -or !$match[0].Frequency_PerfTime) {$ready=$false}
 }
 if (!$ready) {Start-Sleep -Milliseconds 200}
} while (!$ready -and $discovery.Elapsed.TotalSeconds -lt 6)
if (!$ready) {throw 'missing disk counter'}
$roots=@()
for($i=0;$i -lt $paths.Count;$i++){
 $number=$numbers[$i]
 $phase="image-$i"
 $img=@(Get-DiskImage -ImagePath $paths[$i])
 if ($img.Count -ne 1 -or !$img[0].Attached -or $img[0].ImagePath -ne $paths[$i] -or $img[0].Number -ne $number) {throw 'wrong VHD attachment'}
 $phase="disk-$i"
 $d=@(Get-Disk -Number $number)
 if ($d.Count -ne 1 -or $d[0].Number -ne $number -or $d[0].IsBoot -or $d[0].IsSystem -or !$d[0].IsReadOnly -or
     $d[0].IsOffline -or $d[0].PartitionStyle -ne 'MBR' -or $d[0].Size -ne 256MB) {throw 'expected new read-only virtual disk'}
 $phase="partition-$i"
 $p=@(Get-Partition -DiskNumber $number)
 if ($p.Count -ne 1 -or $p[0].DiskNumber -ne $number -or $p[0].Offset -ne 24MB -or $p[0].Size -ne 224MB -or
     $p[0].IsSystem -or $p[0].IsBoot -or $p[0].DriveLetter -match '[A-Za-z]') {throw 'unexpected recovered partition'}
 $phase="volume-$i"
 $v=@(Get-Volume -Partition $p[0])
 if ($v.Count -ne 1 -or $v[0].FileSystem -ne 'NTFS' -or $v[0].FileSystemLabel -cne $labels[$i] -or
     !$v[0].Path -or $v[0].DriveLetter -match '[A-Za-z]') {throw 'expected named NTFS volume without a letter'}
 $roots+=$v[0].Path
}
$phase='output'
[Console]::Write(($roots -join [char]10))
exit 0`

type mountedDisk struct {
	path           string
	number, member int
}

func mountedRoots(t *testing.T, disks []mountedDisk) []string {
	t.Helper()
	var mode, second, secondNumber string
	switch len(disks) {
	case 1:
		if disks[0].member != -1 || disks[0].number < 2 {
			t.Fatal("expected single attachment")
		}
		mode = "-1"
	case 2:
		a, b := disks[0], disks[1]
		if a.member != 0 || b.member != 1 || a.number < 3 || b.number < 3 ||
			a.number == b.number || strings.EqualFold(a.path, b.path) {
			t.Fatal("expected distinct paired attachments in ledger order")
		}
		mode, second, secondNumber = "pair", b.path, strconv.Itoa(b.number)
	default:
		t.Fatal("unexpected attachment count")
	}
	sys, err := windows.GetSystemDirectory()
	fail(t, err)
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), inspectionLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(sys, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", inspectAttachments)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "SIMM_INSPECT_MEMBER="+mode,
		"SIMM_INSPECT_FILE="+disks[0].path, "SIMM_INSPECT_NUMBER="+strconv.Itoa(disks[0].number),
		"SIMM_INSPECT_SECOND="+second, "SIMM_INSPECT_SECOND_NUMBER="+secondNumber)
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	out, err := cmd.Output()
	elapsed := time.Since(start)
	contextErr := ctx.Err()
	roots, valid := inspectionRoots(len(disks), string(out), diagnostic.String(), err, contextErr, elapsed)
	if roots == nil {
		phase := diagnostic.String()
		if phase == "" {
			phase = "none"
		} else if !regexp.MustCompile(`^(identity|scratch|counters|(image|disk|partition|volume)-[01]|output)$`).MatchString(phase) {
			phase = "unknown"
		}
		t.Fatalf("read-only inspection failed, members=%d valid=%d elapsed=%s status=%d context=%v phase=%s", len(disks), valid, elapsed, cmd.ProcessState.ExitCode(), contextErr, phase)
	}
	t.Logf("read-only inspection verified members=%d elapsed_ns=%d", len(disks), elapsed.Nanoseconds())
	return roots
}

// A process can print valid paths before a failed exit or cancellation.
// Never hand out even a partial set of roots on an ambiguous completion.
func inspectionRoots(count int, stdout string, stderr string, processErr, contextErr error, elapsed time.Duration) ([]string, int) {
	roots := strings.Split(stdout, "\n")
	valid := 0
	for _, root := range roots {
		if mountedGUID.MatchString(root) {
			valid++
		}
	}
	if processErr != nil || contextErr != nil || elapsed >= inspectionLimit || stderr != "" ||
		(count != 1 && count != 2) || len(roots) != count || valid != count ||
		(count == 2 && strings.EqualFold(roots[0], roots[1])) {
		return nil, valid
	}
	return roots, valid
}

const inspectionLimit = 45 * time.Second

var mountedGUID = regexp.MustCompile(`(?i)^\\\\\?\\Volume\{[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\}\\$`)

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
	withAttachedDisk(t, path, -1, func(d mountedDisk) {
		root := mountedRoots(t, []mountedDisk{d})[0]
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
		awaitMountedIdle(t, d)
	})
	if diskFileHash(t, path, s.After) != before {
		t.Fatal("virtual disk file changed during inspection")
	}
	t.Logf("verified detached read-only NTFS image at %d, complete VHD SHA256 unchanged %x", s.Tip.Cursor, before)
}
