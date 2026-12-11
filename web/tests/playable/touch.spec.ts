import { expectBattleArtwork } from './artwork-helpers'
import { groupRoom, battle } from './rooms-helpers'
import { login } from './ui-helpers'
import { expect, test, type CDPSession, type Locator, type Page } from '@playwright/test'

type Hero = { name: string; x: number; y: number; held: string[] }

async function touch(client: CDPSession, target: Locator, durationMS: number, page: Page, cancel = false) {
  const rect = await target.boundingBox()
  if (!rect) throw new Error('Touch control has no bounding box')
  await client.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x: rect.x + rect.width / 2, y: rect.y + rect.height / 2, id: 1 }] })
  try { await page.waitForTimeout(durationMS) }
  finally { await client.send('Input.dispatchTouchEvent', { type: cancel ? 'touchCancel' : 'touchEnd', touchPoints: [] }) }
}
async function checkLayout(page: Page) {
  const viewport = page.viewportSize()!
  await expect(page.locator('.tile')).toHaveCount(17 * 11)
  const buttons = await page.locator('.touch button, .arena-direction-left button, .arena-touch-actions button, .battle-session button').filter({ visible: true }).all()
  for (const target of [page.locator('.arena'), ...buttons]) {
    await expect(target).toBeVisible()
    const rect = (await target.boundingBox())!
    expect(rect.x).toBeGreaterThanOrEqual(0)
    expect(rect.y).toBeGreaterThanOrEqual(0)
    expect(rect.x + rect.width).toBeLessThanOrEqual(viewport.width + 1)
    expect(rect.y + rect.height).toBeLessThanOrEqual(viewport.height + 1)
    if (await target.evaluate(el => el.tagName === 'BUTTON')) {
      const minimum = await target.evaluate(el => el.closest('.touch') ? 48 : 44)
      expect(rect.width).toBeGreaterThanOrEqual(minimum)
      expect(rect.height).toBeGreaterThanOrEqual(minimum)
    }
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(viewport.width)
}

test('phone portrait and landscape: native touch, release, cancel and bomb', async ({ browser, baseURL }, info) => {
  const context = await browser.newContext({ baseURL, viewport: { width: 390, height: 844 }, deviceScaleFactor: 1, isMobile: true, hasTouch: true })
  try {
    const first = await context.newPage(), second = await context.newPage()
    const hero = first.locator('.hero', { hasText: 'SmokeTouchAlpha' })
    let own: Hero | undefined
    first.on('websocket', socket => socket.on('framereceived', event => {
      const frame = JSON.parse(event.payload.toString())
      if (frame.type === 'snapshot') own = frame.players.find((p: Hero) => p.name === 'SmokeTouchAlpha')
    }))
    await login(first, 'SmokeTouchAlpha'); await login(second, 'SmokeTouchBravo')
    await groupRoom([first, second])
    await first.getByRole('button', { name: 'Готов', exact: true }).click()
    await second.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(first, 2)
    await first.bringToFront()
    await expect(first.locator('.game')).toHaveAttribute('data-connection', 'connected')
    await expect.poll(() => own?.x).toBeDefined()
    await expect(first.locator('.touch [data-direction=left]')).toBeEnabled()
    await expect(first.locator('.touch [data-direction=left]')).toBeVisible()
    await checkLayout(first)
    await first.screenshot({ path: info.outputPath('phone-portrait.png') })
    const client = await context.newCDPSession(first)
    const initialX = own!.x
    await touch(client, first.locator('.touch [data-direction="left"]'), 250, first)
    await expect.poll(() => own?.x).toBeLessThan(initialX - .1)
    await expect.poll(() => own?.held).toEqual([])
    const stoppedX = own!.x
    await first.waitForTimeout(250)
    expect(own!.x).toBe(stoppedX)
    await expect(hero).toHaveAttribute('data-direction', 'left')
    await expectBattleArtwork(first, hero.locator('.hero-sprite img').first(), 'hero.fury-joe.left.default', '/sprites/fury-joe-base-left.png')
    await touch(client, first.locator('.touch [data-direction="right"]'), 600, first)
    await expect.poll(() => own?.x).toBe(16)
    await expect(hero).toHaveAttribute('data-direction', 'right')

    await first.setViewportSize({ width: 844, height: 390 })
    await expect(first.locator('.arena-direction-left [data-direction=up]')).toBeVisible()
    await checkLayout(first)
    await first.screenshot({ path: info.outputPath('phone-landscape.png') })
    const initialY = own!.y
    await touch(client, first.locator('.arena-direction-left [data-direction="up"]'), 250, first, true)
    await expect.poll(() => own?.y).toBeLessThan(initialY - .1)
    await expect.poll(() => own?.held).toEqual([])
    const canceledY = own!.y
    await first.waitForTimeout(250)
    expect(own!.y).toBe(canceledY)
    await expect(hero).toHaveAttribute('data-direction', 'up')
    await expect(hero.locator('img')).toHaveCount(1)
    await touch(client, first.locator('.arena-direction-left [data-direction="down"]'), 500, first)
    await expect.poll(() => own?.y).toBe(10)
    await expect(hero).toHaveAttribute('data-direction', 'down')
    await expectBattleArtwork(first, hero.locator('.hero-sprite img').first(), 'hero.fury-joe.down.default', '/sprites/fury-joe-base-down.png')
    await touch(client, first.locator('.arena-touch-bomb'), 40, first)
    await expect(first.locator('.bomb')).toHaveCount(1)
  } finally { await context.close() }
})
