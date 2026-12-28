# Checks Drive Toolkit's tools for partitions and files on virtual disks with
# Windows' own tools as the judge. Test-DriveToolkitDrives.ps1 checks what must
# be left alone. Run on a throwaway machine only.
param([string]$TestBinary = '.\build\drive-toolkit.test.exe', [string]$Work = (Join-Path $env:TEMP 'drive-toolkit-tools'))
$ErrorActionPreference = 'Stop'
$binary = (Resolve-Path $TestBinary).Path
New-Item -ItemType Directory $Work -Force | Out-Null
$images = New-Object Collections.ArrayList
function Invoke-DiskPart([string[]]$Lines) {
    $script = Join-Path $Work 'diskpart.txt'
    Set-Content -LiteralPath $script -Encoding Ascii -Value $Lines
    $out = & diskpart.exe /s $script
    if ($LASTEXITCODE -ne 0) { throw ($out -join ' ') }
}
function New-TestDisk([string]$Name, [int]$SizeMB) {
    $path = Join-Path $Work $Name
    Invoke-DiskPart ('create vdisk file="' + $path + '" maximum=' + $SizeMB + ' type=expandable')
    $null = $images.Add($path)
    $null = Mount-DiskImage -ImagePath $path -NoDriveLetter
    return [int](Get-DiskImage -ImagePath $path | Get-Disk).Number
}
function Get-SpareLetter([string[]]$Not) {
    [char[]](90..71) | ForEach-Object { [string]$_ } | Where-Object { $_ -notin $Not -and -not (Test-Path ($_ + ':\')) } | Select-Object -First 1
}
function Invoke-Test([string]$Name) {
    & $binary '-test.v' '-test.run' ('^' + $Name + '$')
    if ($LASTEXITCODE -ne 0) { throw "$Name failed" }
}
try {
    # Every tool on an empty virtual drive.
    $env:DRIVE_TOOLKIT_TARGET = [string](New-TestDisk 'tools.vhdx' 3072)
    $env:DRIVE_TOOLKIT_PART = 'all'
    Invoke-Test 'TestMovePartitionToolsForReal'

    # Files moved to drives of both kinds, sorted, renamed, and all of it undone.
    $other = @()
    foreach ($kind in 'NTFS', 'exFAT') {
        $number = New-TestDisk ("files-$kind.vhdx") 1024
        Initialize-Disk -Number $number -PartitionStyle GPT
        $spare = Get-SpareLetter $other
        $part = New-Partition -DiskNumber $number -UseMaximumSize -DriveLetter $spare
        $null = Format-Volume -Partition $part -FileSystem $kind -NewFileSystemLabel $kind -Confirm:$false
        $other += $spare
    }
    $env:DRIVE_TOOLKIT_OTHER = $other -join ','
    Invoke-Test 'TestMoveFilesForReal'
    Invoke-Test 'TestMoveFilesSpeedForReal'
    Invoke-Test 'TestMoveFilesEndedForReal'

    # Folders moved with a link left behind, links of every kind, and moves
    # ended halfway.
    Invoke-Test 'TestMoveLinksFolderForReal'
    Invoke-Test 'TestMoveLinksForReal'
    Invoke-Test 'TestMoveLinksEndedForReal'

    # The program ends halfway through a shrink: the files must be the same
    # and the drive sound.
    $random = New-Object Random 11
    $sign = Join-Path $Work 'shrinking'
    $number = New-TestDisk 'shrink.vhdx' 4096
    Initialize-Disk -Number $number -PartitionStyle GPT
    $letter = Get-SpareLetter $other
    $part = New-Partition -DiskNumber $number -Size 3800MB -DriveLetter $letter
    $null = Format-Volume -Partition $part -FileSystem NTFS -NewFileSystemLabel 'Shrink' -Confirm:$false
    for ($i = 0; $i -lt 165; $i++) {
        $data = New-Object byte[] (20MB + $random.Next(1, 900000))
        $random.NextBytes($data)
        [IO.File]::WriteAllBytes($letter + ":\file$i.bin", $data)
    }
    # Most of what stays lies near the end and has to be moved.
    for ($i = 0; $i -lt 110; $i++) { if ($i % 10) { [IO.File]::Delete($letter + ":\file$i.bin") } }
    $files = { @(Get-ChildItem ($letter + ':\') -Filter '*.bin' | Sort-Object Name | ForEach-Object { $_.Name + ' ' + (Get-FileHash $_.FullName).Hash }) }
    $before = & $files
    $env:DRIVE_TOOLKIT_PART, $env:DRIVE_TOOLKIT_SIGN, $env:DRIVE_TOOLKIT_TARGET = 'shrink', $sign, [string]$number
    $run = Start-Process $binary -ArgumentList '-test.v', '-test.run', '^TestMovePartitionShrinkForReal$' -PassThru -NoNewWindow -RedirectStandardOutput "$sign.txt"
    $null = $run.Handle
    while (-not (Test-Path $sign) -and -not $run.HasExited) { Start-Sleep -Milliseconds 50 }
    $done = $run.WaitForExit(3500)
    if (-not $done) { $run.Kill() }
    Get-Content "$sign.txt" | Write-Output
    Write-Output $(if ($done) { 'The shrink was already finished.' } else { 'The program was ended halfway.' })
    # Windows goes on shrinking without the program. A chkdsk before that ends
    # takes the drive away from it halfway, and judges that instead.
    $wait = (Get-Date).AddMinutes(8)
    while (@(Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" | Where-Object { $_.CommandLine -match 'Move-WindowsDrive\.ps1' }).Count) {
        if ((Get-Date) -gt $wait) { throw 'Windows is still shrinking after 8 minutes' }
        Start-Sleep -Seconds 1
    }
    Start-Sleep -Seconds 3
    # The files first: a chkdsk that finds something ends the script.
    $after = & $files
    if ($before.Count -lt 60 -or (Compare-Object $before $after)) { throw 'Files differ after the interrupted shrink' }
    Write-Output "Shrink: $($after.Count) files the same."
    # Without /f it reads a snapshot, which Windows drops while it still moves
    # files. With /f it has the drive to itself, and 0 says nothing was wrong.
    $check = & chkdsk.exe ($letter + ':') /f /x
    if ($LASTEXITCODE -ne 0) { throw ("chkdsk ended with ${LASTEXITCODE}: " + ($check -join ' ')) }
    Write-Output "Shrink: chkdsk clean, $([int]((Get-Partition -DriveLetter $letter).Size / 1MB)) MB."
} finally {
    foreach ($path in $images) { Dismount-DiskImage -ImagePath $path -ErrorAction SilentlyContinue | Out-Null }
}
