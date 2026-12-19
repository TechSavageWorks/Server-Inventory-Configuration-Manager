//go:build windows

package main

// Cold evidence for the foreground rehearsal. A powered-off attachment is
// inspected read-only. A live share definition and transaction history are
// used only as supplements. Both SQL files are hashed independently too.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

type tripMount struct {
	Number, Part int
	ID           string
	Done         bool
}
type tripCold struct {
	Files    []rvObject
	Database []rvObject
}

const tripMountPS = tripPSInput + `
$phase='powered-off disk'
$mounted=$false
$added=$false
try{
 $vm=Hyper-V\Get-VM -Id ([guid]$q.vm)
 $image=Hyper-V\Get-VHD -Path $q.path
 if($vm.State -ne 'Off' -or $vm.DvdDrives[0].Path -or $vm.HardDrives.Count -ne 1 -or $vm.HardDrives[0].Path -cne $q.path -or
   $image.Attached -or $image.ParentPath -or [string]$image.DiskIdentifier -ine $q.disk -or $image.Size -ne $q.size -or $image.VhdFormat -ne 'VHDX'){throw 'attachment'}
 $phase='unique local drive'
 if((Get-Disk|Where-Object Guid -eq $q.guid) -or (Get-PSDrive W -ErrorAction SilentlyContinue) -or (Get-Volume -DriveLetter W -ErrorAction SilentlyContinue)){throw 'in use'}
 $phase='read only image'
 $v=Hyper-V\Mount-VHD -Path $q.path -ReadOnly -NoDriveLetter -Passthru
 $mounted=$true
 Start-Sleep -Seconds 3
 $dn=$v.DiskNumber
 if($null -eq $dn -or $dn -lt 1){throw 'unknown disk'}
 $drive=Get-Disk -Number $dn
 if($drive.Size -ne $q.size -or !$drive.IsReadOnly -or $drive.IsBoot -or $drive.IsSystem -or $drive.Guid -ine $q.guid){throw 'wrong disk'}
 if($drive.IsOffline){$drive|Set-Disk -IsOffline $false}
 $phase='unique data partition'
 $parts=@(Get-Partition -DiskNumber $dn|Where-Object {$_.Type -eq 'Basic' -and $_.Size -gt ($q.size/2)})
 if($parts.Count -ne 1 -or [string]$parts[0].DriveLetter -match '^[a-zA-Z]$' -or !(Get-Disk -Number $dn).IsReadOnly -or !$parts[0].Guid){throw 'partition'}
 $part=$parts[0]
 $part|Add-PartitionAccessPath -AccessPath 'W:\'
 $added=$true
 $phase='read only evidence drive'
 if((Get-Partition -DriveLetter W).DiskNumber -ne $dn -or !(Get-Disk -Number $dn).IsReadOnly -or !(Test-Path -LiteralPath 'W:\P7Returned\Recovery\known.txt')){throw 'drive'}
 @{Number=$dn;Part=$part.PartitionNumber;ID=$part.Guid;Done=$true}|ConvertTo-Json -Compress
}catch{
 try{
  if($added -and (Get-Partition -DriveLetter W).DiskNumber -eq $dn){Remove-PartitionAccessPath -DiskNumber $dn -PartitionNumber $part.PartitionNumber -AccessPath 'W:\'}
  if($mounted -and (Hyper-V\Get-VHD -Path $q.path).DiskNumber -eq $dn){Hyper-V\Dismount-VHD -Path $q.path}
 }catch{$phase='inspection cleanup'}
 @{TripError=$phase}|ConvertTo-Json -Compress
}
`
const tripUnmountPS = tripPSInput + `
try{
 $m=$q.mount
 $v=Hyper-V\Get-VHD -Path $q.path
 $d=Get-Disk -Number $m.Number
 $p=Get-Partition -DriveLetter W
 if(!$v.Attached -or $v.DiskNumber -ne $m.Number -or [string]$v.DiskIdentifier -ine $q.disk -or $p.DiskNumber -ne $m.Number -or $p.PartitionNumber -ne $m.Part -or $p.Guid -ine $m.ID -or !$d.IsReadOnly -or $d.Guid -ine $q.guid){throw 'scope'}
 Remove-PartitionAccessPath -DiskNumber $m.Number -PartitionNumber $m.Part -AccessPath 'W:\'
 Hyper-V\Dismount-VHD -Path $q.path
 Start-Sleep -Seconds 3
 if((Hyper-V\Get-VHD -Path $q.path).Attached -or (Get-Disk|Where-Object Guid -eq $q.guid) -or (Get-Volume -DriveLetter W -ErrorAction SilentlyContinue)){throw 'detach'}
 @{Done=$true}|ConvertTo-Json -Compress
}catch{@{TripError='inspection detach'}|ConvertTo-Json -Compress}
`

func tripSQLFile(path string) (rvObject, error) {
	var o rvObject
	if err := rvSnapshotVolume(filepath.Dir(path)); err != nil {
		return o, err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return o, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err != nil {
		return o, err
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&(rvSkippedAttributes|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || info.NumberOfLinks != 1 || info.VolumeSerialNumber == 0 || (info.FileIndexHigh == 0 && info.FileIndexLow == 0) {
		return o, errors.New("unexpected database file")
	}
	if streams, e := replStreamNames(h); e != nil || len(streams) != 0 {
		return o, errors.New("check database streams")
	}
	sd, e := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e != nil || sd == nil || sd.String() == "" {
		return o, errors.New("database file security unavailable")
	}
	hash := sha256.New()
	bytes, e := io.Copy(hash, f)
	if e != nil || bytes <= 0 || bytes != (int64(info.FileSizeHigh)<<32|int64(info.FileSizeLow)) {
		return o, errors.New("database file read incomplete")
	}
	return rvObject{Kind: "file", Name: "SQL/" + filepath.Base(path), ID: fmt.Sprintf("ntfs-%08x-%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), Content: hex.EncodeToString(hash.Sum(nil)), Access: nativeHash(sd.String())}, nil
}
func tripDiskObjects(v rvInventory) []rvObject {
	var list []rvObject
	for _, o := range v.Objects {
		if o.Kind != "share" {
			list = append(list, o)
		}
	}
	return list
}
func (t *tripRun) cold(tag string, second bool, d tripData) (out tripCold, err error) {
	if err = d.validate(); err != nil {
		return out, err
	}
	h, err := t.machine()
	if err != nil {
		return out, err
	}
	node, path := h.Pair.Original, h.SourcePath
	if second {
		node, path = h.Pair.Replacement, h.TargetPath
	}
	if node.Power != "Off" || h.Observer.State != "Off" {
		return out, errAccessDrift
	}
	if err = t.intent(tag+"-read", node.VM); err != nil {
		return out, err
	}
	input := map[string]any{"vm": node.VM, "path": path, "disk": node.Disk, "size": node.Size, "guid": "{" + strings.TrimPrefix(strings.ToLower(t.table), "gpt:") + "}"}
	var m tripMount
	if err = tripPS(t.ctx, tripMountPS, input, &m); err != nil {
		return out, err
	}
	if !m.Done || m.Number <= 0 || m.Part <= 0 || m.ID == "" {
		return out, errors.New("inspect the read-only mount")
	}
	defer func() {
		input["mount"] = m
		var done tripMount
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if e := tripPS(closeCtx, tripUnmountPS, input, &done); e != nil || !done.Done {
			err = errors.Join(err, errors.New("observe the inspection drive before continuing"))
			return
		}
		if err == nil {
			err = t.mark(tag+"-disk", out)
		}
	}()
	inv, err := rvReadInventory(t.ctx, `W:\P7Returned`, rvInventory{Writes: []recoveryWrite{}})
	if err != nil {
		return out, err
	}
	out.Files = inv.Objects
	if nativeHash(out.Files) != nativeHash(tripDiskObjects(d.Inventory)) {
		return out, errors.New("contents, NTFS identities or permissions differ from live evidence")
	}
	for _, p := range d.Paths {
		item, e := tripSQLFile("W:" + p[2:])
		if e != nil {
			return out, e
		}
		out.Database = append(out.Database, item)
	}
	return out, nil
}

func (t *tripRun) coldPair(tag string, d tripData) (tripCold, error) {
	first, err := t.cold(tag+"-original", false, d)
	if err != nil {
		return first, err
	}
	second, err := t.cold(tag+"-replacement", true, d)
	if err != nil {
		return second, err
	}
	if nativeHash(first) != nativeHash(second) {
		return first, errors.New("the two frozen images differ")
	}
	return first, t.mark(tag+"-equal", map[string]any{"hash": nativeHash(first), "files": d.files(), "SQLFiles": len(first.Database)})
}

func tripFallback(ctx context.Context, src, dst string) (string, error) {
	f, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return "", errors.New("unavailable fallback source")
	}
	d, err := windows.UTF16PtrFromString(filepath.Dir(dst))
	if err != nil {
		return "", err
	}
	var free uint64
	if windows.GetDiskFreeSpaceEx(d, &free, nil, nil) != nil || free < uint64(info.Size())+(3<<30) {
		return "", errors.New("insufficient capacity for an independent fallback")
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	size, err := io.CopyBuffer(io.MultiWriter(out, h), f, make([]byte, 4<<20))
	if err == nil {
		err = out.Sync()
	}
	end := out.Close()
	if err != nil || end != nil || ctx.Err() != nil || size != info.Size() {
		return "", errors.New("fallback copy incomplete")
	}
	want := hex.EncodeToString(h.Sum(nil))
	got, err := tripDigest(dst)
	if err != nil || got != want {
		return "", errors.New("fallback failed read-back verification")
	}
	if err = os.Chmod(dst, 0400); err != nil {
		return "", err
	}
	return want, nil
}

func (t *tripRun) preserve() (string, error) {
	h, err := t.machine()
	if err != nil {
		return "", err
	}
	if !h.Pair.permits(accessRemoved) || h.Observer.State != "Off" {
		return "", errAccessDrift
	}
	if err = t.intent("fallback", h.Pair.Original.Disk); err != nil {
		return "", err
	}
	sum, err := tripFallback(t.ctx, h.SourcePath, filepath.Join(t.dir, "original.vhdx"))
	if err != nil {
		return "", err
	}
	return sum, t.mark("fallback-verified", sum)
}
func (t *tripRun) fallbackReady(sum string, source bool) error {
	path := filepath.Join(t.priorDirectory(), "original.vhdx")
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0200 != 0 {
		return errors.New("protected fallback no longer read-only")
	}
	digest, e := tripDigest(path)
	if e != nil || digest != sum {
		return errors.New("the original protected fallback changed")
	}
	if source {
		h, e := t.machine()
		if e != nil {
			return e
		}
		if !h.Pair.permits(accessReplacement) {
			return errAccessDrift
		}
		digest, e = tripDigest(h.SourcePath)
		if e != nil || digest != sum {
			return errors.New("the isolated original diverged before reverse copy")
		}
	}
	return nil
}
