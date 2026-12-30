# The PowerShell scripts a release signs, and the reuse of the copies that
# earlier releases signed (docs/CODE_SIGNING.md). Every signature costs one of
# the account's monthly signatures, so a script is signed only when its source
# changed. Dot-source this file; it only defines functions and signs nothing.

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
