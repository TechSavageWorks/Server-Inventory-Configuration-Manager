//go:build windows

package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Exercise the actual provider's mutex in a second PowerShell runspace.
// The fixture has no Hyper-V commands and never touches the machine lock.
func TestHyperVReadWaitsWithoutQueuingAnAccessChange(t *testing.T) {
	const acquire = "$lock.WaitOne($wait)"
	if strings.Count(accessHyperVScript, acquire) != 1 || strings.Count(accessHyperVScript, "$wait=30000") != 1 {
		t.Fatal("expected a single bounded acquisition")
	}
	fixture := strings.NewReplacer(
		`Hyper-V\`, "Fixture-",
		`'Global\SIMM-HyperV-ClientAccess'`, "$name",
		"[Console]::In.ReadToEnd()|ConvertFrom-Json", "$request",
		"$wait=0", "[void]$ready.Set(); $wait=0",
		"$seen=Read-AccessPair", "$seen=@{host=$hostState.Value}; [void]$observations.Add($seen.host)",
	).Replace(accessHyperVScript)
	if strings.Contains(fixture, `Hyper-V\`) || strings.Contains(fixture, `Global\`) {
		t.Fatal("access test must be isolated")
	}
	script := `
$ErrorActionPreference='Stop'
$body=@'
param($name,$request,$ready,$observations,$hostState)
` + fixture + `
'@
function Test-LockCase($mode){
 $name='SIMM-Test-'+[guid]::NewGuid().ToString()
 $owner=New-Object Threading.Mutex($true,$name)
 $held=$true
 $ready=New-Object Threading.ManualResetEvent($false)
 $reads=[Collections.ArrayList]::Synchronized((New-Object Collections.ArrayList))
 $current=[hashtable]::Synchronized(@{Value='old'})
 $ps=[PowerShell]::Create()
 try{
  $request=@{original='A';replacement='B'}
  $src=$body
  if($mode -in 'write','abandoned-write'){$request.before=@{};$request.after=@{}}
  if($mode -like 'abandoned-*'){
   # A terminated process could have left the adapters half changed.
   # End a dedicated thread while it still holds this private mutex.
   $owner.ReleaseMutex()
   $held=$false
   $worker=[RunspaceFactory]::CreateRunspace()
   $orphan=[PowerShell]::Create()
   try{
    $worker.ThreadOptions='UseNewThread'
    $worker.Open()
    $orphan.Runspace=$worker
    [void]$orphan.AddScript('param($m) $m.WaitOne(0)').AddArgument($owner)
    $got=@($orphan.Invoke())
    if($orphan.HadErrors -or $got.Count -ne 1 -or !$got[0]){throw 'failed to acquire fixture mutex'}
   }finally{$orphan.Dispose();$worker.Dispose()}
  }
  if($mode -eq 'timeout'){$src=$src.Replace('$wait=30000','$wait=100')}
  [void]$ps.AddScript($src).AddArgument($name).AddArgument($request).AddArgument($ready).AddArgument($reads).AddArgument($current)
  $op=$ps.BeginInvoke()
  if(!$ready.WaitOne(10000)){throw 'worker did not start'}
  if($mode -eq 'read'){
   if($op.AsyncWaitHandle.WaitOne(400) -or $reads.Count){throw 'read failed early or ran without the lock'}
   $current.Value='fresh'
   $owner.ReleaseMutex()
   $held=$false
  }
  if(!$op.AsyncWaitHandle.WaitOne(5000)){throw 'busy operation queued or timed out too late'}
  $out=@($ps.EndInvoke($op))
  if($ps.HadErrors -or $out.Count -ne 1){throw 'invalid provider response'}
  $answer=$out[0]|ConvertFrom-Json
  if($mode -eq 'read'){
   if($answer.error -or $answer.pair.host -ne 'fresh' -or $reads.Count -ne 1 -or $reads[0] -ne 'fresh'){throw 'did not observe a fresh pair exactly once'}
  }elseif($mode -like 'abandoned-*'){
   if($answer.error -ne 'changed' -or $answer.pair -or $reads.Count){throw 'abandoned lock did not stop the operation'}
   if(!$owner.WaitOne(0)){throw 'provider kept the abandoned lock'}
   $held=$true
  }elseif($answer.error -ne 'busy' -or $answer.pair -or $reads.Count){throw 'unexpected access while busy'}
 }finally{
  if($held){$owner.ReleaseMutex()}
  $ps.Dispose();$ready.Dispose();$owner.Dispose()
 }
}
Test-LockCase 'read'
Test-LockCase 'write'
Test-LockCase 'timeout'
Test-LockCase 'abandoned-read'
Test-LockCase 'abandoned-write'
'ok'
`
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("Hyper-V lock readback: %v %.600s", err, out)
	}
}
