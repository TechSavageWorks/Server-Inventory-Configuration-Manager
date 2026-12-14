/* Windows migration examples. All server facts and changes live in this
   tab. A reload discards reviews, reservations and simulated copies. */
(function(){
'use strict';
var X=window.__DEMO_INTERNAL__,R=X.liveExamples,S=X.REPL;
var ok=X.ok,bad=X.bad,iso=X.iso,now=X.now,copy=X.clone,G=1073741824,M=1048576;
var example=new URL(location.href).searchParams.get('example');
var agent='ag5',id='j-app03',tid='tg-app03',src='app03.example.com',dst='app03-new.example.com';
var review=null,serial=0,hold=null,members={},revision=1;
var target=R.target(tid),store=R.store(tid);

function seedWindows(clean){
 var a=R.agent(agent),j=R.job(id,'APP03 to APP03-NEW',[]),t=now(),at=iso(t-90000);
 a.live.version=target.live.info.version=X.S.appVersion;
 Object.assign(j.spec,{filesOnly:true,receiver:{address:target.address,thumbprint:target.thumbprint},
  stopServices:['W3SVC'],intervalMinutes:15});
 Object.assign(j.status,{rounds:clean?3:0,initialCopyAt:clean?iso(t-3600000):X.ZERO,
  recoveryPoint:clean?at:X.ZERO,lastEnd:clean?at:X.ZERO,nextRun:iso(t+15*60000),
  message:clean?'All files are up to date.':'Windows files are staged. The new data drive is empty.'});
 a.live.jobs.push(j);
 store.plan={source:'APP03',agent:agent,job:id,user:'EXAMPLE\\svc-mig',every:15,paused:false,
  systemMethod:'files',systemSet:true,readAt:iso(),pairs:[
   {letter:'C',label:'Windows',system:true,usedBytes:48*G,totalBytes:80*G,base:80*G,
    fileSystem:'NTFS',cluster:4096,dest:'C:\\Moved server\\C\\',state:'done',
    lastPass:at,lastOk:at,sourceBytes:48*G,syncedBytes:48*G,destUsed:48*G,copiedBytes:48*G,files:43612,syncedFiles:43612},
   {letter:'D',label:'Data',usedBytes:190*G,totalBytes:600*G,fileSystem:'NTFS',cluster:4096,
    dest:'X:\\',state:clean?'done':'waiting',lastOk:clean?at:'',lastPass:clean?at:'',
    sourceBytes:190*G,syncedBytes:clean?190*G:0,destUsed:clean?190*G:0,copiedBytes:clean?190*G:0,
    files:8240,syncedFiles:clean?8240:0}
  ]};
 store.plan.systemWhy=R.space(store.plan);
 target.live.info.volSyncPlan=store.plan;
 S.serial++;
}
function samePair(j,p){
 return !!(j&&p&&p.job===id&&p.agent===agent&&p.source==='APP03'&&j.spec.filesOnly&&
  !(j.spec.disks||[]).length&&j.spec.receiver&&j.spec.receiver.thumbprint===target.thumbprint&&j.spec.receiver.address===target.address);
}
function dataDrive(plan){return plan.pairs.find(function(p){return p.letter==='D';});}
function diskReason(p){
 if(p.system){return 'Windows stays on the file plan.';}
 if(p.letter!=='D'||p.dest!=='X:\\'){return 'Use the root of the paired X: data drive.';}
 if(p.totalBytes!==600*G||!X.demoDestinations(tid).some(function(d){return d.path===p.dest&&d.totalBytes===p.totalBytes;})){
  return 'Use data partitions of the same size on each server.';
 }
 if(p.destUsed||p.lastOk||p.resume){return 'The data drive contains a file copy. Storage Replica needs an empty destination.';}
 return '';
}
function setupMenu(j,p){
 return {source:src,target:dst,paused:j.status.state==='paused'&&!!p.paused,
  drives:p.pairs.filter(function(d){return d.dest;}).map(function(d){
   return {drive:d.letter,destination:d.dest[0],reason:diskReason(d),size:d.totalBytes,sourceLogs:['L'],targetLogs:['K']};
  }),sql:['MSSQLSERVER'],targetSQL:['MSSQLSERVER'],exchange:true};
}
function checkDrives(key,p){
 if(!p){return bad('Read the drives for this job first.');}
 var paired=key===tid&&samePair(R.find(agent,id),p);
 var drives=p.pairs.filter(function(d){return d.dest;}).map(function(d){
  var why=paired?diskReason(d):'Choose the paired APP03 example to review this method.';
  var journal=!!p.watch&&d.fileSystem==='NTFS'&&!!d.lastOk;
  return {letter:d.letter,chosen:journal?'journal':'scheduled',summary:'The current file plan is unchanged.',
   methods:[{id:'journal',name:'NTFS journal',grade:journal?'pass':'warn',summary:journal?'Quick copies are active.':'Use the file schedule until a clean first copy.'},
    {id:'storage-replica',name:'Storage Replica',grade:why?'fail':'pass',automatic:!why,summary:why||'Review the two data drives and separate log drives before setup.'}]};
 });
 return ok({source:{},checked:iso(),drives:drives,server:paired?[
  {name:'SQL Server',summary:'Use Sales in the existing Reports availability group.'},
  {name:'Exchange',summary:'Use the Team Mail database in the existing group.'}]:[]});
}

function readiness(){
 var j=R.find(agent,id),p=store.plan,rows={};
 if(!samePair(j,p)){return rows;}
 var ready=p.pairs.every(function(d){return d.dest&&d.lastOk&&d.state==='done'&&!d.failed;});
 var blocked=!!p.native||!ready||store.running||!!j.status.rehearsing;
 var detail=p.native?'Finish the native copy handoff first.':ready?'Both drives have a completed pass.':'A data drive still needs a complete file comparison.';
 rows[agent+'/'+id]={revision:'example-'+revision,decision:blocked?'blocked':'ready',
  copy:{text:p.paused?'Paused':ready?'In sync':'Initial copy needed'},
  checks:[{title:'Latest drive copies',status:blocked?'fail':'pass',required:true,detail:detail},
   {title:'Destination',status:'pass',required:true,detail:'The paired target is APP03-NEW.'}]};
 return rows;
}
function rehearse(d,j){
 var p=store.plan,r=readiness()[agent+'/'+id];
 if(!samePair(j,p)||d.id!==id||d.agent!==agent||d.target!==tid||!r||r.decision!=='ready'||
  d.reviewed!==r.revision||d.typed!==j.spec.name||j.spec.cutoverAt||!j.spec.stopServices.length){
  return bad('Review the completed APP03 file job and its selected services in the rehearsal example.');
 }
 var services=j.spec.stopServices.join(', ');
 R.pause(agent,j,true);
 revision++;
 j.status.rehearsing=true;
 j.status.message='Demo rehearsal. Stopping '+services+' briefly. The target stays unchanged.';
 setTimeout(function(){
  j.status.rehearsing=false;
  j.status.message='Rehearsal finished. Restored '+services+'. No files were copied and neither server was restarted. The job stays paused.';
  revision++;S.serial++;
 },2500);
 return ok();
}

function revisionOf(j,p){
 return JSON.stringify([j.spec,p.agent,p.job,p.source,p.every,p.pairs.map(function(d){return [d.letter,d.dest,d.totalBytes,d.destUsed,d.lastOk];}),revision]);
}
function reviewChoice(c,j,p){
 var plan={id:'demo-'+(++serial),method:c.method,agent:agent,job:id,source:src,target:dst};
 if(c.method==='storage-replica'){
  var d=dataDrive(p);
  if(!d||diskReason(d)||c.drive!=='D'||c.sourceLog!=='L'||c.targetLog!=='K'){return null;}
  Object.assign(plan,{drive:'D',destination:'X',size:d.totalBytes,sourceLog:'L',targetLog:'K'});
 }else{
  if(p.pairs.some(function(d){return d.dest&&(/[EFST]/i.test(d.letter)||/^[EFST]:/i.test(d.dest));})){return null;}
  if(c.method==='sql'&&!members.sql&&c.instance==='MSSQLSERVER'&&c.targetInstance==='MSSQLSERVER'&&c.group==='Reports'&&c.database==='Sales'){
   Object.assign(plan,{group:'Reports',database:'Sales',instance:c.instance,targetInstance:c.targetInstance});
  }else if(c.method==='exchange'&&!members.exchange&&c.database==='Team Mail'){
   plan.database=c.database;
  }else{return null;}
 }
 return plan;
}
function observe(){
 var elapsed=Math.max(0,now()-hold.started);
 var fraction=Math.min(1,0.24+elapsed/18000),healthy=fraction===1;
 var e={state:healthy?'healthy':'copying',detail:healthy?'The simulated copy is healthy. The file job is still paused.':'The simulated copy is synchronizing. File copying stays paused.'};
 if(hold.plan.method==='storage-replica'){
  e.copied=Math.floor(hold.plan.size*fraction);e.remaining=hold.plan.size-e.copied;
 }else if(hold.plan.method==='sql'){
  e.remaining=Math.ceil(82*(1-fraction))*M;e.redo=Math.ceil(17*(1-fraction))*M;
  e.seedSize=4*G;e.copied=Math.floor(e.seedSize*fraction);e.seedRate=Math.round(e.seedSize/18);
 }else{
  e.queue=Math.ceil(31*(1-fraction));e.replay=Math.ceil(5*(1-fraction));
 }
 return e;
}
function status(){
 var e=observe();
 return ok({held:true,plan:hold.plan,state:e.state,evidence:e,detail:e.detail,checked:iso(),canReturn:e.state==='healthy'});
}
function issue(j,p,plan,action,e){
 review={token:'review-'+(++serial),revision:revisionOf(j,p),action:action,plan:plan,expires:now()+300000};
 return ok({state:'review',held:!!hold,plan:plan,evidence:e,token:review.token,checked:iso(),expires:iso(review.expires)});
}
X.on('/api/repl/native',function(q){
 var d=q.data||{},action=d.action,j=R.find(agent,id),p=store.plan;
 if(q.method!=='POST'||d.target!==tid||d.job!==id||d.agent!==agent||!samePair(j,p)){
  return bad('Use the saved APP03 to APP03-NEW job in the native replication example.');
 }
 if(store.running||j.status.rehearsing||j.spec.cutoverAt||j.status.state==='cut-over'){
  return bad('Wait for the active operation and clear any scheduled cutover.');
 }
 if(action==='options'&&!hold){return ok({state:'options',checked:iso(),menu:setupMenu(j,p)});}
 if(!p.paused||j.status.state!=='paused'){return bad('Pause the saved job and check both servers.');}
 if(action==='refresh'||action==='options'){return hold?status():bad('There is no native copy to refresh.');}
 if(action==='review'&&!hold){
  var choice=d.choice||{},plan=reviewChoice(choice,j,p);
  if(!plan){
   if(members[choice.method]){return bad('The application still manages this copy. Reload the example to start over.');}
   return bad(choice.method==='sql'?'Try database Sales in the Reports group on the default instances.':
    choice.method==='exchange'?'Try the Team Mail mailbox database.':'Review both data drives and the separate log drives.');
  }
  var e={state:'ready',detail:'Demo only. Both example servers passed the selected checks.'};
  if(plan.method==='storage-replica'){e.topology='Paired example servers. D: and X: are equal GPT data partitions. X: is empty. L: and K: are separate empty logs.';}
  return issue(j,p,plan,'apply',e);
 }
 if(action==='review-return'&&hold){
  var live=observe();
  return live.state==='healthy'?issue(j,p,hold.plan,'return',live):bad('Wait until synchronization finishes.');
 }
 var approved=review;review=null;
 if(!approved||approved.action!==action||approved.token!==d.token||approved.expires<=now()||!d.acknowledge||
   String(d.confirm||'').trim().toLowerCase()!==dst||approved.revision!==revisionOf(j,p)){
  return bad('Review the current settings again and confirm the destination.');
 }
 if(action==='apply'&&!hold){
  if(!reviewChoice(approved.plan,j,p)){return bad('The drive or database changed. Check the plan again.');}
  hold={plan:approved.plan,started:now()};
  p.native={plan:copy(hold.plan),phase:'active',revision:1,changed:iso()};
  j.status.native=copy(hold.plan);
  j.status.message='Native replication holds the file job. Open Native copy status to check it.';
  revision++;S.serial++;
  return status();
 }
 if(action==='return'&&hold&&hold.plan.id===approved.plan.id&&observe().state==='healthy'){
  var sr=hold.plan.method==='storage-replica';
  if(sr){
   var drive=dataDrive(p);
   Object.assign(drive,{lastOk:'',lastPass:'',state:'waiting',copiedBytes:0,syncedBytes:0,syncedFiles:0,
    destUsed:drive.usedBytes,compareAgain:true,note:'Compare all files on the next pass.'});
  }else{members[hold.plan.method]=true;}
  hold=null;delete p.native;delete j.status.native;
  j.status.message=sr?'Storage Replica disconnected. Resume for a full file comparison.':'The application copy stays in place. The file plan remains paused.';
  revision++;S.serial++;
  return ok({state:'files',held:false,checked:iso(),detail:j.status.message});
 }
 return bad('Refresh the copy and review its current status.');
});

function seedTransfer(){
 var a=R.agent('ag1'),j=R.find(a.id,'j-sql01');
 a.live.version=R.target('tg-hv01').live.info.version=X.S.appVersion;
 j._transferDemo={done:4*G};
 Object.assign(j.status,{state:'syncing',phase:'copying',lastStart:iso(now()-32000),lastRead:2*G,
  message:'Resuming the changes the receiver still needs.'});
 advanceTransfer(j);
}
function advanceTransfer(j){
 var state=j._transferDemo,st=j.status,d=st.disks[1],total=16*G;
 if(!state){return false;}
 if(st.state==='idle'){st.state='syncing';st.lastStart=iso();}
 if(st.state!=='syncing'){return false;}
 var bytes=Math.min(total,state.done+128*M),verify=state.done>=total;
 state.done=bytes;
 var t=d.transfer={planned:total,remaining:total-bytes,confirmed:verify?total:bytes-256*M,
  checkpoint:160*G,trackedResume:true,written:Math.floor(bytes*0.5),
  sampledAt:iso(),rateKnown:!verify,readRate:128*M,sendRate:48*M};
 d.resumedAt=160*G;d.read=bytes;d.sent=Math.floor(bytes*0.375);d.done=Math.round(d.chunks*bytes/total);
 if(verify){
  state.readBack=Math.min(total,(state.readBack||0)+2*G);
  t.verifyTotal=total;t.verifyBytes=state.readBack;
  st.message='Checking the copied data before saving a new recovery point.';
  if(state.readBack===total){
   t.complete=true;d.verified=true;d.passes++;
   st.state='idle';st.phase='';st.rounds++;st.lastEnd=iso();st.recoveryPoint=st.lastStart;
   st.lastRead=d.read;st.lastSent=d.sent;st.totalSent+=d.sent;st.nextRun=iso(now()+15*60000);
   st.message='The receiver verified the copy. A new recovery point is available.';
   delete j._transferDemo;
  }
 }
 S.serial++;return true;
}
X.migrationExamples={seedWindows:seedWindows,healthyNative:function(){return hold&&observe().state==='healthy'?hold.plan:null;},readiness:readiness,rehearse:rehearse,checkDrives:checkDrives,advanceTransfer:advanceTransfer};

if(!['native','rehearsal','transfer'].includes(example)){return;}
if(example==='transfer'){seedTransfer();}else{seedWindows(example==='rehearsal');}
// A shared link opens only the example job. Pausing or confirming an action
// always takes a separate click in the real interface.
window.addEventListener('load',function(){
 var key=example==='transfer'?'ag1|j-sql01':agent+'|'+id;
 var attempts=0,opened=false;
 function show(){
  if(++attempts>70){return;}
  if(!opened){
   document.getElementById('tabButtonMigration').click();
   document.querySelector('#migrationNav [data-tool="replicate"]').click();
   opened=true;
  }
  var cell=document.querySelector('#rpAgents tr[data-rp-row="'+key+'"] td:first-child');
  if(!cell){setTimeout(show,120);return;}
  cell.click();
  cell.scrollIntoView({block:'nearest'});
  if(example==='native'){document.getElementById('rpNative').click();}
 }
 setTimeout(show,750);
});
})();
