# Server Inventory and Migration Manager: switch a running target to the copy.
#
# Runs on the target computer that received a replicated copy of a whole
# server (Replicate servers, a local job). It turns that running computer
# into the source server with Windows' own native boot from a virtual disk:
#   Check    only reads: this computer, the copy and its volume.
#   Prepare  adds this computer's own drivers to the copy, gives the storage
#            drivers this computer starts with boot start in the copy, writes
#            a one-time start-up fix-up into the copy (local Group Policy) and
#            adds a boot entry for the copy that is used for the next start
#            only (bcdedit /bootsequence). This computer's own Windows stays
#            the default until the copy has started once.
#            The old server's other drives, copied as files into volumes
#            of this computer, get their old letters in the copy.
#   NewVolume makes one NTFS volume on an empty disk of this computer for an
#            old drive, mounted in a folder with no drive letter.
#   Undo     removes the boot entry this script added (never another entry).
# Nothing is installed or started on this computer, no service or task is
# made and no shadow copy is touched. Windows PowerShell 3.0 compatible.
param(
    [Parameter(Mandatory = $true)][ValidateSet('Check', 'Prepare', 'Undo', 'NewVolume')][string]$Mode,
    [Parameter(Mandatory = $true)][string]$ImagePath,
    [Parameter(Mandatory = $true)][string]$ResultPath,
    [Parameter(Mandatory = $true)][string]$WorkPath,
    [string]$EntryId = '',
    [switch]$FilesFromInput
)
$ErrorActionPreference = 'Stop'
$script:Description = 'Moved server (copy)'
$script:OfflineFolder = 'ProgramData\Server Inventory and Migration Manager\Guest-Migration\Offline'
$script:Bcd = Join-Path $env:SystemRoot 'System32\bcdedit.exe'
$script:Reg = Join-Path $env:SystemRoot 'System32\reg.exe'

function Write-Log([string]$Text) { [Console]::Out.WriteLine((Get-Date).ToString('yyyy-MM-dd HH:mm:ss') + ' ' + $Text); [Console]::Out.Flush() }

function Write-Result([object]$Value) {
    $json = $Value | ConvertTo-Json -Depth 8
    [IO.File]::WriteAllText($ResultPath, $json, (New-Object Text.UTF8Encoding($false)))
}

# Native tools write errors to standard error, which ErrorActionPreference
# Stop would turn into a terminating error: run them with Continue.
function Invoke-Native([string]$Path, [string[]]$Arguments) {
    $before = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $out = & $Path @Arguments 2>&1 | ForEach-Object { [string]$_ }
        return [pscustomobject]@{ Code = $LASTEXITCODE; Text = (@($out) -join "`n") }
    } finally { $ErrorActionPreference = $before }
}

function Get-CurrentEntry {
    $r = Invoke-Native $script:Bcd @('/enum', '{current}')
    if ($r.Code -ne 0) { throw ('Windows could not read this computer''s boot settings: ' + $r.Text) }
    return $r.Text
}

function Get-CheckFacts {
    $facts = [ordered]@{ computer = [string]$env:COMPUTERNAME; windows = ''; build = 0; uefi = $false; image = $ImagePath; imageBytes = [int64]0; virtualBytes = [int64]0; volume = ''; fileSystem = ''; freeBytes = [int64]0; needBytes = [int64]0; bitLocker = $false; memoryBytes = [int64]0; runningFromVhd = $false; attached = $false; blocks = @(); notes = @() }
    $blocks = New-Object System.Collections.ArrayList
    $notes = New-Object System.Collections.ArrayList
    $os = Get-CimInstance -ClassName Win32_OperatingSystem
    $facts.windows = [string]$os.Caption
    $facts.build = [int]$os.BuildNumber
    $facts.memoryBytes = [int64]$os.TotalVisibleMemorySize * 1024
    $v = [Environment]::OSVersion.Version
    if ($v.Major -lt 6 -or ($v.Major -eq 6 -and $v.Minor -lt 2)) { [void]$blocks.Add('This computer runs ' + $facts.windows + '. Starting from a copy needs Windows Server 2012 or later here.') }
    $current = Get-CurrentEntry
    $facts.uefi = ($current -match 'winload\.efi')
    if ($current -match 'vhd=\[') { $facts.runningFromVhd = $true; [void]$blocks.Add('This computer already runs from a virtual disk. Switch from its own Windows.') }
    if (-not (Test-Path -LiteralPath $ImagePath)) { [void]$blocks.Add('The copy ' + $ImagePath + ' is not on this computer.'); $facts.blocks = @($blocks); $facts.notes = @($notes); return $facts }
    if ($ImagePath -notmatch '\.vhdx?$') { [void]$blocks.Add('The copy must be a .vhdx file.') }
    $image = Get-DiskImage -ImagePath $ImagePath
    $facts.imageBytes = [int64](Get-Item -LiteralPath $ImagePath).Length
    $facts.virtualBytes = [int64]$image.Size
    $facts.attached = [bool]$image.Attached
    if ($image.Attached) { [void]$blocks.Add('The copy is attached on this computer. Detach it first.') }
    $letter = ([IO.Path]::GetPathRoot($ImagePath)).Substring(0, 1)
    $facts.volume = $letter + ':'
    $vol = Get-Volume -DriveLetter $letter
    $facts.fileSystem = [string]$vol.FileSystem
    $facts.freeBytes = [int64]$vol.SizeRemaining
    if ($facts.fileSystem -ne 'NTFS') { [void]$blocks.Add('The copy is on ' + $facts.fileSystem + ' (' + $facts.volume + '). Windows starts from a virtual disk only on an NTFS volume.') }
    try {
        $bl = Get-CimInstance -Namespace 'root\cimv2\security\microsoftvolumeencryption' -ClassName Win32_EncryptableVolume -Filter ("DriveLetter='" + $facts.volume + "'") -ErrorAction Stop
        if ($bl -and [int]$bl.ProtectionStatus -ne 0) { $facts.bitLocker = $true; [void]$blocks.Add('BitLocker protects ' + $facts.volume + '. Windows cannot start from a virtual disk on a BitLocker volume: turn BitLocker off there first.') }
    } catch { }
    # A dynamic virtual disk grows to its full size when Windows starts from
    # it, and the page file goes on this volume.
    # Prepare sets VirtualDiskExpandOnMount to 4 in the copy, so Windows does not grow the
    # copy to its full size when it starts from it: it needs room only for what the moved
    # server writes (at least 10 GB, or a tenth of its data) and a page file.
    $facts.needBytes = [Math]::Max([int64]10GB, [int64]($facts.imageBytes / 10)) + $facts.memoryBytes + 2GB
    if ($facts.freeBytes -lt $facts.needBytes) { [void]$blocks.Add(('{0} has {1:N1} GB free; starting from the copy needs {2:N1} GB more for what the moved server writes and its page file.' -f $facts.volume, ($facts.freeBytes / 1GB), ($facts.needBytes / 1GB))) }
    [void]$notes.Add('This computer''s own Windows stays in the boot menu, so you can go back to it.')
    $facts.blocks = @($blocks)
    $facts.notes = @($notes)
    return $facts
}

function Read-Input {
    if (-not $FilesFromInput) { return $null }
    $line = [Console]::In.ReadLine()
    if (-not $line) { throw 'No input was given.' }
    return ($line | ConvertFrom-Json)
}

function Export-OwnDrivers([string]$Folder) {
    New-Item -ItemType Directory -Path $Folder -Force | Out-Null
    $count = 0
    foreach ($d in @(Get-WindowsDriver -Online -ErrorAction Stop)) {
        $inf = [string]$d.OriginalFileName
        if (-not $inf -or -not (Test-Path -LiteralPath $inf)) { continue }
        $src = Split-Path -Parent $inf
        $dest = Join-Path $Folder (Split-Path -Leaf $src)
        if (Test-Path -LiteralPath $dest) { continue }
        Copy-Item -LiteralPath $src -Destination $dest -Recurse -Force
        $count++
    }
    return $count
}

function Add-StartupScript([string]$Root, [hashtable]$Files) {
    $target = Join-Path $Root $script:OfflineFolder
    $saved = Join-Path $target 'Policy'
    $replaced = Test-Path -LiteralPath (Join-Path $target 'Run-OfflineFixup.ps1')
    New-Item -ItemType Directory -Path $saved -Force | Out-Null
    foreach ($name in $Files.Keys) { [IO.File]::WriteAllBytes((Join-Path $target $name), [Convert]::FromBase64String([string]$Files[$name])) }
    $gp = Join-Path $Root 'Windows\System32\GroupPolicy'
    $scripts = Join-Path $gp 'Machine\Scripts'
    New-Item -ItemType Directory -Path (Join-Path $scripts 'Startup') -Force | Out-Null
    $ini = Join-Path $scripts 'scripts.ini'
    $gpt = Join-Path $gp 'gpt.ini'
    foreach ($pair in @(@($ini, 'Machine_Scripts_scripts.ini'), @($gpt, 'gpt.ini'))) {
        $copy = Join-Path $saved $pair[1]
        if ((Test-Path -LiteralPath $pair[0]) -and -not (Test-Path -LiteralPath $copy) -and -not $replaced) { Copy-Item -LiteralPath $pair[0] -Destination $copy -Force }
    }
    $command = '%ProgramData%\Server Inventory and Migration Manager\Guest-Migration\Offline\Run-OfflineFixup.cmd'
    $lines = @()
    if (Test-Path -LiteralPath $ini) { $lines = @([IO.File]::ReadAllLines($ini)) }
    if (-not (@($lines) -match 'Run-OfflineFixup\.cmd')) {
        $out = New-Object System.Collections.ArrayList
        $section = ''; $index = 0; $added = $false
        foreach ($line in $lines) {
            if ($line -match '^\s*\[(.+)\]\s*$') {
                if ($section -eq 'Startup' -and -not $added) { [void]$out.Add($index.ToString() + 'CmdLine=' + $command); [void]$out.Add($index.ToString() + 'Parameters='); $added = $true }
                $section = $Matches[1]
            } elseif ($section -eq 'Startup' -and $line -match '^\s*(\d+)CmdLine') { $index = [Math]::Max($index, [int]$Matches[1] + 1) }
            [void]$out.Add($line)
        }
        if ($section -eq 'Startup' -and -not $added) { [void]$out.Add($index.ToString() + 'CmdLine=' + $command); [void]$out.Add($index.ToString() + 'Parameters='); $added = $true }
        if (-not $added) { [void]$out.Add('[Startup]'); [void]$out.Add('0CmdLine=' + $command); [void]$out.Add('0Parameters=') }
        [IO.File]::WriteAllLines($ini, [string[]]$out.ToArray(), [Text.Encoding]::Unicode)
    }
    $text = "[General]`r`n"
    if (Test-Path -LiteralPath $gpt) { $text = [IO.File]::ReadAllText($gpt) }
    $version = 0
    if ($text -match '(?im)^\s*Version\s*=\s*(\d+)') { $version = [int64]$Matches[1] }
    $user = [int64][Math]::Floor($version / 65536); $machine = $version % 65536
    $next = $user * 65536 + (($machine + 1) % 65536)
    if ($text -match '(?im)^\s*Version\s*=') { $text = [regex]::Replace($text, '(?im)^(\s*Version\s*=\s*)\d+', ('${1}' + $next)) } else { $text = $text.TrimEnd() + "`r`nVersion=" + $next + "`r`n" }
    $pair = '[{42B5FAAE-6536-11D2-AE5A-0000F87571E3}{40B6664F-4972-11D1-A7CA-0000F87571E3}]'
    if ($text -match '(?im)^\s*gPCMachineExtensionNames\s*=\s*(.*)$') {
        $items = @([regex]::Matches($Matches[1].Trim(), '\[[^\]]*\]') | ForEach-Object { $_.Value })
        if ($items -notcontains $pair) { $items += $pair }
        $merged = (@($items | Sort-Object -Unique) -join '')
        $text = [regex]::Replace($text, '(?im)^(\s*gPCMachineExtensionNames\s*=\s*).*$', ('${1}' + $merged.Replace('$', '$$')))
    } else { $text = $text.TrimEnd() + "`r`ngPCMachineExtensionNames=" + $pair + "`r`n" }
    [IO.File]::WriteAllText($gpt, $text, [Text.Encoding]::Unicode)
}

# The storage drivers this computer starts with are given boot start in the
# copy, so the copy finds its disk on this hardware. Every value is recorded
# before it is changed.
function Set-BootDrivers([string]$Root, [string[]]$Names, [string]$RecordPath, [object[]]$Letters) {
    $hiveName = 'SIMMCopy_' + [guid]::NewGuid().ToString('N')
    $hive = Join-Path $Root 'Windows\System32\config\SYSTEM'
    $r = Invoke-Native $script:Reg @('load', ('HKLM\' + $hiveName), $hive)
    if ($r.Code -ne 0) { throw ('The copy''s registry could not be opened: ' + $r.Text) }
    $changed = @()
    try {
        $select = [int](Get-ItemProperty -LiteralPath ('HKLM:\' + $hiveName + '\Select')).Current
        $services = 'HKLM:\' + $hiveName + '\ControlSet' + $select.ToString('000') + '\Services'
        foreach ($name in $Names) {
            $key = Join-Path $services $name
            if (-not (Test-Path -LiteralPath $key)) { continue }
            $start = (Get-ItemProperty -LiteralPath $key -Name Start -ErrorAction SilentlyContinue).Start
            if ($null -ne $start -and [int]$start -ne 0) {
                Set-ItemProperty -LiteralPath $key -Name Start -Value 0 -Type DWord
                $changed += [pscustomobject]@{ service = $name; value = 'Start'; before = [int]$start }
            }
            $override = Join-Path $key 'StartOverride'
            if (Test-Path -LiteralPath $override) {
                $props = Get-ItemProperty -LiteralPath $override
                foreach ($p in @($props.PSObject.Properties | Where-Object { $_.Name -notmatch '^PS' })) {
                    $changed += [pscustomobject]@{ service = $name; value = ('StartOverride\' + $p.Name); before = $p.Value }
                    Remove-ItemProperty -LiteralPath $override -Name $p.Name
                }
            }
        }
        # Windows grows a dynamic VHDX to its full size when it boots from it unless
        # VirtualDiskExpandOnMount is 4 (Microsoft's native boot documentation).
        $fs = 'HKLM:\' + $hiveName + '\ControlSet' + $select.ToString('000') + '\Services\FsDepends\Parameters'
        if (-not (Test-Path -LiteralPath $fs)) { New-Item -Path $fs -Force | Out-Null }
        $expand = (Get-ItemProperty -LiteralPath $fs -Name VirtualDiskExpandOnMount -ErrorAction SilentlyContinue).VirtualDiskExpandOnMount
        if ($null -eq $expand -or [int]$expand -ne 4) {
            Set-ItemProperty -LiteralPath $fs -Name VirtualDiskExpandOnMount -Value 4 -Type DWord
            $changed += [pscustomobject]@{ service = 'FsDepends\Parameters'; value = 'VirtualDiskExpandOnMount'; before = $expand }
        }
        # The old server's other drives were copied as files into volumes of
        # this computer: the copy gives each one its old letter.
        if (@($Letters).Count -gt 0) {
            $key = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey($hiveName + '\MountedDevices', $true)
            if (-not $key) { throw 'The copy has no list of drive letters (MountedDevices).' }
            try {
                foreach ($l in $Letters) {
                    $name = '\DosDevices\' + $l.letter + ':'
                    foreach ($other in @($key.GetValueNames())) {
                        if ($other -notmatch '^\\DosDevices\\[A-Z]:$' -or $other -eq $name) { continue }
                        $v = $key.GetValue($other)
                        if ($v -is [byte[]] -and [Convert]::ToBase64String($v) -eq [Convert]::ToBase64String($l.id)) {
                            $changed += [pscustomobject]@{ service = 'MountedDevices'; value = $other; before = [Convert]::ToBase64String($v) }
                            $key.DeleteValue($other)
                        }
                    }
                    $was = $key.GetValue($name)
                    $before = $null
                    if ($was -is [byte[]]) { $before = [Convert]::ToBase64String($was) }
                    $key.SetValue($name, [byte[]]$l.id, [Microsoft.Win32.RegistryValueKind]::Binary)
                    $changed += [pscustomobject]@{ service = 'MountedDevices'; value = $name; before = $before }
                    Write-Log ('The copy gives ' + $l.letter + ': to ' + $l.path + '.')
                }
            } finally { $key.Close() }
        }
    } finally {
        [gc]::Collect(); [gc]::WaitForPendingFinalizers()
        for ($i = 0; $i -lt 10; $i++) {
            $u = Invoke-Native $script:Reg @('unload', ('HKLM\' + $hiveName))
            if ($u.Code -eq 0) { break }
            Start-Sleep -Seconds 1
        }
    }
    [IO.File]::WriteAllText($RecordPath, (@($changed) | ConvertTo-Json -Depth 4), (New-Object Text.UTF8Encoding($false)))
    return $changed
}

# The mount manager names a volume by its GPT partition ID ("DMIO:ID:" and
# the ID), or on an MBR disk by the disk signature and partition offset.
function Get-VolumeId([string]$Path) {
    $part = $null
    if ($Path -match '^([A-Za-z]):\\?$') { $part = Get-Partition -DriveLetter $Matches[1] -ErrorAction SilentlyContinue }
    else {
        $want = $Path.TrimEnd('\') + '\'
        foreach ($p in @(Get-Partition)) { foreach ($a in @($p.AccessPaths)) { if ([string]$a -ieq $want) { $part = $p } } }
    }
    if (-not $part) { throw ('No volume of this computer is at ' + $Path + '. Nothing was changed.') }
    $disk = Get-Disk -Number $part.DiskNumber
    if ($disk.IsBoot -or $disk.IsSystem) { throw ($Path + ' is on this computer''s Windows disk, which the moved server does not keep. Nothing was changed.') }
    if ([string]$disk.PartitionStyle -eq 'GPT') {
        return [byte[]]([Text.Encoding]::ASCII.GetBytes('DMIO:ID:') + ([guid][string]$part.Guid).ToByteArray())
    }
    return [byte[]]([BitConverter]::GetBytes([uint32]$disk.Signature) + [BitConverter]::GetBytes([int64]$part.Offset))
}

function Invoke-NewVolume {
    $in = Read-Input
    if (-not $in) { throw 'No disk was named.' }
    $number = [int]$in.disk
    $path = [string]$in.path
    $label = ([string]$in.label)
    if ($label.Length -gt 32) { $label = $label.Substring(0, 32) }
    $cluster = [int]$in.cluster
    $disk = Get-Disk -Number $number
    if ($disk.IsBoot -or $disk.IsSystem) { throw ('Disk ' + $number + ' holds this computer''s Windows.') }
    if ([string]$disk.PartitionStyle -ne 'RAW') { throw ('Disk ' + $number + ' is not empty, so it was left alone.') }
    if ((Test-Path -LiteralPath $path) -and @(Get-ChildItem -LiteralPath $path -Force).Count -gt 0) { throw ($path + ' is not empty.') }
    New-Item -ItemType Directory -Path $path -Force | Out-Null
    if ($disk.IsOffline) { Set-Disk -Number $number -IsOffline $false }
    if ($disk.IsReadOnly) { Set-Disk -Number $number -IsReadOnly $false }
    Write-Log ('Making an NTFS volume "' + $label + '" on disk ' + $number + '.')
    Initialize-Disk -Number $number -PartitionStyle GPT -ErrorAction Stop
    $part = New-Partition -DiskNumber $number -UseMaximumSize -AssignDriveLetter:$false -ErrorAction Stop
    Format-Volume -Partition $part -FileSystem NTFS -NewFileSystemLabel $label -AllocationUnitSize $cluster -Confirm:$false -Force -ErrorAction Stop | Out-Null
    Add-PartitionAccessPath -DiskNumber $number -PartitionNumber $part.PartitionNumber -AccessPath ($path.TrimEnd('\') + '\') -ErrorAction Stop
    return [ordered]@{ ok = $true; path = $path }
}

function Invoke-Prepare {
    $result = [ordered]@{ ok = $false; facts = $null; drivers = 0; bootDrivers = @(); letters = @(); entry = ''; error = ''; step = 'check' }
    $facts = Get-CheckFacts
    $result.facts = $facts
    if (@($facts.blocks).Count -gt 0) { $result.error = (@($facts.blocks) -join ' '); return $result }
    $in = Read-Input
    if (-not $in -or -not $in.files) { throw 'The fix-up files were not given.' }
    $files = @{}
    foreach ($p in $in.files.PSObject.Properties) { $files[$p.Name] = [string]$p.Value }
    New-Item -ItemType Directory -Path $WorkPath -Force | Out-Null
    $stamp = (Get-Date).ToString('yyyyMMdd-HHmmss')
    $result.step = 'drivers'
    Write-Log 'Copying this computer''s own drivers.'
    $driverFolder = Join-Path $WorkPath ('Drivers-' + $stamp)
    $letters = @()
    if ($in.letters) {
        foreach ($l in @($in.letters)) {
            if ([string]$l.letter -notmatch '^[D-Zd-z]$') { throw 'A drive letter was not valid.' }
            $letters += [pscustomobject]@{ letter = ([string]$l.letter).ToUpper(); path = [string]$l.path; id = (Get-VolumeId ([string]$l.path)) }
        }
    }
    $result.drivers = Export-OwnDrivers $driverFolder
    $boot = @(Get-CimInstance -ClassName Win32_SystemDriver -Filter "StartMode='Boot' AND State='Running'" | ForEach-Object { [string]$_.Name })
    $result.step = 'mount'
    Write-Log ('Opening the copy ' + $ImagePath + '.')
    $paths = @(); $mounted = $false
    try {
        try { Mount-DiskImage -ImagePath $ImagePath -NoDriveLetter -ErrorAction Stop | Out-Null } catch { Mount-DiskImage -ImagePath $ImagePath -ErrorAction Stop | Out-Null }
        $mounted = $true
        $disk = Get-DiskImage -ImagePath $ImagePath | Get-Disk
        if ($disk.IsOffline) {
            if ([string]$disk.OfflineReason -match 'Signature|Collision|4') { throw 'The copy''s disk has the same signature as a disk of this computer, so Windows would change it and the copy would not start. Nothing was changed.' }
            Set-Disk -Number $disk.Number -IsOffline $false
        }
        if ($disk.IsReadOnly) { Set-Disk -Number $disk.Number -IsReadOnly $false }
        $root = ''
        foreach ($part in @(Get-Partition -DiskNumber $disk.Number)) {
            if ($part.Size -lt 2GB) { continue }
            $folder = Join-Path $env:TEMP ('SIMM-Copy-' + [guid]::NewGuid().ToString('N'))
            New-Item -ItemType Directory -Path $folder -Force | Out-Null
            try { Add-PartitionAccessPath -DiskNumber $disk.Number -PartitionNumber $part.PartitionNumber -AccessPath ($folder + '\') } catch { Remove-Item -LiteralPath $folder -Force -ErrorAction SilentlyContinue; continue }
            $paths += , @($disk.Number, $part.PartitionNumber, $folder)
            if (Test-Path -LiteralPath (Join-Path $folder 'Windows\System32\config\SYSTEM')) { $root = $folder; break }
        }
        if (-not $root) { throw 'No Windows folder was found in the copy. A volume protected by BitLocker on the source cannot be read here. Nothing was changed.' }
        $kernel = (Get-Item -LiteralPath (Join-Path $root 'Windows\System32\ntoskrnl.exe')).VersionInfo
        if ($kernel.FileMajorPart -lt 6 -or ($kernel.FileMajorPart -eq 6 -and $kernel.FileMinorPart -lt 2)) { throw 'The copy holds a Windows older than Windows Server 2012, which cannot start from a virtual disk. Nothing was changed.' }
        if ($result.drivers -gt 0) {
            $result.step = 'adddrivers'
            Write-Log ('Adding ' + $result.drivers + ' driver package(s) of this computer to the copy.')
            Add-WindowsDriver -Path ($root + '\') -Driver $driverFolder -Recurse -ErrorAction Stop | Out-Null
        }
        $result.step = 'bootdrivers'
        $result.bootDrivers = @(Set-BootDrivers $root $boot (Join-Path $WorkPath ('Boot-Drivers-' + $stamp + '.json')) $letters)
        $result.letters = @($letters | ForEach-Object { [ordered]@{ letter = $_.letter; path = $_.path } })
        $result.step = 'stage'
        Write-Log 'Writing the one-time fix-up into the copy.'
        Add-StartupScript $root $files
    } finally {
        foreach ($p in $paths) { try { Remove-PartitionAccessPath -DiskNumber $p[0] -PartitionNumber $p[1] -AccessPath ($p[2] + '\') } catch { }; Remove-Item -LiteralPath $p[2] -Force -ErrorAction SilentlyContinue }
        if ($mounted) { Dismount-DiskImage -ImagePath $ImagePath -ErrorAction SilentlyContinue }
        Remove-Item -LiteralPath $driverFolder -Recurse -Force -ErrorAction SilentlyContinue
    }
    $result.step = 'boot'
    Write-Log 'Adding a boot entry for the copy, used for the next start only.'
    $backup = Join-Path $WorkPath ('BCD-before-' + $stamp)
    $r = Invoke-Native $script:Bcd @('/export', $backup)
    if ($r.Code -ne 0) { throw ('The boot settings could not be saved first, so nothing was changed there: ' + $r.Text) }
    $r = Invoke-Native $script:Bcd @('/copy', '{current}', '/d', $script:Description)
    if ($r.Code -ne 0 -or $r.Text -notmatch '(\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\})') { throw ('The boot entry could not be made: ' + $r.Text) }
    $id = $Matches[1]
    $result.entry = $id
    $device = 'vhd=[' + $facts.volume + ']' + $ImagePath.Substring(2)
    foreach ($bcdArgs in @(@('/set', $id, 'device', $device), @('/set', $id, 'osdevice', $device), @('/bootsequence', $id))) {
        $r = Invoke-Native $script:Bcd $bcdArgs
        if ($r.Code -ne 0) {
            [void](Invoke-Native $script:Bcd @('/delete', $id))
            throw ('The boot entry could not be set (' + ($bcdArgs -join ' ') + '): ' + $r.Text + '. It was removed again.')
        }
    }
    $result.ok = $true
    $result.step = 'done'
    return $result
}

function Invoke-Undo {
    $result = [ordered]@{ ok = $false; removed = $false; error = '' }
    if ($EntryId -notmatch '^\{[0-9A-Fa-f-]{36}\}$') { throw 'No boot entry was named.' }
    if ((Get-CurrentEntry) -match 'vhd=\[') { throw 'This computer runs from the copy now. Start its own Windows first, then remove the copy''s boot entry.' }
    $r = Invoke-Native $script:Bcd @('/enum', $EntryId)
    if ($r.Code -ne 0) { $result.ok = $true; return $result }
    $expect = [regex]::Escape($ImagePath.Substring(2))
    if ($r.Text -notmatch [regex]::Escape($script:Description) -or $r.Text -notmatch $expect) { throw 'That boot entry is not the one this application added for the copy, so it was left alone.' }
    $r = Invoke-Native $script:Bcd @('/delete', $EntryId)
    if ($r.Code -ne 0) { throw ('The boot entry could not be removed: ' + $r.Text) }
    $result.ok = $true; $result.removed = $true
    return $result
}

try {
    switch ($Mode) {
        'Check' { $f = Get-CheckFacts; Write-Result ([ordered]@{ ok = $true; facts = $f }) }
        'Prepare' { Write-Result (Invoke-Prepare) }
        'Undo' { Write-Result (Invoke-Undo) }
        'NewVolume' { Write-Result (Invoke-NewVolume) }
    }
} catch {
    Write-Result ([ordered]@{ ok = $false; error = $_.Exception.Message })
}
