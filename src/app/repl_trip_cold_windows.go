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
	return t.readCold(tag, node, path, d)
}

// The caller has reserved this read. The mount checks the exact offline
// image again and the deferred detach completes before the read returns.
func (t *tripRun) readCold(tag string, node accessNode, path string, d tripData) (out tripCold, err error) {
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
	return first, t.equalCold(tag, d, first, second)
}

func (t *tripRun) equalCold(tag string, d tripData, first, second tripCold) error {
	if nativeHash(first) != nativeHash(second) {
		return errors.New("the two frozen images differ")
	}
	return t.mark(tag+"-equal", map[string]any{"hash": nativeHash(first), "files": d.files(), "SQLFiles": len(first.Database)})
}

func tripFallback(ctx context.Context, src, dst string) (string, error) {
	return (tripPlan{}).saveFallback(ctx, src, dst)
}

func (p tripPlan) saveFallback(ctx context.Context, src, dst string) (string, error) {
	index, err := p.buildIndex(ctx)
	if err != nil {
		return "", err
	}
	return p.savePrepared(ctx, src, dst, index)
}
func (p tripPlan) savePrepared(ctx context.Context, src, dst string, index *tripDeltaIndex) (string, error) {
	return p.saveForBoot(ctx, src, dst, index, nil)
}
func (p tripPlan) saveForBoot(ctx context.Context, src, dst string, index *tripDeltaIndex, keep *tripBootPin) (string, error) {
	if keep != nil && (!p.ClientDrain || !p.delta() || keep.locked != nil || keep.src != nil || keep.plan != p) {
		return "", errTripDelta
	}
	if p.delta() != (index != nil) {
		return "", errTripDelta
	}
	if err := p.checkBase(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	f, err := tripReadDisk(src, false)
	if err != nil {
		return "", err
	}
	defer func() {
		if f != nil {
			f.file.Close()
		}
	}()
	d, err := windows.UTF16PtrFromString(filepath.Dir(dst))
	if err != nil {
		return "", err
	}
	need := uint64(f.size)
	if p.delta() {
		need = uint64(p.FallbackZIPMiB) << 20
	}
	var free uint64
	if windows.GetDiskFreeSpaceEx(d, &free, nil, nil) != nil || free < need+(3<<30) {
		return "", errors.New("insufficient capacity for an independent fallback")
	}
	name, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE|windows.GENERIC_READ, 0, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err != nil {
		return "", err
	}
	out := os.NewFile(uintptr(h), dst)
	want, err := p.writeFallback(ctx, f, out, index)
	if err == nil {
		err = out.Sync()
	}
	created, statErr := out.Stat()
	end := out.Close()
	if err != nil {
		return "", err
	}
	if statErr != nil || end != nil || !p.fallbackSizeOK(created.Size(), f.size) {
		return "", errors.New("fallback copy incomplete")
	}
	path, err := os.Lstat(dst)
	if err != nil || !path.Mode().IsRegular() || !os.SameFile(created, path) {
		return "", errors.New("fallback identity changed")
	}
	if err = os.Chmod(dst, 0400); err != nil {
		return "", err
	}
	// Durably close the writer first. Read the entire independent file back
	// through a new handle before admitting the replacement.
	if keep != nil {
		if index != nil && index.pin != nil {
			err = keep.receiveIndex(ctx, p, f, dst, want, index)
		} else {
			err = keep.receive(ctx, p, f, dst, want)
		}
		if err != nil {
			return "", err
		}
		f = nil // ownership transferred to the pinned proof
		return want, nil
	}
	if err = p.requireFallback(ctx, dst, want, nil); err != nil {
		return "", err
	}
	if err = f.valid(); err != nil {
		return "", err
	}
	return want, nil
}

func (t *tripRun) freshClientDrain() bool {
	p := t.plan
	return t.clientOverlap() && p.Retirement == "" && p.ReconciledOperation == "" && p.ReconciledDigest == "" &&
		p.ClosedHistory == "" && p.StoppedHistory == "" && p.StoppedProof == "" && t.observedReturn == nil
}

func tripSameColdPair(before, current tripHost) bool {
	return current.Pair.permits(accessRemoved) && current.Observer.State == "Off" && nativeHash(before) == nativeHash(current)
}

// Only the forward move of a fresh client-drain rehearsal can overlap
// these operations. The original must have been read and detached first.
// Only the replacement occupies W: while the archive reads the original.
func (t *tripRun) checkAndPreserve(index *tripDeltaIndex) (string, error) {
	overlap := t.freshClientDrain()
	var first tripCold
	var err error
	if overlap {
		first, err = t.cold("move-original", false, t.baseline)
	} else {
		_, err = t.coldPair("move", t.baseline)
	}
	if err != nil {
		return "", err
	}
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
	var keep *tripBootPin
	if t.plan.ClientDrain {
		if !index.fresh(t.plan, t.review.ID, nativeHash(t.review)) {
			return "", errTripDelta
		}
		if t.confirmation != nil || t.warm != nil || t.early != nil || t.moveSum != "" {
			return "", errTripDelta
		}
		keep = &tripBootPin{run: t.review.ID, plan: t.plan, scope: nativeHash(t.review)}
	}
	var times *tripColdTimes
	var inspect func() error
	if overlap {
		// Reserve both operations before starting either one. A missing
		// intent or changed pair cannot cause a second archive attempt.
		current, e := t.machine()
		if e != nil {
			return "", e
		}
		if !tripSameColdPair(h, current) {
			return "", errAccessDrift
		}
		if e = t.intent("move-replacement-read", current.Pair.Replacement.VM); e != nil {
			return "", e
		}
		times = new(tripColdTimes)
		inspect = func() error {
			times.InspectionStarted = time.Now().UTC()
			second, e := t.readCold("move-replacement", current.Pair.Replacement, current.TargetPath, t.baseline)
			times.InspectionFinished = time.Now().UTC()
			if e != nil {
				return fmt.Errorf("checking the replacement disk: %w", e)
			}
			return t.equalCold("move", t.baseline, first, second)
		}
	}
	plan, path := t.plan, filepath.Join(t.dir, t.plan.fallbackName())
	sum, err := tripSaveWithInspection(t.ctx, keep, inspect, func(ctx context.Context) (string, error) {
		if times != nil {
			times.CopyStarted = time.Now().UTC()
			defer func() { times.CopyFinished = time.Now().UTC() }()
		}
		return plan.saveForBoot(ctx, h.SourcePath, path, index, keep)
	})
	if err != nil {
		return "", err
	}
	t.warm = keep
	if err = t.recordIndexedProof(index, sum, times); err != nil {
		return "", err
	}
	return sum, t.mark("fallback-verified", sum)
}

// A failed inspection cancels the new archive. An archive error must
// never interrupt a mount or its cleanup. Always join the worker before
// releasing the pinned handles or publishing any recovery proof.
func tripSaveWithInspection(ctx context.Context, keep *tripBootPin, inspect func() error, save func(context.Context) (string, error)) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if inspect == nil {
		return save(ctx)
	}
	if keep == nil || keep.src != nil || keep.locked != nil {
		return "", errTripDelta
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan tripDigestResult, 1)
	go func() {
		value, err := save(child)
		done <- tripDigestResult{value, err}
	}()
	check := inspect()
	if check != nil {
		cancel()
	}
	saved := <-done
	if saved.err != nil {
		saved.err = fmt.Errorf("saving the recovery copy: %w", saved.err)
	}
	if err := errors.Join(check, saved.err, ctx.Err()); err != nil {
		keep.close()
		return "", err
	}
	if saved.value != keep.sum || keep.check() != nil {
		keep.close()
		return "", errTripDelta
	}
	return saved.value, nil
}

func (t *tripRun) fallbackReady(sum string, source bool) error {
	path := filepath.Join(t.priorDirectory(), t.plan.fallbackName())
	if !source {
		return t.plan.requireFallback(t.ctx, path, sum, nil)
	}
	h, e := t.machine()
	if e != nil {
		return e
	}
	if !h.Pair.permits(accessReplacement) {
		return errAccessDrift
	}
	if t.plan.delta() {
		return t.takeProof(h.SourcePath, path, sum)
	}
	original, e := tripReadDisk(h.SourcePath, false)
	if e != nil {
		return e
	}
	defer original.file.Close()
	if e = t.plan.requireFallback(t.ctx, path, sum, func(ctx context.Context) error {
		digest, err := original.digest(ctx, nil)
		if err != nil {
			return err
		}
		if digest != sum {
			return errors.New("the isolated original diverged before reverse copy")
		}
		return nil
	}); e != nil {
		return e
	}
	if e = original.valid(); e != nil {
		return e
	}
	return nil
}
