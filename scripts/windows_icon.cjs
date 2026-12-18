// One PNG-backed ICO renderer for the console and Drive Extender.
const fs=require('fs');
const {Resvg}=require('./icon-tools/node_modules/@resvg/resvg-js');
function render(svg){
  const sizes=[16,20,24,32,40,48,64,96,128,256];
  const frames=sizes.map(size=>new Resvg(svg,{fitTo:{mode:'width',value:size},font:{loadSystemFonts:false}}).render().asPng());
  const header=Buffer.alloc(6+sizes.length*16);header.writeUInt16LE(1,2);header.writeUInt16LE(sizes.length,4);
  let offset=header.length;
  sizes.forEach((size,i)=>{const at=6+i*16;header[at]=size===256?0:size;header[at+1]=size===256?0:size;header.writeUInt16LE(1,at+4);header.writeUInt16LE(32,at+6);header.writeUInt32LE(frames[i].length,at+8);header.writeUInt32LE(offset,at+12);offset+=frames[i].length;});
  const ico=Buffer.concat([header,...frames]);
  return {sizes,frames,ico};
}
module.exports=render;
if(require.main===module){
  fs.writeFileSync(process.argv[3],render(fs.readFileSync(process.argv[2])).ico);
}
