/* Fictional exercises for the browser demo only. The catalog's method keys
   match migrationModes in the application. No discovery, disk or network I/O. */
(function (X) {
'use strict';
var modes = [];
function add(group, method, family, id, name, source, target, copy, start, check, options) {
  modes.push(Object.assign({group:group, method:method, family:family, id:id, name:name,
    source:source, target:target, copy:copy, start:start, check:check}, options));
}
var win='Windows servers', vm='Virtual machines', repl='Server replication', jobs='Data and roles',
    dr='Failover and recovery', disks='Disks and hosts';
var boot='Check the OS, all expected disks, the new network adapter and a client connection.',
    client='Open the application from a client and check the service account, data and scheduled backups.',
    files='Check the Windows identity and services. Open a share from a client, verify permissions and confirm D: and E: are online.',
    sql='Run a client query, check logins and SQL Agent jobs, then confirm the alias points to the right instance.';

add(win,'livetarget','windows','windows-files','Windows drive swap','FILE-SRV02','FILE-NEW',
  'Compare the staged C: files in C:\\Moved server\\C\\ with the source. D: and E: keep their mappings. Read locked files from VSS without transferring snapshot history.',
  'Restart FILE-NEW. The offline swap puts the staged Windows tree in place and preserves the previous installation for recovery.',files,
  {channel:'Files + VSS',point:'3 drives verified',swap:true});
add(win,'livetarget','windows','windows-journal','Live files and locked files','FILE-SRV02','FILE-NEW',
  'Start with a clean file pass on C:, D: and E:. Watch the existing NTFS change journal for small updates. It records changed paths, not the write contents.',
  'Restart the target into the verified Windows files. Reconnect the two data volumes using the saved mappings.',files,
  {channel:'NTFS + VSS',point:'Clean baseline',swap:true,journal:true});
add(win,'livetarget','windows','windows-vhdx','Windows boot from VHDX','APP03','APP03-NEW',
  'Synchronize the system disk into a VHDX on the running Windows target. Check boot support, storage and free space.',
  'Prepare the boot entry and restart into the replica. Attach the remaining virtual disks using the saved drive letters.',client,
  {channel:'Native VHDX',point:'2 disks verified'});
add(win,'livetarget','windows','windows-mixed','VHDX and data files','APP04','APP04-NEW',
  'Check the system VHDX and the separate D: file pass. Both must finish before the new Windows installation can start.',
  'Boot the system VHDX and reconnect the target data volume as D:. Keep the original host installation available.',files.replace('D: and E: are','D: is'),
  {channel:'Mixed copy',point:'Disk + files ready'});
add(win,'livetarget','permanent','windows-permanent','Make a VHDX move permanent','WEB01 · VHDX','WEB01 · disk',
  'WEB01 already runs from a VHDX. Both sides represent the same computer. Check Windows Recovery, free space on the physical NTFS volume and the separate backup.',
  'Windows Recovery reads the boot VHDX, keeps existing host files in Before permanent and copies Windows onto the physical volume. The VHDX remains the fallback during startup.',
  'Verify physical startup, D: and client access. Keep the fallback and VHDX files. Removing them is a separate confirmation after a successful physical boot.',
  {channel:'Same computer',point:'VHDX boot',manual:true});
add(win,'livetarget','windows','windows-manual','Manual shutdown and restart','APP03','APP03-NEW',
  'Verify the existing C: stage and D: file pass. Automatic shutdown and automatic restart are both off. The operator controls the two power changes.',
  'Start the prepared target manually after independently verifying that the old server is isolated. Check that the moved Windows system actually booted.',client,
  {channel:'Manual restart',point:'2 drives verified',swap:true,manualPower:true});
add(win,'livetarget','rehearsal','service-recovery','Service recovery rehearsal','FILE-SRV02','FILE-NEW',
  'Verify the last complete file pass and the selected service list. Pause this job before stopping anything.',
  'Force a copy error on the source. Do not copy data, switch identities, restart the target or shut the source down.',
  'Check that only the previously running services restarted. The same recovery point is available and replication stays paused.',
  {channel:'Source only',point:'Copy unchanged'});

// These providers keep serving the original. Finishing a native monitoring
// session is a handoff, never an application failover.
var nativeGroup='Windows native replication';
add(nativeGroup,'livetarget','native','native-storage','Storage Replica','FILE01','FILE02',
  'Protect D: on FILE01 with a dedicated empty X: on FILE02. Use separate empty log drives L: and K:. Windows stays on file copies.',
  'Windows replaces the destination contents and hides X: during replication. Track the initial copy and check the original direction.',
  'Review the original servers, volume identities and direction before disconnecting this partnership. FILE01 keeps serving clients.',
  {channel:'Storage Replica',native:'storage-replica'});
add(nativeGroup,'livetarget','native','native-sql','SQL Server Always On','DB01','DB02',
  'Add Finance to the existing FinanceAG group. Check two synchronous members, automatic seeding, backups and permissions. Leave the database and log drives out of the file job.',
  'SQL Server seeds the secondary. Check both replicas and the send and redo queues. Keep DB01 as primary.',
  'Finish monitoring to leave the secondary in SQL Server. A database administrator handles activation or removal separately.',
  {channel:'Always On',native:'sql'});
add(nativeGroup,'livetarget','native','native-exchange','Exchange passive copy','MAIL01','MAIL02',
  'Seed the Staff mailbox database to a passive copy in the existing database availability group. Check both members and empty destination folders outside the file job.',
  'Exchange seeds MAIL02. Watch the copy and replay queues. MAIL01 keeps the active mailbox database.',
  'Finish monitoring to leave the passive copy in Exchange. An Exchange administrator handles activation or removal separately.',
  {channel:'Exchange DAG',native:'exchange'});

function agent(id,name,source,target,copy,start,options) {
  add(repl,'replicate','agent',id,name,source,target,copy,start,boot,
    Object.assign({channel:'Changed blocks',point:'Complete round'},options));
}
agent('p2v','Windows agent to Hyper-V','SQL01','HV01',
  'Read changed blocks from the same VSS round on the two physical disks. Verify the VHDX copies before stopping SQL.',
  'Create a production VM from both VHDX files on HV01. Attach the mapped switch and start SQL01.',{channel:'P2V',services:'SQL Server Agent and SQL Server'});
agent('linux','Linux agent','WEB03','HV02',
  'Read the Linux volumes through the agent and check the available snapshot method. Verify the replicated disks and boot layout.',
  'Start the Linux copy on the new host. Check the boot loader, storage drivers, mounts and network interface names.',{services:'the web and database services'});
agent('physical','Receiver media · V2P','ERP-VM','ERP-NEW',
  'Boot the physical target from receiver media. Match the serials and capacities of the destination disks before the simulated overwrite.',
  'Remove the receiver media and boot the physical server with its storage and network drivers.',{channel:'V2P',mediaBoot:true,manual:true});
agent('p2p','Physical to physical','BRANCH01','BRANCH02',
  'Pair both physical machines. Match the receiver media disks by identity and size, then transfer the selected source disks.',
  'Remove receiver media. Boot the new hardware and load its storage and network drivers.',{channel:'P2P',mediaBoot:true,manual:true});
agent('fanout','Multiple receivers','DB01','HV01 + DR01',
  'Send one consistent snapshot to two receivers. Compare both recovery points. Only the primary receiver is selected for takeover.',
  'Start the primary VM on HV01. Keep DR01 isolated and retain its own recovery point.',{channel:'Direct copies',multiple:true});
agent('chain','Chained replication','HQ01','HV01 → DR02',
  'The server sends one copy to HV01. HV01 forwards it to DR02. Compare the two recovery points and select the primary.',
  'Start the primary on HV01. DR02 remains a separate standby, even if it needs to catch up.',{channel:'Relay',multiple:true});
agent('offline-seed','Offline seed and catch-up','BRANCH02','DR-HV',
  'Import a fictional offline seed, compare receiver blocks and send changes made while the seed was in transit.',
  'Create the VM from the updated seed only after the final comparison.',{channel:'Seed + delta'});
agent('restored','Start from a restored copy','ACCT02','HV02',
  'Pause before the first round. Pair each restored VHDX with its original disk. Verify the disk sizes, import the restored copies and compare them with the source.',
  'Use the completed and verified changes since the backup to start ACCT02. Keep the original and a separate verified backup available.',
  {channel:'Backup + delta',point:'Backup compared',restored:true});
function virtual(method,id,name,source,target,copy,start,options) {
  add(vm,method,'vm',id,name,source,target,copy,start,boot,
    Object.assign({channel:'VM disks',point:'Replica verified'},options));
}
virtual('movevms','vmware','VMware to Hyper-V','APP01','HV01',
  'Snapshot APP01 in vCenter. Copy the VMDKs, then use available changed-block tracking for the next pass.',
  'Create the matching Hyper-V generation, attach the converted VHDX files and start the replacement.',{channel:'VMware CBT'});
virtual('movevms','hyperv','Hyper-V to Hyper-V','HV01 / WEB01','HV02',
  'Check the VM generation and checkpoint chain. Use resilient change tracking where available to synchronize the copy.',
  'Register WEB01 on HV02 and assign the destination switch. Keep the original VM disconnected.',{channel:'Hyper-V RCT'});
virtual('onevmhv','remote','Remote Hyper-V or cluster','ACCT01','HV-CLUSTER',
  'Check the remote host, cluster storage, virtual switch and permissions from the administration console. Copy the VM to shared storage.',
  'Register and start the new VM on the chosen host. Confirm that the cluster can manage the VM.',{channel:'Remote host'});
virtual('plans','waves','Scheduled migration waves','DB02 + APP02','HV-CLUSTER',
  'Seed both VMs and check their common maintenance window. The database must pass checks before the application starts.',
  'Start DB02 first. Check the database before the application wave begins.',{channel:'2 waves',wave:true});
virtual('plans','cold','Offline VM cutover','LEGACY01','HV01',
  'Check storage and reserve downtime. This VM has no live seed, so its entire disk copy occurs after shutdown.',
  'Create the new VM from the offline copy. Start the guest and check drivers before reconnecting it.',{channel:'Cold copy',cold:true,point:'Offline copy'});
[
  ['Proxmox VE','pve','Read a frozen view of the virtual disks and use dirty bitmaps for the running VM.'],
  ['KVM (libvirt)','kvm','Check the libvirt checkpoints and stream the changed blocks from a frozen view.'],
  ['Nutanix AHV','ahv','Stream the point-in-time disk images from Prism Central and remove the temporary images.'],
  ['Scale HyperCore','hc3','Check capacity on the export share and use a compressed export for this agentless move.']
].forEach(function(p){
  virtual('movevms',p[1]+'-source',p[0]+' to Hyper-V','WEB02','HV02',p[2]+' Verify each disk on HV02.',
    'Create the guest on HV02. Review its firmware, boot disk and virtual switch before starting Windows.',{channel:p[0]});
});
virtual('movevms','vm-to-physical','VM to physical hardware','WEB04','WEB-NEW',
  'Boot the physical destination from receiver media and check the blank disk identities and sizes before the first transfer.',
  'Remove the receiver media and boot the physical system. Check storage, networking and driver support.',{channel:'Agentless V2P',mediaBoot:true,manual:true});
['Scale HyperCore','Nutanix AHV','Proxmox VE'].forEach(function(platform,i){
  var key=['scale','nutanix','proxmox'][i], host=['HC3-01','AHV-01','PVE-01'][i];
  virtual('movevms',key,platform,'APP01',host,
    'Check the '+platform+' network and disk controller. Prepare the guest drivers and boot the new VM from paired receiver media.',
    'Detach the receiver media, confirm the boot disk and start the '+platform+' VM. Validate the mapped network.',{channel:'Receiver media',mediaBoot:true});
  add(dr,'replicate','test','test-'+key,'Test on '+platform,'APP01','APP01-TEST',
    'Wait for a complete round on '+host+'. Pause replication while '+platform+' clones the receiver VM. Production continues on APP01.',
    'Resume replication to the receiver. Start the independent test clone on '+platform+' with its network disconnected.',
    'Check the guest boot, drivers and application from the isolated console.',{channel:'Isolated test',point:'Clone ready',platform:true});
});
add(dr,'movevms','test','test-vm','Test a VM move','APP01','APP01-TEST',
  'Select the complete VM copy and check that test networking is disconnected. Keep the original VM online.',
  'Create the Hyper-V test VM on temporary disks and start it without reusing the source network.',
  'Check the VM console, boot device and application startup. Keep the production guest online.',
  {channel:'VM test',point:'Copy held'});
add(dr,'plans','test','test-plan','Migration plan test','DB02 + APP02','Isolated VMs',
  'Choose the two synchronized VMs in the plan. Hold their complete copies and check the private test switch.',
  'Start the isolated database copy first, then the test application. Keep production traffic on the original systems.',
  'Check the application against the test database and confirm neither guest can reach the production network.',
  {channel:'Plan test',point:'Copies held',wave:true});
add(dr,'replicate','test','test-hyperv','Hyper-V test failover','SQL01','SQL01-TEST',
  'Hold replication into the selected VHDX copies. The parent disks stay intact and SQL01 keeps serving users.',
  'Attach differencing disks and start SQL01-TEST with the network disconnected. All test writes stay on the child disks.',
  'Use the isolated console to check startup and database access. The production network stays disconnected.',
  {channel:'Isolated test',point:'Parents held'});
function monitor(id,name,automatic,live){
  add(dr,'replicate','monitor',id,name,live?'FILE-SRV02':'SQL01',live?'FILE-NEW':'HV01',
    'The source stops responding. Count missed heartbeats and check whether the receiver is still getting data.',
    live?'Use the complete boot VHDX and last complete file passes on D: and E:. Restart into the replacement on this Windows target.':
    'Build and start the replacement VM from the newest complete recovery point on HV01.',
    live?files:client,{channel:automatic?'Saved preference · Approval required':'Operator approval',automatic:automatic,live:live,point:'4 min old'});
}
monitor('automatic','VM failover · saved automatic preference',true,false);
monitor('one-click','One-click VM failover',false,false);
monitor('automatic-windows','Windows failover · saved automatic preference',true,true);
monitor('one-click-windows','One-click Windows failover',false,true);
add(dr,'replicate','monitor','alert-only','Alert only','SQL01','HV01',
  'The monitor runs while the console is open. It can report an outage but cannot start a replacement in this mode.',
  'Show the alert and keep the replica offline.',
  'Investigate the outage. Restore the original separately before resuming protection.',
  {channel:'Alert only',point:'4 min old',observe:'alert'});
add(dr,'replicate','monitor','unwatched','Monitoring off','SQL01','HV01',
  'Heartbeats are disabled. An outage causes no monitoring alert or automatic takeover.',
  'A client reports the outage. The replica remains on standby.',
  'Verify the outage independently and restore the original or review a separate manual failover.',
  {channel:'Unwatched',point:'4 min old',observe:'off'});
add(dr,'replicate','monitor','production','Production from copies','SQL01','HV01',
  'The source was shut down manually. Check that its agent no longer answers and independently confirm that the source will remain off.',
  'Choose Production on the receiving Hyper-V host. Create and start the new VM from the matching disks.',client,
  {channel:'Manual start',point:'4 min old',production:true});
add(dr,'replicate','reverse','failback','Reverse protection and failback','DR-SQL01','SQL01',
  'The DR copy is serving users. Boot the original from failback media, match disk identities to the original job and compare existing blocks.',
  'Start the original server with the changes replicated back from DR. Leave the DR machine isolated.',client,
  {channel:'Reverse copy',point:'Reverse verified'});
add(jobs,'shares','share','shares','One-time file shares','FS01','FS02',
  'Inventory the selected shares and copy files, permissions and ownership while FS01 is still serving users.',
  'Publish the shares on FS02, check share and NTFS permissions and move the approved alias or DFS path.',
  'Use a client account to read and write through the share name and verify permissions.',{channel:'Share copy',point:'Shares copied'});
add(jobs,'shares','share','shares-remote','One-time shares from a console','FS01','FS03',
  'Review the selected folders on an administration computer. FS03 reads files directly from FS01. Check space, share names and NTFS access on the destination.',
  'Share the copied folders on FS03 and direct clients to the reviewed name. Leave unrelated shares and services in place on FS01.',
  'Test access from a separate client. Verify inherited and explicit permissions.',{channel:'Remote pull',point:'Shares copied'});
add(jobs,'files','folder','folders','Continuous folders','FS01','FS02',
  'Compare Projects, Finance and Scans. Preview the final copy, share names, permissions and address change.',
  'Recreate the selected shares on FS02 with their original permissions. Hold the address and name changes until FS01 is isolated.',
  'Check the old paths and access rights from a client. The copies on FS02 are retained after Undo.',{channel:'Folder sync',point:'4 min old'});
add(jobs,'sqlmove','test','test-sql','SQL test restore','SQL12','SQL22',
  'Check the most recent Finance log backup. Restore a separate database under the test name while log shipping continues.',
  'Bring Finance_TEST online on SQL22. Keep the production database, log shipping and application alias unchanged.',
  'Connect to Finance_TEST and run a sample query. Verify the original database is still in use.',
  {channel:'SQL test',point:'Logs shipping',sqlTest:true});
[
  ['sql-log','SQL log shipping','Finance','Restore a full backup with NORECOVERY, then apply log backups in sequence.','Back up and restore the tail of the log. Preserve the old database in its recoverable state.'],
  ['sql-backup','SQL backup and restore','Reports','Check the shared backup folder, logins and free space. Reserve a full backup and restore window.','Take the full backup during the outage and restore Reports to SQL22.'],
  ['sql-ag','SQL distributed AG','Orders','Check both availability groups and the distributed group link. Wait for the secondary database to catch up.','Confirm synchronization before the planned availability group role change.']
].forEach(function(s){
  add(jobs,'sqlmove','sql',s[0],s[1],s[0]==='sql-ag'?'SQL19':'SQL12','SQL22',s[3],
    'Bring '+s[2]+' online on SQL22. Switch the selected jobs and update the application connection.',sql,
    {channel:s[2],final:s[4],point:s[0]==='sql-backup'?'Path checked':'DB synchronized'});
});
add(jobs,'dcmove','dc','dc','Domain controller','DC01','DC03',
  'Check the domain, promote DC03 alongside DC01 and wait for AD replication, SYSVOL and NETLOGON.',
  'Transfer FSMO roles and time settings. Repoint DNS clients while DC01 is still a healthy domain controller.',
  'Confirm replication, DNS and the new time source before deciding whether to retire DC01.',{channel:'Role transfer',point:'AD healthy'});
add(jobs,'servermove','role','roles','Live Windows roles','WEB02','WEB02-NEW',
  'Read the source configuration and check prerequisites for IIS, sites, bindings, pools and the selected content.',
  'Apply the selected role configuration, validate bindings and start the sites on the replacement.',
  'Request the site from a client and verify bindings and pool identities.',{channel:'IIS roles',point:'Settings saved',manual:true});
add(jobs,'restorepkg','restore','restore','Configuration restore','APP05','APP05-NEW',
  'Review a verified package and the target backup. Only selected, supported roles and settings are in scope.',
  'Apply the reviewed settings to the replacement. Resolve credentials and dependencies excluded from the package.',
  'Compare the restored settings with the plan and test each selected role before redirecting users.',{channel:'Package',point:'Backup saved',manual:true});
add(disks,'sendbyhand','media','manual','Send disks by hand','KIOSK01','HV01',
  'Send a snapshot to the Hyper-V receiver. There is no background service. Send again by hand to include later changes.',
  'Start a VM from the received disks after the source is confirmed offline.',boot,{channel:'One-time copy',point:'Transfer checked',manual:true});
// The platform's receiver VM starts from media. It can receive repeated
// agent rounds, or one copy sent by hand with no background service.
[
  ['scale','Scale HyperCore','HC3-01','Check the VM disks and network in HyperCore and confirm the guest storage driver.'],
  ['nutanix','Nutanix AHV','AHV-01','Check the AHV VM, firmware and attached disk order in Prism.'],
  ['proxmox','Proxmox VE','PVE-01','Check the bus, boot order and bridge on the Proxmox VM.'],
  ['physical','physical hardware','BRANCH02','Match each physical disk by its identity, capacity and intended use.']
].forEach(function(platform){
  var id=platform[0],dest=platform[1],host=platform[2],setup=platform[3];
  var start='Eject the receiver media and boot from the transferred disk on '+host+'. Check storage before connecting the production network.';
  if(id!=='physical'){
    agent('agent-'+id,'Agent to '+dest,'BRANCH01',host,
      'Boot a new VM from the receiver media. '+setup+' Pair the source agent with the receiver and verify the last consistent round.',start,
      {channel:'Agent + media',mediaBoot:true,manual:true});
  }
  add(disks,'sendbyhand','media','send-'+id,'Send to '+dest,'KIOSK01',host,
    'Start the receiver media on '+host+'. '+setup+' Send a snapshot from the Windows application. Send again manually for any later changes.',start,boot,
    {channel:'Manual send',point:'Disks checked',mediaBoot:true,manual:true});
});
[
  ['convert','VMware','ESXI-02','Import a stream-optimized VMDK through vSphere. Check the datastore, controller and port group.'],
  ['image-hyperv','Hyper-V','HV01','Create the VHDX locally. Match the VM generation to the boot layout and choose the virtual switch.'],
  ['image-proxmox','Proxmox VE','PVE-01','Check the import storage and disk format. Import the image to the chosen VM storage and set the boot device.'],
  ['image-nutanix','Nutanix AHV','AHV-01','Register the image in Prism Central. Create a VM with a disk cloned from the uploaded image.'],
  ['image-scale','Scale HyperCore','HC3-01','Upload the virtual disk to the cluster. Attach the disk to a new VM and verify its boot order.']
].forEach(function(dest){
  add(disks,'convert','media',dest[0],'Disk image to '+dest[1],'EXPORT01',dest[2],
    'Validate the offline disk and its parent chain. Preserve the original export. '+dest[3],
    'Start the imported VM on '+dest[1]+' with an isolated adapter. Check the storage driver and boot device before connecting clients.',boot,
    {channel:'Disk image',point:'Image checked',manual:true,image:true});
});
add(disks,'convert','media','capture','Capture this computer · P2V','PRINT01','HV01',
  'Select all boot and data volumes for a one-time capture. Verify the captured virtual disks and destination capacity.',
  'Create the replacement VM from the captured disks and check the boot generation.',boot,
  {channel:'Local capture',point:'Capture saved',manual:true});
add(disks,'plans','rolling','rolling','Rolling host conversion','ESXI-03','HV03',
  'Evacuate guests to a spare host. Check the independent restore point, guest inventory and recovery media before a rebuild.',
  'Rebuild the evacuated host, restore its network and storage, then start the converted guests in order.',
  'Verify every guest on the new host before moving the next batch.',{channel:'Host rebuild',point:'Guests evacuated',manual:true});
// This is deliberately a separate teaching exercise, never a product choice.
add('Concept only','concept','lab','write-level','Write-level replication','LAB-01','LAB-02',
  'Model an ordered stream of writes after a baseline. This illustration has no driver or live writes. Released file jobs still use file comparisons, the NTFS journal and VSS.',
  'Model a takeover only after the last acknowledged sequence is available and the original writer is isolated.',
  'Compare acknowledged sequence numbers and application consistency. This does not validate a replication driver.',
  {channel:'Concept only',point:'Sequence 1842',manual:true});
X.practiceModes=modes;
})(window.__DEMO_INTERNAL__);
