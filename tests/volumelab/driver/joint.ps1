# Windows PowerShell 5.1 via PowerShell Direct. This is the local
# supervisor of the two scratch ledgers, never a remote disk interface.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[0-9a-f]{32}$')][string]$Epoch,
    [Parameter(Mandatory)][ValidateSet('seed','update','final','inspect')][string]$Step,
    [Parameter(Mandatory)][ValidatePattern('^simm-volume-\d{3}\.test\.exe$')][string]$Writer,
    [Parameter(Mandatory)][ValidatePattern('^[0-9A-F]{64}$')][string]$WriterHash,
    [Parameter(Mandatory)][ValidatePattern('^driver-\d{3}$')][string]$Folder,
    [Parameter(Mandatory)][ValidatePattern('^[0-9A-F]{64}$')][string]$BuildHash,
    [Parameter(Mandatory)][ValidateSet('14393','17763','20348','26100')][string]$ExpectedBuild,
    [Parameter(Mandatory)][string]$Boot,
    [Parameter(Mandatory)][ValidatePattern('^[0-9A-F]{8}$')][string]$Verifier,
    [ValidateSet('ledger','reports')][string]$Workload = 'ledger'
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$base = 'C:\SIMM909Driver'
$evidence = "$base\simm909-$Epoch-joint"
$exe = "C:\SIMM909\$Writer"
$letters = 'X','Y'
$mounts = 'R','S'
$paths = @()
if ($env:COMPUTERNAME -cne 'SIMM909-SRC' -or -not [Environment]::Is64BitProcess -or
    $Epoch -cnotmatch '^[0-9a-f]{32}$' -or $Verifier -eq '00000000') { throw 'Wrong supervisor context' }
$kvp = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Virtual Machine\Guest\Parameters'
$os = Get-CimInstance Win32_OperatingSystem
if ($kvp.VirtualMachineName -ne $env:COMPUTERNAME -or $kvp.PhysicalHostName -ne 'DESKTOP' -or
    $os.BuildNumber -ne $ExpectedBuild -or $os.ProductType -ne 3 -or
    $os.LastBootUpTime.ToUniversalTime().ToString('o') -cne $Boot -or (Confirm-SecureBootUEFI)) {
    throw 'Wrong source VM or boot'
}
foreach ($item in $base,"$base\$Folder","$base\$Folder\installed.json",'C:\SIMM909',$exe) {
    if ((Get-Item -LiteralPath $item).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Unexpected link' }
}
$record = Get-Content -LiteralPath "$base\$Folder\installed.json" -Raw | ConvertFrom-Json
$verifying = & verifier.exe /query | Out-String
if ($record.Build -ne $BuildHash -or $record.BuildNumber -ne $ExpectedBuild -or $record.Targets.Count -ne 2 -or
    (Get-FileHash -LiteralPath "$env:SystemRoot\System32\drivers\SimmVolLab.sys").Hash -ne $record.Signed -or
    (Get-CimInstance Win32_SystemDriver -Filter "Name='SimmVolLab'").State -ne 'Running' -or
    $verifying -notmatch "Verifier Flags:\s+0x$Verifier" -or $verifying -notmatch 'MODULE:\s+SimmVolLab\.sys' -or
    [regex]::Matches($verifying,'MODULE:').Count -ne 1 -or (Get-FileHash -LiteralPath $exe).Hash -ne $WriterHash -or
    (Get-Process -Name '*.test','writer*' -ErrorAction SilentlyContinue)) { throw 'Lab binaries or owner changed' }

function Confirm-JointStorage {
    $sys = Get-Volume -DriveLetter C
    $osPartition = Get-Partition -DriveLetter C
    if (-not $osPartition.IsBoot -or $osPartition.DiskNumber -ne 0 -or $sys.FileSystem -ne 'NTFS' -or
        $sys.SizeRemaining -lt 6GB -or $sys.HealthStatus -ne 'Healthy') { throw 'Wrong diff volume' }
    foreach ($i in 0,1) {
        $target = $record.Targets[$i]
        $p = Get-Partition -DriveLetter $letters[$i]
        $d = Get-Disk -Number $p.DiskNumber
        $v = Get-Volume -DriveLetter $letters[$i]
        if ($target.Letter -cne $letters[$i] -or $target.Lun -ne (4+$i) -or $d.Number -ne (1+$i) -or
            $d.UniqueId -ne $target.Disk -or $d.Size -ne 256MB -or $d.IsBoot -or $d.IsSystem -or
            $d.Location -notlike ('*LUN '+$target.Lun) -or $d.HealthStatus -ne 'Healthy' -or
            [guid]$p.Guid -ne [guid]$target.Partition -or $p.IsBoot -or $p.IsSystem -or $p.IsHidden -or
            $p.IsShadowCopy -or $p.Offset -ne 24MB -or $p.Size -ne 224MB -or $v.FileSystem -ne 'NTFS' -or
            $v.FileSystemLabel -ne @('SIMM909DRV','SIMM909PAIR')[$i] -or $v.HealthStatus -ne 'Healthy' -or
            $v.Path -ne ('\\?\Volume'+$p.Guid+'\') -or $v.Path -eq $sys.Path -or
            (Get-PnpDeviceProperty -InstanceId $target.Instance -KeyName DEVPKEY_Device_UpperFilters).Data -notcontains 'SimmVolLab') {
            throw 'Wrong scratch volume or binding'
        }
        $v.Path
    }
    $sys.Path
}

function Confirm-ClearShadows {
    if ((Get-CimInstance Win32_ShadowCopy) -or (Test-Path -LiteralPath R:\) -or (Test-Path -LiteralPath S:\) -or
        (Get-PSDrive -Name R,S -ErrorAction SilentlyContinue)) { throw 'Unexpected shadow or mount' }
}

function Confirm-DiffAreas([int]$Count) {
    $areas = @(Get-CimInstance Win32_ShadowStorage)
    if ($areas.Count -ne $Count) { throw 'Diff area count changed' }
    for ($i = 0; $i -lt $Count; $i++) {
        $match = @($areas | Where-Object { $_.Volume.DeviceID -eq $paths[$i] -and
            $_.DiffVolume.DeviceID -eq $paths[2] -and $_.MaxSpace -eq 1GB })
        if ($match.Count -ne 1) { throw 'Unexpected diff area' }
    }
}

function Get-HealthyWriters {
    $report = @(& vssadmin.exe list writers)
    $writers = @($report -match 'Writer name:')
    if ($LASTEXITCODE -or -not $writers.Count -or @($report -match 'State:\s+\[1\] Stable').Count -ne $writers.Count -or
        @($report -match 'Last error:\s+No error').Count -ne $writers.Count) { throw 'Unhealthy snapshot writer' }
    $writers | Sort-Object
}

function Get-LedgerDigest([string]$Path) {
    foreach ($file in (Split-Path -Parent $Path),$Path) {
        if ((Get-Item -LiteralPath $file).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Ledger link' }
    }
    if ((Get-Item -LiteralPath $Path).Length -ne 12288 -or
        @(Get-ChildItem -LiteralPath (Split-Path -Parent $Path) -Force).Count -ne 1) { throw 'Ledger shape or sidecar' }
    $stream = [IO.File]::Open($Path,[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::ReadWrite)
    try { (Get-FileHash -InputStream $stream -Algorithm SHA256).Hash } finally { $stream.Dispose() }
}

# Always hash the same ordered files. SQLite rebuilds the WAL index
# from durable frames on a private copy in the inspector.
function Get-ApplicationDigest([string[]]$Drives) {
    $hash = [Security.Cryptography.SHA256]::Create()
    $bytes = New-Object 'Collections.Generic.List[byte]'
    try {
        foreach ($i in 0,1) {
            $dir = $Drives[$i]+":\SIMM909-$Epoch-apps"
            $names = @('catalog.db')
            if ($Step -eq 'final') { $names += 'catalog.db-shm','catalog.db-wal' }
            if ($i -eq 1) { $names = @('events.ndjson','inventory.zip') }
            if ((Get-Item -LiteralPath $dir).Attributes -band [IO.FileAttributes]::ReparsePoint -or
                @(Get-ChildItem -Force -LiteralPath $dir).Count -ne $names.Count) { throw 'Unexpected application directory' }
            foreach ($name in $names) {
                $file = Get-Item -LiteralPath "$dir\$name" -Force
                if ($file.PSIsContainer -or $file.Name -cne $name -or $file.Attributes -band [IO.FileAttributes]::ReparsePoint -or
                    $file.Length -lt 1 -or $file.Length -gt 2MB) { throw 'Unexpected application file' }
                if ($name -eq 'catalog.db-shm') { continue }
                $stream = [IO.File]::Open($file.FullName,[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::Read)
                try { $bytes.AddRange($hash.ComputeHash($stream)) } finally { $stream.Dispose() }
            }
        }
        return ,$hash.ComputeHash($bytes.ToArray())
    } finally { $hash.Dispose() }
}

function Save-ShadowPair {
    Confirm-ClearShadows
    Confirm-DiffAreas 2
    if ((@(Confirm-JointStorage) -join ',') -ne ($paths -join ',')) { throw 'Scratch changed' }
    $meta = "$evidence\$Step"
    if ((Get-Item -LiteralPath $evidence).Attributes -band [IO.FileAttributes]::ReparsePoint -or
        (Get-Item -LiteralPath "$meta.ready").Length -ne 0 -or (Test-Path -LiteralPath "$meta.go") -or
        (Test-Path -LiteralPath "$meta.cab") -or (Test-Path -LiteralPath "$meta.dsh")) { throw 'Stale evidence' }
    $before = @(Get-HealthyWriters)
    $member = "\SIMM909-$Epoch\live.db"
    $original = @($letters | ForEach-Object { Get-LedgerDigest ($_+':'+$member) })
    if ($Workload -eq 'reports') { $apps = Get-ApplicationDigest $letters }
    $script = @('SET CONTEXT PERSISTENT','SET VERBOSE ON',('SET METADATA '+$meta+'.cab'),'BEGIN BACKUP',
        'ADD VOLUME X: ALIAS DEBIT','ADD VOLUME Y: ALIAS CREDIT','CREATE',
        'EXPOSE %DEBIT% R:','EXPOSE %CREDIT% S:','END BACKUP','EXIT')
    [IO.File]::WriteAllLines("$meta.dsh",$script,[Text.Encoding]::ASCII)
    $owned = @()
    try {
        $log = & diskshadow.exe /s "$meta.dsh" 2>&1
        $code = $LASTEXITCODE
        $log | Set-Content -LiteralPath "$meta.log"
        $set = @(Get-CimInstance Win32_ShadowCopy)
        if ($set.Count -ne 2 -or -not $set[0].SetID -or [guid]$set[0].SetID -eq [guid]::Empty -or
            $set[0].SetID -ne $set[1].SetID -or $set[0].ID -eq $set[1].ID) { throw 'Expected a single new pair' }
        foreach ($i in 0,1) {
            $one = @($set | Where-Object VolumeName -eq $paths[$i])
            if ($one.Count -ne 1 -or $one[0].ID -notmatch '^\{[a-f0-9-]{36}\}$' -or
                $one[0].Count -ne 2 -or [guid]$one[0].ID -eq [guid]::Empty) { throw 'Unexpected shadow identity' }
            $owned += $one[0]
        }
        if ($code -or (Get-Item -LiteralPath "$meta.cab").Length -le 0) { throw 'Shadow creation or metadata failed' }
        $after = @(Get-HealthyWriters)
        if (($before -join ',') -cne ($after -join ',')) { throw 'Snapshot writer set changed' }
        foreach ($i in 0,1) {
            $shadow = $owned[$i]
            if ($shadow.NoWriters -or -not $shadow.Persistent -or -not $shadow.ExposedLocally -or
                $shadow.ExposedName -notmatch ('^'+$mounts[$i]+':\\?$')) { throw 'Expected local writer-enabled exposure' }
            $copy = $mounts[$i]+':'+$member
            $out = "$meta-$($letters[$i]).db"
            if ((Get-LedgerDigest $copy) -ne $original[$i] -or
                (Get-LedgerDigest ($letters[$i]+':'+$member)) -ne $original[$i]) { throw 'Shadow or reserved ledger changed' }
            [IO.File]::Copy($copy,$out,$false)
            if ((Get-FileHash -LiteralPath $out).Hash -ne $original[$i]) { throw 'Copy changed' }
        }
        if ($Workload -eq 'reports') {
            foreach ($copy in $mounts,$letters) {
                if ([Convert]::ToBase64String((Get-ApplicationDigest $copy)) -cne [Convert]::ToBase64String($apps)) {
                    throw 'Application files changed across the shadow pair'
                }
            }
            $file = [IO.File]::Open("$meta.apps",[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
            try { $file.Write($apps,0,$apps.Length); $file.Flush($true) } finally { $file.Dispose() }
        }
        $owned | Select-Object ID,SetID,Count,VolumeName,ExposedName,NoWriters | ConvertTo-Json |
            Set-Content -LiteralPath "$meta.set"
        "One shadow set, two databases, $($after.Count) stable writers before and after"
    } finally {
        if ($owned.Count -eq 2) {
            foreach ($shadow in $owned) {
                $live = @(Get-CimInstance Win32_ShadowCopy | Where-Object { $_.ID -eq $shadow.ID -and
                    $_.SetID -eq $shadow.SetID -and $_.VolumeName -eq $shadow.VolumeName })
                if ($live.Count -ne 1) { throw 'Shadow identity changed' }
                $close = "$meta-close-$([array]::IndexOf($owned,$shadow))"
                [IO.File]::WriteAllLines("$close.dsh",@(('DELETE SHADOWS ID '+$shadow.ID),'EXIT'),[Text.Encoding]::ASCII)
                $log = & diskshadow.exe /s "$close.dsh" 2>&1
                $code = $LASTEXITCODE
                $log | Set-Content -LiteralPath "$close.log"
                if ($code -or (Get-CimInstance Win32_ShadowCopy | Where-Object ID -eq $shadow.ID)) { throw 'Shadow remained' }
            }
        }
        Confirm-ClearShadows
    }
    [IO.File]::Open("$meta.go",[IO.FileMode]::CreateNew).Dispose()
}

$paths = @(Confirm-JointStorage)
if ($paths.Count -ne 3 -or $paths[0] -eq $paths[1]) { throw 'Wrong member count' }
Confirm-ClearShadows
Confirm-DiffAreas 0
$snapshot = $Step -in 'seed','final'
if ((Test-Path -LiteralPath $evidence) -eq ($Step -eq 'seed')) { throw 'Wrong evidence phase' }
if ($Step -eq 'inspect') {
    $ids = @()
    foreach ($stage in 'seed','final') {
        $set = Get-Content -LiteralPath "$evidence\$stage.set" -Raw | ConvertFrom-Json
        if ($set -isnot [array] -or $set.Count -ne 2 -or [guid]$set[0].SetID -eq [guid]::Empty -or $set[0].SetID -ne $set[1].SetID -or
            $set[0].SetID -in $ids -or $set[0].ID -eq $set[1].ID -or (Get-Item -LiteralPath "$evidence\$stage.cab").Length -le 0) {
            throw 'Incomplete or reused shadow set'
        }
        $ids += $set[0].SetID
        foreach ($i in 0,1) {
            if ($set[$i].VolumeName -ne $paths[$i] -or $set[$i].NoWriters -or $set[$i].Count -ne 2 -or
                $set[$i].ExposedName -notmatch ('^'+$mounts[$i]+':\\?$')) { throw 'Wrong recorded shadow' }
        }
    }
}
$added = 0
$proc = $null
try {
    if ($snapshot) {
        $null = Get-HealthyWriters
        foreach ($letter in $letters) {
            Confirm-ClearShadows
            Confirm-DiffAreas $added
            $null = & vssadmin.exe add shadowstorage ("/For=$letter"+':') /On=C: /MaxSize=1GB
            if ($LASTEXITCODE) { throw 'Diff reservation failed' }
            $added++
            Confirm-DiffAreas $added
        }
    }
    $info = New-Object Diagnostics.ProcessStartInfo
    $info.FileName = $exe
    $info.Arguments = '-test.v -test.timeout=7m -test.run=^TestVolumePairWriter$'
    $info.WorkingDirectory = 'C:\SIMM909'
    $info.UseShellExecute = $false
    $info.CreateNoWindow = $true
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    $info.EnvironmentVariables['TEMP'] = $base
    $info.EnvironmentVariables['TMP'] = $base
    $info.EnvironmentVariables['SIMM_VOLUME_LAB'] = 'SIMM909-SRC'
    $info.EnvironmentVariables['SIMM_LAB_RECOVERY'] = 'disposable'
    $info.EnvironmentVariables['SIMM_SCRATCH_GUID'] = ([guid]$record.Targets[0].Partition).ToString('B')
    $info.EnvironmentVariables['SIMM_SECOND_GUID'] = ([guid]$record.Targets[1].Partition).ToString('B')
    $info.EnvironmentVariables['SIMM_VOLUME_TRIAL'] = $Epoch
    $info.EnvironmentVariables['SIMM_JOINT_STEP'] = $Step
    $info.EnvironmentVariables.Remove('SIMM_JOINT_WORKLOAD')
    if ($Workload -eq 'reports') { $info.EnvironmentVariables['SIMM_JOINT_WORKLOAD'] = 'reports' }
    $proc = [Diagnostics.Process]::Start($info)
    $stdout = $proc.StandardOutput.ReadToEndAsync()
    $stderr = $proc.StandardError.ReadToEndAsync()
    if ($snapshot) {
        $timer = [Diagnostics.Stopwatch]::StartNew()
        while (-not $proc.HasExited -and -not (Test-Path -LiteralPath "$evidence\$Step.ready")) {
            if ($timer.Elapsed.TotalSeconds -gt 90) { throw 'Writer did not reserve both files' }
            Start-Sleep -Milliseconds 100
        }
        if (-not $proc.HasExited) { Save-ShadowPair }
    }
    if (-not $proc.WaitForExit(95000)) { throw 'Writer did not complete' }
    $lines = @($stdout.Result -split '\r?\n' | Where-Object { $_ })
    if ($proc.ExitCode -ne 0 -or $stderr.Result -or $lines -match '--- SKIP' -or
        @($lines -match '^--- PASS: TestVolumePairWriter ').Count -ne 1 -or $lines[-1] -cne 'PASS') {
        throw ('Writer failed '+(($lines + $stderr.Result) -join ' '))
    }
    $lines
} finally {
    if ($proc) {
        if (-not $proc.HasExited) { $proc.Kill(); $proc.WaitForExit() }
        $proc.Dispose()
    }
    while ($added -gt 0) {
        Confirm-ClearShadows
        Confirm-DiffAreas $added
        if ((@(Confirm-JointStorage) -join ',') -ne ($paths -join ',')) { throw 'Scratch changed during cleanup' }
        $letter = $letters[$added-1]
        $null = & vssadmin.exe delete shadowstorage ("/For=$letter"+':') /On=C: /Quiet
        if ($LASTEXITCODE) { throw 'Failed to remove the reserved diff area' }
        $added--
    }
    Confirm-DiffAreas 0
    Confirm-ClearShadows
}
if ($Step -eq 'inspect') {
    $witness = [IO.File]::Open("$evidence\inspected.bin",[IO.FileMode]::CreateNew)
    try {
        foreach ($stage in 'seed','final') {
            foreach ($letter in $letters) {
                $hash = (Get-FileHash -LiteralPath "$evidence\$stage-$letter.db").Hash
                $witness.Write([Text.Encoding]::ASCII.GetBytes($hash),0,64)
            }
        }
        $witness.Flush($true)
    } finally { $witness.Dispose() }
}
"VERIFIED $Step"
