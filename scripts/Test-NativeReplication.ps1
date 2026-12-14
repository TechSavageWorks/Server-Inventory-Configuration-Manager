# Only the provider logic is loaded. No script entry point, real storage
# inventory, SQL connection, remote session, mailbox or cluster is used.
$ErrorActionPreference = 'Stop'
$engine = Join-Path $PSScriptRoot '..\src\app\Invoke-NativeReplication.ps1'
$parse = $null
$ast = [Management.Automation.Language.Parser]::ParseFile((Resolve-Path -LiteralPath $engine).Path,[ref]$null,[ref]$parse)
if ($parse) { throw ($parse -join ' ') }
$wanted = 'Assert-NativeCondition','Test-NativeHostName','Confirm-NativeIdentity','Confirm-NativeGroup',
    'Invoke-NativeStorage','Get-NativeDigest','Get-NativeSqlMember','Invoke-NativeSQL','Invoke-NativeExchange'
$fns = @($ast.FindAll({param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -in $wanted},$false))
if ($fns.Count -ne $wanted.Count) { throw 'Missing provider functions' }
foreach ($fn in $fns) { . ([scriptblock]::Create($fn.Extent.Text)) }
function Assert-NativeTest($Test,$Note) { if (-not $Test) { throw "Failed $Note" } }
function Assert-NativeRefusal([scriptblock]$Code,[string]$Case) {
    $before = $script:writes.Count
    $blocked = $false
    $script:changed = $false
    try { & $Code | Out-Null } catch {
        if ($_.Exception.Message -ne 'Check failed') { throw }
        $blocked = $true
    }
    Assert-NativeTest ($blocked -and $before -eq $script:writes.Count -and -not $script:changed) $Case
}
function Import-Module { param($Name) if ($Name -ne 'StorageReplica') { throw 'Unexpected module' } }
function Get-NativeStorageSide {
    param($Computer,$Drive,$Log,$Id,$Mounted,$EmptyTarget,$EmptyLog)
    if ($Computer -eq 'oak.lab.test') { return $script:sourceVolumes }
    if ($Computer -ne 'birch.lab.test') { throw 'Unexpected host' }
    return $script:targetVolumes
}
function Get-NativeStorageReport { return 'Storage Replica synthetic prerequisites passed on both sides.' }
function Get-SRGroup {
    param($ComputerName)
    if ($ComputerName -eq 'oak.lab.test') { return $script:sourceGroups }
    if ($ComputerName -ne 'birch.lab.test') { throw 'Unexpected host' }
    return $script:targetGroups
}
function Get-SRPartnership { return $script:partnerships }
function New-SRPartnership {
    param($SourceComputerName,$DestinationComputerName,$SourceRGName,$DestinationRGName,$SourceVolumeName,$DestinationVolumeName,
          $SourceLogVolumeName,$DestinationLogVolumeName,$SourceRGDescription,$DestinationRGDescription,$ReplicationMode,$LogSizeInBytes,[switch]$Force)
    Assert-NativeTest ($SourceComputerName -eq 'oak.lab.test' -and $DestinationComputerName -eq 'birch.lab.test' -and
        $SourceVolumeName -eq 'D:' -and $DestinationVolumeName -eq 'X:' -and $SourceLogVolumeName -eq 'L:' -and $DestinationLogVolumeName -eq 'K:' -and
        $SourceRGName -eq "SIMM-S-$script:id" -and $DestinationRGName -eq "SIMM-T-$script:id" -and $LogSizeInBytes -eq 8GB -and
        $SourceRGDescription -eq "SIMM $script:id" -and $DestinationRGDescription -eq $SourceRGDescription -and $ReplicationMode -eq 'Synchronous') 'reviewed partnership'
    $script:writes += 'start'
}
function Remove-SRPartnership {
    param($SourceComputerName,$DestinationComputerName,$SourceRGName,$DestinationRGName,[switch]$Force)
    Assert-NativeTest ($SourceRGName -ceq "SIMM-S-$script:id" -and $DestinationRGName -ceq "SIMM-T-$script:id") 'removed only reviewed partnership'
    $script:writes += 'unlink'
    $script:partnerships = @()
    $script:sourceGroups[0].IsInPartnership = $false
    $script:targetGroups[0].IsInPartnership = $false
}
function Remove-SRGroup {
    param($ComputerName,$Name,[switch]$Force)
    if ($script:breakCleanup) { throw 'simulated cleanup failure' }
    if ($ComputerName -eq 'oak.lab.test' -and $Name -ceq "SIMM-S-$script:id") {
        $script:writes += 'source'
        $script:sourceGroups = @()
    } elseif ($ComputerName -eq 'birch.lab.test' -and $Name -ceq "SIMM-T-$script:id") {
        $script:writes += 'target'
        $script:targetGroups = @()
    } else { throw 'unexpected group' }
}
function New-StorageFixture($Partition,$Label) {
    return @{Data=@{Id=$Label; Partition=$Partition; Size=128GB; Physical=4096; Logical=512}; Log=@{Id=($Label+'log'); Physical=4096; Logical=512}}
}
function Set-GroupFixture {
    $script:sourceGroups = @(@{Name="SIMM-S-$script:id";ComputerName='OAK';Id=1;Description="SIMM $script:id";ReplicationMode='Synchronous';
        IsCluster=$false;IsPrimary=$true;IsInPartnership=$true;IsSuspended=$false;LogVolume='L:\';ReplicationStatus='ContinuouslyReplicating';
        Replicas=@(@{PartitionId=$script:sourceVolumes.Data.Partition;ReplicationStatus='ContinuouslyReplicating'})})
    $script:targetGroups = @(@{Name="SIMM-T-$script:id";ComputerName='BIRCH';Id=2;Description="SIMM $script:id";ReplicationMode='Synchronous';
        IsCluster=$false;IsPrimary=$false;IsInPartnership=$true;IsSuspended=$false;LogVolume='K:\';ReplicationStatus='ContinuouslyReplicating';
        Replicas=@(@{PartitionId=$script:targetVolumes.Data.Partition;ReplicationStatus='ContinuouslyReplicating';NumOfBytesRemaining=0;NumOfBytesRecovered=128GB})})
    $script:partnerships = @(@{SourceComputerName='OAK';DestinationComputerName='BIRCH';SourceRGName="SIMM-S-$script:id";DestinationRGName="SIMM-T-$script:id"})
}
$script:writes = @()
$script:id = 'b' * 32
$script:sourceVolumes = New-StorageFixture ([guid]::NewGuid().ToString()) 'a'
$script:targetVolumes = New-StorageFixture ([guid]::NewGuid().ToString()) 'b'
$script:sourceGroups = @()
$script:targetGroups = @()
$script:partnerships = @()
$plan = @{source='oak.lab.test';target='birch.lab.test';id=$script:id;drive='D';destination='X';sourceLog='L';targetLog='K';size=128GB;sector=512}
$ready = Invoke-NativeStorage $plan 'check'
Assert-NativeTest ($ready.state -eq 'ready' -and $ready.topology -and $script:writes.Count -eq 0) 'read-only topology'
foreach ($key in 'sourceID','targetID','sourceLogID','targetLogID') { $plan[$key]=$ready[$key] }
$script:targetVolumes.Data.Physical=512
Assert-NativeRefusal { Invoke-NativeStorage $plan 'start' } 'physical sector mismatch'
$script:targetVolumes.Data.Physical=4096
Invoke-NativeStorage $plan 'start' | Out-Null
Set-GroupFixture
Assert-NativeRefusal { Invoke-NativeStorage $plan 'start' } 'double creation'
$script:targetGroups[0].Replicas[0].ReplicationStatus='InitialBlockCopy'
$script:targetGroups[0].Replicas[0].NumOfBytesRemaining=33GB
$sync = Invoke-NativeStorage $plan 'status'
Assert-NativeTest ($sync.state -eq 'copying' -and $sync.remaining -eq 33GB) 'initial sync counter'
Assert-NativeRefusal { Invoke-NativeStorage $plan 'detach' } 'premature removal'
Set-GroupFixture
$script:targetGroups[0].IsPrimary=$true
Assert-NativeRefusal { Invoke-NativeStorage $plan 'detach' } 'role reversal'
Set-GroupFixture
$script:sourceGroups[0].Description='unrelated'
Assert-NativeRefusal { Invoke-NativeStorage $plan 'detach' } 'foreign group'
Set-GroupFixture
$script:targetGroups[0].Replicas[0].PartitionId=[guid]::NewGuid().ToString()
Assert-NativeRefusal { Invoke-NativeStorage $plan 'detach' } 'changed partition'
Set-GroupFixture
Assert-NativeTest ((Invoke-NativeStorage $plan 'status').state -eq 'healthy') 'caught up'
$script:breakCleanup=$true
try { Invoke-NativeStorage $plan 'detach' | Out-Null; throw 'expected cleanup failure' } catch {
    if ($_.Exception.Message -ne 'simulated cleanup failure') { throw }
}
Assert-NativeTest ((Invoke-NativeStorage $plan 'status').state -eq 'partial') 'lost cleanup'
$script:breakCleanup=$false
Invoke-NativeStorage $plan 'detach' | Out-Null
Assert-NativeTest ((Invoke-NativeStorage $plan 'status').state -eq 'clear' -and ($script:writes -join ',') -eq 'start,unlink,target,source') 'removed exact groups once'
Write-Host 'PASS: Windows partnership, reversal, partial cleanup, mounted-volume return'

# Simulated SQL rows drive the real checks and parameter binding decision.
# Never open a SQL connection or execute a T-SQL command in this fixture.
function Open-NativeSqlConnection {
    param($Computer,$Instance)
    $f = [IO.MemoryStream]::new()
    $f | Add-Member -MemberType NoteProperty -Name Machine -Value $Computer.Split('.')[0]
    return $f
}
function Read-NativeSqlRows {
    param($Connection, $Plan, [string]$Query, [string]$Path, [string]$Id, [string]$DbId)
    $primary = $Connection.Machine -eq 'oak'
    if ($Query -match 'ComputerNamePhysicalNetBIOS') {
        return [pscustomobject]@{ Machine=$Connection.Machine; InstanceName='MSSQLSERVER'; Major=16; DefaultData='S:\Data'; DefaultLog='T:\Log'
            GroupId=$script:gid; ReplicaId=$Connection.Machine; ReplicaName=$Connection.Machine; MemberCount=2
            ReplicaRole=$(if ($primary -or $script:sqlCase -eq 'role') {'PRIMARY'} else {'SECONDARY'})
            ModeName='SYNCHRONOUS_COMMIT'; Seeding=$(if ($script:sqlCase -eq 'manual') {'MANUAL'} else {'AUTOMATIC'})
            Databases=2; IsBasic=$false }
    }
    if ($Query -match 'rs\.is_local=0') { return [pscustomobject]@{ReplicaId='birch';Health='HEALTHY'} }
    if ($Query -match 'AS DbName') {
        return [pscustomobject]@{DbName='Sales';DatabaseGuid=$script:dbid;DbState='ONLINE';RecoveryModel='FULL';DbAccess='MULTI_USER'
            Membership=$(if ($script:joined) {'member'});ReplicaId=$(if ($script:joined){'oak'})}
    }
    if ($Query -match 'SELECT group_database_id') {
        if ($script:joined -or $script:sqlCase -eq 'exists') {return [pscustomobject]@{Membership='member';ReplicaId='birch'}}
        return
    }
    if ($Query -match 'physical_name AS FilePath') {
        return @([pscustomobject]@{FileType=0;FilePath='S:\Data\Sales.mdf'},[pscustomobject]@{FileType=1;FilePath='T:\Log\Sales.ldf'})
    }
    if ($Query -match 'backupset') {if ($script:sqlCase -ne 'backup') {return @{Ready=1}};return}
    if ($Query -match 'dm_os_file_exists') {if ($script:sqlCase -ne 'file') {return @{Ready=1}};return}
    if ($Query -match 'sp_executesql') {
        Assert-NativeTest ($primary -and $Id -eq $script:gid -and $DbId -eq $script:dbid -and $Query.Contains('QUOTENAME(g.name)') -and
            $Query.Contains('QUOTENAME(d.name)') -and $Query.Contains(' ADD DATABASE ') -and $Query -notmatch 'GRANT |DROP ') 'SQL add bound to exact group and database'
        $script:writes += 'sql'
        $script:joined=$true
        return
    }
    if ($Query -match 'dm_hadr_database_replica_states') {
        return [pscustomobject]@{SyncState=$script:sqlSync;Health='HEALTHY';SendKB=51;RedoKB=2}
    }
    if ($Query -match 'dm_hadr_automatic_seeding') {return [pscustomobject]@{StateName=$script:seeding}}
    if ($Query -match 'dm_hadr_physical_seeding_stats') {return @{Sent=1GB}}
    throw 'unexpected query'
}
$script:sqlCase=''
$script:joined=$false
$script:gid=[guid]::NewGuid().ToString()
$script:dbid=[guid]::NewGuid().ToString()
$script:sqlSync='SYNCHRONIZING'
$script:seeding='IN_PROGRESS'
$sql = @{source='oak.lab.test';target='birch.lab.test';database='Sales';instance='MSSQLSERVER';targetInstance='MSSQLSERVER';group='Main'}
$ready=Invoke-NativeSQL $sql 'check'
Assert-NativeTest ($ready.state -eq 'ready' -and ($ready.sourceDrives -join ',') -eq 'S,T') 'SQL prerequisites'
foreach ($key in 'sourceID','targetID','objectID') { $sql[$key]=$ready[$key] }
foreach ($case in 'role','manual','exists','backup','file') {
    $script:sqlCase=$case
    Assert-NativeRefusal { Invoke-NativeSQL $sql 'start' } $case
}
$script:sqlCase=''
$prev=$script:dbid
$script:dbid=[guid]::NewGuid().ToString()
Assert-NativeRefusal { Invoke-NativeSQL $sql 'start' } 'database replaced'
$script:dbid=$prev
Invoke-NativeSQL $sql 'start' | Out-Null
Assert-NativeRefusal { Invoke-NativeSQL $sql 'start' } 'already joined'
$sync=Invoke-NativeSQL $sql 'status'
Assert-NativeTest ($sync.state -eq 'copying' -and $sync.remaining -eq 51KB -and $sync.redo -eq 2KB -and $sync.copied -eq 1GB) 'SQL send and redo queues'
$script:seeding='FAILED'
Assert-NativeTest ((Invoke-NativeSQL $sql 'status').state -eq 'attention') 'failed seeding'
$script:sqlSync='SYNCHRONIZED'
Assert-NativeTest ((Invoke-NativeSQL $sql 'status').state -eq 'healthy') 'synchronized replica'
Assert-NativeRefusal { Invoke-NativeSQL $sql 'detach' } 'SQL removal forbidden'
Write-Host 'PASS: SQL identity, role, paths, backups, automatic seeding, queues and synchronization'

# Mock the exact imported Exchange proxy commands and folder boundary.
function New-PSSession { param($ConfigurationName,$ConnectionUri,$Authentication)
    Assert-NativeTest ($ConfigurationName -eq 'Microsoft.Exchange' -and $Authentication -eq 'Kerberos' -and
        $ConnectionUri -eq 'http://oak.lab.test/PowerShell/') 'paired Exchange source'
    return 'fixture'
}
function Import-PSSession { return 'fixture' }
function Remove-PSSession { $script:sessionsClosed++ }
function Remove-Module { }
function Test-NativeExchangeFolders { return $script:exCase -ne 'folders' }
function Get-SimmNativeMailboxServer {
    param($Identity)
    $dagName='Enterprise'
    if ($Identity -eq 'birch' -and $script:exCase -eq 'group') { $dagName='Other' }
    return @{Name=$Identity;Guid=$Identity;DatabaseAvailabilityGroup=$dagName}
}
function Get-SimmNativeDatabaseAvailabilityGroup { return @{Guid='dag';OperationalServers=@('oak','birch')} }
function Get-SimmNativeMailboxDatabase {
    $servers=@('oak')
    if ($script:passive) { $servers+='birch' }
    return @{Name='Users';Guid='mail-id';Servers=$servers;CircularLoggingEnabled=($script:exCase -eq 'circular')
        EdbFilePath='E:\Users\Users.edb';LogFolderPath='F:\UsersLogs'}
}
function Get-SimmNativeMailboxDatabaseCopyStatus {
    $active='Users\oak'
    if ($script:exCase -eq 'switched') { $active='Users\birch' }
    [pscustomobject]@{Name=$active;Status='Mounted'}
    if ($script:passive) { [pscustomobject]@{Name='Users\birch';Status=$script:copyState;CopyQueueLength=$script:copyQueue;ReplayQueueLength=0} }
}
function Test-SimmNativeReplicationHealth {
    if ($script:exCase -eq 'quorum') { return @{Result='Failed'} }
    return @{Result='Passed'}
}
function Add-SimmNativeMailboxDatabaseCopy {
    param($Identity,$MailboxServer,$ActivationPreference,[switch]$Confirm)
    Assert-NativeTest ($Identity -eq 'mail-id' -and $MailboxServer -eq 'birch' -and $ActivationPreference -eq 2) 'Exchange passive copy'
    $script:writes += 'exchange'
    $script:passive=$true
}
$script:sessionsClosed=0
$script:passive=$false
$script:exCase=''
$script:copyQueue=1
$script:copyState='Seeding'
$ex=@{source='oak.lab.test';target='birch.lab.test';database='Users'}
$ready=Invoke-NativeExchange $ex 'check'
Assert-NativeTest ($ready.state -eq 'ready' -and ($ready.sourceDrives -join ',') -eq 'E,F') 'Exchange prerequisites'
foreach ($key in 'sourceID','targetID','objectID') { $ex[$key]=$ready[$key] }
foreach ($case in 'group','circular','switched','quorum','folders') {
    $script:exCase=$case
    Assert-NativeRefusal { Invoke-NativeExchange $ex 'start' } $case
}
$script:exCase=''
Invoke-NativeExchange $ex 'start' | Out-Null
Assert-NativeRefusal { Invoke-NativeExchange $ex 'start' } 'passive copy already present'
$sync=Invoke-NativeExchange $ex 'status'
Assert-NativeTest ($sync.state -eq 'copying' -and $sync.queue -eq 1 -and $sync.replay -eq 0) 'Exchange progress'
$script:copyState='FailedAndSuspended'
Assert-NativeTest ((Invoke-NativeExchange $ex 'status').state -eq 'attention') 'unhealthy passive'
$script:copyState='Healthy'
$script:copyQueue=$null
Assert-NativeTest ((Invoke-NativeExchange $ex 'status').state -ne 'healthy') 'missing queue is unknown'
$script:copyQueue=0
Assert-NativeTest ((Invoke-NativeExchange $ex 'status').state -eq 'healthy') 'healthy passive'
Assert-NativeRefusal { Invoke-NativeExchange $ex 'detach' } 'Exchange removal forbidden'
Assert-NativeTest ($script:sessionsClosed -eq 12 -and ($script:writes -join ',') -eq 'start,unlink,target,source,sql,exchange') 'sessions closed and only deliberate writes made'
Write-Host 'PASS: Exchange group, quorum, active owner, passive seeding and queue verification'
