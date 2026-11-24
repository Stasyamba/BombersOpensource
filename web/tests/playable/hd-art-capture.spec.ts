import { test, expect } from '@playwright/test'
import { readFileSync,writeFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { artFixture } from './hd-art.helpers'
import type { Tile,Player } from '../../src/network/playableTransport'
const sha=(bytes:Buffer)=>createHash('sha256').update(bytes).digest('hex')
const actor=(name:string,character:string,x:number,y:number):Player=>({name,character,x,y,color:'#8f74cc',color_code:'default',health:15,max_health:character==='zombie'?20:15,charges:3,capacity:3,alive:true,camouflage:false,invulnerable_until_us:0,cursor:0,held:[],speed:2500,carry:0,path:[],path_complete:true,applied_cursor:0,applied_at_us:0})

test('refresh the five static illustrations through the HD candidate renderer without creating profiles or matches',async({browser,baseURL},info)=>{
 test.setTimeout(60_000)
 const context=await browser.newContext({baseURL,viewport:{width:1280,height:800},deviceScaleFactor:4}),page=await context.newPage(),fixture=await artFixture(page,'home')
 const content=JSON.parse(readFileSync('../content/releases/content-05.json','utf8')) as {id:string;maps:{code:string;rows:string[]}[]}
 const tiles=(code:string):Tile[]=>content.maps.find(m=>m.code===code)!.rows.flatMap((row,y)=>[...row].map((char,x)=>({x,y,kind:char==='#'?'hard_wall':char==='+'?'crate':'floor'})))
 const source=execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim(),records=[]
 try{
  await page.goto('/');await expect(page.locator('.quick-hero-art img[data-art-mode="hd"]')).toBeVisible({timeout:15_000})
  fixture.play('capture-locations');fixture.scene({arena_code:'fields-1',tiles:tiles('fields-1')});await expect(page.locator('.arena')).toHaveAttribute('data-art-mode','hd')
  const arena=page.locator('.arena');await arena.evaluate(e=>Object.assign((e as HTMLElement).style,{position:'fixed',left:'0',top:'0',width:'680px',height:'440px',zIndex:'10000',borderRadius:'0'}))
  for(const location of['fields','castle']){
   const code=location+'-1',frameTiles=tiles(code);fixture.scene({arena_code:code,tiles:frameTiles,bombs:[],fires:[],mines:[],smoke:[]});await expect(arena).toHaveClass(new RegExp('arena-'+location));await page.evaluate(()=>document.fonts.ready);await page.waitForTimeout(80)
   // A dedicatedDPR2context is unnecessary: exact680CSS captureDPR4 is downsampled
   // natively to2x using browserCanvas, without new artwork or geometry changes.
   const raw=await arena.screenshot({style:'.hero,.bomb,.fire,.mine,.smoke-cloud,.classic-countdown,.result{visibility:hidden!important}'}),image=await page.evaluate(async src=>{const i=new Image();i.src=src;await i.decode();const c=document.createElement('canvas');c.width=1360;c.height=880;const x=c.getContext('2d')!;x.imageSmoothingQuality='high';x.drawImage(i,0,0,1360,880);return c.toDataURL('image/png')},'data:image/png;base64,'+raw.toString('base64')),bytes=Buffer.from(image.split(',')[1]!,'base64');writeFileSync(`public/ui/location-previews/${location}.png`,bytes);records.push({file:location+'.png',sha256:sha(bytes),arena_code:code,seed:1,source_base:source,content_release:content.id,capture:'controlled actual candidateHD DOM renderer;authoritative catalog rows;actors hidden only for capture;no gameplay',crop:'full680x440logicalarena,1360x880physicalPNG',tiles:frameTiles})
  }
  const frameTiles=tiles('fields-1').map(tile=>['11,5','14,6','14,7'].includes(`${tile.x},${tile.y}`)&&tile.kind==='crate'?{...tile,kind:'floor' as const}:tile)
  const players=[actor('ArtQA','fury-joe',12,5),actor('Robo','r2-d3',11,6),actor('Zed','zombie',15,5)]
  fixture.scene({arena_code:'fields-1',tiles:frameTiles,players,bombs:[{kind:'ordinary',x:13,y:5,owner:'ArtQA'}],fires:[{x:14,y:5,sprite:'up'},{x:14,y:6,sprite:'cross'},{x:14,y:7,sprite:'down'}],mines:[],smoke:[]});await expect(arena).toHaveClass(/arena-fields/);await expect(page.locator('.bomb')).toHaveCount(1);await expect(page.locator('.fire')).toHaveCount(3);await page.waitForTimeout(80)
  const hidden='.hero b,.hero>span{visibility:hidden!important}',clip={x:360,y:140,width:320,height:800/3},login=await page.screenshot({clip,style:hidden});writeFileSync('public/ui/login-battle-scene.png',login)
  const dimensions=[login.readUInt32BE(16),login.readUInt32BE(20)]
  writeFileSync('public/ui/login-battle-scene.provenance.json',JSON.stringify({kind:'controlledHDcandidateDOMcapture;notnaturalgameplay/servermechanicstest',source,content_release:content.id,file:'login-battle-scene.png',png_sha256:sha(login),pixel_dimensions:{width:dimensions[0],height:dimensions[1]},capture:{logicalArena:[680,440],clip,dpr:4},features:[{kind:'joe',x:480,y:240,width:160,height:160},{kind:'r2-d3',x:320,y:400,width:160,height:160},{kind:'zombie',x:960,y:240,width:160,height:160},{kind:'bomb',x:640,y:240,width:160,height:160},{kind:'fire',x:800,y:240,width:160,height:480}],hiddenOnlyForCapture:'nickname/health labels',assetSet:'public/generated/art/hd-v1/manifest.json'},null,2)+'\n')
  const guidePlayers=[actor('ArtQA','fury-joe',15,10),actor('Robo','r2-d3',0,0)],guideClip={x:680-680/4.3,y:440-(680/4.3)/1.55,width:680/4.3,height:(680/4.3)/1.55},guides=[]
  for(const fire of[false,true]){fixture.scene({arena_code:'fields-1',tiles:tiles('fields-1'),players:guidePlayers,bombs:fire?[]:[{kind:'ordinary',x:16,y:10,owner:'ArtQA'}],fires:fire?[{x:14,y:10,sprite:'left'},{x:15,y:10,sprite:'horizontal'},{x:16,y:10,sprite:'right'}]:[],mines:[],smoke:[]});await expect(page.locator('.bomb')).toHaveCount(fire?0:1);await expect(page.locator('.fire')).toHaveCount(fire?3:0);await page.waitForTimeout(80);const file=fire?'blast-danger.png':'placed-bomb.png',bytes=await page.screenshot({clip:guideClip,style:hidden});writeFileSync('public/quick-loop/'+file,bytes);guides.push({file,sha256:sha(bytes),pixel_dimensions:[bytes.readUInt32BE(16),bytes.readUInt32BE(20)],kind:'controlledactualHD DOMcapture;existinglower-right430%crop bakedintoPNG;CSSslotunchanged',logicalClip:guideClip,hero:{x:15,y:10},bomb:fire?null:{x:16,y:10},fire:fire?[[14,10],[15,10],[16,10]]:[]})}
  writeFileSync('public/quick-loop/provenance.json',JSON.stringify({purpose:'HDrefresh of the two approvedcontrol meanings;controlledrenderfixture,notnaturalmatchhistory',source,captureDPR:4,css:'existingaspect1.55;newPNGsalreadycontainold430%lower-rightcrop,display100%withoutadditionalzoom',assets:guides},null,2)+'\n');writeFileSync('public/ui/location-previews/provenance.json',JSON.stringify({command:'PLAYABLE_SUITE=asset-capture,controlledHTTP/WSfixture,noDB/profilewrites',records},null,2)+'\n');await info.attach('static-capture-proof',{contentType:'application/json',body:JSON.stringify({source,assetMode:'hd',locations:records.map(r=>({file:r.file,sha256:r.sha256})),login:dimensions,guides})})
 }finally{await context.close()}
})
