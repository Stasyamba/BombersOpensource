import { expect, test, type Page } from '@playwright/test'
import { randomUUID } from 'node:crypto'
import { economySQL, fundTestProfile, sqlLiteral } from './economy-fixtures'
import { battle, closePanels, confirmForfeit, equipShopItem, groupRoom, openGear, openShop, roomAPI, selectShopItem } from './rooms-helpers'
import { login } from './ui-helpers'
import type { Snapshot } from '../../src/network/playableTransport'

async function state(page: Page) { return (await roomAPI(page, '/api/state')).body }
async function buy(page: Page, body: object) {
  const reply = await roomAPI(page, '/api/purchase', { operation_id: randomUUID(), ...body })
  expect(reply.status).toBe(200); return reply.body
}
async function colors(page: Page, hero = 'Джо') {
  await openShop(page, 'Расцветки')
  await page.locator('.shop-color-heroes').getByRole('button', { name: hero, exact: true }).click()
}
async function paint(page: Page, code: string) {
  await page.locator(`[data-color-option="${code}"]`).click()
  const response = page.waitForResponse(value => value.url().endsWith('/api/purchase') && value.request().method() === 'POST')
  await page.getByRole('button', { name: 'Сменить цвет · 1 кристалл', exact: true }).click()
  expect((await response).status()).toBe(200)
  await expect(page.locator('.shop-operation')).toContainText('Сохранено.')
}
function observe(page: Page) {
  let latest: Snapshot | undefined
  page.on('websocket', socket => socket.on('framereceived', event => {
    const frame = JSON.parse(event.payload.toString()) as Snapshot
    if (frame.type === 'snapshot') latest = frame
  }))
  return () => latest
}

test('economy: zero starter, geometric permanent uses, stale quote and crystal exchange', async ({ page }) => {
  await login(page, 'EconomyPrices')
  const initial = (await state(page)).profile
  expect(initial).toMatchObject({ gold: 0, crystals: 0, quick_matches_completed: 0, quick_match_crystal_awarded: false })
  expect(initial).not.toHaveProperty('premium')
  expect(initial.owned_items.every((item: {uses: number}) => item.uses === 0)).toBe(true)
  const catalog = (await roomAPI(page, '/api/catalog')).body
  expect(catalog.content_version).toBe('content-05')
  expect(catalog.economy.survival_gold_carry_enabled).toBe(true)
  expect(catalog.match_rewards.fourth).toBe(2)
  expect(catalog.levels.slice(0, 4).map((level: {required_xp: number}) => level.required_xp)).toEqual([0, 30, 60, 120])
  expect(catalog.items.find((item: {code: string}) => item.code === 'dynamite')).toMatchObject({price_gold: 25, second_use_price_gold: 500})
  expect(initial.energy_recovery.refill_interval_ms).toBe(180_000)
  expect(catalog.offers.some((offer: {granted_currency: string}) => offer.granted_currency === 'crystal')).toBe(false)
  expect(catalog.items.every((item: {price_multiplier: number}) => item.price_multiplier === 5)).toBe(true)
  await openGear(page); await selectShopItem(page, 'dynamite')
  const item = page.locator('[data-offer="dynamite"]')
  const firstPrice = item.getByRole('button', { name: 'Купить', exact: true })
  const addUse = item.getByRole('button', { name: 'Добавить +1', exact: true })
  const price = item.locator('.shop-next-price')
  await expect(firstPrice).toBeDisabled()
  await expect(price).toHaveText('Первое применение: 25 золота')
  fundTestProfile('EconomyPrices', { gold: 1000, crystals: 2 })
  await expect(firstPrice).toBeEnabled()
  await firstPrice.click()
  await expect(price).toHaveText('До 2 применений за матч: 500 золота')
  expect((await roomAPI(page, '/api/purchase', { operation_id: randomUUID(), kind: 'item', code: 'dynamite', expected_price_gold: 100 })).status).toBe(409)
  expect((await state(page)).profile.gold).toBe(975)
  await addUse.click()
  await expect(price).toHaveText('До 3 применений за матч: 2500 золота')
  await expect(addUse).toBeDisabled()
  const operation = {operation_id:randomUUID(),kind:'offer',code:'small-gold',expected_price_crystal:1}
  expect((await roomAPI(page, '/api/purchase', operation)).status).toBe(200)
  expect((await roomAPI(page, '/api/purchase', operation)).status).toBe(200)
  expect((await state(page)).profile).toMatchObject({gold:575,crystals:1})
  await page.reload()
  await selectShopItem(page, 'dynamite')
  await expect(item).toContainText('2 применения за матч')
  await expect(page.locator('.shop-balance')).toHaveText('575 золота · 1 кристалл')
})

test('economy: color preview, lost response, per-hero persistence and frozen battle appearance', async ({ browser, baseURL }, info) => {
  test.setTimeout(150_000)
  const context = await browser.newContext({baseURL})
  try {
    const page = await context.newPage(), peer = await context.newPage()
    await login(page, 'EconomyColors'); await login(peer, 'EconomyColorPeer')
    fundTestProfile('EconomyColors', {gold:120,crystals:8})
    economySQL(`WITH changed AS (UPDATE profiles SET level=3,experience=60,version=version+1 WHERE nickname_display='EconomyColors' RETURNING id) SELECT to_json(count(*)) FROM changed`,true)
    await buy(page,{kind:'character',code:'zombie',expected_price_gold:120})
    await colors(page)
    await page.locator('[data-color-option="scarlet"]').click()
    expect((await state(page)).profile.crystals).toBe(8)
    expect((await state(page)).profile.character_colors.find((v:{character_code:string})=>v.character_code==='joe').color_code).toBe('default')
    const requests: string[] = []
    await page.route('**/api/purchase',async route=>{
      const body=route.request().postDataJSON()
      if(body.kind!=='color'){await route.continue();return}
      requests.push(body.operation_id);const response=await route.fetch();expect(response.status()).toBe(200)
      if(requests.length===1)await route.abort('failed');else await route.fulfill({response})
    })
    await page.getByRole('button',{name:'Сменить цвет · 1 кристалл',exact:true}).click()
    const shop = page.getByRole('dialog', { name: 'Магазин', exact: true })
    const retry = shop.getByRole('button', { name: 'Проверить результат', exact: true })
    await expect(retry).toBeVisible()
    await page.reload()
    await expect(shop).toBeVisible()
    await expect(retry).toBeVisible()
    await retry.click()
    await expect(retry).toHaveCount(0)
    expect(requests).toHaveLength(2);expect(requests[0]).toBe(requests[1])
    await page.unroute('**/api/purchase')
    expect((await state(page)).profile.crystals).toBe(7)
    await buy(page,{kind:'color',code:'joe',color_code:'scarlet',expected_price_crystal:1})
    expect((await state(page)).profile.crystals).toBe(7)
    for(const [hero,code] of [['R2-D3','azure'],['Зомби','violet']] as const){
      await colors(page,hero);await paint(page,code)
      await page.screenshot({path:info.outputPath(`color-${code}-desktop.png`)})
    }
    await colors(page);await paint(page,'default');await paint(page,'violet')
    expect((await state(page)).profile.crystals).toBe(3)
    for (const [width,height] of [[390,844],[320,800],[844,390]]) {
      await page.setViewportSize({width,height})
      expect(await page.getByRole('dialog').evaluate(el=>el.scrollWidth<=el.clientWidth+1)).toBe(true)
      const close=page.getByRole('button',{name:'Закрыть окно',exact:true})
      const bounds=(await close.boundingBox())!
      expect(bounds.width).toBeGreaterThanOrEqual(44);expect(bounds.height).toBeGreaterThanOrEqual(44)
      await page.screenshot({path:info.outputPath(`color-${width}.png`)})
    }
    await page.setViewportSize({width:1280,height:900});await closePanels(page)
    await groupRoom([page,peer]);await page.getByRole('button',{name:'Готов',exact:true}).click()
    // A later profile change must not repaint the already frozen loadout.
    await buy(page,{kind:'color',code:'joe',color_code:'scarlet',expected_price_crystal:1})
    await peer.getByRole('button',{name:'Готов',exact:true}).click();await battle(page,2)
    const own=page.locator('.hero').filter({hasText:'EconomyColors'})
    await expect(own.locator('[data-color-code]')).toHaveAttribute('data-color-code', 'violet')
    await expect(own).toHaveAttribute('data-character','joe')
    const latest=await state(page)
    expect(latest.profile.character_colors.find((v:{character_code:string})=>v.character_code==='joe').color_code).toBe('scarlet')
    await confirmForfeit(peer)
    await expect(page.getByRole('region', { name: 'Итоги матча', exact: true })).toBeVisible({ timeout: 15_000 })
    const match = (await state(page)).last_result.match_id
    const result = await roomAPI(page, `/api/results/${match}`)
    expect(result.status).toBe(200)
    expect(result.body.participants.find((value: { own: boolean }) => value.own)).toMatchObject({ character_code: 'joe', color_code: 'violet' })
    await page.reload();expect((await state(page)).profile.character_colors).toEqual(expect.arrayContaining([
      {character_code:'joe',color_code:'scarlet'},{character_code:'r2-d3',color_code:'azure'},{character_code:'zombie',color_code:'violet'},
    ]))
  } finally {await context.close()}
})

test('economy: actual quick results cross 99 to 100 to 101 once and preserve rewards after spectator exit', async ({ browser, baseURL }, info) => {
  test.setTimeout(190_000)
  const context=await browser.newContext({baseURL})
  try {
    const names=['EconomyHundred','EconomySecond','EconomyThird','EconomyWinner']
    const pages=await Promise.all(names.map(()=>context.newPage()))
    const observations=pages.map(observe)
    for(let i=0;i<pages.length;i++){
      await login(pages[i],names[i]);fundTestProfile(names[i],{gold:25})
      await buy(pages[i],{kind:'item',code:'dynamite',expected_price_gold:25})
      await equipShopItem(pages[i], 'dynamite')
      await closePanels(pages[i])
    }
    // Prior completed history is a fixture; the 100th and 101st are real games.
    economySQL(`WITH changed AS (UPDATE profiles SET quick_matches_completed=99,version=version+1 WHERE nickname_display='EconomyHundred' RETURNING id) SELECT to_json(count(*)) FROM changed`,true)
    const start = async (first: boolean) => {
      await Promise.all(pages.map(async page => {
        await closePanels(page)
        const menu = page.getByRole('region', { name: 'Итоги матча', exact: true }).getByRole('button', { name: 'В меню', exact: true })
        if (await menu.isVisible()) await menu.click()
        await page.getByRole('button', { name: 'Быстрая игра · 3 энергии', exact: true }).click()
        if (first) await page.getByRole('button', { name: 'Понятно, играть', exact: true }).click()
      }))
      await Promise.all(pages.map(page => battle(page, 4)))
      expect(observations[3]()?.players.map(player => player.name).sort()).toEqual([...names].sort())
    }
    const dynamite = async (page: Page) => {
      await expect(page.locator('.battle-item')).toContainText('1/1')
      await page.getByRole('button', { name: 'Применить предмет', exact: true }).click()
    }
    await start(true)
    await expect.poll(()=>observations[3]()?.at_us??0,{timeout:45000}).toBeGreaterThanOrEqual(40_000_000)
    await dynamite(pages[0])
    await expect(pages[0].locator('.hero').filter({hasText:names[0]})).toHaveClass(/hero-dead/,{timeout:6000})
    await pages[0].getByRole('button', { name: 'В меню', exact: true }).click()
    await expect(pages[0].locator('.quick-home')).toBeVisible()
    await expect.poll(()=>observations[3]()?.at_us??0,{timeout:35000}).toBeGreaterThanOrEqual(70_000_000)
    await Promise.all([dynamite(pages[1]),dynamite(pages[2])])
    await expect(pages[3].getByRole('region',{name:'Итоги матча'})).toBeVisible({timeout:15000})
    await expect.poll(async()=>(await state(pages[0])).profile.quick_matches_completed).toBe(100)
    const hundred=await state(pages[0]);expect(hundred.profile).toMatchObject({gold:2,crystals:1,quick_match_crystal_awarded:true})
    expect(hundred.last_result).toMatchObject({gold_survival:2,milestone_crystals:1})
    expect(hundred.last_result.alive_combat_us).toBeGreaterThanOrEqual(40_000_000)
    expect(hundred.last_result.alive_combat_us).toBeLessThan(60_000_000)
    expect(hundred.last_result.survival_carry_us_before).toBe(0)
    expect(hundred.last_result.survival_carry_us_after).toBe(hundred.last_result.alive_combat_us % 20_000_000)
    expect((await state(pages[3])).last_result.gold_survival).toBeGreaterThanOrEqual(3)
    await colors(pages[0]);await paint(pages[0],'scarlet')
    await pageSnapshot(pages[0],info.outputPath('earned-first-color.png'))
    await start(false)
    await expect.poll(() => observations[0]()?.at_us ?? 0).toBeGreaterThanOrEqual(3_100_000)
    await Promise.all(pages.slice(1).map(dynamite))
    await expect(pages[0].getByRole('region',{name:'Итоги матча'})).toBeVisible({timeout:15000})
    const after=await state(pages[0]);expect(after.profile).toMatchObject({quick_matches_completed:101,crystals:0,quick_match_crystal_awarded:true})
    expect(after.last_result.milestone_crystals).toBe(0)
    expect(after.last_result.survival_carry_us_before).toBe(hundred.last_result.survival_carry_us_after)
    const accumulated = after.last_result.survival_carry_us_before + after.last_result.alive_combat_us
    expect(after.last_result.gold_survival).toBe(Math.floor(accumulated / 20_000_000))
    expect(after.last_result.survival_carry_us_after).toBe(accumulated % 20_000_000)
    await expect(pages[0].getByRole('region', { name: 'Итоги матча', exact: true })).not.toContainText('+1 кристалл')
    await pages[0].reload();expect((await state(pages[0])).profile.crystals).toBe(0)
    const milestone= economySQL<number>(`SELECT to_json(count(*)) FROM wallet_entries e JOIN profiles p ON p.id=e.profile_id WHERE p.nickname_display=${sqlLiteral(names[0])} AND e.currency='crystal' AND e.delta>0`)
    expect(milestone).toBe(1)
    await info.attach('quick-milestone-proof',{contentType:'application/json',body:JSON.stringify({seededPriorMatches:99,hundred:hundred.last_result,hundredProfile:hundred.profile,next:after.last_result,nextProfile:after.profile})})
  } finally {await context.close()}
})

test('economy: saved time crosses a gold boundary and the current reward survives reload', async ({ browser, baseURL }, info) => {
  test.setTimeout(90_000)
  const context = await browser.newContext({ baseURL })
  try {
    const page = await context.newPage(), peer = await context.newPage()
    const observed = observe(page)
    await login(page, 'EconomyCarry'); await login(peer, 'EconomyCarryPeer')
    // Saved previous eligible time is a fixture; this private match and payout are real.
    economySQL(`WITH changed AS (UPDATE profiles SET survival_carry_us=19000000,version=version+1 WHERE nickname_display='EconomyCarry' RETURNING id) SELECT to_json(count(*)) FROM changed`, true)
    await groupRoom([page, peer])
    await page.getByRole('button', { name: 'Готов', exact: true }).click()
    await peer.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(page, 2)
    await expect.poll(() => observed()?.at_us ?? 0).toBeGreaterThanOrEqual(2_000_000)
    await confirmForfeit(peer)
    await expect(page.getByRole('region', { name: 'Итоги матча' })).toBeVisible()
    const result = (await state(page)).last_result
    expect(result.survival_carry_us_before).toBe(19_000_000)
    expect(result.alive_combat_us).toBeGreaterThanOrEqual(2_000_000)
    expect(result.alive_combat_us).toBeLessThan(20_000_000)
    expect(result.gold_survival).toBe(1)
    expect(result.survival_carry_us_after).toBe(result.alive_combat_us - 1_000_000)
    const screen = page.getByRole('region', { name: 'Итоги матча', exact: true })
    await expect(screen.locator('.quick-result-awards span').filter({ hasText: 'золота' }).locator('b')).toHaveText('+1')
    const details = await roomAPI(page, `/api/results/${result.match_id}`)
    expect(details.status).toBe(200)
    expect(details.body).toMatchObject({ gold_survival: 1, survival_carry_us_before: 19_000_000, survival_carry_us_after: result.survival_carry_us_after })
    await page.reload()
    await expect(screen.locator('.quick-result-awards span').filter({ hasText: 'золота' }).locator('b')).toHaveText('+1')
    expect(await roomAPI(page, `/api/results/${result.match_id}`)).toEqual(details)
    await info.attach('carry-result', { contentType: 'application/json', body: JSON.stringify(result) })
  } finally { await context.close() }
})

async function pageSnapshot(page:Page,path:string){await page.screenshot({path,fullPage:true})}
