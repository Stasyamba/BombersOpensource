import { test, expect, type Page } from '@playwright/test'
import { arenaFixture } from './fixture'

type TouchEventType = 'touchStart' | 'touchMove' | 'touchEnd' | 'touchCancel'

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
 const touch=async(type:TouchEventType,points:{x:number;y:number;id:number}[])=>{await cdp.send('Input.dispatchTouchEvent',{type,touchPoints:points});await page.evaluate(()=>new Promise(r=>requestAnimationFrame(r)))}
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
 const touch=async(type:TouchEventType,points:{x:number;y:number;id:number}[])=>{await cdp.send('Input.dispatchTouchEvent',{type,touchPoints:points});await page.evaluate(()=>new Promise(r=>requestAnimationFrame(r)))}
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
 const fixture=await arenaFixture(page)
 await page.setViewportSize({width:844,height:390});await page.goto('/');await expect(page.locator('.quick-hero-art img[data-art-mode=hd]')).toBeVisible();fixture.play();await expect(page.locator('.game')).toHaveAttribute('data-connection','connected')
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

test('a portrait touch phone keeps the dedicated pad and single bomb/item actions', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL, viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })
  const page = await context.newPage()
  const fixture = await arenaFixture(page)
  try {
    await page.goto('/')
    await expect(page.locator('.quick-hero-art img[data-art-mode=hd]').first()).toBeVisible()
    fixture.play()
    await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
    expect(await page.evaluate(() => matchMedia('(any-pointer: coarse)').matches)).toBe(true)
    await expect(page.locator('.arena-keyboard-hint')).toBeHidden()
    await expect(page.locator('.arena-direction-left')).toBeHidden()
    const left = page.locator('.touch [data-direction=left]')
    const rect = (await left.boundingBox())!
    expect(rect.width).toBeGreaterThanOrEqual(48)
    expect(rect.height).toBeGreaterThanOrEqual(48)
    expect(rect.y + rect.height).toBeLessThanOrEqual(844)
    await left.tap()
    await expect.poll(() => fixture.commands.filter(c => c.type === 'move').map(c => [c.direction, c.pressed])).toEqual([['left', true], ['left', false]])
    await page.locator('.touch [data-action=bomb]').tap()
    const item = page.getByRole('button', { name: 'Применить предмет', exact: true })
    const itemRect = (await item.boundingBox())!
    const feedbackRect = (await page.locator('.battle-feedback').boundingBox())!
    expect(itemRect.y + itemRect.height).toBeLessThanOrEqual(feedbackRect.y)
    await item.tap({ timeout: 5_000 })
    await expect.poll(() => fixture.commands.filter(c => c.type === 'bomb' || c.type === 'use_item').map(c => c.type)).toEqual(['bomb', 'use_item'])
  } finally {
    await fixture.close()
    await context.close()
  }
})

test('touch movement and bomb work after a failed leave when the player stays in battle', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL, viewport: { width: 844, height: 390 }, hasTouch: true })
  const page = await context.newPage()
  const fixture = await arenaFixture(page)
  const failure = 'Не удалось выйти из боя. Повтори попытку.'
  await page.route('**/api/rooms/leave', route => route.fulfill({ status: 503, json: { error: failure } }))
  try {
    fixture.play()
    await page.goto('/')
    const game = page.locator('.game')
    await expect(game).toHaveAttribute('data-connection', 'connected')
    await page.getByRole('button', { name: 'Выйти', exact: true }).tap()
    const dialog = page.getByRole('dialog', { name: 'Выйти из боя?', exact: true })
    await dialog.getByRole('button', { name: 'Выйти', exact: true }).tap()
    await expect(dialog.getByRole('alert')).toHaveText(failure)
    await dialog.getByRole('button', { name: 'Остаться', exact: true }).tap()
    await expect(dialog).toBeHidden()
    await expect(game).toHaveAttribute('data-connection', 'connected')
    await expect(game.getByRole('alert')).toHaveText(failure)
    await game.locator('.arena-direction-horizontal').getByRole('button', { name: 'Влево', exact: true }).tap()
    await game.locator('.arena-touch-actions').getByRole('button', { name: 'Бомба', exact: true }).tap()
    await expect.poll(() => fixture.commands.filter(command => command.type === 'move').map(command => [command.direction, command.pressed]))
      .toEqual([['left', true], ['left', false]])
    await expect.poll(() => fixture.commands.filter(command => command.type === 'bomb').length).toBe(1)
  } finally {
    await fixture.close()
    await context.close()
  }
})

const resultFor = (match_id: string) => ({ match_id, state: 'finished', outcome: 'ordinary', place_from: 1, place_to: 1, xp: 20, gold: 3, participants: [] })

test('cancelled countdown returns to room readiness without requesting a result', async ({ page }) => {
  const fixture = await arenaFixture(page)
  try {
    fixture.countdown('friend')
    await page.goto('/')
    await expect(page.getByText('Приготовься к бою', { exact: true })).toBeVisible()
    fixture.cancelCountdown()
    const ready = page.getByRole('region', { name: 'Подготовка матча' })
    await ready.getByRole('button', { name: 'Готов', exact: true }).click()
    await expect(ready.getByRole('button', { name: 'Готовность принята', exact: true })).toBeVisible()
    expect(fixture.calls.filter(call => call.path.startsWith('/api/results/'))).toEqual([])
  } finally { await fixture.close() }
})

test('a started battle retries the addressed result until its rewards are saved', async ({ page }) => {
  const fixture = await arenaFixture(page)
  try {
    fixture.play('friend')
    await page.goto('/')
    await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
    fixture.home()
    await expect(page.getByRole('heading', { name: 'Сохраняем результат', exact: true })).toBeVisible()
    await expect.poll(() => fixture.calls.filter(call => call.path === `/api/results/${fixture.match}`).length).toBeGreaterThanOrEqual(2)
    fixture.publishAddressedResult(resultFor(fixture.match))
    const result = page.getByRole('region', { name: 'Итоги матча' })
    await expect(result.getByRole('heading', { name: 'Победа' })).toBeVisible()
    await expect(result).toContainText('+20')
  } finally { await fixture.close() }
})

test('an active controller conflict blocks the duplicate until the battle ends', async ({ page }) => {
  const fixture = await arenaFixture(page)
  try {
    fixture.play('friend')
    fixture.rejectControl()
    await page.goto('/')
    const game = page.locator('.game')
    const conflict = game.getByRole('button', { name: 'Подключиться здесь', exact: true })
    await expect(game).toHaveAttribute('data-connection', 'conflict')
    await expect(game.getByRole('button', { name: 'Выйти', exact: true })).toBeDisabled()
    await conflict.click()
    await expect.poll(fixture.socketAttempts).toBe(2)
    await expect(conflict).toBeVisible()
    await page.keyboard.press('ArrowLeft')
    await page.keyboard.press('Space')
    expect(fixture.commands).toEqual([])
    expect(fixture.calls.filter(call => call.method === 'POST')).toEqual([])

    fixture.result(resultFor(fixture.match), true)
    await page.getByRole('button', { name: 'В комнату', exact: true }).click()
    const ready = page.getByRole('region', { name: 'Подготовка матча' })
    await ready.getByRole('button', { name: 'Готов', exact: true }).click()
    await expect(ready.getByRole('button', { name: 'Готовность принята', exact: true })).toBeVisible()
    await ready.getByRole('button', { name: 'Выйти из комнаты', exact: true }).click()
    await page.getByRole('button', { name: 'На главную', exact: true }).click()
    await page.getByRole('button', { name: 'Быстрая игра · 3 энергии', exact: true }).click()
    await expect(page.getByRole('dialog', { name: 'Поиск игры', exact: true })).toBeVisible()
    await expect.poll(() => fixture.calls.filter(call => call.method === 'POST').map(call => call.path))
      .toEqual(['/api/ready', '/api/rooms/leave', '/api/rooms/quick'])
  } finally { await fixture.close() }
})

test('a countdown target recovers its confirmed result after missing the entire battle and reloading', async ({ page }) => {
  const fixture = await arenaFixture(page)
  try {
    fixture.countdown()
    await page.goto('/')
    await expect(page.getByText('Приготовься к бою', { exact: true })).toBeVisible()
    await expect.poll(() => page.evaluate(() => sessionStorage.getItem('bombers-result-target:Искра'))).toBe(fixture.match)
    fixture.result(resultFor('52628637-813c-4c12-8d70-b761b25075fc'))
    await page.reload()
    await expect(page.getByRole('button', { name: 'Быстрая игра · 3 энергии' })).toBeEnabled()
    fixture.result(resultFor(fixture.match))
    await expect(page.getByRole('region', { name: 'Итоги матча' }).getByRole('heading', { name: 'Победа' })).toBeVisible()
    await expect(page.locator('[data-result-match]')).toHaveAttribute('data-result-match', fixture.match)
    await expect(page.getByRole('button', { name: 'Ещё матч · 3 энергии' })).toBeEnabled()
    expect(fixture.socketAttempts()).toBe(0)
  } finally { await fixture.close() }
})

test('a countdown target saved by an older client leaves the cancelled room available after reload', async ({ page }) => {
  const fixture = await arenaFixture(page)
  await page.addInitScript(({ match, profile }) => {
    sessionStorage.setItem(`bombers-result-target:${profile.nickname}`, match)
    sessionStorage.setItem(`bombers-result-origin:${profile.profile_id}`, JSON.stringify({ match_id: match, kind: 'friend' }))
  }, { match: fixture.match, profile: fixture.profile })
  try {
    fixture.cancelCountdown()
    await page.goto('/')
    await expect(page.getByRole('region', { name: 'Подготовка матча' }).getByRole('button', { name: 'Готов', exact: true })).toBeEnabled()
    expect(fixture.calls.filter(call => call.path.startsWith('/api/results/'))).toEqual([])
  } finally { await fixture.close() }
})
