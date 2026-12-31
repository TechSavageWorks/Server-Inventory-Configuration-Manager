# What a signed build signs, and the reuse of what was signed before
# (docs/CODE_SIGNING.md, rule 670). Every signature costs one of the account's
# monthly signatures: a file that is already signed and unchanged is never
# signed again. Dot-source this file; it only defines functions.

# Every script the application writes to disk and runs, except the
# baseline-protected collector and its wrapper, whose exact bytes are pinned
# (docs/verification).
function Get-ReleaseScriptNames {
    'Restore-ServerConfiguration.ps1','Migrate-FileShares.ps1','Invoke-ShareMigrationRemote.ps1','Invoke-FileFailover.ps1','Migrate-VmGuest.ps1','Build-ReceiverMedia.ps1','Move-HyperVVM.ps1','Read-HyperVHost.ps1','Repair-ConvertedDisk.ps1','Connect-HyperVTarget.ps1','Invoke-GuestRemote.ps1','Build-HyperVHost.ps1','Test-RolePreflight.ps1','Invoke-DcMigration.ps1','Update-CutoverDns.ps1','Connect-HyperVConsole.ps1','Read-ScreenText.ps1','Export-MigrationBundle.ps1','Invoke-ServerMoveRemote.ps1','Invoke-SqlMigration.ps1','Watch-HyperVPerformance.ps1','Invoke-RemoteDiscovery.ps1','Install-ReplicationAgent.ps1','Read-Directory.ps1','Set-Directory.ps1','Switch-ToCopy.ps1','MigrationManager.psm1','MigrationManager.psd1',
    'Expand-WindowsDrive.ps1','Invoke-NativeReplication.ps1','Complete-DcMove.ps1','Complete-Move.ps1'
}

# What a signature adds to a script: the first and last lines start with
# "# SIG # ", the lines of the signature between them only with "# ".
$script:SignatureBlock = '\A(\r\n)?# SIG # Begin signature block\r\n(# [A-Za-z0-9+/=]+\r\n)+# SIG # End signature block\r\n\z'

# Why a kept copy can't stand in for the source, or '' when it can.
function Test-SignedCopy {
    param([byte[]]$Source, [byte[]]$Signed)
    if ($Signed.Length -le $Source.Length) { return 'it is not longer than the source' }
    for ($i = 0; $i -lt $Source.Length; $i++) {
        if ($Signed[$i] -ne $Source[$i]) { return 'its text differs from the source' }
    }
    $rest = [Text.Encoding]::ASCII.GetString($Signed, $Source.Length, $Signed.Length - $Source.Length)
    if ($rest -cnotmatch $script:SignatureBlock) { return 'more than a signature follows the source' }
    return ''
}

# Puts the kept signed copy in place of each script whose source is the same.
# Returns Reused, Files (paths to sign), Keys (path to kept name) and Refused.
# Accept decides on the signature itself; only the test gives its own.
function Restore-SignedScripts {
    param(
        [Parameter(Mandatory)][string]$SourceFolder,
        [Parameter(Mandatory)][string]$Keep,
        [string[]]$Names = (Get-ReleaseScriptNames),
        [scriptblock]$Accept = { param($Signature) $Signature.Status -eq 'Valid' -and $Signature.TimeStamperCertificate }
    )
    New-Item -ItemType Directory $Keep -Force | Out-Null
    $files = @(); $reused = 0; $keys = @{}; $refused = @()
    foreach ($name in $Names) {
        $path = (Resolve-Path -LiteralPath (Join-Path $SourceFolder $name)).Path
        $source = [IO.File]::ReadAllBytes($path)
        $keys[$path] = "$name." + (Get-FileHash -Algorithm SHA256 -LiteralPath $path).Hash
        $copy = Join-Path $Keep $keys[$path]
        $why = 'none'
        if (Test-Path -LiteralPath $copy) {
            $signed = [IO.File]::ReadAllBytes($copy)
            $why = Test-SignedCopy -Source $source -Signed $signed
            if (-not $why) {
                [IO.File]::WriteAllBytes($path, $signed)
                $signature = Get-AuthenticodeSignature -FilePath $path
                if (-not (& $Accept $signature)) {
                    [IO.File]::WriteAllBytes($path, $source)
                    $why = "its signature is $($signature.Status)"
                }
            }
            if ($why) { $refused += "${name}: $why" }
        }
        if ($why) { $files += $path } else { $reused++ }
    }
    [pscustomobject]@{ Reused = $reused; Files = $files; Keys = $keys; Refused = $refused }
}

# Stops a release before it signs anything when the reuse didn't work: a kept
# copy of the same source was refused, or far more scripts need a signature
# than one version changes (the kept copies are gone). Reuse that silently
# finds nothing used 32 signatures in every build until 2026-12-30.
function Assert-SignatureUse {
    param([Parameter(Mandatory)]$Result, [int]$Most = 8, [switch]$AllowAll)
    Write-Output "Scripts unchanged since an earlier signed release: $($Result.Reused). To sign now: $(@($Result.Files).Count)."
    if ($AllowAll) { return }
    $how = 'Nothing was signed. If these signatures are really needed, start the release by hand with resign_scripts.'
    if (@($Result.Refused).Count) { throw "$(@($Result.Refused).Count) kept signed script(s) of the same source can't be used: $(@($Result.Refused) -join '; '). $how" }
    if (@($Result.Files).Count -gt $Most) { throw "$(@($Result.Files).Count) scripts need a new signature, more than the $Most allowed for one version. $how" }
}

# Files that earlier signed builds of this repository kept, from any branch.
# A build that can't read them goes on; Assert-SignatureUse decides.
function Save-KeptArtifact {
    param([Parameter(Mandatory)][string]$Name, [Parameter(Mandatory)][string]$Folder, [int]$Most = 1)
    $answer = gh api "repos/$env:GITHUB_REPOSITORY/actions/artifacts?name=$Name&per_page=30"
    if ($LASTEXITCODE -ne 0) { Write-Output "The kept files named $Name could not be listed."; return }
    # A pull request from a copy of the repository can't add to them.
    $kept = @((($answer -join "`n") | ConvertFrom-Json).artifacts | Where-Object { -not $_.expired -and $_.workflow_run.head_repository_id -eq $_.workflow_run.repository_id } | Select-Object -First $Most)
    foreach ($one in $kept) {
        gh run download $one.workflow_run.id -R $env:GITHUB_REPOSITORY -n $Name -D (Join-Path $Folder $one.id)
        if ($LASTEXITCODE -ne 0) { Write-Output "Kept files $($one.id) could not be read." }
    }
}

function Save-PublishedFile {
    param([Parameter(Mandatory)][string]$Name, [Parameter(Mandatory)][string]$Folder)
    gh release download -R $env:GITHUB_REPOSITORY -p $Name -D $Folder --clobber
    if ($LASTEXITCODE -ne 0) { Write-Output "$Name of the latest release could not be read." }
}

# Looks for signed copies of the scripts that the build's own cache lacks: in
# what other signed builds kept, then inside the published application, which
# embeds every script as it was signed and never expires.
function Find-SignedScripts {
    param([Parameter(Mandatory)][string]$Keep, [string]$Work = 'build\signed-elsewhere')
    python .\scripts\collect_signed_files.py scripts $Keep
    $lacking = @(Get-ReleaseScriptNames | Where-Object { -not (Test-Path -LiteralPath (Join-Path $Keep ("$_." + (Get-FileHash -Algorithm SHA256 -LiteralPath ".\src\app\$_").Hash))) })
    if ($lacking.Count) {
        Save-KeptArtifact -Name 'signed-scripts' -Folder (Join-Path $Work 'kept') -Most 5
        Save-PublishedFile -Name 'Server-Inventory-Configuration-Manager.exe' -Folder (Join-Path $Work 'published')
        New-Item -ItemType Directory (Join-Path $Work 'kept') -Force | Out-Null
        python .\scripts\collect_signed_files.py scripts $Keep --more (Join-Path $Work 'kept') --published (Join-Path $Work 'published\Server-Inventory-Configuration-Manager.exe')
    }
    $global:LASTEXITCODE = 0
}

# Puts an already signed copy in place of a program that was just built, when
# its bytes are the same apart from the signature. Returns whether it did.
function Restore-SignedProgram {
    param([Parameter(Mandatory)][string]$Path, [string[]]$Candidates,
        [scriptblock]$Accept = { param($Signature) $Signature.Status -eq 'Valid' -and $Signature.TimeStamperCertificate })
    foreach ($candidate in $Candidates) {
        if (-not (Test-Path -LiteralPath $candidate)) { continue }
        $signature = Get-AuthenticodeSignature -FilePath $candidate
        if (-not (& $Accept $signature)) { continue }
        python (Join-Path $PSScriptRoot 'collect_signed_files.py') program $Path $candidate $Path | Out-Null
        $same = $LASTEXITCODE -eq 0
        $global:LASTEXITCODE = 0
        if ($same) { return $true }
    }
    return $false
}

# Signs files with Azure Artifact Signing. One more try in a new process:
# after one bad answer of the signing service the tool's own tries fail on its
# locked copy (rule 604).
function Invoke-ReleaseSigning {
    param([Parameter(Mandatory)][string[]]$Files, [Parameter(Mandatory)][string]$Description)
    foreach ($try in 1..2) {
        sign code artifact-signing --artifact-signing-endpoint $env:SIGN_ENDPOINT --artifact-signing-account $env:SIGN_ACCOUNT --artifact-signing-certificate-profile $env:SIGN_PROFILE --azure-credential-type azure-cli --timestamp-url $env:SIGN_TIMESTAMP_URL --timestamp-digest SHA256 --file-digest SHA256 --description $Description --description-url "https://github.com/$env:GITHUB_REPOSITORY" @Files | Out-Host
        if ($LASTEXITCODE -eq 0) { return }
        if ($try -eq 1) { Write-Host 'Signing failed; trying once more.'; Start-Sleep -Seconds 20 }
    }
    throw "Signing failed: $Description"
}

function Assert-Signed {
    param([Parameter(Mandatory)][string]$Path)
    $signature = Get-AuthenticodeSignature -FilePath $Path
    if ($signature.Status -ne 'Valid') { throw "$Path is not validly signed: $($signature.Status) $($signature.StatusMessage)" }
    if (-not $signature.TimeStamperCertificate) { throw "$Path has no timestamp" }
}

# A program built just now: reuses its signed copy, or signs it once and keeps
# that copy for later builds under the hash of the unsigned program.
function Invoke-ProgramSigning {
    param([Parameter(Mandatory)][string]$Path, [Parameter(Mandatory)][string]$Description)
    $path = (Resolve-Path -LiteralPath $Path).Path
    $name = Split-Path $path -Leaf
    $label = "signed-$([IO.Path]::GetFileNameWithoutExtension($name))-" + (Get-FileHash -Algorithm SHA256 -LiteralPath $path).Hash.Substring(0, 32).ToLowerInvariant()
    $work = Join-Path (Get-Location) "build\signed-elsewhere\$label"
    Save-KeptArtifact -Name $label -Folder $work -Most 2 | Out-Host
    # Only a program without its own version number can be the published one.
    if ($name -eq 'Disk-Size-Calculator.exe') { Save-PublishedFile -Name $name -Folder (Join-Path $work 'published') | Out-Host }
    $candidates = @(Get-ChildItem -LiteralPath $work -Recurse -Filter $name -File -ErrorAction SilentlyContinue | ForEach-Object { $_.FullName })
    $reused = Restore-SignedProgram -Path $path -Candidates $candidates
    if (-not $reused) { Invoke-ReleaseSigning -Files $path -Description $Description }
    Assert-Signed $path
    Write-Host "$name was already signed: $reused"
    if (-not $reused) { "label=$label" | Out-File $env:GITHUB_OUTPUT -Append -Encoding utf8 }
}
