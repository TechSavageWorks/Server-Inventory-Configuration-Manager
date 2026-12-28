/* Render the editable SVG into standard PNG-backed Windows ICO frames.
   Build-time only. No renderer or Node dependency ships with the application. */
const fs=require('fs'),path=require('path'),crypto=require('crypto'),assert=require('assert');
const {Resvg}=require('./icon-tools/node_modules/@resvg/resvg-js');
const root=path.resolve(__dirname,'..'),source='assets/icons/server-inventory.svg';
const prepared=JSON.parse(require('child_process').execFileSync(process.env.PYTHON || 'python',[path.join(__dirname,'prepare_icon.py')],{encoding:'utf8'}));
const svg=Buffer.from(prepared.svg);
const runtimePath=path.join(root,'src/app',source);
if(process.argv.includes('--check')) assert(fs.readFileSync(runtimePath).equals(svg),'Runtime SVG differs from the approved Illustrator source; run node scripts/build_icons.cjs');
else fs.writeFileSync(runtimePath,svg);
const text=svg.toString('utf8');
const palette=[...new Set([...text.matchAll(/(?:fill|stroke)="(#[0-9A-Fa-f]{6})"/g)].map(m=>m[1].toUpperCase()))];
assert(!/<\s*(image|script|filter|linearGradient|radialGradient|foreignObject)\b/i.test(text),'Icon must contain only editable flat vectors');
assert(!/<!DOCTYPE|<!ENTITY|\b(?:href|style|opacity|on[a-z]+)\s*=/i.test(text),'Icon must not embed external/raster content or shading');
assert.equal(palette.length,4,'Keep the icon to four solid colors');
const {sizes,frames,ico}=require('./windows_icon.cjs')(svg);
sizes.forEach((size,i)=>{const reference=new Resvg(prepared.reference,{fitTo:{mode:'width',value:size},font:{loadSystemFonts:false}}).render().asPng();assert(frames[i].equals(reference),'Safe runtime SVG changed Illustrator pixels at '+size+'px');});
const outputs={'favicon.ico':ico,'server_inventory.ico':ico,'app-icon.png':frames[frames.length-1]};
const hash=data=>crypto.createHash('sha256').update(data).digest('hex');
const manifest={schema_version:2,source,source_sha256:hash(svg),editable_source:prepared.editable_source,editable_source_sha256:prepared.editable_source_sha256,palette,ico_sizes:sizes,renderer:'@resvg/resvg-js@2.6.2',assets:Object.fromEntries(Object.entries(outputs).map(([name,data])=>[name,{sha256:hash(data),size:data.length}]))};
outputs['docs/verification/icon-verification.json']=Buffer.from(JSON.stringify(manifest,null,2)+'\n');
const check=process.argv.includes('--check');
for(const [name,data] of Object.entries(outputs)){
 if(check){assert(fs.existsSync(path.join(root,name.startsWith('docs/')?'': 'src/app',name)),name+' is missing');assert(fs.readFileSync(path.join(root,name.startsWith('docs/')?'': 'src/app',name)).equals(data),name+' differs from the editable SVG; run node scripts/build_icons.cjs');}
 else fs.writeFileSync(path.join(root,name.startsWith('docs/')?'': 'src/app',name),data);
}
console.log((check?'Verified':'Generated')+' editable flat SVG, transparent 256px PNG, and '+sizes.length+' Windows ICO sizes.');
