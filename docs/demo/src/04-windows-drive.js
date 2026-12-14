/* Fictional Windows guests. The browser demo never contacts the cluster or a
   Target Service. Drive sizes are shared with the live file job in this tab. */
(function(){
'use strict';
var X=window.__DEMO_INTERNAL__, ok=X.ok, bad=X.bad, G=1073741824, M=1048576;
var cluster='hc3.example.com', guest='tg-app03', vm='APP03-NEW', vmId='76cd9fa2-7958-4cfe-87ce-07b5d1791f93';
var inline=cluster, review=null, activity=null;
function disk(letter,number,size,limit,used,label){
 var system=letter==='C',start=(system?277:1)*M;
 return {letter:letter,number:number,start:start,bytes:size*G,used:Math.round(used*G),label:label,
         direct:(system?size:limit)*G,limit:limit*G,capacity:start+(limit+(system?1:0))*G+M};
}
var here=[disk('C',0,500,600,80,''),disk('X',1,600,700,0,'Data'),disk('Y',2,4096,4096,0,'Archive'),
          disk('D',4,500,600,368.7,'Files'),disk('E',5,250,300,142,'Images')];
var paired=[disk('C',0,500,600,80,''),disk('X',1,600,700,0,'Data')];
// The data disk illustrates the same VM and disk with two slightly
// different byte counts. Its supported maximum ends below both limits.
paired[1].hostBytes=paired[1].capacity-401*1024;
function hostSize(d){return d.hostBytes||d.capacity;}
function drives(t){return t===guest?paired:here;}
function targets(){
 return [{id:'_local',name:X.COMPUTER+' (this computer)'}].concat(X.REPL.targets.map(function(t){return {id:t.id,name:t.name||t.address};}));
}
function inventories(){
 return [X.VM.inventory].concat(X.VM.others.map(function(c){return c.inventory;})).filter(function(i){
  return i&&i.serverType==='Scale HyperCore'&&i.server.toLowerCase()===cluster;
 });
}
function options(){
 return ok({targets:targets(),servers:inline||inventories().length?[cluster]:[],inline:inline,activity:activity});
}
function facts(t,d){
 var system=d.letter==='C',part=system?3:1;
 var parts=system?[{number:1,offset:M,bytes:260*M},{number:2,offset:261*M,bytes:16*M}]:[];
 parts.push({letter:d.letter,number:part,offset:d.start,bytes:d.bytes});
 if(system){parts.push({number:4,kind:'recovery',offset:d.start+d.direct,bytes:G});}
 return {computer:t===guest?vm:X.COMPUTER,letter:d.letter,letters:drives(t).map(function(v){return v.letter;}),
  bytes:d.bytes,volumeBytes:d.bytes,freeBytes:d.bytes-d.used,diskBytes:d.capacity,part:part,disk:d.number,style:'GPT',parts:parts,sizeMax:d.direct,
  system:system,recovery:system?4:0,layout:[t,d.letter,d.bytes,d.capacity,d.direct].join('/')};
}
X.demoDestinations=function(t){
 return drives(t).map(function(d){return {path:d.letter+':\\',label:d.label,fileSystem:'NTFS',
  usedBytes:d.used,totalBytes:d.bytes,why:d.letter==='C'?'holds Windows and the copy of the server':''};});
};
X.demoScaleGuest=function(host,m){
 if(host.toLowerCase()!==cluster||m.name!=='BR-APP01'){return;}
 m.id=vmId;m.name=vm;m.guestOs='Microsoft Windows Server 2025 (64-bit)';
 m.disks=paired.map(function(d){return Object.assign({},m.disks[0],{label:'Hard disk '+(d.number+1),unit:d.number,bootCandidate:!d.number,capacityBytes:hostSize(d)});});
};
function apply(q){
 var r=review;
 if(!r||q.id!==r.id||r.until<Date.now()||!q.confirm||(r.plan.recoveryBytes&&!q.backup)){
  return bad('Review the drive and confirm any required backup.');
 }
 review=null;
 var p=r.plan,d=r.disk,t=r.target;
 if(X.demoCopyActive(t)||facts(t,d).layout!==p.facts.layout){return bad('Wait for any copy to finish and review the drive again.');}
 activity={id:r.id,target:t,job:p.job,running:true,steps:['Demo only. The changes last until you reload this page.']};
 setTimeout(function(){
  var steps=activity.steps;
  if(p.scale){steps.push('Verified and retained the simulated Scale snapshot of '+vm+'.');}
  if(p.diskBytes>d.capacity){d.hostBytes=p.diskBytes;steps.push('Expanded the virtual disk and rescanned Windows.');}
  d.capacity=p.diskBytes;d.limit=d.capacity-d.start-M-(p.facts.system?G:0);
  if(p.recoveryBytes){
   steps.push('Backed up Windows Recovery and verified the replacement before removing the original.');
   d.direct=d.limit;
  }else if(!p.facts.system){d.direct=d.limit;}
  d.bytes=p.bytes;
  inventories().forEach(function(i){
   var m=i.vms.find(function(v){return v.id===vmId;});
   if(t===guest&&m){m.disks[d.number].capacityBytes=hostSize(d);X.S.vmware.inventorySerial++;}
  });
  X.demoDriveUpdated(t,d.letter,d.bytes);
  steps.push('Verified '+d.letter+': on '+p.facts.computer+'.');
  activity.after=facts(t,d);activity.running=false;activity.success=true;
 },1100);
 return ok({id:r.id});
}
X.on('/api/drive-expansion',function(req){
 var q=req.data||{},action=q.action;
 if(action==='options'){return options();}
 if(action==='status'){return activity&&activity.id===q.id?ok({activity:activity}):bad('No matching operation in this demo.');}
 if(activity&&activity.running){return bad('Wait for the current drive operation to finish.');}
 if(action==='apply'){return apply(q);}
 review=null;
 if(action==='forget'){inline='';return options();}
 if(action==='connect'){
  if(String(q.server).toLowerCase()!==cluster){return bad('Use hc3.example.com with fictional credentials in this demo.');}
  inline=cluster;return options();
 }
 var t=q.target;
 if(!targets().some(function(target){return target.id===t;})||![guest,'_local','tg-hv01'].includes(t)){
  return bad('Choose the demo computer or the paired APP03-NEW target.');
 }
 var d=drives(t).find(function(v){return v.letter===(q.letter||'C');});
 if(!d){return bad('This drive is unavailable on the selected Windows target.');}
 var f=facts(t,d),available=d.limit>d.bytes?d.limit:0;
 var view={facts:f,available:available,recoveryBytes:f.system?G:0};
 if(action==='read'){return ok(view);}
 var scale;
 if(q.server||q.vmId||action==='match'){
  if(t!==guest||q.server!==cluster||(!inline&&!inventories().length)||(q.vmId&&q.vmId!==vmId)){
   return bad('No unique guest match. In this demo APP03-NEW runs on hc3.example.com. HV01 can use Windows only.');
  }
  scale={vm:vm,vmId:vmId,id:'90ea9a3e-9080-4bf0-b066-b1a8ce02e4c'+d.number,capacity:hostSize(d),match:'virtual disk serial number'};
  var delta=scale.capacity-f.diskBytes;
  if(action==='match'){
   view.scale=scale;view.comparison={state:delta?'aligned':'exact',difference:delta};
   return ok(view);
  }
 }
 if(action!=='review'){return bad('Unknown drive operation.');}
 if(X.demoCopyActive(t)){return bad('Wait for the file copy to finish before reviewing changes.');}
 var bytes=q.useFree?available:q.bytes;
 if(!Number.isSafeInteger(bytes)||bytes<=d.bytes){return bad('Choose a size larger than the current drive.');}
 var recovery=f.system&&bytes>d.direct?G:0;
 var need=d.start+bytes+M;
 if(recovery){need=d.start+Math.max(bytes,d.direct+G)+G+M;}
 if(need>d.capacity&&!scale){return bad('Connect to Scale or enlarge the virtual disk first, then rescan.');}
 if(bytes>=16*1024*G||(scale&&need>16000000000000)){return bad('The requested size exceeds the supported capacity.');}
 var plan={facts:f,job:q.job,scale:scale,server:q.server,bytes:bytes,diskBytes:Math.max(need,d.capacity),recoveryBytes:recovery};
 review={id:X.uuid(),until:Date.now()+300000,plan:plan,disk:d,target:t};
 return ok({plan:plan,id:review.id});
});
})();
