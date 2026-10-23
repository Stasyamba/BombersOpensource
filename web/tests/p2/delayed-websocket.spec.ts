import { groupRoom, battle } from '../playable/rooms-helpers'
import { expect, test } from '@playwright/test'

test('own hero moves before delayed confirmation and stops after release', async ({ browser }) => {
  const context = await browser.newContext()
  try {
    const page = await context.newPage()
    await page.addInitScript(() => {
      const state = window as unknown as { inputAt: number; movementAcked: boolean }
      state.inputAt = 0; state.movementAcked = false
      window.addEventListener('keydown', event => { if (event.code === 'ArrowLeft') state.inputAt = performance.now() }, true)
      const Native = window.WebSocket
      class DelayedSocket extends Native {
        constructor(url: string | URL, protocols?: string | string[]) {
          super(url, protocols)
          let replaying = false
          this.addEventListener('message', event => {
            if (replaying) return
            event.stopImmediatePropagation()
            setTimeout(() => {
              const frame = JSON.parse(event.data)
              if (frame.players?.some((player: { name: string; cursor: number }) => player.name === 'DelayedOwn' && player.cursor > 0)) state.movementAcked = true
              replaying = true
              this.dispatchEvent(new MessageEvent('message', { data: event.data }))
              replaying = false
            }, 200)
          }, true)
        }
      }
      window.WebSocket = DelayedSocket as unknown as typeof WebSocket
    })
    await page.goto('/')
    await page.locator('#nick').fill('DelayedOwn')
    await page.getByRole('button', { name: 'Войти', exact: true }).click()
    const opponent = await context.newPage()
    await opponent.goto('/'); await opponent.locator('#nick').fill('DelayedOther')
    await opponent.getByRole('button', { name: 'Войти', exact: true }).click()
    await groupRoom([page, opponent])
    await page.getByRole('button', { name: 'Готов', exact: true }).click()
    await opponent.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(page, 2)
    const own = page.locator('.hero', { hasText: 'DelayedOwn' })
    await expect(own).toBeVisible({ timeout: 15_000 })
    await page.bringToFront()
    const before = await own.evaluate(element => parseFloat((element as HTMLElement).style.left))
    await page.keyboard.down('ArrowLeft')
    try {
      await page.waitForTimeout(80)
      const probe = await own.evaluate(element => {
        const state = window as unknown as { inputAt: number; movementAcked: boolean }
        return { left: parseFloat((element as HTMLElement).style.left), elapsed: performance.now() - state.inputAt, acked: state.movementAcked }
      })
      expect(probe.elapsed).toBeLessThan(200)
      expect(probe.acked).toBe(false)
      expect(probe.left).toBeLessThan(before)
    } finally { await page.keyboard.up('ArrowLeft') }
    await page.waitForTimeout(700)
    const stopped = await own.getAttribute('style')
    await page.waitForTimeout(300)
    expect(await own.getAttribute('style')).toBe(stopped)
  } finally { await context.close() }
})
