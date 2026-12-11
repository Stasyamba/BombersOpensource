import { expect, test, type Page } from '@playwright/test'
import { createRoom, openGear, closePanels, roomState } from './rooms-helpers'
import { login } from './ui-helpers'

const quickPlay = (page: Page) => page.getByRole('button', { name: 'Быстрая игра · 3 энергии', exact: true })
const openProfile = (page: Page) => page.getByRole('button', { name: 'Открыть профиль', exact: true })

test('home launch and carousel geometry, profile, keyboard dialogs and narrow layout', async ({ page }, info) => {
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.setViewportSize({ width: 1280, height: 900 })
  const name = 'OriginalHome'
  await login(page, name)
  const play = quickPlay(page)
  const friends = page.getByRole('button', { name: 'Играть с друзьями', exact: true })
  await expect(play).toBeEnabled()
  await expect(play).toHaveAccessibleDescription('Запас 40 / 40')
  await expect(friends).toBeEnabled()
  const fonts = await page.evaluate(async () => Promise.all(
    ['400 16px GentleText', '600 24px GentleDisplay'].map(async font => (await document.fonts.load(font)).map(face => face.status)),
  ))
  expect(fonts).toEqual([['loaded'], ['loaded']])
  const header = (await page.locator('.quick-header').boundingBox())!
  const launch = (await page.locator('.home-launch-pair').boundingBox())!
  const carousel = page.locator('.quick-carousel')
  const locations = (await carousel.boundingBox())!
  const hero = (await page.locator('.quick-hero').boundingBox())!
  const friendsBox = (await friends.boundingBox())!
  const footer = (await page.locator('.home-footer').boundingBox())!
  for (const box of [launch, locations, footer]) expect(box.x).toBeCloseTo(header.x, 0)
  expect(launch.width).toBeCloseTo(header.width, 0)
  expect(hero.x).toBeCloseTo(friendsBox.x, 0)
  expect(friendsBox.y).toBeCloseTo((await play.boundingBox())!.y, 0)
  await expect(carousel).toHaveCSS('overflow-y', 'hidden')
  const fields = carousel.locator('[data-location-code="fields"]')
  const castle = carousel.locator('[data-location-code="castle"]')
  await expect(fields).toHaveAttribute('aria-pressed', 'true')
  await page.getByRole('button', { name: 'Следующая локация', exact: true }).click()
  await expect(castle).toHaveAttribute('data-browsed', 'true')
  await expect(castle).toHaveAccessibleName(/с 4-го уровня/)
  await expect(castle).toHaveAttribute('aria-disabled', 'true')
  await castle.focus()
  await page.keyboard.press('Enter')
  await expect(fields).toHaveAttribute('aria-pressed', 'true')
  await expect(castle).toHaveAttribute('aria-pressed', 'false')
  await expect(page.locator('.quick-home-status')).toHaveText('')
  await expect(play).toBeEnabled()
  expect(await carousel.boundingBox()).toEqual(locations)
  await expect.poll(() => page.locator('.quick-home img').evaluateAll(nodes => nodes.length >= 5 && nodes.every(node => {
    const image = node as HTMLImageElement
    return image.complete && image.naturalWidth > 0
  }))).toBe(true)
  await page.screenshot({ path: info.outputPath('home-desktop.png'), fullPage: true })
  await carousel.focus()
  await page.keyboard.press('ArrowLeft')
  await expect(fields).toHaveAttribute('data-browsed', 'true')
  await expect(fields).toHaveAttribute('aria-pressed', 'true')

  const profile = openProfile(page)
  await profile.click()
  const profileDialog = page.getByRole('dialog', { name: 'Профиль', exact: true })
  await expect(profileDialog.getByRole('heading', { name, exact: true })).toBeVisible()
  await expect(profileDialog.locator('.energy-balance')).toContainText('40 / 40')
  const energyInfo = profileDialog.getByLabel('Энергия и восстановление', { exact: true })
  await energyInfo.click()
  const note = profileDialog.getByRole('note')
  await expect(note).toContainText('Запас заполнен')
  await expect(note).toContainText('Бесплатное восстановление: +1 за 3 мин')
  await page.screenshot({ path: info.outputPath('home-profile.png'), fullPage: true })
  await page.keyboard.press('Escape')
  await expect(note).not.toBeVisible()
  await expect(energyInfo).toBeFocused()
  await expect(profileDialog).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(profileDialog).not.toBeVisible()
  await expect(profile).toBeFocused()

  const helpButton = page.getByRole('button', { name: 'Как играть', exact: true })
  await helpButton.click()
  const help = page.getByRole('dialog', { name: 'Движение и бомбы', exact: true })
  await expect(help).toContainText('WASD')
  await expect(help).toContainText('Пробел')
  await expect(help).toContainText('X — применить дополнительный предмет, выбранный в магазине до матча.')
  await expect(help.getByRole('img')).toHaveCount(2)
  await page.screenshot({ path: info.outputPath('home-help-desktop.png'), fullPage: true })
  await page.keyboard.press('Escape')
  await expect(help).not.toBeVisible()
  await expect(helpButton).toBeFocused()

  await page.setViewportSize({ width: 390, height: 844 })
  await page.evaluate(() => window.scrollTo(0, 0))
  await expect(play).toBeInViewport({ ratio: 1 })
  await expect(friends).toBeInViewport({ ratio: 1 })
  await helpButton.click()
  const done = help.getByRole('button', { name: 'Понятно', exact: true })
  await done.scrollIntoViewIfNeeded()
  await expect(done).toBeInViewport()
  expect(await help.evaluate(element => element.scrollWidth <= element.clientWidth + 1)).toBe(true)
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath('home-help-narrow.png'), fullPage: true })
  await page.keyboard.press('Escape')
  await expect(help).not.toBeVisible()
  await expect(helpButton).toBeFocused()
  await page.screenshot({ path: info.outputPath('home-narrow.png'), fullPage: true })
  expect(errors).toEqual([])
})

test('sound choice survives reload and actual room entry preserves the profile', async ({ page }) => {
  await page.addInitScript(() => {
    Object.assign(window, { audioPlayCalls: 0 })
    HTMLMediaElement.prototype.play = function () {
      (window as unknown as { audioPlayCalls: number }).audioPlayCalls++
      return Promise.resolve()
    }
  })
  const name = 'OriginalSound'
  await login(page, name)
  const sound = page.getByRole('button', { name: /^Эффекты, / })
  await expect(sound).toHaveAccessibleName('Эффекты, 80%')
  await sound.click()
  const settings = page.getByRole('dialog', { name: 'Эффекты', exact: true })
  const mute = settings.getByRole('button', { name: 'Эффекты', exact: true })
  await expect(mute).toHaveAttribute('aria-pressed', 'false')
  await mute.click()
  await expect(mute).toHaveAttribute('aria-pressed', 'true')
  await page.keyboard.press('Escape')
  await expect(sound).toBeFocused()
  await page.reload()
  await expect(sound).toHaveAccessibleName('Эффекты, Выкл.')
  await createRoom(page, 'Проверка звука')
  await expect(page.getByRole('region', { name: 'Подготовка матча', exact: true })).toBeVisible()
  expect(await page.evaluate(() => (window as unknown as { audioPlayCalls: number }).audioPlayCalls)).toBe(0)
  expect((await roomState(page)).profile).toMatchObject({ nickname: name, energy: 40, ready: false })
  await openGear(page)
  await expect(page.getByRole('dialog', { name: 'Магазин', exact: true }).locator('.shop-balance')).toContainText('0 кристаллов')
  await closePanels(page)
  await page.getByRole('button', { name: 'Выйти из комнаты', exact: true }).click()
  await expect(page.getByRole('region', { name: 'Список комнат', exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'На главную', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Главная', exact: true })).toBeAttached()
  await expect(sound).toHaveAccessibleName('Эффекты, Выкл.')
  await createRoom(page, 'С главной')
  expect((await roomState(page)).room?.id).toBeTruthy()
})

test('expired energy countdown never grants units or starts a match without server confirmation', async ({ page }) => {
  let joins = 0
  page.on('request', request => { if (request.url().endsWith('/api/rooms/quick')) joins++ })
  await login(page, 'OriginalEnergy')
  let release!: () => void
  const held = new Promise<void>(resolve => { release = resolve })
  let delivered = false
  await page.route('**/api/state', async route => {
    if (delivered) { await held; await route.continue(); return }
    const response = await route.fetch()
    const state = await response.json()
    state.profile.energy = 2
    state.profile.energy_recovery = { free_cap: 40, reserved_units: 0, available_units: 2, refill_interval_ms: 180_000, next_unit_in_ms: 1000, enough_for_entry_in_ms: 1000 }
    delivered = true
    await route.fulfill({ response, json: state })
  })
  const play = quickPlay(page)
  try {
    await expect(play).toBeDisabled()
    await expect(play).toHaveAccessibleDescription('Запас 2 / 40')
    await expect(page.locator('.quick-home-status')).toContainText('Проверяем пополнение', { timeout: 5000 })
    await expect(play).toBeDisabled()
    await expect(play).toHaveAccessibleDescription('Запас 2 / 40')
    expect(joins).toBe(0)
  } finally { release() }
  await expect(play).toBeEnabled()
  await expect(play).toHaveAccessibleDescription('Запас 40 / 40')
  expect(joins).toBe(0)
})
