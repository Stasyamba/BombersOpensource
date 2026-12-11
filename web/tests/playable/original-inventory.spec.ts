import { expect, test } from '@playwright/test'
import { fundTestProfile } from './economy-fixtures'
import { openGear, openShop, selectShopItem, roomAPI } from './rooms-helpers'
import { login } from './ui-helpers'

test('shop: stable layout, keyboard tabs, local icons, real purchase and one equipped item', async ({ page }, info) => {
  const errors: string[] = [], broken: string[] = [], mutations: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('response', response => { if (response.status() >= 400 && /\/(generated\/items|sprites|placeholders)\//.test(response.url())) broken.push(response.url()) })
  page.on('request', request => { if (request.method() === 'POST' && /\/api\/(purchase|character|item-selection)$/.test(request.url())) mutations.push(new URL(request.url()).pathname.split('/').at(-1)!) })
  await page.setViewportSize({ width: 1280, height: 900 })
  await login(page, 'GearOriginal')
  await expect(page.locator('.home-item')).toContainText('Без предмета')
  fundTestProfile('GearOriginal', { crystals: 1 })
  await openGear(page)
  const dialog = page.getByRole('dialog', { name: 'Магазин', exact: true })
  const items = dialog.getByRole('tab', { name: 'Предметы', exact: true })
  const heroes = dialog.getByRole('tab', { name: 'Герои', exact: true })
  const colors = dialog.getByRole('tab', { name: 'Расцветки', exact: true })
  await expect(items).toHaveAttribute('aria-selected', 'true')
  await items.focus()
  await page.keyboard.press('ArrowLeft')
  await expect(colors).toBeFocused()
  await expect(colors).toHaveAttribute('aria-selected', 'true')
  await page.keyboard.press('Home')
  await expect(items).toBeFocused()
  await expect(items).toHaveAttribute('aria-selected', 'true')
  await page.evaluate(() => document.fonts.ready)
  await expect(dialog.locator('.shop-grid .shop-card')).toHaveCount(6)
  const tiles = await dialog.locator('.shop-grid .shop-card').evaluateAll(nodes => nodes.map(node => {
    const { x, y, width, height } = node.getBoundingClientRect()
    return { x, y, width, height }
  }))
  expect(new Set(tiles.map(tile => tile.x)).size).toBe(3)
  expect(new Set(tiles.map(tile => tile.y)).size).toBe(2)
  expect(tiles.every(tile => tile.width >= 44 && tile.height >= 44)).toBe(true)
  const grid = (await dialog.locator('.shop-grid').boundingBox())!
  const detail = (await dialog.locator('.shop-detail').boundingBox())!
  expect(detail.x).toBeGreaterThan(grid.x + grid.width)
  expect(detail.y).toBeCloseTo(grid.y, 0)

  await dialog.getByRole('button', { name: 'Осмотреть: Мина', exact: true }).click()
  await expect(dialog.getByRole('heading', { name: 'Мина', exact: true })).toBeVisible()
  await expect(dialog.locator('.shop-next-price')).toHaveText('0 → 3 мин на матч · 40 золота')
  await selectShopItem(page, 'dynamite')
  const offer = dialog.locator('[data-offer="dynamite"]')
  await expect(offer.getByRole('button', { name: 'Купить', exact: true })).toBeDisabled()
  await expect(offer).toContainText('Не хватает 25 золота')
  await expect(offer.getByRole('button', { name: 'Взять в матч', exact: true })).toBeDisabled()
  const icons = dialog.locator('.shop-grid .item-icon')
  await expect.poll(() => icons.locator('img').evaluateAll(nodes => nodes.length === 6 && nodes.every(node => {
    const image = node as HTMLImageElement
    return image.complete && image.naturalWidth > 0 && new URL(image.currentSrc).pathname === '/generated/items/atlas-v2.png'
  }))).toBe(true)
  expect(new Set(await icons.evaluateAll(nodes => nodes.map(node => node.getAttribute('data-item-icon')))).size).toBe(6)
  await expect(icons.locator('img').first()).toHaveCSS('image-rendering', 'auto')
  expect(mutations).toEqual([])
  await page.screenshot({ path: info.outputPath('shop-desktop.png'), fullPage: true })

  await dialog.locator('.shop-exchange summary').click()
  await dialog.locator('[data-offer="small-gold"] button').click()
  await expect(dialog.locator('.shop-balance')).toContainText('100 золота')
  await offer.getByRole('button', { name: 'Купить', exact: true }).click()
  await expect(offer).toContainText('1 применение за матч')
  await expect(offer.locator('.shop-next-price')).toContainText('500 золота')
  expect((await roomAPI(page, '/api/state')).body.profile.selected_item_code).toBeNull()
  await offer.getByRole('button', { name: 'Взять в матч', exact: true }).click()
  await expect(offer.getByRole('button', { name: 'Выбран', exact: true })).toBeDisabled()
  const purchased = (await roomAPI(page, '/api/state')).body.profile
  expect(purchased).toMatchObject({ gold: 75, crystals: 0, selected_item_code: 'dynamite', owned_items: expect.arrayContaining([{ code: 'dynamite', uses: 1 }]) })

  await openShop(page, 'Герои')
  await expect(heroes).toHaveAttribute('aria-selected', 'true')
  const beforePreview = mutations.length
  await dialog.getByRole('button', { name: /^Зомби/ }).click()
  const heroDetail = dialog.locator('.shop-hero-detail')
  await expect(heroDetail).toContainText('Откроется с 3-го уровня')
  await expect(heroDetail.getByRole('button')).toBeDisabled()
  expect(mutations).toHaveLength(beforePreview)
  await dialog.getByRole('button', { name: /^R2-D3/ }).click()
  await heroDetail.getByRole('button', { name: 'Выбрать героя', exact: true }).click()
  await expect(heroDetail.getByRole('button', { name: 'Выбран', exact: true })).toBeDisabled()
  await page.screenshot({ path: info.outputPath('heroes-desktop.png'), fullPage: true })
  for (const [width, height] of [[390, 844], [320, 800], [844, 390]]) {
    await page.setViewportSize({ width, height })
    await dialog.locator('header').first().scrollIntoViewIfNeeded()
    expect(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
    const close = dialog.getByRole('button', { name: 'Закрыть окно', exact: true })
    const bounds = (await close.boundingBox())!
    expect(bounds.width).toBeGreaterThanOrEqual(44)
    expect(bounds.height).toBeGreaterThanOrEqual(44)
    expect(bounds.x + bounds.width).toBeLessThanOrEqual(width)
    expect(bounds.y + bounds.height).toBeLessThanOrEqual(height)
    await page.screenshot({ path: info.outputPath(`heroes-${width}.png`), fullPage: true })
    await selectShopItem(page, 'medium-medkit')
    await expect(dialog.getByRole('heading', { name: 'Средняя аптечка', exact: true })).toBeVisible()
    expect(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
    await page.screenshot({ path: info.outputPath(`shop-${width}.png`), fullPage: true })
    await heroes.click()
  }
  await page.keyboard.press('Escape')
  await expect(dialog).not.toBeVisible()
  await expect(page.getByRole('navigation', { name: 'Разделы игры' }).getByRole('button', { name: 'Магазин', exact: true })).toBeFocused()
  await expect(page.locator('.home-item')).toContainText('Динамит')
  await expect(page.locator('.home-hero-summary')).toContainText('R2-D3')
  expect(errors).toEqual([])
  expect(broken).toEqual([])
})
