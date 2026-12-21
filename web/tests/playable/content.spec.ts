import { expect, test, type Locator, type Page } from '@playwright/test'
import { randomUUID } from 'node:crypto'
import { expectBattleArtwork } from './artwork-helpers'
import { fundTestProfile } from './economy-fixtures'
import { battle, closePanels, createRoom, equipShopItem, groupRoom, joinRoom, openGear, openShop, roomAPI, selectShopItem } from './rooms-helpers'
import { login } from './ui-helpers'
import type { Snapshot } from '../../src/network/playableTransport'

const shopStepOptions = { timeout: 12_000, box: true }

const purchaseURL = (response: import('@playwright/test').Response) => response.url().endsWith('/api/purchase') && response.request().method() === 'POST'

async function buy(page: Page, button: Locator) {
  const [response] = await Promise.all([page.waitForResponse(purchaseURL), button.click()])
  expect(response.status()).toBe(200)
  await expect(page.locator('.shop-operation')).toContainText('Сохранено.')
}

async function state(page: Page) {
  const response = await roomAPI(page, '/api/state')
  expect(response.status).toBe(200)
  return response.body
}

const movementKeys = [
  { key: 'ArrowRight', direction: 'right', dx: 1, dy: 0 },
  { key: 'ArrowLeft', direction: 'left', dx: -1, dy: 0 },
  { key: 'ArrowDown', direction: 'down', dx: 0, dy: 1 },
  { key: 'ArrowUp', direction: 'up', dx: 0, dy: -1 },
] as const

function openNeighbor(frame: Pick<Snapshot, 'tiles' | 'bombs'>, x: number, y: number) {
  return movementKeys.find(({ dx, dy }) => {
    const targetX = x + dx, targetY = y + dy
    const tile = frame.tiles.find(tile => tile.x === targetX && tile.y === targetY)
    return (tile?.kind === 'floor' || tile?.kind === 'visible_bonus')
      && !frame.bombs.some(bomb => bomb.x === targetX && bomb.y === targetY)
  })
}

function observe(page: Page) {
  let snapshot: Snapshot | undefined
  const sent: { type?: string; direction?: string; pressed?: boolean; cursor?: number; item?: string }[] = []
  page.on('websocket', socket => {
    socket.on('framereceived', ({ payload }) => {
      const frame = JSON.parse(payload.toString()) as Snapshot
      if (frame.type === 'snapshot') snapshot = frame
    })
    socket.on('framesent', ({ payload }) => sent.push(JSON.parse(payload.toString())))
  })
  return { latest: () => snapshot, sent }
}

test('content catalog: purchases, R2-D3, fields-2 and server-owned equipment', async ({ browser, baseURL }, info) => {
  const context = await browser.newContext({ baseURL, viewport: { width: 1280, height: 900 } })
  try {
    const names = ['ContentAlpha', 'ContentBravo', 'ContentCharlie', 'ContentDelta']
    const alpha = await context.newPage()
    const alphaObservation = observe(alpha)
    await login(alpha, names[0])
    fundTestProfile(names[0], { crystals: 100 })
    await openGear(alpha)
    await alpha.locator('.shop-exchange summary').click()
    const largeGold = alpha.locator('[data-offer="large-gold"] button')
    await buy(alpha, largeGold)
    await buy(alpha, largeGold)
    await expect(alpha.locator('.shop-balance')).toContainText('1200 золота')

    const allItems = ['dynamite', 'mine', 'smoke', 'chameleon', 'small-medkit', 'medium-medkit']
    for (const code of allItems) {
      await test.step(`Inspect and purchase ${code}`, async () => {
        await selectShopItem(alpha, code)
        await buy(alpha, alpha.locator(`[data-offer="${code}"]`).getByRole('button', { name: 'Купить', exact: true }))
      }, shopStepOptions)
      if (code === 'dynamite') await expect(alpha.locator('.shop-next-price')).toContainText('500 золота')
    }
    await test.step('Equip dynamite on Alpha', () => equipShopItem(alpha, 'dynamite'), shopStepOptions)
    await openShop(alpha, 'Герои')
    await alpha.getByRole('button', { name: /^R2-D3/ }).click()
    const [choice] = await Promise.all([
      alpha.waitForResponse(response => response.url().endsWith('/api/character') && response.request().method() === 'POST'),
      alpha.getByRole('button', { name: 'Выбрать героя', exact: true }).click(),
    ])
    expect(choice.status()).toBe(200)
    await expect(alpha.locator('.shop-hero-detail button')).toHaveText('Выбран')
    await closePanels(alpha)
    await expect(alpha.locator('[data-location-code="fields"]')).toHaveAttribute('aria-pressed', 'true')
    await expect(alpha.locator('.home-hero-summary')).toContainText('R2-D3')

    const peers = await Promise.all(names.slice(1).map(() => context.newPage()))
    const pages = [alpha, ...peers]
    const observations = [alphaObservation, ...peers.map(observe)]
    const effectItems = ['dynamite', 'mine', 'smoke', 'chameleon']
    await Promise.all(peers.map(async (page, offset) => {
      const nickname = names[offset + 1], code = effectItems[offset + 1], price = [40, 30, 75][offset]
      await login(page, nickname)
      fundTestProfile(nickname, { gold: price })
      expect((await roomAPI(page, '/api/purchase', { operation_id: randomUUID(), kind: 'item', code, expected_price_gold: price })).status).toBe(200)
      await test.step(`Equip ${code} on ${nickname}`, () => equipShopItem(page, code), shopStepOptions)
      await closePanels(page)
    }))
    await alpha.bringToFront()
    const roomID = await test.step('Open the friends screen and create the Fields room', async () => {
      await expect(alpha.getByRole('dialog')).toHaveCount(0)
      await expect(alpha.getByRole('button', { name: 'Играть с друзьями', exact: true })).toBeEnabled()
      return createRoom(alpha)
    })
    expect((await roomAPI(alpha, '/api/arena', { arena_code: 'fields-2' })).status).toBe(200)
    expect((await state(alpha)).room).toMatchObject({ id: roomID, location_code: 'fields', arena_code: 'fields-2', member_count: 1 })
    await test.step('Check the frozen loadout while Alpha is the only room member', async () => {
      await alpha.getByRole('button', { name: 'Готов', exact: true }).click()
      await expect(alpha.getByRole('button', { name: 'Готовность принята', exact: true })).toBeDisabled()
      await selectShopItem(alpha, 'small-medkit')
      await expect(alpha.locator('.shop-note')).toContainText('Новые покупки пригодятся в следующих матчах.')
      await expect(alpha.getByRole('button', { name: 'Взять в матч', exact: true })).toBeDisabled()
      expect((await roomAPI(alpha, '/api/arena', { arena_code: 'fields-1' })).status).toBe(409)
      expect(await state(alpha)).toMatchObject({ arena_code: 'fields-2', arena_locked: true, profile: { ready: true, selected_item_code: 'dynamite' } })
      await closePanels(alpha)
    }, shopStepOptions)
    for (const [offset, page] of peers.entries()) {
      await test.step(`Admit ${names[offset + 1]} to the selected arena`, async () => {
        await page.bringToFront()
        await expect(page.getByRole('dialog')).toHaveCount(0)
        await expect(page.getByRole('button', { name: 'Играть с друзьями', exact: true })).toBeEnabled()
        const [response] = await Promise.all([
          page.waitForResponse(response => response.url().endsWith('/api/rooms/join') && response.request().method() === 'POST', { timeout: 6_000 }),
          joinRoom(page, roomID),
        ])
        expect(response.status()).toBe(200)
        expect(response.request().postDataJSON().room_id).toBe(roomID)
        expect((await state(page)).arena_code).toBe('fields-2')
      }, shopStepOptions)
    }
    await Promise.all(pages.slice(1).map(page => page.getByRole('button', { name: 'Готов', exact: true }).click()))
    await Promise.all(pages.map(page => battle(page, 4)))
    const robot = alpha.locator('.hero[data-character="r2-d3"]')
    await expectBattleArtwork(alpha, robot.locator('.hero-sprite img').first(), 'hero.r2-d3.down.default', '/sprites/r2-d3-base-down.png')
    await expect.poll(() => observations[0].latest()?.arena_code).toBe('fields-2')
    await expect.poll(() => observations[0].latest()?.players.find(player => player.name === names[0])).toMatchObject({ character: 'r2-d3', health: 15, max_health: 15 })
    for (const [index, code] of effectItems.entries()) {
      const total = code === 'mine' ? 3 : 1
      await expect.poll(() => observations[index].latest()?.equipment).toMatchObject({ selected: code, items: [{ code, uses: total, total }] })
    }
    await alpha.bringToFront()
    await alpha.keyboard.press('z')
    expect(observations[0].sent.some(command => command.type === 'select_item')).toBe(false)
    await expect(alpha.locator('.battle-item')).toContainText('Динамит')
    await expect(alpha.locator('.classic-bag')).toHaveCount(0)

    const targets = [alpha.locator('.bomb[data-kind="dynamite"]').first(), alpha.locator('.mine').first(), alpha.locator('.smoke-cloud').first(), alpha.locator('.hero.hero-camouflage', { hasText: names[3] })]
    for (const index of [1, 2, 3]) {
      await pages[index].getByRole('button', { name: 'Применить предмет', exact: true }).click()
      await expect(targets[index]).toBeVisible()
      await expect.poll(() => observations[index].latest()?.equipment.items?.[0].uses).toBe(index === 1 ? 2 : 0)
    }
    const itemAction = alpha.getByRole('button', { name: 'Применить предмет', exact: true })
    await test.step('Move R2-D3 into a passable neighbor and confirm release', async () => {
      await alpha.bringToFront()
      await expect(alpha.locator('.game')).toHaveAttribute('data-connection', 'connected')
      await expect(alpha.getByRole('dialog')).toHaveCount(0)
      await expect(itemAction).toBeEnabled()
      await itemAction.focus()
      await expect(itemAction).toBeFocused()
      expect(await alpha.evaluate(() => document.hasFocus())).toBe(true)

      const initial = alphaObservation.latest()
      const origin = initial?.players.find(player => player.name === names[0])
      if (!initial || !origin) throw new Error('The playing snapshot is missing R2-D3')
      expect(initial.phase).toBe('playing')
      expect(origin).toMatchObject({ alive: true, health: 15, held: [] })
      const exit = openNeighbor(initial, origin.x, origin.y)
      if (!exit) throw new Error('The active Fields-2 spawn has no passable neighbor')
      const sentBefore = alphaObservation.sent.length
      const moveCursor = (pressed: boolean) => alphaObservation.sent.slice(sentBefore)
        .find(message => message.type === 'move' && message.direction === exit.direction && message.pressed === pressed)?.cursor ?? -1
      const own = () => alphaObservation.latest()?.players.find(player => player.name === names[0])
      let pressedCursor = origin.cursor
      await alpha.keyboard.down(exit.key)
      try {
        await expect.poll(() => moveCursor(true), 'Browser sends a new move press').toBeGreaterThan(origin.cursor)
        pressedCursor = moveCursor(true)
        await expect.poll(own, 'World applied the move press and holds its direction').toMatchObject({
          cursor: pressedCursor, applied_cursor: pressedCursor, held: [exit.direction],
        })
        await expect.poll(() => {
          const player = own()
          return player ? (player.x - origin.x) * exit.dx + (player.y - origin.y) * exit.dy : 0
        }, 'R2-D3 crosses half a cell toward the open neighbor').toBeGreaterThan(.5)
      } finally { await alpha.keyboard.up(exit.key) }
      await expect.poll(() => moveCursor(false), 'Browser sends a newer move release').toBeGreaterThan(pressedCursor)
      const releasedCursor = moveCursor(false)
      await expect.poll(own, 'World applied the move release and clears held input').toMatchObject({
        alive: true, cursor: releasedCursor, applied_cursor: releasedCursor, held: [],
      })
      expect(alphaObservation.latest()?.sequence).toBeGreaterThan(initial.sequence)
    })

    await test.step('Place dynamite and confirm the server consumed its match use', async () => {
      const beforeUse = alphaObservation.latest()!.equipment
      expect(beforeUse).toMatchObject({ selected: 'dynamite', items: [{ code: 'dynamite', uses: 1, total: 1 }] })
      await expect(itemAction).toBeEnabled()
      await expect(targets[0]).toHaveCount(0)
      const sentBefore = alphaObservation.sent.length
      await Promise.all([itemAction.click(), expect(targets[0]).toBeVisible()])
      const action = alphaObservation.sent.slice(sentBefore).find(message => message.type === 'use_item' && message.item === 'dynamite')
      expect(action?.cursor).toBeGreaterThan(beforeUse.action.cursor)
      await expect.poll(() => alphaObservation.latest()?.equipment).toMatchObject({
        action: { cursor: action?.cursor }, items: [{ code: 'dynamite', uses: 0, total: 1 }],
      })
      expect(alphaObservation.latest()?.equipment.action.error).toBeUndefined()
    })
    await alpha.screenshot({ path: info.outputPath('content-fields-2-equipment.png') })
    for (const [width, height] of [[390, 844], [844, 390]]) {
      await alpha.setViewportSize({ width, height })
      await expect(alpha.locator('.arena')).toBeVisible()
      await alpha.screenshot({ path: info.outputPath(`content-phone-${width}.png`) })
    }
    const durable = await state(alpha)
    expect(durable).toMatchObject({ arena_code: 'fields-2', arena_locked: true, profile: { character_code: 'r2-d3', gold: 970, crystals: 90, selected_item_code: 'dynamite' } })
    expect(durable.profile.owned_items).toEqual(expect.arrayContaining(allItems.map(code => ({ code, uses: 1 }))))
  } finally { await context.close() }
})

test('content equipment: a full-health medkit refusal preserves its match use', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL, viewport: { width: 1280, height: 900 } })
  try {
    const medic = await context.newPage(), peer = await context.newPage()
    const medical = observe(medic)
    await Promise.all([login(medic, 'ContentMedic'), login(peer, 'ContentMedicPeer')])
    fundTestProfile('ContentMedic', { gold: 10 })
    expect((await roomAPI(medic, '/api/purchase', { operation_id: randomUUID(), kind: 'item', code: 'small-medkit', expected_price_gold: 10 })).status).toBe(200)
    await equipShopItem(medic, 'small-medkit')
    await closePanels(medic)
    await expect(medic.getByRole('dialog')).toHaveCount(0)
    await expect(medic.getByRole('button', { name: 'Играть с друзьями', exact: true })).toBeEnabled()
    await groupRoom([medic, peer])
    await Promise.all([medic, peer].map(page => page.getByRole('button', { name: 'Готов', exact: true }).click()))
    await battle(medic, 2)
    await expect.poll(() => medical.latest()?.equipment.items).toEqual([{ code: 'small-medkit', uses: 1, total: 1 }])
    await medic.getByRole('button', { name: 'Применить предмет', exact: true }).click()
    await expect(medic.getByRole('alert')).toContainText('Здоровье полное')
    expect(medical.latest()?.equipment.items).toEqual([{ code: 'small-medkit', uses: 1, total: 1 }])
  } finally { await context.close() }
})

test('purchase outcome survives reload and retries the same operation', async ({ page }) => {
  await login(page, 'ContentRetry')
  fundTestProfile('ContentRetry', { crystals: 100 })
  await openGear(page)
  const operations: string[] = []
  await page.route('**/api/purchase', async route => {
    operations.push(route.request().postDataJSON().operation_id)
    const response = await route.fetch()
    expect(response.status()).toBe(200)
    if (operations.length === 1) await route.abort('failed')
    else await route.fulfill({ response })
  })
  await page.locator('.shop-exchange summary').click()
  await page.locator('[data-offer="small-gold"] button').click()
  const shop = page.getByRole('dialog', { name: 'Магазин', exact: true })
  const retry = shop.getByRole('button', { name: 'Проверить результат', exact: true })
  await expect(retry).toBeVisible()
  await page.reload()
  await expect(shop).toBeVisible()
  await expect(retry).toBeVisible()
  await retry.click()
  await expect(retry).toHaveCount(0)
  expect(operations).toHaveLength(2)
  expect(operations[0]).toBe(operations[1])
  expect((await state(page)).profile).toMatchObject({ crystals: 99, gold: 100 })
})
