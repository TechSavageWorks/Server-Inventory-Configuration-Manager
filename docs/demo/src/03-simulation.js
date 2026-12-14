/* Step engine. Each tab runs an isolated in-memory exercise. The controls
   and tests use the same transitions, including refusals and rollback. */
(function (X) {
'use strict';
var modes=X.practiceModes;
function fault(id, label, reason, repair, changes) {
  return {id:id,label:label,reason:reason,repair:repair,changes:changes};
}
function step(id, title, text, seconds, changes, problem, gate) {
  return {id:id,title:title,text:text,seconds:seconds,changes:changes||{},problem:problem,gate:gate};
}
var refusal=fault('isolation','Source shutdown unconfirmed',
  'The source may still be online after the shutdown request. The target cannot take the same identity.',
  'Verify power and network isolation separately before continuing.',{source:'Power unknown',owner:'unknown'});
var clientFail=fault('validation','Client validation fails',
  'The client check failed after startup. Keep the source isolated until the target workload is isolated or repaired.',
  'Correct the application or permissions and repeat the client test.');
var finalFail=fault('final','Final copy fails',
  'The last transfer failed before takeover. The previous complete copy is retained. No destination has been activated.',
  'Fix the copy error and retry this step, or recover the source.');
var rollbackFail=fault('rollback','Rollback cannot isolate target',
  'The target workload is still active or its status is unknown. Restoring the source now could leave two writers.',
  'Verify that the target workload has stopped serving clients. Retry isolation before restoring the source.');
var transferFail=fault('transfer','Transfer interrupted',
  'The receiver stopped responding before verification. The incomplete copy cannot be used.',
  'Reconnect the same receiver and verify the selected data again.');
var readinessFail=fault('preflight','Readiness check fails',
  'The destination or recovery evidence does not match the reviewed plan. No change is authorized.',
  'Recheck the source, destination and recovery evidence, then review the corrected plan.');
var dnsFail=fault('network','Network handoff fails',
  'A client still resolves the old endpoint. The target stays isolated and the source remains unavailable.',
  'Correct the approved network mapping and repeat the lookup from a client.');
function nativeSteps(m,back){
  var sr=m.native==='storage-replica',sql=m.native==='sql',s=[];
  function put(){s.push(step.apply(null,arguments));}
  if(back){
    put('handoff','Recheck the saved copy',sr?
      'Check the original direction, both data volumes, both log drives and the groups recorded for this job.':
      'Verify the same healthy application copy is still present on both servers. The application retains control of it.',9,{},
      fault('rollback',sr?'Partnership direction changed':'Copy ownership changed',
        'The saved copy no longer matches the live check. Leave the file job paused. No handoff has occurred.',
        'Have the administrator verify and restore the original identities and direction. Review both servers again.'));
    put('release',sr?'Disconnect the partnership':'Finish monitoring',sr?
      'Confirm '+m.target+' again. Disconnect only this job’s partnership and its recorded groups. Verify the mount points before releasing the file plan.':
      'Confirm '+m.target+' again. End monitoring without activating or removing the database. Leave its working folders outside the file job.',14,
      {target:sr?'Checking mounts':sql?'Secondary kept':'Passive copy kept',point:'Job paused'},null,'Confirm '+m.target);
    if(sr)put('remount','Verify the original mounts','Check that the partnership and both groups are gone and both original drives are accessible. Clear the old file comparison.',12,
      {target:'X: available',point:'Compare again'},fault('remount','Destination stays hidden',
        'Windows has not confirmed the original mount. Keep the reservation and the file job paused.',
        'Verify the original volume identity and mount with Windows. Check status again before completing the return.'));
    put('files','Leave the file job paused',sr?'The next file pass compares all files again. Review the plan before resuming.':
      'Check that the database and log drives remain excluded. Review the job before resuming scheduled file copies.',6,
      {reserved:false,retained:!sr,compareAgain:sr});
    return s;
  }
  put('check','Check the saved pair','Use a saved Windows file job with one paired target. Verify access, both server names and the backup. Client traffic stays on '+m.source+'.',7,
    {point:'Pair checked'},readinessFail);
  put('pause','Pause file copies','Pause scheduled and quick file passes. Keep the application running on the source. The file job stays paused until you resume it separately.',5,
    {point:'Job paused'},null,'Pause file job');
  put('review','Review provider requirements',m.copy,12,{},fault('requirements',
    sr?'Destination contains data':sql?'Group cannot seed':'Passive copy path in use',
    sr?'The proposed destination is occupied. The existing data must stay intact.':
    sql?'The existing group does not meet the synchronous seeding requirements. No database was added.':
    'A mailbox or log folder is already in use. No passive copy was added.',
    sr?'Choose a verified empty destination. Check the mapping and topology again.':
    sql?'Have the database administrator verify both group members and seeding permissions, then repeat the review.':
    'Have the Exchange administrator verify empty folders outside the file plan and check the group again.'));
  put('reserve','Confirm the destination','Review the plan and confirm '+m.target+' by name. Both servers reserve this file job. File copies and cutover stay blocked during native replication.',8,
    {reserved:true,target:'Reserved',point:'Setup requested'},fault('identity','Review expired',
      'The one-use review is no longer valid. Nothing was started.','Check both server identities and create a fresh review before confirming again.'),'Confirm '+m.target);
  put('status','Read both servers',m.start,19,{target:sr?'X: hidden':'Seeding',point:'Copying'},
    fault('reply','Setup reply lost','The requester did not receive the result. Setup may already have started. Do not send another setup request.',
      'Open Native copy status. Check the saved operation on both servers and continue monitoring the same copy.',{target:'Unconfirmed',point:'Job held'}));
  put('verify','Verify the native copy',m.check,26,
    {target:sr?'X: protected':sql?'Secondary ready':'Passive copy ready',point:'Healthy',healthy:true},
    fault('validation','Provider status uncertain','The latest check does not confirm a healthy copy. Keep the file job paused and wait before the handoff.',
      'Confirm the saved provider identities and check synchronization on both servers.'));
  return s;
}
function normal(m) {
  if(m.native)return nativeSteps(m,false);
  var f=m.family, s=[], test=f==='test', monitor=f==='monitor', folder=f==='folder',
      windows=f==='windows', database=f==='sql', dc=f==='dc', media=f==='media',
      vm=f==='vm', role=f==='role'||f==='restore', share=f==='share'||folder;
  function put(){s.push(step.apply(null,arguments));}
  if(f==='permanent'){
    put('check','Check the running VHDX',m.copy,10,{point:m.point},readinessFail);
    put('hold','Pause application writes','Keep applications stopped until both the boot and data volumes have been checked. Confirm the active Windows installation is on the VHDX.',8,
      {owner:'none',source:'Writes stopped'},null,'Hold writes');
    put('map','Confirm the empty disk','Check WEB01 and the number of the empty disk. Disk 2 will be formatted for D: in this simulation. Keep the system disk out of the selection.',9,{},
      fault('mapping','Disk selection changed','Disk 2 now contains a partition. Stop before formatting anything.',
        'Check the disk identity, capacity and empty status again. Review the corrected selection.'),'Confirm disk 2');
    put('prepare','Move the data volume','Copy D: onto the confirmed physical disk, transfer the letter and detach the data VHDX. Save the startup settings and prepare one recovery boot.',42,
      {target:'D: prepared',permReady:true,point:'Undo available'});
    put('offline','Restart into recovery',m.start,76,{source:'Fallback held',target:'System copied',point:'VHDX retained'},
      fault('offlineCopy','Offline copy fails','Recovery reports a failed copy. In this example the host files were put back and the server restarted from the VHDX.',
        'Review the recovery record. Check the host volume and the fallback before another attempt.',{source:'VHDX boot',target:'Copy failed'}),'Restart in demo');
    put('start','Check physical startup','Confirm that Windows started from the physical volume before promoting it as the default. Undo preparation is no longer available after a successful physical boot.',29,
      {target:'Physical boot',physical:true,point:'VHDX retained'},fault('boot','Physical boot fails',
        'The server returned to the VHDX. Confirm that disk and the previous startup settings before recovery. Keep client writes paused.',
        'Correct the boot issue and repeat the physical startup check.',{source:'VHDX boot',target:'Boot failed'}));
    put('publish','Resume on physical disks','Verify boot order and data drive letters. Start the application only on the physical installation.',10,
      {source:'Fallback held',target:'Serving clients',owner:'target',activated:true});
    put('verify','Keep the fallback',m.check,12,{},fault('validation','Data check fails',
      'Windows started on physical storage but the application cannot open D:. The old VHDX is now a separate recovery option.',
      'Check the data volume, mount and application access. Keep the old copies until verified.'));
    return s;
  }
  put('check',dc?'Check domain health':m.observe==='off'?'Review monitoring':m.production?'Review production startup':monitor?'Arm monitoring':'Review readiness',
    dc?'Verify DNS, SYSVOL, replication and the role owners on both domain controllers. Never clone a DC.':
    m.observe==='off'||m.production?m.copy:
    monitor?'A complete copy is available. Watch heartbeats every 30 seconds. In this exercise the threshold is three misses.':
    m.sqlTest?'Confirm that the test name is unused and that the backup path and free space are suitable. Users stay on the original database.':
    test?'Select a complete point, an isolated test network and a disposable test VM. Production stays online.':
    f==='lab'?'Concept exercise only. The released product does not provide this write-level driver.':
    'Check the machine identities, capacity, credentials and recovery plan. Record the original configuration before making changes.',
    8,{},dc?fault('preflight','Domain health fails','SYSVOL is unavailable on a controller. Promotion and role transfers must wait.','Restore domain replication and check all controllers.'):readinessFail);
  if(monitor) {
    if(m.observe==='off'){
      put('client','Receive a client report',m.start,90,{source:'Unreachable',owner:'unknown'});
    }else if(m.production){
      put('power','Verify source power',m.copy,12,{source:'Offline',owner:'none'},refusal);
    }else{
      put('missed','Detect lost heartbeats',m.copy+' Three checks are missed over 90 simulated seconds.',90,
        {source:'Unreachable',owner:'unknown'},fault('agent','Only the agent stops',
          'The machine still answers. An agent outage alone cannot trigger takeover.',
          'Restore the agent. The exercise then repeats with a genuine source outage.',{source:'Agent unavailable',owner:'source'}));
      put('witness','Check the witness','A second server answers from the receiver. This distinguishes a source outage from lost connectivity at the receiver.',5,
        {},fault('witness','Witness also unreachable','The receiver may have lost its network. Missed checks do not establish a source outage. Hold failover.',
          'Restore the witness connection and reassess reachability.'));
    }
    if(m.observe){
      put('observe',m.observe==='off'?'Check the standby':'Receive the alert',m.check,6,
        {source:'Offline',owner:'none'},fault('validation','Outage unconfirmed',
          'The old server might still accept writes. The replica stays offline.','Check the original with the site operator.'));
      return s;
    }
    put('point','Select a complete point',m.live?'Every mapped drive has a complete pass. Ignore incomplete changes. No final copy can run.':
      'Use the newest common recovery point for all disks. Changes after this point may be missing. No final copy can run.',7,
      {target:'Recovery point ready',point:m.point},fault('point','No complete recovery point',
        'One volume has no matching complete recovery point. Starting a mixed copy is unsafe.',
        'Locate and verify an earlier complete copy of the entire server.'));
    put('isolate',m.production?'Confirm production startup':m.automatic?'Trigger automatic failover':'Approve one-click failover',
      'The original is down and isolated in this exercise. The receiver uses the last complete copy. It sends no shutdown or final-copy command to the source.',3,
      {source:'Offline',owner:'none'},null,m.automatic?null:m.production?'Start production VM':'Fail over now');
  } else if(f==='rehearsal') {
    put('copy','Pause replication',m.copy,3,{point:m.point,target:'Unchanged'});
    put('stop','Stop selected services','Stop active dependents first and record their previous states. Leave already stopped services alone.',9,
      {source:'Services stopped',owner:'none'});
    put('injected','Simulate a failed copy',m.start,2,{target:'Unchanged'});
    put('restart','Recover the source','Restart the recorded services in reverse stop order. The target has not taken over.',12,
      {source:'Serving clients',owner:'source'},fault('restart','A service fails to restart',
        'A source service did not return. The job stays paused and the replacement is untouched.',
        'Resolve the start error. Restore the remaining service and recheck its state.'));
    put('verify','Verify recovery',m.check,6,{source:'Serving · job paused'});
    return s;
  } else {
    if(m.wave)put('schedule','Wait for the window','The scheduled wave opens. Verify both copies and the dependency order before disconnecting clients.',30);
    if(media&&!m.image)put('freeze','Freeze writes','Take the workload offline or stop changes before this one-time transfer. Capture any outstanding writes separately.',10,
      {source:'Writes stopped',owner:'none'});
    put('copy',m.sqlTest?'Restore a test copy':test?'Hold the replica':dc?'Promote the new DC':m.cold?'Plan offline copy':database?'Prepare the database':
      m.image?'Import the offline disk':m.restored?'Match restored disks':f==='reverse'?'Compare original disks':f==='rolling'?'Evacuate guests':role?'Review configuration':windows?'Compare staged drives':'Verify the copy',
      m.copy,m.cold?5:32,{target:test?'Test storage ready':dc?'Replicating':m.cold?'Waiting for copy':'Prepared',
        point:m.cold?'No seed':m.point},f==='reverse'?fault('identity','Original disk identity changed',
          'A disk does not match the recorded original. The failback receiver refuses it. The DR system remains active.',
          'Attach the matching original disks and check the identities again.'):
      m.sqlTest?fault('restore','Test restore fails','A log backup is unavailable. Production continues on SQL12.','Verify the backup chain and restore a fresh test copy.'):
      test?fault('hold','Replica is busy','Another task is using the disks. No test copy can start.','Wait for a complete idle point and retry.'):
      role?fault('package','Prerequisite missing','A required Windows component or package dependency is missing.','Correct the prerequisite and repeat the review.'):
      m.cold?null:transferFail);
    if(m.restored)put('catchup','Catch up since backup',
      'Compare the restored disks with the new source snapshot. Replace changed blocks and verify a common recovery point.',45,
      {point:'Changes verified'},fault('seed','Restored disk does not match',
        'One restored disk has a different identity. The recovered set is incomplete. Keep the source serving.',
        'Select and check the matching disk, then repeat the comparison.'));
    if(test) {
      put('test',m.sqlTest?'Open the test database':m.wave?'Start isolated guests':'Start the isolated VM',m.start,25,
        {target:m.sqlTest?'Test DB online':m.wave?'Test guests running':'Isolated VM running',point:m.platform?'Copying again':m.point},
        m.sqlTest?fault('boot','Test database fails to open','The production database and alias remain unchanged.','Check recovery status and test access again.'):
        fault('boot','Test VM fails to boot',
        'The test VM failed. Production is still online and the parent copy is intact.','Review the test boot disk and try again.'));
      put('verify','Validate the test',m.check,12,{},fault('validation','Test application fails',
        'The test is isolated. No production writes were redirected.','Fix the test configuration and repeat the check.'));
      return s;
    }
    if(folder){
      put('stop','Stop client writes','Disconnect active writers on the old paths. Verify the current list of shares before the last pass.',8,
        {source:'Writes stopped',owner:'none'},fault('stop','A file is still in use',
          'One user is still writing. The original remains active.','Close the remaining file and repeat the check.'));
      put('final','Run the final copy','Copy the last changes and check file counts before recreating any share.',16,
        {point:'Final pass verified',target:'Copy ready'},finalFail);
      put('publish','Recreate the shares',m.start,10,{target:'Shares created',shared:true},
        fault('share','Share creation fails','The share name already exists on FS02. Client access has not moved.','Resolve the name conflict and review the permissions again.'));
      put('isolate','Confirm the old server is off','Verify that FS01 is shut down and isolated. The old address must be free before assigning it to FS02.',12,
        {source:'Offline',owner:'none',stopped:true},refusal);
      put('network','Move the client address','Move the old address and apply the reviewed name or DNS change. Check that clients reach only FS02.',8,
        {target:'Serving clients',owner:'target',activated:true},fault('network','Address already in use',
          'The old address could not be assigned. FS02 has the shares but client access has not moved.',
          'Check which endpoint owns the address and retry, or undo just the completed steps.'));
      put('verify','Test the share paths',m.check,9,{},clientFail);
      return s;
    }
    if(m.journal){
      put('quick','Copy eligible changes',
        'A quick pass sends two small documents. The locked database and a folder rename wait for the regular pass. The recovery time still reflects the oldest complete drive.',
        4,{point:'Changes deferred',target:'2 files updated'});
      put('regular','Run the scheduled pass',
        'Compare the folders and use a temporary VSS snapshot for files in use. Check the result on every drive before advancing the recovery point.',
        38,{point:'3 drives verified',target:'Prepared'},
        fault('vss','VSS cannot read a file','The locked database is still pending. The successful quick copy cannot make this drive current.',
          'Resolve the shadow copy error and retry the scheduled pass. The existing stage can be compared again.'));
    }
    if(dc){
      put('roles','Move the roles',m.start,15,{source:'Still a DC',target:'Owns roles',owner:'target'},
        fault('roles','Role transfer fails','The current owner retains its FSMO roles. Do not retire either DC.','Recheck replication and the current FSMO owners.'));
      put('verify','Check domain clients',m.check,12,{},fault('validation','DNS verification fails',
        'Clients cannot resolve the new DC. DC01 is still available for a supported role reversal.','Correct DNS, verify replication and retest.'));
      put('retire','Retire the old DC','Demote DC01 after validation. From this point, returning the old DC requires a new promotion and role transfer. Never start a stale DC image.',36,
        {source:'Demoted',retired:true},null,'Demote in demo');
      return s;
    }
    if(m.multiple)put('secondary','Check the secondary','The secondary has caught up. Compare each destination independently before choosing the primary.',8,{},
      fault('lag','Secondary falls behind','The DR site is one round behind. The primary is current. This exercise waits for both copies.','Let the secondary catch up and verify its recovery time.'));
    if(!media && !m.cold) {
      put('stop',database?'Disconnect writers':share?'Stop client writes':vm?'Shut down the VM':f==='rolling'?'Check evacuation':f==='reverse'?'Quiesce '+m.source:'Quiesce the source',
        database?'Drain database sessions and hold the original SQL Agent jobs. Only the selected database moves.':
        share?'Disconnect users and prevent further writes to the old shares. Check open files before the last pass.':
        vm?'Shut the original guest down before reading the last changed blocks. Keep the original VM for rollback.':
        f==='rolling'?'Verify that guests are running elsewhere. Confirm the restore point and recovery media before rebuilding this host.':
        'Stop '+(m.services||'the selected services')+' and their active dependents. Record stop order so recovery can restart only what was running.',
        12,{source:vm?'VM stopped':'Writes stopped',owner:'none'},
        fault('stop','A workload will not stop','The source is still serving writes. The target has not been activated.','Resolve the open session or service and recheck the stop order.'));
    }
    if(m.cold)put('off','Shut down the original','Confirm the source VM is off before starting the full disk transfer.',14,{source:'VM stopped',owner:'none'},refusal);
    if(!media && f!=='rolling' && !role) {
      put('final',m.cold?'Copy offline disks':database?'Complete SQL transfer':windows?'Finish all drives':'Run the final pass',
        m.final||(m.cold?'Copy the full offline disk set, validate the images and keep the old VM powered off.':
        windows?'Finish each mapped drive, including files that were locked. Keep the last good stage until every drive verifies.':
        f==='lab'?'Model draining the ordered queue to the last acknowledged sequence.':
        share?'Copy remaining changes and verify file counts, share definitions and permissions.':
        'Send the final changes and verify a single consistent point before enabling the target workload.'),m.cold?180:18,
        {point:'Final pass verified',target:'Final copy ready'},windows?fault('final','Final drive copy fails',
          'The final drive pass failed before shutdown. The receiver requests service recovery for this attempt. The previous stage is retained.',
          'Review the affected drive and run a fresh pass. The source must stay active until recovery is verified.',
          {source:'Services restored',owner:'source',target:'Stage retained'}):finalFail);
    }
    if(m.manualPower)put('isolate','Verify manual shutdown',
      'The final pass has finished. The operator must shut the original down and confirm its power and network state before starting the replacement.',
      18,{source:'Off · verified',owner:'none'},refusal,'Confirm isolation');
    else if(!m.cold)put('isolate',database?'Fence the old database':share?'Protect the old shares':role?'Drain the old endpoint':'Confirm isolation',
      database?'Keep the old database restoring or read-only and its jobs disabled. Other databases remain online.':
      share?'Check that nobody can write through the original path. Confirm the original address is clear before reusing it.':
      role?'Keep the old endpoint out of service while redirecting clients. Preserve its original configuration.':
      f==='reverse'?'Confirm '+m.source+' is offline or disconnected before restarting '+m.target+'. The DR server was the active writer.':
      'Confirm the source is off or disconnected before reusing its identity. A shutdown request alone is insufficient.',
      10,{source:database?'Read-only':share?'Writes blocked':'Isolated',owner:'none'},
      (database||share||role)?fault('isolation','Old endpoint still writable',
        'An old client connection is still writable. The new endpoint cannot accept writes.','Drain the remaining sessions and verify isolation.'):refusal);
  }
  if(windows||m.live)put('prepare','Prepare the restart','Review the boot entry, driver support, original installation and mapped data drives. Do not assign an identity until the original is isolated.',8,{target:'Restart prepared',prepared:true},
    fault('prepare','Boot preparation fails','The new boot entry is incomplete. Both machines remain isolated.','Repair the boot configuration or begin recovery.'));
  put('start',share?'Publish the shares':database?'Bring the database online':role?'Apply selected roles':
    m.swap?'Restart and swap Windows':m.wave?'Start the database wave':f==='reverse'?'Start '+m.target:'Start the replacement',m.start,32,
    {target:share?'Shared · isolated':database?'Online · isolated':'Started · isolated'},fault('boot',share?'Share creation fails':database?'Database will not open':
      role?'Role activation fails':'Target fails to boot',
    'The target did not start correctly. Keep client access blocked and the source isolated.',
    'Repair the target configuration and repeat startup, or start rollback.',{target:'Startup failed'}));
  if(m.manualPower)s[s.length-1].gate='Restart target';
  if(m.mediaBoot)s[s.length-1].gate='Boot from disk';
  if(m.wave)put('wave','Start the application wave','DB02 accepts the dependency check. Start APP02 and confirm its connection string before releasing users.',20,
    {target:'Both waves started'},fault('dependency','First wave fails validation','APP02 stays blocked until DB02 is healthy.','Check database access and retry the dependency check.'));
  put('network',database?'Switch the SQL endpoint':share?'Redirect share clients':'Switch client access',
    'Apply the approved mapping. Check address ownership and name resolution from a client before allowing new writes.',11,
    {target:'Serving clients',owner:'target',activated:true},dnsFail);
  put('verify','Validate the workload',m.check,14,{},clientFail);
  if(monitor&&!m.production)put('return','Detect the returning source',
    'The old agent answers again. Pause its job so it cannot overwrite the active copies. Keep the two machines isolated until a return plan is reviewed.',15,
    {source:'Isolated · paused'});
  return s;
}

function rollback(r) {
  var m=r.mode, f=m.family, s=[], t=r.machine;
  if(m.native)return nativeSteps(m,true);
  function put(){s.push(step.apply(null,arguments));}
  if(f==='rehearsal'){
    put('review','Review stopped services',r.failed?
      'Resolve the failed start on the source and check which services still need attention. Leave the replacement alone.':
      'Check which source services the rehearsal stopped. The replacement has stayed unchanged throughout.',6,{},
      null,r.failed?'Confirm repair':null);
    put('restore','Recover source services','Restore only the recorded services in reverse stop order. Leave replication paused.',12,
      {source:'Serving · job paused',owner:'source'});
    put('recheck','Verify service recovery',m.check,6);
    return s;
  }
  if(m.observe){
    put('check','Check standby isolation','Verify the standby never started and confirm the original can return safely.',9,{},
      fault('rollback','Standby status unknown','The standby state could not be verified. Keep the source isolated.','Confirm that the standby is off independently.'));
    put('restore','Recover the source','Restore the original service and verify client access. The standby never took over.',17,
      {source:'Serving clients',owner:'source'});
    put('catchup','Check the next copy','Verify that replication catches up to the recovered source. Keep the original monitoring policy.',12,{point:'Caught up'});
    return s;
  }
  if(f==='test'){
    if(m.sqlTest){
      put('end','Remove the test database','Close the test connection and remove only Finance_TEST. Leave the shipping database and production data intact.',9,
        {target:'Test removed'},fault('cleanup','Test cleanup fails','A test session is still connected. Log shipping continues.','Disconnect the remaining test session.'));
      put('resume','Check log shipping','Confirm the next log backup was applied to the standby copy.',6,{point:'Logs shipping'});
      return s;
    }
    put('end','End the isolated test',m.platform?'Stop and remove only the disposable test clone. The receiver continues to get updates.':
      m.wave?'Remove the isolated test guests in reverse dependency order. Keep both production guests running.':
      'Remove the test VM and its differencing disks. Preserve the parent VHDXs and the running source.',10,
      {target:'Test removed'},fault('cleanup','Test cleanup fails',m.platform?'The clone is still in use. Production and replication continue.':
        'The test storage is still in use. Keep replication on hold.','Release the test resources and retry cleanup.'));
    put('resume',m.platform?'Check replication':'Resume replication',
      m.platform?'Verify the receiver kept its own disks and replication has continued.':'Compare new changes and catch up to the production source.',8,{point:'Caught up'});
    return s;
  }
  if(t.writes){
    put('preserve','Preserve new writes',
      'A client saved a new record only on the target. Disconnect writers and save the record separately. The operator must reconcile it before reopening access.',25,
      {preserved:true,target:'Writes preserved',owner:'none'},null,'Save test write');
  }
  if(f==='permanent'){
    if(t.physical){
      put('fence','Isolate physical Windows','Hold client access. Check the backup, retained VHDX files and boot entry. The operator must plan this return after physical startup.',14,
        {target:'Isolated',owner:'none'},fault('rollback','Fallback identity changed',
          'The retained boot entry points to a different file. Keep client access on hold.','Match the recorded VHDX and verify a separate recovery copy.',
          {owner:'none',target:'Access held'}));
      put('fallback','Review manual recovery','Undo preparation no longer applies. In this exercise the operator recovers the verified VHDX and data volumes while isolated.',30,
        {source:'VHDX isolated'},null,'Confirm recovery');
      if(t.writes)put('reconcile','Reconcile the saved write','Apply the saved record to the recovered data volume and verify it before opening client access.',16,
        {writes:false,reconciled:true},null,'Verify reconciliation');
    }else if(t.permReady){
      put('fallback','Check the VHDX boot','Confirm WEB01 is running from the recorded boot VHDX. Keep applications stopped while checking the detached data disk.',12,{source:'VHDX boot'});
      put('cancel','Undo preparation','Remove the temporary recovery entry and restore the recorded data VHDX attachment and startup settings. The physical data disk is retained.',15,
        {target:'Data retained',permReady:false},null,'Undo in demo');
    }
    put('restore','Check WEB01 on VHDX','Verify startup from the VHDX and check D: before reopening the application. Confirm the physical installation is inactive.',14,
      {owner:'source',source:'Serving clients',point:'VHDX verified'});
    return s;
  }
  if(f==='dc'){
    if(t.retired){
      put('promote','Rebuild the old DC manually','The original was demoted. Re-promote a healthy server and verify replication and SYSVOL. Never restore a stale DC by simply powering it on.',80,{source:'Replicating'},null,'Rehearse manual return');
    }
    put('handoff','Verify both controllers','Check AD replication and the current FSMO owners before moving any roles. Leave the working DC online.',9,{},
      fault('rollback','Rollback health check fails','The old controller is not ready to own roles. Keep the current owner.','Restore AD health and confirm replication.'));
    put('restore','Return the roles','Transfer roles back to the original. Restore the saved time source, DHCP and DNS settings.',16,{source:'Owns roles',target:'Secondary DC',owner:'source'});
  } else {
    if(t.activated || t.owner==='target' || t.owner==='none'|| t.owner==='unknown'){
      put('fence',f==='reverse'?'Isolate '+m.target:'Verify replacement isolation',
        f==='reverse'?'Take '+m.target+' out of service and verify isolation. Preserve its data before allowing '+m.source+' to resume writes.':
        f==='sql'?'Take the replacement database offline and disable its jobs. Keep its files for recovery.':
        f==='folder'?'Block new client writes on FS02 and confirm isolation before returning any settings. Preserve the copied folders.':
        f==='share'?'Disable the new shares and check that the new server has released the old name and address. Retain its copied folders.':
        'Stop serving clients on the replacement. Read back its power and network state. Keep all replacement data for recovery.',10,
        {target:'Isolated',owner:'none'},rollbackFail);
    }
    if((f==='windows'||m.live)&&!m.manual&&t.prepared){
      put('switchback','Switch back the target',
        'Confirm or restore the original boot choice and restart the target into its own Windows installation. Keep the moved copy offline. Check for name and address conflicts before returning the source.',
        30,{target:'Own Windows',prepared:false});
    }
    if(m.manual||t.retired||f==='monitor'||f==='reverse'){
      put('manual','Review the manual return',
        f==='reverse'?'Check the last consistent point on '+m.source+' and review any writes on '+m.target+'. The operator must return service to DR.':
        f==='monitor'?'The original may be damaged or stale. Confirm it is safe to return and reconcile data from the active copy. A source returning online alone is insufficient.':
        f==='rolling'?'Rebuild the original hypervisor and recover guests from the independent backup. A rebuilt host cannot be restored by powering it on.':
        f==='role'||f==='restore'?'Restore the saved role or system configuration and verify the old endpoint separately. There is no general automatic undo for a configuration package.':
        'Review the original media or backup, identity and boot state. Returning this workload requires operator steps. The simulator walks through them without performing them.',
        24,{source:'Return reviewed'},null,'Confirm manual recovery');
    }
    if(t.writes){
      put('reconcile','Reconcile the saved write','With the target isolated, apply the saved record to the source and verify it there before reopening access. This is an operator step.',18,
        {writes:false,reconciled:true},null,'Verify reconciliation');
    }
    if(t.activated){
      put('undo','Reverse the routing changes',
        f==='sql'?'Return the prior database alias and job schedule. Verify the replacement is still offline.':
        f==='folder'?'Reverse only the name and address changes recorded for this job. Verify that FS02 released them.':
        f==='share'?'Reverse the recorded address, alias and sharing changes in reverse order. Check the original permissions.':
        'Restore the saved adapter settings, client route and approved DNS records. Keep the target workload disconnected.',9);
    }
    if(f==='folder'&&t.shared){
      put('unshare','Remove the new shares','Remove only the shares created on FS02 for this job. The files stay in their copied folders.',5,
        {target:'Files retained',shared:false});
    }
    if(f==='folder'&&(t.stopped||r.scenario==='offline'||t.source==='Power unknown')){
      put('power','Recover the old server manually','Undo cannot power the original back on. Check isolation and any missing changes before restarting FS01 and opening the shares.',36,
        {source:'Online · isolated'},null,'Confirm manual recovery');
    }
    put('restore',f==='sql'?'Reopen the old database':f==='windows'?'Recover source services':f==='reverse'?'Restart '+m.source:'Restore the original',
      f==='reverse'?'Restore services on '+m.source+' and check client access to the DR copy. Keep '+m.target+' offline.':
      f==='windows'?'Verify the original server and restart only the services recorded by this attempt, in reverse stop order. Keep replication paused.':
      f==='sql'?'Recover the original database and re-enable the reviewed SQL jobs. The replacement database stays offline.':
      f==='agent'?'Verify the replacement is off. Bring the original back if necessary. Ask the agent to restore stopped services and pause replication.':
      'Verify the original workload, start only what was stopped and confirm the old endpoint is serving again.',16,
      {source:f==='windows'?'Serving · job paused':'Serving clients',owner:'source'});
  }
  put('recheck','Verify the return','Check application access from a client, review the last writes and retain the recovery record.',9,{point:'Return verified'});
  return s;
}
function find(id){return modes.find(function(m){return m.id===id;});}
function scenarios(m){
  if(m.native){
    var nativeOptions=[{id:'normal',label:'Set up and monitor'}];
    nativeSteps(m,false).concat(nativeSteps(m,true)).forEach(function(p){if(p.problem)nativeOptions.push(p.problem);});
    return nativeOptions;
  }
  var items=[{id:'normal',label:m.family==='permanent'?'Move onto physical disks':m.family==='test'?'Successful test':m.production?'Source already shut down':m.family==='monitor'?'Source goes offline':
    m.family==='rehearsal'?'Simulated copy failure':m.family==='reverse'?'Planned failback':m.family==='folder'?'Planned folder failover':'Successful cutover'}];
  normal(m).forEach(function(p){if(p.problem)items.push(p.problem);});
  if(m.family==='folder')items.push({id:'offline',label:'Old file server already offline'});
  if(m.family==='test')items.push({id:'cleanup',label:'Test cleanup fails'});
  else if(m.family!=='rehearsal'){
    if(m.family!=='dc'&&!m.observe)items.push({id:'writes',label:'New data after takeover'});
    items.push({id:'rollback',label:m.family==='permanent'?'Fallback identity changed':m.observe?'Standby status unknown':m.family==='dc'?'Return health check fails':rollbackFail.label});
  }
  return items;
}
function create(id,scenario){
  var m=find(id)||modes[0], selected=scenarios(m).find(function(x){return x.id===scenario;})||scenarios(m)[0];
  var forward=normal(m);
  if(selected.id==='offline'){
    forward=forward.filter(function(p){return p.id!=='stop'&&p.id!=='final';});
    var verify=forward.find(function(p){return p.id==='isolate';});
    verify.text='The original is already down. Skip the shutdown command. Verify its isolation and check that its address can be reused.';
    verify.problem=fault('isolation','Isolation unconfirmed','The old server may still be reachable. Hold the address change.','Confirm the source state independently.');
    forward[1]=step('copy','Check the last complete pass','The old file server is already down. Skip the final copy and shutdown. Changes since the last pass may be missing.',6,
      {owner:'none',source:'Offline',point:'4 min old',target:'Prepared'});
  }
  // Always stop at the operator's first disruptive action, even on auto-play.
  // Monitored failover has a separate decision (or an automatic policy).
  if(m.family!=='monitor'&&m.family!=='permanent'&&!m.native){
    var decision=forward.find(function(p){return ['stop','off','freeze','roles','test','publish','isolate'].includes(p.id)||m.image&&p.id==='copy';});
    if(decision)decision.gate=m.family==='test'?'Start test':m.family==='rehearsal'?'Rehearse recovery':
      m.family==='dc'?'Transfer roles':m.family==='folder'?'Approve failover':m.cold?'Approve shutdown':m.family==='reverse'?'Approve failback':'Approve cutover';
  }
  if(selected.id==='writes')forward.splice(forward.findIndex(function(p){return p.id==='verify';}),0,
    step('write','Record a client write','A client added a record after the switch. It exists only on the target. Account for it before rollback.',6,{writes:true}));
  return {mode:m,scenario:selected.id,steps:forward,index:0,phase:'forward',status:'ready',elapsed:0,
    machine:{source:selected.id==='offline'||m.image?'Offline':m.production?'Power unconfirmed':m.family==='dc'?'Owns roles':m.family==='reverse'?'Serving from DR':'Serving clients',
      target:m.family==='monitor'?'Replica available':'Standby',owner:selected.id==='offline'||m.image?'none':m.production?'unknown':'source',
      point:m.family==='monitor'?m.point:'Pending check'},history:[],failed:null,triggered:false};
}
function record(r,title,text,kind){
  r.history.push({title:title,text:text,kind:kind,at:r.elapsed,phase:r.phase,owner:r.machine.owner,
    source:r.machine.source,target:r.machine.target,point:r.machine.point});
}
function current(r){return r.steps[r.index]||null;}
function completed(r){return r.index===r.steps.length;}
function needsDecision(r){return !!(current(r)&&current(r).gate);}
function advance(r,approved){
  var p=current(r);
  if(!p||r.failed||p.gate&&!approved)return false;
  r.elapsed+=p.seconds;
  if(!r.triggered&&p.problem&&p.problem.id===r.scenario){
    r.triggered=true;r.failed=p.problem;r.status='failed';
    Object.assign(r.machine,p.problem.changes);
    record(r,p.problem.label,p.problem.reason,'error');
    return true;
  }
  Object.assign(r.machine,p.changes);
  r.index++;
  record(r,p.title,p.text,p.id==='injected'?'warning':'ok');
  r.status=completed(r)?(r.phase==='rollback'?'returned':r.mode.family==='rehearsal'?'paused':'complete'):'active';
  return true;
}
function retry(r){
  if(!r.failed)return false;
  if(r.failed.id==='final'&&r.mode.family==='windows'){
    // A recovered source cannot jump directly to the swap. Recheck and
    // quiesce again before the new attempt, keeping the previous stage.
    r.index=0;
  }
  record(r,'Correction applied',r.failed.repair,'repair');
  r.status='active';r.failed=null;
  return true;
}
function canReturn(r){
  if(r.phase!=='forward'||r.index===0||r.status==='paused')return false;
  if(r.mode.native)return !!r.machine.healthy&&!!r.machine.reserved;
  if(r.mode.family==='test')return r.index>=2;
  if(r.mode.family==='dc')return !!r.machine.retired||r.machine.owner==='target';
  return r.machine.owner!=='source'||!!r.machine.activated||!!(r.failed&&r.failed.id==='final')||r.status==='complete';
}
function beginReturn(r){
  if(!canReturn(r))return false;
  r.steps=rollback(r);r.index=0;r.phase='rollback';r.status='active';r.failed=null;
  if(r.mode.native)record(r,'Handoff requested','Verify the saved copy. Clients stay on the original server.','repair');
  else record(r,r.mode.family==='test'?'Ending test':'Recovery requested','Review the return sequence before restoring access.','repair');
  return true;
}
X.practice={modes:modes,find:find,scenarios:scenarios,create:create,current:current,completed:completed,
  needsDecision:needsDecision,advance:advance,retry:retry,canReturn:canReturn,beginReturn:beginReturn};
})(window.__DEMO_INTERNAL__);
