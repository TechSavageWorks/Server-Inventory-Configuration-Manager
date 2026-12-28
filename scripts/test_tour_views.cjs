'use strict';
// Optional post-release tour smoke check. Use the generated shots and local HTML.
const assert=require('node:assert/strict');
const {chromium}=require('playwright');
const {serve}=require('./capture_tour.cjs');

// Verify every picture at the narrowest layouts and either side of the
// switch to side-by-side annotations. Pins must still lead to their controls.
async function checkPictures(p,width){
 await p.setViewportSize({width,height:825});
 const result=await p.evaluate(async()=>{
  const errors=[];
  let count=0;
  for(const [index,chapter] of window.TOUR_STEPS.entries()){
   document.querySelector('#rail [data-i="'+(index+1)+'"]').click();
   for(const [i,shot] of (chapter.shots||[]).entries()){
    if(i)document.querySelector('[data-alt="'+i+'"]').click();
    const img=document.querySelector('.frame img');
    await img.decode();
    const frame=img.getBoundingClientRect();
    const fail=m=>errors.push(shot.name+' '+m);
    if(!img.src.includes('/'+shot.name+'.png'))fail('wrong picture');
    if(document.documentElement.scrollWidth>innerWidth+1)fail('page overflow');
    const coords=window.TOUR_SHOTS.shots[shot.name].pins;
    const pins=[...document.querySelectorAll('.frame .pin')].map((button,k)=>{
     const box=button.getBoundingClientRect(),[u,v]=coords[k];
     const x=box.x+box.width/2-frame.x,y=box.y+box.height/2-frame.y;
     const a=u*frame.width/100,b=v*frame.height/100;
     const line=button.nextElementSibling,t=new DOMMatrixReadOnly(getComputedStyle(line).transform);
     if(line.hidden||Math.hypot(x+line.offsetWidth*t.a-a,y+line.offsetWidth*t.b-b)>1)fail('wrong control '+k);
     if(Math.min(x,y,frame.width-x,frame.height-y)<box.width*.575)fail('clipped pin '+k);
     return {x,y,a,b,w:box.width};
    });
    if(pins.length!==coords.length)fail('missing number');
    // The same toolbar can be more tightly spaced with a different font.
    if(pins.length>1&&pins.every(p=>p.b===pins[0].b)){
     const ordered=[...pins].sort((p,q)=>p.a-q.a);
     if(ordered.some((p,i)=>i&&p.x<=ordered[i-1].x))fail('toolbar numbers out of order');
    }
    const side=(p,x,y)=>(p.a-p.x)*(y-p.y)-(p.b-p.y)*(x-p.x);
    for(const p of pins)for(const q of pins)if(p!==q){
     if(Math.hypot(p.x-q.x,p.y-q.y)<p.w+2)fail('overlapping pins');
     if(Math.hypot(p.x-q.a,p.y-q.b)<p.w/2+3)fail('obscured target');
     if(side(p,q.x,q.y)*side(p,q.a,q.b)<0&&side(q,p.x,p.y)*side(q,p.a,p.b)<0)fail('crossed lines');
    }
    count++;
   }
  }
  return {errors,count,captured:Object.keys(window.TOUR_SHOTS.shots).length};
 });
 assert.deepEqual(result.errors,[],width+'px '+result.errors.join(', '));
 assert.equal(result.count,result.captured);
 console.log('PASS '+result.count+' tour screenshots and callouts at '+width+'px');
}

async function main(){
 const exe=process.env.PLAYWRIGHT_EXECUTABLE_PATH;
 const server=await serve(),origin='http://127.0.0.1:'+server.address().port;
 const errors=[];
 let browser;
 try{
  browser=await chromium.launch(process.argv.includes('--edge')?{channel:'msedge'}:exe?{executablePath:exe}:{});
  for(const [width,height,colorScheme] of [[1440,900,'light'],[390,825,'dark']]){
   const p=await browser.newPage({viewport:{width,height},reducedMotion:'reduce',colorScheme});
   p.on('pageerror',e=>errors.push(e.message));
   p.setDefaultTimeout(8500);
   await p.route('**/*',route=>{
    const u=new URL(route.request().url());
    if(u.origin===origin||u.protocol==='data:')return route.continue();
    errors.push(u.origin+u.pathname);return route.abort();
   });
   const url=origin+'/tour/index.html';
   await p.goto(url);
   const steps=await p.evaluate(()=>window.TOUR_STEPS.filter(c=>c.shots?.some(s=>s.view||s.drive)));
   assert(steps.length>=5);
   let count=0;
   for(const step of steps){
    for(const [i,shot] of step.shots.entries()){
     const view=shot.view||shot.drive,name=shot.drive?'extend-drive':'verification';
     const hash='#'+step.id+(i?'/'+view:'');
     await p.goto(url+'#'+step.id);
     await p.locator('#chapter h2').filter({hasText:step.title}).waitFor();
     await p.locator('[data-alt="'+i+'"]').click();
     assert.equal(new URL(p.url()).hash,hash);
     if(i)await p.reload();
     const link=p.locator('#chapter a[href*="example='+name+'"]');
     assert.equal(await link.getAttribute('href'),'../demo/?example='+name+'&view='+view);
     const img=p.locator('.frame img');
     await img.evaluate(el=>el.decode());assert((await img.getAttribute('src')).includes(shot.name+'.png'));
     assert.equal(await p.locator('.pin').count(),shot.pins.length);
     const issue=await p.evaluate(()=>{
      if(document.documentElement.scrollWidth>innerWidth+1)return 'page overflow';
      const pins=[...document.querySelectorAll('.pin')].map(e=>e.getBoundingClientRect());
      const frame=document.querySelector('.frame').getBoundingClientRect();
      for(const [i,a] of pins.entries()){
       if(a.x<frame.x-1||a.right>frame.right+1||a.y<frame.y-1||a.bottom>frame.bottom+1)return 'clipped pin '+i;
       if(pins.slice(0,i).some(b=>Math.hypot(a.x-b.x,a.y-b.y)<a.width))return 'overlapping pin '+i;
      }
      return '';
     });
     assert.equal(issue,'',width+' '+shot.name+' '+issue);
     await p.keyboard.press('1');
     assert.equal(await p.locator('.note[data-pin="0"]').getAttribute('aria-pressed'),'true');
     const grow=p.getByRole('button',{name:'Enlarge screenshot'});
     await grow.click();
     await p.locator('#previewShot').evaluate(el=>el.decode());
     assert(await p.locator('#shotPreview').isVisible());
     assert.equal(await p.locator('#previewShot').getAttribute('src'),await img.evaluate(el=>el.src));
     await p.locator('#previewSize').click();
     assert(await p.locator('#previewShot').evaluate(el=>el.width===el.naturalWidth));
     assert(await p.locator('#shotPreview').evaluate(d=>d.clientWidth<=innerWidth&&d.clientHeight<=innerHeight));
     await p.keyboard.press('ArrowRight');assert.equal(new URL(p.url()).hash,hash);
     await p.keyboard.press('Escape');
     assert(await grow.evaluate(b=>document.activeElement===b));
     count++;
    }
   }
   assert(count>=14);
   console.log('PASS '+count+' screens at '+width+'px, '+colorScheme+', links, pins, zoom and keyboard');
   for(const testWidth of (width===1440?[1440,1200,768]:[390,320]))await checkPictures(p,testWidth);
   await p.close();
  }
  assert.deepEqual(errors,[]);
 }finally{if(browser)await browser.close();server.close();}
}
main().catch(e=>{console.error(e);process.exitCode=1;});
