//go:build windows

package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestTripDVDReadbackCatchesStaleCollection(t *testing.T) {
	const begin = " function Confirm-TripDvd("
	const end = " $phase='exclusive operation'"
	i, j := strings.Index(tripMachinePS, begin), strings.Index(tripMachinePS, end)
	if i < 0 || i >= j || strings.Count(tripMachinePS, "Set-VMDvdDrive") != 2 {
		t.Fatal("unexpected optical controls")
	}
	observer := tripMachinePS[i:j]
	if strings.Contains(observer, "Set-") || strings.Contains(observer, "Start-VM") {
		t.Fatal("observation must never issue another action")
	}
	observer = strings.ReplaceAll(observer, `Hyper-V\Get-VMDvdDrive`, "Get-SampleDvd")
	observer = strings.ReplaceAll(observer, `Hyper-V\Get-VM`, "Get-SampleVm")
	check := `
 $ErrorActionPreference='Stop'
 $q=@{image='review.iso'}
 $v=@{Id='machine';DvdDrives=@(@{Id='drive'})}
 function Get-SampleVm($Id){
  $script:n++
  $before=($script:n -lt 2)
  $path=if($script:loaded -ne $before){$q.image}else{''}
  return @{Id=$Id;State=$script:power;DvdDrives=@(@{Id='drive';Path=$path})}
 }
 function Get-SampleDvd($VM){
  $path=if($script:other){'other.iso'}elseif($script:loaded){$q.image}else{''}
  return @{Id='drive';Path=$path;DvdMediaType=if($path){'ISO'}else{'None'}}
 }
` + observer + `
 $script:other=$false
 foreach($flag in $true,$false){
  $script:n=0
  $script:loaded=$flag
  $script:power=if($flag){'Off'}else{'Running'}
  Confirm-TripDvd $flag $script:power
  if($script:n -ne 2){throw 'should read a second time'}
 }
 $script:n=0
 $script:other=$true
 try{Confirm-TripDvd $false 'Running';throw 'foreign media accepted'}catch{if($_.Exception.Message -ne 'different image' -or $script:n -ne 1){throw}}
 'ok'
`
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	b, e := exec.CommandContext(ctx, powershellPath(), "-NoProfile", "-NonInteractive", "-Command", check).CombinedOutput()
	if e != nil || strings.TrimSpace(string(b)) != "ok" {
		t.Fatalf("%v %s", e, b)
	}
}
