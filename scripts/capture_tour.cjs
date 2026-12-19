'use strict';
// Captures every screenshot of the feature tour (docs/tour) from the browser
// demo (docs/demo: the real interface with its simulated backend and
// fictional data) and records, for each shot, the screen it really shows and
// where each numbered pin's control sits. scripts/check_tour.py compares that
// record with the tour's steps, so a step can never show another screen.
//
//   python scripts/build_demo.py        # first, so the demo is the current interface
//   node scripts/capture_tour.cjs       # rewrite docs/tour/shots/*.png and docs/tour/shots.js
//   node scripts/capture_tour.cjs name  # only the named shots
//   node scripts/capture_tour.cjs --check
//        # capture again without writing; fail when a screen changed, a pin's
//        # control is gone or hidden, or a pin moved (the shots are stale)
const {chromium}=require('playwright');
const http=require('http'),fs=require('fs'),path=require('path'),crypto=require('crypto');
const ROOT=path.resolve(__dirname,'..'),DOCS=path.join(ROOT,'docs'),TOUR=path.join(DOCS,'tour'),SHOTS=path.join(TOUR,'shots');
const W=1440,H=900,MOVE_LIMIT=6;// percent of the image a pin may move before --check reports it (a warning: fonts differ between computers, so the same layout can wrap differently in CI)

function readSteps(){const t=fs.readFileSync(path.join(TOUR,'steps.js'),'utf8');return JSON.parse(t.slice(t.indexOf('=')+1).trim().replace(/;\s*$/,''));}
function readRecord(){try{const t=fs.readFileSync(path.join(TOUR,'shots.js'),'utf8');return JSON.parse(t.slice(t.indexOf('=')+1).trim().replace(/;\s*$/,''));}catch(e){return null;}}
function appVersion(){return /appVersion\s*=\s*"([^"]+)"/.exec(fs.readFileSync(path.join(ROOT,'src','app','main.go'),'utf8'))[1];}

function serve(){return new Promise(res=>{const types={'.html':'text/html','.js':'text/javascript','.css':'text/css','.png':'image/png','.svg':'image/svg+xml','.ico':'image/x-icon','.json':'application/json'};
 const s=http.createServer((q,r)=>{let p=decodeURIComponent(q.url.split('?')[0]);const f=path.join(DOCS,path.normalize(p).replace(/^([/\\])+/,''));
  if(!f.startsWith(DOCS)||!fs.existsSync(f)||fs.statSync(f).isDirectory()){r.writeHead(404);r.end();return;}
  r.writeHead(200,{'Content-Type':types[path.extname(f)]||'application/octet-stream'});fs.createReadStream(f).pipe(r);});
 s.listen(0,'127.0.0.1',()=>res(s));});}

// ---------- helpers used by the recipes ----------
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
async function tool(p,id){
 const disc=['server','environment','hosts','others','directory','collection'];
 if(id==='compare'){await p.keyboard.press('Alt+3');await p.locator('#repSubtabs [data-rep-view="compare"]').click();await sleep(900);return;}
 await p.keyboard.press(disc.includes(id)?'Alt+1':'Alt+2');
 if(id==='server'||id==='others'||id==='collection'){await p.locator('#discoveryNav [data-tool="server"]').click();await p.locator('.tool-pane.active [data-srv-mode="'+id+'"]').click();}
 else if(id==='servers'){await p.locator('#migrationNav [data-tool="servers"]').click();}
 // Plan settings and History open as a drawer from the Plans toolbar (rule 324).
 else if(id==='plans'||id==='history'){await p.locator('#migrationNav [data-tool="servers"]').click();await p.evaluate(i=>{const b=document.querySelector('#asToolbar [data-sd-drawer="'+i+'"]');b.classList.remove('sd-no-plans');b.click();},id);await p.waitForSelector('#'+(id==='plans'?'tabPlans':'tabHistory')+'.sd-pane-drawer');}
 else if(id==='shares'||id==='files'){await p.evaluate(()=>document.querySelector('#migrationNav [data-tool="shares"]').click());await p.locator('.tool-pane.active [data-fs-mode="'+id+'"]').click();}
 // Tools no longer listed in the left bar open the way Ctrl+K, New migration and Tasks do.
 else if(!disc.includes(id)&&await p.locator('#migMoreTools [data-tool="'+id+'"]').count()){await p.evaluate(t=>document.querySelector('#migMoreTools [data-tool="'+t+'"]').click(),id);}
 else{await p.locator((disc.includes(id)?'#discoveryNav':'#migrationNav')+' [data-tool="'+id+'"]').click();}
 await sleep(900);
}
async function tab(p,n){await p.keyboard.press('Alt+'+n);await sleep(700);}
async function click(p,sel){await p.locator(sel).first().click();await sleep(700);}
async function openVm(p,id){await p.locator('#vmInvTree li[data-inv-id="vm:'+id+'"] > .vm-inv-row').click();await sleep(700);}
// Calls the demo backend the same way the page does.
async function api(p,url,data){return p.evaluate(([u,d])=>new Promise(r=>{var x=new XMLHttpRequest();x.open(d?'POST':'GET',u);x.setRequestHeader('Content-Type','application/json');x.onload=()=>r(x.responseText);x.send(d?JSON.stringify(d):null);}),[url,data]);}
// Pauses the demo's migration plan, so steps that wait for its copies (restore, conversion, file shares) are open.
async function quiet(p){const ids=await p.evaluate(()=>window.__DEMO_INTERNAL__.PLANS.map(x=>x.id));for(const id of ids){await api(p,'/api/plans',{action:'pause',id});}await sleep(2200);}
async function scrollTo(p,sel,top){await p.evaluate(([s,t])=>{var e=document.querySelector(s);if(e){e.scrollIntoView({block:t?'start':'center'});}},[sel,!!top]);await sleep(500);}
async function openTree(p,label){await p.locator('#vmInvTree li.vm-inv-item > .vm-inv-row').filter({has:p.locator('.vm-inv-label',{hasText:new RegExp('^'+label.replace(/[.*+?^${}()|[\]\\]/g,'\\$&')+'$')})}).first().click();await sleep(700);}
// Runs inside the page: the screen as the tour names it, from the active tab and tool.
function appScreen(){
 // An open dialog is the screen: Help → Settings, Help → About and updates, VM consoles, Roll back NAME.
 var d=[].filter.call(document.querySelectorAll('dialog[open]'),function(x){return x.getBoundingClientRect().width>0;}).pop();
 if(d){var lab=document.getElementById(d.getAttribute('aria-labelledby')||'');var title=lab?lab.textContent.trim().replace(/\s+/g,' '):'';
  return (d.id==='settingsDialog'||d.id==='aboutDialog'?'Help → ':'')+title;}
 var t=document.querySelector('.tab-button.active');if(!t){return '';}
 var name=t.firstChild.textContent.trim(),tabId=t.getAttribute('data-tab');
 var cur=document.getElementById(tabId+'Current');var tool=cur&&cur.querySelector('strong');
 return name+(tool&&tool.textContent.trim()?' → '+tool.textContent.trim():'');
}

// ---------- recipes: how to reach each shot ----------
// A pin's selector is CSS, or "css@@text" for the match containing that text.
// go(page) leaves the page on the screen; sub (optional) is a selector whose
// text is added to the recorded screen, for a sub-screen such as a step or tab.
const R={};
// Use the simulated provider in the demo. No real mailbox or provider page is involved.
R['alert-sender']={focus:'#alMailSetup',trim:true,go:async p=>{
 await click(p,'#alertsBell');
 await p.locator('[data-al-add="smtp"]').click();
 await p.fill('#alMailAddress','alerts@example.com');
 await p.selectOption('#alMailService','google');
 await p.fill('#alMailName','Operations');
}};
R['alert-delivery']={focus:'#alMailSetup',trim:true,go:async p=>{
 await R['alert-sender'].go(p);
 await click(p,'#alMailNext');
 await p.fill('#alMailTo','operations@example.com, oncall@example.com');
 await click(p,'#alMailSave');
 await click(p,'#alMailSignIn');
 await p.locator('#alMailTest').waitFor({state:'visible'});
 await p.selectOption('#alMailTestTo','oncall@example.com');
 await click(p,'#alMailTest');
 await p.locator('#alMailEnable').waitFor({state:'visible'});
 const alerts=JSON.parse(await api(p,'/api/alerts')).alerts;
 const channel=alerts.settings.channels.find(c=>c.name==='Operations');
 const notice=await p.locator('#demoToast').textContent();
 if(!channel||channel.enabled||channel.oauthUser!=='alerts@example.com'||
    !notice.includes('oncall@example.com')||notice.includes('operations@example.com')){
  throw Error('Expected the new sender to stay off after testing only the second recipient.');
 }
 await p.locator('#alMailFields .vm-check input').first().check();
}};
R['this-server']={go:async p=>{await tool(p,'server');}};
R['server-report']={doc:'demo/report.html',screen:'Server report (HTML, also Word and text)',go:async p=>{}};
R['restore-package']={go:async p=>{await tool(p,'restore');await quiet(p);await click(p,'#restoreUseLatest');await sleep(2500);
 for(const t of ['IIS sites, bindings and app pools','Website files with their permissions','File shares and permissions']){await p.locator('#restoreCats label').filter({hasText:t}).locator('input').first().check();await sleep(400);}}};
R['restore-live']={go:async p=>{await tool(p,'restore');await quiet(p);await click(p,'#restoreFromLive');await p.fill('#rlOld','web01.example.com');await click(p,'#rlLook');await sleep(4500);
 for(const t of ['IIS sites, bindings and app pools','Website files with their permissions','Certificates with private keys']){await p.locator('#restoreCats label').filter({hasText:t}).locator('input').first().check();await sleep(400);}}};
R['vmware-host']={go:async p=>{await tool(p,'environment');await openTree(p,'esx01.example.com');}};
R['vmware-vm']={go:async p=>{await tool(p,'environment');await openTree(p,'APP01');}};
R['vmware-utilization']={go:async p=>{await tool(p,'environment');await p.locator('#vmObjTab-utilization').click();await sleep(5000);await scrollTo(p,'#vmInv',true);}};
R['hyperv-utilization']={go:async p=>{await tool(p,'environment');await p.evaluate(()=>{var h=document.querySelector('#vmHvRead'),t=document.querySelector('#vmConnTabs [data-conn-add="hyperv"]');if(h&&!h.offsetParent&&t){t.click();}});await sleep(400);
 await p.fill('#vmHvHost','hv02.example.com');await click(p,'#vmHvRead');await sleep(6500);await p.locator('#vmObjTab-utilization').click();await sleep(11500);await scrollTo(p,'#vmConnTabs',true);}};
R['vmware-readiness']={go:async p=>{await tool(p,'environment');await p.locator('#vmObjTabs').getByText(/^VMs/).first().click();await sleep(900);await scrollTo(p,'#vmCountsTitle',true);}};
R['vmware-report']={doc:'demo/files/VMware-Readiness-Report.html',screen:'Readiness report (HTML, also Word and PDF)',go:async p=>{}};
R['new-migration']={go:async p=>{await tool(p,'wizard');await p.locator('[data-nw-source="vms"]').click();await sleep(1000);
 for(const n of ['APP02','BR-APP01']){await p.locator('#nwVmList tr').filter({hasText:n}).locator('input[type=checkbox]').first().check();await sleep(300);}}};
R['new-migration-where']={go:async p=>{await R['new-migration'].go(p);await click(p,'#nwNext');await sleep(1000);await click(p,'[data-nw-target="here"]');await sleep(1200);}};
R['new-migration-how']={go:async p=>{await R['new-migration-where'].go(p);await click(p,'#nwNext');await sleep(1500);await scrollTo(p,'#nwMarkSource');}};
R['new-migration-review']={go:async p=>{await R['new-migration-how'].go(p);await click(p,'#nwNext');await sleep(1500);await click(p,'#nwNext');await sleep(2000);}};
R['new-migration-status']={go:async p=>{await R['new-migration-review'].go(p);await p.locator('#nwConfirmTick').check();await sleep(400);await click(p,'#nwNext');await sleep(6000);}};
R['migration-plans']={go:async p=>{await tool(p,'plans');}};
R['plan-rolling']={go:async p=>{await tool(p,'plan');await p.locator('#vmScenarios input[type=radio]').nth(1).check();await sleep(1500);await scrollTo(p,'#vmCapacityTitle',true);}};
R['recorded-hosts']={go:async p=>{await tool(p,'hosts');await sleep(1200);await click(p,'#haTiles [data-ha-filter="removed"]');await click(p,'#haBody [data-ha-open]');await sleep(800);}};
R['directory']={go:async p=>{await tool(p,'directory');await sleep(1200);await click(p,'#dxBody tr[data-dx-row]');await sleep(600);}};
R['hvbuild']={go:async p=>{await quiet(p);await tool(p,'hvbuild');if(await p.locator('#hbModeNew').getAttribute('aria-pressed')!=='true'){await p.locator('#hbModeNew').click();}if(await p.locator('#hbUseVmware').isChecked()){await p.locator('#hbUseVmware').uncheck();}await p.locator('#hbBlank').scrollIntoViewIfNeeded();}};
R['move-vms']={go:async p=>{await tool(p,'movevms');await openTree(p,'APP02');await p.locator('#vmObjTabs').getByText(/^Move/).first().click();await sleep(1200);await scrollTo(p,'.vm-prepare',true);await p.evaluate(()=>window.scrollBy(0,-120));await p.evaluate(()=>{var b=document.querySelector('.vm-prepare');var s=b;while(s&&s.scrollHeight<=s.clientHeight+2){s=s.parentElement;}if(s){s.scrollTop-=140;}});await sleep(500);}};
R['sql']={go:async p=>{await tool(p,'sqlmove');}};
R['dc']={go:async p=>{await tool(p,'dcmove');}};
R['all-servers']={go:async p=>{await tool(p,'servers');}};
// Keep the opaque sandbox. Playwright locates the actual controls in the
// practice frame and returns pin positions in parent viewport coordinates.
const practiceFrame=p=>p.frameLocator('#jobPracticeSlot iframe');
function practiceControls(p){
 const f=practiceFrame(p);
 return {f,act:id=>f.locator('[data-action="'+id+'"]').click(),
   pick:(id,value)=>f.locator('#'+id).selectOption(value),tick:id=>f.locator('#'+id).check()};
}
const afterSwitch={query:'?example=cutover&mode=windows-journal&exercise=back',focus:'#jobPractice'};
R.simulator={...afterSwitch,practiceTitle:'#guide h2',go:async p=>{
 await practiceFrame(p).locator('#desk[data-view="inUse"]').waitFor();
}};
R['simulator-missing']={...afterSwitch,practiceTitle:'#detailTitle',go:async p=>{
 const {f,act}=practiceControls(p);
 await act('return');await act('what-if');await act('try-client');
 await f.locator('#queryResult').filter({hasText:'Order #102 missing'}).waitFor();
}};
R['simulator-restored']={...afterSwitch,practiceTitle:'#detailTitle',go:async p=>{
 const {f,act,pick,tick}=practiceControls(p);
 await act('return');await act('preserve');await pick('writes','saved');await act('switch-back');
 await act('approve-action');await act('check-back');await tick('isolated');await act('power-old');
 await act('approve-action');await act('reconcile');await act('restore');await act('approve-action');
 await pick('backTo','old');await act('verify-rollback');await act('try-client');
 await f.locator('#queryResult').filter({hasText:'Order #102 found'}).waitFor();
}};
R['simulator-recovery']={query:'?example=cutover&mode=windows-files&scenario=final',focus:'#jobPractice',practiceTitle:'#desk h3',go:async p=>{
 const {f,act,pick,tick}=practiceControls(p);
 await act('begin');await act('route-live');await pick('source','old');await pick('target','new');
 await act('create');await pick('system-method','files');await act('save-map');await pick('intent','copy');
 await act('start-job');await act('sync');await act('edit');await act('sync');await act('open-change');
 await act('settings-open');await tick('ackServices');await act('settings-save');await act('open-cut');
 await tick('confirm');await act('cut');await act('check-final');
 await f.locator('#desk[data-view="failure"]').waitFor();
}};
R['disk-calculator']={focus:'#dsDialog',go:async p=>{
 await click(p,'#helpMenuButton');await click(p,'#mbDiskSize');
 await p.locator('#dsNumber').filter({hasText:/^646$/}).waitFor();
}};
R['disk-calculator-reverse']={focus:'#dsDialog',go:async p=>{
 await R['disk-calculator'].go(p);await click(p,'[data-ds-mode="plat"]');
 await p.locator('#dsDialog [data-ds="value"]').fill('550');await click(p,'#dsCompareToggle');
 await p.locator('#dsRows .ds-pick').filter({hasText:'511.1 GiB'}).waitFor();
}};
R['disk-calculator-live']={focus:'#dsDialog',go:async p=>{
 await R['disk-calculator'].go(p);await click(p,'[data-ds-mode="move"]');
 await p.locator('#dsDialog [data-ds="used"]').fill('396');await click(p,'#dsDetailsToggle');
 await p.locator('#dsDetails').filter({hasText:'514 GiB'}).waitFor();
}};
R['extend-drive']={go:async p=>{
 await click(p,'#helpMenuButton');await click(p,'#mbGrow');
 await p.locator('#growLayout:not(.hidden)').waitFor();
 await p.locator('#growTarget').selectOption('tg-app03');
 await p.locator('#growLayout').filter({hasText:'APP03-NEW'}).waitFor();
 await p.locator('#growSize').fill('750');await p.locator('#growServer').selectOption('hc3.example.com');
 await click(p,'#growMatch');await p.locator('#growScaleNote .grow-link:not(.blocked)').filter({hasText:'virtual disk serial number'}).waitFor();
}};
R['extend-drive-existing']={go:async p=>{
 await R['extend-drive'].go(p);
 await p.locator('#growLetter').selectOption('X');
 await p.locator('#growScaleNote .grow-link').filter({hasText:'401 KiB'}).waitFor();
 await click(p,'#growRead');await p.locator('#growScaleNote .grow-link').filter({hasText:'401 KiB'}).waitFor();
 await click(p,'#growFree');await click(p,'#growScaleNote summary');
 await p.locator('#growScaleNote .grow-detail[open]').waitFor();
}};
R['extend-drive-aligned']={query:'?example=extend-drive&view=aligned',focus:'#growDialog',go:async p=>{
 await p.waitForFunction(()=>document.querySelector('#growServer').value==='hc3.example.com');
 await click(p,'#growMatch');
 await p.locator('#growScaleNote .grow-link').filter({hasText:'401 KiB'}).waitFor();
 await click(p,'#growRead');await click(p,'#growFree');
 await p.locator('#growScaleNote .grow-link').filter({hasText:'401 KiB'}).waitFor();
 if(await p.locator('#growSize').inputValue()!=='601.145')throw Error('Expected the aligned MBR example.');
}};
R['extend-drive-review']={go:async p=>{
 await quiet(p);
 await R['extend-drive'].go(p);await click(p,'#growReview');await p.locator('#growBackup').waitFor();
}};
R['replicate']={go:async p=>{await tool(p,'replicate');await sleep(300);}};
R['reconnect-windows']={query:'?example=reconnect',go:async p=>{
 await tool(p,'replicate');
 await click(p,'#rpAgents tr[data-rp-row="ag4|j-filesrv02"] td:first-child');
 await p.locator('#rpReconnect').waitFor();
 await p.locator('#rpReconnect').scrollIntoViewIfNeeded();
}};
// Use the visible Tasks buttons on the selected demo job, including collapsed groups.
async function migrationTask(p,row,action){
 await p.locator('#rpAgents tr[aria-selected=true][data-rp-row="'+row+'"]').waitFor();
 const [pane,label]=await p.locator('#'+action).evaluate(el=>[el.closest('.dp-pane')?.id||'tabReplicate',(el.getAttribute('data-label')||el.textContent).trim()]);
 const tasks=p.locator('#'+pane+' .dp-tasks'),b=tasks.locator('[data-label="'+label+'"]').first();
 if(!await b.isVisible()){
  const more=tasks.locator('details.dp-task-more:not([open])>summary');
  if(await more.count())await more.first().click();
 }
 await b.click();
}
// Link each annotated view to the same in-memory scenario the visitor can try.
for(const step of readSteps()){
 for(const shot of step.shots||[]){
  if(!shot.view)continue;
  const view=shot.view,query='?example=verification&view='+view;
  if(view==='checks'||view==='versions'){
   const focus=view==='checks'?'#pfCard':'#mcHealth';
   R[shot.name]={query,focus,trim:true,go:async p=>{
    await p.locator(focus).getByText(view==='checks'?/Writer timed out/:/1 unsupported choice/).first().waitFor();
    await scrollTo(p,focus);
   }};
  }else if(view==='recovery'){
   R[shot.name]={query,focus:'#trialDialog',go:async p=>{
    await click(p,'#trialBegin');await p.locator('#trial_owner').waitFor();
   }};
  }else if(view==='folders'){
   R[shot.name]={query,focus:'#vmCompareResult',width:870,trim:true,go:async p=>{
    await p.locator('#cmpAclPaths [role=listitem]').waitFor();await click(p,'#vmCompareRun');
    await p.locator('#vmCompareBody [data-compare="subfolder1"]').waitFor();
    await scrollTo(p,'#vmCompareResult');
   }};
  }else{
   const markers={tests:'SQL01-TEST',apps:'Retest',services:'Plan destination startup',moved:'Run on APP03',trends:'91 readings',findings:'F001'};
   if(!markers[view])throw Error('Unknown verification view '+view);
   R[shot.name]={query,focus:'#vrDialog',sub:'#vrNav [aria-pressed=true]',go:async p=>{
    await p.locator('#vrBody').getByText(markers[view]).first().waitFor();
   }};
  }
 }
}
R['transfer-resume']={query:'?example=transfer',focus:'#rpTransferMeters',go:async p=>{
 await migrationTask(p,'ag1|j-sql01','rpFactsOpen');
 await click(p,'#rpTransferMeters summary');
 await p.locator('#rpTransferMeters').evaluate(e=>e.scrollIntoView({block:'center'}));
}};
R['service-rehearsal']={query:'?example=rehearsal',focus:'#rpCutLive',go:async p=>{
 await migrationTask(p,'ag5|j-app03','rpCutOpen');
 await click(p,'#rpCutForm .rp-rehearse summary');
 await p.locator('#rpCutRehearse').check();
 await p.locator('#rpCutRehearse').evaluate(e=>e.scrollIntoView({block:'center'}));
}};
R['native-setup']={query:'?example=native',focus:'#nativeCopy',go:async p=>{
 await p.locator('#nrpDrive').waitFor();
 await click(p,'#nrpNext');
 await p.waitForFunction(()=>document.getElementById('nrpNext').textContent==='Check setup');
}};
R['native-review']={query:'?example=native',focus:'#nativeCopy',go:async p=>{
 await R['native-setup'].go(p);
 await click(p,'#nrpNext');
 await p.locator('#nrpConfirm').waitFor();
}};
R['rollback']={go:async p=>{await tool(p,'rollback');}};
R['rollback-dialog']={go:async p=>{await tool(p,'rollback');await p.locator('#rbList button').filter({hasText:'Roll back'}).first().click();await sleep(1500);}};
R['convert']={go:async p=>{await quiet(p);await tool(p,'convert');await p.fill('#cvSource','D:\\Images\\APP-OLD.vmdk');await click(p,'#cvInspect');await sleep(2500);}};
R['shares']={go:async p=>{await quiet(p);await tool(p,'shares');await p.fill('#migrateSource','FS-OLD-07');await click(p,'#migrateConnect');await sleep(3500);await click(p,'#migrateCheck');await sleep(4500);if(await p.locator('#migrateSteps [data-migrate-step="1"]').count()){await click(p,'#migrateSteps [data-migrate-step="1"]');}await scrollTo(p,'#migrateStepChoose',true);}};
R['settings-production']={go:async p=>{await click(p,'#helpMenuButton');await click(p,'#helpSettings');await sleep(400);if(await p.locator('[data-set-tab="production"]').count()){await click(p,'[data-set-tab="production"]');}await sleep(400);await scrollTo(p,'#pgSettings',true);}};
R['console']={go:async p=>{await tool(p,'servers');await p.locator('#asRows tr[data-dp-id]').filter({hasText:'DC01'}).first().locator('td').nth(1).click();await sleep(1200);await p.locator('#asPane .dp-tasks .dp-task[data-label^="Source console"]').first().click();await sleep(3000);},settle:400};
R['about']={go:async p=>{await click(p,'#helpMenuButton');await click(p,'#helpAbout');await sleep(800);}};

module.exports={R,serve,migrationTask,tool,tab,click,openVm,openTree,sleep,api,quiet,scrollTo};

async function capture(names,check){
 const steps=readSteps(),old=readRecord();
 const wanted=[];steps.forEach(s=>(s.shots||[]).forEach(sh=>wanted.push({step:s,shot:sh})));
 const list=names.length?wanted.filter(w=>names.includes(w.shot.name)):wanted;
 const missing=list.filter(w=>!R[w.shot.name]);if(missing.length){throw new Error('No recipe for '+missing.map(w=>w.shot.name).join(', '));}
 const server=await serve(),base='http://127.0.0.1:'+server.address().port+'/';
 const exe=process.env.PLAYWRIGHT_EXECUTABLE_PATH;
 const browser=await chromium.launch(exe?{executablePath:exe}:{});const problems=[];
 const record=old&&names.length?old:{version:appVersion(),width:W,height:H,shots:{}};record.version=appVersion();
 try{
 for(const w of list){
  const r=R[w.shot.name],width=r.width||W,page=await browser.newPage({viewport:{width,height:H},deviceScaleFactor:r.focus?2:1});
  const errors=[];page.on('pageerror',e=>errors.push(e.message));
  await page.goto(base+(r.doc||'demo/index.html')+(r.query||''));
  await page.addStyleTag({content:'#demoBadge{display:none!important}*{caret-color:transparent!important}'});
  await sleep(r.doc?800:2500);
  try{await r.go(page);}catch(e){problems.push(w.shot.name+': '+String(e.message||e).split('\n')[0]);await page.close();continue;}
  await page.evaluate(()=>{if(document.activeElement&&document.activeElement.blur){document.activeElement.blur();}});
  await sleep(r.settle||600);
  let screen=r.doc?r.screen:await page.evaluate(appScreen);
  if(r.practiceTitle)screen+=' → '+(await practiceFrame(page).locator(r.practiceTitle).first().innerText()).trim().replace(/\s+/g,' ');
  if(r.sub){screen+=' → '+(await page.locator(r.sub).first().innerText()).trim().replace(/\s+/g,' ');}
  // Frame a small dialog at a readable size. Keep the app's normal viewport,
  // and measure pins in the same CSS pixels as the actual screenshot area.
  let area={x:0,y:0,width:W,height:H};
  if(r.focus){
   const box=await page.locator(r.focus).boundingBox();
   if(!box)throw new Error(w.shot.name+': missing dialog '+r.focus);
   const pad=r.trim?0:22,x=Math.max(0,Math.floor(box.x)-pad),y=Math.max(0,Math.floor(box.y)-pad);
   area={x,y,width:Math.min(width,Math.ceil(box.x+box.width)+pad)-x,height:Math.min(H,Math.ceil(box.y+box.height)+pad)-y};
  }
  const pins=[];
  for(const pin of (w.shot.pins||[])){
   // The first match that is on screen (a selector may also match hidden panes).
   // "css@@text" keeps only the matches whose text contains that text.
   let box;
   if(pin[0].startsWith('practice >> ')){
    const pinControl=practiceFrame(page).locator(pin[0].slice('practice >> '.length)).first();
    const bounds=await page.locator('#jobPracticeSlot iframe').boundingBox();
    if(await pinControl.isVisible()){
     const b=await pinControl.boundingBox();
     if(b&&bounds){
      // Pin a select at its arrow. This leaves the selected order readable
      // and separates it from the result immediately underneath at phone sizes.
      const right=await pinControl.evaluate(el=>el.tagName==='SELECT');
      const x=right?b.x+Math.max(0,b.width-40):b.x,w=right?Math.min(40,b.width):b.width;
      box={x,y:b.y,w,h:b.height,hidden:x<bounds.x-1||b.y<bounds.y-1||
       b.y+Math.min(24,b.height/2)>bounds.y+bounds.height||x+Math.min(40,w/2)>bounds.x+bounds.width};
     }
    }
   }else box=await page.evaluate(([sel,W,H])=>{var cut=sel.indexOf('@@'),text=cut<0?'':sel.slice(cut+2);if(cut>=0){sel=sel.slice(0,cut);}
    var all=[].filter.call(document.querySelectorAll(sel),function(e){if(!text){return true;}if((e.textContent||'').indexOf(text)<0){return false;}
     return ![].some.call(e.children,function(c){return (c.textContent||'').indexOf(text)>=0;});}),first=null;// the innermost element holding the text
    for(var i=0;i<all.length;i++){var e=all[i],b=e.getBoundingClientRect(),s=getComputedStyle(e);var o={x:b.x,y:b.y,w:b.width,h:b.height,hidden:s.visibility==='hidden'||b.width===0||b.height===0};
     var cy=b.y+Math.min(b.height/2,24);if(!first){first=o;}if(!o.hidden&&b.x+b.width>0&&b.x<W&&cy>0&&cy<H){return o;}}
    return first;},[pin[0],W,H]);
   if(!box){problems.push(w.shot.name+': pin "'+pin[1]+'" finds nothing for '+pin[0]);pins.push(null);continue;}
   const cx=box.x+Math.min(box.w/2,40)-area.x,cy=box.y+Math.min(box.h/2,24)-area.y;// the top left of large controls, where their label is
   if(box.hidden||cx<0||cy<0||cx>area.width||cy>area.height){problems.push(w.shot.name+': pin "'+pin[1]+'" ('+pin[0]+') is not on screen');}
   pins.push([+(cx/area.width*100).toFixed(1),+(cy/area.height*100).toFixed(1)]);
  }
  if(errors.length){problems.push(w.shot.name+': page errors: '+errors.join(' | '));}
  if(check){
   const was=old&&old.shots[w.shot.name];
   if(!was){problems.push(w.shot.name+': not captured yet');}
   else{if(was.screen!==screen){problems.push(w.shot.name+': shows "'+screen+'" now, captured as "'+was.screen+'"');}
    pins.forEach((q,i)=>{const o=was.pins[i];if(q&&o&&(Math.abs(q[0]-o[0])>MOVE_LIMIT||Math.abs(q[1]-o[1])>MOVE_LIMIT)){console.warn('WARN: '+w.shot.name+': pin "'+w.shot.pins[i][1]+'" sits at '+q+' here, captured at '+o+'; recapture if the screen itself changed');}});}
  }else{
   const file=path.join(SHOTS,w.shot.name+'.png');await page.screenshot({path:file,clip:r.focus?area:undefined});
   const sha=crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex');
   record.shots[w.shot.name]={screen,sha256:sha,selectors:(w.shot.pins||[]).map(p=>p[0]),pins};
   if(r.focus)record.shots[w.shot.name].clip=area;
   console.log(w.shot.name+': '+screen);
  }
  await page.close();
 }
 }finally{await browser.close();server.close();}
 if(!check){
  for(const k of Object.keys(record.shots)){if(!wanted.some(w=>w.shot.name===k)){delete record.shots[k];}}
  fs.writeFileSync(path.join(TOUR,'shots.js'),'// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).\nwindow.TOUR_SHOTS = '+JSON.stringify(record,null,1)+';\n');
 }
 return problems;
}
if(require.main===module){
 const args=process.argv.slice(2),check=args.includes('--check');
 capture(args.filter(a=>a!=='--check'),check).then(problems=>{
  if(problems.length){console.error(problems.map(x=>'FAIL: '+x).join('\n'));process.exit(1);}
  console.log(check?'Tour screenshots match the interface.':'Tour screenshots written.');
 },e=>{console.error(e);process.exit(1);});
}
