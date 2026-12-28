'use strict';
// Post-release demo check. Run after python scripts/build_demo.py with
// node scripts/test_migration_demo.cjs [--edge]. All fixtures are local.
const assert=require('node:assert/strict');
const {chromium}=require('playwright');
const {R,serve,api,tool,migrationTask}=require('./capture_tour.cjs');

async function main(){
 const server=await serve();
 const origin='http://127.0.0.1:'+server.address().port,errors=[],outside=[];
 let browser;
 try{
  const path=process.env.PLAYWRIGHT_EXECUTABLE_PATH;
  browser=await chromium.launch(process.argv.includes('--edge')?{channel:'msedge'}:path?{executablePath:path}:{});
  async function open(example){
   // Playwright's serviceWorkers: 'block' script reads navigator.serviceWorker
   // even inside the demo's sandboxed reports. Keep the reports isolated and
   // fail the check if the demo ever starts a worker.
   const p=await browser.newPage({viewport:{width:1440,height:900}});
   p.context().on('serviceworker',w=>outside.push(w.url()));
   p.setDefaultTimeout(15000);
   p.on('pageerror',e=>errors.push(example+' '+e.message));
   p.on('console',m=>{if(m.type()==='error'&&m.text().includes('[demo]'))errors.push(m.text());});
   await p.route('**/*',r=>{
    const u=new URL(r.request().url());
    if(u.origin===origin&&u.pathname.startsWith('/demo/'))return r.continue();
    if(u.protocol==='data:'||u.protocol==='blob:')return r.continue();
    outside.push(u.origin+u.pathname);
    return r.abort();
   });
   await p.goto(origin+'/demo/index.html?example='+example);
   return p;
  }
  const read=async(p,url,data)=>JSON.parse(await api(p,url,data));
  const row=(p,k)=>p.locator('#rpAgents tr[data-rp-row="'+k+'"][aria-selected=true]');
  async function consoleAndReport(){
   const p=await open('');
   await p.locator('#tabButtonReport').click();
   const viewer=p.locator('#reportFrame');
   // Some versions also permit the print dialog. All isolate the report from the app.
   assert.match(await viewer.getAttribute('sandbox'),/^allow-scripts( allow-modals)?$/);
   await p.frameLocator('#reportFrame').locator('body').getByText(/HV01/).first().waitFor({state:'attached'});
   assert.equal(await viewer.evaluate(el=>el.contentDocument===null),true);
   const input=p.locator('#viewerSearchInput');
   await input.fill('HV01');await input.press('Enter');
   await p.waitForFunction(()=>/^Match 1 of [1-9]/.test(document.querySelector('#viewerSearchStatus').textContent));
   await R.console.go(p);
   await p.locator('#cnNative button').first().waitFor();
   await p.waitForFunction(()=>{
    const c=document.querySelector('#cnScreen canvas');
    return c&&c.width===1024&&c.height===768&&c.getContext('2d').getImageData(1,1,1,1).data[2]>0;
   });
   await p.locator('#cnTabs .cn-tab-close').click();
   await p.locator('#cnTabs').waitFor({state:'hidden'});
   console.log('PASS isolated report search and a streamed console with no external requests');
   await p.close();
  }
  async function native(method,typed=true){
   const p=await open('native'),$=id=>p.locator('#'+id),go=()=>$('nrpNext').click();
   await $('nrpDrive').waitFor();await row(p,'ag5|j-app03').waitFor();
   // The default is a checkbox. Exercise the optional typed review separately.
   if(typed)assert.equal((await read(p,'/api/ui-settings',{confirmStyle:'typed'})).ui.confirmStyle,'typed');
   const approval=typed?'nrpConfirm':'nrpConfirmTick';
   assert.equal(await $('nrpNext').innerText(),'Pause job');await go();
   await p.waitForFunction(()=>document.querySelector('#nrpNext').textContent==='Check setup');
   await p.locator('.nrp-choice[data-method="'+method+'"]').click();
   if(method==='sql'){
    await $('nrpGroup').fill('Reports');await $('nrpDatabase').fill('Sales');
   }else if(method==='exchange'){await $('nrpDatabase').fill('Team Mail');}
   else {assert.equal(await $('nrpDrive').inputValue(),'D');assert.equal(await $('nrpTargetLog').inputValue(),'K');}
   await go();await $(approval).waitFor();
   assert.equal((await read(p,'/api/repl/volsync?target=tg-app03')).plan.native,undefined);
   async function confirm(){
    if(!typed){
     assert(!await $('nrpConfirm').isVisible());
     assert.match(await p.locator('label:has(#nrpConfirmTick)').textContent(),/app03-new\.example\.com/i);
     await $('nrpAccept').check();assert(await $('nrpNext').isDisabled());
     await $('nrpConfirmTick').check();await go();return;
    }
    await $('nrpConfirm').fill('app03.example.com');await $('nrpAccept').check();
    assert(await $('nrpNext').isDisabled());
    await $('nrpConfirm').fill('app03-new.example.com');await go();
   }
   await confirm();
   await p.waitForFunction(()=>document.querySelector('#nrpContent').textContent.includes('Synchronizing'));
   const first=await $('nrpContent').textContent();
   const premature=await read(p,'/api/repl/native',{agent:'ag5',job:'j-app03',target:'tg-app03',action:'review-return'});
   assert.equal(premature.ok,false);
   assert(first.includes(({sql:'Seeding speed',exchange:'Replay queue','storage-replica':'Remaining'})[method]));
   let r=await read(p,'/api/repl/job',{action:'resume',agent:'ag5',id:'j-app03'});
   assert.equal(r.ok,false);
   await $('nrpClose').click();
   await p.waitForFunction(()=>document.getElementById('rpNative').textContent.includes('status'));
   await migrationTask(p,'ag5|j-app03','rpNative');
   await p.waitForFunction(()=>document.getElementById('nrpContent').textContent.includes('Healthy'),null,{timeout:26000});
   await go();await $(approval).waitFor();await confirm();
   await p.waitForFunction(()=>document.querySelector('#nrpContent').textContent.includes('File plan available'));
   const end=await $('nrpContent').textContent();
   assert(end.includes(method==='storage-replica'?'full file comparison':'application copy stays in place'));
   await go();
   const after=await read(p,'/api/repl/volsync?target=tg-app03');
   assert(after.plan.paused&&!after.plan.native);
   assert.equal(!!after.plan.pairs[1].compareAgain,method==='storage-replica');
   if(method==='storage-replica'){
    await migrationTask(p,'ag5|j-app03','rpPause');
    await p.waitForFunction(()=>window.__DEMO_INTERNAL__.liveExamples.store('tg-app03').running);
    await p.waitForFunction(()=>!window.__DEMO_INTERNAL__.liveExamples.store('tg-app03').running);
    const fresh=await read(p,'/api/repl/volsync?target=tg-app03');
    assert(fresh.plan.pairs[1].lastOk&&!fresh.plan.paused);
   }
   console.log('PASS',method,typed?'typed review and wrong name':'checkbox review','paused copy, refresh and handoff');
   await p.close();
  }
  async function rehearsal(){
   const p=await open('rehearsal'),$=id=>p.locator('#'+id);
   await row(p,'ag5|j-app03').waitFor();
   await migrationTask(p,'ag5|j-app03','rpCutOpen');await p.locator('#rpCutForm .rp-rehearse summary').click();
   await $('rpCutRehearse').check();
   assert(await $('rpCutShutdown').isDisabled());assert(await $('rpCutRestart').isDisabled());
   assert(await $('rpFinishByHand').isDisabled());
   if(await $('rpCutoverTyped').isVisible()){await $('rpCutoverTyped').fill('APP03 to APP03-NEW');}
   else{await p.locator('#rpCutForm .cfm-tick:visible input').check();}
   assert.equal(await $('rpCutover').innerText(),'Rehearse recovery');
   await $('rpCutover').click();await $('cfmDialogCancel').click();
   const job=async()=>{const result=await read(p,'/api/repl/state');return result.agents.find(a=>a.id==='ag5').live.jobs[0].status;};
   const before=await job();assert.equal(before.state,'idle');
   await $('rpCutover').click();await $('cfmDialogGo').click();
   await p.waitForFunction(()=>!document.querySelector('#rpCutForm').open);
   // The form can close before the mock starts. Wait for explicit completion.
   await p.waitForFunction(()=>window.__DEMO_INTERNAL__.liveExamples.find('ag5','j-app03').status.rehearsing===false);
   const s=await job();
   assert.equal(s.state,'paused');assert(!s.rehearsing);assert.equal(s.recoveryPoint,before.recoveryPoint);
   assert.match(s.message,/Restored W3SVC/);
   const r=await read(p,'/api/repl/volsync?target=tg-app03');
   assert(r.plan.paused&&!r.running&&!r.plan.native);
   console.log('PASS rehearsal cancellation, restored services, unchanged recovery point and paused file plan');
   await p.close();
  }
  async function progress(){
   const p=await open('transfer');
   await row(p,'ag1|j-sql01').waitFor();
   await migrationTask(p,'ag1|j-sql01','rpFactsOpen');
   const meter=p.locator('#ivDialog[open] #rpTransferMeters'),bar=meter.locator('progress').first();
   await bar.waitFor();await meter.locator('summary').first().click();
   const first=Number(await bar.getAttribute('value'));
   assert.match(await meter.innerText(),/Resuming changes/);assert.match(await meter.innerText(),/Saved by receiver/);
   await p.waitForFunction(n=>+document.querySelector('#rpTransferMeters progress').value>n,first);
   console.log('PASS transfer link, changing progress and receiver checkpoint');
   await p.close();
  }
  async function folders(){
   const p=await open(''),id='fj-demo1';
   const send=(action,extra)=>read(p,'/api/filejobs',{id,action,...extra});
   const first=await send('failoverPreview',{sourceDown:false});
   await send('failoverPreview',{sourceDown:true});
   assert.equal((await send('failover',{hash:first.preview.hash,confirm:'FS01'})).ok,false);
   const wrong=await send('failoverPreview',{sourceDown:false});
   assert.equal((await send('failover',{hash:wrong.preview.hash,confirm:'FS02'})).ok,false);
   const stale=await send('failoverPreview',{sourceDown:false});
   await send('pause');
   assert.equal((await send('failover',{hash:stale.preview.hash,confirm:'FS01'})).ok,false);
   await send('resume');
   await tool(p,'files');
   await p.locator('[data-ff-job="fj-demo1"] td:first-child').click();
   await p.locator('.dp-tasks [data-label^="Fail over"]:visible').first().click();
   const preview=p.locator('#ffFoPreview'),go=p.locator('#ffFoGo'),tick=p.locator('#ffFoForm .cfm-tick:visible input');
   await preview.click();await tick.check();assert(await go.isEnabled());
   await p.locator('#ffFoDown').check();
   assert(await go.isDisabled());
   await preview.click();await tick.waitFor();
   assert(!await tick.isChecked()&&await go.isDisabled());
   await tick.check();await go.click();
   await p.locator('#ffFoForm').waitFor({state:'hidden'});
   const after=(await read(p,'/api/filejobs')).jobs.find(j=>j.id===id);
   assert.equal(after.state,'failedover');
   // ffFailoverSteps uses "copy" for both variants. Offline, that step
   // publishes the last complete copy without trying to read the old host.
   assert.deepEqual(after.steps.map(s=>s.id),['copy','address']);
   assert.match(after.steps[0].title,/last complete copy/i);
   assert.doesNotMatch(after.steps[0].title,/final copy/i);
   console.log('PASS folder preview refresh, stale review, wrong name and checkbox confirmation');
   await p.close();
  }

  const scenarios=['storage-replica','sql','exchange'].map(method=>native(method));
  const outcomes=await Promise.allSettled([...scenarios,native('sql',false),rehearsal(),progress(),folders(),consoleAndReport()]);
  for(const x of outcomes)if(x.status==='rejected')console.error(x.reason);
  assert.deepEqual(errors,[]);
  assert.deepEqual(outside,[]);
  assert(outcomes.every(x=>x.status==='fulfilled'));
 }finally{
  if(browser)await browser.close();
  server.close();
 }
}
main().catch(e=>{console.error(e);process.exitCode=1;});
