# Server Inventory and Migration Manager: finish moving a domain controller
# (AGENTS.md rule 302). Prepare writes this file into a copy that is a DC,
# with dc-move.json, and a startup line of the local Group Policy runs it
# at every start until it is done.
#   Startup        starts the Worker in the background and returns at once,
#                  so it never holds up the start.
#   Worker         one at a time. Waits for DFS Replication to report SYSVOL.
#                  Only when this is the domain's only DC, the choice in
#                  dc-move.json allows it and DFS Replication waits for an
#                  initial sync no partner can give (event 4614 without 4604),
#                  it runs the authoritative SYSVOL steps below. Then it
#                  registers its DNS records again and pulls and pushes
#                  replication with every other DC (repadmin /syncall, both
#                  ways), then refreshes dc-health.json every five minutes for two hours
#                  and marks itself done.
#   Authoritative  the same SYSVOL steps now (the after-cutover fix button);
#                  refuses when another DC exists.
#   Health         writes dc-health.json once.
# The authoritative SYSVOL restore of a single DC (Microsoft's documented
# steps): msDFSR-Enabled=FALSE and msDFSR-Options=1 on this DC's SYSVOL
# subscription, a DFS Replication poll (dfsrdiag pollad, or a restart of the
# DFSR service when dfsrdiag is missing), wait for event 4114,
# msDFSR-Enabled=TRUE, another poll, wait for event 4602. Built-in tools and
# ADSI only; nothing is installed. Windows PowerShell 3.0 compatible.
# Rule 313 (DC lab run 1, 2026-12-16): every wait and every "since the
# start" is measured on a monotonic clock (a Stopwatch and the time since
# boot), never on the wall clock, because Windows Time or Complete-Move may
# step the clock by hours during this step; events are picked by record
# number after the marks Prepare read from the copy's own logs; tools that
# talk to another DC run with a time limit; and dc-health.json is written
# from the first minute on.
param([ValidateSet('Startup', 'Worker', 'Authoritative', 'Health')][string]$Mode = 'Health')
$ErrorActionPreference = 'Stop'
$folder = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\DC-Move'
$healthPath = Join-Path $folder 'dc-health.json'
$logPath = Join-Path $folder 'DC-Move.log'
$donePath = Join-Path $folder 'done'
$script:Auth = [ordered]@{ wanted = $false; state = ''; message = ''; at = '' }
$script:Watch = [Diagnostics.Stopwatch]::StartNew()
$script:FirstBoot = $null
$script:Options = $null

function Write-DcLog([string]$Text) {
    try {
        if (-not (Test-Path -LiteralPath $folder)) { New-Item -ItemType Directory -Path $folder -Force | Out-Null }
        [IO.File]::AppendAllText($logPath, (Get-Date).ToString('yyyy-MM-dd HH:mm:ss') + ' ' + $Text + "`r`n")
    } catch { }
    [Console]::Out.WriteLine($Text)
}

function Read-Options {
    if ($null -ne $script:Options) { return $script:Options }
    $p = Join-Path $folder 'dc-move.json'
    if (Test-Path -LiteralPath $p) { try { $script:Options = ([IO.File]::ReadAllText($p) | ConvertFrom-Json); return $script:Options } catch { } }
    return $null
}

# The time since this start, from the tick count (monotonic: a clock step
# does not change it). The tick count is a 32-bit millisecond count, so it
# is read as unsigned; the first start is far inside its 49 days.
function Get-Uptime {
    $t = [double][Environment]::TickCount
    if ($t -lt 0) { $t += 4294967296 }
    return [TimeSpan]::FromMilliseconds($t)
}

# The start in today's wall clock: now minus the time since boot, read
# again at every use, so it follows a clock step instead of keeping the
# boot time the wrong clock gave.
function Get-BootTime { return (Get-Date) - (Get-Uptime) }

# The earliest wall-clock time an event of this start can carry: the start
# as the clock read it when this step began and as it reads it now (a step
# between them moves it either way), minus two minutes.
function Get-EventFloor {
    $b = Get-BootTime
    if ($null -ne $script:FirstBoot -and $script:FirstBoot -lt $b) { $b = $script:FirstBoot }
    return $b.AddMinutes(-2)
}

# The last record number each log had in the copy when Prepare ran
# (dc-move.json logMarks): every later record is from after the move, at
# any clock. 0 when Prepare did not read it.
function Get-LogMark([string]$Log) {
    $o = Read-Options
    if ($o -and $o.logMarks) { $v = $o.logMarks.$Log; if ($null -ne $v) { try { return [long]$v } catch { } } }
    return [long]0
}

# The events of one log since the move: by record number after the mark,
# or, without a mark (or when the log was cleared since), by the time
# floor above.
function Get-LogEvents([string]$Log, [int[]]$Ids, [int[]]$Levels) {
    $mark = Get-LogMark $Log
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

function Test-IsDC { try { return ([int](Get-WmiObject -Class Win32_ComputerSystem).DomainRole -ge 4) } catch { return $false } }

# DFS Replication and Directory Service events since the move, each with
# its record number, which orders them within a log at any clock.
function Get-DcEvents {
    $out = @()
    foreach ($q in @(@('DFS Replication', @(4114, 4602, 4604, 4614)), @('Directory Service', @(1109, 2095, 1988, 2170, 2204)))) {
        foreach ($e in @(Get-LogEvents $q[0] $q[1] $null)) {
            $msg = [string]$e.Message
            if ($msg.Length -gt 1500) { $msg = $msg.Substring(0, 1500) }
            $out += [pscustomobject]@{ log = $q[0]; id = [int]$e.Id; record = [long]$e.RecordId; time = $e.TimeCreated.ToUniversalTime().ToString('o'); message = $msg }
        }
    }
    return $out
}

# True when the events hold Id with a record number above After (a
# record number read before the step began).
function Test-Event([object[]]$Events, [int]$Id, [long]$After) {
    foreach ($e in $Events) { if ($e.id -eq $Id -and [long]$e.record -gt $After) { return $true } }
    return $false
}

# The newest record number of a log now (0 when it cannot be read).
function Get-LastRecord([string]$Log) {
    try { return [long](Get-WinEvent -LogName $Log -MaxEvents 1 -ErrorAction Stop).RecordId } catch { return [long]0 }
}

# The SYSVOL state from the events: ready (4604/4602 after any 4614),
# waiting (4614 with nothing after) or unknown. "After" is by record
# number, never by time (rule 313: a clock step put 4604 "before" 4614).
function Get-SysvolState([object[]]$Events) {
    $wait = [long]-1; $ready = [long]-1
    foreach ($e in $Events) {
        if ($e.log -ne 'DFS Replication') { continue }
        $r = [long]$e.record
        if ($e.id -eq 4614 -and $r -gt $wait) { $wait = $r }
        if (($e.id -eq 4604 -or $e.id -eq 4602) -and $r -gt $ready) { $ready = $r }
    }
    if ($ready -ge 0 -and $ready -gt $wait) { return 'ready' }
    if ($wait -ge 0) { return 'waiting' }
    return 'unknown'
}

# The domain's other DCs from the directory itself (nTDSDSA objects), one
# name per output object: every caller wraps the call in @(), so none sees a
# list nested in a list (rule 358; lab run 3 read [["NEWDC2"]] and a sole DC
# counted one other DC).
function Get-OtherDcs {
    $root = [ADSI]'LDAP://RootDSE'
    $config = [string]$root.configurationNamingContext
    $me = [string]$root.dsServiceName
    if (-not $config -or -not $me) { throw 'The directory did not answer (RootDSE).' }
    $searcher = New-Object DirectoryServices.DirectorySearcher(([ADSI]('LDAP://CN=Sites,' + $config)), '(objectClass=nTDSDSA)')
    $searcher.PageSize = 200
    [void]$searcher.PropertiesToLoad.Add('distinguishedName')
    $others = @()
    foreach ($r in $searcher.FindAll()) {
        $dn = [string]$r.Properties['distinguishedname'][0]
        if ($dn -ine $me) { $others += (($dn -split ',')[1] -replace '^CN=', '') }
    }
    return $others
}

# A built-in tool's output, or $null when it is not installed. With
# TimeoutSeconds the tool is stopped when it runs longer (rule 313:
# repadmin /syncall waited 8 minutes for a partner that was off) and the
# output ends with "SIMM-TIMEOUT"; $script:LastExit has its exit code.
$script:LastExit = $null
function Invoke-Tool([string]$Name, [string[]]$Arguments, [int]$TimeoutSeconds = 0) {
    $path = Join-Path $env:SystemRoot ('System32\' + $Name)
    $script:LastExit = $null
    if (-not (Test-Path -LiteralPath $path)) { return $null }
    if ($TimeoutSeconds -le 0) {
        $previous = $ErrorActionPreference
        $ErrorActionPreference = 'Continue'
        try { $t = ((& $path @Arguments 2>&1 | ForEach-Object { [string]$_ }) -join "`r`n"); $script:LastExit = $LASTEXITCODE; return $t } finally { $ErrorActionPreference = $previous }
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
        $script:LastExit = $p.ExitCode
        return ([string]$out.Result + [string]$err.Result).TrimEnd()
    } finally { $p.Dispose() }
}

function Invoke-DfsrPoll {
    $r = Invoke-Tool 'dfsrdiag.exe' @('pollad')
    if ($null -ne $r) { Write-DcLog ('dfsrdiag pollad: ' + ($r -replace '\s+', ' ').Trim()); return }
    Write-DcLog 'dfsrdiag is not installed; restarting DFS Replication so it reads the directory now.'
    Restart-Service -Name DFSR -Force
}

function Wait-DfsrEvent([int]$Id, [long]$After, [int]$Seconds) {
    $w = [Diagnostics.Stopwatch]::StartNew()
    while ($w.Elapsed.TotalSeconds -lt $Seconds) {
        if (Test-Event (Get-DcEvents) $Id $After) { return $true }
        Start-Sleep -Seconds 10
    }
    return $false
}

function Invoke-AuthoritativeSysvol {
    $script:Auth.wanted = $true
    $script:Auth.at = (Get-Date).ToUniversalTime().ToString('o')
    $others = @(Get-OtherDcs)
    if ($others.Count -gt 0) { throw ('Other domain controllers exist (' + ($others -join ', ') + '), so SYSVOL must sync from them, never be made authoritative here.') }
    $root = [ADSI]'LDAP://RootDSE'
    $server = [ADSI]('LDAP://' + [string]$root.serverName)
    $computer = [string]$server.serverReference
    if (-not $computer) { throw 'This DC''s computer object was not found (serverReference).' }
    $dn = 'CN=SYSVOL Subscription,CN=Domain System Volume,CN=DFSR-LocalSettings,' + $computer
    $sub = [ADSI]('LDAP://' + $dn)
    if (-not $sub.distinguishedName) { throw ('The SYSVOL subscription ' + $dn + ' was not found. SYSVOL may still replicate with FRS.') }
    Write-DcLog ('Making SYSVOL authoritative on this only DC: ' + $dn)
    $start = Get-LastRecord 'DFS Replication'
    $sub.Put('msDFSR-Enabled', $false)
    $sub.Put('msDFSR-Options', 1)
    $sub.SetInfo()
    Write-DcLog 'Set msDFSR-Enabled=FALSE and msDFSR-Options=1.'
    Invoke-DfsrPoll
    if (-not (Wait-DfsrEvent 4114 $start 300)) { Write-DcLog 'DFS Replication did not log 4114 within 5 minutes; going on.' }
    $sub = [ADSI]('LDAP://' + $dn)
    $sub.Put('msDFSR-Enabled', $true)
    $sub.SetInfo()
    Write-DcLog 'Set msDFSR-Enabled=TRUE.'
    Invoke-DfsrPoll
    if (Wait-DfsrEvent 4602 $start 600) {
        $script:Auth.state = 'done'; $script:Auth.message = 'DFS Replication logged 4602: SYSVOL is authoritative and shared.'
    } else {
        throw 'DFS Replication did not log 4602 within 10 minutes. Check its event log on this DC.'
    }
    Write-DcLog $script:Auth.message
}

# Replication with the other DCs, both ways (PCRODBROCNEW, 2026-12-16:
# inbound from PCRODAPP1 showed 8524, a DNS lookup failure, and
# repadmin /syncall /AdeP only pushes). This DC registers its DNS records
# and DC locator records again first, so its partners find it at its new
# address, then pulls from every partner (no /P) and pushes to them (/P).
$script:Sync = [ordered]@{ at = ''; pull = ''; push = ''; ok = $false; partitions = 0; failed = @(); tries = 0; message = '' }
# The longest one repadmin /syncall may run; a partner that is off makes it
# wait for the RPC time-outs of every naming context.
$script:SyncSeconds = 180
function Invoke-DcResync {
    $script:Sync.at = (Get-Date).ToUniversalTime().ToString('o')
    $script:Sync.tries++
    [void](Invoke-Tool 'ipconfig.exe' @('/registerdns'))
    $r = Invoke-Tool 'nltest.exe' @('/dsregdns') 120
    if ($null -ne $r) { Write-DcLog ('nltest /dsregdns: ' + ($r -replace '\s+', ' ').Trim()) }
    try { Restart-Service -Name Netlogon -Force } catch { Write-DcLog ('Netlogon could not be restarted: ' + $_.Exception.Message) }
    Start-Sleep -Seconds 15
    $pull = Invoke-Tool 'repadmin.exe' @('/syncall', $env:COMPUTERNAME, '/A', '/e', '/d') $script:SyncSeconds
    $pullExit = $script:LastExit
    $push = Invoke-Tool 'repadmin.exe' @('/syncall', $env:COMPUTERNAME, '/A', '/e', '/d', '/P') $script:SyncSeconds
    $pushExit = $script:LastExit
    if ($null -eq $pull) { $script:Sync.message = 'repadmin is not installed on this DC.'; Write-DcLog $script:Sync.message; return }
    $script:Sync.pull = $pull; $script:Sync.push = $push
    # Every naming context of both runs must report "terminated with no
    # errors" (rule 313: one partition's success passed the old test).
    $a = Test-SyncAllOutput $pull $pullExit
    $b = Test-SyncAllOutput $push $pushExit
    $script:Sync.ok = ($a.ok -and $b.ok)
    $script:Sync.partitions = $a.partitions
    $script:Sync.failed = @(@($a.failed | ForEach-Object { 'pull ' + $_ }) + @($b.failed | ForEach-Object { 'push ' + $_ }))
    if ($script:Sync.ok) { $script:Sync.message = 'Pulled from and pushed to every replication partner, all ' + $a.partitions + ' naming contexts.' }
    else { $script:Sync.message = 'Replication with the other DCs still reports errors (' + ((@($script:Sync.failed) | Select-Object -First 6) -join '; ') + '); tried again on the schedule.' }
    Write-DcLog ('Replication: ' + $script:Sync.message)
}

# One repadmin /syncall /A run's result: ok only when it lists at least
# one naming context, every naming context ends with "terminated with no
# errors" and none reports an error, it was not stopped for taking too
# long, and its exit code (when known) is 0.
function Test-SyncAllOutput([string]$Text, $ExitCode) {
    $r = [ordered]@{ ok = $false; partitions = 0; failed = @() }
    if (-not $Text) { $r.failed = @('no output'); return [pscustomobject]$r }
    if ($Text -match 'SIMM-TIMEOUT') { $r.failed += 'stopped after the time limit' }
    $parts = [regex]::Split($Text, '(?im)^\s*Syncing partition:\s*')
    for ($i = 1; $i -lt $parts.Count; $i++) {
        $name = ($parts[$i] -split "`r?`n")[0].Trim()
        $r.partitions++
        $good = ($parts[$i] -match '(?i)terminated with no errors') -and ($parts[$i] -notmatch '(?i)reported the following errors|Error issuing replication|SIMM-TIMEOUT')
        if (-not $good) { $code = ''; if ($parts[$i] -match '(?i)Error issuing replication:\s*(\d+)') { $code = ' (' + $Matches[1] + ')' }; $r.failed += ($name + $code) }
    }
    if ($r.partitions -eq 0) { $r.failed += ('no naming context listed: ' + ((($Text -replace '\s+', ' ').Trim()) | ForEach-Object { if ($_.Length -gt 200) { $_.Substring(0, 200) } else { $_ } })) }
    if ($null -ne $ExitCode -and [int]$ExitCode -ne 0 -and @($r.failed).Count -eq 0) { $r.failed += ('exit code ' + $ExitCode) }
    $r.ok = ($r.partitions -gt 0 -and @($r.failed).Count -eq 0)
    return [pscustomobject]$r
}

function Write-Health {
    $h = [ordered]@{ at = (Get-Date).ToUniversalTime().ToString('o'); bootAt = (Get-BootTime).ToUniversalTime().ToString('o'); uptimeMinutes = [Math]::Round((Get-Uptime).TotalMinutes, 1); stepMinutes = [Math]::Round($script:Watch.Elapsed.TotalMinutes, 1); stage = $script:Stage; othersRead = $false; others = @(); othersErr = ''; events = @(); authoritative = $script:Auth; replsummary = ''; dcdiag = ''; sync = $script:Sync; restoredFlag = $false; done = (Test-Path -LiteralPath $donePath) }
    try { $h.others = @(Get-OtherDcs); $h.othersRead = $true } catch { $h.othersErr = $_.Exception.Message }
    $h.events = @(Get-DcEvents)
    $r = Invoke-Tool 'repadmin.exe' @('/replsummary') 180
    if ($null -ne $r) { $h.replsummary = $r }
    $d = Invoke-Tool 'dcdiag.exe' @('/test:Connectivity', '/test:Advertising', '/test:NetLogons', '/test:Services', '/test:SysVolCheck', '/test:Replications', '/test:FsmoCheck', '/test:MachineAccount', '/test:KnowsOfRoleHolders') 300
    if ($null -ne $d) { $h.dcdiag = $d }
    try { $h.restoredFlag = ($null -ne (Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Services\NTDS\Parameters' -Name 'Database restored from backup' -ErrorAction Stop)) } catch { }
    if (-not (Test-Path -LiteralPath $folder)) { New-Item -ItemType Directory -Path $folder -Force | Out-Null }
    $tmp = $healthPath + '.tmp'
    [IO.File]::WriteAllText($tmp, (ConvertTo-Json -InputObject $h -Depth 6), (New-Object Text.UTF8Encoding($false)))
    if (Test-Path -LiteralPath $healthPath) { Remove-Item -LiteralPath $healthPath -Force }
    Move-Item -LiteralPath $tmp -Destination $healthPath
    return $h
}

function Write-HealthSafe { try { [void](Write-Health) } catch { Write-DcLog ('The report could not be written: ' + $_.Exception.Message) } }

# The resync tries, in minutes after the SYSVOL wait (rule 308), on the
# monotonic clock.
$script:SyncDue = @(0, 5, 15, 30, 60)
$script:Stage = 'starting'

function Invoke-Worker {
    $mutex = New-Object Threading.Mutex($false, 'Global\SIMM-DcMove')
    if (-not $mutex.WaitOne(0)) { return }
    try {
        $script:FirstBoot = Get-BootTime
        if (-not (Test-IsDC)) { Write-DcLog 'This computer is not a domain controller; nothing to do.'; [IO.File]::WriteAllText($donePath, (Get-Date).ToString('o')); return }
        $opts = Read-Options
        $allow = $true
        if ($opts -and $null -ne $opts.authoritative) { $allow = [bool]$opts.authoritative }
        Write-DcLog ('Started after the move (' + [Math]::Round((Get-Uptime).TotalMinutes, 1) + ' minutes after the start); waiting for DFS Replication to report SYSVOL.')
        $script:Stage = 'sysvol-wait'
        Write-HealthSafe
        # Up to 20 minutes (monotonic) for DFS Replication to say where
        # SYSVOL stands; the report is written every 2 minutes meanwhile.
        $state = 'unknown'
        $wait = [Diagnostics.Stopwatch]::StartNew()
        $lastReport = $wait.Elapsed
        while ($wait.Elapsed.TotalMinutes -lt 20) {
            $state = Get-SysvolState (Get-DcEvents)
            if ($state -eq 'ready') { break }
            # A waiting SYSVOL with a partner may still finish; give it 3 minutes after the start before acting on an only DC.
            if ($state -eq 'waiting' -and (Get-Uptime).TotalMinutes -ge 3) { break }
            if (($wait.Elapsed - $lastReport).TotalMinutes -ge 2) { Write-HealthSafe; $lastReport = $wait.Elapsed }
            Start-Sleep -Seconds 30
        }
        Write-DcLog ('SYSVOL: ' + $state + '.')
        if ($state -eq 'waiting') {
            $others = $null
            try { $others = @(Get-OtherDcs) } catch { Write-DcLog ('The other DCs could not be read: ' + $_.Exception.Message + '. SYSVOL is left alone.') }
            if ($null -ne $others -and $others.Count -eq 0) {
                if ($allow) {
                    try { Invoke-AuthoritativeSysvol } catch { $script:Auth.state = 'failed'; $script:Auth.message = $_.Exception.Message; Write-DcLog ('Making SYSVOL authoritative failed: ' + $_.Exception.Message) }
                } else { $script:Auth.state = 'skipped'; $script:Auth.message = 'Turned off in the cutover readiness.'; Write-DcLog 'Only DC with SYSVOL waiting, but the authoritative step was turned off.' }
            } elseif ($null -ne $others) { $script:Auth.state = 'not-needed'; $script:Auth.message = 'Other DCs exist (' + ($others -join ', ') + '); SYSVOL syncs from them.' }
        } elseif ($state -eq 'ready') { $script:Auth.state = 'not-needed'; $script:Auth.message = 'SYSVOL was already initialized.' }
        $hasPartners = $false
        try { $hasPartners = (@(Get-OtherDcs).Count -gt 0) } catch { }
        # Every 5 minutes for two hours on the monotonic clock: a resync at
        # each due time until one succeeds, and the report.
        $script:Stage = 'reporting'
        $loop = [Diagnostics.Stopwatch]::StartNew()
        $next = 0
        for ($i = 0; $i -lt 24; $i++) {
            if ($hasPartners -and -not $script:Sync.ok -and $next -lt $script:SyncDue.Count -and $loop.Elapsed.TotalMinutes -ge $script:SyncDue[$next]) {
                while ($next -lt $script:SyncDue.Count -and $loop.Elapsed.TotalMinutes -ge $script:SyncDue[$next]) { $next++ }
                try { Invoke-DcResync } catch { Write-DcLog ('Replication could not be started: ' + $_.Exception.Message) }
            }
            Write-HealthSafe
            if ($i -lt 23) {
                $sleep = (($i + 1) * 300) - $loop.Elapsed.TotalSeconds
                if ($sleep -gt 0) { Start-Sleep -Seconds ([int][Math]::Ceiling($sleep)) }
            }
        }
        [IO.File]::WriteAllText($donePath, (Get-Date).ToString('o'))
        $script:Stage = 'done'
        Write-HealthSafe
        Write-DcLog 'Done.'
    } catch {
        Write-DcLog ('The DC step stopped: ' + $_.Exception.Message)
        $script:Stage = 'stopped: ' + $_.Exception.Message
        Write-HealthSafe
        throw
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
        'Authoritative' {
            if (-not (Test-IsDC)) { throw 'This computer is not a domain controller.' }
            $state = Get-SysvolState (Get-DcEvents)
            if ($state -eq 'ready') { $script:Auth.state = 'not-needed'; $result.message = 'SYSVOL is already initialized; nothing was changed.' }
            else { Invoke-AuthoritativeSysvol; $result.message = $script:Auth.message }
            Write-HealthSafe
        }
        'Health' { [void](Write-Health); $result.message = 'Report written.' }
    }
} catch {
    $result.ok = $false; $result.message = $_.Exception.Message
    Write-DcLog ($Mode + ' failed: ' + $_.Exception.Message)
}
[Console]::Out.WriteLine('DCMOVE-RESULT ' + (ConvertTo-Json -InputObject $result -Compress))
