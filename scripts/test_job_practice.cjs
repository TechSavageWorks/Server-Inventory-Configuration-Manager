/* Exercise every failure offered by the embedded practice page. The workspace
   suite separately drives real button clicks through the production window. */
const fs=require('fs');
const assert=require('assert');

async function checkPracticePaths(browser){
  const page=await browser.newPage({viewport:{width:1024,height:700}});
  const requests=[],errors=[];
  page.on('pageerror',e=>errors.push(e.message));
  const parent='https://practice.example.test/';
  page.on('request',r=>{if(r.url()!==parent)requests.push(r.url());});
  await page.route('**/*',r=>r.abort());
  page.setDefaultTimeout(4000);
  const template=fs.readFileSync('src/app/job_practice.html','utf8');
  const files={kind:'windows',quick:true,services:['Orders'],shutdown:true,restart:true,network:'keep',paused:true,
    volumes:[{from:'C:',to:'C:\\Stage',file:true,system:true},{from:'D:',to:'D:\\',file:true}]};
  const block={kind:'disk',hasDisks:true,policy:'oneclick',services:['Inventory'],monitorStart:false,
    volumes:[{from:'0',to:'Orders.vhdx',size:'25 GB'}],confirmation:'typed'};
  const fixtures=[
    {...files,confirmation:'prompt'},{...files,confirmation:'none'},
    files,{...files,services:[],quick:false,network:'later',shutdown:false,restart:false,sample:true,setup:'Select a target.'},
    {...files,paused:false,initiallyReady:true,point:'2026-05-02 10:30 AM'},
    {...files,method:'vhdx',volumes:[{from:'0',to:'Original.vhdx'},files.volumes[1]],policy:'auto',hasDisks:true,monitorRestart:true,dark:true,done:true},
    block,{...block,policy:'alert'},{...block,confirmation:'none',policy:'auto'},
    {...block,confirmation:'typed'},{...block,confirmation:'prompt'},
    {...files,policy:'service'},{kind:'folder',network:'alias',volumes:[{from:'Data',to:'DataCopy'}]},
    {kind:'vm',method:'online',sample:true,setup:'Select a host.'},{kind:'vm',offline:true},
    {kind:'sql',database:'Orders',method:'backup'},{kind:'sql',database:'Orders',method:'logship'},
    {kind:'sql',database:'Orders',method:'dag'},{kind:'dc'},{kind:'native',native:'storage-replica'},
    {kind:'native',native:'exchange'},{kind:'native',native:'sql'}
  ];
  const examples=require('vm').runInNewContext(fs.readFileSync('src/app/job_practice_samples.js','utf8')+'\npracticeExamples()');
  assert.equal(examples.length,72);
  assert.equal(new Set(examples.map(x=>x.example)).size,examples.length);
  fixtures.push(...examples);
  let total=0;
  try{
    // Give the parent a regular origin, as in the console. All requests are
    // intercepted locally, including the synthetic top-level document.
    await page.route(parent,r=>r.fulfill({contentType:'text/html',body:'<!doctype html><iframe width="990" height="660" sandbox="allow-scripts"></iframe>'}));
    await page.goto(parent);
    for(const fixture of fixtures){
      const job={source:'Original',target:'Replacement',name:'Sample',...fixture};
      const html='<!doctype html><html lang="en">'+template.replace('/*PRACTICE_INPUT*/null',()=>JSON.stringify(job))+'</html>';
      await page.locator('iframe').evaluate((frame,html)=>new Promise(resolve=>{
        frame.onload=()=>resolve();frame.srcdoc=html;
      }),html);
      const frame=page.frames()[1];
      const count=await frame.evaluate(job=>{
        const $=id=>document.getElementById(id),desk=$('desk'),control=id=>document.querySelector('[data-action="'+id+'"]');
        const view=()=>desk.dataset.view;
        const expect=(ok,msg)=>{if(!ok)throw Error([job.example,job.kind,job.method,job.policy,exercise,fault,view(),msg,desk.innerText.slice(0,330)].join(' / '));};
        const click=id=>{const b=control(id);expect(b&&!b.disabled,'Missing '+id);b.click();};
        const tick=id=>{if($(id)&&!$(id).checked)$(id).click();};
        const pick=(id,v)=>{const b=$(id);expect(b,'Missing '+id);b.value=v;b.dispatchEvent(new Event('change'));};
        const rows=()=>Array.from(desk.querySelectorAll('select[id^=dest]'));
        const tracks=Array.from(desk.querySelectorAll('.tile'),b=>b.dataset.action.slice(9));
        let exercise='',fault='',runs=0;
        expect(tracks.length>0,'Missing exercises');
        for(exercise of tracks){
          click('exercise-'+exercise);
          const options=Array.from($('problem').options,x=>x.value);
          for(fault of options){
            click('exercise-'+exercise);pick('problem',fault);click('begin');
            let failures=0;
            for(let n=0;n<65&&view()!=='summary';n++){
              switch(view()){
                case 'design':
                  tick('rehearse');tick('lab-ready');tick('lab-extra');
                  if($('lab-pick'))pick('lab-pick',['permanent','send','capture'].includes(job.task)?'second':'first');
                  click('run-lab');break;
                case 'restoreServices':click('duplicate');expect(view()==='restoreServices','second writer');click('recover-services');break;
                case 'ack':
                  if(control('acknowledge')){click('promote');expect(view()==='ack','unacknowledged write');click('acknowledge');}
                  else click('promote');break;
                case 'activateLab':
                  pick('handoff-pick','second');click('activate-lab');expect(view()==='activateLab','unsafe switch');
                  pick('handoff-pick','first');click('activate-lab');break;
                case 'verifyLab':click('verify-lab');break;
                case 'labUsed':click('lab-return');break;
                case 'labBack':pick('back-pick','first');click('run-return');break;
                case 'production':pick('set-pick','first');click('use-set');break;
                case 'reverse':click('protect');break;
                case 'reverseCheck':
                  pick('reverse-from','second');click('reverse-copy');expect(view()==='reverseCheck','accepted wrong direction');
                  pick('reverse-from','first');click('reverse-copy');break;
                case 'reverseMedia':
                  if(control('create-media')){pick('reverse-platform','physical');click('create-media');}else click('to-receiver');break;
                case 'reverseReceiver':
                  pick('original-disks','second');click('connect-reverse');expect(view()==='reverseReceiver','wrong disk accepted');
                  pick('original-disks','first');click('connect-reverse');break;
                case 'reverseActive':
                  click('too-soon');expect(view()==='reverseActive','premature failback');
                  click('write-dr');click('fb-cut');break;
                case 'reverseCut':tick('stop-dr');click('fb-confirm');break;
                case 'reverseFinish':
                  click('check-dr');if(view()==='reverseFinish')click('finish-dr');break;
                case 'newMove':click('route-'+({windows:'live',folder:'folders',vm:'vms',sql:'sqldbs',disk:'servers',dc:'dcs'})[job.kind]);break;
                case 'setup':pick('source','old');pick('target','new');click('create');break;
                case 'method':pick('method',({vm:job.direct?'move':'plans',disk:'replicate',sql:'sqlmove',dc:'dcmove'})[job.kind]);click('choose-method');break;
                case 'reviewNew':if($('intent'))pick('intent','copy');click('start-job');break;
                case 'jobs':click(exercise==='test'?'open-test':'change');break;
                case 'mapping':
                  rows().forEach(row=>pick(row.id,'saved'));
                  for(const id of ['receiver-disk','seed-choice','primary-end','wave-first'])if($(id))pick(id,'first');
                  if($('sq-how'))pick('sq-how',job.method);
                  if($('system-method'))pick('system-method',job.method==='vhdx'?'vhdx':'files');
                  click('save-map');break;
                case 'replicate':
                  if(control('outage-now')&&fault==='normal'){
                    const record=$('original').innerText;
                    click('outage-now');click('lose');
                    expect(!document.querySelector('#route .node.active'),'client still served after outage');
                    click('rewind-outage');
                    expect(view()==='replicate'&&record===$('original').innerText,'rewind changed data');
                  }
                  if(control('resume'))click('resume');
                  else if(control('quick'))click('quick');
                  else click('sync');
                  break;
                case 'edit':click('edit');break;
                case 'review':
                  if(control('test-before')&&fault==='normal'){
                    click('test-before');pick('test-network','isolated');tick('db-test');click('test-start');
                    expect($('original').classList.contains('active'),'test moved the client');
                    click('read-test');click('end-test');expect(view()==='review','did not return from test');
                  }
                  if(exercise==='sync'){pick('check-item','Replacement parts');click('verify-sync');}
                  else if(control('open-change'))click('open-change');
                  else click('settings-open');
                  break;
                case 'change':click('settings-open');break;
                case 'settings':tick('ackServices');click('settings-save');break;
                case 'launch':click('open-cut');break;
                case 'confirm':
                  if(control('preview'))click('preview');
                  else{
                    if($('typed'))$('typed').value=job.kind==='folder'?job.source.split('.')[0]:job.name;
                    tick('confirm');if($('shutdown')&&!$('shutdown').checked)tick('isolate');click('cut');
                    if(job.confirmation==='prompt')click('approve-action');
                  }
                  break;
                case 'final':click('check-final');break;
                case 'manual':click('shutdown-source');break;
                case 'isolate':click('verify-source');break;
                case 'approveOutage':
                  expect(!$('replacement').classList.contains('active'),'replacement activated before approval');
                  click('offer-failover');click('decline-action');expect(view()==='approveOutage','cancel approved failover');
                  click('offer-failover');click('approve-action');break;
                case 'confirmOutage':
                  if($('typed'))$('typed').value=job.name;
                  tick('confirm');click('fail-now');break;
                case 'boot':tick('production');if($('boot-device'))pick('boot-device','first');click('start-target');break;
                case 'connect':pick('routeTo','new');click('connect');break;
                case 'validate':click('open-app');break;
                case 'inUse':
                  if(control('write'))click('write');
                  else{
                    expect($('route').textContent.includes('only on the replacement'),'stale copy status after client write');
                    if(exercise==='outage')expect($('replacement').textContent.includes('#101, #103'),'invented missing order');
                    click('return');
                  }break;
                case 'return':
                  if(control('preserve')){
                    click('preserve');
                    expect($('route').textContent.includes('restore pending'),'saving an order must not report a completed return');
                  }
                  else{pick('writes','saved');click('switch-back');if(job.kind==='windows')click('approve-action');}break;
                case 'isolateBack':
                  click('power-old');expect(view()==='isolateBack','premature restart');
                  click('check-back');tick('isolated');click('power-old');if(job.kind==='windows')click('approve-action');break;
                case 'original':
                  if(control('reconcile'))click('reconcile');
                  else{click('restore');if(job.kind==='windows')click('approve-action');}break;
                case 'checkOriginal':pick('backTo','old');click('verify-rollback');break;
                case 'policy':click('lose');break;
                case 'outage':click('witness');break;
                case 'point':
                  pick('point','new');tick('accept-loss');click('promote');expect(view()==='point','incomplete copy promoted');
                  pick('point','good');click('promote');break;
                case 'test':pick('test-network','isolated');tick('db-test');click('test-start');break;
                case 'testVerify':click('read-test');if(view()==='testVerify')click('end-test');break;
                case 'dcBuild':click('dc-check');if(view()==='dcBuild')click('dc-build');break;
                case 'dcRoles':pick('role-owner','new');click('dc-roles');break;
                case 'dcVerify':click('dc-test');if(view()==='dcVerify')click('return');break;
                case 'dcBack':tick('dc-ready');click('dc-back');break;
                case 'native':pick('provider-primary','first');click('provider');break;
                case 'nativeBack':tick('provider-ready');click('provider-back');break;
                case 'failure':failures++;click('correct');break;
                default:expect(false,'Unexpected view');
              }
              expect(document.querySelectorAll('#route .node.active').length<=1,'two owners');
            }
            expect(view()==='summary','Could not finish');
            expect(failures===(fault==='normal'?0:1),'unexpected failure count '+failures);
            if(exercise==='move'||exercise==='back'||exercise==='handoff')expect(desk.innerText.includes('Original restored'),'original not restored');
            if(exercise==='test')expect(desk.innerText.includes('Test ended'),'test not ended');
            if(exercise==='outage'&&job.policy==='service')expect($('guide').innerText.includes('Target Service')&&!$('replacement').classList.contains('active'),'background service activated a replacement');
            if(exercise==='reverse')expect($('original').classList.contains('active')&&$('original').textContent.includes('#103'),'return lost final write');
            expect(desk.innerText.includes('Unchanged'),'summary missing boundary');
            click('again');runs++;
          }
        }
        return runs;
      },job);
      total+=count;
    }
    assert.deepEqual(requests,[]);assert.deepEqual(errors,[]);
    assert(total>700,'too few exercises');
    console.log('Practice exercises completed: '+total);
  }finally{await page.close();}
}
module.exports={checkPracticePaths};
if(require.main===module){
  (async()=>{
    const browser=await require('playwright').chromium.launch({headless:true,executablePath:process.env.PLAYWRIGHT_EXECUTABLE_PATH});
    try{await checkPracticePaths(browser);}finally{await browser.close();}
  })().catch(e=>{console.error(e);process.exitCode=1;});
}
