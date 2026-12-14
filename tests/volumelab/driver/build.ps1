# Compile only. No registration, signing, loading or execution.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Packages,
    [Parameter(Mandatory)][string]$Output,
    [Parameter(Mandatory)][string]$InstanceId,
    [Parameter(Mandatory)][guid]$PartitionId,
    [Parameter(Mandatory)][string]$Msvc,
    [string]$SecondInstanceId,
    [guid]$SecondPartitionId
)
$ErrorActionPreference = 'Stop'
$Packages = (Resolve-Path -LiteralPath $Packages).ProviderPath
$Msvc = (Resolve-Path -LiteralPath $Msvc).ProviderPath
$Output = (Resolve-Path -LiteralPath $Output).ProviderPath
$kit = '10.0.26100.6584'
$inc = '10.0.26100.0'
$wdk = "$Packages\microsoft.windows.wdk.x64\$kit\c"
$sdk = "$Packages\microsoft.windows.sdk.cpp\$kit\c"
$tools = "$Msvc\bin\Hostx64\x64"
if (-not [Environment]::Is64BitProcess) { throw 'Use x64 PowerShell' }
if (Get-ChildItem -LiteralPath $Output -Force) { throw 'Use an empty output directory' }
$pattern = '\ASTORAGE\\VOLUME\\\{[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\}#0000000001800000\z'
if ($PartitionId -eq [guid]::Empty -or $InstanceId -notmatch $pattern) {
    throw 'Expected a new GPT partition and its disposable PnP instance at 24 MiB'
}
function Get-LabTarget([string]$Letter, [string]$Device, [guid]$Partition) {
    $literal = $Device.ToUpperInvariant().Replace('\', '\\')
    $gpt = $Partition.ToString('B').ToUpperInvariant()
    return ('    { L"' + $Letter + '", L"' + $literal + '", L"' + $gpt + '" },')
}
$targets = @('static const LAB_TARGET Targets[] = {', (Get-LabTarget X $InstanceId $PartitionId))
if ($PSBoundParameters.ContainsKey('SecondInstanceId') -or $PSBoundParameters.ContainsKey('SecondPartitionId')) {
    if ($SecondInstanceId -notmatch $pattern -or $SecondInstanceId -eq $InstanceId -or
        -not $SecondPartitionId -or $SecondPartitionId -eq [guid]::Empty -or $SecondPartitionId -eq $PartitionId) {
        throw 'Expected a distinct second PnP instance and GPT partition'
    }
    $targets += Get-LabTarget Y $SecondInstanceId $SecondPartitionId
}
Set-Content -Encoding ASCII -LiteralPath "$Output\labtarget.h" -Value ($targets + '};')

$cc = @(
    '/nologo', '/c', '/TC', '/kernel', '/Zl', '/O2', '/Oi', '/GS', '/guard:cf',
    '/Z7', '/W4', '/WX', '/external:W0', '/external:anglebrackets', '/Zp8',
    '/D_AMD64_', '/DAMD64', '/D_WIN32_WINNT=0x0A00', "/I$Output",
    '/DNTDDI_VERSION=0x0A000002', '/DKMDF_VERSION_MAJOR=1', '/DKMDF_VERSION_MINOR=19',
    "/I$wdk\Include\wdf\kmdf\1.19", "/I$wdk\Include\$inc\km",
    "/I$wdk\Include\$inc\shared", "/I$sdk\Include\$inc\shared", "/I$Msvc\include",
    "/I$sdk\Include\$inc\ucrt"
)
$ld = @(
    '/nologo', '/driver', '/machine:x64', '/kernel', '/subsystem:native,10.00',
    '/entry:FxDriverEntry', '/nodefaultlib', '/incremental:no', '/debug:full', '/wx',
    '/opt:ref', '/opt:icf', '/guard:cf', '/dynamicbase', '/nxcompat', '/brepro',
    '/pdbaltpath:SimmVolLab.pdb', '/out:SimmVolLab.sys', '/pdb:SimmVolLab.pdb',
    "/libpath:$wdk\Lib\$inc\km\x64", "/libpath:$wdk\Lib\wdf\kmdf\x64\1.19",
    'wdfdriverentry.lib', 'wdfldr.lib', 'bufferoverflowfastfailk.lib',
    'ntoskrnl.lib', 'hal.lib', 'wmilib.lib', 'wdmsec.lib'
)
Push-Location -LiteralPath $Output
try {
    & "$tools\cl.exe" @cc "$PSScriptRoot\filter.c" "$PSScriptRoot\capture.c" "$PSScriptRoot\control.c"
    if ($LASTEXITCODE -ne 0) { throw 'Driver compile failed' }
    & "$tools\link.exe" @ld filter.obj capture.obj control.obj
    if ($LASTEXITCODE -ne 0) { throw 'Driver link failed' }
    Get-FileHash -Algorithm SHA256 -LiteralPath .\SimmVolLab.sys
} finally {
    Pop-Location
}
