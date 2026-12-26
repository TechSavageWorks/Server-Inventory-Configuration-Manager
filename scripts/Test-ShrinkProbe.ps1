# Finds out what a partition looks like when Windows' own shrink is cut off.
# Run on a throwaway machine only.
param([int]$Minutes = 20, [string]$Work = (Join-Path $env:TEMP 'shrink-probe'))
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory $Work -Force | Out-Null
Add-Type -TypeDefinition @'
using System; using System.IO; using System.Runtime.InteropServices; using Microsoft.Win32.SafeHandles;
public static class Probe {
  [DllImport("kernel32", SetLastError=true, CharSet=CharSet.Unicode)] static extern SafeFileHandle CreateFile(string n, uint a, uint s, IntPtr p, uint c, uint f, IntPtr t);
  [DllImport("kernel32", SetLastError=true)] static extern bool DeviceIoControl(SafeFileHandle h, uint c, byte[] i, int il, byte[] o, int ol, out int r, IntPtr v);
  public static byte[] Bitmap(string letter) {
    using (var h = CreateFile(@"\\.\" + letter + ":", 0x80000000, 7, IntPtr.Zero, 3, 0, IntPtr.Zero)) {
      if (h.IsInvalid) throw new System.ComponentModel.Win32Exception();
      var o = new byte[1 << 20]; int r;
      if (!DeviceIoControl(h, 0x9006F, new byte[8], 8, o, o.Length, out r, IntPtr.Zero)) throw new System.ComponentModel.Win32Exception();
      long n = BitConverter.ToInt64(o, 8); var b = new byte[(n + 7) / 8]; Array.Copy(o, 16, b, 0, b.Length); return b;
    }
  }
  // Marked used and freed by chkdsk (only lost room), and marked free though in use (dangerous).
  public static string Compare(byte[] a, byte[] b) {
    long lost = 0, danger = 0, first = -1, last = -1;
    for (long i = 0; i < Math.Min(a.Length, b.Length) * 8L; i++) {
      int x = a[i >> 3] >> (int)(i & 7) & 1, y = b[i >> 3] >> (int)(i & 7) & 1;
      if (x == y) continue; if (x > y) lost++; else danger++; if (first < 0) first = i; last = i;
    }
    return "used->free " + lost + ", free->used " + danger + ", clusters " + first + " to " + last;
  }
}
'@
$letter = 'S'
$random = New-Object Random
$until = (Get-Date).AddMinutes($Minutes)
$round = 0
$ways = 'offline', 'killed', 'chkdsk'
while ((Get-Date) -lt $until) {
    $way = $ways[$round % $ways.Count]; $round++
    $path = Join-Path $Work "p$round.vhdx"
    Set-Content (Join-Path $Work 'dp.txt') -Encoding Ascii -Value ('create vdisk file="' + $path + '" maximum=4096 type=expandable')
    $null = & diskpart.exe /s (Join-Path $Work 'dp.txt')
    $null = Mount-DiskImage -ImagePath $path -NoDriveLetter
    try {
        $number = [int](Get-DiskImage -ImagePath $path | Get-Disk).Number
        Initialize-Disk -Number $number -PartitionStyle GPT
        $part = New-Partition -DiskNumber $number -Size 3800MB -DriveLetter $letter
        $null = Format-Volume -Partition $part -FileSystem NTFS -NewFileSystemLabel 'Shrink' -Confirm:$false
        for ($i = 0; $i -lt 165; $i++) { $data = New-Object byte[] (20MB + $random.Next(1, 900000)); $random.NextBytes($data); [IO.File]::WriteAllBytes($letter + ":\file$i.bin", $data) }
        for ($i = 0; $i -lt 110; $i++) { if ($i % 10) { [IO.File]::Delete($letter + ":\file$i.bin") } }
        $files = { @(Get-ChildItem ($letter + ':\') -Filter '*.bin' | Sort-Object Name | ForEach-Object { $_.Name + ' ' + (Get-FileHash $_.FullName).Hash }) }
        $before = & $files
        $child = $null; $alive = ''; $grew = ''
        if ($way -ne 'control') {
            $least = [int64](Get-PartitionSupportedSize -DriveLetter $letter).SizeMin + 1MB
            $least -= $least % 1MB
            # What the app starts; ending the app does not end this.
            $child = Start-Process powershell.exe -ArgumentList '-NoProfile', '-Command', "Resize-Partition -DriveLetter $letter -Size $least" -PassThru -NoNewWindow
            $null = $child.Handle
            Start-Sleep -Seconds 3
        }
        if ($way -eq 'finish') { $null = $child.WaitForExit(600000) }
        elseif ($way -eq 'killed') { $child.Kill(); Start-Sleep -Seconds 20 }
        else { Start-Sleep -Seconds 20 }
        if ($child) { $alive = "child ended: $($child.HasExited)" }
        $w1 = (Get-CimInstance Win32_PerfRawData_PerfDisk_LogicalDisk -Filter "Name='${letter}:'").DiskWriteBytesPersec
        Start-Sleep -Seconds 1
        $w2 = (Get-CimInstance Win32_PerfRawData_PerfDisk_LogicalDisk -Filter "Name='${letter}:'").DiskWriteBytesPersec
        $grew = "wrote $([int](($w2 - $w1) / 1KB)) KB in the last second"
        $a = $null
        if ($way -in 'offline', 'killed') {
            Set-Disk -Number $number -IsOffline $true
            if ($child -and -not $child.HasExited) { $null = $child.WaitForExit(60000) }
            Set-Disk -Number $number -IsOffline $false
            $back = Get-Partition -DiskNumber $number | Where-Object Type -eq 'Basic'
            if (-not $back.DriveLetter) { $back | Set-Partition -NewDriveLetter $letter }
            for ($i = 0; $i -lt 50 -and -not (Test-Path ($letter + ':\')); $i++) { Start-Sleep -Milliseconds 200 }
            $a = [Probe]::Bitmap($letter)
        }
        $check = & chkdsk.exe ($letter + ':') /f /x
        $code = $LASTEXITCODE
        $kind = if ($a) { [Probe]::Compare($a, [Probe]::Bitmap($letter)) } else { '' }
        $after = & $files
        $same = -not (Compare-Object $before $after)
        Write-Output "PROBE $way | $alive | $grew | chkdsk $code | files same: $same ($($after.Count)) | $([int]((Get-Partition -DriveLetter $letter).Size / 1MB)) MB | $kind"
        if ($code -ne 0) { $check | Where-Object { $_ -match 'correct|error|mark|Bitmap|problem' } | ForEach-Object { Write-Output "PROBE   $($_.Trim())" } }
        if ($child -and -not $child.HasExited) { $child.Kill() }
    } catch { Write-Output "PROBE $way failed: $($_.Exception.Message)" }
    finally {
        Dismount-DiskImage -ImagePath $path -ErrorAction SilentlyContinue | Out-Null
        Remove-Item $path -Force -ErrorAction SilentlyContinue
    }
}
