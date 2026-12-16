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
param([ValidateSet('Startup', 'Worker', 'Authoritative', 'Health')][string]$Mode = 'Health')
$ErrorActionPreference = 'Stop'
$folder = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\DC-Move'
$healthPath = Join-Path $folder 'dc-health.json'
$logPath = Join-Path $folder 'DC-Move.log'
$donePath = Join-Path $folder 'done'
$script:Auth = [ordered]@{ wanted = $false; state = ''; message = ''; at = '' }

function Write-DcLog([string]$Text) {
    try {
        if (-not (Test-Path -LiteralPath $folder)) { New-Item -ItemType Directory -Path $folder -Force | Out-Null }
        [IO.File]::AppendAllText($logPath, (Get-Date).ToString('yyyy-MM-dd HH:mm:ss') + ' ' + $Text + "`r`n")
    } catch { }
    [Console]::Out.WriteLine($Text)
}

function Read-Options {
    $p = Join-Path $folder 'dc-move.json'
    if (Test-Path -LiteralPath $p) { try { return ([IO.File]::ReadAllText($p) | ConvertFrom-Json) } catch { } }
    return $null
}

function Get-BootTime {
    $os = Get-WmiObject -Class Win32_OperatingSystem
    return $os.ConvertToDateTime($os.LastBootUpTime)
}

function Test-IsDC { try { return ([int](Get-WmiObject -Class Win32_ComputerSystem).DomainRole -ge 4) } catch { return $false } }

function Get-DcEvents([datetime]$Since) {
    $out = @()
    foreach ($q in @(@('DFS Replication', @(4114, 4602, 4604, 4614)), @('Directory Service', @(1109, 2095, 1988)))) {
        $found = @()
        try { $found = @(Get-WinEvent -FilterHashtable @{ LogName = $q[0]; Id = $q[1]; StartTime = $Since } -ErrorAction Stop) } catch { }
        foreach ($e in $found) {
            $msg = [string]$e.Message
            if ($msg.Length -gt 1500) { $msg = $msg.Substring(0, 1500) }
            $out += [pscustomobject]@{ log = $q[0]; id = [int]$e.Id; time = $e.TimeCreated.ToUniversalTime().ToString('o'); message = $msg }
        }
    }
    return $out
}

function Test-Event([object[]]$Events, [int]$Id, [datetime]$After) {
    foreach ($e in $Events) { if ($e.id -eq $Id -and [datetime]::Parse($e.time).ToUniversalTime() -ge $After.ToUniversalTime()) { return $true } }
    return $false
}

# The SYSVOL state from the events: ready (4604/4602 after any 4614),
# waiting (4614 with nothing after) or unknown.
function Get-SysvolState([object[]]$Events) {
    $wait = [datetime]::MinValue; $ready = [datetime]::MinValue
    foreach ($e in $Events) {
        if ($e.log -ne 'DFS Replication') { continue }
        $t = [datetime]::Parse($e.time).ToUniversalTime()
        if ($e.id -eq 4614 -and $t -gt $wait) { $wait = $t }
        if (($e.id -eq 4604 -or $e.id -eq 4602) -and $t -gt $ready) { $ready = $t }
    }
    if ($ready -ne [datetime]::MinValue -and $ready -ge $wait) { return 'ready' }
    if ($wait -ne [datetime]::MinValue) { return 'waiting' }
    return 'unknown'
}

# The domain's other DCs from the directory itself (nTDSDSA objects).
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
    return , $others
}

function Invoke-Tool([string]$Name, [string[]]$Arguments) {
    $path = Join-Path $env:SystemRoot ('System32\' + $Name)
    if (-not (Test-Path -LiteralPath $path)) { return $null }
    $previous = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try { return ((& $path @Arguments 2>&1 | ForEach-Object { [string]$_ }) -join "`r`n") } finally { $ErrorActionPreference = $previous }
}

function Invoke-DfsrPoll {
    $r = Invoke-Tool 'dfsrdiag.exe' @('pollad')
    if ($null -ne $r) { Write-DcLog ('dfsrdiag pollad: ' + ($r -replace '\s+', ' ').Trim()); return }
    Write-DcLog 'dfsrdiag is not installed; restarting DFS Replication so it reads the directory now.'
    Restart-Service -Name DFSR -Force
}

function Wait-DfsrEvent([int]$Id, [datetime]$After, [int]$Seconds) {
    $until = (Get-Date).AddSeconds($Seconds)
    while ((Get-Date) -lt $until) {
        if (Test-Event (Get-DcEvents $After.AddSeconds(-5)) $Id $After) { return $true }
        Start-Sleep -Seconds 10
    }
    return $false
}

function Invoke-AuthoritativeSysvol {
    $script:Auth.wanted = $true
    $script:Auth.at = (Get-Date).ToUniversalTime().ToString('o')
    $others = Get-OtherDcs
    if (@($others).Count -gt 0) { throw ('Other domain controllers exist (' + (@($others) -join ', ') + '), so SYSVOL must sync from them, never be made authoritative here.') }
    $root = [ADSI]'LDAP://RootDSE'
    $server = [ADSI]('LDAP://' + [string]$root.serverName)
    $computer = [string]$server.serverReference
    if (-not $computer) { throw 'This DC''s computer object was not found (serverReference).' }
    $dn = 'CN=SYSVOL Subscription,CN=Domain System Volume,CN=DFSR-LocalSettings,' + $computer
    $sub = [ADSI]('LDAP://' + $dn)
    if (-not $sub.distinguishedName) { throw ('The SYSVOL subscription ' + $dn + ' was not found. SYSVOL may still replicate with FRS.') }
    Write-DcLog ('Making SYSVOL authoritative on this only DC: ' + $dn)
    $start = (Get-Date).ToUniversalTime()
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
$script:Sync = [ordered]@{ at = ''; pull = ''; push = ''; ok = $false; message = '' }
function Invoke-DcResync {
    $script:Sync.at = (Get-Date).ToUniversalTime().ToString('o')
    [void](Invoke-Tool 'ipconfig.exe' @('/registerdns'))
    $r = Invoke-Tool 'nltest.exe' @('/dsregdns')
    if ($null -ne $r) { Write-DcLog ('nltest /dsregdns: ' + ($r -replace '\s+', ' ').Trim()) }
    try { Restart-Service -Name Netlogon -Force } catch { Write-DcLog ('Netlogon could not be restarted: ' + $_.Exception.Message) }
    Start-Sleep -Seconds 15
    $pull = Invoke-Tool 'repadmin.exe' @('/syncall', $env:COMPUTERNAME, '/A', '/e', '/d')
    $push = Invoke-Tool 'repadmin.exe' @('/syncall', $env:COMPUTERNAME, '/A', '/e', '/d', '/P')
    if ($null -eq $pull) { $script:Sync.message = 'repadmin is not installed on this DC.'; Write-DcLog $script:Sync.message; return }
    $script:Sync.pull = $pull; $script:Sync.push = $push
    # Both runs end with "SyncAll terminated with no errors." when every partner synced.
    $bad = -not (([string]$pull -match '(?i)terminated with no errors') -and ([string]$push -match '(?i)terminated with no errors'))
    $script:Sync.ok = -not $bad
    if ($bad) { $script:Sync.message = 'Replication with the other DCs still reports errors; tried again in a few minutes.' } else { $script:Sync.message = 'Pulled from and pushed to every replication partner.' }
    Write-DcLog ('Replication: ' + $script:Sync.message)
}

function Write-Health([datetime]$Boot) {
    $h = [ordered]@{ at = (Get-Date).ToUniversalTime().ToString('o'); bootAt = $Boot.ToUniversalTime().ToString('o'); othersRead = $false; others = @(); othersErr = ''; events = @(); authoritative = $script:Auth; replsummary = ''; dcdiag = ''; sync = $script:Sync; restoredFlag = $false; done = (Test-Path -LiteralPath $donePath) }
    try { $h.others = @(Get-OtherDcs); $h.othersRead = $true } catch { $h.othersErr = $_.Exception.Message }
    $h.events = @(Get-DcEvents $Boot)
    $r = Invoke-Tool 'repadmin.exe' @('/replsummary')
    if ($null -ne $r) { $h.replsummary = $r }
    $d = Invoke-Tool 'dcdiag.exe' @('/test:Connectivity', '/test:Advertising', '/test:NetLogons', '/test:Services', '/test:SysVolCheck', '/test:Replications', '/test:FsmoCheck', '/test:MachineAccount', '/test:KnowsOfRoleHolders')
    if ($null -ne $d) { $h.dcdiag = $d }
    try { $h.restoredFlag = ($null -ne (Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Services\NTDS\Parameters' -Name 'Database restored from backup' -ErrorAction Stop)) } catch { }
    if (-not (Test-Path -LiteralPath $folder)) { New-Item -ItemType Directory -Path $folder -Force | Out-Null }
    $tmp = $healthPath + '.tmp'
    [IO.File]::WriteAllText($tmp, (ConvertTo-Json -InputObject $h -Depth 6), (New-Object Text.UTF8Encoding($false)))
    if (Test-Path -LiteralPath $healthPath) { Remove-Item -LiteralPath $healthPath -Force }
    Move-Item -LiteralPath $tmp -Destination $healthPath
    return $h
}

function Invoke-Worker {
    $mutex = New-Object Threading.Mutex($false, 'Global\SIMM-DcMove')
    if (-not $mutex.WaitOne(0)) { return }
    try {
        $boot = Get-BootTime
        if (-not (Test-IsDC)) { Write-DcLog 'This computer is not a domain controller; nothing to do.'; [IO.File]::WriteAllText($donePath, (Get-Date).ToString('o')); return }
        $opts = Read-Options
        $allow = $true
        if ($opts -and $null -ne $opts.authoritative) { $allow = [bool]$opts.authoritative }
        Write-DcLog ('Started after the move (boot ' + $boot.ToString('s') + '); waiting for DFS Replication to report SYSVOL.')
        # Up to 20 minutes for DFS Replication to say where SYSVOL stands.
        $state = 'unknown'
        $until = (Get-Date).AddMinutes(20)
        while ((Get-Date) -lt $until) {
            $state = Get-SysvolState (Get-DcEvents $boot)
            if ($state -eq 'ready') { break }
            # A waiting SYSVOL with a partner may still finish; give it 3 minutes before acting on an only DC.
            if ($state -eq 'waiting' -and ((Get-Date) - $boot).TotalMinutes -ge 3) { break }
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
        for ($i = 0; $i -lt 24; $i++) {
            if ($hasPartners -and -not $script:Sync.ok -and @(0, 1, 3, 6, 12) -contains $i) {
                try { Invoke-DcResync } catch { Write-DcLog ('Replication could not be started: ' + $_.Exception.Message) }
            }
            try { [void](Write-Health $boot) } catch { Write-DcLog ('The report could not be written: ' + $_.Exception.Message) }
            if ($i -lt 23) { Start-Sleep -Seconds 300 }
        }
        [IO.File]::WriteAllText($donePath, (Get-Date).ToString('o'))
        try { [void](Write-Health $boot) } catch { }
        Write-DcLog 'Done.'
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
            $state = Get-SysvolState (Get-DcEvents (Get-BootTime))
            if ($state -eq 'ready') { $script:Auth.state = 'not-needed'; $result.message = 'SYSVOL is already initialized; nothing was changed.' }
            else { Invoke-AuthoritativeSysvol; $result.message = $script:Auth.message }
            try { [void](Write-Health (Get-BootTime)) } catch { }
        }
        'Health' { [void](Write-Health (Get-BootTime)); $result.message = 'Report written.' }
    }
} catch {
    $result.ok = $false; $result.message = $_.Exception.Message
    Write-DcLog ($Mode + ' failed: ' + $_.Exception.Message)
}
[Console]::Out.WriteLine('DCMOVE-RESULT ' + (ConvertTo-Json -InputObject $result -Compress))
