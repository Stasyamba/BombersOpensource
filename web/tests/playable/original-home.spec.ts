import { expect, test, type Page } from '@playwright/test'
import { readFileSync } from 'node:fs'
import { openGear, closePanels, createRoom, roomState } from './rooms-helpers'

async function login(page: Page) {
  const name = `Original${Date.now()}${Math.floor(Math.random()*100)}`.slice(0,24)
  await page.goto('/')
  await page.getByLabel('Имя игрока', { exact: true }).fill(name)
  await page.getByRole('button', { name: 'Войти', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Открыть профиль', exact: true })).toContainText(name)
  await page.evaluate(() => document.fonts.ready)
  return name
}

test('original world geometry, profile, keyboard dialogs and narrow layout', async ({ page }, info) => {
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.setViewportSize({ width: 1280, height: 900 })
  const name = await login(page)
  // Independent source: WorldPage/WorldsView/TopPanelView in pinned Client-New.
  const boxes = await page.evaluate(() => {
    const base = document.querySelector('.original-scene')!.getBoundingClientRect()
    const relative = (selector: string) => { const r = document.querySelector(selector)!.getBoundingClientRect(); return [r.x-base.x,r.y-base.y,r.width,r.height] }
    return { world: relative('.original-world'), top: relative('.original-topbar'), bottom: relative('.original-bottom-bar'), fields: relative('.original-fields'), font: document.fonts.check('24px OriginalCondensed') }
  })
  const reference = JSON.parse(readFileSync(new URL('../../../tests/fixtures/original-ui/layout.json', import.meta.url), 'utf8'))
  expect(boxes).toEqual({ ...reference.rectangles, font: true })
  await expect.poll(() => page.locator('.original-scene img').evaluateAll(elements => elements.every(element => (element as HTMLImageElement).complete && (element as HTMLImageElement).naturalWidth > 0))).toBe(true)
  const images = await page.locator('.original-scene img').evaluateAll(elements => elements.map(element => ({ loaded: (element as HTMLImageElement).complete && (element as HTMLImageElement).naturalWidth > 0, url: (element as HTMLImageElement).currentSrc })))
  expect(images.length).toBeGreaterThan(12); expect(images.every(value => value.loaded)).toBe(true)
  await page.screenshot({ path: info.outputPath('original-home-desktop.png'), fullPage: true })
  const profile = page.getByRole('button', { name: 'Открыть профиль', exact: true })
  await profile.click()
  await expect(page.getByRole('dialog')).toContainText(name)
  await expect(page.getByRole('region', { name: 'Энергия и восстановление' })).toContainText('Доступно: 40')
  await expect(page.getByRole('region', { name: 'Энергия и восстановление' })).toContainText('Запас заполнен')
  await expect(page.getByRole('region', { name: 'Энергия и восстановление' })).toContainText('Восстановление: +1 за 1 мин')
  await page.screenshot({ path: info.outputPath('original-profile.png'), fullPage: true })
  await page.keyboard.press('Escape'); await expect(page.getByRole('dialog')).not.toBeVisible(); await expect(profile).toBeFocused()
  await page.getByRole('button', { name: 'Как играть', exact: true }).click()
  await expect(page.getByRole('dialog')).toContainText('WASD'); await expect(page.getByRole('dialog')).toContainText('Z')
  await expect(page.getByRole('dialog')).toContainText('40 энергии, 0 золота и 0 кристаллов')
  await expect(page.getByRole('dialog')).toContainText('только в выбранной локации')
  await expect(page.getByRole('dialog')).toContainText('Ботов там нет')
  await expect(page.getByRole('dialog')).toContainText('если общий бой завершится нормально')
  await expect(page.getByRole('dialog')).toContainText('Неоплаченный остаток времени переносится')
  await expect(page.getByRole('dialog')).toContainText('Опыт за места: 20 / 10 / 5 / 2')
  await page.screenshot({ path: info.outputPath('original-help-desktop.png'), fullPage: true })
  await closePanels(page)
  await page.setViewportSize({ width:390,height:844 }); await page.evaluate(() => window.scrollTo(0,0))
  const helpButton = page.getByRole('button', { name: 'Как играть', exact: true })
  await helpButton.click()
  const help = page.getByRole('dialog')
  const soundInHelp = help.getByRole('button', { name: 'Звуковые эффекты', exact: true })
  await soundInHelp.scrollIntoViewIfNeeded()
  await expect(soundInHelp).toBeInViewport()
  expect(await help.evaluate(element => element.scrollWidth <= element.clientWidth)).toBe(true)
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath('original-help-narrow.png'), fullPage: true })
  await page.keyboard.press('Escape'); await expect(help).not.toBeVisible(); await expect(helpButton).toBeFocused()
  await page.screenshot({ path: info.outputPath('original-home-narrow.png'), fullPage: true })
  expect(errors).toEqual([])
})

test('sound choice survives reload and actual room entry preserves the profile', async ({ page }) => {
  await page.addInitScript(() => {
    Object.assign(window, { audioPlayCalls: 0 })
    HTMLMediaElement.prototype.play = function () { (window as unknown as { audioPlayCalls: number }).audioPlayCalls++; return Promise.resolve() }
  })
  const name = await login(page)
  const sound = page.getByRole('button', { name: 'Звуковые эффекты', exact: true })
  await expect(sound).toHaveAttribute('aria-pressed','true'); await sound.click()
  await expect(sound).toHaveAttribute('aria-pressed','false')
  await page.reload(); await expect(sound).toHaveAttribute('aria-pressed','false')
  await createRoom(page, 'Проверка звука')
  await expect(page.getByRole('region', { name:'Подготовка матча',exact:true })).toBeVisible()
  expect(await page.evaluate(() => (window as unknown as { audioPlayCalls: number }).audioPlayCalls)).toBe(0)
  expect((await roomState(page)).profile).toMatchObject({ nickname:name,energy:40,ready:false })
  await openGear(page); await expect(page.getByRole('dialog')).toContainText('0 кристаллов')
  await closePanels(page)
  await page.getByRole('button', { name:'Выйти из комнаты',exact:true }).click()
  await expect(page.getByRole('heading',{name:'Игровые комнаты',exact:true})).toBeVisible()
  await page.getByRole('button',{name:'На карту',exact:true}).click()
  await expect(page.locator('.original-world')).toBeVisible()
  await expect(page.getByRole('button', { name:'Поля — список комнат',exact:true })).toBeFocused()
  await createRoom(page, 'Из карты')
  expect((await roomState(page)).room?.id).toBeTruthy()
})

test('expired energy countdown never grants units or starts a match without server confirmation', async ({ page }) => {
  let joins = 0
  page.on('request', request => { if (request.url().endsWith('/api/rooms/quick')) joins++ })
  await page.route('**/api/state', async route => {
    const response = await route.fetch()
    if (!response.ok()) return route.fulfill({ response })
    const state = await response.json()
    state.profile.energy = 2
    state.profile.energy_recovery = { free_cap:40,reserved_units:0,available_units:2,refill_interval_ms:600_000,next_unit_in_ms:1000,enough_for_entry_in_ms:1000 }
    await route.fulfill({ response,json:state })
  })
  await login(page)
  await page.getByRole('button',{name:'Быстрая игра',exact:true}).click()
  const energy = page.getByRole('region',{name:'Энергия и восстановление'})
  await expect(energy).toContainText('сейчас 2')
  // Stop further reads after a real, authenticated response so the short deadline can expire.
  await page.route('**/api/state', route => route.abort())
  await expect(energy).toContainText('Проверяем пополнение', { timeout:4000 })
  await expect(energy).toContainText('Доступно: 2')
  await closePanels(page)
  expect(joins).toBe(0)
  await expect(page.locator('.original-player-summary')).toContainText('2 энергии')
})
