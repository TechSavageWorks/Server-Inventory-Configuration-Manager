const assert=require('node:assert/strict');

// Use the production editor, intercepting only the target's optional network
// actions. No actual adapter or system setting is read or modified.
module.exports=async function({fixture,browser,goTool}){
  const f=await fixture(browser),p=f.page;
  try{
    f.repl.local={hyperV:false,computer:'NEWSRV',running:true,folder:'D:\\Received',defaultFolder:'D:\\Received',port:44380,addresses:['192.0.2.41']};
    f.repl.agents=[{id:'ag1',name:'OLDSRV',address:'oldsrv.example.com:44390',live:{reachable:true,platform:'Windows',jobs:[],alerts:[]}}];
    const nic=(name,mac,ip)=>({Name:name,MacAddress:mac,Status:'Up',Static:true,Addresses:[{Address:ip,PrefixLength:24}],Gateways:[{NextHop:'192.0.2.1'}],DnsServers:['192.0.2.53']});
    const source={adapters:[nic('Production','02-00-00-00-00-01','192.0.2.2'),nic('Backup','02-00-00-00-00-02','198.51.100.2')]};
    const target={adapters:[nic('Ethernet','02-00-00-00-01-01','198.51.100.41'),nic('Ethernet 2','02-00-00-00-01-02','192.0.2.41')]};
    let saved,warning='',failRead=false;
    await p.route('**/api/repl/volsync*',async route=>{
      const req=route.request(),body=req.method()==='POST'&&req.postDataJSON();
      if(!body||!body.action.endsWith('Adapters')){return route.continue();}
      if(body.action==='saveAdapters'){saved=body;f.volsync.plan.network=body.choices;}
      if(body.action==='resetAdapters'){f.volsync.plan.network=[];}
      if(failRead&&body.action==='readAdapters'){return route.fulfill({status:503,json:{error:'Adapter list unavailable'}});}
      await route.fulfill({json:{ok:true,revision:'revision',source,target,warning,network:f.volsync.plan.network||[]}});
    });
    await p.setViewportSize({width:1024,height:768});
    await goTool(f,'replicate');
    await p.locator('[data-rp-new="ag1"]').click();
    await p.waitForSelector('#vsBlock');
    f.volsync.plan={agent:'ag1',source:'OLDSRV',pairs:[{letter:'C',system:true}],systemMethod:'vhdx'};
    // This fixture simulates a paired target after the source read.
    await p.route('**/api/repl/volsync*',async route=>{
      const req=route.request();
      if(req.method()==='POST'&&req.postDataJSON().action==='read'){
        return route.fulfill({json:{ok:true,plan:f.volsync.plan}});
      }
      return route.fallback();
    });
    await p.locator('#vsRead').click();
    await p.locator('#vsNetwork summary').click();
    await p.locator('#vsNetRead').click();
    await p.waitForSelector('#vsNetRows select');
    const rows=p.locator('#vsNetRows select');
    assert.equal(await rows.count(),2);
    assert.match(await p.locator('#vsNetRows').textContent(),/192\.0\.2\.53/);
    await rows.nth(0).selectOption(target.adapters[1].MacAddress);
    await rows.nth(1).selectOption(target.adapters[1].MacAddress);
    assert(await p.locator('#vsNetSave').isDisabled());
    await rows.nth(1).selectOption(target.adapters[0].MacAddress);
    await p.locator('#vsNetRows details summary').first().click();
    assert.match(await p.locator('#vsNetRows details').first().innerText(),/Mask 255\.255\.255\.0/);
    assert.match(await p.locator('.vs-nic-result').first().textContent(),/Ethernet 2 will use 192\.0\.2\.2\/24/);
    assert(await p.locator('#vsNetGrid').evaluate(e=>e.scrollWidth<=e.clientWidth+1));
    const read=async()=>{await p.locator('#vsNetRead').click();await p.waitForSelector('#vsNetRead:enabled');};
    target.adapters[0].Addresses.push({Address:'192.0.2.2',PrefixLength:24});
    await read();await rows.nth(0).selectOption(target.adapters[1].MacAddress);
    await rows.nth(1).selectOption(target.adapters[0].MacAddress);
    assert.match(await p.locator('.vs-nic-result').first().textContent(),/already belongs to Ethernet/);
    assert(await p.locator('#vsNetSave').isDisabled());assert(!saved);
    target.adapters[0].Addresses.pop();await read();
    await rows.nth(0).selectOption(target.adapters[1].MacAddress);
    await rows.nth(1).selectOption(target.adapters[0].MacAddress);
    await p.locator('#vsNetSave').click();
    await p.waitForFunction(()=>document.querySelector('#vsNetMode').textContent==='2 mapped');
    assert.equal(saved.revision,'revision');
    assert.deepEqual(saved.choices[0],{capture:source.adapters[0].MacAddress,mac:target.adapters[1].MacAddress});
    target.adapters[1].Status='Disconnected';warning='The source network settings changed.';
    await read();assert(await p.locator('#vsNetSave').isDisabled());
    assert.match(await p.locator('#vsNetMessage').textContent(),/settings changed/);
    assert.match(await p.locator('.vs-nic-result').first().textContent(),/connected target/);
    failRead=true;await read();assert.equal(await rows.count(),0);assert(await p.locator('#vsNetSave').isDisabled());
    await p.locator('#vsNetReset').click();
    await p.waitForFunction(()=>document.querySelector('#vsNetMode').textContent==='Automatic');
    assert.deepEqual(f.errors,[]);
  }finally{await f.close();}
};
