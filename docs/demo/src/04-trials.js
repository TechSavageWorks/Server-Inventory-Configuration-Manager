/* Sample recovery reports. Only the fictional APP03 pair participates.
   These records live in one tab, separately from job verification. */
(function(X){
'use strict';
const {ok,bad,uuid,iso,liveExamples:R}=X;
const stages=[['before','Before the switch'],['away','On the destination'],['back','After returning to the source']];
const storage='storage-replica',sql='sql',mail='exchange',restore='restore';
function fields(method){
 const list=[];
 let group='Owner’s report';
 const add=(key,label,kind='text')=>list.push({key,label,kind,group});
 const confirm=(key,label)=>add(key,label,'confirm');
 add('owner','Application or storage owner');
 add('reference','Report or ticket ID');
 confirm('pair','The report names both servers and covers this isolated test.');
 if(method===storage){
  group='Storage Replica';
  add('topology','Topology report ID');
  confirm('volumes','The owner verified direction, dedicated data volumes, an empty destination and separate empty log volumes before setup.');
  confirm('reconciled','After a lost reply and a service restart, both hosts showed the same relationship without a second setup.');
  confirm('disconnect','The owner authorized disconnection and confirmed both original volumes remounted.');
  group='Independent content comparison';
  add('left','Source file manifest SHA-256','digest');
  add('right','Remounted destination manifest SHA-256','digest');
  confirm('compared','The manifests cover the same test data before file copies resumed.');
 }else if(method===restore){
  group='Application coordination';
  add('method','How the copy was coordinated','coordination');
  add('procedure','Writer name or stop procedure ID');
  add('state','State recorded at capture','state');
  confirm('coordinated','The writer completed successfully or the application drained and stopped before capture.');
  confirm('restart','The source application resumed successfully.');
  confirm('negative','A separate failed writer or held-file test was rejected.');
  group='Isolated restore';
  add('required','Required source drive letters','letters');
  add('restored','Source drive letters covered by the restore log','letters');
  add('restoreLog','Restore log ID');
  confirm('isolated','The restored instance was isolated from production.');
  confirm('integrity','The application started and its integrity checks passed.');
  add('writeID','Committed test transaction ID');
  add('readID','ID read back from the restored application');
 }else{
  if(method===sql){
   group='Availability group';
   confirm('group','The DBA verified two synchronous members, automatic seeding and separate database and log drives.');
   add('uncommitted','ID of the transaction left uncommitted');
  }else{
   group='Database availability group';
   confirm('resume','The Exchange owner resumed interrupted setup and verified the passive copy.');
   add('queues','Queue history report ID');
  }
  confirm('role','The owner controlled activation and return in the disposable environment.');
  for(const [k,label] of stages){
   group=label;
   add(k+'Host','Active server','host');
   if(method===sql){
    add(k+'Expected','Cumulative client commit IDs','ids');
    add(k+'Actual','IDs read from the active database','ids');
    confirm(k+'Integrity','Integrity checks and a client read and write succeeded.');
   }else{
    for(const d of ['Inbound','Outbound']){
     add(k+d+'Expected',d+' test tags sent','ids');
     add(k+d+'Actual',d+' test tags received','ids');
    }
    confirm(k+'Access','Mailbox access and delivery succeeded.');
   }
   if(k==='away'){
    add('queue',method===sql?'Send queue in bytes':'Copy queue length','count');
    add('redo',method===sql?'Redo queue in bytes':'Replay queue length','count');
    confirm('sync','The secondary copy was healthy at this checkpoint.');
   }
  }
  confirm('protection','The owner confirmed protection was restored after return.');
 }
 return list;
}

const tag=/^[A-Za-z0-9][A-Za-z0-9._:-]{0,95}$/;
const brief=v=>typeof v==='string'&&!!v.trim()&&v.length<=160&&!/[\u0000-\u001f\u007f]/.test(v);
const includes=(a,b)=>b.every(x=>a.includes(x));
function tokens(text,drive){
 const rows=text.split(/[,\s]+/).filter(Boolean).map(t=>drive?t.replace(/:$/,'').toUpperCase():t);
 return rows.length<=2048&&new Set(rows).size===rows.length&&rows.every(t=>drive?/^[A-Z]$/.test(t):tag.test(t))?rows:[];
}
function compare(run,v){
 const checks=[],check=(label,ok,detail)=>checks.push({label,ok:!!ok,detail});
 const method=run.method;
 for(const f of fields(method)){
  if(f.kind==='confirm')check(f.label,v[f.key]==='yes','Owner confirmation');
  if(f.kind==='text'&&!['owner','reference'].includes(f.key))check(f.label,brief(v[f.key]),'Owner reference');
  if(f.kind==='count')check(f.label,v[f.key]==='0','Record zero at the destination checkpoint.');
 }
 if(method===restore){
  check('Coordinated capture',v.method==='writer'&&v.state==='stable'||v.method==='stop'&&v.state==='stopped',
   'Confirm a stable writer or a documented clean stop.');
  const need=tokens(v.required,true),got=tokens(v.restored,true);
  check('Restored drive coverage',need.length&&includes(run.drives,need)&&got.length===need.length&&includes(got,need),
   'The mapped drives and restore log must cover every required drive once.');
  check('Restored client transaction',tag.test(v.writeID)&&v.writeID===v.readID,'The committed and read-back IDs must match.');
 }else if(method===storage){
  check('Independent file manifests',/^[0-9a-f]{64}$/i.test(v.left)&&!/^(0+)$/.test(v.left)&&v.left.toLowerCase()===v.right.toLowerCase(),
   'Both SHA-256 values must match.');
 }else{
  let prior=[];
  const seen=new Set();
  for(const [k,label] of stages){
   const host=k==='away'?run.targetName:run.sourceName;
   check(label+' · Active server',v[k+'Host'].toLowerCase()===host.toLowerCase(),'Expected '+host);
   for(const d of method===sql?['']:['Inbound','Outbound']){
    const want=tokens(v[k+d+'Expected']),got=tokens(v[k+d+'Actual']);
    let good=!!want.length&&want.length===got.length&&includes(got,want);
    let detail=want.length+' expected and '+got.length+' observed. Check the unique IDs.';
    if(method===sql){
     if(!tag.test(v.uncommitted)||want.includes(v.uncommitted)||got.includes(v.uncommitted)){
      good=false;detail='Keep the unfinished transaction out of both lists.';
     }else if(want.length<2||!includes(want,prior)||want.length<=prior.length){
      good=false;detail='Include all prior commits and a new client write.';
     }
     prior=want;
    }else{
     if(want.some(t=>seen.has(t))){good=false;detail='Use different tags for each direction and stage.';}
     want.forEach(t=>seen.add(t));
    }
    check(label+' · '+(d||'Committed IDs'),good,detail);
   }
  }
 }
 return {run,owner:v.owner,reference:v.reference,checks,outcome:checks.every(c=>c.ok)?'matched':'review'};
}

const reports=new WeakMap();
X.recoveryHistory=j=>reports.get(j)?.history;
const agent='ag5',job='j-app03',target='tg-app03';
X.on('/api/repl/recovery-trial',q=>{
 const d=q.data,j=R.find(agent,job);
 if(!j||d.agent!==agent||d.job!==job||d.target!==target)return;
 const store=R.store(target),p=store.plan,a=R.agent(agent),t=R.target(target);
 if(!reports.has(j))reports.set(j,{history:{agent,job,sequence:0,results:[]}});
 const book=reports.get(j),h=book.history,run=h.pending;
 const view=preview=>ok({history:h,preview,fields:h.pending?fields(h.pending.method):[]});
 if(d.action==='history')return view();
 if(d.sequence!==h.sequence)return bad('Reopen the updated recovery report.');
 function identity(){
  return JSON.stringify([a.address,a.thumbprint,t.address,t.thumbprint,a.live.version,t.live.info.version,j.spec.receiver,
   p?.agent,p?.job,p?.source,p?.pairs.map(x=>[x.letter,x.dest,x.totalBytes])]);
 }
 function check(method){
  if(!p||p.agent!==agent||p.job!==job||p.source!==a.name||!a.live.reachable||!t.live.reachable||
    j.spec.receiver.address!==t.address||j.spec.receiver.thumbprint!==t.thumbprint||!j.spec.filesOnly||
    a.live.version!==t.live.info.version||!j.spec.receiver.thumbprint||!p.pairs.some(x=>x.dest)||
    run&&identity()!==book.binding)return 'Check the original pair, version and drive mappings.';
  if(!p.paused||j.status.state!=='paused'||store.running||j.status.rehearsing||j.spec.cutoverAt||j._cut)
   return 'Pause both sides of the APP03 example before checking the report.';
  if(method===restore)return j.status.native||p.native?'Choose an ordinary file job for a restore.':'';
  if(method===storage&&run){
   const drive=p.pairs.find(x=>x.letter==='D');
   if(j.status.native||p.native||!drive||drive.compareAgain||drive.state!=='done'||!(Date.parse(drive.lastOk)>Date.parse(run.started)))
    return 'Return to file copies, resume for a full comparison of D: and pause the example again.';
   return '';
  }
  const ready=X.migrationExamples.healthyNative();
  if(!ready||ready.method!==method||p.native?.plan.id!==ready.id||j.status.native?.id!==ready.id||run&&ready.id!==book.native)
   return 'First set up a matching copy in the Native replication example. Wait for it to become healthy.';
 }
 if(d.action==='begin'){
  if(run||![sql,mail,storage,restore].includes(d.method))return bad('Review the selected test and any open report.');
  const reason=check(d.method);
  if(reason)return bad(reason);
  book.binding=identity();book.native=p.native?.plan.id;
  h.pending={id:uuid(),method:d.method,sourceName:'app03.example.com',targetName:'app03-new.example.com',
   drives:p.pairs.filter(x=>x.dest).map(x=>x.letter),version:a.live.version,started:iso(),
   opening:'Example only. The simulated pair matches. Use fictional values. Reloading clears this history.'};
  h.sequence++;return view();
 }
 if(!run||d.id!==run.id||!['preview','finish','end'].includes(d.action))return bad('Reopen the current recovery report.');
 const values=d.values||{},v=Object.create(null);
 if(!brief(values.owner)||!brief(values.reference))return bad('Give a fictional owner name and a short report ID.');
 const use=d.action==='end'?fields(run.method).slice(0,2):fields(run.method);
 for(const f of use){
  const value=values[f.key]??'';
  if(typeof value!=='string'||value.length>(f.kind==='ids'?32768:160))return bad('Use only short example references and test IDs.');
  v[f.key]=value.trim();
 }
 if(Object.keys(values).some(k=>!(k in v)))return bad('Check the fields for this test.');
 let result={run,owner:v.owner,reference:v.reference,outcome:'incomplete',closing:'Example ended without verification.'};
 if(d.action!=='end'){
  const signature=JSON.stringify([run.id,v]);
  if(d.action==='preview'){
   book.signature=signature;book.digest='example-'+uuid();
   return view({...compare(run,v),digest:book.digest});
  }
  if(!d.digest||d.digest!==book.digest||signature!==book.signature)return bad('Compare the updated report before saving it.');
  const reason=check(run.method);
  if(reason)return bad(reason);
  result={...compare(run,v),digest:d.digest,closing:'Example pair checked again. Historical only.'};
 }
 h.results.push({...result,finished:iso()});h.results=h.results.slice(-20);
 delete h.pending;delete book.signature;delete book.digest;h.sequence++;return view();
});
})(window.__DEMO_INTERNAL__);
