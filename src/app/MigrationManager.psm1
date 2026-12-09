#Requires -Version 3.0
# MigrationManager: the PowerShell module of Server Inventory and Migration
# Manager. It calls the application's REST API (/api/v1) with
# Invoke-RestMethod only: it starts no process, compiles nothing, changes no
# policy and keeps no key on disk. Windows PowerShell 3.0 and later.

Set-StrictMode -Version 2.0

$script:Connection = $null
$script:AppFolder = 'Server Inventory Configuration Manager'

function Get-LocalEndpoint {
    $root = [Environment]::GetFolderPath('LocalApplicationData')
    $path = Join-Path (Join-Path (Join-Path $root $script:AppFolder) 'Runtime') 'cli.json'
    if (-not (Test-Path -LiteralPath $path)) {
        throw "Server Inventory and Migration Manager is not open for this Windows user. Open it, or connect to another computer with -ComputerName and -ApiKey."
    }
    $endpoint = Get-Content -LiteralPath $path -Raw | ConvertFrom-Json
    if (-not $endpoint.port -or -not $endpoint.token) {
        throw "The application's connection file $path could not be read. Close and open the application again."
    }
    if ($endpoint.pid -and -not (Get-Process -Id $endpoint.pid -ErrorAction SilentlyContinue)) {
        throw "Server Inventory and Migration Manager is not open for this Windows user. Open it and try again."
    }
    return $endpoint
}

function Connect-MigrationManager {
    <#
    .SYNOPSIS
    Connects to Server Inventory and Migration Manager.
    .DESCRIPTION
    Without parameters it connects to the application open for this Windows user on this computer.
    With -ComputerName and -ApiKey it connects to the REST API another computer's application
    offers (Help > Settings > Automation), pinning that API's certificate by -Thumbprint.
    .EXAMPLE
    Connect-MigrationManager
    .EXAMPLE
    Connect-MigrationManager -ComputerName ADMIN01 -ApiKey $key -Thumbprint 9F2C...
    #>
    [CmdletBinding(DefaultParameterSetName = 'Local')]
    param(
        [Parameter(ParameterSetName = 'Remote', Mandatory = $true)][string]$ComputerName,
        [Parameter(ParameterSetName = 'Remote')][int]$Port = 47443,
        [Parameter(ParameterSetName = 'Remote', Mandatory = $true)][string]$ApiKey,
        [Parameter(ParameterSetName = 'Remote')][string]$Thumbprint,
        [Parameter(ParameterSetName = 'Local')][string]$LocalApiKey
    )
    if ($PSCmdlet.ParameterSetName -eq 'Remote') {
        $pin = ''
        if ($Thumbprint) { $pin = ($Thumbprint -replace '[^0-9A-Fa-f]', '').ToUpperInvariant() }
        if ($pin -and $pin.Length -ne 64) { throw 'Thumbprint is the API certificate''s SHA-256 thumbprint shown in Help > Settings > Automation (64 hexadecimal characters).' }
        $script:Connection = @{ Base = "https://${ComputerName}:$Port/api/v1"; Header = @{ Authorization = "Bearer $ApiKey" }; Pin = $pin; Computer = $ComputerName }
    } else {
        $endpoint = Get-LocalEndpoint
        $header = @{ 'X-App-Token' = [string]$endpoint.token }
        if ($LocalApiKey) { $header = @{ Authorization = "Bearer $LocalApiKey" } }
        $script:Connection = @{ Base = "http://127.0.0.1:$($endpoint.port)/api/v1"; Header = $header; Pin = ''; Computer = $env:COMPUTERNAME; Local = $true }
    }
    $answer = Invoke-MigrationManagerApi -Path '' -Method GET
    [pscustomobject]@{ Computer = $script:Connection.Computer; Api = $answer.api; Access = $answer.access }
}

function Disconnect-MigrationManager {
    <# .SYNOPSIS Forgets the connection and its key. #>
    [CmdletBinding()] param()
    $script:Connection = $null
}

function Invoke-MigrationManagerApi {
    <#
    .SYNOPSIS
    Calls any route of the REST API; the other commands use it.
    .EXAMPLE
    Invoke-MigrationManagerApi -Path status
    #>
    [CmdletBinding()]
    param(
        [Parameter(Mandatory = $true)][AllowEmptyString()][string]$Path,
        [ValidateSet('GET', 'POST')][string]$Method = 'GET',
        [hashtable]$Body
    )
    if (-not $script:Connection) { Connect-MigrationManager | Out-Null }
    $c = $script:Connection
    $segments = @()
    foreach ($part in ($Path.Trim('/') -split '/')) { if ($part) { $segments += [Uri]::EscapeDataString($part) } }
    $uri = $c.Base
    if ($segments.Count) { $uri = $uri + '/' + ($segments -join '/') }
    # A new connection for each call, so the pinned certificate is checked every time.
    $arguments = @{ Uri = $uri; Method = $Method; Headers = $c.Header; ContentType = 'application/json'; DisableKeepAlive = $true }
    if ($Method -eq 'POST') {
        if (-not $Body) { $Body = @{} }
        $arguments.Body = ($Body | ConvertTo-Json -Depth 6 -Compress)
    }
    $saved = [Net.ServicePointManager]::ServerCertificateValidationCallback
    $protocols = [Net.ServicePointManager]::SecurityProtocol
    try {
        # TLS 1.2 is not on by default in Windows PowerShell 3.0 to 5.1.
        [Net.ServicePointManager]::SecurityProtocol = $protocols -bor 3072
        if ($c.Pin) {
            $pin = $c.Pin
            [Net.ServicePointManager]::ServerCertificateValidationCallback = {
                param($sender, $certificate, $chain, $errors)
                $sha = [Security.Cryptography.SHA256]::Create()
                try { $hash = -join ($sha.ComputeHash($certificate.GetRawCertData()) | ForEach-Object { $_.ToString('X2') }) } finally { $sha.Dispose() }
                return $hash -eq $pin
            }.GetNewClosure()
        }
        return Invoke-RestMethod @arguments
    } catch {
        $message = $_.Exception.Message
        $inner = $_.Exception.InnerException
        while ($inner) {
            if ($inner.Message -and $message.IndexOf($inner.Message) -lt 0) { $message = $message + ' ' + $inner.Message }
            $inner = $inner.InnerException
        }
        $text = ''
        if ($_.ErrorDetails -and $_.ErrorDetails.Message) { $text = $_.ErrorDetails.Message }
        elseif ($_.Exception.Response) {
            try {
                $reader = New-Object IO.StreamReader($_.Exception.Response.GetResponseStream())
                $text = $reader.ReadToEnd()
                $reader.Dispose()
            } catch { $text = '' }
        }
        if ($text) {
            try {
                $answer = $text | ConvertFrom-Json
                if ($answer.error) {
                    $message = [string]$answer.error
                    if ($answer.PSObject.Properties['do'] -and $answer.do) { $message = $message + ' ' + [string]$answer.do }
                }
            } catch { }
        }
        throw $message
    } finally {
        [Net.ServicePointManager]::ServerCertificateValidationCallback = $saved
        [Net.ServicePointManager]::SecurityProtocol = $protocols
    }
}

function Get-MigrationManagerStatus {
    <# .SYNOPSIS Counts of every server by state, the plans and the running bulk action. #>
    [CmdletBinding()] param()
    Invoke-MigrationManagerApi -Path status
}

function Get-MigrationManagerServer {
    <#
    .SYNOPSIS
    Every row of All jobs and servers, or the ones whose name matches.
    .EXAMPLE
    Get-MigrationManagerServer -Name SQL* | Format-Table name, stateText, percent
    #>
    [CmdletBinding()] param([string]$Name = '*', [string]$State)
    $rows = (Invoke-MigrationManagerApi -Path servers).servers
    $rows | Where-Object { $_.name -like $Name -and (-not $State -or $_.state -eq $State) }
}

function Get-MigrationManagerPlan {
    <#
    .SYNOPSIS
    Every migration plan with its VMs, or one by name or ID.
    #>
    [CmdletBinding()] param([string]$Name)
    if ($Name) { return (Invoke-MigrationManagerApi -Path "plans/$Name").plan }
    (Invoke-MigrationManagerApi -Path plans).plans
}

function Get-MigrationManagerJob {
    <# .SYNOPSIS Every replication job, or one by its server's name. #>
    [CmdletBinding()] param([string]$Name)
    if ($Name) { return (Invoke-MigrationManagerApi -Path "jobs/$Name").job }
    (Invoke-MigrationManagerApi -Path jobs).jobs
}

function Invoke-PlanAction([string]$Plan, [string]$Action, [string[]]$VM, [string]$Confirm, [Nullable[datetime]]$At) {
    $body = @{ vms = @($VM) }
    if ($Confirm) { $body.confirm = $Confirm }
    if ($At) { $body.at = $At.Value.ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ') }
    Invoke-MigrationManagerApi -Path "plans/$Plan/$Action" -Method POST -Body $body
}

function Invoke-JobAction([string]$Job, [string]$Action, [string]$Confirm, [Nullable[datetime]]$At) {
    $body = @{}
    if ($Confirm) { $body.confirm = $Confirm }
    if ($At) { $body.at = $At.Value.ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ') }
    Invoke-MigrationManagerApi -Path "jobs/$Job/$Action" -Method POST -Body $body
}

function Start-MigrationManagerSync {
    <#
    .SYNOPSIS
    Copies changes now: VMs of a migration plan, or a replication job.
    .EXAMPLE
    Start-MigrationManagerSync -Plan 'Wave one' -VM APP01, SQL01
    .EXAMPLE
    Start-MigrationManagerSync -Job FS01
    #>
    [CmdletBinding(SupportsShouldProcess = $true)]
    param([Parameter(ParameterSetName = 'Plan', Mandatory = $true)][string]$Plan,
        [Parameter(ParameterSetName = 'Plan')][string[]]$VM,
        [Parameter(ParameterSetName = 'Job', Mandatory = $true)][string]$Job)
    if ($Plan) {
        if (-not $VM) { $VM = @((Get-MigrationManagerPlan -Name $Plan).vms | ForEach-Object { $_.name }) }
        if ($PSCmdlet.ShouldProcess(($VM -join ', '), 'Sync')) { Invoke-PlanAction $Plan 'sync' $VM '' $null }
    } elseif ($PSCmdlet.ShouldProcess($Job, 'Sync')) { Invoke-JobAction $Job 'sync' '' $null }
}

function Start-MigrationManagerTest {
    <#
    .SYNOPSIS
    Starts a test: a plan VM's test cutover, or a replication job's test failover.
    -Confirm takes the plan's name, or the job's server name, as the window asks.
    #>
    [CmdletBinding()]
    param([Parameter(ParameterSetName = 'Plan', Mandatory = $true)][string]$Plan,
        [Parameter(ParameterSetName = 'Plan', Mandatory = $true)][string]$VM,
        [Parameter(ParameterSetName = 'Job', Mandatory = $true)][string]$Job,
        [Parameter(Mandatory = $true)][Alias('ConfirmName')][string]$Confirmation)
    if ($Plan) { Invoke-PlanAction $Plan 'test' @($VM) $Confirmation $null } else { Invoke-JobAction $Job 'failover' $Confirmation $null }
}

function Stop-MigrationManagerTest {
    <# .SYNOPSIS Ends a test cutover or test failover and removes its test VM. #>
    [CmdletBinding()]
    param([Parameter(ParameterSetName = 'Plan', Mandatory = $true)][string]$Plan,
        [Parameter(ParameterSetName = 'Plan', Mandatory = $true)][string]$VM,
        [Parameter(ParameterSetName = 'Job', Mandatory = $true)][string]$Job,
        [Parameter(Mandatory = $true)][Alias('ConfirmName')][string]$Confirmation)
    if ($Plan) { Invoke-PlanAction $Plan 'endtest' @($VM) $Confirmation $null } else { Invoke-JobAction $Job 'endfailover' $Confirmation $null }
}

function Start-MigrationManagerFailover {
    <# .SYNOPSIS Starts a replication job's test failover (the same as Start-MigrationManagerTest -Job). #>
    [CmdletBinding()]
    param([Parameter(Mandatory = $true)][string]$Job, [Parameter(Mandatory = $true)][Alias('ConfirmName')][string]$Confirmation)
    Invoke-JobAction $Job 'failover' $Confirmation $null
}

function Start-MigrationManagerCutover {
    <#
    .SYNOPSIS
    Cuts over plan VMs or a replication job, now or at -At.
    .DESCRIPTION
    Each plan VM's guest is shut down, its last changes are copied and the Hyper-V VM is created;
    a job's last changes are copied and the server is switched over. -Confirmation takes the plan's
    name, or the job's server name.
    .EXAMPLE
    Start-MigrationManagerCutover -Plan 'Wave one' -VM APP01 -Confirmation 'Wave one' -At (Get-Date '22:00')
    #>
    [CmdletBinding(SupportsShouldProcess = $true, ConfirmImpact = 'High')]
    param([Parameter(ParameterSetName = 'Plan', Mandatory = $true)][string]$Plan,
        [Parameter(ParameterSetName = 'Plan', Mandatory = $true)][string[]]$VM,
        [Parameter(ParameterSetName = 'Job', Mandatory = $true)][string]$Job,
        [Parameter(Mandatory = $true)][Alias('ConfirmName')][string]$Confirmation,
        [Nullable[datetime]]$At)
    $target = $Job
    if ($Plan) { $target = ($VM -join ', ') }
    if (-not $PSCmdlet.ShouldProcess($target, 'Cut over')) { return }
    if ($Plan) { Invoke-PlanAction $Plan 'cutover' $VM $Confirmation $At } else { Invoke-JobAction $Job 'cutover' $Confirmation $At }
}

function Start-MigrationManagerVerify {
    <# .SYNOPSIS Reads one plan VM's copies back against their hashes; -Wait waits for the result. #>
    [CmdletBinding()]
    param([Parameter(Mandatory = $true)][string]$Plan, [Parameter(Mandatory = $true)][string]$VM, [switch]$Wait)
    Invoke-PlanAction $Plan 'verify' @($VM) '' $null | Out-Null
    if (-not $Wait) { return (Get-MigrationManagerPlan -Name $Plan).vms | Where-Object { $_.name -eq $VM } }
    do {
        Start-Sleep -Seconds 10
        $row = (Get-MigrationManagerPlan -Name $Plan).vms | Where-Object { $_.name -eq $VM -or $_.id -eq $VM }
        $result = $null
        if ($row -and $row.PSObject.Properties['verify']) { $result = $row.verify }
    } while ($row -and (-not $result -or ($result.PSObject.Properties['running'] -and $result.running)))
    $row
}

function Suspend-MigrationManagerJob {
    <# .SYNOPSIS Pauses a replication job, a whole plan, or chosen VMs of a plan. #>
    [CmdletBinding()]
    param([Parameter(ParameterSetName = 'Plan', Mandatory = $true)][string]$Plan,
        [Parameter(ParameterSetName = 'Plan')][string[]]$VM,
        [Parameter(ParameterSetName = 'Plan')][Alias('ConfirmName')][string]$Confirmation,
        [Parameter(ParameterSetName = 'Job', Mandatory = $true)][string]$Job)
    if ($Job) { return Invoke-JobAction $Job 'pause' '' $null }
    if ($VM) { return Invoke-PlanAction $Plan 'pausevms' $VM '' $null }
    Invoke-PlanAction $Plan 'pause' @() $Confirmation $null
}

function Resume-MigrationManagerJob {
    <# .SYNOPSIS Resumes a replication job, a whole plan, or chosen VMs of a plan. #>
    [CmdletBinding()]
    param([Parameter(ParameterSetName = 'Plan', Mandatory = $true)][string]$Plan,
        [Parameter(ParameterSetName = 'Plan')][string[]]$VM,
        [Parameter(ParameterSetName = 'Job', Mandatory = $true)][string]$Job)
    if ($Job) { return Invoke-JobAction $Job 'resume' '' $null }
    if ($VM) { return Invoke-PlanAction $Plan 'resumevms' $VM '' $null }
    Invoke-PlanAction $Plan 'resume' @() '' $null
}

Export-ModuleMember -Function Connect-MigrationManager, Disconnect-MigrationManager, Invoke-MigrationManagerApi,
    Get-MigrationManagerStatus, Get-MigrationManagerServer, Get-MigrationManagerPlan, Get-MigrationManagerJob,
    Start-MigrationManagerSync, Start-MigrationManagerTest, Stop-MigrationManagerTest, Start-MigrationManagerFailover,
    Start-MigrationManagerCutover, Start-MigrationManagerVerify, Suspend-MigrationManagerJob, Resume-MigrationManagerJob
