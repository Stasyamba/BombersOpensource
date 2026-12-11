import { expect, test, type Page } from '@playwright/test'
import { randomUUID } from 'node:crypto'
import { economySQL, fundTestProfile } from './economy-fixtures'
import { battle, confirmForfeit, groupRoom, openGear, openShop, roomAPI, selectShopItem } from './rooms-helpers'
import { login } from './ui-helpers'
import type { NotificationPage, NotificationView } from '../../src/notifications/model'

async function current(page: Page) {
  const response = await roomAPI(page, '/api/state')
  expect(response.status).toBe(200)
  return response.body
}

async function notices(page: Page, view: NotificationView = 'unread', limit = 20, cursor?: string | null): Promise<NotificationPage> {
  const query = new URLSearchParams({ view, limit: String(limit) })
  if (cursor) query.set('after', cursor)
  const response = await roomAPI(page, `/api/notifications?${query}`)
  expect(response.status).toBe(200)
  return response.body
}

async function expectHiddenInbox(page: Page) {
  await expect(page.getByRole('button', { name: /^Уведомления/ })).toHaveCount(0)
  await expect(page.getByRole('dialog', { name: 'Уведомления', exact: true })).toHaveCount(0)
  await expect(page.locator('.notification-new')).toHaveCount(0)
}

const ack = (page: Page, ids: string[]) => roomAPI(page, '/api/notifications/ack', { ids })

test('notifications: lost ACK, repeated identity, historical ledger, reload and foreign-profile isolation', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL, viewport: { width: 1280, height: 900 } })
  try {
    const page = await context.newPage(), foreign = await context.newPage()
    const errors: string[] = []
    page.on('pageerror', error => errors.push(error.message))
    await login(page, 'NotificationsBuyer')
    await login(foreign, 'NotificationsOther')
    fundTestProfile('NotificationsBuyer', { crystals: 100 })
    await openGear(page)
    await page.locator('.shop-exchange summary').click()
    await page.locator('[data-offer="large-gold"] button').click()
    await expect(page.locator('.shop-balance')).toContainText('600 золота')
    await selectShopItem(page, 'dynamite')
    await page.locator('[data-offer="dynamite"]').getByRole('button', { name: 'Купить', exact: true }).click()
    await expect(page.locator('[data-offer="dynamite"]')).toContainText('1 применение за матч')
    await openShop(page, 'Герои')
    await page.getByRole('button', { name: /^R2-D3/ }).click()
    await page.getByRole('button', { name: 'Выбрать героя', exact: true }).click()
    await expect(page.locator('.shop-hero-detail button')).toHaveText('Выбран')
    const before = (await current(page)).profile
    expect(before).toMatchObject({ gold: 575, crystals: 95, character_code: 'r2-d3' })

    // A changed catalog is served to this browser while the older receipts remain intact.
    await page.route('**/api/catalog', async route => {
      const response = await route.fetch()
      const data = await response.json()
      data.offers.find((value: { code: string }) => value.code === 'large-gold').granted_amount = 9999
      await route.fulfill({ response, json: data })
    })
    await page.reload()
    await expect(page.locator('.quick-home')).toBeVisible()
    await expectHiddenInbox(page)
    await openGear(page)
    await page.locator('.shop-exchange summary').click()
    await expect(page.locator('[data-offer="large-gold"]')).toContainText('+9999 золота')
    const unread = await notices(page)
    expect(unread.notifications).toHaveLength(2)
    const exchange = unread.notifications.find(event => event.purchase?.code === 'large-gold')!
    const item = unread.notifications.find(event => event.purchase?.code === 'dynamite')!
    expect(exchange.purchase).toMatchObject({ kind: 'offer', changes: expect.arrayContaining([{ currency: 'gold', delta: 600 }, { currency: 'crystal', delta: -5 }]) })
    expect(item.purchase).toMatchObject({ kind: 'item', changes: [{ currency: 'gold', delta: -25 }] })

    const attempts: string[][] = []
    await page.route('**/api/notifications/ack', async route => {
      attempts.push(route.request().postDataJSON().ids)
      const response = await route.fetch()
      expect(response.status()).toBe(200)
      if (attempts.length === 1) await route.abort('failed')
      else await route.fulfill({ response })
    })
    await expect(ack(page, [exchange.id])).rejects.toThrow('Failed to fetch')
    const delivered = (await notices(page, 'history')).notifications.find(event => event.id === exchange.id)!
    expect(delivered.read_at).toEqual(expect.any(String))
    expect(await ack(page, [exchange.id])).toEqual({ status: 200, body: { acked: 1 } })
    expect(attempts).toEqual([[exchange.id], [exchange.id]])
    const history = await notices(page, 'history')
    expect(history.notifications).toHaveLength(2)
    expect(history.notifications.filter(event => event.read_at)).toEqual([delivered])
    expect(await ack(page, [item.id])).toEqual({ status: 200, body: { acked: 1 } })
    await page.reload()
    await expect(page.locator('.quick-home')).toBeVisible()
    await expectHiddenInbox(page)
    expect((await notices(page)).notifications).toEqual([])
    const ownHistory = await notices(page, 'history')
    expect(new Set(ownHistory.notifications.map(event => event.id))).toEqual(new Set([exchange.id, item.id]))
    expect(ownHistory.notifications.every(event => !!event.read_at)).toBe(true)
    expect((await current(page)).profile).toMatchObject({ version: before.version, gold: 575, crystals: 95, character_code: 'r2-d3' })
    expect((await notices(foreign, 'history')).notifications).toEqual([])
    expect((await ack(foreign, [exchange.id])).status).toBe(404)
    expect((await notices(page, 'history')).notifications).toEqual(ownHistory.notifications)
    expect(errors).toEqual([])
  } finally { await context.close() }
})

test('notifications: bounded paging and a slow successful response make progress without lost records', async ({ page }) => {
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await login(page, 'NotificationsPages')
  fundTestProfile('NotificationsPages', { crystals: 100 })
  for (let index = 0; index < 21; index++) {
    expect((await roomAPI(page, '/api/purchase', { operation_id: randomUUID(), kind: 'offer', code: 'small-gold', expected_price_crystal: 1 })).status).toBe(200)
  }
  const before = (await current(page)).profile
  expect(before).toMatchObject({ gold: 2100, crystals: 79 })
  expect((await roomAPI(page, '/api/notifications?limit=51')).status).toBe(400)
  await expectHiddenInbox(page)

  let release!: () => void
  const held = new Promise<void>(resolve => { release = resolve })
  let captured!: () => void
  const fetched = new Promise<void>(resolve => { captured = resolve })
  await page.route('**/api/notifications?*', async route => {
    const response = await route.fetch()
    captured()
    await held
    await route.fulfill({ response })
  }, { times: 1 })
  let completedStateReads = 0
  page.on('response', response => {
    if (response.ok() && response.url().endsWith('/api/state')) completedStateReads++
  })
  const pending = notices(page)
  let first: NotificationPage
  try {
    await fetched
    // A held receipt response spans more than one normal browser state poll.
    const completedBeforeHold = completedStateReads
    await expect.poll(() => completedStateReads).toBeGreaterThanOrEqual(completedBeforeHold + 2)
    first = await notices(page)
  } finally { release() }
  expect(await pending).toEqual(first)
  expect(first).toMatchObject({ has_more: true, next_cursor: expect.any(String) })
  expect(first.notifications).toHaveLength(20)
  const last = await notices(page, 'unread', 20, first.next_cursor)
  expect(last).toMatchObject({ has_more: false, next_cursor: expect.any(String) })
  expect(last.notifications).toHaveLength(1)
  const end = await notices(page, 'unread', 20, last.next_cursor)
  expect(end).toMatchObject({ notifications: [], has_more: false, next_cursor: null })
  const ids = first.notifications.map(event => event.id)
  expect(new Set([...ids, last.notifications[0].id]).size).toBe(21)
  expect(await ack(page, ids)).toEqual({ status: 200, body: { acked: 20 } })
  expect((await notices(page)).notifications.map(event => event.id)).toEqual([last.notifications[0].id])
  expect(await ack(page, [last.notifications[0].id])).toEqual({ status: 200, body: { acked: 1 } })
  expect((await notices(page)).notifications).toEqual([])
  const history = await notices(page, 'history', 50)
  expect(new Set(history.notifications.map(event => event.id))).toEqual(new Set([...ids, last.notifications[0].id]))
  expect(history.notifications.every(event => !!event.read_at)).toBe(true)
  expect((await current(page)).profile).toMatchObject({ version: before.version, gold: 2100, crystals: 79 })
  expect(errors).toEqual([])
})

test('notifications: completed match and level award are recovered without replaying the reward or interrupting battle', async ({ browser, baseURL }, info) => {
  const context = await browser.newContext({ baseURL })
  try {
    const winner = await context.newPage(), loser = await context.newPage()
    const backgroundRequests: string[] = []
    winner.on('request', request => { if (/\/api\/notifications(?:\?|\/|$)/.test(request.url())) backgroundRequests.push(request.url()) })
    await login(winner, 'NotificationsWinner')
    await login(loser, 'NotificationsLoser')
    expect(economySQL<number>(`WITH changed AS (UPDATE profiles SET experience=10,version=version+1 WHERE nickname_display='NotificationsWinner' RETURNING id) SELECT to_json(count(*)) FROM changed`, true)).toBe(1)
    await expectHiddenInbox(winner)
    await groupRoom([winner, loser])
    for (const page of [winner, loser]) await page.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(winner, 2)
    await battle(loser, 2)
    await expectHiddenInbox(winner)
    await confirmForfeit(loser)
    await expect(winner.getByRole('heading', { name: 'Победа', exact: true })).toBeVisible({ timeout: 15_000 })
    await expectHiddenInbox(winner)
    expect(backgroundRequests).toEqual([])
    const before = await current(winner)
    expect(before.profile).toMatchObject({ experience: 30, level: 2, gold: 25 })
    const page = await notices(winner)
    expect(page.notifications).toHaveLength(1)
    expect(page.notifications[0].result).toMatchObject({ match_id: before.last_result.match_id, xp: 20, gold: 0, level_awards: [{ level: 2, gold: 25, minimum_energy: 40 }] })
    expect(JSON.stringify(page)).not.toContain('NotificationsLoser')
    const id = page.notifications[0].id
    await winner.screenshot({ path: info.outputPath('notifications-result-award.png'), fullPage: true })
    expect((await ack(winner, [id])).status).toBe(200)
    expect((await notices(winner)).notifications).toEqual([])
    await winner.reload()
    await expect(winner.getByRole('heading', { name: 'Победа', exact: true })).toBeVisible()
    await expectHiddenInbox(winner)
    expect((await notices(winner)).notifications).toEqual([])
    expect((await notices(winner, 'history')).notifications).toEqual([expect.objectContaining({ id, read_at: expect.any(String) })])
    const after = await current(winner)
    expect(after.profile).toMatchObject({ version: before.profile.version, experience: 30, level: 2, gold: 25 })
    expect(after.last_result).toEqual(before.last_result)
  } finally { await context.close() }
})
