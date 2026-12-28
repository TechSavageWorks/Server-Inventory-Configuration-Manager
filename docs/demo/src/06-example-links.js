/* Demo links that open a real tool with its fictional job selected, for
   example ?example=tool&mode=vmware or ?example=outage. No URL parameter
   supplies a hostname, a job, a command, a callback or HTML. */
(function (X) {
'use strict';
const model=X.practice;
// Paired Windows jobs record actual recovery evidence. Let a full console
// fixture registered before this fallback handle its own history when present.
X.on('/api/repl/recovery-trial',q=>{
  if(q.data.action==='history')return X.ok({history:{sequence:0,results:[]}});
  return X.bad('This demo uses fictional servers. To record recovery test results, use the Windows app with a disposable server pair.');
});
function relatedTool(m){
  if(!m||m.family==='lab')return '';
  if(m.id==='production'||m.id==='test-hyperv'||m.family==='permanent')return 'failover';
  if(m.id==='rolling')return 'plan';
  return ({movevms:'movevms',plans:'servers',onevmhv:'movevms',replicate:'replicate',
    livetarget:'replicate',sendbyhand:'diskcopy',convert:'convert',files:'shares',shares:'shares',
    servermove:'restore',restorepkg:'restore',sqlmove:'sqlmove',dcmove:'dcmove'})[m.method];
}
function mount(){
  const q=new URLSearchParams(location.search);
  var example=q.get('example');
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
