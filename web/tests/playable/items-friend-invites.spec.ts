import { expect, test, type Locator, type Page } from '@playwright/test'
import { fundTestProfile } from './economy-fixtures'
import { battle, createRoom, joinRoom, openRooms, roomAPI, roomState } from './rooms-helpers'
import type { Snapshot } from '../../src/network/playableTransport'

async function login(page: Page, nickname: string, invited = false) {
  await page.getByLabel('Имя игрока', { exact: true }).fill(nickname)
  await page.getByRole('button', { name: invited ? 'Войти в комнату' : 'Войти', exact: true }).click()
  await expect(page.locator('.quick-home')).toBeVisible()
}

async function horizontalBox(target: Locator) {
  const box = await target.boundingBox()
  if (!box) throw new Error('The shared frame target is hidden')
  return { left: Math.round(box.x), width: Math.round(box.width) }
}

test('friend links share one private room and survive nickname entry or an existing session', async ({ page, browser, baseURL }, info) => {
  const phase = { type: 'feature-phase', description: 'desktop-login' }
  info.annotations.push(phase)
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/')
  expect(await horizontalBox(page.locator('.login-layout'))).toEqual({ left: 200, width: 1040 })
  phase.description = 'desktop-home'
  await login(page, 'InviteHost' + Date.now())
  await expect(page.getByRole('button', { name: 'Быстрая игра · 3 энергии', exact: true })).toBeEnabled()
  expect(await horizontalBox(page.locator('.quick-header'))).toEqual({ left: 200, width: 1040 })
  await expect(page.getByRole('button', { name: 'Играть с друзьями', exact: true })).toBeVisible()
  await expect(page.locator('.home-launch-pair')).toContainText('Запас')
  const portrait = page.locator('.home-gear img[data-art-mode="hd"]')
  await expect.poll(() => portrait.evaluateAll(images => {
    const image = images[0]
    return images.length === 1 && image instanceof HTMLImageElement && image.complete && image.naturalWidth === 320
  }), { timeout: 20_000, message: 'The approved HD home portrait must be decoded before capture' }).toBe(true)
  await page.screenshot({ path: info.outputPath('home-release.png') })
  phase.description = 'desktop-shop'
  await page.getByRole('button', { name: 'Магазин', exact: true }).click()
  await expect(page.getByRole('dialog', { name: 'Магазин', exact: true })).toBeVisible()
  expect(await horizontalBox(page.locator('.shop-dialog'))).toEqual({ left: 200, width: 1040 })
  await page.getByRole('button', { name: 'Закрыть окно', exact: true }).click()
  phase.description = 'desktop-room-list'
  await openRooms(page)
  expect(await horizontalBox(page.locator('.room-browser'))).toEqual({ left: 200, width: 1040 })

  phase.description = 'private-room'
  const roomID = await createRoom(page, 'Вечерняя арена', 'secret pass 4')
  expect(await horizontalBox(page.locator('.room-preparation'))).toEqual({ left: 200, width: 1040 })
  phase.description = 'share-from-empty-slots'
  const slots = page.getByRole('button', { name: /Пригласить/ })
  await expect(slots).toHaveCount(3)
  const share = async (index: number) => {
    await slots.nth(index).click()
    const url = await page.getByLabel('Ссылка-приглашение', { exact: true }).inputValue()
    await page.getByRole('dialog', { name: 'Пригласить друга' }).getByRole('button', { name: 'Закрыть', exact: true }).click()
    await expect(slots.nth(index)).toBeFocused()
    return url
  }
  const link = await share(0)
  expect(await share(2)).toBe(link)
  const url = new URL(link)
  expect(url.origin).toBe(new URL(page.url()).origin)
  expect(url.pathname).toBe('/')
  expect(url.search).toBe('')
  expect(url.hash).toMatch(/^#invite=[A-Za-z0-9_-]{43}$/)
  expect(link).not.toContain(roomID)
  expect(link).not.toContain('secret')

  const guestContext = await browser.newContext({ baseURL, viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true })
  const otherContext = await browser.newContext({ baseURL })
  try {
    phase.description = 'guest-preview-after-refresh'
    const guest = await guestContext.newPage()
    await guest.goto(link)
    await expect(guest.locator('.invite-login-context')).toContainText('Вечерняя арена')
    const mobileLayoutWidth = await guest.evaluate(() => document.body.clientWidth)
    expect(mobileLayoutWidth).toBeGreaterThanOrEqual(373)
    expect(mobileLayoutWidth).toBeLessThanOrEqual(390)
    expect(await horizontalBox(guest.locator('.login-layout'))).toEqual({ left: 16, width: mobileLayoutWidth - 32 })
    await guest.reload()
    await expect(guest.locator('.invite-login-context')).toContainText('Вечерняя арена')
    phase.description = 'existing-session-and-password'
    const existing = await otherContext.newPage()
    await existing.goto('/')
    const existingName = 'InviteOld' + Date.now()
    await login(existing, existingName)
    const listing = await roomAPI(existing, '/api/rooms')
    expect(JSON.stringify(listing.body)).not.toContain(url.hash.slice(8))
    expect((await roomAPI(existing, '/api/state')).body.room_invite_token).toBeUndefined()
    expect((await roomAPI(existing, '/api/rooms/join', { room_id: roomID, password: 'wrong' })).status).toBe(403)
    phase.description = 'existing-session-joins'
    await existing.goto(link)
    await expect(existing.getByRole('heading', { name: 'Вечерняя арена' })).toBeVisible()
    await expect(existing.getByLabel('Имя игрока')).toHaveCount(0)
    const joinedState = await roomState(existing)
    expect(joinedState.room?.id).toBe(roomID)
    expect(joinedState.profile.nickname).toBe(existingName)
    const retry = await roomAPI(existing, '/api/rooms/join', { invite_token: url.hash.slice(8) })
    expect(retry.status).toBe(200)
    expect((await roomState(existing)).players.filter(player => player.nickname === existingName)).toHaveLength(1)
    phase.description = 'guest-joins'
    const guestName = 'InviteGuest' + Date.now()
    await login(guest, guestName, true)
    await expect(guest.getByRole('heading', { name: 'Вечерняя арена' })).toBeVisible()
    await expect.poll(() => new URL(guest.url()).hash).toBe('')
    expect((await roomState(guest)).room?.id).toBe(roomID)
    phase.description = 'narrow-room'
    await guest.setViewportSize({ width: 320, height: 780 })
    const narrow = await guest.evaluate(() => {
      const extent = (selector: string) => Math.ceil(document.querySelector(selector)?.getBoundingClientRect().right ?? 0)
      return {
        viewport: window.innerWidth,
        body: document.body.clientWidth,
        documentScroll: document.documentElement.scrollWidth,
        headerRight: extent('.quick-header'),
        profileRight: extent('.quick-header > div > button'),
        roomRight: extent('.room-preparation'),
        rosterRight: extent('.room-preparation .slots'),
        footerRight: extent('.home-footer'),
      }
    })
    info.annotations.push({ type: 'feature-narrow-geometry', description: JSON.stringify(narrow) })
    expect(await horizontalBox(guest.locator('.quick-header'))).toEqual({ left: 16, width: narrow.body - 32 })
    expect(narrow.documentScroll).toBeLessThanOrEqual(320)
    expect(narrow.profileRight).toBeLessThanOrEqual(narrow.headerRight)
    expect(narrow.rosterRight).toBeLessThanOrEqual(narrow.roomRight)
    await info.attach('phone-room', { body: await guest.screenshot(), contentType: 'image/png' })

    phase.description = 'final-seat-lost'
    const waitingContext = await browser.newContext({ baseURL })
    const lastContext = await browser.newContext({ baseURL })
    try {
      const waiting = await waitingContext.newPage()
      await waiting.goto(link)
      await expect(waiting.locator('.invite-login-context')).toContainText('Вечерняя арена')
      await waiting.getByLabel('Имя игрока', { exact: true }).fill('InviteWait' + Date.now())
      const last = await lastContext.newPage()
      await last.goto('/')
      await login(last, 'InviteLast' + Date.now())
      expect((await roomAPI(last, '/api/rooms/join', { invite_token: url.hash.slice(8) })).status).toBe(200)
      await waiting.getByRole('button', { name: 'Войти в комнату', exact: true }).click()
      const refused = waiting.getByRole('region', { name: 'Приглашение в комнату', exact: true })
      await expect(refused.getByRole('alert')).toContainText('Комната уже заполнена.')
      expect((await roomState(waiting)).room).toBeNull()
      await expect(refused.getByRole('button', { name: 'Повторить', exact: true })).toBeInViewport()
      const dismiss = refused.getByRole('button', { name: 'Закрыть приглашение', exact: true })
      await expect(dismiss).toBeInViewport()
      await dismiss.click()
      await expect(waiting.getByRole('button', { name: 'Играть с друзьями', exact: true })).toBeVisible()
      expect((await roomState(page)).players).toHaveLength(4)
    } finally {
      await waitingContext.close()
      await lastContext.close()
    }
  } finally {
    await guestContext.close()
    await otherContext.close()
  }
})

test('two permanent mine tiers enter battle as six single placements', async ({ page, browser, baseURL }) => {
  const guestContext = await browser.newContext({ baseURL })
  const name = 'MineTiers' + Date.now()
  let frame: Snapshot | undefined
  page.on('websocket', socket => socket.on('framereceived', ({ payload }) => {
    const packet = JSON.parse(payload.toString()) as Snapshot
    if (packet.type === 'snapshot') frame = packet
  }))
  try {
    await page.goto('/')
    await login(page, name)
    fundTestProfile(name, { gold: 1000 })
    await expect.poll(async () => (await roomAPI(page, '/api/state')).body.profile.gold).toBe(1000)
    await page.getByRole('button', { name: 'Магазин', exact: true }).click()
    await page.locator('[data-shop-item=mine]').click()
    const detail = page.locator('.shop-detail')
    await expect(detail).toContainText('0 → 3 мин на матч · 40 золота')
    await detail.getByRole('button', { name: 'Купить', exact: true }).click()
    await expect(detail).toContainText('3 → 6 мин на матч · 600 золота')
    await detail.getByRole('button', { name: 'Добавить +3', exact: true }).click()
    await expect(detail).toContainText('6 применений за матч')
    await expect(detail).toContainText('Куплено ступеней: 2 из 5')
    await detail.getByRole('button', { name: 'Взять в матч', exact: true }).click()
    await expect(detail.getByRole('button', { name: 'Выбран', exact: true })).toBeDisabled()
    await page.getByRole('button', { name: 'Закрыть окно', exact: true }).click()
    await expect(page.locator('.home-item')).toContainText('6 применений за матч')
    expect((await roomAPI(page, '/api/state')).body.profile.owned_items).toContainEqual({ code: 'mine', uses: 2 })

    const guest = await guestContext.newPage()
    await guest.goto('/')
    await login(guest, 'MineGuest' + Date.now())
    await joinRoom(guest, await createRoom(page, 'Мины на матч'))
    await page.getByRole('button', { name: 'Готов', exact: true }).click()
    await guest.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(page, 2)
    await expect.poll(() => frame?.equipment.items).toEqual([{ code: 'mine', uses: 6, total: 6 }])
    await page.getByRole('button', { name: 'Применить предмет', exact: true }).click()
    await expect.poll(() => frame?.equipment.items).toEqual([{ code: 'mine', uses: 5, total: 6 }])
    expect(frame?.mines).toHaveLength(1)
    const matchID = frame!.match_id
    await page.reload()
    await battle(page, 2)
    await expect(page.locator('.battle-item')).toContainText('5/6')
    expect(frame?.match_id).toBe(matchID)
  } finally {
    await guestContext.close()
  }
})
