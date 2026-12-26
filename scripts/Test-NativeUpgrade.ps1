# Opens saved migrations of 3.6.44 (fictional, src/app/testdata/data-3.6.44) in
# the native build and goes back to 3.6.44, with the real programs. Nothing may
# be lost, nothing finished may start again, and only one copy may be open.
[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][string]$ExecutablePath,
    [string]$OutputPath=(Join-Path $env:TEMP 'native-upgrade'),
    [string]$OldVersion='3.6.44'
)
$ErrorActionPreference='Stop'
$OutputPath=[IO.Path]::GetFullPath($(if([IO.Path]::IsPathRooted($OutputPath)){$OutputPath}else{Join-Path (Get-Location).Path $OutputPath}))
$fixture=[IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..\src\app\testdata\data-3.6.44'))
$temp=Join-Path $env:TEMP ('SIMM-Upgrade-'+[guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $temp,$OutputPath|Out-Null
$savedLocal=$env:LOCALAPPDATA
$savedNative=$env:SIMM_NATIVE_WINDOW
$new=Join-Path $temp 'New.exe'
$old=Join-Path $temp 'Old.exe'
Copy-Item -LiteralPath $ExecutablePath -Destination $new
Invoke-WebRequest -UseBasicParsing -Uri "https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/download/v$OldVersion/Server-Inventory-Configuration-Manager.exe" -OutFile $old
if((Get-AuthenticodeSignature -LiteralPath $old).Status -ne 'Valid'){throw "The published $OldVersion program is not signed correctly."}

function New-Data([string]$Name){
    $env:LOCALAPPDATA=Join-Path $temp $Name
    $script:root=Join-Path $env:LOCALAPPDATA 'Server Inventory Configuration Manager'
    New-Item -ItemType Directory -Force -Path $script:root|Out-Null
    Copy-Item -Path (Join-Path $fixture '*') -Destination $script:root -Recurse -Force
    # Agent keys sealed by Windows for this account, as on a real server.
    Add-Type -AssemblyName System.Security
    $agents=Join-Path $script:root 'Replication\agents.json'
    $key=[Text.Encoding]::UTF8.GetBytes('sample-key-0123456789abcdef012345')
    $sealed=[Convert]::ToBase64String([Security.Cryptography.ProtectedData]::Protect($key,$null,'CurrentUser'))
    [IO.File]::WriteAllText($agents,([IO.File]::ReadAllText($agents) -replace '("sealedKey": )"[^"]*"',('$1"'+$sealed+'"')))
}
function Read-Cli([string]$Exe,[string]$Command){
    $out=Join-Path $temp ('cli-'+[guid]::NewGuid().ToString('N')+'.json')
    $p=Start-Process -FilePath $Exe -ArgumentList '--cli',$Command -RedirectStandardOutput $out -PassThru -WindowStyle Hidden
    $null=$p.Handle
    if(-not $p.WaitForExit(60000)){$p.Kill();throw "$Command did not answer in 60 seconds."}
    $text=[IO.File]::ReadAllText($out)
    if($p.ExitCode -ne 0){throw "$Command ended with $($p.ExitCode): $text"}
    return $text
}
function Save-Screen([string]$Name){
    try{
        Add-Type -AssemblyName System.Windows.Forms,System.Drawing
        $b=[Windows.Forms.Screen]::PrimaryScreen.Bounds
        $image=New-Object Drawing.Bitmap $b.Width,$b.Height
        $g=[Drawing.Graphics]::FromImage($image)
        $g.CopyFromScreen($b.Location,[Drawing.Point]::Empty,$b.Size)
        $image.Save((Join-Path $OutputPath "$Name.png"))
        $g.Dispose();$image.Dispose()
    }catch{Write-Host "No picture of ${Name}: $_"}
}
# Opens a copy, lets its background work run, reads its list and closes it.
function Open-Copy([string]$Exe,[string]$Name,[bool]$Native,[scriptblock]$While){
    $env:SIMM_NATIVE_WINDOW=$(if($Native){'1'}else{'0'})
    $endpoint=Join-Path $script:root 'Runtime\cli.json'
    Remove-Item -LiteralPath $endpoint -Force -ErrorAction SilentlyContinue
    $p=Start-Process -FilePath $Exe -PassThru
    $null=$p.Handle
    try{
        $until=(Get-Date).AddSeconds(90)
        while($true){
            if($p.HasExited){throw "$Name closed by itself with $($p.ExitCode)."}
            if((Test-Path $endpoint) -and (Get-Content $endpoint -Raw|ConvertFrom-Json).pid -eq $p.Id){break}
            if((Get-Date) -gt $until){Save-Screen "$Name-stuck";throw "$Name did not open in 90 seconds."}
            Start-Sleep -Milliseconds 500
        }
        Start-Sleep -Seconds 25
        $p.Refresh()
        Write-Host "$Name is open. Window title: $($p.MainWindowTitle)"
        Save-Screen $Name
        $servers=Read-Cli $Exe 'servers'
        $status=Read-Cli $Exe 'status'
        [IO.File]::WriteAllText((Join-Path $OutputPath "$Name-servers.json"),$servers)
        [IO.File]::WriteAllText((Join-Path $OutputPath "$Name-status.json"),$status)
        if($While){& $While $p}
        if($Native){
            if(-not $p.CloseMainWindow()){throw "$Name has no window to close."}
            if(-not $p.WaitForExit(45000)){Save-Screen "$Name-closing";throw "$Name did not close in 45 seconds."}
        }
    }finally{
        if(-not $p.HasExited){& taskkill.exe /PID $p.Id /T /F 2>$null|Out-Null;$null=$p.WaitForExit(15000)}
        $global:LASTEXITCODE=0
    }
    $saved=Join-Path $OutputPath "$Name-data"
    foreach($f in Get-ChildItem -LiteralPath $fixture -Recurse -File){
        $rel=$f.FullName.Substring($fixture.Length+1)
        $to=Join-Path $saved $rel
        New-Item -ItemType Directory -Force -Path (Split-Path $to)|Out-Null
        Copy-Item -LiteralPath (Join-Path $script:root $rel) -Destination $to
    }
    $rows=($servers|ConvertFrom-Json).rows
    if(-not $rows){$rows=($servers|ConvertFrom-Json).servers}
    foreach($r in $rows){Write-Host ("  {0,-34} {1,-16} {2,-12} {3}" -f $r.key,$r.name,$r.state,$r.reason)}
    return ,@($rows)
}
function Test-Rows($Before,$After,[string]$What){
    $gone=@($Before|Where-Object{$k=$_.key;-not ($After|Where-Object{$_.key -eq $k})}|ForEach-Object{$_.name})
    if($gone.Count){throw "${What}: missing from the list: $($gone -join ', ')"}
    foreach($b in $Before){
        $a=$After|Where-Object{$_.key -eq $b.key}|Select-Object -First 1
        if($b.state -eq 'cutover' -and $a.state -ne 'cutover'){throw "${What}: $($b.name) was cut over and is now $($a.state)."}
    }
    $busy=@($After|Where-Object{$_.state -in 'cuttingover','syncing','seeding' -and ($_.live -or $_.bytesPerSecond)}|ForEach-Object{"$($_.name) $($_.state)"})
    if($busy.Count){throw "${What}: started by itself: $($busy -join ', ')"}
    Write-Host "${What}: $(@($After).Count) rows, none lost, nothing started."
}
# Prints what one opening changed in the saved data.
function Show-Changes([string]$From,[string]$To){
    $a=Join-Path $OutputPath "$From-data"
    if($From -eq 'fixture'){$a=$fixture}
    foreach($f in Get-ChildItem -LiteralPath $a -Recurse -File){
        $rel=$f.FullName.Substring([IO.Path]::GetFullPath($a).Length+1)
        $x=@(Get-Content -LiteralPath $f.FullName);$y=@(Get-Content -LiteralPath (Join-Path $OutputPath "$To-data\$rel"))
        $d=@(Compare-Object $x $y)
        if($d.Count){
            Write-Host "$From to ${To}: $rel"
            foreach($l in $d|Select-Object -First 40){$t=[string]$l.InputObject;Write-Host ("    {0} {1}" -f $(if($l.SideIndicator -eq '=>'){'+'}else{'-'}),$t.Substring(0,[Math]::Min(200,$t.Length)).Trim())}
        }
    }
}
try{
    # As on a real server: 3.6.44, the native build, 3.6.44 again, the native build.
    New-Data 'upgrade'
    $a=Open-Copy $old '1-old' $false {
        param($p)
        # The native build must not open beside it.
        $env:SIMM_NATIVE_WINDOW='1'
        $second=Start-Process -FilePath $new -PassThru
        Start-Sleep -Seconds 10
        Save-Screen '1-old-second-copy'
        $recorded=(Get-Content (Join-Path $script:root 'Runtime\cli.json') -Raw|ConvertFrom-Json).pid
        $asking=-not $second.HasExited
        & taskkill.exe /PID $second.Id /T /F 2>$null|Out-Null
        if($recorded -ne $p.Id -or -not $asking){throw "The native build did not refuse to open beside $OldVersion."}
        Write-Host "The native build refused to open beside $OldVersion."
    }
    $b=Open-Copy $new '2-native' $true $null
    Show-Changes 'fixture' '1-old'
    Show-Changes '1-old' '2-native'
    Test-Rows $a $b 'Upgrade'
    $c=Open-Copy $old '3-old-again' $false $null
    Show-Changes '2-native' '3-old-again'
    Test-Rows $b $c 'Going back'
    $d=Open-Copy $new '4-native-again' $true $null
    Test-Rows $c $d 'Upgrade again'
    # The native build is the first to see the data.
    New-Data 'direct'
    $e=Open-Copy $new '5-native-first' $true $null
    Show-Changes 'fixture' '5-native-first'
    Test-Rows $a $e 'First opening'
}finally{
    $env:LOCALAPPDATA=$savedLocal
    $env:SIMM_NATIVE_WINDOW=$savedNative
    Remove-Item -LiteralPath $temp -Recurse -Force -ErrorAction SilentlyContinue
}
