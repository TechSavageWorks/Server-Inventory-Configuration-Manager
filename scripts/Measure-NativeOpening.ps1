# Measures how long Plan settings takes to show in the real native window: with
# real mouse presses, once while a program reads the window through UI
# Automation and once without one. It only measures; it checks nothing.
param([Parameter(Mandatory)][string]$ExecutablePath,[Parameter(Mandatory)][string]$OutFolder,[ValidateSet('','read','quiet')][string]$Phase='')
$ErrorActionPreference='Stop'
$null=New-Item -ItemType Directory -Force $OutFolder
$OutFolder=(Resolve-Path $OutFolder).Path
$env:LOCALAPPDATA=Join-Path $OutFolder 'LocalAppData'
$null=New-Item -ItemType Directory -Force $env:LOCALAPPDATA
$env:SIMM_NATIVE_WINDOW='1'
$env:SIMM_NATIVE_TRACE=Join-Path $OutFolder 'trace.txt'
if(-not $Phase){
 if(Get-Command Set-DisplayResolution -ErrorAction SilentlyContinue){Set-DisplayResolution -Width 1920 -Height 1080 -Force}
 # Each phase is its own process, so the second runs with no program reading the window.
 $me=$MyInvocation.MyCommand.Path;$failed=$false
 foreach($step in 'read','quiet'){powershell.exe -NoLogo -NoProfile -File $me -ExecutablePath $ExecutablePath -OutFolder $OutFolder -Phase $step;if($LASTEXITCODE){$failed=$true;break}}
 $id=Join-Path $OutFolder 'app.txt';if(Test-Path $id){Stop-Process -Id ([int](Get-Content $id)) -Force -ErrorAction SilentlyContinue}
 '--- the times the window wrote itself ---'
 if(Test-Path $env:SIMM_NATIVE_TRACE){Get-Content $env:SIMM_NATIVE_TRACE}
 if($failed){exit 1}
 exit 0
}
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes,System.Drawing
Add-Type -ReferencedAssemblies System.Drawing @'
using System;using System.Collections.Generic;using System.Diagnostics;using System.Drawing;using System.Runtime.InteropServices;
public static class Screen1 {
 [DllImport("user32.dll")] static extern bool SetCursorPos(int x,int y);
 [DllImport("user32.dll")] static extern void mouse_event(uint f,uint x,uint y,uint d,IntPtr e);
 [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
 public static void Click(int x,int y){SetCursorPos(x,y);System.Threading.Thread.Sleep(300);mouse_event(2,0,0,0,IntPtr.Zero);System.Threading.Thread.Sleep(40);mouse_event(4,0,0,0,IntPtr.Zero);}
 // Changes of a strip of the screen after a click, in milliseconds.
 public static string Watch(int x,int y,Rectangle strip,int ms){
  var at=new List<string>();int last;
  using(var b=new Bitmap(strip.Width,strip.Height)) using(var g=Graphics.FromImage(b)){
   g.CopyFromScreen(strip.Location,Point.Empty,strip.Size);last=Sum(b);
   Click(x,y);var w=Stopwatch.StartNew();int n=0;
   while(w.ElapsedMilliseconds<ms){g.CopyFromScreen(strip.Location,Point.Empty,strip.Size);n++;int s=Sum(b);if(s!=last){at.Add(w.ElapsedMilliseconds.ToString());last=s;}System.Threading.Thread.Sleep(1);}
   return "changes at "+string.Join(", ",at)+" ms ("+n+" looks)";}
 }
 static int Sum(Bitmap b){int h=17;for(int y=0;y<b.Height;y+=3)for(int x=0;x<b.Width;x+=5)h=h*31+b.GetPixel(x,y).ToArgb();return h;}
}
'@
$null=[Screen1]::SetProcessDPIAware()
if($Phase -eq 'quiet'){
 Start-Sleep 3
 $at=Get-Content (Join-Path $OutFolder 'places.json') -Raw|ConvertFrom-Json
 $strip=New-Object Drawing.Rectangle $at.strip[0],$at.strip[1],$at.strip[2],$at.strip[3]
 for($i=1;$i -le 4;$i++){
  "no program reads the window, opening ${i}: "+[Screen1]::Watch($at.open[0],$at.open[1],$strip,1500)
  '  closing: '+[Screen1]::Watch($at.close[0],$at.close[1],$strip,1000)
  Start-Sleep 1
 }
 exit 0
}
$ui=[Windows.Automation.AutomationElement]
function Named($name){$root.FindFirst('Descendants',(New-Object Windows.Automation.PropertyCondition($ui::NameProperty,$name)))}
function Middle($name){
 $end=(Get-Date).AddSeconds(30)
 while((Get-Date) -lt $end){$e=Named $name;if($e){$r=$e.Current.BoundingRectangle;return @([int]($r.X+$r.Width/2),[int]($r.Y+$r.Height/2))};Start-Sleep -Milliseconds 300}
 $names=@($root.FindAll('Descendants',[Windows.Automation.Condition]::TrueCondition)|ForEach-Object{$_.Current.Name}|Where-Object{$_}|Select-Object -First 80)
 throw "'$name' does not show. Shown: $($names -join ' | ')"
}
$set=Join-Path $env:LOCALAPPDATA 'Server Inventory Configuration Manager\Settings'
$null=New-Item -ItemType Directory -Force $set
Set-Content (Join-Path $set 'interface.json') '{"schema":1,"confirmStyle":"tick","timeFormat":"12","theme":"light","motion":"on"}' -Encoding ASCII
# A paused plan of fictional servers, so Plan settings has something to show.
$vms=Join-Path $env:LOCALAPPDATA 'Server Inventory Configuration Manager\VMware'
$null=New-Item -ItemType Directory -Force $vms
$list=1..6|ForEach-Object{'{"id":"vm-'+$_+'","name":"SAMPLE-APP'+$_+'","wave":'+[Math]::Ceiling($_/3)+',"state":"pending","seeded":false,"rounds":0,"failures":0}'}
Set-Content (Join-Path $vms 'migration-plans.json') ('[{"id":"plan-1","name":"Sample plan","server":"vcenter.example.com","created":"2026-12-01T12:00:00Z","paused":true,"settings":{},"vms":['+($list -join ',')+']}]') -Encoding ASCII
$app=Start-Process $ExecutablePath -PassThru
$app.Id|Set-Content (Join-Path $OutFolder 'app.txt')
try{
 $end=(Get-Date).AddSeconds(90);$root=$null
 $class=New-Object Windows.Automation.PropertyCondition($ui::ClassNameProperty,'ServerInventoryMigrationManagerNativeWindow')
 while(-not $root -and (Get-Date) -lt $end){Start-Sleep -Milliseconds 500;$root=$ui::RootElement.FindFirst('Children',$class)}
 if(-not $root){throw 'The native window did not open.'}
 Start-Sleep 8
 $p=Middle 'Build & Move';[Screen1]::Click($p[0],$p[1]);Start-Sleep 2
 $p=Middle 'Jobs';[Screen1]::Click($p[0],$p[1]);Start-Sleep 3
 $open=Middle 'Plan settings'
 $w=$root.Current.BoundingRectangle
 $strip=New-Object Drawing.Rectangle ([int]($w.Right-700)),([int]($w.Top+$w.Height/2)),600,120
 for($i=1;$i -le 4;$i++){
  "read through UI Automation, opening ${i}: "+[Screen1]::Watch($open[0],$open[1],$strip,1500)
  $null=$root.FindAll('Descendants',[Windows.Automation.Condition]::TrueCondition).Count
  $x=Middle 'Close';"  closing: "+[Screen1]::Watch($x[0],$x[1],$strip,1000)
  Start-Sleep 1
 }
 @{open=$open;close=$x;strip=@($strip.X,$strip.Y,$strip.Width,$strip.Height)}|ConvertTo-Json|Set-Content (Join-Path $OutFolder 'places.json')
}catch{
 $b=New-Object Drawing.Bitmap 1024,768;[Drawing.Graphics]::FromImage($b).CopyFromScreen(0,0,0,0,$b.Size);$b.Save((Join-Path $OutFolder 'screen.png'))
 throw
}
