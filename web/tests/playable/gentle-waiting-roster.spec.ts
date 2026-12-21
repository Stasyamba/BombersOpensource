import {test,expect,type Page} from '@playwright/test'
import {randomUUID} from 'node:crypto'
import {fundTestProfile} from './economy-fixtures'
import {closePanels,confirmForfeit,equipShopItem,roomAPI} from './rooms-helpers'
import type {Snapshot} from '../../src/network/playableTransport'

async function login(page:Page,name:string){await page.goto('/');await page.getByLabel('Имя игрока',{exact:true}).fill(name);await page.getByRole('button',{name:'Войти',exact:true}).click();await expect(page.locator('.quick-home')).toBeVisible();await page.evaluate(()=>document.fonts.ready)}

test('carousel locks vertical gestures without blocking the page and snaps diagonal intent',async({browser,baseURL},info)=>{
 const context=await browser.newContext({baseURL,viewport:{width:390,height:760},hasTouch:true,isMobile:true}),page=await context.newPage()
 try{
  await login(page,'Ось'+Date.now());const carousel=page.locator('.quick-carousel'),rect=await carousel.boundingBox(),cdp=await context.newCDPSession(page)
  const read=()=>carousel.evaluate(el=>({left:el.scrollLeft,top:el.scrollTop,max:el.scrollWidth-el.clientWidth,pageY:scrollY,pageMax:document.documentElement.scrollHeight-innerHeight}))
  const gesture=async(x:number,y:number,dx:number,dy:number)=>{await cdp.send('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[{x,y}]});for(let i=1;i<=8;i++){await cdp.send('Input.dispatchTouchEvent',{type:'touchMove',touchPoints:[{x:x+dx*i/8,y:y+dy*i/8}]});await page.waitForTimeout(16)}await cdp.send('Input.dispatchTouchEvent',{type:'touchEnd',touchPoints:[]});await page.waitForTimeout(350)}
  const baseline=await read();expect(baseline.pageMax).toBeGreaterThan(60)
  await gesture(rect!.x+rect!.width/2,rect!.y+140,6,-120);const vertical=await read();expect(vertical.top).toBe(0);expect(vertical.pageY).toBe(0)
  await gesture(rect!.x+rect!.width-24,rect!.y+140,-220,-110);await expect.poll(async()=>{const value=await read();return Math.abs(value.left-value.max)}).toBeLessThan(2);const diagonal=await read();expect(diagonal.top).toBe(0);expect(diagonal.pageY).toBe(0)
  await expect(page.locator('.quick-location-card[aria-pressed=true]')).toHaveAttribute('data-location-code','fields')
  await page.mouse.move(rect!.x+rect!.width/2,rect!.y+80);await page.mouse.wheel(0,500);await page.waitForTimeout(300);const wheel=await read();expect(wheel.top).toBe(0);expect(wheel.pageY).toBe(0)
  // The same vertical gesture outside the carousel must still scroll the page.
  await gesture(5,650,0,-120);await expect.poll(()=>page.evaluate(()=>scrollY)).toBeGreaterThan(30);const outside=await read();expect(outside.top).toBe(0)
  await page.evaluate(()=>scrollTo(0,0));await page.screenshot({path:info.outputPath('carousel-axis-snap-touch.png')});await cdp.detach()
  await info.attach('actual-axis-gestures',{contentType:'application/json',body:JSON.stringify({baseline,vertical,diagonal,wheel,outside,kind:'actual Chrome touch emulation and wheel; not a physical-device rubberband qualification'})})
 }finally{await context.close()}
})

test('actual quick countdown preserves arena and own roster identity survives a new quick',async({browser,baseURL},info)=>{
 test.setTimeout(130_000)
 const reports=[]
 for(const touch of[false,true]){
  const context=await browser.newContext({baseURL,viewport:touch?{width:390,height:844}:{width:1280,height:800},hasTouch:touch,isMobile:touch}),page=await context.newPage(),name='Бомбер'+Date.now()+(touch?'Т':'Д'),frames:Snapshot[]=[],errors:string[]=[]
  try{
   page.on('pageerror',e=>errors.push(e.message));page.on('websocket',s=>s.on('framereceived',event=>{try{const value=JSON.parse(event.payload.toString());if(value.type==='snapshot')frames.push(value)}catch{}}))
   await login(page,name)
   if(touch){fundTestProfile(name,{gold:25});expect((await roomAPI(page,'/api/purchase',{operation_id:randomUUID(),kind:'item',code:'dynamite',expected_price_gold:25})).status).toBe(200);await equipShopItem(page,'dynamite');await closePanels(page)}
   await page.getByRole('button',{name:'Быстрая игра · 3 энергии',exact:true}).click();await page.getByRole('button',{name:'Понятно, играть',exact:true}).click();await expect(page.locator('.quick-search-dialog')).toBeVisible();await page.screenshot({path:info.outputPath(touch?'search-touch.png':'search-desktop.png')})
   await expect(page.locator('.game')).toHaveAttribute('data-phase','countdown',{timeout:35_000});await expect(page.locator('.tile')).toHaveCount(187)
   const overlay=await page.locator('.classic-countdown').evaluate(el=>{const s=getComputedStyle(el);return{background:s.backgroundColor,display:s.display,color:s.color,rect:el.getBoundingClientRect().toJSON()}})
   expect(overlay.background).toBe('rgba(11, 43, 59, 0.533)');expect(overlay.display).toBe('flex');const countdownArena=await page.locator('.arena').boundingBox();await page.screenshot({path:info.outputPath(touch?'countdown-touch.png':'countdown-desktop.png')})
   await expect(page.locator('.game')).toHaveAttribute('data-phase','playing',{timeout:12_000});await expect.poll(()=>frames.length).toBeGreaterThan(3);await expect(page.locator('.tile')).toHaveCount(187);expect(await page.locator('.arena').boundingBox()).toEqual(countdownArena)
   const inspectOwn=async()=>{const frame=frames.at(-1)!,index=frame.players.findIndex(p=>p.name===name),own=page.locator('.classic-player-own');await expect(own).toHaveCount(1);await expect(own.locator('.roster-name')).toHaveText(name);await expect(own.locator('.roster-own')).toHaveText('Ты');await expect(own).toHaveAccessibleName(new RegExp(name+', ты'));expect(await page.locator('.classic-player-slot').nth(index).locator('.classic-player-own').count()).toBe(1);return{match:frame.match_id,index,name,classes:await own.getAttribute('class'),outline:await own.evaluate(el=>getComputedStyle(el).boxShadow)}}
   const first=await inspectOwn();await page.screenshot({path:info.outputPath(touch?'own-roster-touch.png':'own-roster-desktop.png')});let second:Awaited<ReturnType<typeof inspectOwn>>|undefined
   if(touch){await page.waitForTimeout(3100);await expect(page.locator('.battle-item[data-item-state=ready]')).toContainText('Динамит');await page.getByRole('button',{name:'Применить предмет',exact:true}).tap();await expect(page.locator('.quick-spectator')).toBeVisible({timeout:12_000});await inspectOwn();await page.getByRole('button',{name:'Новый матч · 3 энергии',exact:true}).click();await expect(page.locator('.quick-search-dialog')).toBeVisible();await expect(page.locator('.game')).toHaveAttribute('data-phase','playing',{timeout:35_000});await expect.poll(()=>frames.at(-1)?.match_id).not.toBe(first.match);second=await inspectOwn();await page.screenshot({path:info.outputPath('own-roster-requeue-touch.png')})}
   expect(errors).toEqual([]);reports.push({touch,overlay,countdownArena,first,second,errors,delivery:'unmodified actual server snapshots and ordinary quick / item / release flow'})
   const match=page.locator('.game'),spectatorMenu=match.getByRole('button',{name:'В меню',exact:true})
   if(await spectatorMenu.isVisible())await spectatorMenu.click()
   else{await confirmForfeit(page);await expect(page.locator('.quick-results')).toBeVisible();await page.locator('.quick-results').getByRole('button',{name:/^(На главную|В меню)$/}).click()}
   await expect(page.locator('.quick-home')).toBeVisible()
  }finally{await context.close()}
 }
 await info.attach('actual-countdown-own-roster',{contentType:'application/json',body:JSON.stringify(reports)})
})
