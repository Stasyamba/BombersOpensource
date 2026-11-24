import {test,expect} from '@playwright/test'
import {writeFileSync} from 'node:fs'
import {execFileSync} from 'node:child_process'
import {roomAPI} from './rooms-helpers'
import type {Snapshot,Player} from '../../src/network/playableTransport'

test('capture a staged battle scene through the existing renderer',async({browser,baseURL},info)=>{
 const context=await browser.newContext({baseURL,viewport:{width:1280,height:800},deviceScaleFactor:1})
 let captured:Snapshot|undefined
 try{
 const page=await context.newPage(),other=await context.newPage()
 await page.routeWebSocket(url=>url.pathname.endsWith('/ws'),client=>{const server=client.connectToServer();client.onMessage(message=>server.send(message));server.onMessage(message=>{const wire=JSON.parse(message.toString()) as Snapshot;if(wire.type==='snapshot'&&wire.phase==='playing'){
  const original=wire.players[0]!,make=(name:string,character:string,x:number,y:number):Player=>({...original,name,character,x,y,health:15,max_health:15,alive:true,color:'#ffffff',color_code:'default',camouflage:false,invulnerable_until_us:0,held:[],path:[],path_complete:true,cursor:0,applied_cursor:0,applied_at_us:wire.at_us})
  wire.players=[make('Лис','joe',12,5),make('Бип','r2-d3',11,6),make('Зет','zombie',15,5)]
  const cleared=new Set(['11,5','14,6','14,7'])
  wire.tiles=wire.tiles.map(tile=>tile.kind==='crate'&&cleared.has(`${tile.x},${tile.y}`)?{...tile,kind:'floor'}:tile)
  wire.bombs=[{kind:'ordinary',x:13,y:5,owner:'Лис'}]
  wire.fires=[{x:14,y:5,sprite:'up'},{x:14,y:6,sprite:'cross'},{x:14,y:7,sprite:'down'}]
  wire.mines=[];wire.smoke=[];captured=wire
 }client.send(JSON.stringify(wire))});client.onClose((code,reason)=>void server.close({code,reason}));server.onClose((code,reason)=>void client.close({code,reason}))})
 for(const [p,name]of [[page,'Лис'],[other,'Бип']]as const){await p.goto('/');await p.getByLabel('Имя игрока',{exact:true}).fill(name);await p.getByRole('button',{name:'Войти',exact:true}).click();await expect(p.locator('.quick-home')).toBeVisible()}
 expect((await roomAPI(page,'/api/rooms/create',{location_code:'fields',capacity:2})).status).toBe(200);const room=(await roomAPI(page,'/api/state')).body.room.id;expect((await roomAPI(other,'/api/rooms/join',{room_id:room})).status).toBe(200);expect((await roomAPI(page,'/api/arena',{arena_code:'fields-1'})).status).toBe(200);for(const p of[page,other])expect((await roomAPI(p,'/api/ready',{})).status).toBe(200)
 await expect(page.locator('.game')).toHaveAttribute('data-phase','playing',{timeout:12_000});await expect(page.locator('.hero')).toHaveCount(3);await expect(page.locator('.bomb')).toHaveCount(1);await expect(page.locator('.fire')).toHaveCount(3);await page.evaluate(()=>document.fonts.ready)
 const arena=page.locator('.arena');await arena.evaluate(el=>{(el as HTMLElement).style.width='680px';(el as HTMLElement).style.height='440px'})
 await expect.poll(()=>page.locator('.hero img').evaluateAll(images=>images.every(image=>(image as HTMLImageElement).complete&&(image as HTMLImageElement).naturalWidth>0))).toBe(true);await page.waitForTimeout(150)
 const rect=await arena.boundingBox();expect(rect!.width).toBe(680);expect(rect!.height).toBe(440)
 const style='.hero b,.hero>span{visibility:hidden!important}'
 await arena.screenshot({path:info.outputPath('staged-arena-full.png'),style})
 const clip={x:rect!.x+9*40,y:rect!.y+3.5*40,width:8*40,height:8/1.2*40}
 await page.screenshot({path:info.outputPath('login-battle-scene.png'),clip,style})
 writeFileSync(info.outputPath('scene-frame.json'),JSON.stringify(captured,null,2)+'\n')
 await info.attach('scene-provenance',{contentType:'application/json',body:JSON.stringify({kind:'controlled visual wire fixture rendered by actual DOM/CSS playable renderer; not a naturally observed match or server mechanics test',source:execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim(),seed:1,arena:'fields-1',utc:new Date().toISOString(),heroes:[{code:'joe',x:12,y:5},{code:'r2-d3',x:11,y:6},{code:'zombie',x:15,y:5}],bomb:{x:13,y:5},fire:[{x:14,y:5},{x:14,y:6},{x:14,y:7}],clearedCrates:['11,5','14,6','14,7'],capture:{arena:rect,clip,hiddenOnlyForCapture:'nickname and numeric health labels'},constraints:'original hard walls, tiles, hero layers, bomb/fire PNG retained; no actor in fire or on a hard wall; no production hooks/history/economy edits'})})
 }finally{await context.close()}
})

test('login static battle illustration preserves desktop and touch form geometry',async({browser,baseURL},info)=>{
 const {readFileSync}=await import('node:fs'),{createHash}=await import('node:crypto');const provenance=JSON.parse(readFileSync('public/ui/login-battle-scene.provenance.json','utf8'))
 const bytes=readFileSync('public/ui/login-battle-scene.png');expect(createHash('sha256').update(bytes).digest('hex')).toBe(provenance.png_sha256)
 for(const touch of[false,true]){const viewport=touch?{width:390,height:844}:{width:1280,height:800},context=await browser.newContext({baseURL,viewport,isMobile:touch,hasTouch:touch})
  try{const page=await context.newPage();await page.goto('/');await page.evaluate(()=>document.fonts.ready);const image=page.locator('.login-preview img');await expect(image).toHaveAttribute('src','/ui/login-battle-scene.png');await expect.poll(()=>image.evaluate((el,width)=>(el as HTMLImageElement).complete&&(el as HTMLImageElement).naturalWidth===width,provenance.pixel_dimensions.width)).toBe(true)
   const crop=await image.evaluate(el=>{const image=el as HTMLImageElement,r=el.getBoundingClientRect(),scale=Math.max(r.width/image.naturalWidth,r.height/image.naturalHeight);return{x:(image.naturalWidth-r.width/scale)/2,y:(image.naturalHeight-r.height/scale)/2,width:r.width/scale,height:r.height/scale,render:{x:r.x,y:r.y,width:r.width,height:r.height}}})
   for(const feature of provenance.features){expect(feature.x).toBeGreaterThanOrEqual(crop.x-.5);expect(feature.y).toBeGreaterThanOrEqual(crop.y-.5);expect(feature.x+feature.width).toBeLessThanOrEqual(crop.x+crop.width+.5);expect(feature.y+feature.height).toBeLessThanOrEqual(crop.y+crop.height+.5)}
   const field=await page.getByLabel('Имя игрока',{exact:true}).boundingBox(),button=await page.getByRole('button',{name:'Войти',exact:true}).boundingBox();expect(field!.x).toBeCloseTo(button!.x,0);expect(field!.width).toBeCloseTo(button!.width,0);expect(button!.y+button!.height).toBeLessThan(viewport.height);expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true)
   await page.screenshot({path:info.outputPath(touch?'login-battle-touch.png':'login-battle-desktop.png')});await info.attach(touch?'login-touch-crop':'login-desktop-crop',{contentType:'application/json',body:JSON.stringify({viewport,touch,crop,field,button,source:'approved staged visual renderer capture; not natural match history'})})
  }finally{await context.close()}
 }
})
