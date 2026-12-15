//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The storage provider can still be reading partition metadata after the
// last application handle closes. Keep both read-only VHDs attached until
// every validated disk has reported idle queues and unchanged read counts
// together across fresh samples. Use only performance data here. Another
// round of volume discovery could itself start new reads.
//
// This is a bounded observation, not an exclusion lock. The guest event
// log and detached file hashes remain independent acceptance checks.
const sampleMountedIO = `$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
$ids=@($env:SIMM_INSPECT_DISKS -split ',')
if ($ids.Count -notin 1,2 -or ($ids.Count -eq 2 -and $ids[0] -eq $ids[1])) {exit 2}
foreach ($id in $ids) {
 if ($id -cnotmatch '^[1-9][0-9]{0,4}$' -or [int]$id -lt ($ids.Count+1)) {exit 3}
}
$timer=[Diagnostics.Stopwatch]::StartNew()
$prior=@{}
$start=$null
$count=0
$stable=0
while ($timer.Elapsed.TotalSeconds -lt 12) {
 $rows=@(Get-CimInstance -ClassName Win32_PerfRawData_PerfDisk_PhysicalDisk)
 $now=$timer.ElapsedMilliseconds
 $count++
 $idle=$true
 $same=$true
 $fresh=$true
 $sample=@{}
 foreach ($id in $ids) {
  $disk=@($rows|Where-Object {($_.Name -split ' ',2)[0] -ceq $id})
  if ($disk.Count -gt 1) {exit 4}
  if (!$disk.Count) {
   if ($prior.ContainsKey($id)) {exit 5}
   $idle=$false
   continue
  }
  $v=$disk[0]
  if ($null -eq $v.CurrentDiskQueueLength -or $null -eq $v.DiskWritesPersec -or
      $null -eq $v.DiskWriteBytesPersec -or $v.DiskWritesPersec -or $v.DiskWriteBytesPersec) {exit 6}
  if (!$v.Timestamp_PerfTime -or !$v.Frequency_PerfTime -or !$v.DiskReadsPersec -or
      !$v.DiskReadBytesPersec -or $v.CurrentDiskQueueLength) {$idle=$false}
  $sample[$id]=$v
  if (!$prior.ContainsKey($id)) {$same=$false;continue}
  $old=$prior[$id]
  if ($v.Timestamp_PerfTime -lt $old.Timestamp_PerfTime -or $v.Frequency_PerfTime -ne $old.Frequency_PerfTime -or
      $v.DiskReadsPersec -lt $old.DiskReadsPersec -or $v.DiskReadBytesPersec -lt $old.DiskReadBytesPersec) {exit 7}
  if ($v.Timestamp_PerfTime -eq $old.Timestamp_PerfTime) {$fresh=$false}
  if ($v.DiskReadsPersec -ne $old.DiskReadsPersec -or $v.DiskReadBytesPersec -ne $old.DiskReadBytesPersec) {$same=$false}
 }
 $prior=$sample
 if (!$idle) {$start=$null;$stable=0}
 elseif (!$same -or $null -eq $start) {$start=$now;$base=$sample;$stable=1}
 elseif ($fresh) {
  $stable++
  $spanned=$true
  foreach ($id in $ids) {
   if (($sample[$id].Timestamp_PerfTime-$base[$id].Timestamp_PerfTime) -lt $sample[$id].Frequency_PerfTime) {$spanned=$false}
  }
  if ($spanned -and $stable -ge 3 -and ($now-$start) -ge 1000 -and $now -lt 12000) {
   [Console]::Write("$count $stable $($now-$start)")
   exit 0
  }
 }
 Start-Sleep -Milliseconds 200
}
$seen=$prior.Count
$readable=@($prior.Values|Where-Object {$_.DiskReadsPersec -and $_.DiskReadBytesPersec}).Count
$busy=@($prior.Values|Where-Object {$_.CurrentDiskQueueLength}).Count
[Console]::Write("samples=$count visible=$seen reads=$readable busy=$busy stable=$stable")
exit 8`

func awaitMountedIdle(t *testing.T, disks ...mountedDisk) {
	t.Helper()
	if len(disks) != 1 && len(disks) != 2 {
		t.Fatal("missing mounted disk")
	}
	var ids []string
	for i, d := range disks {
		if d.number < len(disks)+1 || d.number > 99999 || d.path == "" ||
			(len(disks) == 1 && d.member != -1) ||
			(len(disks) == 2 && (d.member != i || disks[0].number == disks[1].number)) {
			t.Fatal("unexpected inspection disk")
		}
		ids = append(ids, strconv.Itoa(d.number))
	}
	system, err := windows.GetSystemDirectory()
	fail(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
	defer cancel()
	start := time.Now()
	cmd := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", sampleMountedIO)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "SIMM_INSPECT_DISKS="+strings.Join(ids, ","))
	out, err := cmd.Output()
	elapsed := time.Since(start)
	total, stable, quiet, ok := idleSample(string(out), elapsed)
	if err != nil || ctx.Err() != nil || !ok {
		t.Fatalf("cannot verify idle read-only images, members=%d elapsed=%s error=%v observation=%.140q", len(ids), elapsed, err, out)
	}
	t.Logf("idle before detach members=%d samples=%d stable=%d quiet_ms=%d elapsed_ns=%d", len(ids), total, stable, quiet, elapsed.Nanoseconds())
}

func idleSample(out string, elapsed time.Duration) (total, stable, quiet int, ok bool) {
	n, err := fmt.Sscan(out, &total, &stable, &quiet)
	ok = err == nil && n == 3 && elapsed < 16*time.Second &&
		stable >= 3 && stable <= total && total <= 60 &&
		quiet >= 1000 && quiet < 12000 && int64(quiet) <= elapsed.Milliseconds() &&
		out == fmt.Sprintf("%d %d %d", total, stable, quiet)
	return
}

func checkIdleResults(t *testing.T) {
	t.Helper()
	for _, out := range []string{"3 3 1000", "8 5 1170"} {
		if _, _, _, ok := idleSample(out, 2*time.Second); !ok {
			t.Fatal("rejected complete idle observation")
		}
	}
	for _, out := range []string{"", "3 3", "3 3 999", "3 4 1000", "4 2 1001", "3 3 2001", "61 3 1000", "4 3 1000 extra", "3 03 1000", "3 3 1000\n"} {
		if _, _, _, ok := idleSample(out, 2*time.Second); ok {
			t.Fatal("accepted incomplete idle observation")
		}
	}
	if _, _, _, ok := idleSample("4 3 1000", 16*time.Second); ok {
		t.Fatal("accepted late idle result")
	}
}
