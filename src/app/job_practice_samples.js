// Fictional machines, stores and names. This catalog also works offline.
// A captured job never inherits fields from an example.
function practiceExamples(){
  const all=[];
  const staged={from:'C: Windows',file:true,system:true,to:'C:\\Moved server\\C\\',size:'78 GB',detail:'Swap at restart · 200 GB of shadow storage excluded'};
  const data=[{from:'D: Data',file:true,to:'D:\\',size:'100 GB',detail:'Data files · 29 open files'},
    {from:'E: Images',file:true,to:'E:\\',size:'2.8 TB',detail:'Closed files · quick changes'}];
  const files={kind:'windows',method:'files',services:['OrderService'],shutdown:true,restart:true,quick:true,network:'keep',storage:'review',dns:'No update',interval:15,
    setup:'Move a Windows server to a dedicated replacement. Keep the original running until the last copy.',volumes:[staged,...data]};
  const mon={hasDisks:true,policy:'oneclick',missed:4,beat:15,witness:'DC01',monitorStart:true,monitorRestart:true};
  const disk={...mon,kind:'disk',switchName:'Workload LAN',services:['OrderService'],shutdown:true,
    setup:'The paired source agent sends virtual disks to a Hyper-V host. You will still need to start the production VM.'};
  const vm={kind:'vm',restart:true,disconnect:true,interval:10,wave:1,host:'ESX01',
    setup:'Move a VM to a Hyper-V host. Keep its original disks through client validation.'};
  const sql={kind:'sql',database:'Orders',method:'logship',interval:10,
    setup:'Move a database between SQL Server instances. Protect the last transactions before reconnecting the application.'};
  const mixed={...files,...mon,method:'vhdx',volumes:[{from:'Disk 0',to:'system.vhdx',detail:'Boot from VHDX'},...data]};
  let group='Windows servers';
  function add(id,label,source,target,template,changes){
    const p={...template,...changes,example:id,group,sample:true,modeLabel:label,source,target};
    if(p.media&&(p.kind==='disk'||p.kind==='vm')){
      p.setup='Boot the destination with receiver media for '+p.media+'. Copy onto its dedicated disks, then start from the copied system.';
      p.policy='off';p.restart=false;delete p.switchName;
    }
    if(p.kind==='disk'&&!p.volumes){
      p.volumes=[{from:'Disk 0',to:p.media?'Receiver disk 0':source+'-system.vhdx',size:'85 GB',detail:'System'},
        {from:'Disk 1',to:p.media?'Receiver disk 1':source+'-data.vhdx',size:'240 GB',detail:'Application data'}];
    }
    if(p.kind==='vm'&&!p.volumes)p.volumes=[{from:p.image||source+'.vmdk',to:p.media?'Receiver disk 0':'D:\\VMs\\'+source+'\\',size:'80 GB'}];
    if(p.kind==='sql')p.volumes=[{from:p.database,to:p.database,size:'16 GB',detail:p.method==='backup'?'At cutover':'Continuous copy'}];
    if(!p.name)p.name=source+' to '+target;
    p.status='Fictional example';
    all.push(p);
  }
  add('windows-journal','Live files and locked files','FILE-SRV02','FILE-NEW',files,{name:'Move the order server'});
  add('windows-files','Windows drive swap','FILE-SRV02','FILE-NEW',files,{quick:false});
  add('windows-manual','Manual shutdown and restart','APP03','APP03-NEW',files,{shutdown:false,restart:false,network:'later',services:[]});
  add('windows-mixed','VHDX and data files','APP04','APP04-NEW',mixed);
  add('windows-vhdx','Windows boot from VHDX','APP03','APP03-NEW',mixed,{quick:false,volumes:[mixed.volumes[0]]});
  add('service-recovery','Service recovery rehearsal','FILE-SRV02','FILE-NEW',files,{task:'rehearsal'});
  add('windows-permanent','Make a VHDX move permanent','WEB01 · VHDX','WEB01 · disk',{kind:'special',task:'permanent',tool:'Make it permanent'});
  group='Server replication';
  add('p2v','Physical to virtual (P2V) · Windows to Hyper-V','SQL01','HV01',disk,{services:['SQLSERVERAGENT','MSSQLSERVER'],name:'Move a physical server to Hyper-V'});
  add('linux','Linux agent to Hyper-V','WEB03','HV02',disk,{os:'Linux',services:[],method:'linux'});
  add('physical','Receiver media · V2P','ERP-VM','ERP-NEW',disk,{media:'Physical hardware'});
  add('p2p','Physical to physical','BRANCH01','BRANCH02',disk,{media:'Physical hardware'});
  add('fanout','Multiple receivers','DB01','HV01',disk,{extras:1,secondary:'DR01'});
  add('chain','Chained replication','HQ01','HV01',disk,{forward:true,secondary:'DR02'});
  add('offline-seed','Offline seed and catch-up','BRANCH02','DR-HV',disk,{seed:'Offline disks'});
  add('restored','Start from a restored copy','ACCT02','HV02',disk,{seed:'Restored disks'});
  const systems=[['scale','Scale HyperCore','HC3-01'],['nutanix','Nutanix AHV','AHV-01'],['proxmox','Proxmox VE','PVE-01']];
  for(const [id,name,host] of systems)add('agent-'+id,'Agent to '+name,'BRANCH01',host,disk,{media:name});
  group='Virtual machines';
  add('vmware','VMware to Hyper-V','APP01','HV01',vm);
  add('hyperv','Hyper-V to Hyper-V','WEB01','HV02',vm,{host:'HV01',image:'WEB01.vhdx'});
  add('remote','Remote Hyper-V or cluster','ACCT01','HV-CLUSTER',vm,{cluster:true,remote:true});
  add('waves','Scheduled migration waves','APP02','HV-CLUSTER',vm,{cluster:true,wave:2,depends:'DB02'});
  add('cold','Offline VM cutover','LEGACY01','HV01',vm,{offline:true,interval:0,restart:false});
  for(const [id,platform] of [['pve','Proxmox VE'],['kvm','KVM (libvirt)'],['ahv','Nutanix AHV'],['hc3','Scale HyperCore']]){
    add(id+'-source',platform+' to Hyper-V','WEB02','HV02',vm,{host:platform,image:'WEB02 · system disk',tool:'Move VMs',direct:true});
  }
  add('vm-to-physical','VM to physical hardware','WEB04','WEB-NEW',vm,{media:'Physical hardware',direct:true});
  for(const [id,name,host] of systems)add(id,'VM to '+name,'APP01',host,vm,{media:name,direct:true});
  group='Tests, failover and recovery';
  const test={track:'test',testOnly:true,initiallyReady:true};
  for(const [id,name] of systems)add('test-'+id,'Test on '+name,'APP01','APP01-TEST',vm,{...test,platform:name});
  add('test-vm','Test a VM move','APP01','APP01-TEST',vm,test);
  add('test-plan','Migration plan test','APP02','APP02-TEST',vm,{...test,depends:'DB02'});
  add('test-hyperv','Hyper-V test failover','SQL01','SQL01-TEST',disk,test);
  add('test-sql','SQL test restore','SQL12','SQL22',sql,test);
  for(const [id,label,policy] of [['one-click','Operator-approved','oneclick'],['automatic','Saved automatic preference · approve','auto']]){
    add(id,label+' VM failover','SQL01','HV01',disk,{policy,track:'outage'});
    add(id+'-windows',label+' Windows failover','FILE-SRV02','FILE-NEW',mixed,{policy,track:'outage'});
  }
  add('alert-only','Alert only','SQL01','HV01',disk,{policy:'alert',track:'outage'});
  add('background-alerts','Target Service · Background alerts only','SQL01','HV01',disk,{policy:'service',track:'outage'});
  add('unwatched','Monitoring off','SQL01','HV01',disk,{policy:'off',track:'outage'});
  add('production','Production from copies','SQL01','HV01',disk,{task:'production',tool:'Start VMs from copies'});
  add('failback','Reverse protection and failback','SQL01','DR-SQL01',disk,{task:'reverse',name:'Return SQL01 from recovery',done:true});
  group='Data and roles';
  add('folders','Continuous folders','FS01','FS02',{kind:'folder',shutdown:true,interval:5,network:'alias',
    setup:'Keep the team share up to date. Try an outage or a planned handoff to a standby.',
    volumes:[{from:'D:\\Team',to:'E:\\Team',size:'92 GB',detail:'Share · Team'}]});
  add('shares','One-time file shares','FS01','FS02',{kind:'special',task:'shares',tool:'Move file shares'});
  add('shares-remote','One-time shares from a console','FS01','FS03',{kind:'special',task:'shares',tool:'Move file shares',remote:true});
  add('sql-log','SQL log shipping','SQL12','SQL22',sql,{database:'Finance'});
  add('sql-backup','SQL backup and restore','SQL12','SQL22',sql,{database:'Reports',method:'backup'});
  add('sql-ag','SQL distributed availability group','SQL19','SQL22',sql,{method:'dag'});
  add('dc','Domain controller','DC01','DC03',{kind:'dc',setup:'Transfer the domain roles while both controllers are online. Test sign-in and DNS before retirement.'});
  add('roles','Live Windows roles','WEB02','WEB02-NEW',{kind:'special',task:'roles',tool:'Move a server live'});
  add('restore','Configuration restore','APP05','APP05-NEW',{kind:'special',task:'restore',tool:'Restore a package on a new server'});
  group='Native replication';
  add('native-storage','Storage Replica','FILE01','FILE02',{kind:'native',native:'storage-replica'});
  add('native-sql','SQL Server Always On','DB01','DB02',{kind:'native',native:'sql'});
  add('native-exchange','Exchange passive copy','MAIL01','MAIL02',{kind:'native',native:'exchange'});
  group='Disks and hosts';
  const send={kind:'special',tool:'Send disks by hand',task:'send'},convert={kind:'special',tool:'Convert disk images',task:'image'};
  add('manual','Send disks by hand','KIOSK01','HV01',send);
  for(const [id,name,host] of systems)add('send-'+id,'Send to '+name,'KIOSK01',host,send,{media:name});
  add('send-physical','Send to physical hardware','KIOSK01','BRANCH02',send,{media:'Physical hardware'});
  add('convert','Disk image to VMware','EXPORT01','ESXI-02',convert,{platform:'VMware'});
  for(const [id,name,host] of [['hyperv','Hyper-V','HV01'],...systems])add('image-'+id,'Disk image to '+name,'EXPORT01',host,convert,{platform:name});
  add('capture','Capture this computer · P2V','PRINT01','HV01',convert,{task:'capture'});
  add('rolling','Rolling host conversion','ESXI-03','HV03',{kind:'special',task:'rolling',tool:'Migration plans'});
  group='Concept only';
  add('write-level','Write-level replication · concept only','LAB-01','LAB-02',{kind:'special',task:'sequence',tool:'Concept only'});
  return all;
}
