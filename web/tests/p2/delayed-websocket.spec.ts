import { groupRoom, battle } from '../playable/rooms-helpers'
import { login } from '../playable/ui-helpers'
import { expect, test } from '@playwright/test'

type PlayerFrame = { name: string; cursor: number; held: string[]; x: number }
type MotionProbe = {
  inputAt: number | null
  firstRender: { elapsed: number; acknowledged: boolean } | null
  firstConfirmation: { elapsed: number } | null
  confirmed: PlayerFrame | null
}
type ProbeWindow = typeof window & { delayedMotion: MotionProbe }

const snapshotDelayMS = 200

test('own hero moves before delayed confirmation and stops after release', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL })
  try {
    const page = await context.newPage()
    await page.addInitScript(delay => {
      const state: MotionProbe = { inputAt: null, firstRender: null, firstConfirmation: null, confirmed: null }
      const browserWindow = window as ProbeWindow
      browserWindow.delayedMotion = state
      window.addEventListener('keydown', event => {
        if (event.code === 'ArrowLeft' && state.inputAt === null) state.inputAt = performance.now()
      }, true)
      const Native = window.WebSocket
      class DelayedSocket extends Native {
        constructor(url: string | URL, protocols?: string | string[]) {
          super(url, protocols)
          if (!new URL(url, location.href).pathname.endsWith('/ws')) return
          let replaying = false
          this.addEventListener('message', event => {
            if (replaying) return
            event.stopImmediatePropagation()
            const receivedAt = performance.now()
            const frame = JSON.parse(event.data) as { players?: PlayerFrame[] }
            const own = frame.players?.find(player => player.name === 'DelayedOwn')
            setTimeout(() => {
              if (own) {
                state.confirmed = own
                if (own.cursor > 0) state.firstConfirmation ??= { elapsed: performance.now() - receivedAt }
              }
              replaying = true
              this.dispatchEvent(new MessageEvent('message', { data: event.data }))
              replaying = false
            }, delay)
          }, true)
        }
      }
      window.WebSocket = DelayedSocket
    }, snapshotDelayMS)
    await login(page, 'DelayedOwn')
    const opponent = await context.newPage()
    await login(opponent, 'DelayedOther')
    await groupRoom([page, opponent])
    await page.getByRole('button', { name: 'Готов', exact: true }).click()
    await opponent.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(page, 2)
    const own = page.locator('.hero', { hasText: 'DelayedOwn' })
    await expect(own).toBeVisible()
    await page.bringToFront()
    await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
    await own.evaluate((element: HTMLElement) => {
      const state = (window as ProbeWindow).delayedMotion
      const before = parseFloat(element.style.left)
      // Record the first local update in Chrome, independent of Playwright's next read.
      const observer = new MutationObserver(() => {
        const x = parseFloat(element.style.left)
        if (state.inputAt === null || !Number.isFinite(x) || x >= before) return
        state.firstRender = { elapsed: performance.now() - state.inputAt, acknowledged: state.firstConfirmation !== null }
        observer.disconnect()
      })
      observer.observe(element, { attributeFilter: ['style'] })
    })
    const readProbe = () => page.evaluate(() => (window as ProbeWindow).delayedMotion)
    let pressCursor: number
    await page.keyboard.down('ArrowLeft')
    try {
      await expect.poll(async () => (await readProbe()).firstRender).not.toBeNull()
      const { firstRender } = await readProbe()
      expect(firstRender!.elapsed, 'P2 first render timing').toBeLessThan(snapshotDelayMS)
      expect(firstRender!.acknowledged).toBe(false)
      await expect.poll(async () => (await readProbe()).confirmed?.held).toEqual(['left'])
      const pressed = await readProbe()
      expect(pressed.firstConfirmation!.elapsed, 'P2 confirmation delay timing').toBeGreaterThanOrEqual(snapshotDelayMS - 1)
      pressCursor = pressed.confirmed!.cursor
      expect(pressCursor).toBeGreaterThan(0)
    } finally { await page.keyboard.up('ArrowLeft') }
    await expect.poll(async () => (await readProbe()).confirmed?.cursor ?? 0).toBeGreaterThan(pressCursor)
    const released = (await readProbe()).confirmed!
    expect(released.held).toEqual([])
    const renderedX = () => own.evaluate((element: HTMLElement) => parseFloat(element.style.left) * 17 / 100 - 0.5)
    await expect.poll(renderedX).toBeCloseTo(released.x, 3)
    await page.waitForTimeout(300)
    expect(await renderedX()).toBeCloseTo(released.x, 3)
    expect((await readProbe()).confirmed).toMatchObject({ cursor: released.cursor, held: [], x: released.x })
  } finally { await context.close() }
})
