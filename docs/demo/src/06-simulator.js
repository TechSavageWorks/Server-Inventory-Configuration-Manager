/* Browser links and a searchable example picker for the Windows practice console.
   Every exercise runs in the same isolated frame as the desktop application. */
(function (X) {
'use strict';
const model=X.practice, modes=model.modes;
// Paired Windows jobs can also record actual recovery evidence. A fictional
// practice session never counts as one of those tests. Let a full console
// fixture registered before this fallback handle its own history when present.
X.on('/api/repl/recovery-trial',q=>{
  if(q.data.action==='history')return X.ok({history:{sequence:0,results:[]}});
  return X.bad('This demo uses fictional servers. Close this window and choose Practice migration in the job’s Tasks to try a recovery. To record test results, use the Windows app with a disposable server pair.');
});
let examples,openPractice,renderPractice;
X.bindPractice=function(getExamples,open,render){
  examples=getExamples;openPractice=open;renderPractice=render;
  delete X.bindPractice;
};
function relatedTool(m){
  if(!m||m.family==='lab')return '';
  if(m.id==='production'||m.id==='test-hyperv'||m.family==='permanent')return 'failover';
  if(m.id==='rolling')return 'plan';
  return ({movevms:'movevms',plans:'servers',onevmhv:'movevms',replicate:'replicate',
    livetarget:'replicate',sendbyhand:'diskcopy',convert:'convert',files:'shares',shares:'shares',
    servermove:'restore',restorepkg:'restore',sqlmove:'sqlmove',dcmove:'dcmove'})[m.method];
}
function consoleLink(id,scenario){
  const m=model.find(id);
  if(id==='background-alerts')return '?example=tool&mode=background-alerts';
  if(!m||m.family==='lab')return '';
  if(m.native)return '?example=native-replication&mode='+id+'&scenario='+scenario;
  if(m.family==='permanent')return '?example=permanent'+(scenario==='offlineCopy'||scenario==='transfer'?'&scenario=offlineCopy':'');
  if(['one-click','automatic','alert-only','unwatched'].includes(id))
    return '?example=outage&mode='+id+(['witness','agent','point'].includes(scenario)?'&scenario='+scenario:'');
  if(m.family==='folder')return '?example=folder-failover'+(['network','rollback'].includes(scenario)?'&scenario='+scenario:'');
  if(id==='windows-files')return '?example=windows-cutover'+(scenario==='final'?'&scenario=final':'');
  if(id==='service-recovery')return '?example=windows-cutover&rehearse=1';
  if(id==='test-hyperv')return '?example=test-copy';
  return relatedTool(m)?'?example=tool&mode='+id:'';
}
// Translate previous bookmarks into a starting choice. No URL parameter
// supplies a hostname, a job, a command, a callback or HTML.
function readChoice(sample,params){
  const valid=value=>/^[a-z][a-zA-Z]{0,21}$/.test(value||'')?value:'';
  let track=valid(params.get('exercise')),fault=valid(params.get('scenario'));
  if(fault==='writes'){track='back';fault='';}
  if(fault==='offline'){track='outage';fault='';}
  if(!track&&['agent','witness'].includes(fault))track='outage';
  if(!track&&fault==='vss'&&sample.example==='windows-journal')track='sync';
  if(!track&&fault==='rollback'&&!sample.testOnly&&['vm','disk','windows','folder','sql'].includes(sample.kind)&&!sample.task)track='back';
  const aliases={restart:'restoreService',stop:'services',prepare:'preflight',mapping:'preflight',offlineCopy:'transfer',
    lag:'transfer',seed:'transfer',dependency:'preflight',hold:'isolation',share:'network',restore:'transfer',roles:'validation',package:'preflight'};
  if(Object.hasOwn(aliases,fault))fault=aliases[fault];
  if(sample.task==='reverse'){
    if(fault==='final')fault='reverseFinal';
    if(fault==='isolation')fault='reverseIsolation';
    if(fault==='boot')fault='reverseBoot';
  }
  if(track)sample.track=track;
  if(fault)sample.scenario=fault;
  sample.startAtRollback=sample.example==='windows-journal'&&track==='back'&&(!fault||fault==='normal');
  return sample;
}
function mount(){
  const q=new URLSearchParams(location.search),byId=id=>document.getElementById(id);
  const dialog=byId('jobPractice'),pick=byId('jobPracticeChoice'),label=byId('jobPracticeExamples');
  const catalog=examples(),findSample=id=>catalog.find(m=>m.example===id);
  const controls=document.createElement('div');
  controls.id='practiceLinks';
  controls.innerHTML='<button id="practiceFind" type="button" aria-haspopup="dialog" aria-controls="practicePicker">Find example</button>'+
    '<button id="practiceLink" type="button" title="Copy the starting link for this example. Progress stays in this tab.">Copy link</button>'+
    '<a id="practiceTool" target="_blank" rel="noopener" title="Open the related tool in a fresh demo">Demo tool ↗</a>';
  byId('jobPracticeClose').before(controls);
  const share=byId('practiceLink'),tool=byId('practiceTool');
  const picker=document.createElement('dialog');
  picker.id='practicePicker';picker.setAttribute('aria-labelledby','practicePickerTitle');
  picker.innerHTML='<div class="pickHead"><h2 id="practicePickerTitle">Find a practice job</h2><button type="button" id="practiceCancel">Cancel</button></div>'+
    '<p>Choosing another example starts a fresh exercise. All servers are fictional.</p>'+
    '<input type="search" id="practiceSearch" aria-label="Search examples" placeholder="Try P2V, SQL or locked files" autocomplete="off">'+
    '<div id="practiceMatches"></div>';
  dialog.appendChild(picker);
  const search=byId('practiceSearch'),matches=byId('practiceMatches');
  const shortcuts=[
    ['windows-journal','Save order #102 during rollback','exercise=back'],
    ['p2v','Move a physical server to Hyper-V','exercise=move'],
    ['windows-journal','Copy a locked file','exercise=sync'],
    ['windows-files','Recover from a failed final copy','scenario=final'],
    ['one-click','Respond to a server outage','exercise=outage'],
    ['failback','Return from the recovery site','exercise=reverse']
  ];
  let entry,version=0,reset;
  function clearCopy(){
    ++version;clearTimeout(reset);share.textContent='Copy link';
    byId('practiceCopyField')?.remove();
  }
  function describe(sample){
    clearCopy();
    entry=sample;
    const url=consoleLink(sample.example,sample.scenario||'normal');
    tool.hidden=!url;
    if(url)tool.href=url;else tool.removeAttribute('href');
  }
  function start(id,params){
    const list=examples();
    const sample=readChoice(list.find(m=>m.example===id)||list[0],params);
    describe(sample);
    if(!dialog.open)openPractice(sample);
    else if(!label.hidden){
      pick.value=sample.example;
      renderPractice(sample);
      pick.focus();
    }
  }
  // Console entry points also work without the demo navigation. A selected
  // job never gets a shared URL, even when its name resembles an example.
  new MutationObserver(()=>{
    if(!dialog.open){
      clearCopy();entry=null;
      if(picker.open)picker.close();
    }else if(!label.hidden&&entry?.example!==pick.value)describe(findSample(pick.value));
  }).observe(dialog,{attributes:true,attributeFilter:['open']});
  pick.addEventListener('change',()=>{
    const item=findSample(pick.value);
    if(dialog.open&&!label.hidden&&item)describe(item);
  });
  share.addEventListener('click',async()=>{
    if(!dialog.open||label.hidden||!entry)return;
    clearCopy();
    const token=version,url=new URL(location.href);
    url.hash='';url.search='';
    url.searchParams.set('example','cutover');
    url.searchParams.set('mode',entry.example);
    if(entry.track)url.searchParams.set('exercise',entry.track);
    if(entry.scenario&&entry.scenario!=='normal')url.searchParams.set('scenario',entry.scenario);
    try{
      await navigator.clipboard.writeText(url.href);
      if(version!==token||!dialog.open)return;
      share.textContent='Copied';
      reset=setTimeout(clearCopy,1800);
    }catch(err){
      if(version!==token||!dialog.open)return;
      const field=document.createElement('input');
      field.id='practiceCopyField';field.readOnly=true;field.value=url.href;
      field.setAttribute('aria-label','Copy the link to this example');
      controls.after(field);field.select();
      field.onblur=()=>field.remove();
    }
  });
  function filter(){
    matches.replaceChildren();
    const terms=search.value.toLowerCase().trim().split(/\s+/).filter(Boolean);
    let group='';
    function row(title,id,text,query){
      if(group!==title){
        group=title;
        const head=document.createElement('h3');
        head.textContent=title;matches.appendChild(head);
      }
      const button=document.createElement('button');
      button.type='button';button.dataset.example=id;button.textContent=text;
      button.onclick=()=>{picker.close();start(id,new URLSearchParams(query||''));};
      matches.appendChild(button);
    }
    if(!terms.length)shortcuts.forEach(([id,text,params])=>row('Try a situation',id,text,params));
    for(const item of catalog){
      const words=[item.example,item.group,item.modeLabel,item.name,item.tool,item.source,item.target,item.setup].join(' ').toLowerCase();
      if(terms.every(word=>words.includes(word)))row(item.group,item.example,item.modeLabel);
    }
    if(!matches.childElementCount)matches.textContent='No matching examples. Try another server or method.';
    matches.scrollTop=0;
  }
  search.oninput=filter;
  search.addEventListener('keydown',e=>{if(e.key==='Enter')matches.querySelector('button')?.click();});
  byId('practiceFind').onclick=()=>{
    if(label.hidden)return;
    search.value='';filter();picker.showModal();search.focus();
  };
  byId('practiceCancel').onclick=()=>picker.close();
  function startingMode(){
    var id=q.get('mode');
    if(findSample(id))return id;
    var exampleMode={'folder-failover':'folders','test-copy':'test-hyperv',permanent:'windows-permanent',
      'windows-cutover':q.get('rehearse')==='1'?'service-recovery':'windows-files',
      native:'native-storage','native-replication':'native-storage',rehearsal:'service-recovery'};
    if(Object.hasOwn(exampleMode,q.get('example')))return exampleMode[q.get('example')];
    if(!document.querySelector('#tabButtonMigration[aria-selected="true"]'))return;
    var active=document.querySelector('#migrationNav [data-tool][aria-pressed="true"]');
    if(!active)return;
    var tool=active.dataset.tool;
    if(tool==='wizard'){
      var method=document.querySelector('#migrationHost [data-nw-method][aria-pressed="true"]');
      if(!method)return;
      var pick=modes.find(function(m){return m.method===method.dataset.nwMethod&&m.family!=='test';});
      return pick&&pick.id;
    }
    if(tool==='shares')return document.querySelector('#tabFiles.active')?'folders':'shares';
    if(tool==='restore')return document.querySelector('#restoreFromLive:checked')?'roles':'restore';
    return {movevms:'vmware',servers:'waves',plan:'rolling',diskcopy:'manual',failover:'test-hyperv',
      dcmove:'dc',sqlmove:'sql-log',convert:'convert',rollback:'one-click'}[tool];
  }
  function show(){
    if(dialog.open)return;
    start(startingMode(),q);
  }
  function launch(id,name){
    const b=document.createElement('button');b.type='button';b.id=id;b.className='practice-open';
    b.innerHTML='<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><path d="M4 7h15l-4-4m4 4-4 4M20 17H5l4-4m-4 4 4 4"/></svg>';
    b.append(name);
    b.setAttribute('aria-haspopup','dialog');b.setAttribute('aria-controls',dialog.id);
    b.title='Practice a migration, failover or rollback using fictional servers';
    b.addEventListener('click',show);return b;
  }
  var wizard=document.querySelector('#migrationNav [data-tool="wizard"]');
  if(wizard)wizard.after(launch('practiceNav','Cutover simulator'));
  var bar=document.getElementById('demoBadge');
  if(bar)bar.insertBefore(launch('practiceOpen','Simulator'),bar.querySelector('button'));
  var example=q.get('example');
  if(example==='cutover')show();
  if(example==='tool'){
    // Resolve only known catalog entries. Opening the real tool never
    // applies the fictional steps or changes an existing demo job.
    var related=model.find(q.get('mode')),target=q.get('mode')==='background-alerts'?'replicate':relatedTool(related);
    if(!target)return;
    document.getElementById('tabButtonMigration').click();
    var item=document.querySelector('#migrationNav [data-tool="'+target+'"]');
    if(!item)return;
    var parent=item.closest('details');if(parent)parent.open=true;
    item.click();
    if(target==='servers')document.querySelector('.tool-pane.active [data-plans-mode="plans"]').click();
    if(target==='shares')document.querySelector('.tool-pane.active [data-fs-mode="'+related.method+'"]').click();
    if(target==='restore')document.getElementById(related.method==='servermove'?'restoreFromLive':'restoreFromPackage').click();
    return;
  }
  if(['outage','windows-cutover','test-copy','folder-failover','permanent','native-replication'].includes(example)){
    var tab=document.getElementById('tabButtonMigration'),more=document.getElementById('migMoreTools');
    tab.click();
    if(more)more.open=true;
    const tool=example==='test-copy'||example==='permanent'?'failover':example==='folder-failover'?'shares':'replicate';
    document.querySelector('#migrationNav [data-tool="'+tool+'"]').click();
    if(example==='permanent'){
      var tries=0,loadTarget=setInterval(function(){
        var sel=document.getElementById('fvTargetSelect'),action=document.getElementById('bhPermOpen');
        if(sel.querySelector('option[value="tg-permanent"]')&&sel.value!=='tg-permanent'){
          sel.value='tg-permanent';sel.dispatchEvent(new Event('change'));
        }
        if(action.offsetWidth){clearInterval(loadTarget);action.scrollIntoView({block:'center'});}
        else if(++tries>=50)clearInterval(loadTarget);
      },100);
    }
    if(tool==='shares')document.querySelector('.tool-pane.active [data-fs-mode="files"]').click();
    if(tool==='replicate'){
      var wanted=example==='outage'?'ag1|j-sql01':example==='native-replication'?'ag-native|j-native':'ag4|j-filesrv02';
      var attempts=0,select=setInterval(function(){
        var cell=document.querySelector('#rpAgents tr[data-rp-row="'+wanted+'"] td:first-child');
        if(cell){clearInterval(select);cell.click();}
        else if(++attempts>=40)clearInterval(select);
      },100);
    }
  }
}
window.addEventListener('load',mount,{once:true});
})(window.__DEMO_INTERNAL__);
