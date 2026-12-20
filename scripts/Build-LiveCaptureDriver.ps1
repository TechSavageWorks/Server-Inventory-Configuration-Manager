<#
.SYNOPSIS
  Builds simmcap.sys (the live capture volume filter) and test-signs it for
  disposable lab VMs (rule 342). Never used by a release.

.DESCRIPTION
  Finds a Visual Studio or Build Tools installation with the Windows Driver
  Kit. When the WDK toolset is missing it adds the C++ tools, the Windows SDK
  and the Windows Driver Kit component (Microsoft.Windows.DriverKit) to that
  installation, or installs Build Tools 2022 when there is none. It then
  builds the Release x64 driver, signs the .sys and .cat with a throwaway
  self-signed "SIMM Lab Test Driver" certificate and writes the package and
  the certificate to -Output. The private key never leaves the machine's
  CurrentUser store and is removed at the end.

  Loading the result needs test-signing mode (bcdedit /set testsigning on),
  which belongs only on disposable lab VMs. Nothing shipped needs it.
#>
param(
    [string]$Output = (Join-Path $PSScriptRoot '..\build\simmcap-lab'),
    [string]$Packages = (Join-Path $PSScriptRoot '..\build\wdk-packages')
)
# The SDK and WDK headers, libraries and tools come from these pinned NuGet
# packages; Visual Studio supplies only the compiler and the driver toolset.
# Each WDK's build tasks match one Visual Studio: 26100 has them for 2022 (17),
# 28000 for 18. The version is picked below from the installation found.
$WdkVersions = @{ 17 = '10.0.26100.6584'; 18 = '10.0.28000.3231' }
$NuGetPackages = 'Microsoft.Windows.SDK.CPP', 'Microsoft.Windows.SDK.CPP.x64', 'Microsoft.Windows.WDK.x64'
$ErrorActionPreference = 'Stop'
$root = Resolve-Path (Join-Path $PSScriptRoot '..')
$project = Join-Path $root 'src\driver\simmcap\simmcap.vcxproj'
$vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'

function Find-Install {
    if (-not (Test-Path $vswhere)) { return $null }
    $path = & $vswhere -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
    if (-not $path) { $path = & $vswhere -latest -products * -property installationPath }
    return $path
}

function Test-Wdk([string]$install) {
    if (-not $install) { return $false }
    $toolset = Get-ChildItem -Path (Join-Path $install 'MSBuild\Microsoft\VC') -Recurse -Directory -Filter 'WindowsKernelModeDriver10.0' -ErrorAction SilentlyContinue
    return [bool]$toolset
}

$components = @('Microsoft.VisualStudio.Component.VC.Tools.x86.x64', 'Microsoft.Windows.DriverKit')
$install = Find-Install
if (-not (Test-Wdk $install)) {
    $adds = $components | ForEach-Object { '--add', $_ }
    # An existing installation is changed with its own installer, which knows
    # its version (Visual Studio 2022 or later); a machine without one gets
    # Build Tools 2022 from Microsoft's signed bootstrapper.
    $setup = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\setup.exe'
    if ($install -and (Test-Path $setup)) {
        Write-Host "Adding the driver kit to $install"
        $setupArgs = @('modify', '--installPath', "`"$install`"") + $adds + @('--quiet', '--norestart')
    } else {
        $setup = Join-Path $env:TEMP 'vs_buildtools.exe'
        Invoke-WebRequest -UseBasicParsing 'https://aka.ms/vs/17/release/vs_buildtools.exe' -OutFile $setup
        Write-Host 'Installing Build Tools 2022 with the driver kit'
        $setupArgs = @('--quiet', '--norestart', '--wait') + $adds
    }
    $sig = Get-AuthenticodeSignature $setup
    if ($sig.Status -ne 'Valid' -or $sig.SignerCertificate.Subject -notmatch 'O=Microsoft Corporation') {
        throw "The Visual Studio installer is not signed by Microsoft ($($sig.Status))."
    }
    $p = Start-Process -FilePath $setup -ArgumentList $setupArgs -Wait -PassThru
    if ($p.ExitCode -notin 0, 3010) {
        $log = Get-ChildItem $env:TEMP -Filter 'dd_*.log' -ErrorAction SilentlyContinue | Sort-Object LastWriteTime -Descending | Select-Object -First 1
        if ($log) { Write-Host "--- $($log.Name)"; Get-Content $log.FullName -Tail 60 | Write-Host }
        throw "Visual Studio setup exited with $($p.ExitCode)."
    }
    # The installer can hand the work to a background process: wait for it.
    $deadline = (Get-Date).AddMinutes(40)
    while ((Get-Process -Name setup, vs_installer, vs_installershell, vs_setup_bootstrapper -ErrorAction SilentlyContinue) -and (Get-Date) -lt $deadline) {
        Start-Sleep -Seconds 10
    }
    $install = Find-Install
    if (-not (Test-Wdk $install)) {
        Write-Host '--- Driver kit components in this installation'
        & $vswhere -latest -products * -include packages -format json | Select-String -Pattern 'DriverKit|WDK' | Select-Object -First 20 | Write-Host
        Write-Host '--- Kernel toolsets'
        Get-ChildItem -Path (Join-Path $install 'MSBuild\Microsoft\VC') -Recurse -Directory -Filter 'WindowsKernelModeDriver*' -ErrorAction SilentlyContinue | ForEach-Object { Write-Host $_.FullName }
        throw 'The Windows Driver Kit toolset is still missing after setup.'
    }
}

$vsMajor = [int](([string](& $vswhere -path $install -property installationVersion)).Split('.')[0])
$WdkVersion = $WdkVersions[$vsMajor]
if (-not $WdkVersion) { throw "No pinned WDK for Visual Studio $vsMajor; add one to WdkVersions." }
Write-Host "Visual Studio $vsMajor, WDK $WdkVersion"
foreach ($id in $NuGetPackages) {
    $dir = Join-Path $Packages $id
    $stamp = Join-Path $dir '.version'
    if ((Test-Path $stamp) -and (Get-Content $stamp) -eq $WdkVersion) { continue }
    if (Test-Path $dir) { Remove-Item -Recurse -Force $dir }
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $lower = $id.ToLowerInvariant()
    $zip = Join-Path $Packages "$lower.$WdkVersion.zip"
    Write-Host "Downloading $id $WdkVersion"
    Invoke-WebRequest -UseBasicParsing "https://api.nuget.org/v3-flatcontainer/$lower/$WdkVersion/$lower.$WdkVersion.nupkg" -OutFile $zip
    Expand-Archive -Path $zip -DestinationPath $dir -Force
    Remove-Item $zip
    Set-Content -Path $stamp -Value $WdkVersion
}

$msbuild = Join-Path $install 'MSBuild\Current\Bin\amd64\MSBuild.exe'
# DriverVer must rise with every build, or pnputil keeps the old driver file.
$driverBuild = if ($env:GITHUB_RUN_NUMBER) { [int]$env:GITHUB_RUN_NUMBER } else { [int]((Get-Date).ToUniversalTime() - [datetime]'2026-01-01').TotalHours }
& $msbuild $project /nologo /m /p:Configuration=Release /p:Platform=x64 /p:SimmWdkPackages="$((Resolve-Path $Packages).Path)" /p:SimmDriverBuild=$driverBuild
if ($LASTEXITCODE -ne 0) { throw "MSBuild failed with $LASTEXITCODE." }

# MSBuild writes to src\driver\simmcap\x64\Release (ignored by git). The
# catalog is made here from exactly the two files the package holds.
$release = Join-Path $root 'src\driver\simmcap\x64\Release'
New-Item -ItemType Directory -Force -Path $Output | Out-Null
foreach ($file in 'simmcap.sys', 'simmcap.inf', 'simmcap.pdb') {
    $path = Join-Path $release $file
    if (-not (Test-Path $path)) {
        if ($file -eq 'simmcap.pdb') { continue }
        Get-ChildItem -Path $release -Recurse -ErrorAction SilentlyContinue | ForEach-Object { Write-Host $_.FullName }
        throw "$file was not produced."
    }
    Copy-Item -Path $path -Destination $Output -Force
}
$inf2cat = Get-ChildItem -Path $Packages -Recurse -Filter 'inf2cat.exe' | Select-Object -First 1
& $inf2cat.FullName "/driver:$((Resolve-Path $Output).Path)" '/os:10_X64,Server10_X64' /verbose
if ($LASTEXITCODE -ne 0) { throw "Inf2Cat failed with $LASTEXITCODE." }
$package = Get-Item (Join-Path $Output 'simmcap.sys')
$dir = $package.DirectoryName
$signtool = Get-ChildItem -Path $Packages -Recurse -Filter signtool.exe |
    Where-Object { $_.DirectoryName -match '\\x64$' } | Sort-Object FullName -Descending | Select-Object -First 1

$cert = New-SelfSignedCertificate -Type CodeSigningCert -Subject 'CN=SIMM Lab Test Driver' `
    -CertStoreLocation Cert:\CurrentUser\My -NotAfter (Get-Date).AddDays(30) -KeyExportPolicy NonExportable
try {
    foreach ($file in @('simmcap.sys', 'simmcap.cat')) {
        $path = Join-Path $dir $file
        if (-not (Test-Path $path)) { throw "$file was not produced." }
        & $signtool.FullName sign /fd sha256 /sha1 $cert.Thumbprint /s My $path
        if ($LASTEXITCODE -ne 0) { throw "signtool failed on $file." }
    }
    Export-Certificate -Cert $cert -FilePath (Join-Path $dir 'SIMM-Lab-Test-Driver.cer') | Out-Null
} finally {
    Remove-Item -Path ("Cert:\CurrentUser\My\" + $cert.Thumbprint) -DeleteKey -ErrorAction SilentlyContinue
}
Set-Content -Path (Join-Path $dir 'LAB-ONLY.txt') -Value @(
    'simmcap.sys test build: for disposable lab VMs only.',
    'It loads only with test signing on (bcdedit /set testsigning on) after trusting SIMM-Lab-Test-Driver.cer.',
    'Never install it on a customer or production server.')
Get-FileHash -Algorithm SHA256 (Join-Path $dir 'simmcap.sys') | Format-List
Write-Host "Lab package: $dir"
