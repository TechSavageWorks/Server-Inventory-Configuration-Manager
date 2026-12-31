# Server Inventory and Migration Manager: switch a running target to the copy.
#
# Runs on the target computer that received a replicated copy of a whole
# server (Replicate servers, a local job). It turns that running computer
# into the source server with Windows' own native boot from a virtual disk:
#   Check    only reads: this computer, the copy and its volume.
#   Prepare  adds this computer's own drivers to the copy, and signed guest
#            drivers for devices that have none here (a KVM platform's VirtIO
#            devices, from a guest tools disc or a virtio-win ISO), gives the storage
#            drivers this computer starts with boot start in the copy, writes
#            a one-time start-up fix-up into the copy (local Group Policy) and
#            adds a boot entry for the copy that is used for the next start
#            only (bcdedit /bootsequence). This computer's own Windows stays
#            the default until the copy has started once.
#            The old server's other drives, copied as files into volumes
#            of this computer, get their old letters in the copy.
#            A server with several disks (AGENTS.md rule 214): -ImageList
#            names every copy of the job's round. The one holding Windows is
#            started from; the others stay VHDX files on this computer's
#            volumes and a permanent start-up script in the copy attaches
#            them at every start with their own drive letters, checking each
#            is the disk Prepare recorded, then starts the services and SQL
#            Server instances that use them.
#   NewVolume makes one NTFS volume on an empty disk of this computer for an
#            old drive, mounted in a folder with no drive letter.
#   Undo     removes the boot entry this script added (never another entry).
#   CheckFiles, PrepareFiles, UndoFiles (AGENTS.md rule 215): the old server's
#            system drive was copied as files into a folder of this computer's
#            own system drive (the stage). PrepareFiles prepares that staged
#            Windows the same way (drivers, boot start, letters, fix-up) and
#            adds a one-time start of Windows Recovery from this computer's own
#            Winre.wim, which swaps the staged files into place: this
#            computer's own files are kept in a "Before move" folder.
# Nothing is installed or started on this computer, no service or task is
# made and no shadow copy is touched. Windows PowerShell 3.0 compatible.
param(
    [Parameter(Mandatory = $true)][ValidateSet('Check', 'Prepare', 'Undo', 'NewVolume', 'CheckFiles', 'PrepareFiles', 'UndoFiles', 'CheckPermanent', 'PreparePermanent', 'UndoPermanent', 'CleanupPermanent')][string]$Mode,
    [Parameter(Mandatory = $true)][string]$ImagePath,
    [Parameter(Mandatory = $true)][string]$ResultPath,
    [Parameter(Mandatory = $true)][string]$WorkPath,
    [string]$EntryId = '',
    [string]$ImageList = '',
    [switch]$FilesFromInput,
    [switch]$WaitForGo
)
# How long Windows PowerShell took to come this far (rule 431): no command of
# a module runs before it, so it is not counted as the script's own time.
$script:Loaded = ([DateTime]::Now - [Diagnostics.Process]::GetCurrentProcess().StartTime).TotalSeconds
# Much less processor time than that means that it waited for something.
$script:LoadedCpu = [Diagnostics.Process]::GetCurrentProcess().TotalProcessorTime.TotalSeconds
$ErrorActionPreference = 'Stop'
$script:Description = 'Moved server (copy)'
$script:SwapDescription = 'Moved server (swap files)'
$script:SwapOptions = 'Moved server (swap files) ramdisk'
$script:PermDescription = 'Moved server (make permanent)'
$script:PermOptions = 'Moved server (make permanent) ramdisk'
$script:OfflineFolder = 'ProgramData\Server Inventory and Migration Manager\Guest-Migration\Offline'
$script:AttachFolder = 'ProgramData\Server Inventory and Migration Manager\Attach-Disks'
$script:PermProgramFolder = 'ProgramData\Server Inventory and Migration Manager\Permanent'
$script:CopyDisks = $null
$script:NoWindowsBlock = ''
$script:SourceCdLetters = @()
$script:DiskBlocks = @()
$script:DiskNotes = @()
$script:Bcd = Join-Path $env:SystemRoot 'System32\bcdedit.exe'
$script:Reg = Join-Path $env:SystemRoot 'System32\reg.exe'
$script:Robocopy = Join-Path $env:SystemRoot 'System32\Robocopy.exe'

function Write-Log([string]$Text) { [Console]::Out.WriteLine((Get-Date).ToString('yyyy-MM-dd HH:mm:ss') + ' ' + $Text); [Console]::Out.Flush() }

# Write-Stage marks a sub-stage for the live cutover's Prepare step (rule
# 303); the application keeps the mark out of the log.
function Write-Stage([string]$Name) { [Console]::Out.WriteLine('@@stage ' + $Name); [Console]::Out.Flush() }
function Write-Result([object]$Value) {
    $json = $Value | ConvertTo-Json -Depth 8
    [IO.File]::WriteAllText($ResultPath, $json, (New-Object Text.UTF8Encoding($false)))
}

# Native tools write errors to standard error, which ErrorActionPreference
# Stop would turn into a terminating error: run them with Continue.
function Invoke-Native([string]$Path, [string[]]$Arguments) {
    $before = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $out = & $Path @Arguments 2>&1 | ForEach-Object { [string]$_ }
        return [pscustomobject]@{ Code = $LASTEXITCODE; Text = (@($out) -join "`n") }
    } finally { $ErrorActionPreference = $before }
}

function Get-CurrentEntry {
    $r = Invoke-Native $script:Bcd @('/enum', '{current}')
    if ($r.Code -ne 0) { throw ('Windows could not read this computer''s boot settings: ' + $r.Text) }
    return $r.Text
}

# Guest drivers (AGENTS.md rule 203). A target on a KVM platform (Scale
# HyperCore, Nutanix AHV, Proxmox VE) shows its VirtIO devices without a
# driver until the platform's guest tools are installed. The running target
# is left as it is: the drivers go only into the copy, taken from a guest
# tools disc attached to this computer or from a virtio-win ISO the
# application downloaded, and only packages whose catalog Windows verifies as
# signed by Microsoft (attestation or WHQL) or the platform's vendor.
$script:VirtIOVendors = @('VEN_1AF4', 'VEN_1B36')
$script:DriverSigners = 'Microsoft Windows Hardware Compatibility Publisher|O=Microsoft Corporation|Red Hat, Inc|Nutanix|Scale Computing'
# VirtIO device IDs (legacy and modern) and what they are. The first three
# kinds are needed: without them the moved server has no disk or network.
$script:VirtIOKinds = @{
    '1000' = 'network'; '1041' = 'network'; '1001' = 'storage'; '1042' = 'storage'; '1004' = 'storage'; '1048' = 'storage'
    '1002' = 'memory balloon'; '1045' = 'memory balloon'; '1003' = 'serial'; '1043' = 'serial'; '1005' = 'random numbers'; '1044' = 'random numbers'
    '1050' = 'display'; '1052' = 'input'; '0001' = 'QEMU serial'; '0002' = 'QEMU serial'; '0100' = 'QEMU display'
}
$script:OsTagNames = @{
    '2k25' = @('2k25', 'windows server 2025', 'server 2025', 'win2025', '2025'); '2k22' = @('2k22', 'windows server 2022', 'server 2022', 'win2022', '2022')
    '2k19' = @('2k19', 'windows server 2019', 'server 2019', 'win2019', '2019'); '2k16' = @('2k16', 'windows server 2016', 'server 2016', 'win2016', '2016')
    '2k12R2' = @('2k12r2', 'windows server 2012 r2', 'server 2012 r2', 'win2012r2', '2012r2', '2012 r2'); '2k12' = @('2k12', 'windows server 2012', 'server 2012', 'win2012', '2012')
    'w11' = @('w11', 'windows 11', 'win11'); 'w10' = @('w10', 'windows 10', 'win10'); 'w8.1' = @('w8.1', 'windows 8.1', 'win8.1'); 'w8' = @('w8', 'windows 8', 'win8')
}
$script:OsTagOrder = @{ server = @('2k25', '2k22', '2k19', '2k16', '2k12R2', '2k12'); client = @('w11', 'w10', 'w8.1', 'w8') }

function Get-OsTag([int]$Build, [bool]$Server) {
    if ($Server) {
        if ($Build -ge 26100) { return '2k25' }; if ($Build -ge 20348) { return '2k22' }; if ($Build -ge 17763) { return '2k19' }
        if ($Build -ge 14393) { return '2k16' }; if ($Build -ge 9600) { return '2k12R2' }; return '2k12'
    }
    if ($Build -ge 22000) { return 'w11' }; if ($Build -ge 10240) { return 'w10' }; if ($Build -ge 9600) { return 'w8.1' }; return 'w8'
}

function Get-PlatformOf {
    $cs = Get-CimInstance -ClassName Win32_ComputerSystem
    $bios = Get-CimInstance -ClassName Win32_BIOS
    $text = ([string]$cs.Manufacturer + ' | ' + [string]$cs.Model + ' | ' + [string]$bios.Manufacturer + ' | ' + [string]$bios.SMBIOSBIOSVersion)
    $p = [ordered]@{ id = 'physical'; name = ([string]$cs.Manufacturer + ' ' + [string]$cs.Model).Trim(); kvm = $false; smbios = $text }
    if ($text -match 'Scale Computing|HyperCore|\bHC3\b') { $p.id = 'scale'; $p.name = 'Scale Computing HyperCore'; $p.kvm = $true }
    elseif ($text -match 'Nutanix|\bAHV\b') { $p.id = 'nutanix'; $p.name = 'Nutanix AHV'; $p.kvm = $true }
    elseif ($text -match 'Proxmox') { $p.id = 'proxmox'; $p.name = 'Proxmox VE'; $p.kvm = $true }
    elseif ($text -match 'QEMU|KVM|Red Hat|oVirt|SeaBIOS|OVMF') { $p.id = 'kvm'; $p.name = 'KVM (QEMU)'; $p.kvm = $true }
    elseif ($text -match 'Microsoft Corporation.*Virtual Machine') { $p.id = 'hyperv'; $p.name = 'Hyper-V' }
    elseif ($text -match 'VMware') { $p.id = 'vmware'; $p.name = 'VMware' }
    elseif ($text -match 'Xen|Amazon EC2') { $p.id = 'xen'; $p.name = 'Xen' }
    return $p
}

# Devices of this computer that Windows has no working driver for.
function Get-MissingDevices {
    $list = New-Object System.Collections.ArrayList
    foreach ($d in @(Get-CimInstance -ClassName Win32_PnPEntity -Filter 'ConfigManagerErrorCode <> 0' -ErrorAction SilentlyContinue)) {
        $id = [string]$d.DeviceID
        if ($id -notmatch '^PCI\\') { continue }
        $virtio = $false; $kind = ''
        foreach ($v in $script:VirtIOVendors) { if ($id -match ('(?i)' + $v + '&DEV_([0-9A-F]{4})')) { $virtio = $true; $kind = [string]$script:VirtIOKinds[$Matches[1].ToUpper()]; break } }
        if (-not $kind) { $kind = 'other' }
        $name = [string]$d.Name
        if (-not $name) { $name = 'Unknown device' }
        $ids = @(@($d.HardwareID) | Where-Object { $_ } | ForEach-Object { ([string]$_).ToUpper() })
        if ($ids.Count -eq 0) { $ids = @(($id -split '\\')[0..1] -join '\') }
        [void]$list.Add([ordered]@{ name = $name; kind = $kind; virtio = $virtio; needed = ($kind -eq 'network' -or $kind -eq 'storage'); code = [int]$d.ConfigManagerErrorCode; ids = @($ids) })
    }
    return @($list)
}

# Folders that may hold guest drivers: every CD/DVD drive with a disc in it.
function Get-DriverDiscs {
    $roots = @()
    foreach ($d in @(Get-CimInstance -ClassName Win32_LogicalDisk -Filter 'DriveType = 5' -ErrorAction SilentlyContinue)) {
        if (-not $d.DeviceID -or -not $d.Size) { continue }
        $roots += ([string]$d.DeviceID + '\')
    }
    return $roots
}

function Get-InfFiles([string]$Root) {
    $files = @()
    foreach ($f in @(Get-ChildItem -LiteralPath $Root -Recurse -Filter *.inf -ErrorAction SilentlyContinue)) {
        if ($f.PSIsContainer) { continue }
        if ($f.FullName -match '(?i)\\(x86|i386|arm64|arm)\\') { continue }
        $files += $f
    }
    return $files
}

# How well a package's folder fits the copy's Windows: its own version first,
# then the closest older one of the same kind (server or client). A folder
# for a newer Windows or the other kind is not used.
function Get-TagScore([string]$Path, [string]$Tag, [bool]$Server) {
    $segments = @($Path.ToLowerInvariant().Split('\'))
    $order = $script:OsTagOrder.client; $other = $script:OsTagOrder.server
    if ($Server) { $order = $script:OsTagOrder.server; $other = $script:OsTagOrder.client }
    $start = [Array]::IndexOf($order, $Tag)
    for ($i = 0; $i -lt $order.Count; $i++) {
        foreach ($n in $script:OsTagNames[$order[$i]]) {
            if ($segments -contains $n) {
                if ($i -lt $start) { return -1 }
                return 100 - ($i - $start)
            }
        }
    }
    foreach ($t in $other) { foreach ($n in $script:OsTagNames[$t]) { if ($segments -contains $n) { return -1 } } }
    return 10
}

function Get-CatalogSigner([System.IO.FileInfo]$Inf) {
    $text = [IO.File]::ReadAllText($Inf.FullName)
    if ($text -notmatch '(?im)^\s*CatalogFile(\.NTamd64)?\s*=\s*([^\s;]+)') { return '' }
    $cat = Join-Path $Inf.DirectoryName $Matches[2].Trim()
    if (-not (Test-Path -LiteralPath $cat)) { return '' }
    $sig = Get-AuthenticodeSignature -LiteralPath $cat
    if ([string]$sig.Status -ne 'Valid' -or -not $sig.SignerCertificate) { return '' }
    $subject = [string]$sig.SignerCertificate.Subject
    if ($subject -notmatch $script:DriverSigners) { return '' }
    return $subject
}

# Picks, for each device without a driver, the best signed package in the
# given folders. Returns the packages and the devices still without one.
function Find-GuestDrivers([string[]]$Roots, [object[]]$Missing, [string]$Tag, [bool]$Server) {
    $candidates = @()
    foreach ($root in $Roots) {
        foreach ($inf in (Get-InfFiles $root)) {
            $text = ''
            try { $text = [IO.File]::ReadAllText($inf.FullName).ToUpperInvariant() } catch { continue }
            $hits = @()
            foreach ($m in $Missing) { foreach ($id in @($m.ids)) { if ($text.Contains([string]$id)) { $hits += [string]$m.name; break } } }
            if ($hits.Count -eq 0) { continue }
            $score = Get-TagScore $inf.FullName $Tag $Server
            if ($score -lt 0) { continue }
            $candidates += [pscustomobject]@{ inf = $inf; name = $inf.BaseName.ToLowerInvariant(); score = $score; devices = $hits }
        }
    }
    $picked = @(); $covered = @{}
    foreach ($group in @($candidates | Group-Object -Property name)) {
        foreach ($c in @($group.Group | Sort-Object -Property score -Descending)) {
            $signer = Get-CatalogSigner $c.inf
            if (-not $signer) { Write-Log ('Not used, its signature is not one Windows trusts from a driver vendor: ' + $c.inf.FullName); continue }
            $picked += [pscustomobject]@{ inf = $c.inf.FullName; folder = $c.inf.DirectoryName; signer = $signer; devices = $c.devices }
            foreach ($d in $c.devices) { $covered[$d] = $true }
            break
        }
    }
    $left = @($Missing | Where-Object { -not $covered[[string]$_.name] })
    return [pscustomobject]@{ packages = $picked; left = $left }
}

function Get-GuestDriverFacts {
    $g = [ordered]@{ platform = ''; platformName = ''; kvm = $false; missing = @(); discs = @(); download = $false }
    try {
        $p = Get-PlatformOf
        $g.platform = $p.id; $g.platformName = $p.name; $g.kvm = $p.kvm
        $missing = @(Get-MissingDevices)
        $g.missing = @($missing | ForEach-Object { [ordered]@{ name = $_.name; kind = $_.kind; virtio = $_.virtio; needed = $_.needed } })
        $virtio = @($missing | Where-Object { $_.virtio })
        if ($virtio.Count -gt 0) {
            $os = Get-CimInstance -ClassName Win32_OperatingSystem
            $tag = Get-OsTag ([int]$os.BuildNumber) ([int]$os.ProductType -ne 1)
            foreach ($root in (Get-DriverDiscs)) {
                $found = Find-GuestDrivers @($root) $virtio $tag ([int]$os.ProductType -ne 1)
                if (@($found.packages).Count -gt 0) { $g.discs += $root }
            }
            $g.download = ($g.kvm -and @($g.discs).Count -eq 0)
        }
    } catch { Write-Log ('The platform and its drivers could not be read: ' + $_.Exception.Message) }
    return $g
}

function Get-GuestDriverNotes([object]$G) {
    $notes = @()
    $virtio = @(@($G.missing) | Where-Object { $_.virtio })
    $kinds = (@($virtio | ForEach-Object { $_.kind } | Sort-Object -Unique) -join ', ')
    if ($virtio.Count -gt 0) {
        $where = 'from the virtio-win drivers the application downloads (signed by Microsoft)'
        if (@($G.discs).Count -gt 0) { $where = 'from the guest tools disc in ' + (@($G.discs) -join ', ') }
        $notes += ('This computer runs on ' + $G.platformName + '. ' + $virtio.Count + ' of its devices have no driver in its Windows (' + $kinds + '). Prepare adds signed drivers for them to the copy, ' + $where + '. This computer is left as it is.')
    } elseif ($G.kvm) {
        $notes += ('This computer runs on ' + $G.platformName + '. All its devices have drivers in its Windows, and the copy gets them.')
    }
    $other = @(@($G.missing) | Where-Object { -not $_.virtio })
    if ($other.Count -gt 0) { $notes += ('Windows has no driver for ' + (@($other | ForEach-Object { $_.name }) -join ', ') + ' on this computer, and the application has none for it either. If the moved server needs it, install its driver on this computer before Prepare.') }
    return $notes
}

# Opens one copy read only, notes whether it holds Windows and records the
# identity the attach script checks at every start. Always detached again.
function Read-CopyDisk([string]$Path) {
    $d = [ordered]@{ image = $Path; windows = $false; imageBytes = [int64]0; virtualBytes = [int64]0; volume = ''; relative = ''; style = ''; id = ''; letters = ''; problem = '' }
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) { $d.problem = 'The copy ' + $Path + ' is not on this computer.'; return $d }
    if ($Path -notmatch '(?i)\.vhdx$') { $d.problem = 'The copy ' + $Path + ' must be a .vhdx file.'; return $d }
    $d.imageBytes = [int64](Get-Item -LiteralPath $Path).Length
    if ($Path -match '^([A-Za-z]):\\(.+)$') { $d.volume = $Matches[1].ToUpper() + ':'; $d.relative = $Matches[2] } else { $d.problem = 'The copy ' + $Path + ' must be on a volume of this computer with a drive letter.'; return $d }
    $image = Get-DiskImage -ImagePath $Path
    $d.virtualBytes = [int64]$image.Size
    if ($image.Attached) { $d.problem = 'The copy ' + $Path + ' is attached on this computer. Detach it first.'; return $d }
    try {
        $vol = Get-Volume -DriveLetter $d.volume.Substring(0, 1)
        if (@('NTFS', 'ReFS') -notcontains [string]$vol.FileSystem) { $d.problem = 'The copy ' + $Path + ' is on ' + $vol.FileSystem + '. Windows attaches a VHDX only from an NTFS or ReFS volume.'; return $d }
    } catch { }
    $paths = @()
    try {
        Mount-DiskImage -ImagePath $Path -Access ReadOnly -NoDriveLetter -ErrorAction Stop | Out-Null
        $disk = Get-DiskImage -ImagePath $Path | Get-Disk
        if ($disk.IsOffline -and [string]$disk.OfflineReason -match 'Signature|Collision|4') { $d.problem = 'The copy ' + $Path + ' has the same disk signature as a disk of this computer, so Windows would change it. Nothing was changed.'; return $d }
        $d.style = [string]$disk.PartitionStyle
        if ($d.style -eq 'GPT') { $d.id = ([string]$disk.Guid).Trim('{}') } else { $d.id = [string]$disk.Signature }
        if (-not $d.id -or $d.id -eq '0') { $d.problem = 'The copy ' + $Path + ' has no disk identity to check at each start.'; return $d }
        if ($disk.IsOffline) { Set-Disk -Number $disk.Number -IsOffline $false }
        foreach ($part in @(Get-Partition -DiskNumber $disk.Number)) {
            if ($part.Size -lt 1GB) { continue }
            $folder = Join-Path $env:TEMP ('SIMM-Look-' + [guid]::NewGuid().ToString('N'))
            New-Item -ItemType Directory -Path $folder -Force | Out-Null
            try { Add-PartitionAccessPath -DiskNumber $disk.Number -PartitionNumber $part.PartitionNumber -AccessPath ($folder + '\') } catch { Remove-Item -LiteralPath $folder -Force -ErrorAction SilentlyContinue; continue }
            $paths += , @($disk.Number, $part.PartitionNumber, $folder)
            if (Test-Path -LiteralPath (Join-Path $folder 'Windows\System32\config\SYSTEM')) { $d.windows = $true }
        }
    } finally {
        foreach ($p in $paths) { try { Remove-PartitionAccessPath -DiskNumber $p[0] -PartitionNumber $p[1] -AccessPath ($p[2] + '\') } catch { }; Remove-Item -LiteralPath $p[2] -Force -ErrorAction SilentlyContinue }
        Dismount-DiskImage -ImagePath $Path -ErrorAction SilentlyContinue | Out-Null
    }
    return $d
}

# Finds, among every copy of the round, the one holding Windows and checks
# the others can be attached. Sets the image this run starts from.
function Read-CopyDisks {
    if (-not $ImageList) {
        # Rule 684: a copy without Windows passed the check, and Prepare then
        # refused with another reason. A read that fails is left to the checks below.
        if ($Mode -eq 'Check') {
            try {
                $one = Read-CopyDisk $ImagePath
                if (-not $one.problem -and -not $one.windows) { $script:NoWindowsBlock = 'The copy ' + (Split-Path -Leaf $ImagePath) + ' holds no Windows, so this computer cannot start from it. Choose the copy of the server''s Windows disk. A disk protected by BitLocker on the source cannot be read here.' }
            } catch { }
        }
        return
    }
    $list = @($ImageList.Split('|') | Where-Object { $_ })
    if ($list.Count -lt 2) { return }
    $disks = @()
    foreach ($path in $list) {
        Write-Log ('Looking at the copy ' + $path + ' (read only).')
        $disks += , (Read-CopyDisk $path)
    }
    $blocks = @(); $notes = @()
    foreach ($d in $disks) { if ($d.problem) { $blocks += $d.problem } }
    $win = @($disks | Where-Object { $_.windows })
    if ($blocks.Count -eq 0) {
        if ($win.Count -eq 0) { $blocks += 'None of the server''s ' + $disks.Count + ' disk copies holds Windows, so there is nothing to start from. A disk protected by BitLocker on the source cannot be read here.' }
        elseif ($win.Count -gt 1) { $blocks += 'More than one of the server''s disk copies holds Windows (' + (@($win | ForEach-Object { Split-Path -Leaf $_.image }) -join ', ') + '), so the one to start from is not clear.' }
    }
    $ids = @{}
    foreach ($d in $disks) { if ($d.id) { if ($ids.ContainsKey($d.id)) { $blocks += 'Two copies (' + (Split-Path -Leaf $ids[$d.id]) + ', ' + (Split-Path -Leaf $d.image) + ') are the same disk.' } else { $ids[$d.id] = $d.image } } }
    if ($win.Count -eq 1) {
        Set-Variable -Name ImagePath -Scope Script -Value $win[0].image
        $data = @($disks | Where-Object { -not $_.windows })
        $notes += ('The moved server starts from ' + (Split-Path -Leaf $win[0].image) + '. Its other ' + $data.Count + ' disk(s) stay as copies on this computer and are attached at every start with their own drive letters.')
        try {
            foreach ($v in @($data | ForEach-Object { $_.volume } | Sort-Object -Unique)) {
                $bl = Get-CimInstance -Namespace 'root\cimv2\security\microsoftvolumeencryption' -ClassName Win32_EncryptableVolume -Filter ("DriveLetter='" + $v + "'") -ErrorAction Stop
                if ($bl -and [int]$bl.ProtectionStatus -ne 0) { $notes += ('BitLocker protects ' + $v + ', where disk copies are kept. The moved server can attach them only while ' + $v + ' unlocks by itself at start.') }
            }
        } catch { }
    }
    $script:CopyDisks = $disks
    $script:DiskBlocks = $blocks
    $script:DiskNotes = $notes
}

# One log line that says which part of the check took how long (rule 394).
function Add-CheckTime([string]$Part) {
    $script:CheckTimes += ($Part + ' ' + $script:CheckClock.Elapsed.TotalSeconds.ToString('0.0', [Globalization.CultureInfo]::InvariantCulture) + ' s')
    $script:CheckClock = [Diagnostics.Stopwatch]::StartNew()
}

function Get-CheckFacts {
    $script:CheckTimes = @(); $script:CheckClock = [Diagnostics.Stopwatch]::StartNew()
    $facts = [ordered]@{ computer = [string]$env:COMPUTERNAME; windows = ''; build = 0; uefi = $false; image = $ImagePath; imageBytes = [int64]0; virtualBytes = [int64]0; volume = ''; fileSystem = ''; freeBytes = [int64]0; needBytes = [int64]0; bitLocker = $false; disks = @(); memoryBytes = [int64]0; runningFromVhd = $false; attached = $false; guestDrivers = $null; bootStorage = @(); winre = $null; blocks = @(); notes = @() }
    $blocks = New-Object System.Collections.ArrayList
    $notes = New-Object System.Collections.ArrayList
    $os = Get-CimInstance -ClassName Win32_OperatingSystem
    $facts.windows = [string]$os.Caption
    $facts.build = [int]$os.BuildNumber
    $facts.memoryBytes = [int64]$os.TotalVisibleMemorySize * 1024
    $v = [Environment]::OSVersion.Version
    if ($v.Major -lt 6 -or ($v.Major -eq 6 -and $v.Minor -lt 2)) { [void]$blocks.Add('This computer runs ' + $facts.windows + '. Starting from a copy needs Windows Server 2012 or later here.') }
    $current = Get-CurrentEntry
    $facts.uefi = ($current -match 'winload\.efi')
    if ($current -match 'vhd=\[') { $facts.runningFromVhd = $true; [void]$blocks.Add('This computer already runs from a virtual disk. Switch from its own Windows.') }
    Add-CheckTime 'Windows and its boot entry'
    $facts.guestDrivers = Get-GuestDriverFacts
    foreach ($n in (Get-GuestDriverNotes $facts.guestDrivers)) { [void]$notes.Add($n) }
    Add-CheckTime 'devices and drivers'
    if (-not (Test-Path -LiteralPath $ImagePath)) { [void]$blocks.Add('The copy ' + $ImagePath + ' is not on this computer.'); $facts.blocks = @($blocks); $facts.notes = @($notes); return $facts }
    if ($ImagePath -notmatch '\.vhdx?$') { [void]$blocks.Add('The copy must be a .vhdx file.') }
    $image = Get-DiskImage -ImagePath $ImagePath
    $facts.imageBytes = [int64](Get-Item -LiteralPath $ImagePath).Length
    $facts.virtualBytes = [int64]$image.Size
    $facts.attached = [bool]$image.Attached
    if ($image.Attached) { [void]$blocks.Add('The copy is attached on this computer. Detach it first.') }
    Add-CheckTime 'the copy'
    $letter = ([IO.Path]::GetPathRoot($ImagePath)).Substring(0, 1)
    $facts.volume = $letter + ':'
    $vol = Get-Volume -DriveLetter $letter
    $facts.fileSystem = [string]$vol.FileSystem
    $facts.freeBytes = [int64]$vol.SizeRemaining
    if ($facts.fileSystem -ne 'NTFS') { [void]$blocks.Add('The copy is on ' + $facts.fileSystem + ' (' + $facts.volume + '). Windows starts from a virtual disk only on an NTFS volume.') }
    try {
        $bl = Get-CimInstance -Namespace 'root\cimv2\security\microsoftvolumeencryption' -ClassName Win32_EncryptableVolume -Filter ("DriveLetter='" + $facts.volume + "'") -ErrorAction Stop
        if ($bl -and [int]$bl.ProtectionStatus -ne 0) { $facts.bitLocker = $true; [void]$blocks.Add('BitLocker protects ' + $facts.volume + '. Windows cannot start from a virtual disk on a BitLocker volume: turn BitLocker off there first.') }
    } catch { }
    Add-CheckTime 'its volume and BitLocker'
    Write-Log ('The check took: ' + ($script:CheckTimes -join ', ') + '.')
    # A dynamic virtual disk grows to its full size when Windows starts from
    # it, and the page file goes on this volume.
    # Prepare sets VirtualDiskExpandOnMount to 4 in the copy, so Windows does not grow the
    # copy to its full size when it starts from it: it needs room only for what the moved
    # server writes (at least 10 GB, or a tenth of its data) and a page file.
    $facts.needBytes = [Math]::Max([int64]10GB, [int64]($facts.imageBytes / 10)) + $facts.memoryBytes + 2GB
    if ($facts.freeBytes -lt $facts.needBytes) { [void]$blocks.Add(('{0} has {1:N1} GB free; starting from the copy needs {2:N1} GB more for what the moved server writes and its page file.' -f $facts.volume, ($facts.freeBytes / 1GB), ($facts.needBytes / 1GB))) }
    [void]$notes.Add('This computer''s own Windows stays in the boot menu, so you can go back to it.')
    if ($script:NoWindowsBlock) { [void]$blocks.Add($script:NoWindowsBlock) }
    if ($script:CopyDisks) {
        $facts.disks = @($script:CopyDisks | ForEach-Object { [ordered]@{ image = $_.image; windows = $_.windows; imageBytes = $_.imageBytes; virtualBytes = $_.virtualBytes; volume = $_.volume; style = $_.style; letters = $_.letters } })
        foreach ($b in $script:DiskBlocks) { [void]$blocks.Add($b) }
        foreach ($n in $script:DiskNotes) { [void]$notes.Add($n) }
    }
    $facts.blocks = @($blocks)
    $facts.notes = @($notes)
    return $facts
}

function Read-Input {
    if (-not $FilesFromInput) { return $null }
    $line = [Console]::In.ReadLine()
    if (-not $line) { throw 'No input was given.' }
    return ($line | ConvertFrom-Json)
}

function Export-OwnDrivers([string]$Folder) {
    New-Item -ItemType Directory -Path $Folder -Force | Out-Null
    $count = 0
    foreach ($d in @(Get-WindowsDriver -Online -ErrorAction Stop)) {
        $inf = [string]$d.OriginalFileName
        if (-not $inf -or -not (Test-Path -LiteralPath $inf)) { continue }
        $src = Split-Path -Parent $inf
        $dest = Join-Path $Folder (Split-Path -Leaf $src)
        if (Test-Path -LiteralPath $dest) { continue }
        Copy-Item -LiteralPath $src -Destination $dest -Recurse -Force
        $count++
    }
    return $count
}

# Adds one command to the [Startup] section of a local Group Policy
# scripts.ini, after the commands already there, unless one matching
# $Pattern is there.
function Add-StartupLine([string]$Ini, [string]$Command, [string]$Pattern) {
    $lines = @()
    if (Test-Path -LiteralPath $Ini) { $lines = @([IO.File]::ReadAllLines($Ini)) }
    if (@($lines) -match $Pattern) { return }
    $out = New-Object System.Collections.ArrayList
    $section = ''; $index = 0; $added = $false
    foreach ($line in $lines) {
        if ($line -match '^\s*\[(.+)\]\s*$') {
            if ($section -eq 'Startup' -and -not $added) { [void]$out.Add($index.ToString() + 'CmdLine=' + $Command); [void]$out.Add($index.ToString() + 'Parameters='); $added = $true }
            $section = $Matches[1]
        } elseif ($section -eq 'Startup' -and $line -match '^\s*(\d+)CmdLine') { $index = [Math]::Max($index, [int]$Matches[1] + 1) }
        [void]$out.Add($line)
    }
    if ($section -eq 'Startup' -and -not $added) { [void]$out.Add($index.ToString() + 'CmdLine=' + $Command); [void]$out.Add($index.ToString() + 'Parameters='); $added = $true }
    if (-not $added) { [void]$out.Add('[Startup]'); [void]$out.Add('0CmdLine=' + $Command); [void]$out.Add('0Parameters=') }
    [IO.File]::WriteAllLines($Ini, [string[]]$out.ToArray(), [Text.Encoding]::Unicode)
}

# Raises the machine version of a local Group Policy gpt.ini and adds the
# scripts extension pair, so Windows reads the startup scripts again.
function Update-GptIni([string]$Gpt) {
    $text = "[General]`r`n"
    if (Test-Path -LiteralPath $Gpt) { $text = [IO.File]::ReadAllText($Gpt) }
    $version = 0
    if ($text -match '(?im)^\s*Version\s*=\s*(\d+)') { $version = [int64]$Matches[1] }
    $user = [int64][Math]::Floor($version / 65536); $machine = $version % 65536
    $next = $user * 65536 + (($machine + 1) % 65536)
    if ($text -match '(?im)^\s*Version\s*=') { $text = [regex]::Replace($text, '(?im)^(\s*Version\s*=\s*)\d+', ('${1}' + $next)) } else { $text = $text.TrimEnd() + "`r`nVersion=" + $next + "`r`n" }
    $pair = '[{42B5FAAE-6536-11D2-AE5A-0000F87571E3}{40B6664F-4972-11D1-A7CA-0000F87571E3}]'
    if ($text -match '(?im)^\s*gPCMachineExtensionNames\s*=\s*(.*)$') {
        $items = @([regex]::Matches($Matches[1].Trim(), '\[[^\]]*\]') | ForEach-Object { $_.Value })
        if ($items -notcontains $pair) { $items += $pair }
        $merged = (@($items | Sort-Object -Unique) -join '')
        $text = [regex]::Replace($text, '(?im)^(\s*gPCMachineExtensionNames\s*=\s*).*$', ('${1}' + $merged.Replace('$', '$$')))
    } else { $text = $text.TrimEnd() + "`r`ngPCMachineExtensionNames=" + $pair + "`r`n" }
    [IO.File]::WriteAllText($Gpt, $text, [Text.Encoding]::Unicode)
}

# Writes the one-time fix-up into the copy and its startup line. With
# $Attach (a server with data disks), the attach files and their permanent
# startup line go in first, before the policy files are saved for the
# one-time runner to put back, so the attach line stays after the fix-up and
# runs before it at every start.
function Add-StartupScript([string]$Root, [hashtable]$Files, [hashtable]$Attach, [object[]]$Disks, [object]$DcFiles = $null, [object]$MoveFiles = $null, [object[]]$MoveLetters = @()) {
    $target = Join-Path $Root $script:OfflineFolder
    $saved = Join-Path $target 'Policy'
    $replaced = Test-Path -LiteralPath (Join-Path $target 'Run-OfflineFixup.ps1')
    New-Item -ItemType Directory -Path $saved -Force | Out-Null
    foreach ($name in $Files.Keys) { [IO.File]::WriteAllBytes((Join-Path $target $name), [Convert]::FromBase64String([string]$Files[$name])) }
    $gp = Join-Path $Root 'Windows\System32\GroupPolicy'
    $scripts = Join-Path $gp 'Machine\Scripts'
    New-Item -ItemType Directory -Path (Join-Path $scripts 'Startup') -Force | Out-Null
    $ini = Join-Path $scripts 'scripts.ini'
    $gpt = Join-Path $gp 'gpt.ini'
    $attachCommand = '%ProgramData%\Server Inventory and Migration Manager\Attach-Disks\Attach-CopyDisks.cmd'
    if ($Attach) {
        $folder = Join-Path $Root $script:AttachFolder
        New-Item -ItemType Directory -Path $folder -Force | Out-Null
        foreach ($name in $Attach.Keys) { [IO.File]::WriteAllBytes((Join-Path $folder $name), [Convert]::FromBase64String([string]$Attach[$name])) }
        $list = @($Disks | ForEach-Object { [ordered]@{ relative = $_.relative; style = $_.style; id = $_.id; image = (Split-Path -Leaf $_.image) } })
        [IO.File]::WriteAllText((Join-Path $folder 'Disks.json'), (ConvertTo-Json -InputObject $list -Depth 4), (New-Object Text.UTF8Encoding($false)))
        Add-StartupLine $ini $attachCommand 'Attach-CopyDisks\.cmd'
        Update-GptIni $gpt
    }
    New-Item -ItemType Directory -Path (Split-Path -Parent $ini) -Force | Out-Null
    Add-DcMoveFiles $Root $DcFiles $ini $gpt $saved $replaced
    Add-MoveFirstFiles $Root $MoveFiles $MoveLetters $ini $gpt $saved $replaced
    foreach ($pair in @(@($ini, 'Machine_Scripts_scripts.ini'), @($gpt, 'gpt.ini'))) {
        $copy = Join-Path $saved $pair[1]
        if ((Test-Path -LiteralPath $pair[0]) -and -not (Test-Path -LiteralPath $copy) -and -not $replaced) { Copy-Item -LiteralPath $pair[0] -Destination $copy -Force }
    }
    if ($Attach -and $replaced) {
        # Prepared before: the saved policy is put back after the fix-up, so it
        # must hold the attach line too.
        $savedIni = Join-Path $saved 'Machine_Scripts_scripts.ini'
        $savedGpt = Join-Path $saved 'gpt.ini'
        Add-StartupLine $savedIni $attachCommand 'Attach-CopyDisks\.cmd'
        Update-GptIni $savedGpt
    }
    Add-StartupLine $ini '%ProgramData%\Server Inventory and Migration Manager\Guest-Migration\Offline\Run-OfflineFixup.cmd' 'Run-OfflineFixup\.cmd'
    Update-GptIni $gpt
}

# A copy of a domain controller must start as a restored DC (AGENTS.md
# rule 302): "Database restored from backup" = 1 in the control set
# Select\Current names, read back. A copy is a DC when NTDS has a database.
# Running it again changes nothing.
$script:DcRestoredValue = 'Database restored from backup'
$script:DcResult = $null
# Rule 313: $script:DcRestore is 'genid' only when the console proved the
# VM-Generation ID safeguard renews the moved DC's identity at its first
# start (dcGenIDSafeguard); then the flag stays off (and is taken out when
# an earlier Prepare set it), so the first start needs no restart.
# Anything else sets the flag, which is safe on every platform.
$script:DcRestore = 'flag'
function Set-RestoredDirectory([string]$Hive, [int]$Select) {
    $r = [ordered]@{ isDC = $false; controlSet = ('ControlSet' + $Select.ToString('000')); alreadySet = $false; set = $false; verified = $false; before = $null; note = ''; method = 'flag' }
    $params = $Hive + '\' + $r.controlSet + '\Services\NTDS\Parameters'
    if (-not (Test-Path -LiteralPath $params)) { $r.note = 'Not a domain controller.'; return [pscustomobject]$r }
    $p = Get-ItemProperty -LiteralPath $params
    $db = [string]$p.'DSA Database file'
    if (-not $db) { $db = [string]$p.'DSA Working Directory' }
    if (-not $db) { $r.note = 'Not a domain controller: NTDS has no directory database in the copy.'; return [pscustomobject]$r }
    $r.isDC = $true
    $was = $p.$script:DcRestoredValue
    $r.before = $was
    if ($script:DcRestore -eq 'genid') {
        $r.method = 'genid'
        if ($null -ne $was) {
            Remove-ItemProperty -LiteralPath $params -Name $script:DcRestoredValue -Force
            if ($null -ne (Get-ItemProperty -LiteralPath $params -Name $script:DcRestoredValue -ErrorAction SilentlyContinue)) { throw ('"' + $script:DcRestoredValue + '" could not be taken out of the copy (' + $r.controlSet + ').') }
        }
        $r.verified = $true
        $r.note = 'Domain controller: the VM-Generation ID safeguard gives the moved DC a new invocation ID at its first start, so "' + $script:DcRestoredValue + '" stays off (' + $r.controlSet + ') and the first start needs no restart.'
        Write-Log $r.note
        return [pscustomobject]$r
    }
    if ($null -ne $was -and [int]$was -eq 1) {
        $r.alreadySet = $true; $r.verified = $true
        $r.note = 'Domain controller: "' + $script:DcRestoredValue + '" was already 1 in the copy (' + $r.controlSet + ').'
        Write-Log $r.note
        return [pscustomobject]$r
    }
    New-ItemProperty -LiteralPath $params -Name $script:DcRestoredValue -PropertyType DWord -Value 1 -Force | Out-Null
    $r.set = $true
    $back = (Get-ItemProperty -LiteralPath $params -Name $script:DcRestoredValue -ErrorAction SilentlyContinue).$script:DcRestoredValue
    if ($null -eq $back -or [int]$back -ne 1) { throw ('The copy is a domain controller and "' + $script:DcRestoredValue + '" did not read back as 1 in ' + $r.controlSet + ', so the moved DC could damage the domain (USN rollback). Nothing was started.') }
    $r.verified = $true
    $r.note = 'Domain controller: set "' + $script:DcRestoredValue + '" = 1 in the copy (' + $r.controlSet + '\Services\NTDS\Parameters) and read it back, so it starts as a restored DC with a new invocation ID.'
    Write-Log $r.note
    return [pscustomobject]$r
}

# The moved DC's first-start step (Complete-DcMove.ps1, rule 302): its
# files and a permanent startup line, before the one-time fix-up saves the
# policy, so the line stays after the fix-up puts the policy back.
function Add-DcMoveFiles([string]$Root, [object]$DcFiles, [string]$Ini, [string]$Gpt, [string]$Saved, [bool]$Replaced) {
    if (-not $DcFiles -or -not $script:DcResult -or -not $script:DcResult.isDC) { return }
    $folder = Join-Path $Root 'ProgramData\Server Inventory and Migration Manager\DC-Move'
    New-Item -ItemType Directory -Path $folder -Force | Out-Null
    foreach ($p in $DcFiles.PSObject.Properties) {
        if ($p.Name -notmatch '^[A-Za-z0-9._-]+$') { continue }
        [IO.File]::WriteAllBytes((Join-Path $folder $p.Name), [Convert]::FromBase64String([string]$p.Value))
    }
    Remove-Item -LiteralPath (Join-Path $folder 'done') -Force -ErrorAction SilentlyContinue
    # The copy's own log positions (rule 313), so the first start picks its
    # events by record number at any clock.
    $optsPath = Join-Path $folder 'dc-move.json'
    if (Test-Path -LiteralPath $optsPath) {
        try {
            $o = [ordered]@{}
            foreach ($p in ([IO.File]::ReadAllText($optsPath) | ConvertFrom-Json).PSObject.Properties) { $o[$p.Name] = $p.Value }
            $o['logMarks'] = Get-CopyLogMarks $Root
            $o['restoreMethod'] = [string]$script:DcResult.method
            [IO.File]::WriteAllText($optsPath, (ConvertTo-Json -InputObject $o -Depth 4), (New-Object Text.UTF8Encoding($false)))
        } catch { Write-Log ('The copy''s log positions could not be added to dc-move.json: ' + $_.Exception.Message) }
    }
    $command = '%ProgramData%\Server Inventory and Migration Manager\DC-Move\Complete-DcMove.cmd'
    Add-StartupLine $Ini $command 'Complete-DcMove\.cmd'
    Update-GptIni $Gpt
    if ($Replaced) {
        Add-StartupLine (Join-Path $Saved 'Machine_Scripts_scripts.ini') $command 'Complete-DcMove\.cmd'
        Update-GptIni (Join-Path $Saved 'gpt.ini')
    }
    Write-Log 'Wrote the moved domain controller''s first-start step (DC-Move\Complete-DcMove.ps1): it reports SYSVOL and replication, and makes SYSVOL authoritative only when it is the domain''s only DC and DFS Replication waits.'
}

# The newest record number of each log the first-start steps read, from
# the copy's own event log files (rule 313): every event the moved server
# logs after the move has a higher number, whatever its clock says. A log
# that cannot be read is left out (the steps then go by time).
function Get-CopyLogMarks([string]$Root) {
    $marks = [ordered]@{}
    foreach ($log in @('System', 'Directory Service', 'DFS Replication', 'DNS Server')) {
        $f = Join-Path $Root ('Windows\System32\winevt\Logs\' + $log + '.evtx')
        if (-not (Test-Path -LiteralPath $f -PathType Leaf)) { continue }
        try { $e = Get-WinEvent -Path $f -MaxEvents 1 -ErrorAction Stop; if ($e) { $marks[$log] = [long]$e.RecordId } } catch { }
    }
    return $marks
}

# The moved server's first-start step (Complete-Move.ps1, rule 308): its
# files, move-drives.json naming each old drive by its partition, and a
# permanent startup line, written like the DC step so the line stays after
# the one-time fix-up puts the policy back. At the first start it sets the
# clock right, gives every old drive its letter back (moving a CD or ISO off
# it) and restarts the Server service and the services that failed.
function Add-MoveFirstFiles([string]$Root, [object]$MoveFiles, [object[]]$MoveLetters, [string]$Ini, [string]$Gpt, [string]$Saved, [bool]$Replaced) {
    if (-not $MoveFiles) { return }
    $folder = Join-Path $Root 'ProgramData\Server Inventory and Migration Manager\Move'
    New-Item -ItemType Directory -Path $folder -Force | Out-Null
    $plan = $null
    foreach ($p in $MoveFiles.PSObject.Properties) {
        if ($p.Name -notmatch '^[A-Za-z0-9._-]+$') { continue }
        $bytes = [Convert]::FromBase64String([string]$p.Value)
        if ($p.Name -eq 'move-drives.json') { $plan = ([Text.Encoding]::UTF8.GetString($bytes) | ConvertFrom-Json); continue }
        [IO.File]::WriteAllBytes((Join-Path $folder $p.Name), $bytes)
    }
    $letters = @()
    foreach ($l in @($MoveLetters)) {
        if (-not $l -or -not $l.letter) { continue }
        try {
            $k = Get-VolumeKey ([string]$l.letter) ([string]$l.path)
            # A drive the old server had mounted in a folder keeps that folder.
            if (([string]$l.letter).Length -gt 1) { $k.mounts = @([string]$l.letter); $k.letter = '' }
            foreach ($m in @($l.mounts)) { if ($m) { $k.mounts += [string]$m } }
            $letters += $k
        } catch { Write-Log ('The first-start step will not check ' + $l.letter + ': (' + $_.Exception.Message + ').') }
    }
    # The console's plan (job, services, the old server's name and
    # addresses) with each old drive's partition added.
    $out = [ordered]@{ preparedAt = (Get-Date).ToUniversalTime().ToString('o') }
    if ($plan) { foreach ($p in $plan.PSObject.Properties) { $out[$p.Name] = $p.Value } }
    foreach ($f in @(Get-FolderOnlyVolumes)) { if (-not @($letters | Where-Object { $_.volumeId -and $_.volumeId -eq $f.volumeId })) { $letters += $f } }
    $out['letters'] = $letters
    if (@($script:SourceCdLetters).Count -gt 0) { $out['cdLetters'] = @($script:SourceCdLetters) }
    $out['logMarks'] = Get-CopyLogMarks $Root
    [IO.File]::WriteAllText((Join-Path $folder 'move-drives.json'), (ConvertTo-Json -InputObject $out -Depth 4), (New-Object Text.UTF8Encoding($false)))
    foreach ($name in @('done', 'tries', 'move-health.json')) { Remove-Item -LiteralPath (Join-Path $folder $name) -Force -ErrorAction SilentlyContinue }
    $command = '%ProgramData%\Server Inventory and Migration Manager\Move\Complete-Move.cmd'
    Add-StartupLine $Ini $command 'Complete-Move\.cmd'
    Update-GptIni $Gpt
    if ($Replaced) {
        Add-StartupLine (Join-Path $Saved 'Machine_Scripts_scripts.ini') $command 'Complete-Move\.cmd'
        Update-GptIni (Join-Path $Saved 'gpt.ini')
    }
    Write-Log ('Wrote the moved server''s first-start step (Move\Complete-Move.ps1): it checks the clock and gives ' + (@($letters | ForEach-Object { $_.letter + ':' }) -join ', ') + ' their letters back, moving any CD or ISO off them.')
}

# How the first start finds the partition behind Path again: its GPT
# partition GUID, or its MBR disk signature and offset.
function Get-VolumeKey([string]$Letter, [string]$Path) {
    $part = $null
    if ($Path -match '^([A-Za-z]):\\?$') { $part = Get-Partition -DriveLetter $Matches[1] -ErrorAction SilentlyContinue }
    else {
        $want = $Path.TrimEnd('\') + '\'
        foreach ($p in @(Get-Partition)) { foreach ($a in @($p.AccessPaths)) { if ([string]$a -ieq $want) { $part = $p } } }
    }
    # The volume itself, also for a dynamic disk's volume, which has no
    # partition: its GUID, file system serial number and size (rule 311).
    $vol = Get-VolumeOf $Path
    if (-not $part -and -not $vol) { throw ('no volume of this computer is at ' + $Path) }
    $k = [ordered]@{ letter = $Letter.ToUpper(); partGuid = ''; signature = 0; offset = 0; volumeId = ''; serial = 0; capacity = 0; dynamic = (-not $part); mounts = @() }
    if ($part) {
        $k.offset = [int64]$part.Offset
        $disk = Get-Disk -Number $part.DiskNumber
        if ([string]$disk.PartitionStyle -eq 'GPT') { $k.partGuid = ([guid][string]$part.Guid).ToString() } else { $k.signature = [uint32]$disk.Signature }
    }
    if ($vol) {
        if (([string]$vol.DeviceID) -match '\{([0-9a-fA-F-]{36})\}') { $k.volumeId = ([guid]$Matches[1]).ToString() }
        if ($vol.SerialNumber) { $k.serial = [uint32]$vol.SerialNumber }
        if ($vol.Capacity) { $k.capacity = [int64]$vol.Capacity }
        $k.mounts = @(Get-MountFolders $vol)
    }
    return $k
}

# The folders a volume is mounted in (not drive roots, not this
# application's own short-lived mounts under TEMP).
function Get-MountFolders($Vol) {
    $out = @()
    foreach ($m in @(Get-CimInstance -ClassName Win32_MountPoint -ErrorAction SilentlyContinue)) {
        if (-not $m.Volume -or [string]$m.Volume.DeviceID -ne [string]$Vol.DeviceID) { continue }
        $dir = ([string]$m.Directory.Name).TrimEnd('\')
        if ($dir.Length -le 2 -or $dir -match '\\SIMM-' -or ($env:TEMP -and $dir.StartsWith($env:TEMP.TrimEnd('\'), [StringComparison]::OrdinalIgnoreCase))) { continue }
        $out += $dir
    }
    return $out
}

# Volumes mounted only in a folder, with no letter: the first start mounts
# them in the same folders again (rule 311).
function Get-FolderOnlyVolumes {
    $out = @()
    foreach ($v in @(Get-CimInstance -ClassName Win32_Volume -Filter 'DriveType=3' -ErrorAction SilentlyContinue)) {
        if ($v.DriveLetter -or $v.BootVolume -or $v.SystemVolume) { continue }
        $mounts = @(Get-MountFolders $v)
        if ($mounts.Count -eq 0) { continue }
        try { $k = Get-VolumeKey '' $mounts[0]; $k.letter = ''; $k.mounts = $mounts; $out += $k } catch { }
    }
    return $out
}

# The Win32_Volume at Path: a drive root or a folder the volume is mounted in.
function Get-VolumeOf([string]$Path) {
    $name = $Path.TrimEnd('\') + '\'
    if ($name -match '^([A-Za-z]):\\$') { $name = $Matches[1].ToUpper() + ':\' }
    foreach ($v in @(Get-CimInstance -ClassName Win32_Volume -ErrorAction SilentlyContinue)) { if ([string]$v.Name -ieq $name) { return $v } }
    return $null
}

# This computer's CD, DVD and floppy drives keep their device and so their
# entry in its own drive letter list (MountedDevices). The copy gets those
# entries, on letters none of the old server's drives use, so Windows does
# not hand a CD or ISO one of their letters at the first start (DEPOTMAINNEW,
# 2026-12-16: the Windows ISO took D: and the guest tools disc E:).
function Set-CopyRemovableLetters($Key, [object[]]$Letters, [ref]$Changed) {
    $live = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey('SYSTEM\MountedDevices', $false)
    if (-not $live) { return }
    try {
        $reserved = @($Letters | ForEach-Object { ([string]$_.letter).ToUpper() }) + @('A', 'B', 'C')
        $taken = @{}
        # The old server's own CD and DVD letters (rule 311): a CD of this
        # computer takes one of them first, when no drive of the old server
        # needs it, and the first start gives it back if it is still free.
        $sourceCd = @()
        foreach ($n in @($Key.GetValueNames())) {
            if ($n -notmatch '^\\DosDevices\\([A-Z]):$') { continue }
            $taken[$Matches[1]] = $true
            $ov = $Key.GetValue($n)
            $ot = ''
            if ($ov -is [byte[]]) { try { $ot = [Text.Encoding]::Unicode.GetString($ov) } catch { } }
            if ($ot -match '(?i)#cdrom') { $sourceCd += $n.Substring(12, 1) }
        }
        $script:SourceCdLetters = @($sourceCd | Where-Object { $reserved -notcontains $_ })
        $freeCd = @($script:SourceCdLetters)
        foreach ($n in @($live.GetValueNames())) {
            if ($n -notmatch '^\\DosDevices\\([A-Z]):$') { continue }
            $v = $live.GetValue($n)
            if (-not ($v -is [byte[]])) { continue }
            $text = ''
            try { $text = [Text.Encoding]::Unicode.GetString($v) } catch { }
            if ($text -notmatch '(?i)#cdrom|#floppy|#sfloppy') { continue }
            $want = ($n -replace '^\\DosDevices\\', '').Substring(0, 1)
            # The same device in the copy under another letter goes.
            foreach ($other in @($Key.GetValueNames())) {
                $ov = $Key.GetValue($other)
                if ($other -match '^\\DosDevices\\' -and $ov -is [byte[]] -and [Convert]::ToBase64String($ov) -eq [Convert]::ToBase64String($v)) { $Key.DeleteValue($other); $taken.Remove(($other -replace '^\\DosDevices\\', '').Substring(0, 1)) }
            }
            $letter = $want
            if ($text -match '(?i)#cdrom' -and $freeCd.Count -gt 0 -and $freeCd -notcontains $want) {
                # The old server's CD letter: its stale entry (the old CD
                # drive) gives way.
                $letter = $freeCd[0]
                $freeCd = @($freeCd | Select-Object -Skip 1)
                $stale = '\DosDevices\' + $letter + ':'
                $sv = $Key.GetValue($stale)
                if ($sv -is [byte[]]) { $Changed.Value += [pscustomobject]@{ service = 'MountedDevices'; value = $stale; before = [Convert]::ToBase64String($sv) }; $Key.DeleteValue($stale) }
                $taken.Remove($letter)
            } elseif ($freeCd -contains $want) { $freeCd = @($freeCd | Where-Object { $_ -ne $want }); $taken.Remove($want) }
            if ($reserved -contains $letter -or $taken[$letter]) {
                $letter = $null
                foreach ($l in @('Z', 'Y', 'X', 'W', 'V', 'U', 'T', 'S', 'R', 'Q', 'P', 'O', 'N', 'M', 'L', 'K', 'J', 'I', 'H')) { if ($reserved -notcontains $l -and -not $taken[$l]) { $letter = $l; break } }
            }
            if (-not $letter) { continue }
            $name = '\DosDevices\' + $letter + ':'
            $was = $Key.GetValue($name)
            $before = $null
            if ($was -is [byte[]]) { $before = [Convert]::ToBase64String($was) }
            $Key.SetValue($name, [byte[]]$v, [Microsoft.Win32.RegistryValueKind]::Binary)
            $taken[$letter] = $true
            $Changed.Value += [pscustomobject]@{ service = 'MountedDevices'; value = $name; before = $before }
            Write-Log ('The copy gives this computer''s CD or floppy drive on ' + $want + ': the letter ' + $letter + ':, clear of the old server''s drives.')
        }
    } finally { $live.Close() }
}

# Unloads the application's own hives (SIMMCopy_*) still loaded from
# $Hive, left by a Prepare or check that stopped part way; a loaded hive
# keeps the file locked and the next load fails.
function Clear-StaleHives([string]$Hive) {
    $want = ($Hive.Substring(2)).ToLowerInvariant()
    $list = Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Control\hivelist' -ErrorAction SilentlyContinue
    if (-not $list) { return }
    foreach ($p in @($list.PSObject.Properties)) {
        if ($p.Name -notmatch '^\\REGISTRY\\MACHINE\\(SIMMCopy_[0-9a-f]{32})$') { continue }
        $name = $Matches[1]
        if (-not ([string]$p.Value).ToLowerInvariant().EndsWith($want)) { continue }
        Write-Log ('Unloading the copy''s registry left loaded as ' + $name + '.')
        [gc]::Collect(); [gc]::WaitForPendingFinalizers()
        for ($i = 0; $i -lt 10; $i++) {
            $u = Invoke-Native $script:Reg @('unload', ('HKLM\' + $name))
            if ($u.Code -eq 0) { break }
            Start-Sleep -Seconds 1
        }
    }
}

# Loads the copy's hive as HKLM\$Name. A stuck earlier load is unloaded
# first; a refused hive file (and its logs) is taken over for
# Administrators; a busy one is waited for.
function Mount-CopyHive([string]$Hive, [string]$Name) {
    Clear-StaleHives $Hive
    $text = ''
    for ($try = 1; $try -le 4; $try++) {
        $r = Invoke-Native $script:Reg @('load', ('HKLM\' + $Name), $Hive)
        if ($r.Code -eq 0) { return }
        $text = $r.Text
        Write-Log ('The copy''s registry did not open (' + $text.Trim() + '); trying again.')
        if ($try -eq 1) { foreach ($f in @($Hive, ($Hive + '.LOG1'), ($Hive + '.LOG2'))) { Grant-AdminWrite $f } }
        Clear-StaleHives $Hive
        Start-Sleep -Seconds (2 * $try)
    }
    throw ('The copy''s registry could not be opened: ' + $text)
}

# The rehearsal (rule 215): every kind of write Prepare makes, tried before
# the old server is shut down. Each one writes a probe and removes it, or
# opens a file for writing without changing it; a refusal is taken over
# the same way Prepare would (Invoke-Write), so what it fixes stays fixed.
# Returns the problems it could not fix.
function Test-PrepareWrites([string]$Root, [bool]$Deep) {
    $problems = New-Object System.Collections.ArrayList
    $probe = { param($Folder)
        $f = $Folder
        while ($f -and -not (Test-Path -LiteralPath $f -PathType Container)) { $f = Split-Path -Parent $f }
        if (-not $f) { return }
        $file = Join-Path $f ('.simm-probe-' + [guid]::NewGuid().ToString('N'))
        Invoke-Write $file { [IO.File]::WriteAllText($file, 'probe') }
        Remove-Item -LiteralPath $file -Force -ErrorAction SilentlyContinue
    }
    $openForWrite = { param($File)
        if (-not (Test-Path -LiteralPath $File -PathType Leaf)) { return }
        Invoke-Write $File { $s = [IO.File]::Open($File, 'Open', 'ReadWrite', 'ReadWrite'); $s.Close() }
    }
    $moved = Split-Path -Parent $Root
    $checks = @(
        @('the fix-up folder in the moved server', { & $probe (Join-Path $Root $script:OfflineFolder) }),
        @('the moved server''s startup scripts', { & $probe (Join-Path $Root 'Windows\System32\GroupPolicy\Machine\Scripts\Startup'); & $openForWrite (Join-Path $Root 'Windows\System32\GroupPolicy\Machine\Scripts\scripts.ini'); & $openForWrite (Join-Path $Root 'Windows\System32\GroupPolicy\gpt.ini') }),
        @('the moved server''s agent folder', { & $probe (Join-Path $Root 'ProgramData\Server Inventory and Migration Manager Agent') }),
        @('the swap folder', { & $probe ($moved.Substring(0, 2) + '\SIMMSwap'); & $probe $moved }),
        @('the work folder', { & $probe $WorkPath }),
        @('the moved server''s driver store', { [void](Get-WindowsDriver -Path ($Root + '\') -ErrorAction Stop) }),
        @('the moved server''s registry', {
            $name = 'SIMMCopy_' + [guid]::NewGuid().ToString('N')
            Mount-CopyHive (Join-Path $Root 'Windows\System32\config\SYSTEM') $name
            try {
                $select = [int](Get-ItemProperty -LiteralPath ('HKLM:\' + $name + '\Select')).Current
                $k = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey($name + '\ControlSet' + $select.ToString('000') + '\Services', $true)
                if (-not $k) { throw 'its services list could not be opened for writing' }
                $k.Close()
                $k = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey($name + '\MountedDevices', $true)
                if (-not $k) { throw 'its drive letter list could not be opened for writing' }
                $k.Close()
            } finally {
                [gc]::Collect(); [gc]::WaitForPendingFinalizers()
                for ($i = 0; $i -lt 10; $i++) { if ((Invoke-Native $script:Reg @('unload', ('HKLM\' + $name))).Code -eq 0) { break }; Start-Sleep -Seconds 1 }
            }
        }),
        @('the boot settings', {
            $r = Invoke-Native $script:Bcd @('/export', (Join-Path $WorkPath ('BCD-rehearsal-' + [guid]::NewGuid().ToString('N'))))
            if ($r.Code -ne 0) { throw $r.Text }
            Get-ChildItem -LiteralPath $WorkPath -Filter 'BCD-rehearsal-*' -Force -ErrorAction SilentlyContinue | Remove-Item -Force -ErrorAction SilentlyContinue
            if (-not $Deep) { return }
            $r = Invoke-Native $script:Bcd @('/create', '/d', 'Moved server (rehearsal)', '/application', 'osloader')
            if ($r.Code -ne 0 -or $r.Text -notmatch '(\{[0-9A-Fa-f-]{36}\})') { throw $r.Text }
            [void](Invoke-Native $script:Bcd @('/delete', $Matches[1]))
        })
    )
    if ($Deep) {
        $checks += , @('the swap''s Windows Recovery image', {
            $rec = Find-RecoveryImage $WorkPath
            if (-not $rec) { throw 'this computer has no Windows Recovery image' }
            try {
                $folder = $moved.Substring(0, 2) + '\SIMMSwap'
                New-Item -ItemType Directory -Path $folder -Force | Out-Null
                [void](New-SwapImage $rec.Path ([string](Get-Process -Id $PID).Path) $folder ('0' * 32) 'rehearsal.wim')
                Remove-Item -LiteralPath (Join-Path $folder 'rehearsal.wim') -Force -ErrorAction SilentlyContinue
            } finally { if ($rec.Cleanup) { & $rec.Cleanup } }
        })
    }
    foreach ($c in $checks) {
        try { & $c[1] } catch { [void]$problems.Add('Prepare could not write ' + $c[0] + ': ' + $_.Exception.Message.Trim()) }
    }
    return @($problems)
}

# The storage drivers this computer starts with are given boot start in the
# copy, so the copy finds its disk on this hardware. Every value is recorded
# before it is changed.
function Set-BootDrivers([string]$Root, [string[]]$Names, [string]$RecordPath, [object[]]$Letters, [bool]$Vhd = $true) {
    $hiveName = 'SIMMCopy_' + [guid]::NewGuid().ToString('N')
    $hive = Join-Path $Root 'Windows\System32\config\SYSTEM'
    Mount-CopyHive $hive $hiveName
    $changed = @()
    try {
        $select = [int](Get-ItemProperty -LiteralPath ('HKLM:\' + $hiveName + '\Select')).Current
        $services = 'HKLM:\' + $hiveName + '\ControlSet' + $select.ToString('000') + '\Services'
        $script:DcResult = Set-RestoredDirectory ('HKLM:\' + $hiveName) $select
        if ($script:DcResult.set) { $changed += [pscustomobject]@{ service = 'NTDS\Parameters'; value = $script:DcRestoredValue; before = $script:DcResult.before } }
        foreach ($name in $Names) {
            $key = Join-Path $services $name
            if (-not (Test-Path -LiteralPath $key)) { continue }
            $start = (Get-ItemProperty -LiteralPath $key -Name Start -ErrorAction SilentlyContinue).Start
            if ($null -ne $start -and [int]$start -ne 0) {
                Set-ItemProperty -LiteralPath $key -Name Start -Value 0 -Type DWord
                $changed += [pscustomobject]@{ service = $name; value = 'Start'; before = [int]$start }
            }
            $override = Join-Path $key 'StartOverride'
            if (Test-Path -LiteralPath $override) {
                $props = Get-ItemProperty -LiteralPath $override
                foreach ($p in @($props.PSObject.Properties | Where-Object { $_.Name -notmatch '^PS' })) {
                    $changed += [pscustomobject]@{ service = $name; value = ('StartOverride\' + $p.Name); before = $p.Value }
                    Remove-ItemProperty -LiteralPath $override -Name $p.Name
                }
            }
        }
        # The old server's agent gives the moved server its address back (rule
        # 339). A delayed start would add two minutes to the downtime (rule 422).
        $agentKey = Join-Path $services 'SIMMReplicationAgent'
        if (Test-Path -LiteralPath $agentKey) {
            $delayed = (Get-ItemProperty -LiteralPath $agentKey -Name DelayedAutostart -ErrorAction SilentlyContinue).DelayedAutostart
            if ($null -ne $delayed -and [int]$delayed -ne 0) {
                Set-ItemProperty -LiteralPath $agentKey -Name DelayedAutostart -Value 0 -Type DWord
                $changed += [pscustomobject]@{ service = 'SIMMReplicationAgent'; value = 'DelayedAutostart'; before = [int]$delayed }
            }
        }
        # Windows grows a dynamic VHDX to its full size when it boots from it unless
        # VirtualDiskExpandOnMount is 4 (Microsoft's native boot documentation).
        $fs = 'HKLM:\' + $hiveName + '\ControlSet' + $select.ToString('000') + '\Services\FsDepends\Parameters'
        if ($Vhd -and -not (Test-Path -LiteralPath $fs)) { New-Item -Path $fs -Force | Out-Null }
        $expand = $null
        if ($Vhd) { $expand = (Get-ItemProperty -LiteralPath $fs -Name VirtualDiskExpandOnMount -ErrorAction SilentlyContinue).VirtualDiskExpandOnMount
        }
        if ($Vhd -and ($null -eq $expand -or [int]$expand -ne 4)) {
            Set-ItemProperty -LiteralPath $fs -Name VirtualDiskExpandOnMount -Value 4 -Type DWord
            $changed += [pscustomobject]@{ service = 'FsDepends\Parameters'; value = 'VirtualDiskExpandOnMount'; before = $expand }
        }
        # The copy has never seen this computer's data disks. With the default
        # SAN policy (offline shared) Windows can bring them up offline and
        # read-only at first start, so the drive letters can't come back
        # (lab, rule 311). Policy 1 (online all) brings them online.
        if (@($Letters).Count -gt 0) {
            $pm = 'HKLM:\' + $hiveName + '\ControlSet' + $select.ToString('000') + '\Services\partmgr\Parameters'
            if (-not (Test-Path -LiteralPath $pm)) { New-Item -Path $pm -Force | Out-Null }
            $san = (Get-ItemProperty -LiteralPath $pm -Name SanPolicy -ErrorAction SilentlyContinue).SanPolicy
            if ($null -eq $san -or [int]$san -ne 1) {
                Set-ItemProperty -LiteralPath $pm -Name SanPolicy -Value 1 -Type DWord
                $changed += [pscustomobject]@{ service = 'partmgr\Parameters'; value = 'SanPolicy'; before = $san }
                Write-Log 'The copy brings every disk online at start (SAN policy online all).'
            }
        }
        # The old server's other drives were copied as files into volumes of
        # this computer: the copy gives each one its old letter.
        if (@($Letters).Count -gt 0) {
            $key = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey($hiveName + '\MountedDevices', $true)
            if (-not $key) { throw 'The copy has no list of drive letters (MountedDevices).' }
            try {
                foreach ($l in $Letters) {
                    $name = '\DosDevices\' + $l.letter + ':'
                    foreach ($other in @($key.GetValueNames())) {
                        if ($other -notmatch '^\\DosDevices\\[A-Z]:$' -or $other -eq $name) { continue }
                        $v = $key.GetValue($other)
                        if ($v -is [byte[]] -and [Convert]::ToBase64String($v) -eq [Convert]::ToBase64String($l.id)) {
                            $changed += [pscustomobject]@{ service = 'MountedDevices'; value = $other; before = [Convert]::ToBase64String($v) }
                            $key.DeleteValue($other)
                        }
                    }
                    $was = $key.GetValue($name)
                    $before = $null
                    if ($was -is [byte[]]) { $before = [Convert]::ToBase64String($was) }
                    $key.SetValue($name, [byte[]]$l.id, [Microsoft.Win32.RegistryValueKind]::Binary)
                    $changed += [pscustomobject]@{ service = 'MountedDevices'; value = $name; before = $before }
                    Write-Log ('The copy gives ' + $l.letter + ': to ' + $l.path + '.')
                }
                Set-CopyRemovableLetters $key $Letters ([ref]$changed)
            } finally { $key.Close() }
        }
    } finally {
        [gc]::Collect(); [gc]::WaitForPendingFinalizers()
        for ($i = 0; $i -lt 10; $i++) {
            $u = Invoke-Native $script:Reg @('unload', ('HKLM\' + $hiveName))
            if ($u.Code -eq 0) { break }
            Start-Sleep -Seconds 1
        }
    }
    [IO.File]::WriteAllText($RecordPath, (@($changed) | ConvertTo-Json -Depth 4), (New-Object Text.UTF8Encoding($false)))
    return $changed
}

# The mount manager names a volume by its GPT partition ID ("DMIO:ID:" and
# the ID), or on an MBR disk by the disk signature and partition offset.
function Get-VolumeId([string]$Path, [bool]$AllowSystem = $false) {
    $part = $null
    if ($Path -match '^([A-Za-z]):\\?$') { $part = Get-Partition -DriveLetter $Matches[1] -ErrorAction SilentlyContinue }
    else {
        $want = $Path.TrimEnd('\') + '\'
        foreach ($p in @(Get-Partition)) { foreach ($a in @($p.AccessPaths)) { if ([string]$a -ieq $want) { $part = $p } } }
    }
    if (-not $part) {
        # A dynamic disk's volume has no partition: the mount manager's own
        # name for it (\??\Volume{GUID} in MountedDevices) is used (rule 311).
        $vol = Get-VolumeOf $Path
        if ($vol -and ([string]$vol.DeviceID) -match '(\{[0-9a-fA-F-]{36}\})') {
            if (-not $AllowSystem -and ($vol.BootVolume -or $vol.SystemVolume)) { throw ($Path + ' is on this computer''s Windows disk, which the moved server does not keep. Nothing was changed.') }
            # Windows names a dynamic volume "DMIO:ID:" and the volume GUID
            # in MountedDevices, usually only under its drive letter (lab run
            # 5): read the letter's value, then the \??\Volume{GUID} value, then
            # any value holding DMIO:ID: and this volume's GUID.
            $guid = [guid]$Matches[1]
            $dmio = [byte[]]([Text.Encoding]::ASCII.GetBytes('DMIO:ID:') + $guid.ToByteArray())
            $md = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey('SYSTEM\MountedDevices', $false)
            $id = $null
            if ($md) {
                try {
                    $names = @()
                    if ($vol.DriveLetter) { $names += ('\DosDevices\' + ([string]$vol.DriveLetter).Substring(0, 1).ToUpper() + ':') }
                    $names += ('\??\Volume{' + $guid.ToString() + '}')
                    foreach ($n in $names) {
                        $v = $md.GetValue($n)
                        if ($v -is [byte[]]) { $id = $v; break }
                    }
                    if (-not $id) {
                        $want = [Convert]::ToBase64String($dmio)
                        foreach ($n in @($md.GetValueNames())) {
                            $v = $md.GetValue($n)
                            if ($v -is [byte[]] -and [Convert]::ToBase64String($v) -eq $want) { $id = $v; break }
                        }
                    }
                } finally { $md.Close() }
            }
            if ($id -is [byte[]]) { return [byte[]]$id }
        }
        throw ('No volume of this computer is at ' + $Path + '. Nothing was changed.')
    }
    $disk = Get-Disk -Number $part.DiskNumber
    if (-not $AllowSystem -and ($disk.IsBoot -or $disk.IsSystem)) { throw ($Path + ' is on this computer''s Windows disk, which the moved server does not keep. Nothing was changed.') }
    if ([string]$disk.PartitionStyle -eq 'GPT') {
        return [byte[]]([Text.Encoding]::ASCII.GetBytes('DMIO:ID:') + ([guid][string]$part.Guid).ToByteArray())
    }
    return [byte[]]([BitConverter]::GetBytes([uint32]$disk.Signature) + [BitConverter]::GetBytes([int64]$part.Offset))
}

function Invoke-NewVolume {
    $in = Read-Input
    if (-not $in) { throw 'No disk was named.' }
    $number = [int]$in.disk
    $path = [string]$in.path
    $label = ([string]$in.label)
    if ($label.Length -gt 32) { $label = $label.Substring(0, 32) }
    $cluster = [int]$in.cluster
    $disk = Get-Disk -Number $number
    if ($disk.IsBoot -or $disk.IsSystem) { throw ('Disk ' + $number + ' holds this computer''s Windows.') }
    if ([string]$disk.PartitionStyle -ne 'RAW') { throw ('Disk ' + $number + ' is not empty, so it was left alone.') }
    if ((Test-Path -LiteralPath $path) -and @(Get-ChildItem -LiteralPath $path -Force).Count -gt 0) { throw ($path + ' is not empty.') }
    New-Item -ItemType Directory -Path $path -Force | Out-Null
    if ($disk.IsOffline) { Set-Disk -Number $number -IsOffline $false }
    if ($disk.IsReadOnly) { Set-Disk -Number $number -IsReadOnly $false }
    Write-Log ('Making an NTFS volume "' + $label + '" on disk ' + $number + '.')
    Initialize-Disk -Number $number -PartitionStyle GPT -ErrorAction Stop
    $part = New-Partition -DiskNumber $number -UseMaximumSize -AssignDriveLetter:$false -ErrorAction Stop
    Format-Volume -Partition $part -FileSystem NTFS -NewFileSystemLabel $label -AllocationUnitSize $cluster -Confirm:$false -Force -ErrorAction Stop | Out-Null
    Add-PartitionAccessPath -DiskNumber $number -PartitionNumber $part.PartitionNumber -AccessPath ($path.TrimEnd('\') + '\') -ErrorAction Stop
    return [ordered]@{ ok = $true; path = $path }
}

# Tells the old server's agent in the copy that its job was cut over to this
# computer (AGENTS.md rule 258). Without it the agent starts in the moved
# server, finds its job saved in the middle of the cutover and replicates
# again, and the console offers Cut over for a server that is already moved.
# Only the agent's own folder in the copy is touched, and only when present.
function Set-MovedServerMark([string]$Root, [string]$Job) {
    if (-not $Job -or $Job -notmatch '^[A-Za-z0-9._-]{1,128}$') { return }
    $agent = Join-Path $Root 'ProgramData\Server Inventory and Migration Manager Agent'
    if (-not (Test-Path -LiteralPath $agent -PathType Container)) { return }
    $text = '{"jobs":["' + $Job + '"],"at":"' + (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ') + '"}'
    [IO.File]::WriteAllText((Join-Path $agent 'moved-server.json'), $text, (New-Object Text.UTF8Encoding($false)))
    Write-Log 'Marked the old server''s replication job as cut over inside the copy, so its agent does not replicate again.'
}

function Invoke-Prepare {
    $result = [ordered]@{ ok = $false; facts = $null; drivers = 0; guestDrivers = @(); bootDrivers = @(); letters = @(); entry = ''; dc = $null; error = ''; step = 'check' }
    Write-Stage 'check'
    Write-Log 'Checking this computer and the copy.'
    $facts = Get-CheckFacts
    $result.facts = $facts
    if (@($facts.blocks).Count -gt 0) { $result.error = (@($facts.blocks) -join ' '); return $result }
    $in = Read-Input
    if (-not $in -or -not $in.files) { throw 'The fix-up files were not given.' }
    $files = @{}
    foreach ($p in $in.files.PSObject.Properties) { $files[$p.Name] = [string]$p.Value }
    New-Item -ItemType Directory -Path $WorkPath -Force | Out-Null
    $stamp = (Get-Date).ToString('yyyyMMdd-HHmmss')
    $result.step = 'drivers'; Write-Stage 'drivers'
    Write-Log 'Copying this computer''s own drivers.'
    $driverFolder = Join-Path $WorkPath ('Drivers-' + $stamp)
    $letters = @()
    if ($in.letters) {
        foreach ($l in @($in.letters)) {
            if ([string]$l.letter -notmatch '^[D-Zd-z]$') { throw 'A drive letter was not valid.' }
            $letters += [pscustomobject]@{ letter = ([string]$l.letter).ToUpper(); path = [string]$l.path; id = (Get-VolumeId ([string]$l.path)) }
        }
    }
    $result.drivers = Export-OwnDrivers $driverFolder
    $boot = @(Get-CimInstance -ClassName Win32_SystemDriver -Filter "StartMode='Boot' AND State='Running'" | ForEach-Object { [string]$_.Name })
    $result.step = 'mount'; Write-Stage 'mount'
    $paths = @(); $mounted = $false; $isos = @(); $isoRoots = @()
    try {
        foreach ($iso in @($in.driverIsos)) {
            if (-not $iso) { continue }
            $iso = [string]$iso
            if ($iso -notmatch '(?i)\.iso$' -or -not (Test-Path -LiteralPath $iso -PathType Leaf)) { throw ('The driver disc image ' + $iso + ' was not found.') }
            Write-Log ('Opening the driver disc image ' + $iso + ' read only.')
            Mount-DiskImage -ImagePath $iso -StorageType ISO -Access ReadOnly -ErrorAction Stop | Out-Null
            $isos += $iso
            $letter = ''
            for ($i = 0; $i -lt 20 -and -not $letter; $i++) { $letter = [string](Get-DiskImage -ImagePath $iso | Get-Volume).DriveLetter; if (-not $letter) { Start-Sleep -Milliseconds 500 } }
            if (-not $letter) { throw ('Windows gave the driver disc image ' + $iso + ' no drive letter.') }
            $isoRoots += ($letter + ':\')
        }
        Write-Log ('Opening the copy ' + $ImagePath + '.')
        try { Mount-DiskImage -ImagePath $ImagePath -NoDriveLetter -ErrorAction Stop | Out-Null } catch { Mount-DiskImage -ImagePath $ImagePath -ErrorAction Stop | Out-Null }
        $mounted = $true
        $disk = Get-DiskImage -ImagePath $ImagePath | Get-Disk
        if ($disk.IsOffline) {
            if ([string]$disk.OfflineReason -match 'Signature|Collision|4') { throw 'The copy''s disk has the same signature as a disk of this computer, so Windows would change it and the copy would not start. Nothing was changed.' }
            Set-Disk -Number $disk.Number -IsOffline $false
        }
        if ($disk.IsReadOnly) { Set-Disk -Number $disk.Number -IsReadOnly $false }
        $root = ''
        foreach ($part in @(Get-Partition -DiskNumber $disk.Number)) {
            if ($part.Size -lt 2GB) { continue }
            $folder = Join-Path $env:TEMP ('SIMM-Copy-' + [guid]::NewGuid().ToString('N'))
            New-Item -ItemType Directory -Path $folder -Force | Out-Null
            try { Add-PartitionAccessPath -DiskNumber $disk.Number -PartitionNumber $part.PartitionNumber -AccessPath ($folder + '\') } catch { Remove-Item -LiteralPath $folder -Force -ErrorAction SilentlyContinue; continue }
            $paths += , @($disk.Number, $part.PartitionNumber, $folder)
            if (Test-Path -LiteralPath (Join-Path $folder 'Windows\System32\config\SYSTEM')) { $root = $folder; break }
        }
        if (-not $root) { throw 'No Windows folder was found in the copy. A volume protected by BitLocker on the source cannot be read here. Nothing was changed.' }
        $kernel = (Get-Item -LiteralPath (Join-Path $root 'Windows\System32\ntoskrnl.exe')).VersionInfo
        if ($kernel.FileMajorPart -lt 6 -or ($kernel.FileMajorPart -eq 6 -and $kernel.FileMinorPart -lt 2)) { throw 'The copy holds a Windows older than Windows Server 2012, which cannot start from a virtual disk. Nothing was changed.' }
        $result.step = 'guestdrivers'; Write-Stage 'guestdrivers'
        $guest = @(Get-MissingDevices | Where-Object { $_.virtio })
        if ($guest.Count -gt 0) {
            $server = $true
            try { $server = ([string](Get-WindowsEdition -Path ($root + '\') -ErrorAction Stop).Edition -like 'Server*') } catch { Write-Log 'The copy''s Windows edition could not be read; using the server drivers.' }
            $tag = Get-OsTag ([int]$kernel.FileBuildPart) $server
            $roots = @(Get-DriverDiscs) + @($isoRoots)
            Write-Log ('Looking for signed drivers for ' + $guest.Count + ' device(s) without one, for ' + $tag + ', in ' + (@($roots) -join ', ') + '.')
            $found = Find-GuestDrivers $roots $guest $tag $server
            $needed = @(@($found.left) | Where-Object { $_.needed })
            if ($needed.Count -gt 0) { throw ('No signed driver was found for ' + (@($needed | ForEach-Object { $_.name + ' (' + $_.kind + ')' }) -join ', ') + ', which the moved server needs on this computer. Attach the platform''s guest tools disc (or the virtio-win ISO) to this computer and prepare again. Nothing was changed.') }
            foreach ($left in @($found.left)) { Write-Log ('No signed driver was found for ' + $left.name + '; the moved server works without it.') }
            foreach ($pkg in @($found.packages)) {
                Write-Log ('Adding ' + $pkg.inf + ' (signed by ' + (($pkg.signer -split ',')[0] -replace '^CN=', '') + ') for ' + (@($pkg.devices) -join ', ') + '.')
                Add-WindowsDriver -Path ($root + '\') -Driver $pkg.inf -ErrorAction Stop | Out-Null
                $result.guestDrivers += [ordered]@{ inf = $pkg.inf; signer = $pkg.signer; devices = @($pkg.devices) }
            }
        }
        if ($result.drivers -gt 0) {
            $result.step = 'adddrivers'; Write-Stage 'adddrivers'
            Write-Log ('Adding ' + $result.drivers + ' driver package(s) of this computer to the copy.')
            Add-WindowsDriver -Path ($root + '\') -Driver $driverFolder -Recurse -ErrorAction Stop | Out-Null
        }
        $result.step = 'bootdrivers'; Write-Stage 'bootdrivers'
        $result.bootDrivers = @(Set-BootDrivers $root $boot (Join-Path $WorkPath ('Boot-Drivers-' + $stamp + '.json')) $letters)
        $result.letters = @($letters | ForEach-Object { [ordered]@{ letter = $_.letter; path = $_.path } })
        $result.step = 'stage'; Write-Stage 'stage'
        Write-Log 'Writing the one-time fix-up into the copy.'
        $attach = $null; $dataDisks = @()
        if ($script:CopyDisks) {
            $dataDisks = @($script:CopyDisks | Where-Object { -not $_.windows })
            if ($dataDisks.Count -gt 0) {
                if (-not $in.attach) { throw 'The attach files for the server''s other disks were not given. Nothing was changed.' }
                $attach = @{}
                foreach ($p in $in.attach.PSObject.Properties) { $attach[$p.Name] = [string]$p.Value }
                Write-Log ('Writing the start-up script that attaches the server''s other ' + $dataDisks.Count + ' disk(s) at every start.')
            }
        }
        Add-StartupScript $root $files $attach $dataDisks $in.dcMove $in.moveFirst $letters
        if ($script:DcResult) { $result.dc = $script:DcResult }
        Set-MovedServerMark $root ([string]$in.agentJob)
    } finally {
        foreach ($p in $paths) { try { Remove-PartitionAccessPath -DiskNumber $p[0] -PartitionNumber $p[1] -AccessPath ($p[2] + '\') } catch { }; Remove-Item -LiteralPath $p[2] -Force -ErrorAction SilentlyContinue }
        if ($mounted) { Dismount-DiskImage -ImagePath $ImagePath -ErrorAction SilentlyContinue }
        foreach ($iso in $isos) { Dismount-DiskImage -ImagePath $iso -ErrorAction SilentlyContinue | Out-Null }
        Remove-Item -LiteralPath $driverFolder -Recurse -Force -ErrorAction SilentlyContinue
    }
    $result.step = 'boot'; Write-Stage 'boot'
    Write-Log 'Adding a boot entry for the copy. The next start uses it once; when the copy starts, it becomes the default.'
    $backup = Join-Path $WorkPath ('BCD-before-' + $stamp)
    $r = Invoke-Native $script:Bcd @('/export', $backup)
    if ($r.Code -ne 0) { throw ('The boot settings could not be saved first, so nothing was changed there: ' + $r.Text) }
    $r = Invoke-Native $script:Bcd @('/copy', '{current}', '/d', $script:Description)
    if ($r.Code -ne 0 -or $r.Text -notmatch '(\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\})') { throw ('The boot entry could not be made: ' + $r.Text) }
    $id = $Matches[1]
    $result.entry = $id
    $device = 'vhd=[' + $facts.volume + ']' + $ImagePath.Substring(2)
    foreach ($bcdArgs in @(@('/set', $id, 'device', $device), @('/set', $id, 'osdevice', $device), @('/bootsequence', $id))) {
        $r = Invoke-Native $script:Bcd $bcdArgs
        if ($r.Code -ne 0) {
            [void](Invoke-Native $script:Bcd @('/delete', $id))
            throw ('The boot entry could not be set (' + ($bcdArgs -join ' ') + '): ' + $r.Text + '. It was removed again.')
        }
    }
    $result.ok = $true
    $result.step = 'done'
    return $result
}

# The old server's system drive copied as files (AGENTS.md rule 215). The
# stage is a folder of this computer's own system drive, ImagePath here.
function Find-RecoveryImage([string]$Work) {
    $own = Join-Path $env:SystemRoot 'System32\Recovery\Winre.wim'
    if (Test-Path -LiteralPath $own) { return [pscustomobject]@{ Path = $own; Cleanup = $null } }
    # Windows keeps Winre.wim in its recovery partition once recovery is set
    # up: read it through a temporary folder, never a drive letter.
    $info = Invoke-Native (Join-Path $env:SystemRoot 'System32\reagentc.exe') @('/info')
    if ($info.Text -notmatch 'harddisk(\d+)\\partition(\d+)\\(\S+)') { return $null }
    $diskNo = [int]$Matches[1]; $partNo = [int]$Matches[2]; $rel = $Matches[3]
    $folder = Join-Path $Work ('Recovery-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $folder -Force | Out-Null
    try { Add-PartitionAccessPath -DiskNumber $diskNo -PartitionNumber $partNo -AccessPath ($folder + '\') -ErrorAction Stop } catch { Remove-Item -LiteralPath $folder -Force -ErrorAction SilentlyContinue; return $null }
    $wim = Join-Path (Join-Path $folder $rel) 'Winre.wim'
    $cleanup = { param($f, $d, $p) try { Remove-PartitionAccessPath -DiskNumber $d -PartitionNumber $p -AccessPath ($f + '\') } catch { }; Remove-Item -LiteralPath $f -Force -ErrorAction SilentlyContinue }.GetNewClosure()
    if (-not (Test-Path -LiteralPath $wim)) { & $cleanup $folder $diskNo $partNo; return $null }
    return [pscustomobject]@{ Path = $wim; Cleanup = { & $cleanup $folder $diskNo $partNo }.GetNewClosure() }
}

# The boot disk controllers of this computer (rule 306): storage controllers
# (SCSIAdapter, HDC) whose driver starts at boot, with the driver file, its
# INF and whether the package ships with Windows. Read only.
function Get-BootStorage {
    $out = New-Object System.Collections.ArrayList
    $classes = @('{4d36e97b-e325-11ce-bfc1-08002be10318}', '{4d36e96a-e325-11ce-bfc1-08002be10318}')
    $seen = @{}
    foreach ($d in @(Get-CimInstance -ClassName Win32_PnPEntity -ErrorAction SilentlyContinue)) {
        $cls = ([string]$d.ClassGuid).ToLower()
        if ($classes -notcontains $cls -or -not $d.Service -or [int]$d.ConfigManagerErrorCode -ne 0) { continue }
        $svc = [string]$d.Service
        $key = 'HKLM:\SYSTEM\CurrentControlSet\Services\' + $svc
        $s = Get-ItemProperty -LiteralPath $key -ErrorAction SilentlyContinue
        if (-not $s -or [int]$s.Start -ne 0) { continue }
        $file = $svc.ToLower() + '.sys'
        if ($s.ImagePath) { $file = (Split-Path -Leaf ([string]$s.ImagePath)).ToLower() }
        $inf = ''; $provider = ''
        $enum = Get-ItemProperty -LiteralPath ('HKLM:\SYSTEM\CurrentControlSet\Enum\' + [string]$d.PNPDeviceID) -ErrorAction SilentlyContinue
        if ($enum -and $enum.Driver) {
            $cl = Get-ItemProperty -LiteralPath ('HKLM:\SYSTEM\CurrentControlSet\Control\Class\' + [string]$enum.Driver) -ErrorAction SilentlyContinue
            if ($cl) { $inf = [string]$cl.InfPath; $provider = [string]$cl.ProviderName }
        }
        $inbox = -not ($inf -match '^(?i)oem\d+\.inf$')
        if (-not $inf) { $inbox = $false }
        $inStore = $false
        if ($inf) { $inStore = Test-Path -LiteralPath (Join-Path $env:SystemRoot ('INF\' + $inf)) }
        if ($seen[$svc]) { continue }
        $seen[$svc] = $true
        [void]$out.Add([ordered]@{ name = [string]$d.Name; service = $svc; file = $file; inf = $inf; provider = $provider; inbox = [bool]$inbox; inStore = [bool]$inStore })
    }
    return @($out)
}

# What a recovery image holds, listed without mounting it (DISM
# /List-Image): its driver files and whether it ships its own winpeshl.ini
# (rule 306). The listing is kept per image size and time, so a later check
# reads it from the cache.
function Get-WinreListing([string]$Wim) {
    $tools = (Test-Path -LiteralPath "$env:SystemRoot\System32\takeown.exe") -and (Test-Path -LiteralPath "$env:SystemRoot\System32\icacls.exe")
    $info = Get-Item -LiteralPath $Wim -Force -ErrorAction SilentlyContinue
    if (-not $info) { return [ordered]@{ path = $Wim; listed = $false; error = 'The recovery image could not be read.'; drivers = @(); winpeshl = $false; tools = [bool]$tools } }
    $key = $Wim + '|' + $info.Length + '|' + $info.LastWriteTimeUtc.Ticks
    $cache = Join-Path $WorkPath 'winre-listing.json'
    try {
        $c = Get-Content -LiteralPath $cache -Raw -ErrorAction Stop | ConvertFrom-Json
        if ([string]$c.key -eq $key) { return [ordered]@{ path = $Wim; listed = $true; error = ''; drivers = @($c.drivers); winpeshl = [bool]$c.winpeshl; tools = [bool]$tools } }
    } catch { }
    $r = Invoke-Native (Join-Path $env:SystemRoot 'System32\Dism.exe') @('/English', '/List-Image', ('/ImageFile:' + $Wim), '/Index:1')
    if ($r.Code -ne 0) { return [ordered]@{ path = $Wim; listed = $false; error = ('DISM could not list it: ' + ([string]$r.Text).Trim()); drivers = @(); winpeshl = $false; tools = [bool]$tools } }
    $drivers = @{}; $winpeshl = $false
    foreach ($line in ([string]$r.Text -split "`r?`n")) {
        $l = $line.Trim()
        if ($l -match '(?i)\\Windows\\System32\\drivers\\([^\\]+\.sys)$') { $drivers[$Matches[1].ToLower()] = $true }
        elseif ($l -match '(?i)\\Windows\\System32\\DriverStore\\FileRepository\\[^\\]+\\([^\\]+\.sys)$') { $drivers[$Matches[1].ToLower()] = $true }
        elseif ($l -match '(?i)\\Windows\\System32\\winpeshl\.ini$') { $winpeshl = $true }
    }
    $list = @($drivers.Keys | Sort-Object)
    try {
        New-Item -ItemType Directory -Path $WorkPath -Force | Out-Null
        [IO.File]::WriteAllText($cache, ([ordered]@{ key = $key; drivers = $list; winpeshl = $winpeshl } | ConvertTo-Json -Depth 3), (New-Object Text.UTF8Encoding($false)))
    } catch { }
    return [ordered]@{ path = $Wim; listed = $true; error = ''; drivers = $list; winpeshl = $winpeshl; tools = [bool]$tools }
}

function Get-FilesFacts {
    $facts = [ordered]@{ computer = [string]$env:COMPUTERNAME; windows = ''; build = 0; uefi = $false; stage = $ImagePath; volume = ''; freeBytes = [int64]0; needBytes = [int64]0; bitLocker = $false; runningFromVhd = $false; recovery = $false; stagedWindows = ''; guestDrivers = $null; rehearsed = $false; rehearsalSeconds = 0; blocks = @(); notes = @() }
    $blocks = New-Object System.Collections.ArrayList
    $notes = New-Object System.Collections.ArrayList
    $os = Get-CimInstance -ClassName Win32_OperatingSystem
    $facts.windows = [string]$os.Caption
    $facts.build = [int]$os.BuildNumber
    $v = [Environment]::OSVersion.Version
    if ($v.Major -lt 6 -or ($v.Major -eq 6 -and $v.Minor -lt 2)) { [void]$blocks.Add('This computer runs ' + $facts.windows + '. Swapping in the moved server needs Windows Server 2012 or later here.') }
    $current = Get-CurrentEntry
    $facts.uefi = ($current -match 'winload\.efi')
    if ($current -match 'vhd=\[') { $facts.runningFromVhd = $true; [void]$blocks.Add('This computer runs from a virtual disk. Swap files from its own Windows.') }
    $facts.volume = $env:SystemDrive
    if (([IO.Path]::GetPathRoot($ImagePath)).TrimEnd('\') -ine $env:SystemDrive) { [void]$blocks.Add('The staged files must be on this computer''s Windows drive (' + $env:SystemDrive + ').') }
    $vol = Get-Volume -DriveLetter $env:SystemDrive.Substring(0, 1)
    $facts.freeBytes = [int64]$vol.SizeRemaining
    if ([string]$vol.FileSystem -ne 'NTFS') { [void]$blocks.Add('This computer''s Windows drive is not NTFS.') }
    try {
        $bl = Get-CimInstance -Namespace 'root\cimv2\security\microsoftvolumeencryption' -ClassName Win32_EncryptableVolume -Filter ("DriveLetter='" + $env:SystemDrive + "'") -ErrorAction Stop
        if ($bl -and [int]$bl.ProtectionStatus -ne 0) { $facts.bitLocker = $true; [void]$blocks.Add('BitLocker protects ' + $env:SystemDrive + '. Windows Recovery could not swap the files without its recovery key: turn BitLocker off there first, or copy the system drive as a virtual disk.') }
    } catch { }
    $facts.guestDrivers = Get-GuestDriverFacts
    foreach ($n in (Get-GuestDriverNotes $facts.guestDrivers)) { [void]$notes.Add($n) }
    $rec = Find-RecoveryImage $WorkPath
    try { $facts.bootStorage = @(Get-BootStorage) } catch { $facts.bootStorage = @() }
    if ($rec) {
        $facts.recovery = $true
        try { $facts.winre = Get-WinreListing ([string]$rec.Path) } catch { $facts.winre = [ordered]@{ listed = $false; error = $_.Exception.Message; drivers = @(); winpeshl = $false; tools = $true } }
        if ($rec.Cleanup) { & $rec.Cleanup }
    } else { [void]$blocks.Add('This computer has no Windows Recovery image (Winre.wim), which swaps the files at the restart. Copy the system drive as a virtual disk instead.') }
    $kernel = Join-Path $ImagePath 'Windows\System32\ntoskrnl.exe'
    if (-not (Test-Path -LiteralPath (Join-Path $ImagePath 'Windows\System32\config\SYSTEM')) -or -not (Test-Path -LiteralPath $kernel)) { [void]$blocks.Add('The old server''s Windows is not in ' + $ImagePath + ' yet. Let the system drive''s copy finish first.') }
    else {
        $k = (Get-Item -LiteralPath $kernel).VersionInfo
        $facts.stagedWindows = ('{0}.{1}.{2}' -f $k.FileMajorPart, $k.FileMinorPart, $k.FileBuildPart)
        if ($k.FileMajorPart -lt 6 -or ($k.FileMajorPart -eq 6 -and $k.FileMinorPart -lt 2)) { [void]$blocks.Add('The old server runs a Windows older than Windows Server 2012, which this cannot move.') }
    }
    # The swap only renames on one volume: it needs room for the recovery
    # image, the fix-up and what Windows writes on its first start.
    $facts.needBytes = [int64]4GB
    if ($facts.freeBytes -lt $facts.needBytes) { [void]$blocks.Add(('{0} has {1:N1} GB free; the swap needs at least 4 GB.' -f $env:SystemDrive, ($facts.freeBytes / 1GB))) }
    # Every write Prepare makes, rehearsed while the old server still runs.
    # The swap image itself is rehearsed at most every 6 hours (a minute or
    # two of DISM), the rest at every check.
    if ($facts.stagedWindows -and @($blocks).Count -eq 0) {
        New-Item -ItemType Directory -Path $WorkPath -Force | Out-Null
        $mark = Join-Path $WorkPath 'swap-rehearsal.json'
        $deep = $true
        if (Test-Path -LiteralPath $mark) { $deep = ((Get-Date) - (Get-Item -LiteralPath $mark).LastWriteTime).TotalHours -gt 6 }
        $rehearsalStart = Get-Date
        $problems = @(Test-PrepareWrites $ImagePath.TrimEnd('\') $deep)
        $facts.rehearsalSeconds = [Math]::Round(((Get-Date) - $rehearsalStart).TotalSeconds, 1)
        foreach ($p in $problems) { [void]$blocks.Add($p) }
        $facts.rehearsed = $true
        if ($deep -and $problems.Count -eq 0) { [IO.File]::WriteAllText($mark, ('{"at":"' + (Get-Date).ToUniversalTime().ToString('o') + '"}'), (New-Object Text.UTF8Encoding($false))) }
    }
    # What Prepare needs to make the swap's boot entry (rule 292), read
    # before the old server is shut down: boot.sdi and the boot settings.
    # Rule 313: Server Core has no Windows\Boot\DVD, so boot.sdi is also
    # taken from Windows Recovery's own folder, the staged copy, another
    # Windows or Windows Setup media.
    $sdi = $null
    try { $sdi = Find-BootSdi ([bool]$facts.uefi) $ImagePath; $facts.bootSdi = $sdi.Source } catch { [void]$blocks.Add($_.Exception.Message + ' Attach Windows Setup media (an ISO of the same Windows) to this computer and check again, or copy the system drive as a virtual disk instead.') } finally { if ($sdi -and $sdi.Cleanup) { & $sdi.Cleanup } }
    $bm = Invoke-Native $script:Bcd @('/enum', '{bootmgr}')
    if ($bm.Code -ne 0) { [void]$blocks.Add('This computer''s boot settings could not be read, so the swap''s boot entry could not be made: ' + $bm.Text + ' Run the application as an administrator.') }
    $pending = $false
    foreach ($k in @('HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending', 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired')) { if (Test-Path -LiteralPath $k) { $pending = $true } }
    if ($pending) { [void]$notes.Add('Windows on this computer is waiting to restart after updates. Restart it before the cutover, so Windows Update does not restart it part way through.') }
    [void]$notes.Add('This computer''s own files are kept in a "Before move" folder of ' + $env:SystemDrive + ' and nothing is deleted.')
    $facts.blocks = @($blocks)
    $facts.notes = @($notes)
    return $facts
}

# boot.sdi, which starting Windows Recovery from a file needs (rule 292).
# Rule 313 (DC lab run 1: Server Core has no Windows\Boot\DVD, so the files
# method was blocked): the first that exists of this Windows'
# Boot\DVD\<EFI|PCAT>, Windows Recovery's own folder (reagentc puts boot.sdi
# beside Winre.wim; its boot entry points there), the staged copy's
# Windows\Boot\DVD, another Windows on a fixed drive, and Windows Setup
# media in a CD/DVD drive (\boot\boot.sdi). The file is the same for every
# Windows since Vista. Returns Path, Source and Cleanup (a temporary folder
# mount of the recovery partition, or $null); call Cleanup after copying.
function Find-BootSdi([bool]$Uefi, [string]$Staged = '') {
    $kinds = @($(if ($Uefi) { 'EFI' } else { 'PCAT' }), 'EFI', 'PCAT') | Select-Object -Unique
    foreach ($kind in $kinds) {
        $p = Join-Path $env:SystemRoot ('Boot\DVD\' + $kind + '\boot.sdi')
        if (Test-Path -LiteralPath $p -PathType Leaf) { return [pscustomobject]@{ Path = $p; Source = 'this Windows'; Cleanup = $null } }
    }
    foreach ($p in @((Join-Path $env:SystemRoot 'System32\Recovery\boot.sdi'), (Join-Path $env:SystemDrive 'Recovery\WindowsRE\boot.sdi'))) {
        if (Test-Path -LiteralPath $p -PathType Leaf) { return [pscustomobject]@{ Path = $p; Source = 'Windows Recovery (' + $p + ')'; Cleanup = $null } }
    }
    $work = $WorkPath
    if (-not $work) { $work = $env:TEMP }
    New-Item -ItemType Directory -Path $work -Force -ErrorAction SilentlyContinue | Out-Null
    $rec = $null
    try { $rec = Find-RecoveryImage $work } catch { }
    if ($rec) {
        $p = Join-Path (Split-Path -Parent $rec.Path) 'boot.sdi'
        if (Test-Path -LiteralPath $p -PathType Leaf) { return [pscustomobject]@{ Path = $p; Source = 'the recovery partition (Windows Recovery)'; Cleanup = $rec.Cleanup } }
        if ($rec.Cleanup) { & $rec.Cleanup }
    }
    if ($Staged -and (Test-Path -LiteralPath $Staged -PathType Container)) {
        foreach ($kind in $kinds) {
            $p = Join-Path $Staged ('Windows\Boot\DVD\' + $kind + '\boot.sdi')
            if (Test-Path -LiteralPath $p -PathType Leaf) { return [pscustomobject]@{ Path = $p; Source = 'the staged copy'; Cleanup = $null } }
        }
    }
    foreach ($v in @(Get-CimInstance -ClassName Win32_Volume -ErrorAction SilentlyContinue | Where-Object { $_.DriveLetter -and ([int]$_.DriveType -eq 3 -or [int]$_.DriveType -eq 5) })) {
        $root = [string]$v.DriveLetter + '\'
        $tries = @()
        if ([int]$v.DriveType -eq 3) { foreach ($kind in $kinds) { $tries += (Join-Path $root ('Windows\Boot\DVD\' + $kind + '\boot.sdi')) } }
        else { $tries += (Join-Path $root 'boot\boot.sdi') }
        foreach ($p in $tries) {
            if (Test-Path -LiteralPath $p -PathType Leaf) { return [pscustomobject]@{ Path = $p; Source = $(if ([int]$v.DriveType -eq 5) { 'Windows Setup media on ' + $v.DriveLetter } else { 'the Windows on ' + $v.DriveLetter }); Cleanup = $null } }
        }
    }
    throw 'This computer has no boot.sdi, which starting Windows Recovery from a file needs: not in Windows\Boot\DVD (Server Core has none), the Windows Recovery folder, the staged copy or a Windows Setup disc. Nothing was changed.'
}

function Get-BootSdi([bool]$Uefi) { return (Find-BootSdi $Uefi $ImagePath) }

# True when an error (or one it wraps) is Windows refusing access.
function Test-AccessDenied($ErrorRecord) {
    $e = $ErrorRecord
    if ($e -is [System.Management.Automation.ErrorRecord]) { $e = $e.Exception }
    while ($e) {
        if ($e -is [UnauthorizedAccessException] -or $e -is [System.Security.SecurityException]) { return $true }
        if (([int64]$e.HResult -band 0xFFFF) -eq 5) { return $true }
        if ([string]$e.Message -match '(?i)access (to the path .*)?is denied|access denied') { return $true }
        $e = $e.InnerException
    }
    return $false
}

# True when an error is a file held open by another program (sharing or
# lock violation), which waiting fixes.
function Test-InUse($ErrorRecord) {
    $e = $ErrorRecord
    if ($e -is [System.Management.Automation.ErrorRecord]) { $e = $e.Exception }
    while ($e) {
        $code = ([int64]$e.HResult -band 0xFFFF)
        if ($code -eq 32 -or $code -eq 33) { return $true }
        if ([string]$e.Message -match '(?i)being used by another process|locked a portion') { return $true }
        $e = $e.InnerException
    }
    return $false
}

# Makes one existing file or folder writable for this administrator: takes
# ownership for Administrators, grants Administrators full control and
# clears read-only. Used only on the application's own copies (the swap
# image, the staged Windows), never on this computer's own Windows.
function Grant-AdminWrite([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path)) { return }
    $take = Invoke-Native (Join-Path $env:SystemRoot 'System32\takeown.exe') @('/f', $Path, '/a')
    if ($take.Code -ne 0) { Write-Log ('Could not take ownership of ' + $Path + ': ' + $take.Text) }
    $grant = Invoke-Native (Join-Path $env:SystemRoot 'System32\icacls.exe') @($Path, '/grant', '*S-1-5-32-544:F')
    if ($grant.Code -ne 0) { Write-Log ('Could not grant Administrators access to ' + $Path + ': ' + $grant.Text) }
    try {
        $item = Get-Item -LiteralPath $Path -Force
        if ($item.Attributes -band [IO.FileAttributes]::ReadOnly) { $item.Attributes = ($item.Attributes -band (-bnot [IO.FileAttributes]::ReadOnly)) }
    } catch { Write-Log ('Could not clear read-only on ' + $Path + ': ' + $_.Exception.Message) }
}

# Runs $Action, which writes $Path. Access denied: makes $Path (or, for a
# new file, its folder) writable once and tries again. In use: waits and
# tries again, up to about half a minute. Anything else stops as before.
function Invoke-Write([string]$Path, [scriptblock]$Action) {
    $granted = $false
    for ($try = 1; ; $try++) {
        try { & $Action; return } catch {
            $err = $_
            if ((Test-AccessDenied $err) -and -not $granted) {
                $granted = $true
                $on = $Path
                if (-not (Test-Path -LiteralPath $on)) { $on = Split-Path -Parent $Path }
                Write-Log ('Windows refused writing ' + $Path + '; taking it over for Administrators and trying again.')
                Grant-AdminWrite $on
                if ($on -ne $Path) { Grant-AdminWrite $Path }
                continue
            }
            if ((Test-InUse $err) -and $try -lt 8) {
                Write-Log ('Another program holds ' + $Path + '; trying again.')
                Start-Sleep -Seconds ([Math]::Min(2 * $try, 8))
                continue
            }
            throw
        }
    }
}

# This computer's own third-party storage drivers (SCSI adapters and disk
# controllers, such as a KVM platform's VirtIO storage). Windows Recovery
# made from this computer's Winre.wim may not have them, and without them
# it cannot see the drive the swap works on.
function Get-OwnStorageDrivers {
    $infs = @()
    try {
        foreach ($d in @(Get-WindowsDriver -Online -ErrorAction Stop)) {
            if ([string]$d.ClassName -notin @('SCSIAdapter', 'HDC')) { continue }
            $inf = [string]$d.OriginalFileName
            if ($inf -and (Test-Path -LiteralPath $inf)) { $infs += $inf }
        }
    } catch { Write-Log ('This computer''s drivers could not be listed: ' + $_.Exception.Message) }
    return @($infs | Sort-Object -Unique)
}

# The swap: a copy of this computer's own Winre.wim that runs this
# application's own signed executable in place of the recovery tools.
function New-SwapImage([string]$Wim, [string]$Exe, [string]$SwapFolder, [string]$Marker, [string]$WimName = 'swap.wim', [string]$ModeFlag = '--swap-system') {
    $sig = Get-AuthenticodeSignature -LiteralPath $Exe
    $mount = Join-Path $WorkPath ('SwapImage-' + [guid]::NewGuid().ToString('N'))
    $target = Join-Path $SwapFolder $WimName
    New-Item -ItemType Directory -Path $mount -Force | Out-Null
    $copy = Join-Path $SwapFolder ($WimName + '-new.wim')
    # A Prepare stopped part way can leave this copy mounted or read-only.
    foreach ($m in @(Get-WindowsImage -Mounted -ErrorAction SilentlyContinue)) {
        if ([string]$m.ImagePath -ieq $copy) {
            Write-Log ('Discarding a swap image left mounted at ' + $m.Path + '.')
            try { Dismount-WindowsImage -Path $m.Path -Discard -ErrorAction Stop | Out-Null } catch { Write-Log ('It could not be discarded: ' + $_.Exception.Message) }
        }
    }
    try { Clear-WindowsCorruptMountPoint -ErrorAction SilentlyContinue | Out-Null } catch { }
    if (Test-Path -LiteralPath $copy) { Invoke-Write $copy { Remove-Item -LiteralPath $copy -Force -ErrorAction Stop } }
    Invoke-Write $copy { Copy-Item -LiteralPath $Wim -Destination $copy -Force -ErrorAction Stop }
    Set-ItemProperty -LiteralPath $copy -Name IsReadOnly -Value $false
    $saved = $false
    try {
        Mount-WindowsImage -ImagePath $copy -Index 1 -Path $mount -ErrorAction Stop | Out-Null
        # Windows Recovery must see this computer's disks to find the stage.
        foreach ($inf in @(Get-OwnStorageDrivers)) {
            try {
                Add-WindowsDriver -Path $mount -Driver $inf -ErrorAction Stop | Out-Null
                Write-Log ('Added this computer''s storage driver ' + (Split-Path -Leaf $inf) + ' to the swap image.')
            } catch { Write-Log ('The storage driver ' + $inf + ' could not be added to the swap image: ' + $_.Exception.Message) }
        }
        $dir = Join-Path $mount 'SIMM'
        Invoke-Write $dir { New-Item -ItemType Directory -Path $dir -Force -ErrorAction Stop | Out-Null }
        $swapExe = Join-Path $dir 'Swap.exe'
        Invoke-Write $swapExe { Copy-Item -LiteralPath $Exe -Destination $swapExe -Force -ErrorAction Stop }
        $ini = "[LaunchApps]`r`n%SYSTEMDRIVE%\SIMM\Swap.exe, " + $ModeFlag + " " + $Marker + "`r`n"
        # Windows Recovery ships its own winpeshl.ini, owned by
        # TrustedInstaller and read-only to Administrators (DEPOTMAINNEW,
        # 2026-12-16). Only this copy of the image is changed.
        $iniPath = Join-Path $mount 'Windows\System32\winpeshl.ini'
        if (Test-Path -LiteralPath $iniPath) { Grant-AdminWrite $iniPath }
        Invoke-Write $iniPath { [IO.File]::WriteAllText($iniPath, $ini, (New-Object Text.UTF8Encoding($false))) }
        if ([IO.File]::ReadAllText($iniPath) -ne $ini) { throw 'The swap image''s start file did not take the swap''s command.' }
        Dismount-WindowsImage -Path $mount -Save -ErrorAction Stop | Out-Null
        $saved = $true
    } finally {
        if (-not $saved) { try { Dismount-WindowsImage -Path $mount -Discard -ErrorAction SilentlyContinue | Out-Null } catch { } }
        Remove-Item -LiteralPath $mount -Recurse -Force -ErrorAction SilentlyContinue
    }
    if (Test-Path -LiteralPath $target) { Invoke-Write $target { Remove-Item -LiteralPath $target -Force -ErrorAction Stop } }
    Invoke-Write $target { Move-Item -LiteralPath $copy -Destination $target -ErrorAction Stop }
    return [string]$sig.Status
}

function Remove-SwapEntries {
    $r = Invoke-Native $script:Bcd @('/enum', 'all')
    $removed = 0
    foreach ($block in ($r.Text -split "(`r?`n){2,}")) {
        if ($block -notmatch '(?m)^identifier\s+(\{[0-9A-Fa-f-]{36}\})') { continue }
        $id = $Matches[1]
        if ($block -match ('(?m)^description\s+' + [regex]::Escape($script:SwapDescription) + '( ramdisk)?\s*$')) {
            $d = Invoke-Native $script:Bcd @('/delete', $id)
            if ($d.Code -eq 0) { $removed++ }
        }
    }
    return $removed
}

function Invoke-PrepareFiles {
    $result = [ordered]@{ ok = $false; facts = $null; drivers = 0; guestDrivers = @(); bootDrivers = @(); letters = @(); entry = ''; options = ''; signature = ''; dc = $null; error = ''; step = 'check' }
    $facts = Get-FilesFacts
    $result.facts = $facts
    if (@($facts.blocks).Count -gt 0) { $result.error = (@($facts.blocks) -join ' '); return $result }
    $in = Read-Input
    if (-not $in -or -not $in.files) { throw 'The fix-up files were not given.' }
    $exe = [string]$in.exe
    if (-not $exe -or -not (Test-Path -LiteralPath $exe -PathType Leaf)) { throw 'This application''s program file was not found.' }
    $marker = [string]$in.marker
    if ($marker -notmatch '^[0-9a-f]{32}$') { throw 'The swap was not named.' }
    if ([string]$in.dcRestore -eq 'genid') { $script:DcRestore = 'genid' }
    $files = @{}
    foreach ($p in $in.files.PSObject.Properties) { $files[$p.Name] = [string]$p.Value }
    New-Item -ItemType Directory -Path $WorkPath -Force | Out-Null
    $stamp = (Get-Date).ToString('yyyyMMdd-HHmmss')
    # A Prepare stopped by a power cut can leave its swap image mounted:
    # discard it, so this Prepare starts clean (rule 292).
    foreach ($old in @(Get-ChildItem -LiteralPath $WorkPath -Directory -Filter 'SwapImage-*' -ErrorAction SilentlyContinue)) {
        try { Dismount-WindowsImage -Path $old.FullName -Discard -ErrorAction Stop | Out-Null } catch { }
        Remove-Item -LiteralPath $old.FullName -Recurse -Force -ErrorAction SilentlyContinue
    }
    try { Clear-WindowsCorruptMountPoint -ErrorAction SilentlyContinue | Out-Null } catch { }
    $root = $ImagePath.TrimEnd('\')
    $moved = Split-Path -Parent $root
    # The swap's Windows Recovery files sit in a root folder with no space in
    # its name: the ramdisk path of a boot entry is safest without one.
    # Kept at the root by the swap (swapKeep).
    $swapFolder = $moved.Substring(0, 2) + '\SIMMSwap'
    New-Item -ItemType Directory -Path $swapFolder -Force | Out-Null
    $letters = @()
    $letters += [pscustomobject]@{ letter = 'C'; path = ($env:SystemDrive + '\'); id = (Get-VolumeId $env:SystemDrive $true) }
    if ($in.letters) {
        foreach ($l in @($in.letters)) {
            if ([string]$l.letter -notmatch '^[D-Zd-z]$') { throw 'A drive letter was not valid.' }
            $letters += [pscustomobject]@{ letter = ([string]$l.letter).ToUpper(); path = [string]$l.path; id = (Get-VolumeId ([string]$l.path)) }
        }
    }
    $result.step = 'drivers'; Write-Stage 'drivers'
    Write-Log 'Copying this computer''s own drivers.'
    $driverFolder = Join-Path $WorkPath ('Drivers-' + $stamp)
    $result.drivers = Export-OwnDrivers $driverFolder
    $boot = @(Get-CimInstance -ClassName Win32_SystemDriver -Filter "StartMode='Boot' AND State='Running'" | ForEach-Object { [string]$_.Name })
    $isos = @(); $isoRoots = @(); $rec = $null
    try {
        foreach ($iso in @($in.driverIsos)) {
            if (-not $iso) { continue }
            $iso = [string]$iso
            if ($iso -notmatch '(?i)\.iso$' -or -not (Test-Path -LiteralPath $iso -PathType Leaf)) { throw ('The driver disc image ' + $iso + ' was not found.') }
            Mount-DiskImage -ImagePath $iso -StorageType ISO -Access ReadOnly -ErrorAction Stop | Out-Null
            $isos += $iso
            $letter = ''
            for ($i = 0; $i -lt 20 -and -not $letter; $i++) { $letter = [string](Get-DiskImage -ImagePath $iso | Get-Volume).DriveLetter; if (-not $letter) { Start-Sleep -Milliseconds 500 } }
            if (-not $letter) { throw ('Windows gave the driver disc image ' + $iso + ' no drive letter.') }
            $isoRoots += ($letter + ':\')
        }
        $kernel = (Get-Item -LiteralPath (Join-Path $root 'Windows\System32\ntoskrnl.exe')).VersionInfo
        $result.step = 'guestdrivers'; Write-Stage 'guestdrivers'
        $guest = @(Get-MissingDevices | Where-Object { $_.virtio })
        if ($guest.Count -gt 0) {
            $server = $true
            try { $server = ([string](Get-WindowsEdition -Path ($root + '\') -ErrorAction Stop).Edition -like 'Server*') } catch { }
            $tag = Get-OsTag ([int]$kernel.FileBuildPart) $server
            $found = Find-GuestDrivers (@(Get-DriverDiscs) + @($isoRoots)) $guest $tag $server
            $needed = @(@($found.left) | Where-Object { $_.needed })
            if ($needed.Count -gt 0) { throw ('No signed driver was found for ' + (@($needed | ForEach-Object { $_.name + ' (' + $_.kind + ')' }) -join ', ') + ', which the moved server needs on this computer. Attach the platform''s guest tools disc (or the virtio-win ISO) to this computer and prepare again. Nothing was changed.') }
            foreach ($pkg in @($found.packages)) {
                Write-Log ('Adding ' + $pkg.inf + ' for ' + (@($pkg.devices) -join ', ') + '.')
                Add-WindowsDriver -Path ($root + '\') -Driver $pkg.inf -ErrorAction Stop | Out-Null
                $result.guestDrivers += [ordered]@{ inf = $pkg.inf; signer = $pkg.signer; devices = @($pkg.devices) }
            }
        }
        if ($result.drivers -gt 0) {
            $result.step = 'adddrivers'; Write-Stage 'adddrivers'
            Write-Log ('Adding ' + $result.drivers + ' driver package(s) of this computer to the moved server.')
            Add-WindowsDriver -Path ($root + '\') -Driver $driverFolder -Recurse -ErrorAction Stop | Out-Null
        }
        $result.step = 'bootdrivers'; Write-Stage 'bootdrivers'
        $result.bootDrivers = @(Set-BootDrivers $root $boot (Join-Path $WorkPath ('Boot-Drivers-' + $stamp + '.json')) $letters $false)
        $result.letters = @($letters | ForEach-Object { [ordered]@{ letter = $_.letter; path = $_.path } })
        $result.step = 'stage'; Write-Stage 'stage'
        Write-Log 'Writing the one-time fix-up into the moved server.'
        Add-StartupScript $root $files $null @() $in.dcMove $in.moveFirst @($letters | Where-Object { $_.letter -ne 'C' })
        if ($script:DcResult) { $result.dc = $script:DcResult }
        Set-MovedServerMark $root ([string]$in.agentJob)
        $result.step = 'recovery'; Write-Stage 'recovery'
        Write-Log 'Making the one-time swap from this computer''s Windows Recovery image.'
        $rec = Find-RecoveryImage $WorkPath
        if (-not $rec) { throw 'This computer has no Windows Recovery image. Nothing was changed in its boot settings.' }
        $result.signature = New-SwapImage $rec.Path $exe $swapFolder $marker
        $sdi = Join-Path $swapFolder 'boot.sdi'
        $sdiFrom = Get-BootSdi ([bool]$facts.uefi)
        try { Invoke-Write $sdi { Copy-Item -LiteralPath $sdiFrom.Path -Destination $sdi -Force -ErrorAction Stop } } finally { if ($sdiFrom.Cleanup) { & $sdiFrom.Cleanup } }
        Write-Log ('boot.sdi from ' + $sdiFrom.Source + '.')
        $swap = [ordered]@{ marker = $marker; stage = (Split-Path -Leaf $root); folder = (Split-Path -Leaf $moved); preparedAt = (Get-Date).ToUniversalTime().ToString('o'); computer = $env:COMPUTERNAME }
        $swapJson = Join-Path $moved 'swap.json'
        Invoke-Write $swapJson { [IO.File]::WriteAllText($swapJson, ($swap | ConvertTo-Json), (New-Object Text.UTF8Encoding($false))) }
    } finally {
        if ($rec -and $rec.Cleanup) { & $rec.Cleanup }
        foreach ($iso in $isos) { Dismount-DiskImage -ImagePath $iso -ErrorAction SilentlyContinue | Out-Null }
        Remove-Item -LiteralPath $driverFolder -Recurse -Force -ErrorAction SilentlyContinue
    }
    $result.step = 'boot'; Write-Stage 'boot'
    Write-Log 'Adding a boot entry for the swap, used for the next start only.'
    $backup = Join-Path $WorkPath ('BCD-before-' + $stamp)
    $r = Invoke-Native $script:Bcd @('/export', $backup)
    if ($r.Code -ne 0) { throw ('The boot settings could not be saved first, so nothing was changed there: ' + $r.Text) }
    [void](Remove-SwapEntries)
    $rel = '\SIMMSwap'
    $r = Invoke-Native $script:Bcd @('/create', '/d', $script:SwapOptions, '/device')
    if ($r.Code -ne 0 -or $r.Text -notmatch '(\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\})') { throw ('The swap''s boot settings could not be made: ' + $r.Text) }
    $opts = $Matches[1]
    $result.options = $opts
    $r = Invoke-Native $script:Bcd @('/create', '/d', $script:SwapDescription, '/application', 'osloader')
    if ($r.Code -ne 0 -or $r.Text -notmatch '(\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\})') { [void](Invoke-Native $script:Bcd @('/delete', $opts)); throw ('The swap''s boot entry could not be made: ' + $r.Text) }
    $id = $Matches[1]
    $result.entry = $id
    $device = 'ramdisk=[' + $env:SystemDrive + ']' + $rel + '\swap.wim,' + $opts
    $loader = $(if ($facts.uefi) { '\windows\system32\winload.efi' } else { '\windows\system32\winload.exe' })
    $steps = @(
        @('/set', $opts, 'ramdisksdidevice', ('partition=' + $env:SystemDrive)),
        @('/set', $opts, 'ramdisksdipath', ($rel + '\boot.sdi')),
        @('/set', $id, 'device', $device),
        @('/set', $id, 'osdevice', $device),
        @('/set', $id, 'path', $loader),
        @('/set', $id, 'systemroot', '\windows'),
        @('/set', $id, 'winpe', 'yes'),
        @('/set', $id, 'detecthal', 'yes'),
        @('/bootsequence', $id)
    )
    # swap.json names the entry before it is armed, so the swap can arm it
    # again while it moves (a power cut part way starts the swap again) and
    # an undo can use it (rule 292).
    $swapPath = Join-Path $moved 'swap.json'
    $swapNow = Get-Content -LiteralPath $swapPath -Raw | ConvertFrom-Json
    $swapNow | Add-Member -NotePropertyName entry -NotePropertyValue $id -Force
    [IO.File]::WriteAllText($swapPath, ($swapNow | ConvertTo-Json), (New-Object Text.UTF8Encoding($false)))
    foreach ($bcdArgs in $steps) {
        $r = Invoke-Native $script:Bcd $bcdArgs
        if ($r.Code -ne 0) {
            [void](Invoke-Native $script:Bcd @('/delete', $id)); [void](Invoke-Native $script:Bcd @('/delete', $opts))
            throw ('The swap''s boot entry could not be set (' + ($bcdArgs -join ' ') + '): ' + $r.Text + '. It was removed again.')
        }
    }
    $result.ok = $true
    $result.step = 'done'
    return $result
}

function Invoke-UndoFiles {
    $result = [ordered]@{ ok = $true; removed = $false; error = '' }
    $n = Remove-SwapEntries
    $result.removed = ($n -gt 0)
    $marker = Join-Path (Split-Path -Parent $ImagePath.TrimEnd('\')) 'swap.json'
    if (Test-Path -LiteralPath $marker) { Remove-Item -LiteralPath $marker -Force }
    return $result
}

function Invoke-Undo {
    $result = [ordered]@{ ok = $false; removed = $false; error = '' }
    if ($EntryId -notmatch '^\{[0-9A-Fa-f-]{36}\}$') { throw 'No boot entry was named.' }
    if ((Get-CurrentEntry) -match 'vhd=\[') { throw 'This computer runs from the copy now. Start its own Windows first, then remove the copy''s boot entry.' }
    $r = Invoke-Native $script:Bcd @('/enum', $EntryId)
    if ($r.Code -ne 0) { $result.ok = $true; return $result }
    $expect = [regex]::Escape($ImagePath.Substring(2))
    if ($r.Text -notmatch [regex]::Escape($script:Description) -or $r.Text -notmatch $expect) { throw 'That boot entry is not the one this application added for the copy, so it was left alone.' }
    # The copy made itself the default when it started (rule 398).
    $r = Invoke-Native $script:Bcd @('/enum', '{bootmgr}', '/v')
    if ($r.Text -match ('(?m)^default\s+' + [regex]::Escape($EntryId))) {
        $r = Invoke-Native $script:Bcd @('/default', '{current}')
        if ($r.Code -ne 0) { throw ('This computer''s own Windows could not be made the default again: ' + $r.Text) }
    }
    $r = Invoke-Native $script:Bcd @('/delete', $EntryId)
    if ($r.Code -ne 0) { throw ('The boot entry could not be removed: ' + $r.Text) }
    $result.ok = $true; $result.removed = $true
    return $result
}

function Get-CurrentEntryVerbose {
    $r = Invoke-Native $script:Bcd @('/enum', '{current}', '/v')
    if ($r.Code -ne 0) { throw ('Windows could not read this computer''s boot settings: ' + $r.Text) }
    return $r.Text
}

function Remove-StartupLine([string]$Ini, [string]$Pattern) {
    if (-not (Test-Path -LiteralPath $Ini)) { return }
    $lines = @([IO.File]::ReadAllLines($Ini))
    if (-not (@($lines) -match $Pattern)) { return }
    $out = New-Object System.Collections.ArrayList
    $section = ''
    $entries = @{}
    $order = New-Object System.Collections.ArrayList
    $flushStartup = {
        $idx = 0
        foreach ($key in $order) {
            $item = $entries[$key]
            if ($item.cmd -and ($item.cmd -match $Pattern)) { continue }
            [void]$out.Add($idx.ToString() + 'CmdLine=' + [string]$item.cmd)
            [void]$out.Add($idx.ToString() + 'Parameters=' + [string]$item.params)
            $idx++
        }
    }
    foreach ($line in $lines) {
        if ($line -match '^\s*\[(.+)\]\s*$') {
            if ($section -eq 'Startup') { & $flushStartup }
            $section = $Matches[1]
            [void]$out.Add($line)
            continue
        }
        if ($section -eq 'Startup') {
            if ($line -match '^\s*(\d+)CmdLine=(.*)$') {
                $k = $Matches[1]
                if (-not $entries.ContainsKey($k)) { $entries[$k] = @{ cmd = ''; params = '' }; [void]$order.Add($k) }
                $entries[$k].cmd = $Matches[2]
                continue
            }
            if ($line -match '^\s*(\d+)Parameters=(.*)$') {
                $k = $Matches[1]
                if (-not $entries.ContainsKey($k)) { $entries[$k] = @{ cmd = ''; params = '' }; [void]$order.Add($k) }
                $entries[$k].params = $Matches[2]
                continue
            }
        }
        [void]$out.Add($line)
    }
    if ($section -eq 'Startup') { & $flushStartup }
    [IO.File]::WriteAllLines($Ini, [string[]]$out.ToArray(), [Text.Encoding]::Unicode)
}

function Remove-PermanentEntries {
    $r = Invoke-Native $script:Bcd @('/enum', 'all', '/v')
    $removed = 0
    foreach ($block in ($r.Text -split "(`r?`n){2,}")) {
        if ($block -notmatch '(?m)^identifier\s+(\{[0-9A-Fa-f-]{36}\})') { continue }
        $id = $Matches[1]
        if ($block -match ('(?m)^description\s+' + [regex]::Escape($script:PermDescription) + '( ramdisk)?\s*$')) {
            $d = Invoke-Native $script:Bcd @('/delete', $id)
            if ($d.Code -eq 0) { $removed++ }
        }
    }
    return $removed
}

function Find-PermanentRecoveryImage([string]$Work) {
    $found = Find-RecoveryImage $Work
    if ($found) { return $found }
    # When running natively from a VHDX, Winre.wim often sits on the target's
    # original Windows volume or recovery partition rather than inside the VHD.
    foreach ($v in @(Get-CimInstance -ClassName Win32_Volume -Filter 'DriveType=3' -ErrorAction SilentlyContinue)) {
        if (-not $v.DriveLetter) { continue }
        $cand = Join-Path ([string]$v.DriveLetter) 'Windows\System32\Recovery\Winre.wim'
        if (Test-Path -LiteralPath $cand -PathType Leaf) {
            return [pscustomobject]@{ Path = $cand; Cleanup = $null }
        }
    }
    foreach ($p in @(Get-Partition -ErrorAction SilentlyContinue)) {
        $isRec = ([string]$p.GptType -eq '{de94bba4-06d1-4d40-a16a-bfd50179d6ac}') -or ($p.MbrType -eq 39)
        if (-not $isRec) { continue }
        $folder = Join-Path $Work ('PermRecovery-' + [guid]::NewGuid().ToString('N'))
        New-Item -ItemType Directory -Path $folder -Force | Out-Null
        try { Add-PartitionAccessPath -DiskNumber $p.DiskNumber -PartitionNumber $p.PartitionNumber -AccessPath ($folder + '\') -ErrorAction Stop }
        catch { Remove-Item -LiteralPath $folder -Force -ErrorAction SilentlyContinue; continue }
        $wim = Join-Path $folder 'Recovery\WindowsRE\Winre.wim'
        $cleanup = { param($f, $d, $pn) try { Remove-PartitionAccessPath -DiskNumber $d -PartitionNumber $pn -AccessPath ($f + '\') } catch { }; Remove-Item -LiteralPath $f -Force -ErrorAction SilentlyContinue }.GetNewClosure()
        if (Test-Path -LiteralPath $wim -PathType Leaf) {
            return [pscustomobject]@{ Path = $wim; Cleanup = { & $cleanup $folder $p.DiskNumber $p.PartitionNumber }.GetNewClosure() }
        }
        & $cleanup $folder $p.DiskNumber $p.PartitionNumber
    }
    return $null
}

function Get-PermanentBootSdi([bool]$Uefi) { return (Find-BootSdi $Uefi '') }

function Find-PermanentImage([string]$Relative) {
    $rel = $Relative.TrimStart('\')
    foreach ($v in @(Get-CimInstance -ClassName Win32_Volume -Filter 'DriveType=3' -ErrorAction SilentlyContinue)) {
        if (-not $v.DriveLetter) { continue }
        $p = Join-Path ([string]$v.DriveLetter) $rel
        if (Test-Path -LiteralPath $p -PathType Leaf) { return $p }
    }
    return $null
}

function Test-CopyDiskIdentity($Disk, $Want) {
    if ([string]$Want.style -eq 'GPT') {
        return ([string]$Disk.Guid).Trim('{}') -ieq ([string]$Want.id).Trim('{}')
    }
    return ([string]$Disk.Signature) -eq ([string]$Want.id)
}

function Get-PermanentDataNeed([int64]$UsedBytes) {
    if ($UsedBytes -lt 0) { $UsedBytes = 0 }
    $margin = [int64]($UsedBytes / 100)
    if ($margin -lt [int64]256MB) { $margin = [int64]256MB }
    if ($margin -gt [int64]2GB) { $margin = [int64]2GB }
    return $UsedBytes + $margin
}

function Get-PermanentCheckFacts {
    $facts = [ordered]@{
        ok             = $true
        computer       = [string]$env:COMPUTERNAME
        windows        = ''
        build          = 0
        uefi           = $false
        runningFromVhd = $false
        vhdEntry       = ''
        bootVhdx       = ''
        bootVhdxRel    = ''
        hostVolume     = ''
        hostFileSystem = ''
        hostFreeBytes  = [int64]0
        hostTotalBytes = [int64]0
        hostBitLocker  = $false
        hostVolumeId   = ''
        vhdUsedBytes   = [int64]0
        vhdFileBytes   = [int64]0
        needBytes      = [int64]0
        recovery       = $false
        bootSdi        = $false
        dataDisks      = @()
        emptyDisks     = @()
        blocks         = @()
        notes          = @()
    }
    $blocks = New-Object System.Collections.ArrayList
    $notes = New-Object System.Collections.ArrayList

    $os = Get-CimInstance -ClassName Win32_OperatingSystem
    $facts.windows = [string]$os.Caption
    $facts.build = [int]$os.BuildNumber
    $v = [Environment]::OSVersion.Version
    if ($v.Major -lt 6 -or ($v.Major -eq 6 -and $v.Minor -lt 2)) {
        [void]$blocks.Add('This computer runs ' + $facts.windows + '. Making a copy permanent needs Windows Server 2012 or later.')
    }

    $current = Get-CurrentEntryVerbose
    $facts.uefi = ($current -match 'winload\.efi')
    if ($current -match '(?m)^identifier\s+(\{[0-9A-Fa-f-]{36}\})') { $facts.vhdEntry = $Matches[1] }
    $facts.runningFromVhd = ($current -match 'vhd=\[')

    if (-not $facts.runningFromVhd) {
        [void]$blocks.Add('This computer is not running from a virtual disk copy now.')
        $facts.blocks = @($blocks)
        $facts.notes = @($notes)
        return $facts
    }

    $volSpec = ''; $relPath = ''
    if ($current -match '(?m)^(?:osdevice|device)\s+vhd=\[([^\]]+)\]([^\r\n]+)') {
        $volSpec = $Matches[1].Trim()
        # Rule 346: bcdedit /v adds ",locate=custom:..." after the path.
        $relPath = ($Matches[2] -replace ',locate=.*$', '').Trim()
    }
    if (-not $relPath) {
        [void]$blocks.Add('The boot virtual disk path could not be read from the current boot entry.')
    } else {
        $facts.bootVhdxRel = $relPath
        if ($volSpec -match '^([A-Za-z]):$') {
            $cand = $Matches[1].ToUpper() + ':' + $relPath
            if (Test-Path -LiteralPath $cand -PathType Leaf) {
                $facts.hostVolume = $Matches[1].ToUpper() + ':'
                $facts.bootVhdx = $cand
            }
        }
        if (-not $facts.bootVhdx) {
            $foundCand = Find-PermanentImage $relPath
            if ($foundCand -and $foundCand -match '^([A-Za-z]):\\') {
                $facts.hostVolume = $Matches[1].ToUpper() + ':'
                $facts.bootVhdx = $foundCand
            }
        }
        if (-not $facts.bootVhdx) {
            [void]$blocks.Add('The volume holding the boot virtual disk (' + $relPath + ') has no drive letter or could not be found. Give it a drive letter in Disk Management, then check again.')
        }
    }

    $sysLetter = $env:SystemDrive.Substring(0, 1)
    try {
        $sysVol = Get-Volume -DriveLetter $sysLetter -ErrorAction Stop
        $facts.vhdUsedBytes = [int64]($sysVol.Size - $sysVol.SizeRemaining)
        if ($facts.vhdUsedBytes -lt 0) { $facts.vhdUsedBytes = 0 }
    } catch { }
    $facts.needBytes = $facts.vhdUsedBytes + [int64]4GB

    if ($facts.bootVhdx) {
        if ($facts.bootVhdx -notmatch '(?i)\.vhdx$') {
            [void]$blocks.Add('The boot virtual disk must be a .vhdx file.')
        }
        $facts.vhdFileBytes = [int64](Get-Item -LiteralPath $facts.bootVhdx).Length
        $topSeg = ($facts.bootVhdxRel.TrimStart('\') -split '\\')[0]
        if (@('windows', 'program files', 'program files (x86)', 'programdata', 'users') -contains $topSeg.ToLowerInvariant()) {
            [void]$blocks.Add('The boot virtual disk is inside ' + $topSeg + ', which would clash with Windows folders on the physical volume. Move the copy into its own folder first.')
        }
        $hostLetter = $facts.hostVolume.Substring(0, 1)
        $hostVolObj = Get-Volume -DriveLetter $hostLetter -ErrorAction SilentlyContinue
        if (-not $hostVolObj) {
            [void]$blocks.Add('Could not read the host volume ' + $facts.hostVolume + '.')
        } else {
            $facts.hostFileSystem = [string]$hostVolObj.FileSystem
            $facts.hostFreeBytes = [int64]$hostVolObj.SizeRemaining
            $facts.hostTotalBytes = [int64]$hostVolObj.Size
            if ($facts.hostFileSystem -ne 'NTFS') {
                [void]$blocks.Add($facts.hostVolume + ' is ' + $facts.hostFileSystem + '. The permanent physical volume must be NTFS.')
            }
            try {
                $hostPart = Get-Partition -DriveLetter $hostLetter -ErrorAction Stop
                $hostDisk = Get-Disk -Number $hostPart.DiskNumber -ErrorAction Stop
                if ([string]$hostDisk.BusType -eq 'File Backed Virtual') {
                    [void]$blocks.Add($facts.hostVolume + ' is on another virtual disk file rather than a physical disk.')
                }
                $facts.hostVolumeId = [Convert]::ToBase64String((Get-VolumeId $facts.hostVolume $true))
            } catch {
                [void]$blocks.Add('Could not read the disk holding ' + $facts.hostVolume + ': ' + $_.Exception.Message)
            }
            try {
                $bl = Get-CimInstance -Namespace 'root\cimv2\security\microsoftvolumeencryption' -ClassName Win32_EncryptableVolume -Filter ("DriveLetter='" + $facts.hostVolume + "'") -ErrorAction Stop
                if ($bl -and [int]$bl.ProtectionStatus -ne 0) {
                    $facts.hostBitLocker = $true
                    [void]$blocks.Add('BitLocker protects ' + $facts.hostVolume + '. Turn BitLocker off there first so Windows Recovery can write to it without a recovery key.')
                }
            } catch { }
            if ($facts.hostFreeBytes -lt $facts.needBytes) {
                [void]$blocks.Add(('{0} has {1:N1} GB free; moving the running system there needs at least {2:N1} GB ({3:N1} GB used plus 4 GB).' -f $facts.hostVolume, ($facts.hostFreeBytes / 1GB), ($facts.needBytes / 1GB), ($facts.vhdUsedBytes / 1GB)))
            }
        }
    }

    New-Item -ItemType Directory -Path $WorkPath -Force | Out-Null
    $rec = Find-PermanentRecoveryImage $WorkPath
    if ($rec) {
        $facts.recovery = $true
        if ($rec.Cleanup) { & $rec.Cleanup }
    } else {
        [void]$blocks.Add('This computer has no Windows Recovery image (Winre.wim), which is needed to move the operating system onto the physical disk.')
    }
    try {
        $sdi = Get-PermanentBootSdi ([bool]$facts.uefi); if ($sdi.Cleanup) { & $sdi.Cleanup }
        $facts.bootSdi = $true
    } catch {
        [void]$blocks.Add($_.Exception.Message)
    }

    # Inspect attached data VHDXs recorded by Attach-Disks\Disks.json.
    $dataDisks = New-Object System.Collections.ArrayList
    $disksJson = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Attach-Disks\Disks.json'
    if (Test-Path -LiteralPath $disksJson -PathType Leaf) {
        try {
            $rawJson = [IO.File]::ReadAllText($disksJson)
            $entries = @()
            if ($rawJson.Trim()) {
                $parsed = $rawJson | ConvertFrom-Json
                if ($null -ne $parsed) { $entries = @($parsed) }
            }
            foreach ($want in $entries) {
                $dd = [ordered]@{
                    image        = ''
                    relative     = [string]$want.relative
                    style        = [string]$want.style
                    id           = [string]$want.id
                    attached     = $false
                    diskNumber   = -1
                    letters      = ''
                    label        = ''
                    fileSystem   = ''
                    cluster      = [int64]4096
                    usedBytes    = [int64]0
                    virtualBytes = [int64]0
                    needBytes    = [int64]0
                    problem      = ''
                }
                $dPath = Find-PermanentImage $dd.relative
                if (-not $dPath) {
                    $dd.problem = 'The data virtual disk ' + $dd.relative + ' was not found on any volume.'
                    [void]$blocks.Add($dd.problem)
                    [void]$dataDisks.Add($dd)
                    continue
                }
                $dd.image = $dPath
                $img = Get-DiskImage -ImagePath $dPath
                $dd.virtualBytes = [int64]$img.Size
                if (-not $img.Attached) {
                    $dd.problem = 'The data virtual disk ' + $dPath + ' is not attached right now.'
                    [void]$blocks.Add($dd.problem)
                    [void]$dataDisks.Add($dd)
                    continue
                }
                $disk = Get-Disk | Where-Object { $_.Path -eq $img.DevicePath -or $_.Number -eq $img.Number } | Select-Object -First 1
                if (-not $disk) {
                    $dd.problem = 'The attached data virtual disk ' + $dPath + ' could not be matched to a Windows disk.'
                    [void]$blocks.Add($dd.problem)
                    [void]$dataDisks.Add($dd)
                    continue
                }
                if (-not (Test-CopyDiskIdentity $disk $want)) {
                    $dd.problem = 'The attached disk for ' + $dPath + ' does not match the identity Prepare recorded.'
                    [void]$blocks.Add($dd.problem)
                    [void]$dataDisks.Add($dd)
                    continue
                }
                $dd.attached = $true
                $dd.diskNumber = [int]$disk.Number
                $parts = @(Get-Partition -DiskNumber $disk.Number -ErrorAction SilentlyContinue | Where-Object { $_.DriveLetter })
                if ($parts.Count -eq 0) {
                    $dd.problem = 'The data virtual disk ' + $dPath + ' has no drive letter assigned.'
                    [void]$blocks.Add($dd.problem)
                    [void]$dataDisks.Add($dd)
                    continue
                }
                if ($parts.Count -gt 1) {
                    $dd.problem = 'The data virtual disk ' + $dPath + ' has more than one partition with a drive letter, which cannot move automatically.'
                    [void]$blocks.Add($dd.problem)
                    [void]$dataDisks.Add($dd)
                    continue
                }
                $p = $parts[0]
                $dd.letters = [string]$p.DriveLetter
                $volObj = Get-Volume -DriveLetter $p.DriveLetter -ErrorAction SilentlyContinue
                if ($volObj) {
                    $dd.label = [string]$volObj.FileSystemLabel
                    $dd.fileSystem = [string]$volObj.FileSystem
                    if ($volObj.AllocationUnitSize -gt 0) { $dd.cluster = [int64]$volObj.AllocationUnitSize }
                    $used = [int64]($volObj.Size - $volObj.SizeRemaining)
                    if ($used -lt 0) { $used = 0 }
                    $dd.usedBytes = $used
                }
                $dd.needBytes = Get-PermanentDataNeed $dd.usedBytes
                [void]$dataDisks.Add($dd)
            }
        } catch {
            [void]$blocks.Add('Could not read Attach-Disks\Disks.json: ' + $_.Exception.Message)
        }
    }
    $facts.dataDisks = @($dataDisks)

    # Enumerate strictly RAW / unpartitioned physical disks.
    $emptyDisks = New-Object System.Collections.ArrayList
    foreach ($d in @(Get-Disk | Sort-Object Number)) {
        if ([string]$d.PartitionStyle -ne 'RAW') { continue }
        $existingParts = @(Get-Partition -DiskNumber $d.Number -ErrorAction SilentlyContinue)
        if ($existingParts.Count -gt 0) { continue }
        if ($d.IsBoot -or $d.IsSystem) { continue }
        if ([string]$d.BusType -eq 'File Backed Virtual') { continue }
        if ($d.IsReadOnly -or $d.Size -le 0) { continue }
        [void]$emptyDisks.Add([ordered]@{
            number         = [int]$d.Number
            friendlyName   = [string]$d.FriendlyName
            model          = ([string]$d.Manufacturer + ' ' + [string]$d.Model).Trim()
            serial         = [string]$d.SerialNumber
            sizeBytes      = [int64]$d.Size
            busType        = [string]$d.BusType
            partitionStyle = [string]$d.PartitionStyle
            partitions     = 0
            isOffline      = [bool]$d.IsOffline
            isReadOnly     = [bool]$d.IsReadOnly
            isBoot         = $false
            isSystem       = $false
        })
    }
    $facts.emptyDisks = @($emptyDisks)

    if ($dataDisks.Count -gt 0) {
        if ($emptyDisks.Count -lt $dataDisks.Count) {
            [void]$blocks.Add(('This server has ' + $dataDisks.Count + ' data disk(s) on virtual disks, so making it permanent needs at least ' + $dataDisks.Count + ' empty unpartitioned physical disk(s).'))
        } else {
            $needsSorted = @($dataDisks | Sort-Object { $_.needBytes } -Descending)
            $sizesSorted = @($emptyDisks | Sort-Object { $_.sizeBytes } -Descending)
            for ($i = 0; $i -lt $needsSorted.Count; $i++) {
                if ($sizesSorted[$i].sizeBytes -lt $needsSorted[$i].needBytes) {
                    [void]$blocks.Add(('No empty physical disk is large enough for ' + (Split-Path -Leaf $needsSorted[$i].image) + ' (' + $needsSorted[$i].letters + ': needs ' + ('{0:N1} GB' -f ($needsSorted[$i].needBytes / 1GB)) + ').'))
                    break
                }
            }
        }
    }

    if ($facts.hostVolume) {
        [void]$notes.Add('Existing files on ' + $facts.hostVolume + ' are kept in a "Before permanent" folder and nothing is deleted.')
    }
    [void]$notes.Add('Your old virtual disk files and fallback boot entry stay untouched until you confirm removing them after the move completes.')
    $facts.blocks = @($blocks)
    $facts.notes = @($notes)
    return $facts
}

function Invoke-PreparePermanent {
    $result = [ordered]@{ ok = $false; step = 'check'; error = ''; entry = ''; options = ''; signature = ''; dataMappings = @() }
    $facts = Get-PermanentCheckFacts
    if (@($facts.blocks).Count -gt 0) {
        $result.error = (@($facts.blocks) -join ' ')
        return $result
    }
    $in = Read-Input
    if (-not $in) { throw 'No permanent move input was given.' }
    $exe = [string]$in.exe
    if (-not $exe -or -not (Test-Path -LiteralPath $exe -PathType Leaf)) { throw 'This application''s program file was not found.' }
    $marker = [string]$in.marker
    if ($marker -notmatch '^[0-9a-f]{32}$') { throw 'No valid permanent move marker was given.' }

    $mappings = @()
    if ($in.mappings) { $mappings = @($in.mappings) }
    $confirmDisks = @()
    if ($in.confirmDisks) { $confirmDisks = @($in.confirmDisks | ForEach-Object { [int]$_ }) }

    # Validate explicit mapping and confirmDisks against fresh RAW disks.
    $dataDisks = @($facts.dataDisks)
    if ($dataDisks.Count -ne $mappings.Count) {
        throw ('Expected ' + $dataDisks.Count + ' data disk mapping(s), got ' + $mappings.Count + '.')
    }
    $chosenPairs = @()
    $usedNumbers = @{}
    foreach ($dd in $dataDisks) {
        $m = @($mappings | Where-Object { ([string]$_.image -ieq $dd.image) -or ([string]$_.image -ieq $dd.relative) -or ([string]$_.image -ieq (Split-Path -Leaf $dd.image)) }) | Select-Object -First 1
        if (-not $m) { throw ('No target empty physical disk was chosen for ' + $dd.image + '.') }
        $num = [int]$m.diskNumber
        if ($usedNumbers.ContainsKey($num)) { throw ('Disk ' + $num + ' was chosen more than once.') }
        if ($confirmDisks -notcontains $num) { throw ('Disk ' + $num + ' was not confirmed.') }
        $disk = Get-Disk -Number $num -ErrorAction Stop
        if ($disk.IsBoot -or $disk.IsSystem) { throw ('Disk ' + $num + ' holds boot or system files.') }
        if ([string]$disk.BusType -eq 'File Backed Virtual') { throw ('Disk ' + $num + ' is a virtual disk file.') }
        if ([string]$disk.PartitionStyle -ne 'RAW' -or @(Get-Partition -DiskNumber $num -ErrorAction SilentlyContinue).Count -gt 0) {
            throw ('Disk ' + $num + ' is not empty (RAW/unpartitioned), so it was left alone.')
        }
        if ($disk.IsReadOnly) { throw ('Disk ' + $num + ' is read-only.') }
        if ($disk.Size -lt $dd.needBytes) { throw ('Disk ' + $num + ' is too small for ' + $dd.image + '.') }
        $usedNumbers[$num] = $true
        $chosenPairs += [pscustomobject]@{ data = $dd; target = $num }
    }
    if ($confirmDisks.Count -ne $chosenPairs.Count) {
        throw 'The confirmed empty disk numbers do not match the chosen disks.'
    }

    New-Item -ItemType Directory -Path $WorkPath -Force | Out-Null
    $stamp = (Get-Date).ToString('yyyyMMdd-HHmmss')
    $hostRoot = $facts.hostVolume + '\'
    $movedRoot = Join-Path $hostRoot 'Moved server'
    $permFolder = Join-Path $movedRoot 'Permanent'
    New-Item -ItemType Directory -Path $permFolder -Force | Out-Null

    $result.step = 'recovery'
    Write-Log 'Building the Windows Recovery image that moves the running OS onto the physical volume.'
    $rec = Find-PermanentRecoveryImage $WorkPath
    if (-not $rec) { throw 'This computer has no Windows Recovery image. Nothing was changed.' }
    try {
        $result.signature = New-SwapImage $rec.Path $exe $permFolder $marker 'permanent.wim' '--permanent-system'
        $sdi = Get-PermanentBootSdi ([bool]$facts.uefi)
        try { Copy-Item -LiteralPath $sdi.Path -Destination (Join-Path $permFolder 'boot.sdi') -Force } finally { if ($sdi.Cleanup) { & $sdi.Cleanup } }
    } finally {
        if ($rec.Cleanup) { & $rec.Cleanup }
    }

    # Copy data disks onto confirmed RAW physical disks before changing boot settings.
    $recordedData = @()
    if ($chosenPairs.Count -gt 0) {
        $result.step = 'datadisks'
        $permProg = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Permanent'
        $permBackup = Join-Path $permProg 'Backup'
        New-Item -ItemType Directory -Path $permBackup -Force | Out-Null
        $disksJson = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Attach-Disks\Disks.json'
        $gp = Join-Path $env:SystemRoot 'System32\GroupPolicy'
        $ini = Join-Path $gp 'Machine\Scripts\scripts.ini'
        $gpt = Join-Path $gp 'gpt.ini'
        if ((Test-Path -LiteralPath $disksJson) -and -not (Test-Path -LiteralPath (Join-Path $permBackup 'Disks.json'))) {
            Copy-Item -LiteralPath $disksJson -Destination (Join-Path $permBackup 'Disks.json') -Force
        }
        if ((Test-Path -LiteralPath $ini) -and -not (Test-Path -LiteralPath (Join-Path $permBackup 'Machine_Scripts_scripts.ini'))) {
            Copy-Item -LiteralPath $ini -Destination (Join-Path $permBackup 'Machine_Scripts_scripts.ini') -Force
        }
        if ((Test-Path -LiteralPath $gpt) -and -not (Test-Path -LiteralPath (Join-Path $permBackup 'gpt.ini'))) {
            Copy-Item -LiteralPath $gpt -Destination (Join-Path $permBackup 'gpt.ini') -Force
        }

        foreach ($pair in $chosenPairs) {
            $dd = $pair.data
            $num = $pair.target
            $letter = $dd.letters.ToUpper()
            $disk = Get-Disk -Number $num -ErrorAction Stop
            if ([string]$disk.PartitionStyle -ne 'RAW' -or @(Get-Partition -DiskNumber $num -ErrorAction SilentlyContinue).Count -gt 0) {
                throw ('Disk ' + $num + ' is no longer empty.')
            }
            if ($disk.IsOffline) { Set-Disk -Number $num -IsOffline $false }
            if ($disk.IsReadOnly) { Set-Disk -Number $num -IsReadOnly $false }

            $label = [string]$dd.label
            if ($label.Length -gt 32) { $label = $label.Substring(0, 32) }
            $cluster = [int]$dd.cluster
            if ($cluster -lt 4096 -or $cluster -gt 2097152) { $cluster = 4096 }

            $mnt = Join-Path $WorkPath ('PermData-' + $num + '-' + $stamp)
            New-Item -ItemType Directory -Path $mnt -Force | Out-Null
            Write-Log ('Initializing and formatting empty physical Disk ' + $num + ' for ' + $letter + ': (' + (Split-Path -Leaf $dd.image) + ').')
            Initialize-Disk -Number $num -PartitionStyle GPT -ErrorAction Stop
            $newPart = New-Partition -DiskNumber $num -UseMaximumSize -AssignDriveLetter:$false -ErrorAction Stop
            Format-Volume -Partition $newPart -FileSystem NTFS -NewFileSystemLabel $label -AllocationUnitSize $cluster -Confirm:$false -Force -ErrorAction Stop | Out-Null
            Add-PartitionAccessPath -DiskNumber $num -PartitionNumber $newPart.PartitionNumber -AccessPath ($mnt + '\') -ErrorAction Stop
            try {
                Write-Log ('Copying ' + $letter + ': onto Disk ' + $num + ' with Robocopy.')
                $rcArgs = @(($letter + ':\.'), $mnt, '/MIR', '/B', '/COPYALL', '/DCOPY:DAT', '/XJ', '/R:1', '/W:1', '/MT:16', '/XD', 'System Volume Information', '$RECYCLE.BIN', '/XF', 'pagefile.sys', 'hiberfil.sys', 'swapfile.sys', '/NP', '/NDL', '/NFL', '/BYTES')
                $rc = Invoke-Native $script:Robocopy $rcArgs
                if ($rc.Code -lt 0 -or $rc.Code -ge 8) {
                    throw ('Robocopy failed copying ' + $letter + ': to Disk ' + $num + ' (code ' + $rc.Code + '). Nothing on the virtual disk was detached or removed.')
                }
                Write-Log ('Moving drive letter ' + $letter + ': from virtual disk ' + $dd.diskNumber + ' to physical Disk ' + $num + '.')
                $vhdPart = Get-Partition -DiskNumber $dd.diskNumber | Where-Object { [string]$_.DriveLetter -ieq $letter } | Select-Object -First 1
                if (-not $vhdPart) { throw ('Drive letter ' + $letter + ': vanished from the data virtual disk.') }
                Remove-PartitionAccessPath -DiskNumber $dd.diskNumber -PartitionNumber $vhdPart.PartitionNumber -AccessPath ($letter + ':\') -ErrorAction Stop
                Remove-PartitionAccessPath -DiskNumber $num -PartitionNumber $newPart.PartitionNumber -AccessPath ($mnt + '\') -ErrorAction Stop
                Add-PartitionAccessPath -DiskNumber $num -PartitionNumber $newPart.PartitionNumber -AccessPath ($letter + ':\') -ErrorAction Stop
            } finally {
                try { Remove-PartitionAccessPath -DiskNumber $num -PartitionNumber $newPart.PartitionNumber -AccessPath ($mnt + '\') -ErrorAction SilentlyContinue } catch { }
                Remove-Item -LiteralPath $mnt -Force -ErrorAction SilentlyContinue
            }

            Write-Log ('Detaching data virtual disk ' + $dd.image + ' (file stays intact on disk).')
            Dismount-DiskImage -ImagePath $dd.image -ErrorAction Stop | Out-Null

            $dataVolId = ''
            if ($dd.image -match '^([A-Za-z]):\\') {
                try { $dataVolId = [Convert]::ToBase64String((Get-VolumeId ($Matches[1].ToUpper() + ':') $true)) } catch { }
            }
            $recordedData += [ordered]@{
                image        = $dd.image
                relative     = $dd.relative
                letter       = $letter
                style        = $dd.style
                id           = $dd.id
                targetDisk   = $num
                usedBytes    = $dd.usedBytes
                hostVolumeId = $dataVolId
            }
        }

        [IO.File]::WriteAllText((Join-Path $permBackup 'undo-data.json'), (ConvertTo-Json -InputObject @($recordedData) -Depth 4), (New-Object Text.UTF8Encoding($false)))
        Remove-StartupLine $ini 'Attach-CopyDisks\.cmd'
        Update-GptIni $gpt
        [IO.File]::WriteAllText($disksJson, '[]', (New-Object Text.UTF8Encoding($false)))
    }
    $result.dataMappings = @($recordedData)

    $result.step = 'boot'
    Write-Log 'Adding one-time Windows Recovery boot entry while keeping the virtual disk boot entry as default.'
    $backup = Join-Path $WorkPath ('BCD-before-perm-' + $stamp)
    $r = Invoke-Native $script:Bcd @('/export', $backup)
    if ($r.Code -ne 0) { throw ('The boot settings could not be saved first: ' + $r.Text) }
    [void](Remove-PermanentEntries)

    $rel = '\Moved server\Permanent'
    $r = Invoke-Native $script:Bcd @('/create', '/d', $script:PermOptions, '/device')
    if ($r.Code -ne 0 -or $r.Text -notmatch '(\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\})') {
        throw ('The permanent move boot settings could not be made: ' + $r.Text)
    }
    $opts = $Matches[1]
    $result.options = $opts
    $r = Invoke-Native $script:Bcd @('/create', '/d', $script:PermDescription, '/application', 'osloader')
    if ($r.Code -ne 0 -or $r.Text -notmatch '(\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\})') {
        [void](Invoke-Native $script:Bcd @('/delete', $opts))
        throw ('The permanent move boot entry could not be made: ' + $r.Text)
    }
    $id = $Matches[1]
    $result.entry = $id

    $device = 'ramdisk=[' + $facts.hostVolume + ']' + $rel + '\permanent.wim,' + $opts
    $loader = $(if ($facts.uefi) { '\windows\system32\winload.efi' } else { '\windows\system32\winload.exe' })
    $steps = @(
        @('/set', $opts, 'ramdisksdidevice', ('partition=' + $facts.hostVolume)),
        @('/set', $opts, 'ramdisksdipath', ($rel + '\boot.sdi')),
        @('/set', $id, 'device', $device),
        @('/set', $id, 'osdevice', $device),
        @('/set', $id, 'path', $loader),
        @('/set', $id, 'systemroot', '\windows'),
        @('/set', $id, 'winpe', 'yes'),
        @('/set', $id, 'detecthal', 'yes'),
        @('/default', $facts.vhdEntry),
        @('/bootsequence', $id)
    )
    foreach ($bcdArgs in $steps) {
        $r = Invoke-Native $script:Bcd $bcdArgs
        if ($r.Code -ne 0) {
            [void](Invoke-Native $script:Bcd @('/delete', $id))
            [void](Invoke-Native $script:Bcd @('/delete', $opts))
            throw ('The permanent move boot entry could not be set (' + ($bcdArgs -join ' ') + '): ' + $r.Text)
        }
    }

    $protect = New-Object System.Collections.ArrayList
    $bootTop = ($facts.bootVhdxRel.TrimStart('\') -split '\\')[0]
    if ($bootTop) { [void]$protect.Add($bootTop) }
    foreach ($rd in $recordedData) {
        if ($rd.image -like ($facts.hostVolume + '\*')) {
            $dTop = ($rd.relative.TrimStart('\') -split '\\')[0]
            if ($dTop -and ($protect -notcontains $dTop)) { [void]$protect.Add($dTop) }
        }
    }
    $planObj = [ordered]@{
        marker       = $marker
        bootVhdx     = $facts.bootVhdxRel
        hostVolume   = $facts.hostVolume
        hostVolumeId = $facts.hostVolumeId
        vhdEntry     = $facts.vhdEntry
        uefi         = [bool]$facts.uefi
        protect      = @($protect)
        permEntry    = $id
        permOptions  = $opts
        preparedAt   = (Get-Date).ToUniversalTime().ToString('o')
        computer     = $env:COMPUTERNAME
    }
    [IO.File]::WriteAllText((Join-Path $permFolder 'permanent.json'), ($planObj | ConvertTo-Json -Depth 5), (New-Object Text.UTF8Encoding($false)))

    $result.ok = $true
    $result.step = 'done'
    return $result
}

function Invoke-UndoPermanent {
    $result = [ordered]@{ ok = $true; removed = $false; error = '' }
    $in = Read-Input
    $n = Remove-PermanentEntries
    $result.removed = ($n -gt 0)
    if ($in -and $in.vhdEntry -and ([string]$in.vhdEntry -match '^\{[0-9A-Fa-f-]{36}\}$')) {
        [void](Invoke-Native $script:Bcd @('/default', [string]$in.vhdEntry))
    }

    $hostVol = ''
    if ($in -and $in.hostVolume) { $hostVol = [string]$in.hostVolume }
    if ($hostVol) {
        $pf = Join-Path ($hostVol + '\') 'Moved server\Permanent'
        foreach ($fn in @('permanent.json', 'permanent-failed.json', 'permanent.wim', 'boot.sdi')) {
            $fp = Join-Path $pf $fn
            if (Test-Path -LiteralPath $fp) { Remove-Item -LiteralPath $fp -Force -ErrorAction SilentlyContinue }
        }
    }

    $permBackup = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Permanent\Backup'
    $undoList = @()
    $undoJson = Join-Path $permBackup 'undo-data.json'
    if (Test-Path -LiteralPath $undoJson -PathType Leaf) {
        try {
            $raw = [IO.File]::ReadAllText($undoJson)
            if ($raw.Trim()) { $undoList = @($raw | ConvertFrom-Json) }
        } catch { }
    } elseif ($in -and $in.dataDisks) {
        $undoList = @($in.dataDisks)
    }

    foreach ($d in $undoList) {
        $imgPath = [string]$d.image
        if (-not $imgPath -or -not (Test-Path -LiteralPath $imgPath -PathType Leaf)) {
            if ($d.relative) { $imgPath = Find-PermanentImage ([string]$d.relative) }
        }
        if (-not $imgPath -or -not (Test-Path -LiteralPath $imgPath -PathType Leaf)) { continue }
        $letter = ([string]$d.letter).TrimEnd(':').ToUpper()
        $targetNum = [int]$d.targetDisk
        if ($letter -and $targetNum -ge 0) {
            try {
                $tp = Get-Partition -DiskNumber $targetNum -ErrorAction SilentlyContinue | Where-Object { [string]$_.DriveLetter -ieq $letter } | Select-Object -First 1
                if ($tp) { Remove-PartitionAccessPath -DiskNumber $targetNum -PartitionNumber $tp.PartitionNumber -AccessPath ($letter + ':\') -ErrorAction Stop }
            } catch { }
        }
        $img = Get-DiskImage -ImagePath $imgPath
        if (-not $img.Attached) {
            Mount-DiskImage -ImagePath $imgPath -StorageType VHDX -Access ReadWrite -ErrorAction Stop | Out-Null
            Start-Sleep -Seconds 2
        }
        $disk = Get-DiskImage -ImagePath $imgPath | Get-Disk
        if ($disk) {
            if ($disk.IsOffline) { Set-Disk -Number $disk.Number -IsOffline $false }
            if ($disk.IsReadOnly) { Set-Disk -Number $disk.Number -IsReadOnly $false }
            if ($letter) {
                $hasL = Get-Partition -DiskNumber $disk.Number -ErrorAction SilentlyContinue | Where-Object { [string]$_.DriveLetter -ieq $letter }
                if (-not $hasL) {
                    $vp = Get-Partition -DiskNumber $disk.Number -ErrorAction SilentlyContinue | Where-Object { $_.Size -ge 100MB -and [string]$_.GptType -ne '{e3c9e316-0b5c-4db8-817d-f92df00215ae}' } | Select-Object -First 1
                    if ($vp) { Add-PartitionAccessPath -DiskNumber $disk.Number -PartitionNumber $vp.PartitionNumber -AccessPath ($letter + ':\') -ErrorAction SilentlyContinue }
                }
            }
        }
    }

    $disksJson = Join-Path $env:ProgramData 'Server Inventory and Migration Manager\Attach-Disks\Disks.json'
    $savedDisks = Join-Path $permBackup 'Disks.json'
    if (Test-Path -LiteralPath $savedDisks -PathType Leaf) {
        Copy-Item -LiteralPath $savedDisks -Destination $disksJson -Force
    }
    $gp = Join-Path $env:SystemRoot 'System32\GroupPolicy'
    $ini = Join-Path $gp 'Machine\Scripts\scripts.ini'
    $gpt = Join-Path $gp 'gpt.ini'
    $savedIni = Join-Path $permBackup 'Machine_Scripts_scripts.ini'
    $savedGpt = Join-Path $permBackup 'gpt.ini'
    if (Test-Path -LiteralPath $savedIni -PathType Leaf) { Copy-Item -LiteralPath $savedIni -Destination $ini -Force }
    if (Test-Path -LiteralPath $savedGpt -PathType Leaf) { Copy-Item -LiteralPath $savedGpt -Destination $gpt -Force }
    Update-GptIni $gpt
    return $result
}

function Invoke-CleanupPermanent {
    $result = [ordered]@{ ok = $false; removed = $false; deleted = @(); error = '' }
    $in = Read-Input
    if (-not $in) { throw 'No cleanup details were given.' }
    $curVerbose = Get-CurrentEntryVerbose
    if ($curVerbose -match 'vhd=\[') {
        throw 'This computer still runs from a virtual disk copy. Restart into the permanent physical Windows first.'
    }
    $curId = ''
    if ($curVerbose -match '(?m)^identifier\s+(\{[0-9A-Fa-f-]{36}\})') { $curId = $Matches[1] }

    $vhdId = [string]$in.vhdEntry
    $bootRel = [string]$in.bootVhdxRel
    if ($vhdId -notmatch '^\{[0-9A-Fa-f-]{36}\}$') { throw 'No recorded virtual disk boot entry was named.' }
    if ($curId -and ($vhdId -ieq $curId)) { throw 'Refused to delete the currently running boot entry.' }

    $r = Invoke-Native $script:Bcd @('/enum', $vhdId, '/v')
    if ($r.Code -eq 0) {
        if ($r.Text -notmatch 'vhd=\[') {
            throw 'That boot entry is not a virtual disk entry, so it was left alone.'
        }
        if ($bootRel -and ($r.Text -notmatch [regex]::Escape($bootRel.TrimStart('\')))) {
            throw 'That boot entry does not match the recorded boot virtual disk path, so it was left alone.'
        }
        $del = Invoke-Native $script:Bcd @('/delete', $vhdId)
        if ($del.Code -ne 0) { throw ('The virtual disk boot entry could not be removed: ' + $del.Text) }
        $result.removed = $true
    }
    [void](Remove-PermanentEntries)
    [void](Invoke-Native $script:Bcd @('/default', '{current}'))

    $toDelete = New-Object System.Collections.ArrayList
    $seen = @{}
    $addTarget = {
        param([string]$p)
        if (-not $p -or $p -notmatch '(?i)\.vhdx$') { return }
        $low = $p.ToLowerInvariant()
        if ($seen.ContainsKey($low)) { return }
        if (Test-Path -LiteralPath $p -PathType Leaf) {
            $seen[$low] = $true
            [void]$toDelete.Add($p)
        }
    }
    if ($bootRel) {
        & $addTarget (Join-Path ($env:SystemDrive + '\') $bootRel.TrimStart('\'))
    }
    if ($in.vhdxPaths) {
        foreach ($p in @($in.vhdxPaths)) { & $addTarget ([string]$p) }
    }
    if ($in.dataDisks) {
        foreach ($d in @($in.dataDisks)) {
            if ($d.image) { & $addTarget ([string]$d.image) }
            if ($d.relative) {
                & $addTarget (Join-Path ($env:SystemDrive + '\') ([string]$d.relative).TrimStart('\'))
                if ($d.hostVolumeId) {
                    foreach ($v in @(Get-CimInstance -ClassName Win32_Volume -Filter 'DriveType=3' -ErrorAction SilentlyContinue)) {
                        if (-not $v.DriveLetter) { continue }
                        try {
                            $vid = [Convert]::ToBase64String((Get-VolumeId ([string]$v.DriveLetter) $true))
                            if ($vid -eq [string]$d.hostVolumeId) {
                                & $addTarget (Join-Path ([string]$v.DriveLetter) ([string]$d.relative).TrimStart('\'))
                            }
                        } catch { }
                    }
                }
            }
        }
    }

    $deleted = New-Object System.Collections.ArrayList
    foreach ($p in $toDelete) {
        $img = Get-DiskImage -ImagePath $p
        if ($img -and $img.Attached) {
            throw ('The virtual disk ' + $p + ' is still attached, so it was left alone.')
        }
        Remove-Item -LiteralPath $p -Force -ErrorAction Stop
        [void]$deleted.Add($p)
    }
    $result.deleted = @($deleted)
    $result.ok = $true
    return $result
}

# Rule 431: loads what the steps use, so that a script started ahead is ready.
# It only reads this computer's own Windows and never looks at a copy.
function Initialize-Commands {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    [void](Get-Date)
    $first = $clock.Elapsed.TotalSeconds
    if (-not $WaitForGo) { return ('Windows PowerShell started in {0:N1} s ({2:N1} s of processor time) and its first command took {1:N1} s.' -f $script:Loaded, $first, $script:LoadedCpu) }
    try { [void](Get-CimInstance -ClassName Win32_OperatingSystem); [void](Get-Volume -DriveLetter $env:SystemDrive.Substring(0, 1)); [void]('{}' | ConvertFrom-Json) } catch { }
    return ('Windows PowerShell started in {0:N1} s ({3:N1} s of processor time), its first command took {1:N1} s and the others {2:N1} s.' -f $script:Loaded, $first, ($clock.Elapsed.TotalSeconds - $first), $script:LoadedCpu)
}

try {
    $times = Initialize-Commands
    if ($WaitForGo) {
        [Console]::Out.WriteLine('@@ready'); [Console]::Out.Flush()
        if ([Console]::In.ReadLine() -ne 'go') { exit 0 }
        $times += ' This ran before the script was needed.'
    }
    Write-Log $times
    if ($Mode -eq 'Check' -or $Mode -eq 'Prepare') { Read-CopyDisks }
    switch ($Mode) {
        'Check' { $f = Get-CheckFacts; Write-Result ([ordered]@{ ok = $true; facts = $f }) }
        'Prepare' { Write-Result (Invoke-Prepare) }
        'Undo' { Write-Result (Invoke-Undo) }
        'NewVolume' { Write-Result (Invoke-NewVolume) }
        'CheckFiles' { $f = Get-FilesFacts; Write-Result ([ordered]@{ ok = $true; facts = $f }) }
        'PrepareFiles' { Write-Result (Invoke-PrepareFiles) }
        'UndoFiles' { Write-Result (Invoke-UndoFiles) }
        'CheckPermanent' { $f = Get-PermanentCheckFacts; Write-Result ([ordered]@{ ok = $true; permCheck = $f }) }
        'PreparePermanent' { Write-Result (Invoke-PreparePermanent) }
        'UndoPermanent' { Write-Result (Invoke-UndoPermanent) }
        'CleanupPermanent' { Write-Result (Invoke-CleanupPermanent) }
    }
} catch {
    Write-Result ([ordered]@{ ok = $false; error = $_.Exception.Message })
}
