import { groupRoom, battle } from './rooms-helpers'
import { expect, test, type Page } from '@playwright/test'

async function login(page: Page, nickname: string) {
  await page.goto('/')
  await page.locator('#nick').fill(nickname)
  await page.getByRole('button', { name: 'Войти', exact: true }).click()
  await expect(page.locator('.profile')).toContainText(nickname)
}

test('transparent hero and server-timed invulnerability are visible to both players', async ({ browser, baseURL }, info) => {
  const context = await browser.newContext({ baseURL, reducedMotion: 'no-preference' })
  try {
    const first = await context.newPage(), second = await context.newPage()
    const errors: string[] = []
    for (const page of [first, second]) page.on('pageerror', error => errors.push(error.message))
    await login(first, 'VisualAlpha'); await login(second, 'VisualBravo')
    await groupRoom([first, second])
    await first.getByRole('button', { name: 'Готов', exact: true }).click()
    await second.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(first, 2)
    const own = first.locator('.hero', { hasText: 'VisualAlpha' })
    const remote = second.locator('.hero', { hasText: 'VisualAlpha' })
    await expect(own).toBeVisible()
    await expect(own).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)')
    await expect(own).toHaveCSS('border-top-width', '0px')
    await expect(own).toHaveAttribute('data-invulnerable', 'false')
    await first.screenshot({ path: info.outputPath('hero-on-grass.png') })
    await first.bringToFront()
    await first.keyboard.press('Space')
    await expect(first.locator('[data-hud="health"]')).toContainText('10/15', { timeout: 5_000 })
    await expect(own).toHaveAttribute('data-invulnerable', 'true')
    await expect(remote).toHaveAttribute('data-invulnerable', 'true')
    const sprite = own.locator('.hero-sprite')
    const opacities = await sprite.evaluate(async element => {
      const samples: number[] = []
      const start = performance.now()
      while (performance.now() - start < 650) {
        samples.push(Number(getComputedStyle(element).opacity))
        await new Promise(requestAnimationFrame)
      }
      return samples
    })
    expect(Math.max(...opacities) - Math.min(...opacities)).toBeGreaterThan(.4)
    expect(Math.min(...opacities)).toBeGreaterThanOrEqual(.3)
    await expect(own.locator('b')).toHaveCSS('opacity', '1')
    await first.screenshot({ path: info.outputPath('hero-invulnerable.png') })
    await first.emulateMedia({ reducedMotion: 'reduce' })
    await expect(sprite).toHaveCSS('animation-name', 'none')
    await expect(sprite).toHaveCSS('opacity', '0.6')
    await expect(own).toHaveAttribute('data-invulnerable', 'false', { timeout: 4_000 })
    await expect(remote).toHaveAttribute('data-invulnerable', 'false')
    await expect(sprite).toHaveCSS('opacity', '1')
    await expect(first.locator('[data-hud="health"]')).toContainText('10/15')
    expect(errors).toEqual([])
  } finally { await context.close() }
})
