'use strict';
// Post-release tests only. Run with node scripts/test_demo_verification.cjs [--edge].
// Arguments after the script name can also select one or more views to test.
const assert=require('node:assert/strict');
const {chromium}=require('playwright');
const {serve,api,migrationTask}=require('./capture_tour.cjs');
// --executable <path> picks the browser, as in the other browser checks; any other word is a view name.
const options=process.argv.slice(2),exeAt=options.indexOf('--executable'),exeArg=exeAt>=0?options[exeAt+1]:'';
const cases=options.filter((x,i)=>!x.startsWith('--')&&!(exeAt>=0&&i===exeAt+1));
const read=async(p,url,q)=>JSON.parse(await api(p,url,q));
const app={agent:'ag5',id:'j-app03'},disk={agent:'ag1',id:'j-sql01'};
const call=(p,verification,server=app)=>read(p,'/api/repl/readiness',{...server,action:'verification',verification});
const get=(p,server)=>call(p,{action:'get'},server);
const review=data=>({revision:data.readiness.revision,sequence:data.verification.sequence});
const check=(p,d,q,server)=>call(p,{...review(d),...q},server);
const has=(scope,text)=>scope.getByText(text).first().waitFor();
const label=(scope,name)=>scope.getByLabel(name,{exact:true});
const btn=(scope,name)=>scope.getByRole('button',{name,exact:true});
const tab=(p,name)=>btn(p.locator('#vrNav'),name).click();
const snap=async(p,name)=>{
 if(process.env.SIMM_VERIFY_PREVIEW)await p.screenshot({path:'build/roadmap-qa/verify-demo/'+name+'.png'});
};
async function owner(b){
 await btn(b.locator('.vr-panel').filter({hasText:'Owner workflow'}),'Record outcome').click();
 await label(b,'Application owner').fill('Taylor Reed');
 await label(b,'Workflow result').selectOption('pass');
 await label(b,'Observed outcome').fill('Order 42 reached the test queue.');
 await b.getByRole('checkbox').check();
 await btn(b,'Record observation').click();await has(b.locator('.vr-panel').filter({hasText:'Owner workflow'}),/Order 42 reached/);
}
async function main(){
 const server=await serve(),origin='http://127.0.0.1:'+server.address().port;
 const errors=[],failed=[],ran=[];
 let browser;
 try{
  const exe=exeArg||process.env.PLAYWRIGHT_EXECUTABLE_PATH;
  browser=await chromium.launch(options.includes('--edge')?{channel:'msedge'}:exe?{executablePath:exe}:{});
  async function test(view,run,other){
   if(cases.length&&!cases.includes(view))return;
   const p=await browser.newPage({viewport:{width:1440,height:900}});
   p.setDefaultTimeout(12000);p.setDefaultNavigationTimeout(40000);
   p.context().on('serviceworker',w=>errors.push(view+' service worker '+w.url()));
   p.on('pageerror',e=>errors.push(view+' '+e.message));
   p.on('console',m=>{if(m.type()==='error'&&m.text().includes('[demo]'))errors.push(view+' '+m.text());});
   await p.route('**/*',r=>{
    const u=new URL(r.request().url());
    if(u.origin===origin&&u.pathname.startsWith('/demo/')||['blob:','data:'].includes(u.protocol))return r.continue();
    errors.push(view+' '+u.origin+u.pathname);return r.abort();
   });
   ran.push(view);
   try{
    await p.goto(origin+'/demo/index.html?example='+(other||'verification&view='+view));
    await run(p,p.locator('#vrBody'));
    console.log('PASS '+view);
   }catch(e){
    await snap(p,view+'-error');
    console.error('FAIL '+view, String(e.stack).slice(0,950),await p.locator('dialog[open]').evaluateAll(ds=>ds.map(d=>d.innerText.slice(-600))));
    failed.push(view);
   }finally{await p.close();}
  }

  for(const view of ['aligned','live','tools','space']){
   await test('drive-'+view,async p=>{
    const $=id=>p.locator('#grow'+id),path='/api/drive-expansion',M=1048576;
    const job=async()=> (await read(p,'/api/repl/volsync?target=tg-app03')).plan;
    await p.waitForFunction(()=>document.querySelector('#growServer').value==='hc3.example.com');
    assert.equal(await $('Target').inputValue(),'tg-app03');assert.equal(await $('Letter').inputValue(),view==='space'?'X':'C');
    const bound=view==='aligned'||view==='live';
    assert.equal(await $('Target').isDisabled(),bound);
    if(bound)assert.match(await $('Context').innerText(),/Live migration · APP03 to APP03-NEW/);
    assert.equal((await read(p,path,{action:'options'})).activity,null);
    const source=bound?(await job()).pairs.map(d=>d.totalBytes):[];
    await $('Match').click();await $('ScaleNote').locator('.grow-link:not(.blocked)').filter({hasText:'virtual disk serial number'}).waitFor();
    if(view==='aligned'){
     await has($('ScaleNote'),/401 KiB/);assert.equal(await $('Size').inputValue(),'601.145');
     await $('Read').click();await has($('ScaleNote'),/Windows reports 401 KiB more/);
     await $('Free').click();await snap(p,'aligned');
     await $('ScaleNote').locator('summary').click();
     await has($('ScaleNote'),/646,000,410,624 bytes/);await has($('ScaleNote'),/646,000,000,000 bytes/);
     await $('ScaleNote').locator('summary').click();
    }else if(view==='live'){
     await $('Size').fill('750');await has($('Hint'),/Scale disk growth required/);await snap(p,'scale-growth');
    }else{
     if(view==='tools')await $('Letter').selectOption('X');
     await has($('ScaleNote'),/401 KiB/);
     await $('Read').click();await has($('ScaleNote'),/Windows reports 401 KiB more/);
     await $('Free').click();await $('Server').selectOption('');
     assert.equal(await $('Size').inputValue(),'700');
    }
    await $('Review').click();await $('Apply').waitFor();
    const steps=await $('Steps').innerText();
    assert.equal((await read(p,path,{action:'options'})).activity,null);
    if(view==='aligned'){
     assert.match(steps,/capacity stays the same/);assert.doesNotMatch(steps,/recovery partition|Grow the virtual disk/i);
    }else if(view==='live'){
     assert.match(steps,/Grow the virtual disk/);assert.match(steps,/Register it and verify/);
     assert(await $('Apply').isDisabled());await $('Backup').check();
    }else assert.match(steps,/No host changes or Scale snapshot/);
    await $('Apply').click();await $('Done').waitFor();await has($('Result'),/verified at/);
    const end=(await read(p,path,{action:'options'})).activity;
    assert(end.success);
    assert.equal(!!end.after.recovery,view==='live');
    assert.equal(end.steps.some(x=>x.includes('Expanded the virtual disk')),view==='live');
    assert.equal(end.steps.some(x=>x.includes('snapshot')),bound);
    if(view==='aligned'){
     assert.equal(end.after.diskBytes,616074*M);assert.equal(end.after.bytes,615572*M);
    }else if(view==='live'){
     assert.equal(end.after.bytes,750*1024*M);
     const last=end.after.parts.at(-1);
     assert.equal(last.kind,'recovery');assert.equal(last.offset+last.bytes+M,end.after.diskBytes);
    }else assert.equal(end.after.bytes,700*1024*M);
    if(bound){
     const plan=await job();assert.equal(plan.pairs[0].destTotal,end.after.bytes);
     assert.deepEqual(plan.pairs.map(d=>d.totalBytes),source);
    }
    assert(!(await read(p,path,{action:'apply',id:end.id,confirm:true,backup:true})).ok);
   },'extend-drive&view='+view);
  }

  await test('tests',async(p,b)=>{
   await has(b,'Cleanup pending');await snap(p,'tests');
   const info=await get(p,disk),t=info.verification.tests[0];
   const path='/api/repl/targettest';
   assert(!(await read(p,path,{action:'end',id:t.id,confirm:t.name,reviewed:{...t,vmID:'wrong-instance'}})).ok);
   assert.equal((await read(p,path)).tests.length,1);
   await label(b,'Checked by').fill('Casey Morgan');
   await label(b,'Result').selectOption('pass');
   await label(b,'What did you observe?').fill('The order screen opened.');
   assert(await btn(b,'Record result').isDisabled());
   await b.getByRole('checkbox').check();await btn(b,'Record result').click();
   await has(b,/The order screen opened/);
   assert.equal((await get(p,disk)).review.cleanup,1);
   await btn(b,'Review cleanup…').click();await p.locator('#ttCleanupEnd').click();
   await p.locator('#migrateDialog').waitFor();
   assert.match(await p.locator('#migrateDialog').innerText(),/SQL01-NEW/);
   assert(await p.locator('#migrateConfirmButton').isDisabled());
   if(await p.locator('#migrateConfirmTick').isVisible())await p.locator('#migrateConfirmTick').check();
   else await p.locator('#migrateConfirmInput').fill(t.name);
   await p.locator('#migrateConfirmButton').click();
   await has(b,/Cleanup confirmed/);assert.equal((await read(p,path)).tests.length,0);
   const done=await get(p,disk);
   assert.equal(done.review.cleanup,0);
   assert.equal(done.verification.tests[0].result.status,'pass');
   assert(!(await check(p,info,{action:'test',id:t.id,status:'fail',owner:'Demo',confirmed:true,note:'Stale copy'},disk)).ok);
   const changed=await read(p,'/api/repl/job',{action:'save',agent:disk.agent,spec:{id:disk.id,disks:[{source:'0',target:'disk-3'}]}});
   assert(changed.ok);const later=await get(p,disk);
   assert.equal(later.currentTests[t.id],false);assert.equal(later.verification.tests[0].cleanup,'removed');
  });

  await test('checks',async p=>{
   const card=p.locator('#pfCard');
   await has(card,/SQL Writer/);await has(card,/Writer timed out/);await snap(p,'checks');
   assert.match(await card.innerText(),/Encrypted with protection off/);
   await p.locator('#pfRead').click();await has(card,/3 of 3 stable/);
   assert.doesNotMatch(await card.innerText(),/Writer timed out/);
   await p.locator('#mcRefresh').click();
   await has(p.locator('#rpEditor'),/selected features confirmed/);
  });

  await test('versions',async p=>{
   const card=p.locator('#mcHealth');
   await has(card,'1 unsupported choice');await has(card,'Unsupported');
   assert.match(await card.innerText(),/Target Service 3\.5\.79 does not support Fixed-size disks/);
   await snap(p,'versions');
   await p.locator('#mcRefresh').click();
   await p.locator('#mcRefresh').getByText('Check versions').waitFor();
   await p.locator('#rpJobSave').click();
   await has(p.locator('#rpChecks'),/Target Service 3\.5\.79/);
   assert(await p.locator('#rpEditor').isVisible());
   await p.locator('#rpFixed').selectOption({index:0});
   await has(card,/selected features confirmed/);
   assert(!(await card.evaluate(e=>e.hasAttribute('data-blocked'))));
  });

  await test('apps',async(p,b)=>{
   await btn(b,'Retest').waitFor();await snap(p,'apps');
   const initial=await get(p);
   assert.equal(initial.readiness.checks.find(c=>c.id==='application').status,'fail');
   await btn(b,'Run checks').click();await has(b,/2 of 3 passed/);
   assert(!(await check(p,initial,{action:'plan',apps:[],rto:0})).ok);
   await label(b,'Checking').selectOption('rehearsal');
   await owner(b);
   assert.equal((await get(p)).review.applications,2,'rehearsals cannot pass as source results');
   await label(b,'Checking').selectOption('source');await owner(b);
   await has(b,/3 of 3 passed/);
   const current=await get(p);
   assert(current.review.pending);
   const invalid=await check(p,current,{action:'plan',apps:[{kind:'https',target:'https://outside.example.com/',expected:'OK'}],rto:10});
   assert(!invalid.ok);
   const updated=await check(p,current,{action:'plan',apps:[
    {kind:'share',target:'Documents\\Welcome.txt',expected:'Welcome'},{kind:'sql',target:'Orders',expected:'MSSQLSERVER'},
    {kind:'http',target:'/unknown',expected:'Hi'}],rto:10});
   assert(updated.ok);assert.notEqual(updated.readiness.revision,current.readiness.revision);
   const run=await check(p,updated,{action:'run',index:-1,phase:'source'});
   assert.deepEqual(run.verification.appResults.slice(-3).map(x=>x.status),['pass','pass','unknown']);
   assert.equal(run.review.applications,2);
   await p.reload();await btn(b,'Retest').waitFor();assert.equal((await get(p)).verification.appResults.length,1);
  });

  await test('services',async(p,b)=>{
   await has(b,'Plan destination startup');await snap(p,'services');
   const first=await get(p);
   await label(b,'After the move').selectOption('start');
   await btn(b,'Read dependencies and save').click();await has(b,'Saved plan');
   const planned=await get(p);
   assert.deepEqual(planned.verification.servicePlan.names,['W3SVC']);
   assert.equal(planned.verification.servicePlan.mode,'start');
   assert(!(await check(p,planned,{action:'run-services',confirmed:true,computer:'APP03',review:planned.serviceReview})).ok);
   const cut={...app,action:'cutover',typed:'APP03 to APP03-NEW'};
   assert(!(await read(p,'/api/repl/job',{...cut,reviewed:first.readiness.revision})).ok);
   assert.equal((await get(p)).phase,'source');
   await btn(b,'Remove plan').click();await has(b,'Plan destination startup');
   assert.equal((await get(p)).verification.servicePlan,undefined);
  });

  await test('handoff',async p=>{
   await has(p.locator('#vrBody'),'Plan destination startup');
   const state=await get(p),j='/api/repl/job';
   const withTwo=await check(p,state,{action:'plan',rto:15,apps:[...state.verification.apps,
    {kind:'workflow',target:'Print the order',expected:'Invoice prints'}]});
   const planned=await check(p,withTwo,{action:'service-plan',mode:'start',timeout:60});
   const req={...app,action:'cutover',typed:'APP03 to APP03-NEW',reviewed:planned.readiness.revision};
   assert((await read(p,j,req)).ok);
   await p.waitForFunction(()=>window.__DEMO_INTERNAL__.liveExamples.find('ag5','j-app03').status.state==='cut-over',null,{timeout:24000});
   const done=await get(p);assert.equal(done.phase,'moved');assert(done.serviceReview);
   const params={action:'run-services',confirmed:true,computer:'APP03',review:done.serviceReview};
   const verified=await check(p,done,params);
   assert.equal(verified.verification.serviceRuns[0].outcomes[0].status,'pass');
   const observe=(d,index)=>check(p,d,{action:'observe',phase:'moved',status:'pass',index,confirmed:true,owner:'Taylor Reed',note:'Checked on APP03.'});
   const access=async()=> (await read(p,'/api/repl/readiness',{...app,action:'trends'})).trends.access;
   const first=await observe(verified,2);assert(first.ok);
   assert.equal((await access()).seconds,undefined);
   const second=await observe(first,3);assert(second.ok);
   const elapsed=await access();
   assert(Date.parse(elapsed.started)<Date.parse(done.cutover));
   assert.equal(elapsed.seconds,Math.ceil((Date.parse(elapsed.confirmed)-Date.parse(elapsed.started))/1000));
   const rollback=(action,reviewed)=>read(p,'/api/repl/livetarget-rollback',
    {action,reviewed,computer:'APP03',agent:app.agent,job:app.id,writes:'none',isolated:true});
   let r=await rollback('state');
   for(const action of ['leave','power','rollback']){
    r=await rollback(action,r.state.review);assert(r.ok);
    const current=await get(p);
    assert(!current.serviceReview&&current.review.pending);assert(!(await check(p,current,params)).ok);
   }
   assert.equal((await get(p)).phase,'source');
   const stop=spec=>read(p,j,{action:'save',agent:app.agent,spec:{id:app.id,...spec}});
   assert(!(await stop({stopServices:[],noStopFor:'ag1'})).ok);
   assert((await stop({stopServices:[],noStopFor:'ag5'})).ok);
   assert(!(await get(p)).serviceCurrent);
   assert((await stop({stopServices:['W3SVC']})).ok);
  },'verification&view=services');

  await test('moved',async(p,b)=>{
   await has(b,'Run on APP03');await snap(p,'moved');
   const prior=await get(p);
   const go=btn(b,'Verify services');
   const wrong={action:'run-services',confirmed:true,computer:'APP03-NEW',review:prior.serviceReview};
   assert(!(await check(p,prior,wrong)).ok,'a different computer must be rejected');
   assert(!await b.getByPlaceholder('Computer name').isVisible());
   await b.getByRole('checkbox',{name:/I confirmed the original server is isolated/}).check();
   assert(await go.isDisabled());
   await b.getByRole('checkbox',{name:/I understand service status is read on APP03$/}).check();
   await go.click();await has(b,/Running on the example replacement/);
   const verified=await get(p);
   assert.equal(verified.verification.serviceRuns.length,1);assert(verified.review.pending);
   assert(!(await check(p,prior,{action:'run-services',confirmed:true,computer:'APP03',review:prior.serviceReview})).ok);
  });

  await test('trends',async(p,b)=>{
   const series=p.locator('#trSeries');
   await has(series,/91 readings/);await snap(p,'trends');
   await has(series,/5m unknown/);
   await btn(series,'15 min').click();await has(series,/16 readings/);
   await btn(series,'1 hour').click();await has(series,/61 readings/);
   await btn(series,'All').click();
   await b.getByRole('button',{name:/Backlog/}).click();await has(series,'Backlog and growth');
   await series.locator('summary').click();
   const rows=series.locator('tbody tr');
   await rows.first().waitFor();assert.equal(await rows.count(),91);
   assert.equal(await rows.filter({hasText:'No contact'}).count(),4);
   await series.locator('summary').click();await rows.first().waitFor({state:'hidden'});
   await b.getByRole('button',{name:/Transfers/}).click();await has(series,/12 passes/);
   const slider=series.getByRole('slider');
   await slider.press('End');
   await slider.press('ArrowLeft');await slider.press('ArrowLeft');await slider.press('ArrowLeft');await slider.press('ArrowLeft');
   assert.match(await series.locator('.tr-read').innerText(),/Partial totals/);
   assert.match(await series.locator('.tr-read').innerText(),/Written\s*Unknown/);
   await p.setViewportSize({width:410,height:740});
   assert(await b.evaluate(e=>e.scrollWidth<=e.clientWidth+1));
   await snap(p,'trends-narrow');
  });

  await test('findings',async(p,b)=>{
   await has(b,/Order missing from/);await snap(p,'findings');
   assert.equal((await get(p)).review.open,1);
   async function step(name,note){
    const edit=b.locator('.vr-edit');
    await edit.getByPlaceholder('Full name').fill('Jordan Bell');
    await label(edit,'Observation').fill(note);
    if(await edit.getByRole('checkbox').count()){
     assert(await btn(edit,name).isDisabled());await edit.getByRole('checkbox').check();
    }
    await btn(edit,name).click();await edit.waitFor({state:'detached'});
   }
   for(const [value,name,note] of [
    ['correct','Record correction','Repaired the demo queue.'],
    ['pass','Retest passed','A new order was delivered.'],
    ['resolve','Sign off fix','Owner saw the new order.']
   ]){
    await b.getByText('Next step…',{exact:true}).click();
    await label(b,'Next step').selectOption(value);await step(name,note);
   }
   assert.equal((await get(p)).review.resolved,1);assert.equal(await btn(b,'Review acceptance…').count(),0);
   await tab(p,'Applications');await owner(b);
   await tab(p,'Trends');await has(b,/Confirmed within goal/);
   await tab(p,'Findings');await b.getByText('Review acceptance…',{exact:true}).click();
   await step('Record acceptance','Verified orders and service status.');
   await has(b,'Withdraw acceptance…');assert((await get(p)).review.accepted);
   await btn(b,'Write both reports').click();
   const previews=b.locator('.vr-paths details');await previews.nth(1).waitFor();
   const technical=await previews.first().textContent(),client=await previews.last().textContent();
   assert.match(technical,/Repaired the demo queue/);
   assert.match(client,/Business acceptance recorded/);
   assert.doesNotMatch(client,/Order|queue|Jordan|Taylor|APP03|F001|W3SVC|\/health/i);
   await previews.last().locator('summary').click();await snap(p,'closeout');
   await previews.last().locator('summary').click();
   await b.getByText('Withdraw acceptance…',{exact:true}).click();
   await step('Withdraw acceptance','Review a second workflow.');assert(!(await get(p)).review.accepted);
  });

  await test('folders',async p=>{
   const acl=p.locator('#cmpAcl'),input=p.locator('#cmpAclPath'),run=p.locator('#vmCompareRun');
   await has(acl,/1 of 8/);await has(acl,/Archive · Before only/);await snap(p,'folders');
   await input.fill('Finance\\Invoices\\Old');assert(await run.isDisabled());await has(acl,/overlaps/);
   await input.fill('Archive\\History');await input.press('Enter');await run.click();
   const result=p.locator('#vmCompareResult');
   await has(result,/Inheritance/);await has(result,/Processors/);await has(result,/unreadable/);
   await has(result,/no export after/);
   await p.locator('tr[data-compare="subfolder1"]').click();await has(result,/Modify/);
   await snap(p,'acl');
  });

  await test('recovery',async p=>{
   const trial=p.locator('#trialDialog'),next=()=>p.locator('#trialNext').click();
   const req=q=>read(p,'/api/repl/recovery-trial',{agent:app.agent,job:app.id,target:'tg-app03',...q});
   await p.locator('#trialBegin').click();await p.locator('#trial_owner').waitFor();await snap(p,'recovery');
   await p.locator('#trial_owner').fill('Taylor Reed');await p.locator('#trial_reference').fill('LAB-42');
   await p.locator('#trial_pair').check();await next();
   await p.locator('#trial_method').selectOption('writer');await p.locator('#trial_procedure').fill('Example Writer');
   await p.locator('#trial_state').selectOption('stable');
   for(const name of ['coordinated','restart','negative'])await p.locator('#trial_'+name).check();
   await next();
   for(const [k,v] of Object.entries({required:'C, D',restored:'C',restoreLog:'LAB-43',writeID:'TX42',readID:'TX42'})){
    await p.locator('#trial_'+k).fill(v);
   }
   for(const name of ['isolated','integrity'])await p.locator('#trial_'+name).check();
   await next();await has(trial,/One check needs review/);await snap(p,'trial-review');
   await p.locator('#trialEdit').click();await next();await next();
   await p.locator('#trial_restored').fill('D: C:');await next();await has(trial,/Owner report matched/);
   const h=(await req({action:'history'})).history;
   assert.equal(h.sequence,1);
   assert(!(await req({action:'finish',id:h.pending.id,sequence:1,digest:'invalid',values:{owner:'Taylor Reed',reference:'LAB-42'}})).ok);
   await p.locator('#trialFinish').click();await has(trial,/Report matched · VSS/);
   const saved=(await req({action:'history'})).history;
   assert.equal(saved.sequence,2);assert.equal(saved.results.length,1);assert.equal(saved.results[0].outcome,'matched');
   assert.equal((await get(p)).review.accepted,false);
   assert(!(await req({action:'begin',method:'restore',sequence:1})).ok);
   const begun=(await req({action:'begin',method:'restore',sequence:2})).history;
   const ended=(await req({action:'end',id:begun.pending.id,sequence:3,values:{owner:'Taylor Reed',reference:'LAB-44'}})).history;
   assert.equal(ended.results[1].outcome,'incomplete');assert(!ended.pending);
   await p.locator('#trialClose').click();
   await migrationTask(p,'ag5|j-app03','rpVerify');await tab(p,'Findings');
   const b=p.locator('#vrBody');
   await btn(b,'Write both reports').click();
   const previews=b.locator('.vr-paths details');await previews.nth(1).waitFor();
   const technical=await previews.first().textContent(),client=await previews.last().textContent();
   assert.match(technical,/Taylor Reed · LAB-42/);assert.match(technical,/LAB-44/);
   assert.match(client,/Matched 1.*Open or incomplete 1/);
   assert.doesNotMatch(client,/Taylor|APP03|LAB-|TX42|example\.com/i);
  });

  for(const method of ['sql','exchange','storage-replica']){
   await test(method,async p=>{
    await p.locator('#nrpDrive').waitFor();
    const identity={agent:app.agent,job:app.id,target:'tg-app03'};
    const native=(action,extra)=>read(p,'/api/repl/native',{...identity,action,...extra});
    const trial=(action,extra)=>read(p,'/api/repl/recovery-trial',{...identity,action,...extra});
    const job=action=>read(p,'/api/repl/job',{...app,action});
    const begin=()=>trial('begin',{sequence:0,method});
    assert(!(await begin()).ok);
    assert((await job('pause')).ok);
    const choice={method,drive:'D',sourceLog:'L',targetLog:'K',instance:'MSSQLSERVER',targetInstance:'MSSQLSERVER',
     database:method==='sql'?'Sales':'Team Mail',group:'Reports'};
    const approve=r=>({token:r.token,acknowledge:true,confirm:'app03-new.example.com'});
    const reviewed=await native('review',{choice});assert(reviewed.ok,reviewed.error);
    const applied=await native('apply',approve(reviewed));assert(applied.ok,applied.error);
    assert(!(await begin()).ok,'a copying relationship cannot pass the opening check');
    await p.waitForFunction(()=>!!window.__DEMO_INTERNAL__.migrationExamples.healthyNative(),null,{timeout:25000});
    const open=await begin();assert(open.ok,open.error);
    const run=open.history.pending,values={};
    for(const f of open.fields){
     values[f.key]=f.kind==='confirm'?'yes':f.kind==='count'?'0':f.kind==='digest'?'A'.repeat(64):'LAB-77';
     if(f.kind==='host')values[f.key]=f.key==='awayHost'?run.targetName:run.sourceName;
     if(f.kind==='ids'){
      const prefix=f.key.replace(/(Expected|Actual)$/,'');
      values[f.key]=method==='sql'?{before:'A B',away:'A B C',back:'A B C D'}[prefix]:prefix+'-47';
     }
    }
    const entry={id:run.id,sequence:1,values};
    const wrong={sql:{awayActual:'A B'},exchange:{backInboundActual:'beforeInbound-47'},'storage-replica':{right:'B'.repeat(64)}}[method];
    const part={...entry,values:{...values,...wrong}};
    const partial=await trial('preview',part);assert.equal(partial.preview.outcome,'review');
    const good=await trial('preview',entry);assert.equal(good.preview.outcome,'matched');
    assert(!(await trial('finish',{...part,digest:good.preview.digest})).ok,'editing requires another preview');
    const save=()=>trial('finish',{...entry,digest:good.preview.digest});
    if(method==='storage-replica'){
     assert(!(await save()).ok,'a native copy cannot stand in for a file comparison');
     const back=await native('review-return');
     assert((await native('return',approve(back))).ok);
     assert(!(await save()).ok,'require the full comparison');
     assert((await job('resume')).ok);
     await p.waitForFunction(()=>!window.__DEMO_INTERNAL__.liveExamples.store('tg-app03').running);
     assert(!(await save()).ok,'require a new pause');
     assert((await job('pause')).ok);
    }
    const end=await save();assert(end.ok,end.error);assert.equal(end.history.results[0].outcome,'matched');
    assert(!(await save()).ok,'prevent duplicate reports');
    assert(!(await get(p)).review.accepted);
   },'native');
  }

  const unknown=cases.filter(c=>!ran.includes(c));assert.deepEqual(unknown,[],'No view is named '+unknown.join(', '));assert(ran.length,'No matching views');assert.deepEqual(errors,[]);assert.deepEqual(failed,[]);
  console.log(ran.length+' browser verification examples passed without external requests.');
 }finally{if(browser)await browser.close();server.close();}
}
main().catch(e=>{console.error(e);process.exitCode=1;});
