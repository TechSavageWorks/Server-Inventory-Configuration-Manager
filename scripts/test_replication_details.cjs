// Standalone checks against the actual Replicate servers UI helpers.
// Run with node scripts/test_replication_details.cjs from the repository root.
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const html=fs.readFileSync('src/app/index.html','utf8').replace(/\r\n/g,'\n');
const section=(a,b)=>{
  const i=html.indexOf(a),j=html.indexOf(b,i);
  assert(i>=0&&j>i,'Expected production UI section '+a);
  return html.slice(i,j);
};
const state={
  input:{addEventListener(_,fn){this.change=fn;}},
  hint:{},rpEditing:{agent:'source',id:''},target:'destination',
  plan:{source:'server',every:0,pairs:[{letter:'C',dest:'stage',fileSystem:'NTFS'}]},
  rpEditorTargetId:()=>state.target,rpEditPlan:()=>state.plan,
  byId:id=>id==='vsWatch'?state.input:state.hint,vmArr:a=>a||[],
  vsPost:(body,done,target)=>{state.request={body,done,target};},
  notice:message=>{state.message=message;},
  rpTime:t=>t&&!/^0001-/.test(t)?t:'',rpWhen:t=>t,rpAge:s=>s+' s',xferDuration:s=>s+' s',vsHalfText:()=>'',
  rpIsFilesOnly:j=>j.spec.filesOnly,vmPlural:(n,x)=>n+' '+x+(n===1?'':'s'),
  formatBytesShort:n=>n+' B'
};
vm.createContext(state);
vm.runInContext(section('  function rpTransferSnapshot(','  function rpRenderTransfers(')+
  section('  function vsWatchKey(','  // End of quick copy settings.'),state);

const input=state.input;
const render=()=>state.vsRenderWatch(state.plan,state.target);
const save=()=>state.vsBindWatch('source','job',state.target,state.vsWatchChoice(state.plan,state.target,state.rpEditing));
render();
assert(!input.disabled&&input.checked,'Quick copies no longer need a full-check schedule (rule 272)');
state.plan.every=15;
render();
assert(!input.disabled&&input.checked,'Quick copies are on automatically (rule 270)');
save();
assert(!('watch' in state.request.body),'Leave existing jobs on their automatic setting');
state.plan.watchOff=true;
render();
assert(!input.checked,'An explicit Off is kept');
delete state.plan.watchOff;
input.checked=true;
input.change();
render();
assert(input.checked,'A refresh preserves the draft choice');
save();
assert.equal(state.request.body.watch,true);
assert.equal(state.request.target,'destination');
const submitted=state.rpEditing;
state.rpEditing=null;
state.vsBindWatch('source','job',state.target,state.vsWatchChoice(state.plan,state.target,submitted));
assert.equal(state.request.body.watch,true,'A delayed reply binds the original choice after closing');
state.rpEditing=submitted;
state.request.done(null,{ok:true,watch:true});
assert.equal(state.message,undefined);
state.request.done(null,{ok:true});
assert.match(state.message,/Update the target/);
state.target='other';
state.plan.watchOff=true;
render();
assert(!input.checked,'A different target must not inherit an opt-in draft');
delete state.plan.watchOff;
save();
assert(!('watch' in state.request.body));
state.plan.watch=true;
render();
input.checked=false;
input.change();
save();
assert.equal(state.request.body.watch,false);
state.plan.watch=false;
state.plan.pairs[0].fileSystem='ReFS';
render();
assert(input.disabled);

const ago=s=>new Date(Date.now()-s*1000).toISOString();
const disk={spec:{filesOnly:false},status:{rounds:1,lastSent:64,lastRead:1024,recoveryPoint:ago(30)}};
const files={spec:{filesOnly:true},status:disk.status};
const first={letter:'C',fileSystem:'NTFS',state:'done',lastOk:ago(80),watchStatus:{mode:'idle',pending:0,checkedAt:ago(5),sentAt:ago(6),sentBytes:321,files:1}};
const second={letter:'D',fileSystem:'NTFS',state:'done',lastOk:ago(60),watchStatus:{mode:'deferred',pending:4,checkedAt:ago(3),since:ago(20)}};
const drives={pairs:[first,second],plan:{every:15,agent:'source',job:'job'}};
const snap=()=>state.rpTransferSnapshot(files,drives);
{
 const sample={sampledAt:ago(2),planned:2048,confirmed:512,remaining:1024,rateKnown:true,readRate:256,sendRate:64,checkpoint:2048,trackedResume:true};
 const drive={source:'0',read:1024,sent:252,resumedAt:1024,transfer:sample};
 const job={spec:{filesOnly:false},status:{state:'syncing',disks:[drive]}};
 const live=()=>state.rpTransferSnapshot(job,null).meters[0];
 assert.equal(live().pct,50);assert.equal(live().left,'1024 B');assert.equal(live().eta,'4 s');
 assert.equal(live().wire,'64 B/s');assert.equal(live().rate,'256 B/s');
 assert.equal(live().phase,'Resuming changes');assert.match(JSON.stringify(live().facts),/512 B of 2048 B/);
 assert.equal(state.rpTransferSnapshot(job,null,true).meters.length,1);
 assert.equal(state.rpTransferSnapshot(job,null,true).meters[0].eta,'');
 sample.sampledAt=ago(80);assert.equal(live().phase,'Last sample');assert.equal(live().rate,'');assert.equal(live().eta,'');
 sample.sampledAt=ago(1);sample.readRate=0;assert.equal(live().eta,'');
 sample.verifyTotal=100;sample.verifyBytes=10;assert.equal(live().pct,10);assert.equal(live().phase,'Verifying');assert.equal(live().eta,'');
 job.status.state='paused';assert.equal(live().phase,'Paused');assert.equal(live().wire,'');
 delete drive.transfer;assert.equal(live(),undefined,'Older agents have no measured transfer');
 const file={letter:'D',state:'running',fileSystem:'NTFS',snapNow:{sampledAt:ago(1),startedAt:ago(5),journal:true,file:1,files:2,fileDone:3072,fileSize:4096,resumedAt:2048,sent:1024,payload:256,name:'data'}};
 const view=state.rpTransferSnapshot(files,{plan:{},pairs:[file]});
 assert.equal(view.meters[0].pct,75);assert.equal(view.meters[0].wire,'64 B/s');assert.equal(view.meters[0].left,'1024 B');
 const stale={...first,watchStatus:{mode:'idle',pending:0,checkedAt:ago(121)}};
 const backlog=state.rpTransferSnapshot(files,{pairs:[stale],plan:drives.plan});
 assert.equal(backlog.live,undefined);assert.match(backlog.waiting,/Unknown/);assert.doesNotMatch(JSON.stringify(backlog.rows),/0 paths pending/);
 console.log('PASS: measured disk and file work, reconnect positions, stale samples and verification');
}
assert.equal(snap().at,first.lastOk,'Journal polls do not advance the recovery point');
assert.equal(snap().waiting,'4 paths pending');
second.watchStatus.bytesKnown=true;second.watchStatus.pendingBytes=4096;
assert.equal(snap().waiting,'4 paths pending, about 4096 B still to copy','Known sizes give the bytes still to copy (rule 278)');
assert.match(JSON.stringify(snap().rows),/4 paths pending, about 4096 B to copy/);
second.watchStatus.bytesKnown=false;delete second.watchStatus.pendingBytes;
assert.equal(snap().waiting,'4 paths pending','Without sizes the bytes are not guessed');
assert.match(JSON.stringify(snap().rows),/321 B/);
assert.match(JSON.stringify(snap().rows),/Sync now/);
assert.doesNotMatch(JSON.stringify(snap().rows),/Last disk round/);
assert.equal(state.rpTransferSnapshot(disk,drives).at,first.lastOk,'Use the oldest completed drive for hybrid moves');
assert.equal(state.rpTransferSnapshot(disk,null).at,disk.status.recoveryPoint);
{
 const point=new Date(Date.now()+120000).toISOString();
 const unknown={...disk,status:{...disk.status,recoveryPoint:point},recovery:{ageSeconds:-1,verifiedAgeSeconds:-1,copyAt:point,clockError:true}};
 const view=state.rpTransferSnapshot(unknown,null);
 assert.equal(view.age,null);
 assert.equal(view.at,'');
 assert.match(JSON.stringify(view.rows),/Unknown/);
 assert.equal(state.rpTransferSnapshot({...unknown,recovery:null},null).age,null);
 const good={...disk,recovery:{ageSeconds:60,verifiedAgeSeconds:120,copyAt:disk.status.recoveryPoint,verifiedAt:first.lastOk,stale:true,observedAt:first.lastOk}};
 const older=state.rpTransferSnapshot(good,null);
 assert.equal(older.age,60);
 assert.match(JSON.stringify(older.rows),/120 s old/);
 assert.match(JSON.stringify(older.rows),/last known/);
 assert.equal(state.rpTransferSnapshot({...files,recovery:unknown.recovery},drives).live,undefined);
}
assert.match(JSON.stringify(state.rpTransferSnapshot(disk,null).rows),/64 B sent/);
first.watchStatus={mode:'unavailable',pending:-1,checkedAt:ago(1)};
assert.equal(snap().waiting,'At least 4 paths pending');
second.watchStatus.pending=-1;
assert.doesNotMatch(JSON.stringify(snap().rows),/0 paths pending/);
second.watchStatus={mode:'waiting',pending:-1};
assert.match(snap().waiting,/^Unknown/,'Unreported quick checks are unknown, not zero');
assert.match(JSON.stringify(state.rpTransferSnapshot(disk,null).rows),/Last complete comparison/);
assert.match(JSON.stringify(state.rpTransferSnapshot(disk,null).rows),/Recovery age","3[0-9] s/);
const failing={spec:{filesOnly:false},status:{rounds:3,failures:2,lastEnd:ago(10),recoveryPoint:ago(900),recentRounds:[{status:'ok',finishedAt:ago(900)},{status:'failed',finishedAt:ago(10)}]}};
assert.match(JSON.stringify(state.rpTransferSnapshot(failing,null).rows),/2 rounds failed since/,'A failed round never counts as a complete comparison');
second.state='failed';second.error='Target unavailable';delete second.lastOk;
assert.equal(snap().age,null,'No recovery time without every drive');
assert.match(JSON.stringify(snap().rows),/Unknown: 1 drive without a complete copy/);
assert.match(JSON.stringify(snap().rows),/Target unavailable/);
drives.plan.watchOff=true;
assert.equal(snap().waiting,'');
assert.doesNotMatch(JSON.stringify(snap().rows),/within seconds/);
delete drives.plan.watchOff;
assert.match(JSON.stringify(snap().rows),/within seconds/,'Automatic without an explicit choice');
// Live copy row: only when every NTFS drive was caught up in the last two minutes.
second.state='done';second.lastOk=ago(60);delete second.error;
first.watchStatus={mode:'idle',pending:0,checkedAt:ago(4)};
second.watchStatus={mode:'idle',pending:0,checkedAt:ago(9)};
assert.equal(snap().live,second.watchStatus.checkedAt,'Live up to the oldest caught-up drive');
assert.equal(snap().at,first.lastOk,'The recovery age still comes from complete copies');
second.watchStatus={mode:'idle',pending:0,checkedAt:ago(300)};
assert.equal(snap().live,undefined,'A stale check is not live');
second.watchStatus={mode:'deferred',pending:2,checkedAt:ago(2)};
assert.equal(snap().live,undefined,'Deferred changes are not live');
console.log('PASS: automatic quick copies, job details, observed pending paths, live copy and conservative recovery time');

// Priority 5 (rule 269): the job editor names which settings the copy method uses.
{
  const ctx={};vm.createContext(ctx);
  vm.runInContext(section('  function rpMethodOptions(','  function rpRenderMethodOptions('),ctx);
  const used=(o)=>Object.fromEntries(ctx.rpMethodOptions(o).rows.map(r=>[r.name,r.used]));
  const win=ctx.rpMethodOptions({linux:false,filesAvailable:false,files:false,vhdx:true});
  assert.equal(win.method,'Windows disk copy');
  assert.equal(win.rows.filter(r=>!r.used).length,1,'only drives as files is off without a files target');
  const lin=used({linux:true,filesAvailable:true,files:true});
  assert.equal(ctx.rpMethodOptions({linux:true,filesAvailable:true,files:true}).method,'Linux disk copy');
  assert.equal(lin["Copy a drive's files instead of its disk"],false,'Linux never copies drives as files');
  assert.equal(lin["Free space to keep on the server's volumes"],false,'Linux takes snapshot space from the volume group');
  assert.equal(lin['Copy volumes as they are when no snapshot is available'],true);
  const files=used({linux:false,filesAvailable:true,files:true});
  assert.equal(files['Read every used block at cutover'],false);
  assert.equal(files["Free space to keep on the server's volumes"],false);
  assert.equal(files['Services to stop at cutover'],true);
  assert.equal(files['Dynamic or fixed disk files'],false,'drives as files make no disk files');
  assert.equal(used({filesAvailable:true,files:true,vhdx:true})['Dynamic or fixed disk files'],true,'a mixed copy still creates a disk file');
  assert.equal(used({files:false,vhdx:false})['Dynamic or fixed disk files'],false,'physical disks need no allocation');
  for(const r of ctx.rpMethodOptions({linux:true}).rows){assert(r.used||r.why,'a setting not used says why: '+r.name);}
  for(const r of ctx.rpMethodOptions({linux:false,filesAvailable:true,files:true}).rows){assert(r.used||r.why,'a setting not used says why: '+r.name);}
}
console.log('method options checks passed');

// Rule 273: the drive row says how far behind a live copy is.
{
  const ctx={rpTime:t=>t&&!/^0001-/.test(t)?t:'',rpWhen:t=>t,vmArr:a=>a||[]};vm.createContext(ctx);
  vm.runInContext(section('  function vsLiveState(','  function vsStateText('),ctx);
  const ago=s=>new Date(Date.now()-s*1000).toISOString();
  const plan={agent:'a',job:'j'},pair=w=>({fileSystem:'NTFS',watchStatus:w});
  assert.equal(ctx.vsLiveState(pair({mode:'idle',pending:0,checkedAt:ago(5)}),plan).text,'Live, current');
  assert.equal(ctx.vsLiveState(pair({mode:'idle',pending:0,checkedAt:ago(80)}),plan).text,'Live, 80 s behind'.replace('80 s','1 min'));
  assert.equal(ctx.vsLiveState(pair({mode:'pending',pending:3,since:ago(12),checkedAt:ago(2)}),plan).text,'Live, 12 s behind');
  assert.equal(ctx.vsLiveState(pair({mode:'deferred',pending:3,since:ago(12),checkedAt:ago(2)}),plan).text,'In sync');
  assert.equal(ctx.vsLiveState(pair({mode:'idle',pending:0,checkedAt:ago(500)}),plan).text,'In sync','A stale check is not live');
  // Rule 757: quick copies that rest say when the drive is copied next, also with an old check.
  const rest={...pair({mode:'deferred',pending:-1,checkedAt:ago(400)}),lastPass:ago(60)},due=s=>new Date(Date.parse(rest.lastPass)+s*1000).toISOString();
  assert.equal(ctx.vsLiveState(rest,plan).text,'Next copy '+due(120));rest.snapFiles=['a'];assert.equal(ctx.vsLiveState(rest,plan).text,'Next copy '+due(300));
  rest.lastPass=ago(900);assert.equal(ctx.vsLiveState(rest,plan).text,'Next copy soon');
  rest.watchStatus.observed=5;assert.equal(ctx.vsLiveState(rest,plan).text,'In sync','Quick copies that go on are not resting');
  assert.equal(ctx.vsLiveState(pair({mode:'idle',pending:0,checkedAt:ago(5)}),{agent:'a',job:'j',watchOff:true}),null);
  console.log('PASS: live drive rows say how far behind they are');
}

// Rule 274: one Keep the copy current control reflects both settings.
{
  const ctx={rpEditing:null,rpEditorTargetId:()=>'t',vsWatchChoice:()=>undefined};vm.createContext(ctx);
  vm.runInContext(section('  function vsKeepValue(','  function vsRenderKeep('),ctx);
  assert.equal(ctx.vsKeepValue({every:1440}),'live:1440','Live by default');
  assert.equal(ctx.vsKeepValue({every:0}),'live:0');
  assert.equal(ctx.vsKeepValue({every:60,watchOff:true}),'sched:60');
  assert.equal(ctx.vsKeepValue({every:0,watchOff:true}),'sched:0','Manual');
  ctx.rpEditing={};ctx.vsWatchChoice=()=>false;
  assert.equal(ctx.vsKeepValue({every:15}),'sched:15','An unsaved choice wins');
  const opts=[...section('<select id="vsKeep"','</select>').matchAll(/value="([^"]+)"/g)].map(m=>m[1]);
  for(const v of ['live:1440','live:0','sched:15','sched:0']){assert(opts.includes(v),v);}
  console.log('PASS: one Keep the copy current control');
}
