# Windows PowerShell 5.1. Operates only in the isolated source VM, after
# its operator has selected a scratch VHDX and a disposable OS overlay.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidateSet('Inspect','Install','Detach','Clean')][string]$Action,
    [Parameter(Mandatory)][ValidatePattern('^[0-9A-F]{32}$')][string]$DiskId,
    [Parameter(Mandatory)][guid]$PartitionId,
    [Parameter(Mandatory)][string]$InstanceId,
    [Parameter(Mandatory)][ValidatePattern('^[0-9A-F]{64}$')][string]$BuildHash
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$base = 'C:\SIMM909Driver'
$name = 'SimmVolLab'
$image = "$env:SystemRoot\System32\drivers\$name.sys"
$binary = "\SystemRoot\System32\drivers\$name.sys"
$service = "HKLM:\SYSTEM\CurrentControlSet\Services\$name"
$stage = "$PSScriptRoot\$name.sys"
$receipt = "$PSScriptRoot\installed.json"

if ($env:COMPUTERNAME -ne 'SIMM909-SRC' -or -not [Environment]::Is64BitProcess -or
    (Split-Path -Parent $PSScriptRoot) -ne $base -or
    (Split-Path -Leaf $PSScriptRoot) -notmatch '^driver-\d{3}$') { throw 'Wrong lab context' }
$kvp = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Virtual Machine\Guest\Parameters'
$cs = Get-CimInstance Win32_ComputerSystem
$os = Get-CimInstance Win32_OperatingSystem
if ($kvp.VirtualMachineName -ne $env:COMPUTERNAME -or $kvp.PhysicalHostName -ne 'DESKTOP' -or
    $cs.Model -ne 'Virtual Machine' -or $cs.Manufacturer -ne 'Microsoft Corporation' -or
    $os.BuildNumber -ne '26100' -or $os.ProductType -ne 3 -or (Confirm-SecureBootUEFI) -or
    -not ((& bcdedit.exe /enum '{current}') -match '^testsigning\s+Yes\s*$')) {
    throw 'Requires the disposable test-signing guest'
}
$part = Get-Partition -DriveLetter X
$disk = Get-Disk -Number $part.DiskNumber
if (@(Get-Disk).Count -ne 2 -or $disk.UniqueId -ne $DiskId -or $disk.Size -ne 256MB -or
    $disk.Location -notlike '*LUN 4' -or $disk.FriendlyName -ne 'Msft Virtual Disk' -or
    $disk.PartitionStyle -ne 'GPT' -or $disk.IsBoot -or $disk.IsSystem -or $disk.IsReadOnly -or
    $part.IsBoot -or $part.IsSystem -or $part.IsShadowCopy -or $part.IsHidden -or
    $part.Offset -ne 24MB -or $part.Size -ne 224MB -or [guid]$part.Guid -ne $PartitionId -or
    $PartitionId -eq [guid]::Empty -or $InstanceId -notmatch '\ASTORAGE\\VOLUME\\\{[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\}#0000000001800000\z') {
    throw 'Wrong virtual disk or partition'
}
foreach ($p in @($base,$PSScriptRoot,$stage)) {
    if ((Get-Item -LiteralPath $p).Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw 'Lab staging paths cannot be links'
    }
}
if (-not ('LabVolume' -as [type])) {
    Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
using System.Text;
public static class LabVolume {
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode)]
    static extern uint QueryDosDevice(string drive, StringBuilder path, int size);
    [DllImport("cfgmgr32.dll", CharSet=CharSet.Unicode)]
    static extern uint CM_Locate_DevNodeW(out uint node, string id, uint flags);
    [DllImport("cfgmgr32.dll", CharSet=CharSet.Unicode)]
    static extern uint CM_Set_DevNode_Registry_PropertyW(uint node, uint property,
        byte[] data, uint count, uint flags);
    public static string Target() {
        var b = new StringBuilder(512);
        if (QueryDosDevice("X:", b, b.Capacity) == 0) throw new Exception("Missing X:");
        return b.ToString();
    }
    public static void Bind(string id, bool add) {
        uint node;
        if (CM_Locate_DevNodeW(out node, id, 0) != 0) throw new Exception("Missing volume");
        byte[] data = add ? Encoding.Unicode.GetBytes("SimmVolLab\0\0") : null;
        // CM_DRP_UPPERFILTERS on this devnode only. Never write the class list.
        uint rc = CM_Set_DevNode_Registry_PropertyW(node, 0x12, data,
            add ? (uint)data.Length : 0, 0);
        if (rc != 0) throw new Exception("Volume binding failed " + rc);
    }
}
"@
}
function Confirm-ScratchNode {
    $node = @(Get-PnpDevice -Class Volume -PresentOnly | Where-Object InstanceId -eq $InstanceId)
    if ($node.Count -ne 1) { throw 'Expected one present volume' }
    $pdo = Get-PnpDeviceProperty -InstanceId $InstanceId -KeyName DEVPKEY_Device_PDOName
    if ($pdo.Data -ne [LabVolume]::Target()) { throw 'X: and PnP instance disagree' }
    $upper = Get-PnpDeviceProperty -InstanceId $InstanceId -KeyName DEVPKEY_Device_UpperFilters
    if ($upper.Type -eq 'Empty') { return $false }
    if (@($upper.Data).Count -ne 1 -or $upper.Data[0] -ne $name) { throw 'Unexpected device filters' }
    return $true
}
$bound = Confirm-ScratchNode
if ($Action -eq 'Inspect') {
    $node = Get-PnpDevice -InstanceId $InstanceId
    $driver = Get-Service -Name $name -ErrorAction SilentlyContinue
    [pscustomobject]@{
        Guest = $env:COMPUTERNAME
        Drive = 'X'
        Volume = $node.Status
        Bound = $bound
        Driver = if ($driver) { $driver.Status } else { 'Absent' }
    }
    return
}

if ($Action -eq 'Install') {
    if ($bound -or (Test-Path -LiteralPath $service) -or (Test-Path -LiteralPath $receipt) -or
        (Test-Path -LiteralPath $image) -or (Get-FileHash -LiteralPath $stage).Hash -ne $BuildHash) {
        throw 'Occupied lab resource or unexpected unsigned input'
    }
    # A restored OS can reuse a PnP name across new disks. Reject stale
    # builds before creating a certificate or service. The driver performs
    # its own comparison with the underlying GPT partition on power-up.
    $compiled = [Text.Encoding]::Unicode.GetString([IO.File]::ReadAllBytes($stage))
    if (-not $compiled.Contains($PartitionId.ToString('B').ToUpperInvariant()) -or
        -not $compiled.Contains($InstanceId.ToUpperInvariant())) { throw 'Wrong compiled lab identity' }
    $cert = New-SelfSignedCertificate -Type CodeSigningCert -Subject "CN=SIMM909 disposable $($BuildHash.Substring(0,20))" -CertStoreLocation Cert:\LocalMachine\My -KeyExportPolicy NonExportable -HashAlgorithm SHA256 -NotAfter (Get-Date).AddDays(3)
    $root = [Security.Cryptography.X509Certificates.X509Store]::new('Root','LocalMachine')
    $copied = $created = $trusted = $registered = $false
    try {
        $root.Open('ReadWrite')
        $root.Add([Security.Cryptography.X509Certificates.X509Certificate2]::new($cert.RawData))
        $trusted = $true
        $signed = Set-AuthenticodeSignature -FilePath $stage -Certificate $cert -HashAlgorithm SHA256 -IncludeChain Signer
        if ($signed.Status -ne 'Valid' -or $signed.SignerCertificate.Thumbprint -ne $cert.Thumbprint) {
            throw "Guest signing failed $($signed.Status) $($signed.StatusMessage)"
        }
        $hash = (Get-FileHash -LiteralPath $stage).Hash
        [IO.File]::Copy($stage, $image, $false)
        $copied = $true
        if ((Get-FileHash -LiteralPath $image).Hash -ne $hash) { throw 'Driver copy failed' }
        & sc.exe create $name type= kernel start= demand error= normal binPath= $binary
        if ($LASTEXITCODE -ne 0) { throw 'Service creation failed' }
        $created = $true
        [pscustomobject]@{
            Build = $BuildHash
            Signed = $hash
            Thumbprint = $cert.Thumbprint
            Device = $InstanceId
        } | ConvertTo-Json | Set-Content -LiteralPath $receipt -Encoding ASCII
        if (Confirm-ScratchNode) { throw 'Unexpected filter change' }
        [LabVolume]::Bind($InstanceId, $true)
        $registered = $true
        if (-not (Confirm-ScratchNode)) { throw 'Binding did not persist' }
        Write-Output "Bound the guest-signed driver to X: only. Signed SHA256 $hash"
    } catch {
        # Never remove a service that a device could still depend on.
        if (-not $registered -and -not (Confirm-ScratchNode)) {
            if ($created) { & sc.exe delete $name }
            if ($copied -and (Get-FileHash -LiteralPath $image).Hash -eq $hash) {
                Remove-Item -LiteralPath $image
            }
            if ($trusted) { $root.Remove($cert) }
        }
        throw
    } finally {
        $root.Close()
        Remove-Item -LiteralPath "Cert:\LocalMachine\My\$($cert.Thumbprint)" -DeleteKey
    }
    return
}

$r = Get-Content -LiteralPath $receipt -Raw | ConvertFrom-Json
$settings = Get-ItemProperty -LiteralPath $service
if ($r.Build -ne $BuildHash -or $r.Device -ne $InstanceId -or
    $settings.ImagePath -ne $binary -or $settings.Type -ne 1 -or $settings.Start -ne 3 -or
    $r.Thumbprint -notmatch '^[0-9A-F]{40}$' -or
    (Get-FileHash -LiteralPath $image).Hash -ne $r.Signed -or
    (Get-AuthenticodeSignature -FilePath $image).SignerCertificate.Thumbprint -ne $r.Thumbprint) {
    throw 'Installed artifacts no longer match the guest receipt'
}
if ($Action -eq 'Detach') {
    if (-not $bound) { throw 'No binding to remove' }
    [LabVolume]::Bind($InstanceId, $false)
    if (Confirm-ScratchNode) { throw 'Still bound' }
    Write-Output 'Removed the device binding. Restart the scratch device or the guest before cleanup.'
    return
}
if ($bound -or (Get-Service -Name $name).Status -ne 'Stopped') { throw 'Driver still in use' }
$ca = Get-Item -LiteralPath "Cert:\LocalMachine\Root\$($r.Thumbprint)"
if ($ca.Subject -ne "CN=SIMM909 disposable $($BuildHash.Substring(0,20))") { throw 'Unexpected trust entry' }
& sc.exe delete $name
if ($LASTEXITCODE -ne 0) { throw 'Could not remove driver service' }
Remove-Item -LiteralPath $image
Remove-Item -LiteralPath $ca.PSPath
Write-Output 'Removed the stopped guest driver and its temporary trust entry.'
