# Synthetic test only. Load selected package helpers, never a collector,
# scheduled task command, restore operation or engine entry point.
param([Parameter(Mandatory=$true)][string]$FixtureDirectory)
$ErrorActionPreference = 'Stop'
$root = Join-Path $PSScriptRoot '..\src\app'
$helpers = @{
    'Export-MigrationBundle.ps1' = @('Write-ProtectedBundle')
    'Restore-ServerConfiguration.ps1' = @(
        'Write-Utf8File', 'Get-FileSha256', 'Get-SnapshotDigest', 'Read-PackageSnapshot',
        'Convert-PackageText', 'Initialize-Package', 'Get-PackageFile', 'Get-RelativePackagePath',
        'Test-PackageFile', 'Get-SecretKeys', 'Protect-SecretText', 'Unprotect-SecretBytes',
        'Initialize-Bundle', 'Open-BundleSecrets', 'New-RestoreComponent', 'New-RestoreItem',
        'Get-TaskTrustIssue', 'Assert-TaskPath', 'Read-VerifiedTask', 'Get-TasksComponent',
        'Remove-ItemData'
    )
}
foreach ($engine in $helpers.Keys) {
    $tokens = $null; $errors = $null
    $tree = [System.Management.Automation.Language.Parser]::ParseFile((Join-Path $root $engine), [ref]$tokens, [ref]$errors)
    if ($errors) { throw ($errors | Out-String) }
    $definitions = $tree.FindAll({ param($n) $n -is [System.Management.Automation.Language.FunctionDefinitionAst] }, $true)
    foreach ($fn in $definitions) {
        if ($helpers[$engine] -contains $fn.Name) { . ([scriptblock]::Create($fn.Extent.Text)) }
        if ($fn.Name -eq 'Restore-Task') {
            if ($fn.Extent.Text -notmatch '\$Data\.xml' -or $fn.Extent.Text -match 'Get-Content|ReadAllText|ReadAllBytes|\$Data\.path') {
                throw 'Registration must consume only the verified snapshot.'
            }
        }
    }
}
function Test-CommandAvailable { return $true }
function Convert-AccountName { param($Name) return $Name }
function Assert { param($Ok, $What) if (-not $Ok) { throw $What } }
function Save-InventoryManifest {
    [pscustomobject]@{
        RelativePath = $taskFile; LengthBytes = (Get-Item -LiteralPath $xmlPath).Length
        SHA256 = Get-FileSha256 $xmlPath
    } | Export-Csv -LiteralPath $index -NoTypeInformation -Encoding UTF8
}
function Save-BundleManifest {
    $rows = foreach ($name in @('Bundle.json', 'Secrets.simmsec', 'Passphrase-Check.simmsec')) {
        $file = Join-Path $folder $name
        [pscustomobject]@{ RelativePath = '09-Migration-Bundle\' + $name; SHA256 = Get-FileSha256 $file }
    }
    $rows | Export-Csv -LiteralPath (Join-Path $folder 'Bundle-Manifest.csv') -NoTypeInformation -Encoding UTF8
}
function Read-Fixture {
    $script:Manifest = @{}; $script:ManifestLengths = @{}; $script:HashCache = @{}
    $script:BundleManifest = @{}; $script:BundlePrefix = '09-migration-bundle\'
    $script:Bundle = $null; $script:Secrets = $null; $script:PassphraseState = 'none'
    $script:ManifestDigest = ''; $script:BundleDigest = ''; $script:TaskBytesRemaining = 64MB
    Initialize-Package $FixtureDirectory
    Initialize-Bundle
    Open-BundleSecrets
    return Get-TasksComponent
}
$script:SameComputer = $true
$script:ProtectedTasksOnly = $false
$script:SecretMagic = [Text.Encoding]::ASCII.GetBytes('SIMMSEC1')
$script:SecretIterations = 200000
$script:Passphrase = ''
$taskFile = '05-Software-Services-Tasks\Scheduled-Task-XML-Custom\fixture.xml'
$xmlPath = Join-Path $FixtureDirectory $taskFile
$index = Join-Path $FixtureDirectory 'SHA256-Manifest.csv'
$folder = Join-Path $FixtureDirectory '09-Migration-Bundle'
$xml = '<Task><RegistrationInfo><URI>\Fixture</URI></RegistrationInfo><Principals><Principal><UserId>FixtureUser</UserId><RunLevel>LeastPrivilege</RunLevel></Principal></Principals><Triggers><TimeTrigger><StartBoundary>2001-01-01</StartBoundary></TimeTrigger></Triggers><Actions><Exec><Command>example-task</Command></Exec></Actions></Task>'
[void][IO.Directory]::CreateDirectory((Join-Path $FixtureDirectory '00-Summary'))
[void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($xmlPath))
[IO.File]::WriteAllText($xmlPath, $xml, [Text.Encoding]::Unicode)
Save-InventoryManifest
# By default an ordinary package restores its tasks like everything else, and a
# file that no longer matches the package's list is still refused (rule 372).
$ordinary = Read-Fixture
Assert ($ordinary.available -and $ordinary.impact -eq 'normal' -and $ordinary.items[0].defaultSelected -and $ordinary.items[0].id -eq 'tasks:fixture.xml') ('An ordinary package lost its tasks. ' + $ordinary.blockedReason)
Assert ($ordinary.items[0].data.xml -ceq $xml) 'The default restore did not read the task.'
[IO.File]::WriteAllText($xmlPath, $xml.Replace('example-task', 'changed-task'), [Text.Encoding]::Unicode)
Assert (-not (Read-Fixture).items[0].available) 'A changed task file was offered.'
[IO.File]::WriteAllText($xmlPath, $xml, [Text.Encoding]::Unicode)
$script:ProtectedTasksOnly = $true
$ordinary = Read-Fixture
Assert (-not $ordinary.available -and $ordinary.blockedReason -match 'protected package') 'An ordinary manifest authorized a task.'
$fixtureKey = [Guid]::NewGuid().ToString()
$metadata = @{ schema = 1; source = @{ computer = 'Fixture' } }
Write-ProtectedBundle $FixtureDirectory $folder $metadata @{ schema = 1 } $fixtureKey
Save-BundleManifest
Assert (-not (Read-Fixture).available) 'A locked package authorized a task.'
$script:Passphrase = [Guid]::NewGuid().ToString()
Assert (-not (Read-Fixture).available -and $script:PassphraseState -eq 'wrong') 'The wrong passphrase was accepted.'
$script:Passphrase = $fixtureKey
$trusted = Read-Fixture
Assert $trusted.available ('A trusted task was rejected. ' + $trusted.blockedReason + ' ' + $script:BundleMessage)
$item = $trusted.items[0]
Assert ($item.available -and -not $item.defaultSelected -and $item.detail -match 'example-task.*FixtureUser.*LeastPrivilege.*TimeTrigger') 'Task review information is missing.'
Assert ($item.id.Contains($script:ManifestDigest) -and $item.id.Contains($script:BundleDigest)) 'The reviewed item is not bound to its package.'
$sealed = $script:Secrets
$script:Secrets = @{ schema = 1 }
Assert (-not (Get-TasksComponent).available) 'An older bundle authorized a task without authenticating it.'
$script:Secrets = $sealed
[IO.File]::WriteAllText($xmlPath, $xml.Replace('example-task', 'changed-task'), [Text.Encoding]::Unicode)
Assert ($item.data.xml -ceq $xml) 'The reviewed task changed with its on-disk definition.'
Assert (-not (Get-TasksComponent).available) 'A different task with the same length passed verification.'
[void](Remove-ItemData @($trusted))
Assert (-not $item.ContainsKey('data')) 'The UI scan included internal task XML.'
Save-InventoryManifest
Assert (-not (Read-Fixture).available) 'A replacement inventory manifest authorized a different task.'
[IO.File]::WriteAllText($xmlPath, $xml, [Text.Encoding]::Unicode)
Save-InventoryManifest
Write-Utf8File -Path (Join-Path $folder 'Bundle.json') -Text '{"schema":1,"source":{"computer":"OtherFixture"}}'
Save-BundleManifest
Assert (-not (Read-Fixture).available) 'A replacement mapping and public bundle manifest authorized a task.'
