#Requires -Version 5.1
# Invoked only by the signed-in SIMM console. All hosts come from the two
# paired services. There are no command text, password or script parameters.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$WarningPreference = 'SilentlyContinue'
$InformationPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
[Console]::InputEncoding = [Text.UTF8Encoding]::new($false)
$script:changed = $false
$script:reason = 'Check the Windows management tools and the current account on both servers.'

function Assert-NativeCondition {
    param($Condition, [string]$Message)
    if (-not $Condition) {
        $script:reason = $Message
        throw 'Check failed'
    }
}

function Test-NativeHostName {
    param([string]$Computer, [string]$Expected)
    return ($Computer -ieq $Expected -or $Computer -ieq $Expected.Split('.')[0])
}

function Confirm-NativeIdentity {
    param($Plan, $Evidence)
    if ($Plan.sourceID) {
        foreach ($key in 'sourceID','targetID','sourceLogID','targetLogID','objectID') {
            Assert-NativeCondition ([string]$Evidence[$key] -ceq [string]$Plan.$key) 'The volumes, group, database or servers changed since review. Verify the original copy.'
        }
    }
}

function Get-NativeStorageSide {
    param([string]$Computer, [string]$Drive, [string]$Log, [string]$Id, [bool]$Mounted, [bool]$EmptyTarget, [bool]$EmptyLog)
    # The same narrowly scoped inventory runs locally or with Kerberos.
    $read = {
        param($Computer, $Drive, $Log, $Id, $Mounted, $EmptyTarget, $EmptyLog)
        $ErrorActionPreference = 'Stop'
        $local = [System.Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties()
        if (($local.HostName + '.' + $local.DomainName) -ine $Computer) { throw 'Check the host identity' }
        $values = @{}
        foreach ($letter in $Drive,$Log) {
            $isData = $letter -eq $Drive
            $root = $letter + ':\'
            if ($isData -and -not $Mounted) {
                $expected = $Id.Split('|')[-1]
                $parts = @(Get-Partition | Where-Object { $_.Guid -and ([guid]$_.Guid).ToString() -eq $expected })
            } else {
                $parts = @(Get-Partition -DriveLetter $letter)
            }
            if ($parts.Count -ne 1) { throw 'Check the partition' }
            $part = $parts[0]
            $disk = Get-Disk -Number $part.DiskNumber
            if ($disk.PartitionStyle -ne 'GPT' -or $disk.IsBoot -or $disk.IsSystem -or $disk.IsClustered -or
                $disk.IsOffline -or $disk.IsReadOnly -or $disk.HealthStatus -ne 'Healthy' -or
                $part.IsBoot -or $part.IsSystem -or -not $part.Guid -or -not $disk.Guid -or
                -not $part.GptType -or [guid]$part.GptType -ne [guid]'ebd0a0a2-b9e5-4433-87c0-68b6b72699c7' -or
                [int64]$disk.LogicalSectorSize -le 0 -or [int64]$disk.PhysicalSectorSize -le 0) { throw 'Check the data and log disks' }
            $mounts = @($part.AccessPaths | Where-Object { $_ -and $_ -ine $root -and -not $_.StartsWith('\\?\Volume{') })
            if ($mounts.Count -gt 0) { throw 'Check other mounts' }
            if (-not $isData -or $Mounted) {
                $volume = Get-Volume -DriveLetter $letter
                if ($part.IsReadOnly -or $part.IsOffline -or $part.IsHidden -or $volume.HealthStatus -ne 'Healthy' -or
                    $volume.FileSystem -notin 'NTFS','ReFS' -or -not (Test-Path -LiteralPath $root -PathType Container)) {
                    throw 'Check volume availability'
                }
                if (-not $isData -and $EmptyLog -and [int64]$volume.SizeRemaining -lt 9GB) { throw 'Check log free space' }
                if (($isData -and $EmptyTarget) -or (-not $isData -and $EmptyLog)) {
                    $existing = Get-ChildItem -LiteralPath $root -Force -ErrorAction Stop | Where-Object {
                        $_.Name -notin 'System Volume Information','$RECYCLE.BIN' -or -not $_.PSIsContainer -or
                        ($_.Attributes -band [IO.FileAttributes]::ReparsePoint)
                    } | Select-Object -First 1
                    if ($existing) { throw 'Check for files on the destination or log' }
                    $exports = @(Get-SmbShare | Where-Object { -not $_.Special -and $_.Path -and $_.Path.StartsWith($root,[StringComparison]::OrdinalIgnoreCase) })
                    if ($exports.Count) { throw 'Check shares on the destination or log' }
                }
            }
            $values[$letter] = [pscustomobject]@{
                Id = ([guid]$disk.Guid).ToString() + '|' + ([guid]$part.Guid).ToString()
                Partition = ([guid]$part.Guid).ToString()
                Number = [int]$part.DiskNumber
                Size = [int64]$part.Size
                Logical = [int64]$disk.LogicalSectorSize
                Physical = [int64]$disk.PhysicalSectorSize
            }
        }
        if ($values[$Drive].Number -eq $values[$Log].Number) { throw 'Use separate disks' }
        [pscustomobject]@{ Data = $values[$Drive]; Log = $values[$Log] }
    }
    $script:reason = 'Check the data and log drive letters, separate healthy GPT disks, Windows remoting and permissions. Setup needs empty log drives and an empty, unshared destination.'
    if ($Computer.Split('.')[0] -ieq $env:COMPUTERNAME) {
        return & $read $Computer $Drive $Log $Id $Mounted $EmptyTarget $EmptyLog
    }
    return Invoke-Command -ComputerName $Computer -Authentication Kerberos -ScriptBlock $read -ArgumentList $Computer,$Drive,$Log,$Id,$Mounted,$EmptyTarget,$EmptyLog
}

function Get-NativeStorageReport {
    param($Plan, $Volumes)
    $script:reason = 'Windows could not validate the topology. Check the Storage Replica management tools, remoting, network and file server roles on both servers.'
    Test-SRTopology @Volumes -SourceComputerName $Plan.source -DestinationComputerName $Plan.target -DurationInMinutes 1 -IgnorePerfTests -ResultPath $PSScriptRoot -ErrorAction Stop | Out-Null
    $report = @(Get-ChildItem -LiteralPath $PSScriptRoot -File -Filter '*.html')
    Assert-NativeCondition ($report.Count -eq 1 -and $report[0].Length -le 4MB) 'Check the Windows topology report on both servers before trying this setup again.'
    # Display text only. Never execute or return markup from the report.
    $raw = [IO.File]::ReadAllText($report[0].FullName)
    $text = $raw -replace '(?is)<(script|style)\b[^>]*>.*?</\1>', ' ' -replace '<[^>]+>',' '
    $text = ([Net.WebUtility]::HtmlDecode($text) -replace '\s+',' ').Trim()
    Assert-NativeCondition ($text.Length -ge 30 -and $text.Length -le 16000) 'The topology report could not be reviewed in SIMM. Check both servers in Windows.'
    $visible = $text -replace '(?i)\b0 (errors?|failures?|warnings?)\b|\b(errors?|failures?|warnings?)\s*[:=]\s*0\b',''
    Assert-NativeCondition ($visible -notmatch '(?i)\b(failed|failure|fail|not supported|not valid|error|warning|unsuccessful)\b') 'The Windows topology check needs attention. Run Test-SRTopology on the same drives and resolve its findings.'
    return $text
}

function Confirm-NativeGroup {
    param($Group, $Name, $Computer, $Side, $Log, $Description)
    $parts = @($Group.Replicas)
    Assert-NativeCondition ($Group.Name -ceq $Name -and $Group.Description -ceq $Description -and
        (Test-NativeHostName $Group.ComputerName $Computer) -and $Group.IsCluster -eq $false -and
        $Group.ReplicationMode -eq 'Synchronous' -and $parts.Count -eq 1 -and
        ([guid]$parts[0].PartitionId).ToString() -eq $Side.Data.Partition -and
        ([string]$Group.LogVolume).TrimEnd('\') -eq ($Log + ':')) 'The Windows group owner, partition, mode or log has changed. Leave both groups in place and review them in Windows.'
}

function Invoke-NativeStorage {
    param($Plan, $Operation)
    $script:reason = 'Install the Storage Replica management tools on the console and check your Windows rights on both servers.'
    Import-Module StorageReplica -ErrorAction Stop
    $source = $Plan.source
    $target = $Plan.target
    $description = 'SIMM ' + $Plan.id
    $pair = @{
        SourceComputerName = $source
        SourceRGName = 'SIMM-S-' + $Plan.id
        DestinationComputerName = $target
        DestinationRGName = 'SIMM-T-' + $Plan.id
    }
    $volumes = @{
        SourceVolumeName = $Plan.drive + ':'
        SourceLogVolumeName = $Plan.sourceLog + ':'
        DestinationVolumeName = $Plan.destination + ':'
        DestinationLogVolumeName = $Plan.targetLog + ':'
    }
    $setup = $Operation -in 'check','start'
    $left = @(Get-SRGroup -ComputerName $source -ErrorAction Stop)
    $right = @(Get-SRGroup -ComputerName $target -ErrorAction Stop)
    $links = @(Get-SRPartnership -SourceComputerName $source -DestinationComputerName $target -ErrorAction Stop)
    $empty = $left.Count -eq 0 -and $right.Count -eq 0 -and $links.Count -eq 0
    Assert-NativeCondition (($empty -or -not $setup) -and $left.Count -le 1 -and $right.Count -le 1 -and $links.Count -le 1) 'Review existing Storage Replica groups on both servers. SIMM will leave those relationships alone.'
    $a = Get-NativeStorageSide $source $Plan.drive $Plan.sourceLog $Plan.sourceID $true $false $setup
    $b = Get-NativeStorageSide $target $Plan.destination $Plan.targetLog $Plan.targetID ($right.Count -eq 0) $setup $setup
    $e = @{sourceID=$a.Data.Id;targetID=$b.Data.Id;sourceLogID=$a.Log.Id;targetLogID=$b.Log.Id}
    Confirm-NativeIdentity $Plan $e
    Assert-NativeCondition ($a.Data.Size -eq $Plan.size -and $b.Data.Size -eq $Plan.size -and
        $a.Data.Logical -eq $Plan.sector -and $b.Data.Logical -eq $Plan.sector -and
        $a.Data.Physical -eq $b.Data.Physical -and $a.Log.Physical -eq $b.Log.Physical -and
        $a.Log.Logical -eq $b.Log.Logical -and $a.Data.Id -ne $b.Data.Id -and $a.Log.Id -ne $b.Log.Id -and
        $a.Data.Id -ne $b.Log.Id -and $b.Data.Id -ne $a.Log.Id) 'Check the partition lengths, disk identities and physical and logical sector sizes.'
    if ($setup) {
        if ($Operation -eq 'check') {
            $e.topology = Get-NativeStorageReport $Plan $volumes
            $e.state = 'ready'
            $e.detail = 'Review the topology report and both log drives. Windows will replace the entire destination volume and hide it during replication.'
            return $e
        }
        $script:reason = 'Windows did not confirm setup. Verify the groups and partnership before trying another action.'
        $script:changed = $true
        New-SRPartnership @pair @volumes -SourceRGDescription $description -DestinationRGDescription $description -ReplicationMode Synchronous -LogSizeInBytes 8GB -Force -ErrorAction Stop | Out-Null
        return @{}
    }
    if ($empty) {
        Assert-NativeCondition ($Operation -eq 'status') 'The relationship is no longer present. Refresh before returning to the drive plan.'
        $e.state = 'clear'
        $e.detail = 'Both original volumes are mounted. Neither server reports a replication group.'
        return $e
    }
    if ($left.Count) { Confirm-NativeGroup $left[0] $pair.SourceRGName $source $a $Plan.sourceLog $description }
    if ($right.Count) { Confirm-NativeGroup $right[0] $pair.DestinationRGName $target $b $Plan.targetLog $description }
    if ($links.Count) {
        $link = $links[0]
        Assert-NativeCondition ($left.Count -eq 1 -and $right.Count -eq 1 -and
            $link.SourceRGName -ceq $pair.SourceRGName -and $link.DestinationRGName -ceq $pair.DestinationRGName -and
            (Test-NativeHostName $link.SourceComputerName $source) -and (Test-NativeHostName $link.DestinationComputerName $target) -and
            $left[0].IsPrimary -eq $true -and $right[0].IsPrimary -eq $false -and
            $left[0].IsInPartnership -eq $true -and $right[0].IsInPartnership -eq $true) 'The owner or direction of replication changed. Leave the partnership in place and review it in Windows.'
        $replica = @($right[0].Replicas)[0]
        if ($null -ne $replica.NumOfBytesRemaining) { $e.remaining = [int64]$replica.NumOfBytesRemaining }
        if ($null -ne $replica.NumOfBytesRecovered) { $e.copied = [int64]$replica.NumOfBytesRecovered }
        $e.state = 'attention'
        $e.detail = 'Review Windows replication. The original server is still the source.'
        if ($left[0].IsSuspended -eq $false -and $right[0].IsSuspended -eq $false) {
            if ($replica.ReplicationStatus -eq 'InitialBlockCopy' -or $right[0].ReplicationStatus -eq 'InitialBlockCopy') {
                $e.state = 'copying'
                $e.detail = 'Windows is synchronizing the destination. File copying stays paused.'
            } elseif ($left[0].ReplicationStatus -eq 'ContinuouslyReplicating' -and $right[0].ReplicationStatus -eq 'ContinuouslyReplicating' -and
                      $replica.ReplicationStatus -eq 'ContinuouslyReplicating' -and $null -ne $e.remaining -and $e.remaining -eq 0) {
                $e.state = 'healthy'
                $e.detail = 'Windows reports continuous replication and no remaining initial copy.'
            }
        }
    } else {
        foreach ($one in @($left + $right)) {
            Assert-NativeCondition ($one.IsInPartnership -eq $false) 'A replication group is connected elsewhere. Leave both groups in place.'
        }
        $e.state = 'partial'
        $e.detail = 'Only disconnected groups created for this job remain. Review their removal before copying files.'
    }
    if ($Operation -eq 'detach') {
        Assert-NativeCondition ($e.state -in 'healthy','partial') 'Wait for healthy replication and check both groups again.'
        $script:reason = 'Windows could not finish disconnecting this job. Refresh and check each remaining group before trying again.'
        $script:changed = $true
        if ($links.Count) { Remove-SRPartnership @pair -Force -ErrorAction Stop | Out-Null }
        # Verify each group again after disconnection. Never remove a group
        # connected to any other partnership, even after a partial failure.
        foreach ($side in 'target','source') {
            if ($side -eq 'target') {
                if (-not $right.Count) { continue }
                $name = $pair.DestinationRGName; $computer = $target; $disk = $b; $log = $Plan.targetLog; $id = $right[0].Id
            } else {
                if (-not $left.Count) { continue }
                $name = $pair.SourceRGName; $computer = $source; $disk = $a; $log = $Plan.sourceLog; $id = $left[0].Id
            }
            $group = @(Get-SRGroup -ComputerName $computer -ErrorAction Stop)
            Assert-NativeCondition ($group.Count -eq 1 -and $group[0].IsInPartnership -eq $false -and $id -and $group[0].Id -eq $id) 'Confirm the group is disconnected and still belongs to this job.'
            Confirm-NativeGroup $group[0] $name $computer $disk $log $description
            Remove-SRGroup -ComputerName $computer -Name $name -Force -ErrorAction Stop | Out-Null
        }
        return @{}
    }
    return $e
}

function Get-NativeDigest {
    param([string[]]$Values)
    $algorithm = [Security.Cryptography.SHA256]::Create()
    try {
        $bytes = [Text.Encoding]::UTF8.GetBytes(($Values -join [char]0))
        return [BitConverter]::ToString($algorithm.ComputeHash($bytes)).Replace('-','').ToLowerInvariant()
    } finally { $algorithm.Dispose() }
}

function Open-NativeSqlConnection {
    param([string]$Computer,[string]$Instance)
    $endpoint = $Computer
    if ($Instance -ine 'MSSQLSERVER') { $endpoint += '\' + $Instance }
    $builder = [System.Data.SqlClient.SqlConnectionStringBuilder]::new()
    $builder['Data Source'] = $endpoint
    $builder['Integrated Security'] = $true
    $builder['Initial Catalog'] = 'master'
    $builder['Application Name'] = 'SIMM Native Replication'
    $builder['Encrypt'] = $true
    $builder['TrustServerCertificate'] = $false
    $builder['Connect Timeout'] = 12
    $builder['Pooling'] = $false
    $connection = [System.Data.SqlClient.SqlConnection]::new($builder.ConnectionString)
    try { $connection.Open(); return $connection } catch { $connection.Dispose(); throw }
}

function Read-NativeSqlRows {
    param($Connection, $Plan, [string]$Query, [string]$Path = '', [string]$Id = '', [string]$DbId = '')
    $command = $Connection.CreateCommand()
    $command.CommandTimeout = 30
    try {
        $command.CommandText = $Query
        $command.Parameters.Add('@ag',[Data.SqlDbType]::NVarChar,128).Value = $Plan.group
        $command.Parameters.Add('@db',[Data.SqlDbType]::NVarChar,128).Value = $Plan.database
        $command.Parameters.Add('@path',[Data.SqlDbType]::NVarChar,4000).Value = $Path
        $command.Parameters.Add('@gid',[Data.SqlDbType]::NVarChar,64).Value = $Id
        $command.Parameters.Add('@dbid',[Data.SqlDbType]::NVarChar,64).Value = $DbId
        $reader = $command.ExecuteReader()
        try {
            while ($reader.Read()) {
                $row = @{}
                for ($i = 0; $i -lt $reader.FieldCount; $i++) {
                    $v = $null
                    if (-not $reader.IsDBNull($i)) { $v = $reader.GetValue($i) }
                    $row[$reader.GetName($i)] = $v
                }
                [pscustomobject]$row
            }
        } finally { $reader.Dispose() }
    } finally { $command.Dispose() }
}

function Get-NativeSqlMember {
    param($Connection, $Plan, [string]$Computer, [string]$Instance, [string]$Role)
    $script:reason = 'Check SQL Server 2017 or later, Always On, the group name, Windows permissions and the primary and secondary roles.'
    $member = @(Read-NativeSqlRows $Connection $Plan @'
SELECT CONVERT(nvarchar(128),SERVERPROPERTY('ComputerNamePhysicalNetBIOS')) AS Machine,
 ISNULL(CONVERT(nvarchar(128),SERVERPROPERTY('InstanceName')),N'MSSQLSERVER') AS InstanceName,
 CONVERT(int,SERVERPROPERTY('ProductMajorVersion')) AS Major,
 CONVERT(nvarchar(4000),SERVERPROPERTY('InstanceDefaultDataPath')) AS DefaultData,
 CONVERT(nvarchar(4000),SERVERPROPERTY('InstanceDefaultLogPath')) AS DefaultLog,
 g.group_id AS GroupId, r.replica_id AS ReplicaId, r.replica_server_name AS ReplicaName,
 rs.role_desc AS ReplicaRole, r.seeding_mode_desc AS Seeding, r.availability_mode_desc AS ModeName,
 (SELECT COUNT(*) FROM sys.availability_replicas z WHERE z.group_id=g.group_id) AS MemberCount,
 (SELECT COUNT(*) FROM sys.availability_databases_cluster d WHERE d.group_id=g.group_id) AS Databases,
 g.basic_features AS IsBasic
FROM sys.availability_groups g
JOIN sys.availability_replicas r ON r.group_id=g.group_id
JOIN sys.dm_hadr_availability_replica_states rs ON rs.replica_id=r.replica_id AND rs.is_local=1
WHERE g.name=@ag AND g.cluster_type=0 AND g.is_distributed=0 AND rs.operational_state_desc='ONLINE'
 AND SERVERPROPERTY('IsHadrEnabled')=1 AND SERVERPROPERTY('IsClustered')=0
 AND HAS_PERMS_BY_NAME(NULL,NULL,'VIEW ANY DATABASE')=1
'@)
    $m = $member[0]
    $expected = $Computer.Split('.')[0]
    if ($Instance -ine 'MSSQLSERVER') { $expected += '\' + $Instance }
    Assert-NativeCondition ($member.Count -eq 1 -and $m.Machine -ieq $Computer.Split('.')[0] -and $m.InstanceName -ieq $Instance -and
        $m.ReplicaName -ieq $expected -and $m.Major -ge 14 -and $m.ReplicaRole -eq $Role -and $m.MemberCount -eq 2 -and
        $m.ModeName -eq 'SYNCHRONOUS_COMMIT' -and $m.GroupId -and $m.ReplicaId) $script:reason
    return $m
}

function Invoke-NativeSQL {
    param($Plan, $Operation)
    Assert-NativeCondition ($Operation -in 'check','status','start' -and $Plan.group -match '^[a-z0-9_][a-z0-9_. -]{0,127}$' -and
        $Plan.database -match '^[a-z0-9_][a-z0-9_. -]{0,127}$' -and $Plan.instance -match '^[a-z_][a-z0-9_]{0,15}$' -and
        $Plan.targetInstance -match '^[a-z_][a-z0-9_]{0,15}$') 'Check the instance, database and availability group names.'
    $script:reason = 'Connect to both SQL instances with the current Windows account and a trusted SQL certificate for each server name.'
    $source = $null
    $target = $null
    try {
        $source = Open-NativeSqlConnection $Plan.source $Plan.instance
        $target = Open-NativeSqlConnection $Plan.target $Plan.targetInstance
        $a = Get-NativeSqlMember $source $Plan $Plan.source $Plan.instance 'PRIMARY'
        $b = Get-NativeSqlMember $target $Plan $Plan.target $Plan.targetInstance 'SECONDARY'
        Assert-NativeCondition ($a.GroupId -eq $b.GroupId -and $a.Major -eq $b.Major -and $b.Seeding -eq 'AUTOMATIC' -and
            $a.DefaultData -and $a.DefaultData -ieq $b.DefaultData -and $a.DefaultLog -and $a.DefaultLog -ieq $b.DefaultLog) 'Use a two-member synchronous group, automatic seeding, the same SQL version and matching default file locations.'

        $script:reason = 'Check the availability group connection, current Windows permissions and visibility of database metadata.'
        $remote = @(Read-NativeSqlRows $source $Plan @'
SELECT r.replica_id AS ReplicaId, rs.synchronization_health_desc AS Health
FROM sys.availability_groups g JOIN sys.availability_replicas r ON r.group_id=g.group_id
JOIN sys.dm_hadr_availability_replica_states rs ON rs.replica_id=r.replica_id
WHERE g.name=@ag AND rs.is_local=0 AND rs.role_desc='SECONDARY' AND rs.connected_state_desc='CONNECTED'
 AND r.seeding_mode_desc='AUTOMATIC' AND r.availability_mode_desc='SYNCHRONOUS_COMMIT'
'@)
        Assert-NativeCondition ($remote.Count -eq 1 -and $remote[0].ReplicaId -eq $b.ReplicaId) $script:reason
        $db = @(Read-NativeSqlRows $source $Plan @'
SELECT d.name AS DbName, d.group_database_id AS Membership, d.replica_id AS ReplicaId, dr.database_guid AS DatabaseGuid,
 d.recovery_model_desc AS RecoveryModel, d.state_desc AS DbState, d.is_read_only AS ReadOnlyDb,
 d.is_encrypted AS EncryptedDb, d.is_auto_close_on AS AutoClose, d.user_access_desc AS DbAccess
FROM sys.databases d
JOIN sys.database_recovery_status dr ON dr.database_id=d.database_id
LEFT JOIN sys.database_mirroring m ON m.database_id=d.database_id
WHERE d.name=@db AND d.database_id>4 AND d.source_database_id IS NULL AND m.mirroring_guid IS NULL
'@)
        Assert-NativeCondition ($db.Count -eq 1 -and $db[0].DbName -ceq $Plan.database -and $db[0].DatabaseGuid -and
            $db[0].DbState -eq 'ONLINE' -and $db[0].RecoveryModel -eq 'FULL' -and $db[0].DbAccess -eq 'MULTI_USER' -and
            -not $db[0].EncryptedDb -and -not $db[0].ReadOnlyDb -and -not $db[0].AutoClose) 'Choose an online, writable user database in full recovery without encryption, auto-close or mirroring.'
        $dest = @(Read-NativeSqlRows $target $Plan 'SELECT group_database_id AS Membership, replica_id AS ReplicaId FROM sys.databases WHERE name=@db')
        $files = @(Read-NativeSqlRows $source $Plan 'SELECT physical_name AS FilePath, type AS FileType FROM sys.master_files WHERE database_id=DB_ID(@db) ORDER BY file_id')
        $paths = @()
        $drives = @()
        foreach ($file in $files) {
            Assert-NativeCondition ($file.FileType -in 0,1 -and $file.FilePath -match '^[a-z]:\\' -and $file.FilePath.Length -le 260) 'Use ordinary data and log files on dedicated local drives.'
            $paths += [string]$file.FilePath
            $drives += $file.FilePath.Substring(0,1).ToUpperInvariant()
        }
        Assert-NativeCondition ($paths.Count -ge 2 -and $paths.Count -le 64) 'Check the database data and log files on both servers.'
        $drives = @($drives | Sort-Object -Unique)
        $e = @{ sourceID=[string]$a.ReplicaId; targetID=[string]$b.ReplicaId
            objectID=(Get-NativeDigest (@([string]$a.GroupId,[string]$db[0].DatabaseGuid) + $paths))
            sourceDrives=$drives; targetDrives=$drives }
        Confirm-NativeIdentity $Plan $e

        if ($Operation -eq 'status') {
            if (-not $db[0].Membership -and -not $dest.Count) {
                $e.state = 'clear'
                $e.detail = 'The source database is outside the group and there is no target database.'
                return $e
            }
            Assert-NativeCondition ($db[0].Membership -and $db[0].ReplicaId -eq $a.ReplicaId -and
                ($dest.Count -eq 0 -or (-not $dest[0].Membership -or ($dest[0].Membership -eq $db[0].Membership -and $dest[0].ReplicaId -eq $b.ReplicaId)))) 'The database is associated with another replica or group. Check both instances.'
            $q = @(Read-NativeSqlRows $source $Plan @'
SELECT d.synchronization_state_desc AS SyncState, d.is_suspended AS Suspended,
 d.synchronization_health_desc AS Health, d.log_send_queue_size AS SendKB, d.redo_queue_size AS RedoKB
FROM sys.dm_hadr_database_replica_states d
JOIN sys.availability_databases_cluster a ON a.group_database_id=d.group_database_id
JOIN sys.availability_groups g ON g.group_id=a.group_id
WHERE a.database_name=@db AND g.name=@ag AND d.is_local=0
'@)
            $e.state = 'copying'
            $e.detail = 'SQL Server is initializing or synchronizing the secondary. Check the seeding history if it does not advance.'
            if ($q.Count -eq 1) {
                if ($null -ne $q[0].SendKB) { $e.remaining = [int64]$q[0].SendKB * 1KB }
                if ($null -ne $q[0].RedoKB) { $e.redo = [int64]$q[0].RedoKB * 1KB }
                if ($q[0].Suspended -or $q[0].Health -eq 'NOT_HEALTHY') {
                    $e.state = 'attention'
                    $e.detail = 'Check SQL Server data movement and automatic seeding permissions. No database was dropped.'
                } elseif ($q[0].SyncState -eq 'SYNCHRONIZED' -and $q[0].Health -eq 'HEALTHY' -and
                          $dest.Count -eq 1 -and $dest[0].Membership -eq $db[0].Membership -and $dest[0].ReplicaId -eq $b.ReplicaId) {
                    $e.state = 'healthy'
                    $e.detail = 'SQL Server confirms the secondary is synchronized in the reviewed availability group.'
                }
            }
            if ($e.state -eq 'copying') {
                $seed = @(Read-NativeSqlRows $source $Plan @'
SELECT TOP (1) CONVERT(nvarchar(60),s.current_state) AS StateName, s.failure_state AS FailureState,
 s.completion_time AS CompletionTime
FROM sys.dm_hadr_automatic_seeding s
JOIN sys.availability_databases_cluster a ON a.group_database_id=s.ag_db_id AND a.group_id=s.ag_id
JOIN sys.availability_groups g ON g.group_id=a.group_id
WHERE a.database_name=@db AND g.name=@ag ORDER BY s.start_time DESC
'@)
                if ($seed.Count -gt 0 -and ($seed[0].StateName -eq 'FAILED' -or
                    ($null -ne $seed[0].CompletionTime -and $null -ne $seed[0].FailureState -and $seed[0].StateName -ne 'COMPLETED'))) {
                    $e.state = 'attention'
                    $e.detail = 'Automatic seeding failed. Check the SQL error log, free space and the secondary creation permission. Manage the existing membership in SQL Server.'
                }
                if ($e.state -eq 'copying') {
                    $bytes = @(Read-NativeSqlRows $source $Plan @'
SELECT transferred_size_bytes AS Sent, database_size_bytes AS SeedSize, transfer_rate_bytes_per_second AS SeedRate
FROM sys.dm_hadr_physical_seeding_stats
WHERE local_database_name=@db AND end_time_utc IS NULL
'@)
                    if ($bytes.Count -eq 1) {
                        if ($null -ne $bytes[0].Sent) { $e.copied = [int64]$bytes[0].Sent }
                        if ($null -ne $bytes[0].SeedSize) { $e.seedSize = [int64]$bytes[0].SeedSize }
                        if ($null -ne $bytes[0].SeedRate) { $e.seedRate = [int64]$bytes[0].SeedRate }
                    }
                }
            }
            return $e
        }
        Assert-NativeCondition (-not $db[0].Membership -and $dest.Count -eq 0 -and (-not $a.IsBasic -or $a.Databases -eq 0) -and
            ($a.Databases -eq 0 -or $remote[0].Health -eq 'HEALTHY')) 'Check that the existing group is healthy, has capacity and the target does not already have this database.'
        $script:reason = 'Check the full and log backups, rights to read backup history and permission to change the selected availability group.'
        $backups = @(Read-NativeSqlRows $source $Plan @'
SELECT 1 AS Ready
FROM sys.database_recovery_status dr
WHERE dr.database_id = DB_ID(@db) AND dr.last_log_backup_lsn IS NOT NULL
AND EXISTS (SELECT 1 FROM msdb.dbo.backupset f JOIN msdb.dbo.backupset l ON f.database_guid=l.database_guid
 WHERE f.database_guid=dr.database_guid AND f.type='D' AND f.is_damaged=0 AND f.is_copy_only=0
 AND l.type='L' AND l.is_damaged=0 AND l.backup_finish_date>=f.backup_finish_date)
AND HAS_PERMS_BY_NAME(@ag,'AVAILABILITY GROUP','ALTER')=1
'@)
        Assert-NativeCondition ($backups.Count -eq 1) $script:reason
        $script:reason = 'Check matching folders on the secondary and ensure the data and log files are absent there.'
        foreach ($path in $paths) {
            $free = @(Read-NativeSqlRows $target $Plan @'
SELECT 1 AS Ready FROM sys.dm_os_file_exists(@path)
WHERE file_exists=0 AND file_is_a_directory=0 AND parent_directory_exists=1
 AND NOT EXISTS (SELECT 1 FROM sys.master_files WHERE physical_name=@path)
'@ -Path $path)
            Assert-NativeCondition ($free.Count -eq 1) $script:reason
        }
        if ($Operation -eq 'check') {
            $e.state = 'ready'
            $e.detail = 'The secondary is connected for automatic seeding. Confirm the group already has permission to create databases on the secondary, and confirm free space and a usable backup.'
            return $e
        }
        $script:reason = 'SQL Server did not confirm the add. Check membership and automatic seeding on both instances.'
        $script:changed = $true
        # Only typed inputs. Resolve names once more and quote the two SQL
        # identifiers on the server. Never grant rights or drop a database.
        Read-NativeSqlRows $source $Plan @'
DECLARE @statement nvarchar(600);
SELECT @statement=N'ALTER AVAILABILITY GROUP '+QUOTENAME(g.name)+N' ADD DATABASE '+QUOTENAME(d.name)
FROM sys.availability_groups g JOIN sys.dm_hadr_availability_replica_states r ON r.group_id=g.group_id
CROSS JOIN sys.databases d JOIN sys.database_recovery_status dr ON dr.database_id=d.database_id
WHERE g.name=@ag AND g.group_id=CONVERT(uniqueidentifier,@gid) AND r.is_local=1 AND r.role_desc='PRIMARY'
 AND d.name=@db AND d.group_database_id IS NULL AND d.state=0 AND d.recovery_model=1 AND d.is_read_only=0
 AND dr.database_guid=CONVERT(uniqueidentifier,@dbid);
IF @statement IS NULL THROW 50001, 'Database or group changed', 1;
EXEC sys.sp_executesql @statement;
'@ -Id ([string]$a.GroupId) -DbId ([string]$db[0].DatabaseGuid) | Out-Null
        return @{}
    } finally {
        if ($null -ne $target) { $target.Dispose() }
        if ($null -ne $source) { $source.Dispose() }
    }
}

function Test-NativeExchangeFolders {
    param([string]$Computer,[string]$DatabaseFile,[string]$LogFolder)
    $read = {
        param($Computer,$DatabaseFile,$LogFolder)
        $ErrorActionPreference = 'Stop'
        $local = [System.Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties()
        if (($local.HostName + '.' + $local.DomainName) -ine $Computer) { return $false }
        if (Test-Path -LiteralPath $DatabaseFile) { return $false }
        $folders = @([IO.Path]::GetDirectoryName($DatabaseFile), $LogFolder) | Sort-Object -Unique
        foreach ($folder in $folders) {
            if (-not (Test-Path -LiteralPath $folder -PathType Container)) { return $false }
            if (Get-ChildItem -Force -LiteralPath $folder -ErrorAction Stop | Select-Object -First 1) { return $false }
            $item = Get-Item -LiteralPath $folder -Force -ErrorAction Stop
            while ($item) {
                if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { return $false }
                $item = $item.Parent
            }
        }
        return $true
    }
    if ($Computer.Split('.')[0] -ieq $env:COMPUTERNAME) {
        return & $read $Computer $DatabaseFile $LogFolder
    }
    return Invoke-Command -ComputerName $Computer -Authentication Kerberos -ScriptBlock $read -ArgumentList $Computer,$DatabaseFile,$LogFolder
}

function Invoke-NativeExchange {
    param($Plan,$Operation)
    Assert-NativeCondition ($Operation -in 'check','start','status' -and $Plan.database -match '^[a-z0-9_][a-z0-9_. -]{0,127}$') 'Check the mailbox database name.'
    $script:reason = 'Check the Exchange PowerShell endpoint and the current account permissions on the source.'
    $session = $null
    $module = $null
    try {
        $session = New-PSSession -ConfigurationName Microsoft.Exchange -ConnectionUri ('http://' + $Plan.source + '/PowerShell/') -Authentication Kerberos
        $commands = 'Get-MailboxServer','Get-MailboxDatabase','Get-DatabaseAvailabilityGroup','Get-MailboxDatabaseCopyStatus','Test-ReplicationHealth','Add-MailboxDatabaseCopy'
        $module = Import-PSSession -Session $session -Prefix SimmNative -CommandName $commands -DisableNameChecking
        $s = $Plan.source.Split('.')[0]
        $t = $Plan.target.Split('.')[0]
        $script:reason = 'Check both Mailbox servers, the active copy and the existing database availability group.'
        $a = Get-SimmNativeMailboxServer -Identity $s -ErrorAction Stop
        $b = Get-SimmNativeMailboxServer -Identity $t -ErrorAction Stop
        Assert-NativeCondition ($a.Name -ieq $s -and $b.Name -ieq $t -and $a.Guid -and $b.Guid -and
            $a.DatabaseAvailabilityGroup -and ([string]$a.DatabaseAvailabilityGroup -ieq [string]$b.DatabaseAvailabilityGroup)) $script:reason
        $dag = Get-SimmNativeDatabaseAvailabilityGroup -Identity ([string]$a.DatabaseAvailabilityGroup) -Status -ErrorAction Stop
        $up = @($dag.OperationalServers | ForEach-Object { if ($_.Name) { [string]$_.Name } else { [string]$_ } })
        Assert-NativeCondition ($dag.Guid -and $up -contains $s -and $up -contains $t) 'Both Mailbox servers must be operational members of the same group.'
        $db = Get-SimmNativeMailboxDatabase -Identity $Plan.database -Status -ErrorAction Stop
        Assert-NativeCondition ($db.Name -ceq $Plan.database -and $db.Guid -and -not $db.Recovery) 'Check the selected mailbox database and its identity.'
        $copies = @(Get-SimmNativeMailboxDatabaseCopyStatus -Identity $Plan.database -ErrorAction Stop)
        $mounted = @($copies | Where-Object { $_.Status -eq 'Mounted' })
        $secondary = @($copies | Where-Object { $_.Name -ieq ($Plan.database + '\' + $t) })
        Assert-NativeCondition ($mounted.Count -eq 1 -and $mounted[0].Name -ieq ($Plan.database + '\' + $s)) 'The active database must be mounted on the selected source. Check for a role change.'
        $file = [string]$db.EdbFilePath
        $log = [string]$db.LogFolderPath
        Assert-NativeCondition ($file -match '^[a-z]:\\.+\.edb$' -and $log -match '^[a-z]:\\.+' -and $file -notmatch '\\\.\.\\' -and $log -notmatch '\\\.\.\\') 'Use dedicated local folders for database and log files.'
        $letters = @($file.Substring(0,1).ToUpperInvariant(),$log.Substring(0,1).ToUpperInvariant()) | Sort-Object -Unique
        $e = @{sourceID=[string]$a.Guid;targetID=[string]$b.Guid
            objectID=(Get-NativeDigest @([string]$dag.Guid,[string]$db.Guid,$file,$log))
            sourceDrives=@($letters);targetDrives=@($letters)}
        Confirm-NativeIdentity $Plan $e
        $servers = @($db.Servers | ForEach-Object { if ($_.Name) { [string]$_.Name } else { [string]$_ } })
        Assert-NativeCondition ($servers -contains $s -and $secondary.Count -le 1) 'Confirm the complete list of current mailbox database copies.'
        if ($Operation -eq 'status') {
            if ($secondary.Count -eq 0) {
                if ($servers -contains $t) {
                    $e.state = 'copying'
                    $e.detail = 'The new passive copy is registered. Waiting for Exchange to report its status.'
                } else {
                    $e.state = 'clear'
                    $e.detail = 'The original copy is mounted and Exchange reports no copy on the selected destination.'
                }
                return $e
            }
            $copy = $secondary[0]
            if ($null -ne $copy.CopyQueueLength) { $e.queue = [int64]$copy.CopyQueueLength }
            if ($null -ne $copy.ReplayQueueLength) { $e.replay = [int64]$copy.ReplayQueueLength }
            if ($copy.Status -eq 'Healthy' -and $servers -contains $t -and $null -ne $e.queue -and $null -ne $e.replay -and
                $e.queue -eq 0 -and $e.replay -eq 0) {
                $e.state = 'healthy'
                $e.detail = 'Exchange reports a healthy passive copy and empty copy and replay queues.'
            } elseif ($copy.Status -in 'Seeding','Initializing','Resynchronizing','Healthy') {
                $e.state = 'copying'
                $e.detail = 'Exchange is initializing or catching up. Check the copy and replay queues.'
            } else {
                $e.state = 'attention'
                $e.detail = 'Review the passive copy in Exchange. No automatic activation, reseed or removal was attempted.'
            }
            return $e
        }

        Assert-NativeCondition ($secondary.Count -eq 0 -and $servers -notcontains $t -and $copies.Count -eq $servers.Count -and
            $copies.Count -lt 16 -and ($copies.Count -gt 1 -or $db.CircularLoggingEnabled -eq $false)) 'Check existing copies and capacity. For the first passive copy, turn off circular logging in Exchange before setup.'
        $script:reason = 'Check both servers in Exchange. Replication health and group quorum must pass before adding a copy.'
        foreach ($member in $s,$t) {
            $checks = @(Test-SimmNativeReplicationHealth -Identity $member -ErrorAction Stop)
            $failed = @($checks | Where-Object { [string]$_.Result -ne 'Passed' })
            Assert-NativeCondition ($checks.Count -gt 0 -and $failed.Count -eq 0) $script:reason
        }
        $script:reason = 'Check the destination folders for the database and logs. Both must be empty, accessible and at the same paths as the source.'
        Assert-NativeCondition (Test-NativeExchangeFolders $Plan.target $file $log) $script:reason
        if ($Operation -eq 'check') {
            $e.state = 'ready'
            $e.detail = 'Exchange will seed a passive copy at the end of the activation preference list. Check free space and group policy before proceeding.'
            return $e
        }
        $script:reason = 'Exchange did not confirm the new copy. Check the database copy status before retrying.'
        $script:changed = $true
        Add-SimmNativeMailboxDatabaseCopy -Identity ([string]$db.Guid) -MailboxServer $t -ActivationPreference ($copies.Count+1) -Confirm:$false -ErrorAction Stop | Out-Null
        return @{}
    } finally {
        if ($module) { Remove-Module $module -Force -ErrorAction SilentlyContinue }
        if ($session) { Remove-PSSession -Session $session -ErrorAction SilentlyContinue }
    }
}

try {
    $request = [Console]::In.ReadLine() | ConvertFrom-Json
    $p = $request.plan
    $op = $request.operation
    Assert-NativeCondition ($op -in 'check','status','start','detach' -and $p.id -cmatch '^[0-9a-f]{32}$' -and
        $p.source -ine $p.target -and $p.source -match '^[a-z0-9.-]+\.[a-z0-9-]+$' -and $p.target -match '^[a-z0-9.-]+\.[a-z0-9-]+$' -and
        ($op -eq 'check' -or ($p.sourceID -and $p.targetID))) 'Review the two paired servers.'
    switch ($p.method) {
        'storage-replica' {
            foreach ($letter in $p.drive,$p.destination,$p.sourceLog,$p.targetLog) {
                Assert-NativeCondition ($letter -cmatch '^[A-Z]$') 'Check all four drive letters.'
            }
            Assert-NativeCondition ($p.drive -ne $p.sourceLog -and $p.destination -ne $p.targetLog) 'Use separate log drives.'
            $evidence = Invoke-NativeStorage $p $op
        }
        'sql' { $evidence = Invoke-NativeSQL $p $op }
        'exchange' { $evidence = Invoke-NativeExchange $p $op }
        default { throw 'Unknown provider' }
    }
    $result = @{ok=$true;evidence=$evidence}
} catch {
    # No database connection strings, stack traces, host responses or local
    # paths in the UI. Only deliberate, actionable messages are returned.
    $result = @{ok=$false;beforeChange=(-not $script:changed);reason=$script:reason}
}
[Console]::Out.WriteLine(($result | ConvertTo-Json -Compress -Depth 8))
