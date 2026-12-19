# Windows PowerShell 5.1. Operates only in the isolated source VM, after
# its operator has selected a scratch VHDX and a disposable OS overlay.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidateSet('Inspect','Install','Verify','Detach','Clean')][string]$Action,
    [Parameter(Mandatory)][ValidatePattern('^[0-9A-F]{32}$')][string]$DiskId,
    [Parameter(Mandatory)][guid]$PartitionId,
    [Parameter(Mandatory)][string]$InstanceId,
    [Parameter(Mandatory)][ValidatePattern('^[0-9A-F]{64}$')][string]$BuildHash,
    [ValidateSet('14393','17763','20348','26100')][string]$ExpectedBuild = '26100',
    [ValidatePattern('^[0-9A-F]{32}$')][string]$SecondDiskId,
    [guid]$SecondPartitionId,
    [string]$SecondInstanceId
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
    $os.BuildNumber -ne $ExpectedBuild -or $os.ProductType -ne 3 -or (Confirm-SecureBootUEFI) -or
    -not ((& bcdedit.exe /enum '{current}') -match '^testsigning\s+Yes\s*$')) {
    throw 'Requires the disposable test-signing guest'
}
$targets = @([pscustomobject]@{
    Letter = 'X'; Lun = 4; Disk = $DiskId; Partition = $PartitionId; Instance = $InstanceId
})
if ($PSBoundParameters.ContainsKey('SecondDiskId') -or $PSBoundParameters.ContainsKey('SecondPartitionId') -or
    $PSBoundParameters.ContainsKey('SecondInstanceId')) {
    if (-not $SecondDiskId -or -not $SecondPartitionId -or -not $SecondInstanceId -or
        $SecondDiskId -eq $DiskId -or $SecondPartitionId -eq $PartitionId -or $SecondInstanceId -eq $InstanceId) {
        throw 'Expected two complete, distinct scratch identities'
    }
    $targets += [pscustomobject]@{
        Letter = 'Y'; Lun = 5; Disk = $SecondDiskId; Partition = $SecondPartitionId; Instance = $SecondInstanceId
    }
}
if (@(Get-Disk).Count -ne (1 + $targets.Count)) { throw 'Unexpected disk count' }
function Confirm-ScratchDisk($Target) {
    $part = Get-Partition -DriveLetter $Target.Letter
    $disk = Get-Disk -Number $part.DiskNumber
    if ($disk.UniqueId -ne $Target.Disk -or $disk.Size -ne 256MB -or
        $disk.Location -notlike "*LUN $($Target.Lun)" -or $disk.FriendlyName -ne 'Msft Virtual Disk' -or
        $disk.PartitionStyle -ne 'GPT' -or $disk.IsBoot -or $disk.IsSystem -or $disk.IsReadOnly -or
        $part.IsBoot -or $part.IsSystem -or $part.IsShadowCopy -or $part.IsHidden -or
        $part.Offset -ne 24MB -or $part.Size -ne 224MB -or [guid]$part.Guid -ne $Target.Partition -or
        $Target.Partition -eq [guid]::Empty -or
        $Target.Instance -notmatch '\ASTORAGE\\VOLUME\\\{[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\}#0000000001800000\z') {
        throw 'Wrong virtual disk or partition'
    }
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
    public static string Target(string letter) {
        if (letter != "X" && letter != "Y") throw new Exception("Unexpected drive");
        var b = new StringBuilder(512);
        if (QueryDosDevice(letter + ":", b, b.Capacity) == 0) throw new Exception("Missing scratch drive");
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
function Confirm-ScratchNode($Target) {
    Confirm-ScratchDisk $Target
    $node = @(Get-PnpDevice -Class Volume -PresentOnly | Where-Object InstanceId -eq $Target.Instance)
    if ($node.Count -ne 1) { throw 'Expected one present volume' }
    $pdo = Get-PnpDeviceProperty -InstanceId $Target.Instance -KeyName DEVPKEY_Device_PDOName
    if ($pdo.Data -ne [LabVolume]::Target($Target.Letter)) { throw 'Scratch volume and PnP instance disagree' }
    $upper = Get-PnpDeviceProperty -InstanceId $Target.Instance -KeyName DEVPKEY_Device_UpperFilters
    if ($upper.Type -eq 'Empty') { return $false }
    if (@($upper.Data).Count -ne 1 -or $upper.Data[0] -ne $name) { throw 'Unexpected device filters' }
    return $true
}
$bound = @($targets | Where-Object { Confirm-ScratchNode $_ })
if ($Action -eq 'Inspect') {
    $driver = Get-Service -Name $name -ErrorAction SilentlyContinue
    foreach ($target in $targets) {
        [pscustomobject]@{
            Guest = $env:COMPUTERNAME
            Drive = $target.Letter
            Volume = (Get-PnpDevice -InstanceId $target.Instance).Status
            Bound = $bound -contains $target
            Driver = if ($driver) { $driver.Status } else { 'Absent' }
        }
    }
    return
}

if ($Action -eq 'Install') {
    if ($bound.Count -or (Test-Path -LiteralPath $service) -or (Test-Path -LiteralPath $receipt) -or
        (Test-Path -LiteralPath $image) -or (Get-FileHash -LiteralPath $stage).Hash -ne $BuildHash) {
        throw 'Occupied lab resource or unexpected unsigned input'
    }
    # A restored OS can reuse a PnP name across new disks. Reject stale
    # builds before creating a certificate or service. The driver performs
    # its own comparison with the underlying GPT partition on power-up.
    $compiled = [Text.Encoding]::Unicode.GetString([IO.File]::ReadAllBytes($stage))
    foreach ($target in $targets) {
        $binding = $target.Letter + [char]0 + $target.Instance.ToUpperInvariant() + [char]0 +
            $target.Partition.ToString('B').ToUpperInvariant() + [char]0
        if (-not $compiled.Contains($binding)) { throw 'Wrong compiled lab identity' }
    }
    if ($targets.Count -eq 1 -and $compiled.Contains(('Y' + [char]0 + 'STORAGE\VOLUME\'))) {
        throw 'Unexpected second compiled identity'
    }
    $cert = New-SelfSignedCertificate -Type CodeSigningCert -Subject "CN=SIMM909 disposable $($BuildHash.Substring(0,20))" -CertStoreLocation Cert:\LocalMachine\My -KeyExportPolicy NonExportable -HashAlgorithm SHA256 -NotAfter (Get-Date).AddDays(3)
    $root = [Security.Cryptography.X509Certificates.X509Store]::new('Root','LocalMachine')
    $copied = $created = $trusted = $false
    $registered = @()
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
            BuildNumber = $ExpectedBuild
            Targets = $targets
        } | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath $receipt -Encoding ASCII
        foreach ($target in $targets) {
            if (Confirm-ScratchNode $target) { throw 'Unexpected filter change' }
            [LabVolume]::Bind($target.Instance, $true)
            $registered += $target
            if (-not (Confirm-ScratchNode $target)) { throw 'Binding did not persist' }
        }
        Write-Output "Bound the guest-signed driver to $($targets.Letter -join ', ') only. Signed SHA256 $hash"
    } catch {
        # Never remove a service that a device could still depend on.
        foreach ($target in $registered) {
            if (Confirm-ScratchNode $target) { [LabVolume]::Bind($target.Instance, $false) }
        }
        if (-not @($targets | Where-Object { Confirm-ScratchNode $_ }).Count) {
            if ($created) { & sc.exe delete $name }
            if ($copied -and (Get-FileHash -LiteralPath $image).Hash -eq $hash) {
                Remove-Item -LiteralPath $image
            }
            if ($trusted) { $root.Remove($cert) }
            if ($created -and (Test-Path -LiteralPath $receipt)) { Remove-Item -LiteralPath $receipt }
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
if ($r.Build -ne $BuildHash -or $r.Device -ne $InstanceId -or $r.BuildNumber -ne $ExpectedBuild -or
    @($r.Targets).Count -ne $targets.Count -or
    $settings.ImagePath -ne $binary -or $settings.Type -ne 1 -or $settings.Start -ne 3 -or
    $r.Thumbprint -notmatch '^[0-9A-F]{40}$' -or
    (Get-FileHash -LiteralPath $image).Hash -ne $r.Signed -or
    (Get-AuthenticodeSignature -FilePath $image).SignerCertificate.Thumbprint -ne $r.Thumbprint) {
    throw 'Installed artifacts no longer match the guest receipt'
}
foreach ($target in $targets) {
    $matchesTarget = @($r.Targets | Where-Object {
        $_.Letter -eq $target.Letter -and $_.Lun -eq $target.Lun -and $_.Disk -eq $target.Disk -and
        [guid]$_.Partition -eq $target.Partition -and $_.Instance -eq $target.Instance
    })
    if ($matchesTarget.Count -ne 1) { throw 'Installed scratch identity mismatch' }
}
if ($Action -eq 'Verify') {
    # A device filter registration can be pending a restart. Check the live
    # stack on every volume, including the OS and hidden partitions.
    if ($bound.Count -ne $targets.Count -or (Get-Service -Name $name).Status -ne 'Running' -or
        (Get-AuthenticodeSignature -FilePath $image).Status -ne 'Valid' -or
        (Get-FileHash -LiteralPath $stage).Hash -ne $r.Signed -or
        (Test-Path -LiteralPath "Cert:\LocalMachine\My\$($r.Thumbprint)")) {
        throw 'Expected a running, signed guest filter with no retained signing key'
    }
    # DEVPKEY_Device_Stack from devpkey.h. Use the numeric key on older guests.
    $key = '{540b947e-8b40-45bc-a8a2-6a0b894cbda2} 14'
    $expectedStack = "*\Driver\volsnap|\Driver\$name|\Driver\volume|\Driver\volmgr*"
    if ($os.BuildNumber -eq '14393') {
        # Server 2016 wraps the one verified module on both sides. Require
        # the exact standard one-boot observation for this lab image.
        $verifying = & verifier.exe /query | Out-String
        if ($LASTEXITCODE -ne 0 -or $verifying -notmatch 'Verifier Flags:\s+0x000209bb\b' -or
            [regex]::Matches($verifying, 'MODULE:').Count -ne 1 -or
            $verifying -notmatch 'MODULE:\s+SimmVolLab\.sys\b') {
            throw 'Unexpected Server 2016 Verifier coverage'
        }
        $wrapper = '\Driver\VERIFIER_FILTER'
        $expectedStack = "\Driver\volsnap|$wrapper|\Driver\$name|$wrapper|\Driver\volume|\Driver\volmgr"
    }
    $present = @(Get-PnpDevice -Class Volume -PresentOnly)
    $seen = @()
    foreach ($node in $present) {
        $want = $targets.Instance -contains $node.InstanceId
        $upper = Get-PnpDeviceProperty -InstanceId $node.InstanceId -KeyName DEVPKEY_Device_UpperFilters
        $stack = Get-PnpDeviceProperty -InstanceId $node.InstanceId -KeyName $key
        # Empty properties have no Data member under PowerShell strict mode.
        if ($upper.Type -notin 'Empty','StringList') { throw 'Unreadable filter registration' }
        $registered = $upper.Type -eq 'StringList' -and @($upper.Data) -contains $name
        if ($stack.Type -ne 'StringList' -or -not @($stack.Data).Count -or
            $registered -ne $want -or
            @($stack.Data | Where-Object { $_ -eq "\Driver\$name" }).Count -ne [int]$want) {
            throw 'Unexpected filter membership in a live volume stack'
        }
        if ($want) {
            if ($node.Status -ne 'OK' -or @($upper.Data).Count -ne 1 -or
                $seen -contains $node.InstanceId -or
                ($stack.Data -join '|') -notlike $expectedStack) {
                throw 'Unexpected scratch volume stack order or status'
            }
            $seen += $node.InstanceId
        }
    }
    if ($seen.Count -ne $targets.Count -or $present.Count -le $seen.Count) {
        throw 'Incomplete volume inventory'
    }
    [pscustomobject]@{
        Guest = $env:COMPUTERNAME
        Build = $os.BuildNumber
        Inspected = $present.Count
        Active = $seen.Count
    }
    return
}
if ($Action -eq 'Detach') {
    if (-not $bound.Count) { throw 'No binding to remove' }
    foreach ($target in $bound) {
        if (-not (Confirm-ScratchNode $target)) { throw 'Binding changed' }
        [LabVolume]::Bind($target.Instance, $false)
        if (Confirm-ScratchNode $target) { throw 'Still bound' }
    }
    Write-Output 'Removed the device binding. Restart the scratch device or the guest before cleanup.'
    return
}
if ($Action -ne 'Clean' -or $bound.Count -or (Get-Service -Name $name).Status -ne 'Stopped') {
    throw 'Expected cleanup of a stopped, unbound driver'
}
$ca = Get-Item -LiteralPath "Cert:\LocalMachine\Root\$($r.Thumbprint)"
if ($ca.Subject -ne "CN=SIMM909 disposable $($BuildHash.Substring(0,20))") { throw 'Unexpected trust entry' }
& sc.exe delete $name
if ($LASTEXITCODE -ne 0) { throw 'Could not remove driver service' }
Remove-Item -LiteralPath $image
Remove-Item -LiteralPath $ca.PSPath
Write-Output 'Removed the stopped guest driver and its temporary trust entry.'
