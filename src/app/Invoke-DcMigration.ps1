param(
    [Parameter(Mandatory = $true)][ValidateSet('ReadOld', 'ReadNew', 'Step', 'Rollback')][string]$Mode,
    [Parameter(Mandatory = $true)][string]$ResultPath
)

# Domain controller migration engine (dcmig_windows.go). It builds a new
# domain controller beside an old one, moves the FSMO roles, repoints DNS
# and DHCP, demotes the old DC and moves its IP address, from the computer
# running Server Inventory and Migration Manager.
#
# Everything arrives as one JSON line on standard input (never a command
# line or a file): the server names, the settings and the accounts (the
# Domain Admin account, the Directory Services Restore Mode password, the
# old server's new local Administrator password and, for joining a
# workgroup server, its local account). Passwords are never logged.
#
# Every server is reached with Invoke-Command over WinRM and runs only the
# in-box AD DS deployment, ActiveDirectory, DnsServer, DhcpServer and
# networking cmdlets, dcdiag, repadmin and w32tm. Promotion, role moves and
# demotion pass the typed account to the cmdlet's own -Credential, so no
# credential delegation (CredSSP) is ever needed. Restarts use
# shutdown.exe sent over WinRM, watched over WinRM. Nothing is copied to or
# installed on any server, and no service, task, WMI process start or
# encoded command is used. A domain controller is never copied or cloned.
# Windows PowerShell 3.0 or later.
#
# A new forest (rule 326) is created the same way on a workgroup server,
# signed in with its built-in Administrator: Install-ADDSForest runs on it
# through Invoke-Command, and once it restarts the same account is the new
# domain's Administrator (NETBIOS\name, same password). A workgroup server
# takes only NTLM, which WinRM allows only for computers in this computer's
# TrustedHosts list: when WinRM refuses for that reason, exactly that one
# name is added for this run and removed again when it ends; every other
# entry stays as it was.

$ErrorActionPreference = 'Stop'
try { [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false) } catch { }

function Write-Line { param([string]$Text) [Console]::Out.WriteLine($Text); [Console]::Out.Flush() }
function Write-Log { param([string]$Message) Write-Line ('{0} [INFO] {1}' -f (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'), $Message) }
function Write-Result {
    param($Value)
    $json = ConvertTo-Json -InputObject $Value -Depth 10 -Compress
    [IO.File]::WriteAllText($ResultPath, $json, (New-Object System.Text.UTF8Encoding($false)))
}

function New-Credential {
    param([string]$User, [string]$Password)
    $secure = New-Object System.Security.SecureString
    foreach ($c in $Password.ToCharArray()) { $secure.AppendChar($c) }
    $secure.MakeReadOnly()
    return New-Object System.Management.Automation.PSCredential($User, $secure)
}

function New-Secure {
    param([string]$Text)
    $secure = New-Object System.Security.SecureString
    foreach ($c in $Text.ToCharArray()) { $secure.AppendChar($c) }
    $secure.MakeReadOnly()
    return $secure
}

# Shared by the remote blocks: the computer's IPv4 adapters, read through
# WMI so Windows Server 2008 R2 answers too.
$addressReader = @'
function Get-SimmAddresses {
    $out = New-Object System.Collections.ArrayList
    foreach ($a in @(Get-WmiObject -Class Win32_NetworkAdapterConfiguration -Filter 'IPEnabled=TRUE')) {
        $ips = @($a.IPAddress); $masks = @($a.IPSubnet)
        for ($i = 0; $i -lt $ips.Count; $i++) {
            if ([string]$ips[$i] -notmatch '^\d+\.\d+\.\d+\.\d+$') { continue }
            $prefix = 0
            try {
                foreach ($octet in ([string]$masks[$i]).Split('.')) { $prefix += ([Convert]::ToString([int]$octet, 2) -replace '0', '').Length }
            } catch { }
            $gateway = ''
            foreach ($g in @($a.DefaultIPGateway)) { if ([string]$g -match '^\d+\.\d+\.\d+\.\d+$') { $gateway = [string]$g; break } }
            [void]$out.Add(@{ interface = [string]$a.Description; index = [int]$a.InterfaceIndex; address = [string]$ips[$i]; prefix = $prefix; gateway = $gateway; dns = @($a.DNSServerSearchOrder | ForEach-Object { [string]$_ }); dhcp = [bool]$a.DHCPEnabled })
        }
    }
    return @($out)
}
function Get-SimmReg {
    param([string]$Path, [string]$Name)
    try { $item = Get-ItemProperty -LiteralPath $Path -Name $Name -ErrorAction Stop; return $item.$Name } catch { return $null }
}
function Invoke-SimmNative {
    param([string]$File, [string[]]$Arguments)
    $previous = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try { return @(& $File @Arguments 2>&1 | ForEach-Object { [string]$_ }) }
    finally { $ErrorActionPreference = $previous }
}
# The directory partitions this DC must hold (domain, configuration, schema,
# every application partition that lists it as a replica, such as
# DomainDnsZones and ForestDnsZones, and any in $Also) that have not yet had
# one successful inbound replication. A partition that has never replicated
# here is not instantiated, so demoting the old DC fails with "The naming
# context could not be found" (lab 2026-12-18: the DNS partitions arrived a
# minute after the new DC verified).
function Get-SimmUnsyncedNCs {
    param([string[]]$Also)
    $root = [ADSI]'LDAP://RootDSE'
    $need = New-Object System.Collections.ArrayList
    foreach ($nc in @([string]$root.defaultNamingContext, [string]$root.configurationNamingContext, [string]$root.schemaNamingContext) + @($Also)) {
        if ($nc -and -not ($need | Where-Object { $_ -ieq $nc })) { [void]$need.Add([string]$nc) }
    }
    $me = [string]$root.dsServiceName
    if ($me) {
        $escaped = $me -replace '\\', '\5c' -replace '\(', '\28' -replace '\)', '\29' -replace '\*', '\2a'
        $searcher = New-Object System.DirectoryServices.DirectorySearcher([ADSI]('LDAP://CN=Partitions,' + [string]$root.configurationNamingContext), ('(&(objectClass=crossRef)(msDS-NC-Replica-Locations=' + $escaped + '))'))
        [void]$searcher.PropertiesToLoad.Add('nCName')
        foreach ($hit in @($searcher.FindAll())) {
            $nc = [string]($hit.Properties['ncname'] | Select-Object -First 1)
            if ($nc -and -not ($need | Where-Object { $_ -ieq $nc })) { [void]$need.Add($nc) }
        }
    }
    return @(Select-SimmUnsyncedNCs @($need) @(Invoke-SimmNative 'repadmin.exe' @('/showrepl', 'localhost', '/csv')))
}
# Of the partitions in $Need, those with no successful inbound replication in
# the lines of "repadmin /showrepl /csv".
function Select-SimmUnsyncedNCs {
    param([string[]]$Need, [string[]]$Lines)
    $rows = @(@($Lines) | Where-Object { $_ -match '^showrepl_' -and $_ -notmatch '^showrepl_COLUMNS' } | ConvertFrom-Csv -Header (0..10 | ForEach-Object { 'c' + $_ }))
    $missing = New-Object System.Collections.ArrayList
    foreach ($nc in @($Need | Where-Object { $_ })) {
        $done = @($rows | Where-Object { [string]$_.c3 -ieq $nc -and [string]$_.c9 -and [string]$_.c9 -ne '0' })
        if ($done.Count -eq 0) { [void]$missing.Add($nc) }
    }
    return @($missing)
}
'@

# Reads a domain controller and the domain through it. Read only.
$readOldBlock = {
    param([string]$Helpers)
    $ErrorActionPreference = 'Stop'
    . ([ScriptBlock]::Create($Helpers))
    $cs = Get-WmiObject -Class Win32_ComputerSystem
    $os = Get-WmiObject -Class Win32_OperatingSystem
    $out = @{ name = [string]$env:COMPUTERNAME; os = [string]$os.Caption; osVersion = [string]$os.Version; addresses = @(Get-SimmAddresses) }
    if ([int]$cs.DomainRole -lt 4) { return (ConvertTo-Json -InputObject $out -Depth 6 -Compress) }
    Import-Module ActiveDirectory -ErrorAction Stop
    $dc = Get-ADDomainController -Identity $env:COMPUTERNAME -Server localhost
    $domain = Get-ADDomain -Server localhost
    $forest = Get-ADForest -Server localhost
    $out.hostName = [string]$dc.HostName
    $out.domain = [string]$domain.DNSRoot
    $out.netbios = [string]$domain.NetBIOSName
    $out.forest = [string]$forest.Name
    $out.domainMode = [string]$domain.DomainMode
    $out.forestMode = [string]$forest.ForestMode
    $out.site = [string]$dc.Site
    $out.sites = @($forest.Sites | ForEach-Object { [string]$_ })
    $out.globalCatalog = [bool]$dc.IsGlobalCatalog
    $out.readOnly = [bool]$dc.IsReadOnly
    $out.roles = @($dc.OperationMasterRoles | ForEach-Object { [string]$_ })
    $out.roleOwners = @{
        SchemaMaster = [string]$forest.SchemaMaster; DomainNamingMaster = [string]$forest.DomainNamingMaster
        PDCEmulator = [string]$domain.PDCEmulator; RIDMaster = [string]$domain.RIDMaster; InfrastructureMaster = [string]$domain.InfrastructureMaster
    }
    $out.dcs = @(Get-ADDomainController -Filter * -Server localhost | ForEach-Object {
            @{ name = [string]$_.Name; hostName = [string]$_.HostName; site = [string]$_.Site; address = [string]$_.IPv4Address; globalCatalog = [bool]$_.IsGlobalCatalog; readOnly = [bool]$_.IsReadOnly; os = [string]$_.OperatingSystem }
        })
    $features = @{}
    try { foreach ($f in @(Get-WindowsFeature)) { if ($f.Installed) { $features[[string]$f.Name] = $f } } } catch { }
    $out.dnsServer = [bool]$features['DNS']
    $out.dhcpServer = [bool]$features['DHCP']
    $skip = @('AD-Domain-Services', 'DNS', 'FileAndStorage-Services', 'File-Services')
    $out.otherRoles = @($features.Values | Where-Object { $_.FeatureType -eq 'Role' -and $skip -notcontains [string]$_.Name } | ForEach-Object { [string]$_.DisplayName })
    if ($out.dnsServer) {
        try { $out.forwarders = @((Get-DnsServerForwarder).IPAddress | Where-Object { $_ } | ForEach-Object { $_.IPAddressToString }) } catch { $out.forwarders = @() }
        try { $out.zones = @(Get-DnsServerZone | Where-Object { $_.IsDsIntegrated -and -not $_.IsAutoCreated } | ForEach-Object { [string]$_.ZoneName }) } catch { $out.zones = @() }
        # Rule 355: conditional forwarders kept in this DC's own files do
        # not reach a new DC through replication.
        try {
            $out.condForwarders = @(Get-DnsServerZone | Where-Object { [string]$_.ZoneType -eq 'Forwarder' -and -not $_.IsDsIntegrated } | ForEach-Object {
                    @{ zone = [string]$_.ZoneName; masters = @($_.MasterServers | ForEach-Object { [string]$_ }) }
                })
        }
        catch { $out.condForwarders = @() }
    }
    # Rule 355: trusts, Entra Connect sync and AD FS that depend on this DC.
    try { $out.trusts = @(Get-ADTrust -Filter * -Server localhost | ForEach-Object { @{ name = [string]$_.Name; direction = [string]$_.Direction } }) } catch { $out.trusts = @() }
    $out.syncServer = [bool](Get-Service -Name 'ADSync' -ErrorAction SilentlyContinue)
    $out.adfsServer = [bool](Get-Service -Name 'adfssrv' -ErrorAction SilentlyContinue)
    $out.ntpServer = [string](Get-SimmReg 'HKLM:\SYSTEM\CurrentControlSet\Services\W32Time\Parameters' 'NtpServer')
    $out.timeType = [string](Get-SimmReg 'HKLM:\SYSTEM\CurrentControlSet\Services\W32Time\Parameters' 'Type')
    $out.databasePath = [string](Get-SimmReg 'HKLM:\SYSTEM\CurrentControlSet\Services\NTDS\Parameters' 'DSA Working Directory')
    $out.logPath = [string](Get-SimmReg 'HKLM:\SYSTEM\CurrentControlSet\Services\NTDS\Parameters' 'Database log files path')
    $sysvol = [string](Get-SimmReg 'HKLM:\SYSTEM\CurrentControlSet\Services\Netlogon\Parameters' 'SysVol')
    if ($sysvol) { $out.sysvolPath = Split-Path -Parent $sysvol }
    # SYSVOL replication: the DFSR "Domain System Volume" group exists and
    # the FRS-to-DFSR migration (if any) has ended.
    $out.sysvol = 'FRS'
    try {
        $group = @(Get-ADObject -Server localhost -SearchBase ('CN=DFSR-GlobalSettings,CN=System,' + $domain.DistinguishedName) -Filter "objectClass -eq 'msDFSR-ReplicationGroup' -and name -eq 'Domain System Volume'")
        if ($group.Count -gt 0) {
            $settings = Get-ADObject -Server localhost -Identity ('CN=DFSR-GlobalSettings,CN=System,' + $domain.DistinguishedName) -Properties 'msDFSR-Flags'
            $flags = [int]$settings.'msDFSR-Flags'
            if ($flags -eq 0 -or $flags -eq 48) { $out.sysvol = 'DFSR' }
        }
    }
    catch { }
    try {
        $config = (Get-ADRootDSE -Server localhost).configurationNamingContext
        $out.dhcpServers = @(Get-ADObject -Server localhost -SearchBase ('CN=NetServices,CN=Services,' + $config) -Filter "objectClass -eq 'dHCPClass'" | Where-Object { $_.Name -ne 'DhcpRoot' } | ForEach-Object { [string]$_.Name })
    }
    catch { $out.dhcpServers = @() }
    return (ConvertTo-Json -InputObject $out -Depth 6 -Compress)
}

# Reads the new server. Read only.
$readNewBlock = {
    param([string]$Helpers)
    $ErrorActionPreference = 'Stop'
    . ([ScriptBlock]::Create($Helpers))
    $cs = Get-WmiObject -Class Win32_ComputerSystem
    $os = Get-WmiObject -Class Win32_OperatingSystem
    $out = @{ name = [string]$env:COMPUTERNAME; os = [string]$os.Caption; osVersion = [string]$os.Version; domainJoined = [bool]$cs.PartOfDomain; isDC = ([int]$cs.DomainRole -ge 4); addresses = @(Get-SimmAddresses) }
    if ($cs.PartOfDomain) { $out.domain = [string]$cs.Domain; $out.hostName = ([string]$env:COMPUTERNAME + '.' + [string]$cs.Domain) }
    else {
        # The built-in Administrator (RID 500), which may be renamed: the
        # only local account that becomes a new forest's Administrator.
        try {
            $admin = @(Get-WmiObject -Class Win32_UserAccount -Filter ("LocalAccount=True AND Domain='" + [string]$env:COMPUTERNAME + "'") | Where-Object { [string]$_.SID -match '^S-1-5-21-.*-500$' }) | Select-Object -First 1
            if ($admin) { $out.builtinAdmin = [string]$admin.Name }
        }
        catch { }
    }
    try {
        $out.addsInstalled = [bool](Get-WindowsFeature -Name 'AD-Domain-Services').Installed
        $out.dnsInstalled = [bool](Get-WindowsFeature -Name 'DNS').Installed
    }
    catch { }
    $pending = (Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending') -or (Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired')
    $active = [string](Get-SimmReg 'HKLM:\SYSTEM\CurrentControlSet\Control\ComputerName\ActiveComputerName' 'ComputerName')
    $wanted = [string](Get-SimmReg 'HKLM:\SYSTEM\CurrentControlSet\Control\ComputerName\ComputerName' 'ComputerName')
    if ($active -and $wanted -and $active -ne $wanted) { $pending = $true }
    $out.pendingReboot = [bool]$pending
    $drive = Get-WmiObject -Class Win32_LogicalDisk -Filter ("DeviceID='" + $env:SystemDrive + "'")
    if ($drive) { $out.freeGB = [math]::Round([double]$drive.FreeSpace / 1GB, 1) }
    return (ConvertTo-Json -InputObject $out -Depth 6 -Compress)
}

# Before the old DC is demoted: has the new DC got its own copy of every
# partition, the old DC's included? Asks for one replication of any that is
# missing, then answers with what is still missing.
$demoteGateBlock = {
    param([string]$Helpers, [string]$Old)
    $ErrorActionPreference = 'Stop'
    . ([ScriptBlock]::Create($Helpers))
    # A failed read stops the step: only a DC list read without error may say
    # that the old server is no longer a DC.
    Import-Module ActiveDirectory -ErrorAction Stop
    $short = $Old.Split('.')[0]
    $dc = @(Get-ADDomainController -Server localhost -Filter * | Where-Object { [string]$_.Name -ieq $short }) | Select-Object -First 1
    if (-not $dc) { return (ConvertTo-Json -InputObject @{ missing = @(); stillDC = $false } -Compress) }
    $also = @()
    try { $also = @(@((Get-ADObject -Server localhost -Identity $dc.NTDSSettingsObjectDN -Properties 'msDS-hasMasterNCs').'msDS-hasMasterNCs') | ForEach-Object { [string]$_ }) }
    catch { }
    $missing = @(Get-SimmUnsyncedNCs $also)
    if ($missing.Count -gt 0) {
        foreach ($nc in $missing) { Invoke-SimmNative 'repadmin.exe' @('/replicate', 'localhost', $Old, $nc) | Out-Null }
        $missing = @(Get-SimmUnsyncedNCs $also)
    }
    return (ConvertTo-Json -InputObject @{ missing = @($missing); stillDC = $true } -Compress)
}

# Is the new DC working yet? Read only.
$verifyBlock = {
    param([string]$Helpers, [bool]$Single, [string]$Domain)
    $ErrorActionPreference = 'Stop'
    . ([ScriptBlock]::Create($Helpers))
    $waiting = New-Object System.Collections.ArrayList
    $cs = Get-WmiObject -Class Win32_ComputerSystem
    if ([int]$cs.DomainRole -lt 4) { [void]$waiting.Add('Windows does not report this server as a domain controller yet') }
    if ([int](Get-SimmReg 'HKLM:\SYSTEM\CurrentControlSet\Services\Netlogon\Parameters' 'SysvolReady') -ne 1) { [void]$waiting.Add('SYSVOL is not ready (the first replication has not finished)') }
    $shares = @(Get-WmiObject -Class Win32_Share | ForEach-Object { [string]$_.Name })
    foreach ($name in @('SYSVOL', 'NETLOGON')) { if ($shares -notcontains $name) { [void]$waiting.Add('the ' + $name + ' share does not exist yet') } }
    $lines = Invoke-SimmNative 'dcdiag.exe' @('/s:' + $env:COMPUTERNAME, '/test:Advertising')
    if (-not ($lines | Where-Object { $_ -match 'passed test Advertising' })) {
        if ($lines | Where-Object { $_ -match 'failed test Advertising' }) { [void]$waiting.Add('dcdiag: the DC is not advertising yet') }
    }
    $rows = @(Invoke-SimmNative 'repadmin.exe' @('/showrepl', 'localhost', '/csv') | Where-Object { $_ -match '^showrepl_' -and $_ -notmatch '^showrepl_COLUMNS' } | ConvertFrom-Csv -Header (0..10 | ForEach-Object { 'c' + $_ }))
    $ok = 0
    foreach ($row in $rows) {
        $failures = 0
        [void][int]::TryParse([string]$row.c7, [ref]$failures)
        if ($failures -gt 0) { [void]$waiting.Add('replication from ' + [string]$row.c5 + ' of ' + [string]$row.c3 + ' is failing (' + [string]$row.c10 + ')') }
        elseif ([string]$row.c9 -and [string]$row.c9 -ne '0') { $ok++ }
    }
    if ($rows.Count -eq 0 -and -not $Single) { [void]$waiting.Add('no replication links yet') }
    if (-not $Single) {
        try { foreach ($nc in @(Get-SimmUnsyncedNCs @())) { [void]$waiting.Add('the first replication of ' + $nc + ' has not finished yet') } }
        catch { [void]$waiting.Add('the partitions this DC holds could not be read yet (' + $_.Exception.Message + ')') }
    }
    $checks = New-Object System.Collections.ArrayList
    if ($Single) {
        # The only DC of a new forest: no replication, but the domain must
        # answer and DNS must hold its zones and the DC's records.
        try {
            Import-Module ActiveDirectory -ErrorAction Stop
            $d = Get-ADDomain -Server localhost
            [void]$checks.Add('Active Directory answers for ' + [string]$d.DNSRoot + ' (' + [string]$d.NetBIOSName + '), domain level ' + [string]$d.DomainMode + '.')
        }
        catch { [void]$waiting.Add('Active Directory does not answer yet (' + $_.Exception.Message + ')') }
        try {
            $zones = @(Get-DnsServerZone | ForEach-Object { [string]$_.ZoneName })
            foreach ($z in @($Domain, ('_msdcs.' + $Domain))) { if ($zones -notcontains $z) { [void]$waiting.Add('the DNS zone ' + $z + ' does not exist yet') } }
            $srv = @(Resolve-DnsName -Name ('_ldap._tcp.dc._msdcs.' + $Domain) -Type SRV -Server 127.0.0.1 -DnsOnly -ErrorAction Stop | Where-Object { $_.Type -eq 'SRV' })
            if ($srv.Count -eq 0) { [void]$waiting.Add('the DC''s records are not in DNS yet') }
            else { [void]$checks.Add('DNS holds ' + $Domain + ' and _msdcs.' + $Domain + ', and finds the DC at ' + [string]$srv[0].NameTarget + '.') }
        }
        catch { [void]$waiting.Add('DNS does not find the domain''s DC records yet (' + $_.Exception.Message + ')') }
    }
    return (ConvertTo-Json -InputObject @{ ready = ($waiting.Count -eq 0); waiting = @($waiting); links = $rows.Count; working = $ok; checks = @($checks) } -Compress)
}

# TrustedHosts entries this run added, removed again at the end.
$script:trustedAdded = New-Object System.Collections.ArrayList

function Get-TrustedList {
    $item = Get-Item -Path WSMan:\localhost\Client\TrustedHosts -ErrorAction Stop
    return @(([string]$item.Value).Split(',') | ForEach-Object { $_.Trim() } | Where-Object { $_ })
}

# Adds one computer to TrustedHosts for this run; $false when it was
# already trusted (nothing changed).
function Add-TrustedFor {
    param([string]$Computer)
    $list = @()
    try { $list = Get-TrustedList }
    catch { throw ('This computer cannot sign in to ' + $Computer + ' with its local account, because the Windows Remote Management service is not running here (it holds the trusted computers list). Start the service WinRM on this computer, then try again.') }
    if ($list -contains '*' -or $list -contains $Computer) { return $false }
    try { Set-Item -Path WSMan:\localhost\Client\TrustedHosts -Value $Computer -Concatenate -Force -ErrorAction Stop }
    catch { throw ('This computer must add ' + $Computer + ' to its trusted computers list to sign in with a local account, and Windows refused: ' + $_.Exception.Message + ' Start Server Inventory and Migration Manager as administrator (right-click, Run as administrator), then try again.') }
    [void]$script:trustedAdded.Add($Computer)
    Write-Log ('Added ' + $Computer + ' to this computer''s WinRM trusted computers for this step; it is removed again when the step ends.')
    return $true
}

function Remove-TrustedAdded {
    if ($script:trustedAdded.Count -eq 0) { return }
    try {
        $keep = @(Get-TrustedList | Where-Object { $script:trustedAdded -notcontains $_ })
        Set-Item -Path WSMan:\localhost\Client\TrustedHosts -Value ($keep -join ',') -Force -ErrorAction Stop
        Write-Log ('Removed ' + ($script:trustedAdded -join ', ') + ' from this computer''s WinRM trusted computers again.')
    }
    catch { Write-Log ('Could not remove ' + ($script:trustedAdded -join ', ') + ' from this computer''s WinRM trusted computers: ' + $_.Exception.Message) }
    $script:trustedAdded.Clear()
}

function Test-TrustRefusal {
    param($ErrorRecord)
    $text = [string]$ErrorRecord.Exception.Message
    return ($text -match 'TrustedHosts')
}

# Invoke-Command that, when WinRM refuses only because a workgroup
# computer is not trusted, trusts that one computer for this run and tries
# once more.
function Invoke-Remote {
    param([string]$Computer, [ScriptBlock]$Block, [object[]]$Arguments, $Credential)
    $p = @{ ComputerName = $Computer; ScriptBlock = $Block; ArgumentList = $Arguments }
    if ($Credential) { $p.Credential = $Credential }
    try { return Invoke-Command @p -ErrorAction Stop }
    catch {
        if (-not $Credential -or -not (Test-TrustRefusal $_)) { throw }
        if (-not (Add-TrustedFor $Computer)) { throw }
        return Invoke-Command @p -ErrorAction Stop
    }
}

# Is the server already this forest's DC, and are the names free? Read
# only; runs on the new server, which uses the network's DNS until it is a
# DC. Returns findings (severity, code, message, action).
$forestCheckBlock = {
    param([string]$Domain, [string]$NetBIOS)
    $ErrorActionPreference = 'Stop'
    $out = New-Object System.Collections.ArrayList
    function Add-Finding([string]$Severity, [string]$Code, [string]$Message, [string]$Action) { [void]$out.Add(@{ severity = $Severity; code = $Code; message = $Message; action = $Action }) }
    $cs = Get-WmiObject -Class Win32_ComputerSystem
    if ([int]$cs.DomainRole -ge 4 -and [string]$cs.Domain -eq $Domain) {
        Add-Finding 'info' 'forest-built' ($env:COMPUTERNAME + ' is already the domain controller of ' + $Domain + '.') 'Nothing to create; the tool only checks that the domain works.'
        return (ConvertTo-Json -InputObject @($out) -Depth 4 -Compress)
    }
    $found = @()
    try { $found = @(Resolve-DnsName -Name ('_ldap._tcp.dc._msdcs.' + $Domain) -Type SRV -DnsOnly -ErrorAction Stop | Where-Object { $_.Type -eq 'SRV' }) } catch { }
    if ($found.Count -gt 0) {
        Add-Finding 'blocker' 'forest-name-used' ('A domain named ' + $Domain + ' already answers on this network (domain controller ' + [string]$found[0].NameTarget + ').') ('Choose another name, or choose Add a domain controller to a domain to add ' + $env:COMPUTERNAME + ' to it.')
    }
    else {
        $soa = @()
        try { $soa = @(Resolve-DnsName -Name $Domain -Type SOA -DnsOnly -ErrorAction Stop | Where-Object { $_.Type -eq 'SOA' -and [string]$_.Name -eq $Domain }) } catch { }
        if ($soa.Count -gt 0) {
            Add-Finding 'warning' 'forest-name-public' ('The name ' + $Domain + ' already exists in DNS (its zone is served by ' + [string]$soa[0].PrimaryServer + ').') ('If that is your own public domain, computers of the new domain will no longer find its public website and mail records unless you add them to the new DNS too. A part of it, such as ad.' + $Domain + ', avoids that.')
        }
    }
    $nb = @()
    try { $nb = @(Resolve-DnsName -Name $NetBIOS -LlmnrNetbiosOnly -ErrorAction Stop) } catch { }
    $nbUsed = $false
    if ($nb.Count -gt 0 -and $NetBIOS -ne $env:COMPUTERNAME) {
        $nbUsed = $true
        $at = @($nb | Where-Object { [string]$_.IPAddress -match '^\d+\.\d+\.\d+\.\d+$' } | ForEach-Object { [string]$_.IPAddress }) + @($nb | ForEach-Object { [string]$_.IPAddress })
        Add-Finding 'blocker' 'forest-netbios-used' ('A computer or domain named ' + $NetBIOS + ' already answers on this network (' + $at[0] + ').') 'Choose another NetBIOS name: the domain''s short name must differ from every computer and domain on the network.'
    }
    if (-not $nbUsed) {
        # A domain's NetBIOS name does not answer a name query (lab
        # 2026-12-18: LABTEST was free by that test while the domain
        # lab.example.test (LABTEST) ran). When this server's DNS servers are
        # domain controllers, ask each anonymously for its domain (RootDSE)
        # and that domain's short name (the DC locator's CLDAP ping).
        try {
            Add-Type -AssemblyName System.DirectoryServices.Protocols -ErrorAction Stop
            foreach ($ip in @(Get-DnsClientServerAddress -AddressFamily IPv4 | ForEach-Object { $_.ServerAddresses } | Where-Object { $_ -and $_ -notmatch '^127\.' } | Select-Object -Unique -First 4)) {
                $other = ''
                try {
                    $ldap = New-Object System.DirectoryServices.Protocols.LdapConnection((New-Object System.DirectoryServices.Protocols.LdapDirectoryIdentifier([string]$ip, 389)), $null, [System.DirectoryServices.Protocols.AuthType]::Anonymous)
                    $ldap.Timeout = [TimeSpan]::FromSeconds(5)
                    try { $nc = [string]($ldap.SendRequest((New-Object System.DirectoryServices.Protocols.SearchRequest('', '(objectClass=*)', 'Base', 'defaultNamingContext'))).Entries[0].Attributes['defaultNamingContext'][0]) }
                    finally { $ldap.Dispose() }
                    $other = ($nc -replace '^DC=', '') -replace ',DC=', '.'
                }
                catch { continue }
                if (-not $other) { continue }
                $previous = $ErrorActionPreference
                $ErrorActionPreference = 'Continue'
                $flat = ''
                try { foreach ($l in @(& nltest.exe ('/dsgetdc:' + $other) /RET_NETBIOS 2>&1 | ForEach-Object { [string]$_ })) { if ($l -match '^\s*Dom Name:\s*(\S+)') { $flat = $Matches[1] } } }
                finally { $ErrorActionPreference = $previous }
                if ($flat -and $flat -eq $NetBIOS) {
                    Add-Finding 'blocker' 'forest-netbios-used' ('The domain ' + $other + ' already uses the NetBIOS name ' + $NetBIOS + ' (its DC at ' + [string]$ip + ' is this server''s DNS server).') 'Choose another NetBIOS name: the domain''s short name must differ from every computer and domain on the network.'
                    break
                }
            }
        }
        catch { }
    }
    try {
        $feature = Get-WindowsFeature -Name 'AD-Domain-Services'
        if (-not $feature) { Add-Finding 'blocker' 'forest-no-feature' 'This Windows edition has no Active Directory Domain Services role.' 'Use Windows Server Standard or Datacenter.' }
    }
    catch { }
    $admin = $null
    try { $admin = @(Get-WmiObject -Class Win32_UserAccount -Filter ("LocalAccount=True AND Domain='" + [string]$env:COMPUTERNAME + "'") | Where-Object { [string]$_.SID -match '^S-1-5-21-.*-500$' }) | Select-Object -First 1 } catch { }
    if ($admin -and $admin.Disabled) {
        Add-Finding 'blocker' 'forest-admin-disabled' ('The built-in Administrator account ' + [string]$admin.Name + ' is turned off.') 'Turn it on and give it a password: it becomes the new domain''s Administrator.'
    }
    return (ConvertTo-Json -InputObject @($out) -Depth 4 -Compress)
}

function Read-Request {
    $line = [Console]::In.ReadLine()
    if (-not $line) { throw 'No request was given on standard input.' }
    return (ConvertFrom-Json -InputObject $line)
}

# Runs a block on a computer with the domain account (or this computer's
# sign-in when none was typed).
function Invoke-On {
    param([string]$Computer, [ScriptBlock]$Block, [object[]]$Arguments, $Credential)
    return Invoke-Remote $Computer $Block $Arguments $Credential
}

# Stops before the old server moves to an address that another device has.
# Asked on the old server, whose own network finds devices that ignore ping.
# Nothing answering is no proof that the address is free.
function Assert-SpareAddress {
    param([string]$Computer, [string]$Address, $Credential)
    $found = Invoke-On $Computer {
        param([string]$Ip)
        $ErrorActionPreference = 'SilentlyContinue'
        # Moved there by an earlier run of the step.
        try { if (@(Get-NetIPAddress -IPAddress $Ip -ErrorAction SilentlyContinue).Count -gt 0) { return 'own' } } catch { }
        try { if (Test-Connection -ComputerName $Ip -Count 2 -Quiet -ErrorAction SilentlyContinue) { return 'taken' } } catch { }
        try {
            $near = @(Get-NetNeighbor -IPAddress $Ip -ErrorAction SilentlyContinue | Where-Object { [string]$_.State -eq 'Reachable' })
            if ($near.Count -gt 0) { return 'taken' }
        }
        catch { }
        return 'none'
    } @($Address) $Credential
    if ([string]($found | Select-Object -Last 1) -eq 'taken') {
        throw ($Address + ' is in use: another device answers there, so ' + $Computer + ' cannot move to it. Nothing was changed by this step. Release that address or give the other device another one, then run this step again.')
    }
}

# Restarts a computer over WinRM and waits until it answers again with a
# newer boot time. Restart-Computer is never used: it sends the restart and
# watches the boot time over DCOM, which a new server's firewall blocks (lab
# 2026-12-18: "Fail to retrieve its LastBootUpTime via the WMI service ...
# The RPC server is unavailable" after joining a workgroup server; rule 43
# for the same in Build Hyper-V hosts). $After is the account that works once
# it is back (a new forest's DC answers only its domain's Administrator).
$bootReader = { [Management.ManagementDateTimeConverter]::ToDateTime([string](Get-WmiObject -Class Win32_OperatingSystem).LastBootUpTime).ToUniversalTime().Ticks }

function Restart-AndWait {
    param([string]$Computer, $Credential, [int]$Seconds, $After, [long]$Since = 0)
    if (-not $After) { $After = $Credential }
    if ($Since -gt 0) {
        # The caller already asked for the restart in its own session, and
        # $Since is the start time it read there.
        $before = $Since
        Write-Log ('Waiting for ' + $Computer + ' to restart and answer again.')
    }
    else {
        $before = [long](Invoke-Remote $Computer $bootReader @() $Credential | Select-Object -Last 1)
        Write-Log ('Restarting ' + $Computer + ' and waiting for it to answer again.')
        $code = Invoke-Remote $Computer { & shutdown.exe /r /t 5 /d p:4:2 /c 'Server Inventory and Migration Manager: domain controller step' 2>&1 | Out-Null; $LASTEXITCODE } @() $Credential
        if ([int]($code | Select-Object -Last 1) -ne 0) { throw ('The restart of ' + $Computer + ' was refused: shutdown.exe answered ' + [string]($code | Select-Object -Last 1) + '. Restart it yourself, then run this step again.') }
    }
    $started = Get-Date
    $deadline = $started.AddSeconds($Seconds)
    $wentDown = $false
    $last = ''
    Start-Sleep -Seconds 20
    while ((Get-Date) -lt $deadline) {
        $boot = $null
        $tries = @($After)
        if ($Credential -and -not [object]::ReferenceEquals($Credential, $After)) { $tries += $Credential }
        foreach ($c in $tries) {
            try { $boot = [long](Invoke-Remote $Computer $bootReader @() $c | Select-Object -Last 1); break }
            catch { $last = $_.Exception.Message }
        }
        if ($null -ne $boot) {
            if ($boot -gt $before) { Write-Log ($Computer + ' is back.'); return }
            if (-not $wentDown -and ((Get-Date) - $started).TotalMinutes -ge 10) {
                throw ($Computer + ' did not restart: it still answers with its old start time. Something on it refused or delayed the restart. Restart it yourself, then run this step again.')
            }
        }
        elseif (-not $wentDown) { $wentDown = $true; Write-Log ($Computer + ' went down for its restart.') }
        Start-Sleep -Seconds 15
    }
    throw ($Computer + ' did not answer within ' + [int]($Seconds / 60) + ' minutes after its restart: ' + $last + ' Check it at its console; the next run picks up where it got to.')
}

$roleNames = @{ SchemaMaster = 'Schema master'; DomainNamingMaster = 'Domain naming master'; PDCEmulator = 'PDC emulator'; RIDMaster = 'RID master'; InfrastructureMaster = 'Infrastructure master' }

try {
    $request = Read-Request
    $credential = $null
    if ([string]$request.user) { $credential = New-Credential ([string]$request.user) ([string]$request.password) }
    $kind = [string]$request.kind
    $localCredential = $credential
    if ($kind -eq 'forest' -and $credential) {
        # Once the forest exists the server has no local accounts: its
        # built-in Administrator is the domain's Administrator.
        $leaf = ([string]$request.user).Split('\')[-1].Split('@')[0]
        $domainCredential = New-Credential ([string]$request.netbios + '\' + $leaf) ([string]$request.password)
        if ([bool]$request.forestDone) { $credential = $domainCredential }
    }
    $source = [string]$request.source
    $target = [string]$request.target
    $result = @{ ok = $true; notes = @(); changes = @(); rolesMoved = @(); restored = @() }
    $notes = New-Object System.Collections.ArrayList
    $changes = New-Object System.Collections.ArrayList

    switch ($Mode) {
        'ReadOld' {
            Write-Log ('Reading ' + $source + ' (read only).')
            $text = Invoke-On $source $readOldBlock @($addressReader) $credential
            $result.old = ConvertFrom-Json -InputObject ([string]$text)
        }
        'ReadNew' {
            Write-Log ('Reading ' + $target + ' (read only).')
            $text = $null
            try { $text = Invoke-On $target $readNewBlock @($addressReader) $credential }
            catch {
                if ($kind -eq 'forest' -and $domainCredential) {
                    # Before the forest exists only the local account works,
                    # after it only the domain's: try the other one.
                    $other = $domainCredential
                    if ([bool]$request.forestDone) { $other = $localCredential }
                    $text = Invoke-Remote $target $readNewBlock @($addressReader) $other
                }
                else {
                    if (-not [string]$request.joinUser) { throw }
                    # A workgroup server answers only its own local account.
                    $local = New-Credential ([string]$request.joinUser) ([string]$request.joinPassword)
                    $text = Invoke-Remote $target $readNewBlock @($addressReader) $local
                }
            }
            $result.new = ConvertFrom-Json -InputObject ([string]$text)
        }
        'Step' {
            $s = $request.settings
            $step = [string]$request.step
            switch ($step) {
                'join' {
                    $local = $credential
                    if ([string]$request.joinUser) { $local = New-Credential ([string]$request.joinUser) ([string]$request.joinPassword) }
                    Write-Log ('Joining ' + $target + ' to ' + [string]$request.domain + '.')
                    Invoke-Remote $target -Credential $local -Arguments @([string]$request.domain, [string]$request.user, [string]$request.password) -Block {
                        param([string]$Domain, [string]$User, [string]$Password)
                        $ErrorActionPreference = 'Stop'
                        $cs = Get-WmiObject -Class Win32_ComputerSystem
                        if ($cs.PartOfDomain -and [string]$cs.Domain -eq $Domain) { return }
                        if ($cs.PartOfDomain) { throw ('The new server is already joined to another domain, ' + [string]$cs.Domain + '. Remove it from that domain first.') }
                        $secure = New-Object System.Security.SecureString
                        foreach ($c in $Password.ToCharArray()) { $secure.AppendChar($c) }
                        Add-Computer -DomainName $Domain -Credential (New-Object System.Management.Automation.PSCredential($User, $secure)) -ErrorAction Stop
                    } | Out-Null
                    Restart-AndWait $target $local 1800
                    [void]$notes.Add($target + ' joined ' + [string]$request.domain + ' and restarted.')
                }
                'install' {
                    $names = @('AD-Domain-Services')
                    if ($s.installDns) { $names += 'DNS' }
                    Write-Log ('Adding ' + ($names -join ' and ') + ' on ' + $target + '.')
                    $restart = Invoke-On $target {
                        param([string[]]$Names)
                        $ErrorActionPreference = 'Stop'
                        $r = Install-WindowsFeature -Name $Names -IncludeManagementTools
                        if (-not $r.Success) { throw ('Install-WindowsFeature did not succeed: ' + [string]$r.ExitCode) }
                        return [string]$r.RestartNeeded
                    } @(, $names) $credential
                    if ([string]$restart -eq 'Yes') { Restart-AndWait $target $credential 1800 }
                    [void]$notes.Add(($names -join ' and ') + ' added on ' + $target + '.')
                }
                'promote' {
                    if (-not $credential) { throw 'Promotion needs a Domain Admin account typed in this tool.' }
                    if (-not [string]$request.dsrm) { throw 'Type the Directory Services Restore Mode password for the new DC.' }
                    Write-Log ('Checking that ' + $target + ' can be promoted (Test-ADDSDomainControllerInstallation).')
                    $args2 = @([string]$request.domain, [string]$request.user, [string]$request.password, [string]$request.dsrm, [string]$s.site, [bool]$s.installDns, [bool]$s.globalCatalog, [string]$s.replicateFrom, [string]$s.databasePath, [string]$s.logPath, [string]$s.sysvolPath)
                    Invoke-On $target {
                        param([string]$Domain, [string]$User, [string]$Password, [string]$Dsrm, [string]$Site, [bool]$Dns, [bool]$GC, [string]$From, [string]$Db, [string]$Log, [string]$Sysvol)
                        $ErrorActionPreference = 'Stop'
                        function ToSecure([string]$t) { $x = New-Object System.Security.SecureString; foreach ($c in $t.ToCharArray()) { $x.AppendChar($c) }; $x.MakeReadOnly(); return $x }
                        Import-Module ADDSDeployment -ErrorAction Stop
                        $p = @{
                            DomainName = $Domain; Credential = (New-Object System.Management.Automation.PSCredential($User, (ToSecure $Password)))
                            SafeModeAdministratorPassword = (ToSecure $Dsrm); SiteName = $Site; InstallDns = $Dns; NoGlobalCatalog = (-not $GC)
                            DatabasePath = $Db; LogPath = $Log; SysvolPath = $Sysvol; NoRebootOnCompletion = $true; Force = $true
                        }
                        if ($From) { $p.ReplicationSourceDC = $From }
                        $test = Test-ADDSDomainControllerInstallation @p -WarningAction SilentlyContinue
                        $bad = @(@($test) | Where-Object { $_ -and [string]$_.Status -ne 'Success' }); if ($bad.Count -gt 0) { throw ('The prerequisites check failed: ' + (($bad | ForEach-Object { [string]$_.Message }) -join ' ')) }
                        $r = Install-ADDSDomainController @p -WarningAction SilentlyContinue -Confirm:$false
                        $bad = @(@($r) | Where-Object { $_ -and [string]$_.Status -ne 'Success' }); if ($bad.Count -gt 0) { throw ('Promotion did not succeed: ' + (($bad | ForEach-Object { [string]$_.Message }) -join ' ')) }
                    } $args2 $credential | Out-Null
                    Restart-AndWait $target $credential 3600
                    [void]$notes.Add($target + ' was promoted to a domain controller of ' + [string]$request.domain + ' in site ' + [string]$s.site + ' and restarted.')
                    if (@($s.forwarders).Count -gt 0 -and $s.installDns) {
                        try {
                            Invoke-On $target { param([string[]]$F) Set-DnsServerForwarder -IPAddress $F -ErrorAction Stop } @(, [string[]]@($s.forwarders)) $credential | Out-Null
                            [void]$notes.Add('DNS forwarders set: ' + (@($s.forwarders) -join ', ') + '.')
                        }
                        catch { [void]$notes.Add('The DNS forwarders could not be set: ' + $_.Exception.Message) }
                    }
                    # Rule 355: conditional forwarders the old DC kept in
                    # its own files; one that exists already is left alone.
                    foreach ($cf in @($s.condForwarders)) {
                        if (-not $cf -or -not $s.installDns -or -not [string]$cf.zone -or @($cf.masters).Count -eq 0) { continue }
                        try {
                            $made = Invoke-On $target {
                                param([string]$Zone, [string[]]$Masters)
                                if (Get-DnsServerZone -Name $Zone -ErrorAction SilentlyContinue) { return 'exists' }
                                Add-DnsServerConditionalForwarderZone -Name $Zone -MasterServers $Masters -ErrorAction Stop | Out-Null
                                'made'
                            } @([string]$cf.zone, [string[]]@($cf.masters)) $credential
                            if ([string]$made -eq 'exists') { [void]$notes.Add('Conditional forwarder ' + [string]$cf.zone + ' was already on ' + $target + '.') }
                            else { [void]$notes.Add('Conditional forwarder ' + [string]$cf.zone + ' made on ' + $target + ' (' + (@($cf.masters) -join ', ') + ').') }
                        }
                        catch { [void]$notes.Add('Conditional forwarder ' + [string]$cf.zone + ' could not be made: ' + $_.Exception.Message) }
                    }
                }
                'verify' {
                    $single = ($kind -eq 'forest')
                    $text = Invoke-On $target $verifyBlock @($addressReader, $single, [string]$request.domain) $credential
                    $v = ConvertFrom-Json -InputObject ([string]$text)
                    $result.ready = [bool]$v.ready
                    $result.waiting = (@($v.waiting) -join '; ')
                    if ($v.ready) {
                        if ($single) {
                            [void]$notes.Add($target + ' advertises as the domain controller of ' + [string]$request.domain + ', and SYSVOL and NETLOGON are shared.')
                            foreach ($c in @($v.checks)) { if ($c) { [void]$notes.Add([string]$c) } }
                        }
                        else { [void]$notes.Add($target + ' advertises as a DC, SYSVOL and NETLOGON are shared and ' + [string]$v.working + ' replication link(s) work.') }
                    }
                }
                'forestcheck' {
                    # Read only: is the server already this forest's DC, and
                    # do the domain name or NetBIOS name already answer?
                    $domain = [string]$request.domain
                    $netbios = [string]$request.netbios
                    Write-Log ('Checking ' + $target + ' and whether ' + $domain + ' or ' + $netbios + ' already answer on the network (read only).')
                    $text = $null
                    try { $text = Invoke-On $target $forestCheckBlock @($domain, $netbios) $credential }
                    catch {
                        if (-not $domainCredential) { throw }
                        $other = $domainCredential
                        if ([bool]$request.forestDone) { $other = $localCredential }
                        $text = Invoke-Remote $target $forestCheckBlock @($domain, $netbios) $other
                    }
                    $result.findings = @(ConvertFrom-Json -InputObject ([string]$text) | ForEach-Object { $_ })
                }
                'forest' {
                    if (-not $localCredential) { throw 'Creating a forest needs the new server''s built-in Administrator account typed in this tool.' }
                    if (-not [string]$request.dsrm) { throw 'Type the Directory Services Restore Mode password for the new forest.' }
                    $domain = [string]$request.domain
                    $netbios = [string]$request.netbios
                    Write-Log ('Checking that ' + $target + ' can create the forest ' + $domain + ' (Test-ADDSForestInstallation).')
                    $forestArgs = @($domain, $netbios, [string]$request.dsrm, [string]$s.databasePath, [string]$s.logPath, [string]$s.sysvolPath, [string]$request.forestMode)
                    Invoke-Remote $target {
                        param([string]$Domain, [string]$NetBIOS, [string]$Dsrm, [string]$Db, [string]$Log, [string]$Sysvol, [string]$Mode)
                        $ErrorActionPreference = 'Stop'
                        function ToSecure([string]$t) { $x = New-Object System.Security.SecureString; foreach ($c in $t.ToCharArray()) { $x.AppendChar($c) }; $x.MakeReadOnly(); return $x }
                        Import-Module ADDSDeployment -ErrorAction Stop
                        $p = @{
                            DomainName = $Domain; DomainNetbiosName = $NetBIOS; SafeModeAdministratorPassword = (ToSecure $Dsrm)
                            ForestMode = $Mode; DomainMode = $Mode; InstallDns = $true; CreateDnsDelegation = $false
                            DatabasePath = $Db; LogPath = $Log; SysvolPath = $Sysvol; NoRebootOnCompletion = $true; Force = $true
                        }
                        $test = Test-ADDSForestInstallation @p -WarningAction SilentlyContinue
                        $bad = @(@($test) | Where-Object { $_ -and [string]$_.Status -ne 'Success' }); if ($bad.Count -gt 0) { throw ('The prerequisites check failed: ' + (($bad | ForEach-Object { [string]$_.Message }) -join ' ')) }
                        $r = Install-ADDSForest @p -WarningAction SilentlyContinue -Confirm:$false
                        $bad = @(@($r) | Where-Object { $_ -and [string]$_.Status -ne 'Success' }); if ($bad.Count -gt 0) { throw ('Creating the forest did not succeed: ' + (($bad | ForEach-Object { [string]$_.Message }) -join ' ')) }
                    } $forestArgs $localCredential | Out-Null
                    [void]$notes.Add('The forest ' + $domain + ' (' + $netbios + ') was created on ' + $target + ' at functional level Windows Server 2016.')
                    Write-Log ('Restarting ' + $target + '; it comes back as the domain controller of ' + $domain + ', which can take 5 to 15 minutes.')
                    Restart-AndWait $target $localCredential 3600 $domainCredential
                    $credential = $domainCredential
                    [void]$notes.Add($target + ' restarted as the domain controller of ' + $domain + '. Sign in to it as ' + $netbios + '\' + $leaf + ' with the same password.')
                    if (@($s.forwarders).Count -gt 0) {
                        try {
                            Invoke-On $target { param([string[]]$F) Set-DnsServerForwarder -IPAddress $F -ErrorAction Stop } @(, [string[]]@($s.forwarders)) $credential | Out-Null
                            [void]$notes.Add('DNS forwarders set: ' + (@($s.forwarders) -join ', ') + '.')
                        }
                        catch { [void]$notes.Add('The DNS forwarders could not be set: ' + $_.Exception.Message) }
                    }
                    $ntp = [string]$s.ntpServer
                    if ($ntp) {
                        try {
                            $before = Invoke-On $target {
                                param([string]$Ntp)
                                $ErrorActionPreference = 'Stop'
                                $k = 'HKLM:\SYSTEM\CurrentControlSet\Services\W32Time\Parameters'
                                $old = @([string](Get-ItemProperty $k).NtpServer, [string](Get-ItemProperty $k).Type)
                                & w32tm.exe /config ('/manualpeerlist:' + $Ntp) /syncfromflags:manual /reliable:yes /update | Out-Null
                                & w32tm.exe /resync /nowait | Out-Null
                                return ($old -join '|')
                            } @($ntp) $credential
                            [void]$changes.Add(@{ kind = 'time'; server = $target; key = 'pdc'; before = @(([string]$before).Split('|')); after = @($ntp, 'NTP') })
                            [void]$notes.Add('Time: ' + $target + ' takes time from ' + $ntp + ' and gives it to every computer of the domain.')
                        }
                        catch { [void]$notes.Add('The time source could not be set: ' + $_.Exception.Message) }
                    }
                }
                'roles' {
                    if (-not $credential) { throw 'Moving the roles needs a Domain Admin account typed in this tool.' }
                    $roles = [string[]]@($request.roles)
                    $seize = [bool]$s.oldDead
                    $verb = 'Moving'; if ($seize) { $verb = 'Seizing' }
                    Write-Log ($verb + ' ' + (($roles | ForEach-Object { $roleNames[$_] }) -join ', ') + ' to ' + $target + '.')
                    $owners = Invoke-On $target {
                        param([string[]]$Roles, [bool]$Seize, [string]$User, [string]$Password)
                        $ErrorActionPreference = 'Stop'
                        Import-Module ActiveDirectory -ErrorAction Stop
                        $x = New-Object System.Security.SecureString; foreach ($c in $Password.ToCharArray()) { $x.AppendChar($c) }
                        $cred = New-Object System.Management.Automation.PSCredential($User, $x)
                        $p = @{ Identity = $env:COMPUTERNAME; OperationMasterRole = $Roles; Credential = $cred; Server = 'localhost'; Confirm = $false }
                        if ($Seize) { $p.Force = $true }
                        # A DC that has just been given a role refuses to give
                        # it on for a short while (event 1837, error 9: an
                        # operation on the role is still pending; lab
                        # 2026-12-18). Try again for up to five minutes.
                        $deadline = (Get-Date).AddMinutes(5)
                        while ($true) {
                            try { Move-ADDirectoryServerOperationMasterRole @p; break }
                            catch { if ((Get-Date) -gt $deadline) { throw }; Start-Sleep -Seconds 15 }
                        }
                        $d = Get-ADDomain -Server localhost; $f = Get-ADForest -Server localhost
                        return (ConvertTo-Json -Compress -InputObject @{ SchemaMaster = [string]$f.SchemaMaster; DomainNamingMaster = [string]$f.DomainNamingMaster; PDCEmulator = [string]$d.PDCEmulator; RIDMaster = [string]$d.RIDMaster; InfrastructureMaster = [string]$d.InfrastructureMaster })
                    } @(, $roles + @($seize, [string]$request.user, [string]$request.password)) $credential
                    $ownerMap = ConvertFrom-Json -InputObject ([string]$owners)
                    $result.roleOwners = $ownerMap
                    $moved = New-Object System.Collections.ArrayList
                    foreach ($role in $roles) {
                        $owner = [string]$ownerMap.$role
                        if ($owner -and ($owner.Split('.')[0] -eq $target.Split('.')[0])) { [void]$moved.Add($role) }
                    }
                    $result.rolesMoved = @($moved)
                    if ($moved.Count -ne $roles.Count) { throw ('Only ' + $moved.Count + ' of ' + $roles.Count + ' roles are on ' + $target + ' now.') }
                    [void]$notes.Add((($roles | ForEach-Object { $roleNames[$_] }) -join ', ') + ' now on ' + $target + '.')
                    if ($roles -contains 'PDCEmulator') {
                        # Time: the new PDC takes time from outside, the old DC
                        # from the domain. The old values are recorded first.
                        $ntp = [string]$s.ntpServer
                        $timeArgs = @($ntp)
                        $before = Invoke-On $target {
                            param([string]$Ntp)
                            $ErrorActionPreference = 'Stop'
                            $k = 'HKLM:\SYSTEM\CurrentControlSet\Services\W32Time\Parameters'
                            $old = @([string](Get-ItemProperty $k).NtpServer, [string](Get-ItemProperty $k).Type)
                            if ($Ntp) {
                                & w32tm.exe /config ('/manualpeerlist:' + $Ntp) /syncfromflags:manual /reliable:yes /update | Out-Null
                                & w32tm.exe /resync /nowait | Out-Null
                            }
                            return ($old -join '|')
                        } $timeArgs $credential
                        if ($ntp) { [void]$changes.Add(@{ kind = 'time'; server = $target; key = 'pdc'; before = @(([string]$before).Split('|')); after = @($ntp, 'NTP') }) }
                        if (-not $seize) {
                            try {
                                $beforeOld = Invoke-On $source {
                                    $ErrorActionPreference = 'Stop'
                                    $k = 'HKLM:\SYSTEM\CurrentControlSet\Services\W32Time\Parameters'
                                    $old = @([string](Get-ItemProperty $k).NtpServer, [string](Get-ItemProperty $k).Type)
                                    & w32tm.exe /config /syncfromflags:domhier /reliable:no /update | Out-Null
                                    return ($old -join '|')
                                } @() $credential
                                [void]$changes.Add(@{ kind = 'time'; server = $source; key = 'old'; before = @(([string]$beforeOld).Split('|')); after = @('', 'NT5DS') })
                            }
                            catch { [void]$notes.Add('The old DC still takes time from outside: ' + $_.Exception.Message) }
                        }
                        [void]$notes.Add('Time: ' + $target + ' takes time from ' + $ntp + '.')
                    }
                }
                'repoint' {
                    $from = [string]$request.oldAddress
                    $to = [string]$request.newAddress
                    if (-not $from -or -not $to) { throw 'The old and new DC addresses are both needed to point DNS and DHCP at the new DC.' }
                    foreach ($server in @($request.dhcpServers)) {
                        $server = [string]$server
                        try {
                            $text = Invoke-On $server {
                                param([string]$From, [string]$To)
                                $ErrorActionPreference = 'Stop'
                                $out = New-Object System.Collections.ArrayList
                                function Swap([string[]]$List) { $r = @(); $seen = @{}; foreach ($v in $List) { if ($v -eq $From) { $v = $To }; if ($v -and -not $seen[$v]) { $seen[$v] = $true; $r += $v } }; return , $r }
                                $o = Get-DhcpServerv4OptionValue -OptionId 6 -ErrorAction SilentlyContinue
                                if ($o -and @($o.Value) -contains $From) {
                                    $new = Swap @($o.Value)
                                    Set-DhcpServerv4OptionValue -OptionId 6 -Value $new -Force
                                    [void]$out.Add(@{ kind = 'dhcp-server'; key = ''; before = @($o.Value); after = $new })
                                }
                                foreach ($scope in @(Get-DhcpServerv4Scope)) {
                                    $o = Get-DhcpServerv4OptionValue -ScopeId $scope.ScopeId -OptionId 6 -ErrorAction SilentlyContinue
                                    if ($o -and @($o.Value) -contains $From) {
                                        $new = Swap @($o.Value)
                                        Set-DhcpServerv4OptionValue -ScopeId $scope.ScopeId -OptionId 6 -Value $new -Force
                                        [void]$out.Add(@{ kind = 'dhcp-scope'; key = [string]$scope.ScopeId; before = @($o.Value); after = $new })
                                    }
                                }
                                return (ConvertTo-Json -InputObject @($out) -Depth 4 -Compress)
                            } @($from, $to) $credential
                            foreach ($c in @(ConvertFrom-Json -InputObject ([string]$text) | ForEach-Object { $_ })) {
                                if (-not $c) { continue }
                                [void]$changes.Add(@{ kind = [string]$c.kind; server = $server; key = [string]$c.key; before = @($c.before); after = @($c.after) })
                            }
                            [void]$notes.Add('DHCP server ' + $server + ' checked.')
                        }
                        catch { [void]$notes.Add('DHCP server ' + $server + ' was not changed: ' + $_.Exception.Message) }
                    }
                    foreach ($server in @($request.dnsClients)) {
                        $server = [string]$server
                        try {
                            $text = Invoke-On $server {
                                param([string]$From, [string]$To)
                                $ErrorActionPreference = 'Stop'
                                $out = New-Object System.Collections.ArrayList
                                foreach ($a in @(Get-WmiObject -Class Win32_NetworkAdapterConfiguration -Filter 'IPEnabled=TRUE')) {
                                    $list = @($a.DNSServerSearchOrder | ForEach-Object { [string]$_ })
                                    if ($list -notcontains $From) { continue }
                                    $new = @(); $seen = @{}
                                    foreach ($v in $list) { if ($v -eq $From) { $v = $To }; if ($v -and -not $seen[$v]) { $seen[$v] = $true; $new += $v } }
                                    $r = $a.SetDNSServerSearchOrder($new)
                                    if ([int]$r.ReturnValue -ne 0) { throw ('Windows refused the new DNS server list (error ' + [int]$r.ReturnValue + ').') }
                                    [void]$out.Add(@{ key = [string]$a.InterfaceIndex; before = $list; after = $new })
                                }
                                return (ConvertTo-Json -InputObject @($out) -Depth 4 -Compress)
                            } @($from, $to) $credential
                            foreach ($c in @(ConvertFrom-Json -InputObject ([string]$text) | ForEach-Object { $_ })) {
                                if (-not $c) { continue }
                                [void]$changes.Add(@{ kind = 'dns-client'; server = $server; key = [string]$c.key; before = @($c.before); after = @($c.after) })
                            }
                        }
                        catch { [void]$notes.Add($server + ' DNS settings were not changed: ' + $_.Exception.Message) }
                    }
                    [void]$notes.Add([string]$changes.Count + ' setting(s) now point at ' + $to + ' instead of ' + $from + '.')
                }
                'demote' {
                    if (-not $credential) { throw 'Demotion needs a Domain Admin account typed in this tool.' }
                    if ($s.oldDead) {
                        # The old DC no longer works: remove what is left of it
                        # from the directory, on the new DC.
                        Write-Log ('Removing ' + $source + ' from the directory (metadata cleanup) on ' + $target + '.')
                        Invoke-On $target {
                            param([string]$Old, [string]$User, [string]$Password)
                            $ErrorActionPreference = 'Stop'
                            Import-Module ActiveDirectory -ErrorAction Stop
                            $short = $Old.Split('.')[0]
                            $dc = $null
                            try { $dc = Get-ADDomainController -Identity $short -Server localhost } catch { }
                            if ($dc) {
                                $x = New-Object System.Security.SecureString; foreach ($c in $Password.ToCharArray()) { $x.AppendChar($c) }
                                $cred = New-Object System.Management.Automation.PSCredential($User, $x)
                                $server = Get-ADObject -Server localhost -Identity $dc.ServerObjectDN
                                $ntds = Get-ADObject -Server localhost -Identity $dc.NTDSSettingsObjectDN
                                Remove-ADObject -Server localhost -Identity $ntds -Recursive -Confirm:$false -Credential $cred
                                Remove-ADObject -Server localhost -Identity $server -Recursive -Confirm:$false -Credential $cred
                            }
                        } @($source, [string]$request.user, [string]$request.password) $credential | Out-Null
                        [void]$notes.Add($source + ' was removed from the directory. Delete its computer account and its DNS records once you are sure it never comes back.')
                    }
                    else {
                        if (-not [string]$request.localAdmin) { throw 'Type the new local Administrator password for the old server; it becomes a member server.' }
                        $gate = ConvertFrom-Json -InputObject ([string](Invoke-On $target $demoteGateBlock @($addressReader, $source) $credential))
                        $missing = @(@($gate.missing) | Where-Object { $_ })
                        if ($missing.Count -gt 0) {
                            throw ($source + ' was not demoted: ' + $target + ' has not yet received its own copy of ' + ($missing -join ', ') + ' by replication, so the old DC still holds the only up-to-date copy. Replication normally catches up within a few minutes: run this step again. If it never arrives, check replication on ' + $target + ' (repadmin /showrepl).')
                        }
                        if (-not [bool]$gate.stillDC) {
                            # An earlier run demoted it. Until it restarts it
                            # takes no domain sign-in ("No mapping between
                            # account names and security IDs").
                            try { Invoke-Remote $source $bootReader @() $credential | Out-Null }
                            catch { throw ($source + ' is already demoted but takes no domain sign-in yet: either it has not restarted, or it cannot find the domain because its DNS servers do not include a DC (set them to ' + [string]$request.newAddress + ', the new DC). Restart it or fix its DNS servers at its console, then run this step again.') }
                            [void]$notes.Add($source + ' was already demoted by an earlier run and has restarted as a member server of ' + [string]$request.domain + '.')
                            break
                        }
                        # Better before the demotion than after it (rule 500).
                        if ([string]$s.ipMode -eq 'takeover') { Assert-SpareAddress $source ([string]$s.oldNewAddress) $credential }
                        Write-Log ('Demoting ' + $source + ' (Uninstall-ADDSDomainController).')
                        $since = Invoke-On $source {
                            param([string]$User, [string]$Password, [string]$Local, [string]$NewDC)
                            $ErrorActionPreference = 'Stop'
                            $boot = [Management.ManagementDateTimeConverter]::ToDateTime([string](Get-WmiObject -Class Win32_OperatingSystem).LastBootUpTime).ToUniversalTime().Ticks
                            function ToSecure([string]$t) { $x = New-Object System.Security.SecureString; foreach ($c in $t.ToCharArray()) { $x.AppendChar($c) }; $x.MakeReadOnly(); return $x }
                            Import-Module ADDSDeployment -ErrorAction Stop
                            $p = @{ Credential = (New-Object System.Management.Automation.PSCredential($User, (ToSecure $Password))); LocalAdministratorPassword = (ToSecure $Local); DemoteOperationMasterRole = $false; NoRebootOnCompletion = $true; Force = $true }
                            $test = Test-ADDSDomainControllerUninstallation @p -WarningAction SilentlyContinue
                            $bad = @(@($test) | Where-Object { $_ -and [string]$_.Status -ne 'Success' }); if ($bad.Count -gt 0) { throw ('The demotion check failed: ' + (($bad | ForEach-Object { [string]$_.Message }) -join ' ')) }
                            # A DC usually asks itself for DNS (127.0.0.1).
                            # Once demoted its DNS server no longer holds the
                            # domain's zones, so it could not find the domain
                            # after the restart and took no domain sign-in
                            # (lab 2026-12-18). Ask the new DC instead.
                            if ($NewDC) {
                                $mine = @(Get-NetIPAddress -ErrorAction SilentlyContinue | ForEach-Object { [string]$_.IPAddress })
                                foreach ($a in @(Get-DnsClientServerAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue | Where-Object { @($_.ServerAddresses).Count -gt 0 })) {
                                    $current = @($a.ServerAddresses | ForEach-Object { [string]$_ })
                                    $others = @($current | Where-Object { $_ -notmatch '^127\.' -and $mine -notcontains $_ -and $_ -ne $NewDC })
                                    if ($others.Count -eq $current.Count) { continue }
                                    Set-DnsClientServerAddress -InterfaceIndex $a.InterfaceIndex -ServerAddresses (@($NewDC) + $others)
                                }
                            }
                            $r = Uninstall-ADDSDomainController @p -WarningAction SilentlyContinue -Confirm:$false
                            $bad = @(@($r) | Where-Object { $_ -and [string]$_.Status -ne 'Success' }); if ($bad.Count -gt 0) { throw ('Demotion did not succeed: ' + (($bad | ForEach-Object { [string]$_.Message }) -join ' ')) }
                            # Restart in this session: a demoted DC takes no
                            # new domain sign-in until it restarts (lab
                            # 2026-12-18).
                            & shutdown.exe /r /t 5 /d p:4:2 /c 'Server Inventory and Migration Manager: domain controller step' 2>&1 | Out-Null
                            if ($LASTEXITCODE -ne 0) { throw ('The demotion finished, but the restart was refused (shutdown.exe answered ' + $LASTEXITCODE + '). Restart the server from its console or Hyper-V, then run this step again.') }
                            return $boot
                        } @([string]$request.user, [string]$request.password, [string]$request.localAdmin, [string]$request.newAddress) $credential
                        Restart-AndWait $source $credential 3600 $null ([long]($since | Select-Object -Last 1))
                        [void]$notes.Add($source + ' is now a member server of ' + [string]$request.domain + '. Its AD DS role is still installed; remove it in Server Manager when you no longer need it.')
                    }
                }
                'ipswap' {
                    $oldIP = [string]$request.oldAddress
                    $newIP = [string]$request.newAddress
                    $spare = [string]$s.oldNewAddress
                    $prefix = [int]$s.oldNewPrefix
                    $gateway = [string]$s.oldNewGateway
                    Assert-SpareAddress $source $spare $credential
                    # 1. The old server moves to its new address. The session
                    # may drop when the old address goes; the change still
                    # completes on the server.
                    Write-Log ('Moving ' + $source + ' from ' + $oldIP + ' to ' + $spare + '.')
                    $move = {
                        param([string]$From, [string]$To, [int]$Prefix, [string]$Gateway, [string[]]$Dns)
                        $ErrorActionPreference = 'Stop'
                        $a = Get-NetIPAddress -AddressFamily IPv4 -IPAddress $From -ErrorAction Stop
                        $index = $a.InterfaceIndex
                        $p = @{ InterfaceIndex = $index; IPAddress = $To; PrefixLength = $Prefix }
                        New-NetIPAddress @p -SkipAsSource $false | Out-Null
                        if ($Gateway) {
                            $routes = @(Get-NetRoute -InterfaceIndex $index -DestinationPrefix '0.0.0.0/0' -ErrorAction SilentlyContinue)
                            if (-not ($routes | Where-Object { $_.NextHop -eq $Gateway })) { New-NetRoute -InterfaceIndex $index -DestinationPrefix '0.0.0.0/0' -NextHop $Gateway | Out-Null }
                        }
                        if ($Dns.Count -gt 0) { Set-DnsClientServerAddress -InterfaceIndex $index -ServerAddresses $Dns }
                        Start-Sleep -Seconds 2
                        Remove-NetIPAddress -InterfaceIndex $index -IPAddress $From -Confirm:$false
                        & ipconfig.exe /registerdns | Out-Null
                    }
                    # Its DNS server is the address the new DC is about to
                    # take; $newIP goes away in part 2 (lab 2026-12-18).
                    try { Invoke-On $source $move @($oldIP, $spare, $prefix, $gateway, [string[]]@($oldIP)) $credential | Out-Null }
                    catch { Write-Log ('The connection to ' + $source + ' ended while its address changed (expected): ' + $_.Exception.Message) }
                    $deadline = (Get-Date).AddMinutes(5)
                    $freed = $false
                    while ((Get-Date) -lt $deadline) {
                        if (-not (Test-Connection -ComputerName $oldIP -Count 1 -Quiet)) { $freed = $true; break }
                        Start-Sleep -Seconds 10
                    }
                    if (-not $freed) { throw ($oldIP + ' still answers, so the new DC did not take it. Check ' + $source + ' (now meant to be at ' + $spare + ').') }
                    [void]$changes.Add(@{ kind = 'address'; server = $source; key = 'old'; before = @($oldIP); after = @($spare) })
                    # 2. The new DC takes the old address, then drops its own.
                    Write-Log ($target + ' takes ' + $oldIP + ' and leaves ' + $newIP + '.')
                    $old = $request.oldAdapter
                    try { Invoke-On $target $move @($newIP, $oldIP, [int]$old.prefix, [string]$old.gateway, [string[]]@()) $credential | Out-Null }
                    catch { Write-Log ('The connection to ' + $target + ' ended while its address changed (expected): ' + $_.Exception.Message) }
                    Start-Sleep -Seconds 20
                    try { Clear-DnsClientCache } catch { }
                    $back = $false
                    $deadline = (Get-Date).AddMinutes(10)
                    while ((Get-Date) -lt $deadline) {
                        try {
                            Invoke-On $target {
                                $ErrorActionPreference = 'Stop'
                                & ipconfig.exe /registerdns | Out-Null
                                Restart-Service -Name Netlogon
                            } @() $credential | Out-Null
                            $back = $true
                            break
                        }
                        catch { Start-Sleep -Seconds 15; try { Clear-DnsClientCache } catch { } }
                    }
                    if (-not $back) { throw ($target + ' did not answer at its new address ' + $oldIP + ' within 10 minutes. Check its network settings at the console.') }
                    # The other DCs worked out their replication links while
                    # the new DC had no address and the old one had just been
                    # demoted, so a DC could be left with no inbound link
                    # until its next topology pass, up to 15 minutes later
                    # (lab 2026-12-18: NEWDC2, error 1722). Have every DC
                    # work them out again now, then push the new DC's changes.
                    try {
                        Invoke-On $target {
                            $ErrorActionPreference = 'Continue'
                            & repadmin.exe /kcc * 2>&1 | Out-Null
                            & repadmin.exe /syncall /AdeP 2>&1 | Out-Null
                        } @() $credential | Out-Null
                    }
                    catch { Write-Log ('The replication links could not be refreshed yet; Windows does it by itself within 15 minutes: ' + $_.Exception.Message) }
                    [void]$changes.Add(@{ kind = 'address'; server = $target; key = 'new'; before = @($newIP); after = @($oldIP) })
                    [void]$notes.Add($target + ' now answers at ' + $oldIP + ' and registered its DNS and DC records again; ' + $source + ' is at ' + $spare + '.')
                }
                default { throw ('Unknown step ' + $step + '.') }
            }
        }
        'Rollback' {
            if (-not $credential) { throw 'Roll back needs the Domain Admin account typed in this tool.' }
            $rb = $request.rollback
            $restored = New-Object System.Collections.ArrayList
            $i = -1
            foreach ($c in @($rb.changes)) {
                $i++
                if (-not $c) { continue }
                try {
                    switch ([string]$c.kind) {
                        'dhcp-server' {
                            Invoke-On ([string]$c.server) { param([string[]]$V) Set-DhcpServerv4OptionValue -OptionId 6 -Value $V -Force } @(, [string[]]@($c.before)) $credential | Out-Null
                        }
                        'dhcp-scope' {
                            Invoke-On ([string]$c.server) { param([string]$S, [string[]]$V) Set-DhcpServerv4OptionValue -ScopeId $S -OptionId 6 -Value $V -Force } @([string]$c.key, [string[]]@($c.before)) $credential | Out-Null
                        }
                        'dns-client' {
                            Invoke-On ([string]$c.server) {
                                param([int]$Index, [string[]]$V)
                                $a = Get-WmiObject -Class Win32_NetworkAdapterConfiguration -Filter ('InterfaceIndex=' + $Index)
                                $r = $a.SetDNSServerSearchOrder($V)
                                if ([int]$r.ReturnValue -ne 0) { throw ('SetDNSServerSearchOrder returned ' + [int]$r.ReturnValue) }
                            } @([int]$c.key, [string[]]@($c.before)) $credential | Out-Null
                        }
                        'time' {
                            Invoke-On ([string]$c.server) {
                                param([string]$Ntp, [string]$Type)
                                if ($Type -eq 'NTP' -and $Ntp) { & w32tm.exe /config ('/manualpeerlist:' + $Ntp) /syncfromflags:manual /reliable:yes /update | Out-Null }
                                else { & w32tm.exe /config /syncfromflags:domhier /reliable:no /update | Out-Null }
                            } @([string]@($c.before)[0], [string]@($c.before)[1]) $credential | Out-Null
                        }
                        default { throw ('Roll back does not undo ' + [string]$c.kind + ' changes.') }
                    }
                    [void]$restored.Add($i)
                    Write-Log ('Put back ' + $(switch ([string]$c.kind) { 'dhcp-server' { 'the DNS servers that DHCP hands out' } 'dhcp-scope' { 'the DNS servers of DHCP scope ' + [string]$c.key } 'dns-client' { 'the DNS server list of an adapter' } 'time' { 'the time source' } default { [string]$c.kind } }) + ' on ' + [string]$c.server + '.')
                }
                catch { [void]$notes.Add('Not put back on ' + [string]$c.server + ': ' + $_.Exception.Message) }
            }
            $result.restored = @($restored)
            $roles = [string[]]@($rb.roles)
            if ($roles.Count -gt 0) {
                Write-Log ('Moving ' + (($roles | ForEach-Object { $roleNames[$_] }) -join ', ') + ' back to ' + $source + '.')
                Invoke-On $source {
                    param([string[]]$Roles, [string]$User, [string]$Password)
                    $ErrorActionPreference = 'Stop'
                    Import-Module ActiveDirectory -ErrorAction Stop
                    $x = New-Object System.Security.SecureString; foreach ($c in $Password.ToCharArray()) { $x.AppendChar($c) }
                    # The new DC refuses to give a role it has just been
                    # given back at once ("The directory service is
                    # unavailable", event 1837 error 9; lab 2026-12-18, a
                    # roll back seconds after the roles moved). Try again for
                    # up to five minutes.
                    $deadline = (Get-Date).AddMinutes(5)
                    while ($true) {
                        try { Move-ADDirectoryServerOperationMasterRole -Identity $env:COMPUTERNAME -OperationMasterRole $Roles -Credential (New-Object System.Management.Automation.PSCredential($User, $x)) -Server localhost -Confirm:$false; break }
                        catch { if ((Get-Date) -gt $deadline) { throw }; Start-Sleep -Seconds 15 }
                    }
                } @(, $roles + @([string]$request.user, [string]$request.password)) $credential | Out-Null
                $result.rolesMoved = $roles
                [void]$notes.Add('The roles are back on ' + $source + '.')
            }
            if ($rb.removeNew) {
                if (-not [string]$request.localAdmin) { throw 'Type a local Administrator password for the new server, which becomes a member server again.' }
                Write-Log ('Demoting the new DC ' + $target + '.')
                $since = Invoke-On $target {
                    param([string]$User, [string]$Password, [string]$Local)
                    $ErrorActionPreference = 'Stop'
                    function ToSecure([string]$t) { $x = New-Object System.Security.SecureString; foreach ($c in $t.ToCharArray()) { $x.AppendChar($c) }; $x.MakeReadOnly(); return $x }
                    Import-Module ADDSDeployment -ErrorAction Stop
                    $boot = [Management.ManagementDateTimeConverter]::ToDateTime([string](Get-WmiObject -Class Win32_OperatingSystem).LastBootUpTime).ToUniversalTime().Ticks
                    $r = Uninstall-ADDSDomainController -Credential (New-Object System.Management.Automation.PSCredential($User, (ToSecure $Password))) -LocalAdministratorPassword (ToSecure $Local) -DemoteOperationMasterRole:$false -NoRebootOnCompletion -Force -WarningAction SilentlyContinue -Confirm:$false
                    $bad = @(@($r) | Where-Object { $_ -and [string]$_.Status -ne 'Success' }); if ($bad.Count -gt 0) { throw ('Demotion did not succeed: ' + (($bad | ForEach-Object { [string]$_.Message }) -join ' ')) }
                    # Restart in this session: a demoted DC takes no new
                    # domain sign-in until it restarts.
                    & shutdown.exe /r /t 5 /d p:4:2 /c 'Server Inventory and Migration Manager: domain controller step' 2>&1 | Out-Null
                    if ($LASTEXITCODE -ne 0) { throw ('The demotion finished, but the restart was refused (shutdown.exe answered ' + $LASTEXITCODE + '). Restart the server from its console or Hyper-V.') }
                    return $boot
                } @([string]$request.user, [string]$request.password, [string]$request.localAdmin) $credential
                Restart-AndWait $target $credential 3600 $null ([long]($since | Select-Object -Last 1))
                [void]$notes.Add($target + ' is a member server again.')
            }
        }
    }
    $result.notes = @($notes)
    $result.changes = @($changes)
    $credential = $null
    $localCredential = $null
    $domainCredential = $null
    $request = $null
    Remove-TrustedAdded
    Write-Result $result
    exit 0
}
catch {
    Remove-TrustedAdded
    $message = $_.Exception.Message
    Write-Log ('Failed: ' + $message)
    $partial = @{ ok = $false; error = $message }
    if ($notes) { $partial.notes = @($notes) }
    if ($changes) { $partial.changes = @($changes) }
    if ($result -and $result.rolesMoved) { $partial.rolesMoved = @($result.rolesMoved) }
    if ($result -and $result.restored) { $partial.restored = @($result.restored) }
    Write-Result $partial
    exit 1
}
