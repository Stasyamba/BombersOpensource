import { createHash, randomUUID } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { expect, test, type Locator, type Page } from '@playwright/test'
import { login } from './ui-helpers'
import { economySQL, fundTestProfile, sqlLiteral } from './economy-fixtures'
import { battle, createRoom, joinRoom, roomAPI, roomState, confirmForfeit } from './rooms-helpers'
import type { Snapshot } from '../../src/network/playableTransport'

const manifest = JSON.parse(readFileSync(new URL('../../public/generated/art/hd-v1/manifest.json', import.meta.url), 'utf8')) as { assets: { id: string; sha256: string }[] }

const castle = (page: Page) => page.locator('[data-location-code="castle"]')
const quickPlay = (page: Page) => page.getByRole('button', { name: 'Быстрая игра · 3 энергии', exact: true })
const selectedLocation = (page: Page) => page.locator('.quick-location-card[aria-pressed="true"]')

async function selectCastle(page: Page) {
  await expect(castle(page)).not.toHaveAttribute('aria-disabled', 'true')
  await castle(page).click()
  await expect(selectedLocation(page)).toHaveAttribute('data-location-code', 'castle')
}

async function beginFirstQuick(page: Page) {
  await quickPlay(page).click()
  await page.getByRole('button', { name: 'Понятно, играть', exact: true }).click()
}

async function expectCastleTexture(page: Page, target: Locator, assetID: string, legacyPath: string) {
  const asset = manifest.assets.find(value => value.id === assetID)
  if (!asset) throw new Error(`Missing artwork ${assetID}`)
  const hd = await page.locator('.arena').getAttribute('data-art-mode') === 'hd'
  const expected = hd ? asset.sha256 : createHash('sha256')
    .update(readFileSync(new URL(`../../public${legacyPath}`, import.meta.url))).digest('hex')
  await expect(target).toBeVisible()
  await expect.poll(() => target.evaluate(async element => {
    const source = /^url\("(.*)"\)$/.exec(getComputedStyle(element).backgroundImage)?.[1]
    if (!source) return null
    const data = await (await fetch(source)).arrayBuffer()
    const digest = await crypto.subtle.digest('SHA-256', data)
    return Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, '0')).join('')
  })).toBe(expected)
}

async function unlockCastle(page: Page, nickname: string) {
  const catalog = await roomAPI(page, '/api/catalog')
  const level = catalog.body.levels.find((value: { number: number }) => value.number === 4)
  expect(Number.isSafeInteger(level.required_xp)).toBe(true)
  expect(economySQL<number>(`WITH changed AS (UPDATE profiles SET level=4,experience=${level.required_xp},version=version+1 WHERE nickname_display=${sqlLiteral(nickname)} RETURNING id) SELECT to_json(count(*)) FROM changed`, true)).toBe(1)
  await page.reload()
  await expect(castle(page)).toContainText('Подземелья замка')
  await expect(castle(page)).not.toHaveAttribute('aria-disabled', 'true')
}

async function unlockCastleBotPool(page: Page) {
  const catalog = await roomAPI(page, '/api/catalog')
  const requiredXP = catalog.body.levels.find((level: { number: number }) => level.number === 4).required_xp
  // Only the disposable smoke DB is progressed; runtime never grants levels to bots.
  expect(economySQL<number>(`WITH changed AS (UPDATE profiles SET level=4,experience=${requiredXP},version=version+1 WHERE is_bot RETURNING id) SELECT to_json(count(*)) FROM changed`, true)).toBeGreaterThanOrEqual(3)
}

test('castle: level four gate is visible and enforced for direct requests', async ({ page }, info) => {
  await login(page, 'CastleLocked')
  const gate = castle(page)
  await page.getByRole('button', { name: 'Следующая локация', exact: true }).click()
  await expect(gate).toHaveAttribute('data-browsed', 'true')
  await expect(gate).toHaveAccessibleName(/с 4-го уровня/)
  await expect(gate).toHaveAttribute('aria-disabled', 'true')
  await gate.focus()
  await page.keyboard.press('Enter')
  await expect(selectedLocation(page)).toHaveAttribute('data-location-code', 'fields')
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
      await selectCastle(first)
      await selectCastle(second)
      const id = await createRoom(first, `Замок ${number}`)
      expect((await roomState(first)).room?.location_code).toBe('castle')
      expect((await roomAPI(first, '/api/arena', { arena_code: `castle-${number}` })).status).toBe(200)
      expect((await roomAPI(first, '/api/arena', { arena_code: 'fields-1' })).status).toBeGreaterThanOrEqual(400)
      expect((await roomState(first)).arena_code).toBe(`castle-${number}`)
      await joinRoom(second, id)
      await first.getByRole('button', { name: 'Готов', exact: true }).click()
      await second.getByRole('button', { name: 'Готов', exact: true }).click()
      await battle(first, 2)
      await expect.poll(() => latest?.arena_code).toBe(`castle-${number}`)
      await expect(first.locator('.arena')).toHaveClass(/arena-castle/)
      await expectCastleTexture(first, first.locator('.arena'), 'world.castle.ground', '/castle/background.jpg')
      await expectCastleTexture(first, first.locator('.tile-crate').first(), 'world.castle.crate', '/castle/box1.png')
      await expectCastleTexture(first, first.locator('.tile-hard_wall').first(), 'world.castle.wall', '/castle/wall1.png')
      await expect(first.locator('.hero', { hasText: firstName }).locator('[data-color-code]')).toHaveAttribute('data-color-code', 'azure')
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
      await confirmForfeit(first)
      const result = second.getByRole('region', { name: 'Итоги матча', exact: true })
      await expect(result).toBeVisible({ timeout: 15_000 })
      expect((await roomState(second)).last_result?.match_id).toBe(matchID)
      const durable = await roomAPI(second, `/api/results/${matchID}`)
      expect(durable.status).toBe(200)
      expect(durable.body).toMatchObject({ match_id: matchID, arena_code: `castle-${number}`, place_from: 1 })
      await second.reload()
      await expect(result).toBeVisible()
      expect(await roomAPI(second, `/api/results/${matchID}`)).toEqual(durable)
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
  await selectCastle(page)
  const quickRequest = page.waitForRequest(request => request.url().endsWith('/api/rooms/quick') && request.method() === 'POST')
  await beginFirstQuick(page)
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
  if (latest!.players.find(player => player.name === nickname)?.alive) await confirmForfeit(page)
  else await page.getByRole('button', { name: 'В меню', exact: true }).click()
})

test('castle: selected quick location survives cancel, reload and uncertain retry', async ({ page }) => {
  await login(page, 'CastleQuickRetry'); await unlockCastle(page, 'CastleQuickRetry')
  await unlockCastleBotPool(page)
  await selectCastle(page)
  let first: { search_id: string; location_code: string } | undefined
  await page.route('**/api/rooms/quick', route => {
    first = route.request().postDataJSON() as typeof first
    return route.abort('connectionreset')
  }, { times: 1 })
  await beginFirstQuick(page)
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
  await expect(selectedLocation(page)).toHaveAttribute('data-location-code', 'castle')
  await page.locator('[data-location-code=fields]').click()
  await expect(selectedLocation(page)).toHaveAttribute('data-location-code', 'fields')
  const fieldsRequest = page.waitForRequest(request => request.url().endsWith('/api/rooms/quick') && request.method() === 'POST')
  await quickPlay(page).click()
  expect((await fieldsRequest).postDataJSON()).toMatchObject({ location_code: 'fields' })
  await dialog.getByRole('button', { name: 'Отменить поиск' }).click()
  await expect(dialog).toHaveCount(0)
  await selectCastle(page)
  await page.reload()
  await expect(selectedLocation(page)).toHaveAttribute('data-location-code', 'castle')
  const next = page.waitForRequest(request => request.url().endsWith('/api/rooms/quick') && request.method() === 'POST')
  await quickPlay(page).click()
  const nextBody = (await next).postDataJSON() as { search_id: string; location_code: string }
  expect(nextBody.location_code).toBe('castle')
  expect(nextBody.search_id).not.toBe(first?.search_id)
  await dialog.getByRole('button', { name: 'Отменить поиск' }).click()
})

test('castle: a new search after a Fields result uses Castle even without location storage', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL })
  try {
    const pages = await Promise.all(Array.from({ length: 4 }, () => context.newPage()))
    const [first, ...others] = pages
    for (let index = 0; index < pages.length; index++) {
      await login(pages[index], `CastleReplay${index}`)
      await unlockCastle(pages[index], `CastleReplay${index}`)
    }
    const fieldsRequest = first.waitForRequest(request => request.url().endsWith('/api/rooms/quick') && request.method() === 'POST')
    await Promise.all(pages.map(beginFirstQuick))
    const fieldsBody = (await fieldsRequest).postDataJSON()
    expect(fieldsBody).toMatchObject({ location_code: 'fields' })
    await expect(first.locator('.game')).toHaveAttribute('data-phase', 'playing', { timeout: 20_000 })
    await expect(first.locator('.hero')).toHaveCount(4)
    for (const page of others) await confirmForfeit(page)
    const result = first.getByRole('region', { name: 'Итоги матча', exact: true })
    await expect(result).toBeVisible({ timeout: 15_000 })
    const old = (await roomState(first)).last_result
    expect(old?.match_id).toBeTruthy()
    await first.getByRole('button', { name: 'В меню', exact: true }).click()
    await expect(result).toHaveCount(0)
    await first.evaluate(() => {
      const get = Storage.prototype.getItem, set = Storage.prototype.setItem
      Storage.prototype.getItem = function (name) { if (name.startsWith('bombers-selected-location:')) throw new Error('storage unavailable'); return get.call(this, name) }
      Storage.prototype.setItem = function (name, value) { if (name.startsWith('bombers-selected-location:')) throw new Error('storage unavailable'); return set.call(this, name, value) }
    })
    await selectCastle(first)
    await unlockCastleBotPool(first)
    const [request] = await Promise.all([
      first.waitForRequest(request => request.url().endsWith('/api/rooms/quick') && request.method() === 'POST'),
      quickPlay(first).click(),
    ])
    expect(request.postDataJSON()).toMatchObject({ location_code: 'castle' })
    expect(request.postDataJSON().search_id).not.toBe(fieldsBody.search_id)
    await expect.poll(async () => (await roomState(first)).room?.location_code).toBe('castle')
    await expect(result).toHaveCount(0)
    expect((await roomAPI(first, `/api/results/${old!.match_id}`)).status).toBe(200)
    await first.getByRole('dialog', { name: 'Поиск игры' }).getByRole('button', { name: 'Отменить поиск' }).click()
  } finally { await context.close() }
})
