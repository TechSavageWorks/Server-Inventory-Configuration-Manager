# Updates one signed Drive Toolkit to another (rule 440). Run elevated on a
# throwaway machine with a desktop.
#   -New: hands the new program to its own installer, as the app does, and
#         checks the restart, the rollback copy and that a changed file is refused.
#   Without -New: opens the old program, lets it find the published release on
#         GitHub, and presses Download update, Review and restart, Install.
param([Parameter(Mandatory)][string]$Old, [Parameter(Mandatory)][string]$OldVersion,
    [string]$New, [Parameter(Mandatory)][string]$NewVersion, [string]$Shots = '.\build\update-shots')
$ErrorActionPreference = 'Stop'
$work = Join-Path $env:TEMP ('drive-toolkit-update-' + [guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory $work, $Shots -Force
$before = $env:LOCALAPPDATA
$env:LOCALAPPDATA = Join-Path $work 'Local'
$data = Join-Path $env:LOCALAPPDATA 'Drive Toolkit'
$null = New-Item -ItemType Directory $env:LOCALAPPDATA
$target = Join-Path $work 'Drive-Toolkit.exe'
Copy-Item -LiteralPath $Old $target
$oldHash = (Get-FileHash $target).Hash.ToLowerInvariant()
Add-Type -AssemblyName System.Drawing, System.Windows.Forms
Add-Type -Namespace DT -Name Win -MemberDefinition @'
[StructLayout(LayoutKind.Sequential)] public struct RECT { public int L, T, R, B; }
[DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
[DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern IntPtr FindWindow(string c, string t);
[DllImport("user32.dll")] public static extern bool GetClientRect(IntPtr h, out RECT r);
[DllImport("user32.dll")] public static extern bool MoveWindow(IntPtr h, int x, int y, int w, int t, bool p);
[DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int how);
[DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l);
'@
$null = [DT.Win]::SetProcessDPIAware()
function Save-Screen([string]$Name) {
    try {
        $b = [Windows.Forms.SystemInformation]::VirtualScreen
        $image = New-Object Drawing.Bitmap $b.Width, $b.Height
        $g = [Drawing.Graphics]::FromImage($image)
        $g.CopyFromScreen($b.Location, [Drawing.Point]::Empty, $b.Size)
        $image.Save((Join-Path (Resolve-Path $Shots) ($Name + '.png'))); $g.Dispose(); $image.Dispose()
        Write-Host ("PICTURE $Name " + [Convert]::ToBase64String([IO.File]::ReadAllBytes((Join-Path (Resolve-Path $Shots) ($Name + '.png')))))
    } catch { Write-Host "No picture ${Name}: $_" }
}
function Wait-For([string]$What, [int]$Seconds, [scriptblock]$Test) {
    $until = (Get-Date).AddSeconds($Seconds)
    while ((Get-Date) -lt $until) { $answer = & $Test; if ($answer) { return $answer }; Start-Sleep -Milliseconds 300 }
    Save-Screen 'failed'
    $log = Join-Path $data 'Logs\Updates.log'
    if (Test-Path $log) { Get-Content $log | Write-Host }
    throw "Timed out waiting for $What"
}
function Get-Window { $h = [DT.Win]::FindWindow('ServerInventoryMigrationManagerNativeWindow', 'Drive Toolkit'); if ($h -ne [IntPtr]::Zero) { $h } }
function Click([IntPtr]$Window, [int]$X, [int]$Y) {
    $at = [IntPtr](($Y -shl 16) -bor $X)
    $null = [DT.Win]::PostMessage($Window, 0x200, [IntPtr]0, $at)
    $null = [DT.Win]::PostMessage($Window, 0x201, [IntPtr]1, $at)
    $null = [DT.Win]::PostMessage($Window, 0x202, [IntPtr]0, $at)
}
function Assert-Updated([string]$Token) {
    $marker = Wait-For 'the new version to open' 120 {
        $path = Join-Path $data 'Health\current.json'
        if (Test-Path $path) {
            $m = $null
            try { $m = Get-Content -Raw $path | ConvertFrom-Json } catch { }
            if ($m.version -eq $NewVersion -and $m.ui_ready -and $m.visible_window_confirmed) { $m }
        }
    }
    if ($Token -and $marker.health_token -ne $Token) { throw 'Another start answered the update' }
    if ((Get-Item $target).VersionInfo.FileVersion -ne $NewVersion) { throw 'The program was not replaced' }
    if ((Get-AuthenticodeSignature $target).Status -ne 'Valid') { throw 'The new program is not signed' }
    $kept = Join-Path $data 'Rollback\previous.exe'
    if ((Get-FileHash $kept).Hash -ne $oldHash) { throw 'The rollback copy is not the old program' }
    if ((Get-Process -Id $marker.pid).Path -ne $target) { throw 'The new version does not run from the old place' }
    $null = Wait-For 'the installer to end' 60 { -not (Get-Process | Where-Object { $_.Path -like "$data*" }) }
    $clutter = @(Get-ChildItem $work -File | Where-Object Name -ne 'Drive-Toolkit.exe')
    if ($clutter.Count) { throw "Left beside the program: $($clutter.Name)" }
    Start-Sleep 3
    Save-Screen 'updated'
    return $marker.pid
}
try {
    if ($New) {
        $ready = Join-Path $work 'ready'
        $null = New-Item -ItemType Directory $ready
        $staged = Join-Path $ready 'Drive-Toolkit.exe'
        Copy-Item $New $staged
        $hash = (Get-FileHash $staged).Hash.ToLowerInvariant()
        $common = @('--update-helper', '--parent-pid', '0', '--expected-version', $NewVersion, '--expected-sha256', $hash,
            '--old-version', $OldVersion, '--old-sha256', $oldHash, '--target', $target,
            '--health-marker', "$data\Health\current.json", '--rollback', "$data\Rollback\previous.exe",
            '--rollback-meta', "$data\Rollback\previous.json", '--log', "$data\Logs\Updates.log")
        $quote = { param($list) ($list | ForEach-Object { '"' + $_ + '"' }) -join ' ' }
        # One changed byte: refused, and the old program stays.
        $bad = Join-Path $ready 'Changed.exe'
        $bytes = [IO.File]::ReadAllBytes($staged); $bytes[$bytes.Length - 1] = $bytes[$bytes.Length - 1] -bxor 1
        [IO.File]::WriteAllBytes($bad, $bytes)
        $p = Start-Process $bad (& $quote ($common + '--health-token', 'bad')) -PassThru
        $null = Wait-For 'the changed file to be refused' 120 { $p.HasExited }
        if ($p.ExitCode -eq 0 -or (Get-FileHash $target).Hash -ne $oldHash) { throw "A changed file was accepted ($($p.ExitCode))" }
        Write-Host "A changed file was refused (code $($p.ExitCode)); the old program stayed."
        # A refused update opens the old program again.
        Get-Process -Name 'Drive-Toolkit' -ErrorAction SilentlyContinue | Where-Object Path -eq $target | Stop-Process -Force
        Remove-Item "$data\Health\*" -ErrorAction SilentlyContinue
        $token = [guid]::NewGuid().ToString('N')
        $p = Start-Process $staged (& $quote ($common + '--health-token', $token)) -PassThru
        $id = Assert-Updated $token
    } else {
        $started = Start-Process $target -PassThru
        $window = Wait-For 'the old version to open' 60 { Get-Window }
        $null = [DT.Win]::ShowWindow($window, 9)
        $null = [DT.Win]::MoveWindow($window, 0, 0, 980, 720, $true)
        $rect = New-Object DT.Win+RECT
        $null = [DT.Win]::GetClientRect($window, [ref]$rect)
        $cache = Join-Path $data 'Updates'
        Start-Sleep 15 # the first check runs by itself
        Save-Screen 'offered'
        # drive_move_update_test.go keeps the buttons at these places.
        Click $window ($rect.R - 224) 90
        $null = Wait-For 'the download' 180 { Get-ChildItem $cache -Recurse -Filter '*.exe' -ErrorAction SilentlyContinue }
        Start-Sleep 10
        Save-Screen 'ready'
        Click $window ($rect.R - 224) 90
        Start-Sleep 2
        Save-Screen 'question'
        # The question grows with the notes; its button is the lowest thing in it.
        for ($y = 440; $y -lt 660 -and -not $started.HasExited; $y += 12) {
            Click $window ([int]($rect.R / 2) + 178) $y
            Start-Sleep -Milliseconds 400
        }
        $null = Wait-For 'the old version to close' 60 { $started.HasExited }
        $id = Assert-Updated
    }
    # A moved window keeps its place. It closes without a question, as nothing runs.
    # On a small screen it opened maximized.
    $null = [DT.Win]::ShowWindow((Get-Window), 9)
    $null = [DT.Win]::MoveWindow((Get-Window), 20, 10, 960, 700, $true)
    Start-Sleep 1
    $null = [DT.Win]::PostMessage((Get-Window), 0x10, [IntPtr]0, [IntPtr]0)
    $null = Wait-For 'the window to close' 30 { -not (Get-Process -Id $id -ErrorAction SilentlyContinue) }
    $settings = Get-Content -Raw "$data\Settings\window.json" | ConvertFrom-Json
    if (-not $settings.placement) { throw 'The window did not save its place' }
    Write-Host "Updated $OldVersion to $NewVersion."
} finally {
    $env:LOCALAPPDATA = $before
    Get-Process -Name 'Drive-Toolkit' -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep 1
    Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
}
