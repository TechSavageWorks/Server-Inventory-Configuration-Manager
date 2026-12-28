#Requires -Version 5.0
# Embedded in Drive Toolkit (rule 440). Read lists the drives of this
# computer. Prepare erases the one reviewed drive and creates the reviewed
# partitions on it. Old connects or disconnects the drive Windows was moved
# from, after the first start from the new one. Change makes one reviewed
# change to one partition (rule 449), and Limits says how small one can get. Input is a typed plan on stdin; the copy itself, the boot
# files and everything after it is Go code.
param(
    [Parameter(Mandatory=$true)][ValidateSet('Read','Prepare','Old','Change','Limits')][string]$Mode,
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
function Test-MoveSpaces($Disk) {
    return [string]$Disk.BusType -like '*Spaces*' -or [string]$Disk.CimInstanceProperties['BusType'].Value -eq '16'
}
# The letters of the drives Windows keeps a page file on. Windows is asked in
# two ways: one of them is enough to protect a drive.
function Get-MovePageDrives {
    $names, $asked = @(), 0
    try { $names += @(Get-CimInstance -ClassName Win32_PageFileUsage | ForEach-Object { [string]$_.Name }); $asked++ } catch { }
    try {
        $kept = Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Memory Management'
        $names += @($kept.ExistingPageFiles); $asked++
    } catch { }
    if (-not $asked) { throw 'Windows did not say where its page file is. Nothing was changed.' }
    return @($names | ForEach-Object { if ([string]$_ -match '([A-Za-z]):\\') { $Matches[1].ToUpperInvariant() } } | Select-Object -Unique)
}
# Right before a change, whatever the window thought: never a drive whose
# content lies on several drives, nor a page file.
function Assert-MoveOwn($Disk, [string[]]$Letters) {
    if ($Disk.IsClustered -or (Test-MoveSpaces $Disk)) { throw 'This drive belongs to Storage Spaces or a cluster. Nothing was changed.' }
    foreach ($part in @(Get-Partition -DiskNumber $Disk.Number -ErrorAction SilentlyContinue)) {
        if (Get-MoveSpanned $part) { throw 'This drive is part of a dynamic volume or a storage pool. Nothing was changed.' }
    }
    if ($Letters.Count) {
        $page = @(Get-MovePageDrives)
        foreach ($letter in $Letters) { if ($page -contains $letter) { throw 'Windows keeps its page file on this drive. Nothing was changed.' } }
    }
}
$script:others = @{
    '7c3457ef-0000-11aa-aa11-00306543ecac' = 'Mac (APFS)'
    '48465300-0000-11aa-aa11-00306543ecac' = 'Mac (HFS+)'
    '0fc63daf-8483-4772-8e79-3d69d8477de4' = 'Linux'
    'e6d6d379-f507-44c2-a23c-238f2a3df928' = 'Linux (LVM)'
    '0657fd6d-a4ab-43c4-84e5-0933c84b4f4f' = 'Linux swap'
    'a19d880f-05fc-4d3b-a006-743f0f84911e' = 'Linux RAID'
    '175' = 'Mac (HFS+)'; '131' = 'Linux'; '130' = 'Linux swap'; '142' = 'Linux (LVM)'
}
function Get-MoveVolumePath($Part) {
    return [string](@($Part.AccessPaths | Where-Object { $_ -like '\\?\Volume{*' }) | Select-Object -First 1)
}
function Get-MoveText($Value) { return ([string]$Value).Trim() }
function Read-MoveDisk($Disk, [string[]]$PageDrives, $Devices, $Locked) {
    $out = [ordered]@{
        number = [int]$Disk.Number; name = (Get-MoveText $Disk.FriendlyName); serial = (Get-MoveText $Disk.SerialNumber)
        uniqueId = (Get-MoveText $Disk.UniqueId); device = [string]$Devices[[int]$Disk.Number]; bus = [string]$Disk.BusType; bytes = [int64]$Disk.Size
        sector = [int64]$Disk.LogicalSectorSize; style = [string]$Disk.PartitionStyle; health = [string]$Disk.HealthStatus
        boot = [bool]$Disk.IsBoot; system = [bool]$Disk.IsSystem; offline = [bool]$Disk.IsOffline; readOnly = [bool]$Disk.IsReadOnly
        clustered = [bool]$Disk.IsClustered; pageFile = $false; parts = @()
    }
    if (Test-MoveSpaces $Disk) { $out.bus = 'Spaces' }
    foreach ($part in @(Get-Partition -DiskNumber $Disk.Number -ErrorAction SilentlyContinue | Sort-Object Offset)) {
        switch (Get-MoveSpanned $part) { 'Dynamic' { $out.style = 'Dynamic' } 'Spaces' { $out.bus = 'Spaces' } }
        $kind = 'other'; $about = ''
        if ($Disk.PartitionStyle -eq 'GPT') {
            $type = ([string]$part.GptType).Trim('{}').ToLowerInvariant()
            if ($script:kinds.ContainsKey($type)) { $kind = $script:kinds[$type] } else { $about = [string]$script:others[$type] }
        } elseif ([int]$part.MbrType -in @(6,7,11,12)) { $kind = 'data' } else { $about = [string]$script:others[[string][int]$part.MbrType] }
        $letter = [string]$part.DriveLetter
        if ($letter -notmatch '^[A-Za-z]$') { $letter = '' }
        $letter = $letter.ToUpperInvariant()
        if ($letter -and $PageDrives -contains $letter) { $out.pageFile = $true }
        $row = [ordered]@{
            number = [int]$part.PartitionNumber; offset = [int64]$part.Offset; bytes = [int64]$part.Size; kind = $kind; letter = $letter
            label = ''; fs = ''; used = [int64]0; cluster = [int64]0; guid = ([string]$part.Guid).Trim('{}').ToLowerInvariant(); volume = (Get-MoveVolumePath $part); about = $about
            needed = [bool]($part.IsBoot -or $part.IsSystem); pageFile = [bool]($letter -and $PageDrives -contains $letter); bitLocker = $false
        }
        $row.bitLocker = [bool]($row.volume -and $Locked -contains $row.volume)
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
    $locked = @()
    try {
        $locked = @(Get-CimInstance -Namespace 'root\CIMV2\Security\MicrosoftVolumeEncryption' -ClassName Win32_EncryptableVolume |
            Where-Object { [int]$_.ProtectionStatus -ne 0 -or [int]$_.ConversionStatus -ne 0 } | ForEach-Object { [string]$_.DeviceID })
    } catch { }
    $page = @()
    try { $page = @(Get-MovePageDrives) } catch { }
    # The labels are translated; the device path is not, and is missing when
    # Windows Recovery is off.
    try {
        # Windows Server 2012 R2 writes the success line to the error stream,
        # which must not end this reading (rule 475).
        $text = & {
            $ErrorActionPreference = 'Continue'
            @(& (Join-Path $env:SystemRoot 'System32\reagentc.exe') /info 2>&1 | ForEach-Object { [string]$_ }) -join [Environment]::NewLine
        }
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
        $facts.disks += (Read-MoveDisk $disk $page $devices $locked)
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
    Assert-MoveOwn $disk @(Get-Partition -DiskNumber $disk.Number -ErrorAction SilentlyContinue | ForEach-Object { [string]$_.DriveLetter } | Where-Object { $_ -match '^[A-Za-z]$' })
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
function Get-ChangePart($Want) {
    # The partition as it was reviewed, or nothing happens.
    $disk = Get-Disk -Number ([int]$Want.target.number)
    if ([int64]$disk.Size -ne [int64]$Want.target.bytes -or (Get-MoveText $disk.UniqueId) -cne [string]$Want.target.uniqueId -or
        (Get-MoveText $disk.SerialNumber) -cne [string]$Want.target.serial) {
        throw 'A different drive now has this number. Nothing was changed. Press Refresh and look again.'
    }
    $part = @(Get-Partition -DiskNumber $disk.Number | Where-Object { [int64]$_.Offset -eq [int64]$Want.part.offset })
    if ($part.Count -ne 1 -or [int64]$part[0].Size -ne [int64]$Want.part.bytes -or
        ([string]$part[0].Guid).Trim('{}').ToLowerInvariant() -cne [string]$Want.part.guid) {
        throw 'The partition changed since you looked at it. Nothing was changed. Press Refresh and look again.'
    }
    return $part[0]
}
function Assert-ChangeSafe($Part) {
    $letter = [string]$Part.DriveLetter
    if ($Part.IsBoot -or $Part.IsSystem -or $letter -eq $env:SystemDrive.Substring(0,1)) { throw 'Windows needs this partition. Nothing was changed.' }
    # Windows' own small partitions may go only from a drive it does not use.
    $disk = Get-Disk -Number $Part.DiskNumber
    if ([string]$Part.GptType -and [string]$Part.GptType -ne '{ebd0a0a2-b9e5-4433-87c0-68b6b72699c7}' -and ($disk.IsBoot -or $disk.IsSystem)) {
        throw 'This partition is protected. Nothing was changed.'
    }
}
function Format-ChangeVolume($Part, $Want) {
    $name = @{ 'NTFS' = 'NTFS'; 'EXFAT' = 'exFAT' }[[string]$Want.fs]
    if (-not $name) { throw 'Choose NTFS or exFAT.' }
    $options = @{ Partition = $Part; FileSystem = $name; Confirm = $false; Force = $true }
    if ([string]$Want.label) { $options.NewFileSystemLabel = [string]$Want.label }
    $done = Format-Volume @options
    if ([string]$done.FileSystem -ne $name) { throw 'Windows did not format the partition.' }
}
function Invoke-MoveChange($Want) {
    $number = [int]$Want.target.number
    if ($Want.do -eq 'setup') {
        $disk = Confirm-MoveTarget $Want.target
        if ([string]$disk.PartitionStyle -ne 'RAW') { throw 'This drive is already set up. Nothing was changed.' }
        Initialize-Disk -Number $number -PartitionStyle GPT
        if ([string](Get-Disk -Number $number).PartitionStyle -ne 'GPT') { throw 'Windows did not set up the drive.' }
        return ''
    }
    if ($Want.do -eq 'erase') {
        $disk = Confirm-MoveTarget $Want.target
        foreach ($part in @(Get-Partition -DiskNumber $number -ErrorAction SilentlyContinue)) {
            if ($part.IsBoot -or $part.IsSystem) { throw 'The computer needs this drive. Nothing was erased.' }
        }
        if ([string]$disk.PartitionStyle -ne 'RAW') { Clear-Disk -Number $number -RemoveData -RemoveOEM -Confirm:$false }
        if ([string](Get-Disk -Number $number).PartitionStyle -eq 'RAW') { Initialize-Disk -Number $number -PartitionStyle GPT }
        elseif ([string](Get-Disk -Number $number).PartitionStyle -ne 'GPT') { Set-Disk -Number $number -PartitionStyle GPT }
        $rest = @(Get-Partition -DiskNumber $number -ErrorAction SilentlyContinue | Where-Object { [string]$_.GptType -ne '{e3c9e316-0b5c-4db8-817d-f92df00215ae}' })
        if ($rest.Count -or [string](Get-Disk -Number $number).PartitionStyle -ne 'GPT') { throw 'Windows did not erase the whole drive.' }
        return ''
    }
    if ($Want.do -eq 'create') {
        $disk = Get-Disk -Number $number
        if ([int64]$disk.Size -ne [int64]$Want.target.bytes -or (Get-MoveText $disk.UniqueId) -cne [string]$Want.target.uniqueId) {
            throw 'A different drive now has this number. Nothing was changed. Press Refresh and look again.'
        }
        Assert-MoveOwn $disk @()
        $from = [int64]$Want.part.offset
        $to = $from + [int64]$Want.bytes
        foreach ($other in @(Get-Partition -DiskNumber $number -ErrorAction SilentlyContinue)) {
            if ([int64]$other.Offset -lt $to -and [int64]$other.Offset + [int64]$other.Size -gt $from -and [int]$other.MbrType -notin @(5,15)) {
                throw 'This room is no longer free. Nothing was changed. Press Refresh and look again.'
            }
        }
        $part = New-Partition -DiskNumber $number -Offset ([uint64]$from) -Size ([uint64]$Want.bytes) -AssignDriveLetter:$false
        try { Format-ChangeVolume $part $Want } catch {
            # Without a file system it would only be in the way.
            Get-Partition -DiskNumber $number | Where-Object { [int64]$_.Offset -eq $from } | Remove-Partition -Confirm:$false
            throw
        }
        $part = Get-Partition -DiskNumber $number | Where-Object { [int64]$_.Offset -eq $from }
        if ([string]$Want.letter) {
            if ([string]$part.DriveLetter -ne [string]$Want.letter) { Set-Partition -InputObject $part -NewDriveLetter ([string]$Want.letter) }
        }
        return ''
    }
    $part = Get-ChangePart $Want
    $volume = Get-MoveVolumePath $part
    if ([string]$Want.do -in @('delete','format','letter')) {
        Assert-MoveOwn (Get-Disk -Number $number) @([string]$part.DriveLetter | Where-Object { $_ -match '^[A-Za-z]$' })
    }
    switch ([string]$Want.do) {
        'delete' {
            Assert-ChangeSafe $part
            Remove-Partition -InputObject $part -Confirm:$false
            if (@(Get-Partition -DiskNumber $number -ErrorAction SilentlyContinue | Where-Object { [int64]$_.Offset -eq [int64]$Want.part.offset }).Count) { throw 'Windows did not delete the partition.' }
        }
        'format' { Assert-ChangeSafe $part; Format-ChangeVolume $part $Want }
        'letter' {
            Assert-ChangeSafe $part
            $old = [string]$part.DriveLetter
            if ([string]$Want.letter) { Set-Partition -InputObject $part -NewDriveLetter ([string]$Want.letter) }
            elseif ($old -match '^[A-Za-z]$') { Remove-PartitionAccessPath -InputObject $part -AccessPath ($old + ':\') }
        }
        'rename' { Get-Volume -Partition $part | Set-Volume -NewFileSystemLabel ([string]$Want.label) }
        'shrink' {
            if ([int64]$Want.bytes -ge [int64]$part.Size) { throw 'The partition would not get smaller.' }
            Resize-Partition -InputObject $part -Size ([uint64]$Want.bytes)
            $now = Get-Partition -DiskNumber $number | Where-Object { [int64]$_.Offset -eq [int64]$Want.part.offset }
            if ([int64]$now.Size -ne [int64]$Want.bytes) { throw ('The partition is now ' + $now.Size + ' bytes large, not ' + $Want.bytes + '.') }
        }
        'check' { return [string](Get-Volume -Partition $part | Repair-Volume -Scan) }
        'repair' { Assert-ChangeSafe $part; return [string](Get-Volume -Partition $part | Repair-Volume -OfflineScanAndFix) }
        default { throw 'This cannot be done here.' }
    }
    return ''
}
$result = [ordered]@{ ok = $false; error = ''; facts = $null; parts = @(); text = ''; limits = $null }
try {
    $request = ConvertFrom-Json -InputObject ([Console]::In.ReadLine())
    if ($Mode -eq 'Read') {
        if ($request.rescan) { Update-HostStorageCache }
        $result.facts = Read-MoveFacts
    } elseif ($Mode -eq 'Old') {
        Set-MoveOldDrive $request
    } elseif ($Mode -eq 'Change') {
        $result.text = [string](Invoke-MoveChange $request)
    } elseif ($Mode -eq 'Limits') {
        $size = Get-PartitionSupportedSize -InputObject (Get-ChangePart $request)
        $result.limits = [ordered]@{ least = [int64]$size.SizeMin; most = [int64]$size.SizeMax }
    } else {
        $result.parts = @(New-MoveLayout $request)
    }
    $result.ok = $true
} catch { $result.error = $_.Exception.Message }
[IO.File]::WriteAllText($ResultPath, (ConvertTo-Json -InputObject $result -Depth 9 -Compress), $script:utf)
if (-not $result.ok) { exit 1 }
