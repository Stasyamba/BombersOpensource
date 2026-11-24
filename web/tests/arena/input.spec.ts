import { test, expect, type Page } from '@playwright/test'
import { arenaFixture } from './fixture'

async function ready(page:Page){
 const fixture=await arenaFixture(page)
 await page.goto('/');await expect(page.locator('.quick-hero-art img[data-art-mode=hd]')).toBeVisible()
 fixture.play();await expect(page.locator('.game')).toHaveAttribute('data-connection','connected')
 await expect(page.locator('.arena-direction-left button').first()).toBeVisible()
 return fixture
}
async function center(page:Page,selector:string){const r=await page.locator(selector).boundingBox();if(!r)throw new Error(selector);return{x:r.x+r.width/2,y:r.y+r.height/2}}

test('native multitouch pair slide preserves one-shot bomb/item and releases all intentions',async({browser,baseURL},info)=>{
 const context=await browser.newContext({baseURL,viewport:{width:844,height:390},hasTouch:true}),page=await context.newPage(),fixture=await ready(page),cdp=await context.newCDPSession(page)
 const touch=async(type:string,points:{x:number;y:number;id:number}[])=>{await cdp.send('Input.dispatchTouchEvent',{type,touchPoints:points});await page.evaluate(()=>new Promise(r=>requestAnimationFrame(r)))}
 try{
  const up=await center(page,'.arena-direction-left [data-input-direction=up]'),down=await center(page,'.arena-direction-left [data-input-direction=down]'),bomb=await center(page,'.arena-touch-bomb'),item=await center(page,'.arena-touch-item')
  await touch('touchStart',[{...up,id:1}]);await expect.poll(()=>fixture.commands.filter(x=>x.type==='move').length).toBe(1)
  await touch('touchMove',[{...down,id:1}]);await expect.poll(()=>fixture.commands.filter(x=>x.type==='move').length).toBe(3)
  // CDP touchMove removes only the second contact; touchEnd releases both.
  await touch('touchStart',[{...down,id:1},{...bomb,id:2}]);await touch('touchMove',[{...down,id:1},{...bomb,id:2}]);await touch('touchMove',[{...down,id:1}])
  await touch('touchStart',[{...down,id:1},{...item,id:3}]);await touch('touchMove',[{...down,id:1},{...item,id:3}]);await touch('touchMove',[{...down,id:1}])
  expect(fixture.commands.filter(x=>x.type==='bomb')).toHaveLength(1);expect(fixture.commands.filter(x=>x.type==='use_item')).toHaveLength(1)
  expect(fixture.commands.filter(x=>x.type==='move').map(({direction,pressed})=>({direction,pressed}))).toEqual([{direction:'up',pressed:true},{direction:'up',pressed:false},{direction:'down',pressed:true}])
  await touch('touchEnd',[])
  await expect.poll(()=>fixture.commands.filter(x=>x.type==='move').map(({direction,pressed})=>({direction,pressed}))).toEqual([{direction:'up',pressed:true},{direction:'up',pressed:false},{direction:'down',pressed:true},{direction:'down',pressed:false}])
  await expect(page.locator('[data-input-direction].is-held')).toHaveCount(0)
  const left=await center(page,'.arena-direction-horizontal [data-input-direction=left]'),right=await center(page,'.arena-direction-horizontal [data-input-direction=right]')
  await touch('touchStart',[{...left,id:4}]);await touch('touchMove',[{...right,id:4}]);await touch('touchCancel',[])
  await expect.poll(()=>fixture.commands.filter(x=>x.type==='move').slice(-4).map(({direction,pressed})=>({direction,pressed}))).toEqual([{direction:'left',pressed:true},{direction:'left',pressed:false},{direction:'right',pressed:true},{direction:'right',pressed:false}])
  expect(await page.evaluate(()=>[scrollX,scrollY])).toEqual([0,0]);await info.attach('transport-command-edges',{contentType:'application/json',body:JSON.stringify(fixture.commands)})
 }finally{await fixture.close();await context.close()}
})

test('native outside/capture loss/removed controls and blur stop movement without stale replay',async({browser,baseURL},info)=>{
 const context=await browser.newContext({baseURL,viewport:{width:667,height:375},hasTouch:true}),page=await context.newPage(),fixture=await ready(page),cdp=await context.newCDPSession(page)
 const touch=async(type:string,points:{x:number;y:number;id:number}[])=>{await cdp.send('Input.dispatchTouchEvent',{type,touchPoints:points});await page.evaluate(()=>new Promise(r=>requestAnimationFrame(r)))}
 try{
  const up=await center(page,'.arena-direction-left [data-input-direction=up]'),down=await center(page,'.arena-direction-left [data-input-direction=down]')
  await touch('touchStart',[{...up,id:1}]);await touch('touchMove',[{x:up.x+120,y:up.y,id:1}]);await touch('touchEnd',[])
  await expect.poll(()=>fixture.commands.filter(x=>x.type==='move').map(x=>x.pressed)).toEqual([true,false])
  await page.evaluate(()=>document.querySelector('.arena-direction-vertical')!.addEventListener('pointerdown',event=>{(window as any).__arenaPointer=(event as PointerEvent).pointerId},{once:true}))
  await touch('touchStart',[{...up,id:2}]);await touch('touchMove',[{...down,id:2}])
  await page.evaluate(()=>{const pair=document.querySelector('.arena-direction-vertical')!;pair.releasePointerCapture((window as any).__arenaPointer)})
  await touch('touchMove',[{...up,id:2}]);await touch('touchEnd',[])
  await expect.poll(()=>fixture.commands.filter(x=>x.type==='move').slice(-1)[0]?.pressed).toBe(false)
  const before=fixture.commands.filter(x=>x.type==='move').length
  await touch('touchStart',[{...up,id:3}]);await page.locator('.arena-direction-vertical').evaluate(el=>el.remove());await expect.poll(()=>fixture.commands.filter(x=>x.type==='move').length).toBe(before+2);await touch('touchEnd',[])
  expect(fixture.commands.filter(x=>x.type==='move').length).toBe(before+2)
  const left=await center(page,'.arena-direction-horizontal [data-input-direction=left]')
  await touch('touchStart',[{...left,id:4}]);await page.evaluate(()=>window.dispatchEvent(new Event('blur')));await touch('touchEnd',[])
  await expect.poll(()=>fixture.commands.filter(x=>x.type==='move').slice(-1)[0]?.pressed).toBe(false)
  expect(fixture.commands.filter(x=>x.type==='bomb'||x.type==='use_item')).toEqual([])
  await info.attach('neutralization-edges',{contentType:'application/json',body:JSON.stringify(fixture.commands)})
 }finally{await fixture.close();await context.close()}
})

test('leave confirmation freezes input and sends one existing forfeit operation only on confirm',async({page},info)=>{
 await page.setViewportSize({width:844,height:390});const fixture=await ready(page)
 try{
  await page.getByRole('button',{name:'Выйти',exact:true}).click();const dialog=page.getByRole('dialog',{name:'Выйти из боя?',exact:true});await expect(dialog).toBeVisible();await expect(dialog).toContainText('Опыт за матч — 0')
  expect(fixture.calls.filter(x=>x.path==='/api/rooms/leave')).toHaveLength(0)
  await page.keyboard.press('w');await page.keyboard.press(' ');expect(fixture.commands.filter(x=>x.type==='move'||x.type==='bomb')).toHaveLength(0)
  await dialog.getByRole('button',{name:'Остаться',exact:true}).click();await expect(dialog).not.toBeVisible()
  await page.getByRole('button',{name:'Выйти',exact:true}).click();await dialog.getByRole('button',{name:'Выйти',exact:true}).click();await expect(page.getByRole('heading',{name:'Сохраняем результат',exact:true})).toBeVisible();await page.getByRole('button',{name:'На главную',exact:true}).click();await expect(page.locator('.quick-home')).toBeVisible()
  const writes=fixture.calls.filter(x=>x.path==='/api/rooms/leave');expect(writes).toHaveLength(1);expect(writes[0]!.body).toMatchObject({forfeit:true,match_id:'86b820ac-c7ca-43e8-8ba4-168a7388317d'})
  await info.attach('leave-http-boundary',{contentType:'application/json',body:JSON.stringify(writes)})
 }finally{await fixture.close()}
})
