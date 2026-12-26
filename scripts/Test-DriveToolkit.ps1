# Moves a small NTFS "system" partition and a data partition from one virtual
# disk to a larger one with Drive Toolkit's own code, then checks the result
# with Windows' tools. Run on a throwaway machine only.
param([string]$TestBinary = '.\build\drive-toolkit.test.exe', [string]$Work = (Join-Path $env:TEMP 'drive-toolkit-test'))
$ErrorActionPreference = 'Stop'
$binary = (Resolve-Path $TestBinary).Path
New-Item -ItemType Directory $Work -Force | Out-Null
function New-TestDisk([string]$Name, [int]$SizeMB) {
    $path = Join-Path $Work $Name
    $script = Join-Path $Work 'create.txt'
    Set-Content -LiteralPath $script -Encoding Ascii -Value ('create vdisk file="' + $path + '" maximum=' + $SizeMB + ' type=expandable')
    $out = & diskpart.exe /s $script
    if ($LASTEXITCODE -ne 0) { throw ($out -join ' ') }
    $null = Mount-DiskImage -ImagePath $path -NoDriveLetter
    return (Get-DiskImage -ImagePath $path | Get-Disk)
}
function Get-Hashes([string]$Root) {
    # Nobody may read System Volume Information, not even an administrator.
    Get-ChildItem -LiteralPath $Root -Force | Where-Object { $_.Name -notmatch '^(System Volume Information|\$RECYCLE\.BIN)$' } |
        Get-ChildItem -Recurse -File -Force |
        Sort-Object FullName | ForEach-Object { $_.FullName.Substring($Root.Length) + ' ' + (Get-FileHash -LiteralPath $_.FullName).Hash }
}
function Get-SpareLetter([string[]]$Not) {
    [char[]](90..71) | ForEach-Object { [string]$_ } | Where-Object { $_ -notin $Not -and -not (Test-Path ($_ + ':\')) } | Select-Object -First 1
}
try {
    $old = New-TestDisk 'old.vhdx' 6144
    Initialize-Disk -Number $old.Number -PartitionStyle GPT
    $null = New-Partition -DiskNumber $old.Number -Size 100MB -GptType '{c12a7328-f81f-11d2-ba4b-00a0c93ec93b}'
    $one = Get-SpareLetter @()
    $two = Get-SpareLetter @($one)
    $c = New-Partition -DiskNumber $old.Number -Size 4000MB -DriveLetter $one
    $null = Format-Volume -Partition $c -FileSystem NTFS -NewFileSystemLabel 'OldWindows' -Confirm:$false
    $d = New-Partition -DiskNumber $old.Number -Size 1000MB -DriveLetter $two
    $null = Format-Volume -Partition $d -FileSystem NTFS -NewFileSystemLabel 'Files' -Confirm:$false
    $random = New-Object Random 7
    foreach ($root in ($one + ':\'), ($two + ':\')) {
        New-Item -ItemType Directory (Join-Path $root 'a\b') -Force | Out-Null
        for ($i = 0; $i -lt 60; $i++) {
            $data = New-Object byte[] ($random.Next(1, 9000000))
            $random.NextBytes($data)
            [IO.File]::WriteAllBytes((Join-Path $root ('a\b\file' + $i + '.bin')), $data)
        }
        Set-Content -LiteralPath (Join-Path $root 'streams.txt') -Value 'main'
        Set-Content -LiteralPath (Join-Path $root 'streams.txt') -Stream 'second' -Value 'other'
        & compact.exe /c (Join-Path $root 'a\b\file3.bin') | Out-Null
        1..10 | ForEach-Object { Remove-Item (Join-Path $root ('a\b\file' + ($_ * 5) + '.bin')) }
    }
    # Data in very many small parts, as on a drive that was full for a long time.
    $small = (New-Item -ItemType Directory (Join-Path ($one + ':\') 'small')).FullName
    $data = New-Object byte[] 8192
    for ($i = 0; $i -lt 12000; $i++) { $random.NextBytes($data); [IO.File]::WriteAllBytes("$small\$i", $data) }
    for ($i = 0; $i -lt 12000; $i += 2) { [IO.File]::Delete("$small\$i") }
    $before = @(Get-Hashes ($one + ':\'))
    $beforeD = @(Get-Hashes ($two + ':\'))
    $new = New-TestDisk 'new.vhdx' 12288
    # The move keeps the old drive offline with the mark Windows itself writes.
    Set-Disk -Number $new.Number -IsOffline $true
    $device = (Get-CimInstance Win32_DiskDrive -Filter "Index=$($new.Number)").PNPDeviceID
    $key = "HKLM:\SYSTEM\CurrentControlSet\Enum\$device\Device Parameters\Partmgr"
    Get-ItemProperty -LiteralPath $key | Out-String | Write-Output
    if ((Get-ItemProperty -LiteralPath $key).Attributes -ne 1) { throw 'Windows does not keep an offline disk as expected' }
    Set-Disk -Number $new.Number -IsOffline $false
    if ((Get-ItemProperty -LiteralPath $key).Attributes -ne 0) { throw 'Windows does not keep an online disk as expected' }
    # What was on the new drive must not get in the way.
    Initialize-Disk -Number $new.Number -PartitionStyle MBR
    $null = New-Partition -DiskNumber $new.Number -Size 2000MB | Format-Volume -FileSystem NTFS -NewFileSystemLabel 'Junk' -Confirm:$false
    $env:DRIVE_TOOLKIT_READ = '1'
    $env:DRIVE_TOOLKIT_LETTER = $one
    $env:DRIVE_TOOLKIT_TARGET = [string]$new.Number
    & $binary '-test.v' '-test.run' '^TestMove(ReadsThisComputer|VirtualDisks|CopyWritesTheStartLastAndReadsBack)$'
    if ($LASTEXITCODE -ne 0) { throw 'The move failed' }
    # The test also changed files after the copy and caught up.
    $before = @(Get-Hashes ($one + ':\'))
    $beforeD = @(Get-Hashes ($two + ':\'))
    if (-not ($before -match 'later\\deeper\\new.bin')) { throw 'Nothing changed after the copy' }
    $parts = @(Get-Partition -DiskNumber $new.Number | Sort-Object Offset)
    $parts | Format-Table PartitionNumber, GptType, Offset, Size, DriveLetter, NoDefaultDriveLetter | Out-String | Write-Output
    $types = ($parts | ForEach-Object { ([string]$_.GptType).Trim('{}').Substring(0, 8) }) -join ' '
    if ($types -ne 'c12a7328 e3c9e316 de94bba4 ebd0a0a2 ebd0a0a2') { throw "Unexpected partitions: $types" }
    foreach ($want in @(@($parts[4], $before, $one, 'OldWindows'), @($parts[3], $beforeD, $two, 'Files'))) {
        $part, $hashes, $from, $label = $want
        $letter = Get-SpareLetter @($one, $two)
        Add-PartitionAccessPath -InputObject $part -AccessPath ($letter + ':\')
        $volume = Get-Volume -DriveLetter $letter
        if ($volume.FileSystemLabel -ne $label -or ($part.Size - $volume.Size) -gt 1MB) { throw "The volume is $($volume.Size) of $($part.Size) bytes, $($volume.FileSystemLabel)" }
        $after = @(Get-Hashes ($letter + ':\'))
        if ($after.Count -lt 50 -or (Compare-Object $hashes $after)) { throw "Files differ on $label" }
        if ((Get-Content -LiteralPath ($letter + ':\streams.txt') -Stream second) -ne 'other') { throw 'A named stream is missing' }
        $check = & chkdsk.exe ($letter + ':') /scan
        if ($LASTEXITCODE -ne 0) { throw ('chkdsk: ' + ($check -join ' ')) }
        $check = & chkdsk.exe ($letter + ':')
        if ($LASTEXITCODE -ne 0) { throw ('chkdsk: ' + ($check -join ' ')) }
        Remove-PartitionAccessPath -InputObject $part -AccessPath ($letter + ':\')
        Write-Output "$label moved: $($after.Count) files, $($volume.Size) bytes, chkdsk clean."
    }

    # Moving a partition: towards the end with the program killed twice, then
    # back to the start in one go.
    $disk = New-TestDisk 'shift.vhdx' 8192
    Initialize-Disk -Number $disk.Number -PartitionStyle GPT
    $null = New-Partition -DiskNumber $disk.Number -Size 1000MB | Format-Volume -FileSystem NTFS -NewFileSystemLabel 'First' -Confirm:$false
    $three = Get-SpareLetter @($one, $two)
    $part = New-Partition -DiskNumber $disk.Number -Size 4000MB -DriveLetter $three
    $null = Format-Volume -Partition $part -FileSystem NTFS -NewFileSystemLabel 'Shift' -Confirm:$false
    $root = $three + ':\'
    New-Item -ItemType Directory (Join-Path $root 'a\b') -Force | Out-Null
    for ($i = 0; $i -lt 120; $i++) {
        $data = New-Object byte[] ($random.Next(1, 40000000))
        $random.NextBytes($data)
        [IO.File]::WriteAllBytes((Join-Path $root ('a\b\file' + $i + '.bin')), $data)
    }
    1..20 | ForEach-Object { Remove-Item (Join-Path $root ('a\b\file' + ($_ * 5) + '.bin')) }
    $files = @(Get-Hashes $root)
    $part = Get-Partition -DriveLetter $three
    $first = [int64]$part.Offset
    $env:DRIVE_TOOLKIT_TARGET = [string]$disk.Number
    $env:DRIVE_TOOLKIT_SHIFT = ([string]$part.Guid).Trim('{}').ToLowerInvariant()
    foreach ($run in @(@(1GB, 300MB, 9, 0), @(0, 900MB, 9, 0), @(0, 0, 0, 1GB), @(-1GB, 0, 0, 0))) {
        $by, $die, $code, $place = $run
        $env:DRIVE_TOOLKIT_BY, $env:DRIVE_TOOLKIT_DIE = [string][int64]$by, [string][int64]$die
        & $binary '-test.v' '-test.run' '^TestMovePartitionForReal$'
        if ($LASTEXITCODE -ne $code) { throw "Moving a partition by $by ended with $LASTEXITCODE" }
        Get-Partition -DiskNumber $disk.Number | Format-Table PartitionNumber, GptType, Guid, Offset, Size, DriveLetter | Out-String | Write-Output
        if ($code -ne 0) {
            if (Test-Path -LiteralPath $root) { throw 'Windows opened a half-moved partition' }
            # As after a restart: Windows looks at the disk anew.
            $path = Join-Path $Work 'shift.vhdx'
            Dismount-DiskImage -ImagePath $path | Out-Null
            $null = Mount-DiskImage -ImagePath $path -NoDriveLetter
            $disk = Get-DiskImage -ImagePath $path | Get-Disk
            $env:DRIVE_TOOLKIT_TARGET = [string]$disk.Number
            continue
        }
        $now = Get-Partition -DiskNumber $disk.Number | Where-Object { ([string]$_.Guid).Trim('{}') -eq $env:DRIVE_TOOLKIT_SHIFT }
        if ([int64]$now.Offset -ne $first + $place -or [int64]$now.Size -ne 4000MB) { throw "The partition is at $($now.Offset)" }
        $kept = [string]$now.DriveLetter
        Write-Output "Letter before '$three', now '$kept'"
        if ($kept -ne $three) { Add-PartitionAccessPath -InputObject $now -AccessPath $root }
        if (Compare-Object $files @(Get-Hashes $root)) { throw 'Files differ after moving the partition' }
        $check = & chkdsk.exe ($three + ':')
        if ($LASTEXITCODE -ne 0) { throw ('chkdsk: ' + ($check -join ' ')) }
        [IO.File]::WriteAllText($root + 'new.txt', 'x')
        Remove-Item ($root + 'new.txt')
        Write-Output "Moved to $($now.Offset): $($files.Count) files the same, chkdsk clean."
    }
} finally {
    foreach ($name in 'shift.vhdx', 'new.vhdx', 'old.vhdx') { Dismount-DiskImage -ImagePath (Join-Path $Work $name) -ErrorAction SilentlyContinue | Out-Null }
}
