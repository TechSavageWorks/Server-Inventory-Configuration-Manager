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
function view(j){var v=JSON.parse(JSON.stringify(j));v.state=j.failedOverAt?'failedover':(j.paused?'paused':'insync');v.sourceHeld=true;v.targetHeld=false;v.totalBytes=0;v.totalFiles=0;v.items.forEach(function(i){v.totalBytes+=i.bytes;v.totalFiles+=i.files;});return v;}
function all(){return jobs.map(view);}
function find(id){return jobs.filter(function(j){return j.id===id;})[0];}
var currentPreview=null,previewID=0;
var steps=[['final','Last copy from FS01 (users disconnected first)'],['shares','Share the folders on FS02 with the old names and permissions'],['shutdown','Shut FS01 down'],['address','Give FS01\'s address 10.20.0.15 / 255.255.255.0 (/24) to FS02']];
on('/api/filejobs',function(q){
 if(q.method==='GET'){return ok({jobs:all(),thisComputer:'ADMIN01'});}
 var d=q.data,j=find(d.id);
 if(d.action==='discover'){return ok({shares:[{name:'Projects',path:'D:\\Shares\\Projects',description:'Project files'},{name:'Finance',path:'D:\\Shares\\Finance'},{name:'Scans',path:'D:\\Scans'},{name:'NETLOGON',path:'C:\\Windows\\SYSVOL\\sysvol\\corp.example.com\\scripts',system:true}]});}
 if(d.action==='save'){var job=d.job||{};if(job.id&&find(job.id)){var o=find(job.id);for(var k in job){o[k]=job[k];}return ok({id:o.id,jobs:all()});}job.id='fj-demo'+(jobs.length+1);job.createdAt=iso(now());job.steps=[];(job.items||[]).forEach(function(i){i.synced=true;i.status='done';i.lastSync=iso(now());i.files=1200;i.bytes=2*1073741824;});job.lastSync=iso(now());job.nextSync=iso(now()+(job.minutes||15)*60000);jobs.push(job);return ok({id:job.id,jobs:all()});}
 if(!j){return bad('That job is not on this computer any more.');}
 if(d.action==='failoverPreview'){
  var source=(j.source||'').split('.')[0],destination=(j.target||'').split('.')[0];
  var actions=steps.filter(function(s){return !d.sourceDown||!['final','shutdown'].includes(s[0]);}).map(function(s){
   return {id:s[0],title:s[1].replace(/FS01/g,source).replace(/FS02/g,destination),state:'todo'};
  });
  var preview={sourceDown:!!d.sourceDown,steps:actions,dns:[],hash:'demo-fo-'+(++previewID),confirm:source,
   notes:[d.sourceDown?'The last successful copy will be used. Later changes are missing.':'Review the final copy before switching shares.']};
  currentPreview={preview:preview,job:JSON.stringify(j)};
  return ok({preview:preview,jobs:all()});
 }
 if(d.action==='failover'){
  var saved=currentPreview;currentPreview=null;
  if(!saved||saved.job!==JSON.stringify(j)||d.hash!==saved.preview.hash||
    !saved.preview.confirm||String(d.confirm||'').toLowerCase()!==saved.preview.confirm.toLowerCase()){
   return bad('Review the current source and preview the steps again.');
  }
  j.failedOverAt=iso(now());j.undo=true;j.stepsKind='failover';
  j.steps=saved.preview.steps.map(function(s){return {id:s.id,title:s.title,state:'done',at:iso(now())};});
  return ok({jobs:all()});
 }
 if(d.action==='undo'){j.failedOverAt='';j.undo=false;j.undoneAt=iso(now());j.stepsKind='undo';j.steps=[{id:'address',title:'Give the address back to FS01',state:'done'},{id:'start',title:'Start FS01',state:'done'},{id:'shares',title:'Stop sharing the folders on FS02',state:'done'}];return ok({jobs:all()});}
 if(d.action==='pause'){j.paused=true;}else if(d.action==='resume'){j.paused=false;}else if(d.action==='sync'){j.lastSync=iso(now());}else if(d.action==='delete'){jobs=jobs.filter(function(x){return x!==j;});}
 return ok({jobs:all()});
});
})();
