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
// Keep the preview with the selected job. An offline source cannot make
// a last copy or be shut down, and Undo must not start it on our behalf.
var previews=new Map(), serial=0;
function short(name){return String(name||'ADMIN01').split('.')[0];}
function plan(j,down){
 var from=short(j.source),to=short(j.target),opt=j.failover||{},steps=[];
 function add(id,title,undo){steps.push({id:id,title:title,undo:undo,state:'todo'});}
 if(!down)add('final','Last copy from '+from+' (users disconnected first)');
 add('shares','Share the folders on '+to+' with the old names and permissions','Stop sharing the folders on '+to);
 if(!down&&opt.shutdown)add('shutdown','Shut '+from+' down','Start '+from);
 if(opt.takeAddress)add('address','Give '+from+"'s address "+opt.address+' to '+to,'Return the original address assignment');
 if(opt.name==='alias')add('alias','Add the old server name to '+to,'Remove the alternate name');
 if(opt.name==='dns')add('dns','Update the client DNS record','Restore the previous DNS record');
 return {sourceDown:down,steps:steps,dns:[],hash:'demo-fo-'+(++serial),confirm:from,
  notes:[down?'The old server is unavailable. Use the last complete copy. Later writes may be missing.':'The last copy takes about a minute in this example.']};
}
on('/api/filejobs',function(q){
 if(q.method==='GET'){return ok({jobs:all(),thisComputer:'ADMIN01'});}
 var d=q.data,j=find(d.id);
 if(d.action==='discover'){return ok({shares:[{name:'Projects',path:'D:\\Shares\\Projects',description:'Project files'},{name:'Finance',path:'D:\\Shares\\Finance'},{name:'Scans',path:'D:\\Scans'},{name:'NETLOGON',path:'C:\\Windows\\SYSVOL\\sysvol\\corp.example.com\\scripts',system:true}]});}
 if(d.action==='save'){var job=d.job||{};if(job.id&&find(job.id)){var o=find(job.id);for(var k in job){o[k]=job[k];}return ok({id:o.id,jobs:all()});}job.id='fj-demo'+(jobs.length+1);job.createdAt=iso(now());job.steps=[];(job.items||[]).forEach(function(i){i.synced=true;i.status='done';i.lastSync=iso(now());i.files=1200;i.bytes=2*1073741824;});job.lastSync=iso(now());job.nextSync=iso(now()+(job.minutes||15)*60000);jobs.push(job);return ok({id:job.id,jobs:all()});}
 if(!j){return bad('That job is not on this computer any more.');}
 if(d.action==='failoverPreview'){
  var preview=plan(j,!!d.sourceDown);
  previews.set(j.id,{job:JSON.stringify(j),preview:preview});
  return ok({preview:preview,jobs:all()});
 }
 if(d.action==='failover'){
  var review=previews.get(j.id);
  if(!review||review.job!==JSON.stringify(j)||d.hash!==review.preview.hash||d.confirm!==review.preview.confirm){
   return bad('Preview the steps again and confirm the old server name.');
  }
  previews.delete(j.id);
  j.failedOverAt=iso();j.undo=true;j.stepsKind='failover';
  j.steps=review.preview.steps.map(function(s){return Object.assign({},s,{state:'done',at:iso()});});
  return ok({jobs:all()});
 }
 if(d.action==='undo'){
  if(!j.undo||d.confirm!==short(j.source))return bad('Review this job and confirm the old server name.');
  j.failedOverAt='';j.undo=false;j.undoneAt=iso();j.stepsKind='undo';
  j.steps=j.steps.slice().reverse().filter(function(s){return s.undo;}).map(function(s){
   return {id:s.id,title:s.undo,state:'done',at:iso()};
  });
  return ok({jobs:all()});
 }
 if(d.action==='pause'){j.paused=true;}else if(d.action==='resume'){j.paused=false;}else if(d.action==='sync'){j.lastSync=iso(now());}else if(d.action==='delete'){jobs=jobs.filter(function(x){return x!==j;});}
 return ok({jobs:all()});
});
})();
