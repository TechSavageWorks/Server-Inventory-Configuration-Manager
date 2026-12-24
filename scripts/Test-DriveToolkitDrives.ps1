# Checks that Drive Toolkit leaves alone what holds together with other
# drives, with Windows' own tools as the judge. Runs inside the throwaway VM
# of Test-DriveToolkitVM.ps1 -Drives, on the empty drives that it added.
param([string]$TestBinary = 'C:\Lab\drive-toolkit.test.exe')
$ErrorActionPreference = 'Stop'
if ($env:COMPUTERNAME -ne 'DTK-TEST') { throw 'This runs only in the test VM' }
function Invoke-DiskPart([string[]]$Lines) {
    $script = Join-Path $env:TEMP 'diskpart.txt'
    Set-Content -LiteralPath $script -Encoding Ascii -Value $Lines
    $out = & diskpart.exe /s $script
    if ($LASTEXITCODE -ne 0) { throw ($out -join ' ') }
}
function Get-TestDisk([int64]$Bytes) {
    $disk = @(Get-Disk | Where-Object { $_.Size -eq $Bytes -and $_.PartitionStyle -eq 'RAW' -and -not $_.IsBoot -and -not $_.IsSystem })
    if ($disk.Count -ne 1) { throw "$($disk.Count) empty drives of $Bytes bytes" }
    return [int]$disk[0].Number
}
function Invoke-Test([string]$Name) {
    $ErrorActionPreference = 'Continue'
    $out = & $TestBinary '-test.v' '-test.run' ('^' + $Name + '$') 2>&1 | Out-String -Width 400
    Write-Output $out
    if ($LASTEXITCODE -ne 0 -or $out -notmatch ('(?m)^--- PASS: ' + $Name)) { throw "$Name failed" }
}

# Two drives that hold one dynamic volume together: Windows lists no
# partitions for them, and they must never look free.
$a, $b = (Get-TestDisk 3GB), (Get-TestDisk 4GB)
$lines = @()
foreach ($n in $a, $b) { $lines += "select disk $n", 'online disk noerr', 'attributes disk clear readonly noerr', 'convert gpt noerr', 'convert dynamic' }
Invoke-DiskPart ($lines + "create volume stripe size=600 disk=$a,$b", 'format fs=ntfs label="Striped" quick', 'assign letter=S')
[IO.File]::WriteAllText('S:\keep.txt', 'keep this')
Get-Disk | Format-Table Number, FriendlyName, PartitionStyle, Size | Out-String | Write-Output
$env:DRIVE_TOOLKIT_DYNAMIC, $env:DRIVE_TOOLKIT_LETTER = "$a,$b", 'S'
Invoke-Test 'TestMoveDynamicDisksAreNeverOffered'
if ([IO.File]::ReadAllText('S:\keep.txt') -ne 'keep this') { throw 'The dynamic volume was changed' }
Write-Output 'Dynamic drives: shown with their volume, refused and unchanged.'
Write-Output 'All drives checked'
