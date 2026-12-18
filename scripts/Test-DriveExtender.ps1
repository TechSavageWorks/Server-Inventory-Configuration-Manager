[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][string]$ExecutablePath,
    [Parameter(Mandatory=$true)][string]$ExpectedVersion,
    [switch]$RequireSignature
)
$ErrorActionPreference='Stop'
$path=(Resolve-Path -LiteralPath $ExecutablePath).Path
$info=[Diagnostics.FileVersionInfo]::GetVersionInfo($path)
if($info.ProductName -ne 'Drive Extender' -or $info.FileDescription -ne 'Drive Extender' -or
   $info.OriginalFilename -ne 'Extend-Windows-Drive.exe' -or $info.FileVersion -ne $ExpectedVersion -or
   $info.ProductVersion -ne $ExpectedVersion){throw 'Drive Extender identity or version mismatch.'}
if($RequireSignature){
    $signature=Get-AuthenticodeSignature -FilePath $path
    if($signature.Status -ne 'Valid' -or -not $signature.TimeStamperCertificate){
        throw "Drive Extender needs a valid timestamped signature. Status $($signature.Status)"
    }
}
Write-Host "Drive Extender $ExpectedVersion identity verified."
