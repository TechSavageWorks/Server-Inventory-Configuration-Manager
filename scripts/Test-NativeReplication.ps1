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
    if ($Query -match 'dm_hadr_automatic_seeding') {
        if ($script:seeding -eq 'code') {return [pscustomobject]@{StateName='0';FailureState=0;CompletionTime=[DateTime]::UtcNow}}
        return [pscustomobject]@{StateName=$script:seeding}
    }
    if ($Query -match 'dm_hadr_physical_seeding_stats') {
        Assert-NativeTest ($Query.Contains('end_time_utc IS NULL') -and $Query.Contains('transfer_rate_bytes_per_second')) 'current SQL seed only'
        if ($script:seeding -eq 'missing') {return}
        return @{Sent=1GB;SeedSize=4GB;SeedRate=20MB}
    }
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
Assert-NativeTest ($sync.state -eq 'copying' -and $sync.remaining -eq 51KB -and $sync.redo -eq 2KB -and $sync.copied -eq 1GB -and
    $sync.seedSize -eq 4GB -and $sync.seedRate -eq 20MB) 'SQL seeding speed, send and redo queues'
$script:seeding='missing'
$sync=Invoke-NativeSQL $sql 'status'
Assert-NativeTest ($sync.state -eq 'copying' -and $null -eq $sync.seedRate -and $null -eq $sync.copied) 'unknown is not zero'
$script:seeding='code'
Assert-NativeTest ((Invoke-NativeSQL $sql 'status').state -eq 'attention') 'SQL failure code including internal error zero'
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

# Exercise the original remoting script block with synthetic disks. Scoped
# functions intercept all storage operations. A remote call fails this test.
& {
    $names = 'Get-NativeStorageSide','Get-NativeStorageReport'
    $defs = @($ast.FindAll({param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -in $names},$false))
    Assert-NativeTest ($defs.Count -eq $names.Count) 'inventory functions present'
    foreach ($fn in $defs) { . ([scriptblock]::Create($fn.Extent.Text)) }
    function Invoke-Command { throw 'Unexpected remote inventory' }
    function Get-Partition {
        param($DriveLetter)
        if ($DriveLetter) { return $partsByLetter[$DriveLetter] }
        return $partsByLetter.Values
    }
    function Get-Disk { param($Number) return $diskTable[$Number] }
    function Get-Volume { param($DriveLetter) return $volumeTable[$DriveLetter] }
    function Test-Path { param($LiteralPath,$PathType) return $LiteralPath -in 'X:\','L:\' }
    function Get-SmbShare { return $shares }
    function Get-ChildItem {
        param($LiteralPath, [switch]$Force, [switch]$File, $Filter, $ErrorAction)
        if ($File) {
            if ($Filter -ne '*.html') { throw 'Unexpected report type' }
            return [IO.FileInfo]::new($reportPath)
        }
        return $entries[$LiteralPath]
    }
    function Test-SRTopology {
        param($SourceComputerName,$DestinationComputerName,$DurationInMinutes,[switch]$IgnorePerfTests,$ResultPath)
        Assert-NativeTest ($SourceComputerName -eq 'oak.lab.test' -and $DestinationComputerName -eq 'birch.lab.test' -and $IgnorePerfTests) 'non-performance topology probe'
    }
    $local = [System.Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties()
    $name = $local.HostName + '.' + $local.DomainName
    $partsByLetter = @{}
    $diskTable = @{}
    $volumeTable = @{}
    $entries = @{}
    $shares = @()
    foreach ($letter in 'X','L') {
        $idx = $diskTable.Count + 1
        $partsByLetter[$letter] = @{DiskNumber=$idx; Guid=([guid]::NewGuid()).ToString('B'); IsBoot=$false; IsSystem=$false;
            AccessPaths=@($letter+':\'); IsReadOnly=$false; IsOffline=$false; IsHidden=$false; Size=128GB
            GptType='ebd0a0a2-b9e5-4433-87c0-68b6b72699c7'}
        $diskTable[$idx] = @{Guid=([guid]::NewGuid()).ToString('B'); PartitionStyle='GPT'; IsBoot=$false; IsSystem=$false;
            IsClustered=$false; IsOffline=$false; IsReadOnly=$false; HealthStatus='Healthy'; LogicalSectorSize=512; PhysicalSectorSize=4096}
        $volumeTable[$letter] = @{FileSystem='NTFS';HealthStatus='Healthy';SizeRemaining=90GB}
        $entries[$letter+':\'] = @(@{Name='System Volume Information';PSIsContainer=$true;Attributes=[IO.FileAttributes]::Directory})
    }
    function Read-TestVolumes { Get-NativeStorageSide $name 'X' 'L' '' $true $true $true }
    function Test-StorageRefusal($Case) {
        $refused = $false
        try { Read-TestVolumes | Out-Null } catch {
            if ($_.Exception.Message -notmatch '^(Check |Use separate disks)') { throw }
            $refused = $true
        }
        Assert-NativeTest $refused $Case
    }
    $first = Read-TestVolumes
    Assert-NativeTest ($first.Data.Size -eq 128GB -and $first.Log.Logical -eq 512 -and $first.Data.Id -ne $first.Log.Id) 'empty dedicated disks'
    $partsByLetter.X.GptType='{ebd0a0a2-b9e5-4433-87c0-68b6b72699c7}'
    $diskTable[1].IsBoot=$true
    Test-StorageRefusal 'boot disk'
    $diskTable[1].IsBoot=$false
    $partsByLetter.X.DiskNumber=2
    Test-StorageRefusal 'same physical disk as log'
    $partsByLetter.X.DiskNumber=1
    $partsByLetter.X.AccessPaths+=@('C:\Mount\')
    Test-StorageRefusal 'another mount'
    $partsByLetter.X.AccessPaths=@('X:\')
    $shares=@(@{Special=$false;Path='X:\Team'})
    Test-StorageRefusal 'share on target'
    $shares=@()
    $entries['X:\']+=@(@{Name='Important';PSIsContainer=$true})
    Test-StorageRefusal 'nonempty target'
    $entries['X:\']=@(@{Name='$RECYCLE.BIN';PSIsContainer=$true;Attributes=[IO.FileAttributes]::ReparsePoint})
    Test-StorageRefusal 'unexpected redirection'
    $entries['X:\']=@()
    $volumeTable.L.SizeRemaining=7GB
    Test-StorageRefusal 'undersized log'
    $volumeTable.L.SizeRemaining=90GB
    $volumeTable.Remove('X')
    $partsByLetter.X.AccessPaths=@()
    $hidden=Get-NativeStorageSide $name 'X' 'L' $first.Data.Id $false $false $false
    Assert-NativeTest ($hidden.Data.Id -eq $first.Data.Id) 'locate a dismounted target by partition identity'
    $plan=@{source='oak.lab.test';target='birch.lab.test'}
    $reportPath=[IO.Path]::GetTempFileName()
    try {
        [IO.File]::WriteAllText($reportPath,'<style>error</style><script>warning</script><b>Both servers passed all Storage Replica requirements</b> &amp; 0 errors, 0 warnings')
        $plain=Get-NativeStorageReport $plan @{}
        Assert-NativeTest ($plain -match 'Both servers' -and $plain -notmatch '[<>]' -and $plain.Contains('& 0 errors')) 'text-only report'
        [IO.File]::WriteAllText($reportPath,'<p>The Storage Replica topology check failed on the target server.</p>')
        Assert-NativeRefusal { Get-NativeStorageReport $plan @{} } 'topology failure'
    } finally { Remove-Item -LiteralPath $reportPath -Force }
}
Write-Output 'PASS: dedicated data and log disks, hidden destination identity, topology text and refusal paths'
