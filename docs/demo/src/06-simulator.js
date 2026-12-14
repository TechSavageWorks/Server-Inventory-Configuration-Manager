/* Browser demo only. The practice room has no API client or credentials. */
(function (X) {
'use strict';
var model=X.practice, modes=model.modes;
var tools={livetarget:'Windows target',replicate:'Replicate servers',movevms:'Move VMs',plans:'Migration plans',
  onevmhv:'Move VMs',sendbyhand:'Receive and send disks',convert:'Convert disk images',
  shares:'Files & shares',files:'Continuous folder replication',sqlmove:'Move SQL databases',dcmove:'Move a domain controller',
  servermove:'Restore & move roles',restorepkg:'Restore & move roles',concept:'Lab illustration · unavailable in SIMM'};
function relatedTool(m){
  if(!m||m.family==='lab')return '';
  if(m.id==='production'||m.id==='test-hyperv'||m.family==='permanent')return 'failover';
  if(m.id==='rolling')return 'plan';
  return ({movevms:'movevms',plans:'servers',onevmhv:'movevms',replicate:'replicate',
    livetarget:'replicate',sendbyhand:'diskcopy',convert:'convert',files:'shares',shares:'shares',
    servermove:'restore',restorepkg:'restore',sqlmove:'sqlmove',dcmove:'dcmove'})[m.method];
}
var shapes={
  logo:'<path d="M4 7h15l-4-4m5 14H5l4 4M4 7v4m16 6v-4"/>',
  run:'<path d="M7 4l12 8-12 8z" fill="currentColor"/>',
  pause:'<path d="M8 5v14m8-14v14" stroke-width="4"/>',
  next:'<path d="M5 12h14m-6-6 6 6-6 6"/>',
  reset:'<path d="M4 10a8 8 0 1 1 1.2 6M4 4v6h6"/>',
  back:'<path d="M9 4 3 10l6 6M4 10h10a6 6 0 0 1 6 6v4"/>',
  find:'<circle cx="10" cy="10" r="6.5"/><path d="m15 15 5.5 5.5"/>',
  close:'<path d="M6 6l12 12M6 18 18 6"/>',
  link:'<path d="M10 13a4.5 4.5 0 0 0 6 .3l4-4a4 4 0 0 0-5.7-5.7L12 6M14 11a4.5 4.5 0 0 0-6-.3l-4 4A4 4 0 0 0 9.7 20.4L12 18"/>',
  server:'<rect x="3" y="3" width="18" height="7" rx="2"/><rect x="3" y="14" width="18" height="7" rx="2"/><path d="M7 6.5h.2M7 17.5h.2M15 6.5h2m-2 11h2"/>',
  vm:'<path d="M3 7l9-5 9 5v10l-9 5-9-5zM3 7l9 5 9-5M12 12v10"/>',
  check:'<path d="m5 12 4.4 4.4L19 7"/>',
  alert:'<path d="M12 6v7m0 4v.5" stroke-width="2.6"/>',
  log:'<path d="M5 4h14v16H5zM9 8h6m-6 4h6m-6 4h4"/>',
  copy:'<rect x="8" y="8" width="13" height="13" rx="2"/><path d="M15 5V4a1 1 0 0 0-1-1H4a1 1 0 0 0-1 1v10a1 1 0 0 0 1 1h1"/>',
  clock:'<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>'
};
function icon(k){
  return '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">'+shapes[k]+'</svg>';
}
function time(n){return Math.floor(n/60)+':'+String(n%60).padStart(2,'0');}
function button(id,label,shape){
  return '<button type="button" id="ps-'+id+'">'+(shape?icon(shape):'')+'<span>'+label+'</span></button>';
}
function end(side,shape,title){
  return '<div class="ps-end" id="ps-'+side+'"><div class="ps-device">'+icon(shape)+'</div><div><small>'+title+'</small><b class="selectable"></b><span></span></div></div>';
}
function layout(){
  return '<header><div class="ps-logo">'+icon('logo')+'</div><div><h2 id="ps-heading">Cutover &amp; failover simulator</h2>'+
    '<p>Fictional servers only. No real changes.</p></div><div class="ps-space"></div>'+
    button('link','Copy link','link')+'<button type="button" id="ps-close" aria-label="Close simulator">'+icon('close')+'</button></header>'+
    '<div class="ps-body"><aside aria-label="Migration modes"><label class="ps-search">'+icon('find')+
    '<input type="search" aria-label="Filter modes" id="ps-search" placeholder="Find a mode"></label><div id="ps-modes"></div></aside>'+
    '<div class="ps-main"><div class="ps-selection"><div id="ps-title"><small id="ps-tool"></small><h3 id="ps-name"></h3></div>'+
    '<label id="ps-compact">Mode<select id="ps-choose"></select></label>'+
    '<label>Scenario<select id="ps-scenario"></select></label></div>'+
    '<section class="ps-map" aria-label="Simulated server status">'+end('from','server','Source')+
    '<div class="ps-bridge"><div id="ps-channel"></div><div class="ps-wire"><i></i></div><div id="ps-point"></div></div>'+
    end('to','vm','Target')+'</section>'+
    '<div class="ps-strip"><div><i></i><b id="ps-state"></b></div><span id="ps-owner"></span><span class="ps-clock">'+icon('clock')+'Simulated <b id="ps-clock"></b></span></div>'+
    '<div class="ps-content"><section class="ps-route"><div class="ps-caption"><h4 id="ps-phase">Run steps</h4><span id="ps-count"></span></div>'+
    '<progress id="ps-progress" aria-label="Completed steps" value="0" max="1"></progress><ol id="ps-steps"></ol></section>'+
    '<section class="ps-inspect"><div class="ps-tabs">'+button('detail','Step details')+button('log','Event log')+button('export','Copy log','copy')+'</div>'+
    '<div id="ps-notes" tabindex="0"></div><ol id="ps-events" tabindex="0" hidden></ol></section></div></div></div>'+
    '<footer>'+button('reset','Reset','reset')+button('return','Roll back','back')+
    '<div class="ps-space"></div>'+button('step','Next step','next')+button('run','Run','run')+'</footer>'+
    '<span id="ps-announce" role="status" class="sr-only" aria-live="polite"></span>';
}
function mount(){
  var q=new URLSearchParams(location.search);
  var dialog=document.createElement('dialog');
  dialog.id='practiceRoom'; dialog.setAttribute('aria-labelledby','ps-heading');
  dialog.innerHTML=layout();
  document.body.appendChild(dialog);
  function el(id){return dialog.querySelector('#ps-'+id);}
  el('link').setAttribute('aria-label','Copy scenario link');
  el('export').setAttribute('aria-label','Copy event log');el('export').title='Copy event log';
  function set(id,text){el(id).textContent=text;}
  function append(parent,tag,txt,cls){
    var n=document.createElement(tag);n.textContent=txt;if(cls)n.className=cls;parent.appendChild(n);return n;
  }
  function control(id,text,k){
    var b=el(id);
    b.hidden=!text;
    if(!text)return;
    var span=b.querySelector('span');span.textContent=text;
    if(k&&b.dataset.shape!==k){
      var svg=b.querySelector('svg');if(svg)svg.remove();
      b.insertAdjacentHTML('afterbegin',icon(k));b.dataset.shape=k;
    }
  }
  var run, timer=null, selected=-1, log=false, links={}, groups={}, logTimer, linkTimer;
  modes.forEach(function(m){
    var pair=groups[m.group];
    if(!pair){
      pair=groups[m.group]={group:append(el('modes'),'section',''),menu:append(el('choose'),'optgroup','')};
      append(pair.group,'h4',m.group);pair.menu.label=m.group;
    }
    pair.menu.appendChild(new Option(m.name,m.id));
    var b=append(pair.group,'button',m.name);
    b.type='button';b.dataset.mode=m.id;links[m.id]=b;
    b.addEventListener('click',function(){if(m!==run.mode)choose(m.id);});
  });
  var empty=append(el('modes'),'p','No modes match. Clear the search to see all modes.');
  empty.hidden=true;
  function filter(){
    var word=el('search').value.trim().toLowerCase(),any=false;
    modes.forEach(function(m){
      var visible=[m.group,m.name,m.id,tools[m.method],m.channel,m.source,m.target,m.copy].join(' ').toLowerCase().includes(word);
      links[m.id].hidden=!visible;any=any||visible;
    });
    el('modes').querySelectorAll('section').forEach(function(g){g.hidden=!g.querySelector('button:not([hidden])');});
    empty.hidden=any;
  }
  function stop(){if(timer!==null){clearInterval(timer);timer=null;}}
  function choose(id,scenario){
    stop();
    clearTimeout(linkTimer);clearTimeout(logTimer);
    control('link','Copy link','link');control('export','Copy log','copy');
    run=model.create(id,scenario);
    var m=run.mode;
    el('choose').value=m.id;el('scenario').textContent='';
    model.scenarios(m).forEach(function(o){el('scenario').appendChild(new Option(o.label,o.id));});
    el('scenario').value=run.scenario;
    modes.forEach(function(mode){links[mode.id].setAttribute('aria-pressed',String(mode===m));});
    set('name',m.name);set('tool',tools[m.method]);
    selected=-1;log=false;draw();
    if(dialog.open&&!links[m.id].hidden)links[m.id].scrollIntoView({block:'nearest'});
  }
  function describe(){
    var m=run.mode,back=run.phase==='rollback';
    if(run.failed)return run.failed.label;
    if(m.native){
      if(run.status==='returned')return 'File job paused';
      if(run.status==='complete')return 'Copy healthy';
      if(back&&!model.needsDecision(run))return timer!==null?'Checking handoff':'Handoff ready';
    }
    if(run.status==='paused'||run.status==='returned'&&m.family==='rehearsal')return 'Services restored · job paused';
    if(run.status==='returned')return m.family==='test'?'Test ended':m.family==='reverse'?'DR service restored':m.family==='permanent'?'Back on VHDX':'Original restored';
    if(run.status==='complete'&&m.observe)return m.observe==='off'?'Standby unchanged':'Alert raised';
    if(run.status==='complete')return ({test:'Test running',monitor:'Failed over',reverse:'Failed back',dc:'Old DC retired',
      folder:'Failed over',permanent:'Physical boot verified',lab:'Illustration complete'})[m.family]||'Cut over';
    if(model.needsDecision(run))return 'Decision needed';
    if(timer!==null)return back?'Recovering':'Running';
    if(back)return 'Recovery ready';
    return run.index>0?'Paused':'Ready';
  }
  function endpoint(id,name,value,active){
    var n=el(id);
    n.classList.toggle('ps-live',active);
    n.querySelector('b').textContent=name;n.querySelector('span').textContent=value;
  }
  function showNotes(){
    el('detail').setAttribute('aria-pressed',String(!log));el('log').setAttribute('aria-pressed',String(log));
    el('notes').hidden=log;el('events').hidden=!log;
    el('log').querySelector('span').textContent='Event log'+(run.history.length?' ('+run.history.length+')':'');
    var h=run.history, m=run.mode, d=el('notes'), current=model.current(run), back=run.phase==='rollback';
    el('export').hidden=!log||!h.length;
    if(log){
      var events=el('events');events.textContent='';
      if(!h.length)append(events,'li','Run a step to record the first event. Times are simulated.');
      h.slice().reverse().forEach(function(e){
        var li=append(events,'li','');li.dataset.kind=e.kind;
        append(li,'time',time(e.at));append(li,'strong',e.title);append(li,'p',e.text);
        append(li,'small',m.source+' · '+e.source+'   /   '+m.target+' · '+e.target+'   /   '+e.point);
      });events.scrollTop=0;return;
    }
    d.textContent='';d.scrollTop=0;
    function note(tag,title,info,cls){
      var n=append(d,'article','',cls);append(n,'small',tag);append(n,'h4',title);append(n,'p',info);
    }
    if(selected>=0&&selected!==run.index){
      var item=run.steps[selected];
      note((selected<run.index?'Completed':'Preview')+' · '+time(item.seconds),item.title,item.text);
      var reset=append(d,'button','Show current step');reset.type='button';
      reset.addEventListener('click',function(){selected=-1;draw();el('detail').focus();});return;
    }
    if(run.failed){
      note('Stopped at step '+(run.index+1),run.failed.label,run.failed.reason,'ps-error');
      note('How to continue',run.failed.id==='reply'?'Check status without repeating setup':'Resolve and retry',run.failed.repair);
      return;
    }
    if(!current){
      if(m.native){
        var sr=m.native==='storage-replica';
        if(run.status==='returned')note('File job paused',sr?'Full comparison required':'Monitoring ended',
          sr?'Both original volumes are available. Review the file job before resuming. The next copy will compare all files.':
          'The provider keeps its database copy. It was never activated or removed. Review the file job before resuming it.','ps-good');
        else{
          note('Copy healthy','Clients stay on '+m.source,m.check,'ps-good');
          note('Next step',sr?'Return to files':'Finish monitoring',run.scenario==='rollback'||run.scenario==='remount'?
            'Start the handoff to practice a failed check. The job stays paused until both servers can verify the result.':
            'The file job cannot cut over while the provider holds it. Review the handoff to release it. No client traffic moves in this exercise.');
        }
      }
      else if(m.family==='rehearsal')note('Rehearsal complete','No takeover occurred',m.check,'ps-good');
      else if(m.family==='permanent'&&run.status==='returned')note('Recovery complete',describe(),
        'WEB01 is serving from its VHDX. The physical installation is inactive.'+(run.machine.reconciled?' The saved record was reconciled.':''),'ps-good');
      else if(run.status==='returned')note('Recovery complete',describe(),m.family==='test'?'Only test resources were removed. Production continued throughout the test.':
        (m.family==='reverse'?m.source:'The original')+' is serving clients again.'+(run.machine.reconciled?' The new record was reconciled before return.':' The target is no longer serving the workload.'),'ps-good');
      else if(m.family==='test')note('Isolated test','Production stayed online',
        run.scenario==='cleanup'?'Choose End test to practice an interrupted cleanup. Production stays online.':
        m.sqlTest?'End the test to remove the temporary database. Log shipping continues.':
        m.platform?'Replication has resumed. End the test to remove the independent clone.':'End the test to release the held copies and let replication catch up.','ps-good');
      else if(m.observe)note('No takeover',describe(),m.check+' Choose Recover source to practice restoring service.','ps-warn');
      else {
        note('Checks passed',describe(),m.check,'ps-good');
        var advice=run.scenario==='rollback'?'Start the return to practice a failed safety check and its recovery.':
          run.machine.writes?'One new record exists only on the target. Review it before restoring access.':
          m.family==='reverse'?'Clients now use '+m.target+'. Practice the operator checks to return service to '+m.source+'.':
          m.family==='permanent'?'After physical startup, Undo preparation no longer applies. Practice a manual return using the retained VHDX and backup.':
          m.family==='dc'?'The original DC is demoted. A return requires manual rebuilding and promotion.':
          m.manual?'This method needs manual recovery. The walkthrough shows the operator steps.':
          'Try rollback to see how access returns to the original. New writes do not automatically follow.';
        note('Next exercise',m.family==='reverse'?'Return to '+m.source:'Return to the original',advice);
      }
      return;
    }
    var prev=h[h.length-1];
    note(current.gate?'Decision required':(back?(m.native?'Handoff step ':'Recovery step '):'Step ')+(run.index+1)+' of '+run.steps.length,
      current.title,current.text,current.gate?'ps-warn':'');
    if(prev)note('Last event · '+time(prev.at),prev.title,prev.text,prev.kind==='warning'?'ps-warn':'ps-prior');
    else if(m.family==='lab')note('Concept only','No driver is installed',m.copy,'ps-warn');
    else {
      note('What you’ll practice',m.channel,m.copy,'ps-prior');
      // These links open a fresh demo with the regular console controls.
      // A walkthrough never changes the underlying jobs in this tab.
      var example='';
      if(m.native){
        example='native-replication&mode='+m.id+'&scenario='+run.scenario;
      }else if(m.family==='permanent'&&['normal','offlineCopy'].includes(run.scenario)){
        example='permanent&scenario='+run.scenario;
      }else if(['one-click','automatic','alert-only','unwatched'].includes(m.id)&&
         ['normal','witness','agent','point'].includes(run.scenario)){
        example='outage&mode='+m.id+'&scenario='+run.scenario;
      }else if(m.id==='windows-files'&&run.scenario==='final'){
        example='windows-cutover&scenario=final';
      }else if(m.family==='folder'&&['network','rollback'].includes(run.scenario)){
        example='folder-failover&scenario='+run.scenario;
      }else if(run.scenario==='normal'){
        example={'windows-files':'windows-cutover','service-recovery':'windows-cutover',
          'test-hyperv':'test-copy',folders:'folder-failover'}[m.id];
      }
      var named=!!example;
      if(!named&&relatedTool(m))example='tool&mode='+m.id;
      if(example){
        var launch=append(d,'a',named?'Open the demo console in a new tab ↗':'Explore the related tool in a fresh demo ↗');
        launch.href='?example='+example;launch.rel='noopener';launch.target='_blank';
        if(m.id==='windows-files'&&run.scenario==='final')append(d,'p','Choose Cut over. The first final pass fails before shutdown. Review recovery and try again.','ps-directions');
        if(m.family==='rehearsal')append(d,'p','Choose Cut over → Rehearsal options → Rehearse service recovery only.','ps-directions');
        if(m.family==='permanent'&&named)append(d,'p','Choose Make it permanent on WEB01. Disk 2 fits. You can undo preparation until the simulated physical boot succeeds.','ps-directions');
        if(m.native)append(d,'p','Choose Native replication. '+(m.native==='sql'?'Use FinanceAG and Finance.':m.native==='exchange'?'Choose Exchange and enter Staff.':'Review D: to X: and both log drives.'),'ps-directions');
      }
    }
  }

  function draw(){
    var m=run.mode,t=run.machine,back=run.phase==='rollback',current=model.current(run),
        done=model.completed(run),playing=timer!==null,gate=current&&current.gate;
    dialog.dataset.phase=run.phase;dialog.dataset.state=run.status;dialog.dataset.mode=m.id;dialog.dataset.family=m.family;
    dialog.classList.toggle('ps-playing',playing);
    dialog.classList.toggle('ps-return-next',!back&&done&&(!!m.native||['rollback','cleanup','writes'].includes(run.scenario)));
    set('channel',!back?m.channel:m.native?'Handoff':m.family==='test'?'End test':m.manual?'Manual return':'Recovery');
    endpoint('from',m.source,t.source,t.owner==='source');
    endpoint('to',m.target,t.target,t.owner==='target');
    set('point',t.point);set('state',describe());set('clock',time(run.elapsed));
    set('owner',({source:'Source active',target:'Target active',none:'Writes on hold',unknown:'Source unconfirmed'})[t.owner]);
    set('phase',m.native?(back?'Handoff steps':'Setup steps'):back?(m.family==='test'?'End test':'Recovery steps'):(m.family==='test'?'Test failover':m.family==='monitor'?'Failover steps':'Run steps'));
    set('count',run.index+' / '+run.steps.length);
    el('progress').max=run.steps.length;el('progress').value=run.index;
    var list=el('steps'), focused=list.contains(document.activeElement);
    list.textContent='';
    run.steps.forEach(function(p,i){
      var li=append(list,'li',''),b=append(li,'button','');
      b.type='button';b.dataset.index=String(i);
      var here=run.index===i, failed=here&&run.failed, past=i<run.index;
      li.className=failed?'ps-failed':here?'ps-current':past?'ps-done':'';
      if(p.id==='injected'&&past)li.className='ps-injected';
      if(here)b.setAttribute('aria-current','step');
      b.setAttribute('aria-pressed',String(i===selected));
      var num=append(b,'span','');
      if(past||failed)num.innerHTML=icon(failed||p.id==='injected'?'alert':'check');
      else num.textContent=i+1;
      append(b,'b',p.title);append(b,'time',time(p.seconds));
    });
    var marked=list.children[selected>=0?selected:Math.min(run.index,list.children.length-1)];
    if(marked&&dialog.open) {
      if(focused)marked.firstChild.focus({preventScroll:true});
      marked.scrollIntoView({block:'nearest'});
    }
    showNotes();
    var rollbackLabel=m.native?(m.native==='storage-replica'?'Return to files':'Finish monitoring'):
        m.family==='test'?'End test':m.family==='reverse'?'Return to DR':t.retired?'Manual return':
        m.family==='permanent'?(t.physical?'Manual return':t.permReady?'Undo preparation':'Resume on VHDX'):
        !t.activated&&t.owner!=='target'?'Recover source':m.family==='folder'?'Undo failover':m.manual?'Manual rollback':'Roll back';
    control('return',model.canReturn(run)&&!playing?rollbackLabel:'','back');
    control('step',!done&&!gate&&!playing&&!run.failed?'Next step':'','next');
    control('run',playing?'Pause':run.failed?(run.failed.id==='reply'?'Check status':'Fix and retry'):gate||(done?'Run again':back?(m.native?'Run handoff':'Run recovery'):run.index?'Continue':'Run simulation'),
        playing?'pause':run.failed||done?'reset':gate?'next':'run');
    set('announce',describe()+'. '+(current?current.title+'. ':'')+el('owner').textContent);
  }
  function advance(approved){
    selected=-1;
    model.advance(run,approved);
    if(model.completed(run)||model.needsDecision(run)||run.failed){stop();log=false;}
    draw();
    if(dialog.classList.contains('ps-return-next')&&document.activeElement===el('run'))el('return').focus();
  }
  el('run').addEventListener('click',function(){
    selected=-1;
    if(timer!==null){stop();draw();return;}
    log=false;
    if(run.failed){model.retry(run);advance(false);return;}
    if(model.needsDecision(run)){advance(true);return;}
    if(model.completed(run))choose(run.mode.id,run.scenario);
    timer=setInterval(function(){advance(false);},1450);
    advance(false);
  });
  el('step').addEventListener('click',function(){
    stop();log=false;advance(false);
    if(el('step').hidden)el(dialog.classList.contains('ps-return-next')?'return':'run').focus();
  });
  el('return').addEventListener('click',function(){
    stop();if(!model.beginReturn(run))return;selected=-1;log=false;draw();el('run').focus();
  });
  el('reset').addEventListener('click',function(){choose(run.mode.id,run.scenario);});
  el('search').addEventListener('input',filter);
  el('scenario').addEventListener('change',function(){choose(run.mode.id,this.value);});
  el('choose').addEventListener('change',function(){el('search').value='';filter();choose(this.value);});
  el('steps').addEventListener('click',function(e){
    var b=e.target.closest('button');if(!b)return;
    stop();var i=Number(b.dataset.index);selected=selected===i||i===run.index?-1:i;log=false;draw();
  });
  el('log').addEventListener('click',function(){log=true;showNotes();});
  el('detail').addEventListener('click',function(){selected=-1;log=false;draw();});
  el('close').addEventListener('click',function(){stop();dialog.close();});
  dialog.addEventListener('cancel',stop);
  dialog.addEventListener('close',function(){stop();draw();});
  document.addEventListener('visibilitychange',function(){
    if(document.hidden&&timer!==null){stop();draw();}
  });
  // Keep the console's Alt shortcuts and command menu out of a running practice session.
  dialog.addEventListener('keydown',function(e){e.stopPropagation();});
  el('export').addEventListener('click',async function(){
    stop();draw();
    var exercise=run;
    var rows=['SIMM · Training only · Fictional servers',run.mode.name+' · '+el('scenario').selectedOptions[0].text,
      run.mode.source+' → '+run.mode.target,describe()+' · '+time(run.elapsed)+' simulated',''];
    run.history.forEach(function(e){
      rows.push(time(e.at)+'  '+(e.phase==='rollback'?(run.mode.native?'Handoff':'Recovery'):'Exercise')+' · '+e.kind+' · '+e.title,
        e.text,run.mode.source+' · '+e.source+'   |   '+run.mode.target+' · '+e.target+'   |   '+e.point,'');
    });
    var report=rows.join('\n');
    try{
      await navigator.clipboard.writeText(report);
      if(exercise!==run||!dialog.open||!log)return;
      control('export','Copied','check');set('announce','Event log copied.');
      clearTimeout(logTimer);
      logTimer=setTimeout(function(){control('export','Copy log','copy');el('export').hidden=!log;},1800);
    }catch(err){
      if(exercise!==run||!dialog.open||!log)return;
      var entry=document.createElement('li');
      var label=append(entry,'label','Select and copy the simulated log');
      var area=append(label,'textarea','');area.value=report;area.readOnly=true;area.rows=5;
      el('events').prepend(entry);area.focus();area.select();
    }
  });
  el('link').addEventListener('click',async function(){
    var exercise=run,u=new URL(location.href);u.hash='';u.search='';
    u.searchParams.set('example','cutover');u.searchParams.set('mode',run.mode.id);u.searchParams.set('scenario',run.scenario);
    try{
      await navigator.clipboard.writeText(u.href);
      if(exercise!==run||!dialog.open)return;
      control('link','Copied','check');set('announce','Scenario link copied.');clearTimeout(linkTimer);
      linkTimer=setTimeout(function(){control('link','Copy link','link');},1800);
    }catch(err){
      if(exercise!==run||!dialog.open)return;
      stop();selected=-1;log=false;draw();
      var label=append(el('notes'),'label','Copy scenario link');
      var input=append(label,'input','');input.readOnly=true;input.value=u.href;input.focus();input.select();
    }
  });
  // Use only the selected tool or method as a hint on first open. Never
  // import a console job, server name or form values into a rehearsal.
  function startingMode(){
    var id=q.get('mode');
    if(model.find(id))return id;
    var exampleMode={'folder-failover':'folders','test-copy':'test-hyperv',permanent:'windows-permanent',
      'windows-cutover':q.get('rehearse')==='1'?'service-recovery':'windows-files',
      native:'native-storage','native-replication':'native-storage',rehearsal:'service-recovery'};
    if(Object.hasOwn(exampleMode,q.get('example')))return exampleMode[q.get('example')];
    if(!document.querySelector('#tabButtonMigration[aria-selected="true"]'))return;
    var active=document.querySelector('#migrationNav [data-tool][aria-pressed="true"]');
    if(!active)return;
    var tool=active.dataset.tool;
    if(tool==='wizard'){
      var method=document.querySelector('#migrationHost [data-nw-method][aria-pressed="true"]');
      if(!method)return;
      var pick=modes.find(function(m){return m.method===method.dataset.nwMethod&&m.family!=='test';});
      return pick&&pick.id;
    }
    if(tool==='shares')return document.querySelector('#tabFiles.active')?'folders':'shares';
    if(tool==='restore')return document.querySelector('#restoreFromLive:checked')?'roles':'restore';
    return {movevms:'vmware',servers:'waves',plan:'rolling',diskcopy:'manual',failover:'test-hyperv',
      dcmove:'dc',sqlmove:'sql-log',convert:'convert',rollback:'one-click'}[tool];
  }
  function show(){
    if(!run)choose(startingMode(),q.get('scenario'));
    if(!dialog.open)dialog.showModal();
    draw();links[run.mode.id].scrollIntoView({block:'nearest'});
    el('run').focus({preventScroll:true});
  }
  function launch(id,name){
    var b=document.createElement('button');b.type='button';b.id=id;b.className='practice-open';
    b.innerHTML=icon('logo')+'<span>'+name+'</span>';
    b.setAttribute('aria-haspopup','dialog');b.setAttribute('aria-controls',dialog.id);
    b.title='Practice a cutover, failover or rollback using fictional servers';
    b.addEventListener('click',show);return b;
  }
  var wizard=document.querySelector('#migrationNav [data-tool="wizard"]');
  if(wizard)wizard.after(launch('practiceNav','Cutover simulator'));
  var bar=document.getElementById('demoBadge');
  if(bar)bar.insertBefore(launch('practiceOpen','Simulator'),bar.querySelector('button'));
  var example=q.get('example');
  if(example==='cutover')show();
  if(example==='tool'){
    // Resolve only known catalog entries. Opening the real tool never
    // applies the fictional steps or changes an existing demo job.
    var related=model.find(q.get('mode')),target=relatedTool(related);
    if(!target)return;
    document.getElementById('tabButtonMigration').click();
    var item=document.querySelector('#migrationNav [data-tool="'+target+'"]');
    if(!item)return;
    var parent=item.closest('details');if(parent)parent.open=true;
    item.click();
    if(target==='servers')document.querySelector('.tool-pane.active [data-plans-mode="plans"]').click();
    if(target==='shares')document.querySelector('.tool-pane.active [data-fs-mode="'+related.method+'"]').click();
    if(target==='restore')document.getElementById(related.method==='servermove'?'restoreFromLive':'restoreFromPackage').click();
    return;
  }
  if(['outage','windows-cutover','test-copy','folder-failover','permanent','native-replication'].includes(example)){
    var tab=document.getElementById('tabButtonMigration'),more=document.getElementById('migMoreTools');
    tab.click();
    if(more)more.open=true;
    var tool=example==='test-copy'||example==='permanent'?'failover':example==='folder-failover'?'shares':'replicate';
    document.querySelector('#migrationNav [data-tool="'+tool+'"]').click();
    if(example==='permanent'){
      var tries=0,loadTarget=setInterval(function(){
        var sel=document.getElementById('fvTargetSelect'),action=document.getElementById('bhPermOpen');
        if(sel.querySelector('option[value="tg-permanent"]')&&sel.value!=='tg-permanent'){
          sel.value='tg-permanent';sel.dispatchEvent(new Event('change'));
        }
        if(action.offsetWidth){clearInterval(loadTarget);action.scrollIntoView({block:'center'});}
        else if(++tries>=50)clearInterval(loadTarget);
      },100);
    }
    if(tool==='shares')document.querySelector('.tool-pane.active [data-fs-mode="files"]').click();
    if(tool==='replicate'){
      var wanted=example==='outage'?'ag1|j-sql01':example==='native-replication'?'ag-native|j-native':'ag4|j-filesrv02';
      var attempts=0,select=setInterval(function(){
        var cell=document.querySelector('#rpAgents tr[data-rp-row="'+wanted+'"] td:first-child');
        if(cell){clearInterval(select);cell.click();}
        else if(++attempts>=40)clearInterval(select);
      },100);
    }
  }
}
window.addEventListener('load',mount,{once:true});
})(window.__DEMO_INTERNAL__);
