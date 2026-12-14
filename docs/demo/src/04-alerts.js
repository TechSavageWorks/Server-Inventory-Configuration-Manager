/* Alerts (rule 107): one fictional e-mail channel and one Teams channel, a
   rule for failures and cutovers, quiet hours on the e-mail channel and a
   short list of what was sent. Send test answers at once; nothing leaves the
   page. Fictional names and addresses only. */
(function(){
'use strict';
var X=window.__DEMO_INTERNAL__,on=X.on,ok=X.ok,bad=X.bad,now=X.now,iso=X.iso;
var NAMES=['password','clientSecret','refreshToken','url','headerValue','signingKey'];
var events=[
 {id:'jobfailed',title:'Job or copy failed',desc:'A replication job, a migration plan\'s round, a Move VMs copy, a conversion, a restore or a file share step failed.',severity:'error'},
 {id:'rpo',title:'Copy older than its RPO',desc:'The newest whole copy is older than the job\'s RPO, or a plan VM\'s last sync is older than twice its interval.',severity:'warning'},
 {id:'cutoverdone',title:'Cutover done',desc:'A server or VM was cut over.',severity:'success'},
 {id:'cutoverfailed',title:'Cutover failed',desc:'A cutover stopped with an error.',severity:'error'},
 {id:'testready',title:'Test ready',desc:'A test VM or test failover is running and can be checked.',severity:'info'},
 {id:'verifyfailed',title:'Verification failed',desc:'The checks that keep running after a Hyper-V build found a new failure.',severity:'error'},
 {id:'agentoffline',title:'Agent offline',desc:'A replication agent has not answered for the set number of minutes.',severity:'error'},
 {id:'cleared',title:'Problem cleared',desc:'A row that was failed, behind or offline is back to normal.',severity:'success'}];
var settings={enabled:true,repeatMinutes:60,offlineMinutes:5,
 channels:[
  {id:'demomail0000001',name:'Service desk',kind:'smtp',enabled:true,host:'smtp.office365.com',port:587,security:'starttls',from:'alerts@example.com',to:['servicedesk@example.com'],auth:'microsoft',user:'alerts@example.com',tenant:'organizations',clientId:'3f2a7c10-0000-4000-8000-00000000a1e7',oauthUser:'alerts@example.com',oauthAt:iso(now()-5*86400000),quiet:{enabled:true,start:'22:00',end:'07:00',days:[],urgent:true}},
  {id:'demoteams000001',name:'Migration channel',kind:'teams',enabled:true,urlHint:'https://example.webhook.office.com/…',quiet:{enabled:false,start:'22:00',end:'07:00',days:[],urgent:true}}],
 rules:[{id:'demorule0000001',name:'Failures, cutovers and tests',enabled:true,events:['jobfailed','rpo','cutoverdone','cutoverfailed','testready','verifyfailed','agentoffline'],plans:[],match:'',channels:['demomail0000001','demoteams000001']}]};
var secrets={demomail0000001:{refreshToken:'x'},demoteams000001:{url:'x'}};
var history=[
 {time:iso(now()-50*60000),channel:'demoteams000001',name:'Migration channel',subject:'[SIMM] Cutover done: APP01',kinds:['cutoverdone'],count:1,result:'sent'},
 {time:iso(now()-55*60000),channel:'demomail0000001',name:'Service desk',subject:'[SIMM] Cutover done: APP01',kinds:['cutoverdone'],count:1,result:'sent'},
 {time:iso(now()-9*3600000),channel:'demomail0000001',name:'Service desk',subject:'[SIMM] 3 alerts',kinds:['testready','rpo','cleared'],count:3,result:'sent'},
 {time:iso(now()-14*3600000),channel:'demomail0000001',name:'Service desk',subject:'[SIMM] Copy older than its RPO: FS01',kinds:['rpo'],count:1,result:'held'}];
var oauth=null;
// The modal covers the normal demo badge. Keep this reminder visible inside it.
window.addEventListener('load',function(){
 var form=document.getElementById('alMailFields');
 var warning=document.createElement('div');
 warning.className='al-summary';
 warning.textContent='Demo only. Use fictional details. Sign-in and email delivery are simulated.';
 form.before(warning);
 if(new URLSearchParams(location.search).get('example')==='alert-email'){
  document.getElementById('alertsBell').click();
 }
},{once:true});
function problem(c,s){if(c.kind==='smtp'){if(c.auth==='password'&&!s.password){return 'Type the password or app password.';}if((c.auth==='microsoft'||c.auth==='google')&&!s.refreshToken){return 'Sign in with '+(c.auth==='microsoft'?'Microsoft':'Google')+' first.';}return '';}return s.url?'':'Paste the webhook address.';}
function view(){
 var chans=settings.channels.map(function(c){var s=secrets[c.id]||{},has={};NAMES.forEach(function(n){has[n]=!!s[n];});var x=JSON.parse(JSON.stringify(c));x.has=has;x.problem=problem(c,s);x.held=0;x.quietNow=false;return x;});
 return ok({alerts:{mailProviders:{m365:true,gmail:true},accents:[{id:'blue',name:'Blue'},{id:'purple',name:'Purple'}],
  settings:{enabled:settings.enabled,repeatMinutes:settings.repeatMinutes,offlineMinutes:settings.offlineMinutes,channels:chans,rules:settings.rules},events:events,history:history.slice(0,50),queued:0,oauth:oauth||undefined},
  plans:[{id:'demo-plan-1',name:'Wave 1 - file and print'},{id:'demo-plan-2',name:'Wave 2 - line of business'}],computer:X.COMPUTER,redirect:{microsoft:'http://localhost',google:'http://127.0.0.1'}});
}
on('/api/alerts',function(){return view();});
// Keep a simulated sign-in only while the same sending account is selected.
function sameLogin(a,b){
 if(!a||a.kind!==b.kind){return false;}
 if(b.kind!=='smtp'){return true;}
 if(!!a.cloudMail!==!!b.cloudMail||a.auth!==b.auth||a.user!==b.user){return false;}
 if(String(a.tenant||'').toLowerCase()!==String(b.tenant||'').toLowerCase()){return false;}
 return b.cloudMail||(a.clientId===b.clientId&&String(a.host).toLowerCase()===String(b.host).toLowerCase()&&
  a.port===b.port&&a.security===b.security&&(!!a.user||a.from===b.from));
}
on('/api/alerts/save',function(q){var d=q.data||{};var chans=d.channels||[];
 for(var i=0;i<chans.length;i++){var c=chans[i];if(c.kind==='smtp'&&!c.cloudMail&&!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(c.from||'')){return bad((c.name||'E-mail')+': type the sender\'s e-mail address, for example alerts@example.com.');}}
 chans.forEach(function(c){
  var previous=settings.channels.find(function(x){return x.id===c.id;});
  var s=sameLogin(previous,c)?(secrets[c.id]||{}):{};
  (c.clear||[]).forEach(function(n){delete s[n];});
  var sec=c.secrets||{};
  // The demo needs only a flag to show which fields were set.
  NAMES.forEach(function(n){
   if(!sec[n]||n==='refreshToken'){return;}
   s[n]='x';
   if(n==='url'){c.urlHint=String(sec[n]).replace(/^(https?:\/\/[^\/]+).*$/,'$1/…');}
  });
  if(!s.refreshToken){delete c.oauthUser;delete c.oauthAt;}
  secrets[c.id]=s;delete c.secrets;delete c.clear;});
 settings={enabled:!!d.enabled,repeatMinutes:d.repeatMinutes||60,offlineMinutes:d.offlineMinutes||5,channels:chans,rules:d.rules||[]};return view();});
on('/api/alerts/test',function(q){var c=settings.channels.filter(function(x){return x.id===q.data.channel;})[0];if(!c){return bad('Save the channel first.');}
 if(c.kind==='smtp'&&!(c.to||[]).length){return bad('Enter a fictional recipient for this demo.');}
 var p=problem(c,secrets[c.id]||{});if(p){return bad('The test was not sent: '+p);}
 var single=Object.prototype.hasOwnProperty.call(q.data,'recipient');
 if(single&&(c.kind!=='smtp'||c.to.indexOf(q.data.recipient)<0)){return bad('Choose a test address from the saved email recipients.');}
 var audience=single?q.data.recipient:(c.kind==='smtp'?c.to.join(', '):c.name);
 history.unshift({time:iso(),channel:c.id,name:c.name,subject:'[SIMM] Test message: Alert channel '+c.name,kinds:['test'],count:1,result:'sent',test:true});
 X.demoToast('Simulated test to '+audience+'. No message was sent.');
 return view();});
// The demo never opens a provider page or sends mail. Keep the chosen
// fictional sender on this channel and ignore cancelled or replaced requests.
on('/api/alerts/oauth',function(q){
 var id=q.data.channel,channel=settings.channels.find(function(c){return c.id===id;});
 if(!channel){return bad('Save this channel first.');}
 var request={channel:id,state:'waiting',started:iso(),message:'The demo will use a fictional mailbox.'};
 oauth=request;
 X.demoToast('Demo sign-in uses a fictional mailbox. No account is connected.');
 X.later(3000,function(){
  if(oauth!==request||request.state!=='waiting'){return;}
  var current=settings.channels.find(function(c){return c.id===id;});
  if(!current||!sameLogin(channel,current)){oauth=null;return;}
  var sender=current.auth==='google'?'google-alerts@example.com':'microsoft-alerts@example.com';
  current.oauthUser=current.user||sender;
  current.oauthAt=iso();
  secrets[id]=secrets[id]||{};
  secrets[id].refreshToken='x';
  oauth={channel:id,state:'done',message:'Demo sign-in complete.',started:request.started};
 });
 return ok({oauth:oauth});
});
on('/api/alerts/oauth/cancel',function(){if(oauth){oauth.state='failed';oauth.message='The sign-in was stopped.';}return ok();});
on('/api/alerts/mib',function(){X.demoToast('Demo: the MIB file would be saved where you choose.');return ok({path:'C:\\Reports\\SERVER-INVENTORY-MIGRATION-MIB.txt'});});
/* Automation (rule 227): API keys, the HTTPS listener and the PowerShell module. */
var api={listen:false,port:47443,network:false,keys:[{id:'demokey000000001',name:'Monitoring',access:'read',prefix:'mm_3f2a7c',created:iso(now()-3*86400000),lastUsed:iso(now()-4*60000)}],module:''};
function apiView(){var v={listen:api.listen,port:api.port,network:api.network,computer:X.COMPUTER,keys:api.keys,module:api.module};if(api.listen){v.listening=(api.network?'0.0.0.0':'127.0.0.1')+':'+api.port;v.thumbprint='5C:1E:00:DE:4D:0A:7B:21:9F:3E:44:12:AA:90:6B:3C:0D:58:E1:77:2F:64:93:B0:C8:15:7A:3E:49:D2:60:1F';v.localUrl='https://'+(api.network?X.COMPUTER:'localhost')+':'+api.port+'/api/v1';}return v;}
on('/api/automation',function(q){var d=q.data;if(q.method==='GET'||!d){return ok({automation:apiView()});}
 if(d.action==='createKey'){var k={id:'demokey'+Date.now(),name:d.name,access:d.access==='operate'?'operate':'read',prefix:'mm_'+Math.random().toString(16).slice(2,8),created:iso()};api.keys.push(k);return ok({key:k.prefix+'0000000000000000000000000000000000000000demo',made:k,automation:apiView()});}
 if(d.action==='removeKey'){api.keys=api.keys.filter(function(k){return k.id!==d.id;});return ok({automation:apiView()});}
 if(d.action==='listener'){if(d.listen&&(d.port<1024||d.port>65535)){return bad('The listener was not changed: choose a port from 1024 to 65535.');}api.listen=!!d.listen;api.network=!!d.network&&api.listen;if(d.port){api.port=d.port;}return ok({automation:apiView()});}
 if(d.action==='installModule'||d.action==='saveModule'){api.module='C:\\Users\\admin\\Documents\\WindowsPowerShell\\Modules\\MigrationManager';X.demoToast('Demo: the PowerShell module would be written now.');return ok({folder:api.module,automation:apiView()});}
 return bad('That action is not known.');});
on('/api/alerts/history/clear',function(){history=[];return view();});
})();
