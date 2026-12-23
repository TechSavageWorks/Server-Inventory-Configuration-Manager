// Opens the same saved data with the old and the new build, both ways, and prints what each shows and starts.
const fs = require('fs'), path = require('path'), { spawn, execFileSync } = require('child_process');
const sleep = ms => new Promise(r => setTimeout(r, ms));
const root = path.resolve('work'); fs.mkdirSync('out', { recursive: true });
const app = 'Server Inventory Configuration Manager';
async function open(name, exe, env, seconds) {
  const dir = path.join(env.LOCALAPPDATA, app), urlFile = path.join(dir, 'Runtime', 'application-url.txt');
  fs.rmSync(urlFile, { force: true });
  const child = spawn(path.resolve(exe), [], { env, stdio: 'ignore' });
  let base, token;
  for (let i = 0; i < 240 && !token; i++) {
    await sleep(500);
    try {
      base = fs.readFileSync(urlFile, 'utf8').trim(); const u = new URL(base);
      token = u.searchParams.get('token') || (/var token = '([0-9A-Fa-f]{48})'/.exec(await (await fetch(u)).text()) || [])[1];
    } catch {}
  }
  if (!token) throw Error(name + ': did not start');
  const get = async p => { const r = await fetch(new URL(p, base), { headers: { 'X-App-Token': token } }); const t = await r.text(); try { return JSON.parse(t); } catch { return { status: r.status, text: t.slice(0, 300) }; } };
  await sleep(seconds * 1000);
  const s = { state: await get('/api/state'), plans: await get('/api/plans'), servers: await get('/api/servers'), sql: await get('/api/sql/state'), files: await get('/api/filejobs'), dc: await get('/api/dc/state'), repl: await get('/api/repl/state') };
  fs.writeFileSync(`out/${name}.json`, JSON.stringify(s, null, 1));
  console.log(`\n===== ${name}: version ${s.state.appVersion}, open ${seconds} s`);
  const when = t => t && !t.startsWith('0001') ? t : '';
  for (const p of s.plans.plans || []) for (const v of p.vms || []) console.log(`PLAN ${p.name}/${v.name} state=${v.state} cutoverAt=${when(v.cutoverAt)} missed=${when(v.cutoverMissed)} cutOver=${when(v.cutOver)} paused=${!!(p.paused || v.paused)} err=${v.error || ''}`);
  for (const r of s.servers.rows || s.servers.servers || []) console.log(`ROW ${r.kind} ${r.name} state=${r.state} "${r.stateText}" cutOver=${when(r.cutOver)} missed=${r.cutoverMissed || ''} oldVM=${r.oldVM || ''} reason=${r.reason || ''}`);
  for (const p of (s.sql.sql && s.sql.sql.plans) || []) for (const d of p.databases || []) console.log(`SQL ${p.name}/${d.name} paused=${p.paused} state=${d.state} cutoverAt=${when(d.cutoverAt)} missed=${when(d.cutoverMissed)} err=${d.error || ''}`);
  console.log('FILES ' + JSON.stringify(s.files).slice(0, 900));
  console.log('PROCESSES ' + execFileSync('powershell.exe', ['-NoProfile', '-Command', "(Get-CimInstance Win32_Process | Where-Object { $_.Name -match 'robocopy|sqlcmd|powershell' -and $_.ProcessId -ne $PID } | ForEach-Object { $_.Name }) -join ','"], { encoding: 'utf8' }).trim());
  try { execFileSync('taskkill.exe', ['/PID', String(child.pid), '/T', '/F'], { stdio: 'ignore' }); } catch {}
  await sleep(3000);
  fs.cpSync(dir, `out/${name}-data`, { recursive: true, filter: f => !/Runtime|Updates/.test(f) });
}
function env(name) {
  const base = path.join(root, name), local = path.join(base, 'Local'), temp = path.join(base, 'Temp');
  fs.mkdirSync(temp, { recursive: true }); fs.cpSync('tests/upgrade-check/data', path.join(local, app), { recursive: true });
  return { ...process.env, LOCALAPPDATA: local, TEMP: temp, TMP: temp };
}
(async () => {
  let failed = false;
  // One after the other: both use the same service names on this machine.
  for (const [set, steps] of [['straight', [['new.exe', 75], ['new.exe', 40], ['old.exe', 40]]], ['from-old', [['old.exe', 75], ['new.exe', 60], ['old.exe', 40]]]]) {
    const e = env(set); let n = 0;
    for (const [exe, s] of steps) { n++; try { await open(`${set}-${n}-${exe.replace('.exe', '')}`, exe, e, s); } catch (x) { failed = true; console.log('FAILED ' + x.stack); } }
  }
  process.exit(failed ? 1 : 0);
})();
