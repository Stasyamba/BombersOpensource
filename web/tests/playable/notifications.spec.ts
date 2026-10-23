import { fundTestProfile } from './economy-fixtures'
import { expect, test, type Page } from '@playwright/test'
import { randomUUID } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { battle, closePanels, groupRoom, openGear, openShop, roomAPI, selectShopItem } from './rooms-helpers'

async function login(page:Page,name:string) {
  await page.goto('/');await page.getByLabel('Имя игрока',{exact:true}).fill(name);await page.getByRole('button',{name:'Войти',exact:true}).click()
  await expect(page.locator('.original-home')).toBeVisible()
}
async function openInbox(page:Page) {
  await closePanels(page)
  await page.locator('.notification-trigger').click()
  await expect(page.getByRole('dialog',{name:'Уведомления',exact:true})).toBeVisible()
}
async function current(page:Page) { return (await roomAPI(page,'/api/state')).body }
async function notices(page:Page,view='unread') { return (await roomAPI(page,`/api/notifications?view=${view}&limit=50`)).body }
function seedWinnerExperience() {
  const url=new URL(process.env.PLAYABLE_SQL_URL??'')
  if (!/^\/bombers_smoke_\d+_\d+$/.test(url.pathname) || !['127.0.0.1','localhost'].includes(url.hostname)) throw new Error('Notification fixture requires isolated smoke DB')
  execFileSync(process.env.PLAYABLE_PSQL_BIN??'psql',['-X','-q','-v','ON_ERROR_STOP=1','-c',"UPDATE profiles SET experience=10 WHERE nickname_display='NotificationsWinner'"],{encoding:'utf8',env:{...process.env,PGHOST:url.hostname,PGPORT:url.port,PGUSER:decodeURIComponent(url.username),PGPASSWORD:decodeURIComponent(url.password),PGDATABASE:url.pathname.slice(1),PGSSLMODE:url.searchParams.get('sslmode')??'prefer'}})
}

test('notifications: lost ACK, repeated identity, historical ledger, reload and foreign-profile isolation',async({browser,baseURL},info)=>{
  const context=await browser.newContext({baseURL,viewport:{width:1280,height:900}})
  try {
    const page=await context.newPage(),foreign=await context.newPage();const errors:string[]=[]
    page.on('pageerror',error=>errors.push(error.message))
    await login(page,'NotificationsBuyer');await login(foreign,'NotificationsOther')
    fundTestProfile('NotificationsBuyer',{crystals:100})
    await openGear(page);await page.locator('.resource-offers summary').click();await page.locator('[data-offer="large-gold"] button').click()
    await expect(page.locator('.content-heading')).toContainText('600 золота')
    await selectShopItem(page,'dynamite');await page.locator('[data-offer="dynamite"] button').click()
    await expect(page.locator('[data-offer="dynamite"]')).toContainText('1/5 применений')
    await openShop(page,'Бомбастеры');await page.locator('.character-card').filter({hasText:'R2-D3'}).getByRole('button',{name:'Выбрать',exact:true}).click()
    await expect(page.locator('.character-card.chosen')).toContainText('R2-D3')
    const before=(await current(page)).profile
    expect(before).toMatchObject({gold:575,crystals:95,character_code:'r2-d3'})
    // A different current offer must not rewrite an earlier receipt's amount.
    await page.route('**/api/catalog',async route=>{const response=await route.fetch();const data=await response.json();data.offers.find((value:{code:string})=>value.code==='large-gold').granted_amount=9999;await route.fulfill({response,json:data})})
    await page.reload();await expect(page.locator('.original-home')).toBeVisible();await openInbox(page)
    await expect(page.locator('[data-notification-id]')).toHaveCount(2)
    const offer=page.locator('[data-notification-id]').filter({hasText:'Обмен ресурсов завершён'})
    await expect(page.locator('[data-notification-id]').filter({hasText:'Приобретён предмет: Динамит'})).toContainText('Золото: −25')
    await expect(offer).toContainText('Золото: +600');await expect(offer).toContainText('Кристаллы: −5');await expect(offer).not.toContainText('9999')
    const ids=await page.locator('[data-notification-id]').evaluateAll(nodes=>nodes.map(node=>node.getAttribute('data-notification-id')!))
    const sent:string[][]=[]
    await page.route('**/api/notifications/ack',async route=>{
      sent.push(route.request().postDataJSON().ids)
      const response=await route.fetch();expect(response.status()).toBe(200)
      if (sent.length===1) await route.abort('failed');else await route.fulfill({response})
    })
    await offer.getByRole('button',{name:'Отметить прочитанным',exact:true}).click()
    await expect(page.getByRole('button',{name:'Повторить отметку',exact:true})).toBeVisible()
    await page.getByRole('button',{name:'Повторить отметку',exact:true}).click()
    await expect(page.getByRole('button',{name:'Повторить отметку',exact:true})).toHaveCount(0)
    expect(sent).toHaveLength(2);expect(sent[0]).toEqual(sent[1])
    await page.getByRole('button',{name:'История',exact:true}).click()
    await expect(page.locator('[data-notification-id]')).toHaveCount(2)
    await expect(page.locator('[data-notification-id][data-read="true"]')).toHaveCount(1)
    await page.getByRole('button',{name:'Прочитана вся страница',exact:true}).click()
    await expect(page.locator('[data-notification-id][data-read="true"]')).toHaveCount(2)
    await page.screenshot({path:info.outputPath('notifications-history-desktop.png'),fullPage:true})
    await page.setViewportSize({width:320,height:800})
    const dialog=page.getByRole('dialog',{name:'Уведомления',exact:true})
    expect(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true)
    for(const button of await dialog.getByRole('button').all())expect((await button.boundingBox())!.height).toBeGreaterThanOrEqual(44)
    await page.screenshot({path:info.outputPath('notifications-history-320.png'),fullPage:true})
    await page.keyboard.press('Escape');await expect(page.locator('.notification-trigger')).toBeFocused()
    await page.reload();await expect(page.locator('.original-home')).toBeVisible();await openInbox(page)
    await expect(page.locator('.notification-empty')).toHaveText('Непрочитанных уведомлений нет.')
    await page.getByRole('button',{name:'История',exact:true}).click();await expect(page.locator('[data-notification-id]')).toHaveCount(2)
    expect(new Set(await page.locator('[data-notification-id]').evaluateAll(nodes=>nodes.map(n=>n.getAttribute('data-notification-id'))))).toEqual(new Set(ids))
    expect((await current(page)).profile).toMatchObject({version:before.version,gold:575,crystals:95,character_code:'r2-d3'})
    const ownHistory=await notices(page,'history')
    expect((await notices(foreign,'history')).notifications).toEqual([])
    expect((await roomAPI(foreign,'/api/notifications/ack',{ids:[ids[0]]})).status).toBe(404)
    expect((await notices(page,'history')).notifications).toEqual(ownHistory.notifications)
    expect(errors).toEqual([])
  } finally {await context.close()}
})

test('notifications: bounded paging and a slow successful response make progress without lost records',async({page},info)=>{
  const errors:string[]=[];page.on('pageerror',error=>errors.push(error.message))
  await login(page,'NotificationsPages')
  fundTestProfile('NotificationsPages',{crystals:100})
  for(let index=0;index<21;index++)expect((await roomAPI(page,'/api/purchase',{operation_id:randomUUID(),kind:'offer',code:'small-gold',expected_price_crystal:1})).status).toBe(200)
  const before=(await current(page)).profile;expect(before).toMatchObject({gold:2100,crystals:79})
  let delayed=0
  await page.route('**/api/notifications?*',async route=>{
    if(!delayed && new URL(route.request().url()).searchParams.get('limit')==='20'){
      delayed++;const response=await route.fetch();await new Promise(resolve=>setTimeout(resolve,6500));await route.fulfill({response})
    } else await route.continue()
  })
  await openInbox(page)
  await expect(page.locator('[data-notification-id]')).toHaveCount(20,{timeout:9000})
  expect(delayed).toBe(1)
  const first=await page.locator('[data-notification-id]').evaluateAll(nodes=>nodes.map(n=>n.getAttribute('data-notification-id')))
  await page.getByRole('button',{name:'Дальше',exact:true}).click();await expect(page.locator('[data-notification-id]')).toHaveCount(1)
  expect(first).not.toContain(await page.locator('[data-notification-id]').getAttribute('data-notification-id'))
  await page.getByRole('button',{name:'История',exact:true}).click();await expect(page.locator('[data-notification-id]')).toHaveCount(20)
  await page.getByRole('button',{name:'Прочитана вся страница',exact:true}).click()
  await expect(page.locator('[data-notification-id][data-read="true"]')).toHaveCount(20)
  await page.getByRole('button',{name:'Непрочитанные',exact:true}).click();await expect(page.locator('[data-notification-id]')).toHaveCount(1)
  expect(await page.locator('[data-notification-id]').getAttribute('data-notification-id')).toBe(first[0])
  await page.getByRole('button',{name:'Прочитана вся страница',exact:true}).click();await expect(page.locator('.notification-empty')).toBeVisible()
  expect((await current(page)).profile).toMatchObject({version:before.version,gold:2100,crystals:79})
  await page.screenshot({path:info.outputPath('notifications-pages-complete.png'),fullPage:true})
  expect(errors).toEqual([])
})

test('notifications: completed match and level award are recovered without replaying the reward or interrupting battle',async({browser,baseURL},info)=>{
  const context=await browser.newContext({baseURL})
  try {
    const winner=await context.newPage(),loser=await context.newPage();let reads=0
    winner.on('request',request=>{if(/\/api\/notifications\?/.test(request.url()))reads++})
    await login(winner,'NotificationsWinner');await login(loser,'NotificationsLoser');seedWinnerExperience()
    await groupRoom([winner,loser]);for(const page of [winner,loser])await page.getByRole('button',{name:'Готов',exact:true}).click()
    await battle(winner,2);await battle(loser,2)
    await expect(winner.locator('.notification-trigger')).toHaveCount(0);await expect(winner.locator('.notification-dialog')).toHaveCount(0)
    const during=reads;await winner.waitForTimeout(600);expect(reads).toBe(during)
    loser.once('dialog',dialog=>void dialog.accept())
    await loser.locator('.game-leave').click()
    await expect(winner.getByRole('heading',{name:'Победа',exact:true})).toBeVisible({timeout:10000})
    const before=await current(winner)
    expect(before.profile).toMatchObject({experience:30,level:2,gold:25})
    await openInbox(winner);await expect(winner.locator('[data-notification-id]')).toHaveCount(1)
    await expect(winner.locator('.notification-list')).toContainText('Опыт: +20')
    await expect(winner.locator('.notification-list')).toContainText('Новый уровень 2 · золото +25')
    const page=await notices(winner)
    expect(page.notifications[0].result).toMatchObject({match_id:before.last_result.match_id,xp:20,gold:0})
    expect(JSON.stringify(page)).not.toContain('NotificationsLoser')
    const id=page.notifications[0].id
    await winner.screenshot({path:info.outputPath('notifications-result-award.png'),fullPage:true})
    await winner.getByRole('button',{name:'Отметить прочитанным',exact:true}).click();await expect(winner.locator('.notification-empty')).toBeVisible()
    await winner.reload();await expect(winner.getByRole('heading',{name:'Победа',exact:true})).toBeVisible();await openInbox(winner)
    await expect(winner.locator('.notification-empty')).toBeVisible();await winner.getByRole('button',{name:'История',exact:true}).click()
    await expect(winner.locator(`[data-notification-id="${id}"]`)).toHaveAttribute('data-read','true')
    const after=await current(winner);expect(after.profile).toMatchObject({version:before.profile.version,experience:30,level:2,gold:25});expect(after.last_result).toEqual(before.last_result)
  } finally {await context.close()}
})
