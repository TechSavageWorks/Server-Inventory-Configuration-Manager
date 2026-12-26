#Requires -Version 3.0
# Embedded Windows Target Service engine. The input is a typed, server-reviewed
# plan on stdin. No credentials, scripts, commands or paths come from the UI.
param(
    [Parameter(Mandatory=$true)][ValidateSet('Read','Apply')][string]$Mode,
    [Parameter(Mandatory=$true)][string]$ResultPath,
    [Parameter(Mandatory=$true)][string]$WorkPath
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$WarningPreference = 'SilentlyContinue'
$script:reType = 'de94bba4-06d1-4d40-a16a-bfd50179d6ac'
$script:basicType = 'ebd0a0a2-b9e5-4433-87c0-68b6b72699c7'
$script:utf = New-Object System.Text.UTF8Encoding($false)
[Console]::InputEncoding = $script:utf
[Console]::OutputEncoding = $script:utf
$script:history = New-Object System.Collections.ArrayList
$script:backup = ''
function Write-GrowthStep([string]$Text) {
    $line = ([DateTime]::UtcNow.ToString('u') + ' ' + $Text)
    [void]$script:history.Add($line)
    [Console]::Out.WriteLine($line)
    [Console]::Out.Flush()
    if ($Mode -eq 'Apply') {
        try { [IO.File]::AppendAllText((Join-Path $WorkPath 'steps.log'),$line + [Environment]::NewLine,$script:utf) } catch { }
    }
}
function Get-GrowthHash([string]$Path) {
    $hash = [Security.Cryptography.SHA256]::Create()
    $stream = [IO.File]::OpenRead($Path)
    try { return ([BitConverter]::ToString($hash.ComputeHash($stream))).Replace('-','') }
    finally { $stream.Dispose(); $hash.Dispose() }
}
# Only the exit code says whether a Windows tool failed. Some write their
# success line to the error stream (reagentc on Windows Server 2012 R2), and
# Windows PowerShell stops on that line while errors are set to stop.
function Invoke-GrowthNative([string]$Path,[string[]]$Options) {
    $ErrorActionPreference = 'Continue'
    $global:LASTEXITCODE = -1
    $lines = @(& $Path @Options 2>&1 | ForEach-Object { [string]$_ })
    return @{ Code = $global:LASTEXITCODE; Lines = $lines }
}
function Invoke-GrowthReagent([string[]]$Options) {
    $run = Invoke-GrowthNative (Join-Path $env:SystemRoot 'System32\reagentc.exe') $Options
    if ($run.Code -ne 0) { throw ('Windows Recovery could not complete ' + $Options[0] + '. ' + ($run.Lines -join ' ').Trim()) }
    return ($run.Lines -join [Environment]::NewLine)
}
function Get-GrowthRegistration {
    $text = Invoke-GrowthReagent @('/info')
    # REAgentC has localized labels. The device path is invariant and is
    # absent when Windows RE is disabled. Reject custom image directories.
    $loc = [regex]::Matches($text, '(?im)\\GLOBALROOT\\device\\harddisk([0-9]+)\\partition([0-9]+)\\Recovery\\WindowsRE\\?\s*$')
    if ($loc.Count -ne 1 -or $text -match '(?im)Windows RE status\s*:\s*Disabled') { throw 'Windows Recovery is disabled, missing or uses a custom location.' }
    return @{ Disk = [int]$loc[0].Groups[1].Value; Part = [int]$loc[0].Groups[2].Value }
}
function Get-GrowthKind($Disk,$Part) {
    if ($Disk.PartitionStyle -eq 'GPT') {
        $kind = ([string]$Part.GptType).Trim('{}')
        if ($kind -eq $script:reType) { return 'recovery' }
        if ($kind -eq $script:basicType) { return 'data' }
    } elseif ($Disk.PartitionStyle -eq 'MBR') {
        if ([int]$Part.MbrType -eq 39) { return 'recovery' }
        if ([int]$Part.MbrType -eq 7) { return 'data' }
    }
    return 'other'
}
function Get-GrowthLetter($Part) {
    $value = [string]$Part.DriveLetter
    if ($value -match '^[A-Za-z]$') { return $value.ToUpperInvariant() }
    return ''
}
function Get-GrowthDiskKey($Disk) {
    $id = if ($Disk.PartitionStyle -eq 'GPT') { ([string]$Disk.Guid).Trim('{}') } else { [string]$Disk.Signature }
    if (-not $id -or $id -eq '0' -or $id -eq [Guid]::Empty.ToString()) { throw 'The disk has no stable GPT identifier or MBR signature.' }
    return ('{0}|{1}|{2}|{3}|{4}' -f $Disk.Number,$Disk.PartitionStyle,$id,$Disk.UniqueId,$Disk.SerialNumber)
}
function Get-GrowthPartKey($Part) {
    return ('{0}|{1}|{2}|{3}|{4}|{5}|{6}' -f $Part.PartitionNumber,$Part.Offset,$Part.Size,$Part.Guid,$Part.GptType,$Part.MbrType,(Get-GrowthLetter $Part))
}
# The volume's own identifier. Get-Volume has no UniqueId before Windows
# Server 2016, so there it is the volume name that Windows gave this letter
# (\\?\Volume{...}\). Every other source that names the volume must agree.
function Get-GrowthVolumeKey($Volume,$Named,$Part) {
    if ($Volume.UniqueId) { return [string]$Volume.UniqueId }
    $form = '^\\\\\?\\Volume\{[0-9A-Fa-f-]{36}\}\\$'
    $id = [string]$Named.DeviceID
    if ($id -notmatch $form) { throw 'Windows does not give this volume a stable identifier. The drive cannot be extended.' }
    $others = @(@($Volume.Path) + @($Part.AccessPaths) | Where-Object { [string]$_ -match $form })
    if (-not $others.Count -or @($others | Where-Object { [string]$_ -ne $id }).Count) {
        throw 'Windows names different volumes for this drive letter. Rescan before continuing.'
    }
    return $id
}
function Confirm-GrowthUnencrypted([string]$Letter) {
    # On Windows Server the BitLocker feature is optional. In its absence
    # the native target also requires a plain NTFS boot sector on the disk.
    if (Get-Command -Name Get-BitLockerVolume -ErrorAction SilentlyContinue) {
        $bl = Get-BitLockerVolume -MountPoint ($Letter + ':') -ErrorAction Stop
        if (-not $bl -or [string]$bl.VolumeStatus -ne 'FullyDecrypted' -or [int]$bl.ProtectionStatus -ne 0 -or [int]$bl.LockStatus -ne 0) {
            throw 'BitLocker is protecting, converting or locking this drive. The drive cannot be extended.'
        }
    } elseif (Test-Path -LiteralPath (Join-Path $env:SystemRoot 'System32\manage-bde.exe')) {
        $query = "DriveLetter='" + $Letter + ":'"
        $ev = @(Get-CimInstance -Namespace 'root\CIMV2\Security\MicrosoftVolumeEncryption' -ClassName Win32_EncryptableVolume -Filter $query)
        if ($ev.Count -ne 1 -or $ev[0].ProtectionStatus -ne 0 -or $ev[0].ConversionStatus -ne 0) {
            throw 'Windows could not confirm that this drive is fully decrypted.'
        }
    }
}
function Read-GrowthFacts([string]$Letter) {
    if (-not $Letter) { $Letter = $env:SystemDrive.Substring(0,1) }
    if ($Letter -cnotmatch '^[A-Z]$') { throw 'Choose a drive letter.' }
    $facts = [ordered]@{
        computer = $env:COMPUTERNAME; letter = $Letter; system = (($Letter + ':') -eq $env:SystemDrive)
        machine = ''; macs = @(); letters = @(); disk = -1; diskBytes = [int64]0; serial = ''; style = ''; layout = ''
        part = 0; parts = @(); bytes = [int64]0; sizeMax = [int64]0; clusterBytes = [int64]0; recovery = 0; imageBytes = [int64]0; recoveryIssue = ''; block = ''
    }
    try {
        $facts.letters = @(Get-Volume | Where-Object { $_.DriveType -eq 'Fixed' -and $_.DriveLetter -match '^[A-Za-z]$' } | ForEach-Object { [string]$_.DriveLetter } | Sort-Object -Unique)
        $os = @(Get-Partition -DriveLetter $Letter)
        if ($os.Count -ne 1) { throw 'This letter must belong to one basic disk partition.' }
        $os = $os[0]
        $disk = Get-Disk -Number $os.DiskNumber
        $vol = Get-Volume -DriveLetter $Letter
        $facts.disk = [int]$disk.Number; $facts.diskBytes = [int64]$disk.Size
        $facts.style = [string]$disk.PartitionStyle; $facts.serial = ([string]$disk.SerialNumber).Trim()
        $facts.part = [int]$os.PartitionNumber; $facts.bytes = [int64]$os.Size
        $facts.volumeBytes = [int64]$vol.Size; $facts.freeBytes = [int64]$vol.SizeRemaining
        if ($disk.IsOffline -or $disk.IsReadOnly -or $disk.IsClustered -or $disk.HealthStatus -ne 'Healthy' -or
            $disk.PartitionStyle -notin @('MBR','GPT') -or $disk.BusType -in @('Spaces','iSCSI','Fibre Channel') -or
            ($disk.BusType -eq 'File Backed Virtual' -and ($facts.system -or $disk.IsBoot -or $disk.IsSystem)) -or
            $os.IsReadOnly -or $os.IsOffline -or $os.IsHidden -or ($os.IsSystem -and -not $facts.system) -or
            $vol.DriveType -ne 'Fixed' -or $vol.FileSystem -ne 'NTFS' -or $vol.HealthStatus -ne 'Healthy' -or
            (Get-GrowthKind $disk $os) -ne 'data') {
            throw 'Only a healthy, writable, local basic NTFS drive on GPT or MBR can be extended.'
        }
        $wvol = @(Get-CimInstance -ClassName Win32_Volume -Filter ("DriveLetter='" + $Letter + ":'"))
        if ($wvol.Count -ne 1 -or $wvol[0].DirtyBitSet -ne $false) { throw 'Windows cannot confirm a clean NTFS volume. Resolve filesystem errors first.' }
        $volumeKey = Get-GrowthVolumeKey $vol $wvol[0] $os
        $facts.clusterBytes = [int64]$wvol[0].BlockSize
        if ($facts.clusterBytes -lt 512) { throw 'The NTFS allocation unit size could not be read.' }
        Confirm-GrowthUnencrypted $Letter
        $all = @(Get-Partition -DiskNumber $disk.Number | Sort-Object Offset)
        $layout = @((Get-GrowthDiskKey $disk), $volumeKey)
        $following = $null
        foreach ($part in $all) {
            $layout += (Get-GrowthPartKey $part)
            $kind = Get-GrowthKind $disk $part
            if ($disk.PartitionStyle -eq 'MBR' -and [int]$part.MbrType -in @(5,15,66,133)) { throw 'Extended and dynamic partitions need a manual review.' }
            $facts.parts += @{ number = [int]$part.PartitionNumber; offset = [int64]$part.Offset; bytes = [int64]$part.Size; kind = $kind; letter = (Get-GrowthLetter $part) }
            if (-not $following -and $part.Offset -gt $os.Offset) { $following = $part }
        }
        $facts.sizeMax = [int64](Get-PartitionSupportedSize -DriveLetter $Letter).SizeMax
        if ($facts.system -and $following -and (Get-GrowthKind $disk $following) -eq 'recovery') {
            try {
                $registration = Get-GrowthRegistration
                if ($registration.Disk -ne $disk.Number -or $registration.Part -ne $following.PartitionNumber -or
                    $following.IsSystem -or $following.IsBoot -or $following.IsActive -or $following.IsReadOnly -or $following.IsOffline -or
                    (Get-GrowthLetter $following) -or @($following.AccessPaths | Where-Object { $_ -and $_ -notlike '\\?\Volume{*' }).Count) {
                    throw 'The blocking partition is not exclusively the registered Windows Recovery partition.'
                }
                $rv = @($following | Get-Volume)
                if ($rv.Count -ne 1 -or $rv[0].FileSystem -ne 'NTFS' -or $rv[0].HealthStatus -ne 'Healthy') { throw 'The Windows Recovery volume is not a healthy NTFS volume.' }
                # Include the other recovery files and filesystem overhead.
                $facts.imageBytes = [int64]$rv[0].Size - [int64]$rv[0].SizeRemaining
                if ($facts.imageBytes -lt 16MB -or $vol.SizeRemaining -lt (2*$facts.imageBytes + 512MB)) {
                    throw 'The recovery image is missing or the system drive lacks staging space for the backup and Windows Recovery.'
                }
                $facts.recovery = $registration.Part
                $layout += ('WinRE-' + $registration.Part)
            } catch { $facts.recoveryIssue = $_.Exception.Message }
        }
        $sha = [Security.Cryptography.SHA256]::Create()
        try { $facts.layout = ([BitConverter]::ToString($sha.ComputeHash($script:utf.GetBytes(($layout -join ';'))))).Replace('-','') }
        finally { $sha.Dispose() }
        try { $facts.machine = [string](Get-CimInstance -ClassName Win32_ComputerSystemProduct).UUID } catch { }
        try { $facts.macs = @(Get-CimInstance -ClassName Win32_NetworkAdapter | Where-Object { $_.MACAddress -and $_.PhysicalAdapter } | ForEach-Object { [string]$_.MACAddress } | Sort-Object -Unique) } catch { }
    } catch { $facts.block = $_.Exception.Message }
    return $facts
}

# A private, empty NTFS folder is used only for the duration of the
# callback. Never assign a letter or recursively remove a mount directory.
function Use-GrowthMount($Part,[scriptblock]$Body) {
    $dir = Join-Path $WorkPath ('Mount-' + [Guid]::NewGuid().ToString('N'))
    [void][IO.Directory]::CreateDirectory($dir)
    $path = $dir + '\'
    Add-PartitionAccessPath -InputObject $Part -AccessPath $path
    try {
        $mounted = Get-Partition -DiskNumber $Part.DiskNumber -PartitionNumber $Part.PartitionNumber
        if ((Get-GrowthPartKey $mounted) -ne (Get-GrowthPartKey $Part) -or $mounted.AccessPaths -notcontains $path) {
            throw 'The temporary mount does not belong to the reviewed partition.'
        }
        & $Body $dir
    } finally {
        Remove-PartitionAccessPath -InputObject $Part -AccessPath $path
        [IO.Directory]::Delete($dir,$false)
    }
}
function Confirm-GrowthFolder([string]$Path,[string[]]$Allowed) {
    foreach ($file in @(Get-ChildItem -LiteralPath $Path -Force)) {
        if ($Allowed -notcontains $file.Name -or ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'The recovery partition also contains custom files or links. It cannot be removed safely.'
        }
    }
}
function Save-GrowthImage($Old) {
    $script:backup = Join-Path $WorkPath 'WindowsRE'
    [void][IO.Directory]::CreateDirectory($script:backup)
    Use-GrowthMount $Old {
        param($Root)
        Confirm-GrowthFolder $Root @('Recovery','System Volume Information','$RECYCLE.BIN')
        $re = Join-Path $Root 'Recovery'
        Confirm-GrowthFolder $re @('WindowsRE','ReAgentOld.xml','ReAgent.xml')
        $folder = Join-Path $re 'WindowsRE'
        Confirm-GrowthFolder $folder @('Winre.wim','boot.sdi','ReAgent.xml','ReAgent_Merged.xml','ReAgentOld.xml')
        foreach ($file in @(Get-ChildItem -LiteralPath $folder -Force)) {
            if ($file.PSIsContainer) { throw 'Unexpected subfolder on the recovery partition.' }
            $dest = Join-Path $script:backup $file.Name
            [IO.File]::Copy($file.FullName,$dest,$false)
            if ((Get-GrowthHash $file.FullName) -ne (Get-GrowthHash $dest)) { throw 'The Windows Recovery backup did not match the original.' }
        }
    }
    $image = Join-Path $script:backup 'Winre.wim'
    if ((Get-Item -LiteralPath $image -Force).Length -lt 16MB) { throw 'No usable Windows Recovery image was found.' }
    $run = Invoke-GrowthNative (Join-Path $env:SystemRoot 'System32\dism.exe') @('/English','/Get-WimInfo',("/WimFile:" + $image),'/Index:1')
    if ($run.Code -ne 0) { throw 'Windows could not open the saved recovery image. The original partition is intact.' }
    Write-GrowthStep ('Recovery image copied and SHA-256 verified in ' + $script:backup)
    return Get-GrowthHash $image
}
function Copy-GrowthImage([string]$Root,[string]$Digest) {
    $dest = Join-Path $Root 'Recovery\WindowsRE'
    [void][IO.Directory]::CreateDirectory($dest)
    foreach ($file in @('Winre.wim','boot.sdi')) {
        $from = Join-Path $script:backup $file
        $to = Join-Path $dest $file
        if ([IO.File]::Exists($from) -and -not [IO.File]::Exists($to)) { [IO.File]::Copy($from,$to,$false) }
    }
    if ((Get-GrowthHash (Join-Path $dest 'Winre.wim')) -ne $Digest) { throw 'Recovery image verification failed.' }
    return $dest
}
function Confirm-GrowthPartition($Part,[string]$Key) {
    $disk = Get-Disk -Number $Part.DiskNumber
    $now = Get-Partition -DiskNumber $Part.DiskNumber -PartitionNumber $Part.PartitionNumber
    if ((Get-GrowthDiskKey $disk) -ne $Key -or (Get-GrowthPartKey $now) -ne (Get-GrowthPartKey $Part) -or $now.IsReadOnly -or $now.IsOffline) {
        throw 'The disk or partition changed during the operation. Further changes stopped.'
    }
    return $now
}
function Confirm-GrowthRecovery($Part,[string]$Digest) {
    $reg = Get-GrowthRegistration
    if ($reg.Disk -ne $Part.DiskNumber -or $reg.Part -ne $Part.PartitionNumber) { throw 'Windows registered a different recovery location.' }
    Use-GrowthMount $Part {
        param($Root)
        if ((Get-GrowthHash (Join-Path $Root 'Recovery\WindowsRE\Winre.wim')) -ne $Digest) { throw 'Windows Recovery no longer matches the verified image.' }
    }
}
function Set-GrowthRegistration($Part,[string]$Digest) {
    Use-GrowthMount $Part {
        param($Root)
        $dir = Copy-GrowthImage $Root $Digest
        $null = Invoke-GrowthReagent @('/setreimage','/path',$dir)
        $null = Invoke-GrowthReagent @('/enable')
    }
    Confirm-GrowthRecovery $Part $Digest
}
function Set-GrowthRecoveryType($Part,[string]$Key) {
    $current = Confirm-GrowthPartition $Part $Key
    $disk = Get-Disk -Number $current.DiskNumber
    if ($current.IsSystem -or $current.IsBoot -or $current.IsActive -or (Get-GrowthLetter $current) -or (Get-GrowthKind $disk $current) -ne 'data') {
        throw 'The staged partition is no longer an unused data partition.'
    }
    # DiskPart is only used on the freshly created partition for the
    # required GPT attribute bit that Set-Partition cannot set.
    $file = Join-Path $WorkPath 'RecoveryType.txt'
    $cmds = @('select disk ' + [int]$disk.Number)
    $cmds += 'select partition ' + [int]$current.PartitionNumber
    if ($disk.PartitionStyle -eq 'GPT') {
        $cmds += 'set id=' + $script:reType
        $cmds += 'gpt attributes=0x8000000000000001'
    } else { $cmds += 'set id=27' }
    $cmds += 'detail partition'
    [IO.File]::WriteAllLines($file,[string[]]$cmds,[Text.Encoding]::ASCII)
    $run = Invoke-GrowthNative (Join-Path $env:SystemRoot 'System32\diskpart.exe') @('/s',$file)
    if ($run.Code -ne 0 -or ($disk.PartitionStyle -eq 'GPT' -and ($run.Lines -join ' ') -notmatch '8000000000000001')) {
        throw 'Windows could not verify the new recovery partition attributes.'
    }
    Update-Disk -Number $disk.Number
    $new = Get-Partition -DiskNumber $disk.Number -PartitionNumber $current.PartitionNumber
    if ($current.Offset -ne $new.Offset -or $current.Size -ne $new.Size -or (Get-GrowthLetter $new) -or (Get-GrowthKind $disk $new) -ne 'recovery') {
        throw 'Windows did not confirm the type and location of the new recovery partition.'
    }
    return $new
}

function Move-GrowthRecovery($Plan,$OS,$Disk) {
    $key = Get-GrowthDiskKey $Disk
    $old = Get-Partition -DiskNumber $Disk.Number -PartitionNumber $Plan.facts.recovery
    $reg = Get-GrowthRegistration
    $size = [int64]$Plan.recoveryBytes
    $at = [int64]([Math]::Floor(($Disk.Size - 1MB - $size) / 1MB) * 1MB)
    if (-not $Plan.facts.system -or $reg.Disk -ne $Disk.Number -or $reg.Part -ne $old.PartitionNumber -or
        $old.IsSystem -or $old.IsBoot -or $old.IsActive -or (Get-GrowthLetter $old) -or (Get-GrowthKind $Disk $old) -ne 'recovery' -or
        $old.Offset -lt ($OS.Offset + $OS.Size) -or $size -lt $old.Size -or $at -lt ($old.Offset + $old.Size) -or
        $at -lt ($OS.Offset + $Plan.bytes)) { throw 'No safe space remains for a second, verified copy of Windows Recovery.' }
    $digest = Save-GrowthImage $old
    Write-GrowthStep 'Staging a new NTFS recovery partition while keeping the original intact.'
    $null = Confirm-GrowthPartition $old $key
    $new = New-Partition -DiskNumber $Disk.Number -Offset $at -Size $size -AssignDriveLetter:$false
    if ($new.Offset -ne $at -or $new.Size -ne $size -or $new.DiskNumber -ne $Disk.Number -or $new.IsBoot -or $new.IsSystem -or
        $new.IsActive -or (Get-GrowthLetter $new) -or (Get-GrowthKind $Disk $new) -ne 'data') { throw 'Windows did not create the requested empty partition. Formatting was skipped.' }
    $new = Confirm-GrowthPartition $new $key
    $null = Format-Volume -Partition $new -FileSystem NTFS -NewFileSystemLabel 'Windows RE tools' -Confirm:$false
    $new = Confirm-GrowthPartition $new $key
    Use-GrowthMount $new { param($Root) $null = Copy-GrowthImage $Root $digest }
    $new = Set-GrowthRecoveryType $new $key
    $old = Confirm-GrowthPartition $old $key
    $current = Get-GrowthRegistration
    if ($current.Disk -ne $old.DiskNumber -or $current.Part -ne $old.PartitionNumber) { throw 'The original recovery registration changed. Both partitions were kept.' }
    Write-GrowthStep 'Registering the verified image on the new recovery partition.'
    try {
        $null = Invoke-GrowthReagent @('/disable')
        Set-GrowthRegistration $new $digest
    } catch {
        $reason = $_.Exception.Message
        Write-GrowthStep 'Replacement registration failed. Checking the original recovery location.'
        try {
            $old = Confirm-GrowthPartition $old $key
            try { Confirm-GrowthRecovery $old $digest }
            catch {
                $registered = $null
                try { $registered = Get-GrowthRegistration } catch { }
                if ($registered -and $registered.Disk -eq $new.DiskNumber -and $registered.Part -eq $new.PartitionNumber) {
                    $null = Invoke-GrowthReagent @('/disable')
                } elseif ($registered) { throw 'Unexpected Windows Recovery location. Automatic repair stopped.' }
                Set-GrowthRegistration $old $digest
            }
            Write-GrowthStep 'Windows Recovery verified on the original partition. Both partitions have been retained.'
        } catch { throw ('Recovery registration needs repair. Both partitions and the backup are retained. ' + $reason + ' ' + $_.Exception.Message) }
        throw ('Original Windows Recovery verified. Both partitions retained. ' + $reason)
    }
    Write-GrowthStep 'New Windows Recovery registration and image verified. Retiring the original partition.'
    $old = Confirm-GrowthPartition $old $key
    $null = Confirm-GrowthPartition $OS $key
    $new = Confirm-GrowthPartition $new $key
    $reg = Get-GrowthRegistration
    if ($reg.Disk -ne $Disk.Number -or $reg.Part -ne $new.PartitionNumber -or
        $new.Offset -eq $old.Offset -or $old.IsSystem -or $old.IsBoot -or $old.IsActive -or (Get-GrowthLetter $old)) {
        throw 'Recovery location changed. The original partition was retained.'
    }
    Remove-Partition -InputObject $old -Confirm:$false
    Update-Disk -Number $Disk.Number
    $after = @(Get-Partition -DiskNumber $Disk.Number | Where-Object { $_.Offset -eq $at })
    if ($after.Count -ne 1 -or (Get-GrowthKind $Disk $after[0]) -ne 'recovery') { throw 'The replacement partition could not be read. The OS drive was not extended.' }
    Confirm-GrowthRecovery $after[0] $digest
    return @{ Part=$after[0]; Digest=$digest }
}
function Invoke-GrowthPlan($Plan) {
    $expected = $Plan.facts
    $letter = [string]$expected.letter
    if ($letter -cnotmatch '^[A-Z]$' -or $expected.computer -ne $env:COMPUTERNAME -or $Plan.bytes -le $expected.bytes -or
        $Plan.diskBytes -lt $expected.diskBytes -or $Plan.bytes -gt $Plan.diskBytes -or ($Plan.bytes % 1MB) -ne 0) {
        throw 'The approved target or size is invalid.'
    }
    if ($Plan.diskBytes -gt $expected.diskBytes) {
        Write-GrowthStep 'Rescanning the Windows disk for the new capacity.'
        for ($attempt=0; $attempt -lt 15; $attempt++) {
            Update-HostStorageCache
            Update-Disk -Number $expected.disk
            if ((Get-Disk -Number $expected.disk).Size -ge $Plan.diskBytes) { break }
            Start-Sleep -Seconds 2
        }
    }
    $now = Read-GrowthFacts $letter
    if ($now.block) { throw $now.block }
    if ($now.diskBytes -lt $Plan.diskBytes) { throw 'Windows has not recognized the new disk capacity. No partitions were changed. Rescan after the guest refreshes its storage or restarts.' }
    if ($now.diskBytes -ne $Plan.diskBytes -or $now.layout -ne $expected.layout -or $now.bytes -ne $expected.bytes -or
        $now.clusterBytes -ne $expected.clusterBytes -or $now.part -ne $expected.part -or $now.disk -ne $expected.disk) {
        throw 'The reviewed layout or disk size changed. Rescan before continuing.'
    }
    $os = Get-Partition -DriveLetter $letter
    $disk = Get-Disk -Number $now.disk
    $key = Get-GrowthDiskKey $disk
    if ($os.DiskNumber -ne $now.disk -or $os.PartitionNumber -ne $now.part -or $os.Size -ne $now.bytes) { throw 'The selected Windows volume changed.' }
    $moved = $null
    if ($Plan.recoveryBytes -gt 0) {
        if ($now.recoveryIssue -or -not $now.recovery -or $now.recovery -ne $expected.recovery -or $Plan.recoveryBytes -lt ($now.imageBytes + 256MB)) {
            throw 'Windows Recovery changed or lacks enough free space for servicing. Rescan first.'
        }
        $moved = Move-GrowthRecovery $Plan $os $disk
    }
    $os = Confirm-GrowthPartition $os $key
    $maximum = (Get-PartitionSupportedSize -DriveLetter $letter).SizeMax
    if ($Plan.bytes -gt $maximum -or $Plan.bytes -le $os.Size) { throw 'Windows cannot extend this drive to the approved size. No alternative size was applied.' }
    Write-GrowthStep ('Extending ' + $letter + ': to ' + $Plan.bytes + ' bytes.')
    Resize-Partition -InputObject $os -Size ([uint64]$Plan.bytes) -Confirm:$false
    Update-Disk -Number $now.disk
    $after = Read-GrowthFacts $letter
    $part = Get-Partition -DriveLetter $letter
    $volume = Get-Volume -DriveLetter $letter
    if ($after.block -or $after.bytes -ne $Plan.bytes -or $part.Offset -ne $os.Offset -or $part.Guid -ne $os.Guid -or
        (Get-GrowthDiskKey (Get-Disk -Number $now.disk)) -ne $key -or [Math]::Abs([int64]$volume.Size - [int64]$Plan.bytes) -gt 1MB) {
        throw ('The NTFS volume or partition did not verify at the requested size. ' + $after.block)
    }
    if ($moved) {
        Confirm-GrowthRecovery $moved.Part $moved.Digest
        Write-GrowthStep 'Windows Recovery is enabled on the replacement partition and its image hash matches.'
    }
    Write-GrowthStep ('Verified the NTFS volume and partition size for ' + $letter + ':.')
    return $after
}
$result = @{ ok=$false; error=''; facts=$null }
try {
    $request = ConvertFrom-Json -InputObject ([Console]::In.ReadLine())
    if ($Mode -eq 'Read') {
        if ($request.rescan) { Update-HostStorageCache }
        $result.facts = Read-GrowthFacts $request.letter
    } else {
        $result.facts = Invoke-GrowthPlan $request
    }
    $result.ok = $true
} catch {
    $result.error = $_.Exception.Message
    Write-GrowthStep ('Stopped. ' + $result.error)
}
$result.backup = $script:backup
$result.steps = @($script:history)
[IO.File]::WriteAllText($ResultPath,(ConvertTo-Json -InputObject $result -Depth 9 -Compress),$script:utf)
if (-not $result.ok) { exit 1 }
