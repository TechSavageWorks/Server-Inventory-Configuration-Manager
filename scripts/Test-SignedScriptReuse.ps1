# Checks the reuse of signed scripts (Restore-SignedScripts.ps1) without the
# signing service. A self-signed certificate made for this test gives real
# signature blocks. With -KeptCopies the copies that releases really signed are
# checked against today's sources too; -Published takes them out of the latest
# published application, and checks the reuse of a signed program on it.
param([string]$KeptCopies = '', [switch]$Published)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Restore-SignedScripts.ps1')
$root = Split-Path $PSScriptRoot -Parent
$work = Join-Path $root 'build\signed-script-reuse'
if (Test-Path -LiteralPath $work) { Remove-Item -LiteralPath $work -Recurse -Force }
$sources = Join-Path $work 'src'; $keep = Join-Path $work 'keep'
New-Item -ItemType Directory $sources, $keep -Force | Out-Null
function Check([bool]$Condition, [string]$What) { if (-not $Condition) { throw "FAIL: $What" }; Write-Output "PASS: $What" }
function Refuses([scriptblock]$Run) { try { & $Run | Out-Null; return '' } catch { return $_.Exception.Message } }
$names = @(Get-ReleaseScriptNames)
function Reset-Sources { foreach ($n in $names) { Copy-Item -LiteralPath (Join-Path $root "src\app\$n") -Destination $sources -Force } }

$certificate = New-SelfSignedCertificate -Type CodeSigningCert -Subject 'CN=Signed script reuse test' -CertStoreLocation Cert:\CurrentUser\My
try {
    $mine = { param($Signature) $Signature.SignerCertificate -and $Signature.SignerCertificate.Thumbprint -eq $certificate.Thumbprint -and $Signature.Status -ne 'HashMismatch' }.GetNewClosure()
    Reset-Sources
    $first = Restore-SignedScripts -SourceFolder $sources -Keep $keep -Accept $mine
    Check ($first.Reused -eq 0 -and $first.Files.Count -eq $names.Count) 'Without kept copies every script is listed'
    Check ((Refuses { Assert-SignatureUse $first }) -match 'more than the 8 allowed') 'That many new signatures stop the release'
    Check (-not (Refuses { Assert-SignatureUse $first -AllowAll })) 'A release started for it may sign them all'
    foreach ($path in $first.Files) {
        Set-AuthenticodeSignature -FilePath $path -Certificate $certificate -HashAlgorithm SHA256 | Out-Null
        Copy-Item -LiteralPath $path -Destination (Join-Path $keep $first.Keys[$path])
    }
    Reset-Sources
    $again = Restore-SignedScripts -SourceFolder $sources -Keep $keep -Accept $mine
    Check ($again.Reused -eq $names.Count -and $again.Files.Count -eq 0) "All $($names.Count) unchanged scripts are reused"
    Check (-not (Refuses { Assert-SignatureUse $again })) 'Then nothing stops the release'

    Reset-Sources
    [IO.File]::AppendAllText((Join-Path $sources $names[0]), "# changed`n")
    $one = Restore-SignedScripts -SourceFolder $sources -Keep $keep -Accept $mine
    Check ($one.Reused -eq $names.Count - 1 -and $one.Files.Count -eq 1 -and -not $one.Refused.Count) 'Only the changed script is signed'

    # A kept copy with anything but a signature after the source is refused.
    Reset-Sources
    $victim = Join-Path $keep $first.Keys[(Resolve-Path -LiteralPath (Join-Path $sources $names[1])).Path]
    [IO.File]::AppendAllText($victim, "Write-Output 'added'`r`n")
    $bad = Restore-SignedScripts -SourceFolder $sources -Keep $keep -Accept $mine
    Check ($bad.Reused -eq $names.Count - 1 -and $bad.Refused.Count -eq 1) 'A copy with a line after its signature is refused'
    Check ((Refuses { Assert-SignatureUse $bad }) -match 'more than a signature follows') 'A refused copy of the same source stops the release and says why'

    # The default rule wants a valid, timestamped signature.
    Reset-Sources
    $strict = Restore-SignedScripts -SourceFolder $sources -Keep $keep
    Check ($strict.Reused -eq 0) 'The test certificate is never accepted for a release'
    $untouched = $true
    foreach ($n in $names) { if ((Get-FileHash -LiteralPath (Join-Path $sources $n)).Hash -ne (Get-FileHash -LiteralPath (Join-Path $root "src\app\$n")).Hash) { $untouched = $false } }
    Check $untouched 'A refused copy leaves the source as it was'
} finally {
    Remove-Item -LiteralPath "Cert:\CurrentUser\My\$($certificate.Thumbprint)" -Force -ErrorAction SilentlyContinue
}

if ($KeptCopies -and @(Get-ChildItem -LiteralPath $KeptCopies -File -ErrorAction SilentlyContinue).Count) {
    Reset-Sources
    $copies = Join-Path $work 'released'
    Copy-Item -LiteralPath $KeptCopies -Destination $copies -Recurse
    $real = Restore-SignedScripts -SourceFolder $sources -Keep $copies
    Write-Output "Copies signed by releases: $($real.Reused) of $($names.Count) scripts reused; $($real.Files.Count) changed since."
    Check (-not $real.Refused.Count) "No copy signed by a release is refused $($real.Refused -join '; ')"
    Check ($real.Reused -gt 0) 'The copies signed by releases are found'
} else { Write-Output 'No copies signed by a release are available here, so only the test signatures were checked.' }

if ($Published) {
    $release = Join-Path $work 'published'
    $app = Join-Path $release 'Server-Inventory-Configuration-Manager.exe'
    Save-PublishedFile -Name 'Server-Inventory-Configuration-Manager.exe' -Folder $release
    Check (Test-Path -LiteralPath $app) 'The latest published application is read'
    $copies = Join-Path $work 'from-published'
    python (Join-Path $PSScriptRoot 'collect_signed_files.py') scripts $copies --published $app
    Check ($LASTEXITCODE -eq 0) 'Its embedded scripts are read'
    Reset-Sources
    $real = Restore-SignedScripts -SourceFolder $sources -Keep $copies
    Write-Output "Scripts taken from the published application: $($real.Reused) of $($names.Count); $($real.Files.Count) changed since."
    Check (-not $real.Refused.Count) "Their signatures are valid and timestamped $($real.Refused -join '; ')"
    Assert-SignatureUse $real

    # The same way a release goes, from the root of the repository.
    $searched = Join-Path $work 'searched'
    New-Item -ItemType Directory $searched -Force | Out-Null
    Find-SignedScripts -Keep $searched -Work (Join-Path $work 'elsewhere')
    Reset-Sources
    Assert-SignatureUse (Restore-SignedScripts -SourceFolder $sources -Keep $searched)

    # The published application as it was before it was signed.
    $plain = Join-Path $work 'unsigned.exe'
    $strip = "import sys; sys.path.insert(0, sys.argv[1]); import collect_signed_files as c; open(sys.argv[3], 'wb').write(c.without_signature(open(sys.argv[2], 'rb').read())[0])"
    python -c $strip $PSScriptRoot $app $plain
    Check ((Get-AuthenticodeSignature -FilePath $plain).Status -eq 'NotSigned') 'The unsigned program has no signature'
    $bytes = [IO.File]::ReadAllBytes($plain); $bytes[$bytes.Length - 100000] = $bytes[$bytes.Length - 100000] -bxor 1
    $changed = Join-Path $work 'changed.exe'; [IO.File]::WriteAllBytes($changed, $bytes)
    Check (-not (Restore-SignedProgram -Path $changed -Candidates $app)) 'A program with one changed byte is not taken for the signed one'
    Check (-not (Restore-SignedProgram -Path $plain -Candidates $plain)) 'An unsigned copy is never used'
    Check (Restore-SignedProgram -Path $plain -Candidates $app) 'The same program reuses its signed copy'
    Check ((Get-AuthenticodeSignature -FilePath $plain).Status -eq 'Valid') 'The reused program is validly signed'

    # The release's own step: it finds the kept copy under the hash of the
    # unsigned program. There is no signing client here, so signing would fail.
    $program = Join-Path $work 'Server-Inventory-Configuration-Manager.exe'
    python -c $strip $PSScriptRoot $app $program
    $label = 'signed-Server-Inventory-Configuration-Manager-' + (Get-FileHash -Algorithm SHA256 -LiteralPath $program).Hash.Substring(0, 32).ToLowerInvariant()
    $kept = Join-Path $root "build\signed-elsewhere\$label\1"
    New-Item -ItemType Directory $kept -Force | Out-Null
    Copy-Item -LiteralPath $app -Destination $kept
    Push-Location $root
    try { Invoke-ProgramSigning -Path $program -Description 'Test' } finally { Pop-Location }
    Check ((Get-FileHash -LiteralPath $program).Hash -eq (Get-FileHash -LiteralPath $app).Hash) 'A second build of the same program is not signed again'
}
exit 0
