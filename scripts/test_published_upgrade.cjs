/* Disposable hosted Windows test of the supported manual replacement route.
   Close the old app, copy the signed public download over the old file, and
   open the same shortcut. This scenario does not test in-app install or rollback. */
const fs=require('fs'),fsp=fs.promises,path=require('path'),os=require('os'),crypto=require('crypto');
const {spawn,execFileSync}=require('child_process');
const {chromium}=require('playwright');
const reuseIndex=process.argv.indexOf('--reuse-passed-timer-evidence');
const reuseEvidence=reuseIndex>=0?JSON.parse(fs.readFileSync(process.argv[reuseIndex+1],'utf8')):null;
const expected=fs.readFileSync('src/app/main.go','utf8').match(/appVersion\s*=\s*"([\d.]+)"/)[1];
const repo='https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager';
// Pin the starting and replacement versions separately from the live feed.
const directSHA256='0a7f80a384746da0ed7cd6b748f6ef2dc6105d52f44f76fc4bd15d48d58779c6';
const oldVersion='3.6.47',oldSHA256='5173111540bab22c1107d71a483cebe8f4fc425e3748c2767095fa2579cc22e0';
const helperHealthMs=240000; // update.go helperHealthTimeout
const exeName='Server-Inventory-Configuration-Manager.exe';
const report={route:'manual replacement, no update helper',expected,previous:oldVersion,started:new Date().toISOString(),checks:[],limitations:['UAC consent transitions were not exercised.','Playwright drives the application page alongside its visible native Edge window; physical desktop interaction was not performed.','Offline, HTTP failure, rate limiting, ETag and malicious-file cases use deterministic native Go tests.','Legacy Windows Server versions and every server-role collector were not exercised.']};
const suiteRoot=path.resolve('build','published-upgrade-work');
const tempRoot=path.join(os.tmpdir(),'SICM-Published-'+crypto.randomUUID());
let browser;let page;let installingLegacy=false;let confirmingInstall=false;const unexpectedDialogs=[];const legacyShutdownDialogs=[];const desktopTestFiles=[];
function check(condition,message){if(!condition)throw Error(message);report.checks.push({name:message,result:'passed',time:new Date().toISOString()});console.log('PASS: '+message);}
async function until(fn,timeout=60000){const deadline=Date.now()+timeout;let last;while(Date.now()<deadline){try{const v=await fn();if(v)return v;}catch(e){last=e;}await new Promise(r=>setTimeout(r,250));}throw Error('Timed out: '+(last?.message||fn.toString().slice(0,140)));}
async function get(url){const r=await fetch(url);if(!r.ok)throw Error('HTTP '+r.status+' '+url);return Buffer.from(await r.arrayBuffer());}
const sha=b=>crypto.createHash('sha256').update(b).digest('hex');
function envFor(name){const data=path.join(tempRoot,name);fs.mkdirSync(path.join(data,'Temp'),{recursive:true});return {...process.env,LOCALAPPDATA:path.join(data,'LocalAppData'),TEMP:path.join(data,'Temp'),TMP:path.join(data,'Temp')};}
const appRoot=e=>path.join(e.LOCALAPPDATA,'Server Inventory Configuration Manager');
function powershell(text){return execFileSync('powershell.exe',['-NoLogo','-NoProfile','-NonInteractive','-Command',text],{encoding:'utf8'}).trim();}
const psQuote=s=>"'"+s.replaceAll("'","''")+"'";
function nativeBrowserProfile(env,url){const p=new URL(url).searchParams;return path.join(appRoot(env),'Runtime','Browser-'+(p.get('profile')||p.get('token')));}
function nativeBrowserProcesses(profile){
 const raw=powershell("ConvertTo-Json -Compress -InputObject @(Get-CimInstance Win32_Process -Filter \"Name='msedge.exe' OR Name='chrome.exe'\" | Select-Object ProcessId,CommandLine)");
 const escaped=profile.replace(/[.*+?^${}()|[\]\\]/g,'\\$&');
 const match=new RegExp('(?:^|\\s)"?--user-data-dir=(?:"'+escaped+'"|'+escaped+'(?:"|(?=\\s|$)))','i');
 return JSON.parse(raw||'[]').filter(p=>p.CommandLine&&match.test(p.CommandLine));
}

function nativeWindowGeometry(profile,move=false){
 const ids=nativeBrowserProcesses(profile).map(p=>p.ProcessId);if(!ids.length)throw Error('No owned native browser process found');
 const source=`using System;using System.Text;using System.Runtime.InteropServices;
 public static class SicmGeometryProbe {
 [StructLayout(LayoutKind.Sequential)] public struct Point {public int X,Y;}
 [StructLayout(LayoutKind.Sequential)] public struct Rect {public int Left,Top,Right,Bottom;}
 [StructLayout(LayoutKind.Sequential)] public struct Placement {public uint Length,Flags,ShowCmd;public Point Min,Max;public Rect Bounds;}
 public delegate bool EnumProc(IntPtr h,IntPtr l);
 [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc callback,IntPtr l);
 [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
 [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h,out uint pid);
 [DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern int GetWindowText(IntPtr h,StringBuilder text,int length);
 [DllImport("user32.dll")] public static extern bool GetWindowPlacement(IntPtr h,ref Placement p);
 [DllImport("user32.dll")] public static extern bool SetWindowPlacement(IntPtr h,ref Placement p);
 public static IntPtr FindOwned(int[] ids){IntPtr found=IntPtr.Zero;EnumWindows(delegate(IntPtr h,IntPtr l){uint pid;GetWindowThreadProcessId(h,out pid);if(!IsWindowVisible(h)||Array.IndexOf(ids,(int)pid)<0)return true;var title=new StringBuilder(512);GetWindowText(h,title,512);if(title.ToString().IndexOf("Server Inventory Configuration Manager",StringComparison.OrdinalIgnoreCase)<0&&title.ToString().IndexOf("Server Inventory and Migration Manager",StringComparison.OrdinalIgnoreCase)<0)return true;found=h;return false;},IntPtr.Zero);return found;}
 }`;
 const ps='Add-Type -TypeDefinition '+psQuote(source)+';$h=[SicmGeometryProbe]::FindOwned(@('+ids.join(',')+'));if($h -eq [IntPtr]::Zero){throw "Owned native application window not found"};$w=New-Object SicmGeometryProbe+Placement;$w.Length=44;if(-not [SicmGeometryProbe]::GetWindowPlacement($h,[ref]$w)){throw "Window probe failed"};$negative=New-Object SicmGeometryProbe+Placement;$negative.Bounds.Left=87;$legacy=$negative.Bounds.Left;'+(move?'$rect=New-Object SicmGeometryProbe+Rect;$rect.Left=87;$rect.Top=63;$rect.Right=987;$rect.Bottom=663;$w.Bounds=$rect;$w.Flags=4;$w.ShowCmd=1;if(-not [SicmGeometryProbe]::SetWindowPlacement($h,[ref]$w)){throw "Window move failed"};':'')+'ConvertTo-Json -Compress -InputObject @{Left=$w.Bounds.Left;Top=$w.Bounds.Top;Right=$w.Bounds.Right;Bottom=$w.Bounds.Bottom;ShowCmd=$w.ShowCmd;Handle=$h.ToInt64();LegacyNestedWriteValue=$legacy;RequestSent=$'+(move?'true':'false')+'}';
 return JSON.parse(powershell(ps));
}
// A current build persists public routing metadata only. This integration
// test runs in the same elevated session, just like the application.
const desktopHeaders=new Map();
async function desktopRequest(url,route,method='GET'){
 const parsed=new URL(url);
 if(parsed.protocol!=='http:'||parsed.hostname!=='127.0.0.1'||!parsed.port)throw Error('Invalid local application URL');
 if(!desktopHeaders.has(url)){
  let token=parsed.searchParams.get('token'); // legacy published application
  if(!token){
   const page=await fetch(parsed,{redirect:'error'});
   const match=/var token = '([0-9A-Fa-f]{48})'/.exec(await page.text());
   if(!page.ok||!match)throw Error('Run the test as administrator in the application session');
   token=match[1];
  }
  desktopHeaders.set(url,{'X-App-Token':token});
 }
 return fetch(new URL(route,parsed),{method,headers:desktopHeaders.get(url),redirect:'error'});
}
async function openDesktop(page,url){
 if(new URL(url).searchParams.has('profile')){
  // Playwright owns a separate sandbox. Supply the authenticated document
  // from the elevated test runner rather than authorizing its entire browser.
  await page.route(url,async route=>{
   const response=await fetch(url,{redirect:'error'});
   await route.fulfill({status:response.status,headers:Object.fromEntries(response.headers),body:await response.text()});
  },{times:1});
 }
 await page.goto(url);
}
async function urlFor(env,old=false,prior=''){
 const p=old?path.join(env.TEMP,'Server-Inventory-Configuration-Exporter-URL.txt'):path.join(appRoot(env),'Runtime','application-url.txt');
 return until(async()=>{const u=(await fsp.readFile(p,'utf8')).trim();if(u===prior)return false;const r=await desktopRequest(u,'/api/state');return r.ok?u:false;},prior?helperHealthMs:60000);
}
async function state(url){return (await desktopRequest(url,'/api/state')).json();}
async function stopApp(env){try{const h=JSON.parse(await fsp.readFile(path.join(appRoot(env),'Health','current.json'),'utf8'));execFileSync('taskkill.exe',['/PID',String(h.pid),'/T','/F'],{stdio:'ignore'});}catch{}}
async function seedSettings(env){const p=path.join(appRoot(env),'Settings','settings.json');await fsp.mkdir(path.dirname(p),{recursive:true});const output=path.join(suiteRoot,'User Reports');await fsp.mkdir(output,{recursive:true});const b=Buffer.from(JSON.stringify({output_root:output},null,2));await fsp.writeFile(p,b);return {path:p,bytes:b,output};}
async function nativeProcess(exe,args,env){const child=spawn(exe,args,{env,windowsHide:true,stdio:'ignore'});return new Promise((resolve,reject)=>{child.on('error',reject);child.on('exit',resolve);});}
(async()=>{
 await fsp.mkdir(suiteRoot,{recursive:true});await fsp.mkdir(tempRoot,{recursive:true});
 const manifest=JSON.parse((await get(repo+'/releases/latest/download/update-manifest.json')).toString('utf8').replace(/^\uFEFF/,''));
 check(manifest.version===expected,'Public updater feed selects the expected new release');
 const oldBytes=await get(repo+'/releases/download/v'+oldVersion+'/'+exeName);
 check(sha(oldBytes)===oldSHA256,'Previous executable matches the published v'+oldVersion+' checksum');
 const directUrl=repo+'/releases/download/v'+expected+'/'+exeName;
 check([directUrl,directUrl.replace('/TechSavageWorks/','/TechSavage1989/')].includes(manifest.asset.url)&&manifest.asset.sha256.toLowerCase()===directSHA256,'Manifest points to the exact verified public replacement');
 const newBytes=await get(directUrl);check(sha(newBytes)===manifest.asset.sha256,'Published new executable matches its manifest checksum');
 const env=envFor('upgrade');const saved=await seedSettings(env);const target=path.join(suiteRoot,exeName);await fsp.writeFile(target,oldBytes);
 const manualFile=path.join(suiteRoot,'signed-download',exeName);
 await fsp.mkdir(path.dirname(manualFile),{recursive:true});
 await fsp.writeFile(manualFile,newBytes);
 const confirmPublished=async (p,version,digest)=>{
  const details=JSON.parse(powershell('$p='+psQuote(p)+';$s=Get-AuthenticodeSignature -LiteralPath $p;$v=[Diagnostics.FileVersionInfo]::GetVersionInfo($p);ConvertTo-Json -Compress -InputObject @{valid=($s.Status -eq "Valid");timestamp=($null -ne $s.TimeStamperCertificate);publisher=$s.SignerCertificate.GetNameInfo([System.Security.Cryptography.X509Certificates.X509NameType]::SimpleName,$false);version=$v.FileVersion;productVersion=$v.ProductVersion;product=$v.ProductName;file=$v.OriginalFilename}'));
  check(sha(await fsp.readFile(p))===digest && details.valid&&details.timestamp&&details.publisher==='James Paull'&&details.product==='Server Inventory Configuration Manager'&&details.file===exeName&&details.version===version&&details.productVersion===version,'Authenticode, timestamp, product, version and SHA-256 for '+version+' in '+path.basename(path.dirname(p)));
 };
 await confirmPublished(target,oldVersion,oldSHA256);
 await confirmPublished(manualFile,expected,directSHA256);
 const shortcut=path.join(suiteRoot,'Server Inventory Configuration Manager.lnk');
 powershell('$s=(New-Object -ComObject WScript.Shell).CreateShortcut('+psQuote(shortcut)+');$s.TargetPath='+psQuote(target)+';$s.WorkingDirectory='+psQuote(suiteRoot)+';$s.IconLocation='+psQuote(target+',0')+';$s.Save()');
 const desktop=powershell("[Environment]::GetFolderPath('Desktop')");if(!desktop)throw Error('No native user desktop');await fsp.mkdir(desktop,{recursive:true});
 const desktopShortcut=path.join(desktop,'SICM-icon-validation-'+crypto.randomUUID()+'.lnk');
 const unrelatedShortcut=path.join(desktop,'SICM-unrelated-validation-'+crypto.randomUUID()+'.lnk');desktopTestFiles.push(desktopShortcut,unrelatedShortcut);
 const historicalIcon=path.join(suiteRoot,'previous-desktop-icon.ico');await fsp.copyFile('baseline/v3.0.10/icons/favicon.ico',historicalIcon);
 const desktopProperties=p=>JSON.parse(powershell('$s=(New-Object -ComObject WScript.Shell).CreateShortcut('+psQuote(p)+');ConvertTo-Json -Compress -InputObject @{target=$s.TargetPath;arguments=$s.Arguments;workingDirectory=$s.WorkingDirectory;description=$s.Description;windowStyle=$s.WindowStyle;hotkey=$s.Hotkey;icon=$s.IconLocation}'));
 for(const [p,exe] of [[desktopShortcut,target],[unrelatedShortcut,process.env.ComSpec]]){
  powershell('$s=(New-Object -ComObject WScript.Shell).CreateShortcut('+psQuote(p)+');$s.TargetPath='+psQuote(exe)+';$s.WorkingDirectory='+psQuote(suiteRoot)+';$s.Description="Preserved desktop link";$s.IconLocation='+psQuote(historicalIcon+',0')+';$s.Save()');
 }
 const oldDesktop=desktopProperties(desktopShortcut),unrelatedDesktopBytes=await fsp.readFile(unrelatedShortcut);
 spawn('powershell.exe',['-NoProfile','-NonInteractive','-Command','Start-Process -FilePath '+psQuote(shortcut)],{env,stdio:'ignore'});
 const oldURL=await urlFor(env,oldVersion==='3.2.0');check((await state(oldURL)).appVersion===oldVersion,'Previous executable starts through the desktop shortcut');
 browser=await chromium.launch({channel:'msedge',headless:true});page=await browser.newPage({viewport:{width:1440,height:1000}});
 page.on('dialog',async d=>{
  if(confirmingInstall&&d.type()==='confirm'&&d.message().startsWith('Install ')){confirmingInstall=false;await d.accept();return}
  // The unmodified published legacy HTML can alert during shutdown. Record this
  // known regression explicitly; no dialog from the fixed page is exempted.
  if(installingLegacy&&d.type()==='alert'&&d.message()==='Request failed with status 0.'){legacyShutdownDialogs.push(d.message());await d.dismiss();return}
  unexpectedDialogs.push({type:d.type(),message:d.message()});await d.dismiss();
 });
 await openDesktop(page,oldURL);await page.locator('#updateDownloadButton').waitFor({state:'visible',timeout:420000});
 check(desktopProperties(desktopShortcut).icon!==oldDesktop.icon,'Previous published application repairs its desktop icon before the update');
 await until(async()=>{const s=await state(oldURL);return s.update.available&&s.update.canDownload});
 check((await state(oldURL)).update.latestVersion===expected,'Previous application automatically detects the newly published release');
 const ready=path.join(appRoot(env),'Updates','Ready',exeName);
 check(!fs.existsSync(ready),'No automatic download occurs before Download is clicked');
 const pref=path.join(appRoot(env),'Settings','interface.json');
 await checkMode(oldURL,'off','on');
 const existingChoice=await fsp.readFile(pref);
 const oldProfile=nativeBrowserProfile(env,oldURL);
 check(nativeBrowserProcesses(oldProfile).length>0,'Previous native application is active');
 await page.screenshot({path:'build/published-upgrade-before.png'});
 await page.goto('about:blank');
 await desktopRequest(oldURL,'/api/shutdown','POST');
 await until(async()=>!fs.existsSync(path.join(appRoot(env),'Runtime','application-url.txt'))&&nativeBrowserProcesses(oldProfile).length===0);
 check(sha(await fsp.readFile(target))===oldSHA256,'Old application closed with the original executable intact');
 await until(async()=>{await fsp.copyFile(manualFile,target);return true});
 await confirmPublished(target,expected,directSHA256);
 check((await fsp.readFile(saved.path)).equals(saved.bytes),'Replacing only the portable file leaves settings unchanged');
 spawn('powershell.exe',['-NoProfile','-NonInteractive','-Command','Start-Process -FilePath '+psQuote(shortcut)],{env,stdio:'ignore'});
 const newURL=await urlFor(env,false,oldURL);
 await openDesktop(page,newURL);
 const newNative=await until(async()=>{const p=nativeBrowserProcesses(nativeBrowserProfile(env,newURL));return p.length?p:false});
 const guest=newNative.find(p=>/(?:^|\s)--guest(?:\s|$)/.test(p.CommandLine));
 check(guest&&['--disable-extensions','--disable-sync','--no-first-run'].every(flag=>guest.CommandLine.includes(flag)),'Actual new native browser uses guest mode with extensions and sync disabled');
 const healthy=await until(async()=>{const h=JSON.parse(await fsp.readFile(path.join(appRoot(env),'Health','current.json'),'utf8'));return h.version===expected&&h.ui_ready&&h.visible_window_confirmed?h:false},helperHealthMs);
 check((await state(newURL)).appVersion===expected,'Same shortcut starts the manually replaced application');
 const desktopState=await until(async()=>{const s=desktopProperties(desktopShortcut);const iconPath=s.icon.replace(/,0$/,'');return iconPath.startsWith(path.join(appRoot(env),'Icons')+path.sep)&&fs.existsSync(iconPath)?{properties:s,iconPath}:false});
 const expectedICO=await fsp.readFile('src/app/favicon.ico');
 check((await fsp.readFile(desktopState.iconPath)).equals(expectedICO),'Actual user desktop shortcut now references the persistent approved icon');
 check(['target','arguments','workingDirectory','description','windowStyle','hotkey'].every(k=>desktopState.properties[k]===oldDesktop[k]),'Desktop icon repair preserves its target and all existing launch properties');
 check((await fsp.readFile(unrelatedShortcut)).equals(unrelatedDesktopBytes),'Unrelated desktop shortcut remains byte-identical');
 report.shellIcons=JSON.parse(execFileSync('powershell.exe',['-NoProfile','-NonInteractive','-File','scripts/Test-ShellIcon.ps1','-ExecutablePath',target,'-ShortcutPath',desktopShortcut,'-ExpectedIconPath',desktopState.iconPath],{encoding:'utf8'}));
 check(report.shellIcons.status==='passed','Windows Explorer resolves the approved rendered pixels for both the installed EXE and actual desktop shortcut');
 const iconMetadata=JSON.parse(fs.readFileSync('docs/verification/icon-verification.json','utf8'));
 const svg=await get(new URL('/app-icon.svg',newURL));
 check(sha(svg)===iconMetadata.source_sha256,'Updated application serves the exact editable SVG icon');
 const [favicon,png]=await Promise.all([get(new URL('/favicon.ico',newURL)),get(new URL('/app-icon.png',newURL))]);
 check(sha(favicon)===iconMetadata.assets['favicon.ico'].sha256&&sha(png)===iconMetadata.assets['app-icon.png'].sha256,'Application favicon and PNG match the SVG-derived icon assets');
 await until(async()=>page.locator('.brand-mark img').evaluate(img=>img.complete&&img.naturalWidth===512&&new URL(img.currentSrc).pathname==='/app-icon.svg'));
 check(true,'Visible application header loads the new vector icon');

 check(healthy.ui_ready&&healthy.visible_window_confirmed,'New application confirms a rendered interface and a visible owned native window');
 check((await fsp.readFile(saved.path)).equals(saved.bytes),'Inventory settings are preserved after opening the signed replacement');
 check(powershell('$s=(New-Object -ComObject WScript.Shell).CreateShortcut('+psQuote(shortcut)+');$s.TargetPath')===target,'Desktop shortcut target remains the same stable executable path');
 check(sha(await fsp.readFile(target))===directSHA256,'Running target is byte-identical to the pinned public download');
 await until(async()=>{const s=await state(newURL);return s.update.status==='current'});
 let last=(await state(newURL)).update.lastCheckUnixMs;
 check(!await page.locator('#updateBanner').isVisible(),'Update bar is hidden once the new executable is up to date');
 await page.locator('#helpMenuButton').click();await page.locator('#helpCheckUpdates').click();await until(async()=>{const s=await state(newURL);return s.update.lastCheckUnixMs>last});
 check(true,'Manual update check succeeds on the new executable');last=(await state(newURL)).update.lastCheckUnixMs;
 await page.locator('#updateCheckButton').click();await new Promise(r=>setTimeout(r,600));check((await state(newURL)).update.lastCheckUnixMs===last,'Short manual-check cooldown prevents another request');
 // The manual check runs inside the modal About and updates dialog; close it so later workspace clicks are not blocked.
 await page.locator('#aboutClose').click();check(!await page.locator('#aboutDialog').isVisible(),'About and updates dialog closes after the manual check');
 await until(async()=>!(await state(newURL)).update.checking);
 await page.screenshot({path:'build/published-upgrade-after.png'});
 check(!fs.existsSync(ready),'Manual replacement never staged an in-app install');
 // Close the automation page before stopping the native host, then launch the
 // same shortcut again to prove its actual post-upgrade launch behavior.
 await page.locator('#tabButtonDiscovery').click();await page.locator('[data-tool="server"]').click();
 // Since 3.5.15 Servers opens at the server list; What to collect holds the choices.
 await page.locator('[data-srv-mode="server"]:visible').click();
 await page.locator('#presetCore').click();
 await page.locator('#saveChoicesButton').click();
 await until(async()=>{const s=await state(newURL);return s.collectionPreferences&&s.collectionPreferences.options.inventoryCategories.length===12});
 const choicesPath=path.join(appRoot(env),'Settings','collection.json');
 const choicesBytes=await fsp.readFile(choicesPath);
 // Exercise the signed application through the settings that an operator uses.
 // The hosted runner has its own test directory and an isolated Windows profile.
 async function checkMode(url,from,to){
  await page.locator('#helpMenuButton').click();
  await page.locator('#helpSettings').click();
  const pick=page.locator('#strictSecuritySelect');
  await pick.waitFor({state:'visible'});
  const mode=async()=>((await state(url)).ui.strictSecurity===true?'on':'off');
  check(await pick.inputValue()===from && await mode()===from,
   'Saved setting matches the UI before changing it: '+from+' ('+(url===oldURL?'prior application':url===newURL?'replacement':'shortcut restart')+')');
  await pick.selectOption(to);
  await until(async()=>await mode()===to && await pick.inputValue()===to);
  const stored=JSON.parse(await fsp.readFile(pref,'utf8'));
  check(stored.schema===1 && (stored.strictSecurity===true)===(to==='on'),
   to==='on'?'The operator can enable Stricter security in Settings':'The operator can return to the standard migration workflow');
  await page.locator('#settingsClose').click();
 }
 check(JSON.parse(existingChoice).strictSecurity===true&&JSON.parse(await fsp.readFile(pref,'utf8')).strictSecurity===true,'Direct replacement preserves a previous operator opt-in');
 await checkMode(newURL,'on','off');
 check(JSON.parse(choicesBytes).options.includeSensitive===false,'Real updated application saves collection choices without persistent sensitive consent');
 const geometryPath=path.join(appRoot(env),'Settings','window.json');
 report.nativeWindowMoveRequest=nativeWindowGeometry(nativeBrowserProfile(env,newURL),true);
 if(!report.nativeWindowMoveRequest.RequestSent)throw Error('Native window move request was not sent');
 const expectedBounds={Left:87,Top:63,Right:987,Bottom:663};
 await until(async()=>{const g=nativeWindowGeometry(nativeBrowserProfile(env,newURL));report.nativeWindowAfterMove=g;return g&&Object.keys(expectedBounds).every(k=>g[k]===expectedBounds[k])});
 await until(async()=>{const g=JSON.parse(await fsp.readFile(geometryPath,'utf8'));report.savedWindowGeometry=g;return !g.maximized&&Object.keys(expectedBounds).every(k=>g.normal_bounds[k]===expectedBounds[k])});
 check(true,'Updated native window automatically saves its moved position and resized bounds');
 await page.goto('about:blank');
 await desktopRequest(newURL,'/api/shutdown','POST');
 await until(async()=>!fs.existsSync(path.join(appRoot(env),'Runtime','application-url.txt')));
 check((await fsp.readFile(desktopState.iconPath)).equals(expectedICO),'Desktop shortcut icon remains valid after the application and browser session close');
 spawn('powershell.exe',['-NoProfile','-NonInteractive','-Command','Start-Process -FilePath '+psQuote(shortcut)],{env,stdio:'ignore'});
 const shortcutURL=await urlFor(env);await openDesktop(page,shortcutURL);check((await state(shortcutURL)).appVersion===expected,'Existing desktop shortcut launches the updated executable');
 await until(async()=>{const g=nativeWindowGeometry(nativeBrowserProfile(env,shortcutURL));return g&&g.ShowCmd===1&&Object.keys(expectedBounds).every(k=>g[k]===expectedBounds[k])});
 check(true,'Real native window reopens from the stable shortcut at its saved size and position');
 await until(async()=>await page.locator('#profileName').textContent()==='Core server');
 check((await fsp.readFile(choicesPath)).equals(choicesBytes)&&(await state(shortcutURL)).collectionPreferences.options.inventoryCategories.length===12,'Saved collection profile is restored in the visible application after a real shortcut relaunch');
 check((await fsp.readFile(saved.path)).equals(saved.bytes),'Window geometry persistence leaves inventory settings byte-identical');
 await checkMode(shortcutURL,'off','on');
 await checkMode(shortcutURL,'on','off');
 check((await fsp.readFile(saved.path)).equals(saved.bytes)&&(await fsp.readFile(choicesPath)).equals(choicesBytes),'Changing Stricter security preserves inventory settings and collection choices');
 await page.goto('about:blank');await stopApp(env);
 check(unexpectedDialogs.length===0,'Fixed application produces no unexpected modal dialogs throughout the test');
 report.status='passed';
})().catch(e=>{report.status='failed';report.error=e.stack;console.error(e);process.exitCode=1}).finally(async()=>{
 for(const p of desktopTestFiles){try{await fsp.unlink(p)}catch{}}
 if(browser)await browser.close();report.unexpectedDialogs=unexpectedDialogs;report.completed=new Date().toISOString();await fsp.mkdir('build',{recursive:true});await fsp.writeFile('build/published-upgrade-report.json',JSON.stringify(report,null,2));
 // Keep only non-customer test logs as CI evidence. Never upload collected server inventory.
 for(const name of ['upgrade','rollback']){try{const log=await fsp.readFile(path.join(appRoot(envFor(name)),'Logs','Updates.log'));await fsp.writeFile('build/published-upgrade-'+name+'.log',log)}catch{}}
});
