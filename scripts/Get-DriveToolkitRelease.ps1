# Downloads a published Drive Toolkit release the way the program's own update
# does, checks it, and puts it where the tests look (rule 469). Without
# -Version it is the version this source would publish.
param([string]$Version = (Get-Content "$PSScriptRoot\..\release\DRIVE_TOOLKIT").Trim(), [string]$Out = '.\build\Drive-Toolkit.exe')
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$from = "https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/download/drive-toolkit-v$Version"
$null = New-Item -ItemType Directory (Split-Path $Out) -Force
$manifest = Invoke-RestMethod "$from/update-manifest.json" -UseBasicParsing
if ($manifest.version -ne $Version) { throw "The release of $Version says it is $($manifest.version)" }
Invoke-WebRequest "$from/Drive-Toolkit.exe" -OutFile $Out -UseBasicParsing
$hash = (Get-FileHash $Out).Hash
if ($hash -ne $manifest.asset.sha256) { throw "The program is $hash, the release says $($manifest.asset.sha256)" }
$signature = Get-AuthenticodeSignature -FilePath $Out
if ($signature.Status -ne 'Valid' -or -not $signature.TimeStamperCertificate) { throw "Not validly signed: $($signature.StatusMessage)" }
Write-Host "Published $Version, SHA-256 $hash, signed by $($signature.SignerCertificate.Subject)"
