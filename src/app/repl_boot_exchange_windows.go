//go:build windows

package main

import (
	"context"
	"errors"
)

// Private bridge between the console and the two VMs. The public API has
// no operation for writing arbitrary Hyper-V properties or network data.
type bootExchange struct {
	Pair        accessPair `json:"before"`
	Original    string     `json:"original"`
	Replacement string     `json:"replacement"`
	Role        string     `json:"role"`
	Action      string     `json:"action"`
	Tag         string     `json:"tag"`
	Ready       string     `json:"ready"`
	Answer      string     `json:"answer"`
}

type bootReply struct {
	OK     bool   `json:"ok"`
	Ready  string `json:"ready"`
	Answer string `json:"answer"`
	Note   string `json:"note"`
}

type bootBridge func(context.Context, bootExchange) (bootReply, error)

var errBootExchange = errors.New("check that Hyper-V Data Exchange is enabled on both VMs, or use manual network setup")

func (a *application) bootBridge() bootBridge {
	if a.reverse.boot != nil {
		return a.reverse.boot
	}
	return hyperVBootExchange
}

func bootRequest(p accessPair, action string, b *bootAttempt, ready string) bootExchange {
	q := bootExchange{Pair: p, Original: p.Original.Name, Replacement: p.Replacement.Name, Action: action, Ready: ready}
	if b != nil {
		q.Role = b.Grant.role()
		q.Tag = b.Grant.Tag
		q.Answer = b.Permit
	}
	return q
}

func hyperVBootExchange(ctx context.Context, q bootExchange) (bootReply, error) {
	var r bootReply
	if !q.Pair.valid(accessChoice{Original: q.Original, Replacement: q.Replacement}) || !accessName(q.Original) || !accessName(q.Replacement) {
		return r, errAccessDrift
	}
	if q.Action != "probe" {
		if !recoveryDigest(q.Tag) || q.Role != accessOriginal && q.Role != accessReplacement {
			return r, errBootExchange
		}
		switch q.Action {
		case "read":
		case "answer":
			if !q.Pair.permits(q.Role) || q.Ready == "" || q.Answer == "" {
				return r, errAccessPower
			}
		case "retire":
			if q.Answer == "" {
				return r, errBootExchange
			}
		default:
			return r, errBootExchange
		}
	}
	if bootCall(ctx, bootExchangeScript, q, &r) != nil || !r.OK {
		return bootReply{}, errBootExchange
	}
	return r, nil
}

// Re-read both adapters, disk identities, power states and the entire
// client policy under the same host mutex used by access changes. Add
// only a fresh item and remove only our own exact answer.
const bootExchangeScript = accessHyperVPrelude + `
$locked=$false
$lock=$null
$ns='root\virtualization\v2'
function Read-StartupItem($list,$name){
 if(!$name){$name=$key}
 $found=$null
 foreach($s in $list){
  if(!$s){continue}
  $xml=New-Object System.Xml.XmlDocument
  $xml.XmlResolver=$null
  $xml.LoadXml($s)
  $entry=$xml.SelectSingleNode("/INSTANCE/PROPERTY[@NAME='Name']/VALUE")
  if(!$entry -or $entry.InnerText -ine $name){continue}
  if($null -ne $found -or $entry.InnerText -cne $name){throw 'ambiguous'}
  $found=[string]($xml.SelectSingleNode("/INSTANCE/PROPERTY[@NAME='Data']/VALUE").InnerText)
  if(!$found -or $found.Length -gt 160){throw 'invalid data'}
 }
 return [string]$found
}
function Read-StartupLink {
 $vm=@(Get-WmiObject -Namespace $ns -Class Msvm_ComputerSystem -Filter ("Name='"+$id+"'"))
 if($vm.Count -ne 1){throw 'machine'}
 # A stopped VM has no live guest channel. Its current host settings
 # can still contain our outstanding reply. Never read a challenge from
 # a saved configuration and never authorize a write while powered off.
 if($pair.($q.role).power -eq 'Off'){
  if($q.action -notin 'read','retire'){throw 'power'}
  $cfg=@($vm[0].GetRelated('Msvm_VirtualSystemSettingData')|Where-Object {
   $_.VirtualSystemType -ceq 'Microsoft:Hyper-V:System:Realized' -and $_.VirtualSystemIdentifier -eq $id
  })
  if($cfg.Count -ne 1){throw 'configuration'}
  $stored=@($cfg[0].GetRelated('Msvm_KvpExchangeComponentSettingData'))
  if($stored.Count -ne 1){throw 'settings'}
  return @{vm=$vm[0];ready='';note='';answer=Read-StartupItem $stored[0].HostExchangeItems}
 }
 $component=@($vm[0].GetRelated('Msvm_KvpExchangeComponent'))
 if($component.Count -ne 1){throw 'component'}
 $settings=@($component[0].GetRelated('Msvm_KvpExchangeComponentSettingData'))
 if($settings.Count -ne 1){throw 'settings'}
 # Rule 318: the guest's sealed refusal note, shown as text only.
 return @{vm=$vm[0];ready=Read-StartupItem $component[0].GuestExchangeItems;note=Read-StartupItem $component[0].GuestExchangeItems ($key+'-note');answer=Read-StartupItem $settings[0].HostExchangeItems}
}
try{
 $q=[Console]::In.ReadToEnd()|ConvertFrom-Json
 $lock=New-Object Threading.Mutex($false,'Global\SIMM-HyperV-ClientAccess')
 try{$locked=$lock.WaitOne(0)}catch [Threading.AbandonedMutexException]{$locked=$true}
 if(!$locked){throw 'busy'}
 $pair=Read-AccessPair
 Confirm-AccessPair $pair $q.before
 if($q.action -eq 'probe'){
  foreach($node in @($pair.original,$pair.replacement)){
   $svc=@(Hyper-V\Get-VMIntegrationService -VM (Hyper-V\Get-VM -Id ([guid]$node.vm))|Where-Object {$_.Id.ToString().EndsWith('\2A34B1C2-FD73-4043-8A5B-DD2159BC743F',[StringComparison]::OrdinalIgnoreCase)})
   if($svc.Count -ne 1 -or !$svc[0].Enabled){throw 'disabled'}
  }
  @{ok=$true}|ConvertTo-Json -Compress
  return
 }
 if($q.tag -cnotmatch '^[a-f0-9]{64}$' -or $q.role -notin 'original','replacement'){throw 'scope'}
 $key='SIMM-Startup-'+$q.tag
 $id=([guid]$pair.($q.role).vm).ToString('D')
 $link=Read-StartupLink
 if($q.action -eq 'answer' -or $q.action -eq 'retire'){
  if($q.answer -cnotmatch '^\d{10}/[a-f0-9]{64}$'){throw 'response'}
  if($q.action -eq 'answer'){
   if($link.answer -or $link.ready -cne $q.ready -or $q.ready -cnotmatch '^\d{13}/[a-f0-9]{64}/[a-f0-9]{64}$'){throw 'challenge'}
  }elseif($link.answer -and $link.answer -cne $q.answer){throw 'changed'}
  if($q.action -eq 'answer' -or $link.answer){
   $service=Get-WmiObject -Namespace $ns -Class Msvm_VirtualSystemManagementService
   $item=([wmiclass]('\\.\'+$ns+':Msvm_KvpExchangeDataItem')).CreateInstance()
   $item.Name=$key
   $item.Data=$q.answer
   $item.Source=0
   $data=[string[]]@($item.PSBase.GetText(1))
   Confirm-AccessPair (Read-AccessPair) $q.before
   $last=Read-StartupLink
   if($last.answer -cne $link.answer){throw 'changed'}
   if($q.action -eq 'answer'){
    if($last.ready -cne $q.ready){throw 'changed'}
    $rv=$service.AddKvpItems($last.vm,$data)
    $want=$q.answer
   }else{
    $rv=$service.RemoveKvpItems($last.vm,$data)
    $want=''
   }
   if($rv.ReturnValue -notin 0,4096){throw 'write'}
   for($i=0;$i -lt 12;$i++){
    $link=Read-StartupLink
    if($link.answer -ceq $want){break}
    Start-Sleep -Milliseconds 300
   }
   if($link.answer -cne $want){throw 'check'}
  }
 }
 @{ok=$true;ready=$link.ready;answer=$link.answer;note=$link.note}|ConvertTo-Json -Compress
}finally{
 if($locked){$lock.ReleaseMutex()}
 if($lock){$lock.Dispose()}
}
`
