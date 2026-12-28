# Opens Drive Toolkit without administrator rights, and then a second copy
# that waits for the first one to close, as Restart as administrator does
# (rule 455). Run elevated on a throwaway machine with a desktop.
param([string]$Program = '.\build\Drive-Toolkit.exe')
$ErrorActionPreference = 'Stop'
$work = Join-Path $env:SystemDrive ('drive-toolkit-plain-' + [guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory "$work\Local"
$before = $env:LOCALAPPDATA
$env:LOCALAPPDATA = "$work\Local"
$log = "$work\Local\Drive Toolkit\Logs\Updates.log"
$marker = "$work\Local\Drive Toolkit\Health\current.json"
$target = "$work\Drive-Toolkit.exe"
Copy-Item -LiteralPath $Program $target
Add-Type -AssemblyName System.Drawing, System.Windows.Forms
Add-Type -Namespace DT -Name Win -MemberDefinition @'
[DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
[DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern IntPtr FindWindow(string c, string t);
[DllImport("user32.dll")] public static extern bool PostMessage(IntPtr h, uint m, IntPtr w, IntPtr l);
'@
$null = [DT.Win]::SetProcessDPIAware()
function Save-Screen([string]$Name) {
    try {
        $b = [Windows.Forms.SystemInformation]::VirtualScreen
        $image = New-Object Drawing.Bitmap $b.Width, $b.Height
        $g = [Drawing.Graphics]::FromImage($image)
        $g.CopyFromScreen($b.Location, [Drawing.Point]::Empty, $b.Size)
        $image.Save("$work\$Name.png"); $g.Dispose(); $image.Dispose()
        Write-Host ("PICTURE $Name " + [Convert]::ToBase64String([IO.File]::ReadAllBytes("$work\$Name.png")))
    } catch { Write-Host "No picture ${Name}: $_" }
}
function Wait-For([string]$What, [int]$Seconds, [scriptblock]$Test) {
    $until = (Get-Date).AddSeconds($Seconds)
    while ((Get-Date) -lt $until) { $answer = & $Test; if ($answer) { return $answer }; Start-Sleep -Milliseconds 300 }
    Save-Screen 'plain-failed'
    if (Test-Path $log) { Get-Content $log | Write-Host }
    throw "Timed out waiting for $What"
}
function Get-Opened([int]$Not) {
    if (Test-Path $marker) {
        $m = $null
        try { $m = Get-Content -Raw $marker | ConvertFrom-Json } catch { }
        if ($m.ui_ready -and $m.pid -ne $Not -and (Get-Process -Id $m.pid -ErrorAction SilentlyContinue)) { $m.pid }
    }
}
try {
    # A person without rights of an administrator has these folders for themselves.
    $null = & icacls.exe $work /grant '*S-1-5-32-545:(OI)(CI)F' /T
    & "$env:SystemRoot\System32\runas.exe" /trustlevel:0x20000 "`"$target`""
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $plain = Wait-For 'the copy without administrator rights' 60 { Get-Opened 0 }
    $clock.Stop()
    Start-Sleep 8
    Write-Host ('TIME open after {0} ms or less, {1} MB of memory' -f $clock.ElapsedMilliseconds, [int]((Get-Process -Id $plain).PrivateMemorySize64 / 1MB))
    Save-Screen 'plain-space'
    if ((Get-Content -Raw $log) -notmatch 'without administrator rights') { throw 'The copy has administrator rights, so this proves nothing' }
    $second = Start-Process $target "--wait-for-pid $plain --tab 1" -PassThru
    Start-Sleep 4
    if ((Get-Opened $plain) -or $second.HasExited) { throw 'The second copy did not wait for the first' }
    $window = [DT.Win]::FindWindow('ServerInventoryMigrationManagerNativeWindow', 'Drive Toolkit')
    $null = [DT.Win]::PostMessage($window, 0x10, [IntPtr]0, [IntPtr]0)
    $null = Wait-For 'the first copy to close' 30 { -not (Get-Process -Id $plain -ErrorAction SilentlyContinue) }
    $opened = Wait-For 'the copy with administrator rights' 60 { Get-Opened $plain }
    if ($opened -ne $second.Id) { throw 'Another copy opened' }
    Start-Sleep 10
    Save-Screen 'plain-partitions'
    if ((Get-Content $log | Select-String 'opened').Count -ne 2) { throw 'Not two starts in the log' }
    Write-Host 'Drive Toolkit opens without administrator rights and hands over to a copy that has them.'
} finally {
    $env:LOCALAPPDATA = $before
    Get-Process -Name 'Drive-Toolkit' -ErrorAction SilentlyContinue | Where-Object Path -eq $target | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep 1
    Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
}
