# Server Inventory and Migration Manager: the moved server's first start
# (AGENTS.md rule 308). Prepare writes this file into the copy with
# move-drives.json, and a startup line of the local Group Policy runs it at
# every start until it is done (PCRODBROCNEW, 2026-12-16).
#   Startup  starts the Worker in the background and returns at once, so it
#            never holds up the start.
#   Worker   one at a time:
#            1. The clock. A KVM platform's hardware clock (Scale HyperCore,
#               Nutanix, Proxmox) runs on UTC and Windows reads it as local
#               time, so the moved server started hours off and Kerberos
#               refused it (KRB_AP_ERR_TKT_NYV). The offset to a domain
#               controller (or the time server named in move-drives.json) is
#               read with w32tm; more than 2 minutes off is put right, and
#               when the offset is the time zone's own, RealTimeIsUniversal=1
#               is set so the next start is right too.
#            2. The drive letters. Each drive of the old server gets its old
#               letter back. A CD, an ISO or any drive that is not one of
#               the old server's that holds one of those letters moves to a
#               free letter from Z: down first.
#            3. When a letter changed: the Server service restarts, so shares
#               point at the right drives again, and the services that should
#               run (the job's list and every automatic service that stopped
#               with an error) are started.
#            Then move-health.json is written and the step is marked done.
#   Health   writes move-health.json once (letters, clock, services).
# Built-in tools only; nothing is installed. Windows PowerShell 3.0
# compatible (Windows Server 2012).
param([ValidateSet('Startup', 'Worker', 'Health')][string]$Mode = 'Health')
$ErrorActionPreference = 'Stop'
$folder = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Move'
$planPath = Join-Path $folder 'move-drives.json'
$healthPath = Join-Path $folder 'move-health.json'
$logPath = Join-Path $folder 'Move.log'
$donePath = Join-Path $folder 'done'
$triesPath = Join-Path $folder 'tries'
$script:Health = [ordered]@{ at = ''; clock = [ordered]@{ state = ''; offsetSeconds = $null; reference = ''; message = '' }; letters = @(); lettersChanged = $false; services = @(); done = $false; message = '' }

function Write-MoveLog([string]$Text) {
    try {
        if (-not (Test-Path -LiteralPath $folder)) { New-Item -ItemType Directory -Path $folder -Force | Out-Null }
        [IO.File]::AppendAllText($logPath, (Get-Date).ToString('yyyy-MM-dd HH:mm:ss') + ' ' + $Text + "`r`n")
    } catch { }
    [Console]::Out.WriteLine($Text)
}

function Read-Plan {
    if (Test-Path -LiteralPath $planPath) { try { return ([IO.File]::ReadAllText($planPath) | ConvertFrom-Json) } catch { Write-MoveLog ('move-drives.json could not be read: ' + $_.Exception.Message) } }
    return $null
}

function Invoke-Tool([string]$Name, [string[]]$Arguments) {
    $path = Join-Path $env:SystemRoot ('System32\' + $Name)
    if (-not (Test-Path -LiteralPath $path)) { return $null }
    $previous = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try { return ((& $path @Arguments 2>&1 | ForEach-Object { [string]$_ }) -join "`r`n") } finally { $ErrorActionPreference = $previous }
}

# The places to read the time from: the time server Prepare named, then the
# domain's domain controllers other than this computer.
function Get-TimeReferences($Plan) {
    $out = @()
    if ($Plan -and $Plan.timeServer) { $out += [string]$Plan.timeServer }
    try {
        $domain = [DirectoryServices.ActiveDirectory.Domain]::GetComputerDomain()
        foreach ($dc in $domain.DomainControllers) {
            $name = [string]$dc.Name
            if ($name -and ($name -split '\.')[0] -ine $env:COMPUTERNAME) { $out += $name }
        }
    } catch {
        $r = Invoke-Tool 'nltest.exe' @('/dsgetdc:', '/force')
        if ($r -and $r -match '(?m)^\s*DC:\s*\\\\(\S+)') { if (($Matches[1] -split '\.')[0] -ine $env:COMPUTERNAME) { $out += $Matches[1] } }
    }
    return , @($out | Select-Object -Unique)
}

# The offset in seconds to Computer (positive: that computer is ahead), or
# $null when it does not answer. w32tm uses NTP, which needs no sign-in.
function Get-TimeOffset([string]$Computer) {
    $r = Invoke-Tool 'w32tm.exe' @('/stripchart', ('/computer:' + $Computer), '/samples:2', '/dataonly')
    if (-not $r) { return $null }
    $last = $null
    foreach ($m in [regex]::Matches($r, '(?m),\s*([+-]?\d+(?:\.\d+)?)s\s*$')) { $last = [double]::Parse($m.Groups[1].Value, [Globalization.CultureInfo]::InvariantCulture) }
    return $last
}

function Repair-Clock($Plan) {
    $c = $script:Health.clock
    $refs = Get-TimeReferences $Plan
    if (@($refs).Count -eq 0) { $c.state = 'skipped'; $c.message = 'No domain controller or time server to compare the clock with.'; Write-MoveLog $c.message; return }
    foreach ($ref in $refs) {
        $offset = Get-TimeOffset $ref
        if ($null -eq $offset) { Write-MoveLog ('The time of ' + $ref + ' could not be read.'); continue }
        $c.reference = $ref; $c.offsetSeconds = $offset
        if ([Math]::Abs($offset) -le 120) {
            $c.state = 'ok'; $c.message = ('The clock is within ' + [Math]::Round([Math]::Abs($offset)) + ' seconds of ' + $ref + '.')
            Write-MoveLog $c.message
            return
        }
        Set-Date -Adjust ([TimeSpan]::FromSeconds($offset)) | Out-Null
        $c.state = 'fixed'
        $c.message = ('The clock was ' + [Math]::Round($offset / 60, 1) + ' minutes off ' + $ref + ' and was set right.')
        Write-MoveLog $c.message
        # Off by the time zone's own offset: the hardware clock runs on UTC
        # and Windows read it as local time. Keep it right at every start.
        $bias = -[TimeZone]::CurrentTimeZone.GetUtcOffset((Get-Date)).TotalSeconds
        if ([Math]::Abs($bias) -ge 1800 -and [Math]::Abs($offset - $bias) -le 300) {
            $key = 'HKLM:\SYSTEM\CurrentControlSet\Control\TimeZoneInformation'
            New-ItemProperty -LiteralPath $key -Name RealTimeIsUniversal -PropertyType DWord -Value 1 -Force | Out-Null
            $c.message += ' The hardware clock runs on UTC, so Windows now reads it as UTC (RealTimeIsUniversal=1).'
            Write-MoveLog 'Set RealTimeIsUniversal=1: the hardware clock runs on UTC.'
        }
        [void](Invoke-Tool 'w32tm.exe' @('/resync', '/force'))
        return
    }
    $c.state = 'unknown'; $c.message = 'No domain controller or time server answered, so the clock was not checked.'
    Write-MoveLog $c.message
}

# The partition of one planned drive: by its GPT partition GUID, or by its
# MBR disk signature and offset.
function Find-PlannedPartition($Want) {
    foreach ($p in @(Get-Partition -ErrorAction SilentlyContinue)) {
        if ($Want.partGuid -and $p.Guid -and ([guid][string]$p.Guid) -eq ([guid][string]$Want.partGuid)) { return $p }
        if ($Want.signature -and -not $p.Guid) {
            $disk = Get-Disk -Number $p.DiskNumber -ErrorAction SilentlyContinue
            if ($disk -and [uint32]$disk.Signature -eq [uint32]$Want.signature -and [int64]$p.Offset -eq [int64]$Want.offset) { return $p }
        }
    }
    return $null
}

function Get-UsedLetters {
    $used = @{}
    foreach ($v in @(Get-CimInstance -ClassName Win32_Volume -ErrorAction SilentlyContinue)) { if ($v.DriveLetter) { $used[([string]$v.DriveLetter).Substring(0, 1).ToUpper()] = $v } }
    foreach ($d in @(Get-PSDrive -PSProvider FileSystem -ErrorAction SilentlyContinue)) { if ($d.Name.Length -eq 1 -and -not $used[$d.Name.ToUpper()]) { $used[$d.Name.ToUpper()] = $true } }
    return $used
}

function Get-FreeLetter([hashtable]$Used, [string[]]$Reserved) {
    foreach ($l in @('Z', 'Y', 'X', 'W', 'V', 'U', 'T', 'S', 'R', 'Q', 'P', 'O', 'N', 'M', 'L', 'K', 'J', 'I', 'H')) {
        if (-not $Used[$l] -and $Reserved -notcontains $l) { return $l }
    }
    throw 'No free drive letter is left to move a drive to.'
}

# Moves the volume on Letter (a CD, an ISO or a drive that is not the old
# server's) to a free letter.
function Move-VolumeOff([string]$Letter, [string[]]$Reserved) {
    $used = Get-UsedLetters
    $vol = @(Get-CimInstance -ClassName Win32_Volume -Filter ("DriveLetter='" + $Letter + ":'") -ErrorAction SilentlyContinue) | Select-Object -First 1
    if (-not $vol) { return }
    $to = Get-FreeLetter $used $Reserved
    $kind = switch ([int]$vol.DriveType) { 5 { 'CD or ISO' } 2 { 'removable drive' } default { 'drive' } }
    Set-CimInstance -InputObject $vol -Property @{ DriveLetter = ($to + ':') } | Out-Null
    Write-MoveLog ('Moved the ' + $kind + ' ' + ([string]$vol.Label) + ' from ' + $Letter + ': to ' + $to + ': so the old server''s drive can have ' + $Letter + ':.')
}

function Repair-Letters($Plan) {
    $wanted = @($Plan.letters)
    $reserved = @($wanted | ForEach-Object { ([string]$_.letter).ToUpper() })
    $rows = @()
    foreach ($w in $wanted) {
        $letter = ([string]$w.letter).ToUpper()
        $row = [ordered]@{ letter = $letter; state = ''; message = '' }
        try {
            $part = Find-PlannedPartition $w
            if (-not $part) { $row.state = 'missing'; $row.message = 'The drive for ' + $letter + ': was not found on this computer.'; Write-MoveLog $row.message; $rows += $row; continue }
            $now = ([string]$part.DriveLetter).Trim()
            if ($now -and $now.ToUpper() -eq $letter) { $row.state = 'ok'; $row.message = $letter + ': is the old server''s drive.'; $rows += $row; continue }
            $held = Get-CimInstance -ClassName Win32_Volume -Filter ("DriveLetter='" + $letter + ":'") -ErrorAction SilentlyContinue
            if ($held) { Move-VolumeOff $letter $reserved }
            if ($now) {
                Get-Partition -DriveLetter $now | Set-Partition -NewDriveLetter $letter
                $row.message = 'Moved the old server''s ' + $letter + ': drive from ' + $now + ': back to ' + $letter + ':.'
            } else {
                Set-Partition -DiskNumber $part.DiskNumber -PartitionNumber $part.PartitionNumber -NewDriveLetter $letter
                $row.message = 'Gave the old server''s ' + $letter + ': drive its letter back.'
            }
            $row.state = 'fixed'
            $script:Health.lettersChanged = $true
            Write-MoveLog $row.message
        } catch {
            $row.state = 'failed'; $row.message = $letter + ': could not be given back: ' + $_.Exception.Message
            Write-MoveLog $row.message
        }
        $rows += $row
    }
    $script:Health.letters = $rows
}

# After a letter changed: shares are read again and the services that
# failed because their drive was missing are started.
function Restart-Dependents($Plan) {
    $rows = @()
    try { Restart-Service -Name LanmanServer -Force; Write-MoveLog 'Restarted the Server service so every share points at its drive again.' } catch { Write-MoveLog ('The Server service could not be restarted: ' + $_.Exception.Message) }
    $names = @()
    if ($Plan -and $Plan.services) { $names += @($Plan.services) }
    foreach ($s in @(Get-CimInstance -ClassName Win32_Service -Filter "StartMode='Auto' AND State='Stopped'" -ErrorAction SilentlyContinue)) {
        if ([int]$s.ExitCode -ne 0) { $names += [string]$s.Name }
    }
    foreach ($n in @($names | Select-Object -Unique)) {
        $svc = Get-Service -Name $n -ErrorAction SilentlyContinue
        if (-not $svc -or $svc.Status -eq 'Running') { continue }
        $mode = (Get-CimInstance -ClassName Win32_Service -Filter ("Name='" + ($n -replace "'", "''") + "'") -ErrorAction SilentlyContinue).StartMode
        if ($mode -eq 'Disabled') { continue }
        $row = [ordered]@{ name = $n; state = ''; message = '' }
        try {
            Start-Service -Name $n
            $row.state = 'started'; $row.message = 'Started ' + $n + '.'
        } catch { $row.state = 'failed'; $row.message = $n + ' could not be started: ' + $_.Exception.Message }
        Write-MoveLog $row.message
        $rows += $row
    }
    $script:Health.services = $rows
}

function Write-Health {
    $script:Health.at = (Get-Date).ToUniversalTime().ToString('o')
    $script:Health.done = (Test-Path -LiteralPath $donePath)
    if (@($script:Health.letters).Count -eq 0) {
        $plan = Read-Plan
        if ($plan) {
            $rows = @()
            foreach ($w in @($plan.letters)) {
                $letter = ([string]$w.letter).ToUpper()
                $part = Find-PlannedPartition $w
                $state = 'missing'
                if ($part -and ([string]$part.DriveLetter).ToUpper() -eq $letter) { $state = 'ok' } elseif ($part) { $state = 'wrong' }
                $rows += [ordered]@{ letter = $letter; state = $state; message = '' }
            }
            $script:Health.letters = $rows
        }
    }
    if (-not (Test-Path -LiteralPath $folder)) { New-Item -ItemType Directory -Path $folder -Force | Out-Null }
    $tmp = $healthPath + '.tmp'
    [IO.File]::WriteAllText($tmp, (ConvertTo-Json -InputObject $script:Health -Depth 6), (New-Object Text.UTF8Encoding($false)))
    if (Test-Path -LiteralPath $healthPath) { Remove-Item -LiteralPath $healthPath -Force }
    Move-Item -LiteralPath $tmp -Destination $healthPath
}

function Invoke-Worker {
    $mutex = New-Object Threading.Mutex($false, 'Global\SIMM-MoveFirstStart')
    if (-not $mutex.WaitOne(0)) { return }
    try {
        $plan = Read-Plan
        $tries = 0
        if (Test-Path -LiteralPath $triesPath) { try { $tries = [int]([IO.File]::ReadAllText($triesPath)) } catch { } }
        $tries++
        [IO.File]::WriteAllText($triesPath, [string]$tries)
        Write-MoveLog ('First-start step, start ' + $tries + '.')
        try { Repair-Clock $plan } catch { $script:Health.clock.state = 'failed'; $script:Health.clock.message = $_.Exception.Message; Write-MoveLog ('The clock could not be checked: ' + $_.Exception.Message) }
        if ($plan -and @($plan.letters).Count -gt 0) {
            # Disks can still be arriving early in the start.
            for ($i = 0; $i -lt 6; $i++) {
                Repair-Letters $plan
                if (-not (@($script:Health.letters) | Where-Object { $_.state -eq 'missing' })) { break }
                Start-Sleep -Seconds 20
            }
        }
        if ($script:Health.lettersChanged) { Restart-Dependents $plan }
        $failed = @($script:Health.letters | Where-Object { $_.state -eq 'failed' -or $_.state -eq 'missing' }).Count
        if ($failed -eq 0 -or $tries -ge 3) {
            [IO.File]::WriteAllText($donePath, (Get-Date).ToString('o'))
            $script:Health.message = 'Done.'
            if ($failed -gt 0) { $script:Health.message = 'Stopped after 3 starts with ' + $failed + ' drive(s) not on their old letter.' }
        } else { $script:Health.message = 'Tries again at the next start.' }
        Write-Health
        Write-MoveLog $script:Health.message
    } finally { $mutex.ReleaseMutex(); $mutex.Dispose() }
}

$result = [ordered]@{ ok = $true; message = '' }
try {
    switch ($Mode) {
        'Startup' {
            if (Test-Path -LiteralPath $donePath) { exit 0 }
            $ps = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
            Start-Process -FilePath $ps -ArgumentList @('-NoLogo', '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'RemoteSigned', '-File', ('"' + $PSCommandPath + '"'), '-Mode', 'Worker') -WindowStyle Hidden
            exit 0
        }
        'Worker' { Invoke-Worker }
        'Health' { Write-Health; $result.message = 'Report written.' }
    }
} catch {
    $result.ok = $false; $result.message = $_.Exception.Message
    Write-MoveLog ($Mode + ' failed: ' + $_.Exception.Message)
}
[Console]::Out.WriteLine('MOVE-RESULT ' + (ConvertTo-Json -InputObject $result -Compress))
