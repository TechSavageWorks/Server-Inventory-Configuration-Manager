/* Switches and storage array (Build Hyper-V hosts): one fictional switch and
   one fictional ME5 array. Connecting asks to trust the key first; the array
   preview lists the steps in the array's order and Approve runs them. Read
   only on the switch: nothing here pretends to change a switch. */
(function(){
'use strict';
var X=window.__DEMO_INTERNAL__,on=X.on,ok=X.ok,bad=X.bad,now=X.now,iso=X.iso,hhmmss=X.hhmmss;
var NC={switchVendors:[{id:'procurve',label:'HPE Aruba ProCurve / ArubaOS-Switch'},{id:'aoscx',label:'HPE Aruba AOS-CX'},{id:'ios',label:'Cisco IOS / IOS-XE'},{id:'os10',label:'Dell EMC SmartFabric OS10'},{id:'junos',label:'Juniper Junos'}],
 arrayVendors:[{id:'detect',label:'Detect the array',ready:true,fieldTested:true},{id:'me',label:'Dell PowerVault ME4 / ME5 / HPE MSA',ready:true,fieldTested:false},{id:'nimble',label:'HPE Nimble / Alletra 5000 and 6000',ready:true,fieldTested:false},{id:'powerstore',label:'Dell PowerStore',ready:true,fieldTested:false},{id:'pure',label:'Pure Storage FlashArray',ready:true,fieldTested:false},{id:'unity',label:'Dell Unity',ready:false}],
 switches:[{host:'core-sw1.example.com',vendor:'procurve',user:'manager',label:'HPE Aruba ProCurve / ArubaOS-Switch',saved:true,readAt:iso(now()-600000),ports:52,macs:118,lldp:6}],arrays:[],log:[]};
var joined={};
function log(t){NC.log.push(hhmmss(now())+'  '+t);if(NC.log.length>100){NC.log.shift();}}
log('Switch core-sw1.example.com: 52 ports, 118 MAC entries, 6 LLDP neighbours');
function st(extra){var o={state:NC};if(extra){for(var k in extra){o[k]=extra[k];}}return o;}
on(/^\/api\/(netconn|san)\/state$/,function(){return ok(st());});
on('/api/netconn/connect',function(q){var d=q.data;if(!d.host){return bad('Type the switch address.',st());}if(!d.hostKey){return bad('The SSH host key of '+d.host+' is not trusted yet.',st({trust:'SHA256:3m0Zr1vK8xGdemoFingerprintOnly'}));}
 NC.switches=NC.switches.filter(function(s){return s.host!==d.host;}).concat([{host:d.host,vendor:d.vendor,user:d.user||'manager',label:(NC.switchVendors.filter(function(v){return v.id===d.vendor;})[0]||{}).label,saved:true,readAt:iso(now()),ports:28,macs:64,lldp:4}]);log('Switch '+d.host+': 28 ports, 64 MAC entries, 4 LLDP neighbours');return ok(st());});
on('/api/netconn/read',function(q){NC.switches.forEach(function(s){if(s.host===q.data.host){s.readAt=iso(now());}});log('Read switch '+q.data.host+' again');return ok(st());});
on(/^\/api\/(netconn|san)\/forget$/,function(q){NC.switches=NC.switches.filter(function(s){return s.host!==q.data.host;});NC.arrays=NC.arrays.filter(function(a){return a.host!==q.data.host;});log('Forgot '+q.data.host+' and its password');return ok(st());});
var PLAN='Join HVCLUS01';
function snapFor(host){var at=iso(now()),w='600C0FF000AAAAAAAAAAAAAA';var mapped=joined.node?[{name:joined.node,group:'HVCLUS01',initiators:['iqn.1991-05.com.microsoft:'+joined.node.toLowerCase()]}]:[];
 return {array:host,vendor:'me',system:'ME5-01',model:'ME5024',firmware:'ME5.1.2.0.5',transport:'iscsi',at:at,
  controllers:[{name:'A',address:'192.0.2.36',state:'Operational'},{name:'B',address:'192.0.2.37',state:'Operational'}],ports:[],
  initiators:[{id:'iqn.1991-05.com.microsoft:hv-host01.example.com',nickname:'HV-HOST01-iSCSI',host:'HV-HOST01',discovered:true,mapped:true},{id:'iqn.1991-05.com.microsoft:hv-host02.example.com',nickname:'HV-HOST02-iSCSI',host:'HV-HOST02',discovered:true,mapped:true},{id:'iqn.1998-01.com.vmware:esx01',host:'esx01',discovered:false,mapped:true}],
  hosts:[{name:'HV-HOST01',group:'HVCLUS01',initiators:['iqn.1991-05.com.microsoft:hv-host01.example.com']},{name:'HV-HOST02',group:'HVCLUS01',initiators:['iqn.1991-05.com.microsoft:hv-host02.example.com']},{name:'esx01',group:'VMHOST',initiators:['iqn.1998-01.com.vmware:esx01']}].concat(mapped),
  groups:[{name:'HVCLUS01',hosts:['HV-HOST01','HV-HOST02'].concat(joined.node?[joined.node]:[])},{name:'VMHOST',hosts:['esx01']}],
  volumes:[{name:'CSV01',sizeBytes:2199023255552,wwn:w+'01000000'},{name:'Witness',sizeBytes:1073741824,wwn:w+'02000000'},{name:'Datastore001',sizeBytes:4398046511104,wwn:w+'03000000'}],
  mappings:[{volume:'CSV01',kind:'group',target:'HVCLUS01',lun:0,access:'read-write',ports:'A0,A1,B0,B1'},{volume:'Witness',kind:'group',target:'HVCLUS01',lun:1,access:'read-write',ports:'A0,A1,B0,B1'},{volume:'Datastore001',kind:'group',target:'VMHOST',lun:0,access:'read-write',ports:'A0,A1,B0,B1'}]};}
function analysisFor(){var node='HV-HOST03',iqn='iqn.1991-05.com.microsoft:hv-host03.example.com',done=joined.node===node;
 return {clusterHost:'HV-HOST01',clusterGroup:'HVCLUS01',volumes:{CSV01:{use:'cluster',disk:'Cluster Disk 1',via:'via group HVCLUS01'},Witness:{use:'cluster',disk:'Cluster Disk 2',via:'via group HVCLUS01'},Datastore001:{use:'vmware',why:'Mapped only to VMHOST, a VMware host group.'}},vmwareHosts:['esx01'],vmwareGroups:['VMHOST'],
  nodes:[done?{label:node,node:node,initiator:iqn,state:'ready',text:node+' is in host group HVCLUS01 and sees the same 2 volumes as the existing nodes.'}:{label:node,node:node,initiator:iqn,state:'unknown',text:node+'\'s initiator '+iqn+' is not known to the array yet.',canApply:true,steps:[{kind:'host'},{kind:'nickname'},{kind:'map'},{kind:'map'},{kind:'group'}]}]};}
function arrayFor(host,user){var sn=snapFor(host);return {host:host,vendor:'me',user:user||'manage',label:'Dell PowerVault ME4 / ME5 / HPE MSA',detected:'Dell PowerVault ME5 (ME5024, firmware ME5.1.2.0.5)',changes:true,saved:true,readAt:sn.at,system:sn.system,model:sn.model,hosts:sn.hosts.length,groups:sn.groups.length,volumes:sn.volumes.length,snapshot:sn,analysis:analysisFor()};}
// Families this app reads but never changes: the steps are a checklist for the array's own console.
var MANUAL={pure:{label:'Pure Storage FlashArray',system:'pure-a',model:'FA-X20R3',firmware:'Purity//FA 6.5.4',
  host:function(n,i){return 'purehost create --iqnlist '+i+' '+n;},map:function(n,v,l){return 'purehost connect --vol '+v+' --lun '+l+' '+n;},group:function(n,g){return 'purehgroup setattr --addhostlist '+n+' '+g;}},
 nimble:{label:'HPE Nimble / Alletra 5000 and 6000',system:'nimble-a',model:'HF20',firmware:'NimbleOS 6.1.2',
  host:function(n,i){return 'initiatorgrp --create '+n+' --access_protocol iscsi; then initiatorgrp --add_initiators '+n+' --label '+n.toLowerCase()+' --initiator_name '+i;},map:function(n,v,l){return 'vol --addacl '+v+' --initiatorgrp '+n+' --lun '+l;}},
 powerstore:{label:'Dell PowerStore',system:'powerstore-a',model:'PowerStore 1200T',firmware:'PowerStoreOS 3.6',
  host:function(){return 'PowerStore Manager: Compute > Hosts & Host Groups > Add Host';},map:function(n,v){return 'PowerStore Manager: Storage > Volumes > '+v+' > More Actions > Map';},group:function(n,g){return 'PowerStore Manager: Compute > Hosts & Host Groups > '+g+' > Add Hosts';}}};
function manualArray(host,vendor,user){var f=MANUAL[vendor],node='HV-HOST03',iqn='iqn.1991-05.com.microsoft:hv-host03.example.com',at=iso(now()),w='624a9370f4252922ade248cf0001';
 var snap={array:host,vendor:vendor,system:f.system,model:f.model,firmware:f.firmware,transport:'iscsi',at:at,controllers:[{name:'A',state:'ready'},{name:'B',state:'ready'}],ports:[],initiators:[],
  hosts:[{name:'HV-HOST01',group:'HVCLUS01',initiators:['iqn.1991-05.com.microsoft:hv-host01.example.com']},{name:'HV-HOST02',group:'HVCLUS01',initiators:['iqn.1991-05.com.microsoft:hv-host02.example.com']}],
  groups:[{name:'HVCLUS01',hosts:['HV-HOST01','HV-HOST02']}],volumes:[{name:'CSV01',sizeBytes:2199023255552,wwn:w+'13e6'},{name:'Witness',sizeBytes:1073741824,wwn:w+'13e7'}],
  mappings:[{volume:'CSV01',kind:'group',target:'HVCLUS01',lun:0,access:'read-write'},{volume:'Witness',kind:'group',target:'HVCLUS01',lun:1,access:'read-write'}]};
 var steps=[{kind:'host',text:'Create host '+node+' with initiator '+iqn,command:f.host(node,iqn)}];
 if(f.group){steps.push({kind:'group',text:'Add host '+node+' to host group HVCLUS01',command:f.group(node,'HVCLUS01')});}else{steps.push({kind:'map',text:'Map volume CSV01 to '+node+' as LUN 0',command:f.map(node,'CSV01',0)},{kind:'map',text:'Map volume Witness to '+node+' as LUN 1',command:f.map(node,'Witness',1)});}
 var nd={label:node,node:node,initiator:iqn,state:'nohost',text:node+' has no host on the array yet.',canApply:false,why:'This app does not change '+f.label+' arrays; make these steps on the array\'s own console, then read it again.',steps:steps};
 return {host:host,vendor:vendor,user:user,label:f.label,detected:f.label+' ('+f.model+')',changes:false,saved:true,readAt:at,system:f.system,model:f.model,hosts:2,groups:1,volumes:2,snapshot:snap,
  analysis:{clusterHost:'HV-HOST01',clusterGroup:'HVCLUS01',volumes:{CSV01:{use:'cluster',disk:'Cluster Disk 1',via:'via group HVCLUS01'},Witness:{use:'cluster',disk:'Cluster Disk 2',via:'via group HVCLUS01'}},vmwareHosts:[],vmwareGroups:[],nodes:[nd]}};}
on(/^\/api\/san\/(connect|read)$/,function(q){var d=q.data;if(!d.host){return bad('Type the array address.',st());}
 if(MANUAL[d.vendor]){var m=manualArray(d.host,d.vendor,d.user||'pureuser');NC.arrays=NC.arrays.filter(function(x){return x.host!==d.host;}).concat([m]);log('Array '+d.host+': read '+m.system+' ('+m.model+'): 1 host group, 2 hosts, 2 volumes; this app makes no changes on '+m.label+' arrays');return ok(st({snapshot:m.snapshot}));}if(!d.thumbprint&&!NC.arrays.some(function(a){return a.host===d.host;})){return bad('The array\'s certificate is not trusted by this computer.',st({trust:'7A:31:C2:09:5E:DE:40:11:9B:6F:2D:83:00:AA:14:3C:58:E2:91:0D:B7:66:4F:21:C9:85:3E:7B:12:D0:6A:F4'}));}
 var old=NC.arrays.filter(function(a){return a.host===d.host;})[0],a=arrayFor(d.host,d.user||(old&&old.user));NC.arrays=NC.arrays.filter(function(x){return x.host!==d.host;}).concat([a]);
 log('Array '+d.host+': read '+a.system+' ('+a.model+'): '+a.groups+' host groups, '+a.hosts+' hosts, '+a.volumes+' volumes');return ok(st({snapshot:a.snapshot}));});
on('/api/san/apply',function(q){var d=q.data,parts=String(d.target||'').split(' on '),node=parts[0],array=parts[1]||'',iqn='iqn.1991-05.com.microsoft:'+node.toLowerCase()+'.example.com';
 var ma=NC.arrays.filter(function(a){return a.host===array&&MANUAL[a.vendor];})[0];if(ma){return bad('This app does not change '+ma.label+' arrays; make the listed steps on the array\'s own console.',st());}
 if(!d.hash){var steps=joined.node===node?[]:[{kind:'host',text:'Create host '+node+' with initiator '+iqn,command:'create host initiators '+iqn+' '+node},
   {kind:'nickname',text:'Name initiator '+iqn+' '+node+'-iSCSI',command:'set initiator id '+iqn+' nickname '+node+'-iSCSI'},
   {kind:'map',text:'Map volume CSV01 to host '+node+' as LUN 0, read-write, ports A0,A1,B0,B1',command:'map volume access read-write lun 0 ports A0,A1,B0,B1 initiator '+node+'.* CSV01'},
   {kind:'map',text:'Map volume Witness to host '+node+' as LUN 1, read-write, ports A0,A1,B0,B1',command:'map volume access read-write lun 1 ports A0,A1,B0,B1 initiator '+node+'.* Witness'},
   {kind:'group',text:'Add host '+node+' to host group HVCLUS01',command:'add host-group-members hosts '+node+' HVCLUS01'}];
  log('Previewed '+steps.length+' step(s) on '+array+' for '+node);return ok(st({preview:{array:array,node:node,confirm:PLAN,req:{node:node,plan:PLAN},steps:steps,hash:'demo-'+steps.length,at:iso(now())}}));}
 if(String(d.confirm||'').toLowerCase()!==PLAN.toLowerCase()){return bad('Confirm with the plan\'s name, '+PLAN+'.',st());}
 joined.node=node;NC.arrays=NC.arrays.map(function(a){return a.host===array?arrayFor(a.host,a.user):a;});
 log(array+': ran 5 steps for '+node+' and read the array again; '+node+' sees the same 2 volumes as the existing nodes');return ok(st({done:[1,2,3,4,5]}));});
})();
