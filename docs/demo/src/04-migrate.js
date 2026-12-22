/* Migration plans, All jobs and servers, Replicate servers, Start VMs from
   copies, fix-ups after cutover, Roll back and the VM console. */
(function(){
'use strict';
var X=window.__DEMO_INTERNAL__,D=X.D,S=X.S,V=S.vmware,VM=X.VM,on=X.on,ok=X.ok,bad=X.bad,J=X.J,clone=X.clone,now=X.now,iso=X.iso,stamp=X.stamp,hhmmss=X.hhmmss,rnd=X.rnd,GB=X.GB,uuid=X.uuid,vlog=X.vlog;
var tickers=X.tickers;
var MIN=60000;
function T(t){return t?iso(t):undefined;}
function vddkOn(){return true;}
window.__demoVddk=function(){return vddkOn();};

/* ---------- migration plans ---------- */
var PLANS=[];X.PLANS=PLANS;var planSeq=1;
var defaultSettings={startAt:iso(now()-3*3600000),syncMinutes:15,concurrency:2,throttle:{limitMbps:0,businessMbps:400,businessStart:8,businessEnd:18},copyRoot:'C:\\ClusterStorage\\Volume1\\Hyper-V\\Copies',vmFolder:'C:\\ClusterStorage\\Volume1\\Hyper-V',keepMac:false,startVms:true,cluster:true,quiesce:true,testSwitch:'',disconnectSource:true,fixUp:true,ejectMedia:true};
function invVM(id){return X.findVM(id)||{};}
function newVM(id,o){var src=invVM(id);return Object.assign({id:id,name:src.name||id,wave:0,state:'waiting',seeded:false,rounds:0,failures:0,copyFolder:defaultSettings.copyRoot+'\\'+(src.name||id),disks:[]},o||{});}
function throttleText(t){if(!t||(!t.limitMbps&&!t.businessMbps)){return 'no limit';}return (t.limitMbps?t.limitMbps+' Mbps':'no limit')+(t.businessMbps?', '+t.businessMbps+' Mbps '+String(t.businessStart).padStart(2,'0')+':00 to '+String(t.businessEnd).padStart(2,'0')+':00 on weekdays':'');}
function oldVMDone(at,n){n=n||'PRINT01';return {checked:iso(at),name:'MIGRATED - DO NOT POWER ON - '+n,powerState:'poweredOff',lines:[{text:'The old VM is powered off and called MIGRATED - DO NOT POWER ON - '+n+'.'},{text:'Its network adapters are set to not connect.'}]};}
function seedPlans(){
 var t=now();
 var p={id:'p'+(planSeq++),name:'Head Office',server:'vcenter.example.com',created:iso(t-26*3600000),paused:false,settings:clone(defaultSettings),vms:[
  newVM('vm-1009',{wave:1,state:'done',seeded:true,rounds:9,lastSync:iso(t-20*3600000),lastEnded:iso(t-20*3600000),lastMode:'changed',lastVia:'vddk',lastRead:GB(1.2),lastWritten:GB(1.2),lastTracked:GB(1.2),lastSeconds:41,testedAt:iso(t-22*3600000),hyperVId:'6f1c7a3e-1b2c-4d5e-8f90-0a1b2c3d4e51',cutOver:iso(t-20*3600000),disks:['PRINT01-disk0.vhdx'],oldVM:oldVMDone(t-300000)}),
  newVM('vm-1001',{wave:2,state:'ready',seeded:true,rounds:31,lastSync:iso(t-6*MIN),lastEnded:iso(t-6*MIN),lastMode:'changed',lastVia:'vddk',lastRead:GB(0.6),lastWritten:GB(0.6),lastTracked:GB(0.6),lastSeconds:22,testedAt:iso(t-2*3600000)}),
  newVM('vm-1003',{wave:3,state:'ready',seeded:true,rounds:28,lastSync:iso(t-11*MIN),lastEnded:iso(t-11*MIN),lastMode:'changed',lastVia:'vddk',lastRead:GB(3.4),lastWritten:GB(3.4),lastTracked:GB(3.4),lastSeconds:57}),
  newVM('vm-1012',{wave:3,state:'waiting',seeded:false}),
  newVM('vm-1011',{wave:4,state:'waiting',seeded:false})]};
 p.vms.forEach(function(v){var s=invVM(v.id);v.name=s.name||v.name;});
 PLANS.push(p);
 // Earlier cutover: a rollback record and a finished fix-up for PRINT01.
 X.recordCutover({name:'PRINT01',vmId:'vm-1009',hyperVId:'6f1c7a3e-1b2c-4d5e-8f90-0a1b2c3d4e51',host:'HV01',at:t-20*3600000,plan:p.id,method:'plan'});
 X.keepCheckpoint('PRINT01','6f1c7a3e-1b2c-4d5e-8f90-0a1b2c3d4e51',t-20*3600000);
 V.fixups.push({vm:'PRINT01',hyperVId:'6f1c7a3e-1b2c-4d5e-8f90-0a1b2c3d4e51',host:'',via:'PowerShell Direct on this host',state:'done',message:'Fixed up: IP settings carried over, VMware Tools removed, Windows activated.',started:iso(t-20*3600000+120000),finished:iso(t-20*3600000+600000),steps:fixSteps('PRINT01',true)});
}
function fixSteps(name,done){return [{step:'Wait for Windows',status:'done',message:'Windows in '+name+' answered after 1 minute 50 seconds.'},{step:'Hidden VMware adapters',status:'done',message:'Removed 1 hidden vmxnet3 adapter.'},{step:'Network',status:'done',message:'Put 192.0.2.x/24, gateway 192.0.2.1 and DNS 192.0.2.21, 192.0.2.22 on "Ethernet" (matched by MAC). No duplicate address.'},{step:'Data disks',status:'done',message:'All disks online.'},{step:'VMware Tools',status:'done',message:'Removed VMware Tools and its leftovers; Windows restarts in 60 seconds.'},(done?{step:'Activation',status:'done',message:'Windows is activated (KMS).'}:{step:'Activation',status:'note',message:'Windows could not reach its KMS host yet. Windows keeps trying to activate by itself, and this application checks again after the VM restarts. The VM works meanwhile.'})];}
var live={};
// Roles of a plan VM (rule 145): set by hand, else named like a domain
// controller or SQL Server.
function demoRolesOf(v){if(v.role==='none'){return [];}if(v.role){return v.role.split(',');}var n=String(v.name||'').toLowerCase();return /(^|[^a-z])dc\d*([^a-z]|$)/.test(n)?['dc']:(/sql/.test(n)?['sql']:[]);}
V.roleChecks=V.roleChecks||[];
// Role checks after a fix-up: read-only, simulated as passing a few
// seconds after they start.
X.runRoleChecks=function(v,plan){var roles=demoRolesOf(v);if(!roles.length){return;}V.roleChecks=V.roleChecks.filter(function(x){return x.vm!==v.name;});
 var rc={vm:v.name,hyperVId:v.hyperVId||'',plan:plan,roles:roles,state:'running',message:'Checking that '+(roles.indexOf('dc')>=0?'the domain controller':'SQL Server')+' came up on '+v.name+'.',tries:1,maxTries:21,step:'reach',started:iso(),stepAt:iso(),deadline:new Date(Date.now()+1200000).toISOString(),_t:0};V.roleChecks.push(rc);};
tickers.push(function(){V.roleChecks.forEach(function(rc){if(rc.state!=='running'&&rc.state!=='waiting'){return;}rc._t=(rc._t||0)+1;if(rc._t===2){rc.state='waiting';rc.step='wait';rc.stepAt=iso();rc.nextAt=new Date(Date.now()+3000).toISOString();rc.waiting=[rc.roles.indexOf('dc')>=0?'Directory services: NTDS starting':'MSSQLSERVER: databases: Still recovering: Dental (RECOVERING)'];rc.message='Still starting on '+rc.vm+' ('+rc.waiting[0]+'). Try 1 of up to 21; the next try is in a minute.';}if(rc._t===4){rc.state='running';rc.step='reach';rc.tries=2;rc.waiting=[];rc.nextAt='';}if(rc._t<6){return;}rc.step='';
 var dc=rc.roles.indexOf('dc')>=0;rc.state='passed';rc.finished=iso();rc.message='Role checks passed on '+rc.vm+'.';
 rc.checks=dc?[{role:'dc',name:'Directory services',state:'pass',expected:'NTDS, DNS, Netlogon, KDC and DFSR running',found:'Running'},{role:'dc',name:'SYSVOL and NETLOGON shares',state:'pass',expected:'Shared',found:'Shared'},{role:'dc',name:'SYSVOL replication (DFSR)',state:'pass',expected:'4 (normal)',found:'4 (normal)'},{role:'dc',name:'USN rollback',state:'pass',expected:'No event 2095 or 1988 since start',found:'None'},{role:'dc',name:'dcdiag',state:'pass',expected:'Every test passes',found:'27 passed'},{role:'dc',name:'Replication',state:'pass',expected:'No failures',found:'4 links'},{role:'dc',name:'Time source',state:'pass',expected:'The domain hierarchy',found:'DC02.corp.example.com'}]
  :[{role:'sql',name:'MSSQLSERVER: SQL Server service',state:'pass',expected:'Running',found:'Running, starts Auto'},{role:'sql',name:'MSSQLSERVER: error log',state:'pass',expected:'No errors of severity 17 or more',found:'None'},{role:'sql',name:'MSSQLSERVER: databases',state:'pass',expected:'Every database ONLINE',found:'6 online'},{role:'sql',name:'MSSQLSERVER: DBCC CHECKDB (physical) of master, msdb and model',state:'pass',expected:'No errors',found:'No errors'}];
 rc.raw={computer:rc.vm,demo:true};});});
on('/api/rolecheck',function(q){var n=q.method==='GET'?q.query.get('vm'):q.data.vm,rc=V.roleChecks.filter(function(x){return x.vm.toLowerCase()===String(n).toLowerCase();})[0];
 if(q.method!=='GET'&&q.data.action==='markByHand'){if(!rc){rc={vm:n,roles:['sql'],started:iso()};V.roleChecks.push(rc);}rc.state='passed';rc.byHand=true;rc.finished=iso();rc.message='Marked as checked by hand. The application did not read the roles; the checks it ran are kept below.';return ok({check:clone(rc)});}
 if(q.method==='GET'){return ok({check:rc?clone(rc):null});}
 var v=null;PLANS.forEach(function(p){p.vms.forEach(function(x){if(x.name===n&&x.state==='done'){v=x;}});});if(!v){return bad(n+' is not a cut-over VM of a migration plan.');}
 if(!demoRolesOf(v).length){return bad(n+' is not set as a SQL Server or domain controller.');}X.runRoleChecks(v,'');return ok({check:clone(V.roleChecks[V.roleChecks.length-1])});});
// Replica checks (rule 216): a schedule per plan; a run starts the copy as
// an isolated test VM, checks it, writes its report and removes it.
var RCK={schedules:[],runs:[],active:null,queued:[],seq:0,
 view:function(){return clone({schedules:this.schedules,active:this.active,queued:this.queued,runs:this.runs});},
 next:function(s){var d=new Date(),hm=(s.at||'02:00').split(':');d.setHours(+hm[0],+hm[1],0,0);if(d<=new Date()){d.setDate(d.getDate()+1);}for(var i=0;i<8&&s.days&&s.days.length&&s.days.indexOf(d.getDay())<0;i++){d.setDate(d.getDate()+1);}return d.toISOString();}};
tickers.push(function(){var a=RCK.active;if(!a){var q=RCK.queued.shift();if(!q){return;}a=RCK.active=q;a.state='running';a.started=iso();a.step='test';a.stepText='Starting the test VM';a._t=0;return;}
 a._t++;var steps=[['test','Starting the test VM'],['boot','Waiting for Windows'],['check','Checking services and roles'],['report','Writing the report'],['cleanup','Removing the test VM']];if(a._t<steps.length){a.step=steps[a._t][0];a.stepText=steps[a._t][1];return;}
 a.state='passed';a.finished=iso();a.bootSeconds=94;a.cleaned=true;a.report='Replica-Check-'+a.vm+'.html';a.message='Every check passed. The test VM was removed.';
 a.checks=[{name:'Heartbeat',state:'pass',expected:'Windows answers',found:'OK after 94 s'},{name:'Services set to start automatically',state:'pass',expected:'Running',found:'All 41 running'},{name:'Network inside the test VM',state:'pass',expected:'An address on the test network',found:'192.0.2.50 / 255.255.255.0 (/24)'}];
 delete a._t;delete a.step;delete a.stepText;RCK.runs.unshift(a);RCK.runs=RCK.runs.slice(0,50);RCK.active=null;});
on('/api/replicachecks',function(q){var d=q.data||{};if(q.method==='GET'){return ok({replicaChecks:RCK.view()});}
 var p=PLANS.filter(function(x){return x.id===d.plan;})[0];if(!p){return bad('That plan is not on this computer.');}
 if(d.action==='save'){var s=d.schedule||{};s.planId=p.id;s.saved=iso();s.next=s.enabled?RCK.next(s):'';RCK.schedules=RCK.schedules.filter(function(x){return x.planId!==p.id;});RCK.schedules.push(s);return ok({schedule:clone(s),replicaChecks:RCK.view()});}
 if(d.action==='stop'){RCK.queued=RCK.queued.filter(function(x){return x.planId!==p.id;});if(RCK.active&&RCK.active.planId===p.id){RCK.active.state='stopped';RCK.active.finished=iso();RCK.active.message='Stopped. The test VM was removed.';RCK.runs.unshift(RCK.active);RCK.active=null;}return ok({replicaChecks:RCK.view()});}
 var want=d.vmIds&&d.vmIds.length?d.vmIds:null,queued=[],skipped={};p.vms.forEach(function(v){if(want&&want.indexOf(v.id)<0){return;}if(!v.seeded||v.state==='done'){skipped[v.name]=v.state==='done'?'already cut over':'not copied yet';return;}var r={id:'demo-'+(++RCK.seq),planId:p.id,plan:p.name,vmId:v.id,vm:v.name,testVm:v.name+'-TEST',trigger:'now',state:'queued'};RCK.queued.push(r);queued.push(clone(r));});
 return ok({queued:queued,skipped:skipped,replicaChecks:RCK.view()});});
function planView(p){
 var sum={total:p.vms.length,waiting:0,copying:0,ready:0,testing:0,scheduled:0,done:0,failed:0},t=now();
 var vms=p.vms.map(function(v){var o={};for(var k in v){if(k[0]!=='_'){o[k]=v[k];}}
  o.roles=demoRolesOf(v);o.roleWhy=v.role?'Set by you.':(o.roles.length?'Found inside Windows today.':'');o.found=X.demoRoleHits(v.name,o.roles);
  if(v.state==='waiting'){sum.waiting++;}else if(v.state==='copying'||v.state==='cutting'){sum.copying++;}else if(v.state==='ready'){sum.ready++;}else if(v.state==='testing'){sum.testing++;}else if(v.state==='done'){sum.done++;}else if(v.state==='failed'){sum.failed++;}
  if(v.cutoverAt&&v.state!=='done'){sum.scheduled++;}
  if(!p.paused&&v.state!=='done'&&v.state!=='cutting'&&v.method!=='offline'){var ns=v.lastEnded?Date.parse(v.lastEnded)+p.settings.syncMinutes*MIN:t;o.nextSync=iso(Math.max(ns,t));}
  var L=live[p.id+'|'+v.id];if(L){var el=(t-L.started)/1000;o.live={cutover:L.cutover,percent:Math.min(100,Math.floor(100*L.done/L.total)),bytesRead:Math.round(L.done),bytesPerSecond:el>0?Math.round(L.done/el):0,secondsLeft:L.rate?Math.round((L.total-L.done)/L.rate):0,elapsed:Math.round(el)};}
  if(!o.testedAt){o.testedAt=X.ZERO;}
  var pts=demoPoints(p,v);if(pts.length){o.points=pts;o.usableAt=pts[0].at;}
  return o;});
 var pc=p.vms.filter(function(v){return v.state!=='done'&&v.cutoverAt&&v.state!=='cutting';}).length,pv=p.vms.filter(function(v){return v.paused&&v.state!=='done';}).length;
 return {id:p.id,name:p.name,server:p.server,created:p.created,paused:p.paused,cutovers:pc,pausedVMs:pv,settings:p.settings,throttle:throttleText(p.settings.throttle),summary:sum,blocked:'',vms:vms};
}
// Cutover actions (rule 119): each cut-over VM of a plan with actions shows
// them done; the demo's DNS server answers with the A and PTR changes.
var BOOT={};
// Boot order runs: each group starts, waits a few seconds as if its VMs were
// cutting over and being checked, then the next group starts.
function bootTick(){var out=[];Object.keys(BOOT).forEach(function(k){var r=BOOT[k],t=now();
  if(r.state==='running'&&r.group<r.groups.length){var g=r.groups[r.group];
   if(g.state==='pending'){g.state='waiting';g.startedAt=iso();r._at=t;g.vms.forEach(function(v){v.state='waiting';v.asked=true;v.why=r.mode==='test'?'starting its test VM':'cutting over';});}
   else if(t-r._at>6000){g.state='done';g.endedAt=iso();g.vms.forEach(function(v){v.state='ready';v.why=r.mode==='test'?'test VM started':'role checks passed';});r.group++;r._at=t;
    if(r.group>=r.groups.length){r.state='done';r.ended=iso();r.message=r.mode==='test'?'Every group\'s test VMs started in order. End the tests when you have looked at them.':'Every group cut over in order.';}}
   if(r.state==='running'&&r.group<r.groups.length){var c=r.groups[r.group];r.message=c.name+': '+(c.vms[0]?c.vms[0].name+' '+(c.vms[0].why||'starting'):'starting');}}
  var copy=JSON.parse(JSON.stringify(r));delete copy._at;out.push(copy);});return out;}
function cutoverList(){var out=[];PLANS.forEach(function(p){var a=p.settings.cutoverActions;if(!a){return;}p.vms.forEach(function(v){if(v.state!=='done'){return;}var mine=(a.vms||[]).filter(function(x){return x.vmId===v.id;})[0]||{},steps=[];
  if(a.preScript){steps.push({key:'pre',title:'Before cutover: '+a.preScript.split('\\').pop(),state:'done'});}
  if(a.dns&&a.dns.enabled&&mine.address){steps.push({key:'dns',title:'DNS records on '+a.dns.server,state:'done',message:'Moved the A and PTR records to '+mine.address.split('/')[0]+'. The old records were saved first.'});}
  if(a.postScript){steps.push({key:'post',title:'After cutover: '+a.postScript.split('\\').pop(),state:'done'});}
  if(steps.length){out.push({vm:v.name,vmId:v.id,planId:p.id,plan:p.name,started:v.cutOver||iso(),steps:steps});}});});return out;}
// Re-IP rules (rule 219): saved rule sets for this visit only.
var REIP=[{id:'reip-demo1',name:'Datacenter B',savedAt:iso(),rules:[{from:'10.20.0.0/24',to:'172.16.40.0/24',gateway:'172.16.40.1',dnsServers:['172.16.0.10','172.16.0.11']},{from:'10.30.0.0/24',to:'172.16.50.0/23',gateway:'172.16.50.1'}]}];
function demoReipMap(rules,addr){var ip=String(addr||'').split('/')[0].split('.').map(Number);if(ip.length!==4){return '';}var n=((ip[0]*16777216)+(ip[1]<<16)+(ip[2]<<8)+ip[3])>>>0;
 for(var i=0;i<(rules||[]).length;i++){var f=String(rules[i].from).split('/'),t=String(rules[i].to).split('/'),fm=(0xffffffff<<(32-f[1]))>>>0,tm=(0xffffffff<<(32-t[1]))>>>0,fo=f[0].split('.').map(Number),to=t[0].split('.').map(Number),fn=((fo[0]*16777216)+(fo[1]<<16)+(fo[2]<<8)+fo[3])>>>0,tn=((to[0]*16777216)+(to[1]<<16)+(to[2]<<8)+to[3])>>>0;
  if(((n&fm)>>>0)!==fn){continue;}var r=(tn|((n&~fm)>>>0))>>>0;return [r>>>24,(r>>>16)&255,(r>>>8)&255,r&255].join('.')+'/'+t[1];}return '';}
on('/api/reip',function(q){var d=q.data||{};
 if(q.method==='GET'){var used={};REIP.forEach(function(s){used[s.id]=PLANS.filter(function(p){var a=p.settings.cutoverActions;return a&&a.reip&&a.reip.setId===s.id;}).map(function(p){return p.name;});});return ok({sets:REIP,usedBy:used});}
 if(d.action==='save'){var set=d.set||{};if(!set.name){return bad('Give the rule set a name of at most 80 characters.');}if(!(set.rules||[]).length){return bad('Add at least one rule.');}
  if(!set.id){set.id='reip-demo'+(REIP.length+1)+Date.now();}set.savedAt=iso();var i=REIP.map(function(x){return x.id;}).indexOf(set.id);if(i>=0){REIP[i]=set;}else{REIP.push(set);}
  var changed=[];PLANS.forEach(function(p){var a=p.settings.cutoverActions;if(a&&a.reip&&a.reip.setId===set.id){a.reip={setId:set.id,name:set.name,rules:set.rules};changed.push(p.name);}});return ok({set:set,plansChanged:changed});}
 if(d.action==='delete'){REIP=REIP.filter(function(x){return x.id!==d.id;});return ok({plansKeepCopy:[]});}
 return bad('Unknown re-IP action.');});
on('/api/cutover',function(q){var d=q.data||{};
 if(q.method==='GET'){return ok({cutovers:cutoverList()});}
 if(d.action==='preview'){return ok({previews:(d.vms||[]).map(function(v){var m=invVM(v.vmId)||{},name=String(v.name).toLowerCase(),zone=(d.dns&&d.dns.zone)||'corp.example.com',old=(m.ipAddress||'10.20.0.50'),nw=String(v.address||demoReipMap(d.reip&&d.reip.rules,m.ipAddress)||'').split('/')[0],rev=function(ip){var o=ip.split('.');return {zone:o[2]+'.'+o[1]+'.'+o[0]+'.in-addr.arpa',name:o[3]};},ro=rev(old),rn=rev(nw);
   return {key:v.vmId,vm:v.name,fqdn:name+'.'+zone,old:old,new:nw,hash:'demo-'+v.vmId+'-'+nw,changes:[{op:'add',type:'A',zone:zone,name:name,data:nw},{op:'remove',type:'A',zone:zone,name:name,data:old},{op:'add',type:'PTR',zone:rn.zone,name:rn.name,data:name+'.'+zone},{op:'remove',type:'PTR',zone:ro.zone,name:ro.name,data:name+'.'+zone}],notes:[]};})});}
 if(d.action==='applyDNS'||d.action==='runPost'){return ok();}
 if(d.action==='previewVM'){return ok({preview:{key:d.vm,vm:d.vm,changes:[],notes:['The DNS server already holds the new records.']}});}
 return bad('Unknown action.');});
// Dry run (rule 122): an estimate from the fictional inventory, assuming
// 100 MB/s per copy and 3% change a day. Nothing moves.
on('/api/plans/dryrun',function(q){var d=q.data||{},rate=104857600,conc=Math.max(1,d.concurrency||2),vms=[],lanes=[],seed=0,day=0,longest=0,need=0;for(var i=0;i<conc;i++){lanes.push(0);}
 (d.vmIds||[]).forEach(function(id){var m=invVM(id);if(!m.name){return;}var used=m.usedBytes||GB(40),off=(d.methods||{})[id]==='offline',secs=Math.round(used/rate),change=Math.round(used*0.03),cut=off?secs+480:Math.round(change*(d.syncMinutes||60)/1440/rate)+Math.round(used/(300*1048576))+480;
   if(!off){lanes.sort(function(a,b){return a-b;});lanes[0]+=secs;seed+=used;day+=change;}longest=Math.max(longest,cut);need+=Math.round(used*1.05)+GB(1);
   vms.push({id:id,name:m.name,method:off?'offline':'',usedBytes:used,changePerDay:change,changeMeasured:false,seedSeconds:off?0:secs,syncBytes:off?0:Math.round(change*(d.syncMinutes||60)/1440),syncSeconds:off?0:Math.max(1,Math.round(change*(d.syncMinutes||60)/1440/rate)),cutoverSeconds:cut,copyNeed:Math.round(used*1.05)+GB(1)});});
 var free=GB(2048),p1=Math.max(60,Math.round(longest*0.35)),p2=120,p3=Math.max(120,longest-p1-p2-60),p4=60,ct=p1+p2+p3+p4;
 var pCe={topology:'vmplan-direct',confidence:'baseline',measuredFrom:0,totalSeconds:ct,minSeconds:Math.round(ct*0.6),maxSeconds:Math.round(ct*1.65),warnings:[],assumptions:['Demo dry-run cutover breakdown across the selected VMs.'],phases:[{id:'final_copy_source',title:'Final copy from source',seconds:p1,minSeconds:Math.round(p1*0.6),maxSeconds:Math.round(p1*1.7),applicable:true,source:'derived',basis:'Copies final VM changes from source.'},{id:'turn_off_source',title:'Turn off source',seconds:p2,minSeconds:60,maxSeconds:180,applicable:true,source:'default',basis:'Cleanly shuts down source guest VMs in wave order.'},{id:'final_copy_destination',title:'Final copy to destination',seconds:p3,minSeconds:Math.round(p3*0.65),maxSeconds:Math.round(p3*1.5),applicable:true,source:'default',basis:'Verifies copies, creates Hyper-V VMs, and runs guest fix-ups.'},{id:'reboot_destination',title:'Reboot into production on destination',seconds:p4,minSeconds:45,maxSeconds:120,applicable:true,source:'default',basis:'Starts the created Hyper-V VMs in wave order.'}]};
 return ok({dryRun:{vms:vms,rate:rate,rateMeasured:false,rateFrom:0,limitMbps:0,concurrency:conc,seedBytes:seed,seedSeconds:Math.max.apply(null,lanes),syncBytesPerDay:day,syncMbps:day*8/86400/1e6,longestCutover:longest,copyFolder:d.copyRoot||'D:\\Hyper-V\\Disks',copyNeed:need,copyFree:free,copyOk:need<=free,datastores:[],cutoverPhases:pCe.phases,cutoverEstimate:pCe,assumptions:['No earlier copies to measure: 100 MB/s per copy assumed.','Each VM changes about 3% of its used data a day.','A cutover takes 2 minutes to shut down, a verify of the copy at 300 MB/s, 1 minute to create the VM and 5 minutes of fix-up.'],warnings:[]}});});
// Recovery points: one per finished round, as many as the setting keeps.
function demoPoints(p,v){
 if(!v.seeded||v.state==='done'||v.method==='offline'||!v.lastEnded){return [];}
 var keep=((p.settings.points||S.recoveryPoints||{}).keep),n=Math.min(Math.max(0,keep==null?8:keep),Math.max(0,(v.rounds||1)-1)),out=[];
 var first=Date.parse(v.lastEnded)-(v.lastSeconds||30)*1000;out.push({at:iso(first),latest:true,seqs:[0]});
 for(var i=1;i<=n;i++){out.push({at:iso(first-i*p.settings.syncMinutes*MIN),bytes:GB(0.2+((i*7)%5)/10),seqs:[i]});}
 return out;}
function planById(id){return PLANS.filter(function(p){return p.id===id;})[0];}
on('/api/plans',function(q){var d=q.data;
 if(q.method==='GET'){var waves={};(VM.plan&&VM.plan.vms||[]).forEach(function(p){waves[p.id]=p.wave;});
  var out={ok:true,plans:PLANS.map(planView),sweeping:Object.keys(live).length>0,blocked:'',hyperVHere:true,inventory:{open:!!VM.inventory,server:VM.inventory&&VM.inventory.server,serverType:VM.inventory&&VM.inventory.serverType,live:true},waves:waves,testing:false,cutovers:cutoverList(),bootRuns:bootTick(),replicaChecks:RCK.view()};
  if(q.query.get('switches')==='1'){out.switches=[{name:'SET-vSwitch0',type:'External'},{name:'Isolated test',type:'Private'}];}
  return J(200,out);}
 if(d.action==='importList'){var used={};PLANS.forEach(function(pl){pl.vms.forEach(function(v){used[v.id]=pl.name;});});var rows=[],line=2;
  (VM.inventory&&VM.inventory.vms||[]).filter(function(m){return !m.template;}).slice(0,9).forEach(function(m,i){var r={line:line++,name:m.name,id:m.id,wave:1+Math.floor(i/3),method:i===4?'offline':'',ok:true};
   if(used[m.id]){r.ok=false;r.reason='Already in the migration plan '+used[m.id]+'.';}else{var rd=(m.readiness||[]).filter(function(x){return x.target==='hyperv';})[0];if(rd&&rd.status==='blocked'){r.ok=false;r.reason='Blocked: '+((rd.findings||[])[0]||{message:'see the VM in Discovery'}).message;}else if(rd&&rd.status==='skip'){r.ok=false;r.reason='A VMware system VM. It is not moved.';}}rows.push(r);});
  rows.push({line:line++,name:'OLDAPP99',ok:false,reason:(function(sv){return 'Not found on '+sv+' when it was last read. Check the name, or read '+sv+' again in Discovery.';})(VM.inventory?VM.inventory.server:'vcenter.example.com')});
  var taken=rows.filter(function(r){return r.ok;}).length;return ok({list:{rows:rows,taken:taken,skipped:rows.length-taken,columns:['name','wave','method']}});}
 if(d.action==='create'){if(!d.vmIds||!d.vmIds.length){return bad('Choose at least one VM.');}var waves={};(VM.plan&&VM.plan.vms||[]).forEach(function(p){waves[p.id]=p.wave;});
  var bad1=d.vmIds.filter(function(id){var m=invVM(id);return m.encrypted&&(m.disks||[]).some(function(x){return x.encrypted;});});
  var p={id:'p'+(planSeq++),name:d.name||'Plan',server:VM.inventory?VM.inventory.server:'vcenter.example.com',created:iso(),paused:false,settings:Object.assign(clone(defaultSettings),d.settings||{}),vms:d.vmIds.map(function(id){return newVM(id,{wave:(d.waves&&id in d.waves)?d.waves[id]:(waves[id]||0),method:(d.methods||{})[id]||'',rdm:((d.rdms||{})[id]||{}).mode||'',passThrough:((d.rdms||{})[id]||{}).passThrough||null});})};
  if(!p.settings.startAt||p.settings.startAt===X.ZERO){p.settings.startAt=iso();}
  PLANS.push(p);vlog('[INFO] Created the migration plan '+p.name+' with '+p.vms.length+' VM(s).');return ok({id:p.id});}
 if(d.action==='sizeInfo'){var sp=d.id?planById(d.id):null,sv0=sp?sp.vms.filter(function(v){return (d.vmIds||[])[0]===v.id;})[0]:null,sm=invVM((d.vmIds||[])[0])||{};
  var src={memoryMB:sm.memoryMb||(sv0&&sv0.memoryMB)||8192,cpus:sm.cpus||(sv0&&sv0.cpus)||4},size=d.size||(sv0&&sv0.size)||null,mem=size&&size.memoryMB||src.memoryMB,cpus=size&&size.cpus||src.cpus,warn=[],gb=function(mb){return (mb/1024).toFixed(1)+' GB';};
  var minMB=/dc/i.test(sm.name||'')||/sql/i.test(sm.name||'')?4096:2048,minWhat=/dc/i.test(sm.name||'')?'a domain controller':(/sql/i.test(sm.name||'')?'SQL Server':'Windows Server with the desktop');
  if(size&&mem<minMB){warn.push(gb(mem)+' is below the '+gb(minMB)+' '+minWhat+' needs to run well; it may be slow, page heavily or fail to start.');}
  if(size&&mem<src.memoryMB){warn.push('It had '+gb(src.memoryMB)+' on VMware; programs that used that memory will page to disk.');}
  if(size&&cpus<src.cpus){warn.push('It had '+src.cpus+' processors on VMware; busy times will be slower with '+cpus+'.');}
  var fixed=/sql|exch/i.test(sm.name||''),dmin=Math.min(mem,Math.max(512,Math.floor(mem/2),minMB)),dmax=Math.max(src.memoryMB,mem);
  if(size&&size.dynamic&&fixed){warn.push('SQL Server and Exchange keep their own memory: give them a fixed amount rather than dynamic memory.');}
  return ok({source:src,size:size,minMB:minMB,minWhat:minWhat,warnings:warn,dynamic:{minMB:dmin,maxMB:dmax,fixed:fixed},text:gb(mem)+' of memory'+(size&&size.dynamic?' at startup (dynamic, '+gb(size.minMB||dmin)+' to '+gb(size.maxMB||dmax)+')':'')+' and '+cpus+' processors'});}
 var p=planById(d.id);if(!p){return bad('That plan no longer exists.');}
 var pick=function(){return p.vms.filter(function(v){return !d.vmIds||!d.vmIds.length||d.vmIds.indexOf(v.id)>=0;});};
 if(d.action==='overrides'){var zo=pick(),o=d.overrides&&Object.keys(d.overrides).length?d.overrides:null;if(o&&zo.some(function(v){return v.state==='done';})){return bad('A chosen VM is already cut over.');}zo.forEach(function(v){v.overrides=o;vlog('[INFO] '+v.name+': '+(o?'its own settings saved; the rest follow the plan.':'follows the plan again.'));});return ok({changed:zo.map(function(v){return v.name;})});}
 if(d.action==='setSize'){var zs=pick();if(zs.some(function(v){return v.state==='done';})){return bad('A chosen VM is already cut over.');}zs.forEach(function(v){v.size=d.size&&(d.size.memoryMB||d.size.cpus||d.size.dynamic)?d.size:null;v.placement=null;vlog('[INFO] '+v.name+': size on Hyper-V '+(v.size?'changed':'the same as on VMware')+'; the VMware VM is not changed.');});return ok({changed:zs.map(function(v){return v.name;})});}
 if(d.action==='startSmaller'){var ss=pick()[0];if(!ss||!d.size||!d.size.memoryMB){return bad('Choose one VM and the memory it starts with.');}if(String(d.confirm||'').toLowerCase()!==p.name.toLowerCase()){return bad('Confirm with the plan\'s name.');}ss.size=Object.assign({},ss.size||{},{memoryMB:d.size.memoryMB});if(d.node){ss.node=d.node;}ss.state='ready';ss.error='';ss.placement=null;ss.cutoverAt=iso();vlog('[INFO] '+ss.name+': starts with '+(d.size.memoryMB/1024).toFixed(1)+' GB; cutting over now.');return ok();}
 if(d.action==='role'){var rp=pick();if(rp.some(function(v){return v.state==='cutting';})){return bad('A chosen VM is being cut over.');}if(['','sql','dc','sql,dc','none'].indexOf(d.role||'')<0){return bad('Choose SQL Server, domain controller, both or neither.');}rp.forEach(function(v){v.role=d.role||'';});return ok();}
 if(d.action==='update'){Object.assign(p.settings,d.settings||{});return ok();}
 if(d.action==='pause'||d.action==='resume'){p.paused=d.action==='pause';if(p.paused){Object.keys(live).forEach(function(k){if(k.indexOf(p.id+'|')===0&&!live[k].cutover){var v=live[k].vm;v.state=v.seeded?'ready':'waiting';delete live[k];}});}return ok();}
 if(d.action==='pauseVMs'||d.action==='resumeVMs'||d.action==='resumeCutover'){var on=d.action==='pauseVMs',ids=d.vmIds||[];if(d.action==='resumeCutover'&&String(d.confirm||'').toLowerCase()!==p.name.toLowerCase()){return bad('Confirm with the plan\'s name to resume and cut over.');}
  if(!on&&p.paused&&ids.length){p.paused=false;p.vms.forEach(function(v){if(ids.indexOf(v.id)<0&&v.state!=='done'){v.paused=true;}});}
  var changed=[];pick().forEach(function(v){if(v.state==='done'||!!v.paused===on){return;}v.paused=on;changed.push(v.name);if(d.action==='resumeCutover'&&v.cutoverAt&&Date.parse(v.cutoverAt)>now()){v.cutoverAt=iso();}});if(!on&&!ids.length){p.paused=false;}return ok({changed:changed});}
 if(d.action==='sync'){var ans={queued:0,skipped:[]};pick().forEach(function(v){if(v.method==='offline'){ans.skipped.push(v.name+' copies at its cutover');return;}if(['waiting','ready','failed'].indexOf(v.state)<0){ans.skipped.push(v.name+' is '+(v.state==='copying'?'copying now':v.state==='testing'?'being tested':v.state==='done'?'cut over':'busy'));return;}v.syncNow=true;ans.queued++;});if(p.paused){ans.paused=true;}return ok({sync:ans});}
 if(d.action==='cutover'){if(String(d.confirm||'').toLowerCase()!==p.name.toLowerCase()){return bad('Confirm with the plan\'s name to cut over: each chosen VM\'s guest is shut down, its last changes are copied and the Hyper-V VM is created.');}
  var at=d.at&&d.at!=='now'?Date.parse(d.at):now();if(d.point&&pick().length!==1){return bad('Choose one VM to cut over to an earlier recovery point.');}pick().forEach(function(v){if(v.state!=='done'){v.cutoverAt=iso(at);if(d.point){v.cutoverPoint=d.point;}}});return ok();}
 if(d.action==='placement'){var pv=pick()[0];if(!pv){return bad('Choose one VM.');}var need=(pv.memoryMB||8192),planned=p.settings.node||'HV-NODE02';
  var nodes=[{name:'HV-NODE01',state:'Up',availableMB:98304,totalMB:262144,cpus:48,runningVMs:11,runningVCPUs:36},{name:'HV-NODE02',state:'Up',availableMB:6144,totalMB:262144,cpus:48,runningVMs:19,runningVCPUs:58}];
  nodes.forEach(function(n){n.fits=n.availableMB>=need;n.why=n.fits?'':n.name+' has '+(n.availableMB/1024).toFixed(1)+' GB of memory free and '+pv.name+' is given '+(need/1024).toFixed(1)+' GB.';});
  var chosen=pv.node&&nodes.filter(function(n){return n.name===pv.node&&n.fits;}).length?pv.node:nodes.filter(function(n){return n.name===planned&&n.fits;}).length?planned:'HV-NODE01';
  pv.placement={checked:iso(),needMB:need,needCPUs:pv.cpus||4,planned:planned,chosen:chosen,pinned:!!pv.node,canMove:true,storage:'CSV-Volume1',storageFree:2.4e12,nodes:nodes,others:nodes.filter(function(n){return n.fits&&n.name!==chosen;}).map(function(n){return n.name;}),
   why:chosen===planned?pv.name+' starts on '+planned+', which has room.':pv.name+' starts on '+chosen+', which has room: '+planned+' has 6.0 GB of memory free and '+pv.name+' needs '+(need/1024).toFixed(1)+' GB.'};return ok({placement:pv.placement});}
 if(d.action==='setNode'){var nv=pick()[0];if(!nv||nv.state==='done'){return bad('Choose a VM that is not cut over.');}nv.node=d.node||'';vlog('[INFO] '+nv.name+' starts on '+(nv.node||'the node with room at cutover')+'.');return ok({changed:[nv.name]});}
 if(d.action==='rebalance'){var rv=pick()[0];if(!rv){return bad('Choose one VM.');}var rp=rv.placement&&rv.placement.rebalance;if(!d.rebalanceHash||!d.confirm){return ok({placement:rv.placement});}if(String(d.confirm||'').toLowerCase()!==p.name.toLowerCase()){return bad('Confirm with the plan\'s name.');}if(!rp||rp.hash!==d.rebalanceHash){return bad('The Hyper-V hosts changed since you looked; check the new moves and confirm again.');}(rp.moves||[]).forEach(function(m){vlog('[INFO] '+rv.name+': '+m.vm+' now runs on '+m.to+'.');});rv.node=rp.node;rv.state='ready';rv.error='';rv.placement=null;rv.cutoverAt=iso();rv.rebalance={state:'done',done:(rp.moves||[]).length,total:(rp.moves||[]).length,message:'Made room on '+rp.node+'; '+rv.name+' is cutting over there now.'};return ok();}
 if(d.action==='dynamicMemory'){var dv=pick()[0];if(!dv){return bad('Choose one VM.');}var dpl=dv.placement&&dv.placement.dynamic;if(!d.dynamicHash||!d.confirm){return ok({placement:dv.placement});}if(String(d.confirm||'').toLowerCase()!==p.name.toLowerCase()){return bad('Confirm with the plan\'s name.');}if(!dpl||dpl.hash!==d.dynamicHash){return bad('The Hyper-V hosts changed since you looked; check the VMs again and confirm.');}var dpk=(d.dynamic||[]);if(!dpk.length){return bad('Choose at least one VM to switch.');}dpk.forEach(function(k){var c=(dpl.changes||[]).filter(function(x){return x.id===k.id;})[0];if(c){vlog('[INFO] '+dv.name+': '+c.vm+' now uses Dynamic Memory and is running again.');}});dv.node=dpl.node;dv.state='ready';dv.error='';dv.placement=null;dv.cutoverAt=iso();dv.rebalance={kind:'dynamic',state:'done',done:dpk.length,total:dpk.length,message:'Made room on '+dpl.node+' by switching '+dpk.length+' VMs to Dynamic Memory; '+dv.name+' is cutting over there now.'};return ok();}
 if(d.action==='startOn'){var sv=pick()[0];if(!sv||!d.node){return bad('Choose one VM and the node it starts on.');}if(String(d.confirm||'').toLowerCase()!==p.name.toLowerCase()){return bad('Confirm with the plan\'s name.');}sv.node=d.node;sv.state='ready';sv.error='';sv.placement=null;sv.cutoverAt=iso();vlog('[INFO] '+sv.name+': starts on '+d.node+'; cutting over now.');return ok();}
 if(d.action==='cancelCutover'){pick().forEach(function(v){delete v.cutoverAt;});return ok();}
 if(d.action==='method'){pick().forEach(function(v){v.method=d.method||'';if(v.method==='offline'&&v.state==='failed'){v.state='waiting';v.error='';}});return ok();}
 if(d.action==='checkOldVM'){p.vms.forEach(function(v){if(v.state==='done'&&v.oldVM){v.oldVM.checked=iso();}});return ok();}
 if(d.action==='oldvm'){var ov=pick()[0];if(!ov||ov.state!=='done'){return bad('Choose one cut-over VM.');}ov.oldVM=oldVMDone(now(),ov.name);vlog('[INFO] Set the network adapters of '+ov.name+'\'s old VM to not connect and renamed it MIGRATED - DO NOT POWER ON - '+ov.name+'. Records were saved first, so Roll back puts them back.');return ok();}
 if(d.action==='bootSuggest'){var dcs=[],sqls=[],wv={};p.vms.forEach(function(v){if(v.state==='done'){return;}if(/dc/i.test(v.name)){dcs.push(v.id);}else if(/sql/i.test(v.name)){sqls.push(v.id);}else{(wv[v.wave||0]=wv[v.wave||0]||[]).push(v.id);}});
  var gs=[];if(dcs.length){gs.push({name:'Domain controllers',vms:dcs,wait:'checks',delayMinutes:1});}if(sqls.length){gs.push({name:'SQL Server',vms:sqls,wait:'checks'});}
  Object.keys(wv).map(Number).sort(function(a,b){return a-b;}).forEach(function(w){if(w){gs.push({name:'Wave '+w,vms:wv[w],wait:'fixedup'});}});if(wv[0]){gs.push({name:gs.length?'Everything else':'All VMs',vms:wv[0],wait:'fixedup'});}
  return ok({bootOrder:{groups:gs}});}
 if(d.action==='bootOrder'){var bg=(d.bootOrder&&d.bootOrder.groups||[]).filter(function(g){return (g.vms||[]).length;});p.settings.bootOrder=bg.length?{groups:bg}:null;vlog('[INFO] '+p.name+': the boot order was changed.');return ok();}
 if(d.action==='bootRun'){if(String(d.confirm||'').toLowerCase()!==p.name.toLowerCase()){return bad('Confirm with the plan\'s name to run its boot order.');}var bo=p.settings.bootOrder;if(!bo||!bo.groups.length){return bad('This plan has no boot order yet; open Boot order and save one.');}
  var br=BOOT[p.id];if(br&&(br.state==='running'||br.state==='hold')){return bad('This plan\'s boot order is already running; stop that run first.');}
  BOOT[p.id]={planId:p.id,planName:p.name,mode:d.mode==='test'?'test':'cutover',state:'running',started:iso(),group:0,message:'',groups:bo.groups.map(function(g){return {name:g.name,wait:g.wait||'checks',state:'pending',vms:g.vms.map(function(id){var v=p.vms.filter(function(x){return x.id===id;})[0]||{name:id};return {id:id,name:v.name,state:'pending'};})};}),_at:now()};
  vlog('[INFO] '+p.name+': the boot order '+(d.mode==='test'?'test':'cutover')+' started.');return ok({bootRuns:bootTick()});}
 if(d.action==='bootStop'||d.action==='bootRetry'||d.action==='bootContinue'||d.action==='bootEndTests'){var rr=BOOT[p.id];if(!rr){return bad('This plan has no boot order run.');}
  if(d.action==='bootStop'){rr.state='stopped';rr.ended=iso();rr.message='Stopped. Cutovers and test VMs already started carry on; nothing was undone.';}
  if(d.action==='bootRetry'){rr.state='running';rr.message='';rr._at=now();rr.groups[rr.group].state='pending';}
  if(d.action==='bootContinue'){rr.groups[rr.group].state='skipped';rr.group++;rr.state=rr.group>=rr.groups.length?'done':'running';rr._at=now();rr.message='';}
  if(d.action==='bootEndTests'){rr.message='Every test VM of this run was ended.';rr.groups.forEach(function(g){g.vms.forEach(function(v){v.asked=false;});});}
  return ok({bootRuns:bootTick()});}
 if(d.action==='cutoverActions'){p.settings.cutoverActions=d.cutoverActions||null;vlog('[INFO] Saved the cutover actions of '+p.name+'.');return ok();}
 if(d.action==='verify'){var vv=pick()[0];if(!vv||!vv.seeded||vv.state==='done'){return bad('Only a VM with a finished copy that is not cut over can be verified.');}vv.verify={running:true,started:iso(),percent:0};vlog('[INFO] '+vv.name+': verifying the copy: every chunk is read back and compared with its record; nothing is changed.');return ok();}
 if(d.action==='seedCheck'){var sv=pick()[0];if(!sv){return bad('Choose one VM.');}if(sv.seeded){return bad(sv.name+' already has a copy; a restored copy is used only before the first copy.');}var gb=1073741824,disks=[{index:0,label:'Hard disk 1',size:80*gb,target:'C:\\ClusterStorage\\Volume1\\Copies\\'+sv.name+'\\'+sv.name+'-disk1.vhdx'}];
  var checks=(d.seeds||[]).map(function(x){var vhdx=/\.vhdx$/i.test(x.from||''),okx=/\.(vhdx|vhd|vmdk|qcow2|img|raw|vdi)$/i.test(x.from||'');return {from:x.from,target:disks[0].target,format:vhdx?'vhdx':'vmdk',formatName:vhdx?'VHDX':'VMDK',variant:'dynamic',virtualSize:80*gb,fileSize:31*gb,dataBytes:30*gb,canInPlace:vhdx,inPlaceWhy:vhdx?'':'only a VHDX can be used as it is; this one is read into a new VHDX',problems:okx?[]:['That is not a disk image this application reads (VHDX, VHD, VMDK, qcow2, VDI or raw).'],notes:[],ok:okx};});
  return ok({disks:disks,checks:checks,node:''});}
 if(d.action==='seed'){var sw=pick()[0];if(!sw){return bad('Choose one VM.');}if(String(d.confirm||'').toLowerCase()!==sw.name.toLowerCase()){return bad('Confirm with the VM\'s name.');}var disksD=(d.seeds||[]).map(function(x){return {index:x.index,from:x.from,inPlace:!!x.inPlace};});
  sw.seed={running:true,started:iso(),disks:disksD,phase:'hash',disk:1,percent:0,bytes:0,totalBytes:85899345920};vlog('[INFO] '+sw.name+': starting from a restored copy ('+disksD.map(function(x){return x.from;}).join(', ')+').');
  var step=function(){if(!sw.seed||!sw.seed.running){return;}sw.seed.percent=Math.min(100,sw.seed.percent+20);sw.seed.bytes=Math.round(sw.seed.totalBytes*sw.seed.percent/100);sw.seed.bytesPerSecond=420000000;sw.seed.secondsLeft=Math.round((sw.seed.totalBytes-sw.seed.bytes)/420000000);
   if(sw.seed.percent>=100){sw.seed={started:sw.seed.started,ended:iso(),passed:true,disks:disksD,summary:'Started from a restored copy. The first sync reads '+sw.name+' and sends only what differs.'};vlog('[INFO] '+sw.name+': '+sw.seed.summary);return;}setTimeout(step,1500);};setTimeout(step,1500);return ok();}
 if(d.action==='stopSeed'){var sx=pick()[0];if(sx&&sx.seed&&sx.seed.running){sx.seed={started:sx.seed.started,ended:iso(),passed:false,summary:'Stopped. The disk it was on was put back as it was.'};}return ok();}
 if(d.action==='stopVerify'){var vx=pick()[0];if(vx&&vx.verify&&vx.verify.running){vx.verify={started:vx.verify.started,ended:iso(),passed:false,summary:'Stopped before every disk was read; nothing was changed.'};}return ok();}
 if(d.action==='markTested'){pick().forEach(function(v){v.testedAt=iso();});return ok();}
 if(d.action==='deleteNewVM'||d.action==='migrateAgain'){pick().forEach(function(v){if(!v.rolledBack)return;v.rolledBack.deleted=v.rolledBack.deleted||iso();if(d.action==='migrateAgain'){v.rolledBack.again=iso();v.state='ready';v.hyperVId='';v.cutOver='';v.ha=null;v.syncNow=true;}});return ok();}
 if(/^diag/.test(d.action)||d.action==='diagnose'){var vd=pick()[0];if(!vd){return bad('Choose one VM.');}if(!vd.hyperVId){return bad(vd.name+' has no new Hyper-V VM yet; check it after its cutover');}
  if((d.action==='diagTurnOff'||d.action==='diagNewIdentity')&&String(d.confirm||'').toLowerCase()!==vd.name.toLowerCase()){return bad('Confirm with the VM\'s name.');}
  var dg=vd.diag=vd.diag||{};if(dg.step){return bad(vd.name+' is already being checked');}
  var steps={diagnose:'read',diagBootTest:'boottest',diagEndBootTest:'cleanup',diagTurnOff:'turnoff',diagNewIdentity:'identity'};dg.step=steps[d.action];dg.started=iso();dg.error='';
  var done=function(){dg.step='';dg.at=iso();
   if(d.action==='diagNewIdentity'){dg.identity='BIOS UUID {6F1D2C3A-41B7-4C1E-9A20-3D5E7F801234}, serial number 3767-2881-5744-4624-4433-4220-60.';}
   if(d.action==='diagBootTest'){dg.bootTest={name:vd.name+'-BOOTTEST',result:'booted',removed:true,heartbeat:'OkApplicationsHealthy'};}
   var f=[];if(dg.bootTest&&dg.bootTest.result==='booted'){f.push(dg.identity?{code:'boottest-booted',level:'fail',say:'The copy starts as a plain VM, so a setting of the new VM stops it starting.',evidence:'To try again, roll back, then Migrate again.',fix:'rollback'}:{code:'boottest-booted',level:'fail',say:'The copy starts as a plain VM, so one of the new VM\'s own settings stops it: the old VM\'s BIOS UUID and serial number.',evidence:'The boot test VM '+vd.name+'-BOOTTEST had no network, its own BIOS ID, no TPM and no checkpoint, and Windows answered.',fix:'newIdentity'});}
   else{f.push({code:'nostart',level:'fail',say:'Windows has not started: the VM has been on for 14 minutes and Windows does not answer.',evidence:'Hyper-V\'s heartbeat is not answering. Turning it off loses nothing and lets its disk be read.',fix:'turnOff'});f.push({code:'boottest-offer',level:'info',say:'A boot test tells whether the copy or the new VM\'s settings is the problem.',evidence:'It starts a plain VM on a child disk of the copy, then removes it.',fix:'bootTest'});}
   f.push({code:'filter-third',level:'info',say:'A third-party disk filter is installed: fltsrv (Acronis). It loads at boot.',evidence:'It is not a cause by itself; it is listed so the setting is known.'});
   if(dg.identity){f.push({code:'identity-new',level:'ok',say:'The new VM now has its own hardware ID.',evidence:dg.identity});}
   dg.findings=f;dg.headline=f[0].say;dg.level=f[0].level;vlog('[INFO] '+vd.name+': '+dg.headline);};
  setTimeout(done,d.action==='diagBootTest'?8000:3000);return ok();}
 if(d.action==='checkLeftover'){var vl=pick()[0];if(!vl){return bad('Choose one VM.');}if(vl.leftover&&vl.leftover.step){return ok({leftover:vl.leftover});}vl.leftover=null;if(vl.state==='failed'&&/now exists on the Hyper-V host/.test(vl.error||'')){vl.state='ready';vl.error='';}return ok({leftover:null});}
 if(d.action==='cleanupCutover'){var vc=pick()[0];if(!vc){return bad('Choose one VM.');}if(String(d.confirm||'').toLowerCase()!==vc.name.toLowerCase()){return bad('Confirm with the VM\'s name to clean up and cut over again.');}vc.leftover=Object.assign(vc.leftover||{name:vc.name,why:''},{step:'delete',percent:0,error:''});vlog('[INFO] '+vc.name+': removing the VM an earlier cutover left; its checkpoint files are discarded, the copies are kept.');setTimeout(function(){vc.leftover=null;vc.state='ready';vc.error='';vc.cutoverAt=iso();vlog('[INFO] '+vc.name+': cleaned up; cutting over now.');},3000);return ok();}
 if(d.action==='ha'||d.action==='checkHA'){pick().forEach(function(v){if(v.state==='done'){v.ha={state:'added',at:iso(),cluster:'HVCL01',group:v.name,owner:'HV02',status:'Online',addedNow:d.action==='ha'};}});return ok();}
 if(d.action==='test'){var v=pick()[0];if(!v||!(v.state==='ready'||(v.state==='failed'&&v.seeded&&d.point))){return bad('Only a VM that is in sync can be tested, or choose one of its recovery points.');}if(d.point&&!demoPoints(p,v).some(function(x){return x.at===d.point;})){return bad('The recovery point of '+d.point.slice(0,16).replace('T',' ')+' is no longer kept; choose another.');}v.state='testing';v.test={name:v.name+'-TEST',vmId:uuid(),folder:p.settings.copyRoot+'\\Test cutovers\\'+v.name,copies:[v.name+'-disk0.vhdx'],children:[v.name+'-disk0-test.avhdx'],started:iso()};if((v.roles||[]).indexOf('sql')>=0){v.testCheck={testVM:v.test.name,state:'passed',message:'SQL Server came up on '+v.test.name+': services, the error log and every database are fine.',started:iso(),finished:iso()};}vlog('[INFO] Started '+v.test.name+' on differencing disks, its adapters not connected.');return ok();}
 if(d.action==='findTest'){var vf=pick()[0];if(!vf||!vf.test){return bad('That VM has no test VM.');}if(!vf.test.vmId){vf.test.vmId=uuid();}return ok({vmId:vf.test.vmId,state:vf.test.off?'Off':'Running'});}
 if(d.action==='startTestVM'){var vs=pick()[0];if(!vs||!vs.test){return bad('That VM has no test VM.');}delete vs.test.off;delete vs.test.error;vlog('[INFO] Started the test VM '+vs.test.name+'.');return ok({state:'Running'});}
 if(d.action==='testChecks'){var tv=pick()[0];if(!tv||!tv.test){return bad(tv?tv.name+' has no test VM running. Use Test first, then run the checks on its test VM.':'Choose one VM.');}tv.testCheck={testVM:tv.test.name,state:'passed',message:'SQL Server came up on '+tv.test.name+': services, the error log and every database are fine.',started:iso(),finished:iso()};if(tv.gate&&tv.gate.test){delete tv.gate;}return ok();}
 if(d.action==='endTest'){var v2=pick()[0];if(!v2||!v2.test){return bad('That VM is not being tested.');}vlog('[INFO] Ended '+v2.test.name+': removed it and its differencing disks by ID. The copies were not touched.');delete v2.test;v2.state='ready';v2.testedAt=iso();return ok();}
 if(d.action==='remove'){p.vms=p.vms.filter(function(v){return d.vmIds.indexOf(v.id)<0;});return ok();}
 if(d.action==='delete'){if(String(d.confirm||'').toLowerCase()!==p.name.toLowerCase()){return bad('Confirm with the plan\'s name to delete it.');}PLANS.splice(PLANS.indexOf(p),1);return ok();}
 return bad('Unknown action.');
});
function startRound(p,v,cutover){var src=invVM(v.id),used=src.usedBytes||GB(40);
 var total=cutover?(v.method==='offline'&&!v.seeded?used:GB(rnd(0.3,1.2))):(v.seeded?GB(rnd(0.4,4)):used);
 var rate=v.seeded||cutover?GB(rnd(0.25,0.45)):GB(rnd(0.9,1.4));
 live[p.id+'|'+v.id]={vm:v,plan:p,started:now(),total:total,done:0,rate:rate,cutover:cutover,phase:cutover?'shutdown':'copy',t:0};
 v.state=cutover?'cutting':'copying';v.lastAttempt=iso();v.syncNow=false;
 if(!cutover){addTransfer(p,v,total);}
}
function addTransfer(p,v,total){var tr=X.transfer('plan-'+v.id,v.name+': Hard disk 1',v.name+' (Hard disk 1)',p.settings.copyRoot+'\\'+v.name,total);tr.kind='plan';return tr;}
tickers.push(function(){
 var t=now();
 Object.keys(live).forEach(function(k){var L=live[k],v=L.vm,p=L.plan;L.t++;
  if(L.cutover&&L.phase==='shutdown'){if(L.t===1){vlog('[INFO] '+v.name+': asked the guest to shut down through VMware Tools.');var s=invVM(v.id);}if(L.t>=3){var s2=invVM(v.id);s2.powerState='poweredOff';L.phase='copy';vlog('[INFO] '+v.name+' is off. Copying the last changes.');}return;}
  if(L.phase==='copy'){L.done=Math.min(L.total,L.done+L.rate);var tr=V.transfers.filter(function(x){return x.id==='plan-'+v.id;})[0];if(tr){tr.percent=Math.floor(100*L.done/L.total);tr.bytesRead=L.done;tr.done=Math.round(tr.chunks*L.done/L.total);tr.bytesPerSecond=L.rate;tr.etaSeconds=Math.round((L.total-L.done)/L.rate);tr.updated=iso();}
   if(L.done<L.total){return;}
   if(tr){tr.state='done';tr.percent=100;tr.finished=iso();}
   v.rounds=(v.rounds||0)+1;v.lastMode=v.seeded?'changed':'seed';v.lastVia='vddk';v.lastRead=L.total;v.lastWritten=L.total;v.lastTracked=v.seeded?L.total:0;v.lastSeconds=Math.max(1,Math.round((t-L.started)/1000));v.lastSync=iso();v.lastEnded=iso();
   if(!v.seeded){v.lastWhy='First copy: read only the areas vSphere reports allocated.';}else{delete v.lastWhy;}
   v.seeded=true;v.disks=[v.name+'-disk0.vhdx'];
   if(!L.cutover){v.state='ready';delete live[k];return;}
   L.phase='create';L.t=0;vlog('[INFO] '+v.name+': final copy verified. Creating the Hyper-V VM.');return;}
  if(L.phase==='create'&&L.t>=2){delete live[k];v.state='done';v.hyperVId=uuid();v.cutOver=iso();delete v.cutoverAt;var src=invVM(v.id);
   if(v.cutoverPoint){vlog('[INFO] '+v.name+': went back to the recovery point of '+v.cutoverPoint.slice(0,16).replace('T',' ')+' before creating the VM.');v.notes=(v.notes||[]).concat(['Started from the recovery point of '+v.cutoverPoint.slice(0,16).replace('T',' ')+'.']);delete v.cutoverPoint;}
   vlog('[OK] '+v.name+' was created on '+(p.settings.cluster?'HVCLU01 (highly available)':'HV01')+' and started.');
   X.afterCutover(src.name?src:{name:v.name,id:v.id},{hyperVId:v.hyperVId,host:'HV01',plan:p.id,method:'plan',fixUp:p.settings.fixUp});}
 });
 PLANS.forEach(function(p){if(p.paused){return;}var running=p.vms.filter(function(v){return live[p.id+'|'+v.id];}).length;
  p.vms.forEach(function(v){if(!v.paused&&v.cutoverAt&&Date.parse(v.cutoverAt)<=t&&(v.state==='ready'||(v.state==='waiting'&&v.method==='offline'))&&!live[p.id+'|'+v.id]){startRound(p,v,true);running++;}});
  if(Date.parse(p.settings.startAt||0)>t){return;}
  p.vms.forEach(function(v){if(v.paused||running>=(p.settings.concurrency||2)||live[p.id+'|'+v.id]||v.method==='offline'){return;}
   var due=v.syncNow||v.state==='waiting'||((v.state==='ready'||v.state==='failed')&&v.lastEnded&&Date.parse(v.lastEnded)+p.settings.syncMinutes*MIN<=t);
   if(due&&['waiting','ready','failed'].indexOf(v.state)>=0){startRound(p,v,false);running++;}});});
 V.planCopy=Object.keys(live).length?{plans:1,vms:Object.keys(live).length}:null;
});

/* ---------- after a cutover: adapters, fix-up, rollback record ---------- */
var RB=V.rollback;
X.recordCutover=function(o){var id='r'+(RB.records.length+1);var dc=/^DC/i.test(o.name);
 RB.records.unshift({id:id,method:o.method==='copies'?'copies':o.method==='platform'?'platform':'move',name:o.name,plan:o.plan?((planById(o.plan)||{}).name||o.plan):'',cutoverAt:iso(o.at||now()),state:'ready',dc:dc,dcWarning:dc?'This is a domain controller. Starting the old copy after the new one has run on the network can cause USN rollback: the other domain controllers ignore its changes and replication between them breaks for good. Only roll back if the new domain controller never replicated with the others, or if you will repair the domain right away.':'',
  source:{kind:o.method==='copies'?'agent':'vmware',server:'vcenter.example.com',vmId:o.vmId||'',name:o.name,adapterRecord:'C:\\Users\\admin\\AppData\\Local\\Server Inventory Configuration Manager\\VMware\\vcenter.example.com\\Move\\'+o.name+'-adapters.json',nameRecord:o.method==='copies'?'':'C:\\Users\\admin\\AppData\\Local\\Server Inventory Configuration Manager\\VMware\\vcenter.example.com\\Move\\'+o.name+'-name.json'},new:{kind:'hyperv',id:o.hyperVId,name:o.name,host:o.host||'HV01'},
  planned:[{key:'stop',title:'Shut the new VM down'},{key:'check',title:'Check the new VM is off before anything else happens, so its addresses are never used twice'},o.method==='copies'?null:{key:'name',title:'Rename the old VM back to '+o.name+' and take out the note saying it was migrated'},{key:'network',title:'Put the old VM\'s network adapters back'},{key:'start',title:'Start the old VM'}].filter(Boolean),
  window:'Roll back works as long as the old VM stays in vcenter.example.com with its disks. Nothing deletes it.',dataWarning:'Anything written on the new VM since the cutover '+stamp(o.at||now()).slice(0,16)+' is not on the old one.'});
 if(o.method==='copies'){
  var row=RB.records[0],agent=agentById(o.agent),job=agent&&agent.live.jobs.find(function(j){return j.spec.id===o.job;});
  row.source={kind:'agent',name:agent?agent.name:o.name,agent:o.agent,job:o.job,services:job?(job.spec.stopServices||[]).slice():[]};
  row.planned=row.planned.slice(0,2).concat([{key:'start',title:'Restore the original services and pause replication'}]);
  row.window='Keep the original machine and its source agent available for recovery.';
 }
 RB.serial++;return id;};
X.afterCutover=function(vm,o){
 vlog('[INFO] Set every adapter of the old VM '+vm.name+' to not connect (saved first, so Roll back can put them back).');
 (vm.nics||[]).forEach(function(n){n.connected=false;});
 X.recordCutover({name:vm.name,vmId:vm.id,hyperVId:o.hyperVId,host:o.host,plan:o.plan,method:o.method});
 X.keepCheckpoint(vm.name,o.hyperVId,now());
 if(o.fixUp===false){return;}
 var f={vm:vm.name,hyperVId:o.hyperVId,host:'',via:'PowerShell Direct on this host',state:'waiting',message:'Waiting for Windows in '+vm.name+' to start.',started:iso(),steps:[]};
 V.fixups=V.fixups.filter(function(x){return x.vm!==vm.name;});V.fixups.push(f);X.runFixup(f);
};
/* Checkpoints of new VMs, taken before their first start. */
X.keepCheckpoint=function(name,hyperVId,at){var h=(S.recoveryPoints&&S.recoveryPoints.checkpointHours)||72;if(S.recoveryPoints&&S.recoveryPoints.noCheckpoint){return;}
 S.targetCheckpoints.unshift({id:'tc'+(S.targetCheckpoints.length+1),vm:name,hyperVId:hyperVId,host:'',checkpointId:uuid(),name:'Before first start (Server Inventory and Migration Manager)',why:'first start',created:iso(at),removeAfter:iso(at+h*3600000),state:'kept'});
 vlog('[INFO] '+name+': checkpoint "Before first start (Server Inventory and Migration Manager)" taken before the first start (kept '+h+' hours).');};
on('/api/target-checkpoints',function(q){if(q.method==='GET'){return ok({checkpoints:S.targetCheckpoints});}var d=q.data,c=S.targetCheckpoints.filter(function(x){return x.id===d.id;})[0];
 if(d.action==='scan'){S.targetCheckpointScan={running:true,computers:['HV01','HV02'],findings:[]};X.later(2500,function(){S.targetCheckpointScan={at:iso(),computers:['HV01','HV02'],findings:S.targetCheckpoints.filter(function(x){return x.state==='kept';}).map(function(x){return {computer:x.host||'HV01',vm:x.vm,vmId:x.hyperVId,checkpointId:x.checkpointId,name:x.name,created:x.created,owned:true,recordId:x.id,status:'warn',note:'Made by this application; removed once the VM passed its checks.'};})};});return ok({});}
 if(!c||(c.state!=='kept'&&c.state!=='restored')){return bad('That checkpoint is not recorded here.');}
 if(d.action==='restore'){if(String(d.confirm||'').toLowerCase()!==c.vm.toLowerCase()){return bad('Confirm with the VM\'s name, '+c.vm+'.');}c.busy='going back';
  X.later(4000,function(){delete c.busy;c.state='restored';c.restored=iso();c.note='Went back to it '+stamp().slice(0,16)+' and started the VM again.';vlog('[INFO] '+c.vm+': shut down through Windows, went back to "'+c.name+'" and started again.');
   V.fixups=V.fixups.filter(function(x){return x.vm!==c.vm;});V.fixups.push({vm:c.vm,hyperVId:c.hyperVId,host:'',via:'checkpoint',state:'failed',message:'Went back to the checkpoint '+c.name+', so the fix-up has to run again. Use Fix up now.',started:iso(),finished:iso(),steps:[]});});return ok({checkpoints:S.targetCheckpoints});}
 if(d.action==='remove'){c.busy='merging';c.percent=40;X.later(3000,function(){delete c.busy;delete c.percent;c.state='removed';c.removedAt=iso();c.note='Removed (removed by hand); Hyper-V merged it into the VM\'s disks.';vlog('[INFO] '+c.vm+': removed the checkpoint "'+c.name+'".');});return ok({checkpoints:S.targetCheckpoints});}
 return bad('Unknown action.');});
X.runFixup=function(f){f.state='waiting';f.message='Waiting for Windows in '+f.vm+' to start.';f.steps=[];f._t=0;f._run=true;delete f.finished;};
tickers.push(function(){PLANS.forEach(function(p){p.vms.forEach(function(v){var f=v.verify;if(!f||!f.running){return;}f.percent=Math.min(100,(f.percent||0)+20);if(f.percent>=100){v.verify={started:f.started,ended:iso(),passed:true,percent:100,summary:'Passed: every chunk of '+(v.name.length%3+1)*40+' GB on 1 disk matches its record.',report:'D:\\Reports\\Verification\\'+p.name+'\\'+v.name+'-verify.html'};vlog('[INFO] '+v.name+': verify passed.');}});});});
tickers.push(function(){V.fixups.forEach(function(f){if(!f._run){return;}f._t++;var all=fixSteps(f.vm,true);
 if(f._t<4){return;}if(f._t===4){f.state='running';f.message='Fixing up '+f.vm+' through PowerShell Direct.';}
 var n=Math.min(all.length,Math.floor((f._t-4)/2)+1);f.steps=all.slice(0,n);
 if(n>=all.length&&(f._t-4)>=all.length*2){f.state='done';f.message='Fixed up: IP settings carried over, VMware Tools removed, Windows activated.';f.finished=iso();f._run=false;PLANS.forEach(function(p){p.vms.forEach(function(v){if(v.name===f.vm&&v.state==='done'){X.runRoleChecks(v,p.name);}});});}});});

/* rollback */
var rbRun=null;
on('/api/rollback/guides',function(){return ok({guides:clone(D.rbGuides)});});
on(/^\/api\/rollback\/(run|stop)$/,function(q){var a=q.match[1];
 if(a==='stop'){if(rbRun){rbRun.stop=true;}return ok();}
 var r=RB.records.filter(function(x){return x.id===q.data.id;})[0];if(!r){return bad('That record no longer exists.');}
 if(r.dc&&!q.data.dcConfirmed){return bad('Tick the box to confirm you understand the domain controller warning.');}
 if(RB.running){return bad('Another rollback is running.');}
 if(q.data.confirm!==r.name||r.state==='done')return bad('Review this record and confirm the replacement name.');
 r.state='running';r.started=iso();
 r.steps=r.planned.filter(function(s){
  return (s.key!=='network'||q.data.reconnect)&&(s.key!=='start'||q.data.start);
 }).map(function(s){return {key:s.key,title:s.title,state:''};});
 RB.running=r.id;RB.serial++;rbRun={r:r,i:0,t:0,start:q.data.start,reconnect:q.data.reconnect};
 return J(202,{ok:true});
});
tickers.push(function(){if(!rbRun){return;}var r=rbRun.r;rbRun.t++;if(rbRun.t%2){return;}var s=r.steps[rbRun.i];
 if(s&&rbRun.stop){
  r.state='partial';r.finished=iso();r.message='Rollback stopped before the next step. Review both machines before retrying.';
  RB.running='';RB.serial++;rbRun=null;return;
 }
 if(!s){
  var restart=rbRun.start;
  r.state='done';r.finished=iso();r.message=r.name+': the new VM is off and retained.';
  r.logPath='C:\\Users\\admin\\AppData\\Local\\Server Inventory Configuration Manager\\Rollback\\'+r.id+'.log';RB.running='';RB.serial++;
  if(r.source.kind==='agent'){
   var ag=agentById(r.source.agent),owner=ag&&ag.live.jobs.find(function(j){return j.spec.id===r.source.job;});
   var replacement=FAIL.failovers.find(function(f){return f.vmId===r.new.id&&f.mode==='production';});
   if(replacement)releaseCopies(replacement);
   if(owner&&restart){
    delete owner._outage;delete owner.status.cutoverDone;
    ag.live.reachable=true;demoJobPause(ag.id,owner,true);
    owner.status.message='The original services are restored. Replication is paused.';
    r.message+=' '+owner.status.message;
   }else r.message+=' Verify the original server and its services separately.';
  }else{
   var vm=X.findVMByName(r.source.name);
   if(vm&&restart){vm.powerState='poweredOn';r.message+=' The original VM is running.';}
   if(vm&&rbRun.reconnect)(vm.nics||[]).forEach(function(n){n.connected=true;});
   PLANS.forEach(function(p){p.vms.forEach(function(v){
    if(v.name===r.name&&v.state==='done'&&(!r.plan||r.plan===p.name)){
     v.state='ready';delete v.hyperVId;delete v.cutOver;v.notes=[r.message];
    }
   });});
  }
  rbRun=null;return;
 }
 s.state='ok';s.at=iso();
 s.message={name:'Restored the original VM name.',stop:'Shut down the replacement and disconnected it.',check:'The new VM is off.',
  network:'Restored the recorded adapters.',start:r.source.kind==='agent'?'Restored services and paused replication.':'Started the original VM.'}[s.key]||'Done.';
 RB.serial++;rbRun.i++;
});

/* ---------- Replicate servers (agents and jobs) ---------- */
var REPL={ok:true,pushing:false,pushLog:[],pushResults:null,serial:1,isAdministrator:true,defaultPort:44390,computer:"ADMIN01.example.com",here:{installed:false,running:false},agents:[],targets:[]};X.REPL=REPL;
function job(id,name,disks,o){
 var fileName=String(name||'server').replace(/[^A-Za-z0-9._-]+/g,'-').replace(/^[^A-Za-z0-9]+|[-.]+$/g,'').slice(0,80)||'server';
 var t=now();var j={spec:{id:id,name:name,disks:disks.map(function(d,i){return {source:String(i),target:fileName+'-disk'+i+'.vhdx'};}),receiver:{address:'192.0.2.40:44380',thumbprint:'3F9A6C0E1B7D4A25C8E0F13B6A9D2C4E7F0A1B3C5D7E9F2A4C6E8B0D1F3A5C7E'},intervalMinutes:0,throttle:{limitMbps:0},compress:true,allowLive:false,rpoMinutes:15,stopServices:[],shutdownAfterCutover:true,fullReadAtCutover:false},
 status:{state:'idle',message:'',rounds:0,recoveryPoint:X.ZERO,initialCopyAt:X.ZERO,lastStart:X.ZERO,lastEnd:X.ZERO,nextRun:iso(t+60000),lastDurationSeconds:0,lastRead:0,lastSent:0,totalSent:0,failures:0,disks:disks.map(function(sz,i){return {source:String(i),target:name+'-disk'+i+'.vhdx',size:sz,passes:0,verified:false,chunks:Math.ceil(sz/4194304),done:0,read:0,sent:0,changed:0};}),rescanNext:false,consistent:false},rpoSeconds:0,hasCode:true,_used:disks.map(function(sz){return sz*0.45;})};
 return Object.assign(j,o||{});}
function seedRepl(){var t=now();
 var a1={id:'ag1',name:'SQL01',address:'sql01.example.com:44390',thumbprint:'51AC...E9',os:'windows',pushed:true,live:{reachable:true,checked:iso(),version:'3.5.79',computer:'SQL01',platform:'Windows Server 2016 Standard',jobs:[],alerts:[]}};
 var j1=job('j-sql01','SQL01 to HV01',[GB(80),GB(400)]);j1.spec.stopServices=['MSSQLSERVER','SQLSERVERAGENT'];j1.status.state='idle';j1.status.rounds=212;j1.status.recoveryPoint=iso(t-4*MIN);j1.status.initialCopyAt=iso(t-2*86400000);j1.status.lastStart=iso(t-5*MIN);j1.status.lastEnd=iso(t-4*MIN);j1.status.lastDurationSeconds=48;j1.status.lastSent=GB(0.7);j1.status.totalSent=GB(390);j1.status.nextRun=iso(t+40000);j1.status.consistent=true;j1.status.disks.forEach(function(d){d.passes=212;d.done=d.chunks;});j1.rpoSeconds=240;j1.status.message='Up to date as of '+hhmmss(t-4*MIN)+'.';
 a1.live.jobs.push(j1);
 var example=new URL(location.href).searchParams;
 if(example.get('example')==='outage'){
  var mode=example.get('mode'),auto=mode==='automatic',observe=mode==='alert-only'||mode==='unwatched';
  RMSET['ag1|j-sql01']={agent:a1.id,job:j1.spec.id,mode:observe?(mode==='unwatched'?'off':'alert'):auto?'auto':'oneclick',beatSeconds:30,missed:3,witness:'HV02'};
  j1._outage=X.practice.create(observe?mode:auto?'automatic':'one-click',example.get('scenario'));
 }
 var a2={id:'ag2',name:'LEGACY-ERP',address:'192.0.2.90:44390',thumbprint:'77B2...1C',os:'windows',pushed:true,live:{reachable:true,checked:iso(),version:'3.3.0',computer:'LEGACY-ERP',platform:'Windows Server 2003 R2 (Enterprise)',jobs:[],alerts:[]}};
 a2.live.platform='Windows Server 2008 R2 Enterprise';
 var j2=job('j-erp','LEGACY-ERP to HV01',[GB(60),GB(250)]);j2.status.state='syncing';j2.status.rounds=0;j2.status.lastStart=iso(t-3*MIN);j2.status.message='First full copy.';j2._seedLeft=true;a2.live.jobs.push(j2);
 var a3={id:'ag3',name:'web03.example.com',address:'web03.example.com:44390',thumbprint:'90DE...44',os:'linux',pushed:true,live:{reachable:true,checked:iso(),version:'3.5.79',computer:'web03',platform:'Ubuntu 22.04.4 LTS',jobs:[],alerts:[]}};
 var a4={id:'ag4',name:'FILE-SRV02',address:'file-srv02.example.com:44390',thumbprint:'3C11...8A',os:'windows',pushed:true,live:{reachable:true,checked:iso(),version:'3.5.79',computer:'FILE-SRV02',platform:'Windows Server 2019 Standard',jobs:[],alerts:[{id:1,time:iso(t-8*MIN),job:'j-filesrv02',jobName:'FILE-SRV02 to HV01',level:'error',kind:'round',text:'Shadow copy timed out on C:; 303 files waiting for cutover.',cleared:true}]}};
 var j4=job('j-filesrv02','FILE-SRV02 to HV01',[]);j4.spec.stopServices=['W3SVC'];j4.status.state='error';j4.status.rounds=14;j4.status.recoveryPoint=iso(t-8*MIN);j4.status.initialCopyAt=iso(t-86400000);j4.status.lastStart=iso(t-10*MIN);j4.status.lastEnd=iso(t-8*MIN);j4.status.lastDurationSeconds=161;j4.status.lastSent=GB(4.2);j4.status.totalSent=GB(812);j4.status.lastError='VSS snapshot creation failed on C: (0x800423f4); 303 files waiting for cutover.';j4.rpoSeconds=480;j4.status.message='C: shadow copy failed. D: has files in use. E: is in sync.';a4.live.jobs.push(j4);
 REPL.agents.push(a1,a2,a3,a4);
 // A free Windows pair lets visitors configure a live move without changing an existing job.
 REPL.agents.push({id:'ag5',name:'APP03',address:'app03.example.com:44390',os:'windows',pushed:true,
  live:{reachable:true,checked:iso(),version:'3.5.79',computer:'APP03',platform:'Windows Server 2019 Standard',jobs:[],alerts:[]}});
 REPL.targets.push({id:'tg-app03',name:'APP03-NEW',address:'192.0.2.64:44380',thumbprint:'AB'.repeat(32),pushed:true,
  live:{reachable:true,checked:iso(),info:{ok:true,computer:'APP03-NEW',os:'Windows Server 2025 Standard',version:'3.5.91',isHyperV:false,capabilities:['volsync','boothere','livecut','permanent','netuse','drive-expansion']}}});
 REPL.targets.push({id:'tg-hv01',name:'HV01',address:'192.0.2.40:44380',thumbprint:'3F9A6C0E1B7D4A25C8E0F13B6A9D2C4E7F0A1B3C5D7E9F2A4C6E8B0D1F3A5C7E',folder:'D:\\Migration\\Received',pushed:true,live:{reachable:true,checked:iso(),info:{ok:true,computer:'HV01',os:'Windows Server 2025 Datacenter',version:'3.5.91',isHyperV:true,runningFromVhd:false,folder:'D:\\Migration\\Received',capabilities:['volsync','boothere','livecut','permanent','failover','netuse','drive-expansion'],failoverCount:0}}});
 if(example.get('example')==='permanent'){
  REPL.targets.push({id:'tg-permanent',name:'WEB01',address:'192.0.2.68:44380',thumbprint:'BC'.repeat(32),pushed:true,
   live:{reachable:true,checked:iso(),info:{ok:true,computer:'WEB01',os:'Windows Server 2022 Standard',version:'3.5.96',isHyperV:false,capabilities:['boothere','permanent']}}});
 }
 var fileTarget=vsStore('tg-hv01');
 fileTarget.plan={source:'FILE-SRV02',agent:'ag4',job:'j-filesrv02',user:'EXAMPLE\\svc-mig',every:5,readAt:iso(t-86400000),systemMethod:'files',pairs:[
  {letter:'C',label:'',system:true,fileSystem:'NTFS',cluster:4096,usedBytes:120*G,totalBytes:250*G,base:118*G,dest:'C:\\Moved server\\C\\',destUsed:118*G,state:'failed',copiedBytes:116*G,lastPass:iso(t-8*MIN),failed:296,error:'296 files skipped (sharing violation error 32)',snapError:'VSS snapshot creation failed for volume \\\\?\\Volume{8b2c4e10-9a11-4f3c-8d12-1049a8e7c201}\\: Writer Microsoft SQL Server VSS Writer timed out (0x800423f4) while quiescing C:\\ProgramData\\Microsoft\\SQL.',failedFiles:['C:\\Windows\\System32\\config\\SYSTEM: The process cannot access the file because it is being used by another process. (error 32)','C:\\ProgramData\\Microsoft\\Windows\\AppRepository\\StateRepository-Machine.srd: The process cannot access the file because it is being used by another process. (error 32)','C:\\ProgramData\\SQL\\tempdb.mdf: The process cannot access the file because it is being used by another process. (error 32)','C:\\System Volume Information\\DFSR\\database_8B2C_4E10\\dfsr.db: The process cannot access the file because it is being used by another process. (error 32)','C:\\Windows\\System32\\winevt\\Logs\\System.evtx: The process cannot access the file because it is being used by another process. (error 32)','C:\\Windows\\System32\\winevt\\Logs\\Application.evtx: The process cannot access the file because it is being used by another process. (error 32)','C:\\ProgramData\\Microsoft\\Search\\Data\\Applications\\Windows\\Windows.edb: The process cannot access the file because it is being used by another process. (error 32)','C:\\Windows\\System32\\wbem\\Repository\\OBJECTS.DATA: The process cannot access the file because it is being used by another process. (error 32)'],failedDetails:[{path:'C:\\Windows\\System32\\config\\SYSTEM',reason:'The process cannot access the file because it is being used by another process.',code:32,size:26214400},{path:'C:\\ProgramData\\Microsoft\\Windows\\AppRepository\\StateRepository-Machine.srd',reason:'The process cannot access the file because it is being used by another process.',code:32,size:68157440},{path:'C:\\ProgramData\\SQL\\tempdb.mdf',reason:'The process cannot access the file because it is being used by another process.',code:32,size:536870912}]},
  {letter:'D',label:'Data',fileSystem:'NTFS',cluster:4096,usedBytes:Math.round(368.7*G),totalBytes:500*G,dest:'D:\\Moved\\FILE-SRV02\\D\\',destUsed:Math.round(368.7*G),state:'done',copiedBytes:Math.round(368.7*G),lastPass:iso(t-8*MIN),failed:7,failedFiles:['D:\\SQLData\\ContosoERP.mdf: The process cannot access the file because it is being used by another process. (error 32)','D:\\SQLData\\ContosoERP_log.ldf: The process cannot access the file because it is being used by another process. (error 32)'],failedDetails:[{path:'D:\\SQLData\\ContosoERP.mdf',reason:'The process cannot access the file because it is being used by another process.',code:32,size:8589934592},{path:'D:\\SQLData\\ContosoERP_log.ldf',reason:'The process cannot access the file because it is being used by another process.',code:32,size:2147483648}]},
  {letter:'E',label:'Images',fileSystem:'NTFS',cluster:4096,usedBytes:142*G,totalBytes:250*G,dest:'E:\\Moved\\FILE-SRV02\\E\\',destUsed:142*G,state:'done',sourceBytes:142*G,syncedBytes:142*G,files:12840,syncedFiles:12840,lastOk:iso(t-8*MIN),lastPass:iso(t-8*MIN),failed:0,note:'NTFS journal checked 0 paths. Copied 0 files (0 GB transferred).'}
 ]};
 Object.assign(fileTarget.plan.pairs[0],{base:80*G,destTotal:500*G,shadowStorageBytes:2*G,syncedBytes:116*G});
 fileTarget.plan.systemWhy=demoWindowsSpace(fileTarget.plan);
 // The linked recovery exercise starts after a previous Windows file pass.
 // Leave the default failed-file and VSS exercise intact for other visitors.
 if(['reconnect','windows-cutover'].includes(example.get('example'))){
  var pl=fileTarget.plan,c=pl.pairs[0],data=pl.pairs[1],target=targetById('tg-hv01');
  a4.live.version=target.live.info.version='3.5.96';a4.live.alerts=[];
  j4.spec.filesOnly=true;
  Object.assign(j4.status,{state:'paused',lastError:'',message:'Paused by an operator.'});
  fileTarget.stage={agent:a4.id,job:j4.spec.id,source:pl.source,path:c.dest,bytes:116*G};
  Object.assign(pl,{paused:true,watch:true,systemMethod:'vhdx',systemWhy:'Choose where to copy the Windows drive.'});
  Object.assign(c,{dest:'',destUsed:fileTarget.stage.bytes,state:'',sourceBytes:118*G,files:91000,syncedFiles:90000,
   failed:0,failedDetails:[],failedFiles:[],snapError:'',error:''});
  Object.assign(data,{lastOk:data.lastPass,syncedBytes:data.destUsed,sourceBytes:data.usedBytes,files:4800,syncedFiles:4800,
   failed:0,failedDetails:[],failedFiles:[],snapError:'',error:''});
  if(example.get('example')==='windows-cutover'){
   Object.assign(pl,{paused:false,systemMethod:'files',restart:true,shutdown:true});
   // Only this deep link interrupts the first attempt in the console.
   if(example.get('scenario')==='final')j4._stopAtFinal=true;
   Object.assign(j4.status,{state:'idle',message:'All drives verified. Review the services before cutover.'});
   pl.pairs.forEach(function(pair){
    pair.state='done';pair.lastOk=pair.lastPass=iso(t-4*MIN);pair.syncedFiles=pair.files;
    if(pair.system){pair.dest=fileTarget.stage.path;pair.destUsed=pair.copiedBytes=pair.syncedBytes=pair.sourceBytes;}
   });
   pl.systemWhy=demoWindowsSpace(pl);
  }
 }
 REPL.targets.find(function(t){return t.id==='tg-hv01';}).live.info.volSyncPlan=fileTarget.plan;
 if(X.seedNativeExercise)X.seedNativeExercise(REPL,job,vsStore);
}
function replSummary(){var s={agents:REPL.agents.length,unreachable:0,jobs:0,healthy:0,behind:0,failing:0,paused:0,cutOver:0,alerts:0};REPL.agents.forEach(function(a){if(!a.live.reachable){s.unreachable++;}a.live.jobs.forEach(function(j){s.jobs++;var st=j.status.state;if(st==='paused'){s.paused++;}else if(st==='error'){s.failing++;}else if(st==='cut-over'){s.cutOver++;}else if(j.rpoSeconds>j.spec.rpoMinutes*60){s.behind++;}else{s.healthy++;}});s.alerts+=a.live.alerts.filter(function(x){return !x.cleared;}).length;});return s;}
function stripJob(j){var o={};for(var k in j){if(k[0]!=='_'){o[k]=j[k];}}return o;}
function replView(){var v={};for(var k in REPL){v[k]=REPL[k];}v.agents=REPL.agents.map(function(a){var o=clone({id:a.id,name:a.name,address:a.address,thumbprint:a.thumbprint,os:a.os,pushed:a.pushed});o.live=Object.assign({},a.live,{jobs:a.live.jobs.map(stripJob)});return o;});v.targets=clone(REPL.targets||[]);v.summary=replSummary();v.readiness=driveReadiness();v.monitors=rmDemoViews();
 if(X.jobEvidence)X.jobEvidence.decorate(v);
 return v;}
function agentById(id){return REPL.agents.filter(function(a){return a.id===id;})[0];}
function targetById(id){return (REPL.targets||[]).filter(function(t){return t.id===id;})[0];}
// Give the real Windows rehearsal form a stable review for this exact
// source, destination and clean drive set. A new pass invalidates the review.
function driveReview(a,j,tid,store){
 var p=store&&store.plan,st=j.status;
 if(!p||p.agent!==a.id||p.job!==j.spec.id)return null;
 if(j.spec.id==='j-app03'&&X.migrationExamples&&!st.cutoverDone){
  var special=X.migrationExamples.readiness()[a.id+'/'+j.spec.id];
  if(special)return special;
 }
 // A mixed VHDX/file job has no C: file destination. Check its system
 // disk separately, and require a completed pass on every mapped drive.
 var mapped=p.pairs.filter(function(d){return d.dest;});
 var system=j.spec.filesOnly?mapped.some(function(d){return d.system;}):
   st.disks.length>0&&availableJob(j);
 var held=!!(st.native||p.native);
 var clean=!held&&!!system&&!store.running&&mapped.every(function(d){
  return d.state==='done'&&!d.failed&&!d.stagePending&&d.lastOk&&d.lastOk!==X.ZERO&&Number.isFinite(Date.parse(d.lastOk));
 });
 var sig=JSON.stringify([tid,j.spec,held,st.rehearsedAt,st.rounds,p.systemMethod,p.network,p.pairs.map(function(d){
  return [d.letter,d.dest,d.lastPass,d.lastOk,d.state,d.failed];
 })]);
 if(j._fingerprint!==sig){j._fingerprint=sig;j._revision=X.uuid();}
 return {revision:j._revision,decision:st.cutoverDone?'done':clean?'ready':'blocked',
  copy:{text:held?'Native copy in progress':clean?'In sync':'Waiting for a complete pass'},
  summary:st.rehearsedAt?st.message:'Review the fictional drive mappings and source services.',
  checks:[{title:'Drive copies',required:true,status:clean?'pass':'fail',
    detail:held?'Finish the native copy handoff before switching.':clean?'Every drive has a completed pass.':'Complete each drive before switching.'}]};
}
function driveReadiness(){
 var out={};
 function visit(tid,store){
  var pl=store.plan,a=pl&&agentById(pl.agent),j=a&&a.live.jobs.find(function(job){return job.spec.id===pl.job;});
  if(j)out[a.id+'/'+j.spec.id]=driveReview(a,j,tid,store);
 }
 visit('',VS);Object.keys(VS_REMOTE).forEach(function(tid){visit(tid,VS_REMOTE[tid]);});
 REPL.agents.forEach(function(a){a.live.jobs.forEach(function(j){
  if(!j._outage&&!j._held)return;
  var msg=j._outage?rmDemoView(a,j).summary:'The copies are in use by '+j._held+'.';
  out[a.id+'/'+j.spec.id]={decision:'blocked',copy:{text:'Copy protected'},summary:msg,
   checks:[{title:'Copy protected',required:true,status:'fail',detail:msg}]};
 });});
 return out;
}
function rehearseRecovery(a,j,d){
 var store=vsStore(d.target),review=driveReview(a,j,d.target,store),st=j.status;
 if(!review||review.decision!=='ready'||review.revision!==d.reviewed||
     !['idle','paused'].includes(st.state)||!j.spec.stopServices.length||j.spec.cutoverAt||j._cut){
  return bad('Review the completed drive copy and selected services again before rehearsing.');
 }
 // This is intentionally separate from _cut, including on cancellation.
 demoJobPause(a.id,j,true);
 j._rehearsal=X.practice.create('service-recovery');
 st.rehearsedAt=iso();st.rehearsing=true;st.message='Rehearsing service recovery. The job is paused.';
 return ok();
}
function tickRehearsal(j){
 var r=j._rehearsal,st=j.status,p=X.practice.current(r);
 // The regular console already confirmed this service stop for the reviewed job.
 X.practice.advance(r,p.id==='stop');st.message=p.text;
 if(X.practice.completed(r)){
  delete j._rehearsal;st.rehearsing=false;
  st.message='Rehearsal complete. The simulated final copy failed. Source services were restored and the job is paused. The target is unchanged.';
  X.demoToast(st.message);
 }
 REPL.serial++;
}
// Only the explicit outage example changes reachability. In normal demos an
// answering source must still block failover.
function tickOutage(a,j){
 var run=j._outage,sim=X.practice;
 if(run.failed||sim.completed(run)||sim.needsDecision(run))return;
 var next=sim.current(run);
 if(next.id==='point'&&(!j.status.rounds||j._held))return;
 sim.advance(run);REPL.serial++;
 if(next.id==='missed'||next.id==='client'){
  a.live.reachable=false;
  if(!run.mode.observe){
   j.status.state='paused';
   j.status.message='This outage exercise holds the copies at the last complete point.';
  }
 }
 if(next.id==='network'&&!run.failed){
  takeCopies(a,j,'production',a.name,j.status.disks.map(function(d){return d.target;}));
  j.status.message='The replica is serving clients from the last complete recovery point.';
 }
 if(next.id==='return'){
  a.live.reachable=true;j.status.state='paused';
  j.status.message='The original returned. Its job is paused to protect the active copies.';
 }
}
function outageView(v,j){
 var r=j._outage,sim=X.practice,wait=sim.needsDecision(r);
 var blocked=r.failed,safe=wait&&j.status.rounds>0&&!j._held;
 if(r.mode.observe&&sim.completed(r)){
  v.status.state=r.mode.observe==='off'?'off':'down';v.short=r.mode.observe==='off'?'Monitoring off':'Alert only';
  v.summary=r.mode.start;v.status.detail=v.summary;v.failNowWhy=v.summary;return v;
 }
 v.canFailNow=!!safe;
 v.status.state=blocked?(blocked.id==='agent'?'agentonly':blocked.id==='witness'?'cutoff':'failfailed'):
  sim.completed(r)?'back':wait?'down':r.machine.owner==='target'?'failedover':r.index>=3?'failing':r.index>1?'missed':'watching';
 v.short=blocked?'Failover held':sim.completed(r)?'Source back':wait?'Source down':r.index<3?'Watching':'Failing over';
 v.summary=blocked?blocked.reason:sim.completed(r)?j.status.message:wait?'SQL01 stopped answering. Check independently that it cannot accept writes before using the last complete copy.':
  (r.history.length?r.history[r.history.length-1].text:'Monitoring SQL01 in the fictional outage exercise.');
 v.status.detail=v.summary;v.failNowWhy=safe?'':v.summary;v.why='';return v;
}
var RMSET={};
function rmDemoView(a,j){var k=a.id+'|'+j.spec.id,s=RMSET[k]||{agent:a.id,job:j.spec.id,mode:'oneclick',beatSeconds:30,missed:10};var st=j.status||{},seeded=!!(st.initialCopyAt&&st.initialCopyAt!==X.ZERO&&st.rounds),cut=st.state==='cut-over';
 var v={settings:s,status:{agent:a.id,job:j.spec.id,state:s.mode==='off'||cut?'off':'watching',lastBeat:iso(),lastCheck:iso(),detail:'The server answers.'},kind:'hyperv',ready:seeded&&!cut,why:cut?'The job is cut over; nothing is watched after a cutover.':(seeded?'':'The first copy has not finished yet, so there is nothing to fail over to.'),canFailNow:false,failNowWhy:'The server answers, so a failover now would give two servers one name and address.'};
 if(j._outage)return outageView(v,j);
 v.short=v.status.state==='off'?'':(s.mode==='auto'?'Watched · approval required':'Watched');v.summary=v.status.state==='off'?'Not watched.':'Checked every '+s.beatSeconds+' s; down after '+s.missed+' missed checks. The server answers.';return v;}
function rmDemoViews(){var m={};REPL.agents.forEach(function(a){(a.live&&a.live.jobs||[]).forEach(function(j){m[a.id+'|'+j.spec.id]=rmDemoView(a,j);});});return m;}
on('/api/repl/monitor',function(q){var d=q.data||{};if(q.method==='GET'){return ok({monitors:rmDemoViews()});}var a=agentById(d.agent),j=a&&(a.live.jobs||[]).filter(function(x){return x.spec.id===d.job;})[0];if(!j){return bad('That job is not in the console.');}
 if(j.status.native)return bad('Finish the native copy handoff before changing failover settings.');
 if(d.action==='failover'){
  if(!j._outage||!rmDemoView(a,j).canFailNow)return bad('Failover is blocked until an outage and a complete recovery point are confirmed.');
  if(d.isolated!==true)return bad('Confirm independently that the original cannot accept writes.');
  if(d.confirm!==j.spec.name)return bad('Confirm the selected job.');
  X.practice.advance(j._outage,true);REPL.serial++;
 }
 if(d.action==='clear'&&j._outage){
  if(j.status.cutoverDone||!a.live.reachable)return bad('Keep this copy protected. Reset the demo for a fresh outage.');
  delete j._outage;
 }
 if(d.action==='save'&&j._outage)return bad('Reset the demo to leave the scripted outage before changing monitoring.');
 if(d.action==='save'){var s=d.settings||{};RMSET[a.id+'|'+j.spec.id]={agent:a.id,job:j.spec.id,mode:s.mode||'oneclick',beatSeconds:+s.beatSeconds||30,missed:+s.missed||10,witness:s.witness||'',vmName:s.vmName||'',switch:s.switch||'',vlan:+s.vlan||0,cluster:!!s.cluster,noStart:!!s.noStart,restart:!!s.restart};}
 return ok({monitor:rmDemoView(a,j)});});
on('/api/repl/targets',function(q){var d=q.data||{};
 if(q.method==='GET'){return ok({targets:clone(REPL.targets)});}
 if(d.action==='add'){var addr=String(d.address||'').trim(),th=String(d.thumbprint||'').trim(),code=String(d.code||'').trim();if(!addr||!th||!code){return bad('Enter the target address, certificate thumbprint, and pairing code.');}var tid='tg-'+(REPL.targets.length+1),nm=String(d.name||'').trim()||addr.split(':')[0].split('.')[0].toUpperCase();REPL.targets.push({id:tid,name:nm,address:addr.indexOf(':')>0?addr:(addr+':44380'),thumbprint:th,folder:'C:\\Received',pushed:false,live:{reachable:true,checked:iso(),info:{ok:true,computer:nm,os:'Windows Server 2022 Standard',version:'3.5.79',isHyperV:false,runningFromVhd:false,folder:'C:\\Received',capabilities:['volsync','boothere','livecut','permanent','netuse']}}});return ok({id:tid,targets:clone(REPL.targets)});}
 if(d.action==='refresh'){
  var found=targetById(d.id);
  if(!found||!found.live.reachable)return bad('The target is unavailable.');
  found.live.lastContact=iso();REPL.serial++;
 }
 if(d.action==='remove'){
  if(VS_REMOTE[d.id]&&VS_REMOTE[d.id].plan&&VS_REMOTE[d.id].plan.native)return bad('Review Native copy status before removing the paired target.');
  REPL.targets=REPL.targets.filter(function(t){return t.id!==d.id;});return ok({targets:clone(REPL.targets)});
 }
 return ok({targets:clone(REPL.targets)});});
on('/api/repl/state',function(){return J(200,replView());});
function demoJob(aid,jid){var a=agentById(aid);return a&&a.live.jobs.filter(function(j){return j.spec.id===jid;})[0];}
on('/api/repl/seed',function(q){var d=q.data||{},gb=1073741824;if(q.method==='GET'){return ok({task:REPL.seed||null});}
 if(d.action==='stop'){if(REPL.seed&&REPL.seed.state==='running'){REPL.seed.state='stopped';REPL.seed.error='stopped; disks not taken in yet are copied in full by the job';REPL.seed.ended=iso();}return ok();}
 var j=demoJob(d.agent,d.job);if(!j){return bad('That job is not on this console.');}if(j.status.initialCopyAt){return bad('Every disk of '+j.spec.name+' was copied once already; its rounds already send only changes.');}
 var checks=(d.disks||[]).map(function(x){var vhdx=/\.vhdx$/i.test(x.from||''),okx=/\.(vhdx|vhd|vmdk|qcow2|img|raw|vdi)$/i.test(x.from||'');return {from:x.from,target:'D:\\Received\\'+x.target,format:vhdx?'vhdx':'vmdk',formatName:vhdx?'VHDX':'VMDK',variant:'dynamic',virtualSize:250*gb,fileSize:181*gb,dataBytes:180*gb,canInPlace:vhdx,inPlaceWhy:vhdx?'':'only a VHDX can be used as it is; this one is read into a new VHDX',problems:okx?[]:['That is not a disk image this application reads (VHDX, VHD, VMDK, qcow2, VDI or raw).'],notes:[],ok:okx};});
 if(d.action==='check'){return ok({checks:checks,jobName:j.spec.name,folder:'D:\\Received'});}
 if(d.action==='seed'){if(String(d.confirm||'').toLowerCase()!==j.spec.name.toLowerCase()){return bad('Confirm with the job\'s name.');}if(REPL.seed&&REPL.seed.state==='running'){return bad('A restored copy is being taken in now.');}
  var t=REPL.seed={agent:d.agent,job:d.job,jobName:j.spec.name,state:'running',step:'Reading the restored copy to know what it holds',done:0,total:180*gb,started:iso(),paused:true,disks:(d.disks||[]).map(function(x){return {target:x.target,from:x.from,state:'running'};})};
  var step=function(){if(REPL.seed!==t||t.state!=='running'){return;}t.done=Math.min(t.total,t.done+36*gb);if(t.done>=t.total){t.state='done';t.ended=iso();t.disks.forEach(function(x){x.state='done';});return;}setTimeout(step,1500);};setTimeout(step,1500);return ok({task:t});}
 return bad('Unknown action.');});
on('/api/repl/local',function(){return ok({selected:true,path:'C:\\ClusterStorage\\Volume2\\Replicas'});});
on('/api/repl/runbook',function(){return ok({path:'D:\\Reports\\Replication-Runbook.html',docx:'D:\\Reports\\Replication-Runbook.docx'});});
on('/api/repl/receiverpush',function(q){var c=String(q.data.computer||'').trim();if(!c){return bad('Type the new computer\'s name.');}var fo=String(q.data.folder||'').trim();if(fo&&!/^[A-Za-z]:\\./.test(fo)){return bad('The folder was not accepted: give a full folder path on a drive of that computer, such as D:\\Received.');}var tid='tg-'+(REPL.targets.length+1),up=c.toUpperCase(),th='5f3a9c1e7b2d4a6080c1e2f3a4b5c6d7e8f90123456789abcdef0123456789ab';REPL.targets.push({id:tid,name:up,address:'192.0.2.60:44380',thumbprint:th,folder:fo||'C:\\Received',pushed:true,live:{reachable:true,checked:iso(),info:{ok:true,computer:up,os:'Windows Server 2022 Standard',version:'3.3.0',isHyperV:false,runningFromVhd:false,folder:fo||'C:\\Received',capabilities:['volsync','boothere','livecut','permanent','netuse']}}});return ok({targetId:tid,computer:up,address:'192.0.2.60',addresses:['192.0.2.60'],port:44380,folder:fo||'C:\\Received',thumbprint:th,code:'ABCDE-FGHJK-LMNPQ-RSTUV'});});
on('/api/repl/findagents',function(q){var all=[{name:'APP02',dns:'app02.example.com',host:'app02.example.com',os:'windows',port:44390,version:'3.5.29',thumbprint:'4F:1A:9C:22:7E:0B:D3:56:81:AA:0C:4E:93:17:B2:6D:5A:F0:3C:88:21:9E:47:D1:06:BB:72:E5:1F:C9:30:84'},{name:'WEB03',dns:'web03.example.com',host:'web03.example.com',os:'windows',port:44390,version:'3.5.27',thumbprint:'9B:24:E0:71:3D:C8:5F:16:A2:6E:0D:B9:47:83:F1:2C:65:DA:08:BF:34:91:7A:E3:C5:12:58:0E:AD:76:4B:F2'}];var h=String(q.data.host||'').toLowerCase();var list=all.filter(function(a){return !h||a.host.indexOf(h)===0||a.name.toLowerCase()===h;}).map(function(a){var known=REPL.agents.filter(function(x){return x.name===a.name;})[0];var o=clone(a);if(known){o.known=known.id;}return o;});return ok({agents:list});});
on('/api/repl/push',function(q){var rawHosts=q.data.hosts!=null?q.data.hosts:q.data.host;var hosts=(Array.isArray(rawHosts)?rawHosts:String(rawHosts||'').split(/[\s,;]+/)).filter(Boolean);if(!hosts.length){return bad('Type at least one server.');}
 var user=String(q.data.user||'').trim(),pw=String(q.data.password||''),remember=!!q.data.remember,held=!!q.data.held;
 if(held&&!REPL.heldAccount){return bad('The drive copies do not hold that account\'s password anymore. Pair again and type the password.');}
 REPL.pushing=true;REPL.pushLog=[hhmmss()+'  Installing the agent on '+hosts.length+' server(s) with '+(held?(REPL.heldAccount.user+', the account its drive copies use'):user?'the account you typed (not saved)':'your current sign-in')+'.'];REPL.pushResults=null;var lines=[];
 hosts.forEach(function(h){lines.push(h+': connecting through PowerShell remoting'+(held?' as '+REPL.heldAccount.user:'')+'.',h+': sending the agent (38.2 MB) inside the remoting session.',h+': checking the copy and running the agent\'s setup on the server.',h+': the agent service is installed and running.',h+': the agent is installed and answering.');});
 var i=0;var iv=setInterval(function(){if(i<lines.length){REPL.pushLog.push(hhmmss()+'  '+lines[i]);i++;return;}clearInterval(iv);REPL.pushing=false;REPL.pushResults=hosts.map(function(h){return {host:h,ok:true,text:'Installed.'};});
  if(remember&&user&&pw&&X.VM&&X.VM.remember){X.VM.remember.enabled=true;REPL.pushLog.push(hhmmss()+'  Remember sign-ins is on, so the password typed for '+user+' is kept encrypted for this Windows account and an update never asks for it again.');}
  hosts.forEach(function(h){var short=h.split('.')[0].toUpperCase();var ex=REPL.agents.filter(function(a){return a.name.toUpperCase()===short||String(a.address||'').split(':')[0].toLowerCase()===h.toLowerCase();})[0];if(!ex){REPL.agents.push({id:'ag'+(REPL.agents.length+1),name:short,address:h+':44390',thumbprint:'',os:'windows',pushed:true,live:{reachable:true,checked:iso(),version:'3.3.0',computer:short,platform:'Windows Server 2022 Standard',jobs:[],alerts:[]}});}});REPL.serial++;},700);
 return J(202,{ok:true});});
on('/api/repl/agent',function(q){var d=q.data,a=agentById(d.id||d.agent);
 if(d.action==='migration-evidence')return X.jobEvidence.preflight(a);
 if(d.action==='refresh'&&a&&a.live.reachable){a.live.lastContact=iso();REPL.serial++;return ok();}
 if(d.action==='services'){
  if(!a||!a.live||!a.live.reachable){return bad('The source is not connected.');}
  if(a.id==='ag2'){return bad('Update the source agent to list services.');}
  if(a.os==='linux'){return ok({agent:a.id,services:[
   {name:'nginx.service',display:'Web server',state:'Running'},
   {name:'postgresql.service',display:'PostgreSQL',state:'Running'},
   {name:'systemd-journald.service',display:'System journal',state:'Running',blocked:'Protected system service.'}
  ]});}
  var services=[
   {name:'W3SVC',display:'World Wide Web Publishing Service',state:'Running'},
   {name:'Spooler',display:'Print Spooler',state:'Stopped'},
   {name:'SIMMReplicationAgent',display:'SIMM Replication Agent',state:'Running',blocked:'Required by SIMM.'},
   {name:'LanmanServer',display:'Server',state:'Running',blocked:'Protected system or connectivity service.'}
  ];
  if(a.id==='ag1'){services=services.concat([
   {name:'MSSQLSERVER',display:'SQL Server (MSSQLSERVER)',state:'Running',dependents:['SQLSERVERAGENT']},
   {name:'SQLSERVERAGENT',display:'SQL Server Agent (MSSQLSERVER)',state:'Running'},
   {name:'MSSQL$REPORTS',display:'SQL Server (REPORTS)',state:'Running',dependents:['SQLAgent$REPORTS']},
   {name:'SQLAgent$REPORTS',display:'SQL Server Agent (REPORTS)',state:'Running'}
  ]);}
  return ok({agent:a.id,services:services});
 }
 if(d.action==='disks'){
  var systemSize=a&&a.id==='ag4'?250.1:80;
  return ok({disks:[{id:'0',size:GB(systemSize),system:true,identity:'gpt:demo-os',serial:'DEMO-0001',bus:'SAS',volumes:[{name:'v1',mounts:[],fileSystem:'FAT32',length:104857600},{name:'v2',mounts:['C:\\'],fileSystem:'NTFS',length:GB(systemSize-0.1)}]},{id:'1',size:GB(400),system:false,identity:'gpt:demo-data',serial:'DEMO-0002',bus:'SAS',volumes:[{name:'v3',mounts:['D:\\'],fileSystem:'NTFS',length:GB(399.9)}]},{id:'2',size:GB(1000),system:false,serial:'DEMO-USB1',bus:'USB',removable:true,model:'Example Backup Drive',volumes:[{name:'v4',mounts:['F:\\'],fileSystem:'NTFS',length:GB(999.9)}]}]});
 }
 if(d.action==='receiverdisks'){var tg=d.target?targetById(d.target):(REPL.targets||[]).filter(function(t){return d.address&&t.address.toLowerCase()===String(d.address).toLowerCase();})[0];if(tg){return ok({from:'agent',address:tg.address,folder:true,disks:[]});}
  // A receiver not paired here was booted from receiver media: it writes the new machine's disks.
  return ok({from:d.id?'agent':'console',address:d.address,folder:false,disks:[{name:'disk-0',label:'Disk 0, QEMU HARDDISK',size:GB(100),sectorSize:512},{name:'disk-1',label:'Disk 1, QEMU HARDDISK',size:GB(500),sectorSize:512},{name:'disk-2',label:'Disk 2, QEMU HARDDISK',size:GB(1200),sectorSize:512}]});}
 if(['forget','uninstall'].includes(d.action)&&a&&a.live.jobs.some(function(j){return j.status.native;})){
  return bad('Review Native copy status before removing the paired source.');
 }
 if(d.action==='forget'){REPL.agents=REPL.agents.filter(function(x){return x!==a;});REPL.serial++;return ok();}
 if(d.action==='uninstall'){if(!a){return bad('That agent is no longer listed. Refresh the list.');}var nm=a.name,u={id:a.id,name:nm,target:nm,running:true,started:iso(),log:[]};REPL.uninstall=u;
  var steps=[nm+': connecting through PowerShell remoting as this Windows account.',nm+': removing the agent.',nm+': the agent was removed and taken off the list.'],k=0;
  var iv2=setInterval(function(){if(k<steps.length){u.log.push(hhmmss()+'  '+steps[k]);k++;return;}clearInterval(iv2);u.running=false;u.ok=true;u.ended=iso();REPL.agents=REPL.agents.filter(function(x){return x!==a;});REPL.serial++;},900);
  return J(202,{ok:true,started:true});}
 if(d.action==='install-here'){REPL.here={installed:true,running:true,port:d.port||44390};return ok({computer:'SRC01.example.com',server:'SRC01.example.com'+(d.port?':'+d.port:''),address:'192.0.2.31',port:d.port||44390,thumbprint:'3F9A11223344556677889900AABBCCDDEEFF0011',key:'demo-key-not-real-0001'});}
 if(d.action==='clear-uninstall'){if(REPL.uninstall&&!REPL.uninstall.running){REPL.uninstall=null;}return ok();}
 if(d.action==='add'){REPL.agents.push({id:'ag'+(REPL.agents.length+1),name:d.name||d.address,address:d.address,thumbprint:d.thumbprint||'',os:'windows',pushed:false,live:{reachable:true,checked:iso(),version:'3.3.0',computer:d.name||'',platform:'Windows Server 2022',jobs:[],alerts:[]}});REPL.serial++;return ok();}
 return ok();});
// One to many and chains (rule 221): the demo keeps the targets without their
// codes and shows each as in sync, and a chained receiver as passed on.
function demoFanout(j){var sp=j.spec,hide=function(r){if(!r||!r.address){return undefined;}var o=clone(r);delete o.code;if(o.then){o.then=hide(o.then);}return o;};
 if(sp.receiver){sp.receiver=Object.assign({},sp.receiver);delete sp.receiver.code;sp.receiver.then=hide(sp.receiver.then);}
 sp.also=(sp.also||[]).map(function(t,i){return {id:t.id||('f0f0f0f0f0f0f0f'+i),name:t.name||('Target '+(i+2)),receiver:hide(t.receiver)};});
 var done=function(r){return r&&r.then?{to:r.then.address,state:'done',at:iso(now()-60000)}:undefined;};
 (j.status.disks||[]).forEach(function(x){x.forward=done(sp.receiver);});
 j.status.also=sp.also.map(function(t){return {id:t.id,name:t.name,address:t.receiver.address,state:'ok',recoveryPoint:j.status.recoveryPoint||iso(),lastSent:52428800,disks:(sp.disks||[]).map(function(x){return {target:x.target,forward:done(t.receiver)};})};});}
// The Windows job prepares the receiving installation. A disk-only job
// leaves a complete point for Start VMs from copies. Its VM does not exist yet.
function cutDestination(a,j){
 var ids=[''].concat(Object.keys(VS_REMOTE));
 for(var i=0;i<ids.length;i++){
  var tid=ids[i],store=vsStore(tid),p=store.plan;
  if(p&&p.agent===a.id&&p.job===j.spec.id)return {tid:tid,store:store};
 }
 return null;
}
function showLiveSteps(dest,cv){
 if(!dest)return;
 dest.store.cutover=cv;
 var t=dest.tid&&targetById(dest.tid);
 if(t&&t.live&&t.live.info){
  t.live.info.liveCut=cv;t.live.info.liveCutRunning=!!(cv&&cv.running);
 }
}
function startJobCut(a,j,review){
 var dest=cutDestination(a,j),st=j.status,pl=dest&&dest.store.plan;
 if(j._held||j._outage||j._rehearsal||j._cut||!a.live.reachable||st.cutoverDone&&st.cutoverDone!==X.ZERO||
    !['idle','paused'].includes(st.state)||(!pl&&(!availableJob(j)||!st.disks.length))){
  return 'Wait for a complete idle copy and an answering source.';
 }
 if(pl){
  var check=driveReview(a,j,dest.tid,dest.store);
  if(check.decision!=='ready'||(review&&check.revision!==review))return 'Review the completed drives and try again.';
 }
 delete j.spec.cutoverAt;
 var down=pl?pl.shutdown!==false:j.spec.shutdownAfterCutover;
 var steps=[
  {id:'stop',title:'Stop the selected services',detail:(j.spec.stopServices||[]).join(', ')||'None selected'},
  {id:'final',title:pl?'Finish and verify all mapped drives':'Verify the final disk round'},
  {id:'shutdown',title:down?'Shut down the source':'Leave shutdown to the operator'}
 ];
 if(pl){
  steps.push({id:'prepare',title:'Prepare the target to start from the copy'});
  if(pl.restart&&down)steps.push({id:'restart',title:'Restart the isolated target into its copy'});
 }
 var cv={agent:a.id,job:j.spec.id,steps:steps,running:true,done:false};
 j._cut={dest:dest,cv:cv,step:0,ticks:0,down:down,auto:!!(pl&&pl.restart&&down)};
 st.state='cutting-over';st.phase=steps[0].title;st.message=st.phase;
 steps[0].state='running';showLiveSteps(dest,cv);REPL.serial++;
 return '';
}
function tickJobCut(a,j){
 var c=j._cut,cv=c.cv,st=j.status,steps=cv.steps,p=steps[c.step];
 if(++c.ticks%2)return;
 if(c.dest&&p.id==='final'&&j._stopAtFinal){
  delete j._stopAtFinal;delete j._cut;delete j._fingerprint;
  p.state='failed';p.detail='Simulated read error on D: before source shutdown.';
  cv.running=false;cv.error='Final copy failed. Source services restored. The job is paused and the previous stage is retained.';
  steps.splice(c.step+1);
  steps.push({id:'restore',title:'Verify the source services',state:'done',
    detail:(j.spec.stopServices||[]).map(function(s){return s+' running';}).join(', ')});
  showLiveSteps(c.dest,cv);demoJobPause(a.id,j,true);
  st.phase='';st.message=cv.error;X.demoToast(cv.error);return;
 }
 p.state='done';
 if(p.id==='final'){
  st.recoveryPoint=iso();st.lastEnd=iso();st.rounds++;j.rpoSeconds=0;
  if(c.dest)c.dest.store.plan.pairs.forEach(function(pair){
   if(pair.dest){pair.lastPass=pair.lastOk=pair.finalAt=st.recoveryPoint;}
  });
 }
 c.step++;
 if(c.step<steps.length){
  var next=steps[c.step];next.state='running';st.phase=next.title;st.message=st.phase;
  if(c.down&&next.id==='shutdown')c.shutdownAt=iso();
 }else{
  cv.running=false;cv.done=true;
  st.state='cut-over';st.cutoverDone=iso();st.phase='';
  if(c.dest){
   showLiveSteps(c.dest,cv);
   c.dest.store.plan.paused=true;
   j._return={review:uuid(),step:c.auto?'moved':c.down?'off':'original',dest:c.dest};
   if(c.auto&&X.jobEvidence)X.jobEvidence.receipt(j,c.shutdownAt);
   st.message=c.auto?'The target restarted into its copy. The original is off.':
    c.down?'The final copy is ready. Restart the target when ready.':'The final copy is ready. Shut down and isolate the source before restarting the target.';
  }else{
   j._return={review:uuid(),step:c.down?'off':'original'};
   st.message='The final disk round is complete. '+(c.down?'The source was shut down.':'Confirm the original is off before starting a replacement.');
  }
  delete j._cut;
 }
 REPL.serial++;
}
// Exercise all three steps in the real live-move rollback dialog using only
// the reviewed fictional job. Never inspect or save power-controller inputs.
on('/api/repl/livetarget-rollback',function(q){
 var d=q.data||{},a=agentById(d.agent),j=a&&a.live.jobs.find(function(x){return x.spec.id===d.job;});
 var r=j&&j._return;
 if(!r||d.computer!==a.name||j._held)return bad('Check the original job and its replacement before rolling back.');
 if(d.action!=='state'){
  if(d.reviewed!==r.review||!['none','saved'].includes(d.writes))return bad('Review the move and account for any new writes first.');
  if(d.action==='leave'&&r.step==='moved'){
   r.step='off';r.note='The replacement is back in its own Windows. Confirm isolation before powering on the original.';
  }else if(d.action==='power'&&r.step==='off'&&d.isolated){
   r.step='original';r.note='The original answers. Confirm its services and restore only what the cutover stopped.';
  }else if(d.action==='rollback'&&r.step==='original'&&d.isolated){
   r.step='paused';r.note='Services restored on the original. Replication stays paused. The staged copy is retained.';
   showLiveSteps(r.dest,null);demoJobPause(a.id,j,true);
   delete j.status.cutoverDone;j.status.message=r.note;
  }else return bad('Check which server answers and verify replacement isolation first.');
  r.review=uuid();REPL.serial++;
 }
 var services=j.spec.stopServices||[],states={};
 services.forEach(function(s){states[s]=r.step==='paused'?'running':'stopped';});
 return ok({state:{review:r.review,computer:a.name,answering:r.step!=='off',moved:r.step==='moved',powerReady:r.step==='off',
  jobState:j.status.state,jobMessage:j.status.message,services:services,serviceStates:states,version:a.live.version,
  note:r.note||'Review any data written since the cutover. Use fictional details only.'}});
});
on('/api/repl/job',function(q){var d=q.data,a=agentById(d.agent);if(!a){return bad('That agent is not in the console.');}
 var id=d.action==='save'&&d.spec?d.spec.id:d.id;
 var j=a.live.jobs.filter(function(x){return x.spec.id===id;})[0];
 if(j&&X.jobEvidence&&d.reviewed&&['cutover','schedule','rehearse'].includes(d.action)){
  d.reviewed=X.jobEvidence.reviewed(a,j,d.reviewed);
  if(!d.reviewed)return bad('This job has changed. Review the copy before continuing.');
 }
 if(j&&j.status.native&&d.action!=='log')return bad('Open Native copy status and verify the handoff before changing this job.');
 if(j&&(j._rehearsal||j._outage||j._held||j._cut&&d.action!=='cancel-cutover')&&d.action!=='log')return bad('This exercise owns the selected copy. Finish the exercise or reset the demo.');
 if(j&&j.status.rehearsing&&d.action!=='log'){return bad('Wait for the source services to return.');}
 if(d.action==='rehearse'&&j&&j.spec.id==='j-app03'){return X.migrationExamples.rehearse(d,j);}
 if(d.action==='save'){var spec=d.spec||{};
  if(id&&!j){return bad('That job no longer exists.');}
  if(spec.noStopFor&&(spec.noStopFor!==a.id||spec.stopServices?.length))return bad('Review the service decision on the selected source.');
  if(j){
   if(Object.hasOwn(spec,'stopServices'))delete j.spec.noStopFor;
   if(Object.hasOwn(spec,'receiver'))delete j.spec.fixedDisks;
   Object.assign(j.spec,spec);demoFanout(j);REPL.serial++;return ok({job:stripJob(j)});}
  var sizes=(spec.disks||[{source:'0'}]).map(function(x,i){return i?GB(400):GB(80);});var nj=job('j-'+Math.random().toString(16).slice(2,10),spec.name||(a.name+' to HV01'),sizes,{});Object.assign(nj.spec,spec,{id:nj.spec.id});
  if(d.local){nj.spec.receiver={address:'192.0.2.40:44380',thumbprint:'3F9A6C0E1B7D4A25C8E0F13B6A9D2C4E7F0A1B3C5D7E9F2A4C6E8B0D1F3A5C7E'};}
  else if(d.target){var tg=targetById(d.target);if(tg){nj.spec.receiver={address:tg.address,thumbprint:tg.thumbprint};}}
  demoFanout(nj);nj.status.state='syncing';nj.status.lastStart=iso();nj._seedLeft=true;a.live.jobs.push(nj);REPL.serial++;return ok({job:stripJob(nj)});}
 if(!j){return bad('That job no longer exists.');}
 if(d.action==='log'){return ok({lines:[stamp(now()-2*86400000)+'  Round 1 (first full copy) finished in 41 minutes.',stamp(Date.parse(j.status.lastEnd)||now())+'  Round '+j.status.rounds+' finished in '+j.status.lastDurationSeconds+' seconds; recovery point '+stamp(Date.parse(j.status.recoveryPoint)||now())+'. Change tracking read 1.9 GB of NTFS changes.']});}
 if(['cutover','rehearse','delete','finish-by-hand'].indexOf(d.action)>=0&&String(d.typed||'').toLowerCase()!==j.spec.name.toLowerCase()){return bad('Confirm with the job\'s name, '+j.spec.name+'.');}
 if(d.action==='rehearse'||d.rehearseFailFinal)return rehearseRecovery(a,j,d);
 if(d.action==='schedule'){
  if(!Number.isFinite(Date.parse(d.at))||!['idle','paused'].includes(j.status.state))return bad('Choose a valid cutover time on an idle job.');
  j.spec.cutoverAt=d.at;REPL.serial++;return ok();
 }
 if(d.action==='pause'||d.action==='resume'){
  if(j.status.state==='cut-over')return bad('Review rollback before resuming this job.');
  demoJobPause(a.id,j,d.action==='pause');return ok();
 }
 if(d.action==='sync'||d.action==='rescan'){if(j.status.state==='idle'||j.status.state==='error'){j.status.nextRun=iso(now()+1000);}return ok();}
 if(d.action==='clear'){a.live.alerts.forEach(function(x){x.cleared=true;});return ok();}
 if(d.action==='cutover'){var refusal=startJobCut(a,j,d.reviewed);return refusal?bad(refusal):ok();}
 if(d.action==='cancel-cutover'){
  if(j._cut&&j._cut.step>1)return bad('The final pass has finished. Review the target before rollback.');
  delete j.spec.cutoverAt;
  if(j._cut){
   showLiveSteps(j._cut.dest,null);delete j._cut;
   j.status.phase='';demoJobPause(a.id,j,true);
   j.status.message='Cutover canceled. Services are restored and the job is paused.';
  }
  return ok();
 }
 if(d.action==='finish-by-hand'){j.status.state='cut-over';j.status.cutoverDone=iso();j._return={review:uuid(),step:'off'};return ok();}
 if(d.action==='delete'){a.live.jobs.splice(a.live.jobs.indexOf(j),1);return ok();}
 return ok();});
tickers.push(function(){var t=now();REPL.agents.forEach(function(a){a.live.checked=iso();a.live.jobs.forEach(function(j){var st=j.status;
 if(j._rehearsal){tickRehearsal(j);return;}
 if(j._outage){tickOutage(a,j);return;}
 if(st.recoveryPoint&&st.recoveryPoint!==X.ZERO){j.rpoSeconds=Math.round((t-Date.parse(st.recoveryPoint))/1000);}
 if(j._cut){tickJobCut(a,j);return;}
 if(j.spec.cutoverAt&&j.spec.cutoverAt!==X.ZERO&&Date.parse(j.spec.cutoverAt)<=t&&st.state==='idle'){
  var problem=startJobCut(a,j);
  if(!problem)return;
  st.message=problem;
 }
 if(st.state==='paused'||st.state==='cut-over'||st.state==='held'){return;}
 if(j._transferDemo&&X.migrationExamples.advanceTransfer(j)){return;}
 if(j.spec.filesOnly&&st.disks.length===0){
  // File passes are timed by the target. An empty disk round must never
  // count as another recovery point or invalidate an open review.
  if(st.state==='idle'&&Date.parse(st.nextRun)<=t){
   var destination=cutDestination(a,j);
   if(destination&&!destination.store.running)demoStartFiles(destination.store,false);
   st.nextRun=iso(t+Math.max(1,destination&&destination.store.plan.every||5)*MIN);
  }
  return;
 }
 if(st.state==='idle'&&Date.parse(st.nextRun)<=t){st.state='syncing';st.lastStart=iso();st.disks.forEach(function(d){d.done=0;d.read=0;d.sent=0;});j._round={need:j._seedLeft?null:GB(rnd(0.3,2))};}
 if(st.state==='syncing'){var seed=!!j._seedLeft,allDone=true;st.disks.forEach(function(d,i){var used=j._used[i];var step=seed?Math.max(GB(3),used/30):d.size/6;d.done=Math.min(d.chunks,d.done+Math.ceil(step/4194304));d.read=Math.round(Math.min(seed?used:d.size,d.done*4194304));d.sent=seed?Math.round(d.read*0.55):Math.round((j._round&&j._round.need||GB(1))*d.done/d.chunks/st.disks.length);if(d.done<d.chunks){allDone=false;}});
  if(allDone){st.rounds++;st.lastEnd=iso();st.lastDurationSeconds=Math.round((t-Date.parse(st.lastStart))/1000);st.recoveryPoint=iso(Date.parse(st.lastStart));st.lastSent=st.disks.reduce(function(s,d){return s+d.sent;},0);st.totalSent+=st.lastSent;st.state='idle';st.nextRun=iso(t+45000);st.consistent=true;st.disks.forEach(function(d){d.passes++;});
   if(seed){st.initialCopyAt=iso();delete j._seedLeft;a.live.alerts.push({id:a.live.alerts.length+1,time:iso(),job:j.spec.id,jobName:j.spec.name,level:'info',kind:'initial',text:'The initial copy of '+j.spec.name+' is complete. It can be tested and cut over.',cleared:true});}
   st.message='Up to date as of '+hhmmss()+'. Next round at '+hhmmss(t+45000)+'.';}}
});});});

/* ---------- Start VMs from copies (agent replicas on this host) ---------- */
var FAIL={failovers:[]};
// A held replica belongs to one test or production VM. Ending that VM's
// test must leave all other holds, completed points and paused jobs alone.
function takeCopies(a,j,mode,name,disks){
 var st=j.status;
 var f={id:'f-'+uuid(),mode:mode,name:name,vmId:uuid(),copies:disks.slice(),recoveryPoint:st.recoveryPoint,started:iso()};
 FAIL.failovers.push(f);
 j._holdId=f.id;j._held=mode+' failover '+name;
 if(mode==='test'){
  j._priorState=st.state;st.state='held';
  if(X.jobEvidence)X.jobEvidence.hyperV(a,j,f,'running');
 }else{
  st.state='cut-over';st.cutoverDone=iso();delete j._return;
  X.recordCutover({name:name,hyperVId:f.vmId,host:'HV01',method:'copies',agent:a.id,job:j.spec.id});
 }
 REPL.serial++;
 return f;
}
function releaseCopies(f){
 FAIL.failovers=FAIL.failovers.filter(function(x){return x!==f;});
 REPL.agents.forEach(function(a){a.live.jobs.forEach(function(j){
  if(j._holdId!==f.id)return;
  if(f.mode==='test'&&X.jobEvidence)X.jobEvidence.hyperV(a,j,f,'removed');
  delete j._holdId;delete j._held;
  if(f.mode==='test'&&j.status.state==='held'){
   j.status.state=j._priorState||'idle';
   if(j.status.state==='idle'){j.status.nextRun=iso(now()+5000);}
  }
  delete j._priorState;
 });});
 REPL.serial++;
}
function findCopyJob(disks){
 if(!Array.isArray(disks)||!disks.length||new Set(disks).size!==disks.length)return null;
 var found=[];
 REPL.agents.forEach(function(a){a.live.jobs.forEach(function(j){
  if(disks.every(function(d){return j.status.disks.some(function(x){return x.target===d;});}))found.push({a:a,j:j});
 });});
 return found.length===1?found[0]:null;
}
function availableJob(j){
 var st=j.status;
 return !!(st.initialCopyAt&&st.initialCopyAt!==X.ZERO&&st.recoveryPoint&&st.recoveryPoint!==X.ZERO&&st.rounds&&
   !j._held&&!j._cut&&!j._outage&&!j._rehearsal&&['idle','paused','cut-over'].includes(st.state));
}
function copies(){var list=[];REPL.agents.forEach(function(a){a.live.jobs.forEach(function(j){j.status.disks.forEach(function(d,i){var seeded=j.status.initialCopyAt&&j.status.initialCopyAt!==X.ZERO;list.push({name:d.target,size:d.size,complete:!!seeded&&j.status.state!=='syncing',verified:false,round:j.spec.id+'@'+j.status.recoveryPoint,job:j.spec.id,recoveryPoint:j.status.recoveryPoint,updated:iso(),busy:j.status.state==='syncing',generation:i===0?2:1,held:j._held||undefined,machine:i===0?{name:a.name,cpus:8,memoryMB:65536,firmware:'uefi',adapters:1,addresses:['192.0.2.40']}:undefined});});});});return list;}
/* Make this computer the moved server: the demo is a Hyper-V host, so the card checks a copy and stops at its findings. */
var BH={record:null,last:null,permanent:{}};
// A separate target for the post-cutover exercise. These entries describe
// fictional disks. Formatting a disk in the model consumes its empty slot,
// even when the operator subsequently undoes the preparation.
var permExample={vhd:true,empty:[1,2,3],view:{},old:[],failed:false};
function permanentExample(q,d,comp){
 var ex=permExample,view=ex.view,rec=view.record||{},ready=rec.state==='prepared',done=rec.state==='finished';
 var folder='F:\\Received',boot=folder+'\\WEB01-disk0.vhdx',data=folder+'\\WEB01-disk1.vhdx';
 if(q.method==='GET')return J(200,{ok:true,folder:folder,computer:comp,administrator:true,runningFromVhd:ex.vhd,
  copies:[],running:'',lines:[],permanent:view,oldFiles:ex.old});
 if(d.action==='check-permanent'&&ex.vhd){
  view.check={ok:true,computer:comp,windows:'Windows Server 2022 Standard',uefi:true,runningFromVhd:true,bootVhdx:boot,
   hostVolume:'F:',hostFileSystem:'NTFS',vhdUsedBytes:68*G,hostFreeBytes:320*G,needBytes:72*G,
   dataDisks:[{image:data,letters:'D',usedBytes:100*G,needBytes:101*G}],
   emptyDisks:ex.empty.map(function(n){return {number:n,sizeBytes:(n===1?64:256)*G,friendlyName:'Sample disk '+n};}),
   blocks:[],notes:['Demo only. A disk selected for this exercise stays formatted after Undo.']};
  return ok();
 }
 if(d.confirm!==comp)return bad('Confirm the selected computer before continuing.');
 if(d.action==='prepare-permanent'&&ex.vhd&&!ready){
  var c=view.check,sel=(d.mappings||[])[0],nums=d.confirmDisks||[];
  if(!c||!sel||d.mappings.length!==1||sel.image!==data||nums.length!==1||nums[0]!==sel.diskNumber||
     !ex.empty.includes(sel.diskNumber)||!c.emptyDisks.some(function(e){return e.number===sel.diskNumber&&e.sizeBytes>=c.dataDisks[0].needBytes;})){
   return bad('Review the data VHDX, available capacity and selected empty disk.');
  }
  ex.empty=ex.empty.filter(function(n){return n!==sel.diskNumber;});
  view.record={state:'prepared',preparedAt:iso(),bootVhdx:boot};delete view.check;
 }else if(d.action==='undo-permanent'&&ex.vhd&&(ready||rec.state==='failed')){
  rec.state='undone';rec.removed=true;delete view.check;
  X.demoToast('Preparation undone. The data VHDX is attached again. The physical disk retains its data.');
 }else if(d.action==='restart'&&ready){
  delete view.check;
  if(!ex.failed&&new URL(location.href).searchParams.get('scenario')==='offlineCopy'){
   ex.failed=true;rec.state='failed';rec.putBack=true;rec.error='Simulated copy failure. WEB01 returned to its VHDX.';
  }else{
   rec.state='finished';ex.vhd=false;ex.old=[boot,data];
  }
  X.demoToast('Simulated restart of WEB01. '+(ex.vhd?'The VHDX fallback started.':'The physical volume started. Both VHDX files remain.'));
 }else if(d.action==='cleanup-permanent'&&done&&!ex.vhd){
  rec.cleaned=true;rec.state='cleaned';ex.old=[];
 }else return bad('Recheck the current boot volume and the permanent move record.');
 return ok();
}
on('/api/repl/boothere',function(q){var d=q.data||{},cs=copies().filter(function(c){return /\.vhdx$/i.test(c.name);}),tid=q.query.get('target')||'',tg=tid?targetById(tid):null,comp=(tg&&tg.live&&tg.live.info&&tg.live.info.computer)||tg&&tg.name||'HV01',fld=(tg&&tg.folder)||'D:\\Migration\\Received',hv=tg?!!(tg.live&&tg.live.info&&tg.live.info.isHyperV):true;
 if(tid==='tg-permanent'&&tg)return permanentExample(q,d,comp);
 if(q.method==='GET'){return J(200,{ok:true,folder:fld,computer:comp,administrator:true,runningFromVhd:false,copies:cs,running:'',runningCopy:'',lines:[],record:BH.record,last:BH.last,lastError:'',permanent:BH.permanent});}
 if(d.action==='check'){var c=cs.filter(function(x){return x.name===d.copy;})[0]||{size:107374182400};BH.last={ok:true,facts:{computer:comp,windows:'Windows Server 2022 Standard',uefi:true,volume:fld.slice(0,2)||'D:',fileSystem:'NTFS',imageBytes:Math.round(c.size*0.4),virtualBytes:c.size,freeBytes:3298534883328,needBytes:Math.round(c.size*0.6)+68719476736,disks:cs.filter(function(x){return x.round===c.round;}).map(function(x,i){return {image:fld+'\\'+x.name,windows:i===0,volume:fld.slice(0,2)||'D:',imageBytes:Math.round(x.size*0.4),virtualBytes:x.size};}),blocks:hv?['This computer is a Hyper-V host. Start the moved server as a VM here instead: choose the copy above and Create the VM.']:[],notes:[]}};return J(200,{ok:true});}
 if(d.action==='check-permanent'){BH.permanent.check={ok:true,computer:comp,windows:'Windows Server 2022 Standard',uefi:true,runningFromVhd:false,dataDisks:[],emptyDisks:[],blocks:['This computer is not running from a virtual disk copy now.'],notes:[]};return J(200,{ok:true});}
 if(d.action==='prepare-permanent'||d.action==='undo-permanent'||d.action==='cleanup-permanent'){return J(400,{error:'The selected server is not booted from a virtual disk copy in this demo.'});}
 return J(400,{error:hv?'This computer is a Hyper-V host. Start the moved server as a VM from the copies instead.':'Prepared demo check only.'});});
/* Protect in reverse: the demo writes no media; it keeps one record per job and walks it through its states. */
var RV={records:[]};
on('/api/repl/reverse',function(q){var d=q.data;
 if(q.method==='GET'){var logs={};RV.records.forEach(function(r){logs[r.id]=['Failback media written to '+(r.media||'the output folder')+'.'];});return J(200,{ok:true,records:RV.records,building:{},logs:logs});}
 var disks=[{source:'0',size:107374182400,identity:'gpt:5d0c1a3e-2b44-4f61-9c0a-7e1d2f3a4b5c',system:true},{source:'1',size:536870912000,identity:'mbr:1a2b3c4d'}];
 var find=function(){return RV.records.filter(function(r){return r.id===d.id;})[0];};
 if(d.action==='plan'){return J(200,{ok:true,server:'APP01',job:d.job,reverseName:'APP01 back to original',disks:disks});}
 if(d.action==='media'){var r={id:'rv'+(RV.records.length+1),agent:d.agent,job:d.job,name:'APP01',server:'APP01',target:d.target,state:'media',disks:disks,sealed:true,media:'C:\\Users\\Demo\\Documents\\Server Inventory and Migration Manager\\Failback\\Failback-rv'+(RV.records.length+1)+'.iso',createdAt:iso()};RV.records.push(r);return J(200,{ok:true,record:r});}
 var rec=find();if(!rec){return J(404,{error:'That reverse protection is no longer listed. Open it again from the job.'});}
 if(d.action==='connect'){rec.state='protecting';rec.receiver=(d.address||'192.0.2.60')+':44380';rec.reverseJob='rv-'+rec.job;rec.disks=disks.map(function(x,i){return Object.assign({},x,{target:'disk-'+i});});return J(200,{ok:true,record:rec,notes:[]});}
 if(d.action==='cancel'||d.action==='finish'){rec.state=d.action==='finish'?'done':'cancelled';rec.media='';rec.sealed=false;return J(200,{ok:true,record:rec});}
 return J(400,{error:'Unknown action.'});});
/* DNS at cutover for agent jobs (rule 223): the demo reads a fictional DNS server and changes nothing real. */
var JD={};
on('/api/repl/jobdns',function(q){var d=q.data||{},a=q.method==='GET'?q.query.get('agent'):d.agent,j=q.method==='GET'?q.query.get('job'):d.job,k=a+'|'+j,e=JD[k]||{agent:a,job:j,settings:{auto:true},status:{}};
 if(q.method==='GET'){return ok({entry:clone(e)});}
 if(d.action==='verify'){return ok({match:!!(e.settings.enabled&&e.status.state==='done'&&!e.status.undone)});}
 if(d.action==='localServices'){
  var agent=agentById(a),jobView=agent&&agent.live.jobs.find(function(z){return z.spec.id===j;}),services={};
  if(jobView){(jobView.spec.stopServices||[]).forEach(function(name){services[name]=true;});}
  return ok({services:services});
 }
 if(d.action==='save'){if(d.plan){e.plan=clone(d.plan);}else if(e.plan&&d.settings.enabled){e.plan.network='change';e.plan.address=d.settings.newAddress;}var s=d.settings||{};e.settings={enabled:!!s.enabled,server:s.server,hostName:(s.hostName||'').toLowerCase(),zone:(s.zone||'').toLowerCase(),newAddress:String(s.newAddress||'').replace(/\s+255\.255\.255\.0$/,'/24'),oldAddress:s.oldAddress||'',auto:!!s.auto,approved:''};e.status.preview=null;JD[k]=e;return ok({entry:clone(e)});}
 if(d.action==='preview'){var s2=e.settings,n=s2.hostName.split('.')[0],z=s2.zone||s2.hostName.split('.').slice(1).join('.'),nw=String(s2.newAddress).split('/')[0],old=s2.oldAddress||'192.0.2.15';
  e.status.preview={key:k,fqdn:n+'.'+z,old:old,new:nw,changes:[{op:'add',type:'A',zone:z,name:n,data:nw},{op:'remove',type:'A',zone:z,name:n,data:old}],notes:['No reverse zone holds '+nw+', so no PTR record is added for it.'],hash:'demo-'+nw};return ok({entry:clone(e)});}
 if(d.action==='approve'){e.settings.approved=d.hash;e.status.approvedAt=iso();return ok({entry:clone(e)});}
 if(d.action==='apply'){e.status.state='done';e.status.at=iso();e.status.record='Replication\\DNS\\demo-dns.json';e.status.undone=false;e.status.message='Add A '+e.status.preview.changes[0].name+' to '+e.status.preview.new+'; remove A to '+e.status.preview.old+'.';return ok({entry:clone(e)});}
 if(d.action==='undo'){e.status.undone=true;e.status.at=iso();e.status.message='Old records put back.';return ok({entry:clone(e)});}
 return J(400,{error:'Unknown action.'});});
/* The estimate before an agent job starts (rule 223): fictional disks, nothing copied. */
on('/api/repl/dryrun',function(q){var d=q.data||{},ids=d.disks||[];if(!ids.length){return J(400,{ok:false,error:'Choose the disks to replicate first.'});}
 var used=64424509440,lim=(d.throttle&&d.throttle.limitMbps)||0,rate=lim?Math.min(104857600,lim*125000/0.7):104857600;
 var vms=ids.map(function(id){return {id:id,name:'Disk '+id,usedBytes:used,changePerDay:Math.round(used*0.03),changeMeasured:false,seedSeconds:Math.round(used/rate),syncSeconds:Math.round(used*0.03*(d.intervalMinutes||5)/1440/rate),cutoverSeconds:Math.round(used/314572800)};});
 var p1=d.fullReadAtCutover?Math.round(used*ids.length/rate):Math.max(45,Math.round(used*ids.length*0.03*(d.intervalMinutes||5)/1440/rate)),p2=90,p3=120+Math.round(used*ids.length/314572800),p4=d.local?0:90,tot=p1+p2+p3+p4;
 var ce={topology:d.local?'live-vhdx':'agent-hyperv',confidence:'baseline',measuredFrom:0,totalSeconds:tot,minSeconds:Math.round(tot*0.55),maxSeconds:Math.round(tot*1.75),warnings:[],assumptions:['Demo estimate before replication rounds are measured.'],phases:[{id:'final_copy_source',title:'Final copy from source',seconds:p1,minSeconds:Math.round(p1*0.55),maxSeconds:Math.round(p1*1.8),applicable:true,source:'derived',basis:'Copies remaining changes from the ticked disks.'},{id:'turn_off_source',title:'Turn off source',seconds:p2,minSeconds:60,maxSeconds:150,applicable:true,source:'default',basis:'Stops listed services and shuts down the source server.'},{id:'final_copy_destination',title:'Final copy to destination',seconds:p3,minSeconds:Math.round(p3*0.6),maxSeconds:Math.round(p3*1.6),applicable:true,source:'default',basis:'Verifies received disks and prepares the destination VM.'},{id:'reboot_destination',title:'Reboot into production on destination',seconds:p4,minSeconds:p4?60:0,maxSeconds:p4?150:0,applicable:p4>0,source:p4>0?'default':'not_applicable',basis:p4>0?'Starts the new VM or boots into the prepared copy.':'No automatic restart requested.'}]};
 return ok({dryRun:{vms:vms,rate:rate,rateMeasured:false,rateFrom:0,limitMbps:lim,concurrency:1,seedBytes:used*ids.length,seedSeconds:Math.round(used*ids.length/rate),syncBytesPerDay:Math.round(used*ids.length*0.03),syncMbps:Math.round(used*ids.length*0.03*0.7*8/86400/1e4)/100,longestCutover:tot,copyNeed:Math.round(used*ids.length*1.05)+ids.length*1073741824,copyFree:-1,copyOk:true,datastores:[],cutoverPhases:ce.phases,cutoverEstimate:ce,
  assumptions:['No round of another job was measured on this console yet, so the server is taken to read about 100 MB a second. The first round measures it.','The server is taken to change 3% of its used data a day; its first rounds replace that with what changed.'],warnings:[]}});});
/* Network now: synthetic adapter use that moves a little each poll, with a short history. */
var NU={hist:[]};
on('/api/netuse',function(q){var t=Date.now()/1000,i=Math.round(620e6+180e6*Math.sin(t/23)),o=Math.round(8e6+3e6*Math.sin(t/7));NU.hist.push({at:iso(),inBits:i,outBits:o});if(NU.hist.length>150){NU.hist.shift();}
 var scope=q.query.get('scope')||'',tid=q.query.get('target')||'';
 if(tid){var tg=targetById(tid),tName=(tg&&(tg.name||tg.address))||'HV01';return J(200,{at:iso(),scope:'target',targetId:tid,targetName:tName,adapters:[{name:'Ethernet 10Gb',linkBits:10000000000,inBits:i,outBits:o,percent:i/1e8}],inBits:i,outBits:o,linkBits:10000000000,history:NU.hist.slice()});}
 if(scope==='targets'){var list=(REPL.targets||[]).map(function(tg,idx){return {id:tg.id,name:tg.name||tg.address,address:tg.address,linkBits:10000000000,inBits:idx===0?i:Math.round(i*0.35),outBits:o,percent:(idx===0?i:Math.round(i*0.35))/1e8,adaptersCount:1,busiestAdapter:'Ethernet 10Gb',reachable:true};});var sumIn=list.reduce(function(s,x){return s+x.inBits;},0),sumOut=list.reduce(function(s,x){return s+x.outBits;},0),sumLink=list.reduce(function(s,x){return s+x.linkBits;},0);return J(200,{at:iso(),scope:'targets',targets:list,inBits:sumIn,outBits:sumOut,linkBits:sumLink,history:NU.hist.map(function(pt){return {at:pt.at,inBits:Math.round(pt.inBits*list.length*0.65),outBits:pt.outBits*list.length};})});}
 return J(200,{at:iso(),scope:'local',adapters:[{name:'Ethernet',linkBits:10000000000,inBits:i,outBits:o,percent:i/1e8}],inBits:i,outBits:o,linkBits:10000000000,history:NU.hist.slice()});});
/* The old server's other drives copied as files: the demo reads a fictional server and pretends each copy pass. */
var VS={plan:null,running:false,error:''};var G=1073741824;var VS_REMOTE={};
function vsStore(tid){if(!tid){return VS;}if(!VS_REMOTE[tid]){VS_REMOTE[tid]={plan:null,running:false,error:''};}return VS_REMOTE[tid];}
// Use the fictional target's baseline and the files in its stage to show
// the same remaining-space calculation as the Windows job editor.
function demoSpaceFacts(p){
 var shadow=p.shadowStorageBytes>0&&p.shadowStorageBytes<p.usedBytes?p.shadowStorageBytes:0;
 var data=Math.max(p.usedBytes-shadow,p.sourceBytes||0);
 var staged=Math.min(p.destUsed||0,p.syncedBytes||p.destUsed||0,data);
 var free=(p.destTotal||500*G)-(p.base||0)-(p.destUsed||0);
 var need=data-staged+Math.max(G,Math.floor(data/100))+4*G;
 return {shadow:shadow,staged:staged,free:free,need:need};
}
function demoWindowsSpace(plan){
 var p=plan.pairs.find(function(pair){return pair.system;});if(!p){return '';}
 var f=demoSpaceFacts(p),shadow=f.shadow,staged=f.staged,free=f.free,need=f.need;
 function gb(n){return (n/G).toFixed(1)+' GB';}
 return (plan.systemSet?'You chose to copy it as files. ':'')+(shadow?gb(shadow)+' of source shadow storage excluded. ':'')+
  (staged?gb(staged)+' already staged. ':'')+'The remaining files and reserve need '+gb(need)+' of the '+gb(free)+' free on the Windows drive.';
}
function demoDriveStores(t){return t==='tg-app03'?[vsStore(t)]:[VS,vsStore('tg-hv01')];}
X.demoCopyActive=function(t){return demoDriveStores(t).some(function(s){return s.running||!!(s.plan&&s.plan.native);});};
X.demoDriveUpdated=function(t,letter,bytes){
 demoDriveStores(t).forEach(function(s){
  if(!s.plan){return;}
  s.plan.pairs.forEach(function(p){
   if((p.dest||'').slice(0,2).toUpperCase()===letter+':'){p.destTotal=bytes;}
  });
 });
 REPL.serial++;
};
// Keep each simulated drive's timer with its own pass. A cancelled pass
// cannot report a new recovery point after a quick Resume.
function demoStartFiles(store,fin,letters){
 var activePlan=store.plan;
 if(activePlan.native)return;
 activePlan.pairs.forEach(function(p){
  if(!p.dest||(letters&&letters.indexOf(p.letter)<0)||p.state==='running'){return;}
  store.running=true;
  p.state='running';p.step=fin?'Final copy':p.compareAgain?'Comparing files':'Copying';p.resume=false;delete p.compareAgain;
  p.destUsed=Math.max(p.destUsed||0,Math.round(p.usedBytes*0.6));
  var timer=setTimeout(function(){
   if(store.plan!==activePlan||store.timers[p.letter]!==timer){return;}
   delete store.timers[p.letter];
   p.state='done';p.step='';p.error='';p.snapError='';p.failed=0;p.failedFiles=[];p.failedDetails=[];
   p.destUsed=p.usedBytes;p.copiedBytes=p.usedBytes;p.lastPass=p.lastOk=iso();p.lastFinal=fin;
   if(!p.system&&p.sourceBytes){p.syncedBytes=p.sourceBytes;p.syncedFiles=p.files;p.note='';}
   if(p.system){
    p.stagePending=false;
    p.destUsed=p.copiedBytes=p.syncedBytes=p.sourceBytes=p.usedBytes-(p.shadowStorageBytes||0);
    if(p.files){p.syncedFiles=p.files;}
    activePlan.systemWhy=demoWindowsSpace(activePlan);
   }
   p.watchStatus=activePlan.watch&&!fin?{mode:'idle',pending:0,checkedAt:iso()}:null;
   if(fin){p.finalOk=true;p.finalAt=iso();}
   store.running=activePlan.pairs.some(function(pair){return pair.state==='running';});
   if(!store.running&&activePlan.agent&&activePlan.job){
    var source=agentById(activePlan.agent);
    var j=source&&source.live.jobs.find(function(x){return x.spec.id===activePlan.job;});
    var mapped=activePlan.pairs.filter(function(pair){return pair.dest;});
    if(j&&j.spec.filesOnly&&!activePlan.paused&&mapped.length&&mapped.every(function(pair){
     return pair.lastOk&&pair.lastOk!==X.ZERO&&Number.isFinite(Date.parse(pair.lastOk))&&pair.state==='done';
    })){
     j.status.rounds++;j.status.lastEnd=iso();
     j.status.recoveryPoint=iso(Math.min.apply(null,mapped.map(function(pair){return Date.parse(pair.lastOk);})));
     j.status.nextRun=iso(now()+Math.max(1,activePlan.every||5)*MIN);
     if(!j.status.initialCopyAt||j.status.initialCopyAt===X.ZERO)j.status.initialCopyAt=iso();
     j.status.state='idle';j.status.message='All drives verified.';
    }
   }
   REPL.serial++;
  },5000);
  if(!store.timers){store.timers={};}
  store.timers[p.letter]=timer;
 });
}
function stopPasses(store,includeFinal){
 store.plan.pairs.forEach(function(p){
  if(p.state!=='running'||!includeFinal&&p.step==='Final copy')return;
  if(store.timers){clearTimeout(store.timers[p.letter]);delete store.timers[p.letter];}
  p.state='waiting';p.resume=true;p.rate=0;p.snapNow=null;p.step='';
 });
 store.running=store.plan.pairs.some(function(p){return p.state==='running';});
 REPL.serial++;
}
function demoJobPause(agent,j,paused){
 if(j.status.native)return;
 j.status.state=paused?'paused':'idle';
 j.status.message=paused?'Paused by an operator.':'Resumed.';
 if(!paused){j.status.nextRun=iso(now()+5000);}
 [VS].concat(Object.values(VS_REMOTE)).forEach(function(store){
  var plan=store.plan;
  if(!plan||plan.job!==j.spec.id||plan.agent!==agent){return;}
  plan.paused=paused;
  if(!paused){
   if(j.spec.filesOnly)j.status.nextRun=iso(now()+Math.max(1,plan.every||5)*MIN);
   demoStartFiles(store,false,plan.pairs.filter(function(p){return p.resume||p.compareAgain||(plan.watch&&p.stagePending);}).map(function(p){return p.letter;}));
   return;
  }
  stopPasses(store,false);
 });
 REPL.serial++;
}
on('/api/repl/volsync',function(q){var d=q.data||{},tid=q.query.get('target')||'',store=vsStore(tid);
 if(d.action==='realtime'){return X.migrationExamples.checkDrives(tid,store.plan);}
 if(q.method==='GET'){var o={ok:true,running:store.running,error:store.error,hasPassword:false};if(store.plan){o.plan=store.plan;o.cutover=store.cutover||null;}if(q.query.get('dests')==='1'){o.dests=X.demoDestinations(tid);o.blankDisks=[{number:3,size:1024*G,vendor:'Virtual',product:'Disk',blank:true}];}return J(200,o);}
 var current=store.plan,linked=current&&agentById(current.agent);
 if(current&&current.native)return bad('The file plan is held for native replication. Review Native copy status first.');
 var owner=linked&&linked.live.jobs.find(function(j){return j.spec.id===current.job;});
 if(owner&&(owner._cut||owner.status.rehearsing))return bad('Wait for the current cutover or rehearsal to finish.');
 if(store.running&&['read','forget','system','set','create'].includes(d.action)){
  return bad('Stop the running pass before changing the drive plan.');
 }
 if(d.action==='read'){
  var source=String(d.source||'FS01').toUpperCase(),old=store.plan;
  if(old&&old.source===source&&old.agent===(d.agent||'')){old.readAt=iso();return ok({plan:old});}
  store.plan={source:source,agent:d.agent||'',user:d.user||'',every:0,readAt:iso(),systemMethod:'files',pairs:[{letter:'C',label:'',system:true,fileSystem:'NTFS',cluster:4096,usedBytes:85*G,totalBytes:2200*G,base:80*G,dest:'C:\\Moved server\\C\\',state:'',files:0},{letter:'D',label:'Data',fileSystem:'NTFS',cluster:4096,usedBytes:360*G,totalBytes:5580*G,dest:'X:\\',state:'',files:0},{letter:'E',label:'Archive',fileSystem:'NTFS',cluster:4096,usedBytes:3080*G,totalBytes:11160*G,dest:'Y:\\',state:'',files:0}]};
  if(d.agent==='ag5'){
   store.plan.pairs=store.plan.pairs.slice(0,2);
   Object.assign(store.plan.pairs[0],{usedBytes:48*G,totalBytes:80*G});
   Object.assign(store.plan.pairs[1],{usedBytes:190*G,totalBytes:400*G});
  }
  if(d.agent==='ag4'){store.plan.pairs[0].totalBytes=250*G;}
  store.plan.pairs[0].shadowStorageBytes=5*G;
  store.plan.systemWhy=demoWindowsSpace(store.plan);
  return ok({plan:store.plan});
 }
 if(!store.plan){return J(400,{error:'Read the old server\'s drives first.'});}
 if(d.action==='reconnect-system'){
  var pl=store.plan,stage=store.stage,src=agentById(d.agent),tg=targetById(tid);
  var job=src&&src.live.jobs.find(function(j){return j.spec.id===d.job;});
  var systems=pl.pairs.filter(function(p){return p.system;}),c=systems[0];
  if(!stage||stage.agent!==d.agent||stage.job!==d.job||stage.source!==pl.source||pl.agent!==d.agent||pl.job!==d.job||
     !pl.paused||pl.jobUnavailable||store.running||pl.pairs.some(function(p){return p.state==='running';})||
     !tg||!job||!src.live.reachable||job.status.state!=='paused'||!job.spec.filesOnly||job.spec.disks.length||
     !job.spec.receiver||job.spec.receiver.address!==tg.address||job.spec.receiver.then||(job.spec.also||[]).length||
     (job.spec.cutoverAt&&job.spec.cutoverAt!==X.ZERO)||systems.length!==1||c.dest||!c.sourceBytes||!c.lastPass||!stage.bytes){
   return bad('Check the original paused job, receiver and Windows folder.');
  }
  var space=demoSpaceFacts(Object.assign({},c,{destUsed:stage.bytes}));
  if(space.need>space.free){return bad('The remaining files and reserve need more free space on the Windows drive.');}
  Object.assign(c,{dest:stage.path,destUsed:stage.bytes,stagePending:true,state:'waiting',finalOk:false});
  pl.systemMethod='files';pl.systemSet=true;pl.systemWhy=demoWindowsSpace(pl);
  REPL.serial++;
  return ok({plan:pl});
 }
 if(d.action==='set'){store.plan.pairs.forEach(function(p){if(p.letter===d.letter&&p.dest!==d.dest){p.dest=d.dest;p.state='';p.finalOk=false;}});return J(200,{ok:true,plan:store.plan});}
 if(d.action==='system'){
  var m=d.method==='vhdx'?'vhdx':'files';store.plan.systemMethod=m;store.plan.systemSet=!!d.method;
  store.plan.pairs.forEach(function(p){
   if(!p.system){return;}
   if(m==='files'&&!p.dest&&p.destUsed){p.stagePending=true;p.state='waiting';p.finalOk=false;}
   p.dest=m==='files'?'C:\\Moved server\\C\\':'';
  });
  store.plan.systemWhy=m==='vhdx'?'You chose a virtual disk.':demoWindowsSpace(store.plan);
  return J(200,{ok:true,plan:store.plan});
}
 if(['readAdapters','saveAdapters','resetAdapters'].includes(d.action)){
  var plan=store.plan;
  if(d.agent!==plan.agent||d.source!==plan.source||(d.job||'')!==(plan.job||'')){return bad('Read the selected server again.');}
  function nic(name,mac,ip,gw){return {Name:name,MacAddress:mac,Status:'Up',Static:true,Addresses:[{Address:ip,PrefixLength:24}],Gateways:gw?[{NextHop:gw}]:[],DnsServers:gw?['192.0.2.53']:[]};}
  var src=[nic('Production','02-00-00-00-01-01','192.0.2.63','192.0.2.1'),nic('Backup','02-00-00-00-01-02','198.51.100.63')];
  var dst=[nic('Ethernet','02-00-00-00-02-01','198.51.100.64'),nic('Ethernet 2','02-00-00-00-02-02','192.0.2.64','192.0.2.1')];
  var revision=[tid,plan.agent,plan.readAt].join('|');
  if(d.action==='readAdapters'){return ok({source:{adapters:src},target:{adapters:dst},revision:revision,network:plan.network||[]});}
  if(d.action==='saveAdapters'){
   var choices=d.choices||[];
   if(d.revision!==revision||choices.length!==src.length||!src.every(function(n){return choices.some(function(c){return c.capture===n.MacAddress;});})||
      !dst.every(function(n){return choices.some(function(c){return c.mac===n.MacAddress;});})){return bad('Review the adapter pairs again.');}
   plan.network=clone(choices);
  }else{plan.network=[];}
  return ok({network:plan.network});
 }
 if(d.action==='every'){store.plan.every=d.every;if(!d.every){store.plan.watch=false;}return ok();}
 if(d.action==='bind'||d.action==='watch'){
  var same=store.plan.agent===d.agent&&store.plan.job===d.job;
  if(d.action==='watch'&&!same){return bad('Reopen the current job.');}
  if(d.watch&&(!d.agent||!d.job||!store.plan.every)){return bad('Choose a regular copy schedule first.');}
  if(!same){store.plan.watch=false;store.plan.paused=false;if(store.plan.agent!==d.agent||store.plan.job){store.plan.network=[];}}
  store.plan.agent=d.agent||'';store.plan.job=d.job||'';
  var receiver=targetById(tid);
  if(receiver&&receiver.live&&receiver.live.info)receiver.live.info.volSyncPlan=store.plan;
  if(typeof d.watch==='boolean'){store.plan.watch=d.watch;}
  return ok({plan:store.plan,watch:store.plan.watch});
 }
 if(d.action==='options'){if(typeof d.shutdown==='boolean'){store.plan.shutdown=d.shutdown;}if(typeof d.restart==='boolean'){store.plan.restart=d.restart;}return J(200,{ok:true,plan:store.plan});}
 if(d.action==='create'){store.plan.pairs.forEach(function(p){if(p.letter===d.letter){p.dest='C:\\ProgramData\\Server Inventory and Migration Manager\\Volumes\\'+p.letter;}});return ok();}
 if(d.action==='forget'){
  var target=targetById(tid);
  if(target&&target.live&&target.live.info)delete target.live.info.volSyncPlan;
  store.plan=null;return ok();
 }
 if(d.action==='sync'||d.action==='final'){
  if(store.plan.paused){return bad('The job is paused. Choose Resume before starting a file copy.');}
  var letters=Array.isArray(d.letters)&&d.letters.length?d.letters:null;
  demoStartFiles(store,d.action==='final',letters);
  return ok();
 }
 if(d.action==='stop'){stopPasses(store,true);return ok();}
 return ok();});
on('/api/repl/failover',function(q){var d=q.data,tid=q.query.get('target')||'',tg=tid?targetById(tid):null,hv=tg?!!(tg.live&&tg.live.info&&tg.live.info.isHyperV):true,fld=(tg&&tg.folder)||'D:\\Migration\\Received';
 if(q.method==='GET'){var o={ok:true,hyperV:hv,folder:fld,receiving:true,failovers:FAIL.failovers,copies:copies()};if(q.query.get('switches')==='1'){o.switches=[{name:'SET-vSwitch0',type:'External'},{name:'Isolated test',type:'Private'}];}return J(200,o);}
 if(d.action==='start'){
  var r=d.request||{},item=findCopyJob(r.copies);
  if(!hv||!item||!availableJob(item.j))return bad('Select available disks from one complete recovery point on Hyper-V.');
  if(!r.name||d.confirm!==r.name||!['test','production'].includes(r.mode))return bad('Confirm the name and choose a test or production VM.');
  if(FAIL.failovers.some(function(f){return f.name.toLowerCase()===r.name.toLowerCase();}))return bad('That VM name is already in use.');
  if(r.mode==='production'&&item.j.status.state!=='cut-over'&&item.a.live.reachable){
   return bad('Keep the production VM off while the original is still running.');
  }
  return ok({failover:takeCopies(item.a,item.j,r.mode,r.name,r.copies)});
 }
 if(d.action==='end'){
  var f=FAIL.failovers.find(function(x){return x.id===d.id;});
  if(!f||d.confirm!==f.name)return bad('Select the active copy and confirm its VM name.');
  releaseCopies(f);return ok();
 }
 return ok();});
// The target test and its lifecycle share the job's journal in 04-verification.js.
var VSS_DEMO=(function(){
 var srcApp={
  computer:'APP01',checkedAt:iso(),
  volumes:[
   {letter:'C',volumeGuid:'\\\\?\\Volume{00001111-aaaa-2222-bbbb-333344440001}\\',label:'System',fileSystem:'NTFS',totalBytes:GB(80),freeBytes:GB(36),diffArea:{diffVolume:'C:',usedBytes:GB(2.1),maxBytes:GB(8),unbounded:false},shadows:{total:0},sviFeatures:{}},
   {letter:'D',volumeGuid:'\\\\?\\Volume{aaaa1111-bbbb-2222-cccc-333344445555}\\',label:'Data',fileSystem:'NTFS',totalBytes:GB(400),freeBytes:GB(195),diffArea:{diffVolume:'D:',usedBytes:GB(148),unbounded:true},shadows:{total:8,previousVersions:6,persistentBackup:2,providers:[{providerId:'{b5946137-7b9f-4925-af80-51abd60b20d5}',providerName:'Microsoft Software Shadow Copy provider 1.0',category:'previous_versions',count:6},{providerId:'{22222222-3333-4444-5555-666677778888}',providerName:'Veeam VSS Provider',category:'persistent_backup',count:2}]},schedule:{taskName:'ShadowCopyVolume{aaaa1111-bbbb-2222-cccc-333344445555}',volumeGuid:'\\\\?\\Volume{aaaa1111-bbbb-2222-cccc-333344445555}\\',enabled:true,triggers:[{kind:'weekly',time:'07:00',days:['Mon','Tue','Wed','Thu','Fri'],interval:1},{kind:'weekly',time:'12:00',days:['Mon','Tue','Wed','Thu','Fri'],interval:1}],summary:'Mon\u2013Fri at 7:00 AM, 12:00 PM',rawXml:'<Task><Triggers><CalendarTrigger/></Triggers><Settings><Enabled>true</Enabled></Settings><Actions><Exec><Command>%systemroot%\\system32\\vssadmin.exe</Command><Arguments>Create Shadow /For=\\\\?\\Volume{aaaa1111-bbbb-2222-cccc-333344445555}\\</Arguments></Exec></Actions></Task>'},sviFeatures:{dedup:true}}
  ]
 };
 var tgtDefault={
  computer:'HV01',checkedAt:iso(),
  volumes:[
   {letter:'C',volumeGuid:'\\\\?\\Volume{00001111-aaaa-2222-bbbb-999900000001}\\',label:'System',fileSystem:'NTFS',totalBytes:GB(80),freeBytes:GB(42),diffArea:{diffVolume:'C:',usedBytes:0,maxBytes:GB(8),unbounded:false},shadows:{total:0},sviFeatures:{}},
   {letter:'D',volumeGuid:'\\\\?\\Volume{99991111-bbbb-2222-cccc-333344445555}\\',label:'Data',fileSystem:'NTFS',totalBytes:GB(400),freeBytes:GB(260),diffArea:{diffVolume:'D:',usedBytes:0,unbounded:true},shadows:{total:0},sviFeatures:{}}
  ],
  orphanTasks:[{taskName:'ShadowCopyVolume{11111111-2222-3333-4444-555555555555}',volumeGuid:'\\\\?\\Volume{11111111-2222-3333-4444-555555555555}\\',enabled:true,triggers:[{kind:'weekly',time:'07:00',days:['Mon','Tue','Wed','Thu','Fri'],interval:1}],summary:'Mon\u2013Fri at 7:00 AM'}]
 };
 var targets={HV01:tgtDefault};
 function getSrc(server){var cp=clone(srcApp);if(server){cp.computer=String(server).split(':')[0].toUpperCase();}return cp;}
 function getTgt(host){var h=String(host||'').trim();if(!h||/^local$/i.test(h)){h='HV01';}else{h=h.split(':')[0].toUpperCase();}if(!targets[h]){targets[h]=clone(tgtDefault);targets[h].computer=h;}return targets[h];}
 function buildPlan(src,tgt){
  var tByL={};(tgt&&tgt.volumes||[]).forEach(function(v){tByL[v.letter]=v;});
  var vols=(src&&src.volumes||[]).map(function(sv){
   var tv=tByL[sv.letter]||null,tot=(tv&&tv.totalBytes)||sv.totalBytes||GB(80),free=(tv&&tv.freeBytes)||sv.freeBytes||GB(30);
   var hasRec=sv.letter==='D',bounded=!!(tv&&tv.diffArea&&!tv.diffArea.unbounded&&tv.diffArea.maxBytes>=320*1048576),schedOk=!!(tv&&tv.schedule&&tv.schedule.enabled);
   var sug=sv.diffArea&&!sv.diffArea.unbounded?sv.diffArea.maxBytes:Math.round(tot*0.1);
   var ver=tv?((hasRec?(bounded&&schedOk):bounded)):false;
   var note=tv?(ver?('Capped at '+Math.round(tv.diffArea.maxBytes/GB(1))+' GB'+(schedOk?'; Previous Versions active.':'.')):(hasRec?'Needs bounded shadow storage limit and Previous Versions schedule.':'Shadow storage is unbounded.')):'Check the target server to verify this drive\'s live settings.';
   return {letter:sv.letter,volumeGuid:(tv&&tv.volumeGuid)||sv.volumeGuid,totalBytes:tot,freeBytes:free,source:sv,target:tv,recommended:hasRec||(tv&&tv.diffArea&&tv.diffArea.unbounded),reason:hasRec?'Unbounded shadow storage and active Previous Versions schedule were present on the old drive.':'Matches the source volume\'s 8 GB shadow storage limit.',suggestedCapBytes:sug,suggestedCapPct:10,enableSchedule:hasRec,scheduleSummary:(sv.schedule&&sv.schedule.summary)||'',verified:ver,verifyNote:note};
  });
  var orphans=clone((tgt&&tgt.orphanTasks)||[]);
  var need=vols.filter(function(v){return v.recommended&&!v.verified;}).length;
  var actOrph=orphans.filter(function(o){return o.enabled;}).length;
  var summary=tgt?(need===0&&actOrph===0?'Verified: all 1 recommended drive(s) on the new server have bounded shadow copy storage and active schedules.':need+' drive(s) need bounded shadow storage or schedule binding on the new server'+(actOrph?', and '+actOrph+' old-volume scheduled task(s) can be disabled':'')+'.'):'1 drive(s) had shadow copies or unbounded shadow storage on the old server. Check the new server to configure bounded limits and re-bind Previous Versions.';
  return {relevant:true,summary:summary,volumes:vols,orphanTasks:orphans,reminders:[{kind:'backup',title:'Re-point backup jobs on D:',detail:'Persistent backup snapshots (Veeam VSS Provider) were found on the old server. Confirm your backup software targets this new server and expect its first job to run a full scan.',drives:['D:']},{kind:'dedup',title:'Data Deduplication on D:',detail:'Data Deduplication was active on the old volume. Files copied over expanded and work normally; enable Windows Data Deduplication on the new volume if you still want deduplication savings.',drives:['D:']}]};
 }
 return {getSrc:getSrc,getTgt:getTgt,buildPlan:buildPlan};
})();
on('/api/repl/vss',function(q){
 var d=q.data||{},agent=q.method==='GET'?q.query.get('agent'):d.agent,server=q.method==='GET'?q.query.get('server'):d.server,tgtName=q.method==='GET'?q.query.get('target'):d.target;
 if(q.method==='POST'&&d.action==='open-ui'){return ok({ok:true});}
 var src=VSS_DEMO.getSrc(server||(agent==='ag2'?'DB01':'APP01'));
 var tgt=(tgtName||(q.method==='POST'&&d.action==='apply'))?VSS_DEMO.getTgt(tgtName):null;
 if(q.method==='POST'&&d.action==='apply'){
  var exp=(tgt&&tgt.computer)||'HV01';
  if(String(d.confirmText||'').toLowerCase()!==exp.toLowerCase()&&!d.confirm){return bad('Type '+exp+' to confirm changing shadow copy settings.');}
  var caps=[],tasks=[],orphans=[];
  (d.setCaps||[]).forEach(function(c){
   if(!(c.maxBytes>=320*1048576)){return;}
   var v=(tgt.volumes||[]).filter(function(x){return x.letter===String(c.letter||'').toUpperCase();})[0];
   if(v){v.diffArea={diffVolume:v.letter+':',usedBytes:0,maxBytes:c.maxBytes,unbounded:false};caps.push(v.letter+':');}
  });
  (d.createTasks||[]).forEach(function(t){
   var v=(tgt.volumes||[]).filter(function(x){return x.letter===String(t.letter||'').toUpperCase();})[0];
   if(v){v.schedule={taskName:'ShadowCopyVolume{'+v.volumeGuid.slice(11,47)+'}',volumeGuid:v.volumeGuid,enabled:true,triggers:[{kind:'weekly',time:'07:00',days:['Mon','Tue','Wed','Thu','Fri'],interval:1},{kind:'weekly',time:'12:00',days:['Mon','Tue','Wed','Thu','Fri'],interval:1}],summary:'Mon\u2013Fri at 7:00 AM, 12:00 PM'};tasks.push(v.schedule.taskName);}
  });
  (d.disableOrphans||[]).forEach(function(name){
   (tgt.orphanTasks||[]).forEach(function(o){if(o.taskName===name){o.enabled=false;orphans.push(name);}});
  });
  return J(200,{ok:true,source:src,sourceUpdated:src.checkedAt,sourceNote:'',target:clone(tgt),targetError:'',plan:VSS_DEMO.buildPlan(src,tgt),computer:'HV01',administrator:true,canOpenWindowsUI:true,result:{computer:tgt.computer,capsApplied:caps,tasksRegistered:tasks,orphansDisabled:orphans}});
 }
 return J(200,{ok:true,source:src,sourceUpdated:src.checkedAt,sourceNote:'',target:tgt?clone(tgt):null,targetError:'',plan:VSS_DEMO.buildPlan(src,tgt),computer:'HV01',administrator:true,canOpenWindowsUI:true});
});

/* ---------- All jobs and servers ---------- */
var BULK={running:false,action:'',total:0,results:[]};
function lag(t){return t&&t!==X.ZERO?Math.round((now()-Date.parse(t))/1000):-1;}
function consolesFor(row,v){var c=[];var src=v&&X.findVM(v.id||row.vm);if(src&&row.state!=='cutover'){c.push({label:'Source VM on VMware',target:{platform:'vmware',id:src.id,name:src.name,host:src.host||''}});}
 if(v&&v.hyperVId){c.push({label:'New VM on Hyper-V',target:{platform:'hyperv',id:v.hyperVId,name:v.name,host:'HV01'}});}
 if(v&&v.test){c.push({label:'Test VM',target:{platform:'hyperv',id:v.test.vmId,name:v.test.name,host:'HV01'}});}return c;}
function planRow(p,pv,v){var row={key:'plan:'+p.id+'|'+v.id,kind:'plan',method:'Migration plan',name:v.name,detail:'Plan '+p.name,plan:p.id,vm:v.id,tested:!!(v.testedAt&&v.testedAt!==X.ZERO),percent:-1,lagSeconds:-1,wave:v.wave,cutoverAt:v.cutoverAt,cutOver:v.cutOver,nextSync:v.nextSync,lastSync:v.lastSync,limitMinutes:p.settings.syncMinutes,usableAt:v.usableAt,earlierPoints:v.points?v.points.length-1:0};
 if(v.lastMode){row.lastRound={lastMode:v.lastMode,lastVia:v.lastVia,lastTracked:v.lastTracked,lastRead:v.lastRead,lastWritten:v.lastWritten,lastSeconds:v.lastSeconds,lastWhy:v.lastWhy};}
 if(v.seeded&&v.lastSync&&v.state!=='done'){row.lagSeconds=lag(v.lastSync);}
 if(v.live){row.percent=v.live.percent;row.bytesRead=v.live.bytesRead;row.bytesPerSecond=v.live.bytesPerSecond;row.secondsLeft=v.live.secondsLeft;}
 var behind=p.settings.syncMinutes>0&&row.lagSeconds>p.settings.syncMinutes*120+600;
 if(v.state==='done'){row.state='cutover';row.reason='Cut over: the Hyper-V VM was created from the final copy.';}
 else if(v.state==='cutting'){row.state='cuttingover';row.reason='The guest is shut down and the final copy is running.';}
 else if(v.state==='testing'||v.test){row.state='testing';row.reason='A test VM runs on differencing disks; syncs wait until the test ends.';}
 else if(p.paused){row.state='paused';row.reason='Paused with the whole plan '+p.name+' (every VM in it). Resume carries on with this VM only.';}
 else if(v.paused){row.state='paused';row.reason='This VM is paused by itself; the rest of the plan '+p.name+' carries on. Resume to carry on.';}
 else if(v.state==='failed'){row.state='failed';row.reason='The last round failed'+(v.error?': '+v.error:'')+'. It is retried on its own.';}
 else if(!v.seeded&&v.method==='offline'){row.state='atcutover';row.reason='Copied at its cutover, while shut down. Schedule or start the cutover when downtime suits.';}
 else if(!v.seeded){row.state='seeding';row.reason='The first full copy has not finished yet.';}
 else if(v.state==='copying'){row.state='syncing';row.reason='A sync is copying the changes since the last one. A whole copy exists, so it can be cut over.';}
 else if(behind){row.state='behind';row.overdue=true;row.reason='The last sync is older than twice the plan\'s interval.';}
 else{row.state='insync';row.reason='Seeded and kept in sync. Test it, then cut over.';}
 var acts=[];if(row.state!=='cutover'&&row.state!=='cuttingover'){if(row.state!=='testing'&&row.state!=='atcutover'){acts.push('sync');}acts.push(p.paused||v.paused?'resume':'pause');if(!v.test&&v.state==='ready'){acts.push('test');}if(v.test){acts.push('endtest');}if(v.seeded||v.method==='offline'){acts.push('cutover');}acts.push('wave');}
 if(v.cutoverAt&&v.state!=='done'){acts.push('cancelcutover');}row.actions=acts;row.consoles=consolesFor(row,v);return row;}
function jobRow(a,j){var st=j.status;var row={key:'job:'+a.id+'|'+j.spec.id,kind:'job',method:'Agent replication',name:a.name,detail:'Job '+j.spec.name+' on '+a.address,agent:a.id,job:j.spec.id,host:a.address.split(':')[0],os:a.live.platform,percent:-1,lagSeconds:-1,limitMinutes:j.spec.rpoMinutes,wave:j._wave||0,nextSync:st.nextRun,lastSync:st.recoveryPoint===X.ZERO?undefined:st.recoveryPoint,usableAt:st.recoveryPoint===X.ZERO||st.state==='cut-over'?undefined:st.recoveryPoint};
 var seeded=st.initialCopyAt&&st.initialCopyAt!==X.ZERO;if(st.recoveryPoint&&st.recoveryPoint!==X.ZERO){row.lagSeconds=j.rpoSeconds;}
 if(st.state==='syncing'||st.state==='cutting-over'){var c=0,dn=0,rd=0;st.disks.forEach(function(d){c+=d.chunks;dn+=d.done;rd+=d.read;});row.percent=c?Math.floor(dn*100/c):0;row.bytesRead=rd;}
 var tot=0;st.disks.forEach(function(d){tot+=d.size||0;});if(tot){row.bytesTotal=tot;}row.jobStatus=st;
 if(j.spec.cutoverAt){row.cutoverAt=j.spec.cutoverAt;}
 if(st.native){
  row.state='paused';row.reason='Review Native copy status before resuming the file job.';
  row.actions=[];row.consoles=[];return row;
 }
 if(st.state==='cut-over'){row.state='cutover';row.reason='The final round finished. The new machine can take over; nothing more runs for this job.';}
 else if(st.state==='cutting-over'){row.state='cuttingover';row.reason='Services are stopped and the final round is running.';}
 else if(st.state==='held'){row.state='testing';row.reason='A test VM runs from the copies, so rounds are held. End the test to carry on replicating.';}
 else if(st.state==='paused'){row.state='paused';row.reason='Paused by an operator. Resume to carry on.';}
 else if(st.state==='error'){row.state='failed';row.reason=st.lastError||'One or more drives need attention.';}
 else if(!seeded){row.state='seeding';row.reason='The first full copy is running. It cannot be tested or cut over until it finishes.';}
 else if(st.state==='syncing'){row.state='syncing';row.reason='A round is copying the changes since the last recovery point. A whole copy exists, so it can be tested or cut over.';}
 else{row.state='insync';row.reason='A whole copy exists and stays current. Test it, then cut over.';}
 var acts=[];if(row.state!=='cutover'&&row.state!=='cuttingover'){if(row.state!=='testing'){acts.push('sync');}acts.push(st.state==='paused'?'resume':'pause');if(seeded&&row.state!=='testing'){acts.push('test','cutover');}acts.push('wave');}row.actions=acts;row.consoles=[];return row;}
var stateText={notconfigured:'Not configured',agent:'Agent installed, no job',unreachable:'Agent not answering',seeding:'Initial copy',atcutover:'Copies at cutover',insync:'In sync, ready to cut over',syncing:'Syncing',behind:'Behind',paused:'Paused',testing:'Testing',cuttingover:'Cutting over',cutover:'Cut over',failed:'Failed',running:'Running',finished:'Finished'};
function rows(){var out=[],known={};
 REPL.agents.forEach(function(a){known[a.name.toLowerCase()]=1;known[a.name.split('.')[0].toLowerCase()]=1;if(!a.live.jobs.length){out.push({key:'agent:'+a.id,kind:'agent',method:'Agent replication',name:a.name,detail:a.address,agent:a.id,host:a.address.split(':')[0],os:a.live.platform,percent:-1,lagSeconds:-1,state:'agent',reason:'The agent answers. Create a replication job to start copying.',actions:['createjob'],wave:0});return;}a.live.jobs.forEach(function(j){out.push(jobRow(a,j));});});
 var inPlan={};PLANS.forEach(function(p){var pv=planView(p);pv.vms.forEach(function(v){inPlan[v.id]=1;known[v.name.toLowerCase()]=1;out.push(planRow(p,pv,v));});});
 V.transfers.filter(function(t){return t.kind==='move';}).forEach(function(t){var id=t.id.replace(/^move-/,'').split('|')[0];if(inPlan[id]){return;}var name=t.source.replace(/ \(.*$/,'');known[name.toLowerCase()]=1;inPlan[id]=1;
  out.push({key:'move:'+id,kind:'move',method:'Move VMs',name:name,detail:'To '+t.target,vm:id,percent:t.state==='running'?t.percent:-1,lagSeconds:-1,state:t.state==='running'?'seeding':'insync',stateText:t.state==='running'?'Copying':'Copied',reason:t.state==='running'?'Move VMs is copying this VM.':'The last Move VMs copy finished. Copy again for a delta, or cut over in Move VMs.',actions:[],wave:0});});
 if(VM.inventory){VM.inventory.vms.forEach(function(v){if(inPlan[v.id]||v.template||(v.readiness||[]).some(function(r){return r.status==='skip';})){return;}if(known[v.name.toLowerCase()]){return;}var host=v.guestHostName||v.ipAddress||'';var w=(VM.plan.vms.filter(function(p){return p.id===v.id;})[0]||{}).wave||0;
  out.push({key:'vm:'+v.id,kind:'vm',method:'Not configured',name:v.name,detail:VM.inventory.server,vm:v.id,host:host,os:v.guestOs,state:'notconfigured',reason:'Nothing moves this VM yet. Add it to a Migration plan (nothing installed in it), or install the agent to replicate it.',percent:-1,lagSeconds:-1,wave:w,actions:host&&v.powerState==='poweredOn'?['install']:[],consoles:[{label:'VM on VMware',target:{platform:'vmware',id:v.id,name:v.name,host:v.host}}]});});}
 var c=S.convert;if(c.running||c.endedAtUnixMs>now()-12*3600000&&c.status!=='idle'){out.push({key:'task:convert',kind:'task',method:'Convert disk images',name:String(c.source||'').split('\\').pop()||'Conversion',detail:'To '+(c.target||''),state:c.running?'running':c.status==='failed'?'failed':'finished',reason:c.message,percent:c.running&&c.progress.chunks?Math.floor(100*c.progress.done/c.progress.chunks):-1,lagSeconds:-1,wave:0,actions:[]});}
 var m=S.migrate;if(m.running||(m.endedAtUnixMs&&m.endedAtUnixMs>now()-12*3600000)){out.push({key:'task:shares',kind:'task',method:'Move file shares',name:m.source||'File shares',detail:m.plan.length+' share(s) to '+(m.targetName||X.COMPUTER),state:m.running?'running':m.status==='failed'?'failed':'finished',reason:m.message,percent:-1,lagSeconds:-1,wave:0,actions:[]});}
 var r=S.restore;if(r.status==='running'||(r.endedAtUnixMs&&r.endedAtUnixMs>now()-12*3600000)){out.push({key:'task:restore',kind:'task',method:'Restore',name:(r.scan&&r.scan.sourceComputer)||'Restore',detail:'To '+X.COMPUTER,state:r.status==='running'?'running':r.status==='failed'?'failed':'finished',reason:r.message,percent:-1,lagSeconds:-1,wave:0,actions:[]});}
 var present={};out.forEach(function(x){present[x.key]=1;});
 [['task:shares','Move file shares','File shares','Open to read shares and copy'],['task:convert','Disk conversion','Disk image conversion','Open to inspect and convert'],['task:restore','Restore','Server roles restore','Open to choose package and restore'],['task:servermove','Move a server live','Server roles (live)','Open to read old server and copy'],['task:diskcopy','Receive and send disks','Direct disk copy','Open to pair and copy'],['task:sql','Move SQL databases','SQL Server databases','Open to read SQL Servers and start'],['task:dc','Move a domain controller','Domain controller move','Open to read domain controllers']].forEach(function(d){var gid=GROUPS.member[d[0]];if(gid&&GROUPS.list.some(function(g){return g.id===gid;})&&!present[d[0]]){out.push({key:d[0],kind:'task',method:d[1],name:d[2],detail:d[3],state:'paused',stateText:'Ready to start',reason:d[3],percent:-1,lagSeconds:-1,wave:0,actions:[]});}});
 out.forEach(function(x){if(!x.stateText){x.stateText=stateText[x.state]||x.state;}if(!x.actions){x.actions=[];}});
 out.sort(function(a,b){if(a.wave!==b.wave){if(!a.wave||!b.wave){return b.wave?1:-1;}return a.wave-b.wave;}return a.name.toLowerCase()<b.name.toLowerCase()?-1:1;});
 out.forEach(function(x){var t=x.kind==='plan'?'plan:'+x.plan:(x.kind==='job'||x.kind==='agent')?'agent:'+x.agent:(x.kind==='vm'||x.kind==='move')&&VM.inventory?'server:'+VM.inventory.server:'';if(t){x.customerTag=t;x.customer=custOf(t);}});
 var sum={total:out.length,states:{},scheduled:0,methods:{}};Object.keys(stateText).forEach(function(k){sum.states[k]=0;});out.forEach(function(x){sum.states[x.state]=(sum.states[x.state]||0)+1;sum.methods[x.kind]=(sum.methods[x.kind]||0)+1;if(x.cutoverAt&&x.state!=='cutover'){sum.scheduled++;}});sum.customers=custSummaries(out);out.forEach(function(x){if(x.kind!=='plan'){var g=GROUPS.member[x.key]||(x.kind==='job'&&x.agent?GROUPS.member['agent:'+x.agent]:'')||(x.kind==='move'&&x.vm?GROUPS.member['vm:'+x.vm]:'')||(/^task:sql:/.test(x.key)?GROUPS.member['task:sql']:/^task:dc:/.test(x.key)?GROUPS.member['task:dc']:'');var gp=g&&GROUPS.list.filter(function(o){return o.id===g;})[0];if(gp){x.group=gp.id;x.groupName=gp.name;}}});sum.plans=GROUPS.list.map(function(g){var rows2=out.filter(function(x){return x.group===g.id;});return {id:g.id,name:g.name,kind:'replication',count:rows2.length,done:rows2.filter(function(x){return x.state==='cutover';}).length};});return {rows:out,summary:sum};}
/* Plans that hold replication jobs and non-plan rows (plangroups.go, rule 207). */
var GROUPS={list:[],member:{}};
function groupAction(d){var keys=(d.keys||[]).filter(function(k){return k&&k.indexOf(':')>0&&!/^plan:/.test(k);});
 if(d.action==='newplan'){var nm=String(d.name||'').trim();if(!nm){return bad('Type a name for the plan.');}if(GROUPS.list.some(function(g){return g.name.toLowerCase()===nm.toLowerCase();})){return bad('A plan named '+nm+' already exists.');}var g={id:'rp-'+uuid().replace(/-/g,'').slice(0,12),name:nm};GROUPS.list.push(g);keys.forEach(function(k){GROUPS.member[k]=g.id;});return J(200,{ok:true,plan:g,count:keys.length});}
 if(d.action==='joinplan'){if(d.plan&&!GROUPS.list.some(function(g){return g.id===d.plan;})){return bad('That plan no longer exists.');}keys.forEach(function(k){if(d.plan){GROUPS.member[k]=d.plan;}else{delete GROUPS.member[k];}});return J(200,{ok:true,count:keys.length});}
 if(d.action==='deleteplan'){GROUPS.list=GROUPS.list.filter(function(g){return g.id!==d.plan;});Object.keys(GROUPS.member).forEach(function(k){if(GROUPS.member[k]===d.plan){delete GROUPS.member[k];}});return ok();}}
X.rows=rows;
/* Customers and sites (customers.go): labels on plans, agents and Discovery servers. */
var CUST={plans:{},agents:{},servers:{'vcenter.example.com':'Contoso'}};
function custMap(k){return k==='plan'?CUST.plans:k==='agent'?CUST.agents:CUST.servers;}
function custOf(tag){var i=tag.indexOf(':'),k=tag.slice(0,i),id=tag.slice(i+1);var own=custMap(k)[k==='server'?id.toLowerCase():id]||'';if(!own&&k==='plan'){var p=planById(id);if(p){own=CUST.servers[String(p.server||'').toLowerCase()]||'';}}return own;}
function custNames(){var seen={};['plans','agents','servers'].forEach(function(k){Object.keys(CUST[k]).forEach(function(id){seen[CUST[k][id]]=1;});});return Object.keys(seen).sort();}
var custRank=['failed','unreachable','behind','paused','cuttingover','testing','seeding','syncing','running','atcutover','agent','notconfigured','insync','finished','cutover'];
function custSummaries(out){var by={},order=[],any=false;out.forEach(function(r){var k=(r.customer||'').toLowerCase();if(r.customer){any=true;}if(!by[k]){by[k]={name:r.customer||'',total:0,states:{},worst:''};order.push(k);}var c=by[k];c.total++;c.states[r.state]=(c.states[r.state]||0)+1;if(!c.worst||custRank.indexOf(r.state)<custRank.indexOf(c.worst)){c.worst=r.state;}});
 if(!any){return null;}order.sort(function(a,b){if(!a!==!b){return a?-1:1;}return a<b?-1:1;});return order.map(function(k){var c=by[k];c.worstText=stateText[c.worst]||c.worst;c.worstCount=c.states[c.worst];return c;});}
on('/api/customers',function(q){var d=q.data||{};if(q.method==='POST'){var name=String(d.customer||'').trim().slice(0,64),same=custNames().filter(function(n){return n.toLowerCase()===name.toLowerCase();})[0];if(same){name=same;}
 (d.tags||[]).forEach(function(t){var i=t.indexOf(':'),k=t.slice(0,i),id=t.slice(i+1);if(k==='server'){id=id.toLowerCase();}if(name){custMap(k)[id]=name;}else{delete custMap(k)[id];}});return J(200,{ok:true,customer:name,names:custNames(),tags:CUST});}
 return J(200,{ok:true,names:custNames(),tags:CUST});});
var SUPPORT={running:false,path:'',files:0,started:0};
on('/api/support/bundle',function(q){
  if(q.method==='POST'){SUPPORT={running:true,path:'',files:0,started:Date.now()};}
  if(SUPPORT.running){var n=Math.floor((Date.now()-SUPPORT.started)/400),total=48;
    if(n<total){return J(200,{ok:true,running:true,step:'Adding Logs/VMs/APP'+String(n%12+1).padStart(2,'0')+'.log',done:n,total:total});}
    SUPPORT.running=false;SUPPORT.path='C:\\Reports\\Support\\SIMM-Support-ADMIN01-'+new Date().toISOString().replace(/\D/g,'').slice(0,8)+'-'+new Date().toISOString().replace(/\D/g,'').slice(8,14)+'.zip';SUPPORT.files=total;}
  return J(200,{ok:true,running:false,path:SUPPORT.path,files:SUPPORT.files});
});
// Write reports: the reports this version writes, a preview built from the
// demo's rows, and the files it would write (nothing is written here).
var SR_KINDS=[{"id": "executive", "title": "Executive summary", "what": "How far the move has come, what needs attention and what happens next, in plain words.", "for": "Customers and managers", "group": "migration"}, {"id": "status", "title": "Migration status", "what": "Every server and VM with its state, last copy, next sync, wave and cutover.", "for": "Daily progress", "group": "migration"}, {"id": "vms", "title": "Per-VM detail", "what": "One page per migrated VM: copies, test, cutover, fix-up, role checks and roll back.", "for": "Engineers and handover", "group": "migration"}, {"id": "schedule", "title": "Cutover schedule", "what": "What cuts over when, wave by wave, and whether each VM is ready for it.", "for": "Change windows", "group": "migration"}, {"id": "cutovers", "title": "Cutover outcomes", "what": "Each cutover with when it happened, where the new VM runs, its fix-up and role checks, and any roll back.", "for": "Change records", "group": "migration"}, {"id": "risks", "title": "Readiness and risks", "what": "Everything that needs a decision or a fix before or after a cutover, with what to do.", "for": "Review meetings", "group": "migration"}, {"id": "changes", "title": "Before and after", "what": "What each cutover changed: the old VM and the new one, renames, network and DNS changes.", "for": "Audits and tickets", "group": "migration"}, {"id": "customers", "title": "Customers and sites", "what": "Each customer or site with how many servers it has, how many moved and what needs attention.", "for": "Account reviews", "group": "migration"}, {"id": "asbuilt", "title": "As-built environment", "what": "The environment as it runs now: clusters, hosts, storage, networks and every VM with its role, host, backups and health.", "for": "Handover and documentation", "group": "environment", "needs": "environment"}, {"id": "capacity", "title": "Capacity and headroom", "what": "Processors, memory and storage in use against what the hosts have, and whether a host can be lost.", "for": "Planning and sizing", "group": "environment", "needs": "environment"}, {"id": "hardware", "title": "Host hardware and firmware", "what": "Each host's model, serial number, BIOS, processors, memory, network and storage adapters with their drivers.", "for": "Hardware and support records", "group": "environment", "needs": "environment"}, {"id": "storage", "title": "Storage", "what": "Datastores and Cluster Shared Volumes with free space, disks and LUNs, iSCSI targets and the VM disks on each.", "for": "Storage reviews", "group": "environment", "needs": "environment"}, {"id": "network", "title": "Networks and VLANs", "what": "Networks with their VLANs, each host's switches, adapters and addresses, and every VM's network adapters.", "for": "Network documentation", "group": "environment", "needs": "environment"}, {"id": "licensing", "title": "Licensing", "what": "The licenses the environment reports, how much of each is used and when it ends. Keys stay masked.", "for": "License reviews", "group": "environment", "needs": "environment"}, {"id": "directory", "title": "Active Directory and Exchange", "what": "Each domain, Exchange organization and Microsoft 365 tenant read: domain controllers, replication, policies, mailboxes, licenses and what needs attention.", "for": "Handover and health checks", "group": "environment", "needs": "directory"}, {"id": "backups", "title": "Backup coverage", "what": "Which backup plan covers each migrated VM, its last good backup and what is missing.", "for": "Backup reviews", "group": "operations", "needs": "backups"}, {"id": "roles", "title": "SQL Server and domain controller health", "what": "Every VM with a SQL Server or domain controller role: its checks before and after the move and what to look at.", "for": "Application owners", "group": "operations"}, {"id": "history", "title": "Migration history and cutover timing", "what": "Each migration's total time, the time per drive, every sync with its date and time, the errors seen and how long the cutover should take, phase by phase.", "for": "Cutover planning and handover", "group": "operations"}, {"id": "rollbacks", "title": "Roll back history", "what": "Every cutover that can be rolled back and every roll back done, with its steps and outcome.", "for": "Change records", "group": "operations"}, {"id": "changelog", "title": "Change log", "what": "Who did what and when to each VM, with the result: syncs, tests, cutovers, fix-ups and roll backs.", "for": "Audits", "group": "operations"}];
var SR_FORMATS=[{"id": "html", "name": "Interactive web page", "what": "Opens in any browser, with tiles that filter, a search and sortable columns. Works offline."}, {"id": "docx", "name": "Word", "what": "A Word document with a linked contents list, to edit or attach to a ticket."}, {"id": "pdf", "name": "PDF", "what": "A PDF with bookmarks and links, to send or print."}, {"id": "xlsx", "name": "Excel", "what": "An Excel workbook: a summary sheet and one sheet per table, with filters on every column."}, {"id": "csv", "name": "CSV", "what": "The report's main table, for a spreadsheet."}, {"id": "md", "name": "Markdown", "what": "Plain text with tables, to paste into a ticket, wiki or e-mail."}, {"id": "json", "name": "JSON", "what": "Every value of the report as data, for another tool or a script."}];
var SR_OPTIONS={"accents": [{"id": "blue", "name": "Blue", "hex": "#2563EB"}, {"id": "teal", "name": "Teal", "hex": "#0F8B8D"}, {"id": "green", "name": "Green", "hex": "#2F855A"}, {"id": "purple", "name": "Purple", "hex": "#6B46C1"}, {"id": "orange", "name": "Orange", "hex": "#C05621"}, {"id": "red", "name": "Red", "hex": "#C53030"}, {"id": "slate", "name": "Slate", "hex": "#475569"}], "groups": [{"id": "", "name": "Don't group"}, {"id": "customer", "name": "Customer or site"}, {"id": "state", "name": "State"}, {"id": "wave", "name": "Wave"}, {"id": "plan", "name": "Plan or job"}, {"id": "method", "name": "How it moves"}, {"id": "environment", "name": "Environment"}, {"id": "cluster", "name": "Cluster"}, {"id": "host", "name": "Host"}, {"id": "datastore", "name": "Datastore or volume"}, {"id": "network", "name": "Network"}, {"id": "power", "name": "Power state"}, {"id": "os", "name": "Operating system"}, {"id": "role", "name": "Role"}, {"id": "result", "name": "Result"}, {"id": "by", "name": "Who did it"}, {"id": "vm", "name": "VM"}], "sorts": [{"id": "", "name": "As the report puts them (what needs attention first)"}, {"id": "name", "name": "By name"}, {"id": "newest", "name": "Newest first"}, {"id": "oldest", "name": "Oldest first"}], "themes": [{"id": "", "name": "Light"}, {"id": "dark", "name": "Dark"}, {"id": "auto", "name": "Follow the reader's setting"}], "details": [{"id": "", "name": "Full: every row and every part"}, {"id": "summary", "name": "Summary: chapters, tiles, charts and the first rows"}]};
function srTone(state){return {cutover:'good',insync:'good',failed:'bad',behind:'warn',paused:'warn',seeding:'live',syncing:'live',cuttingover:'live',testing:'live'}[state]||'';}
function srDemoDoc(kind,list,who){var k=SR_KINDS.filter(function(x){return x.id===kind;})[0]||SR_KINDS[0],moved=list.filter(function(r){return r.state==='cutover';}).length,bad=list.filter(function(r){return r.state==='failed'||r.state==='behind';});
 if(kind==='directory'){
  var sources=X.directoryReportRows(),issues=[];
  var overview=sources.map(function(s){
   s.findings.forEach(function(f){issues.push({cells:[{text:s.source,bold:true},{text:f.area,tone:f.severity},{text:f.say}]});});
   return {cells:[{text:s.source,bold:true},{text:s.kind},{text:s.summary}]};
  });
  return {kind:kind,title:k.title,subtitle:'Directory and Exchange',facts:[['Sources',String(sources.length)],['Findings',String(issues.length)]],
   sections:[
    {id:'sources',title:'Sources',level:1,blocks:[{kind:'table',table:{id:'sources',columns:['Source','Type','Inventory'],rows:overview,empty:'Read a directory or Exchange source in Discovery first.'}}]},
    {id:'findings',title:'Findings',level:1,blocks:[{kind:'table',table:{id:'findings',columns:['Source','Area','Finding'],rows:issues,empty:sources.length?'No findings.':'No sources read.'}}]}
   ]};
 }
 var table={id:'servers',columns:['Server','How','State','Customer'],weights:[30,25,25,20],rows:list.map(function(r){return {tone:'state:'+r.state,cells:[{text:r.name,bold:true},{text:r.method||''},{text:r.stateText||r.state,tone:srTone(r.state)},{text:r.customer||''}]};})};
 if(kind==='risks'){table={id:'risks',columns:['Server','What','What to do'],weights:[25,40,35],rows:bad.map(function(r){return {cells:[{text:r.name,bold:true},{text:r.reason||r.stateText,tone:'bad'},{text:'Open it in All jobs and servers and use the fix shown there.'}]};}),empty:'Nothing needs attention.'};}
 return {kind:kind,title:k.title,subtitle:'For '+(who&&who!=='\u0000none'?who:'all servers'),facts:[['Written',new Date().toISOString().slice(0,16).replace('T',' ')],['Servers',String(list.length)],['Written by',X.COMPUTER]],
  tiles:[{value:list.length?Math.round(100*moved/list.length)+'%':'0%',label:'Moved',tone:'good'},{value:String(bad.length),label:'Need attention',tone:bad.length?'bad':'good'},{value:String(list.length-moved),label:'Still to move',tone:'live'}],
  sections:[{id:'s1',title:kind==='risks'?'What needs attention':'Servers',level:1,lead:k.what,blocks:[{kind:'chart',chart:{title:'Where the servers are',unit:'servers',bars:[{label:'Moved',value:moved,max:list.length,tone:'good'},{label:'Need attention',value:bad.length,max:list.length,tone:'bad'},{label:'Still to move',value:list.length-moved,max:list.length}]}},{kind:'table',table:table}]}]};}
on('/api/report/savecopy',function(q){return J(200,{ok:true,path:'C:\\Users\\admin\\Documents\\'+String((q.data&&q.data.kind)||'report').replace(/[^A-Za-z0-9]+/g,'-')+'-copy'});});
on('/api/vmware/tree-report',function(q){
  var d=q.data||{},formats=d.formats||[];
  if(!d.title||!formats.length||!(d.sections||[]).length){return bad('Choose a discovery object and a report format.');}
  return J(200,{ok:true,folder:'Demo • Discovery Reports',folderKind:'discoveryreport:demo:folder',files:formats.map(function(f){
    return {kind:'discovery',title:d.title,format:f,name:'Discovery-Report.'+f,openKind:'discoveryreport:demo:'+f};
  })});
});
on('/api/servers/report',function(q){var d=q.data||{},who=d.customer||'';var list=rows().rows.filter(function(r){return !who||(who==='\u0000none'?!r.customer:String(r.customer||'').toLowerCase()===who.toLowerCase());});
 if(d.list){var envs=VM.inventory?[{server:VM.inventory.server,type:VM.inventory.serverType||'',name:VM.inventory.server}]:[];return J(200,{ok:true,kinds:SR_KINDS,formats:SR_FORMATS,options:SR_OPTIONS,environments:envs});}
 if(d.preview){return J(200,{ok:true,doc:srDemoDoc(d.preview,list,who)});}
 var tag=(who&&who!=='\u0000none'?who.replace(/[^A-Za-z0-9]+/g,'-'):'All-servers')+'-'+new Date().toISOString().replace(/\D/g,'').slice(0,12),folder='C:\\Reports\\Status-Reports';
 if(d.kinds){var files=[];d.kinds.forEach(function(id){var k=SR_KINDS.filter(function(x){return x.id===id;})[0];(d.formats||[]).forEach(function(f){var name=k.title.replace(/[^A-Za-z0-9]+/g,'-')+'-'+tag+'.'+f;files.push({kind:id,title:k.title,format:f,name:name,path:folder+'\\'+name});});});return J(200,{ok:true,files:files,folder:folder,rows:list.length});}
 return J(200,{ok:true,path:folder+'\\Status-'+tag+'.html',rows:list.length});});
on('/api/servers',function(q){var d=q.data;
 if(q.method==='GET'){var r=rows();return J(200,{ok:true,local:{hyperV:true,computer:X.COMPUTER,running:V.receiver.running,folder:V.receiver.folder||'',defaultFolder:'C:\\ClusterStorage\\Volume2\\Replicas',port:44380,addresses:['192.0.2.40']},rows:r.rows,summary:r.summary,bulk:BULK,hyperVHere:true,isAdministrator:true,inventory:VM.inventory?VM.inventory.server:'',console:true,now:iso()});}
 if(d.action==='stop'){BULK.stop=true;return ok();}
 if(d.action==='newplan'||d.action==='joinplan'||d.action==='deleteplan'){return groupAction(d);}
 var keys=d.keys||[];if(['cutover','test','endtest'].indexOf(d.action)>=0&&String(d.confirm)!==String(keys.length)){return bad('Confirm with the number of servers, '+keys.length+'.');}
 BULK={running:true,action:d.action,total:keys.length,results:[],started:iso()};var all=rows().rows;var i=0;
 var iv=setInterval(function(){if(i>=keys.length||BULK.stop){clearInterval(iv);BULK.running=false;BULK.ended=iso();delete BULK.stop;return;}var k=keys[i++],row=all.filter(function(r){return r.key===k;})[0]||{name:k,actions:[]};var res=bulkOne(d,row);BULK.results.push({key:k,name:row.name,ok:res.ok,text:res.text});},600);
 return J(202,{ok:true,count:keys.length});});
function bulkOne(d,row){var a=d.action;if(a!=='wave'&&a!=='createjob'&&row.actions.indexOf(a)<0){return {ok:false,text:'Skipped: '+(row.stateText||'')+' rows cannot '+a+'.'};}
 if(row.kind==='plan'){var p=planById(row.plan),v=p&&p.vms.filter(function(x){return x.id===row.vm;})[0];if(!v){return {ok:false,text:'Not found.'};}
  if(a==='sync'){v.syncNow=true;return {ok:true,text:'Sync asked.'};}if(a==='pause'||a==='resume'){var pon=a==='pause';if(!pon&&p.paused){p.paused=false;p.vms.forEach(function(o){if(o!==v&&o.state!=='done'){o.paused=true;}});}v.paused=pon;return {ok:true,text:pon?'Paused. The rest of its plan carries on.':'Resumed. The rest of its plan is left as it was.'};}
  if(a==='test'){v.state='testing';v.test={name:v.name+'-TEST',vmId:uuid(),folder:'',copies:[],children:[],started:iso()};return {ok:true,text:'Test VM '+v.name+'-TEST started, not connected.'};}
  if(a==='endtest'){delete v.test;v.state='ready';v.testedAt=iso();return {ok:true,text:'Test ended.'};}
  if(a==='cutover'){v.cutoverAt=d.at&&d.at!==X.ZERO?d.at:iso();return {ok:true,text:d.at&&d.at!==X.ZERO?'Cutover scheduled.':'Cutting over now.'};}
  if(a==='cancelcutover'){delete v.cutoverAt;return {ok:true,text:'Cutover canceled.'};}
  if(a==='wave'){v.wave=d.wave;var pv=VM.plan.vms.filter(function(x){return x.id===v.id;})[0];if(pv){pv.wave=d.wave;pv.manual=true;}return {ok:true,text:'Wave '+d.wave+'.'};}}
 if(row.kind==='job'){var ag=agentById(row.agent),j=ag&&ag.live.jobs.filter(function(x){return x.spec.id===row.job;})[0];if(!j){return {ok:false,text:'Not found.'};}
  if(j.status.native||j.status.rehearsing||j._outage||j._held&&a!=='endtest')return {ok:false,text:'Wait for the active exercise or reset the demo.'};
  if(a==='sync'){j.status.nextRun=iso();return {ok:true,text:'Round started.'};}if(a==='pause'||a==='resume'){demoJobPause(ag.id,j,a==='pause');return {ok:true,text:a==='pause'?'Paused.':'Resumed.'};}
  if(a==='cutover'){
   if(d.at&&d.at!==X.ZERO){j.spec.cutoverAt=d.at;return {ok:true,text:'Cutover scheduled.'};}
   var reason=startJobCut(ag,j);return {ok:!reason,text:reason||'Cutting over.'};
  }
  if(a==='cancelcutover'){delete j.spec.cutoverAt;return {ok:true,text:'Schedule canceled.'};}
  if(a==='wave'){j._wave=d.wave;return {ok:true,text:'Wave '+d.wave+'.'};}
  if(a==='test'){
   if(!availableJob(j)||!j.status.disks.length)return {ok:false,text:'No complete test copy is available.'};
   takeCopies(ag,j,'test',ag.name+'-TEST',j.status.disks.map(function(d){return d.target;}));
   return {ok:true,text:'Test VM started from the copies.'};
  }
  if(a==='endtest'){
   var test=FAIL.failovers.find(function(f){return f.id===j._holdId&&f.mode==='test';});
   if(!test)return {ok:false,text:'No test VM is running for this job.'};
   releaseCopies(test);return {ok:true,text:'Test ended.'};
  }
 }
 if(row.kind==='agent'&&a==='createjob'){var ag2=agentById(row.agent);var nj=job('j-'+Math.random().toString(16).slice(2,10),ag2.name+' to HV01',[GB(80),GB(200)]);var tmpl=d.template||{};nj.spec.stopServices=(tmpl.servicesByAgent?tmpl.servicesByAgent[row.agent]:tmpl.stopServices)||[];nj.spec.shutdownAfterCutover=!!tmpl.shutdownAfterCutover;nj.status.state='syncing';nj.status.lastStart=iso();nj._seedLeft=true;ag2.live.jobs.push(nj);if(GROUPS.member['agent:'+ag2.id]){GROUPS.member['job:'+ag2.id+'|'+nj.spec.id]=GROUPS.member['agent:'+ag2.id];delete GROUPS.member['agent:'+ag2.id];}return {ok:true,text:'Job created; the first copy started.'};}
 if(row.kind==='vm'&&a==='wave'){var pv2=VM.plan.vms.filter(function(x){return x.id===row.vm;})[0];if(pv2){pv2.wave=d.wave;pv2.manual=true;}return {ok:true,text:'Wave '+d.wave+'.'};}
 return {ok:false,text:'Skipped.'};}

/* ---------- VM console ---------- */
var CN={};var cnSeq=1;
function screen(kind,o){var c=document.createElement('canvas');c.width=1024;c.height=768;var g=c.getContext('2d');
 var grad=g.createLinearGradient(0,0,1024,768);grad.addColorStop(0,'#0b3a6e');grad.addColorStop(1,'#06223f');g.fillStyle=grad;g.fillRect(0,0,1024,768);
 g.fillStyle='#fff';g.font='300 96px Segoe UI, sans-serif';var d=new Date();var hh=d.getHours(),mm=d.getMinutes();
 if(kind==='lock'){g.fillText((hh<10?'0':'')+hh+':'+(mm<10?'0':'')+mm,64,560);g.font='300 32px Segoe UI, sans-serif';g.fillText(d.toLocaleDateString('en-US',{weekday:'long',month:'long',day:'numeric'}),70,610);g.font='20px Segoe UI, sans-serif';g.fillText('Press Ctrl+Alt+Delete to sign in.',70,690);}
 else if(kind==='signin'){g.fillStyle='rgba(255,255,255,.12)';g.beginPath();g.arc(512,250,70,0,7);g.fill();g.fillStyle='#fff';g.font='36px Segoe UI, sans-serif';g.textAlign='center';g.fillText('EXAMPLE\\admin',512,370);g.fillStyle='#fff';g.fillRect(362,400,300,36);g.fillStyle='#222';g.font='22px Segoe UI, sans-serif';g.textAlign='left';g.fillText(o&&o.typed?'\u25CF'.repeat(Math.min(18,o.typed)):'Password',372,426);g.fillStyle='#ccc';g.textAlign='center';g.font='16px Segoe UI, sans-serif';g.fillText('Type with the keyboard, or use Paste as typing.',512,470);g.textAlign='left';}
 else{g.fillStyle='#1e1e1e';g.fillRect(0,0,1024,768);g.fillStyle='#f3f3f3';g.fillRect(80,60,860,560);g.fillStyle='#2b579a';g.fillRect(80,60,860,40);g.fillStyle='#fff';g.font='18px Segoe UI, sans-serif';g.fillText('Server Manager',96,86);g.fillStyle='#222';g.font='26px Segoe UI, sans-serif';g.fillText('Welcome to Server Manager',110,150);g.font='16px Segoe UI, sans-serif';
  (function(n){var v=X.findVMByName(n)||{};var ip=v.ipAddress||'192.0.2.50';var r=/^DC/i.test(n)?'Active Directory Domain Services, DNS Server':/^SQL/i.test(n)?'SQL Server 2019 (MSSQLSERVER)':/^FS|FS0/i.test(n)?'File and Storage Services':/^WEB/i.test(n)?'Web Server (IIS)':/^PRINT/i.test(n)?'Print and Document Services':'Application Server';return ['Local Server: '+n,'Roles: '+r,'Network: Ethernet  '+ip+' (static)','Activation: Windows is activated'];})(o&&o.name||'APP01').forEach(function(t,i){g.fillText(t,110,200+i*32);});g.fillStyle='#202020';g.fillRect(0,728,1024,40);g.fillStyle='#fff';g.font='14px Segoe UI, sans-serif';g.fillText(hhmmss().slice(0,5),960,752);}
 g.fillStyle='rgba(255,255,255,.55)';g.font='13px Segoe UI, sans-serif';g.textAlign='right';g.fillText('Demo console: '+(o&&o.name||'VM'),1012,20);g.textAlign='left';
 return c.toDataURL('image/png').split(',')[1];}
function push(s){var png=screen(s.screen,{name:s.view.target.name,typed:s.typed});s.listeners.forEach(function(f){f('tiles',[{x:0,y:0,png:png}]);});}
function pushState(s){s.listeners.forEach(function(f){f('state',s.view);});}
on(/^\/api\/console\/([a-z]+)$/,function(q){var a=q.match[1],d=q.data,s=CN[d.id];
 if(a==='open'){var tg=d.target||d;var plat=tg.platform||'vmware';var caps=plat==='hyperv'?{display:'live',keyboard:true,mouse:true,typeText:true,clipToGuest:true,clipFrom:false,clipFromWhy:'Hyper-V\'s console passes no clipboard out of the VM. Use Read text from the screen, or Text from a file in the VM.',filesTo:true,filesFrom:true,filesHow:'PowerShell Direct, with an account in the VM.',native:['vmconnect','rdp'],notes:['Shown through the Hyper-V host\'s console connection (port 2179, the one Virtual Machine Connection uses): only the parts of the screen that change are sent, at the VM\'s full resolution.','Works before the VM has a network.','Nothing is installed in the VM.']}
   :{display:'live',keyboard:true,mouse:true,typeText:true,clipToGuest:true,clipFrom:true,clipFromWhy:'Text the VM copies arrives here when VMware Tools passes it on.',filesTo:true,filesFrom:true,filesHow:'Through VMware Tools\' file transfer, with an account in the VM.',native:['vmrc'],notes:['Uses the vSphere session from Discovery (a WebMKS ticket); no password is asked for.','Nothing is installed in the VM.']};
  var id='cn'+(cnSeq++);CN[id]={screen:'lock',typed:0,listeners:[],view:{id:id,target:tg,platformName:plat==='hyperv'?'Hyper-V':'VMware',where:plat==='hyperv'?(tg.host||'HV01')+' (Hyper-V console)':(tg.host||'esx01.example.com')+' (WebMKS)',caps:caps,status:'connected',message:'',typing:false,started:iso()}};
  return ok({session:CN[id].view});}
 if(!s){return ok();}
 if(a==='keys'){if(d.combo==='ctrlaltdel'&&s.screen==='lock'){s.screen='signin';s.typed=0;push(s);}return ok();}
 if(a==='input'){(d.events||[]).forEach(function(e){if(e.t!=='k'||!e.d){return;}if(s.screen==='lock'&&(e.s===0xffff||e.s===0xff9f)){return;}if(s.screen==='signin'){if(e.s===0xff0d){s.screen='desktop';push(s);}else if(e.s===0xff08){s.typed=Math.max(0,s.typed-1);push(s);}else if(e.s>=32&&e.s<127){s.typed++;push(s);}}});return ok();}
 if(a==='type'){if(d.stop){s.view.typing=false;pushState(s);return ok();}var txt=String(d.text||'');s.view.typing=true;pushState(s);var n=0;var iv=setInterval(function(){if(!s.view.typing||n>=txt.length){clearInterval(iv);s.view.typing=false;pushState(s);if(s.screen==='signin'&&/\n$/.test(txt)){s.screen='desktop';push(s);}return;}if(s.screen==='signin'&&txt[n]!=='\n'){s.typed++;push(s);}n++;},Math.max(20,d.delayMs||40));return ok();}
 if(a==='file'){s.view.file={direction:d.direction,status:'done',bytes:24576,message:'Copied 24 KB.'};pushState(s);return J(202,{ok:true});}
 if(a==='ocr'){return ok({text:s.screen==='desktop'?'Welcome to Server Manager\nLocal Server: '+s.view.target.name+'\nActivation: Windows is activated':s.screen==='signin'?'EXAMPLE\\admin\nPassword':'Press Ctrl+Alt+Delete to sign in.',language:'en-US'});}
 if(a==='text'){return ok(d.guest?{text:'Windows IP Configuration\n\nEthernet adapter Ethernet:\n   IPv4 Address. . . . . . . . . . . : 192.0.2.50\n   Subnet Mask . . . . . . . . . . . : 255.255.255.0\n   Default Gateway . . . . . . . . . : 192.0.2.1'}:{ok:false,error:'Type the path of the text file in the VM.'});}
 if(a==='native'){X.demoToast('In the real application this opens '+(d.kind==='vmrc'?'VMware Remote Console':d.kind==='rdp'?'an Enhanced session (.rdp)':'Hyper-V Virtual Machine Connection')+'.');return ok();}
 if(a==='close'){s.view.status='closed';s.view.message='The console was closed.';pushState(s);delete CN[d.id];return ok();}
 return ok();});
function FakeES(url){var es=this,u=new URL(url,location.href),id=u.searchParams.get('id');this.readyState=1;this._l={};this.url=url;
 setTimeout(function(){var s=CN[id];if(!s){return;}var f=function(name,data){var h=es._l[name]||[];h.forEach(function(fn){fn({data:JSON.stringify(data)});});};s.listeners.push(f);es._f=f;es._s=s;f('size',{w:1024,h:768});push(s);f('state',s.view);},60);}
FakeES.prototype.addEventListener=function(n,fn){(this._l[n]=this._l[n]||[]).push(fn);};
FakeES.prototype.close=function(){this.readyState=2;if(this._s){var i=this._s.listeners.indexOf(this._f);if(i>=0){this._s.listeners.splice(i,1);}}};
window.EventSource=FakeES;
// Since 3.6.45 the console reads its stream with fetch and the X-App-Token
// header (cnStream), so the demo answers that request with the same events.
(function(){var realFetch=window.fetch&&window.fetch.bind(window);
 window.fetch=function(input,init){var url=typeof input==='string'?input:(input&&input.url)||'';var u=new URL(url,location.href);
  if(u.pathname!=='/api/console/stream'){return realFetch?realFetch(input,init):Promise.reject(new Error('no fetch'));}
  var id=u.searchParams.get('id'),enc=new TextEncoder(),signal=init&&init.signal,f=null,sess=null;
  var body=new ReadableStream({start:function(ctl){
    function stop(){if(sess&&f){var i=sess.listeners.indexOf(f);if(i>=0){sess.listeners.splice(i,1);}}try{ctl.close();}catch(e){}}
    if(signal){if(signal.aborted){stop();return;}signal.addEventListener('abort',stop);}
    setTimeout(function(){sess=CN[id];if(!sess){stop();return;}
     f=function(name,data){try{ctl.enqueue(enc.encode('event: '+name+'\ndata: '+JSON.stringify(data)+'\n\n'));}catch(e){}};
     sess.listeners.push(f);f('size',{w:1024,h:768});push(sess);f('state',sess.view);},60);}});
  return Promise.resolve(new Response(body,{status:200,headers:{'Content-Type':'text/event-stream'}}));};})();

/* ---------- Migration history & 4-phase cutover estimate ---------- */
function demoMakeCutoverEst(m,opts){
  opts=opts||{};
  var shut=typeof opts.shutdown==='boolean'?opts.shutdown:(m&&m.shutdown!==false);
  var rest=typeof opts.restart==='boolean'?opts.restart:(m?!!m.restart:true);
  var full=!!opts.fullReadAtCutover;
  var p1Sec=full?1980:(m&&m.id==='job:ag1|j-live'?195:140);
  var p2Sec=shut?95:0;
  var p3Sec=m&&m.kind==='agent'?(full?210:155):175;
  var p4Sec=rest?(m&&m.kind==='volsync'?165:95):0;
  var total=p1Sec+p2Sec+p3Sec+p4Sec;
  return {
    migrationId:m?m.id:'',
    name:m?m.name:'Server',
    topology:m&&m.kind==='vmplan'?'vmplan-direct':'live-files',
    confidence:(m&&m.syncCount>=5)?'medium':'low',
    measuredFrom:(m&&m.syncCount)||0,
    dataAgeSeconds:180,
    totalSeconds:total,
    minSeconds:Math.round(total*0.72),
    maxSeconds:Math.round(total*1.32),
    warnings:[],
    assumptions:['Demo estimate built from the sample rounds, drives, and cutover options chosen.'],
    phases:[
      {id:'final_copy_source',title:'Final copy from source',seconds:p1Sec,minSeconds:Math.round(p1Sec*0.7),maxSeconds:Math.round(p1Sec*1.35),applicable:true,source:full?'derived':'measured',basis:full?'Full read of copyable data excluding Volume Shadow Copy storage.':'Parallel final pass across drives (longest drive sets the pace).'},
      {id:'turn_off_source',title:'Turn off source',seconds:p2Sec,minSeconds:shut?65:0,maxSeconds:shut?135:0,applicable:shut,source:shut?'default':'not_applicable',basis:shut?'Stops listed services and cleanly shuts down the source server.':'Skipped because shutting down the source server is turned off.'},
      {id:'final_copy_destination',title:'Final copy to destination',seconds:p3Sec,minSeconds:Math.round(p3Sec*0.75),maxSeconds:Math.round(p3Sec*1.3),applicable:true,source:'default',basis:'Prepares the destination system, drivers, IP settings, and drive letters.'},
      {id:'reboot_destination',title:'Reboot into production on destination',seconds:p4Sec,minSeconds:rest?Math.round(p4Sec*0.7):0,maxSeconds:rest?Math.round(p4Sec*1.35):0,applicable:rest,source:rest?'default':'not_applicable',basis:rest?'Reboots into production on the destination server and brings roles online.':'Skipped because automatic restart is turned off.'}
    ]
  };
}
function demoHistoryRecords(){
  var items=[
    {
      id:'job:ag1|j-live',kind:'volsync',name:'SQL01',source:'SQL01.corp.example.com',target:X.COMPUTER,method:'live-files',state:'active',shutdown:true,restart:true,
      firstSyncAt:iso(Date.now()-3*86400000),lastSyncAt:iso(Date.now()-3*60000),totalWallSeconds:3*86400,totalActiveSeconds:4680,totalDriveSeconds:7120,syncCount:8,failedSyncCount:0,errorCount:1,
      drives:[
        {key:'C:',label:'System',kind:'volume',method:'files',sourceBytes:68*G,usedBytes:290*G,shadowStorageBytes:222*G,syncCount:8,deltaCount:7,failedCount:0,errorCount:0,totalSeconds:1820,initialSeconds:1180,lastSeconds:90,medianDeltaSeconds:92,lastSyncAt:iso(Date.now()-4*60000)},
        {key:'D:',label:'SQLData',kind:'volume',method:'files',sourceBytes:72*G,usedBytes:368*G,shadowStorageBytes:296*G,syncCount:8,deltaCount:7,failedCount:0,errorCount:1,totalSeconds:2980,initialSeconds:1580,lastSeconds:185,medianDeltaSeconds:190,lastSyncAt:iso(Date.now()-3*60000)},
        {key:'E:',label:'Logs',kind:'volume',method:'files',sourceBytes:120*G,usedBytes:120*G,shadowStorageBytes:0,syncCount:8,deltaCount:7,failedCount:0,errorCount:0,totalSeconds:2320,initialSeconds:1320,lastSeconds:140,medianDeltaSeconds:135,lastSyncAt:iso(Date.now()-3*60000)}
      ],
      syncs:[
        {id:'s1',seq:1,kind:'initial',status:'done',startedAt:iso(Date.now()-3*86400000),finishedAt:iso(Date.now()-3*86400000+1920000),durationSeconds:1920,bytesTransferred:260*G,drives:[{key:'C:',durationSeconds:1180,status:'done'},{key:'D:',durationSeconds:1580,status:'done'},{key:'E:',durationSeconds:1320,status:'done'}],errors:[]},
        {id:'s7',seq:7,kind:'sync',status:'warning',startedAt:iso(Date.now()-3600000),finishedAt:iso(Date.now()-3405000),durationSeconds:195,bytesTransferred:2*G,drives:[{key:'C:',durationSeconds:95,status:'done'},{key:'D:',durationSeconds:195,status:'warning'},{key:'E:',durationSeconds:135,status:'done'}],errors:[{at:iso(Date.now()-3405000),scope:'drive',drive:'D:',code:'32',message:'1 file was still in use while running and waits for the final cutover pass.',filesCount:1,sampleFiles:['D:\\SQL\\prod.mdf']}]},
        {id:'s8',seq:8,kind:'sync',status:'done',startedAt:iso(Date.now()-395000),finishedAt:iso(Date.now()-200000),durationSeconds:185,bytesTransferred:1*G,drives:[{key:'C:',durationSeconds:90,status:'done'},{key:'D:',durationSeconds:185,status:'done'},{key:'E:',durationSeconds:140,status:'done'}],errors:[]}
      ],cutovers:[]
    }
  ];
  REPL.agents.forEach(function(a){(a.live&&a.live.jobs||[]).forEach(function(j){
    var id='job:'+a.id+'|'+j.spec.id;
    if(items.some(function(x){return x.id===id||x.name===j.spec.name;})){return;}
    items.push({
      id:id,kind:'agent',agentId:a.id,jobId:j.spec.id,name:j.spec.name,source:a.name,target:(j.spec.receiver&&j.spec.receiver.address)||'HV01',method:'agent',state:j.status.state==='cut-over'?'completed':'active',shutdown:!!j.spec.shutdownAfterCutover,restart:false,
      firstSyncAt:j.status.initialCopyAt||iso(Date.now()-86400000),lastSyncAt:j.status.lastEnd||iso(Date.now()-600000),totalWallSeconds:86400,totalActiveSeconds:1840,totalDriveSeconds:1840,syncCount:j.status.rounds||4,failedSyncCount:0,errorCount:0,
      drives:(j.status.disks||[]).map(function(d,i){return {key:'Disk '+i,label:d.source||('Disk '+i),kind:'disk',method:'agent',syncCount:j.status.rounds||4,deltaCount:Math.max(0,(j.status.rounds||4)-1),failedCount:0,errorCount:0,totalSeconds:920,initialSeconds:620,lastSeconds:95,medianDeltaSeconds:95,lastSyncAt:j.status.lastEnd||iso(Date.now()-600000)};}),
      syncs:[{id:'r1',seq:1,kind:'sync',status:'done',startedAt:j.status.lastStart||iso(Date.now()-695000),finishedAt:j.status.lastEnd||iso(Date.now()-600000),durationSeconds:j.status.lastDurationSeconds||95,bytesTransferred:j.status.lastSent||GB(1),drives:[{key:'Disk 0',durationSeconds:95,status:'done'}],errors:[]}],cutovers:[]
    });
  });});
  PLANS.forEach(function(p){(p.vms||[]).forEach(function(v){
    var id='plan:'+p.id+':'+v.id;
    items.push({
      id:id,kind:'vmplan',planId:p.id,vmId:v.id,planName:p.name,name:v.name,source:p.server||'vcenter.example.com',target:X.COMPUTER,method:v.method||'live',state:v.state==='done'?'completed':(v.state==='failed'?'failed':'active'),shutdown:true,restart:true,
      firstSyncAt:iso(Date.now()-43200000),lastSyncAt:v.lastEnded||iso(Date.now()-900000),totalWallSeconds:43200,totalActiveSeconds:1260,totalDriveSeconds:1260,syncCount:v.rounds||3,failedSyncCount:v.state==='failed'?1:0,errorCount:v.state==='failed'?1:0,
      drives:[{key:'Disk 1',label:v.name+' OS',kind:'disk',method:v.method||'live',syncCount:v.rounds||3,deltaCount:Math.max(0,(v.rounds||3)-1),failedCount:v.state==='failed'?1:0,errorCount:v.state==='failed'?1:0,totalSeconds:1260,initialSeconds:900,lastSeconds:180,medianDeltaSeconds:180,lastSyncAt:v.lastEnded||iso(Date.now()-900000)}],
      syncs:[{id:'p1',seq:v.rounds||1,kind:'sync',status:v.state==='failed'?'failed':'done',startedAt:iso(Date.now()-1080000),finishedAt:iso(Date.now()-900000),durationSeconds:180,bytesTransferred:v.lastWritten||GB(2),drives:[{key:'Disk 1',durationSeconds:180,status:v.state==='failed'?'failed':'done'}],errors:v.state==='failed'?[{at:iso(Date.now()-900000),scope:'disk',drive:'Disk 1',message:v.error||'Export timed out'}]:[]}],cutovers:[]
    });
  });});
  return items;
}
function demoFindHistory(q,d){
  var items=demoHistoryRecords(),key=(q&&q.query.get('key'))||(d&&d.key)||'',ag=(q&&q.query.get('agent'))||(d&&d.agent)||'',jb=(q&&q.query.get('job'))||(d&&d.job)||'',pl=(q&&q.query.get('plan'))||(d&&d.plan)||'',vm=(q&&q.query.get('vm'))||(d&&d.vm)||'';
  if(!key&&ag&&jb){key='job:'+ag+'|'+jb;}
  if(!key&&pl&&vm){key='plan:'+pl+':'+vm;}
  return items.filter(function(x){return x.id===key||x.name.toLowerCase()===key.toLowerCase();})[0]||items[0]||null;
}
on('/api/history/migrations',function(q){
  if(q.method!=='GET'){return J(405,{ok:false,error:'Method not allowed.'});}
  var key=q.query.get('key')||'',ag=q.query.get('agent')||'',jb=q.query.get('job')||'',pl=q.query.get('plan')||'',vm=q.query.get('vm')||'';
  if(key||(ag&&jb)||(pl&&vm)){
    var m=demoFindHistory(q,null);
    return J(200,{ok:true,migration:m,estimate:m?demoMakeCutoverEst(m):null,now:iso()});
  }
  var list=demoHistoryRecords(),ests={},totA=0,totD=0,totS=0,wErr=0;
  list.forEach(function(m){ests[m.id]=demoMakeCutoverEst(m);totA+=m.totalActiveSeconds||0;totD+=m.totalDriveSeconds||0;totS+=m.syncCount||0;if((m.errorCount||0)>0){wErr++;}});
  return J(200,{ok:true,summary:{totalMigrations:list.length,totalActiveSeconds:totA,totalDriveSeconds:totD,totalSyncs:totS,migrationsWithErrors:wErr},migrations:list,estimates:ests,migration:null,estimate:null,now:iso()});
});
on('/api/history/cutover-estimate',function(q){
  var d=q.method==='POST'?(q.data||{}):{};
  var opts={};
  if(q.method==='POST'){opts=d;}
  else{
    var sd=q.query.get('shutdown'),rs=q.query.get('restart'),fr=q.query.get('fullRead');
    if(sd==='0'||sd==='false'){opts.shutdown=false;}else if(sd==='1'||sd==='true'){opts.shutdown=true;}
    if(rs==='0'||rs==='false'){opts.restart=false;}else if(rs==='1'||rs==='true'){opts.restart=true;}
    if(fr==='1'||fr==='true'){opts.fullReadAtCutover=true;}
  }
  var m=demoFindHistory(q,d);
  if(!m){return J(404,{ok:false,error:'That migration record was not found.'});}
  return J(200,{ok:true,estimate:demoMakeCutoverEst(m,opts),now:iso()});
});

// The examples use the same saved jobs, paired target and copy timers as the rest of the demo.
X.liveExamples={job:job,find:demoJob,agent:agentById,target:targetById,store:vsStore,pause:demoJobPause,space:demoWindowsSpace,readiness:driveReadiness,available:availableJob,destination:cutDestination};
seedRepl();seedPlans();
})();
