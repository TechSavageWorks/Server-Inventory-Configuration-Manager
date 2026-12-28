//go:build windows

package main

// Atomic Hyper-V controls for the foreground console. No user supplied
// commands, remote hosts, forced stops, uncapped power loops or retries.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type tripObserver struct {
	Name    string
	ID      string
	Adapter string
	MAC     string
	State   string
}
type tripHost struct {
	Pair       accessPair
	Observer   tripObserver
	SourcePath string
	TargetPath string
}

func (h tripHost) key() string {
	h.Observer.State = ""
	return nativeHash([]any{h.Pair.pin(), h.SourcePath, h.TargetPath, h.Observer})
}
func tripPS(ctx context.Context, program string, args any, out any) error {
	b, e := json.Marshal(args)
	if e != nil {
		return e
	}
	defer func() {
		for i := range b {
			b[i] = 0
		}
	}()
	cmd := exec.CommandContext(ctx, powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", program)
	cmd.Stdin = bytes.NewReader(b)
	result, err := cmd.Output()
	// Never return a shell command line, standard input, output or a raw
	// exception. Errors from fixed commands use only reviewed step labels.
	if err != nil || ctx.Err() != nil {
		return errors.New("Windows did not confirm the request")
	}
	var problem struct{ TripError string }
	if json.Unmarshal(result, &problem) != nil {
		return errors.New("invalid Windows result")
	}
	if problem.TripError != "" {
		if len(problem.TripError) > 90 || strings.ContainsAny(problem.TripError, "\r\n") {
			return errors.New("unexpected Windows response")
		}
		return fmt.Errorf("Windows check failed at %s", problem.TripError)
	}
	if json.Unmarshal(result, out) != nil {
		return errors.New("unexpected Windows result")
	}
	return nil
}

const tripPSInput = `
$ErrorActionPreference='Stop'
$ProgressPreference='SilentlyContinue'
$WarningPreference='SilentlyContinue'
[Console]::InputEncoding=New-Object Text.UTF8Encoding($false)
[Console]::OutputEncoding=New-Object Text.UTF8Encoding($false)
$q=[Console]::In.ReadToEnd()|ConvertFrom-Json
`

// Every changing action compares both adapters, both disks, their ACLs and
// both power states again while holding the existing isolation mutex.
// A receiver has only an optical boot option. A damaged DVD cannot fall
// through to an OS carrying the same name and IP as the serving computer.
const tripMachinePS = accessHyperVPrelude + `
$q=[Console]::In.ReadToEnd()|ConvertFrom-Json
$phase='management lock'
$lock=$null
$locked=$false
try{
 $lock=New-Object Threading.Mutex($false,'Global\SIMM-HyperV-ClientAccess')
 $locked=$lock.WaitOne(30000)
 if(!$locked){throw 'busy'}
 $phase='authorized pair'
 $pair=Read-AccessPair
 if($q.before){Confirm-AccessPair $pair $q.before}
 $a=Hyper-V\Get-VM -Id ([guid]$pair.original.vm)
 $b=Hyper-V\Get-VM -Id ([guid]$pair.replacement.vm)
 $o=Hyper-V\Get-VM -Name $q.observer
 $phase='dedicated internal switch'
 $sw=Hyper-V\Get-VMSwitch -Id ([guid]$pair.original.switch)
 $adapters=@(Hyper-V\Get-VMNetworkAdapter -All|Where-Object SwitchId -eq $sw.Id)
 $own=@($adapters|Where-Object IsManagementOs)
 $sources=@(Get-NetAdapter | Where-Object Status -eq 'Up')
 $ip=@(Get-NetIPAddress -AddressFamily IPv4 -IPAddress $q.test)
 if($sw.SwitchType -ne 'Internal' -or $adapters.Count -ne 4 -or $own.Count -ne 1 -or
    $ip.Count -ne 1 -or $ip[0].AddressState -ne 'Preferred' -or $ip[0].PrefixLength -ne $q.prefix -or
    $sources.Count -ne 1 -or $sources[0].InterfaceIndex -ne $ip[0].InterfaceIndex -or
    $sources[0].MacAddress.Replace('-','') -ine $own[0].MacAddress -or
    (Get-NetIPInterface -InterfaceIndex $ip[0].InterfaceIndex | Where-Object Forwarding -eq 'Enabled') -or
    (Get-NetRoute | Where-Object DestinationPrefix -in '0.0.0.0/0','::/0')){throw 'switch'}
 $phase='VM and device membership'
 if($o.Name -ine $q.observer -or $o.Id -in $a.Id,$b.Id -or $o.AutomaticStartAction -ne 'Nothing'){throw 'observer'}
 foreach($v in $a,$b,$o){
  if($v.Generation -ne 2 -or $v.AutomaticCheckpointsEnabled -or $v.NetworkAdapters.Count -ne 1 -or
     $v.NetworkAdapters[0].SwitchId -ne $sw.Id -or !$v.NetworkAdapters[0].Connected -or
     $v.NetworkAdapters[0].DynamicMacAddressEnabled -or $v.HardDrives.Count -ne 1 -or
     $v.AutomaticStartAction -ne 'Nothing' -or $v.DvdDrives.Count -ne 1 -or
     (Hyper-V\Get-VMSnapshot -VM $v)){throw 'membership'}
  if($v.Id -ne $o.Id){
   $fw=Hyper-V\Get-VMFirmware -VM $v
   if($fw.SecureBoot -ne 'On' -or $v.HardDrives[0].ControllerType -ne 'SCSI' -or $v.HardDrives[0].ControllerNumber -ne 0 -or $v.HardDrives[0].ControllerLocation -ne 0){throw 'firmware'}
  }
 }
 $observer=@{Name=$o.Name;ID=[string]$o.Id;Adapter=[string]$o.NetworkAdapters[0].Id;MAC=$o.NetworkAdapters[0].MacAddress;State=[string]$o.State}
 if($q.expected -and ($observer.ID -cne $q.expected.ID -or $observer.Adapter -cne $q.expected.Adapter -or $observer.MAC -cne $q.expected.MAC -or $observer.State -ne $q.expected.State -or $a.HardDrives[0].Path -cne $q.sourcePath -or $b.HardDrives[0].Path -cne $q.targetPath)){throw 'changed'}
 $phase='media scope'
 if($o.DvdDrives[0].Path){throw 'observer DVD'}
 $v=if($q.vm -eq $a.Name){$a}elseif($q.vm -eq $b.Name){$b}elseif($q.vm -eq $o.Name){$o}
 $peer=if($v.Id -eq $a.Id){$b}else{$a}
 if($q.action -eq 'inspect'){
  if($a.DvdDrives[0].Path -or $b.DvdDrives[0].Path){throw 'unexpected media'}
  @{Pair=$pair;Observer=$observer;SourcePath=$a.HardDrives[0].Path;TargetPath=$b.HardDrives[0].Path}|ConvertTo-Json -Compress -Depth 9
  return
 }
 if(!$q.expected -or !$q.before -or !$v -or $peer.DvdDrives[0].Path -or ($v.Id -eq $o.Id -and $b.DvdDrives[0].Path)){throw 'shape'}
 # The VM.DvdDrives collection can be stale briefly after an eject.
 # Observe the approved device directly. Never reissue a media request.
 function Confirm-TripDvd([bool]$loaded,[string]$power){
  $end=[DateTime]::UtcNow.AddSeconds(20)
  do {
   $current=Hyper-V\Get-VM -Id $v.Id
   $dvd=@(Hyper-V\Get-VMDvdDrive -VM $current)
   if($current.State -ne $power -or $dvd.Count -ne 1 -or $dvd[0].Id -cne $v.DvdDrives[0].Id){throw 'drive changed'}
   if($dvd[0].Path -and $dvd[0].Path -cne $q.image){throw 'different image'}
   if($loaded -and $dvd[0].Path -ceq $q.image -and $current.DvdDrives[0].Path -ceq $q.image){return}
   if(!$loaded -and !$dvd[0].Path -and !$current.DvdDrives[0].Path -and $dvd[0].DvdMediaType -eq 'None'){return}
   Start-Sleep -Milliseconds 500
  }while([DateTime]::UtcNow -lt $end)
  throw 'drive readback'
 }
 $phase='exclusive operation'
 switch($q.action){
  'media' {
   if($v.Id -eq $o.Id -or $v.State -ne 'Off' -or $o.State -ne 'Off' -or $peer.State -ne 'Running' -or $v.DvdDrives[0].Path -or !$q.image){throw 'target'}
   $phase='receiver image readback'
   if((Get-FileHash -LiteralPath $q.image -Algorithm SHA256).Hash -ne $q.checksum){throw 'media'}
   $phase='optical-only boot'
   Hyper-V\Set-VMFirmware -VM $v -BootOrder @($v.DvdDrives[0]) -PauseAfterBootFailure On -Confirm:$false
   $fw=Hyper-V\Get-VMFirmware -VM $v
   if($fw.BootOrder.Count -ne 1 -or $fw.PauseAfterBootFailure -ne 'On' -or $fw.BootOrder[0].Device.Id -ne $v.DvdDrives[0].Id -or $fw.SecureBoot -ne 'On'){throw 'unsafe boot order'}
   $phase='mount verified receiver'
   Hyper-V\Set-VMDvdDrive -VMDvdDrive $v.DvdDrives[0] -Path $q.image
   $v=Hyper-V\Get-VM -Id $v.Id
   Confirm-TripDvd $true 'Off'
   Confirm-AccessPair (Read-AccessPair) $q.before
   $phase='start receiver'
   Hyper-V\Start-VM -VM $v -Confirm:$false|Out-Null
  }
  'eject' {
   if($v.Id -eq $o.Id -or $v.State -ne 'Running' -or !$q.image -or $v.DvdDrives[0].Path -cne $q.image){throw 'target'}
   $phase='eject loaded receiver'
   Hyper-V\Set-VMDvdDrive -VMDvdDrive $v.DvdDrives[0] -Path $null
   Confirm-TripDvd $false 'Running'
  }
  'disk' {
   if($v.Id -eq $o.Id -or $v.State -ne 'Off' -or $o.State -ne 'Off' -or $v.DvdDrives[0].Path){throw 'target'}
   $phase='restore disk boot with empty DVD'
   Hyper-V\Set-VMFirmware -VM $v -BootOrder @($v.DvdDrives[0],$v.HardDrives[0]) -PauseAfterBootFailure Off -Confirm:$false
   $fw=Hyper-V\Get-VMFirmware -VM $v
   if($fw.BootOrder.Count -ne 2 -or $fw.BootOrder[0].Device.Id -ne $v.DvdDrives[0].Id -or $fw.PauseAfterBootFailure -ne 'Off' -or $fw.BootOrder[1].Device.Id -ne $v.HardDrives[0].Id -or $fw.SecureBoot -ne 'On'){throw 'firmware'}
  }
  'start' {
   if($v.State -ne 'Off' -or $v.DvdDrives[0].Path){throw 'not offline'}
   if($v.Id -ne $o.Id){
    if($peer.State -ne 'Off' -or $o.State -ne 'Off' -or !((Hyper-V\Get-VMFirmware -VM $v).BootOrder|Where-Object {$_.Device.Id -eq $v.HardDrives[0].Id})){throw 'boot'}
 }elseif(($a.State -eq 'Running') -eq ($b.State -eq 'Running') -or
   ($a.State -ne 'Off' -and $b.State -ne 'Off') -or
   (Hyper-V\Get-VMNetworkAdapterExtendedAcl -VMName $v.Name) -or (Hyper-V\Get-VMNetworkAdapterAcl -VMName $v.Name)){throw 'observer owner or client policy'}
   Confirm-AccessPair (Read-AccessPair) $q.before
   $phase='approved Windows start'
   Hyper-V\Start-VM -VM $v -Confirm:$false|Out-Null
  }
  'stop' {
   if($v.State -ne 'Running' -or $v.DvdDrives[0].Path -or $v.Heartbeat -notlike 'Ok*' -or
     ($v.Id -ne $o.Id -and ($v.Id -ne $a.Id -or $b.State -ne 'Off' -or $o.State -ne 'Off'))){throw 'guest power'}
   $phase='graceful guest shutdown'
   Hyper-V\Stop-VM -VM $v -Confirm:$false -ErrorAction Stop|Out-Null
  }
  default {throw 'unknown action'}
 }
 @{ok=$true}|ConvertTo-Json -Compress
}catch{ @{TripError=$phase}|ConvertTo-Json -Compress }
finally{if($locked){$lock.ReleaseMutex()};if($lock){$lock.Dispose()}}
`

func (t *tripRun) host(action, vm, image, sum string, expected *tripHost) (tripHost, error) {
	p := t.plan
	params := map[string]any{"original": p.Original, "replacement": p.Replacement, "observer": p.Observer, "test": p.TestIP, "prefix": p.Prefix, "vm": vm, "image": image, "checksum": sum, "action": action}
	if expected != nil {
		params["before"], params["expected"] = expected.Pair, expected.Observer
		params["sourcePath"], params["targetPath"] = expected.SourcePath, expected.TargetPath
	}
	var result struct {
		tripHost
		OK bool
	}
	ctx, cancel := context.WithTimeout(t.ctx, 5*time.Minute)
	defer cancel()
	if err := tripPS(ctx, tripMachinePS, params, &result); err != nil {
		return tripHost{}, err
	}
	h := result.tripHost
	if action == "inspect" {
		if !h.Pair.valid(t.choice()) || h.Observer.ID == "" || !strings.EqualFold(h.Observer.Name, p.Observer) || accessMAC(h.Observer.MAC) == "" ||
			h.SourcePath == "" || h.TargetPath == "" || strings.EqualFold(h.SourcePath, h.TargetPath) || t.hardware != "" && t.hardware != h.key() {
			return h, errAccessDrift
		}
	} else if !result.OK {
		return h, errors.New("Hyper-V did not confirm the operation")
	}
	return h, nil
}

func (t *tripRun) machine() (tripHost, error) { return t.host("inspect", "", "", "", nil) }

func (t *tripRun) device(tag, op, name, iso, digest string, h tripHost) error {
	if t.hardware == "" || h.key() != t.hardware {
		return errAccessDrift
	}
	if err := t.intent(tag, map[string]any{"action": op, "vm": name, "before": nativeHash(h), "disc": digest}); err != nil {
		return err
	}
	_, err := t.host(op, name, iso, digest, &h)
	if err != nil {
		return fmt.Errorf("%s: %w", tag, err)
	}
	return t.mark(tag+"-issued", name)
}

func (t *tripRun) pair() (accessPair, error) {
	ctx, cancel := context.WithTimeout(t.ctx, 90*time.Second)
	defer cancel()
	v, e := hyperVClientAccess(ctx, accessRequest{Original: t.plan.Original, Replacement: t.plan.Replacement})
	if e != nil {
		return v, e
	}
	if v.pin() != t.initial.Pair.pin() {
		return v, errAccessDrift
	}
	return v, nil
}
