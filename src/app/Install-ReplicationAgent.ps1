param(
    [Parameter(Mandatory = $true)][string]$Target,
    [Parameter(Mandatory = $true)][ValidateSet('Install', 'Uninstall', 'Receiver', 'ReceiverAnswer', 'Pair', 'Start')][string]$Mode,
    [string]$AgentPath = '',
    [string]$ReceiverFolder = '',
    [ValidateRange(1024, 65535)][int]$Port = 44390,
    [Parameter(Mandatory = $true)][string]$AgentFolder,
    [Parameter(Mandatory = $true)][string]$AgentExe,
    [string]$AppVersion = '',
    [switch]$ReplaceKeys,
    [switch]$RequireTargetKey,
    [switch]$RequireHyperV,
    [string]$AnswerFile = '',
    [switch]$InputFromStdin
)

# Installs or removes the replication agent on another Windows server from
# the console (2026-12-08, owner: "i'd like to have the remote agent push
# reinstated and hopefully in a way it won't trigger sentinel one";
# AGENTS rule 123).
# Only PowerShell remoting (WinRM, Kerberos by DNS name on a domain-joined
# computer) is used. The agent program is sent inside the remoting session
# in chunks to a staging folder protected to SYSTEM and Administrators,
# its SHA-256 is checked there and, when this copy is Authenticode signed,
# the server's copy must carry a valid signature from the same
# certificate. The server then runs the agent's own local setup
# (--agent-install, or --agent-uninstall), which copies it to Program Files
# and creates the service through that server's own service manager, so
# no administrative share, remote service manager, WMI process start,
# scheduled task, credential delegation or encoded command is used, and no
# TrustedHosts setting is changed. The staging folder is always removed.
# An agent already installed at this version or newer is not reinstalled:
# its own --agent-pair gives it a new key for this console and keeps the
# other consoles (-ReplaceKeys removes them: Stricter security, rule 372), its
# port, certificate and jobs (2026-12-08, owner: "i'd like auto detection
# of installed agents"; AGENTS rule 202). An older one is upgraded.
# The account arrives as one JSON line on standard input {"user","password"},
# never on a command line. An empty account uses this Windows account.
# The agent key goes back only on the line starting @@AGENT@@, which the
# application reads and never logs.
# Receiver mode (AGENTS rule 200) sends the same program the same way and
# runs its --receiver-service-install, which installs the disk receiver
# service on that computer. Its thumbprint, pairing code and administration
# key go back on the @@AGENT@@ line only. With -RequireHyperV (rule 706) a
# server that can't run VMs is refused before anything is sent to it.
# Start mode (2026-12-16, James: "we need a fix so that's not needed
# anymore", after a source agent stayed stopped until he reinstalled it)
# runs the installed agent's own --agent-start, which starts its service
# through that server's own service manager: it sends no program, makes no
# new key and changes nothing else, except that a service set to Manual or
# Disabled is set back to automatic. It reports the agent's last error from
# the event log and its crash log, so the console can say why it stopped.
# ReceiverAnswer mode (AGENTS rule 376) sends nothing and restarts nothing:
# the Target Service already installed there prints its certificate, pairing
# code and administration key again, for a console that lost the answer.
# -AnswerFile names a file in the console's private runtime folder. The answer
# is also written there, protected for this Windows user, so an answer that
# does not arrive on standard output is still read. The console deletes it.
# Compatible with Windows PowerShell 3.0 and later.

$ErrorActionPreference = 'Stop'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }

# Kerberos only (AGENTS rule 185): an address signs in with NTLM, which
# endpoint protection reports as pass the hash. A console outside the domain
# (a new server not joined yet) uses Kerberos too when a domain account is
# typed, so it reaches a domain server without changing TrustedHosts.
function Get-KerberosRemoting([string]$Computer, [string]$User) {
    $joined = $false
    try { $joined = [bool](Get-WmiObject -Class Win32_ComputerSystem -ErrorAction Stop).PartOfDomain } catch { }
    $bare = $Computer.Trim().Trim('[', ']')
    if ($bare -eq 'localhost' -or $bare -eq $env:COMPUTERNAME) { return @{} }
    $domainUser = ($User -match '^[^@\x5C]+\x5C[^@\x5C]+$') -or ($User -match '^[^@\x5C]+@[^@\x5C]+\.[^@\x5C]+$')
    if (-not $joined -and -not $domainUser) { return @{} }
    $parsed = $null
    if ([System.Net.IPAddress]::TryParse($bare, [ref]$parsed)) {
        throw ('Type the DNS name of ' + $Computer + ' instead of its address: Windows signs in to an address with NTLM, which endpoint protection reports as lateral movement.')
    }
    return @{ Authentication = 'Kerberos' }
}

# Get-RemotingName gives Kerberos a full DNS name from a console outside the
# domain: a short name with a user@domain account gets that domain.
function Get-RemotingName([string]$Computer, [string]$User) {
    $bare = $Computer.Trim()
    if ($bare.Contains('.')) { return $bare }
    $joined = $false
    try { $joined = [bool](Get-WmiObject -Class Win32_ComputerSystem -ErrorAction Stop).PartOfDomain } catch { }
    if ($joined) { return $bare }
    if ($User -match '^[^@\x5C]+@([^@\x5C]+\.[^@\x5C]+)$') { return ($bare + '.' + $Matches[1]) }
    return $bare
}

function Write-Line { param([string]$Text) [Console]::Out.WriteLine($Text); [Console]::Out.Flush() }
function Write-Log { param([string]$Message) Write-Line $Message }
function Write-Answer {
    param($Answer)
    $text = ConvertTo-Json -Compress -InputObject $Answer
    if ($AnswerFile) {
        try {
            $secure = New-Object System.Security.SecureString
            foreach ($character in $text.ToCharArray()) { $secure.AppendChar($character) }
            $secure.MakeReadOnly()
            [IO.File]::WriteAllText($AnswerFile, (ConvertFrom-SecureString -SecureString $secure))
        } catch { Write-Line ('The answer file was not written: ' + $_.Exception.Message) }
    }
    Write-Line ('@@AGENT@@' + $text)
}
function New-Credential {
    param([string]$User, [string]$Password)
    if (-not $User) { return $null }
    $secure = New-Object System.Security.SecureString
    foreach ($character in $Password.ToCharArray()) { $secure.AppendChar($character) }
    $secure.MakeReadOnly()
    return New-Object System.Management.Automation.PSCredential($User, $secure)
}
function Get-Sha256([string]$Path) {
    $stream = [IO.File]::OpenRead($Path)
    try { return ([BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($stream))).Replace('-', '') }
    finally { $stream.Dispose() }
}

if ($Target -notmatch '^[A-Za-z0-9][A-Za-z0-9.\-]{0,252}$') { Write-Line 'The server name is not valid.'; exit 3 }
if ($AgentFolder -notmatch '^[A-Za-z0-9 ]{1,100}$' -or $AgentExe -notmatch '^[A-Za-z0-9.\-]{1,60}\.exe$') { Write-Line 'The agent names are not valid.'; exit 3 }
if ($Mode -eq 'Receiver' -and $ReceiverFolder -and ($ReceiverFolder -notmatch '^[A-Za-z]:[\x5c][^\x00-\x1f<>"|?*]{1,240}$' -or $ReceiverFolder -match '\.\.')) { Write-Line 'The receiver folder is not valid.'; exit 3 }
if (($Mode -eq 'Install' -or $Mode -eq 'Receiver') -and (-not $AgentPath -or -not (Test-Path -LiteralPath $AgentPath -PathType Leaf))) { Write-Line 'The agent program was not found on this computer.'; exit 3 }

# Runs on the server: checks the account and makes the staging folder.
$prepare = {
    param([string]$RunId, [string]$Folder, [string]$Exe)
    $ErrorActionPreference = 'Stop'
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $admin = (New-Object Security.Principal.WindowsPrincipal($identity)).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    $run = ''
    if ($RunId -and $admin) {
        $base = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Agent-Setup'
        if (-not (Test-Path -LiteralPath $base)) {
            $security = New-Object System.Security.AccessControl.DirectorySecurity
            $security.SetAccessRuleProtection($true, $false)
            foreach ($sid in @('S-1-5-18', 'S-1-5-32-544')) {
                $owner = New-Object System.Security.Principal.SecurityIdentifier($sid)
                $security.AddAccessRule((New-Object System.Security.AccessControl.FileSystemAccessRule($owner, 'FullControl', 'ContainerInherit,ObjectInherit', 'None', 'Allow')))
            }
            $parent = Split-Path -Path $base -Parent
            if (-not (Test-Path -LiteralPath $parent)) { New-Item -ItemType Directory -Path $parent -Force | Out-Null }
            [void][System.IO.Directory]::CreateDirectory($base, $security)
        }
        $run = Join-Path $base $RunId
        if (Test-Path -LiteralPath $run) { throw 'The staging folder already exists on the server.' }
        New-Item -ItemType Directory -Path $run -Force | Out-Null
    }
    # An agent already installed here: its version, port and service state.
    $program = Join-Path (Join-Path $env:ProgramFiles $Folder) $Exe
    $existing = @{ present = $false; version = ''; port = 0; running = $false }
    if ($Folder -and (Test-Path -LiteralPath $program -PathType Leaf)) {
        $existing.present = $true
        try { $existing.version = [string](Get-Item -LiteralPath $program).VersionInfo.ProductVersion } catch { }
        try {
            $settings = Join-Path (Join-Path $env:ProgramData $Folder) 'agent.json'
            if (Test-Path -LiteralPath $settings) { $existing.port = [int](ConvertFrom-Json -InputObject ([IO.File]::ReadAllText($settings))).port }
        } catch { }
        try { $existing.running = ((Get-Service -Name 'SIMMReplicationAgent' -ErrorAction Stop).Status -eq 'Running') } catch { }
    }
    # What the Target Service itself looks for before it calls a computer a
    # Hyper-V host: the service's program and the PowerShell module.
    $hyperV = 'no'
    $system = Join-Path $env:SystemRoot 'System32'
    if (Test-Path -LiteralPath (Join-Path $system 'vmms.exe')) {
        $hyperV = 'tools'
        if (Test-Path -LiteralPath (Join-Path $system 'WindowsPowerShell\v1.0\Modules\Hyper-V')) { $hyperV = 'yes' }
    }
    return @{
        hyperV = $hyperV
        computer = [string]$env:COMPUTERNAME
        existing = $existing
        admin = [bool]$admin
        is64 = [Environment]::Is64BitOperatingSystem
        programFiles = [string]$env:ProgramFiles
        run = $run
    }
}

$append = {
    param([string]$Path, [byte[]]$Bytes)
    $stream = New-Object IO.FileStream($Path, [IO.FileMode]::Append, [IO.FileAccess]::Write, [IO.FileShare]::None)
    try { $stream.Write($Bytes, 0, $Bytes.Length) } finally { $stream.Dispose() }
}

# Checks the copy, then runs the agent's own local setup on the server.
$install = {
    param([string]$Path, [string]$Hash, [string]$Signer, [string[]]$Arguments)
    $ErrorActionPreference = 'Stop'
    $stream = [IO.File]::OpenRead($Path)
    try { $found = ([BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($stream))).Replace('-', '') }
    finally { $stream.Dispose() }
    if ($found -ne $Hash) { throw 'The agent program arrived damaged (its SHA-256 differs). Nothing was installed.' }
    if ($Signer) {
        $signature = Get-AuthenticodeSignature -FilePath $Path
        if ($signature.Status -ne 'Valid' -or -not $signature.SignerCertificate -or $signature.SignerCertificate.Thumbprint -ne $Signer) {
            throw ('The agent program''s signature does not check out on the server (' + [string]$signature.Status + '). Nothing was installed.')
        }
    }
    $folder = Split-Path -Path $Path -Parent
    $out = Join-Path $folder 'setup-output.txt'
    $err = Join-Path $folder 'setup-errors.txt'
    $process = Start-Process -FilePath $Path -ArgumentList $Arguments -NoNewWindow -Wait -PassThru -RedirectStandardOutput $out -RedirectStandardError $err
    $text = ''
    if (Test-Path -LiteralPath $out) { $text = [IO.File]::ReadAllText($out) }
    $errors = ''
    if (Test-Path -LiteralPath $err) { $errors = [IO.File]::ReadAllText($err) }
    return @{ exit = [int]$process.ExitCode; text = $text; errors = $errors }
}

# Gives the installed agent a new key with its own --agent-pair.
$pair = {
    param([string]$Folder, [string]$Exe, [string]$Run, [string[]]$Arguments)
    $ErrorActionPreference = 'Stop'
    $program = Join-Path (Join-Path $env:ProgramFiles $Folder) $Exe
    $out = Join-Path $Run 'pair-output.txt'
    $err = Join-Path $Run 'pair-errors.txt'
    $process = Start-Process -FilePath $program -ArgumentList $Arguments -NoNewWindow -Wait -PassThru -RedirectStandardOutput $out -RedirectStandardError $err
    $text = ''
    if (Test-Path -LiteralPath $out) { $text = [IO.File]::ReadAllText($out) }
    $errors = ''
    if (Test-Path -LiteralPath $err) { $errors = [IO.File]::ReadAllText($err) }
    return @{ exit = [int]$process.ExitCode; text = $text; errors = $errors }
}

# True when the installed agent is this version or newer, so pairing it is
# enough; anything that cannot be compared is reinstalled.
function Test-InstalledIsCurrent([string]$Installed, [string]$Wanted) {
    if (-not $Installed -or -not $Wanted) { return $false }
    $a = $null; $b = $null
    $installedBase = ($Installed -split '[-+ ]')[0]
    $wantedBase = ($Wanted -split '[-+ ]')[0]
    if ([Version]::TryParse($installedBase, [ref]$a) -and [Version]::TryParse($wantedBase, [ref]$b)) {
        if ($a -ne $b) { return ($a -gt $b) }
    }
    return ($Installed -eq $Wanted)
}

$uninstall = {
    param([string]$Folder, [string]$Exe)
    $ErrorActionPreference = 'Stop'
    $program = Join-Path (Join-Path $env:ProgramFiles $Folder) $Exe
    if (-not (Test-Path -LiteralPath $program)) { return @{ exit = 0; text = 'The agent is not installed.'; errors = ''; removed = $true } }
    $base = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Agent-Setup'
    if (-not (Test-Path -LiteralPath $base)) { New-Item -ItemType Directory -Path $base -Force | Out-Null }
    $out = Join-Path $base ('uninstall-' + [guid]::NewGuid().ToString('N') + '.txt')
    $process = Start-Process -FilePath $program -ArgumentList @('--agent-uninstall') -NoNewWindow -Wait -PassThru -RedirectStandardOutput $out -RedirectStandardError ($out + '.err')
    $text = ''
    if (Test-Path -LiteralPath $out) { $text = [IO.File]::ReadAllText($out) }
    if (Test-Path -LiteralPath ($out + '.err')) { $text += [IO.File]::ReadAllText($out + '.err') }
    Remove-Item -LiteralPath $out, ($out + '.err') -Force -ErrorAction SilentlyContinue
    $removed = $false
    if ($process.ExitCode -eq 0) {
        $dir = Split-Path -Path $program -Parent
        for ($attempt = 0; $attempt -lt 10 -and -not $removed; $attempt++) {
            Remove-Item -LiteralPath $dir -Recurse -Force -ErrorAction SilentlyContinue
            $removed = -not (Test-Path -LiteralPath $dir)
            if (-not $removed) { Start-Sleep -Seconds 2 }
        }
    }
    return @{ exit = [int]$process.ExitCode; text = $text; errors = ''; removed = $removed }
}

# Starts the installed agent service with the agent's own --agent-start,
# which uses that server's own service manager, and reads why it stopped.
$startAgent = {
    param([string]$Folder, [string]$Exe)
    $ErrorActionPreference = 'Stop'
    $program = Join-Path (Join-Path $env:ProgramFiles $Folder) $Exe
    $result = @{ present = $false; exit = 0; text = ''; errors = ''; reason = '' }
    if (-not (Test-Path -LiteralPath $program -PathType Leaf)) { return $result }
    $result.present = $true
    $base = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Agent-Setup'
    if (-not (Test-Path -LiteralPath $base)) { New-Item -ItemType Directory -Path $base -Force | Out-Null }
    $out = Join-Path $base ('start-' + [guid]::NewGuid().ToString('N') + '.txt')
    $process = Start-Process -FilePath $program -ArgumentList @('--agent-start') -NoNewWindow -Wait -PassThru -RedirectStandardOutput $out -RedirectStandardError ($out + '.err')
    if (Test-Path -LiteralPath $out) { $result.text = [IO.File]::ReadAllText($out) }
    if (Test-Path -LiteralPath ($out + '.err')) { $result.errors = [IO.File]::ReadAllText($out + '.err') }
    Remove-Item -LiteralPath $out, ($out + '.err') -Force -ErrorAction SilentlyContinue
    $result.exit = [int]$process.ExitCode
    $why = @()
    try {
        $entry = Get-EventLog -LogName Application -Source 'SIMM Replication Agent' -EntryType Error -Newest 1 -ErrorAction Stop
        if ($entry) { $why += ('Last agent error (' + $entry.TimeGenerated.ToString('yyyy-MM-dd HH:mm') + '): ' + [string]$entry.Message) }
    } catch { }
    try {
        $crash = Join-Path (Join-Path (Join-Path $env:ProgramData $Folder) 'Logs') 'agent-crash.log'
        if (Test-Path -LiteralPath $crash) {
            $tail = @(Get-Content -LiteralPath $crash -Tail 3 -ErrorAction Stop) -join ' '
            if ($tail) { $why += ('Crash log: ' + $tail) }
        }
    } catch { }
    $text = ($why -join ' | ')
    if ($text.Length -gt 900) { $text = $text.Substring(0, 900) }
    $result.reason = $text
    return $result
}

# Asks the installed Target Service program for its pairing details again.
$receiverAnswer = {
    param([string]$Folder, [string]$Exe)
    $ErrorActionPreference = 'Stop'
    $program = Join-Path (Join-Path $env:ProgramFiles $Folder) $Exe
    if (-not (Test-Path -LiteralPath $program -PathType Leaf)) { return @{ exit = 1; text = ''; errors = 'The Target Service is not installed.' } }
    $base = Join-Path $env:ProgramData $Folder
    $out = Join-Path $base ('answer-' + [guid]::NewGuid().ToString('N') + '.txt')
    try {
        $process = Start-Process -FilePath $program -ArgumentList @('--receiver-service-answer') -NoNewWindow -Wait -PassThru -RedirectStandardOutput $out -RedirectStandardError ($out + '.err')
        $text = ''
        if (Test-Path -LiteralPath $out) { $text = [IO.File]::ReadAllText($out) }
        $errors = ''
        if (Test-Path -LiteralPath ($out + '.err')) { $errors = [IO.File]::ReadAllText($out + '.err') }
        return @{ exit = [int]$process.ExitCode; text = $text; errors = $errors }
    }
    finally { Remove-Item -LiteralPath $out, ($out + '.err') -Force -ErrorAction SilentlyContinue }
}

$cleanup = {
    param([string]$Run)
    if ($Run -and (Test-Path -LiteralPath $Run)) { Remove-Item -LiteralPath $Run -Recurse -Force -ErrorAction SilentlyContinue }
}

function Get-ReceiverReply([string]$Text, [string]$Computer) {
    $reply = @{ ok = $true; computer = $Computer; addresses = @() }
    foreach ($row in ($Text -split "`r?`n")) {
        if ($row -match '^\s*Certificate thumbprint:\s*(\S+)\s*$') { $reply.thumbprint = $Matches[1] }
        elseif ($row -match '^\s*Target administration key:\s*([a-f0-9]{64})\s*$') { $reply.targetKey = $Matches[1] }
        elseif ($row -match '^\s*Pairing code:\s*(\S+)\s*$') { $reply.code = $Matches[1] }
        elseif ($row -match '^\s*Port:\s*(\d+)\s*$') { $reply.port = [int]$Matches[1] }
        elseif ($row -match '^\s*Folder:\s*(.+?)\s*$') { $reply.folder = $Matches[1] }
        elseif ($row -match '^\s*Address:\s*(\S+)\s*$') { $reply.addresses += $Matches[1] }
    }
    return $reply
}

$session = $null
$run = ''
$code = 0
try {
    $inputs = @{ user = ''; password = '' }
    if ($InputFromStdin) {
        $line = [Console]::In.ReadLine()
        if ($line) {
            $parsed = ConvertFrom-Json -InputObject $line
            $inputs.user = [string]$parsed.user
            $inputs.password = [string]$parsed.password
            $parsed = $null
        }
        $line = $null
    }
    $credential = New-Credential $inputs.user $inputs.password
    $label = 'this Windows account'
    $userName = ''
    if ($credential) { $label = $inputs.user; $userName = [string]$inputs.user }
    $inputs = $null

    $reach = Get-RemotingName $Target $userName
    Write-Log ($Target + ': connecting through PowerShell remoting as ' + $label + '.')
    $sessionArguments = @{ ComputerName = $reach; ErrorAction = 'Stop' }
    $kerberos = Get-KerberosRemoting $reach $userName
    foreach ($key in $kerberos.Keys) { $sessionArguments[$key] = $kerberos[$key] }
    if ($credential) { $sessionArguments['Credential'] = $credential }
    try {
        $session = New-PSSession @sessionArguments
    } catch {
        $why = $_.Exception.Message
        $joinedHere = $false
        try { $joinedHere = [bool](Get-WmiObject -Class Win32_ComputerSystem -ErrorAction Stop).PartOfDomain } catch { }
        if (-not $joinedHere -and -not $kerberos.ContainsKey('Authentication')) {
            throw ('This computer is not in a domain, so Windows can reach ' + $Target + ' only when it is allowed to sign in there. In a domain, type an account as name@your.domain (for example admin@contoso.local). Outside a domain, allow the sign-in to that server and use an administrator that it has. Windows said: ' + $why)
        }
        if (-not $joinedHere -and -not $reach.Contains('.')) {
            throw ('Type the full DNS name of ' + $Target + ' (for example ' + $Target + '.contoso.local), or type the account as name@your.domain: this computer is not in the domain, so Windows needs the full name to sign in. Windows said: ' + $why)
        }
        throw
    }

    $runId = ''
    if ($Mode -ne 'Uninstall' -and $Mode -ne 'Start' -and $Mode -ne 'ReceiverAnswer') { $runId = [guid]::NewGuid().ToString('N') }
    $info = Invoke-Command -Session $session -ScriptBlock $prepare -ArgumentList @($runId, $AgentFolder, $AgentExe) -ErrorAction Stop
    $needs = 'Installing'
    if ($Mode -eq 'Uninstall') { $needs = 'Removing' }
    if ($Mode -eq 'Start') { $needs = 'Starting' }
    if (-not $info.admin) { throw ($label + ' is not an administrator on ' + $Target + '. ' + $needs + ' the agent needs an administrator account there.') }
    if (-not $info.is64) { throw ($Target + ' runs 32-bit Windows; the agent needs 64-bit Windows.') }
    $run = [string]$info.run
    if ($RequireHyperV -and [string]$info.hyperV -eq 'no') { throw ('NOHYPERV: the Hyper-V role is not installed on ' + $Target + '.') }
    if ($RequireHyperV -and [string]$info.hyperV -eq 'tools') { throw ('NOHYPERVTOOLS: the Hyper-V module for Windows PowerShell is not installed on ' + $Target + '.') }

    if ($Mode -eq 'Uninstall') {
        Write-Log ($Target + ': removing the agent.')
        $result = Invoke-Command -Session $session -ScriptBlock $uninstall -ArgumentList @($AgentFolder, $AgentExe) -ErrorAction Stop
        if ([int]$result.exit -ne 0) { throw ('The agent was not removed: ' + ([string]$result.text).Trim()) }
        Write-Answer @{ ok = $true; removed = [bool]$result.removed; computer = [string]$info.computer }
        exit 0
    }

    if ($Mode -eq 'ReceiverAnswer') {
        Write-Log ($Target + ': asking the Target Service for its pairing details again.')
        $result = Invoke-Command -Session $session -ScriptBlock $receiverAnswer -ArgumentList @($AgentFolder, $AgentExe) -ErrorAction Stop
        if ([int]$result.exit -ne 0) { throw ('The Target Service did not give its pairing details: ' + ([string]$result.errors).Trim()) }
        $reply = Get-ReceiverReply ([string]$result.text) ([string]$info.computer)
        $result = $null
        if (-not $reply.thumbprint -or -not $reply.code -or -not $reply.targetKey) { throw 'The Target Service answered without its certificate, pairing code or administration key.' }
        Write-Answer $reply
        $reply = $null
        exit 0
    }

    if ($Mode -eq 'Start') {
        Write-Log ($Target + ': starting the agent service.')
        $result = Invoke-Command -Session $session -ScriptBlock $startAgent -ArgumentList @($AgentFolder, $AgentExe) -ErrorAction Stop
        if (-not $result.present) { throw ('The agent is not installed on ' + $Target + ', so there is nothing to start. Install the agent there again.') }
        $text = [string]$result.text
        if ([int]$result.exit -eq 2) {
            # An agent older than 3.6.2 has no --agent-start: the console
            # falls back to its install, which keeps port, certificate and jobs.
            throw ('NOSTART: the agent on ' + $Target + ' is too old to start itself.')
        }
        if ([int]$result.exit -ne 0) {
            $why = (([string]$result.errors).Trim() + ' ' + ([string]$result.reason).Trim()).Trim()
            if (-not $why) { $why = 'it ended with exit code ' + [int]$result.exit }
            throw ('The agent service on ' + $Target + ' did not stay running: ' + $why)
        }
        if ($text -match '(?m)^Start type changed: yes') { Write-Log ($Target + ': the agent service was set to start with Windows again.') }
        $started = -not ($text -match '(?m)^Was running: yes')
        if ($started -and $result.reason) { Write-Log ($Target + ': why it had stopped, as far as the server recorded: ' + [string]$result.reason) }
        Write-Answer @{ ok = $true; computer = [string]$info.computer; reach = [string]$reach; started = [bool]$started; version = [string]$info.existing.version; port = [int]$info.existing.port }
        exit 0
    }

    $found = $info.existing
    # Pair only gives the installed agent a new key and never installs,
    # stops or restarts it, so a round it runs carries on (the console's
    # own key repair, AGENTS rule 209).
    if ($Mode -eq 'Pair' -and -not ($found -and $found.present -and $found.running)) { throw ('No running agent was found on ' + $Target + ' to pair again.') }
    # Agents before 3.6.45 always keep the other consoles' keys. 3.6.45 and
    # 3.6.46 remove them when paired, unless a console is added instead.
    if ($Mode -eq 'Pair' -and $ReplaceKeys -and -not (Test-InstalledIsCurrent ([string]$found.version) '3.6.45')) { throw ('Update the agent on ' + $Target + ' first: agent ' + [string]$found.version + ' cannot remove the other consoles, which Stricter security asks for.') }
    $pairSteps = @(, @('--agent-pair'))
    $agentRemovesKeys = (Test-InstalledIsCurrent ([string]$found.version) '3.6.45') -and -not (Test-InstalledIsCurrent ([string]$found.version) '3.6.47')
    if ($ReplaceKeys -and -not $agentRemovesKeys) { $pairSteps = @(, @('--agent-pair', '--replace-keys')) }
    elseif (-not $ReplaceKeys -and $agentRemovesKeys) { $pairSteps = @(@('--agent-add-console'), @('--agent-pair')) }
    if ($Mode -eq 'Pair' -or ($Mode -eq 'Install' -and $found -and $found.present -and $found.running -and (Test-InstalledIsCurrent ([string]$found.version) $AppVersion))) {
        Write-Log ($Target + ': found the agent already installed (version ' + [string]$found.version + ', port ' + [int]$found.port + '); pairing it with this console without reinstalling.')
        $result = $null
        foreach ($step in $pairSteps) {
            $result = Invoke-Command -Session $session -ScriptBlock $pair -ArgumentList @($AgentFolder, $AgentExe, $run, [string[]]$step) -ErrorAction Stop
            if ([int]$result.exit -eq 0) { break }
        }
        if ([int]$result.exit -ne 0) {
            $why = ([string]$result.errors).Trim()
            if (-not $why) { $why = 'pairing ended with exit code ' + [int]$result.exit }
            throw ('The agent was not paired: ' + $why)
        }
        $agentKey = ''; $thumbprint = ''; $agentPort = 0
        foreach ($row in (([string]$result.text) -split "`r?`n")) {
            if ($row -match '^\s*Agent key:\s*(\S+)\s*$') { $agentKey = $Matches[1] }
            elseif ($row -match '^\s*Certificate thumbprint:\s*(\S+)\s*$') { $thumbprint = $Matches[1] }
            elseif ($row -match '^\s*Agent port:\s*(\d+)\s*$') { $agentPort = [int]$Matches[1] }
        }
        $replaced = [string]$result.text -match '(?m)^Replaced all previous keys\.'
        if ($ReplaceKeys -and -not $replaced) { throw 'The agent did not confirm that the other consoles were removed. Update it, then pair again.' }
        $result = $null
        if (-not $agentKey -or -not $thumbprint) { throw 'The agent was paired but did not report its key and certificate thumbprint.' }
        if ($replaced) { Write-Log ($Target + ': the agent has a new key for this console. Pair the other consoles again.') }
        else { Write-Log ($Target + ': the agent has a new key for this console. The other consoles keep theirs.') }
        Write-Answer @{ ok = $true; key = $agentKey; thumbprint = $thumbprint; computer = [string]$info.computer; reach = [string]$reach; port = $agentPort; paired = $true; version = [string]$found.version }
        $agentKey = $null
        exit 0
    }
    if ($found -and $found.present) {
        Write-Log ($Target + ': found an agent already installed (version ' + [string]$found.version + '); updating it to ' + $AppVersion + '.')
        # Rule 346: the receiver has its own port; only an agent update keeps
        # the agent's port (the receiver could not bind it on a moved server).
        if ($Mode -ne 'Receiver' -and [int]$found.port -ge 1024 -and [int]$found.port -le 65535) { $Port = [int]$found.port }
    }

    $hash = Get-Sha256 $AgentPath
    $signer = ''
    $local = Get-AuthenticodeSignature -FilePath $AgentPath
    if ($local.Status -eq 'Valid' -and $local.SignerCertificate) { $signer = [string]$local.SignerCertificate.Thumbprint }
    $remotePath = Join-Path $run $AgentExe
    $total = (Get-Item -LiteralPath $AgentPath).Length
    Write-Log ($Target + ': sending the agent (' + [math]::Round($total / 1MB, 1) + ' MB) inside the remoting session.')
    $reader = [IO.File]::OpenRead($AgentPath)
    try {
        $buffer = New-Object byte[] (4MB)
        $sent = [long]0
        $lastShown = -1
        while (($read = $reader.Read($buffer, 0, $buffer.Length)) -gt 0) {
            $chunk = $buffer
            if ($read -lt $buffer.Length) { $chunk = New-Object byte[] $read; [Array]::Copy($buffer, $chunk, $read) }
            Invoke-Command -Session $session -ScriptBlock $append -ArgumentList @($remotePath, $chunk) -ErrorAction Stop
            $sent += $read
            $percent = [int](100 * $sent / [math]::Max(1, $total))
            if ($percent -ge $lastShown + 25) { Write-Log ($Target + ': sent ' + $percent + '%.'); $lastShown = $percent }
        }
    }
    finally { $reader.Dispose() }

    Write-Log ($Target + ': checking the copy and running the agent''s setup on the server.')
    $arguments = @('--agent-install', '--port', [string]$Port)
    if ($ReplaceKeys) { $arguments += '--replace-keys' }
    if ($Mode -eq 'Receiver') {
        $arguments = @('--receiver-service-install', '--issue-target-key', '--port', [string]$Port)
        if ($RequireTargetKey) { $arguments += '--require-target-key' }
        # Start-Process joins its arguments with spaces, so a folder with a
        # space is quoted (the folder check above refuses quote characters).
        if ($ReceiverFolder) { $arguments += @('--folder', ('"' + $ReceiverFolder + '"')) }
    }
    $result = Invoke-Command -Session $session -ScriptBlock $install -ArgumentList @($remotePath, $hash, $signer, $arguments) -ErrorAction Stop
    $text = [string]$result.text
    if ([int]$result.exit -ne 0) {
        $why = ([string]$result.errors).Trim()
        if (-not $why) { $why = 'setup ended with exit code ' + [int]$result.exit }
        if ($Mode -eq 'Receiver') { throw ('The receiver was not started: ' + $why) }
        throw ('The agent was not installed: ' + $why)
    }
    if ($Mode -eq 'Receiver') {
        $reply = Get-ReceiverReply $text ([string]$info.computer)
        $text = $null
        if ($RequireTargetKey -and -not $reply.targetKey) { throw 'The Target Service did not return its administration key. Try again.' }
        if (-not $reply.thumbprint -or -not $reply.code) { throw 'The receiver started but did not report its certificate and pairing code.' }
        Write-Log ($Target + ': the receiver service is installed and running.')
        Write-Answer $reply
        $reply = $null
        exit 0
    }
    $agentKey = ''
    $thumbprint = ''
    foreach ($row in ($text -split "`r?`n")) {
        if ($row -match '^\s*Agent key:\s*(\S+)\s*$') { $agentKey = $Matches[1] }
        elseif ($row -match '^\s*Certificate thumbprint:\s*(\S+)\s*$') { $thumbprint = $Matches[1] }
    }
    $text = $null
    if (-not $agentKey -or -not $thumbprint) { throw 'The agent setup finished but did not report its key and certificate thumbprint.' }
    Write-Log ($Target + ': the agent service is installed and running.')
    Write-Answer @{ ok = $true; key = $agentKey; thumbprint = $thumbprint; computer = [string]$info.computer; reach = [string]$reach; port = $Port }
    $agentKey = $null
}
catch {
    $message = $_.Exception.Message
    Write-Answer @{ ok = $false; error = [string]$message }
    $code = 1
}
finally {
    if ($session) {
        if ($run) { try { Invoke-Command -Session $session -ScriptBlock $cleanup -ArgumentList @($run) -ErrorAction SilentlyContinue } catch { } }
        Remove-PSSession -Session $session -ErrorAction SilentlyContinue
    }
}
exit $code
