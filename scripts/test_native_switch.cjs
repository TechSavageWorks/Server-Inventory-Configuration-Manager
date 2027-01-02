/* The switch to the native interface, rehearsed with the real signed programs
   on a throwaway Windows machine (native-switch.yml): the published version
   updates to a native build, that one to a newer one, a failed update goes
   back by itself, and Go back returns to the published version, while a
   replication job copies through this computer's agent and Target Service.

   The updater accepts only github.com, so this machine answers for github.com
   itself: a hosts entry and a certificate it trusts, both removed at the end.
   The programs' own checks (signature, publisher, checksum) stay as they are.
   Never run it on a computer that is in use.

   node scripts/test_native_switch.cjs --work build --out rehearsal [--native|--live]
   build\{old,a,b} hold the three programs. Without --native they are three
   published versions, which checks the rehearsal and the job alone. --live needs only
   old and a: the next version of the live app, and whether the Target Service
   follows it with a round running, between rounds, and with a drive copy that
   signs in with its own account. */
'use strict';
const fs=require('fs'),path=require('path'),os=require('os'),https=require('https'),crypto=require('crypto');
const {spawn,execFileSync}=require('child_process');
const arg=n=>{const i=process.argv.indexOf(n);return i<0?'':process.argv[i+1];};
if(process.platform!=='win32'||!process.env.GITHUB_ACTIONS){console.error('Runs only on a throwaway GitHub Windows machine.');process.exit(2);}
const native=process.argv.includes('--native'),live=process.argv.includes('--live'),work=path.resolve(arg('--work')),out=path.resolve(arg('--out'));
const exeName='Server-Inventory-Configuration-Manager.exe',repo='/TechSavageWorks/Server-Inventory-Configuration-Manager';
fs.mkdirSync(out,{recursive:true});
const temp=fs.mkdtempSync(path.join(os.tmpdir(),'SIMM-Switch-')),target=path.join(temp,'App',exeName);
const env={...process.env,LOCALAPPDATA:path.join(temp,'LocalAppData')};delete env.SIMM_NATIVE_WINDOW;
// PowerShell 7's own module folders keep Windows PowerShell from loading its modules.
for(const k of Object.keys(env)){if(k.toLowerCase()==='psmodulepath'){delete env[k];}}
const root=path.join(env.LOCALAPPDATA,'Server Inventory Configuration Manager'),runtime=path.join(root,'Runtime'),mark=path.join(runtime,'native-opening');
const report={native,checks:[]};
const say=t=>console.log(new Date().toISOString().slice(11,19)+' '+t);
const check=(ok,text)=>{if(!ok){throw Error('FAILED: '+text);}report.checks.push(text);say('PASS: '+text);};
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
const sha=b=>crypto.createHash('sha256').update(b).digest('hex');
const ps=t=>execFileSync('powershell.exe',['-NoLogo','-NoProfile','-NonInteractive','-Command',"$ErrorActionPreference='Stop';$ProgressPreference='SilentlyContinue';"+t],{encoding:'utf8',env,maxBuffer:1<<26}).trim();
const q=s=>"'"+String(s).replace(/'/g,"''")+"'";
async function until(what,fn,ms=90000,step=500){const end=Date.now()+ms;let last;for(;;){try{const v=await fn();if(v){return v;}}catch(e){last=e;}if(Date.now()>end){throw Error('Timed out: '+what+(last?' ('+last.message+')':''));}await sleep(step);}}
const picture=name=>{try{ps('Add-Type -AssemblyName System.Windows.Forms,System.Drawing;$b=[Windows.Forms.Screen]::PrimaryScreen.Bounds;$i=New-Object Drawing.Bitmap $b.Width,$b.Height;$g=[Drawing.Graphics]::FromImage($i);$g.CopyFromScreen($b.Location,[Drawing.Point]::Empty,$b.Size);$i.Save('+q(path.join(out,name+'.png'))+')');}catch(e){say('No picture of '+name+': '+e.message.split('\n')[0]);}};

// --- the three programs and this machine's github.com ---
const build=k=>{const file=path.join(work,k,exeName),bytes=fs.readFileSync(file);return {file,bytes,sha:sha(bytes),version:ps('(Get-Item '+q(file)+').VersionInfo.ProductVersion')};};
const old=build('old'),a=build('a'),b=live?a:build('b');
let offer=old,server;const asked=[];
const manifest=v=>JSON.stringify({schema_version:1,app_id:'Server-Inventory-Configuration-Manager',version:v.version,published_at:new Date().toISOString(),release_url:'https://github.com'+repo+'/releases/tag/v'+v.version,notes:['Rehearsal of version '+v.version+'.'],read_more:false,details:[],asset:{name:exeName,url:'https://github.com'+repo+'/releases/download/v'+v.version+'/'+exeName,sha256:v.sha,size:v.bytes.length}});
const hosts=path.join(process.env.SystemRoot,'System32','drivers','etc','hosts'),hostsBefore=fs.readFileSync(hosts);
let thumb='';
async function startFeed(){
 const pfx=path.join(temp,'feed.pfx');
 thumb=ps("$c=New-SelfSignedCertificate -DnsName 'github.com','api.github.com' -CertStoreLocation Cert:\\LocalMachine\\My -NotAfter (Get-Date).AddDays(2);$p=ConvertTo-SecureString 'rehearsal' -AsPlainText -Force;$null=Export-PfxCertificate -Cert $c -FilePath "+q(pfx)+" -Password $p -CryptoAlgorithmOption AES256_SHA256;$cer="+q(pfx+'.cer')+";$null=Export-Certificate -Cert $c -FilePath $cer;$null=Import-Certificate -FilePath $cer -CertStoreLocation Cert:\\LocalMachine\\Root;$c.Thumbprint");
 server=https.createServer({pfx:fs.readFileSync(pfx),passphrase:'rehearsal'},(req,res)=>{
  const url=req.url.split('?')[0];asked.push(req.headers.host+url);
  const json=t=>{res.writeHead(200,{'Content-Type':'application/json','Cache-Control':'no-store'});res.end(t);};
  if(req.headers.host==='api.github.com'){
   if(url==='/repos'+repo+'/releases/latest'){return json(JSON.stringify({tag_name:'v'+offer.version,draft:false,prerelease:false,assets:[{name:'update-manifest.json'}]}));}
   res.writeHead(404);return res.end();
  }
  if(url===repo+'/releases/latest/download/update-manifest.json'||url===repo+'/releases/download/v'+offer.version+'/update-manifest.json'){return json(manifest(offer));}
  if(url===repo+'/releases/download/v'+offer.version+'/'+exeName){res.writeHead(200,{'Content-Length':offer.bytes.length});return res.end(offer.bytes);}
  res.writeHead(404);res.end();
 });
 await new Promise((ok,no)=>{server.once('error',no);server.listen(443,'127.0.0.1',ok);});
 fs.appendFileSync(hosts,'\r\n127.0.0.1 github.com\r\n127.0.0.1 api.github.com\r\n');
}
function stopFeed(){
 fs.writeFileSync(hosts,hostsBefore);if(server){server.close();server.closeAllConnections();}
 if(thumb){ps("Remove-Item 'Cert:\\LocalMachine\\Root\\"+thumb+"','Cert:\\LocalMachine\\My\\"+thumb+"' -ErrorAction SilentlyContinue");}
}

// --- the application ---
let app=null; // {url,token,pid}
async function api(route,body){
 const r=await fetch(new URL(route,app.url),{method:body===undefined?'GET':'POST',headers:{'X-App-Token':app.token,'Content-Type':'application/json'},body:body===undefined?undefined:JSON.stringify(body),redirect:'error',signal:AbortSignal.timeout(150000)});
 const text=await r.text();let data={};try{data=JSON.parse(text);}catch{}
 if(!r.ok){throw Error(route+' answered '+r.status+': '+(data.error||text.slice(0,300)));}
 return data;
}
const state=()=>api('/api/state');
const recorded=()=>JSON.parse(fs.readFileSync(path.join(runtime,'cli.json'),'utf8')).pid;
const alive=pid=>{try{process.kill(pid,0);return true;}catch{return false;}};
// Waits for the copy that is open now, which is not the process before.
async function attach(version,before,ms=240000){
 app=await until(version+' to open',async()=>{
  const pid=recorded();if(pid===before||!alive(pid)){return null;}
  const url=fs.readFileSync(path.join(runtime,'application-url.txt'),'utf8').trim();
  const token=/var token = '([0-9A-Fa-f]{48})'/.exec(await (await fetch(url)).text());if(!token){return null;}
  const r=await fetch(new URL('/api/state',url),{headers:{'X-App-Token':token[1]}});if(!r.ok){return null;}
  return (await r.json()).appVersion===version?{url,token:token[1],pid}:null;
 },ms);
 return app;
}
async function open(version){const before=app&&app.pid;spawn(target,[],{env,detached:true,stdio:'ignore'}).unref();return attach(version,before,90000);}
async function close(){const pid=app.pid;await api('/api/shutdown',{}).catch(()=>{});await until('the application to close',()=>!alive(pid),60000).catch(e=>{ps('Stop-Process -Force -Id '+pid);throw e;});}
const browsers=()=>Number(ps("@(Get-CimInstance Win32_Process -Filter \"Name='msedge.exe' OR Name='chrome.exe'\"|Where-Object{$_.CommandLine -like '*"+path.basename(temp)+"*'}).Count"));
const title=pid=>ps('(Get-Process -Id '+pid+').MainWindowTitle');
async function window(kind,what){
 if(kind==='native'){await until('the native window',()=>/^Server Inventory and Migration Manager$/.test(title(app.pid)),30000);check(browsers()===0,what+': the native window is open, and no browser');}
 else{await until('the browser window',()=>browsers()>0,60000);check(true,what+': the browser window is open');}
}

// --- the saved data: 3.6.44's fictional migrations ---
const fixture=path.resolve(__dirname,'..','src','app','testdata','data-3.6.44');
function seed(){
 fs.cpSync(fixture,root,{recursive:true});
 const sealed=ps("Add-Type -AssemblyName System.Security;[Convert]::ToBase64String([Security.Cryptography.ProtectedData]::Protect([Text.Encoding]::UTF8.GetBytes('sample-key-0123456789abcdef012345'),$null,'CurrentUser'))");
 const agents=path.join(root,'Replication','agents.json');fs.writeFileSync(agents,fs.readFileSync(agents,'utf8').replace(/("sealedKey": )"[^"]*"/g,'$1"'+sealed+'"'));
}
const rows=async()=>{const s=JSON.parse(execFileSync(target,['--cli','servers'],{env,encoding:'utf8',maxBuffer:1<<26,timeout:60000}));return s.rows||s.servers||[];};
let kept=null;
async function keeps(what){
 const now={rows:(await rows()).map(r=>({key:r.key,cut:r.state==='cutover'})),ui:(await state()).ui};
 if(!kept){check(now.rows.length>5,what+': '+now.rows.length+' saved servers are listed');kept=now;return;}
 const lost=kept.rows.filter(r=>!now.rows.some(n=>n.key===r.key&&(n.cut||!r.cut))).map(r=>r.key);
 check(lost.length===0,what+': every saved server is still there'+(lost.length?', but not '+lost.join(', '):''));
 for(const k of ['theme','timeFormat','motion']){check((now.ui||{})[k]===(kept.ui||{})[k],what+': the '+k+' setting is kept');}
}

// --- a job: a small drive of this computer, copied through its agent to its Target Service ---
let job=null,receiver=null;const copies=path.join(process.env.SystemDrive+'\\','SIMM-Copies'),disk=path.join(temp,'source.vhdx');
async function startJob(){
 const script=path.join(temp,'dp.txt');
 fs.writeFileSync(script,'create vdisk file="'+disk+'" maximum=8192 type=expandable\r\nselect vdisk file="'+disk+'"\r\nattach vdisk\r\ncreate partition primary\r\nformat fs=ntfs quick label=SOURCE\r\nassign letter=S\r\n');
 execFileSync('diskpart.exe',['/s',script],{stdio:'inherit'});
 fs.writeFileSync('S:\\data.bin',crypto.randomBytes(500*1048576));
 const here=await api('/api/repl/agent',{action:'install-here'});say('Agent installed on '+here.server+' '+here.address+':'+here.port);
 const added=await api('/api/repl/agent',{action:'add',address:here.address+':'+here.port,thumbprint:here.thumbprint,key:here.key});
 const disks=(await api('/api/repl/agent',{action:'disks',id:added.id})).disks;fs.writeFileSync(path.join(out,'disks.json'),JSON.stringify(disks,null,1));
 const d=disks.find(x=>(x.volumes||[]).some(v=>(v.mounts||[]).some(m=>/^S:/i.test(m))));if(!d){throw Error('The agent does not list drive S:');}
 fs.mkdirSync(copies,{recursive:true});
 await api('/api/vmware/receiver',{action:'start',folder:copies,firewall:true});receiver=(await state()).vmware.receiver;await api('/api/vmware/receiver',{action:'service-on'});
 const saved=await api('/api/repl/job',{agent:added.id,action:'save',local:true,folder:copies,spec:{name:'Rehearsal',disks:[{source:d.id,target:'rehearsal.vhdx'}],intervalMinutes:0,throttle:{limitMbps:25},compress:false,allowLive:true}});
 job={agent:added.id,id:saved.job.spec.id};
}
async function jobNow(){
 const s=await api('/api/repl/state'),r=s.agents.find(x=>x.id===job.agent)||{live:{}},j=((r.live||{}).jobs||[]).find(x=>x.spec.id===job.id);
 return {version:r.live.version,reachable:r.live.reachable,status:j?j.status:null};
}
const sent=j=>((j.status.disks||[])[0]||{}).sent||0;
const said=j=>j.status?j.status.state+', '+j.status.rounds+' rounds, '+Math.round(sent(j)/1048576)+' MB of the disk sent in this round, '+(j.status.lastError||j.status.message||''):'no job';
const service=()=>JSON.parse(ps("$s=Get-CimInstance Win32_Service -Filter \"Name='SIMMReceiver'\";$f=($s.PathName -replace '^\"([^\"]+)\".*$','$1');ConvertTo-Json -Compress @{state=$s.State;version=(Get-Item $f).VersionInfo.ProductVersion}"));
// Agent and Target Service follow the application, and the job goes on.
async function jobFollows(v,what){
 const before=(await until('the job to answer',async()=>{const j=await jobNow();return j.status?j:null;},120000)).status.rounds;
 const j=await until('the agent to update to '+v.version,async()=>{const j=await jobNow();return j.reachable&&j.version===v.version?j:null;},600000,3000).catch(async e=>{throw Error(e.message+': '+JSON.stringify(await jobNow()).slice(0,1500));});
 check(true,what+': the agent updated itself to '+j.version+' ('+said(j)+')');
 const after=await until('a round after the update',async()=>{const n=await jobNow();return n.status&&n.status.rounds>before&&!n.status.lastError?n:null;},300000,3000);
 check(true,what+': the job carried on ('+said(after)+')');
 // Versions without keepReceiverServiceCurrent leave the service as it was.
 if((native||live)&&v!==old){
  const s=await until('the Target Service to update to '+v.version,()=>{const s=service();return s.state==='Running'&&s.version===v.version?s:null;},600000,2000).catch(e=>{throw Error(e.message+': '+JSON.stringify(service()));});
  check(true,what+': the Target Service updated itself to '+s.version);
  const next=await until('a round through the updated Target Service',async()=>{const n=await jobNow();return n.status&&n.status.rounds>after.status.rounds&&!n.status.lastError?n:null;},300000,3000);
  check(true,what+': the job carried on through it ('+said(next)+')');
 }else{say('Target Service: '+JSON.stringify(service()));}
}

// --- updating ---
async function offerAndDownload(v){
 offer=v;
 await until('the update check',async()=>{const u=(await state()).update;if(u.latestVersion===v.version&&(u.canDownload||u.canInstall)){return true;}if(!u.checking){await api('/api/update/check',{manual:true,reason:'manual'}).catch(e=>say(e.message));}return false;},120000,2500);
 if(!(await state()).update.canInstall){await api('/api/update/download',{});}
 await until('the download of '+v.version,async()=>{const u=(await state()).update;if(u.status==='error'){throw Error(u.message);}return u.canInstall;},180000,1000);
}
// The application checks for updates by itself after it opens; a person waits for that too.
const press=route=>until(route+' to be taken',async()=>{try{await api(route,{stopCopies:true});return true;}catch(e){if(!/Wait for the current update check/.test(e.message)){press.refused=e;return true;}throw e;}},120000,2000).then(()=>{const e=press.refused;press.refused=null;if(e){throw e;}});
async function install(v){
 await offerAndDownload(v);const before=app.pid;await press('/api/update/install');
 await attach(v.version,before);await until('the install record',()=>{const r=JSON.parse(fs.readFileSync(path.join(root,'Health','last-update.json'),'utf8'));return r.status==='installed'&&r.target===v.version;},60000);
 check(sha(fs.readFileSync(target))===v.sha,'Installed '+v.version+' and it opened');
}

// --- the live app: the Target Service follows with and without running work ---
const log=()=>{try{return fs.readFileSync(path.join(root,'Logs','VMware.log'),'utf8');}catch{return '';}};
const waits='as soon as the copy running now ends';
async function liveApp(){
 check(log().includes(waits),'With a round running, the Target Service waited for its end');

 // The same start again: the published program and service, now between rounds.
 await api('/api/repl/job',{agent:job.agent,id:job.id,action:'pause'});await until('the job to pause',async()=>(await jobNow()).status.state==='paused',300000,2000);
 await close();
 ps("$s=Get-CimInstance Win32_Service -Filter \"Name='SIMMReceiver'\";$f=($s.PathName -replace '^\"([^\"]+)\".*$','$1');Stop-Service SIMMReceiver -Force;Copy-Item "+q(old.file)+' $f -Force;Start-Service SIMMReceiver');
 fs.copyFileSync(old.file,target);await open(old.version);
 check(service().version===old.version,'Between rounds: the Target Service starts at '+old.version+' again');

 // A drive copy that the Target Service makes with an account of its own.
 const password='Rh-'+crypto.randomBytes(12).toString('hex')+'!',host=os.hostname(),user=host+'\\rehearse',copyDisk=path.join(temp,'copy.vhdx'),script=path.join(temp,'dp2.txt');
 ps('New-LocalUser -Name rehearse -Password (ConvertTo-SecureString '+q(password)+" -AsPlainText -Force)|Out-Null;Add-LocalGroupMember -SID S-1-5-32-544 -Member rehearse;New-ItemProperty 'HKLM:\\SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Policies\\System' -Name LocalAccountTokenFilterPolicy -Value 1 -PropertyType DWord -Force|Out-Null");
 fs.writeFileSync(script,'create vdisk file="'+copyDisk+'" maximum=8192 type=expandable\r\nselect vdisk file="'+copyDisk+'"\r\nattach vdisk\r\ncreate partition primary\r\nformat fs=ntfs quick label=COPY\r\nassign letter=T\r\n');
 execFileSync('diskpart.exe',['/s',script],{stdio:'inherit'});
 const paired=await api('/api/repl/targets',{action:'add',address:'127.0.0.1:'+receiver.port,thumbprint:receiver.thumbprint,code:receiver.code});
 const drives='/api/repl/volsync?target='+encodeURIComponent(paired.id);
 await api(drives,{action:'read',source:host,user,password,remember:true,replace:true});
 for(const p of (await api(drives)).plan.pairs){if(p.dest&&!p.system&&p.letter!=='S'){await api(drives,{action:'set',letter:p.letter,dest:''});}}
 await api(drives,{action:'set',letter:'S',dest:'T:\\'});
 const copied=async file=>{
  const began=new Date().toISOString();await api(drives,{action:'sync',letters:['S']});let last='';
  return until('the drive copy to end',async()=>{const v=await api(drives),p=v.plan.pairs.find(x=>x.letter==='S');last=JSON.stringify(p);return !v.running&&p.lastOk>began&&fs.existsSync('T:\\'+file);},300000,2000).catch(e=>{throw Error(e.message+': '+last.slice(0,1500));});
 };
 await copied('data.bin');check(sha(fs.readFileSync('T:\\data.bin'))===sha(fs.readFileSync('S:\\data.bin')),'The Target Service copied drive S: with an account of its own');

 const seen=log().length;await install(a);await keeps('Updated again, between rounds');
 const s=await until('the Target Service to update to '+a.version,()=>{const s=service();return s.state==='Running'&&s.version===a.version?s:null;},180000,2000).catch(e=>{throw Error(e.message+': '+JSON.stringify(service()));});
 check(!log().slice(seen).includes(waits),'Between rounds: the Target Service updated to '+s.version+' without waiting');
 await until('the account of the drive copy',async()=>(await api(drives)).hasPassword,90000,2000);check(true,'The updated Target Service still has the account of the drive copy');
 fs.writeFileSync('S:\\after.txt','after the update');await copied('after.txt');check(true,'The drive copy goes on with that account after the update');

 const r=(await jobNow()).status.rounds;await api('/api/repl/job',{agent:job.agent,id:job.id,action:'resume'});
 const next=await until('a round after the update',async()=>{const n=await jobNow();return n.status&&n.status.rounds>r&&!n.status.lastError?n:null;},300000,3000);
 check(true,'The disk job goes on through the updated Target Service ('+said(next)+')');
}

(async()=>{
 say('Published '+old.version+', then '+a.version+' and '+b.version+(native?' (native)':live?' (live app)':' (published versions: checks the rehearsal itself)'));
 fs.mkdirSync(path.dirname(target),{recursive:true});fs.copyFileSync(old.file,target);seed();await startFeed();
 await open(old.version);await window('browser',old.version);
 await api('/api/ui-settings',{theme:'dark',timeFormat:'24',motion:'off'}).catch(e=>say('Settings: '+e.message));
 await keeps(old.version);picture('1-published');
 await startJob();
 const first=await until('the first copy to run',async()=>{const j=await jobNow();return j.status&&sent(j)>30*1048576?j:null;},180000,2000).catch(async e=>{throw Error(e.message+': '+JSON.stringify(await jobNow()));});say('Job: '+said(first));

 // The published version updates while the first copy runs.
 await install(a);
 const during=await jobNow().catch(()=>null);say('Job after the update: '+(during?said(during):'no answer yet'));
 if(native){await window('native',a.version);check((await state()).nativeBuild===true&&!(await state()).update.testBuild,a.version+' is a normal release build');}
 await keeps('After the update to '+a.version);picture('2-updated');
 await jobFollows(a,'Update to '+a.version);

 if(live){await liveApp();}else{
 // An update whose new version ends as it opens goes back by itself.
 await offerAndDownload(b);let before=app.pid;
 // The new copy records itself just before it opens its window: that is when it ends.
 let killed=0;const killer=setInterval(()=>{try{const pid=recorded();if(!killed&&pid!==before&&alive(pid)){process.kill(pid);killed=pid;clearInterval(killer);}}catch{}},10);
 await press('/api/update/install');await until('the new version to be ended',()=>killed,120000,50);await until('it to end',()=>!alive(killed),15000,50);await attach(a.version,before,300000);
 check(killed!==app.pid,'The new version was ended while it opened');
 check(sha(fs.readFileSync(target))===a.sha,'The failed update put '+a.version+' back');
 const failed=await until('the reason',async()=>{const u=(await state()).update;return u.notice?u:null;},30000);
 check(failed.installFailed&&failed.canInstall,'It says why and offers to try again: '+failed.notice);
 if(native){await window('native','After the failed update');}
 await keeps('After the failed update');picture('3-failed-update');

 await install(b);if(native){await window('native',b.version);}
 await keeps('After the update to '+b.version);picture('4-newer');
 await jobFollows(b,'Update to '+b.version);

 if(native){
  // Go back, one version at a time from the kept copy.
  check((await state()).update.previousVersion===a.version,'Settings, Updates offers to go back to '+a.version);
  before=app.pid;await press('/api/update/back');await attach(a.version,before);
  check(sha(fs.readFileSync(target))===a.sha,'Went back to '+a.version);await window('native','Back on '+a.version);
  check((await state()).update.remind==='download:'+b.version,'The update bar leaves '+b.version+' out until tomorrow');
  await keeps('Back on '+a.version);

  // The earlier interface inside the same program.
  await api('/api/ui-settings',{window:'browser'});await close();await open(a.version);await window('browser','Settings choose the browser window');
  picture('5-browser-window');await api('/api/ui-settings',{window:''});await close();
  // A native window that ends the program as it opens.
  spawn(target,[],{env,detached:true,stdio:'ignore'}).unref();await until('the window to open',()=>fs.existsSync(mark),60000,20);const dying=recorded();ps('Stop-Process -Force -Id '+dying);await until('it to end',()=>!alive(dying),15000);
  check(fs.existsSync(mark),'The program ended while its window opened');
  await open(a.version);await window('browser','The next start after that');check(/stopped while it was opening/.test((await state()).windowNotice||''),'It says why the browser window opened');
  await close();await open(a.version);await window('native','The start after that');await sleep(9000);check(!fs.existsSync(mark),'A window that stays open leaves no mark');await close();
 }
 // Published version, native build, and back to the published version.
 if(native){
  // The kept copy is the newer one now, so start again from the published program.
  fs.copyFileSync(old.file,target);await open(old.version);await window('browser','The published version on the same data');await keeps('The published version again');
  await install(a);await window('native','Updated again');
  check((await state()).update.previousVersion===old.version,'Settings, Updates offers to go back to the published '+old.version);
  before=app.pid;await press('/api/update/back');await attach(old.version,before);await window('browser','Back on the published version');
  check(sha(fs.readFileSync(target))===old.sha,'Went back to the published '+old.version);await keeps('Back on the published version');picture('6-back');
  const j=await until('the job',async()=>{const n=await jobNow();return n.reachable&&n.status?n:null;},120000,3000);const r=j.status.rounds;
  const next=await until('a round on the published version',async()=>{const n=await jobNow();return n.status&&n.status.rounds>r&&!n.status.lastError?n:null;},300000,3000);
  check(true,'The job goes on with the agent at '+next.version+' ('+said(next)+')');
 }
 }
 // The copy is whole: the same file, read from the target disk.
 const service0=service();say('Target Service: '+JSON.stringify(service0));
 const want=sha(fs.readFileSync('S:\\data.bin'));
 await api('/api/repl/job',{agent:job.agent,id:job.id,action:'pause'});await until('the job to pause',async()=>(await jobNow()).status.state==='paused',120000,2000);
 await close();
 const after=await until('the Target Service to take over',()=>{const s=service();return s.state==='Running'?s:null;},60000,2000);
 check(true,'The Target Service (version '+after.version+') keeps receiving once the application is closed');
 ps('Stop-Service SIMMReceiver -Force;Dismount-DiskImage -ImagePath '+q(disk));
 const copy=ps('(Get-ChildItem '+q(copies)+' -Recurse -Filter rehearsal*.vhdx|Select-Object -First 1).FullName');
 const letter=ps('$d=Mount-DiskImage -ImagePath '+q(copy)+' -Access ReadOnly -PassThru|Get-DiskImage|Get-Disk;($d|Get-Partition|Get-Volume|Where-Object{$_.FileSystemLabel -eq "SOURCE"}).DriveLetter');
 check(letter&&sha(fs.readFileSync(letter+':\\data.bin'))===want,'The copied disk opens and its file is the same as the source');
 report.result='passed';
})().catch(e=>{report.result='failed';report.error=e.stack;console.error(e.stack);picture('failed');process.exitCode=1;}).finally(()=>{
 try{stopFeed();}catch(e){say('Feed: '+e.message);}
 report.asked=asked;fs.writeFileSync(path.join(out,'report.json'),JSON.stringify(report,null,1));
 for(const [from,to] of [[path.join(root,'Logs'),'Logs'],[path.join(root,'Health'),'Health'],[path.join(process.env.ProgramData,'Server Inventory and Migration Manager Agent'),'ProgramData']]){try{fs.cpSync(from,path.join(out,to),{recursive:true,filter:s=>fs.statSync(s).isDirectory()||/\.(log|txt)$|last-update\.json$/i.test(s)});}catch(e){say('No '+to+': '+e.code);}}
 try{for(const f of ['Updates.log','VMware.log']){const p=path.join(out,'Logs',f);if(process.exitCode&&fs.existsSync(p)){console.log('--- '+f+'\n'+fs.readFileSync(p,'utf8').split('\n').slice(-60).join('\n'));}}}catch{}
 setTimeout(()=>process.exit(),2000).unref();
});
