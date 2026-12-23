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
    $parts = @(Get-Partition -DiskNumber $new.Number | Sort-Object Offset)
    $parts | Format-Table PartitionNumber, GptType, Offset, Size, DriveLetter, NoDefaultDriveLetter | Out-String | Write-Output
    $types = ($parts | ForEach-Object { ([string]$_.GptType).Trim('{}').Substring(0, 8) }) -join ' '
    if ($types -ne 'c12a7328 e3c9e316 ebd0a0a2 de94bba4 ebd0a0a2') { throw "Unexpected partitions: $types" }
    if (-not $parts[3].NoDefaultDriveLetter) { throw 'The recovery partition can get a letter' }
    foreach ($want in @(@($parts[2], $before, $one, 'OldWindows'), @($parts[4], $beforeD, $two, 'Files'))) {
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
} finally {
    foreach ($name in 'new.vhdx', 'old.vhdx') { Dismount-DiskImage -ImagePath (Join-Path $Work $name) -ErrorAction SilentlyContinue | Out-Null }
}
