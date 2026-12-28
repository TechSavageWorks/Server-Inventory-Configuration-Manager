# Exercise real GPT recovery attributes, folder mounts, WIM verification,
# replacement and NTFS growth. Only the WinRE registration is simulated.
# Never call REAgentC, boot into an image, or touch the runner's own WinRE.
$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or
    $env:RUNNER_OS -ne 'Windows' -or -not $env:RUNNER_TEMP) {
    throw 'This test requires a disposable GitHub-hosted Windows runner.'
}
$WorkPath = Join-Path $env:RUNNER_TEMP ('SIMM-Fixture-' + [Guid]::NewGuid().ToString('N'))
$null = New-Item -Path $WorkPath -ItemType Directory
$image = Join-Path $WorkPath 'empty.vhdx'
$create = Join-Path $WorkPath 'create.txt'
[IO.File]::WriteAllText($create, ('create vdisk file="' + $image + '" maximum=4096 type=expandable' + [Environment]::NewLine), [Text.Encoding]::ASCII)
& "$env:SystemRoot\System32\diskpart.exe" /s $create
if ($LASTEXITCODE -ne 0 -or -not (Test-Path -LiteralPath $image)) { throw 'Failed to create a blank disposable disk.' }

$engine = Join-Path $PSScriptRoot '..\src\app\Expand-WindowsDrive.ps1'
$parse = $null
$ast = [Management.Automation.Language.Parser]::ParseFile((Resolve-Path -LiteralPath $engine).Path,[ref]$null,[ref]$parse)
if ($parse) { throw ($parse -join ' ') }
foreach ($fn in $ast.FindAll({param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst]},$false)) {
    if ($fn.Name -eq 'Invoke-GrowthReagent') { continue }
    if ($fn.Extent.Text -match 'reagentc\.exe') { throw 'A fixture must never call the real Windows registration tool.' }
    . ([scriptblock]::Create($fn.Extent.Text))
}
$script:reType = 'de94bba4-06d1-4d40-a16a-bfd50179d6ac'
$script:basicType = 'ebd0a0a2-b9e5-4433-87c0-68b6b72699c7'
$script:history = New-Object System.Collections.ArrayList
$script:backup = ''
$script:utf = New-Object Text.UTF8Encoding($false)
$Mode = 'Apply'
function Invoke-GrowthReagent([string[]]$Options) {
    switch ($Options[0]) {
        '/info' {
            if ($null -eq $script:registeredOffset) { return 'Windows RE status: Disabled' }
            $match = @(Get-Partition -DiskNumber $fixture.Number | Where-Object { $_.Offset -eq $script:registeredOffset })
            if ($match.Count -ne 1) { throw 'The fixture lost the registered partition.' }
            return ('Windows RE location: \\?\GLOBALROOT\device\harddisk' + $fixture.Number + '\partition' + $match[0].PartitionNumber + '\Recovery\WindowsRE')
        }
        '/disable' { $script:registeredOffset = $null }
        '/setreimage' {
            $dir = $Options[2]
            if (-not (Test-Path -LiteralPath (Join-Path $dir 'Winre.wim'))) { throw 'Missing test image.' }
            $root = (Split-Path -Parent (Split-Path -Parent $dir)) + '\'
            $match = @(Get-Partition -DiskNumber $fixture.Number | Where-Object { $_.AccessPaths -contains $root })
            if ($match.Count -ne 1 -or $match[0].Offset -eq $originalOffset) { throw 'Wrong mount for test registration.' }
            $script:pendingOffset = $match[0].Offset
        }
        '/enable' {
            if (-not $script:pendingOffset) { throw 'The fixture has no new registration.' }
            $script:registeredOffset = $script:pendingOffset
        }
        default { throw 'Unknown registration request.' }
    }
}

$payload = Join-Path $WorkPath 'Payload'
$null = New-Item -Path $payload -ItemType Directory
$bytes = New-Object byte[] (18MB)
$rng = [Security.Cryptography.RandomNumberGenerator]::Create()
try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
[IO.File]::WriteAllBytes((Join-Path $payload 'data.bin'),$bytes)
$wim = Join-Path $WorkPath 'fixture.wim'
& "$env:SystemRoot\System32\dism.exe" /English /Capture-Image ("/ImageFile:" + $wim) ("/CaptureDir:" + $payload) /Name:SIMMFixture /Compress:none
if ($LASTEXITCODE -ne 0) { throw 'Unable to generate a synthetic WIM file.' }

try {
    $disks = @(Mount-DiskImage -ImagePath $image -PassThru | Get-Disk)
    if ($disks.Count -ne 1) { throw 'The disposable disk did not attach.' }
    $fixture = $disks[0]
    if ($fixture.IsSystem -or $fixture.IsBoot -or $fixture.Number -lt 1 -or $fixture.Size -ne 4GB -or
        $fixture.PartitionStyle -ne 'RAW' -or $fixture.BusType -ne 'File Backed Virtual') { throw 'Wrong fixture disk.' }
    Initialize-Disk -InputObject $fixture -PartitionStyle GPT
    $fixture = Get-DiskImage -ImagePath $image | Get-Disk
    if ($fixture.IsBoot -or $fixture.IsSystem -or $fixture.PartitionStyle -ne 'GPT') { throw 'Incorrect fixture layout.' }
    $os = New-Partition -DiskNumber $fixture.Number -Size 384MB -AssignDriveLetter
    if ($os.DiskNumber -ne $fixture.Number -or $os.IsBoot -or $os.IsSystem -or $os.DriveLetter -notmatch '^[D-Z]$') { throw 'Incorrect test volume.' }
    $null = Format-Volume -Partition $os -FileSystem NTFS -NewFileSystemLabel SimmFixture -Confirm:$false
    $marker = ([string]$os.DriveLetter) + ':\retain.txt'
    [IO.File]::WriteAllText($marker, 'unchanged')
    $key = Get-GrowthDiskKey $fixture
    $old = New-Partition -DiskNumber $fixture.Number -Size 512MB -Offset ($os.Offset + $os.Size) -AssignDriveLetter:$false
    if ($old.DiskNumber -ne $fixture.Number -or $old.IsSystem -or $old.IsBoot -or $old.Offset -ne ($os.Offset + $os.Size)) { throw 'Wrong recovery fixture.' }
    $null = Format-Volume -Partition $old -FileSystem NTFS -NewFileSystemLabel SimmRecovery -Confirm:$false
    Use-GrowthMount $old {
        param($Root)
        $dir = Join-Path $Root 'Recovery\WindowsRE'
        [void][IO.Directory]::CreateDirectory($dir)
        [IO.File]::Copy($wim,(Join-Path $dir 'Winre.wim'))
    }
    $old = Set-GrowthRecoveryType $old $key
    $originalOffset = $old.Offset
    $script:registeredOffset = $old.Offset
    $plan = @{facts=@{system=$true;recovery=$old.PartitionNumber};bytes=2GB;recoveryBytes=1GB}
    $moved = Move-GrowthRecovery $plan $os $fixture
    $os = Confirm-GrowthPartition $os $key
    Resize-Partition -InputObject $os -Size $plan.bytes -Confirm:$false
    Update-Disk -Number $fixture.Number
    $final = @(Get-DiskImage -ImagePath $image | Get-Disk | Get-Partition)
    $kept = @($final | Where-Object { $_.Offset -eq $os.Offset -and $_.Size -eq $plan.bytes })
    $res = @($final | Where-Object { (Get-GrowthKind $fixture $_) -eq 'recovery' })
    if ($kept.Count -ne 1 -or $res.Count -ne 1 -or $res[0].Offset -ne (3GB - 1MB) -or
        (Get-GrowthLetter $res[0]) -or $moved.Digest -ne (Get-GrowthHash $wim) -or
        [IO.File]::ReadAllText($marker) -ne 'unchanged') { throw 'Unexpected layout, file or image after relocation.' }
    Confirm-GrowthRecovery $res[0] $moved.Digest
    Write-Output 'PASS: synthetic recovery moved and verified on a disposable VHDX. NTFS grew and file contents survived.'
} finally {
    if ((Get-DiskImage -ImagePath $image).Attached) { Dismount-DiskImage -ImagePath $image | Out-Null }
}
