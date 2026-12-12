// Run through the production page and CSP with test_workspace.cjs.
const assert = require('node:assert/strict');
module.exports = async function ({fixture,browser,goTool}) {
  const f = await fixture(browser);
  try {
    const p = f.page;
    f.repl.local = {hyperV:false,computer:'OLD',running:false,defaultFolder:'D:\\Received',addresses:['192.0.2.2']};
    f.repl.agents = [
      {id:'ag1',name:'OLD',address:'old.example.com:44390',live:{reachable:true,platform:'Windows',jobs:[],alerts:[]}},
      {id:'ag2',name:'OTHER',address:'other.example.com:44390',live:{reachable:true,platform:'Linux',jobs:[],alerts:[]}}
    ];
    f.repl.targets = [
      {id:'t1',name:'NEW',address:'192.0.2.50:44380',thumbprint:'a'.repeat(64),live:{reachable:true,info:{ok:true,computer:'NEW',isHyperV:false}}},
      {id:'t2',name:'HV',address:'192.0.2.51:44380',live:{reachable:true,info:{ok:true,computer:'HV',isHyperV:true}}}
    ];
    await p.setViewportSize({width:1024,height:768});
    await goTool(f,'wizard');
    await p.locator('[data-nw-source="shares"]').click();
    await p.locator('#nwShareSource').fill('FILES01');
    await p.locator('[data-nw-replica="live"]').click();
    await p.waitForSelector('#nwReplicaSource');
    assert(await p.locator('#nwReplicaSource option[value="ag2"]').evaluate(o=>o.disabled));
    assert(await p.locator('#nwReplicaTarget option[value="t2"]').evaluate(o=>o.disabled));
    await p.locator('#nwReplicaSource').selectOption('ag1');
    await p.locator('#nwReplicaTarget').selectOption('_local');
    assert(await p.locator('#nwReplicaNext').isDisabled());
    assert.match(await p.locator('#nwReplicaWhy').textContent(), /different computers/);
    await p.locator('#nwReplicaTarget').selectOption('t1');
    await p.locator('#nwReplica').getByRole('button',{name:/Add target/}).click();
    await p.waitForSelector('#rpSetupFold[open] #rpTargetPushHost');
    await p.locator('#rpSetupClose').click();
    await p.waitForSelector('#nwReplicaNext:enabled');
    assert.equal(await p.locator('#nwReplicaSource').inputValue(),'ag1');
    f.repl.targets[0].live.reachable = false;
    await p.locator('#nwReplicaRefresh').click();
    await p.waitForSelector('#nwReplicaTarget');
    assert.equal(await p.locator('#nwReplicaTarget').inputValue(),'');
    assert(await p.locator('#nwReplicaNext').isDisabled());
    f.repl.targets[0].live.reachable = true;
    await p.locator('#nwReplicaRefresh').click();
    await p.locator('#nwReplicaTarget').selectOption('t1');
    await p.waitForSelector('#nwReplicaNext:enabled');
    assert(await p.locator('#nwReplica').evaluate(d=>d.scrollWidth<=d.clientWidth+1));
    await p.locator('#nwReplicaNext').click();
    await p.waitForSelector('#rpEditor[open] [data-rp-disk]');
    assert.equal(await p.locator('#rpRemoteTargetSelect').inputValue(),'t1');
    assert.equal(await p.locator('#rpRecvAddress').inputValue(),'192.0.2.50:44380');
    assert.equal(await p.locator('#rpJobName').inputValue(),'OLD');
    await p.waitForFunction(()=>document.querySelector('#rpRecvNote').textContent.includes('Checked from the server'));
    await p.locator('#rpEditorClose').click();
    await p.waitForSelector('#tabWizard.active');
    assert.equal(await p.locator('#nwShareSource').inputValue(),'FILES01');
    await p.locator('[data-nw-replica="folders"]').click();
    await p.waitForSelector('#ffWizard[open] #ffWzSource');
    await p.locator('#ffWizClose').click();
    await p.waitForSelector('#tabWizard.active');
    f.repl.agents[0].live.jobs = [{spec:{id:'j1',name:'Initial copy',receiver:{address:'192.0.2.2:44380'},disks:[{source:'0',target:'disk0.vhdx'}]},status:{state:'paused'}}];
    await p.locator('[data-nw-replica="seed"]').click();
    await p.locator('#nwReplicaSeed').selectOption('job:ag1|j1');
    await p.locator('#nwReplicaNext').click();
    await p.waitForSelector('#sdDialog[open]');
    assert.match(await p.locator('#sdDialog').textContent(),/disk0\.vhdx/);
    assert(!f.replCalls.some(r=>r.body.action==='save'||r.body.action==='cutover'));
    assert.deepEqual(f.errors,[]);
    assert.deepEqual(f.dialogs,[]);
  } finally { await f.close(); }
};
