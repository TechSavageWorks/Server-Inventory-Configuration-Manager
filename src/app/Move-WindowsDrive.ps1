#Requires -Version 5.0
# Embedded in Drive Toolkit (rule 440). Read lists the drives of this
# computer. Prepare erases the one reviewed drive and creates the reviewed
# partitions on it. Old connects or disconnects the drive Windows was moved
# from, after the first start from the new one. Input is a typed plan on stdin; the copy itself, the boot
# files and everything after it is Go code.
param(
    [Parameter(Mandatory=$true)][ValidateSet('Read','Prepare','Old')][string]$Mode,
    [Parameter(Mandatory=$true)][string]$ResultPath
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$WarningPreference = 'SilentlyContinue'
$script:utf = New-Object System.Text.UTF8Encoding($false)
[Console]::InputEncoding = $script:utf
[Console]::OutputEncoding = $script:utf
$script:kinds = @{
    'c12a7328-f81f-11d2-ba4b-00a0c93ec93b' = 'start'
    'e3c9e316-0b5c-4db8-817d-f92df00215ae' = 'reserved'
    'de94bba4-06d1-4d40-a16a-bfd50179d6ac' = 'recovery'
    'ebd0a0a2-b9e5-4433-87c0-68b6b72699c7' = 'data'
}
# Dynamic volumes and Storage Spaces keep their own book of what lies where.
# A drive that carries either must never look like an ordinary or empty one.
function Get-MoveSpanned($Part) {
    if (([string]$Part.GptType).Trim('{}').ToLowerInvariant() -in @('5808c8aa-7e8f-42e0-85d2-e1e90434cfb3','af9b60a0-1431-4f62-bc68-3311714a69ad') -or [int]$Part.MbrType -eq 0x42) { return 'Dynamic' }
    if (([string]$Part.GptType).Trim('{}').ToLowerInvariant() -eq 'e75caf8f-f680-4cee-afa3-b001e56efc2d') { return 'Spaces' }
    return ''
}
function Get-MoveVolumePath($Part) {
    return [string](@($Part.AccessPaths | Where-Object { $_ -like '\\?\Volume{*' }) | Select-Object -First 1)
}
function Get-MoveText($Value) { return ([string]$Value).Trim() }
function Read-MoveDisk($Disk, [string[]]$PageDrives, $Devices) {
    $out = [ordered]@{
        number = [int]$Disk.Number; name = (Get-MoveText $Disk.FriendlyName); serial = (Get-MoveText $Disk.SerialNumber)
        uniqueId = (Get-MoveText $Disk.UniqueId); device = [string]$Devices[[int]$Disk.Number]; bus = [string]$Disk.BusType; bytes = [int64]$Disk.Size
        sector = [int64]$Disk.LogicalSectorSize; style = [string]$Disk.PartitionStyle; health = [string]$Disk.HealthStatus
        boot = [bool]$Disk.IsBoot; system = [bool]$Disk.IsSystem; offline = [bool]$Disk.IsOffline; readOnly = [bool]$Disk.IsReadOnly
        clustered = [bool]$Disk.IsClustered; pageFile = $false; parts = @()
    }
    foreach ($part in @(Get-Partition -DiskNumber $Disk.Number -ErrorAction SilentlyContinue | Sort-Object Offset)) {
        switch (Get-MoveSpanned $part) { 'Dynamic' { $out.style = 'Dynamic' } 'Spaces' { $out.bus = 'Spaces' } }
        $kind = 'other'
        if ($Disk.PartitionStyle -eq 'GPT') {
            $type = ([string]$part.GptType).Trim('{}').ToLowerInvariant()
            if ($script:kinds.ContainsKey($type)) { $kind = $script:kinds[$type] }
        } elseif ([int]$part.MbrType -in @(6,7,11,12)) { $kind = 'data' }
        $letter = [string]$part.DriveLetter
        if ($letter -notmatch '^[A-Za-z]$') { $letter = '' }
        $letter = $letter.ToUpperInvariant()
        if ($letter -and $PageDrives -contains $letter) { $out.pageFile = $true }
        $row = [ordered]@{
            number = [int]$part.PartitionNumber; offset = [int64]$part.Offset; bytes = [int64]$part.Size; kind = $kind; letter = $letter
            label = ''; fs = ''; used = [int64]0; cluster = [int64]0; guid = ([string]$part.Guid).Trim('{}').ToLowerInvariant(); volume = (Get-MoveVolumePath $part)
        }
        $vol = @($part | Get-Volume -ErrorAction SilentlyContinue)
        if ($vol.Count -eq 1) {
            $row.label = [string]$vol[0].FileSystemLabel
            $row.fs = ([string]$vol[0].FileSystem).ToUpperInvariant()
            $row.used = [int64]$vol[0].Size - [int64]$vol[0].SizeRemaining
            $row.cluster = [int64]$vol[0].AllocationUnitSize
        }
        $out.parts += $row
    }
    if ($out.style -eq 'Dynamic') { $out.parts = @() }
    return $out
}
function Read-MoveFacts {
    $facts = [ordered]@{ computer = $env:COMPUTERNAME; letter = $env:SystemDrive.Substring(0,1).ToUpperInvariant(); uefi = $false
        bitLocker = $false; recovery = $false; recoveryDisk = -1; recoveryPart = 0; disks = @(); block = '' }
    try {
        $query = "DriveLetter='" + $env:SystemDrive + "'"
        $ev = @(Get-CimInstance -Namespace 'root\CIMV2\Security\MicrosoftVolumeEncryption' -ClassName Win32_EncryptableVolume -Filter $query)
        $facts.bitLocker = ($ev.Count -eq 1 -and ([int]$ev[0].ProtectionStatus -ne 0 -or [int]$ev[0].ConversionStatus -ne 0))
    } catch { }
    $page = @()
    try { $page = @(Get-CimInstance -ClassName Win32_PageFileUsage | ForEach-Object { ([string]$_.Name).Substring(0,1).ToUpperInvariant() }) } catch { }
    # The labels are translated; the device path is not, and is missing when
    # Windows Recovery is off.
    try {
        $text = (& (Join-Path $env:SystemRoot 'System32\reagentc.exe') /info 2>&1) -join [Environment]::NewLine
        $loc = [regex]::Match($text, '(?im)\\GLOBALROOT\\device\\harddisk([0-9]+)\\partition([0-9]+)\\Recovery\\WindowsRE\\?\s*$')
        if ($loc.Success) {
            $facts.recovery = $true
            $facts.recoveryDisk = [int]$loc.Groups[1].Value
            $facts.recoveryPart = [int]$loc.Groups[2].Value
        }
    } catch { }
    $devices = @{}
    try { Get-CimInstance -ClassName Win32_DiskDrive | ForEach-Object { $devices[[int]$_.Index] = [string]$_.PNPDeviceID } } catch { }
    foreach ($disk in @(Get-Disk | Where-Object { $_.Size -gt 0 } | Sort-Object Number)) {
        $facts.disks += (Read-MoveDisk $disk $page $devices)
    }
    # Get-Disk leaves out dynamic disks. They are shown, and never offered.
    try {
        $known = @($facts.disks | ForEach-Object { $_.number })
        $kinds = @{}
        Get-PhysicalDisk | ForEach-Object { $kinds[[string]$_.DeviceId] = [string]$_.BusType }
        foreach ($disk in @(Get-CimInstance -ClassName Win32_DiskDrive | Where-Object { $_.Size -gt 0 -and $known -notcontains [int]$_.Index } | Sort-Object Index)) {
            $facts.disks += [ordered]@{ number = [int]$disk.Index; name = (Get-MoveText $disk.Model); serial = (Get-MoveText $disk.SerialNumber)
                uniqueId = ''; device = [string]$disk.PNPDeviceID; bus = [string]$kinds[[string]$disk.Index]; bytes = [int64]$disk.Size
                sector = [int64]$disk.BytesPerSector; style = 'Dynamic'; health = ''; boot = $false; system = $false; offline = $false
                readOnly = $false; clustered = $false; pageFile = $false; parts = @() }
        }
    } catch { }
    return $facts
}
function Confirm-MoveTarget($Want) {
    $disk = Get-Disk -Number ([int]$Want.number)
    if ([int64]$disk.Size -ne [int64]$Want.bytes -or (Get-MoveText $disk.UniqueId) -cne [string]$Want.uniqueId -or
        (Get-MoveText $disk.SerialNumber) -cne [string]$Want.serial -or (Get-MoveText $disk.FriendlyName) -cne [string]$Want.name) {
        throw 'A different drive now has this number. Nothing was erased. Refresh the list and choose the drive again.'
    }
    if ($disk.IsBoot -or $disk.IsSystem -or $disk.IsClustered) { throw 'Windows is using this drive. Nothing was erased.' }
    foreach ($part in @(Get-Partition -DiskNumber $disk.Number -ErrorAction SilentlyContinue)) {
        if (Get-MoveSpanned $part) { throw 'This drive is part of a dynamic volume or a storage pool. Nothing was erased.' }
    }
    $windows = Get-Partition -DriveLetter $env:SystemDrive.Substring(0,1)
    if (@($windows).DiskNumber -contains $disk.Number) { throw 'Windows runs from this drive. Nothing was erased.' }
    return $disk
}
function New-MoveLayout($Plan) {
    $disk = Confirm-MoveTarget $Plan.target
    $number = [int]$disk.Number
    if ($disk.IsOffline) { Set-Disk -Number $number -IsOffline $false }
    if ($disk.IsReadOnly) { Set-Disk -Number $number -IsReadOnly $false }
    $disk = Confirm-MoveTarget $Plan.target
    if ([string]$disk.PartitionStyle -ne 'RAW') { Clear-Disk -Number $number -RemoveData -RemoveOEM -Confirm:$false }
    $disk = Get-Disk -Number $number
    if ([string]$disk.PartitionStyle -eq 'RAW') { Initialize-Disk -Number $number -PartitionStyle GPT }
    elseif ([string]$disk.PartitionStyle -ne 'GPT') { Set-Disk -Number $number -PartitionStyle GPT }
    # Windows may add a reserved partition of its own; the plan has its own.
    foreach ($part in @(Get-Partition -DiskNumber $number -ErrorAction SilentlyContinue)) {
        Remove-Partition -DiskNumber $number -PartitionNumber $part.PartitionNumber -Confirm:$false
    }
    $made = @()
    foreach ($want in @($Plan.parts)) {
        $options = @{ DiskNumber = $number; Offset = [uint64]$want.offset; Size = [uint64]$want.bytes }
        if ($want.kind -eq 'reserved') { $options.GptType = '{e3c9e316-0b5c-4db8-817d-f92df00215ae}' }
        else { $options.AssignDriveLetter = $false }
        $part = New-Partition @options
        if ([int64]$part.Offset -ne [int64]$want.offset -or [int64]$part.Size -ne [int64]$want.bytes -or [int]$part.DiskNumber -ne $number) {
            throw 'Windows created a partition in a different place or size than planned.'
        }
        # The start and recovery partitions become hidden types at the very end.
        if ($want.kind -eq 'start') { $null = Format-Volume -Partition $part -FileSystem FAT32 -NewFileSystemLabel 'SYSTEM' -Confirm:$false -Force }
        if ($want.kind -eq 'recovery') { $null = Format-Volume -Partition $part -FileSystem NTFS -NewFileSystemLabel 'Recovery' -Confirm:$false -Force }
        $part = Get-Partition -DiskNumber $number | Where-Object { [int64]$_.Offset -eq [int64]$want.offset }
        if ([string]$part.DriveLetter -match '^[A-Za-z]$') {
            Remove-PartitionAccessPath -DiskNumber $number -PartitionNumber $part.PartitionNumber -AccessPath ([string]$part.DriveLetter + ':\')
        }
        $volume = Get-MoveVolumePath $part
        if (-not $volume -and $want.kind -ne 'reserved') { throw 'Windows did not open a new partition.' }
        $made += [ordered]@{ kind = [string]$want.kind; offset = [int64]$want.offset; bytes = [int64]$want.bytes; from = [int]$want.from
            letter = [string]$want.letter; label = [string]$want.label; guid = ([string]$part.Guid).Trim('{}').ToLowerInvariant(); volume = $volume }
    }
    return $made
}
function Set-MoveOldDrive($Want) {
    $disk = @(Get-Disk | Where-Object { [string]$Want.id -and (Get-MoveText $_.UniqueId) -ceq [string]$Want.id })
    if ($disk.Count -ne 1) { throw 'The old drive is not connected.' }
    if ($disk[0].IsBoot -or $disk[0].IsSystem) { throw 'Windows runs from this drive.' }
    $number = [int]$disk[0].Number
    if ($Want.how -eq 'use') {
        Set-Disk -Number $number -IsReadOnly $false
        Set-Disk -Number $number -IsOffline $false
        return
    }
    # Read-only is set while Windows does not have the drive open.
    if (-not $disk[0].IsOffline) { Set-Disk -Number $number -IsOffline $true }
    if ($Want.how -eq 'read') {
        Set-Disk -Number $number -IsReadOnly $true
        Set-Disk -Number $number -IsOffline $false
    }
}
$result = [ordered]@{ ok = $false; error = ''; facts = $null; parts = @() }
try {
    $request = ConvertFrom-Json -InputObject ([Console]::In.ReadLine())
    if ($Mode -eq 'Read') {
        if ($request.rescan) { Update-HostStorageCache }
        $result.facts = Read-MoveFacts
    } elseif ($Mode -eq 'Old') {
        Set-MoveOldDrive $request
    } else {
        $result.parts = @(New-MoveLayout $request)
    }
    $result.ok = $true
} catch { $result.error = $_.Exception.Message }
[IO.File]::WriteAllText($ResultPath, (ConvertTo-Json -InputObject $result -Depth 9 -Compress), $script:utf)
if (-not $result.ok) { exit 1 }
