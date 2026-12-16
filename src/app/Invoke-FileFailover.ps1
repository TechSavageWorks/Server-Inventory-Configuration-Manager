param(
    [Parameter(Mandatory = $true)][ValidateSet('ReadTarget', 'Probe', 'Shutdown', 'TakeAddress', 'ReleaseAddress', 'Unshare', 'ReadAlias', 'RemoveAlias')][string]$Mode,
    [Parameter(Mandatory = $true)][string]$Source,
    [string]$Target = '',
    [Parameter(Mandatory = $true)][string]$ResultPath
)

# Failover steps of a files-and-folders replication job (AGENTS.md rule
# 213), run from the computer running the application. Each mode does one
# thing and writes one JSON result:
#   ReadTarget      reads the new server's IPv4 addresses (read only).
#   Probe           says whether the old server still answers (ping, then
#                   TCP 445), read only.
#   Shutdown        asks Windows on the old server to shut down in 30 seconds
#                   (shutdown.exe inside a remoting session).
#   TakeAddress     adds the old server's address to an adapter of the new
#                   server, refused while the address answers anywhere, and
#                   waits until Windows lists it Preferred.
#   ReleaseAddress  removes exactly that address from that adapter.
#   Unshare         stops sharing only the share names this job created,
#                   and only while each still points at the job's folder;
#                   files are never removed.
#   ReadAlias       says whether the new server already has the old name as
#                   an alternate computer name (netdom /enumerate, read only).
#   RemoveAlias     removes the alternate computer name netdom added
#                   (netdom.exe on this computer, with this Windows account).
# Remote steps use only Invoke-Command over WinRM, by DNS name with Kerberos
# on a domain-joined computer. No program is copied, no service, scheduled
# task or WMI process start is created, and neither credential delegation,
# an encoded command nor a TrustedHosts change is used. Accounts arrive as
# one JSON line on standard input and are never written anywhere.

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2

function Write-Line { param([string]$Text) [Console]::Out.WriteLine($Text); [Console]::Out.Flush() }
function Write-Log { param([string]$Message) Write-Line ('{0} [INFO] {1}' -f (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'), $Message) }
function Write-Result {
    param($Value)
    $json = ConvertTo-Json -InputObject $Value -Depth 6 -Compress
    [System.IO.File]::WriteAllText($ResultPath, $json, (New-Object System.Text.UTF8Encoding($false)))
}
function New-Credential {
    param([string]$User, [string]$Password)
    if (-not $User) { return $null }
    $secure = New-Object System.Security.SecureString
    foreach ($character in $Password.ToCharArray()) { $secure.AppendChar($character) }
    $secure.MakeReadOnly()
    return New-Object System.Management.Automation.PSCredential($User, $secure)
}
function Get-KerberosRemoting([string]$Computer) {
    $joined = $false
    try { $joined = [bool](Get-WmiObject -Class Win32_ComputerSystem -ErrorAction Stop).PartOfDomain } catch { }
    $bare = $Computer.Trim().Trim('[', ']')
    if (-not $joined -or $bare -eq 'localhost' -or $bare -eq $env:COMPUTERNAME) { return @{} }
    $parsed = $null
    if ([System.Net.IPAddress]::TryParse($bare, [ref]$parsed)) {
        throw ('Type the DNS name of ' + $Computer + ' instead of its address: Windows signs in to an address with NTLM, which endpoint protection reports as lateral movement.')
    }
    return @{ Authentication = 'Kerberos' }
}

$namePattern = '^[A-Za-z0-9][A-Za-z0-9.\-]{0,252}$'

function Get-Netdom {
    $tool = Join-Path $env:SystemRoot 'System32\netdom.exe'
    if (-not (Test-Path -LiteralPath $tool)) { throw 'netdom.exe is not installed on this computer. Install it with: Install-WindowsFeature RSAT-AD-Tools' }
    return $tool
}

# Whether a computer lists a name among its alternate computer names.
function Test-AliasPresent {
    param([string]$Alias, [string]$On)
    $tool = Get-Netdom
    $names = & $tool computername $On '/enumerate:altnames' 2>&1
    if ($LASTEXITCODE -ne 0) { throw ('netdom could not list the alternate names of ' + $On + ' (exit code ' + $LASTEXITCODE + ').') }
    # A full name must match exactly; only a short name also matches that name in any domain.
    $qualified = $Alias.Contains('.')
    foreach ($line in @($names)) {
        $text = ([string]$line).Trim()
        if ($text -ieq $Alias) { return $true }
        if (-not $qualified -and $text -like ($Alias + '.*')) { return $true }
    }
    return $false
}
if ($Source -notmatch $namePattern) { throw 'The old server name is not valid.' }
if ($Target -and $Target -notmatch $namePattern) { throw 'The new server name is not valid.' }

$inputLine = [Console]::In.ReadLine()
$secrets = $null
if ($inputLine) { $secrets = ConvertFrom-Json -InputObject $inputLine }
function Get-Field { param($Object, [string]$Name) if ($Object -and $Object.PSObject.Properties[$Name]) { return $Object.$Name } return $null }
$request = Get-Field $secrets 'request'
$sourceCredential = New-Credential ([string](Get-Field $secrets 'sourceUser')) ([string](Get-Field $secrets 'sourcePassword'))
$targetCredential = New-Credential ([string](Get-Field $secrets 'targetUser')) ([string](Get-Field $secrets 'targetPassword'))

function Invoke-On {
    # Runs a script block on a computer: inside a remoting session, or here
    # when the computer is this one.
    param([string]$Computer, $Credential, [scriptblock]$Script, [object[]]$Arguments = @())
    if (-not $Computer) { return & $Script @Arguments }
    $parameters = @{ ComputerName = $Computer; ScriptBlock = $Script; ArgumentList = $Arguments; ErrorAction = 'Stop' }
    $auth = Get-KerberosRemoting $Computer
    foreach ($key in $auth.Keys) { $parameters[$key] = $auth[$key] }
    if ($Credential) { $parameters.Credential = $Credential }
    return Invoke-Command @parameters
}

function Test-Answers {
    param([string]$Address)
    $answers = $false
    try { $answers = Test-Connection -ComputerName $Address -Count 2 -Quiet -ErrorAction SilentlyContinue } catch { }
    if (-not $answers) {
        $client = New-Object System.Net.Sockets.TcpClient
        try {
            $wait = $client.BeginConnect($Address, 445, $null, $null)
            if ($wait.AsyncWaitHandle.WaitOne(3000) -and $client.Connected) { $answers = $true }
        }
        catch { }
        finally { $client.Close() }
    }
    return $answers
}

function Test-SameSubnet([string]$A, [string]$B, [int]$Prefix) {
    $x = ([System.Net.IPAddress]::Parse($A)).GetAddressBytes()
    $y = ([System.Net.IPAddress]::Parse($B)).GetAddressBytes()
    for ($i = 0; $i -lt 4; $i++) {
        $bits = [Math]::Max(0, [Math]::Min(8, $Prefix - 8 * $i))
        $mask = (0xFF -shl (8 - $bits)) -band 0xFF
        if (($x[$i] -band $mask) -ne ($y[$i] -band $mask)) { return $false }
    }
    return $true
}

$readAddresses = {
    $route = Get-NetRoute -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue | Sort-Object RouteMetric | Select-Object -First 1
    $list = @()
    foreach ($ip in @(Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue)) {
        if ($ip.IPAddress -like '127.*' -or $ip.IPAddress -like '169.254.*') { continue }
        $list += @{ address = [string]$ip.IPAddress; prefix = [int]$ip.PrefixLength; adapter = [string]$ip.InterfaceAlias; index = [int]$ip.InterfaceIndex; skipAsSource = [bool]$ip.SkipAsSource }
    }
    $main = ''
    $mainAdapter = ''
    if ($route) {
        foreach ($item in $list) { if ($item.index -eq $route.InterfaceIndex -and -not $item.skipAsSource) { $main = $item.address; $mainAdapter = $item.adapter; break } }
    }
    return @{ address = $main; adapter = $mainAdapter; addresses = $list }
}

try {
switch ($Mode) {
    'ReadTarget' {
        $answer = Invoke-On $Target $targetCredential $readAddresses
        Write-Result @{ address = [string]$answer.address; adapter = [string]$answer.adapter; addresses = @($answer.addresses) }
    }
    'Probe' {
        Write-Result @{ answers = (Test-Answers $Source) }
    }
    'Shutdown' {
        Write-Log ('Asking ' + $Source + ' to shut down.')
        Invoke-On $Source $sourceCredential {
            $tool = Join-Path $env:SystemRoot 'System32\shutdown.exe'
            & $tool /s /t 30 /d p:4:1 /c 'Failing over to the new file server.' | Out-Null
            if ($LASTEXITCODE -ne 0) { throw ('Windows on ' + $Source + ' refused to shut down (code ' + $LASTEXITCODE + ').') }
        } | Out-Null
        Write-Result @{ asked = $true }
    }
    'TakeAddress' {
        $text = [string](Get-Field $request 'address')
        if ($text -notmatch '^(\d{1,3}(\.\d{1,3}){3})/(\d{1,2})$') { throw 'The address is not valid.' }
        $address = $Matches[1]
        $prefix = [int]$Matches[3]
        $adapter = [string](Get-Field $request 'adapter')
        $current = Invoke-On $Target $targetCredential $readAddresses
        foreach ($item in @($current.addresses)) {
            if ($item.address -eq $address) { Write-Result @{ added = $false; adapter = [string]$item.adapter }; return }
        }
        if (Test-Answers $address) { throw ($address + ' still answers on the network. Shut the old server down (or take its address off it) first.') }
        if (-not $adapter) {
            # The adapter whose own address is in the old address's subnet,
            # never the default route's by itself: on a server with several
            # networks that would put the address on the wrong one.
            $matched = @()
            foreach ($item in @($current.addresses)) {
                if ($item.skipAsSource) { continue }
                if (Test-SameSubnet $address ([string]$item.address) $prefix) {
                    if ($matched -notcontains [string]$item.adapter) { $matched += [string]$item.adapter }
                }
            }
            if ($matched.Count -eq 1) { $adapter = $matched[0] }
            elseif ($matched.Count -gt 1) { throw ('More than one adapter of the new server is in the subnet of ' + $address + ' (' + ($matched -join ', ') + '). Choose the adapter for the old address.') }
            else { throw ('No adapter of the new server is in the subnet of ' + $address + '/' + $prefix + '. Choose the adapter for the old address.') }
        }
        Write-Log ('Adding ' + $address + '/' + $prefix + ' to ' + $adapter + ' on the new server.')
        $state = Invoke-On $Target $targetCredential {
            param($Address, $Prefix, $Adapter)
            # SkipAsSource keeps the new server's own address for its own
            # connections; the old address only answers for the old name.
            # New-NetIPAddress turns DHCP off on the adapter, and neither its
            # clean-up nor Undo would turn it on again, so a DHCP adapter is
            # refused before anything changes.
            $if = Get-NetIPInterface -InterfaceAlias $Adapter -AddressFamily IPv4 -ErrorAction Stop
            if ([string]$if.Dhcp -eq 'Enabled') { throw ($Adapter + ' on the new server gets its address from DHCP. Give it a static address first (or choose an adapter with one), then fail over again. Nothing was changed.') }
            New-NetIPAddress -InterfaceAlias $Adapter -IPAddress $Address -PrefixLength $Prefix -SkipAsSource $true -ErrorAction Stop | Out-Null
            $deadline = (Get-Date).AddSeconds(30)
            do {
                $ip = Get-NetIPAddress -InterfaceAlias $Adapter -IPAddress $Address -ErrorAction SilentlyContinue
                if ($ip -and [string]$ip.AddressState -eq 'Preferred') { return 'Preferred' }
                if ($ip -and [string]$ip.AddressState -eq 'Duplicate') { return 'Duplicate' }
                Start-Sleep -Seconds 1
            } while ((Get-Date) -lt $deadline)
            if ($ip) { return [string]$ip.AddressState }
            return 'Missing'
        } @($address, $prefix, $adapter)
        if ($state -eq 'Duplicate') {
            Invoke-On $Target $targetCredential { param($Address, $Adapter) Remove-NetIPAddress -InterfaceAlias $Adapter -IPAddress $Address -Confirm:$false -ErrorAction SilentlyContinue } @($address, $adapter) | Out-Null
            throw ('Windows found another computer using ' + $address + ' and took it off again. Find what uses it, then fail over again.')
        }
        if ($state -ne 'Preferred') {
            # Take it off again: Undo records the address only once this step succeeds.
            Invoke-On $Target $targetCredential { param($Address, $Adapter) Remove-NetIPAddress -InterfaceAlias $Adapter -IPAddress $Address -Confirm:$false -ErrorAction SilentlyContinue } @($address, $adapter) | Out-Null
            throw ('Windows listed ' + $address + ' as ' + $state + ' on ' + $adapter + ', so it was taken off again. Check the adapter, then fail over again.')
        }
        Write-Result @{ added = $true; adapter = $adapter }
    }
    'ReleaseAddress' {
        $text = [string](Get-Field $request 'address')
        if ($text -notmatch '^(\d{1,3}(\.\d{1,3}){3})/(\d{1,2})$') { throw 'The address is not valid.' }
        $address = $Matches[1]
        $adapter = [string](Get-Field $request 'adapter')
        Invoke-On $Target $targetCredential {
            param($Address, $Adapter)
            $ip = @(Get-NetIPAddress -AddressFamily IPv4 -ErrorAction Stop) | Where-Object { $_.IPAddress -eq $Address -and (-not $Adapter -or $_.InterfaceAlias -eq $Adapter) }
            foreach ($item in @($ip)) { Remove-NetIPAddress -InputObject $item -Confirm:$false -ErrorAction Stop }
        } @($address, $adapter) | Out-Null
        Write-Result @{ removed = $true }
    }
    'Unshare' {
        $names = @(Get-Field $request 'names')
        $paths = @(Get-Field $request 'paths')
        if ($names.Count -ne $paths.Count) { throw 'The share list is not valid.' }
        $done = Invoke-On $Target $targetCredential {
            param($Names, $Paths)
            $removed = @()
            # Read every share once and stop on any error: a failed query is
            # never taken as a share that is gone.
            $all = @(Get-SmbShare -ErrorAction Stop)
            for ($i = 0; $i -lt $Names.Count; $i++) {
                $want = [string]$Names[$i]
                $share = $all | Where-Object { $_.Name -eq $want } | Select-Object -First 1
                if (-not $share) { continue }
                if ([string]$share.Path.TrimEnd('\') -ne ([string]$Paths[$i]).TrimEnd('\')) { throw ('The share ' + $Names[$i] + ' now points at ' + $share.Path + ', not the folder this job copied. It was left as it is.') }
                Remove-SmbShare -Name ([string]$Names[$i]) -Force -ErrorAction Stop
                $removed += [string]$Names[$i]
            }
            return ,$removed
        } @($names, $paths)
        Write-Result @{ removed = @($done) }
    }
    'ReadAlias' {
        $alias = [string](Get-Field $request 'alias')
        $on = [string](Get-Field $request 'on')
        if ($alias -notmatch $namePattern -or $on -notmatch $namePattern) { throw 'The names are not valid.' }
        Write-Result @{ present = (Test-AliasPresent $alias $on) }
    }
    'RemoveAlias' {
        $alias = [string](Get-Field $request 'alias')
        $on = [string](Get-Field $request 'on')
        if ($alias -notmatch $namePattern -or $on -notmatch $namePattern) { throw 'The names are not valid.' }
        $tool = Get-Netdom
        # Read the names first: a name that is not there is reported, never
        # taken as removed by a failed call.
        if (-not (Test-AliasPresent $alias $on)) {
            Write-Result @{ absent = $true }
        }
        else {
            $output = & $tool computername $on ('/remove:' + $alias) 2>&1
            foreach ($line in @($output)) { if ([string]$line) { Write-Log ('  ' + [string]$line) } }
            if ($LASTEXITCODE -ne 0) { throw ('netdom could not remove the alternate name (exit code ' + $LASTEXITCODE + '). It needs Domain Admin rights.') }
            Write-Result @{ removed = $alias }
        }
    }
}
}
catch {
    Write-Result @{ error = [string]$_.Exception.Message }
    exit 2
}
exit 0
