param(
    [Parameter(Mandatory = $true)][ValidateSet('State', 'GuestNetwork', 'Checkpoint', 'TrackingCheckpoint', 'KeepReferencePoint', 'DiskChanges', 'RemoveReferencePoint', 'RemoveCheckpoint', 'Shutdown', 'Start', 'TurnOff', 'Rename', 'RestoreName', 'HoldStart')][string]$Mode,
    [Parameter(Mandatory = $true)][string]$VMId,
    [string]$ComputerName = '',
    [string]$CheckpointId = '',
    [string]$ReferencePointId = '',
    [string]$DiskPath = '',
    [string]$LimitId = '',
    [long]$DiskSize = 0,
    [string]$VMName = '',
    [string]$NewName = '',
    [string]$NoteBase64 = '',
    [string]$ExpectNoteBase64 = '',
    [switch]$PutStartBack,
    [Parameter(Mandatory = $true)][string]$ResultPath
)

# Host steps for copying a Hyper-V VM while it runs. The only changes it can
# make are: create this application's own checkpoint (named below; a
# recovery checkpoint when change tracking is wanted), remove that same
# checkpoint (found by its ID and name, never any other), keep that same
# recovery checkpoint as a change tracking reference point, remove a
# reference point of this VM whose ID the application recorded when it kept
# it, ask the guest to shut down through the shutdown integration service
# (never a forced power-off), and, for Roll back after a cutover, start the
# old VM again (Start, only when its ID and -VMName still match). Once the
# new VM is fixed up, Rename gives the old VM, powered off and still named
# -VMName, the MIGRATED name and note (fixup_mark.go); RestoreName puts the
# name back, and the note only while it is still the one Rename wrote.
# HoldStart stops the old VM, powered off after its cutover, from starting
# with its host, and Start -PutStartBack undoes that. The
# notes travel as base64 because they hold line breaks. State, GuestNetwork
# and DiskChanges only read. It uses WMI (root\virtualization\v2) with the
# account running it, locally or on -ComputerName, and needs no Hyper-V
# PowerShell module.
# Compatible with Windows PowerShell 3.0 (Windows Server 2012) and later.

$ErrorActionPreference = 'Stop'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }

$CheckpointName = 'Server Inventory and Migration Manager copy'
$Namespace = 'root\virtualization\v2'

function Write-Line { param([string]$Text) [Console]::Out.WriteLine($Text); [Console]::Out.Flush() }
function Write-Log { param([string]$Message) Write-Line ('{0} {1}' -f (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'), $Message) }
function Write-Result {
    param([bool]$Ok, [string]$ErrorText, $Result)
    $json = ConvertTo-Json -InputObject @{ ok = $Ok; error = $ErrorText; result = $Result } -Depth 8 -Compress
    [IO.File]::WriteAllText($ResultPath, $json, (New-Object System.Text.UTF8Encoding($false)))
}

function Get-Wmi {
    param([string]$Class, [string]$Filter = '')
    $arguments = @{ Namespace = $Namespace; Class = $Class }
    if ($Filter) { $arguments.Filter = $Filter }
    if ($ComputerName) { $arguments.ComputerName = $ComputerName }
    return @(Get-WmiObject @arguments)
}

function Get-VM {
    if ($VMId -notmatch '^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$') { throw 'The VM ID is not a Hyper-V VM ID.' }
    $vm = Get-Wmi -Class 'Msvm_ComputerSystem' -Filter ("Name='" + $VMId + "'") | Select-Object -First 1
    if (-not $vm) { throw 'The VM was not found on the Hyper-V host. Read the host again.' }
    return $vm
}

function Get-PowerState {
    param($VM)
    switch ([int]$VM.EnabledState) {
        2 { return 'poweredOn' }
        3 { return 'poweredOff' }
        default { return 'suspended' }
    }
}

# A drive's key is its InstanceID after the first backslash: the same for
# the VM's own settings and for each checkpoint's copy of them.
function Get-DiskKey {
    param([string]$InstanceID)
    $index = $InstanceID.IndexOf('\')
    if ($index -lt 0) { return $InstanceID }
    return $InstanceID.Substring($index + 1)
}

function Get-Disks {
    param([string]$SettingsInstanceID)
    $prefix = $SettingsInstanceID + '\'
    $disks = @()
    foreach ($drive in (Get-Wmi -Class 'Msvm_StorageAllocationSettingData')) {
        if (-not ([string]$drive.InstanceID).StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) { continue }
        if ([int]$drive.ResourceType -ne 31 -or -not $drive.HostResource) { continue }
        $disks += @{ key = (Get-DiskKey ([string]$drive.InstanceID)); path = [string](@($drive.HostResource)[0]) }
    }
    return $disks
}

function Get-WmiClassObject {
    param([string]$Class)
    $server = '.'
    if ($ComputerName) { $server = $ComputerName }
    return [wmiclass]('\\' + $server + '\' + $Namespace + ':' + $Class)
}

# Reference points exist from Windows Server 2016; an older host has no
# class for them, which reads as none.
function Get-ReferencePoints {
    try {
        return @(Get-Wmi -Class 'Msvm_VirtualSystemReferencePoint' -Filter ("VirtualSystemIdentifier='" + $VMId + "'"))
    } catch {
        return @()
    }
}

function Get-Snapshots {
    return @(Get-Wmi -Class 'Msvm_VirtualSystemSettingData' | Where-Object { [string]$_.VirtualSystemIdentifier -ieq $VMId -and ([string]$_.VirtualSystemType) -like 'Microsoft:Hyper-V:Snapshot:*' })
}

function Wait-HyperVJob {
    param($Result, [string]$Action)
    $code = [int]$Result.ReturnValue
    if ($code -eq 0) { return }
    if ($code -ne 4096) { throw ($Action + ' failed (code ' + $code + ').') }
    $job = [wmi]$Result.Job
    while ([int]$job.JobState -eq 3 -or [int]$job.JobState -eq 4) {
        Start-Sleep -Seconds 2
        $job = [wmi]$Result.Job
    }
    if ([int]$job.JobState -ne 7) {
        $text = [string]$job.ErrorDescription
        if (-not $text) { $text = 'state ' + $job.JobState }
        throw ($Action + ' failed: ' + $text)
    }
}

# Whether the system in the VM answers the host, in the words of
# Read-HyperVHost.ps1. It never fails a read.
function Get-Heartbeat {
    try {
        $heartbeat = Get-Wmi -Class 'Msvm_HeartbeatComponent' -Filter ("SystemName='" + $VMId + "'") | Select-Object -First 1
        if (-not $heartbeat) { return '' }
        if ([int]$heartbeat.EnabledState -eq 3) { return 'disabled' }
        $status = @($heartbeat.OperationalStatus)
        if ($status.Count -eq 0) { return '' }
        switch ([int]$status[0]) {
            2 { return 'ok' }
            3 { return 'degraded' }
            12 { return 'noContact' }
            13 { return 'lostCommunication' }
            default { return ('status ' + $status[0]) }
        }
    } catch { return '' }
}

function Get-State {
    $vm = Get-VM
    $current = Get-Wmi -Class 'Msvm_VirtualSystemSettingData' | Where-Object { [string]$_.VirtualSystemIdentifier -ieq $VMId -and [string]$_.VirtualSystemType -eq 'Microsoft:Hyper-V:System:Realized' } | Select-Object -First 1
    if (-not $current) { throw 'The VM''s settings could not be read.' }
    $names = @()
    $own = @()
    foreach ($snapshot in (Get-Snapshots)) {
        $names += [string]$snapshot.ElementName
        if ([string]$snapshot.ElementName -ne $CheckpointName) { continue }
        $made = ''
        try { $made = [Management.ManagementDateTimeConverter]::ToDateTime([string]$snapshot.CreationTime).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ', [Globalization.CultureInfo]::InvariantCulture) } catch { }
        $own += @{ id = [string]$snapshot.InstanceID; made = $made }
    }
    return @{ name = [string]$vm.ElementName; powerState = (Get-PowerState $vm); heartbeat = (Get-Heartbeat); startAction = [int]$current.AutomaticStartupAction; version = [string]$current.Version; notes = (Get-NotesText $current); checkpoints = $names; own = $own; disks = @(Get-Disks ([string]$current.InstanceID)) }
}

function Assert-NoOwnCheckpoint {
    foreach ($snapshot in (Get-Snapshots)) {
        if ([string]$snapshot.ElementName -eq $CheckpointName) { throw ('The VM already has a checkpoint named "' + $CheckpointName + '". Delete it in Hyper-V Manager first.') }
    }
}

# kept settings: begin
# What a new VM takes over from the old one besides its size, disks and
# networks (hyperv_kept.go). The same text is in Read-HyperVHost.ps1, which
# reads with CIM, and in Move-HyperVVM.ps1, which reads with WMI.
function Get-KeptSettings {
    param($Setting, $Processor, $TimeSync, $Disks)
    $kept = @{ startAction = 0; startDelay = 0; stopAction = 0; cpuReserve = 0; cpuLimit = 0; cpuWeight = 0; cpuCompatible = $false; cpuOlder = $false; nested = $false; timeSyncOff = $false; diskLimits = $false; checkpoints = 0; notes = '' }
    if ($Setting) {
        $kept.startAction = [int]$Setting.AutomaticStartupAction
        $kept.stopAction = [int]$Setting.AutomaticShutdownAction
        $kept.checkpoints = [int]$Setting.UserSnapshotType
        $delay = $Setting.AutomaticStartupActionDelay
        if ($delay -is [TimeSpan]) { $kept.startDelay = [int]$delay.TotalSeconds }
        elseif ([string]$delay -match '^(\d{8})(\d{2})(\d{2})(\d{2})\.\d+:') { $kept.startDelay = [int]$Matches[1] * 86400 + [int]$Matches[2] * 3600 + [int]$Matches[3] * 60 + [int]$Matches[4] }
        $kept.notes = (@($Setting.Notes) | Where-Object { $_ }) -join "`n"
    }
    if ($Processor) {
        $kept.cpuReserve = [int]$Processor.Reservation
        $kept.cpuLimit = [int]$Processor.Limit
        $kept.cpuWeight = [int]$Processor.Weight
        $kept.cpuCompatible = [bool]$Processor.LimitProcessorFeatures
        $kept.cpuOlder = [bool]$Processor.LimitCPUID
        $kept.nested = [bool]$Processor.ExposeVirtualizationExtensions
    }
    foreach ($item in @($TimeSync)) { if ($item -and [int]$item.EnabledState -eq 3) { $kept.timeSyncOff = $true } }
    foreach ($item in @($Disks)) { if ($item -and ([int64]$item.IOPSLimit -gt 0 -or [int64]$item.IOPSReservation -gt 0)) { $kept.diskLimits = $true } }
    return $kept
}

# The features of an adapter's port have IDs that start with the adapter's own.
function Get-KeptPort {
    param([string]$PortId, $Security, $Bandwidth, $Vlans)
    $kept = @{ macSpoofing = $false; dhcpGuard = $false; routerGuard = $false; teaming = $false; priorityTag = $false; mirror = 0; maxBandwidth = 0; minBandwidth = $false; trunk = $false; deviceNaming = $false }
    $prefix = $PortId + '\'
    foreach ($item in @($Security)) {
        if (-not $item -or -not ([string]$item.InstanceID).StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) { continue }
        $kept.macSpoofing = [bool]$item.AllowMacSpoofing
        $kept.dhcpGuard = [bool]$item.EnableDhcpGuard
        $kept.routerGuard = [bool]$item.EnableRouterGuard
        $kept.teaming = [bool]$item.AllowTeaming
        $kept.priorityTag = [bool]$item.AllowIeeePriorityTag
        $kept.mirror = [int]$item.MonitorMode
    }
    foreach ($item in @($Bandwidth)) {
        if (-not $item -or -not ([string]$item.InstanceID).StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) { continue }
        $kept.maxBandwidth = [int64]$item.Limit
        $kept.minBandwidth = ([int64]$item.Reservation -gt 0 -or [int64]$item.Weight -gt 0)
    }
    foreach ($item in @($Vlans)) {
        if (-not $item -or -not ([string]$item.InstanceID).StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) { continue }
        if ([int]$item.OperationMode -eq 2) { $kept.trunk = $true }
    }
    return $kept
}
# kept settings: end

function Get-OptionalWmi {
    param([string]$Class)
    try { return Get-Wmi -Class $Class } catch { return @() }
}

# What the running VM reports about each adapter now, in the same form as
# Read-HyperVHost.ps1.
function Get-GuestNetwork {
    $vm = Get-VM
    $current = '^Microsoft:' + [regex]::Escape($VMId) + '\\'
    $configs = @(Get-Wmi -Class 'Msvm_GuestNetworkAdapterConfiguration')
    $security = Get-OptionalWmi -Class 'Msvm_EthernetSwitchPortSecuritySettingData'
    $bandwidth = Get-OptionalWmi -Class 'Msvm_EthernetSwitchPortBandwidthSettingData'
    $vlans = Get-OptionalWmi -Class 'Msvm_EthernetSwitchPortVlanSettingData'
    $nics = @()
    foreach ($class in @('Msvm_SyntheticEthernetPortSettingData', 'Msvm_EmulatedEthernetPortSettingData')) {
        foreach ($port in @(Get-Wmi -Class $class | Where-Object { [string]$_.InstanceID -match $current })) {
            $nic = @{ name = [string]$port.ElementName; mac = [string]$port.Address; staticMac = [bool]$port.StaticMacAddress; legacy = ($class -like '*Emulated*'); addresses = @(); subnets = @(); gateways = @(); dns = @(); dhcp = $true; guestKnown = $false; port = '' }
            $portId = ([string]$port.InstanceID).Split('\')[-1]
            if (-not $nic.legacy) { $nic.port = [string]@($port.VirtualSystemIdentifiers)[0] }
            $nic.kept = Get-KeptPort -PortId ([string]$port.InstanceID) -Security $security -Bandwidth $bandwidth -Vlans $vlans
            $nic.kept.deviceNaming = [bool]$port.DeviceNamingEnabled
            foreach ($config in @($configs | Where-Object { [string]$_.InstanceID -like ('*' + $portId) })) {
                $nic.guestKnown = $true
                $nic.dhcp = [bool]$config.DHCPEnabled
                $addresses = @($config.IPAddresses); $subnets = @($config.Subnets)
                for ($i = 0; $i -lt $addresses.Count; $i++) {
                    if (-not $addresses[$i]) { continue }
                    $nic.addresses += [string]$addresses[$i]
                    if ($i -lt $subnets.Count) { $nic.subnets += [string]$subnets[$i] } else { $nic.subnets += '' }
                }
                $nic.gateways = @(@($config.DefaultGateways) | Where-Object { $_ } | ForEach-Object { [string]$_ })
                $nic.dns = @(@($config.DNSServers) | Where-Object { $_ } | ForEach-Object { [string]$_ })
            }
            $nics += $nic
        }
    }
    $report = @{ powerState = (Get-PowerState $vm); nics = $nics; cpus = 0; memoryMB = 0; dynamicMemory = $false; memoryMinMB = 0; memoryLimitMB = 0; memoryBuffer = 0; memoryWeight = 0 }
    $ownProcessor = $null
    foreach ($item in @(Get-Wmi -Class 'Msvm_ProcessorSettingData' | Where-Object { [string]$_.InstanceID -match $current })) { $report.cpus = [int]$item.VirtualQuantity; $ownProcessor = $item; break }
    foreach ($item in @(Get-Wmi -Class 'Msvm_MemorySettingData' | Where-Object { [string]$_.InstanceID -match $current })) { $report.memoryMB = [int64]$item.VirtualQuantity; $report.dynamicMemory = [bool]$item.DynamicMemoryEnabled; $report.memoryMinMB = [int64]$item.Reservation; $report.memoryLimitMB = [int64]$item.Limit; $report.memoryBuffer = [int]$item.TargetMemoryBuffer; $report.memoryWeight = [int]$item.Weight; break }
    $report.kept = Get-KeptSettings -Setting (Get-RealizedSettings) -Processor $ownProcessor -TimeSync @(Get-OptionalWmi -Class 'Msvm_TimeSyncComponentSettingData' | Where-Object { [string]$_.InstanceID -match $current }) -Disks @(Get-OptionalWmi -Class 'Msvm_StorageAllocationSettingData' | Where-Object { [string]$_.InstanceID -match $current })
    return $report
}

function Get-RealizedSettings {
    return (Get-Wmi -Class 'Msvm_VirtualSystemSettingData' | Where-Object { [string]$_.VirtualSystemIdentifier -ieq $VMId -and [string]$_.VirtualSystemType -eq 'Microsoft:Hyper-V:System:Realized' } | Select-Object -First 1)
}

function Set-StartAction {
    param($Settings, [int]$Action)
    $Settings.AutomaticStartupAction = [uint16]$Action
    $service = Get-Wmi -Class 'Msvm_VirtualSystemManagementService' | Select-Object -First 1
    Wait-HyperVJob ($service.ModifySystemSettings($Settings.GetText(1))) 'Changing the automatic start'
}

# After a cutover the old VM is off and the new one has its name and address.
# With automatic start "Always" (4) a restart of the old host would start it
# beside the new one, so it is set to nothing (2). Roll back undoes it.
function Set-StartHeld {
    if (-not $VMName) { throw 'No name was given.' }
    $vm = Get-VM
    if ([string]$vm.ElementName -ne $VMName) { throw ('The VM with this ID is now named ' + [string]$vm.ElementName + '; its automatic start was not changed.') }
    $settings = Get-RealizedSettings
    if (-not $settings) { throw 'The VM''s settings could not be read.' }
    if ([int]$settings.AutomaticStartupAction -ne 4) { return @{ held = $false } }
    if ([int]$vm.EnabledState -ne 3) { throw 'The VM is not powered off; its automatic start was not changed.' }
    Write-Log ('The old VM ' + $VMName + ' no longer starts with its host.')
    Set-StartAction $settings 2
    if ([int](Get-RealizedSettings).AutomaticStartupAction -ne 2) { throw 'Hyper-V kept the automatic start.' }
    return @{ held = $true }
}

function Get-SnapshotIds {
    $ids = @{}
    foreach ($snapshot in (Get-Snapshots)) { $ids[[string]$snapshot.InstanceID] = $true }
    return $ids
}

# Finds the one checkpoint created since $Before and gives it this
# application's name.
function Complete-Checkpoint {
    param($Before, [bool]$Recovery, [string]$Note)
    $created = @(Get-Snapshots | Where-Object { -not $Before.ContainsKey([string]$_.InstanceID) })
    if ($created.Count -ne 1) { throw ('Hyper-V reported ' + $created.Count + ' new checkpoints; expected one. Check the VM''s checkpoints in Hyper-V Manager.') }
    $snapshot = $created[0]
    $snapshot.ElementName = $CheckpointName
    $management = Get-Wmi -Class 'Msvm_VirtualSystemManagementService' | Select-Object -First 1
    try {
        Wait-HyperVJob ($management.ModifySystemSettings($snapshot.GetText(2))) 'Naming the checkpoint'
    } catch {
        Write-Log ('The checkpoint could not be named; it is removed by its ID. ' + $_.Exception.Message)
    }
    return @{ id = [string]$snapshot.InstanceID; disks = @(Get-Disks ([string]$snapshot.InstanceID)); recovery = $Recovery; note = $Note }
}

function New-Checkpoint {
    param([string]$Note = '')
    $vm = Get-VM
    Assert-NoOwnCheckpoint
    $before = Get-SnapshotIds
    $service = Get-Wmi -Class 'Msvm_VirtualSystemSnapshotService' | Select-Object -First 1
    Write-Log ('Creating checkpoint "' + $CheckpointName + '".')
    # SnapshotType 2: a full checkpoint, of the type the VM's settings choose
    # (production, falling back to standard where the VM allows it).
    Wait-HyperVJob ($service.CreateSnapshot($vm.__PATH, $null, 2)) 'Creating the checkpoint'
    return Complete-Checkpoint $before $false $Note
}

# A recovery checkpoint (SnapshotType 32768, the type Hyper-V backups use)
# can become a change tracking reference point. It is application consistent
# when the guest's backup integration service answers, with a copy backup
# inside the guest so application backup history is untouched, else crash
# consistent. A VM that cannot have one gets an ordinary checkpoint.
function New-TrackingCheckpoint {
    $vm = Get-VM
    Assert-NoOwnCheckpoint
    $before = Get-SnapshotIds
    $service = Get-Wmi -Class 'Msvm_VirtualSystemSnapshotService' | Select-Object -First 1
    $note = ''
    $settingsClass = $null
    try {
        $settingsClass = Get-WmiClassObject 'Msvm_VirtualSystemSnapshotSettingData'
    } catch {
        $note = 'this host has no recovery checkpoints (Windows Server 2016 or later is needed)'
    }
    if ($settingsClass) {
        foreach ($level in @(1, 2)) {
            $settings = $settingsClass.CreateInstance()
            $settings.ConsistencyLevel = $level
            $settings.IgnoreNonSnapshottableDisks = $false
            try { $settings.GuestBackupType = 2 } catch { }
            $kind = 'application consistent'
            if ($level -eq 2) { $kind = 'crash consistent' }
            Write-Log ('Creating checkpoint "' + $CheckpointName + '" as a ' + $kind + ' recovery checkpoint for change tracking.')
            try {
                Wait-HyperVJob ($service.CreateSnapshot($vm.__PATH, $settings.GetText(2), 32768)) 'Creating the recovery checkpoint'
                return Complete-Checkpoint $before $true ''
            } catch {
                $note = $_.Exception.Message
                if (@(Get-Snapshots | Where-Object { -not $before.ContainsKey([string]$_.InstanceID) }).Count -gt 0) { throw }
            }
        }
    }
    Write-Log ('Hyper-V change tracking is not available for this VM (' + $note + '); using an ordinary checkpoint.')
    return New-Checkpoint $note
}

function Get-OwnSnapshot {
    $snapshot = Get-Snapshots | Where-Object { [string]$_.InstanceID -eq $CheckpointId } | Select-Object -First 1
    if (-not $snapshot) { return $null }
    if ([string]$snapshot.ElementName -ne $CheckpointName -and -not ([string]$snapshot.ElementName).StartsWith([string](Get-VM).ElementName)) {
        throw ('The checkpoint with this ID is "' + $snapshot.ElementName + '", not this application''s; it was left alone.')
    }
    return $snapshot
}

function Remove-OwnReferencePoint {
    param([string]$Id)
    $point = Get-ReferencePoints | Where-Object { [string]$_.InstanceID -eq $Id } | Select-Object -First 1
    if (-not $point) { Write-Log 'The earlier reference point is already gone.'; return $false }
    $service = Get-Wmi -Class 'Msvm_VirtualSystemReferencePointService' | Select-Object -First 1
    $in = $service.GetMethodParameters('DestroyReferencePoint')
    $in.AffectedReferencePoint = [string]$point.__PATH
    Wait-HyperVJob ($service.InvokeMethod('DestroyReferencePoint', $in, $null)) 'Removing the reference point'
    Write-Log 'Removed the earlier change tracking reference point.'
    return $true
}

function Convert-CheckpointToReferencePoint {
    if (-not $CheckpointId) { throw 'No checkpoint was named.' }
    $snapshot = Get-OwnSnapshot
    if (-not $snapshot) { throw 'The checkpoint is gone, so it could not be kept for change tracking.' }
    if ([string]$snapshot.VirtualSystemType -ne 'Microsoft:Hyper-V:Snapshot:Recovery') { throw 'The checkpoint is not a recovery checkpoint.' }
    $before = @{}
    foreach ($existing in (Get-ReferencePoints)) { $before[[string]$existing.InstanceID] = $true }
    $service = Get-Wmi -Class 'Msvm_VirtualSystemSnapshotService' | Select-Object -First 1
    $in = $service.GetMethodParameters('ConvertToReferencePoint')
    $in.AffectedSnapshot = [string]$snapshot.__PATH
    Write-Log 'Keeping the checkpoint as a change tracking reference point (Hyper-V merges the checkpoint into the disks).'
    $result = $service.InvokeMethod('ConvertToReferencePoint', $in, $null)
    Wait-HyperVJob $result 'Keeping the reference point'
    $point = $null
    if ($result.ResultingReferencePoint) {
        try { $point = [wmi][string]$result.ResultingReferencePoint } catch { $point = $null }
    }
    if (-not $point) {
        $created = @(Get-ReferencePoints | Where-Object { -not $before.ContainsKey([string]$_.InstanceID) })
        if ($created.Count -ne 1) { throw ('Hyper-V reported ' + $created.Count + ' new reference points; expected one.') }
        $point = $created[0]
    }
    if ([string]$point.VirtualSystemIdentifier -ine $VMId) { throw 'Hyper-V returned a reference point of another VM.' }
    $known = @{}
    foreach ($disk in (Get-Disks ([string]$snapshot.InstanceID))) { $known[([string]$disk.key).ToLowerInvariant()] = $true }
    $current = Get-Wmi -Class 'Msvm_VirtualSystemSettingData' | Where-Object { [string]$_.VirtualSystemIdentifier -ieq $VMId -and [string]$_.VirtualSystemType -eq 'Microsoft:Hyper-V:System:Realized' } | Select-Object -First 1
    if ($current) {
        foreach ($disk in (Get-Disks ([string]$current.InstanceID))) { $known[([string]$disk.key).ToLowerInvariant()] = $true }
    }
    $ids = @($point.VirtualDiskIdentifiers)
    $rcts = @($point.ResilientChangeTrackingIdentifiers)
    $disks = @()
    $unmatched = @()
    for ($index = 0; $index -lt $ids.Count -and $index -lt $rcts.Count; $index++) {
        $key = Get-DiskKey ([string]$ids[$index])
        if ($known.ContainsKey($key.ToLowerInvariant())) {
            $disks += @{ key = $key; rct = [string]$rcts[$index] }
        } else {
            $unmatched += [string]$ids[$index]
        }
    }
    $removed = $false
    if ($ReferencePointId -and $ReferencePointId -ne [string]$point.InstanceID) {
        try {
            $removed = Remove-OwnReferencePoint $ReferencePointId
        } catch {
            Write-Log ('The earlier reference point could not be removed: ' + $_.Exception.Message)
        }
    }
    return @{ id = [string]$point.InstanceID; disks = $disks; unmatched = $unmatched; removedPrevious = $removed }
}

# Lists the areas of a virtual hard disk written since the RCT ID, rounded
# out to whole megabytes and joined, so the answer stays small.
function Get-DiskChanges {
    if (-not $DiskPath) { throw 'No disk was named.' }
    if (-not $LimitId) { throw 'No change tracking ID was given.' }
    if ($DiskSize -le 0) { throw 'The disk size was not given.' }
    [void](Get-VM)
    $service = Get-Wmi -Class 'Msvm_ImageManagementService' | Select-Object -First 1
    $unit = [long]1048576
    $offsets = New-Object 'System.Collections.Generic.List[long]'
    $lengths = New-Object 'System.Collections.Generic.List[long]'
    $position = [long]0
    while ($position -lt $DiskSize) {
        $in = $service.GetMethodParameters('GetVirtualDiskChanges')
        $in.Path = $DiskPath
        $in.LimitId = $LimitId
        $in.ByteOffset = [uint64]$position
        $in.ByteLength = [uint64]($DiskSize - $position)
        $out = $service.InvokeMethod('GetVirtualDiskChanges', $in, $null)
        $code = [int]$out.ReturnValue
        if ($code -eq 4096) {
            Wait-HyperVJob $out 'Listing the changed areas'
        } elseif ($code -ne 0) {
            throw ('Hyper-V could not list the changed areas (code ' + $code + ').')
        }
        $processed = [long]$out.ProcessedByteLength
        if ($processed -le 0) { throw 'Hyper-V reported no progress listing the changed areas.' }
        $changedOffsets = @($out.ChangedByteOffsets)
        $changedLengths = @($out.ChangedByteLengths)
        if ($changedOffsets.Count -ne $changedLengths.Count) { throw 'Hyper-V gave a different number of offsets and lengths.' }
        for ($index = 0; $index -lt $changedOffsets.Count; $index++) {
            $start = [long]$changedOffsets[$index]
            $end = $start + [long]$changedLengths[$index]
            if ([long]$changedLengths[$index] -le 0) { continue }
            $start = $start - ($start % $unit)
            if ($end % $unit -ne 0) { $end = $end + $unit - ($end % $unit) }
            if ($end -gt $DiskSize) { $end = $DiskSize }
            $last = $offsets.Count - 1
            if ($last -ge 0 -and $start -le ($offsets[$last] + $lengths[$last])) {
                $joined = [Math]::Max($offsets[$last] + $lengths[$last], $end)
                $lengths[$last] = $joined - $offsets[$last]
            } else {
                $offsets.Add($start)
                $lengths.Add($end - $start)
            }
        }
        $position += $processed
    }
    Write-Log ('Hyper-V change tracking listed ' + $offsets.Count + ' changed areas.')
    return @{ offsets = $offsets.ToArray(); lengths = $lengths.ToArray() }
}

function Remove-ReferencePoint {
    if (-not $ReferencePointId) { throw 'No reference point was named.' }
    [void](Get-VM)
    return @{ removed = (Remove-OwnReferencePoint $ReferencePointId) }
}

function Remove-Checkpoint {
    if (-not $CheckpointId) { throw 'No checkpoint was named.' }
    $snapshot = Get-OwnSnapshot
    if (-not $snapshot) { Write-Log 'The checkpoint is already gone.'; return @{ removed = $false } }
    $service = Get-Wmi -Class 'Msvm_VirtualSystemSnapshotService' | Select-Object -First 1
    Write-Log 'Removing the checkpoint (Hyper-V merges it into the disks).'
    Wait-HyperVJob ($service.DestroySnapshot($snapshot.__PATH)) 'Removing the checkpoint'
    return @{ removed = $true }
}

function Stop-Guest {
    $vm = Get-VM
    if ([int]$vm.EnabledState -eq 3) { return @{ powerState = 'poweredOff' } }
    $name = [string]$vm.ElementName
    if ([int]$vm.EnabledState -ne 2) { throw ($name + ' is saved or paused. Start it, or shut it down yourself, then try again.') }
    $component = Get-Wmi -Class 'Msvm_ShutdownComponent' -Filter ("SystemName='" + $VMId + "'") | Select-Object -First 1
    if (-not $component) { throw ($name + ' has no shutdown integration service. Shut it down from inside the VM, then try again.') }
    Write-Log 'Asking the guest to shut down.'
    $code = [int]($component.InitiateShutdown($false, 'Migration cutover by Server Inventory and Migration Manager')).ReturnValue
    if ($code -ne 0 -and $code -ne 4096) { throw ($name + ' refused to shut down (code ' + $code + '). Shut it down from inside the VM, then try again.') }
    $deadline = (Get-Date).AddMinutes(20)
    while ((Get-Date) -lt $deadline) {
        Start-Sleep -Seconds 5
        $vm = Get-VM
        if ([int]$vm.EnabledState -eq 3) { Write-Log 'The VM is off.'; return @{ powerState = 'poweredOff' } }
    }
    return @{ powerState = (Get-PowerState $vm) }
}

# Start-Source starts the old VM for a rollback (rollback.go), after the new
# VM was confirmed off. Its name must still match; nothing else changes.
function Start-Source {
    $vm = Get-VM
    if (-not $VMName -or [string]$vm.ElementName -ne $VMName) { throw ('The VM with this ID is now named ' + [string]$vm.ElementName + '; it was not started.') }
    if ($PutStartBack) {
        try {
            $settings = Get-RealizedSettings
            if ([int]$settings.AutomaticStartupAction -eq 2) { Set-StartAction $settings 4; Write-Log 'The old VM starts with its host again, as before the cutover.' }
        } catch { Write-Log ('The automatic start of the old VM was not put back: ' + $_.Exception.Message + ' Set it in Hyper-V Manager.') }
    }
    if ([int]$vm.EnabledState -eq 2) { Write-Log 'The old VM is already running.'; return @{ powerState = 'poweredOn' } }
    Write-Log ('Starting the old VM ' + $VMName + '.')
    Wait-HyperVJob ($vm.RequestStateChange(2)) 'Starting the VM'
    $vm = Get-VM
    return @{ powerState = (Get-PowerState $vm) }
}

# Stop-Source turns the old VM off at once (Force power off of a live target
# move whose old server did not finish shutting down, rule 305; only when the
# person asks). Its name must still match; nothing else changes.
function Stop-Source {
    $vm = Get-VM
    if (-not $VMName -or [string]$vm.ElementName -ne $VMName) { throw ('The VM with this ID is now named ' + [string]$vm.ElementName + '; it was not turned off.') }
    if ([int]$vm.EnabledState -eq 3) { Write-Log 'The VM is already off.'; return @{ powerState = 'poweredOff' } }
    Write-Log ('Turning the VM ' + $VMName + ' off.')
    Wait-HyperVJob ($vm.RequestStateChange(3)) 'Turning the VM off'
    $vm = Get-VM
    return @{ powerState = (Get-PowerState $vm) }
}

function Get-NotesText {
    param($Settings)
    return ((@($Settings.Notes) | Where-Object { $_ -ne $null }) -join "`n")
}

function ConvertFrom-Base64Text {
    param([string]$Text)
    if (-not $Text) { return '' }
    return [System.Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($Text))
}

function Set-NameAndNote {
    param([string]$Name, [string]$Note)
    $settings = Get-Wmi -Class 'Msvm_VirtualSystemSettingData' | Where-Object { [string]$_.VirtualSystemIdentifier -ieq $VMId -and [string]$_.VirtualSystemType -eq 'Microsoft:Hyper-V:System:Realized' } | Select-Object -First 1
    if (-not $settings) { throw 'The VM''s settings could not be read.' }
    $settings.ElementName = $Name
    $settings.Notes = @($Note)
    $service = Get-Wmi -Class 'Msvm_VirtualSystemManagementService' | Select-Object -First 1
    Wait-HyperVJob ($service.ModifySystemSettings($settings.GetText(1))) 'Renaming the VM'
}

function Rename-Source {
    if (-not $VMName -or -not $NewName) { throw 'No name was given.' }
    $vm = Get-VM
    if ([string]$vm.ElementName -eq $NewName) { Write-Log 'The old VM already has that name.'; return @{ renamed = $false } }
    if ([string]$vm.ElementName -ne $VMName) { throw ('The VM with this ID is now named ' + [string]$vm.ElementName + '; it was not renamed.') }
    if ([int]$vm.EnabledState -ne 3) { throw 'The VM is not powered off; it was not renamed.' }
    Write-Log ('Renaming the old VM to ' + $NewName + ' and adding a note.')
    Set-NameAndNote $NewName (ConvertFrom-Base64Text $NoteBase64)
    return @{ renamed = $true }
}

function Restore-SourceName {
    if (-not $VMName -or -not $NewName) { throw 'No name was given.' }
    $vm = Get-VM
    if ([string]$vm.ElementName -eq $VMName) { Write-Log ('The old VM is already named ' + $VMName + '.'); return @{ renamed = $false } }
    if ([string]$vm.ElementName -ne $NewName) { throw ('The VM with this ID is now named ' + [string]$vm.ElementName + '; it was not renamed back.') }
    $current = Get-Wmi -Class 'Msvm_VirtualSystemSettingData' | Where-Object { [string]$_.VirtualSystemIdentifier -ieq $VMId -and [string]$_.VirtualSystemType -eq 'Microsoft:Hyper-V:System:Realized' } | Select-Object -First 1
    $note = Get-NotesText $current
    if ($note -eq (ConvertFrom-Base64Text $ExpectNoteBase64)) { $note = ConvertFrom-Base64Text $NoteBase64 }
    Write-Log ('Renaming the old VM back to ' + $VMName + '.')
    Set-NameAndNote $VMName $note
    return @{ renamed = $true }
}

try {
    switch ($Mode) {
        'State' { $result = Get-State }
        'GuestNetwork' { $result = Get-GuestNetwork }
        'Checkpoint' { $result = New-Checkpoint }
        'TrackingCheckpoint' { $result = New-TrackingCheckpoint }
        'KeepReferencePoint' { $result = Convert-CheckpointToReferencePoint }
        'DiskChanges' { $result = Get-DiskChanges }
        'RemoveReferencePoint' { $result = Remove-ReferencePoint }
        'RemoveCheckpoint' { $result = Remove-Checkpoint }
        'Shutdown' { $result = Stop-Guest }
        'Start' { $result = Start-Source }
        'TurnOff' { $result = Stop-Source }
        'Rename' { $result = Rename-Source }
        'RestoreName' { $result = Restore-SourceName }
        'HoldStart' { $result = Set-StartHeld }
    }
    Write-Result $true '' $result
} catch {
    $message = $_.Exception.Message
    if ($message -match 'Invalid namespace') { $message = 'Hyper-V is not installed on this host (it has no root\virtualization\v2 namespace).' }
    Write-Log ('Failed: ' + $message)
    Write-Result $false $message $null
}
