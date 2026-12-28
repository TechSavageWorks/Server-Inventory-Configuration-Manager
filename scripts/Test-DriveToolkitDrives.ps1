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

# Two drives in a storage pool, and the drive Windows makes of them.
$pooled = (Get-TestDisk 8GB), (Get-TestDisk 9GB)
$members = @(Get-PhysicalDisk | Where-Object { [int]$_.DeviceId -in $pooled -and $_.CanPool })
if ($members.Count -ne 2) { throw 'The drives cannot be pooled' }
$null = New-StoragePool -FriendlyName 'TestPool' -StorageSubSystemFriendlyName (Get-StorageSubSystem | Select-Object -First 1).FriendlyName -PhysicalDisks $members
$null = New-VirtualDisk -StoragePoolFriendlyName 'TestPool' -FriendlyName 'TestSpace' -ResiliencySettingName Simple -Size 2GB -ProvisioningType Fixed
$number = [int](Get-VirtualDisk -FriendlyName 'TestSpace' | Get-Disk).Number
Initialize-Disk -Number $number -PartitionStyle GPT
$null = Format-Volume -Partition (New-Partition -DiskNumber $number -Size 1500MB -DriveLetter T) -FileSystem NTFS -NewFileSystemLabel 'Space' -Confirm:$false
[IO.File]::WriteAllText('T:\keep.txt', 'keep this')
$env:DRIVE_TOOLKIT_POOL, $env:DRIVE_TOOLKIT_POOLED = [string]$number, ($pooled -join ',')
Invoke-Test 'TestMoveStorageSpacesAreNeverOffered'
if ([IO.File]::ReadAllText('T:\keep.txt') -ne 'keep this' -or (Get-StoragePool -FriendlyName 'TestPool').HealthStatus -ne 'Healthy') { throw 'The storage pool was changed' }
Write-Output 'Storage Spaces: refused and unchanged.'

# The drive Windows runs from and the one with its page file (E:). The rules
# are asked about them; nothing is ever requested for them.
Invoke-Test 'TestMoveWindowsAndPageFileAreProtected'
Write-Output 'Windows and its page file: protected.'
Write-Output 'All drives checked'
