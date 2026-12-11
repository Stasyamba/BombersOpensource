import {expect,test,type Page} from '@playwright/test'
import {fundTestProfile,economySQL,sqlLiteral} from './economy-fixtures'
import {createRoom,joinRoom,roomAPI,battle} from './rooms-helpers'
import type {Snapshot} from '../../src/network/playableTransport'

async function login(page:Page,name:string){await page.goto('/');await page.getByLabel('Имя игрока',{exact:true}).fill(name);await page.getByRole('button',{name:'Войти',exact:true}).click();await expect(page.locator('.quick-home')).toBeVisible()}
async function equipSmoke(page:Page,name:string){
 fundTestProfile(name,{gold:10000});await expect.poll(async()=>(await roomAPI(page,'/api/state')).body.profile.gold).toBe(10000)
 await page.getByRole('button',{name:'Магазин',exact:true}).click();await page.locator('[data-shop-item=smoke]').click()
 for(const price of [30,500,2500]){const response=page.waitForResponse(value=>value.url().endsWith('/api/purchase'));await page.locator('.shop-actions').getByRole('button',{name:price===30?'Купить':'Добавить +1',exact:true}).click();expect((await response).status()).toBe(200);await expect(page.locator('.shop-detail')).toContainText(price===30?'1 применение за матч':price===500?'2 применения за матч':'3 применения за матч')}
 await page.getByRole('button',{name:'Взять в матч',exact:true}).click();await expect(page.getByRole('button',{name:'Выбран',exact:true})).toBeDisabled();await page.getByRole('button',{name:'Закрыть окно',exact:true}).click();await expect(page.locator('.home-item')).toContainText('Дым')
}
async function leave(page:Page){page.once('dialog',async dialog=>{expect(dialog.message()).toContain('Герой погибнет');await dialog.accept()});await page.getByRole('button',{name:'Выйти',exact:true}).click()}

test('frozen smoke3 survives reload/exhaustion, foreign commands reject, none X is silent, friend result stays short',async({browser,baseURL},info)=>{
 test.setTimeout(100000)
 const aContext=await browser.newContext({baseURL,viewport:{width:1280,height:800}}),bContext=await browser.newContext({baseURL,viewport:{width:1280,height:800}})
 const a=await aContext.newPage(),b=await bContext.newPage(),name='Smoke'+Date.now(),other='None'+Date.now(),errors:string[]=[],sent:any[]=[],noneSent:any[]=[];let latest:Snapshot|undefined,send!:(value:object)=>void
 await aContext.routeWebSocket(url=>url.pathname.endsWith('/ws'),client=>{const server=client.connectToServer();send=value=>server.send(JSON.stringify(value));client.onMessage(message=>{sent.push(JSON.parse(message.toString()));server.send(message)});server.onMessage(message=>{const value=JSON.parse(message.toString()) as Snapshot;if(value.type==='snapshot')latest=value;client.send(message)});client.onClose((code,reason)=>void server.close({code,reason}));server.onClose((code,reason)=>void client.close({code,reason}))})
 await bContext.routeWebSocket(url=>url.pathname.endsWith('/ws'),client=>{const server=client.connectToServer();client.onMessage(message=>{noneSent.push(JSON.parse(message.toString()));server.send(message)});server.onMessage(message=>client.send(message));client.onClose((code,reason)=>void server.close({code,reason}));server.onClose((code,reason)=>void client.close({code,reason}))})
 for(const page of [a,b])page.on('pageerror',error=>errors.push(error.message))
 try{
  await login(a,name);await login(b,other);await equipSmoke(a,name)
  // Other permanent stock remains owned but cannot be admitted to this match.
  expect((await roomAPI(a,'/api/purchase',{operation_id:crypto.randomUUID(),kind:'item',code:'dynamite',expected_price_gold:25})).status).toBe(200)
  const roomID=await createRoom(a,'Один предмет');await joinRoom(b,roomID)
  await a.getByRole('button',{name:'Готов',exact:true}).click();await b.getByRole('button',{name:'Готов',exact:true}).click();await battle(a,2);await battle(b,2)
  await expect.poll(()=>latest?.equipment.selected).toBe('smoke');expect(latest?.equipment.items).toEqual([{code:'smoke',uses:3,total:3}]);await expect(a.locator('.classic-bag')).toHaveCount(0)
  const initial=latest!.equipment.items[0].uses
  await b.locator('.arena').click({position:{x:6,y:6}});await b.keyboard.press('x');await b.keyboard.press('z');expect(noneSent.some(value=>value.type==='use_item'||value.type==='select_item')).toBe(false)
  await b.keyboard.press('Space');await expect.poll(()=>noneSent.filter(value=>value.type==='bomb').length).toBe(1);await expect(b.locator('.game')).toHaveAttribute('data-connection','connected')
  await a.getByRole('button',{name:'Применить предмет',exact:true}).click();await expect.poll(()=>latest?.equipment.items[0].uses).toBe(initial-1)
  const matchID=latest!.match_id;await a.reload();await battle(a,2);await expect.poll(()=>latest?.match_id).toBe(matchID);await expect.poll(()=>latest?.equipment.items[0].uses).toBe(2)
  for(const uses of [1,0]){await a.getByRole('button',{name:'Применить предмет',exact:true}).click();await expect.poll(()=>latest?.equipment.items[0].uses).toBe(uses)}
  await expect(a.locator('.battle-item')).toHaveAttribute('data-item-state','exhausted');const sentBefore=sent.filter(value=>value.type==='use_item').length;await a.locator('.arena').click({position:{x:6,y:6}});await a.keyboard.press('x');await a.keyboard.press('z');expect(sent.filter(value=>value.type==='use_item').length).toBe(sentBefore)
  for(const [type,cursor]of [['select_item',100],['use_item',101]]as const){send({type,item:'dynamite',cursor});await expect.poll(()=>latest?.equipment.action.cursor).toBe(cursor);expect(latest?.equipment.action.error).toBeTruthy();expect(latest?.equipment.selected).toBe('smoke');expect(latest?.equipment.items).toEqual([{code:'smoke',uses:0,total:3}])}
  await a.screenshot({path:info.outputPath('frozen-exhausted-desktop.png')});await leave(b)
  await expect(a.getByRole('region',{name:'Итоги матча',exact:true})).toBeVisible({timeout:12000});await expect(a.getByRole('region',{name:'Итоги матча',exact:true})).toContainText('+20');await expect(a.getByRole('button',{name:'Ещё матч · 3 энергии',exact:true})).toHaveCount(0);await expect(a.getByRole('table')).toHaveCount(0);await a.screenshot({path:info.outputPath('short-friend-result.png')})
  await a.getByRole('button',{name:'В комнату',exact:true}).click();await expect(a.getByRole('region',{name:'Подготовка матча',exact:true})).toBeVisible();await expect(b.getByRole('region',{name:'Итоги матча',exact:true})).toBeVisible();await expect(b.getByRole('button',{name:'Ещё матч · 3 энергии',exact:true})).toHaveCount(0);await b.reload();await expect(b.getByRole('region',{name:'Итоги матча',exact:true})).toBeVisible();await expect(b.getByRole('button',{name:'Ещё матч · 3 энергии',exact:true})).toHaveCount(0);await b.getByRole('button',{name:'В меню',exact:true}).click();await expect(b.locator('.home-summary')).toHaveCount(0);await joinRoom(b,roomID);await a.getByRole('button',{name:'Готов',exact:true}).click();await b.getByRole('button',{name:'Готов',exact:true}).click();await battle(a,2);await expect.poll(()=>latest?.equipment.items[0].uses).toBe(3);expect(latest?.equipment.selected).toBe('smoke');expect(latest?.match_id).not.toBe(matchID)
  await info.attach('actual-frozen-item-path',{contentType:'application/json',body:JSON.stringify({matchID,nextMatch:latest?.match_id,initial,restoredUses:latest?.equipment.items,foreignRejected:true,noneSent,sent,errors,stock:economySQL(`SELECT json_agg(json_build_object('code',item_code,'uses',owned_uses) ORDER BY item_code) FROM profile_items WHERE profile_id=(SELECT id FROM profiles WHERE nickname_display=${sqlLiteral(name)})`)})});expect(errors).toEqual([])
 }finally{await aContext.close();await bContext.close()}
})

test('touch shop equip enters quick, short result and replay with the chosen item',async({browser,baseURL},info)=>{
 test.setTimeout(65000)
 const context=await browser.newContext({baseURL,isMobile:true,hasTouch:true,viewport:{width:390,height:844}}),page=await context.newPage(),name='TouchItem'+Date.now();let frame:Snapshot|undefined;const errors:string[]=[]
 const peers=await Promise.all([0,1,2].map(async n=>{const c=await browser.newContext({baseURL});const p=await c.newPage();await login(p,'Peer'+n+Date.now());return {context:c,page:p}}))
 page.on('pageerror',error=>errors.push(error.message));page.on('websocket',socket=>socket.on('framereceived',event=>{const value=JSON.parse(event.payload.toString())as Snapshot;if(value.type==='snapshot')frame=value}))
 try{
  await login(page,name);await equipSmoke(page,name);await page.screenshot({path:info.outputPath('home-equipped-touch.png')})
  // Four ordinary human profiles enter together: deterministic matchup, without
  // changing quick policy, bot models, world state, or production test hooks.
  await Promise.all([page,...peers.map(peer=>peer.page)].map(async p=>{await p.getByRole('button',{name:'Быстрая игра · 3 энергии',exact:true}).click();await p.getByRole('button',{name:'Понятно, играть',exact:true}).click()}))
  await expect(page.locator('.game')).toHaveAttribute('data-phase','playing',{timeout:35000});await expect.poll(()=>frame?.equipment.selected).toBe('smoke');expect(frame?.equipment.items).toEqual([{code:'smoke',uses:3,total:3}]);expect(frame?.players).toHaveLength(4);expect(frame?.players.every(p=>!p.bot_type)).toBe(true)
  await page.getByRole('button',{name:'Применить предмет',exact:true}).tap();await expect.poll(()=>frame?.equipment.items[0].uses).toBe(2);await page.screenshot({path:info.outputPath('frozen-item-quick-touch.png')})
  const matchID=frame!.match_id;await Promise.all(peers.map(peer=>leave(peer.page)))
  await expect(page.getByRole('region',{name:'Итоги матча',exact:true})).toBeVisible({timeout:12000});await page.screenshot({path:info.outputPath('short-quick-result-touch.png')});expect((await roomAPI(page,`/api/results/${matchID}`)).body.xp).toBe(20)
  const next=page.getByRole('button',{name:'Ещё матч · 3 энергии',exact:true});await expect(next).toBeEnabled();await next.tap();await expect(page.locator('.quick-search-dialog')).toBeVisible();await expect(page.locator('.controls-intro')).toHaveCount(0);await page.getByRole('button',{name:'Отменить поиск',exact:true}).tap();await expect(page.locator('.quick-home')).toBeVisible();await expect(page.locator('.home-item')).toContainText('3 применения за матч');await expect(page.locator('.current-result,.home-summary')).toHaveCount(0)
  expect(errors).toEqual([]);await info.attach('touch-actual-quick',{contentType:'application/json',body:JSON.stringify({match:matchID,equipment:frame?.equipment,actualHumanQuick:true,confirmedXP:20,replayCanceled:true,touch:await page.evaluate(()=>({coarse:matchMedia('(pointer:coarse)').matches,points:navigator.maxTouchPoints}))})})
 }finally{await context.close();for(const peer of peers)await peer.context.close()}
})
