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
# Rule 313 (DC lab run 1, 2026-12-16): the clock is read again at every
# pass until it is known (the first pass ran before the one-time fix-up gave
# the address back), a step of the clock by the time zone's own offset sets
# RealTimeIsUniversal on either side of UTC (also when Windows Time made the
# step), waits run on a Stopwatch, events are picked by record number after
# Prepare's marks, repadmin has a time limit, 169.254 records (gc._msdcs
# included) are read from every DNS server of the domain and removed where
# they are, and a network without a default gateway is Review, not Fail.
param([ValidateSet('Startup', 'Worker', 'Health')][string]$Mode = 'Health')
$ErrorActionPreference = 'Stop'
$folder = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Move'
$planPath = Join-Path $folder 'move-drives.json'
$healthPath = Join-Path $folder 'move-health.json'
$logPath = Join-Path $folder 'Move.log'
$donePath = Join-Path $folder 'done'
$triesPath = Join-Path $folder 'tries'
$script:Watch = [Diagnostics.Stopwatch]::StartNew()
$script:FirstBoot = $null
$script:Plan = $null
$script:Health = [ordered]@{ at = ''; result = ''; checks = @(); fixed = @(); clock = [ordered]@{ state = ''; offsetSeconds = $null; reference = ''; message = ''; tries = 0; utcHardware = '' }; letters = @(); lettersChanged = $false; cdLetters = @(); services = @(); done = $false; message = '' }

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

# A built-in tool's output, or $null when it is not installed. With
# TimeoutSeconds the tool is stopped when it runs longer and the output
# ends with "SIMM-TIMEOUT" (rule 313).
function Invoke-Tool([string]$Name, [string[]]$Arguments, [int]$TimeoutSeconds = 0) {
    $path = Join-Path $env:SystemRoot ('System32\' + $Name)
    if (-not (Test-Path -LiteralPath $path)) { return $null }
    if ($TimeoutSeconds -le 0) {
        $previous = $ErrorActionPreference
        $ErrorActionPreference = 'Continue'
        try { return ((& $path @Arguments 2>&1 | ForEach-Object { [string]$_ }) -join "`r`n") } finally { $ErrorActionPreference = $previous }
    }
    $psi = New-Object Diagnostics.ProcessStartInfo
    $psi.FileName = $path
    $psi.Arguments = (@($Arguments | ForEach-Object { if ([string]$_ -match '[\s"]') { '"' + ([string]$_ -replace '"', '\"') + '"' } else { [string]$_ } }) -join ' ')
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $p = [Diagnostics.Process]::Start($psi)
    try {
        $out = $p.StandardOutput.ReadToEndAsync()
        $err = $p.StandardError.ReadToEndAsync()
        if (-not $p.WaitForExit($TimeoutSeconds * 1000)) {
            try { $p.Kill() } catch { }
            [void]$p.WaitForExit(10000)
            $text = ''
            if ($out.Wait(5000)) { $text = [string]$out.Result }
            return ($text + "`r`nSIMM-TIMEOUT: " + $Name + ' was stopped after ' + $TimeoutSeconds + ' seconds.')
        }
        $p.WaitForExit()
        return ([string]$out.Result + [string]$err.Result).TrimEnd()
    } finally { $p.Dispose() }
}

# The time since this start from the tick count: monotonic, a clock step
# does not change it (rule 313).
function Get-Uptime {
    $t = [double][Environment]::TickCount
    if ($t -lt 0) { $t += 4294967296 }
    return [TimeSpan]::FromMilliseconds($t)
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
    $r = Invoke-Tool 'w32tm.exe' @('/stripchart', ('/computer:' + $Computer), '/samples:2', '/dataonly') 60
    if (-not $r) { return $null }
    $last = $null
    foreach ($m in [regex]::Matches($r, '(?m),\s*([+-]?\d+(?:\.\d+)?)s\s*$')) { $last = [double]::Parse($m.Groups[1].Value, [Globalization.CultureInfo]::InvariantCulture) }
    return $last
}

# True when the clock was off by the time zone's own offset: the hardware
# clock runs on UTC and Windows read it as local time (rule 308). Offset is
# what the clock had to move (positive: it was behind), UtcOffset the zone's
# offset from UTC (negative west of UTC). West of UTC a UTC hardware clock
# reads ahead, so the clock moves back by the zone's offset: Eastern
# (UtcOffset -18000) gives Offset -18000; Sydney (+36000) gives +36000.
# Rule 313: the old test compared with the negated zone offset and never
# matched on either side of UTC.
function Test-UtcHardwareClock([double]$OffsetSeconds, [double]$UtcOffsetSeconds) {
    return ([Math]::Abs($UtcOffsetSeconds) -ge 1800 -and [Math]::Abs($OffsetSeconds - $UtcOffsetSeconds) -le 300)
}

# Every step of the clock since the move (Kernel-General event 1: Windows
# Time, Set-Date or anyone else), in seconds, newest last.
function Get-ClockSteps {
    $out = @()
    foreach ($e in @(Get-MoveEvents 'System' @(1) $null | Where-Object { $_.ProviderName -eq 'Microsoft-Windows-Kernel-General' } | Sort-Object RecordId)) {
        try {
            $d = @{}
            foreach ($n in @(([xml]$e.ToXml()).Event.EventData.Data)) { $d[[string]$n.Name] = [string]$n.'#text' }
            if ($d.NewTime -and $d.OldTime) {
                $new = [datetime]::Parse($d.NewTime, [Globalization.CultureInfo]::InvariantCulture, [Globalization.DateTimeStyles]::RoundtripKind)
                $old = [datetime]::Parse($d.OldTime, [Globalization.CultureInfo]::InvariantCulture, [Globalization.DateTimeStyles]::RoundtripKind)
                $out += ($new - $old).TotalSeconds
            }
        } catch { }
    }
    return , @($out)
}

# RealTimeIsUniversal from what the clock had to move at this start: set
# when it moved by the zone's own offset (UTC hardware clock read as
# local), taken away again when it is set and the clock moved by the
# opposite (a hardware clock on local time read as UTC). Steps smaller than
# 30 minutes never change it.
function Update-RealTimeIsUniversal([double[]]$Steps) {
    $c = $script:Health.clock
    $zone = [TimeZone]::CurrentTimeZone.GetUtcOffset((Get-Date)).TotalSeconds
    $key = 'HKLM:\SYSTEM\CurrentControlSet\Control\TimeZoneInformation'
    $now = 0
    try { $now = [int](Get-ItemProperty -LiteralPath $key -Name RealTimeIsUniversal -ErrorAction Stop).RealTimeIsUniversal } catch { }
    foreach ($step in @($Steps)) {
        if ($now -ne 1 -and (Test-UtcHardwareClock $step $zone)) {
            New-ItemProperty -LiteralPath $key -Name RealTimeIsUniversal -PropertyType DWord -Value 1 -Force | Out-Null
            $c.utcHardware = 'set'
            $c.message += ' The clock moved by the time zone''s own offset (' + [Math]::Round($step / 3600, 1) + ' h): the hardware clock runs on UTC, so Windows now reads it as UTC (RealTimeIsUniversal=1).'
            Write-MoveLog 'Set RealTimeIsUniversal=1: the hardware clock runs on UTC.'
            return
        }
        if ($now -eq 1 -and (Test-UtcHardwareClock (-$step) $zone)) {
            Remove-ItemProperty -LiteralPath $key -Name RealTimeIsUniversal -ErrorAction SilentlyContinue
            $c.utcHardware = 'removed'
            $c.message += ' The clock moved by the opposite of the time zone''s offset with RealTimeIsUniversal set, so the hardware clock runs on local time: RealTimeIsUniversal was taken away.'
            Write-MoveLog 'Removed RealTimeIsUniversal: the hardware clock runs on local time.'
            return
        }
    }
}

# A usable address first (rule 313): the one-time fix-up gives the old
# address back a minute or two after the start, and until then no DC
# answers. Waits up to Seconds (monotonic) for an IPv4 address that is not
# 169.254.
function Wait-Address([int]$Seconds) {
    $w = [Diagnostics.Stopwatch]::StartNew()
    while ($true) {
        $ok = @(Get-LocalIPv4 | Where-Object { $_ -notlike '169.254.*' -and $_ -ne '127.0.0.1' })
        if ($ok.Count -gt 0) { return $true }
        if ($w.Elapsed.TotalSeconds -ge $Seconds) { return $false }
        Start-Sleep -Seconds 10
    }
}

# The clock against a domain controller or the time server, in Rounds
# tries 30 seconds apart. Called at every pass until it is known (ok,
# fixed or skipped), because the first pass can run before the network is
# back (rule 313).
# Puts the clock right (rule 313). Windows Time steps it first: it holds the
# right to change the time in every context. Set-Date needs that right
# enabled in its own token, and the startup-script token of a moved DC did
# not have it (lab run 2: "A required privilege is not held by the client").
# Each way is measured again against the same reference; ok is false, with
# the reason, when neither put it within 2 minutes.
function Set-ClockRight([string]$Ref, [double]$Offset) {
    $why = @()
    [void](Invoke-Tool 'w32tm.exe' @('/resync', '/rediscover') 60)
    Start-Sleep -Seconds 5
    $after = Get-TimeOffset $Ref
    if ($null -ne $after -and [Math]::Abs($after) -le 120) { return @{ ok = $true; by = 'Windows Time'; why = '' } }
    $why += 'Windows Time did not set it'
    try {
        Set-Date -Adjust ([TimeSpan]::FromSeconds($Offset)) -ErrorAction Stop | Out-Null
        $after = Get-TimeOffset $Ref
        if ($null -eq $after -or [Math]::Abs($after) -le 120) { return @{ ok = $true; by = 'Set-Date'; why = '' } }
        $why += 'Set-Date left it ' + [Math]::Round($after) + ' seconds off'
    } catch { $why += 'Set-Date: ' + $_.Exception.Message }
    return @{ ok = $false; by = ''; why = ($why -join '; ') }
}

function Repair-Clock($Plan, [int]$Rounds = 1) {
    $c = $script:Health.clock
    for ($round = 0; $round -lt $Rounds; $round++) {
        $c.tries++
        if ($round -gt 0) { Start-Sleep -Seconds 30 }
        $refs = Get-TimeReferences $Plan
        if (@($refs).Count -eq 0) {
            if (-not (Test-PartOfDomain) -and -not ($Plan -and $Plan.timeServer)) { $c.state = 'skipped'; $c.message = 'No domain controller or time server to compare the clock with.'; Write-MoveLog $c.message; return }
            continue
        }
        foreach ($ref in $refs) {
            $offset = Get-TimeOffset $ref
            if ($null -eq $offset) { Write-MoveLog ('The time of ' + $ref + ' could not be read.'); continue }
            $c.reference = $ref; $c.offsetSeconds = $offset
            if ([Math]::Abs($offset) -le 120) {
                $c.state = 'ok'; $c.message = ('The clock is within ' + [Math]::Round([Math]::Abs($offset)) + ' seconds of ' + $ref + '.')
                # Windows Time may have set it right first: its step tells the same.
                Update-RealTimeIsUniversal (Get-ClockSteps)
                Write-MoveLog $c.message
                return
            }
            $how = Set-ClockRight $ref $offset
            if (-not $how.ok) {
                $c.state = 'unknown'
                $c.message = ('The clock is ' + [Math]::Round($offset / 60, 1) + ' minutes off ' + $ref + ' and could not be set right yet (' + $how.why + '); it is tried again at the next pass.')
                Write-MoveLog $c.message
                return
            }
            $c.state = 'fixed'
            $c.message = ('The clock was ' + [Math]::Round($offset / 60, 1) + ' minutes off ' + $ref + ' and was set right by ' + $how.by + '.')
            Write-MoveLog $c.message
            Update-RealTimeIsUniversal @($offset)
            return
        }
    }
    $c.state = 'unknown'; $c.message = 'No domain controller or time server answered yet, so the clock was not checked; it is tried again at the next pass.'
    Write-MoveLog $c.message
}

# The partition of one planned drive: by its GPT partition GUID, or by its
# MBR disk signature and offset.
# A disk this Windows has never seen can come up offline and read-only (SAN
# policy), and then no letter can be set on it (lab run 4, rule 311).
function Enable-PlannedDisk($Part) {
    $disk = Get-Disk -Number $Part.DiskNumber -ErrorAction SilentlyContinue
    if (-not $disk) { return }
    if ($disk.IsOffline) {
        Set-Disk -Number $Part.DiskNumber -IsOffline $false -ErrorAction Stop
        Write-MoveLog ('Brought disk ' + $Part.DiskNumber + ' online (it was offline: ' + [string]$disk.OfflineReason + ').')
    }
    $disk = Get-Disk -Number $Part.DiskNumber -ErrorAction SilentlyContinue
    if ($disk -and $disk.IsReadOnly) {
        Set-Disk -Number $Part.DiskNumber -IsReadOnly $false -ErrorAction Stop
        Write-MoveLog ('Made disk ' + $Part.DiskNumber + ' writable.')
    }
}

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

# A volume with no partition behind it (a dynamic disk's simple, spanned,
# striped or mirrored volume): by its volume GUID, or by its file system
# serial number and size, which stay the same when Windows names the
# volume afresh after the move (rule 311).
function Find-PlannedVolume($Want) {
    $vols = @(Get-CimInstance -ClassName Win32_Volume -ErrorAction SilentlyContinue)
    if ($Want.volumeId) {
        foreach ($v in $vols) { if (([string]$v.DeviceID) -match '\{([0-9a-fA-F-]{36})\}' -and ([guid]$Matches[1]) -eq ([guid][string]$Want.volumeId)) { return $v } }
    }
    if ($Want.serial) {
        $hits = @($vols | Where-Object { [uint32]$_.SerialNumber -eq [uint32]$Want.serial })
        if ($hits.Count -gt 1 -and $Want.capacity) { $hits = @($hits | Where-Object { [int64]$_.Capacity -eq [int64]$Want.capacity }) }
        if ($hits.Count -eq 1) { return $hits[0] }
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
    $wanted = @($Plan.letters | Where-Object { ([string]$_.letter) -match '^[A-Za-z]$' })
    $reserved = @($wanted | ForEach-Object { ([string]$_.letter).ToUpper() })
    $rows = @()
    foreach ($w in $wanted) {
        $letter = ([string]$w.letter).ToUpper()
        $row = [ordered]@{ letter = $letter; state = ''; message = '' }
        try {
            $part = Find-PlannedPartition $w
            if (-not $part) {
                $vol = Find-PlannedVolume $w
                if (-not $vol) { $row.state = 'missing'; $row.message = 'The drive for ' + $letter + ': was not found on this computer.'; Write-MoveLog $row.message; $rows += $row; continue }
                $now = ([string]$vol.DriveLetter).Trim().TrimEnd(':')
                if ($now -and $now.ToUpper() -eq $letter) { $row.state = 'ok'; $row.message = $letter + ': is the old server''s drive.'; $rows += $row; continue }
                $held = Get-CimInstance -ClassName Win32_Volume -Filter ("DriveLetter='" + $letter + ":'") -ErrorAction SilentlyContinue
                if ($held) { Move-VolumeOff $letter $reserved }
                Set-CimInstance -InputObject $vol -Property @{ DriveLetter = ($letter + ':') } | Out-Null
                $row.state = 'fixed'; $row.message = 'Gave the old server''s ' + $letter + ': drive (a dynamic disk volume) its letter back.'
                $script:Health.lettersChanged = $true
                Write-MoveLog $row.message
                $rows += $row
                continue
            }
            Enable-PlannedDisk $part
            $part = Get-Partition -DiskNumber $part.DiskNumber -PartitionNumber $part.PartitionNumber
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
    $rows += @(Repair-MountFolders $Plan)
    $script:Health.letters = $rows
    Restore-CdLetters $Plan
}

# Volumes the old server had mounted in a folder (D:\SQLData and so on)
# are mounted there again; the folder is made when it is missing and only
# an empty folder is ever used (rule 311).
function Repair-MountFolders($Plan) {
    $rows = @()
    foreach ($w in @($Plan.letters)) {
        foreach ($m in @($w.mounts) + @(@($w.letter) | Where-Object { ([string]$_).Length -gt 3 })) {
            $mount = ([string]$m).TrimEnd('\') + '\'
            if ($mount.Length -lt 4) { continue }
            $row = [ordered]@{ letter = $mount.TrimEnd('\'); state = ''; message = '' }
            try {
                $part = Find-PlannedPartition $w
                $vol = $null
                if (-not $part) { $vol = Find-PlannedVolume $w }
                if (-not $part -and -not $vol) { $row.state = 'missing'; $row.message = 'The drive mounted at ' + $row.letter + ' was not found on this computer.'; Write-MoveLog $row.message; $rows += $row; continue }
                $paths = @()
                if ($part) { $paths = @($part.AccessPaths) } else { $paths = @(Get-CimInstance -ClassName Win32_MountPoint -ErrorAction SilentlyContinue | Where-Object { $_.Volume -and [string]$_.Volume.DeviceID -eq [string]$vol.DeviceID } | ForEach-Object { [string]$_.Directory.Name }) }
                if (@($paths | Where-Object { ([string]$_).TrimEnd('\') -ieq $row.letter }).Count -gt 0) { $row.state = 'ok'; $row.message = $row.letter + ' has the old server''s drive.'; $rows += $row; continue }
                # The mount folder sits on the old target's C: tree, which the swap
                # moved into "Before move": make it again, empty, with the
                # permissions it inherits from its parent (lab run 5).
                $root = $row.letter.Substring(0, 3)
                if (-not (Test-Path -LiteralPath $root)) { $row.state = 'missing'; $row.message = 'The drive ' + $root + ' for the folder ' + $row.letter + ' is not on this computer.'; Write-MoveLog $row.message; $rows += $row; continue }
                if (Test-Path -LiteralPath $row.letter) {
                    if (@(Get-ChildItem -LiteralPath $row.letter -Force -ErrorAction SilentlyContinue).Count -gt 0) { $row.state = 'failed'; $row.message = $row.letter + ' is a folder with files in it, so the old server''s drive was not mounted over it.'; Write-MoveLog $row.message; $rows += $row; continue }
                } else { New-Item -ItemType Directory -Path $row.letter -Force | Out-Null }
                if ($part) { Add-PartitionAccessPath -DiskNumber $part.DiskNumber -PartitionNumber $part.PartitionNumber -AccessPath $mount }
                else {
                    Add-VolumeMount $vol $mount
                }
                $row.state = 'fixed'; $row.message = 'Mounted the old server''s drive at ' + $row.letter + ' again.'
                $script:Health.lettersChanged = $true
                Write-MoveLog $row.message
            } catch { $row.state = 'failed'; $row.message = 'The drive could not be mounted at ' + $row.letter + ': ' + $_.Exception.Message; Write-MoveLog $row.message }
            Remove-StaleMount $row.letter
            $rows += $row
        }
        Remove-AutoLetter $w $Plan
    }
    return $rows
}

# mountvol prints its usage and exits 0 on an argument it can't read (a
# quoted path ending in \ under PowerShell 5.1, lab run 6), so mount points
# are changed through the storage and volume classes and read back.
function Get-MountOwner([string]$Path) {
    $want = $Path.TrimEnd('\') + '\'
    foreach ($p in @(Get-Partition -ErrorAction SilentlyContinue)) { foreach ($a in @($p.AccessPaths)) { if ([string]$a -ieq $want) { return $p } } }
    foreach ($m in @(Get-CimInstance -ClassName Win32_MountPoint -ErrorAction SilentlyContinue)) { if ($m.Directory -and ([string]$m.Directory.Name).TrimEnd('\') -ieq $want.TrimEnd('\')) { return $m } }
    return $null
}

function Remove-MountPath([string]$Path) {
    $want = $Path.TrimEnd('\') + '\'
    $owner = Get-MountOwner $want
    if (-not $owner) { return $true }
    if ($owner.PSObject.Properties['DiskNumber']) { Remove-PartitionAccessPath -DiskNumber $owner.DiskNumber -PartitionNumber $owner.PartitionNumber -AccessPath $want -ErrorAction Stop }
    else { Remove-CimInstance -InputObject $owner -ErrorAction Stop }
    return (-not (Get-MountOwner $want))
}

function Add-VolumeMount($Volume, [string]$Path) {
    $want = $Path.TrimEnd('\') + '\'
    $r = Invoke-CimMethod -InputObject $Volume -MethodName AddMountPoint -Arguments @{ Directory = $want } -ErrorAction Stop
    if (-not (Get-MountOwner $want)) { throw ('Windows did not mount the drive (code ' + [string]$r.ReturnValue + ').') }
}

# A drive the plan mounts only in a folder gets a letter from Windows at
# first start when its folder was missing: take that letter away again
# once the folder has the drive (lab run 5).
function Remove-AutoLetter($Want, $Plan) {
    if (([string]$Want.letter).Length -le 3 -and ([string]$Want.letter).Trim()) { return }
    $planned = @(@($Plan.letters) | ForEach-Object { ([string]$_.letter).ToUpper() } | Where-Object { $_.Length -eq 1 })
    try {
        $part = Find-PlannedPartition $Want
        if ($part) {
            $now = ([string]$part.DriveLetter).Trim()
            $folders = @(@($part.AccessPaths) | Where-Object { ([string]$_).Length -gt 3 -and ([string]$_) -notlike '\\?\*' })
            if ($now -and $planned -notcontains $now.ToUpper() -and $folders.Count -gt 0) {
                Remove-PartitionAccessPath -DiskNumber $part.DiskNumber -PartitionNumber $part.PartitionNumber -AccessPath ($now + ':\') -ErrorAction Stop
                Write-MoveLog ('Took away the letter ' + $now + ': that Windows gave the drive mounted at ' + ($folders -join ', ') + '.')
            }
            return
        }
        $vol = Find-PlannedVolume $Want
        if ($vol -and $vol.DriveLetter) {
            $now = ([string]$vol.DriveLetter).Substring(0, 1).ToUpper()
            $mounted = @(Get-CimInstance -ClassName Win32_MountPoint -ErrorAction SilentlyContinue | Where-Object { $_.Volume -and [string]$_.Volume.DeviceID -eq [string]$vol.DeviceID -and ([string]$_.Directory.Name).Length -gt 3 })
            if ($planned -notcontains $now -and $mounted.Count -gt 0) {
                Set-CimInstance -InputObject $vol -Property @{ DriveLetter = $null } -ErrorAction Stop | Out-Null
                $left = Get-CimInstance -ClassName Win32_Volume -Filter ("DriveLetter='" + $now + ":'") -ErrorAction SilentlyContinue
                if ($left) { Write-MoveLog ('Windows kept the letter ' + $now + ': on a folder-mounted drive.') }
                else { Write-MoveLog ('Took away the letter ' + $now + ': that Windows gave a folder-mounted drive.') }
            }
        }
    } catch { Write-MoveLog ('Could not take away an automatic drive letter: ' + $_.Exception.Message) }
}

# The swap moved the old target's C: tree, mount folders included, into
# "Before move <date>": the mount point left there is removed, never the
# drive's files (rule 311, lab run 5).
function Remove-StaleMount([string]$Mount) {
    if ($Mount.Length -lt 4) { return }
    $rel = $Mount.Substring(3)
    foreach ($b in @(Get-ChildItem -LiteralPath $Mount.Substring(0, 3) -Directory -Force -Filter 'Before move*' -ErrorAction SilentlyContinue)) {
        $old = Join-Path $b.FullName $rel
        $item = Get-Item -LiteralPath $old -Force -ErrorAction SilentlyContinue
        if (-not $item -or -not ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) { continue }
        try {
            if (Remove-MountPath $old) { Write-MoveLog ('Removed the old mount point ' + $old + ' (the drive itself is untouched).') }
            else { Write-MoveLog ('The old mount point ' + $old + ' is still there after removing it.') }
        } catch { Write-MoveLog ('Could not remove the old mount point ' + $old + ': ' + $_.Exception.Message) }
    }
}

# A CD or DVD drive gets the old server's CD letter back when that letter
# is free once the old server's drives have theirs (rule 311).
function Restore-CdLetters($Plan) {
    $want = @(@($Plan.cdLetters) | ForEach-Object { ([string]$_).Trim().TrimEnd(':').ToUpper() } | Where-Object { $_ -match '^[D-Z]$' })
    if ($want.Count -eq 0) { return }
    $reserved = @(@($Plan.letters) | ForEach-Object { ([string]$_.letter).ToUpper() })
    $cds = @(Get-CimInstance -ClassName Win32_Volume -Filter 'DriveType=5' -ErrorAction SilentlyContinue | Sort-Object DriveLetter)
    foreach ($letter in $want) {
        if ($reserved -contains $letter) { continue }
        if (@($cds | Where-Object { ([string]$_.DriveLetter).TrimEnd(':').ToUpper() -eq $letter }).Count -gt 0) { continue }
        $used = Get-UsedLetters
        if ($used[$letter]) { continue }
        $cd = @($cds | Where-Object { $want -notcontains ([string]$_.DriveLetter).TrimEnd(':').ToUpper() }) | Select-Object -First 1
        if (-not $cd) { return }
        $from = ([string]$cd.DriveLetter).TrimEnd(':')
        try {
            Set-CimInstance -InputObject $cd -Property @{ DriveLetter = ($letter + ':') } | Out-Null
            $script:Health.cdLetters += ('Gave the CD or DVD drive ' + $from + ': the old server''s CD letter ' + $letter + ':.')
            Write-MoveLog ('Gave the CD or DVD drive ' + $from + ': the old server''s CD letter ' + $letter + ':.')
            $cds = @(Get-CimInstance -ClassName Win32_Volume -Filter 'DriveType=5' -ErrorAction SilentlyContinue | Sort-Object DriveLetter)
        } catch { Write-MoveLog ('The CD or DVD drive could not take ' + $letter + ': ' + $_.Exception.Message) }
    }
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

# The checks every move ends with (rule 309): each one is a row with Pass,
# Warn or Fail, the evidence, and what was fixed by itself. Anything that
# can be fixed safely is fixed here, never offered as a button.
function Add-Check([string]$Id, [string]$Area, [string]$Name, [string]$Result, [string]$Evidence, [string]$Fixed = '') {
    $script:Health.checks += [ordered]@{ id = $Id; area = $Area; name = $Name; result = $Result; evidence = $Evidence; fixed = $Fixed }
    if ($Fixed) { $script:Health.fixed += ($Name + ': ' + $Fixed) }
}

function Get-LocalIPv4 {
    $out = @()
    foreach ($c in @(Get-CimInstance -ClassName Win32_NetworkAdapterConfiguration -Filter 'IPEnabled=TRUE' -ErrorAction SilentlyContinue)) {
        foreach ($ip in @($c.IPAddress)) { if ([string]$ip -match '^\d+\.\d+\.\d+\.\d+$') { $out += [string]$ip } }
    }
    return , @($out)
}

function Test-PartOfDomain { try { return [bool](Get-CimInstance -ClassName Win32_ComputerSystem).PartOfDomain } catch { return $false } }

function Test-Identity($Plan) {
    $short = $env:COMPUTERNAME
    if ($Plan -and $Plan.sourceName) {
        $want = (([string]$Plan.sourceName) -split '\.')[0]
        if ($want -ieq $short) { Add-Check 'name' 'identity' 'Computer name' 'pass' ($short + ', the old server''s name.') }
        else { Add-Check 'name' 'identity' 'Computer name' 'warn' ('This server is ' + $short + '; the old server was ' + $want + '. Fine when the cutover renamed it.') }
    } else { Add-Check 'name' 'identity' 'Computer name' 'pass' ($short + '.') }
    $local = Get-LocalIPv4
    $apipa = @($local | Where-Object { $_ -like '169.254.*' })
    $wantIPs = @()
    if ($Plan) { $wantIPs = @(@($Plan.sourceIPs) | Where-Object { ([string]$_).Trim() } | ForEach-Object { ([string]$_).Trim() }) }
    if ($wantIPs.Count -gt 0) {
        $missing = @($wantIPs | Where-Object { $local -notcontains [string]$_ })
        if ($missing.Count -eq 0) { Add-Check 'ip' 'identity' 'IP address' 'pass' ('Has the old server''s address ' + ($wantIPs -join ', ') + '.') }
        else { Add-Check 'ip' 'identity' 'IP address' 'fail' ('Does not have the old server''s address ' + ($missing -join ', ') + '. Its addresses: ' + ($local -join ', ') + '. Clients and DNS still point at the old address.') }
    } elseif (@($local).Count -eq 0) { Add-Check 'ip' 'identity' 'IP address' 'warn' 'No network adapter has an address yet.' }
    else { Add-Check 'ip' 'identity' 'IP address' 'pass' ('Addresses: ' + ($local -join ', ') + '.') }
    if ($apipa.Count -gt 0) { Add-Check 'apipa' 'network' 'No self-assigned address' 'warn' ('An adapter has the self-assigned address ' + ($apipa -join ', ') + ' (169.254), which Windows also registers in DNS. Give that adapter an address or disable it.') }
}

function Test-Network {
    $dhcp = @()
    foreach ($c in @(Get-CimInstance -ClassName Win32_NetworkAdapterConfiguration -Filter 'IPEnabled=TRUE' -ErrorAction SilentlyContinue)) {
        if ($c.DHCPEnabled -and @($c.IPAddress | Where-Object { [string]$_ -match '^\d+\.' -and [string]$_ -notlike '169.254.*' }).Count -gt 0) { $dhcp += [string]$c.Description }
    }
    if ($dhcp.Count -gt 0) { Add-Check 'static' 'network' 'Static address' 'warn' ('These adapters get their address from DHCP: ' + ($dhcp -join ', ') + '. A server usually keeps a static address.') }
    else { Add-Check 'static' 'network' 'Static address' 'pass' 'Every adapter with an address has a static one.' }
    if (-not (Get-Command Get-NetConnectionProfile -ErrorAction SilentlyContinue)) { return }
    $want = 'Private'
    if (Test-PartOfDomain) { $want = 'DomainAuthenticated' }
    $bad = @(Get-NetConnectionProfile -ErrorAction SilentlyContinue | Where-Object { $want -eq 'DomainAuthenticated' -and [string]$_.NetworkCategory -ne 'DomainAuthenticated' })
    if ($bad.Count -eq 0) { Add-Check 'profile' 'network' 'Network profile' 'pass' ('Every network is ' + $(if ($want -eq 'DomainAuthenticated') { 'the domain network' } else { 'as Windows set it' }) + '.'); return }
    $before = ($bad | ForEach-Object { [string]$_.InterfaceAlias + ' is ' + [string]$_.NetworkCategory }) -join '; '
    try {
        Restart-Service -Name NlaSvc -Force
        Start-Sleep -Seconds 30
    } catch { Write-MoveLog ('Network Location Awareness could not be restarted: ' + $_.Exception.Message) }
    $still = @(Get-NetConnectionProfile -ErrorAction SilentlyContinue | Where-Object { [string]$_.NetworkCategory -ne 'DomainAuthenticated' })
    if ($still.Count -eq 0) { Add-Check 'profile' 'network' 'Network profile' 'pass' 'Every network is the domain network.' ('Restarted Network Location Awareness: ' + $before + ' before.'); return }
    $what = (($still | ForEach-Object { [string]$_.InterfaceAlias + ' is ' + [string]$_.NetworkCategory }) -join '; ')
    # Rule 313: on a network with no default gateway Windows often cannot
    # name the network at all ("Unidentified network"), on an untouched DC
    # too; that is the network's setup, not the move, so it is Review.
    $noGateway = @($still | Where-Object { -not (Test-HasGateway ([int]$_.InterfaceIndex)) })
    if ($noGateway.Count -eq $still.Count) { Add-Check 'profile' 'network' 'Network profile' 'warn' ($what + ' after restarting Network Location Awareness. ' + $(if ($noGateway.Count -eq 1) { 'That adapter has' } else { 'Those adapters have' }) + ' no default gateway, and Windows often cannot identify a network without one, also on servers that were never moved. Add the network''s default gateway if it has one; otherwise the domain firewall profile stays off on it.') }
    else { Add-Check 'profile' 'network' 'Network profile' 'fail' ($what + ' after restarting Network Location Awareness, so the domain firewall profile is off. Check that a domain controller answers from this server.') }
}

# True when the adapter has an IPv4 default gateway.
function Test-HasGateway([int]$Index) {
    try {
        foreach ($c in @(Get-CimInstance -ClassName Win32_NetworkAdapterConfiguration -Filter ('InterfaceIndex=' + $Index) -ErrorAction Stop)) {
            if (@($c.DefaultIPGateway | Where-Object { [string]$_ -match '^\d+\.\d+\.\d+\.\d+$' -and [string]$_ -ne '0.0.0.0' }).Count -gt 0) { return $true }
        }
    } catch { return $true }
    return $false
}

function Test-Letters {
    $rows = @($script:Health.letters)
    if ($rows.Count -eq 0) { return }
    $fixed = @($rows | Where-Object { $_.state -eq 'fixed' } | ForEach-Object { $_.message }) -join ' '
    $bad = @($rows | Where-Object { $_.state -eq 'failed' -or $_.state -eq 'missing' -or $_.state -eq 'wrong' })
    $all = ($rows | ForEach-Object { if (([string]$_.letter).Length -eq 1) { $_.letter + ':' } else { $_.letter } }) -join ', '
    if (@($script:Health.cdLetters).Count -gt 0) { $fixed = ($fixed + ' ' + (@($script:Health.cdLetters) -join ' ')).Trim() }
    if ($bad.Count -eq 0) { Add-Check 'letters' 'drives' 'Drive letters' 'pass' ('Every drive of the old server has its letter: ' + $all + '.') $fixed }
    else { Add-Check 'letters' 'drives' 'Drive letters' 'fail' ((($bad | ForEach-Object { $_.message }) -join ' ') + ' Disk Management on this server shows where the drive is.') $fixed }
}

function Test-Shares {
    $missing = @(); $count = 0
    foreach ($s in @(Get-CimInstance -ClassName Win32_Share -Filter 'Type=0' -ErrorAction SilentlyContinue)) {
        $count++
        if (-not (Test-Path -LiteralPath ([string]$s.Path))) { $missing += ([string]$s.Name + ' (' + [string]$s.Path + ')') }
    }
    if ($missing.Count -gt 0 -and $script:Health.lettersChanged) {
        try { Restart-Service -Name LanmanServer -Force } catch { }
    }
    if ($missing.Count -eq 0) { Add-Check 'shares' 'data' 'Shares' 'pass' ($count.ToString() + ' shares, each on a folder that exists.') }
    else { Add-Check 'shares' 'data' 'Shares' 'fail' ($missing.Count.ToString() + ' of ' + $count + ' shares point at a folder that does not exist: ' + (($missing | Select-Object -First 20) -join ', ') + '. Check that every drive has its old letter.') }
}

# Automatic services that are not running, leaving out the ones Windows
# starts and stops on demand (trigger start) and the delayed ones in the
# first five minutes.
function Get-StoppedAutomatic {
    $uptime = 0
    try { $os = Get-CimInstance -ClassName Win32_OperatingSystem; $uptime = ((Get-Date) - $os.LastBootUpTime).TotalMinutes } catch { }
    $out = @()
    foreach ($s in @(Get-CimInstance -ClassName Win32_Service -Filter "StartMode='Auto' AND State<>'Running'" -ErrorAction SilentlyContinue)) {
        $key = 'HKLM:\SYSTEM\CurrentControlSet\Services\' + [string]$s.Name
        if (Test-Path -LiteralPath ($key + '\TriggerInfo')) { continue }
        $delayed = (Get-ItemProperty -LiteralPath $key -Name DelayedAutostart -ErrorAction SilentlyContinue).DelayedAutostart
        if ($delayed -eq 1 -and $uptime -lt 5) { continue }
        if (@('sppsvc', 'gupdate', 'gupdatem', 'edgeupdate', 'edgeupdatem', 'MapsBroker', 'RemoteRegistry', 'tiledatamodelsvc', 'CDPSvc', 'ShellHWDetection', 'WbioSrvc') -contains [string]$s.Name) { continue }
        $out += $s
    }
    return $out
}

function Test-Services($Plan) {
    $started = @(); $failed = @()
    for ($round = 0; $round -lt 2; $round++) {
        $todo = @(Get-StoppedAutomatic | Where-Object { $_ -and ([string]$_.Name).Trim() })
        if ($Plan -and $Plan.services) {
            foreach ($n in @(@($Plan.services) | Where-Object { ([string]$_).Trim() })) {
                $s = Get-CimInstance -ClassName Win32_Service -Filter ("Name='" + (([string]$n) -replace "'", "''") + "'") -ErrorAction SilentlyContinue
                if ($s -and $s.State -ne 'Running' -and $s.StartMode -ne 'Disabled' -and -not (@($todo | Where-Object { $_.Name -eq $s.Name }))) { $todo += $s }
            }
        }
        if ($todo.Count -eq 0) { break }
        $failed = @()
        foreach ($s in $todo) {
            try {
                Start-Service -Name ([string]$s.Name) -ErrorAction Stop
                $started += [string]$s.Name
                Write-MoveLog ('Started ' + [string]$s.Name + '.')
            } catch { $failed += ([string]$s.Name + ' (' + $_.Exception.Message + ')') }
        }
        if ($failed.Count -eq 0) { break }
        # One retry a minute later: a service often waits for another.
        Start-Sleep -Seconds 60
    }
    $fixed = ''
    if ($started.Count -gt 0) { $fixed = 'Started ' + ((@($started | Select-Object -Unique)) -join ', ') + '.' }
    if ($failed.Count -eq 0) { Add-Check 'services' 'services' 'Automatic services' 'pass' 'Every automatic service runs.' $fixed }
    else { Add-Check 'services' 'services' 'Automatic services' 'fail' ('Not running after two tries: ' + ($failed -join '; ') + '. Its event log in Event Viewer (System) says why.') $fixed }
}

function Test-Clock {
    $c = $script:Health.clock
    switch ($c.state) {
        'ok' { Add-Check 'clock' 'time' 'Clock' 'pass' $c.message }
        'fixed' { Add-Check 'clock' 'time' 'Clock' 'pass' ('Within 2 minutes of ' + $c.reference + ' now.') $c.message }
        'skipped' { Add-Check 'clock' 'time' 'Clock' 'pass' $c.message }
        default { Add-Check 'clock' 'time' 'Clock' 'warn' (($c.message) + ' Kerberos refuses sign-ins when the clock is more than 5 minutes off.') }
    }
}

# This server's own A records, the domain's (@) and the global catalog's
# (gc._msdcs.<forest>) from every DNS server of the domain: a self-assigned
# 169.254 address there is never right (PCRODBROCNEW listed
# 169.254.206.120). Rule 313: each name is read on its own at every pass,
# from each DNS server (this DC's copy of the zone did not have the records
# yet in the lab, so gc._msdcs was never looked at again), and a record is
# removed on the DNS server that lists it. Only 169.254 records are ever
# removed. Everywhere the server registers its records again.
function Get-DnsServersToAsk([string]$Domain) {
    $out = @()
    if (Get-Service -Name DNS -ErrorAction SilentlyContinue) { $out += $env:COMPUTERNAME }
    try {
        foreach ($a in @(Get-DnsClientServerAddress -AddressFamily IPv4 -ErrorAction Stop)) { foreach ($ip in @($a.ServerAddresses)) { if ($ip -and $ip -ne '127.0.0.1' -and $ip -notlike '169.254.*') { $out += [string]$ip } } }
    } catch { }
    try {
        foreach ($dc in ([DirectoryServices.ActiveDirectory.Domain]::GetComputerDomain()).DomainControllers) { if ($dc.Name) { $out += [string]$dc.Name } }
    } catch { }
    return , @($out | Select-Object -Unique)
}

# The 169.254 A records of one name on one DNS server; never any other.
# Callers wrap the result in @(): a comma return inside @() would nest the
# list and match nothing (lab run 2).
function Get-ApipaRecords([string]$Name, [string]$Server) {
    $out = @()
    try {
        foreach ($r in @(Resolve-DnsName -Name $Name -Type A -Server $Server -DnsOnly -NoHostsFile -QuickTimeout -ErrorAction Stop)) {
            if ([string]$r.Type -eq 'A' -and (Test-ApipaAddress ([string]$r.IPAddress))) { $out += [string]$r.IPAddress }
        }
    } catch { }
    return @($out | Select-Object -Unique)
}

function Test-ApipaAddress([string]$Ip) { return ($Ip -match '^169\.254\.\d{1,3}\.\d{1,3}$') }

function Test-Dns {
    $domain = ''
    try { $domain = [string](Get-CimInstance -ClassName Win32_ComputerSystem).Domain } catch { }
    if (-not (Test-PartOfDomain) -or -not $domain) { return }
    [void](Invoke-Tool 'ipconfig.exe' @('/registerdns') 60)
    if (-not (Get-Command Resolve-DnsName -ErrorAction SilentlyContinue)) { Add-Check 'dns' 'network' 'DNS records' 'pass' 'Registered this server''s DNS records again (ipconfig /registerdns).'; return }
    $fqdn = $env:COMPUTERNAME + '.' + $domain
    $forest = $domain
    try { $forest = ([DirectoryServices.ActiveDirectory.Forest]::GetCurrentForest()).Name } catch { }
    # name, zone, node
    $names = @(@($fqdn, $domain, $env:COMPUTERNAME), @($domain, $domain, '@'), @(('gc._msdcs.' + $forest), ('_msdcs.' + $forest), 'gc'))
    $servers = Get-DnsServersToAsk $domain
    $canRemove = [bool](Get-Command Remove-DnsServerResourceRecord -ErrorAction SilentlyContinue)
    $removed = @(); $pending = @(); $left = @()
    foreach ($n in $names) {
        foreach ($srv in $servers) {
            foreach ($ip in @(Get-ApipaRecords $n[0] $srv)) {
                $what = $n[0] + ' ' + $ip + ' on ' + $srv
                if (-not $canRemove) { $left += $what; continue }
                try {
                    Remove-DnsServerResourceRecord -ComputerName $srv -ZoneName $n[1] -Name $n[2] -RRType A -RecordData $ip -Force -ErrorAction Stop
                    $removed += $what
                } catch {
                    # Gone meanwhile (zone replication) is not a failure.
                    if (@(Get-ApipaRecords $n[0] $srv) -notcontains $ip) { $pending += $what }
                    else { $left += $what; Write-MoveLog ('The DNS record ' + $what + ' could not be removed: ' + $_.Exception.Message) }
                }
            }
        }
    }
    $fixed = 'Registered this server''s DNS records again.'
    if ($removed.Count -gt 0) { $fixed += ' Removed the self-assigned records ' + ($removed -join ', ') + '.'; Write-MoveLog ('Removed DNS records: ' + ($removed -join ', ')) }
    $asked = 'Asked ' + (@($servers) -join ', ') + ' for ' + (($names | ForEach-Object { $_[0] }) -join ', ') + '.'
    if ($left.Count -eq 0) { Add-Check 'dns' 'network' 'DNS records' 'pass' ('No self-assigned (169.254) address for ' + $fqdn + ', ' + $domain + ' or the global catalog. ' + $asked) $fixed }
    elseif (-not $canRemove) { Add-Check 'dns' 'network' 'DNS records' 'warn' ('DNS lists ' + ($left -join ', ') + '. This server has no DNS Server tools to remove them; it is checked again at the next pass. Delete those A records in DNS Manager on a domain controller if they stay.') $fixed }
    elseif (@('ok', 'fixed', 'skipped') -notcontains [string]$script:Health.clock.state) {
        # Removing a record on another DNS server signs in with Kerberos, which
        # fails while this clock is hours off (lab run 2: "Failed to get the
        # zone information"); the next pass removes them once it is right.
        Add-Check 'dns' 'network' 'DNS records' 'warn' ('DNS still lists ' + ($left -join ', ') + '. They could not be removed yet because this server''s clock is not right yet (sign-in to the DNS servers needs it); they are removed at the next pass after the clock is set.') $fixed
    }
    else { Add-Check 'dns' 'network' 'DNS records' 'fail' ('DNS still lists ' + ($left -join ', ') + ', so computers may try that address. Delete those A records in DNS Manager on a domain controller.') $fixed }
}

function Test-IsDomainController { try { return ([int](Get-CimInstance -ClassName Win32_ComputerSystem).DomainRole -ge 4) } catch { return $false } }

# The start in today's wall clock (now minus the monotonic time since
# boot), so it follows a clock step.
function Get-BootTime { return (Get-Date) - (Get-Uptime) }

# The earliest wall-clock time an event since the move can carry: the start
# as the clock read it when this step began and as it reads it now, minus
# two minutes.
function Get-EventFloor {
    $b = Get-BootTime
    if ($null -ne $script:FirstBoot -and $script:FirstBoot -lt $b) { $b = $script:FirstBoot }
    return $b.AddMinutes(-2)
}

# A log's events since the move: by record number after the mark Prepare
# read from the copy's own log (move-drives.json logMarks), at any clock;
# without one, or when the log was cleared since, by the time floor.
function Get-MoveEvents([string]$Log, [int[]]$Ids, [int[]]$Levels) {
    $mark = [long]0
    if ($script:Plan -and $script:Plan.logMarks) { $v = $script:Plan.logMarks.$Log; if ($null -ne $v) { try { $mark = [long]$v } catch { } } }
    $sys = @()
    if ($Ids -and $Ids.Count -gt 0) { $sys += ('(' + (($Ids | ForEach-Object { 'EventID=' + $_ }) -join ' or ') + ')') }
    if ($Levels -and $Levels.Count -gt 0) { $sys += ('(' + (($Levels | ForEach-Object { 'Level=' + $_ }) -join ' or ') + ')') }
    if ($mark -gt 0) {
        $newest = $null
        try { $newest = Get-WinEvent -LogName $Log -MaxEvents 1 -ErrorAction Stop } catch { }
        if ($newest -and [long]$newest.RecordId -ge $mark) {
            $q = '*[System[' + (@($sys + ('(EventRecordID > ' + $mark + ')')) -join ' and ') + ']]'
            try { return @(Get-WinEvent -LogName $Log -FilterXPath $q -ErrorAction Stop) } catch { return @() }
        }
    }
    $floor = (Get-EventFloor).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ss.000Z')
    $q = '*[System[' + (@($sys + ("TimeCreated[@SystemTime >= '" + $floor + "']")) -join ' and ') + ']]'
    try { return @(Get-WinEvent -LogName $Log -FilterXPath $q -ErrorAction Stop) } catch { return @() }
}

# Replication rows of repadmin /showrepl * /csv that involve this DC.
function Get-ReplFailures {
    $csv = Invoke-Tool 'repadmin.exe' @('/showrepl', '*', '/csv') 180
    if (-not $csv) { return $null }
    $rows = @()
    try { $rows = @($csv -split "`r?`n" | Where-Object { $_ -match '^(showrepl_COLUMNS|showrepl_INFO)' } | ConvertFrom-Csv) } catch { return $null }
    $me = $env:COMPUTERNAME
    $in = @($rows | Where-Object { [string]$_.'Destination DSA' -ieq $me -and [int]$_.'Number of Failures' -gt 0 })
    $out = @($rows | Where-Object { [string]$_.'Source DSA' -ieq $me -and [int]$_.'Number of Failures' -gt 0 })
    $total = @($rows | Where-Object { [string]$_.'Destination DSA' -ieq $me -or [string]$_.'Source DSA' -ieq $me }).Count
    return [pscustomobject]@{ inbound = $in; outbound = $out; total = $total }
}

# The errors every moved DC logs by design at its first start (rule 313),
# as "<log>#<record>": the first "previous shutdown was unexpected" pair
# (Kernel-Power 41, EventLog 6008: the copy was taken from a running
# server), and with the restored flag the one restart Windows makes to
# start as a restored DC: Directory Service 1168, 1173 and 1001 logged
# before the first 1109, and the bugcheck 0xc00002e2 report (WER 1001).
$script:ExpectedWhy = ''
function Get-ExpectedFirstStartEvents([object[]]$Errors, [object[]]$Ds) {
    $out = @(); $why = @()
    foreach ($pair in @(@('Microsoft-Windows-Kernel-Power', 41), @('EventLog', 6008))) {
        $first = @($Errors | Where-Object { [string]$_.ProviderName -eq $pair[0] -and [int]$_.Id -eq $pair[1] } | Sort-Object RecordId | Select-Object -First 1)
        foreach ($e in $first) { $out += ('System#' + [string]$e.RecordId) }
    }
    if ($out.Count -gt 0) { $why += 'the first start''s "previous shutdown was unexpected" (the copy was taken from a running server)' }
    $restored = @($Ds | Where-Object { [int]$_.Id -eq 1109 } | Sort-Object RecordId | Select-Object -First 1)
    if ($restored.Count -gt 0) {
        $before = [long]$restored[0].RecordId
        $ad = @($Errors | Where-Object { [string]$_.LogName -eq 'Directory Service' -and @(1168, 1173, 1001) -contains [int]$_.Id -and [long]$_.RecordId -lt $before })
        $bug = @($Errors | Where-Object { [string]$_.LogName -eq 'System' -and [int]$_.Id -eq 1001 -and [string]$_.Message -match '(?i)0xc00002e2' } | Sort-Object RecordId | Select-Object -First 1)
        if ($ad.Count -gt 0) {
            foreach ($e in $ad) { $out += ('Directory Service#' + [string]$e.RecordId) }
            foreach ($e in $bug) { $out += ('System#' + [string]$e.RecordId) }
            $sys41 = @($Errors | Where-Object { [string]$_.ProviderName -eq 'Microsoft-Windows-Kernel-Power' -and [int]$_.Id -eq 41 } | Sort-Object RecordId | Select-Object -Skip 1 -First 1)
            foreach ($e in $sys41) { $out += ('System#' + [string]$e.RecordId) }
            $why += 'the one restart Windows makes at the first start of a DC marked restored ("Database restored from backup": Directory Service 1168/1173/1001, bugcheck 0xc00002e2), after which it started as a restored DC (1109)'
        }
    }
    $script:ExpectedWhy = $why -join '; '
    return @($out | Select-Object -Unique)
}

function Test-DomainController {
    if (-not (Test-IsDomainController)) { return }
    # The DC locator CNAME <DSA GUID>._msdcs.<forest>.
    try {
        $root = [ADSI]'LDAP://RootDSE'
        $dsa = [ADSI]('LDAP://' + [string]$root.dsServiceName)
        $guid = (New-Object Guid (, [byte[]]$dsa.objectGUID.Value)).ToString()
        $forest = ([DirectoryServices.ActiveDirectory.Forest]::GetCurrentForest()).Name
        $cname = $guid + '._msdcs.' + $forest
        $ok = $false
        for ($i = 0; $i -lt 2 -and -not $ok; $i++) {
            try { $ok = @(Resolve-DnsName -Name $cname -Type CNAME -DnsOnly -NoHostsFile -ErrorAction Stop).Count -gt 0 } catch { }
            if (-not $ok -and $i -eq 0) { [void](Invoke-Tool 'nltest.exe' @('/dsregdns') 120); try { Restart-Service -Name Netlogon -Force } catch { }; Start-Sleep -Seconds 20 }
        }
        if ($ok) { Add-Check 'dc-cname' 'dc' 'DC locator record' 'pass' ($cname + ' resolves.') }
        else { Add-Check 'dc-cname' 'dc' 'DC locator record' 'fail' ($cname + ' does not resolve after registering the DC''s records again (nltest /dsregdns), so other DCs cannot replicate with this one.') 'Registered the DC''s records again.' }
    } catch { Add-Check 'dc-cname' 'dc' 'DC locator record' 'warn' ('Could not be read: ' + $_.Exception.Message) }
    # Replication both ways; a pull and a push fix most failures after a move.
    $r = Get-ReplFailures
    $fixed = ''
    if ($r -and ($r.inbound.Count + $r.outbound.Count) -gt 0) {
        [void](Invoke-Tool 'repadmin.exe' @('/syncall', $env:COMPUTERNAME, '/A', '/e', '/d') 180)
        [void](Invoke-Tool 'repadmin.exe' @('/syncall', $env:COMPUTERNAME, '/A', '/e', '/d', '/P') 180)
        $fixed = 'Pulled from and pushed to every replication partner (repadmin /syncall).'
        Start-Sleep -Seconds 30
        $r = Get-ReplFailures
    }
    if ($null -eq $r) { Add-Check 'dc-repl' 'dc' 'Replication' 'warn' 'repadmin could not be run on this DC.' }
    elseif (($r.inbound.Count + $r.outbound.Count) -eq 0) { Add-Check 'dc-repl' 'dc' 'Replication' 'pass' ('0 failures in ' + $r.total + ' inbound and outbound links.') $fixed }
    else {
        $what = @($r.inbound | ForEach-Object { 'from ' + $_.'Source DSA' + ' (' + $_.'Naming Context' + '): ' + $_.'Last Failure Status' }) + @($r.outbound | ForEach-Object { 'to ' + $_.'Destination DSA' + ' (' + $_.'Naming Context' + '): ' + $_.'Last Failure Status' })
        Add-Check 'dc-repl' 'dc' 'Replication' 'fail' ('Failing ' + (($what | Select-Object -First 8) -join '; ') + '. 8524 is a DNS lookup failure: the partner cannot find this DC''s records yet.') $fixed
    }
    # SYSVOL (DFS Replication) since this start.
    $dfsr = Get-MoveEvents 'DFS Replication' @(4602, 4604, 4614, 4012) $null
    if (@($dfsr | Where-Object { $_.Id -eq 4604 -or $_.Id -eq 4602 }).Count -gt 0) { Add-Check 'dc-sysvol' 'dc' 'SYSVOL' 'pass' ('DFS Replication logged ' + (@($dfsr | Where-Object { $_.Id -eq 4604 -or $_.Id -eq 4602 } | Select-Object -First 1).Id) + ' after the start: SYSVOL is initialized and shared.') }
    elseif (@($dfsr | Where-Object { $_.Id -eq 4012 }).Count -gt 0) { Add-Check 'dc-sysvol' 'dc' 'SYSVOL' 'fail' 'DFS Replication logged 4012: SYSVOL stopped replicating because it was disconnected too long. The DC step (DC-Move) reports the fix.' }
    else { Add-Check 'dc-sysvol' 'dc' 'SYSVOL' 'warn' 'DFS Replication has not logged 4604 since the start yet (SYSVOL initialized from a partner). It can take several minutes.' }
    # USN rollback: 1109 after a restored start is expected; 2095 or 1113 is not.
    $ds = Get-MoveEvents 'Directory Service' @(1109, 2095, 1113, 2103) $null
    $bad = @($ds | Where-Object { $_.Id -ne 1109 })
    if ($bad.Count -gt 0) { Add-Check 'dc-usn' 'dc' 'Directory database (USN)' 'fail' ('Directory Service logged ' + ((@($bad | ForEach-Object { $_.Id }) | Select-Object -Unique) -join ', ') + ' after the start: replication is paused to protect the domain (USN rollback). Do not put the old DC back; remove this DC from the domain and promote it again.') }
    elseif (@($ds | Where-Object { $_.Id -eq 1109 }).Count -gt 0) { Add-Check 'dc-usn' 'dc' 'Directory database (USN)' 'pass' 'Directory Service logged 1109: the DC started as a restored DC with a new invocation ID, and no 2095 or 1113.' }
    else { Add-Check 'dc-usn' 'dc' 'Directory database (USN)' 'pass' 'No 2095 or 1113 (USN rollback) since the start.' }
    # dcdiag, leaving out the tests that read old events or are known to
    # fail without harm (NCSecDesc), then this start's errors only.
    $d = Invoke-Tool 'dcdiag.exe' @('/q', '/skip:NCSecDesc', '/skip:SystemLog', '/skip:DFSREvent', '/skip:KccEvent', '/skip:FrsEvent') 300
    if ($null -ne $d) {
        $failedTests = @([regex]::Matches($d, '(?i)failed test (\S+)') | ForEach-Object { $_.Groups[1].Value } | Select-Object -Unique)
        if ($failedTests.Count -eq 0) { Add-Check 'dc-dcdiag' 'dc' 'dcdiag' 'pass' 'Every dcdiag test passed (NCSecDesc and the event log tests left out; errors since the start are checked below).' }
        else { Add-Check 'dc-dcdiag' 'dc' 'dcdiag' 'fail' ('Failed: ' + ($failedTests -join ', ') + '. ' + (($d -replace '\s+', ' ').Trim() | ForEach-Object { if ($_.Length -gt 600) { $_.Substring(0, 600) + '...' } else { $_ } })) }
        if ($failedTests -contains 'RidManager') { } else { Add-Check 'dc-rid' 'dc' 'RID manager' 'pass' 'dcdiag RidManager passed.' }
    }
    $errs = @()
    foreach ($log in @('System', 'Directory Service', 'DFS Replication', 'DNS Server')) {
        $errs += @(Get-MoveEvents $log $null @(1, 2) | Where-Object { $_.Id -ne 10016 })
    }
    $expected = @(Get-ExpectedFirstStartEvents $errs $ds)
    $errs = @($errs | Where-Object { $expected -notcontains ([string]$_.LogName + '#' + [string]$_.RecordId) })
    $note = ''
    if ($expected.Count -gt 0) { $note = ' Left out as expected: ' + $script:ExpectedWhy + '.' }
    $sum = @($errs | Group-Object -Property ProviderName, Id | Sort-Object Count -Descending | Select-Object -First 6 | ForEach-Object { $_.Name + ' x' + $_.Count })
    if ($errs.Count -eq 0) { Add-Check 'dc-events' 'dc' 'Errors since the start' 'pass' ('No errors in System, Directory Service, DFS Replication or DNS Server since the start (DCOM 10016 left out).' + $note) }
    else { Add-Check 'dc-events' 'dc' 'Errors since the start' 'warn' ($errs.Count.ToString() + ' errors since the start (DCOM 10016 left out): ' + ($sum -join '; ') + '. Event Viewer on this DC has the detail.' + $note) }
}

# Windows activation: a moved server sees new hardware and may need to
# activate again. An activation with its own key (KMS, Active Directory or
# online) is tried by itself once; a key is never changed.
function Test-Activation {
    $filter = "PartialProductKey IS NOT NULL AND ApplicationID='55c92734-d682-4d71-983e-d6ec3f16059f'"
    $p = @(Get-CimInstance -ClassName SoftwareLicensingProduct -Filter $filter -ErrorAction SilentlyContinue) | Select-Object -First 1
    if (-not $p) { Add-Check 'activation' 'windows' 'Windows activation' 'warn' 'The activation state could not be read.'; return }
    $states = @{ 0 = 'unlicensed'; 1 = 'activated'; 2 = 'in its grace period'; 3 = 'in its grace period (hardware changed)'; 4 = 'in its grace period'; 5 = 'not genuine'; 6 = 'in its extended grace period' }
    if ([int]$p.LicenseStatus -eq 1) { Add-Check 'activation' 'windows' 'Windows activation' 'pass' ('Windows is activated (' + [string]$p.Name + ').'); return }
    $before = $states[[int]$p.LicenseStatus]
    try { Invoke-CimMethod -InputObject $p -MethodName Activate -ErrorAction Stop | Out-Null } catch { Write-MoveLog ('Activation was tried and refused: ' + $_.Exception.Message) }
    $p = @(Get-CimInstance -ClassName SoftwareLicensingProduct -Filter $filter -ErrorAction SilentlyContinue) | Select-Object -First 1
    if ($p -and [int]$p.LicenseStatus -eq 1) { Add-Check 'activation' 'windows' 'Windows activation' 'pass' 'Windows is activated.' ('Activated Windows with its own key (it was ' + $before + ').'); return }
    Add-Check 'activation' 'windows' 'Windows activation' 'warn' ('Windows is ' + $before + ' and activating with its own key did not work from here. Activate it in Settings (or with the KMS or volume key the old server used); the server keeps running meanwhile.')
}

# The last good backup (rule 311): Windows Server Backup, Veeam Agent or
# Acronis, read where each one shows it. A backup product with no good
# backup in the 24 hours before the move (or since) is a warning; no backup
# is ever started from here. With no backup product the row is left out.
function Get-LastBackups {
    $found = @()
    $wsb = $false
    if (Get-Service -Name wbengine -ErrorAction SilentlyContinue) {
        try {
            Import-Module WindowsServerBackup -ErrorAction Stop
            if (Get-WBPolicy -ErrorAction SilentlyContinue) { $wsb = $true }
            $sum = Get-WBSummary -ErrorAction Stop
            if ($sum -and $sum.LastSuccessfulBackupTime -and $sum.LastSuccessfulBackupTime.Year -gt 2000) { $wsb = $true; $found += [ordered]@{ product = 'Windows Server Backup'; at = [datetime]$sum.LastSuccessfulBackupTime } }
        } catch { }
        if (-not @($found | Where-Object { $_.product -eq 'Windows Server Backup' })) {
            $e = @(Get-WinEvent -FilterHashtable @{ LogName = 'Microsoft-Windows-Backup'; Id = 4 } -MaxEvents 1 -ErrorAction SilentlyContinue)
            if ($e.Count -gt 0) { $wsb = $true; $found += [ordered]@{ product = 'Windows Server Backup'; at = $e[0].TimeCreated } }
        }
        if ($wsb -and -not @($found | Where-Object { $_.product -eq 'Windows Server Backup' })) { $found += [ordered]@{ product = 'Windows Server Backup'; at = $null } }
    }
    if (Get-Service -Name VeeamEndpointBackupSvc, VeeamBackupSvc -ErrorAction SilentlyContinue) {
        $at = $null
        foreach ($log in @('Veeam Agent', 'Veeam Backup')) {
            $e = @(Get-WinEvent -FilterHashtable @{ LogName = $log; Id = 190; Level = 4 } -MaxEvents 1 -ErrorAction SilentlyContinue)
            if ($e.Count -gt 0 -and (-not $at -or $e[0].TimeCreated -gt $at)) { $at = $e[0].TimeCreated }
        }
        $found += [ordered]@{ product = 'Veeam'; at = $at }
    }
    if (Get-Service -Name MMS, AcronisAgent, 'AcrSch2Svc', 'Acronis Scheduler2 Service' -ErrorAction SilentlyContinue) {
        $at = $null
        $providers = @(Get-WinEvent -ListProvider 'Acronis*' -ErrorAction SilentlyContinue | ForEach-Object { $_.Name })
        if ($providers.Count -gt 0) {
            $e = @(Get-WinEvent -FilterHashtable @{ LogName = 'Application'; ProviderName = $providers; Level = 4 } -MaxEvents 200 -ErrorAction SilentlyContinue | Where-Object { $_.Message -match '(?i)succe|completed' } | Select-Object -First 1)
            if ($e.Count -gt 0) { $at = $e[0].TimeCreated }
        }
        $found += [ordered]@{ product = 'Acronis'; at = $at }
    }
    return $found
}

function Test-Backup($Plan) {
    $backups = @(Get-LastBackups)
    if ($backups.Count -eq 0) { return }
    $moved = Get-Date
    if ($Plan -and $Plan.preparedAt) { try { $moved = ([datetime]::Parse([string]$Plan.preparedAt)).ToLocalTime() } catch { } }
    $since = $moved.AddHours(-24)
    $good = @($backups | Where-Object { $_.at -and $_.at -ge $since } | Sort-Object { $_.at } -Descending)
    $names = (@($backups | ForEach-Object { $_.product } | Select-Object -Unique) -join ', ')
    if ($good.Count -gt 0) { Add-Check 'backup' 'backup' 'Last good backup' 'pass' ($good[0].product + ' last backed up this server successfully at ' + $good[0].at.ToString('yyyy-MM-dd h:mm tt') + '.'); return }
    $last = @($backups | Where-Object { $_.at } | Sort-Object { $_.at } -Descending) | Select-Object -First 1
    $was = 'No successful backup was found'
    if ($last) { $was = 'The last successful backup (' + $last.product + ') was at ' + $last.at.ToString('yyyy-MM-dd h:mm tt') }
    Add-Check 'backup' 'backup' 'Last good backup' 'warn' ($was + ', more than 24 hours before the move at ' + $moved.ToString('yyyy-MM-dd h:mm tt') + ' (' + $names + ' is installed). Run a backup of this server in ' + $names + ' soon; nothing was started from here.')
}

function Invoke-Checks($Plan) {
    $script:Health.checks = @(); $script:Health.fixed = @()
    foreach ($step in @(
            { Test-Clock },
            { Test-Letters },
            { Test-Identity $Plan },
            { Test-Network },
            { Test-Dns },
            { Test-Shares },
            { Test-Services $Plan },
            { Test-Activation },
            { Test-Backup $Plan },
            { Test-DomainController })) {
        try { & $step } catch { Write-MoveLog ('A check could not run: ' + $_.Exception.Message) }
    }
    $script:Health.result = 'pass'
    if (@($script:Health.checks | Where-Object { $_.result -eq 'warn' }).Count -gt 0) { $script:Health.result = 'warn' }
    if (@($script:Health.checks | Where-Object { $_.result -eq 'fail' }).Count -gt 0) { $script:Health.result = 'fail' }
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
                if ($letter -notmatch '^[A-Z]$') { continue }
                $part = Find-PlannedPartition $w
                $now = ''
                if ($part) { $now = [string]$part.DriveLetter } else { $vol = Find-PlannedVolume $w; if ($vol) { $part = $vol; $now = ([string]$vol.DriveLetter).TrimEnd(':') } }
                $state = 'missing'
                if ($part -and $now.ToUpper() -eq $letter) { $state = 'ok' } elseif ($part) { $state = 'wrong' }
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
        $script:FirstBoot = Get-BootTime
        $plan = Read-Plan
        $script:Plan = $plan
        $tries = 0
        if (Test-Path -LiteralPath $triesPath) { try { $tries = [int]([IO.File]::ReadAllText($triesPath)) } catch { } }
        $tries++
        [IO.File]::WriteAllText($triesPath, [string]$tries)
        Write-MoveLog ('After-move checks, start ' + $tries + '.')
        # The clock needs a DC, and the DC needs the address the one-time
        # fix-up puts back: wait for it (at most 5 minutes), then try for 2
        # minutes; every later pass tries again until the clock is known.
        if ((Test-PartOfDomain) -or ($plan -and $plan.timeServer)) { if (-not (Wait-Address 300)) { Write-MoveLog 'No usable address after 5 minutes; checking the clock anyway.' } }
        try { Repair-Clock $plan 4 } catch { $script:Health.clock.state = 'failed'; $script:Health.clock.message = $_.Exception.Message; Write-MoveLog ('The clock could not be checked: ' + $_.Exception.Message) }
        if ($plan -and @($plan.letters).Count -gt 0) {
            # Disks can still be arriving early in the start.
            for ($i = 0; $i -lt 6; $i++) {
                Repair-Letters $plan
                if (-not (@($script:Health.letters) | Where-Object { $_.state -eq 'missing' })) { break }
                Start-Sleep -Seconds 20
            }
        }
        if ($script:Health.lettersChanged) { Restart-Dependents $plan }
        # Every 5 minutes for up to 2 hours, until everything passes: a DC's
        # replication and SYSVOL settle a while after the start.
        $loop = [Diagnostics.Stopwatch]::StartNew()
        do {
            if (@('ok', 'fixed', 'skipped') -notcontains [string]$script:Health.clock.state) {
                try { Repair-Clock $plan 1 } catch { $script:Health.clock.state = 'failed'; $script:Health.clock.message = $_.Exception.Message }
            }
            Invoke-Checks $plan
            Write-Health
            Write-MoveLog ('Checks: ' + $script:Health.result + '. ' + (@($script:Health.checks | Where-Object { $_.result -ne 'pass' } | ForEach-Object { $_.name + ' ' + $_.result }) -join ', '))
            if ($script:Health.result -eq 'pass') { break }
            Start-Sleep -Seconds 300
        } while ($loop.Elapsed.TotalHours -lt 2)
        if ($script:Health.result -eq 'pass' -or $tries -ge 3) {
            [IO.File]::WriteAllText($donePath, (Get-Date).ToString('o'))
            $script:Health.message = 'Done.'
            if ($script:Health.result -ne 'pass') { $script:Health.message = 'Stopped after 3 starts; what is left needs a look.' }
        } else { $script:Health.message = 'Checks again at the next start.' }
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
        'Health' { $script:Plan = Read-Plan; Invoke-Checks $script:Plan; Write-Health; $result.message = 'Report written.' }
    }
} catch {
    $result.ok = $false; $result.message = $_.Exception.Message
    Write-MoveLog ($Mode + ' failed: ' + $_.Exception.Message)
}
[Console]::Out.WriteLine('MOVE-RESULT ' + (ConvertTo-Json -InputObject $result -Compress))
