import { randomUUID } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import { economySQL, fundTestProfile, sqlLiteral } from './economy-fixtures'
import { battle, closePanels, createRoom, joinRoom, openGear, roomAPI, roomState } from './rooms-helpers'
import type { Snapshot } from '../../src/network/playableTransport'

async function login(page: Page, nickname: string) {
  await page.goto('/')
  await page.getByLabel('Имя игрока', { exact: true }).fill(nickname)
  await page.getByRole('button', { name: 'Войти', exact: true }).click()
  await expect(page.locator('.profile')).toContainText(nickname)
}

async function unlockCastle(page: Page, nickname: string) {
  const catalog = await roomAPI(page, '/api/catalog')
  const level = catalog.body.levels.find((value: { number: number }) => value.number === 4)
  expect(Number.isSafeInteger(level.required_xp)).toBe(true)
  expect(economySQL<number>(`WITH changed AS (UPDATE profiles SET level=4,experience=${level.required_xp},version=version+1 WHERE nickname_display=${sqlLiteral(nickname)} RETURNING id) SELECT to_json(count(*)) FROM changed`, true)).toBe(1)
  await page.reload()
  await expect(page.getByRole('button', { name: 'Подземелья замка — список комнат', exact: true })).toBeEnabled()
}

async function unlockCastleBotPool(page: Page) {
  const catalog = await roomAPI(page, '/api/catalog')
  const requiredXP = catalog.body.levels.find((level: { number: number }) => level.number === 4).required_xp
  // Only the disposable smoke DB is progressed; runtime never grants levels to bots.
  expect(economySQL<number>(`WITH changed AS (UPDATE profiles SET level=4,experience=${requiredXP},version=version+1 WHERE is_bot RETURNING id) SELECT to_json(count(*)) FROM changed`, true)).toBeGreaterThanOrEqual(3)
}

test('castle: level four gate is visible and enforced for direct requests', async ({ page }, info) => {
  await login(page, 'CastleLocked')
  const gate = page.getByRole('button', { name: 'Подземелья замка — с 4-го уровня', exact: true })
  await expect(gate).toBeDisabled()
  const before = await roomState(page)
  expect((await roomAPI(page, '/api/rooms/create', { location_code: 'castle', capacity: 4 })).status).toBe(403)
  expect((await roomAPI(page, '/api/rooms/quick', { location_code: 'castle', search_id: randomUUID() })).status).toBe(403)
  expect((await roomState(page)).profile.energy).toBe(before.profile.energy)
  expect((await roomState(page)).room).toBeNull()
  await page.screenshot({ path: info.outputPath('castle-locked-desktop.png'), fullPage: true })
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath('castle-locked-phone.png'), fullPage: true })
  await unlockCastle(page, 'CastleLocked')
})

for (const number of [1, 2]) {
  test(`castle-${number}: room selection, original textures, combat, reload and durable result`, async ({ browser, baseURL }, info) => {
    const context = await browser.newContext({ baseURL, deviceScaleFactor: 2 })
    try {
      const first = await context.newPage(), second = await context.newPage()
      const firstName = `Castle${number}Alpha`, secondName = `Castle${number}Bravo`
      const errors: string[] = []
      let latest: Snapshot | undefined
      for (const page of [first, second]) page.on('pageerror', error => errors.push(error.message))
      first.on('websocket', socket => socket.on('framereceived', event => {
        const message = JSON.parse(event.payload.toString())
        if (message.type === 'snapshot') latest = message
      }))
      await login(first, firstName); await unlockCastle(first, firstName)
      await login(second, secondName); await unlockCastle(second, secondName)
      fundTestProfile(firstName, { crystals: 1 })
      expect((await roomAPI(first, '/api/purchase', { operation_id: randomUUID(), kind: 'color', code: 'joe', color_code: 'azure', expected_price_crystal: 1 })).status).toBe(200)
      expect((await roomAPI(second, '/api/character', { operation_id: randomUUID(), character_code: 'r2-d3' })).status).toBe(200)
      await first.getByRole('button', { name: 'Подземелья замка — список комнат', exact: true }).click()
      await expect(first.getByLabel('Локация', { exact: true })).toHaveValue('castle')
      const id = await createRoom(first, `Замок ${number}`)
      await openGear(first)
      await expect(first.locator('.arena-options button')).toHaveCount(2)
      const choice = first.locator('.arena-options button').filter({ hasText: `Подземелья замка ${number}` })
      await choice.click()
      await expect(choice).toHaveAttribute('aria-pressed', 'true')
      const rejected = await roomAPI(first, '/api/arena', { arena_code: 'fields-1' })
      expect(rejected.status).toBeGreaterThanOrEqual(400)
      expect((await roomState(first)).arena_code).toBe(`castle-${number}`)
      await closePanels(first)
      await second.getByRole('button', { name: 'Подземелья замка — список комнат', exact: true }).click()
      await joinRoom(second, id)
      await first.getByRole('button', { name: 'Готов', exact: true }).click()
      await second.getByRole('button', { name: 'Готов', exact: true }).click()
      await battle(first, 2)
      await expect.poll(() => latest?.arena_code).toBe(`castle-${number}`)
      await expect(first.locator('.arena')).toHaveClass(/arena-castle/)
      await expect(first.locator('.arena')).toHaveCSS('background-image', /\/castle\/background.jpg/)
      await expect(first.locator('.tile-crate').first()).toHaveCSS('background-image', /\/castle\/box1.png/)
      await expect(first.locator('.tile-hard_wall').first()).toHaveCSS('background-image', /\/castle\/wall1.png/)
      await expect(first.locator('.hero', { hasText: firstName }).locator('.hero-body')).toHaveAttribute('data-color-code', 'azure')
      await expect(first.locator('.hero[data-character="r2-d3"]')).toBeVisible()
      await first.screenshot({ path: info.outputPath(`castle-${number}-battle-retina.png`), fullPage: true })
      const matchID = latest!.match_id
      await first.reload(); await battle(first, 2)
      await expect.poll(() => latest?.match_id).toBe(matchID)
      await expect(first.locator('.arena')).toHaveClass(/arena-castle/)
      await first.bringToFront()
      const startX = latest!.players.find(player => player.name === firstName)!.x
      const direction = startX > 8 ? 'ArrowLeft' : 'ArrowRight'
      await first.keyboard.down(direction); await first.waitForTimeout(300); await first.keyboard.up(direction)
      await expect.poll(() => Math.abs((latest?.players.find(player => player.name === firstName)?.x ?? startX) - startX)).toBeGreaterThan(.25)
      await first.keyboard.press('Space')
      await expect(first.locator('.fire').first()).toBeVisible({ timeout: 5000 })
      await first.screenshot({ path: info.outputPath(`castle-${number}-explosion.png`), fullPage: true })
      await first.setViewportSize({ width: 390, height: 844 })
      expect(await first.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
      await first.screenshot({ path: info.outputPath(`castle-${number}-phone.png`), fullPage: true })
      first.once('dialog', dialog => void dialog.accept())
      await first.locator('.game-leave').click()
      await expect(second.getByRole('region', { name: 'Итоги матча' })).toBeVisible({ timeout: 10000 })
      await expect(second.locator('.results-heading .kicker')).toContainText(`Подземелья замка ${number}`)
      expect((await roomState(second)).last_result?.match_id).toBe(matchID)
      await second.reload()
      await expect(second.locator('.results-heading .kicker')).toContainText(`Подземелья замка ${number}`)
      expect(errors).toEqual([])
    } finally { await context.close() }
  })
}

test('castle: eligible persistent bots connect through the external service and play', async ({ page }, info) => {
  const nickname = 'CastleBots'
  const origins = new Map<string, { x: number; y: number }>()
  const moved = new Set<string>(), bombOwners = new Set<string>()
  let latest: Snapshot | undefined
  page.on('websocket', socket => socket.on('framereceived', event => {
    const frame = JSON.parse(event.payload.toString()) as Snapshot
    if (frame.type !== 'snapshot') return
    latest = frame
    for (const player of frame.players) {
      const origin = origins.get(player.name)
      if (!origin) origins.set(player.name, { x: player.x, y: player.y })
      else if (Math.abs(player.x - origin.x) + Math.abs(player.y - origin.y) > .5) moved.add(player.name)
    }
    for (const bomb of frame.bombs) bombOwners.add(bomb.owner)
  }))
  await login(page, nickname); await unlockCastle(page, nickname)
  await unlockCastleBotPool(page)
  await page.getByRole('button', { name: 'Подземелья замка — список комнат', exact: true }).click()
  await expect(page.getByLabel('Локация', { exact: true })).toHaveValue('castle')
  const quickRequest = page.waitForRequest(request => request.url().endsWith('/api/rooms/quick') && request.method() === 'POST')
  await page.getByRole('button', { name: 'Быстрая игра', exact: true }).click()
  expect((await quickRequest).postDataJSON()).toMatchObject({ location_code: 'castle' })
  await expect.poll(async () => (await roomState(page)).room?.location_code).toBe('castle')
  await expect(page.locator('.game')).toHaveAttribute('data-phase', 'playing', { timeout: 30000 })
  await expect(page.locator('.hero')).toHaveCount(4)
  expect(latest!.arena_code).toMatch(/^castle-[12]$/)
  expect(latest!.players.every(player => (player.level ?? 0) >= 4)).toBe(true)
  await expect.poll(() => [...moved].filter(name => name !== nickname).length, { timeout: 15000 }).toBe(3)
  await expect.poll(() => [...bombOwners].filter(name => name !== nickname).length, { timeout: 30000 }).toBeGreaterThan(0)
  await expect(page.locator('.arena')).toHaveClass(/arena-castle/)
  await info.attach('castle-external-bots', { contentType: 'application/json', body: JSON.stringify({
    arena: latest!.arena_code, levels: latest!.players.map(player => player.level), moving_bots: [...moved].filter(name => name !== nickname).length,
    bomb_owners: [...bombOwners].length,
  }) })
  await page.screenshot({ path: info.outputPath('castle-external-bots.png'), fullPage: true })
  if (latest!.players.find(player => player.name === nickname)?.alive) page.once('dialog', dialog => void dialog.accept())
  await page.locator('.game-leave').click()
})

test('castle: selected quick location survives cancel, reload and uncertain retry', async ({ page }) => {
  await login(page, 'CastleQuickRetry'); await unlockCastle(page, 'CastleQuickRetry')
  await unlockCastleBotPool(page)
  await page.getByRole('button', { name: 'Подземелья замка — список комнат', exact: true }).click()
  await expect(page.getByLabel('Локация', { exact: true })).toHaveValue('castle')
  let first: { search_id: string; location_code: string } | undefined
  await page.route('**/api/rooms/quick', route => {
    first = route.request().postDataJSON() as typeof first
    return route.abort('connectionreset')
  }, { times: 1 })
  await page.getByRole('button', { name: 'Быстрая игра', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Поиск игры', exact: true })
  await expect(dialog.getByRole('button', { name: 'Проверить поиск' })).toBeVisible()
  expect(first?.location_code).toBe('castle')
  await page.reload()
  await expect(dialog.getByRole('button', { name: 'Проверить поиск' })).toBeVisible()
  const retry = page.waitForRequest(request => request.url().endsWith('/api/rooms/quick') && request.method() === 'POST')
  await dialog.getByRole('button', { name: 'Проверить поиск' }).click()
  expect((await retry).postDataJSON()).toEqual(first)
  await expect.poll(async () => (await roomState(page)).room?.location_code).toBe('castle')
  await dialog.getByRole('button', { name: 'Отменить поиск' }).click()
  await expect(dialog).toHaveCount(0)
  await page.getByRole('button', { name: 'Комнаты', exact: true }).click()
  await expect(page.getByLabel('Локация', { exact: true })).toHaveValue('castle')
  await page.getByLabel('Локация', { exact: true }).selectOption('fields')
  const fieldsRequest = page.waitForRequest(request => request.url().endsWith('/api/rooms/quick') && request.method() === 'POST')
  await page.getByRole('button', { name: 'Быстрая игра', exact: true }).click()
  expect((await fieldsRequest).postDataJSON()).toMatchObject({ location_code: 'fields' })
  await dialog.getByRole('button', { name: 'Отменить поиск' }).click()
  await expect(dialog).toHaveCount(0)
  await page.getByLabel('Локация', { exact: true }).selectOption('castle')
  await page.reload()
  await page.getByRole('button', { name: 'Комнаты', exact: true }).click()
  await expect(page.getByLabel('Локация', { exact: true })).toHaveValue('castle')
  const next = page.waitForRequest(request => request.url().endsWith('/api/rooms/quick') && request.method() === 'POST')
  await page.getByRole('button', { name: 'Быстрая игра', exact: true }).click()
  const nextBody = (await next).postDataJSON() as { search_id: string; location_code: string }
  expect(nextBody.location_code).toBe('castle')
  expect(nextBody.search_id).not.toBe(first?.search_id)
  await dialog.getByRole('button', { name: 'Отменить поиск' }).click()
})

test('castle: replay of an old Fields result uses the newly selected Castle even without location storage', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL })
  try {
    const pages = await Promise.all(Array.from({ length: 4 }, () => context.newPage()))
    const [first, ...others] = pages
    for (let index = 0; index < pages.length; index++) {
      await login(pages[index], `CastleReplay${index}`)
      await unlockCastle(pages[index], `CastleReplay${index}`)
    }
    const fieldsRequest = first.waitForRequest(request => request.url().endsWith('/api/rooms/quick') && request.method() === 'POST')
    await first.getByRole('button', { name: 'Быстрая игра', exact: true }).click()
    expect((await fieldsRequest).postDataJSON()).toMatchObject({ location_code: 'fields' })
    for (const page of others) await page.getByRole('button', { name: 'Быстрая игра', exact: true }).click()
    await expect(first.locator('.game')).toHaveAttribute('data-phase', 'playing', { timeout: 20_000 })
    await expect(first.locator('.hero')).toHaveCount(4)
    for (const page of others) {
      page.once('dialog', dialog => void dialog.accept())
      await page.locator('.game-leave').click()
    }
    await expect(first.getByRole('region', { name: 'Итоги матча' })).toBeVisible({ timeout: 10_000 })
    await first.getByRole('button', { name: 'Закрыть итоги' }).click()
    await first.getByRole('button', { name: 'Комнаты', exact: true }).click()
    await first.evaluate(() => {
      const get = Storage.prototype.getItem, set = Storage.prototype.setItem
      Storage.prototype.getItem = function (name) { if (name.startsWith('bombers-selected-location:')) throw new Error('storage unavailable'); return get.call(this, name) }
      Storage.prototype.setItem = function (name, value) { if (name.startsWith('bombers-selected-location:')) throw new Error('storage unavailable'); return set.call(this, name, value) }
    })
    await first.getByLabel('Локация', { exact: true }).selectOption('castle')
    await expect(first.getByLabel('Локация', { exact: true })).toHaveValue('castle')
    await unlockCastleBotPool(first)
    await first.getByRole('button', { name: 'Все итоги матча' }).click()
    await expect(first.getByRole('region', { name: 'Итоги матча' })).toBeVisible()
    const replayRequest = first.waitForRequest(request => request.url().endsWith('/api/rooms/quick') && request.method() === 'POST')
    await first.getByRole('button', { name: 'Быстрая игра · 3 энергии' }).click()
    expect((await replayRequest).postDataJSON()).toMatchObject({ location_code: 'castle' })
    await expect.poll(async () => (await roomState(first)).room?.location_code).toBe('castle')
    await first.getByRole('dialog', { name: 'Поиск игры' }).getByRole('button', { name: 'Отменить поиск' }).click()
  } finally { await context.close() }
})
