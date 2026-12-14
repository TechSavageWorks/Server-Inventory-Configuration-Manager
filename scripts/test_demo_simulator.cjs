'use strict';
// Browser-only simulator checks. These use no installed service or real server.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const demo = path.join(__dirname,'../docs/demo');
const samples=vm.runInNewContext(fs.readFileSync(path.join(__dirname,'../src/app/job_practice_samples.js'),'utf8')+'\npracticeExamples()');
function exerciseModel(){
  const X={};
  const context=vm.createContext({window:{__DEMO_INTERNAL__:X}});
  const read=name=>fs.readFileSync(path.join(demo,name),'utf8');
  for(const name of ['03-scenarios.js','03-simulation.js']){
    vm.runInContext(read('src/'+name),context,{filename:name});
  }
  const P=X.practice;
  assert.equal(samples.length,72);
  assert(P.modes.every(mode=>samples.some(s=>s.example===mode.id)),'A previous exercise link has no practice job');
  const page=read('index.html').replaceAll('\r','');
  for(const name of ['job_practice.html','job_practice_samples.js']){
    assert(page.includes(fs.readFileSync(path.join(__dirname,'../src/app',name),'utf8').replaceAll('\r','')),'Demo differs from Windows '+name);
  }
  const keys=read('index.html').match(/var migrationModes=\[([\s\S]*?)\n\s*\];/)[1];
  const methods=[...keys.matchAll(/\bid:'([^']+)'/g)].map(m=>m[1]);
  assert(methods.length>=13);
  for(const id of methods)assert(P.modes.some(m=>m.method===id),'No exercise for '+id);
  assert.equal(new Set(P.modes.map(m=>m.id)).size,P.modes.length);
  // The UI deliberately falls back to the first exercise for an unknown
  // bookmark. A typo in a published tutorial must instead fail the test.
  for(const [,query] of read('../USER_GUIDE.md').matchAll(/\/demo\/\?([^\s)"]+)/g)){
    const q=new URLSearchParams(query.replaceAll('&amp;','&'));
    if(!['cutover','native-replication'].includes(q.get('example'))||!q.has('mode'))continue;
    if(q.get('example')==='cutover'){
      assert(samples.some(s=>s.example===q.get('mode')),'Unknown practice example in '+query);
      if(q.get('mode')==='background-alerts')continue;
    }
    const m=P.find(q.get('mode'));
    assert(m,'Unknown mode in '+query);
    if(q.has('scenario'))assert(P.scenarios(m).some(s=>s.id===q.get('scenario')),'Unknown scenario in '+query);
  }
  let combinations=0,failures=0,backs=0,early=0;
  for(const m of P.modes){
    const options=P.scenarios(m);
    assert.equal(options.length,new Set(options.map(o=>o.id)).size,m.id);
    assert(options.some(o=>o.id==='validation')||m.family==='rehearsal');
    for(const option of options){
      const r=P.create(m.id,option.id);
      const mark=m.id+' / '+option.id;
      assert.equal(r.mode,m);assert.equal(r.scenario,option.id);
      if(m.family==='reverse'){
        assert(r.steps.find(p=>p.id==='isolate').text.includes(m.source),'Isolate DR first');
        assert(r.steps.find(p=>p.id==='start').title.includes(m.target),'Start the recovered server');
      }
      assert(!P.beginReturn(r),mark);
      const fresh=P.create(m.id,option.id);
      function drive(state){
        let ticks=0;
        while(!P.completed(state)){
          assert(++ticks<100,'Loop in '+mark);
          const p=P.current(state);
          assert(p.title&&p.text&&p.seconds>0,mark);
          // Operators may choose recovery at any pause, including before
          // startup, after a failure or while reviewing a client write.
          if(state.phase==='forward'&&P.canReturn(state)){
            const recovery=structuredClone(state);
            assert(P.beginReturn(recovery));
            if(state.machine.prepared&&!m.manual){
              assert(recovery.steps.some(p=>p.id==='switchback'),mark+' return to original Windows');
            }
            if(!state.machine.activated)assert(!recovery.steps.some(p=>p.id==='undo'),mark+' no route to undo');
            if(state.machine.writes)assert.equal(P.current(recovery).id,'preserve',mark);
            if(m.family==='permanent'){
              const undo=!!state.machine.permReady&&!state.machine.physical;
              assert.equal(recovery.steps.some(p=>p.id==='cancel'),undo,mark+' Undo before physical boot only');
              if(state.machine.physical)assert(recovery.steps.some(p=>p.id==='fallback'&&p.gate),mark);
            }
            drive(recovery);assert.equal(recovery.machine.owner,'source',mark);
            assert.equal(recovery.status,'returned',mark);
            if(!m.manual)assert(!recovery.machine.prepared,mark);
            early++;
          }
          if(state.failed){
            const frozen=JSON.stringify(state);
            assert(!P.advance(state,true),mark);
            assert.equal(JSON.stringify(state),frozen,mark);
            if(state.failed.id==='rollback'&&!m.native)assert.notEqual(state.machine.owner,'source',mark);
            if(m.native&&['reply','validation','rollback','remount'].includes(state.failed.id)){
              assert(state.machine.reserved,mark);
              assert(!P.canReturn(state),mark);
            }
            if(state.failed.id==='final'&&m.family==='windows'){
              assert.equal(state.machine.owner,'source');assert.equal(state.machine.target,'Stage retained');
            }
            assert(P.retry(state),mark);
            if(state===r)failures++;
            continue;
          }
          if(p.gate){
            const snapshot=JSON.stringify(state);
            assert(!P.advance(state),mark);assert.equal(snapshot,JSON.stringify(state));
          }
          if(p.id==='start'||p.id==='network')assert.equal(state.machine.owner,'none',mark+' requires isolation');
          if(p.id==='reconcile'){
            assert(state.machine.preserved,mark+' save replacement changes first');
            assert(['Isolated','Own Windows'].includes(state.machine.target),mark+' fence before replay');
          }
          if(p.id==='restore')assert(!state.machine.writes,mark+' must settle new writes');
          if(p.id==='test')assert.equal(state.machine.owner,'source',mark);
          assert(P.advance(state,true),mark);
          if(m.family==='test'||m.native)assert.equal(state.machine.owner,'source',mark);
          if(m.family==='rehearsal'){
            assert.notEqual(state.machine.owner,'target',mark);
            if(state.index>=2||state.phase==='rollback')assert.equal(state.machine.target,'Unchanged',mark);
          }
          if(m.family==='monitor'||option.id==='offline')assert(!['stop','final'].includes(p.id),mark);
        }
        assert(!P.advance(state,true));assert(!P.retry(state));
      }
      drive(r);
      assert.equal(r.machine.owner,m.observe?'none':['test','rehearsal','native'].includes(m.family)?'source':'target',mark);
      if(m.native){
        assert(!r.machine.activated&&r.machine.healthy&&r.machine.reserved,mark);
        assert.equal(r.history.filter(e=>e.title==='Confirm the destination').length,1,'one reviewed setup');
      }
      if(m.observe)assert(!r.machine.activated);
      if(m.family==='permanent')assert(r.machine.physical&&r.steps.find(p=>p.id==='map').gate,mark);
      assert.equal(fresh.elapsed,0);assert.equal(fresh.history.length,0);
      if(m.family==='rehearsal'){
        assert.equal(r.status,'paused');assert(!P.canReturn(r));assert(r.history.some(e=>e.kind==='warning'));
      }else{
        if(m.family==='dc'){
          assert(r.machine.retired);assert.equal(r.machine.owner,'target');
          const before=P.create(m.id);
          while(P.current(before).id!=='retire')assert(P.advance(before,true));
          assert(P.beginReturn(before));assert(!before.steps.some(p=>p.id==='promote'));
          drive(before);
        }
        assert(P.beginReturn(r),mark);assert(!P.beginReturn(r),mark);
        if(m.family==='reverse'){
          assert(r.steps.find(p=>p.id==='fence').title.includes(m.target),'Isolate the recovered server');
          assert(r.steps.find(p=>p.id==='restore').title.includes(m.source),'Restore DR');
        }
        if(m.family==='dc')assert.equal(P.current(r).id,'promote');
        if(option.id==='writes')assert.equal(P.current(r).id,'preserve');
        drive(r);backs++;
        assert.equal(r.status,'returned',mark);assert.equal(r.machine.owner,'source',mark);
        if(m.native){
          assert(!r.machine.reserved,mark);
          assert.equal(r.machine.compareAgain,m.native==='storage-replica',mark);
          assert.equal(r.machine.retained,m.native!=='storage-replica',mark);
        }
        assert(!P.canReturn(r),mark);
      }
      if(!['normal','writes','offline'].includes(option.id))assert(r.triggered,'Fault did not fire: '+mark);
      if(option.id==='writes')assert(r.machine.reconciled,mark);
      assert.deepEqual(P.create(m.id,option.id),fresh,mark+' reset');
      combinations++;
    }
  }
  console.log('PASS',methods.length,'app methods,',P.modes.length,'exercises,',combinations,'scenarios,',failures,'failures retried,',backs,'returns,',early,'mid-run recovery paths');
}
exerciseModel();

// Run with --browser after building the demo. Set PLAYWRIGHT_EXECUTABLE_PATH
// for a local Edge/Chrome installation. All requests are routed to local files.
async function exerciseBrowser(){
  const {chromium}=require('playwright');
  const browser=await chromium.launch({headless:true,executablePath:process.env.PLAYWRIGHT_EXECUTABLE_PATH||undefined});
  const origin='http://simm-demo.test', failures=[];
  const types={'.html':'text/html; charset=utf-8','.js':'text/javascript','.css':'text/css','.ico':'image/x-icon','.svg':'image/svg+xml','.png':'image/png'};
  const serve=async route=>{
    const url=new URL(route.request().url()),name=url.pathname.slice(6)||'index.html';
    const file=path.resolve(demo,name), mime=types[path.extname(file)];
    if(url.origin!==origin||!url.pathname.startsWith('/demo/')||!file.startsWith(demo+path.sep)||
        route.request().method()!=='GET'||!mime||!fs.existsSync(file)){
      failures.push('Unexpected request '+url.href);
      return route.abort();
    }
    return route.fulfill({path:file,contentType:mime});
  };
  async function run(example,exercise){
    // Playwright's serviceWorkers:block init script reads navigator.serviceWorker
    // in every document, which throws inside a script-only sandbox. This local
    // HTTP origin cannot register workers. Reject any worker or frame request.
    const page=await browser.newPage({viewport:{width:1520,height:940},acceptDownloads:false});
    page.context().on('serviceworker',()=>failures.push('Unexpected worker'));
    page.on('request',r=>{if(r.frame().url()==='about:srcdoc')failures.push('Network request from practice');});
    page.setDefaultTimeout(13500);
    page.on('pageerror',e=>failures.push(example+' '+e.message));
    page.on('console',m=>{
      if(m.type()==='error'||(m.type()==='warning'&&/\[demo\]/i.test(m.text())))failures.push(example+' '+m.text());
    });
    await page.route('**/*',serve);
    try{
      await page.goto(origin+'/demo/?example='+example);
      const el=s=>page.locator(s).first(), click=s=>el(s).click();
      const confirm=async()=>click('#cfmDialogGo');
      const api=(u,body)=>page.evaluate(([url,data])=>new Promise(resolve=>{
        const x=new XMLHttpRequest();
        x.open(data?'POST':'GET',url);x.setRequestHeader('Content-Type','application/json');
        x.onload=()=>resolve({status:x.status,...JSON.parse(x.responseText)});
        x.send(data?JSON.stringify(data):null);
      }),[u,body]);
      await exercise({page,el,click,api,confirm});
      console.log('PASS browser',example);
    }catch(e){e.message=example+' · '+e.message;throw e;}
    finally{await page.close();}
  }
  function practice({page,el,click}){
    const room=el('#jobPractice[open]'),frame=page.frameLocator('#jobPracticeSlot iframe');
    const field=id=>frame.locator('#'+id),action=id=>frame.locator('[data-action="'+id+'"]');
    const act=id=>action(id).click(),pick=(id,v)=>field(id).selectOption(v),tick=id=>field(id).check();
    const mode=()=>el('#jobPracticeChoice').inputValue();
    const start=()=>frame.locator('#desk[data-view="start"]').waitFor();
    return {room,frame,field,action,act,pick,tick,mode,start};
  }
  async function simulator(ctx){
    const {page,el,click}=ctx;
    const {room,frame,field,action,act,pick,tick,mode,start}=practice(ctx);
    await room.waitFor();await start();
    assert.equal(await mode(),'windows-files');
    assert.equal(await field('problem').inputValue(),'final');
    assert.equal(await el('#jobPracticeSlot iframe').getAttribute('sandbox'),'allow-scripts');
    assert.match(await frame.locator('meta[http-equiv="Content-Security-Policy"]').getAttribute('content'),/connect-src 'none'/);
    for(const [width,height] of [[1440,900],[1024,700],[784,522],[390,800],[320,640]]){
      await page.setViewportSize({width,height});
      const bad=await room.evaluate(d=>Array.from(d.querySelectorAll('header,button,#practiceLinks,#jobPracticeExamples')).concat(d)
        .filter(n=>n.offsetWidth&&n.scrollWidth>n.clientWidth+2).map(n=>n.id||n.className));
      assert.deepEqual(bad,[],width+' px layout');
      assert(await field('desk').evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),width+' px practice');
      await action('begin').scrollIntoViewIfNeeded();
      const button=await action('begin').boundingBox();
      assert(button.x>=0&&button.y+button.height<=height);
    }
    await page.setViewportSize({width:1440,height:900});
    await act('begin');await act('route-live');
    await pick('source','old');await pick('target','new');await act('create');
    await pick('system-method','files');await act('save-map');await pick('intent','copy');await act('start-job');
    await act('sync');await act('edit');await act('sync');await act('open-change');await act('settings-open');
    await tick('ackServices');await act('settings-save');await act('open-cut');
    await act('cut');assert(await action('cut').isVisible(),'cannot skip cutover review');
    await tick('confirm');await act('cut');await act('check-final');
    await frame.locator('#desk[data-view="failure"]').waitFor();
    assert.match(await field('desk').innerText(),/Final copy fails/);
    assert.match(await field('original').innerText(),/restor/i);
    assert.match(await field('replacement').innerText(),/Last good copy/);
    await act('recover');assert.match(await field('desk').innerText(),/Unchanged/);
    await act('recap');assert.match(await field('detail').innerText(),/last copy failed/i);await field('dismiss').click();
    await click('#practiceFind');await el('#practiceSearch').fill('does not match anything');
    await el('#practiceMatches').filter({hasText:'No matching'}).waitFor();
    await el('#practiceSearch').fill('automatic');await click('#practiceMatches [data-example="automatic"]');
    assert.equal(await mode(),'automatic');
    await pick('problem','witness');await act('begin');await act('lose');await act('witness');
    assert.match(await field('desk').innerText(),/Witness unreachable/);
    assert(!await action('start-target').isVisible());
    await page.evaluate(()=>document.documentElement.dataset.theme='dark');
    await page.keyboard.press('Escape');await room.waitFor({state:'hidden'});
    assert.equal(await el('#jobPracticeSlot iframe').count(),0);
    await click('#practiceOpen');await room.waitFor();await start();
    assert(await frame.locator('html').evaluate(root=>root.classList.contains('dark')));
    await click('#jobPracticeClose');await click('#tabButtonMigration');await click('#practiceNav');
    await room.waitFor();
    // A clipboard prompt may finish after another example has been selected.
    await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{configurable:true,
      value:{writeText:()=>new Promise((resolve,reject)=>{window.denyPracticeLink=reject;})}}));
    await click('#practiceLink');await el('#jobPracticeChoice').selectOption('sql-log');
    await page.evaluate(()=>window.denyPracticeLink());
    assert.equal(await el('#practiceCopyField').count(),0,'stale clipboard prompt');
    await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined,configurable:true}));
    await click('#practiceLink');
    assert.equal(await el('#practiceCopyField').inputValue(),origin+'/demo/?example=cutover&mode=sql-log');
  }
  async function matrix(ctx){
    const {page,el}=ctx;
    const {room,start,mode,field}=practice(ctx);
    await room.waitFor();await start();
    const choices=el('#jobPracticeChoice');
    assert.equal(await choices.locator('option').count(),samples.length);
    let count=0;
    const all=process.argv.includes('--all');
    for(const job of samples){
      await choices.selectOption(job.example);await start();
      assert.equal(await mode(),job.example);
      assert((await field('origin').innerText()).toLowerCase().includes(job.modeLabel.toLowerCase()),job.example);
      const dest=el('#practiceTool');
      if(job.example==='write-level')assert(await dest.isHidden(),'Concept linked to a real console tool');
      else {
        assert(await dest.isVisible(),job.example);
        assert(await dest.evaluate(a=>a.target==='_blank'&&a.origin===location.origin&&a.pathname==='/demo/'),job.example);
      }
      const frame=await (await el('#jobPracticeSlot iframe').elementHandle()).contentFrame();
      count+=await require('./test_job_practice.cjs').exercisePracticeFrame(frame,job,all);
    }
    assert(count>=samples.length);
    console.log('PASS demo exercise controls for',samples.length,'samples and',count,'paths');
  }
  async function lockedFile(ctx){
    const {act,action,start,field,pick}=practice(ctx);
    await start();
    assert.equal(await action('exercise-sync').getAttribute('aria-pressed'),'true');
    await act('begin');await act('route-live');
    await pick('source','old');await pick('target','new');await act('create');
    await pick('system-method','files');await act('save-map');await pick('intent','copy');await act('start-job');
    await act('sync');await pick('item','Packing tape');await act('edit');await act('quick');
    await act('try-client');assert.match(await field('queryResult').innerText(),/Packing tape/);await field('dismiss').click();
    await act('read-copy');assert.match(await field('detail').innerText(),/missing/);await field('dismiss').click();
    await act('sync');await act('inspect-copy');
    assert.match(await field('detail').innerText(),/Packing tape/);await field('dismiss').click();
    await pick('check-item','Packing tape');await act('verify-sync');
    assert.match(await field('guide').innerText(),/client still reaches FILE-SRV02/i);
  }
  async function rollback(ctx){
    const {page,click,el}=ctx;
    const {act,field,pick,tick,frame}=practice(ctx);
    await frame.locator('#desk[data-view="inUse"]').waitFor();
    const read=async pattern=>{
      await act('try-client');assert.match(await field('queryResult').innerText(),pattern);await field('dismiss').click();
    };
    await read(/#102 found/);await act('return');await act('what-if');await read(/#102 missing/);
    await act('rewind');await act('preserve');await pick('writes','saved');await act('switch-back');
    await act('approve-action');await act('check-back');await tick('isolated');await act('power-old');
    await act('approve-action');await act('reconcile');await act('restore');await act('approve-action');
    await pick('backTo','old');await act('verify-rollback');await read(/#102 found/);
    assert.match(await field('desk').innerText(),/Original restored/);
    await page.evaluate(()=>Object.defineProperty(navigator,'clipboard',{value:undefined,configurable:true}));
    await click('#practiceLink');
    assert.equal(await el('#practiceCopyField').inputValue(),origin+'/demo/?example=cutover&mode=windows-journal&exercise=back');
    await click('#practiceFind');await el('#practiceSearch').fill('p2v');await el('#practiceSearch').press('Enter');
    await field('origin').filter({hasText:'P2V'}).waitFor();
    await act('exercise-outage');await act('begin');await act('lose');await act('witness');
    await pick('point','good');await tick('accept-loss');await act('promote');await act('verify-source');
    await act('source-returns');
    assert.match(await field('original').innerText(),/Serving clients/);
    assert.match(await field('replacement').innerText(),/Standby/);
  }
  async function practiceJob(ctx){
    const {click,el,page}=ctx;
    const {room,start,field}=practice(ctx);
    const job=()=>page.evaluate(()=>{
      const a=window.__DEMO_INTERNAL__.REPL.agents.find(a=>a.id==='ag4');
      return a.live.jobs.find(j=>j.spec.id==='j-filesrv02').spec;
    });
    await el('#rpPane').filter({hasText:'FILE-SRV02'}).waitFor();
    const before=await job();
    const history=async()=>{await click('#rpPane .dp-tasks [data-label^="Application recovery tests"]');await el('#trialBegin').waitFor();};
    await history();await click('#trialBegin');
    await el('#trialDialog').filter({hasText:'choose Practice migration'}).waitFor();
    await click('#trialClose');
    await click('#rpPane .dp-tasks [data-label^="Practice migration"]');await room.waitFor();await start();
    assert(await el('#jobPracticeExamples').isHidden());assert(await el('#practiceLinks').isHidden());
    assert.match(await field('original').innerText(),/FILE-SRV02/);
    await field('desk').locator('[data-action="begin"]').click();
    await click('#jobPracticeClose');
    assert.deepEqual(await job(),before,'practice changed the console job');
    await history();assert.doesNotMatch(await el('#trialBody').innerText(),/Recent results/);await click('#trialClose');
  }
  async function native({page,el,click,api},method,problem){
    const sr=method==='storage',sql=method==='sql',next=()=>click('#nrpNext');
    const target=(sr?'file02':sql?'db02':'mail02')+'.example.com';
    const url='/api/repl/volsync?target=tg-native',plan=async()=>(await api(url)).plan;
    const label=expected=>page.waitForFunction(text=>{
      const b=document.querySelector('#nrpNext');
      return b.textContent===text&&!b.disabled&&document.querySelector('#nativeCopy').getAttribute('aria-busy')!=='true';
    },expected);
    const accept=async()=>{
      await el('#nrpConfirm').fill('wrong.example.com');await el('#nrpAccept').check();
      assert(await el('#nrpNext').isDisabled());
      await el('#nrpConfirm').fill(target);await next();
    };
    await click('.dp-tasks [data-label^="Native replication"]');
    if(problem==='preflight'){await label('Check again');await next();}
    await label('Pause job');await next();
    await page.waitForFunction(()=>document.querySelector('#nrpNext').textContent==='Check setup');
    assert((await plan()).paused);
    if(sr){
      assert.equal(await el('#nrpSourceLog').inputValue(),'L');
      assert.equal(await el('#nrpTargetLog').inputValue(),'K');
    }else{
      await click('.nrp-choice[data-method="'+method+'"]');
      if(sql)await el('#nrpGroup').fill('FinanceAG');
      await el('#nrpDatabase').fill(sql?'Finance':'Staff');
    }
    await next();
    if(problem==='requirements'){await el('#nrpMessage.error').waitFor();await next();}
    await accept();
    if(problem==='identity'){
      await label('Check again');assert(!(await plan()).native);
      await next();await label('Check setup');await next();await accept();
    }
    if(problem==='reply'){
      await label('Check again');assert.match(await el('#nrpBody').innerText(),/lost setup reply/i);
      const before=await plan();assert(before.native);
      await next();await label('Refresh');
      assert.equal((await plan()).native.plan.id,before.native.plan.id);
    }
    await label('Refresh');
    const held=await plan();assert(held.native);
    const readiness=async()=>(await api('/api/repl/state')).readiness[held.agent+'/'+held.job];
    assert.equal((await readiness()).decision,'blocked');
    assert((await api('/api/repl/monitor',{action:'save',agent:held.agent,job:held.job})).status>=400);
    assert((await api('/api/repl/agent',{action:'forget',id:held.agent})).status>=400);
    assert((await api('/api/repl/agent',{action:'uninstall',id:held.agent})).status>=400);
    assert((await api('/api/repl/job',{action:'resume',agent:held.agent,id:held.job})).status>=400);
    assert((await api(url,{action:'forget'})).status>=400);
    assert((await api('/api/repl/targets',{action:'remove',id:'tg-native'})).status>=400);
    await next();
    if(problem==='validation'){
      await el('#nrpBody .nrp-callout.warn').waitFor();await label('Refresh');await next();
    }
    const handoff=sr?'Review return to files':'Review handoff';
    await label(handoff);await next();
    if(problem==='rollback'){
      await label('Check again');assert((await plan()).native);await next();await label(handoff);await next();
    }
    await el('#nrpConfirm').waitFor();
    if(!sr)assert.match(await el('#nrpBody').innerText(),/Leave the healthy copy/);
    await accept();
    if(problem==='remount'){
      await label(handoff);assert((await plan()).native);
      assert.match(await el('#nrpBody').innerText(),/Cleanup incomplete/);await next();await accept();
    }
    await label('Done');
    const end=await plan();assert(end.paused&&!end.native);
    assert.equal(end.pairs[0].state,'done','Windows file comparison retained');
    if(sr){
      assert(end.pairs[1].resume&&!end.pairs[1].lastOk);
      assert.match(await el('#nrpBody').innerText(),/compare/i);
    }else assert.match(await el('#nrpBody').innerText(),/No copy was activated or removed/);
    await next();await el('#nativeCopy').waitFor({state:'hidden'});
    assert.equal((await readiness()).decision,sr?'blocked':'ready');
    if(sr&&problem==='remount'){
      assert((await api('/api/repl/job',{action:'resume',agent:held.agent,id:held.job})).ok);
      assert.equal((await plan()).pairs[1].state,'running');
      await page.waitForFunction(()=>window.__DEMO_INTERNAL__.REPL.targets.find(t=>t.id==='tg-native')
        .live.info.volSyncPlan.pairs[1].state==='done');
      assert.equal((await readiness()).decision,'ready');
      assert.equal((await plan()).pairs[0].lastOk,end.pairs[0].lastOk);
    }
  }
  async function permanent({page,el,click,api},failed){
    const url='/api/repl/boothere?target=tg-permanent';
    const action=async id=>{
      await click(id);await el('#migrateConfirmTick').check();await click('#migrateConfirmButton');
      await el('#migrateDialog').waitFor({state:'hidden'});
    };
    async function prepare(disk){
      await click('#bhPermOpen');await el('[data-bh-perm-disk]').waitFor();
      assert(await el('#bhPermStart').isDisabled());
      assert(await el('#bhPermDataList option[value="1"]').evaluate(o=>o.disabled&&o.textContent.includes('too small')),'small disk');
      // Reopening performs a fresh check. The previously formatted disk must disappear.
      if(disk==='3')await el('#bhPermDataList option[value="2"]').waitFor({state:'detached'});
      await el('[data-bh-perm-disk]').selectOption(disk);
      await el('#bhPermConfirmTick').check();await click('#bhPermStart');
      await page.waitForFunction(()=>document.querySelector('#bhWhy').textContent.includes('Permanent move prepared'));
      assert((await api(url,{action:'cleanup-permanent',confirm:'WEB01'})).status>=400);
    }
    await el('#bhPermOpen').waitFor();
    assert.equal(await el('#fvTargetSelect').inputValue(),'tg-permanent');
    assert.equal((await api('/api/repl/boothere')).runningFromVhd,false,'the local machine is separate');
    await prepare('2');
    if(failed){
      await action('#bhRestart');
      await page.waitForFunction(()=>document.querySelector('#bhWhy').textContent.includes('did not finish'));
      const v=await api(url);assert(v.runningFromVhd&&v.permanent.record.putBack);
    }
    await action('#bhPermUndo');
    await el('#bhPermUndo').waitFor({state:'hidden'});
    assert.equal((await api(url)).permanent.record.state,'undone');
    await prepare('3');await action('#bhRestart');
    await el('#bhPermCleanup').waitFor();
    assert.equal((await api(url)).oldFiles.length,2);
    assert(await el('#bhPermUndo').isHidden(),'no preparation Undo after physical boot');
    assert((await api(url,{action:'undo-permanent',confirm:'WEB01'})).status>=400);
    await action('#bhPermCleanup');
    await el('#bhPermCleanup').waitFor({state:'hidden'});
    assert.equal((await api(url)).oldFiles.length,0);
  }
  async function folders({page,el,click,api}){
    await click('#ffPane .dp-tasks [data-label^="Fail over"]');
    await click('#ffFoPreview');
    const tick=el('#ffFoConfirmTick');
    await tick.check();assert(await el('#ffFoGo').isEnabled());
    await el('#ffFoDown').check();
    assert(await el('#ffFoGo').isDisabled());
    await click('#ffFoPreview');await tick.waitFor();
    assert(!await tick.isChecked(),'offline choice needs another confirmation');
    assert.doesNotMatch(await el('#ffFoPlan').innerText(),/Last copy from FS01|Shut FS01 down/);
    await tick.check();await click('#ffFoGo');
    await click('#ffPane .dp-tasks [data-label^="Undo"]');
    await el('#migrateConfirmTick').check();await click('#migrateConfirmButton');
    await page.waitForSelector('tr[data-ff-state="insync"]');
    const j=(await api('/api/filejobs')).jobs[0];
    assert.equal(j.stepsKind,'undo');
    assert(!j.steps.some(s=>s.id==='shutdown'||s.id==='final'));
    const preview=async down=>(await api('/api/filejobs',{action:'failoverPreview',id:j.id,sourceDown:down})).preview;
    const old=await preview(false),expired=await preview(true);
    assert((await api('/api/filejobs',{action:'failover',id:j.id,hash:old.hash,confirm:old.confirm})).status>=400);
    const send=(p,name)=>api('/api/filejobs',{action:'failover',id:j.id,hash:p.hash,confirm:name});
    // Advance just the demo page. A global browser clock would also inject
    // its scripts into the intentionally script-free report frames.
    await page.evaluate(()=>{window._realNow=Date.now;Date.now=()=>window._realNow()+31*60000;});
    try{
      assert((await send(expired,expired.confirm)).status>=400,'expire the preview after 30 minutes');
    }finally{
      await page.evaluate(()=>{Date.now=window._realNow;delete window._realNow;});
    }
    const fresh=await preview(true),name='  '+fresh.confirm.toLowerCase()+' ';
    assert((await send(fresh,'WRONG')).status>=400);
    assert((await send(fresh,name)).ok,'accept the confirmed source name independent of case');
    assert((await send(fresh,name)).status>=400,'one use per preview');
    assert((await api('/api/filejobs',{action:'undo',id:j.id,confirm:name})).ok);
  }
  async function folderProblem({page,el,click,api},problem){
    const jobs='/api/filejobs';
    const current=async()=> (await api(jobs)).jobs[0];
    const undo=async()=>{
      await click('#ffPane .dp-tasks [data-label^="Undo"]');
      await el('#migrateConfirmTick').check();await click('#migrateConfirmButton');
    };
    await click('#ffPane .dp-tasks [data-label^="Fail over"]');
    await click('#ffFoPreview');
    await el('#ffFoConfirmTick').check();
    await click('#ffFoGo');
    const state=problem==='network'?'failoverfailed':'failedover';
    await el('tr[data-ff-state="'+state+'"]').waitFor();
    const first=await current();
    assert.equal(first.state,state);
    assert(first.undo);
    assert.equal(first.steps.find(s=>s.id==='shutdown').state,'done');
    assert.equal(first.steps.find(s=>s.id==='address').state,problem==='network'?'failed':'done');
    await undo();
    if(problem==='rollback'){
      await el('tr[data-ff-state="undofailed"]').waitFor();
      const partial=await current();
      assert(partial.undo);
      assert.equal(partial.steps.find(s=>s.id==='address').state,'failed');
      assert(!partial.steps.some(s=>s.id==='resume'));
      await undo();
    }
    await el('tr[data-ff-state="insync"]').waitFor();
    const back=await current();
    assert(!back.undo);assert.equal(back.stepsKind,'undo');
    assert.deepEqual(back.steps.map(s=>s.id),[problem==='network'?'unshare':'address','resume']);
    assert.match(back.steps.at(-1).message,/manually/);
    assert.equal(first.totalFiles,back.totalFiles);
    assert((await api(jobs,{action:'undo',id:back.id,confirm:'FS01'})).status>=400);
  }
  async function testVM({page,el,click,api}){
    const url='/api/repl/failover';
    await page.waitForFunction(()=>document.querySelector('#fvName').value==='SQL01-TEST'&&document.querySelector('#fvModeProd').disabled);
    assert(await el('#fvModeProd').isDisabled(),'production refused before cutover');
    await click('#fvStartButton');
    await el('#fvList [data-fv-end]').waitFor();
    const f=(await api(url)).failovers[0];
    assert.equal(f.mode,'test');
    // Complete a second synthetic job to test ownership across two holds.
    const disks=await page.evaluate(()=>{
      const j=window.__DEMO_INTERNAL__.REPL.agents[1].live.jobs[0];
      j.status.state='paused';j.status.rounds=1;j.status.initialCopyAt=j.status.recoveryPoint=new Date().toISOString();
      return j.status.disks.map(d=>d.target);
    });
    const extra=await api(url,{action:'start',confirm:'VM2',request:{mode:'test',name:'VM2',copies:disks}});
    assert.equal(extra.status,200);
    await click('#fvList [data-fv-end="'+f.id+'"]');
    await el('#migrateConfirmTick').check();await click('#migrateConfirmButton');
    await el('#fvList [data-fv-end="'+f.id+'"]').waitFor({state:'hidden'});
    const state=await api(url);
    assert.equal(state.failovers.length,1);
    assert(state.copies.filter(d=>disks.includes(d.name)).every(d=>d.held));
    const end=await api(url,{action:'end',confirm:'VM2',id:extra.failover.id});
    assert.equal(end.status,200);
    assert.equal(await page.evaluate(()=>window.__DEMO_INTERNAL__.REPL.agents[1].live.jobs[0].status.state),'paused');
  }
  async function windows({page,el,click,confirm,api},rehearse){
    const row='#rpAgents tr[data-rp-row="ag4|j-filesrv02"]';
    const button=el(row+' button:has-text("Cut over")');
    await button.waitFor();
    await page.waitForFunction(()=>document.querySelector('#rpPane').innerText.includes('FILE-SRV02'));
    const records=()=>page.evaluate(()=>window.__DEMO_INTERNAL__.S.vmware.rollback.records.length);
    const n=await records();
    await button.click();
    if(rehearse){
      await click('.rp-rehearse summary');await el('#rpCutRehearse').check();
    }else await el('#rpCutRestart').check();
    await el('#rpCutoverTypedTick').check();await click('#rpCutover');
    if(rehearse){
      await confirm();
      await page.waitForFunction(()=>/Rehearsal complete/.test(window.__DEMO_INTERNAL__.REPL.agents[3].live.jobs[0].status.message));
      const st=await page.evaluate(()=>window.__DEMO_INTERNAL__.REPL.agents[3].live.jobs[0].status);
      assert.equal(st.state,'paused');assert(!st.cutoverDone);assert(!st.rehearsing);
      assert.match(st.message,/Source services were restored/);
      assert.equal(n,await records());
      return;
    }
    await el('#rpcoClose').waitFor({timeout:30000});
    await click('#rpcoClose');
    assert.equal(await records(),n,'A Windows move is not a VM rollback record');
    const vol=await api('/api/repl/volsync?target=tg-hv01');
    assert(vol.cutover.done&&vol.cutover.steps.every(s=>s.state==='done'));
    const buttonBack=el('#rpPane .dp-tasks [data-label^="Roll back the move"]');
    if(!await buttonBack.isVisible()){
      const more=el('#rpPane .dp-tasks details.dp-task-more:not([open])>summary');
      if(await more.isVisible())await more.click();
    }
    await buttonBack.click();
    await el('#lmLeave').waitFor();
    assert(await el('#lmLeave').isDisabled());
    await el('#lmWrites').selectOption('saved');
    for(const key of ['lmLeave','lmPower','lmRollback']){
      const b=el('#'+key);await b.waitFor();
      if(key!=='lmLeave'){
        assert(await b.isDisabled(),'review isolation before '+key);
        await el('#lmIsolated').check();
      }
      await b.click();await confirm();
    }
    await page.waitForFunction(()=>document.querySelector('#lmSteps').innerText.includes('W3SVC running'));
    assert.match(await el('#lmSteps').innerText(),/Paused/);
  }
  async function interruptedWindows({page,el,click,api}){
    const job=()=>page.evaluate(()=>window.__DEMO_INTERNAL__.REPL.agents[3].live.jobs[0].status);
    const vol=()=>api('/api/repl/volsync?target=tg-hv01');
    const before=await job();
    await click('#rpAgents tr[data-rp-row="ag4|j-filesrv02"] button:has-text("Cut over")');
    await el('#rpCutRestart').check();await el('#rpCutoverTypedTick').check();await click('#rpCutover');
    await page.waitForFunction(()=>/Final copy failed/.test(window.__DEMO_INTERNAL__.REPL.agents[3].live.jobs[0].status.message));
    const stopped=await job(),cv=(await vol()).cutover;
    assert.equal(stopped.state,'paused');assert(!stopped.cutoverDone);
    assert.equal(stopped.recoveryPoint,before.recoveryPoint);
    assert.equal(stopped.rounds,before.rounds);assert(!cv.running&&!cv.done);
    assert.deepEqual(cv.steps.map(p=>p.id),['stop','final','restore']);
    assert.equal(cv.steps[1].state,'failed');
    assert.match(cv.steps[2].detail,/W3SVC running/);
    await el('#rpLiveSteps [data-lc-step="restore"]').waitFor();
    assert.match(await el('#rpLiveSteps').innerText(),/Source services restored/);
    // Re-read the changed job before confirming the next cutover.
    const review=(await api('/api/repl/state')).readiness['ag4/j-filesrv02'];
    assert.equal(review.decision,'ready');
    await click('#rpPane .dp-tasks [data-label^="Cut over"]');
    await el('#rpCutRestart').check();await el('#rpCutoverTypedTick').check();await click('#rpCutover');
    await page.waitForFunction(()=>!!window.__DEMO_INTERNAL__.REPL.agents[3].live.jobs[0].status.cutoverDone,null,{timeout:22000});
    const finished=await vol();
    assert(finished.cutover.done&&finished.cutover.steps.every(s=>s.state==='done'));
  }
  async function windowsControls({page,api}){
    const job='/api/repl/job',vol='/api/repl/volsync?target=tg-hv01';
    const body={id:'j-filesrv02',agent:'ag4',target:'tg-hv01',typed:'FILE-SRV02 to HV01'};
    const action=(action,more)=>api(job,{...body,action,...more});
    const readiness=async()=> (await api('/api/repl/state')).readiness['ag4/j-filesrv02'];
    const get=()=>page.evaluate(()=>window.__DEMO_INTERNAL__.REPL.agents[3].live.jobs[0].status);
    const before=await get(),review=await readiness();
    assert.equal(review.decision,'ready');
    assert.equal((await api(vol,{action:'sync',letters:['D']})).status,200);
    assert.equal((await readiness()).decision,'blocked');
    assert((await action('rehearse',{reviewed:review.revision})).status>=400);
    assert.equal((await api(vol,{action:'stop'})).status,200);
    await page.waitForTimeout(5200); // Outlive the stopped copy's five-second timer.
    assert.equal((await get()).rounds,before.rounds,'stopped pass did not complete in the background');
    assert.equal((await readiness()).decision,'blocked');
    assert.equal((await api(vol,{action:'sync',letters:['D']})).status,200);
    await page.waitForFunction(n=>window.__DEMO_INTERNAL__.REPL.agents[3].live.jobs[0].status.rounds>n,before.rounds);
    const fresh=await readiness();
    assert.equal(fresh.decision,'ready');assert.notEqual(fresh.revision,review.revision);
    assert((await action('cutover',{reviewed:review.revision})).status>=400,'old approval blocked');
    const at=new Date(Date.now()+1200).toISOString();
    assert.equal((await action('schedule',{at})).status,200);
    await page.waitForFunction(()=>!!window.__DEMO_INTERNAL__.REPL.agents[3].live.jobs[0]._cut);
    assert((await api(vol,{action:'sync'})).status>=400,'cannot change drives during cutover');
    assert.equal((await action('cancel-cutover')).status,200);
    const canceled=await get();
    assert.equal(canceled.state,'paused');assert.match(canceled.message,/Services are restored/);
    assert(!canceled.cutoverDone);assert(!(await api(vol)).cutover);
    // A mixed job needs its disk recovery point and all selected file mappings.
    assert.equal((await api(vol,{action:'system',method:'vhdx'})).status,200);
    assert.equal((await readiness()).decision,'blocked');
    await page.evaluate(()=>{
      const j=window.__DEMO_INTERNAL__.REPL.agents[3].live.jobs[0];
      j.spec.filesOnly=false;
      const system={source:'0',target:'FILE-SRV02-disk0.vhdx',size:250*1073741824};
      j.spec.disks=[system];j.status.disks=[{...system,done:64000,passes:1}];
    });
    assert.equal((await readiness()).decision,'ready');
    await page.evaluate(()=>window.__DEMO_INTERNAL__.REPL.agents[3].live.jobs[0].status.rounds=0);
    assert.equal((await readiness()).decision,'blocked');
  }
  async function outage({page,el,click,api},mode){
    const m='/api/repl/monitor';
    if(mode==='one-click'||mode==='automatic'){
      const button=el('#rpPane .dp-tasks [data-label^="Fail over now"]');
      await button.waitFor();
      assert.equal((await api('/api/repl/failover')).failovers.length,0);
      const early=await api(m,{agent:'ag1',job:'j-sql01',action:'failover',confirm:'SQL01 to HV01'});
      assert(early.status>=400,'Failover started without isolation');
      await button.click();await click('#cfmDialogGo');
      await el('#migrateConfirmTick').check();await click('#migrateConfirmButton');
    }
    if(mode==='alert-only'||mode==='unwatched'){
      await page.waitForFunction(()=>{
        const d=window.__DEMO_INTERNAL__;
        return d.practice.completed(d.REPL.agents[0].live.jobs[0]._outage);
      });
      const v=(await api(m)).monitors['ag1|j-sql01'];
      assert.equal(v.status.state,mode==='alert-only'?'down':'off');
      assert(!v.canFailNow);
      assert.equal((await api('/api/repl/failover')).failovers.length,0);
      return;
    }
    if(['witness','agent','point'].includes(mode)){
      await page.waitForFunction(()=>window.__DEMO_INTERNAL__.REPL.agents[0].live.jobs[0]._outage.failed);
      const v=(await api(m)).monitors['ag1|j-sql01'];
      assert.equal(v.status.state,mode==='witness'?'cutoff':mode==='agent'?'agentonly':'failfailed');
      assert(!v.canFailNow);
      const denied=await api(m,{agent:'ag1',job:'j-sql01',action:'failover',confirm:'SQL01 to HV01'});
      assert(denied.status>=400);
      assert.equal((await api('/api/repl/failover')).failovers.length,0);
      return;
    }
    await page.waitForFunction(()=>document.querySelector('#rmSummary').textContent.includes('original returned'),null,{timeout:25000});
    const active=await api('/api/repl/failover');
    assert.equal(active.failovers.length,1);
    assert.equal(active.failovers[0].mode,'production');
    const record=await page.evaluate(()=>window.__DEMO_INTERNAL__.S.vmware.rollback.records[0]);
    assert.equal(record.source.kind,'agent');
    assert(record.planned.every(s=>s.key!=='network'&&s.key!=='name'));
    const job=await page.evaluate(()=>window.__DEMO_INTERNAL__.REPL.agents[0].live.jobs[0].status);
    assert.equal(job.state,'paused');
    if(mode==='automatic'){
      await click('#migrationNav [data-tool=rollback]');
      await click('[data-rb-open="'+record.id+'"]');
      await el('#rbStart').check();await el('#rbConfirmTick').check();await click('#rbDialogGo');
      await page.waitForFunction(()=>window.__DEMO_INTERNAL__.S.vmware.rollback.records[0].state==='done');
      assert.equal((await api('/api/repl/failover')).failovers.length,0);
      const restored=await page.evaluate(()=>window.__DEMO_INTERNAL__.REPL.agents[0].live.jobs[0].status);
      assert(!restored.cutoverDone);assert.equal(restored.state,'paused');
    }
  }
  const tasks=[
    ['from-sql',async({click,el})=>{
      await click('#tabButtonMigration');
      if(!await el('#migrationNav [data-tool="sqlmove"]').isVisible())await click('#migMoreTools summary');
      await click('#migrationNav [data-tool="sqlmove"]');
      await click('#practiceNav');
      const mode=()=>el('#jobPracticeChoice').inputValue();
      assert.equal(await mode(),'sql-log');
      await click('#jobPracticeClose');
      await click('#migrationNav [data-tool="shares"]');await click('#practiceOpen');
      assert(['shares','folders'].includes(await mode()),'Opening a fresh practice session should match the current tool.');
    }],
    ['cutover&mode=windows-journal&exercise=back',rollback],
    ['cutover&mode=windows-journal&exercise=sync',lockedFile],
    ['cutover&matrix=all',matrix],['windows-cutover&practice=job',practiceJob],
    ['cutover&mode=windows-files&scenario=final',simulator],['folder-failover',folders],['test-copy',testVM],
    ['folder-failover&scenario=network',ctx=>folderProblem(ctx,'network')],
    ['folder-failover&scenario=rollback',ctx=>folderProblem(ctx,'rollback')],
    ['permanent',ctx=>permanent(ctx,false)],['permanent&scenario=offlineCopy',ctx=>permanent(ctx,true)],
    ['windows-cutover',ctx=>windows(ctx,false)],['windows-cutover&rehearse=1',ctx=>windows(ctx,true)],
    ['windows-cutover&scenario=final',interruptedWindows],['windows-cutover&controls=1',windowsControls],
    ['outage&mode=automatic&scenario=point',ctx=>outage(ctx,'point')],
    ['outage&mode=unwatched',ctx=>outage(ctx,'unwatched')],['outage&mode=alert-only',ctx=>outage(ctx,'alert-only')],
    ['outage&mode=one-click',ctx=>outage(ctx,'one-click')],['outage&mode=automatic',ctx=>outage(ctx,'automatic')],
    ['outage&mode=automatic&scenario=witness',ctx=>outage(ctx,'witness')],['outage&mode=automatic&scenario=agent',ctx=>outage(ctx,'agent')]
  ];
  // The guide's links must open the promised exercise with its actual fault
  // selected. The console model accepts more names than the guided controls.
  if(process.argv.includes('--all')){
    const booked=new Set(tasks.map(([name])=>name));
    for(const [,query] of fs.readFileSync(path.join(demo,'../USER_GUIDE.md'),'utf8').matchAll(/\/demo\/\?example=(cutover&mode=[^\s)"]+)/g)){
      if(booked.has(query))continue;
      booked.add(query);
      tasks.push([query,async ctx=>{
        const {start,mode,action,field}=practice(ctx);
        const q=new URLSearchParams('example='+query);
        await start();assert.equal(await mode(),q.get('mode'),query);
        if(q.has('scenario'))assert.equal(await field('problem').inputValue(),q.get('scenario'),query);
        if(q.has('exercise'))assert.equal(await action('exercise-'+q.get('exercise')).getAttribute('aria-pressed'),'true',query);
      }]);
    }
  }
  for(const method of ['storage','sql','exchange']){
    const cases=['normal','reply'];
    if(process.argv.includes('--all'))cases.push('preflight','requirements','identity','validation','rollback');
    if(process.argv.includes('--all')&&method==='storage')cases.push('remount');
    for(const problem of cases){
      tasks.push(['native-replication&mode=native-'+method+'&scenario='+problem,ctx=>native(ctx,method,problem)]);
    }
  }
  // Clicking these links selects an application tool without starting work.
  const tools={
    vmware:['movevms','Vmware'],remote:['movevms','Vmware'],rolling:['plan','Vmware'],waves:['servers','Plans'],
    manual:['diskcopy','Vmware'],production:['failover','Vmware'],linux:['replicate','Replication'],
    'windows-mixed':['replicate','Replication'],folders:['shares','Files'],shares:['shares','Migrate'],
    roles:['restore','Restore','restoreFromLive'],restore:['restore','Restore','restoreFromPackage'],
    dc:['dcmove','Dc'],'sql-log':['sqlmove','Sql'],convert:['convert','Convert']
  };
  if(process.argv.includes('--all'))for(const [mode,[tool,pane,radio]] of Object.entries(tools)){
    tasks.push(['tool&mode='+mode,async({el,click})=>{
      await el('#tab'+pane+'.active').waitFor();
      assert.equal(await el('#migrationNav [aria-pressed=true]').getAttribute('data-tool'),tool);
      if(radio)assert(await el('#'+radio).isChecked());
      await click('#practiceOpen');
      assert.equal(await el('#jobPractice[open] #jobPracticeChoice').inputValue(),mode);
    }]);
  }
  try{
    const queue=tasks.filter(([example])=>!process.env.SIMM_CHECK||example.includes(process.env.SIMM_CHECK));
    assert(queue.length,'No matching examples');
    await Promise.all([0,1,2].map(async()=>{
      while(queue.length){
        const [example,exercise]=queue.shift();
        try{await run(example,exercise);}catch(e){failures.push(e.stack||e.message);}
      }
    }));
    assert.deepEqual(failures,[]);
  }finally{await browser.close();}
}
if(process.argv.includes('--browser')){
  exerciseBrowser().catch(e=>{console.error(e);process.exitCode=1;});
}
