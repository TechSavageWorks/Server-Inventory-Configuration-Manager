# Moves a whole Windows 11 from one virtual disk to a larger one inside a
# Hyper-V VM, starts it from there, takes the old disk out and puts the new
# one in its place (rule 440). The VM is set up like the computer it is meant
# for: C: nearly full, recovery behind it, the page file on another drive.
# Needs a throwaway machine with Hyper-V; everything goes below -Work.
# With -Drives it instead gives the VM drives that must be left alone, and
# runs Test-DriveToolkitDrives.ps1 in it: Windows refuses to make dynamic
# drives of mounted disk files, but not of a VM's own.
param(
    [switch]$Drives,
    [string]$Program = '.\build\Drive-Toolkit.exe',
    [string]$Tests = '.\build\drive-toolkit.test.exe',
    [string]$Work = 'D:\drive-toolkit-vm',
    [string]$Out = '.\build\vm',
    # Windows 11 Enterprise evaluation, from Microsoft's evaluation center.
    [string]$Iso = 'https://go.microsoft.com/fwlink/?linkid=2334167&clcid=0x409&culture=en-us&country=us'
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$vm = 'DriveToolkit'
$user = 'tester'
$pass = 'Dt!' + [guid]::NewGuid().ToString('N').Substring(0, 12)
$credential = New-Object System.Management.Automation.PSCredential($user, (ConvertTo-SecureString $pass -AsPlainText -Force))
$began = Get-Date
$script:problems = @()
New-Item -ItemType Directory $Work, $Out -Force | Out-Null
$Out = (Resolve-Path $Out).Path
$Program = (Resolve-Path $Program).Path
$Tests = (Resolve-Path $Tests).Path
Add-Type -AssemblyName System.Drawing

function Say([string]$Text) { Write-Output ('[{0,5:n1} min] {1}' -f ((Get-Date) - $began).TotalMinutes, $Text) }
function Check([string]$What, [bool]$Ok, $Seen) {
    if ($Ok) { Say "PASS  $What" } else { $script:problems += $What; Say "FAIL  $What" }
    if ($null -ne $Seen) { ($Seen | Out-String).Trim() | Write-Output }
}
function Guest([scriptblock]$Do, [object[]]$With = @()) { Invoke-Command -VMName $vm -Credential $credential -ScriptBlock $Do -ArgumentList $With }
function Set-GuestMark {
    # A key that lives in memory only: it is gone after a start, and it is not
    # in a copy of the disk. The guest's clock moves, so it can't tell.
    Guest { [Microsoft.Win32.Registry]::LocalMachine.CreateSubKey('SOFTWARE\DriveToolkitLab', $true, [Microsoft.Win32.RegistryOptions]::Volatile).Dispose() }
}
function Wait-Guest([int]$Minutes = 15) {
    $limit = (Get-Date).AddMinutes($Minutes)
    $last = 'no answer'
    while ((Get-Date) -lt $limit) {
        try {
            $last = Invoke-Command -VMName $vm -Credential $credential -ErrorAction Stop -ScriptBlock {
                if (Test-Path HKLM:\SOFTWARE\DriveToolkitLab) { 'not restarted yet' }
                elseif (-not (Get-Process explorer -ErrorAction SilentlyContinue)) { 'no desktop yet' } else { 'ready' } }
            if ($last -eq 'ready') { return }
        } catch { $last = [string]$_ }
        Start-Sleep 5
    }
    Save-Screen 'stuck'
    throw "The VM did not start Windows in time: $last"
}
function Restart-Guest {
    Set-GuestMark
    # The first sign-in can still be busy and refuse; ask again then.
    for ($i = 0; $i -lt 12; $i++) {
        $said = Guest { $o = shutdown.exe /r /f /t 1 2>&1 | Out-String; "$LASTEXITCODE $o" }
        if ($said -match '^0 ') { break }
        Say "Restart refused: $said"
        Start-Sleep 10
    }
    Wait-Guest 15
}
function Get-VMObject { Get-CimInstance -Namespace root\virtualization\v2 -ClassName Msvm_ComputerSystem -Filter "ElementName='$vm'" }
function Save-Screen([string]$Name) {
    try {
        $service = Get-WmiObject -Namespace root\virtualization\v2 -Class Msvm_VirtualSystemManagementService
        $system = Get-WmiObject -Namespace root\virtualization\v2 -Class Msvm_ComputerSystem -Filter "ElementName='$vm'"
        $settings = @($system.GetRelated('Msvm_VirtualSystemSettingData') | Where-Object { $_.VirtualSystemType -eq 'Microsoft:Hyper-V:System:Realized' })[0]
        $w, $h = 1024, 768
        $shot = $service.GetVirtualSystemThumbnailImage($settings.Path.Path, $w, $h)
        if (-not $shot.ImageData) { Say "No picture for $Name ($($shot.ReturnValue))"; return }
        $bitmap = New-Object System.Drawing.Bitmap $w, $h, ([System.Drawing.Imaging.PixelFormat]::Format16bppRgb565)
        $lock = $bitmap.LockBits((New-Object System.Drawing.Rectangle 0, 0, $w, $h), 'WriteOnly', $bitmap.PixelFormat)
        [Runtime.InteropServices.Marshal]::Copy([byte[]]$shot.ImageData, 0, $lock.Scan0, $w * $h * 2)
        $bitmap.UnlockBits($lock)
        $bitmap.Save((Join-Path $Out "$Name.png"), [System.Drawing.Imaging.ImageFormat]::Png)
        $memory = New-Object IO.MemoryStream
        $codec = [System.Drawing.Imaging.ImageCodecInfo]::GetImageEncoders() | Where-Object MimeType -eq 'image/jpeg'
        $quality = New-Object System.Drawing.Imaging.EncoderParameters 1
        $quality.Param[0] = New-Object System.Drawing.Imaging.EncoderParameter ([System.Drawing.Imaging.Encoder]::Quality, 60L)
        $bitmap.Save($memory, $codec, $quality)
        # Also in the log, so a picture can be read without the artifact.
        Write-Host ('PICTURE ' + $Name + ' ' + [Convert]::ToBase64String($memory.ToArray()))
        $bitmap.Dispose()
    } catch { Say "No picture for ${Name}: $_" }
}
function Send-Yes {
    # Alt+Y answers Windows' question whether a program may make changes.
    $keyboard = Get-WmiObject -Namespace root\virtualization\v2 -Class Msvm_Keyboard -Filter "SystemName='$((Get-VMObject).Name)'"
    $null = $keyboard.PressKey(0x12); $null = $keyboard.TypeKey(0x59); $null = $keyboard.ReleaseKey(0x12)
}
function Wait-Off {
    for ($i = 0; (Get-VM $vm).State -ne 'Off'; $i++) { if ($i -gt 120) { throw 'The VM did not shut down' }; Start-Sleep 2 }
}
function Stop-Guest { Stop-VM -Name $vm -Force; Wait-Off }
function Get-DiskHash([string]$Path) {
    # The disk's content, not the file: Hyper-V keeps notes of its own in it.
    $null = Mount-DiskImage -ImagePath $Path -Access ReadOnly -NoDriveLetter
    try {
        $number = (Get-DiskImage -ImagePath $Path).Number
        $size = (Get-Disk -Number $number).Size
        $stream = New-Object IO.FileStream("\\.\PhysicalDrive$number", 'Open', 'Read', 'ReadWrite', 4194304)
        $sha = [Security.Cryptography.SHA256]::Create()
        try {
            $buffer = New-Object byte[] 4194304
            for ($at = [int64]0; $at -lt $size;) {
                $n = $stream.Read($buffer, 0, [int][Math]::Min([int64]$buffer.Length, [int64]($size - $at)))
                if ($n -le 0) { throw 'The disk ended early' }
                $null = $sha.TransformBlock($buffer, 0, $n, $null, 0)
                $at += $n
            }
            $null = $sha.TransformFinalBlock($buffer, 0, 0)
            return [BitConverter]::ToString($sha.Hash).Replace('-', '')
        } finally { $stream.Dispose(); $sha.Dispose() }
    } finally { $null = Dismount-DiskImage -ImagePath $Path }
}
function Read-Guest {
    Guest {
        $os = Get-Partition -DriveLetter C
        $swap = @(Get-CimInstance Win32_PageFileUsage | ForEach-Object Name)
        [pscustomobject]@{
            BootDisk = $os.DiskNumber; Bytes = $os.Size; Volume = (Get-Volume -DriveLetter C).Size
            Disks = @(Get-Disk | Sort-Object Number | ForEach-Object { "$($_.Number) $([math]::Round($_.Size/1GB)) GB boot=$($_.IsBoot) system=$($_.IsSystem) offline=$($_.IsOffline) readonly=$($_.IsReadOnly)" })
            Letters = @(Get-Volume | Where-Object DriveLetter | Sort-Object DriveLetter | ForEach-Object { "$($_.DriveLetter):$($_.FileSystemLabel)" }) -join ' '
            PageFile = $swap -join ' '; Recovery = (reagentc.exe /info | Out-String).Trim()
            RunOnce = (Get-ItemProperty HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\RunOnce | Out-String).Trim()
            Program = @(Get-Process Drive-Toolkit -ErrorAction SilentlyContinue).Count
            Errors = @(Get-WinEvent -FilterHashtable @{ LogName = 'System'; Level = 1, 2; StartTime = (Get-CimInstance Win32_OperatingSystem).LastBootUpTime } -ErrorAction SilentlyContinue |
                    ForEach-Object { "$($_.ProviderName) $($_.Id): $((([string]$_.Message) -split "`n")[0])" } | Select-Object -Unique -First 15)
        }
    }
}
function Invoke-FirstStart([string]$Do) {
    $text = Guest {
        param($do)
        $env:DRIVE_TOOLKIT_FIRST = $do
        $ErrorActionPreference = 'Continue'
        & C:\Lab\drive-toolkit.test.exe '-test.v' '-test.run' '^TestMoveFirstStart$' 2>&1 | Out-String
    } @($Do)
    Check "First start: $Do" ($text -match '(?m)^--- PASS: TestMoveFirstStart') $text
}
function Get-GuestHashes {
    Guest {
        Get-ChildItem C:\Fill, C:\Windows\System32\drivers, C:\Windows\Fonts -Recurse -File -Force -ErrorAction SilentlyContinue | Sort-Object FullName |
            ForEach-Object { $_.FullName + ' ' + (Get-FileHash -LiteralPath $_.FullName -ErrorAction SilentlyContinue).Hash }
    } | ForEach-Object { [string]$_ }
}

try {
    Say 'Getting Windows 11'
    $image = Join-Path $Work 'windows.iso'
    if (-not (Test-Path $image)) { & curl.exe -sSL --retry 8 --retry-all-errors -C - -o $image $Iso; if ($LASTEXITCODE -ne 0) { throw 'The download failed' } }
    $old, $data, $new = 'old.vhdx', 'data.vhdx', 'new.vhdx' | ForEach-Object { Join-Path $Work $_ }

    Say 'Writing Windows to the old disk'
    # Windows gives the image its letter a moment after it is mounted.
    $null = Mount-DiskImage -ImagePath $image
    for ($i = 0; -not ($media = [string](Get-DiskImage -ImagePath $image | Get-Volume).DriveLetter).Trim([char]0, ' '); $i++) {
        if ($i -ge 60) { throw 'The Windows image got no drive letter.' }
        Start-Sleep -Seconds 1
    }
    $null = New-VHD -Path $old -SizeBytes 36GB -Dynamic
    $null = New-VHD -Path $data -SizeBytes 10GB -Dynamic
    $null = New-VHD -Path $new -SizeBytes 120GB -Dynamic
    $disk = Mount-VHD -Path $old -PassThru | Get-Disk
    Initialize-Disk -Number $disk.Number -PartitionStyle GPT
    Get-Partition -DiskNumber $disk.Number -ErrorAction SilentlyContinue | Remove-Partition -Confirm:$false
    $start = New-Partition -DiskNumber $disk.Number -Size 100MB # gets its real type when it is filled
    $null = New-Partition -DiskNumber $disk.Number -Size 16MB -GptType '{e3c9e316-0b5c-4db8-817d-f92df00215ae}'
    $os = New-Partition -DiskNumber $disk.Number -Size 34GB
    $tools = New-Partition -DiskNumber $disk.Number -Size 1GB -GptType '{de94bba4-06d1-4d40-a16a-bfd50179d6ac}'
    $null = Format-Volume -Partition $start -FileSystem FAT32 -Confirm:$false
    $null = Format-Volume -Partition $os -FileSystem NTFS -NewFileSystemLabel 'Windows' -Confirm:$false
    $null = Format-Volume -Partition $tools -FileSystem NTFS -NewFileSystemLabel 'Recovery' -Confirm:$false
    $start, $os, $tools | Add-PartitionAccessPath -AssignDriveLetter
    $s, $w, $r = $start, $os, $tools | ForEach-Object { [string](Get-Partition -DiskNumber $disk.Number -PartitionNumber $_.PartitionNumber).DriveLetter }
    $wim = Get-ChildItem "${media}:\sources\install.*" | Select-Object -First 1
    $null = Expand-WindowsImage -ImagePath $wim.FullName -Index 1 -ApplyPath "${w}:\"
    $said = & "$env:SystemRoot\System32\bcdboot.exe" "${w}:\Windows" /s "${s}:" /f UEFI 2>&1
    Say "bcdboot from ${w}: to ${s}: ended with $LASTEXITCODE. $said"
    if ($LASTEXITCODE -ne 0 -or -not (Test-Path "${s}:\EFI\Microsoft\Boot\BCD") -or -not (Test-Path "${s}:\EFI\Boot\bootx64.efi")) { throw 'The old disk got no start files' }
    New-Item -ItemType Directory "${r}:\Recovery\WindowsRE", "${w}:\Windows\Panther", "${w}:\Lab" -Force | Out-Null
    Copy-Item "${w}:\Windows\System32\Recovery\Winre.wim" "${r}:\Recovery\WindowsRE\Winre.wim" -Force
    & "${w}:\Windows\System32\reagentc.exe" /setreimage /path "${r}:\Recovery\WindowsRE" /target "${w}:\Windows"
    # As on a computer that was set up: the recovery partition has the only copy.
    Remove-Item "${w}:\Windows\System32\Recovery\Winre.wim" -Force
    Copy-Item $Program, $Tests "${w}:\Lab"
    # tester is an administrator with the normal Windows questions on.
    Set-Content -LiteralPath "${w}:\Windows\Panther\unattend.xml" -Encoding UTF8 -Value @"
<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend" xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State">
<settings pass="specialize"><component name="Microsoft-Windows-Shell-Setup" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS"><ComputerName>DTK-TEST</ComputerName></component>
<component name="Microsoft-Windows-Deployment" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS"><RunSynchronous>
<RunSynchronousCommand wcm:action="add"><Order>1</Order><Path>reg.exe add HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System /v LocalAccountTokenFilterPolicy /t REG_DWORD /d 1 /f</Path></RunSynchronousCommand>
<RunSynchronousCommand wcm:action="add"><Order>2</Order><Path>reg.exe add HKLM\SOFTWARE\Policies\Microsoft\Windows\OOBE /v DisablePrivacyExperience /t REG_DWORD /d 1 /f</Path></RunSynchronousCommand>
<RunSynchronousCommand wcm:action="add"><Order>3</Order><Path>reg.exe add HKLM\SYSTEM\CurrentControlSet\Control\BitLocker /v PreventDeviceEncryption /t REG_DWORD /d 1 /f</Path></RunSynchronousCommand>
</RunSynchronous></component></settings>
<settings pass="oobeSystem"><component name="Microsoft-Windows-International-Core" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS"><InputLocale>en-US</InputLocale><SystemLocale>en-US</SystemLocale><UILanguage>en-US</UILanguage><UserLocale>en-US</UserLocale></component>
<component name="Microsoft-Windows-Shell-Setup" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
<OOBE><HideEULAPage>true</HideEULAPage><HideOnlineAccountScreens>true</HideOnlineAccountScreens><HideWirelessSetupInOOBE>true</HideWirelessSetupInOOBE><ProtectYourPC>3</ProtectYourPC></OOBE>
<UserAccounts><LocalAccounts><LocalAccount wcm:action="add"><Name>$user</Name><Group>Administrators</Group><Password><Value>$pass</Value><PlainText>true</PlainText></Password></LocalAccount></LocalAccounts></UserAccounts>
<AutoLogon><Enabled>true</Enabled><Username>$user</Username><LogonCount>50</LogonCount><Password><Value>$pass</Value><PlainText>true</PlainText></Password></AutoLogon>
</component></settings></unattend>
"@
    Set-Partition -DiskNumber $disk.Number -PartitionNumber $start.PartitionNumber -GptType '{c12a7328-f81f-11d2-ba4b-00a0c93ec93b}'
    Get-Partition -DiskNumber $disk.Number | Format-Table PartitionNumber, DriveLetter, GptType, Offset, Size | Out-String | Write-Output
    Dismount-VHD -Path $old
    $null = Dismount-DiskImage -ImagePath $image

    Say 'First start of the old Windows'
    $null = New-VM -Name $vm -Generation 2 -MemoryStartupBytes 6GB -Path $Work -NoVHD
    Set-VM -Name $vm -ProcessorCount 4 -StaticMemory -AutomaticCheckpointsEnabled $false -CheckpointType Disabled
    Set-VMVideo -VMName $vm -ResolutionType Single -HorizontalResolution 1024 -VerticalResolution 768
    Add-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 0 -Path $old
    Add-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 1 -Path $data
    # The new disk is moved to another connection later, like a drive that was
    # copied in a USB enclosure and then put inside.
    Add-VMScsiController -VMName $vm
    Add-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 1 -ControllerLocation 5 -Path $new
    Set-VMFirmware -VMName $vm -FirstBootDevice (Get-VMHardDiskDrive -VMName $vm -ControllerNumber 0 -ControllerLocation 0)
    Start-VM $vm
    Wait-Guest 25
    Guest {
        $ErrorActionPreference = 'Stop'
        $data = Get-Disk | Where-Object { $_.Size -eq 10GB }
        Initialize-Disk -Number $data.Number -PartitionStyle GPT
        $null = New-Partition -DiskNumber $data.Number -UseMaximumSize -DriveLetter E | Format-Volume -FileSystem NTFS -NewFileSystemLabel 'Data' -Confirm:$false
        # A page file on E: only, chosen by Windows.
        $cs = Get-CimInstance Win32_ComputerSystem
        Set-CimInstance -InputObject $cs -Property @{ AutomaticManagedPagefile = $false }
        Set-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Memory Management' -Name PagingFiles -Type MultiString -Value @('E:\pagefile.sys 0 0')
        powercfg.exe /hibernate off
        powercfg.exe /change monitor-timeout-ac 0
        reagentc.exe /enable
    }
    Restart-Guest
    if ($Drives) {
        $extra = @{ 'dynamic-a' = 3GB; 'dynamic-b' = 4GB; 'pool-a' = 8GB; 'pool-b' = 9GB }
        $at = 3
        foreach ($name in $extra.Keys) {
            $path = Join-Path $Work "$name.vhdx"
            $null = New-VHD -Path $path -SizeBytes $extra[$name] -Dynamic
            Add-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation $at -Path $path
            $at++
        }
        Start-Sleep 10
        $text = Guest {
            param($script)
            Set-Content -LiteralPath C:\Lab\Test-Drives.ps1 -Encoding UTF8 -Value $script
            $ErrorActionPreference = 'Continue'
            & powershell.exe -NoProfile -ExecutionPolicy Bypass -File C:\Lab\Test-Drives.ps1 -TestBinary C:\Lab\drive-toolkit.test.exe 2>&1 | Out-String -Width 400
        } @([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Test-DriveToolkitDrives.ps1')))
        Check 'Drives that must be left alone' ($text -match '(?m)^All drives checked') $text
        # The VM is removed below either way.
        if ($script:problems) { exit 1 }
        Say 'Everything passed'
        return
    }
    Guest {
        # Nearly full, as on the computer this is for.
        New-Item -ItemType Directory C:\Fill -Force | Out-Null
        $random = New-Object Random 11
        $block = New-Object byte[] (16MB)
        $random.NextBytes($block)
        for ($i = 0; (Get-Volume -DriveLetter C).SizeRemaining -gt 4.6GB; $i++) {
            $stream = [IO.File]::Create("C:\Fill\file$i.bin")
            for ($j = 0; $j -lt 24; $j++) { [BitConverter]::GetBytes($i * 1000 + $j).CopyTo($block, $j * 8); $stream.Write($block, 0, $block.Length) }
            $stream.Dispose()
        }
    }
    Guest {
        # A folder on E: that C: only has links to (rule 460).
        $ErrorActionPreference = 'Stop'
        $null = New-Item -ItemType Directory E:\Games\Harbor -Force
        Set-Content -LiteralPath E:\Games\Harbor\save.txt -Value 'on the other drive'
        $null = New-Item -ItemType Junction -Path C:\Harbor -Target E:\Games\Harbor
        $null = New-Item -ItemType SymbolicLink -Path C:\Harbor.txt -Target E:\Games\Harbor\save.txt
    }
    $before = Read-Guest
    Check 'The old Windows is set up' ($before.PageFile -like 'E:*' -and $before.Recovery -match 'harddisk') $before
    $files = @(Get-GuestHashes)
    Say "$($files.Count) files hashed"

    Guest {
        # The window as it opens for a person.
        $action = New-ScheduledTaskAction -Execute C:\Lab\Drive-Toolkit.exe
        $who = New-ScheduledTaskPrincipal -UserId tester -LogonType Interactive -RunLevel Highest
        $null = Register-ScheduledTask -TaskName Window -Action $action -Principal $who -Force
        Start-ScheduledTask -TaskName Window
    }
    Start-Sleep 25
    Save-Screen '1-window'
    Guest { Get-Process Drive-Toolkit -ErrorAction SilentlyContinue | Stop-Process -Force; Unregister-ScheduledTask -TaskName Window -Confirm:$false }

    Say 'Moving Windows; the new disk goes away at the last step'
    $text = Guest {
        $env:DRIVE_TOOLKIT_VM_TARGET = [string](Get-Disk | Where-Object { $_.Size -eq 120GB }).Number
        $env:DRIVE_TOOLKIT_SIZE = [string]60GB # the rest stays free for a new partition
        $env:DRIVE_TOOLKIT_DROP = '1'
        $env:DRIVE_TOOLKIT_EXE = 'C:\Lab\Drive-Toolkit.exe'
        $ErrorActionPreference = 'Continue'
        & C:\Lab\drive-toolkit.test.exe '-test.v' '-test.run' '^TestMoveWholeWindows$' '-test.timeout' '60m' 2>&1 | Out-String
    }
    $moved = $text -match '(?m)^--- PASS: TestMoveWholeWindows'
    Check 'The move stops with the copy kept' $moved $text
    Check 'Windows Recovery was copied' ($text -notmatch 'could not be|were not found')
    if (-not $moved) { throw 'The move failed' }

    Say 'Moving the new disk to another connection, and writing to both'
    Stop-Guest
    Remove-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 1 -ControllerLocation 5
    Add-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 2 -Path $new
    Start-VM $vm
    try { Wait-Guest 15 } catch { Save-Screen '1-old-no-start'; throw }
    $now = Read-Guest
    Check 'The computer still starts from the old disk by itself' (@($now.Disks | Where-Object { $_ -match ' 36 GB boot=True' }).Count -eq 1) $now.Disks
    $wrote = Guest {
        # Windows sees the unfinished copy as an ordinary partition, so
        # something can write to it. None of that may be in the result.
        $ErrorActionPreference = 'Stop'
        $disk = Get-Disk | Where-Object { $_.Size -eq 120GB }
        if ($disk.IsOffline) { Set-Disk -Number $disk.Number -IsOffline $false }
        $part = $disk | Get-Partition | Where-Object { $_.Size -eq 60GB }
        if (-not ([string]$part.DriveLetter).Trim([char]0, ' ')) { $part | Set-Partition -NewDriveLetter Q }
        $q = [string]($disk | Get-Partition | Where-Object { $_.Size -eq 60GB }).DriveLetter
        Set-Content -LiteralPath "${q}:\Fill\stranger.txt" -Value 'not from the old Windows'
        $stream = [IO.File]::OpenWrite("${q}:\Fill\file3.bin")
        $stream.Position = 100MB
        $stream.Write((New-Object byte[] 70000), 0, 70000)
        $stream.Dispose()
        Remove-Item -LiteralPath "${q}:\Fill\file4.bin"
        Set-Content -LiteralPath C:\Fill\saved-between.txt -Value 'Saved before Continue'
        "${q}: on disk $($disk.Number)"
    }
    Say "Wrote to the unfinished copy as $wrote"
    Say 'Continuing the copy'
    $text = Guest {
        $env:DRIVE_TOOLKIT_VM_TARGET = [string](Get-Disk | Where-Object { $_.Size -eq 120GB }).Number
        $env:DRIVE_TOOLKIT_EXE = 'C:\Lab\Drive-Toolkit.exe'
        $ErrorActionPreference = 'Continue'
        & C:\Lab\drive-toolkit.test.exe '-test.v' '-test.run' '^TestMoveContinueWindows$' '-test.timeout' '60m' 2>&1 | Out-String
    }
    $finished = $text -match '(?m)^--- PASS: TestMoveContinueWindows'
    Check 'Continue finishes the copy, with the disk gone for a moment' $finished $text
    if (-not $finished) { throw 'Continue failed' }

    Say 'Working on in the old Windows, then catching up'
    Restart-Guest
    Guest {
        $ErrorActionPreference = 'Stop'
        $first = @(Get-ChildItem C:\Fill | Sort-Object Name)
        Remove-Item $first[0].FullName
        Rename-Item $first[1].FullName 'renamed.bin'
        $stream = [IO.File]::OpenWrite($first[2].FullName)
        $stream.Position = 200MB
        $stream.Write((New-Object byte[] 5000), 0, 5000)
        $stream.Dispose()
        New-Item -ItemType Directory C:\Fill\Later | Out-Null
        1..500 | ForEach-Object { Set-Content -LiteralPath "C:\Fill\Later\note$_.txt" -Value "Saved after the copy $_" }
    }
    $files = @(Get-GuestHashes)
    $text = Guest {
        $env:DRIVE_TOOLKIT_VM_TARGET = [string](Get-Disk | Where-Object { $_.Size -eq 120GB }).Number
        $env:DRIVE_TOOLKIT_EXE = 'C:\Lab\Drive-Toolkit.exe'
        # Set right before: Windows may still have these only in memory (rule 459).
        reg.exe add HKLM\SOFTWARE\DriveToolkitLater /v Saved /d after-the-copy /f | Out-Null
        reg.exe add HKCU\Software\DriveToolkitLater /v Saved /d after-the-copy /f | Out-Null
        $ErrorActionPreference = 'Continue'
        & C:\Lab\drive-toolkit.test.exe '-test.v' '-test.run' '^TestMoveCatchUpWindows$' '-test.timeout' '60m' 2>&1 | Out-String
    }
    $caught = $text -match '(?m)^--- PASS: TestMoveCatchUpWindows'
    Check 'The catch-up' $caught $text
    if (-not $caught) { throw 'The catch-up failed' }

    Wait-Off
    $one = Get-DiskHash $old
    Say "The old disk before the new Windows ever ran: $one"

    Say 'First start from the new disk'
    Set-VMFirmware -VMName $vm -FirstBootDevice (Get-VMHardDiskDrive -VMName $vm -ControllerLocation 2)
    Start-VM $vm
    try { Wait-Guest 15 } catch { Save-Screen '2-no-start'; throw }
    Start-Sleep 45
    Save-Screen '2-first-start'
    $now = Read-Guest
    $boot = @($now.Disks | Where-Object { $_ -match 'boot=True' })
    Check 'Windows runs from the new disk' ($boot.Count -eq 1 -and $boot[0] -match ' 120 GB') $now
    Check 'C: has the 60 GB asked for' ($now.Bytes -eq 60GB -and ($now.Bytes - $now.Volume) -lt 1MB) $now.Volume
    Check 'The old disk is offline' (@($now.Disks | Where-Object { $_ -match ' 36 GB .*offline=True' }).Count -eq 1)
    Check 'The page file is still on E:' ($now.PageFile -like 'E:*')
    $after = @(Get-GuestHashes)
    Check 'Every file is the same' (-not (Compare-Object $files $after)) (Compare-Object $files $after | Select-Object -First 20)
    $later = Guest { (Get-ItemProperty HKLM:\SOFTWARE\DriveToolkitLater, HKCU:\Software\DriveToolkitLater).Saved; (Get-Content C:\Fill\Later\note500.txt) }
    Check 'What was saved after the copy is there' (($later -join '|') -eq 'after-the-copy|after-the-copy|Saved after the copy 500') $later
    $links = Guest { foreach ($at in 'C:\Harbor', 'C:\Harbor.txt') { $i = Get-Item -LiteralPath $at -Force; "$($i.LinkType) $($i.Target)" }; Get-Content C:\Harbor\save.txt; Get-Content C:\Harbor.txt }
    Check 'Links to the other drive still work' (($links -join '|') -eq 'Junction E:\Games\Harbor|SymbolicLink E:\Games\Harbor\save.txt|on the other drive|on the other drive') $links
    Send-Yes
    Start-Sleep 60
    Save-Screen '3-first-start-page'
    $now = Read-Guest
    Check 'Drive Toolkit opened and turned Windows Recovery on' ($now.Program -gt 0 -and $now.Recovery -match 'harddisk') ($now.Recovery + "`nprogram: " + $now.Program)
    if ($now.Recovery -notmatch 'harddisk') { Invoke-FirstStart 'settle' }
    $scan = Guest { $o = chkdsk.exe C: /scan; "exit $LASTEXITCODE"; $o | Select-Object -Last 12 }
    Check 'chkdsk' ($scan[0] -eq 'exit 0') $scan

    Say 'Using the room behind C:'
    $room = Guest {
        $ErrorActionPreference = 'Stop'
        Resize-Partition -DriveLetter C -Size 80GB
        $c = Get-Partition -DriveLetter C
        $n = New-Partition -DiskNumber $c.DiskNumber -UseMaximumSize -DriveLetter N
        $null = Format-Volume -Partition $n -FileSystem NTFS -NewFileSystemLabel New -Confirm:$false
        "C: $((Get-Volume -DriveLetter C).Size) N: $((Get-Volume -DriveLetter N).Size) behind C: $($n.Offset -ge $c.Offset + $c.Size)"
        Get-Partition -DiskNumber $c.DiskNumber | Format-Table PartitionNumber, DriveLetter, GptType, Offset, Size | Out-String
    }
    Check 'C: can grow, and a new partition fits behind it' ($room[0] -match 'C: 858\d+ N: 4\d{10} behind C: True') $room

    Say 'Does the new Windows leave the old disk alone?'
    Stop-Guest
    Start-VM $vm
    Wait-Guest
    Start-Sleep 180
    Stop-Guest
    $two = Get-DiskHash $old
    Check 'Not one byte of the old disk changed in the first two starts' ($one -eq $two) "$one`n$two"

    Say 'The buttons'
    Set-VMFirmware -VMName $vm -FirstBootDevice (Get-VMHardDiskDrive -VMName $vm -ControllerLocation 0)
    Set-VMFirmware -VMName $vm -FirstBootDevice (Get-VMHardDiskDrive -VMName $vm -ControllerLocation 2)
    Start-VM $vm
    Wait-Guest
    Invoke-FirstStart 'read'
    $seen = Guest {
        $part = Get-Disk | Where-Object Size -eq 36GB | Get-Partition | Where-Object { $_.Size -gt 30GB }
        $root = [string](@($part.AccessPaths | Where-Object { $_ -like '\\?\Volume*' })[0])
        $names = @(Get-ChildItem -LiteralPath ($root + 'Fill') -ErrorAction SilentlyContinue).Count
        $write = try { [IO.File]::WriteAllText($root + 'test.txt', 'x'); 'written' } catch { $_.Exception.InnerException.Message }
        "$names files, letter '$($part.DriveLetter)', write: $write"
    }
    Check 'The old disk can be read and not written' ($seen -match '^[1-9]' -and $seen -notmatch 'written$') $seen
    Invoke-FirstStart 'offline'
    Invoke-FirstStart 'here'
    for ($i = 1; $i -le 2; $i++) {
        Restart-Guest
        $now = Read-Guest
        Check "Restart $i starts from the new disk" (@($now.Disks | Where-Object { $_ -match ' 120 GB boot=True' }).Count -eq 1) $now.Disks
    }
    Guest { bcdedit.exe /enum firmware; bcdedit.exe /enum all | Select-String 'device|path|description' } | Out-String | Write-Output

    Say 'Taking the old disk out'
    Stop-Guest
    $three = Get-DiskHash $old
    Check 'Not one byte changed after opening it read-only and two restarts' ($one -eq $three) $three
    Remove-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 0
    Start-VM $vm
    Wait-Guest
    $now = Read-Guest
    Check 'It starts without the old disk' (@($now.Disks | Where-Object { $_ -match ' 120 GB boot=True' }).Count -eq 1 -and $now.PageFile -like 'E:*' -and $now.Recovery -match 'harddisk') $now

    Say 'Putting the new disk where the old one was'
    Stop-Guest
    Remove-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 2
    Add-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 0 -Path $new
    # A computer that lost its start entries looks for \EFI\Boot\bootx64.efi.
    Set-VMFirmware -VMName $vm -FirstBootDevice (Get-VMHardDiskDrive -VMName $vm -ControllerLocation 0)
    Start-VM $vm
    Wait-Guest
    $now = Read-Guest
    Check 'It starts from the old disk''s place' (@($now.Disks | Where-Object { $_ -match ' 120 GB boot=True' }).Count -eq 1 -and $now.PageFile -like 'E:*' -and $now.Recovery -match 'harddisk') $now
    Save-Screen '4-swapped'
    Guest { reagentc.exe /boottore; shutdown.exe /r /t 1 } | Out-String | Write-Output
    Start-Sleep 150
    Save-Screen '5-windows-recovery'
    Stop-VM $vm -TurnOff -Force

    Say 'The old disk alone'
    Remove-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 0
    Add-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 0 -Path $old
    Set-VMFirmware -VMName $vm -FirstBootDevice (Get-VMHardDiskDrive -VMName $vm -ControllerLocation 0)
    Start-VM $vm
    Wait-Guest
    $now = Read-Guest
    Check 'The old Windows still starts from its disk' (@($now.Disks | Where-Object { $_ -match ' 36 GB boot=True' }).Count -eq 1 -and $now.Recovery -match 'harddisk') $now
    Check 'Its files are the same' (-not (Compare-Object $files @(Get-GuestHashes)))

    Say 'A new Windows that was used is never caught up'
    Stop-Guest
    Add-VMHardDiskDrive -VMName $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 2 -Path $new
    Set-VMFirmware -VMName $vm -FirstBootDevice (Get-VMHardDiskDrive -VMName $vm -ControllerLocation 0)
    Start-VM $vm
    Wait-Guest
    $text = Guest {
        $new = Get-Disk | Where-Object { $_.Size -eq 120GB }
        if ($new.IsOffline) { Set-Disk -Number $new.Number -IsOffline $false }
        $env:DRIVE_TOOLKIT_VM_TARGET = [string]$new.Number
        $env:DRIVE_TOOLKIT_USED = '1'
        $ErrorActionPreference = 'Continue'
        & C:\Lab\drive-toolkit.test.exe '-test.v' '-test.run' '^TestMoveCatchUpWindows$' 2>&1 | Out-String
    }
    Check 'It is refused' ($text -match '(?m)^--- PASS: TestMoveCatchUpWindows') $text
} catch {
    $script:problems += [string]$_
    Say "STOPPED  $_"
    $_.ScriptStackTrace | Write-Output
    Save-Screen 'stopped'
} finally {
    Stop-VM $vm -TurnOff -Force -ErrorAction SilentlyContinue
    Remove-VM $vm -Force -ErrorAction SilentlyContinue
}
if ($script:problems) { Say ('Problems: ' + ($script:problems -join '; ')); exit 1 }
Say 'Everything passed'
