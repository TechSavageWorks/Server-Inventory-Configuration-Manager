/* Replicate folders (rule 213): one fictional files-and-folders job in sync,
   with Fail over and Undo that walk through their steps. Fictional names and
   addresses only. */
(function(){
'use strict';
var X=window.__DEMO_INTERNAL__,on=X.on,ok=X.ok,bad=X.bad,now=X.now,iso=X.iso;
function item(name,path,dest,gb,files){return {name:name,share:name,path:path,destPath:dest,destName:name,description:'',synced:true,status:'done',lastSync:iso(now()-4*60000),files:files,bytes:gb*1073741824,copied:0,failedFiles:0};}
var jobs=[{id:'fj-demo1',name:'FS01 to FS02 folders',customer:'',source:'FS01.corp.example.com',sourceUser:'CORP\\admin',target:'FS02.corp.example.com',targetUser:'',minutes:15,bandwidthMbps:200,paused:false,createdAt:iso(now()-3*86400000),lastSync:iso(now()-4*60000),nextSync:iso(now()+11*60000),failures:0,
 items:[item('Projects','D:\\Shares\\Projects','E:\\Shares\\Projects',412,180422),item('Finance','D:\\Shares\\Finance','E:\\Shares\\Finance',38,22611),item('Scans','D:\\Scans','E:\\Shares\\Scans',96,51010)],
 failover:{shutdown:true,takeAddress:true,address:'10.20.0.15/24',adapter:'',name:'',dnsServer:'',dnsZone:''},steps:[],undo:false}];
function view(j){var v=JSON.parse(JSON.stringify(j));v.state=j.failoverError?(j.stepsKind==='undo'?'undofailed':'failoverfailed'):j.failedOverAt?'failedover':(j.paused?'paused':'insync');v.sourceHeld=true;v.targetHeld=false;v.totalBytes=0;v.totalFiles=0;v.items.forEach(function(i){v.totalBytes+=i.bytes;v.totalFiles+=i.files;});return v;}
function all(){return jobs.map(view);}
function find(id){return jobs.filter(function(j){return j.id===id;})[0];}
// Keep the preview with the selected job. An offline source cannot make
// a last copy or be shut down, and Undo must not start it on our behalf.
var previews=new Map(), undoByJob=new Map(), serial=0, nextJob=2;
var query=new URLSearchParams(location.search);
var fault=query.get('example')==='folder-failover'?query.get('scenario'):'';
function inject(j,step){
 if(j.id!=='fj-demo1'||fault!==step)return false;
 fault=''; // One interruption per example. A new review or Undo can succeed.
 return true;
}
function short(name){return String(name||'ADMIN01').split('.')[0];}
function confirmed(value,expected){
 return !!expected&&String(value||'').trim().toLowerCase()===expected.toLowerCase();
}
function plan(j,down){
 var from=short(j.source),to=short(j.target),opt=j.failover||{},steps=[];
 var shares=j.items.map(function(i){return i.destName;}).filter(Boolean);
 function add(id,title){steps.push({id:id,title:title,state:'todo'});}
 add('copy',down?(shares.length?'Share':'Keep')+' the folders from the last complete copy. '+from+' is offline.':
  'Last copy from '+from+(shares.length?', then share the folders on '+to:''));
 if(!down&&opt.shutdown)add('shutdown','Shut '+from+' down');
 if(opt.takeAddress)add('address','Give '+from+"'s address "+opt.address+' to '+to);
 if(opt.name==='alias')add('name','Add the old server name to '+to);
 if(opt.name==='dns')add('name','Update the client DNS record');
 return {sourceDown:down,steps:steps,dns:[],hash:'demo-fo-'+(++serial),confirm:from,
  notes:[down?'No final copy is possible. Changes since the last complete pass may be missing.':'The last copy takes about a minute in this example.']};
}
// Match the folder runner. Keep only the changes that took effect so a
// partial failover can be reversed, including after an interrupted Undo.
function applyPlan(j,p){
 var prior=undoByJob.get(j.id)||{},opt=j.failover||{},to=short(j.target);
 j.stepsKind='failover';j.failoverError='';j.steps=p.steps;
 j.steps.forEach(function(s){
  if(j.failoverError)return;
  s.at=iso();s.state='done';
  if(s.id==='copy'&&j.items.some(function(i){return i.destName;})){
   prior.unshare='Stop sharing the folders on '+to+'. Keep the copied files.';
  }
  if(s.id==='shutdown')prior.stopped=true;
  if(s.id==='address'){
   if(inject(j,'network')){
    j.failoverError=s.message='The address is still in use. Check the old endpoint, then retry or undo the recorded changes.';
    s.state='failed';return;
   }
   prior.address='Remove the old address from '+to;
  }
  if(s.id==='name'){
   if(opt.name==='alias')prior.alias='Remove the alternate name';
   else prior.dns='Restore the previous DNS record';
  }
 });
 undoByJob.set(j.id,prior);j.undo=true;
 if(!j.failoverError){j.failedOverAt=iso();j.paused=false;}
}
function undoPlan(j){
 var prior=undoByJob.get(j.id);
 j.stepsKind='undo';j.steps=[];j.failoverError='';
 ['alias','dns','address','unshare'].forEach(function(id){
  if(!prior[id])return;
  var s={id:id,title:prior[id],state:'done',at:iso()};j.steps.push(s);
  if(id==='address'&&inject(j,'rollback')){
   j.failoverError=s.message='The replacement still has the old address. Keep the original isolated and retry Undo.';
   s.state='failed';
  }else delete prior[id];
 });
 if(j.failoverError)return;
 j.steps.push({id:'resume',title:'Resume copies when '+short(j.source)+' answers',state:'done',at:iso(),
  message:prior.stopped?'Start the original server manually after checking isolation.':'If the original is off, bring it back manually after checking isolation.'});
 undoByJob.delete(j.id);j.failedOverAt='';j.undo=false;j.undoneAt=iso();j.nextSync=iso();
}
on('/api/filejobs',function(q){
 if(q.method==='GET'){return ok({jobs:all(),thisComputer:'ADMIN01'});}
 var d=q.data,j=find(d.id);
 if(d.action==='discover'){return ok({shares:[{name:'Projects',path:'D:\\Shares\\Projects',description:'Project files'},{name:'Finance',path:'D:\\Shares\\Finance'},{name:'Scans',path:'D:\\Scans'},{name:'NETLOGON',path:'C:\\Windows\\SYSVOL\\sysvol\\corp.example.com\\scripts',system:true}]});}
 if(d.action==='save'){var job=d.job||{};if(job.id&&find(job.id)){var o=find(job.id);for(var k in job){o[k]=job[k];}return ok({id:o.id,jobs:all()});}job.id='fj-demo'+nextJob++;job.createdAt=iso(now());job.steps=[];(job.items||[]).forEach(function(i){i.synced=true;i.status='done';i.lastSync=iso(now());i.files=1200;i.bytes=2*1073741824;});job.lastSync=iso(now());job.nextSync=iso(now()+(job.minutes||15)*60000);jobs.push(job);return ok({id:job.id,jobs:all()});}
 if(!j){return bad('That job is not on this computer any more.');}
 if(d.action==='failoverPreview'){
  if(j.failedOverAt)return bad('The job has already failed over.');
  if(!j.lastSync||d.sourceDown&&j.items.some(function(i){return !i.lastSync;})){
   return bad('Finish a first copy of every selected folder before failing over.');
  }
  var preview=plan(j,!!d.sourceDown);
  previews.set(j.id,{job:JSON.stringify(j),preview:preview,at:now()});
  return ok({preview:preview,jobs:all()});
 }
 if(d.action==='failover'){
  var review=previews.get(j.id);
  if(!review||now()-review.at>30*60000||review.job!==JSON.stringify(j)||d.hash!==review.preview.hash||
     !confirmed(d.confirm,review.preview.confirm)){
   return bad('Preview the steps again and confirm the old server name.');
  }
  previews.delete(j.id);
  applyPlan(j,review.preview);
  return ok({jobs:all()});
 }
 if(d.action==='undo'){
  if(!j.undo||!confirmed(d.confirm,short(j.source)))return bad('Review this job and confirm the old server name.');
  previews.delete(j.id);undoPlan(j);
  return ok({jobs:all()});
 }
 if(d.action==='pause'){j.paused=true;}else if(d.action==='resume'){j.paused=false;}else if(d.action==='sync'){j.lastSync=iso(now());}else if(d.action==='delete'){previews.delete(j.id);undoByJob.delete(j.id);jobs=jobs.filter(function(x){return x!==j;});}
 return ok({jobs:all()});
});
})();
