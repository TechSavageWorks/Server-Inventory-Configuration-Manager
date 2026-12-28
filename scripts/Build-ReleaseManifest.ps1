[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][string]$ExecutablePath,
    [string]$OutputDirectory=(Join-Path $PSScriptRoot '..\dist'),
    [string]$ExpectedVersion=''
)

$ErrorActionPreference='Stop'
$ExecutablePath=[IO.Path]::GetFullPath($ExecutablePath)
$OutputDirectory=[IO.Path]::GetFullPath($OutputDirectory)

& (Join-Path $PSScriptRoot 'Test-Source.ps1') -ExpectedVersion $ExpectedVersion
if([string]::IsNullOrWhiteSpace($ExpectedVersion)){
    $main=[IO.File]::ReadAllText((Join-Path $PSScriptRoot '..\src\app\main.go'))
    $ExpectedVersion=[regex]::Match($main,'appVersion\s*=\s*"(?<v>\d+\.\d+\.\d+(-test\.[1-9]\d*)?)"').Groups['v'].Value
}
& (Join-Path $PSScriptRoot 'Test-Binary.ps1') -ExecutablePath $ExecutablePath -ExpectedVersion $ExpectedVersion

if(Test-Path -LiteralPath $OutputDirectory){Remove-Item -LiteralPath $OutputDirectory -Recurse -Force}
New-Item -Path $OutputDirectory -ItemType Directory -Force|Out-Null

$assetName='Server-Inventory-Configuration-Manager.exe'
$assetPath=Join-Path $OutputDirectory $assetName
Copy-Item -LiteralPath $ExecutablePath -Destination $assetPath -Force
$hash=(Get-FileHash -LiteralPath $assetPath -Algorithm SHA256).Hash.ToLowerInvariant()
$checksumPath=$assetPath+'.sha256.txt'
"$hash  $assetName"|Set-Content -LiteralPath $checksumPath -Encoding ASCII

$svgName='Server-Inventory-Configuration-Manager.svg'
$svgPath=Join-Path $OutputDirectory $svgName
Copy-Item -LiteralPath (Join-Path $PSScriptRoot '..\src\app\assets\icons\server-inventory.svg') -Destination $svgPath
$svgHash=(Get-FileHash -LiteralPath $svgPath -Algorithm SHA256).Hash.ToLowerInvariant()
"$svgHash  $svgName"|Set-Content -LiteralPath ($svgPath+'.sha256.txt') -Encoding ASCII

$masterName='Server-Inventory-Configuration-Manager-Illustrator.svg'
$masterPath=Join-Path $OutputDirectory $masterName
Copy-Item -LiteralPath (Join-Path $PSScriptRoot '..\src\app\assets\icons\source\server-inventory-illustrator.svg') -Destination $masterPath
$masterHash=(Get-FileHash -LiteralPath $masterPath -Algorithm SHA256).Hash.ToLowerInvariant()
"$masterHash  $masterName"|Set-Content -LiteralPath ($masterPath+'.sha256.txt') -Encoding ASCII

$previewName='Report-Preview.png'
$previewPath=Join-Path $OutputDirectory $previewName
$previewSource=Join-Path $PSScriptRoot '..\build\report-validation\report-summary.png'
if(-not (Test-Path -LiteralPath $previewSource -PathType Leaf)){throw 'Run report browser validation before building release assets.'}
Copy-Item -LiteralPath $previewSource -Destination $previewPath
$previewHash=(Get-FileHash -LiteralPath $previewPath -Algorithm SHA256).Hash.ToLowerInvariant()
"$previewHash  $previewName"|Set-Content -LiteralPath ($previewPath+'.sha256.txt') -Encoding ASCII

$appPreviewName='Application-Preview.png'
$appPreviewPath=Join-Path $OutputDirectory $appPreviewName
$appPreviewSource=Join-Path $PSScriptRoot '..\build\workspace-validation\setup-desktop.png'
if(-not (Test-Path -LiteralPath $appPreviewSource -PathType Leaf)){throw 'Run application workspace validation before building release assets.'}
Copy-Item -LiteralPath $appPreviewSource -Destination $appPreviewPath
$appPreviewHash=(Get-FileHash -LiteralPath $appPreviewPath -Algorithm SHA256).Hash.ToLowerInvariant()
"$appPreviewHash  $appPreviewName"|Set-Content -LiteralPath ($appPreviewPath+'.sha256.txt') -Encoding ASCII

$notesPath=Join-Path (Join-Path $PSScriptRoot '..\docs\release-notes') ($ExpectedVersion+'.md')
# notes: the release's main bullets (before its first "## " heading), shown in full in the
# update window (rule 332; installs of 3.6.17 and older show the first three in the update
# bar). details: the bullets under the later headings ("Also in this release").
$plainNote={param($line)(((($line -replace '^\s*-\s+','') -replace '\[([^\]]*)\]\([^)]*\)','$1') -replace '(\*\*|__)(.+?)(\*\*|__)','$2') -replace '`','').Trim()}
$mainNotes=@();$detailNotes=@();$inDetails=$false
if(Test-Path -LiteralPath $notesPath -PathType Leaf){
    foreach($line in @(Get-Content -LiteralPath $notesPath)){
        if($line -match '^##\s'){$inDetails=$true;continue}
        if($line -notmatch '^\s*-\s+'){continue}
        $text=& $plainNote $line
        if(-not $text){continue}
        if($inDetails){$detailNotes+=$text}else{$mainNotes+=$text}
    }
}
$notes=@($mainNotes|Select-Object -First 8)
$details=@((@($mainNotes|Select-Object -Skip 8)+$detailNotes)|Select-Object -First 20)
$allNotesCount=$mainNotes.Count+$detailNotes.Count
# Release and asset URLs keep the old owner: installs of 3.5.10 and older accept only
# TechSavage1989 in a manifest, and GitHub redirects those addresses to TechSavageWorks.
# 3.5.11 and later accept either owner.
$manifestOwner='TechSavage1989'
$manifest=[ordered]@{
    schema_version=1
    app_id='Server-Inventory-Configuration-Manager'
    version=$ExpectedVersion
    published_at=(Get-Date).ToUniversalTime().ToString('o')
    release_url="https://github.com/$manifestOwner/Server-Inventory-Configuration-Manager/releases/tag/v$ExpectedVersion"
    notes=$notes
    details=$details
    read_more=($allNotesCount -gt $notes.Count)
    asset=[ordered]@{
        name=$assetName
        url="https://github.com/$manifestOwner/Server-Inventory-Configuration-Manager/releases/download/v$ExpectedVersion/$assetName"
        sha256=$hash
        size=(Get-Item -LiteralPath $assetPath).Length
    }
}
[IO.File]::WriteAllText((Join-Path $OutputDirectory 'update-manifest.json'),($manifest|ConvertTo-Json -Depth 8),(New-Object Text.UTF8Encoding($false)))
Write-Host "Release assets created in $OutputDirectory"
Write-Host "Version: $ExpectedVersion"
Write-Host "SHA-256: $hash"
