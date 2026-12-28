# Run the embedded engine's logic against in-memory partitions. No direct
# calls to Windows Storage, ReAgentC, DiskPart or a production target.
$ErrorActionPreference = 'Stop'
$path = Join-Path $PSScriptRoot '..\src\app\Expand-WindowsDrive.ps1'
$parse = $null
$ast = [Management.Automation.Language.Parser]::ParseFile((Resolve-Path -LiteralPath $path).Path, [ref]$null, [ref]$parse)
if ($parse) { throw ($parse -join ' ') }
$functions = $ast.FindAll({param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst]},$false)
foreach ($fn in $functions) {
    if ($fn.Name -in @('Invoke-GrowthNative','Get-GrowthRegistration','Get-GrowthKind','Get-GrowthPartKey','Get-GrowthDiskKey','Get-GrowthLetter','Get-GrowthVolumeKey','Read-GrowthFacts','Confirm-GrowthPartition','Move-GrowthRecovery','Invoke-GrowthPlan')) {
        . ([scriptblock]::Create($fn.Extent.Text))
    }
}
$script:reType = 'de94bba4-06d1-4d40-a16a-bfd50179d6ac'
$script:basicType = 'ebd0a0a2-b9e5-4433-87c0-68b6b72699c7'
$script:utf = New-Object Text.UTF8Encoding($false)
function Assert-Growth([bool]$Condition,[string]$Reason) { if (-not $Condition) { throw $Reason } }
function Write-GrowthStep([string]$Text) { $script:steps += $Text }
function Confirm-GrowthUnencrypted { if ($script:fail -eq 'encrypted') { throw 'Encrypted' } }
function Get-Disk { param($Number) return $script:fake }
function Update-Disk { param($Number) }
function Update-HostStorageCache { $script:scans++ }
function Get-Partition {
    param($DriveLetter,$DiskNumber,$PartitionNumber)
    if ($DriveLetter) { return $script:primary }
    if ($PartitionNumber) { return $script:parts | Where-Object PartitionNumber -eq $PartitionNumber }
    return $script:parts
}
function Get-Volume {
    param([Parameter(ValueFromPipeline=$true)]$InputObject,$DriveLetter)
    process {
        if ($InputObject) { return [pscustomobject]@{FileSystem='NTFS';HealthStatus='Healthy';Size=1GB;SizeRemaining=440MB} }
        if ($script:old2012) {
            # Windows Server 2012 and 2012 R2: no UniqueId on a volume.
            return [pscustomobject]@{DriveType='Fixed';FileSystem='NTFS';HealthStatus='Healthy';DriveLetter='C';Path=$script:volumePath;Size=$script:primary.Size;SizeRemaining=40GB}
        }
        return [pscustomobject]@{DriveType='Fixed';FileSystem='NTFS';HealthStatus='Healthy';DriveLetter='C';UniqueId='volume-001';Size=$script:primary.Size;SizeRemaining=40GB}
    }
}
function Get-CimInstance {
    param($ClassName,$Filter)
    if ($ClassName -eq 'Win32_Volume') { return [pscustomobject]@{DirtyBitSet=$false;BlockSize=4096;DeviceID=$script:volumeName} }
    if ($ClassName -eq 'Win32_ComputerSystemProduct') { return [pscustomobject]@{UUID='testmachine'} }
}
function Get-PartitionSupportedSize {
    param($DriveLetter)
    $next = $script:parts | Where-Object { $_.Offset -gt $script:primary.Offset } | Sort-Object Offset | Select-Object -First 1
    $end = if ($next) { $next.Offset } else { $script:fake.Size - 1MB }
    return @{ SizeMax=($end - $script:primary.Offset) }
}
function Invoke-GrowthReagent {
    param([string[]]$Options)
    if ($Options[0] -eq '/disable') { $script:registered = 0; return '' }
    if (-not $script:registered) { return 'Windows RE status: Disabled' }
    return ('Windows RE location: \\?\GLOBALROOT\device\harddisk2\partition' + $script:registered + '\Recovery\WindowsRE')
}
function Save-GrowthImage {
    if ($script:fail -eq 'backup') { throw 'Image backup failed' }
    $script:saved = $true
    return 'IMAGEHASH'
}
function Use-GrowthMount($Part,[scriptblock]$Body) { & $Body 'synthetic' }
function Copy-GrowthImage { if ($script:fail -eq 'image') { throw 'Hash mismatch' } }
function Set-GrowthRegistration($Part,[string]$Digest) {
    if ($Part.PartitionNumber -eq 6 -and $script:fail -eq 'register') { throw 'Cannot enable on new disk' }
    $script:registered = $Part.PartitionNumber
    Confirm-GrowthRecovery $Part $Digest
}
function Confirm-GrowthRecovery($Part,[string]$Digest) {
    if ($Part.PartitionNumber -ne $script:registered -or $Digest -ne 'IMAGEHASH') { throw 'Registration or image failed' }
    if ($Part.PartitionNumber -eq 6) { $script:checked = $true }
}
function New-Partition {
    param($DiskNumber,$Offset,$Size,[switch]$AssignDriveLetter)
    Assert-Growth ($script:saved -and $DiskNumber -eq 2 -and $Offset -eq 251GB -and $Size -eq 1GB -and -not $AssignDriveLetter) 'Unexpected placement or no verified backup'
    $new = [pscustomobject]@{ DiskNumber=2;PartitionNumber=6;Offset=$Offset;Size=$Size;Guid='new';GptType=$script:basicType;DriveLetter='' }
    $script:parts += $new
    return $new
}
function Format-Volume {
    param($Partition,$FileSystem,$NewFileSystemLabel,[switch]$Confirm)
    Assert-Growth ($Partition.Guid -eq 'new' -and $Partition.Offset -eq 251GB -and $FileSystem -eq 'NTFS') 'Wrong volume offered for formatting'
}
function Set-GrowthRecoveryType($Part) { $Part.GptType=$script:reType; return $Part }
function Remove-Partition {
    param($InputObject,[switch]$Confirm)
    Assert-Growth ($script:checked -and $script:registered -eq 6 -and $InputObject.Guid -eq 'old') 'Original retired before verified replacement'
    $script:removed = $true
    $script:parts = @($script:parts | Where-Object Guid -ne 'old')
}
function Resize-Partition {
    param($InputObject,$Size,[switch]$Confirm)
    Assert-Growth ($InputObject.Guid -eq 'windows' -and $Size -eq 250GB) 'Wrong resize target'
    if ($script:fail -eq 'resize') { throw 'Could not grow filesystem' }
    if ($script:fail -ne 'no-op') { $InputObject.Size = $Size }
}
function Start-Sleep { param($Seconds) }
function Invoke-GrowthExample([string]$Failure,[bool]$Move) {
    $script:steps = @()
    $script:saved=$false; $script:removed=$false; $script:checked=$false; $script:scans=0; $script:fail=''
    $script:fake = [pscustomobject]@{Number=2;Size=252GB+1MB;Guid='disk-id';UniqueId='disk-id';SerialNumber='ds123';PartitionStyle='GPT';HealthStatus='Healthy'}
    $script:primary = [pscustomobject]@{DiskNumber=2;PartitionNumber=3;Offset=1GB;Size=200GB;Guid='windows';GptType=$script:basicType;DriveLetter='C'}
    $script:parts = @($script:primary)
    $script:registered = 5
    if ($Move) { $script:parts += [pscustomobject]@{DiskNumber=2;PartitionNumber=5;Offset=201GB;Size=1GB;Guid='old';GptType=$script:reType;DriveLetter='';AccessPaths=@('\\?\Volume{test}\')} }
    $facts=Read-GrowthFacts 'C'
    Assert-Growth ($facts.volumeBytes -eq $script:primary.Size -and $facts.freeBytes -eq 40GB) 'The filesystem size or its free space was lost.'
    Assert-Growth (-not $facts.block -and $facts.layout -and $facts.disk -eq 2) ('Invalid fixture: ' + $facts.block)
    Assert-Growth (-not $Move -or ($facts.recovery -eq 5 -and $facts.imageBytes -eq 584MB)) ('Registration read failed: '+$facts.recoveryIssue)
    $plan=@{facts=$facts;diskBytes=$script:fake.Size;bytes=250GB;recoveryBytes=0}
    if ($Move) { $plan.recoveryBytes=1GB }
    $script:fail = $Failure
    if ($Failure -eq 'stale') { $script:primary.Guid='replaced' }
    if ($Failure -eq 'capacity') { $plan.diskBytes = 280GB }
    $errorText=''
    try { $readback=Invoke-GrowthPlan $plan } catch { $errorText=$_.Exception.Message }
    if ($Failure) {
        Assert-Growth ([bool]$errorText -and $script:primary.Size -eq 200GB) ('False success after ' + $Failure)
        if ($Failure -eq 'resize') { Assert-Growth ($script:registered -eq 6 -and $script:removed) 'Recovery unavailable after resize error' }
        elseif ($Failure -ne 'no-op') { Assert-Growth (-not $script:removed -and $script:registered -eq 5) ('Original recovery lost after '+$Failure) }
        if ($Failure -eq 'register') { Assert-Growth ($errorText -like '*Original Windows Recovery verified*') $errorText }
        if ($Failure -eq 'capacity') { Assert-Growth ($script:scans -gt 0 -and -not $script:saved) 'Started before capacity appeared' }
    } else {
        Assert-Growth (-not $errorText -and $readback.bytes -eq 250GB) ('Extension failed: ' + $errorText)
        Assert-Growth ($script:removed -eq $Move -and $script:checked -eq $Move) 'Incorrect recovery path'
    }
    Write-Output ('PASS move=' + $Move + ' failure=' + $Failure)
}
$volumeOne = '\\?\Volume{11111111-1111-1111-1111-111111111111}\'
$volumeTwo = '\\?\Volume{22222222-2222-2222-2222-222222222222}\'
$script:old2012 = $false; $script:volumeName = $volumeOne; $script:volumePath = $volumeOne
$originalSystemDrive = $env:SystemDrive
try {
    $env:SystemDrive = 'C:'
    Invoke-GrowthExample '' $false
    Invoke-GrowthExample 'no-op' $false
    foreach ($scenario in @('','stale','encrypted','backup','image','register','resize','capacity')) { Invoke-GrowthExample $scenario $true }
    # Windows Server 2012 and 2012 R2 (rule 475).
    $script:old2012 = $true
    Invoke-GrowthExample '' $false
    foreach ($scenario in @('','stale','resize')) { Invoke-GrowthExample $scenario $true }
    $reviewed = (Read-GrowthFacts 'C').layout
    $script:volumeName = $volumeTwo; $script:volumePath = $volumeTwo
    $other = Read-GrowthFacts 'C'
    Assert-Growth (-not $other.block -and $other.layout -ne $reviewed) 'Another volume on the letter kept the reviewed layout.'
    foreach ($case in @(@($volumeOne,$volumeTwo),@('',$volumeOne),@($volumeOne,''))) {
        $script:volumeName = $case[0]; $script:volumePath = $case[1]
        $bad = Read-GrowthFacts 'C'
        Assert-Growth ([bool]$bad.block -and -not $bad.layout) 'A volume without one agreed identifier was accepted.'
    }
    Write-Output 'PASS Windows Server 2012 volume identity'
} finally { $env:SystemDrive=$originalSystemDrive }
# A Windows tool that writes its success line to the error stream did not fail
# (reagentc on Windows Server 2012 R2); its exit code still counts.
$shell = if ([Environment]::OSVersion.Platform -eq 'Win32NT') { @((Join-Path $env:SystemRoot 'System32\cmd.exe'),'/c') } else { @('/bin/sh','-c') }
$run = Invoke-GrowthNative $shell[0] @($shell[1],'echo done>&2')
Assert-Growth ($run.Code -eq 0 -and ($run.Lines -join '') -match 'done') 'A success line on the error stream counted as a failure.'
$run = Invoke-GrowthNative $shell[0] @($shell[1],'exit 3')
Assert-Growth ($run.Code -eq 3) 'A failed tool counted as a success.'
$run = Invoke-GrowthNative (Join-Path ([IO.Path]::GetTempPath()) 'simm-no-such-tool.exe') @('/info')
Assert-Growth ($run.Code -ne 0) 'A missing tool counted as a success.'
Assert-Growth ($ErrorActionPreference -eq 'Stop') 'Errors no longer stop the engine.'
# The missing tool above leaves its exit code behind, and the step that runs
# this script would report it as the script's own.
$global:LASTEXITCODE = 0
Write-Output 'PASS native tool output'
