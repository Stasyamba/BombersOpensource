import { test,expect,type Page } from '@playwright/test'
import { randomUUID } from 'node:crypto'
import { closePanels,equipShopItem,openGear,roomAPI,roomState } from './rooms-helpers'
import { fundTestProfile,economySQL,sqlLiteral } from './economy-fixtures'
const play=(page:Page)=>page.getByRole('button',{name:'Быстрая игра · 3 энергии',exact:true})
async function login(page:Page,name:string){await page.goto('/');await page.getByLabel('Имя игрока',{exact:true}).fill(name);await page.getByRole('button',{name:'Войти',exact:true}).click();await expect(page.locator('.quick-home')).toBeVisible();await page.evaluate(()=>document.fonts.ready)}
async function duel(pages:Page[]){const made=await roomAPI(pages[0]!,'/api/rooms/create',{location_code:'fields',capacity:2});expect(made.status).toBe(200);const room=(await roomAPI(pages[0]!,'/api/state')).body.room.id;expect((await roomAPI(pages[1]!,'/api/rooms/join',{room_id:room})).status).toBe(200);for(const page of pages)expect((await roomAPI(page,'/api/ready',{})).status).toBe(200);for(const page of pages){await expect(page.locator('.game')).toHaveAttribute('data-phase','playing',{timeout:12_000});await expect(page.locator('.game')).toHaveAttribute('data-connection','connected')}}
async function bounds(page:Page){return page.locator('.arena').evaluate(element=>{const r=element.getBoundingClientRect();return{x:r.x,y:r.y,width:r.width,height:r.height,cellpx:r.width/17,viewport:{width:innerWidth,height:innerHeight}}})}

test('gentle home v6: local Cyrillic fonts, profile, real previews, energy info and friend readiness',async({page},info)=>{
 await page.setViewportSize({width:1280,height:800});const name='ДлинныйНикДляПроверки123';await login(page,name)
 expect(await page.title()).toBe('Bombasters');expect(await page.evaluate(()=>document.fonts.check('600 28px GentleDisplay','БомбастерыЁё'))).toBe(true);expect(await page.evaluate(()=>document.fonts.check('400 16px GentleText','БомбастерыЁё'))).toBe(true)
 const box=await play(page).boundingBox();expect(box!.y+box!.height).toBeLessThan(400)
 const previews=page.locator('.quick-location-card img')
 await expect(previews).toHaveCount(4);await expect.poll(()=>previews.evaluateAll(images=>images.every(image=>(image as HTMLImageElement).naturalWidth>300))).toBe(true)
 await page.screenshot({path:info.outputPath('home-desktop.png')})
 const profile=page.getByRole('button',{name:'Открыть профиль',exact:true})
 await profile.click();await expect(page.getByRole('region',{name:'Прогресс профиля'})).toBeVisible();await page.screenshot({path:info.outputPath('profile.png')});await page.keyboard.press('Escape');await expect(profile).toBeFocused()
 await expect(page.getByRole('button',{name:/^Уведомления/})).toHaveCount(0)
 await openGear(page);await closePanels(page)
 await page.getByRole('button',{name:'Сменить героя',exact:true}).click();await page.getByRole('dialog').getByRole('button',{name:/R2-D3/}).click();await expect(page.locator('.home-hero-summary')).toContainText('R2-D3')
 await page.getByRole('button',{name:'Следующая локация',exact:true}).click();await expect(page.locator('[data-location-code=castle]')).toHaveAttribute('aria-disabled','true');await expect(play(page)).toBeEnabled();await expect(page.locator('.quick-location-card[aria-pressed=true]')).toContainText('Поля');await page.locator('[data-location-code=fields]').click()
 await page.getByRole('button',{name:'Играть с друзьями',exact:true}).click();await page.getByRole('button',{name:'Создать комнату',exact:true}).click();await page.getByLabel('Название комнаты',{exact:true}).fill('Gentle friend');await page.getByRole('button',{name:'Создать и войти',exact:true}).click()
 await expect(page.getByRole('button',{name:'Готов',exact:true})).toBeEnabled();await expect(page.locator('.room-preparation .energy-balance')).toContainText('40')
 await page.locator('.room-preparation .energy-info summary').click();await expect(page.locator('.energy-info[open]')).toContainText('Бесплатное восстановление');await page.locator('.room-preparation .energy-info summary').click()
 await page.getByRole('button',{name:'Готов',exact:true}).click();await expect(page.locator('.room-preparation .energy-balance')).toContainText('37');await expect(page.getByRole('button',{name:'Готовность принята',exact:true})).toBeDisabled();await page.getByRole('button',{name:'Выйти из комнаты',exact:true}).click();await expect.poll(async()=>(await roomState(page)).room).toBeNull()
 expect(economySQL(`WITH bumped AS(UPDATE profiles SET version=version+1 WHERE nickname_display=${sqlLiteral(name)} RETURNING id),changed AS(UPDATE profile_energy SET units=2,regen_anchor_at=now() FROM bumped WHERE profile_id=bumped.id RETURNING units)SELECT to_json(count(*)) FROM changed`,true)).toBe(1)
 await page.getByRole('button',{name:'На главную',exact:true}).click();await expect(play(page)).toBeDisabled();await expect(page.locator('.quick-entry-message')).toContainText('Не хватает 1 энергии')
 await page.setViewportSize({width:390,height:844});await page.screenshot({path:info.outputPath('home-narrow-energy.png')});expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true)
 expect(economySQL(`WITH bumped AS(UPDATE profiles SET version=version+1 WHERE nickname_display=${sqlLiteral(name)} RETURNING id),changed AS(UPDATE profile_energy SET units=45,regen_anchor_at=NULL FROM bumped WHERE profile_id=bumped.id RETURNING units)SELECT to_json(count(*)) FROM changed`,true)).toBe(1)
 await expect(page.locator('#home-energy-balance')).toContainText('45 / 40');await expect(play(page)).toBeEnabled()
 await profile.click();const energyInfo=page.getByRole('dialog',{name:'Профиль',exact:true}).getByLabel('Энергия и восстановление',{exact:true});await energyInfo.click();await expect(page.getByRole('note')).toContainText('Запас заполнен');await page.keyboard.press('Escape');await expect(energyInfo).toBeFocused()
})

test('gentle battle: real empty/exhausted inventory, Space, statuses and stable arena geometry',async({browser,baseURL},info)=>{
 const context=await browser.newContext({baseURL,viewport:{width:1280,height:800}})
 try{
  const page=await context.newPage(),other=await context.newPage(),errors:string[]=[];let metadata=0
  page.on('pageerror',error=>errors.push(error.message))
  await page.routeWebSocket(url=>url.pathname.endsWith('/ws'),client=>{const server=client.connectToServer();client.onMessage(message=>server.send(message));server.onMessage(message=>{const wire=JSON.parse(message.toString());if(metadata&&wire.type==='snapshot'&&wire.phase==='playing'){wire.spiral={starts_at_us:wire.at_us,active:true};wire.pickup_totals={capacity:1,power_cells:2,speed_milli_cells_per_second:125,healed_health:3,gold:7};const own=wire.players.find((p:{name:string})=>p.name==='GentleBattleA');own.invulnerable_until_us=wire.at_us+3_000_000}client.send(JSON.stringify(wire))});client.onClose((code,reason)=>void server.close({code,reason}));server.onClose((code,reason)=>void client.close({code,reason}))})
  await login(page,'GentleBattleA');await login(other,'GentleBattleB');fundTestProfile('GentleBattleA',{gold:75});expect((await roomAPI(page,'/api/purchase',{operation_id:randomUUID(),kind:'item',code:'chameleon',expected_price_gold:75})).status).toBe(200)
  await equipShopItem(page,'chameleon');await closePanels(page)
  await duel([page,other]);await page.waitForTimeout(3100)
  await expect(other.locator('[data-item-state=empty]')).toContainText('Нет предмета');await expect(other.getByRole('button',{name:'Применить предмет',exact:true})).toHaveCount(0)
  await other.screenshot({path:info.outputPath('battle-empty.png')});const original=await bounds(page)
  expect(original.width/original.height).toBeCloseTo(17/11,2);expect(original.y+original.height).toBeLessThan(800)
  await expect(page.locator('.battle-item[data-item-state=ready]')).toContainText('Хамелеон')
  await page.locator('body').click({position:{x:2,y:2}});await page.keyboard.press('Space');await expect(page.locator('.bomb')).toHaveCount(1);await expect(page.locator('[data-hud=bombs] b')).toHaveText('0/1');await expect(page.locator('[data-hud=bombs] b')).toHaveText('1/1',{timeout:5000})
  await page.getByRole('button',{name:'Применить предмет',exact:true}).click();await expect(page.locator('[data-item-state=exhausted]')).toContainText('0/1');await expect(page.locator('.battle-state')).toContainText('Хамелеон')
  // These controlled HUD-only metadata changes never change server world/history.
  metadata=1;await expect(page.locator('[data-hud=spiral] b')).toHaveText('Идёт');await expect(page.locator('.pickup-feedback')).toContainText('Золото +7');await expect(page.locator('.battle-state')).toContainText('Неуязвим')
  const changed=await bounds(page);expect(changed).toEqual(original);await page.screenshot({path:info.outputPath('battle-exhausted.png')})
  await page.getByRole('button',{name:'Профиль',exact:true}).click();await expect(page.getByRole('region',{name:'Прогресс профиля'})).toBeVisible();await page.keyboard.press('Escape');expect(await bounds(page)).toEqual(original)
  await page.setViewportSize({width:1440,height:900});const wide=await bounds(page);expect(wide.width/wide.height).toBeCloseTo(17/11,2);await info.attach('arena-geometry',{contentType:'application/json',body:JSON.stringify({original,afterItemSpiralMessagesFonts:changed,wide})});expect(errors).toEqual([])
 }finally{await context.close()}
})

test('gentle touch portrait and landscape retain full arena and real screen controls',async({browser,baseURL},info)=>{
 const context=await browser.newContext({baseURL,isMobile:true,hasTouch:true,viewport:{width:390,height:844}})
 try{
  const first=await context.newPage(),second=await context.newPage();await login(first,'GentleTouchA');await login(second,'GentleTouchB');await duel([first,second])
  const portrait=await bounds(first);expect(portrait.y+portrait.height).toBeLessThan(844);await expect(first.locator('.battle-bomb kbd')).toBeHidden();await expect(first.getByRole('button',{name:'Бомба',exact:true}).last()).toBeVisible();expect(await first.evaluate(()=>matchMedia('(pointer:coarse)').matches)).toBe(true)
  await first.screenshot({path:info.outputPath('battle-touch-portrait.png')});await first.setViewportSize({width:844,height:390});const landscape=await bounds(first);expect(landscape.y+landscape.height).toBeLessThan(390);expect(landscape.x+landscape.width).toBeLessThan(844)
  const arrows=first.locator('.arena-direction-vertical button,.arena-direction-horizontal button')
  await expect(arrows).toHaveCount(4)
  for(const arrow of await arrows.all()){const box=(await arrow.boundingBox())!;expect(box.width).toBe(88);expect(box.height).toBe(56);expect(box.y+box.height).toBeLessThanOrEqual(390)}
  await first.screenshot({path:info.outputPath('battle-touch-landscape.png')});await first.locator('.arena-touch-bomb').tap();await expect(first.locator('.bomb')).toHaveCount(1)
  await info.attach('touch-geometry',{contentType:'application/json',body:JSON.stringify({portrait,landscape,coarse:true})})
 }finally{await context.close()}
})

test('gentle energy info is viewport-safe with touch tap, Escape and focus return',async({browser,baseURL},info)=>{
 const context=await browser.newContext({baseURL,isMobile:true,hasTouch:true,viewport:{width:390,height:844}})
 try{const page=await context.newPage();await login(page,'GentleInfoTouch');await page.getByRole('button',{name:'Открыть профиль',exact:true}).tap()
  for(const viewport of [{width:390,height:844},{width:844,height:390}]){
   await page.setViewportSize(viewport);const trigger=page.getByRole('dialog',{name:'Профиль',exact:true}).getByLabel('Энергия и восстановление',{exact:true});await trigger.tap();const note=page.locator('.energy-info[open]>div');await expect(note).toBeVisible()
   await expect.poll(async()=>{const b=await note.boundingBox();return!!b&&b.x>=0&&b.y>=0&&b.x+b.width<=viewport.width&&b.y+b.height<=viewport.height}).toBe(true)
   await page.screenshot({path:info.outputPath(`energy-info-${viewport.width}.png`)});await page.keyboard.press('Escape');await expect(note).toHaveCount(0);await expect(trigger).toBeFocused()
   await trigger.tap();await page.getByRole('button',{name:'Закрыть справку об энергии',exact:true}).tap();await expect(trigger).toBeFocused()
  }
 }finally{await context.close()}
})
