/* The published verification UI, backed only by the fictional jobs in this
   tab. Reloading discards every review. No URL, path, command or database
   supplied in a practice check is ever opened. */
(function(X){
'use strict';
const {ok,bad,iso,now,uuid,clone,liveExamples:R,REPL:S}=X;
const params=new URL(location.href).searchParams,example=params.get('example');
const mode=example==='verification',view=params.get('view')||'tests';
const journals=new WeakMap(),active=[],minute=60000;
const key=(a,j)=>a.id+'/'+j.spec.id;
const moved=j=>j.status.state==='cut-over'&&j.status.cutoverDone&&j.status.cutoverDone!==X.ZERO;
const phase=j=>moved(j)?'moved':'source';
const cut=j=>moved(j)?j.status.cutoverDone:'';
const pair=j=>{
 const a=S.agents.find(a=>a.live.jobs.includes(j));
 return a&&R.destination(a,j)?.store.plan;
};
const live=j=>!!(j.spec.filesOnly||pair(j));
function configuration(j){
 const p=pair(j);
 return [j.spec.receiver,j.spec.disks,j.spec.filesOnly,j.spec.stopServices,j.spec.noStopFor,
  j.spec.shutdownAfterCutover,j.spec.also,p?.systemMethod,p?.shutdown,p?.restart,p?.network,
  p?.pairs.map(d=>[d.letter,d.dest,d.system])];
}
const same=(a,b)=>JSON.stringify(a)===JSON.stringify(b);
const recent=(list,fn)=>list.slice().reverse().find(fn);
const nameOK=v=>typeof v==='string'&&v.trim().length>0&&v.trim().length<=100;
const noteOK=q=>nameOK(q.owner)&&typeof q.note==='string'&&q.note.trim().length>=4&&q.note.length<=500;
const statusOK=s=>s==='pass'||s==='fail';
const copyTime=j=>j.status.initialCopyAt;
const needs=['rounds','space','compression-level','alternates','fan-out','files-only','fixed-disks','no-stop','disk-identity'];
const featureTable={
 rounds:['Scheduled copies and cutover','3.2.33'],space:['Free-space reserve','3.2.39'],
 'compression-level':['Selected compression level','3.4.7'],alternates:['Other receiver addresses','3.2.36'],
 'fan-out':['Additional receivers or forwarding','3.5.42'],'files-only':['All drives as files','3.5.41'],
 'fixed-disks':['Fixed-size disks','3.5.90'],'no-stop':['Reviewed no-stop decision'],
 'disk-identity':['Reviewed destination disk identity'],volsync:['Drive file copies'],
 livecut:['Live cutover'],cascade:['Forwarding copies','3.5.42']
};
function features(keys,version,caps){
 return keys.map(key=>{
  const [name,minimum]=featureTable[key],n=v=>v.split('.').reduce((s,x)=>s*10000+Number(x),0);
  const yes=caps.includes(key)||(minimum&&version&&n(version)>=n(minimum));
  return {key,name,minimum,support:yes?'yes':version?'no':'unknown'};
 });
}
function decorate(v){
 v.consoleVersion=X.S.appVersion;
 for(const a of v.agents){
  if(!a.live)continue;
  if(a.live.reachable)a.live.lastContact=a.live.lastContact||a.live.checked;
  a.features=features(needs,a.live.version,a.live.version===v.consoleVersion?needs:[]);
  for(const shown of a.live.jobs){
   const j=R.find(a.id,shown.spec.id);
   if(j&&journals.has(j))v.readiness[key(a,j)]=project(a,j,v.readiness[key(a,j)]).readiness;
  }
 }
 for(const t of v.targets){
  const l=t.live||{},info=l.info||{};
  if(l.reachable)l.lastContact=l.lastContact||l.checked;
  t.features=features(['volsync','livecut','cascade','fixed-disks','disk-identity'],info.version,info.capabilities||[]);
 }
}
function preflight(a){
 if(!a||!a.live.reachable||a.os==='linux')return bad('Connect a Windows source before reading writer and disk information.');
 if(a.live.version!==X.S.appVersion)return bad('This example source uses an older agent. Check versions in Job checks.');
 const failed=mode&&view==='checks'&&!a._writerSeen;
 a._writerSeen=true;
 return ok({agent:a.id,facts:{checked:iso(),firmware:'uefi',
  writers:[{name:'Registry Writer',status:'pass',detail:'Stable'},{name:'System Writer',status:'pass',detail:'Stable'},
   {name:'SQL Writer',status:failed?'fail':'pass',detail:failed?'Writer timed out (0x800423F2)':'Stable'}],
  protection:[{drive:'C:',status:'pass',detail:'Fully decrypted'},{drive:'D:',status:'warn',detail:'Encrypted with protection off'}]}});
}
function state(j){
 let s=journals.get(j);
 if(!s){
  s={v:{sequence:0,tests:[],apps:[],appResults:[],serviceRuns:[],findings:[],acceptance:[],rto:0},
   exceptions:{},epoch:0,historyAt:now()};
  journals.set(j,s);
 }
 const signature=JSON.stringify([configuration(j),s.epoch]);
 if(signature!==s.signature){s.signature=signature;s.revision=uuid();s.exceptions={};}
 const scope=JSON.stringify([s.revision,phase(j),cut(j)]);
 if(scope!==s.scope){s.scope=scope;s.token=uuid();}
 return s;
}
function changed(s){s.v.sequence++;S.serial++;}
function current(s,j,t){
 return t.revision===s.revision&&t.seeded===copyTime(j)&&!!t.sourceID&&!!t.vmID&&
  Date.parse(t.recoveryPoint)<=Date.parse(j.status.recoveryPoint);
}
function track(a,j,t){
 const s=state(j);
 Object.assign(t,{agent:a.id,job:j.spec.id,started:t.started||iso(),recoveryPoint:j.status.recoveryPoint,
  revision:s.revision,seeded:copyTime(j),cleanup:'running',updated:iso()});
 s.v.tests.push(t);changed(s);
}
function finish(j,id){
 const s=state(j),t=s.v.tests.find(x=>x.id===id);
 if(t&&t.cleanup!=='removed'){t.cleanup='removed';t.updated=iso();changed(s);}
}
function hyperV(a,j,f,step){
 if(step==='removed'){finish(j,f.id);return;}
 track(a,j,{id:f.id,server:'HV01',platform:'hyperv',sourceID:j.spec.id,sourceVM:a.name,
  vmID:f.vmId,name:f.name,started:f.started});
}
const target={running:false,operation:'',log:[],error:'',tests:active};
function startTest(a,j,sourceVM,name){
 const t=X.S.vmware.target;
 const copy={id:uuid(),platform:t.platform,server:t.server,sourceVM,sourceID:'receiver-'+j.spec.id,vmID:uuid(),name};
 track(a,j,copy);active.push(copy);
}
X.on('/api/repl/targettest',q=>{
 const d=q.data,t=X.S.vmware.target||{};
 if(q.method==='GET')return ok({...target,connected:!!t.connected,platform:t.platform,server:t.server,user:t.user,node:t.node});
 if(!t.connected||!['scale','nutanix','proxmox'].includes(t.platform))return bad('Connect to the example target first.');
 if(d.action==='start'){
  const a=R.agent(d.agent),j=a&&R.find(a.id,d.job);
  if(!j||moved(j)||!a.live.reachable||!R.available(j)||!j.spec.disks.length||
     !j.spec.disks.every(r=>/^disk-\d+$/i.test(r.target))||active.some(x=>x.agent===a.id&&x.job===j.spec.id))
   return bad('Review the selected disk job, its complete copy and any active test.');
  if(!nameOK(d.name)||d.confirm!==d.name||!nameOK(d.sourceVM)||d.sourceVM===d.name)return bad('Confirm a separate test VM name.');
  startTest(a,j,d.sourceVM,d.name);target.log=['The simulated clone started with its network disconnected.'];
 }else if(d.action==='end'){
  const i=active.findIndex(x=>x.id===d.id),x=active[i];
  if(!x||!d.reviewed||x.server.toLowerCase()!==String(t.server).toLowerCase()||x.platform!==t.platform||d.confirm!==x.name||
   ['agent','job','server','platform','sourceID','vmID'].some(k=>x[k]!==d.reviewed[k]))
   return bad('Review the test VM and reconnect to its original platform.');
  const j=R.find(x.agent,x.job);
  if(!j)return bad('Refresh the saved job before cleanup.');
  finish(j,x.id);active.splice(i,1);target.log=['Example test copy removed. The original is unchanged.'];
 }else return bad('There is no pending test operation.');
 target.operation=uuid();target.agent=d.agent||d.reviewed?.agent;target.job=d.job||d.reviewed?.job;
 return ok({operation:target.operation});
});

const nextSteps={
 assign:['correct','assign','exception'],reopen:['correct','assign','exception'],fail:['correct','assign','exception'],
 correct:['pass','fail','correct','assign','exception'],pass:['resolve','fail','correct','assign','exception']
};
function assessFinding(f,s){
 const last=f.events[f.events.length-1],owner=recent(f.events,e=>e.status==='assign'||e.status==='reopen');
 const state=last.token===s.token?last.status:'review';
 return {id:f.id,state,owner:owner.owner,allowed:nextSteps[state]||['reopen']};
}
function links(v){
 const list=[];
 function add(category,r,label){
  if(r&&r.status!=='pass'&&r.status!=='na')list.push({category,at:r.at,label,key:r.key});
 }
 v.tests.forEach(t=>add('test',t.result,'Test · '+t.name));
 v.appResults.forEach(r=>add('application',r,({source:'Source',moved:'After the move',rehearsal:'Rehearsal'}[r.phase])+' · '+r.check.target));
 v.serviceRuns.forEach(run=>run.outcomes.forEach(o=>add('service',o,'Service · '+o.name)));
 return list;
}
function project(a,j,base){
 const s=state(j),v=s.v,after=moved(j),stops=j.spec.stopServices||[],plan=v.servicePlan;
 const currentTests=Object.fromEntries(v.tests.map(t=>[t.id,current(s,j,t)]));
 const cleanup=v.tests.filter(t=>t.cleanup!=='removed').length,latest=v.tests[v.tests.length-1];
 const testStatus=cleanup?'warn':!latest?'unknown':!currentTests[latest.id]?'stale':latest.result?.status||'unknown';
 const result=v.apps.map(c=>recent(v.appResults,r=>r.revision===s.revision&&r.phase===phase(j)&&r.cutover===cut(j)&&same(c,r.check)));
 const passed=result.filter(r=>r?.status==='pass'&&(after||now()-Date.parse(r.at)<1440*minute)).length;
 const appStatus=result.some(r=>r?.status==='fail')?'fail':passed&&passed===v.apps.length?'pass':'unknown';
 const serviceCurrent=!!plan&&plan.source===serviceKey(j);
 const reviewed=!!(production(j)&&serviceCurrent&&s.receipt===plan.source&&s.receivedAt===cut(j)&&same(s.stopped,stops));
 const lastRun=recent(v.serviceRuns,r=>r.cutover===cut(j)&&r.plan.id===plan?.id);
 const verified=reviewed&&lastRun?.state==='pass';
 const findings=v.findings.map(f=>assessFinding(f,s)),count=k=>findings.filter(f=>f.state===k).length;
 const resolved=count('resolve'),exceptions=count('exception'),open=findings.length-resolved-exceptions;
 const pending=!production(j)?'Business acceptance needs a verified move.':open?'Review all outstanding findings.':
  cleanup?'Finish cleaning up the isolated test copies.':plan&&!verified?'Complete the saved destination service checks.':
  !result.some(r=>r?.check.kind==='workflow'&&r.status==='pass')?'Have the application owner verify a workflow on the moved server.':
  appStatus!=='pass'?'Repeat the outstanding application checks on the moved server.':'';
 const last=v.acceptance[v.acceptance.length-1];
 const review={token:s.token,findings,open,resolved,exceptions,applications:passed,cleanup,pending,
  accepted:!!(!pending&&last?.status==='accept'&&last.token===s.token&&last.sequence===v.sequence)};
 const readiness=clone(base)||{decision:after?'done':R.available(j)?'review':'blocked',checks:[],
  copy:{text:R.available(j)?'Complete copy':'Check the copy'},summary:'Fictional job. Review the latest copy and application checks.'};
 if(!base&&!after)readiness.checks.push({id:'copy',required:true,title:'Recovery point',status:R.available(j)?'pass':'fail',
  detail:R.available(j)?'A complete copy is available.':'Wait for a complete recovery point before switching.'});
 readiness.evaluated=iso(s.historyAt);readiness.revision=s.revision;
 function check(id,title,status,detail){
  const e=s.exceptions[id],active=e&&Date.parse(e.expires)>now()&&e.token===s.token&&!['pass','na'].includes(status);
  readiness.checks.push({id,title,detail,status:active?'exception':status,exception:active?e:undefined,source:'Demo verification record'});
 }
 check('test-failover','Test failover',live(j)?'na':testStatus,live(j)?'Use application checks for live moves.':
  cleanup?'The isolated copy still needs cleanup.':testStatus==='stale'?'An earlier copy or job was tested.':
  latest?.result?'Last test '+(testStatus==='pass'?'passed':'failed')+'. Cleanup confirmed.':'No result for a completed test.');
 check('application','Application validation',appStatus,v.apps.length?(after?'After the move':'Source')+' · '+passed+' of '+v.apps.length+' passed.':'Choose an application check to begin.');
 check('services','Service review',plan?(serviceCurrent?(after?(verified?'pass':'pending'):'pass'):'stale'):stops.length||j.spec.noStopFor===a.id?'pass':'unknown',
  plan?(serviceCurrent?verified?'Moved services verified.':'Review the saved startup order.':'Review the changed service selection.'):
  stops.length?'Source selection · '+stops.join(', '):j.spec.noStopFor===a.id?'Reviewed choice to stop none.':'Review the source selection before cutover.');
 return {verification:v,review,links:links(v),readiness,phase:phase(j),live:live(j),currentTests,cutover:cut(j),stops,
  computer:after?a.name:'',serviceCurrent,serviceReview:reviewed?s.token:'',serviceProblem:after&&plan&&!reviewed?'The stop record does not match this example.':''};
}
function finding(s,q,display){
 const v=s.v;
 if(q.review!==s.token||!noteOK(q))return 'Review the updated job and complete the owner and observation.';
 const step={owner:q.owner.trim(),status:q.status,note:q.note.trim(),at:iso(),token:s.token,scope:{phase:display.phase},sequence:v.sequence+1};
 if(['pass','fail','resolve','exception','accept','withdraw'].includes(q.status)&&!q.confirmed)return 'Confirm the review.';
 if(q.action==='decision'){
  if(q.status==='accept'&&!display.review.accepted&&!display.review.pending||q.status==='withdraw'&&display.review.accepted)v.acceptance.push(step);
  else return display.review.pending||'Review the current decision.';
  return;
 }
 if(q.id){
  const f=v.findings.find(x=>x.id===q.id);
  if(!f||!assessFinding(f,s).allowed.includes(q.status))return 'Choose an available next step.';
  f.events.push(step);
 }else{
  const evidence=display.links.find(l=>l.key===q.evidence);
  if(q.status!=='assign'||!['test','application','service','access','other'].includes(q.category)||!q.title||q.title.trim().length<3||
   q.evidence&&(!evidence||evidence.category!==q.category))return 'Review the title, area and linked result.';
  v.findings.push({id:'F'+String(v.findings.length+1).padStart(3,'0'),title:q.title,category:q.category,evidence,events:[step]});
 }
}
function serviceKey(j){return JSON.stringify([j.spec.id,configuration(j)]);}
function servicePlan(j,s,mode,timeout){
 const selected=j.spec.stopServices||[],names=selected.slice(),skipped=[];
 if(names.includes('MSSQLSERVER')&&!names.includes('SQLSERVERAGENT'))names.push('SQLSERVERAGENT');
 if(names.includes('MSSQLSERVER'))names.sort((a,b)=>Number(b==='MSSQLSERVER')-Number(a==='MSSQLSERVER'));
 return {id:uuid(),mode,timeout,names,skipped,saved:iso(),source:serviceKey(j)};
}
function serviceRun(j,s){
 const plan=s.v.servicePlan;
 const prior=s.v.serviceRuns.some(r=>r.plan.id===plan.id&&r.cutover===cut(j)&&r.state==='pass');
 s.v.serviceRuns.push({started:iso(),ended:iso(),cutover:cut(j),plan:clone(plan),state:'pass',
  outcomes:plan.names.map(name=>({name,at:iso(),status:'pass',key:uuid(),detail:plan.mode==='start'&&!prior?'Started and verified in the example.':'Running on the example replacement.'}))});
}

function validCheck(c){
 const item=String(c.target||''),expected=String(c.expected||'');
 if(!item.trim()||item.length>220||expected.length>160||/[\r\n]/.test(item+expected))return false;
 switch(c.kind){
  case 'http':case 'https':return /^\/[a-zA-Z0-9/_~.-]{0,199}$/.test(item)&&!(/\/\/|\.\./.test(item))&&!!expected;
  case 'share':return /^[^\\/:$]+[\\/][^:]+$/.test(item)&&item.split(/[\\/]/).every(p=>p&&p!=='.'&&p!=='..');
  case 'service':return !/[\\/,;]/.test(item)&&!expected;
  case 'sql':return item.length<=128&&(!expected||/^[a-z][a-z_0-9]{0,15}$/i.test(expected));
  case 'workflow':return !!expected;
  default:return false;
 }
}
// Only known fixture values produce an automatic result. Unrecognised
// applications are never treated as passed just because the host answered.
function probe(c){
 let answer,origin,match;
 switch(c.kind){
  case 'https':case 'http':
   origin='Example web page';
   if(c.target==='/health')answer='System available';
   else if(c.target==='/orders')answer='Orders ready';
   match=answer&&answer.includes(c.expected);
   break;
  case 'service':
   origin='Example Windows service';
   if(['W3SVC','MSSQLSERVER','SQLSERVERAGENT'].includes(c.target.toUpperCase()))answer='Running';
   match=!!answer;break;
  case 'share':
   origin='Example file';
   if(c.target.replace(/\//g,'\\').toLowerCase()==='documents\\welcome.txt')answer='Welcome to the order desk';
   match=answer&&answer.includes(c.expected||'');break;
  case 'sql':
   origin='Example SQL instance';
   if(c.target.toLowerCase()==='orders'&&(!c.expected||c.expected.toUpperCase()==='MSSQLSERVER'))answer='Online';
   match=!!answer;break;
 }
 const note=answer?(match?'Observed '+answer+'.':'Expected text was missing. The example returned “'+answer+'”.'):
  'Unavailable in this example. Try /health, W3SVC, Documents\\Welcome.txt or the Orders database.';
 return {origin,note,status:match?'pass':answer?'fail':'unknown'};
}
function apply(a,j,q,d){
 const s=state(j),v=s.v;
 if(q.revision!==s.revision||q.sequence!==v.sequence)return 'The example changed. Refresh Verification and review it again.';
 switch(q.action){
  case 'test':{
   const t=v.tests.find(x=>x.id===q.id);
   if(!t||t.startUnconfirmed||t.cleanup==='incomplete'||t.result||!current(s,j,t))return 'Review the current isolated copy before recording a result.';
   if(!q.confirmed||!noteOK(q)||!statusOK(q.status))return 'Confirm the copy and record the operator and the outcome.';
   t.result={key:uuid(),owner:q.owner,at:iso(),note:q.note,status:q.status};
   break;
  }
  case 'plan':{
   const apps=q.apps;
   if(!Array.isArray(apps)||apps.length>16||apps.some(c=>!validCheck(c))||
     new Set(apps.map(c=>JSON.stringify([c.kind,c.target,c.expected||'']))).size!==apps.length)return 'Use up to 16 distinct checks. Give a local path such as /health and the expected text for a web page.';
   if(!Number.isInteger(q.rto)||q.rto<0||q.rto>10080||q.rto!==v.rto&&j.status.state.startsWith('cut'))return 'Choose the access goal before cutover.';
   if(!same(v.apps,apps)||q.rto!==v.rto){v.apps=clone(apps);v.rto=q.rto;s.epoch++;}
   break;
  }
  case 'run':case 'observe':{
   const rehearsal=q.phase==='rehearsal'&&d.phase==='source';
   if(!rehearsal&&q.phase!==d.phase||!a.live.reachable||j.status.state==='cutting-over'||d.phase==='moved'&&!production(j))return 'Check that the paired example server has the selected role.';
   const chosen=q.index===-1&&q.action==='run'?v.apps.filter(c=>c.kind!=='workflow'):[v.apps[q.index]];
   if(!chosen.length||chosen.some(c=>!c))return 'Choose a saved application check.';
   if(q.action==='observe'){
    if(!noteOK(q)||!q.confirmed||!statusOK(q.status)||!rehearsal&&chosen[0].kind!=='workflow'||
      q.id&&(!rehearsal||!v.tests.some(t=>t.id===q.id&&d.currentTests[t.id]&&t.cleanup==='running')))return 'Check the phase and confirm the owner observation.';
   }else if(rehearsal||chosen.some(c=>c.kind==='workflow'))return 'A rehearsal or workflow needs an owner observation.';
   for(const check of chosen){
    const row=q.action==='observe'?{origin:'Application owner',owner:q.owner,note:q.note,status:q.status}:probe(check);
    v.appResults.push({...row,key:uuid(),at:iso(),check:clone(check),revision:s.revision,phase:q.phase,cutover:cut(j),
     endpoint:rehearsal?'Isolated rehearsal':a.name,test:q.id||''});
   }
   break;
  }
  case 'service-plan':
   if(!d.live||d.phase!=='source'||j.status.state==='cutting-over')return 'Review a source Windows file job before cutover.';
   if(q.mode==='remove')delete v.servicePlan;
   else{
    if(!['verify','start'].includes(q.mode)||!d.stops.length||!Number.isInteger(q.timeout)||q.timeout<5||q.timeout>180)return 'Check the source selection and the time limit.';
    v.servicePlan=servicePlan(j,s,q.mode,q.timeout);
   }
   s.epoch++;break;
  case 'run-services':
   if(!production(j)||!d.serviceReview||q.review!==d.serviceReview||!q.confirmed||String(q.computer).toLowerCase()!==d.computer.toLowerCase())
    return 'Confirm the isolated original and the active replacement first.';
   serviceRun(j,s);break;
  case 'finding':case 'decision':
   if(q.action==='decision'&&q.status==='accept'&&!production(j))return 'Check which paired server has the production role.';
   return finding(s,q,d);
  default:return 'Select an available verification step.';
 }
}
function production(j){return !!(moved(j)&&j._return?.step==='moved');}
function trends(j){
 const s=state(j),v=s.v,goal=(j.spec.rpoMinutes||15)*60;
 const access={goal:v.rto};
 if(production(j)){
  const wanted=new Map(v.apps.filter(c=>c.kind==='workflow').map(c=>[JSON.stringify(c),false]));
  for(const r of v.appResults){
   const key=JSON.stringify(r.check);
   if(!wanted.has(key)||r.revision!==s.revision||r.phase!=='moved'||r.cutover!==cut(j)||!r.owner||
     r.origin!=='Application owner'||!r.endpoint||Date.parse(r.at)<Date.parse(cut(j))||Date.parse(r.at)>now())continue;
   wanted.set(key,r.status==='pass');
   if(!Array.from(wanted.values()).every(Boolean))continue;
   access.confirmed=r.at;
   if(s.receivedAt===cut(j)&&Date.parse(s.shutdownAt)<=Date.parse(s.receivedAt)){
    access.started=s.shutdownAt;
    access.seconds=Math.ceil((Date.parse(r.at)-Date.parse(s.shutdownAt))/1000);
    access.detail='From the start of source shutdown to the first confirmation of all saved owner workflows.';
   }else access.detail='The owner confirmed access. The time source shutdown began is unknown.';
   break;
  }
 }
 if(!s.sample)return {access,samples:[],passes:[],problem:'This example has no recorded transfers. Open the Recovery trends example to inspect a busy hour and an interruption.'};
 const MiB=1048576,end=Math.floor(s.historyAt/1000);
 const samples=[],passes=[];
 for(let i=0;i<=90;i++){
  const at=end-(90-i)*60,age=(i%21+1)*60;
  const item={at,goal,state:i===52?'paused':'idle'};
  if(i>=33&&i<=36)item.state='offline';
  else{
   item.age=age;item.pending=(2+(i%21)**2/24)*MiB;item.kind=live(j)?'files':'disk';
   if(i&&i!==37&&i!==59)item.delta=item.pending-samples[i-1].pending;
  }
  samples.push(item);
  if(i%7===0&&item.state!=='offline'){
   const n=passes.length+1,partial=i===56;
   const bytes={read:(33+n*5)*MiB,sent:(4+n*2)*MiB};
   if(partial)bytes.partial=true;else bytes.written=(12+n*3)*MiB;
   passes.push({at:iso(at*1000),seq:n,status:partial?'failed':'ok',bytes});
  }
 }
 function period(minutes){
  const since=end-minutes*60;
  let over=0,observed=0;
  for(let i=1;i<samples.length;i++){
   const a=samples[i-1],b=samples[i];
   if(a.at<since||a.age==null||b.age==null)continue;
   observed+=60;over+=Math.max(0,Math.min(60,a.age+60-goal));
  }
  return {minutes,since,observed,over,unknown:minutes*60-observed};
 }
 const all=period(90);
 return {access,samples,passes,observed:all.observed,over:all.over,unknown:all.unknown,periods:[period(15),period(60)]};
}

function previewReports(j,d){
 // Keep the preview next to the real export controls. Text nodes only.
 const host=document.querySelector('#vrDialog[open] .vr-paths');
 const v=d.verification,r=d.review;
 const totals=[r.resolved+' resolved',r.exceptions+' accepted exceptions',r.open+' open',
  r.applications+' of '+v.apps.length+' application checks passed',r.cleanup+' test copies awaiting cleanup',
  'Business acceptance '+(r.accepted?'recorded':'pending')].join(' · ');
 if(host){
  const technical=[j.spec.name,totals];
  const row=x=>[x.at,x.status,x.owner,x.note||x.detail].filter(Boolean).join(' · ');
  v.tests.forEach(t=>technical.push(t.name+' · '+t.cleanup+(t.result?' · '+row(t.result):'')));
  v.appResults.forEach(x=>technical.push(x.check.target+' · '+x.phase+' · '+row(x)));
  v.serviceRuns.forEach(x=>x.outcomes.forEach(o=>technical.push(o.name+' · '+row(o))));
  v.findings.forEach(f=>technical.push(f.id+' · '+f.title,...f.events.map(row)));
  technical.push(...v.acceptance.map(row));
  const client=[totals,r.accepted?'The business owner confirmed the move.':'Complete the outstanding checks and confirm business acceptance separately.'];
  const history=X.recoveryHistory(j);
  if(history&&(history.results.length||history.pending)){
   const count=status=>history.results.filter(r=>r.outcome===status).length;
   const open=count('incomplete')+(history.pending?1:0);
   client.push('Historical recovery tests · Matched '+count('matched')+' · Review '+count('review')+' · Open or incomplete '+open);
   const describe=(r,status)=>[r.started,r.method,r.sourceName+' to '+r.targetName,status].join(' · ');
   technical.push('Application recovery tests');
   if(history.pending)technical.push(describe(history.pending,'Open'));
   for(const item of history.results){
    technical.push(describe(item.run,item.outcome),item.owner+' · '+item.reference);
    for(const c of item.checks||[])if(!c.ok)technical.push(c.label+' · '+c.detail);
   }
  }
  const observer=new MutationObserver(()=>{
   if(!host.textContent.includes('Client summary'))return;
   observer.disconnect();
   for(const [title,lines] of [['Technical record',technical],['Client summary',client]]){
    const box=document.createElement('details'),summary=document.createElement('summary');
    summary.textContent=title+' · example preview';box.appendChild(summary);
    for(const line of lines){const p=document.createElement('p');p.textContent=line;box.appendChild(p);}
    host.appendChild(box);
   }
   const msg=document.getElementById('vrMessage');
   if(msg)msg.textContent='Example previews only. No files were written.';
  });
  observer.observe(host,{childList:true});setTimeout(()=>observer.disconnect(),5000);
 }
 return ok({record:'Demo preview in this tab',summary:'Demo preview in this tab'});
}
X.on('/api/repl/readiness',q=>{
 const p=q.data,a=R.agent(p.agent),j=a&&R.find(a.id,p.id);
 if(!j)return bad('The demo job changed. Select it again.');
 if(p.action==='trends')return ok({trends:trends(j)});
 const base=R.readiness()[key(a,j)],s=state(j),d=project(a,j,base);
 if(p.action==='closeout')return previewReports(j,d);
 if(p.action==='except'||p.action==='unexcept'){
  const c=d.readiness.checks.find(c=>c.id===p.check);
  if(!c||c.required)return bad('This required check cannot be waived.');
  if(p.action==='unexcept')delete s.exceptions[p.check];
  else if(nameOK(p.owner)&&p.reason?.trim()&&p.days>=1&&p.days<=30&&!['pass','na'].includes(c.status)){
   s.exceptions[p.check]={owner:p.owner,reason:p.reason,expires:iso(now()+p.days*1440*minute),token:s.token};
  }else return bad('Review the reason and duration.');
  S.serial++;
 }else if(p.action==='verification'){
  const req=p.verification||{};
  if(req.action==='get')return ok(d);
  const err=apply(a,j,req,d);
  if(err)return bad(err);
  changed(s);
 }else return bad('This example supports job verification, exceptions and closeout previews.');
 return ok(project(a,j,base));
});
function reviewed(a,j,token){
 if(!journals.has(j))return token;
 if(!token||token!==state(j).revision)return '';
 return R.readiness()[key(a,j)]?.revision||token;
}
function receipt(j,shutdownAt){
 if(!journals.has(j))return;
 const s=state(j);s.receipt=serviceKey(j);
 s.stopped=clone(j.spec.stopServices||[]);s.receivedAt=cut(j);s.shutdownAt=shutdownAt;
}
X.jobEvidence={decorate,preflight,hyperV,reviewed,receipt};
for(const id of ['ag1','ag5'])R.agent(id).live.version=X.S.appVersion;
for(const id of ['tg-app03','tg-hv01']){
 const info=R.target(id).live.info;
 info.version=X.S.appVersion;info.capabilities.push('disk-identity');
}
if(!mode)return;

// Deep links only choose fixed scenarios. They are never instructions to
// run a service, approve a move, remove a copy or contact a real server.
if(view==='folders'){
 // The Reports workspace is unavailable while the example plan is copying.
 X.PLANS.forEach(p=>p.paused=true);
 window.addEventListener('load',()=>{
  const byID=id=>document.getElementById(id);
  byID('tabButtonReport').click();
  document.querySelector('#repSubtabs [data-rep-view="compare"]').click();
  let steps=0,stage=0;
  const timer=setInterval(()=>{
   if(++steps>80){clearInterval(timer);return;}
   if(!stage){
    if(byID('vmCompareBefore').disabled)return;
    if(!byID('cmpAclUse').checked)byID('cmpAclUse').click();
    byID('vmCompareBefore').click();stage++;
   }else if(stage===1){
    if(byID('vmCompareAfter').disabled||!byID('vmCompareBeforeText').textContent.includes('APP01'))return;
    byID('vmCompareAfter').click();stage++;
   }else if(stage===2){
    if(byID('cmpAclUse').disabled||!byID('vmCompareAfterText').textContent.includes('APP01'))return;
    stage++;
   }else if(!byID('cmpAclList').disabled){
    clearInterval(timer);
    const input=byID('cmpAclPath');
    input.value='Finance\\Invoices';input.dispatchEvent(new Event('input',{bubbles:true}));
    byID('cmpAclAdd').click();byID('cmpAclList').click();
    byID('cmpAcl').scrollIntoView({block:'center'});
   }
  },140);
 },{once:true});
 return;
}
const sections=['tests','apps','services','trends','findings'];
const after=['findings','moved'].includes(view);
let pick='ag5|j-app03';
if(view==='tests'){
 const a=R.agent('ag1'),j=R.find('ag1','j-sql01');
 pick='ag1|j-sql01';
 j.spec.name='SQL01 to SQL01-NEW';j.spec.receiver={address:'192.0.2.76:44380',thumbprint:'DA'.repeat(32)};
 j.spec.disks.forEach((d,i)=>{d.target=j.status.disks[i].target='disk-'+(i+1);});
 j.status.nextRun=iso(now()+15*minute);
 X.S.vmware.target={connected:true,platform:'scale',server:'scale.example.com',user:'demo'};
 startTest(a,j,'SQL01-NEW','SQL01-TEST');
 state(j).sample=true;
}else if(view==='checks'||view==='versions'){
 pick='ag1|j-sql01';
 if(view==='versions'){
  R.find('ag1','j-sql01').spec.fixedDisks=true;
  const info=R.target('tg-hv01').live.info;
  info.version='3.5.79';info.capabilities=info.capabilities.filter(x=>!['disk-identity','fixed-disks'].includes(x));
 }
}else{
 X.migrationExamples.seedWindows(true);
 const a=R.agent('ag5'),j=R.find(a.id,'j-app03');
 R.store('tg-app03').plan.restart=true;
 if(view==='recovery')R.pause(a.id,j,true);
 const s=state(j);
 const workflow={kind:'workflow',target:'Submit an order',expected:'Order appears in the queue'};
 s.sample=true;s.v.rto=15;s.v.sequence=1;
 s.v.apps=[{kind:'https',target:'/health',expected:'System available'},{kind:'service',target:'W3SVC',expected:''},workflow];
 if(after){
  s.v.servicePlan=servicePlan(j,s,'verify',60);
  s.v.servicePlan.saved=iso(now()-30*minute);
  Object.assign(j.status,{state:'cut-over',cutoverDone:iso(now()-8*minute),message:'Practice move complete. Review application access.'});
  const store=R.store('tg-app03');store.plan.paused=true;
  j._return={step:'moved',review:uuid(),dest:{store,tid:'tg-app03'}};
  state(j);receipt(j,iso(now()-10*minute));
  if(view==='findings'){
   serviceRun(j,s);
   s.v.appResults=s.v.apps.map((check,i)=>({key:uuid(),check,at:iso(now()-(4-i)*minute),revision:s.revision,
    endpoint:a.name,cutover:cut(j),phase:'moved',...(i===2?{status:'fail',origin:'Application owner',
     owner:'Taylor Reed',note:'The order did not reach the queue.'}:probe(check))}));
   const evidence=links(s.v)[0];
   s.v.findings=[{id:'F001',category:'application',title:'Order missing from the queue',evidence,
    events:[{owner:'Taylor Reed',status:'assign',token:s.token,scope:{phase:'moved'},at:iso(now()-minute),
     note:'Check the example queue and confirm a second order.'}]}];
  }
 }else if(view==='apps'){
  s.v.appResults.push({key:uuid(),check:clone(s.v.apps[0]),revision:s.revision,phase:'source',cutover:'',endpoint:a.name,
   at:iso(now()-2*minute),origin:'Example web page',status:'fail',note:'The status page was in maintenance mode. It is available for a retest.'});
 }
}
window.addEventListener('load',()=>{
 let started=false,attempts=0;
 const timer=setInterval(()=>{
  if(++attempts>100){clearInterval(timer);return;}
  if(!started){
   document.getElementById('tabButtonMigration').click();
   document.querySelector('#migrationNav [data-tool="replicate"]').click();started=true;
  }
  const cell=document.querySelector('#rpAgents tr[data-rp-row="'+pick+'"] td:first-child');
  if(!cell)return;
  clearInterval(timer);cell.click();cell.scrollIntoView({block:'nearest'});
  const open=id=>document.getElementById(id)?.click();
  if(view==='recovery'){open('rpTrialOpen');return;}
  if(view==='checks'||view==='versions'){
   open('rpEdit');
   let attempts=0;
   const ready=setInterval(()=>{
    if(++attempts>75){clearInterval(ready);return;}
    if(!document.querySelector('#rpEditor[open] [data-rp-disk]'))return;
    clearInterval(ready);
    if(view==='versions'){
     document.getElementById('mcFeatures').open=true;
     document.getElementById('mcHealth').scrollIntoView({block:'center'});
     return;
    }
    document.getElementById('rpChecks').open=true;open('pfRead');
    document.getElementById('pfCard').scrollIntoView({block:'center'});
   },120);
   return;
  }
  open('rpVerify');
  const tab=view==='moved'?'services':view;
  if(!sections.includes(tab)||tab==='tests')return;
  let n=0;
  const pending=setInterval(()=>{
   const button=document.querySelectorAll('#vrNav button')[sections.indexOf(tab)];
   if(button&&!button.disabled&&!button.closest('[inert]')){clearInterval(pending);button.click();}
   if(++n>=70)clearInterval(pending);
  },120);
 },160);
},{once:true});
})(window.__DEMO_INTERNAL__);
