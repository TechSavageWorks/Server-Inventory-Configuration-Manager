/* Paired Windows exercises. Only the linked fictional job uses this data.
   A missing reply never restarts setup. A handoff never transfers clients. */
(function(X){
'use strict';
var params=new URL(location.href).searchParams;
if(params.get('example')!=='native-replication')return;
var m=X.practice.find(params.get('mode'));
if(!m||!m.native)m=X.practice.find('native-storage');
var sr=m.native==='storage-replica',sql=m.native==='sql',G=1073741824;
var agent='ag-native',job='j-native',target='tg-native',host=m.target.toLowerCase()+'.example.com';
var source=m.source.toLowerCase()+'.example.com',provider=m.native,problem=params.get('scenario');
var j,store,pair,plan,review,state='options',finished=false,revision=0;
var ok=X.ok,bad=X.bad,iso=X.iso;
function failOnce(name){
  if(problem!==name)return false;
  problem='';return true;
}
function emptyData(){
  return {letter:'D',label:'Archive',dest:'X:\\',state:'waiting',fileSystem:'NTFS',cluster:4096,
    totalBytes:500*G,usedBytes:120*G,destTotal:500*G,destUsed:0};
}
X.seedNativeExercise=function(repl,makeJob,vsStore){
  var pin='CF'.repeat(32),address=host+':44380',at=iso(X.now()-240000),os='Windows Server 2022 Standard';
  var system={letter:'C',system:true,dest:'C:\\Moved server\\C\\',fileSystem:'NTFS',cluster:4096,
    usedBytes:64*G,totalBytes:160*G,destTotal:240*G,destUsed:64*G,state:'done',files:87000,
    syncedFiles:87000,syncedBytes:64*G,copiedBytes:64*G,sourceBytes:64*G,lastPass:at,lastOk:at};
  j=makeJob(job,m.source+' to '+m.target,[]);
  Object.assign(j.spec,{filesOnly:true,receiver:{address:address,thumbprint:pin}});
  Object.assign(j.status,{state:'idle',rounds:1,recoveryPoint:sr?X.ZERO:at,lastEnd:at,nextRun:iso(X.now()+900000),
    message:'Open Native replication to review '+m.name+'.'});
  store=vsStore(target);
  pair=store.plan={agent:agent,job:job,systemMethod:'files',systemSet:true,source:m.source,
    paused:false,every:15,readAt:at,pairs:sr?[system,emptyData()]:[system]};
  repl.agents.push({id:agent,name:m.source,address:source+':44390',os:'windows',pushed:true,
    live:{reachable:true,computer:m.source,platform:os,version:'3.5.97',checked:iso(),jobs:[j],alerts:[]}});
  repl.targets.push({id:target,name:m.target,address:address,thumbprint:pin,pushed:true,live:{reachable:true,checked:iso(),
    info:{ok:true,computer:m.target,os:os,version:'3.5.97',isHyperV:false,capabilities:['volsync','native'],volSyncPlan:pair}}});
};
function menu(){
  var drives=[{drive:'C',reason:'Windows stays on the file job.'}];
  if(sr)drives.push({drive:'D',destination:'X',size:500*G,sourceLogs:['L'],targetLogs:['K'],
    reason:finished?'The example volume now contains data. Open a fresh exercise for another setup.':''});
  return {source:source,target:host,drives:drives,sql:sql?['MSSQLSERVER']:[],targetSQL:sql?['MSSQLSERVER']:[],
    exchange:provider==='exchange',paused:pair.paused&&j.status.state==='paused'};
}
function valid(c){
  if(!c||c.method!==provider)return false;
  if(sr)return c.drive==='D'&&c.sourceLog==='L'&&c.targetLog==='K';
  if(sql)return c.instance==='MSSQLSERVER'&&c.targetInstance==='MSSQLSERVER'&&
    c.database==='Finance'&&c.group==='FinanceAG';
  return c.database==='Staff';
}
function signature(){
  return JSON.stringify([j.spec,pair.agent,pair.job,pair.source,pair.systemMethod,
    pair.pairs.map(function(p){return [p.letter,p.dest,p.totalBytes];}),state,revision]);
}
function status(){
  var healthy=state==='healthy',partial=state==='partial',e={state:state};
  if(healthy||state==='copying'){
    if(sr)Object.assign(e,{copied:(healthy?500:300)*G,remaining:healthy?0:200*G});
    else if(sql)Object.assign(e,{copied:(healthy?80:48)*G,seedSize:80*G,seedRate:60*1048576,remaining:healthy?0:32*1048576,redo:healthy?0:4*1048576});
    else Object.assign(e,{queue:healthy?0:8,replay:healthy?0:3});
  }
  return {state:state,plan:plan,evidence:e,checked:iso(),held:true,canReturn:healthy||partial,
    detail:healthy?m.source+' is still serving clients. The native copy is healthy.':
      partial?'The original destination mount is unconfirmed. Review the return again before releasing the file plan.':
      state==='attention'?'Provider status could not be confirmed. Keep the job paused. Check both servers and refresh.':m.start};
}
function issue(action,e){
  review={apply:action==='review',token:X.uuid(),signature:signature(),until:X.now()+300000};
  return ok({state:'review',plan:plan,evidence:e,checked:iso(),token:review.token,expires:iso(review.until)});
}
X.on('/api/repl/native',function(q){
  var d=q.data||{},a=d.action;
  if(d.agent!==agent||d.job!==job)return;
  if(q.method!=='POST'||d.target!==target||!j||store.plan!==pair||store.running||
     !X.REPL.targets.some(function(t){return t.id===target&&t.address===j.spec.receiver.address&&t.thumbprint===j.spec.receiver.thumbprint;})||
     !X.REPL.agents.some(function(t){return t.id===agent&&t.live.reachable&&t.live.jobs.includes(j);})||
     !j.spec.filesOnly||j.spec.disks.length||j._cut||(j.spec.cutoverAt&&j.spec.cutoverAt!==X.ZERO))return bad('Check the original Windows pair and its saved file plan.');
  if(a==='options'){
    if(failOnce('preflight'))return bad('The paired destination is temporarily unavailable. Check the saved pair again.');
    return pair.native?ok(status()):ok({state:'options',menu:menu(),checked:iso()});
  }
  if(!menu().paused)return bad('Pause this file job on both servers before setup.');
  if(a==='review'){
    review=null;
    if(finished||pair.native)return bad('This copy already exists. Check its status or open a fresh example.');
    if(!valid(d.choice))return bad(sql?'Use FinanceAG and Finance in this example.':sr?
      'Select D: and the separate log drives in this example.':'Use Staff in this example.');
    if(failOnce('requirements'))return bad(sr?'The destination contains data. Recheck the empty example drive before continuing.':
      sql?'Automatic seeding is unavailable. Recheck the two synchronous group members.':'The mailbox folder is occupied. Recheck the empty destination path.');
    plan=Object.assign({},d.choice,{agent:agent,job:job,id:X.uuid(),source:source,target:host});
    if(sr)Object.assign(plan,{size:500*G,destination:'X'});
    return issue(a,{state:'ready',detail:m.copy,topology:sr?'D: to X: · Matching 500 GB data volumes. Both log drives and X: are empty.':''});
  }
  if(a==='refresh'&&pair.native){
    if(state==='copying'||state==='attention')state=failOnce('validation')?'attention':'healthy';
    return ok(status());
  }
  if(a==='review-return'&&pair.native&&status().canReturn){
    review=null;
    if(failOnce('rollback'))return bad('The provider identity changed. Verify both servers and check the saved operation again.');
    return issue(a,status().evidence);
  }
  if(a!=='apply'&&a!=='return')return bad('Wait for a confirmed state and review this copy again.');
  var r=review;review=null;
  if(!r||r.token!==d.token||r.apply!==(a==='apply')||r.signature!==signature()||X.now()>=r.until||
     !d.acknowledge||String(d.confirm||'').trim().toLowerCase()!==host||failOnce('identity')){
    return bad('Review expired or the saved plan changed. Check the destination again.');
  }
  if(a==='apply'){
    if(pair.native||j.status.native||finished)return bad('The job is already reserved.');
    state='copying';pair.native={plan:plan,phase:'active',revision:++revision};
    j.status.native=plan;X.REPL.serial++;
    if(failOnce('reply'))return bad('Simulated lost setup reply. Check Native copy status on both servers. Do not repeat setup.');
    return ok(status());
  }
  if(!pair.native||pair.native.plan!==plan||j.status.native!==plan||!status().canReturn)return bad('Recheck the saved reservation.');
  if(sr&&failOnce('remount')){
    state='partial';pair.native.phase='attention';pair.native.revision=++revision;
    return ok(status());
  }
  delete pair.native;delete j.status.native;finished=true;state='files';X.REPL.serial++;
  if(sr){
    pair.pairs[1]=Object.assign(emptyData(),{destUsed:120*G,resume:true,note:'Compare all files before cutover.'});
    j.status.recoveryPoint=X.ZERO;
  }
  var message=sr?'Both original mounts are available. The next pass compares all files.':
    'The healthy application copy remains in '+(sql?'SQL Server':'Exchange')+'. No copy was activated or removed.';
  j.status.message=message+' The file job remains paused.';
  return ok({state:'files',plan:plan,detail:j.status.message,checked:iso()});
});
})(window.__DEMO_INTERNAL__);
