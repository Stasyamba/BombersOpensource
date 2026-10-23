import { fundTestProfile } from './economy-fixtures'
import { openShop, selectShopItem } from './rooms-helpers'
import { selectBattleItem } from './rooms-helpers'
import { battle, createRoom, joinRoom, openGear, closePanels } from './rooms-helpers'
import { expect, test, type Page } from '@playwright/test'

type Item = { code: string; uses: number }
type Frame = { arena_code: string; players: { name: string; character: string; health: number; max_health: number; x: number; y: number }[]; equipment: { selected: string; items: Item[]; action: { cursor: number; error?: string } } }
type State = { profile: { gold: number; crystals: number; character_code: string; owned_items: Item[] }; arena_code: string; arena_locked: boolean }

const purchaseURL = (response: import('@playwright/test').Response) => response.url().endsWith('/api/purchase') && response.request().method() === 'POST'

async function login(page: Page, name: string) {
  await page.goto('/')
  await page.locator('#nick').fill(name)
  const response = page.waitForResponse(response => response.url().endsWith('/api/login') && response.request().method() === 'POST')
  await page.getByRole('button', { name: 'Войти', exact: true }).click()
  expect((await response).status()).toBe(200)
  await expect(page.locator('.profile')).toContainText(name)
}

async function buy(page: Page, button: import('@playwright/test').Locator) {
  const response = page.waitForResponse(purchaseURL)
  await button.click()
  expect((await response).status()).toBe(200)
  await expect(page.getByRole('status')).toContainText('Сохранено.')
}

function uses(frame: Frame | undefined, code: string): number | undefined {
  return frame?.equipment.items.find(item => item.code === code)?.uses
}

async function state(page: Page): Promise<State> {
  return page.evaluate(async () => {
    const context = sessionStorage.getItem('bombers-playable-tab-context')
    if (!context) throw new Error('missing isolated tab context')
    const response = await fetch(`/c/${context}/api/state`, { credentials: 'same-origin' })
    if (!response.ok) throw new Error(`state ${response.status}`)
    return response.json()
  })
}

test.describe.configure({ mode: 'serial' })

test('content catalog: purchases, R2-D3, fields-2 and server-owned equipment', async ({ browser, baseURL }, info) => {
  const context = await browser.newContext({ baseURL })
  try {
    const alpha = await context.newPage()
    const bravo = await context.newPage()
    let latest: Frame | undefined
    alpha.on('websocket', socket => socket.on('framereceived', event => {
      const frame = JSON.parse(event.payload.toString()) as Frame & { type?: string }
      if (frame.type === 'snapshot') latest = frame
    }))

    await login(alpha, 'ContentAlpha')
    fundTestProfile('ContentAlpha', { crystals: 100 })
    await openGear(alpha)
    await alpha.locator('.resource-offers summary').click()
    const largeGold = alpha.locator('[data-offer="large-gold"] button')
    await buy(alpha, largeGold)
    await buy(alpha, largeGold)
    await expect(alpha.locator('.content-heading')).toContainText('1200 золота')

    await selectShopItem(alpha, 'dynamite')
    const dynamite = alpha.locator('[data-offer="dynamite"] button')
    await buy(alpha, dynamite)
    await expect(dynamite).toContainText('+1 · 500 золота')
    for (const code of ['mine', 'smoke', 'chameleon', 'small-medkit', 'medium-medkit']) {
      await selectShopItem(alpha, code)
      await buy(alpha, alpha.locator(`[data-offer="${code}"] button`))
    }
    await openShop(alpha, 'Бомбастеры')
    const chooseR2 = alpha.locator('.character-card').filter({ hasText: 'R2-D3' }).getByRole('button', { name: 'Выбрать', exact: true })
    const choice = alpha.waitForResponse(response => response.url().endsWith('/api/character') && response.request().method() === 'POST')
    await chooseR2.click()
    expect((await choice).status()).toBe(200)
    await expect(alpha.locator('.character-card.chosen')).toContainText('R2-D3')

    const roomID = await createRoom(alpha)
    await openGear(alpha)
    const field2 = alpha.locator('.arena-options button').filter({ hasText: 'Поля 2' })
    const arenaResponse = alpha.waitForResponse(response => response.url().endsWith('/api/arena') && response.request().method() === 'POST')
    await field2.click()
    expect((await arenaResponse).status()).toBe(200)
    await expect(field2).toHaveAttribute('aria-pressed', 'true')
    await alpha.screenshot({ path: info.outputPath('content-lobby-fields-2.png'), fullPage: true })

    await login(bravo, 'ContentBravo')
    await joinRoom(bravo, roomID)
    await expect(bravo.locator('.arena-options button').filter({ hasText: 'Поля 2' })).toHaveAttribute('aria-pressed', 'true')
    await closePanels(alpha)
    await alpha.getByRole('button', { name: 'Готов', exact: true }).click()
    await openGear(alpha)
    await expect(alpha.locator('.loadout-notice')).toContainText('зафиксирован')
    await expect(alpha.locator('.arena-options button').filter({ hasText: 'Поля 2' })).toBeDisabled()
    await closePanels(alpha)
    await bravo.getByRole('button', { name: 'Готов', exact: true }).click()

    await battle(alpha, 2)
    await expect(alpha.locator('.hero[data-character="r2-d3"]')).toBeVisible()
    await expect(alpha.locator('.hero[data-character="r2-d3"] img').first()).toHaveAttribute('src', /\/sprites\/r2-d3-base-/)
    await expect.poll(() => latest?.arena_code).toBe('fields-2')
    await expect.poll(() => latest?.players.find(player => player.name === 'ContentAlpha')).toMatchObject({ character: 'r2-d3', health: 15, max_health: 15 })

    const medkitBefore = uses(latest, 'small-medkit')
    expect(medkitBefore).toBe(1)
    await alpha.keyboard.press('x')
    await expect(alpha.locator('.item-feedback')).toContainText('Здоровье полное')
    await expect.poll(() => uses(latest, 'small-medkit')).toBe(medkitBefore)

    const selectedBefore = latest?.equipment.selected
    await alpha.keyboard.press('z')
    await expect.poll(() => latest?.equipment.selected).not.toBe(selectedBefore)

    const useVisible = async (code: string, visible: import('@playwright/test').Locator) => {
      const before = uses(latest, code)
      expect(before).toBe(1)
      await selectBattleItem(alpha, code)
      await expect.poll(() => latest?.equipment.selected).toBe(code)
      await alpha.keyboard.press('x')
      await expect(visible).toBeVisible({ timeout: 3_000 })
      await expect.poll(() => uses(latest, code)).toBe((before ?? 1) - 1)
    }
    await useVisible('mine', alpha.locator('.mine').first())
    await useVisible('smoke', alpha.locator('.smoke-cloud').first())
    await useVisible('chameleon', alpha.locator('.hero.hero-camouflage', { hasText: 'ContentAlpha' }))
    const beforeMove = latest?.players.find(player => player.name === 'ContentAlpha')?.x
    await alpha.keyboard.down('ArrowRight')
    await alpha.waitForTimeout(600)
    await alpha.keyboard.up('ArrowRight')
    await expect.poll(() => latest?.players.find(player => player.name === 'ContentAlpha')?.x).toBeGreaterThan((beforeMove ?? 0) + .5)
    await useVisible('dynamite', alpha.locator('.bomb[data-kind="dynamite"]').first())
    await alpha.screenshot({ path: info.outputPath('content-fields-2-equipment.png') })
    await alpha.setViewportSize({ width: 390, height: 844 })
    await alpha.screenshot({ path: info.outputPath('content-phone-portrait.png') })
    await alpha.setViewportSize({ width: 844, height: 390 })
    await alpha.screenshot({ path: info.outputPath('content-phone-landscape.png') })

    const durable = await state(alpha)
    expect(durable).toMatchObject({ arena_code: 'fields-2', arena_locked: true, profile: { character_code: 'r2-d3', crystals: 90 } })
    for (const code of ['dynamite', 'mine', 'smoke', 'chameleon', 'small-medkit', 'medium-medkit']) {
      expect(durable.profile.owned_items.find(item => item.code === code)?.uses).toBe(1)
    }
  } finally {
    await context.close()
  }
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
  await page.locator('.resource-offers summary').click()
  await page.locator('[data-offer="small-gold"] button').click()
  await expect(page.getByRole('button', { name: 'Проверить результат операции' })).toBeVisible()
  await page.reload()
  await openGear(page)
  const retry = page.getByRole('button', { name: 'Проверить результат операции' })
  await expect(retry).toBeVisible()
  await retry.click()
  await expect(retry).toHaveCount(0)
  expect(operations).toHaveLength(2)
  expect(operations[0]).toBe(operations[1])
  expect((await state(page)).profile).toMatchObject({ crystals: 99, gold: 100 })
})
