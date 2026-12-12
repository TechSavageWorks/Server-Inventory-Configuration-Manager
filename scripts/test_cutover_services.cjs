// Actual application page and CSP, with two fictional paired source agents.
const assert=require('node:assert/strict');
module.exports=async function({fixture,browser,goTool,viaTask}){
  const f=await fixture(browser),p=f.page;
  try{
    const app={id:'a1',name:'APP01',address:'app01.example.com:44390',live:{reachable:true,platform:'Windows',jobs:[]}};
    const local={computer:'SCALE-NEW',hyperV:false,running:false};
    Object.assign(f.repl,{agents:[app],local,serviceLists:{
      a1:[
        {name:'MSSQL$REPORTS',display:'SQL Server (REPORTS)',state:'Running',dependents:['ReportWriter']},
        {name:'ReportWriter',display:'Reports queue',state:'Running'},
        {name:'W3SVC',display:'World Wide Web Publishing',state:'Running'},
        {name:'Spooler',display:'Print Spooler',state:'Stopped'},
        {name:'SIMMReplicationAgent',display:'SIMM Replication Agent',state:'Running',blocked:'Required by SIMM.'},
        {name:'ExampleHost',state:'Running',dependents:['SIMMReplicationAgent']}
      ],
      a2:[{name:'Spooler',display:'Print Spooler',state:'Running'}]
    }});
    await p.setViewportSize({width:1024,height:768});
    await goTool(f,'replicate');
    await p.locator('[data-rp-new="a1"]').click();
    assert.match(await p.locator('#rpShutdownLabel').innerText(),/source server APP01/);
    await p.locator('#rpServicesPick').click();
    await p.waitForSelector('#svcList .svc-row');
    assert.equal(f.replCalls.find(c=>c.body.action==='services').body.id,'a1');
    assert.match(await p.locator('#svcHost').innerText(),/APP01/);
    assert(await p.locator('#svcList [aria-label="SIMMReplicationAgent"]').isDisabled());
    assert(await p.locator('#svcList [aria-label="ExampleHost"]').isDisabled());
    assert.equal(await p.locator('#svcList [aria-label="Spooler"]').count(),0);
    await p.locator('#svcRunning').uncheck();
    assert(await p.locator('#svcList [aria-label="Spooler"]').isDisabled());
    await p.locator('#svcSearch').fill('SQL server');
    assert.equal(await p.locator('#svcList .svc-row').count(),1);
    await p.locator('#svcRecommend').click();
    assert.match(await p.locator('#svcImpact').innerText(),/ReportWriter/);
    await p.locator('#svcSearch').fill('');
    await p.locator('#svcRefresh').click();
    await p.waitForSelector('#svcList .is-selected');
    assert(await p.locator('#svcList [aria-label="MSSQL$REPORTS"]').isChecked());
    if(process.env.SIMM_SERVICE_SHOT){await p.screenshot({path:process.env.SIMM_SERVICE_SHOT});}
    for(const width of [1024,760]){
      await p.setViewportSize({width,height:680});
      assert(await p.locator('#svcDialog').evaluate(d=>d.scrollWidth<=d.clientWidth+1&&d.getBoundingClientRect().bottom<=innerHeight));
      assert(await p.locator('#svcList').evaluate(d=>d.scrollWidth<=d.clientWidth+1));
    }
    await p.locator('#svcApply').click();
    assert.equal(await p.locator('#rpServices').inputValue(),'MSSQL$REPORTS');
    await p.locator('#rpServicesPick').click();await p.locator('#svcClear').click();await p.locator('#svcCancel').click();
    assert.equal(await p.locator('#rpServices').inputValue(),'MSSQL$REPORTS');
    f.repl.serviceError='Update the source agent to list services.';
    await p.locator('#rpServicesPick').click();
    await p.waitForFunction(()=>document.querySelector('#svcList').textContent.includes('manually'));
    assert(await p.locator('#svcApply').isDisabled());
    await p.locator('#svcCancel').click();
    await p.locator('#rpServices').fill('W3SVC');await p.locator('#rpJobCancel').click();
    assert(!f.replCalls.some(c=>['save','cutover','shutdown'].includes(c.body.action)));
    delete f.repl.serviceError;
    await p.setViewportSize({width:1152,height:820});
    Object.assign(f.servers,{local:{computer:'HV01',hyperV:true,defaultFolder:'C:\\Replicas'},hyperVHere:true,
      rows:['APP01','PRINT01'].map((name,i)=>({key:'agent:a'+(i+1),kind:'agent',agent:'a'+(i+1),name,host:name,method:'Agent replication',state:'agent',stateText:'Agent installed',percent:-1,lagSeconds:-1,wave:0,actions:['createjob']}))});
    await goTool(f,'servers');
    for(const id of ['a1','a2']){await p.locator('[data-as-row="agent:'+id+'"]').check();}
    await viaTask(f,'[data-as-act="createjob"]');
    const source=p.locator('#asJobServicesSource');
    await source.selectOption('a1');await p.locator('#asJobServicesPick').click();
    await p.locator('#svcRecommend').click();await p.locator('#svcApply').click();
    await source.selectOption('a2');assert.equal(await p.locator('#asJobServices').inputValue(),'');
    await p.locator('#asJobServicesPick').click();
    await p.locator('#svcList [aria-label="Spooler"]').check();await p.locator('#svcApply').click();
    await source.selectOption('a1');assert.equal(await p.locator('#asJobServices').inputValue(),'MSSQL$REPORTS');
    await p.locator('#asJobTargetLocal').check();await p.locator('#asJobFolder').fill('C:\\Replicas');
    await p.locator('#asJobRun').click();
    await p.waitForSelector('#asFormJobs[open]',{state:'hidden'});
    const tmpl=f.serverCalls.find(c=>c.body.action==='createjob').body.template;
    assert.deepEqual(tmpl.stopServices,[]);
    assert.deepEqual(tmpl.servicesByAgent,{a1:['MSSQL$REPORTS'],a2:['Spooler']});
    assert.deepEqual(f.errors,[]);assert.deepEqual(f.dialogs,[]);
  }finally{await f.close();}
};
