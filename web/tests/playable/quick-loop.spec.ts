import { expect, test, type Page } from '@playwright/test'
import { economySQL, fundTestProfile, sqlLiteral } from './economy-fixtures'
import { closePanels, equipShopItem, roomAPI, roomState } from './rooms-helpers'
import type { Snapshot } from '../../src/network/playableTransport'

async function login(page:Page,name:string){await page.goto('/');await page.getByLabel('Имя игрока',{exact:true}).fill(name);await page.getByRole('button',{name:'Войти',exact:true}).click();await expect(page.locator('.quick-home')).toBeVisible()}
const play=(page:Page)=>page.getByRole('button',{name:'Быстрая игра · 3 энергии',exact:true})
const intro=(page:Page)=>page.getByRole('dialog').filter({has:page.locator('#controls-intro-heading')})
async function accept(page:Page){await expect(intro(page)).toBeVisible();await page.getByRole('button',{name:'Понятно, играть',exact:true}).click()}
const search=(page:Page)=>page.getByRole('dialog',{name:'Поиск игры',exact:true})
const errors=(page:Page)=>{const values:string[]=[];page.on('pageerror',e=>values.push(e.message));return values}

test('first Play is above carousel; one real controls hint, manual acknowledgement, reload and recovery',async({page,browser,baseURL},info)=>{
  const failed=errors(page),name='UxIntro'+Date.now()
  let quickRequests=0,purchases=0
  page.on('request',request=>{if(request.url().endsWith('/api/rooms/quick'))quickRequests++;if(request.url().endsWith('/api/purchase'))purchases++})
  await page.addInitScript(()=>Object.defineProperty(window.crypto,'randomUUID',{value:undefined,configurable:true}))
  await login(page,name)
  const top=await play(page).boundingBox(),carousel=await page.locator('.quick-carousel').boundingBox()
  expect(top&&carousel&&top.y+top.height<carousel.y).toBeTruthy()
  expect(await page.evaluate(()=>scrollY)).toBe(0)
  await page.screenshot({path:info.outputPath('home-desktop.png'),fullPage:true})
  await page.getByRole('button',{name:'Сменить героя',exact:true}).click()
  await page.getByRole('dialog').getByRole('button',{name:/R2-D3/}).click()
  await expect(page.locator('.home-hero-summary')).toContainText('R2-D3')
  await page.getByRole('button',{name:'Следующая локация',exact:true}).click()
  await expect(play(page)).toBeEnabled()
  await expect(page.locator('[data-location-code=castle]')).toHaveAttribute('aria-disabled','true')
  await expect(page.locator('.quick-location-card[aria-pressed=true]')).toContainText('Поля')
  await page.locator('.quick-location-card').filter({hasText:'Поля'}).click()
  await play(page).click();await expect(intro(page)).toBeVisible()
  expect(quickRequests).toBe(0);expect((await roomState(page)).profile.energy).toBe(40)
  expect(await page.locator('.intro-crop img').evaluateAll(images=>images.every(image=>(image as HTMLImageElement).complete&&(image as HTMLImageElement).naturalWidth>0))).toBe(true)
  await page.screenshot({path:info.outputPath('intro-desktop.png'),fullPage:true})
  await page.keyboard.press('Escape');await expect(intro(page)).toHaveCount(0);expect(quickRequests).toBe(0)
  await page.getByRole('button',{name:'Как играть',exact:true}).click()
  await page.getByRole('button',{name:'Понятно',exact:true}).click()
  await expect.poll(async()=>(await roomAPI(page,'/api/state')).body.profile.controls_intro_ack).toBeTruthy()
  expect(quickRequests).toBe(0)
  await play(page).click();await expect(search(page)).toBeVisible();expect(quickRequests).toBe(1)
  await page.getByRole('button',{name:'Отменить поиск',exact:true}).click();await expect(search(page)).toHaveCount(0)
  await page.reload();await expect(play(page)).toBeVisible();await play(page).click();await expect(search(page)).toBeVisible();await expect(intro(page)).toHaveCount(0)
  await page.getByRole('button',{name:'Отменить поиск',exact:true}).click();await expect(search(page)).toHaveCount(0)
  economySQL(`WITH changed AS(UPDATE profile_energy SET units=2,regen_anchor_at=now() WHERE profile_id=(SELECT id FROM profiles WHERE nickname_display=${sqlLiteral(name)}) RETURNING units) SELECT to_json(count(*)) FROM changed`,true)
  await expect(play(page)).toBeDisabled();await expect(page.locator('.quick-entry-message')).toContainText('Восстановление бесплатное')
  await page.setViewportSize({width:390,height:844})
  await page.screenshot({path:info.outputPath('home-touch-energy.png'),fullPage:true})
  expect(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth)).toBe(true)
  const mobile=await browser.newContext({baseURL,isMobile:true,hasTouch:true,viewport:{width:390,height:844}})
  const touch=await mobile.newPage();await login(touch,'UxTouch'+Date.now());await play(touch).tap();await expect(intro(touch)).toBeVisible()
  await expect(touch.getByText('Двигайся экранными стрелками. Кнопка с бомбой ставит бомбу.',{exact:true})).toBeVisible();await expect(touch.locator('.keyboard-guidance')).toBeHidden()
  const touchState=()=>touch.evaluate(()=>({coarse:matchMedia('(pointer:coarse)').matches,points:navigator.maxTouchPoints,keyboard:getComputedStyle(document.querySelector('.keyboard-guidance')!).display,touch:getComputedStyle(document.querySelector('.touch-guidance')!).display}))
  const before=await touchState();await touch.waitForTimeout(400) // Let Chrome's transient native tap highlight fade before capture.
  await touch.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))
  await touch.screenshot({path:info.outputPath('intro-touch.png')});const after=await touchState()
  expect(before.coarse&&after.coarse&&before.points>0).toBe(true);await info.attach('intro-touch-media',{contentType:'application/json',body:JSON.stringify({before,after})});await mobile.close()
  expect(purchases).toBe(0);expect(failed).toEqual([])
})

test('ordinary quick death supports Enter and Menu; old bots finish normally with owned late reward',async({browser,baseURL},info)=>{
  test.setTimeout(420_000)
  const context=await browser.newContext({baseURL,viewport:{width:1280,height:900}})
  await context.addInitScript(()=>Object.defineProperty(window.crypto,'randomUUID',{value:undefined,configurable:true}))
  const page=await context.newPage(),failed=errors(page),name='UxLoop'+Date.now()
  const frames=new Map<string,Snapshot>();let quickRequests=0;const notificationRequests:string[]=[]
  page.on('request',request=>{if(request.url().includes('/api/notifications'))notificationRequests.push(request.method())})
  page.on('request',request=>{if(request.url().endsWith('/api/rooms/quick'))quickRequests++})
  page.on('websocket',socket=>socket.on('framereceived',event=>{try{const frame=JSON.parse(event.payload.toString())as Snapshot;if(frame.type==='snapshot')frames.set(frame.match_id,frame)}catch{}}))
  try{
    await login(page,name);fundTestProfile(name,{gold:25})
    expect((await roomAPI(page,'/api/purchase',{operation_id:crypto.randomUUID(),kind:'item',code:'dynamite',expected_price_gold:25})).status).toBe(200)
    await equipShopItem(page,'dynamite');await closePanels(page)
    await play(page).click();await accept(page);await expect(page.locator('.game')).toHaveAttribute('data-phase','playing',{timeout:35_000})
    const old=(await roomAPI(page,'/api/state')).body;const oldID=old.match_id as string
    const die=async()=>{
      await page.waitForTimeout(3100)
      const own=frames.get((await roomAPI(page,'/api/state')).body.match_id)?.players.find(p=>p.name===name)
      if(own?.alive){await expect(page.locator('.battle-item[data-item-state=ready]')).toContainText('Динамит');await page.getByRole('button',{name:'Применить предмет',exact:true}).click()}
      await expect(page.locator('.quick-spectator')).toBeVisible({timeout:12_000})
    }
    await die();await page.screenshot({path:info.outputPath('quick-spectator.png'),fullPage:true})
    await page.setViewportSize({width:390,height:844});await page.screenshot({path:info.outputPath('quick-spectator-narrow-desktop.png'),fullPage:true});await page.setViewportSize({width:1280,height:900})
    await page.locator('body').click({position:{x:4,y:4}});await page.keyboard.down('Enter');await page.keyboard.down('Enter');await page.keyboard.up('Enter')
    await expect(search(page)).toBeVisible({timeout:12_000});await expect.poll(()=>quickRequests).toBe(2)
    await expect(page.locator('.game')).toHaveCount(0)
    const oldState=()=>economySQL<string>(`SELECT to_json(state) FROM matches WHERE id=${sqlLiteral(oldID)}`)
    expect(oldState()).toBe('running')
    await expect(page.locator('.game')).toHaveAttribute('data-phase','playing',{timeout:35_000})
    const next=(await roomAPI(page,'/api/state')).body;expect(next.match_id).not.toBe(oldID)
    await die()
    const beforeMenu=quickRequests
    await page.getByRole('button',{name:'В меню',exact:true}).focus();await page.keyboard.press('Enter')
    await expect(page.locator('.quick-home')).toBeVisible({timeout:12_000});expect(quickRequests).toBe(beforeMenu)
    await expect(search(page)).toHaveCount(0)
    await expect.poll(async()=>(await roomAPI(page,`/api/results/${oldID}`)).status,{timeout:340_000,intervals:[1000]}).toBe(200)
    const oldResult=(await roomAPI(page,`/api/results/${oldID}`)).body
    expect(oldResult.outcome).toBe('ordinary');expect(oldResult.xp).toBeGreaterThan(0)
    // NotificationCenter is off. The independent /api/state poll still replaces
    // the authoritative profile after the old world's real finalization.
    const committed=(await roomState(page)).profile
    await page.getByRole('button',{name:'Открыть профиль',exact:true}).click()
    await expect(page.locator('.progress-heading')).toContainText(`${committed.experience} опыта`)
    await expect(page.locator('.progress-level')).toContainText(String(committed.level))
    await expect(page.getByRole('dialog',{name:'Профиль',exact:true})).toContainText(`${committed.gold} золота`)
    await page.keyboard.press('Escape');expect(notificationRequests).toEqual([])
    await expect(page.locator('.notification-dialog')).toHaveCount(0)
    await expect(page.locator('.quick-home')).toBeVisible() // Late result did not seize navigation.
    expect(economySQL<number>(`SELECT to_json(count(*)) FROM operations WHERE operation_key=${sqlLiteral('room:finish:'+oldID)}`)).toBe(1)
    const botState=()=>economySQL<{state:string;held:number}>(`SELECT json_build_object('state',m.state,'held',(SELECT count(*) FROM bot_assignments a WHERE a.match_id=m.id AND a.status='playing')) FROM matches m WHERE m.id=${sqlLiteral(oldID)}`)
    await expect.poll(botState,{timeout:10_000}).toEqual({state:'finished',held:0})
    const bots=botState()
    await expect(page.getByRole('button',{name:'Все итоги матча',exact:true})).toHaveCount(0)
    await expect(page.getByRole('region',{name:'Итоги матча',exact:true})).toHaveCount(0)
    await page.screenshot({path:info.outputPath('home-after-late-reward.png'),fullPage:true})
    await info.attach('real-quick-loop',{contentType:'application/json',body:JSON.stringify({oldMatch:oldID,newMatch:next.match_id,oldResult,bots,quickRequests,committedProfile:committed,notificationRequests})})
    expect(failed).toEqual([])
  }finally{await context.close()}
})

// The real metadata request commits, but its response is delayed past Escape.
// The canceled intent may acknowledge controls; it must never create a search.
test('a canceled in-flight first acknowledgement never starts a late search',async({page})=>{
  const failed=errors(page);let quickRequests=0
  page.on('request',request=>{if(request.url().endsWith('/api/rooms/quick'))quickRequests++})
  let release=()=>{},stored=()=>{}
  const gate=new Promise<void>(resolve=>{release=resolve}),persisted=new Promise<void>(resolve=>{stored=resolve})
  await page.route('**/api/profile/controls-intro',async route=>{const response=await route.fetch();stored();await gate;await route.fulfill({response})},{times:1})
  await login(page,'UxAckCancel'+Date.now());await play(page).click()
  await page.getByRole('button',{name:'Понятно, играть',exact:true}).evaluate(button=>{(button as HTMLButtonElement).click();(button as HTMLButtonElement).click()})
  await persisted;await page.keyboard.press('Escape');await expect(intro(page)).toHaveCount(0)
  const response=page.waitForResponse(value=>value.url().endsWith('/api/profile/controls-intro'));release();await response
  await expect(play(page)).toBeEnabled();expect(quickRequests).toBe(0);await expect(search(page)).toHaveCount(0)
  await play(page).click();await expect(search(page)).toBeVisible();await expect(intro(page)).toHaveCount(0)
  await expect.poll(()=>quickRequests).toBe(1)
  await page.getByRole('button',{name:'Отменить поиск',exact:true}).click();await expect(search(page)).toHaveCount(0)
  expect(failed).toEqual([])
})

test('touch controls and explicit new-match button work in a real touch emulation context',async({browser,baseURL},info)=>{
  test.setTimeout(90_000)
  const context=await browser.newContext({baseURL,isMobile:true,hasTouch:true,viewport:{width:390,height:844}})
  const page=await context.newPage(),failed=errors(page),name='UxTouchLoop'+Date.now()
  let quickRequests=0
  page.on('request',request=>{if(request.url().endsWith('/api/rooms/quick'))quickRequests++})
  try{
    await login(page,name);fundTestProfile(name,{gold:25})
    expect((await roomAPI(page,'/api/purchase',{operation_id:crypto.randomUUID(),kind:'item',code:'dynamite',expected_price_gold:25})).status).toBe(200)
    await equipShopItem(page,'dynamite');await closePanels(page)
    await play(page).tap();await expect(intro(page)).toBeVisible()
    await expect(page.getByText('Двигайся экранными стрелками. Кнопка с бомбой ставит бомбу.',{exact:true})).toBeVisible()
    await page.getByRole('button',{name:'Понятно, играть',exact:true}).tap()
    await expect(page.locator('.game')).toHaveAttribute('data-phase','playing',{timeout:35_000});await page.waitForTimeout(3100)
    await expect(page.locator('.battle-item[data-item-state=ready]')).toContainText('Динамит');expect(await page.evaluate(()=>scrollY)).toBe(0)
    const liveArena=await page.locator('.arena').boundingBox()
    await page.getByRole('button',{name:'Применить предмет',exact:true}).tap()
    await expect(page.locator('.quick-spectator')).toBeVisible({timeout:12_000})
    // Initial dead view: no locator scroll/focus or info interaction before this capture.
    const initial=await page.locator('.battle-requeue-slot').evaluate(element=>({scrollTop:element.scrollTop,scrollHeight:element.scrollHeight,clientHeight:element.clientHeight,windowScroll:scrollY}))
    expect((await page.locator('.quick-spectator .quick-primary').boundingBox())!.width).toBeCloseTo((await page.locator('.battle-console').boundingBox())!.width,0);expect(initial.windowScroll).toBe(0);expect(initial.scrollTop).toBe(0);expect(initial.scrollHeight).toBeLessThanOrEqual(initial.clientHeight+1)
    for(const target of [page.locator('.quick-spectator .quick-primary'),page.locator('.quick-spectator .energy-balance'),page.locator('.quick-spectator>p:not(.quick-enter-prompt):not(.error)')]){const r=await target.boundingBox();expect(r).toBeTruthy();expect(r!.y).toBeGreaterThanOrEqual(0);expect(r!.y+r!.height).toBeLessThanOrEqual(844)}
    expect(await page.locator('.arena').boundingBox()).toEqual(liveArena)
    await page.screenshot({path:info.outputPath('quick-spectator-touch-initial.png')})
    await info.attach('initial-touch-dead-layout',{contentType:'application/json',body:JSON.stringify({initial,arena:liveArena,viewport:{width:390,height:844}})})
    await expect(page.locator('.quick-enter-prompt')).toBeHidden()
    const arenaBefore=await page.locator('.arena').boundingBox()
    for(const viewport of [{width:390,height:844},{width:844,height:390}]){await page.setViewportSize(viewport);if(viewport.width===844){expect(await page.evaluate(()=>scrollY)).toBe(0);const r=await page.locator('.quick-spectator .energy-balance').boundingBox();expect(r!.y+r!.height).toBeLessThanOrEqual(390);await page.screenshot({path:info.outputPath('quick-spectator-landscape-initial.png')})}const trigger=page.locator('.quick-spectator .energy-info summary');await trigger.tap();const note=page.locator('.energy-info[open]>div');await expect(note).toBeVisible();await expect.poll(async()=>{const r=await note.boundingBox();return!!r&&r.x>=0&&r.y>=0&&r.x+r.width<=viewport.width&&r.y+r.height<=viewport.height}).toBe(true);await page.keyboard.press('Escape');await expect(trigger).toBeFocused()}
    await page.setViewportSize({width:390,height:844});expect(await page.locator('.arena').boundingBox()).toEqual(arenaBefore)
    const before=await page.evaluate(()=>({coarse:matchMedia('(pointer:coarse)').matches,points:navigator.maxTouchPoints,prompt:getComputedStyle(document.querySelector('.quick-enter-prompt')!).display}))
    expect(before.coarse&&before.points>0).toBe(true)
    await page.locator('.quick-spectator').scrollIntoViewIfNeeded();await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))))
    await page.screenshot({path:info.outputPath('quick-spectator-touch.png')})
    await info.attach('spectator-touch-media',{contentType:'application/json',body:JSON.stringify(before)})
    await page.getByRole('button',{name:'Новый матч · 3 энергии',exact:true}).tap()
    await expect(search(page)).toBeVisible({timeout:12_000});await expect.poll(()=>quickRequests).toBe(2)
    await page.getByRole('button',{name:'Отменить поиск',exact:true}).tap();await expect(search(page)).toHaveCount(0)
    expect(failed).toEqual([])
  }finally{await context.close()}
})
