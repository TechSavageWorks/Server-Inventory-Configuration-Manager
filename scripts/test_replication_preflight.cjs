/* Run with node scripts/test_replication_preflight.cjs from the repository root.
   The real editor and Save guard are also exercised by test_workspace.cjs. */
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');

const page=fs.readFileSync('src/app/index.html','utf8');
const begin=page.indexOf('function rpCheckMappings(');
const end=page.indexOf('function rpJobChecks()',begin);
// Load the same destination check the editor uses for low-space actions.
const letterBegin=page.indexOf('function growPairLetter(');
const letterEnd=page.indexOf('function growLive(',letterBegin);
assert(begin>0&&end>begin&&letterBegin>0&&letterEnd>letterBegin);
const check=vm.runInNewContext(page.slice(letterBegin,letterEnd)+'\n'+page.slice(begin,end)+'\nrpCheckMappings',{
  vmArr:x=>Array.isArray(x)?x:[],
  rpIsLocalAddress:x=>x.startsWith('host:'),
  formatBytesShort:n=>String(n),
  vmThumbHex:x=>String(x||'').replace(/[^a-f0-9]/ig,'')
});
const GiB=2**30;
const disk={id:'0',selected:true,system:true,mode:'vhdx',size:100*GiB,target:'app.vhdx'};
const other={agent:'second',job:{spec:{id:'busy',name:'First VM',receiver:{address:'host:44380',thumbprint:'abcd'},disks:[{target:'APP.vhdx'}]},status:{state:'idle'}}};
function review(options={}){
  const rows=[];
  check({address:'Host',port:44380,thumb:'abcd',editor:{agent:'source',id:''},disks:[disk],jobs:[],read:true,...options},
    (level,title,detail,field,action)=>rows.push({level,title,detail,field,action}));
  return rows;
}
const errors=opts=>review(opts).filter(c=>c.level==='error');
assert.equal(errors().length,0);
assert(review().some(c=>c.level==='unknown'&&c.title==='VHDX capacity'));
assert.match(errors({jobs:[other]})[0].detail,/First VM/);
assert.equal(errors({jobs:[other],editor:{agent:'second',id:'busy'}}).length,0);
assert.equal(errors({jobs:[{...other,job:{...other.job,status:{state:'cut-over'}}}]}).length,0);
assert.equal(errors({jobs:[other],local:true}).length,1);
assert.equal(errors({jobs:[other],local:true,port:49000}).length,0);
assert.equal(errors({jobs:[other],address:'alias'}).length,0);
assert(review({jobs:[other],address:'alias'}).some(r=>r.level==='warn'));
assert.equal(errors({disks:[disk,{...disk,id:'1',target:'APP.vhdx'}]}).length,1);
assert.equal(errors({disks:[{...disk,selected:false}]}).length,1);
assert.equal(errors({disks:[{...disk,target:'../app.vhdx'}]}).length,1);
const direct={disks:[{...disk,target:'disk-1'}],receiver:{disks:[{name:'disk-1',size:90*GiB}]}};
assert.match(errors(direct)[0].detail,/larger disk/);
direct.receiver.disks[0].size=disk.size;
assert.equal(errors(direct).length,0);
const rawOnly={checked:true,folder:false,disks:[{name:'disk-0',size:disk.size}]};
assert.match(errors({...direct,receiver:rawOnly})[0].detail,/disk-1 is unavailable/);
assert.match(errors({...direct,receiver:{...rawOnly,disks:[]}})[0].detail,/disk-1 is unavailable/);
assert.match(errors({receiver:rawOnly})[0].detail,/app.vhdx is unavailable/);
assert.equal(errors({receiver:{...rawOnly,folder:true}}).length,0);
assert.equal(errors({...direct,receiver:null}).length,0,'offline inventory is unknown');
const source={letter:'D',usedBytes:80*GiB,dest:'X:\\'};
const volume={path:'X:\\',totalBytes:90*GiB,fileSystem:'NTFS'};
const live={disks:[disk,{...disk,id:'1',system:false,mode:'files',letters:['D']}],plan:{pairs:[source]},volumes:[volume],matched:true};
assert.equal(errors(live).length,0);
assert.equal(errors({...live,plan:null}).length,1);
assert.equal(errors({...live,plan:{pairs:[source],job:'busy',agent:'second'},bound:true}).length,1);
assert.equal(errors({...live,volumes:[{...volume,fileSystem:'ReFS'}]}).length,1);
assert.equal(errors({...live,plan:{pairs:[source,{...source,letter:'E',dest:'x:\\'}]}}).length,1);
assert(review({...live,volumes:[]}).some(c=>c.title==='D:'&&c.level==='unknown'));
// A folder can be a separate mount. Only offer to extend a known drive.
function checkShortfall(dest,system,action){
  const pair={...source,letter:system?'C':'D',system,dest};
  const rows=review({...live,plan:{pairs:[pair],systemMethod:'files',systemShort:true},
    volumes:[{...volume,path:dest,totalBytes:83*GiB}]});
  const row=rows.find(c=>c.title===pair.letter+':'&&c.level==='warn');
  assert(row,'Expected a capacity warning for '+dest);
  assert.equal(row.field,'drive:'+pair.letter);
  assert.equal(row.action,action);
}
checkShortfall('X:\\',false,'Extend drive\u2026');
checkShortfall('X:\\Mounted\\',false,'Review');
checkShortfall('C:\\Moved server\\C\\',true,'Extend drive\u2026');
checkShortfall('\\\\example\\share',true,'Review');
assert.equal(errors({...live,plan:{pairs:[source,{letter:'E',dest:''}]}}).length,0,'A deliberately excluded data drive is advisory');
console.log('PASS: replication preflight, target conflicts, raw capacity, drive plans and unknowns');
