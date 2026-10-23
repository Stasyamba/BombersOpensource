import { fundTestProfile } from './economy-fixtures'
import { expect, test } from '@playwright/test'
import { readFileSync } from 'node:fs'
import { openGear, openShop, selectShopItem, roomAPI } from './rooms-helpers'

test('original inventory: source geometry, keyboard tabs, local icons, real purchase and narrow layouts', async ({ page }, info) => {
  const errors: string[] = [], broken: string[] = [], mutations: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('response', response => { if (response.status() >= 400 && /\/(original|placeholders)\//.test(response.url())) broken.push(response.url()) })
  page.on('request', request => { if (request.method() === 'POST' && /\/api\/(purchase|character|arena)$/.test(request.url())) mutations.push(request.url()) })
  await page.setViewportSize({ width:1280, height:900 })
  await page.goto('/'); await page.getByLabel('Имя игрока', { exact:true }).fill('GearOriginal')
  await page.getByRole('button', { name:'Войти', exact:true }).click(); await expect(page.locator('.profile')).toContainText('GearOriginal'); fundTestProfile('GearOriginal',{crystals:1}); await openGear(page)
  const dialog = page.getByRole('dialog')
  const source = JSON.parse(readFileSync(new URL('../../../tests/fixtures/original-ui/inventory-layout.json', import.meta.url), 'utf8')).reference_window
  await expect(page.getByRole('tab', { name:'Инвентарь', exact:true })).toHaveAttribute('aria-selected', 'true')
  expect((await dialog.boundingBox())!.width).toBe(source.inventory[0])
  expect((await page.locator('.inventory-pack').boundingBox())!.width).toBe(source.pack_width)
  expect((await page.locator('.inventory-equipment').boundingBox())!.width).toBe(source.equip_width)
  await expect(page.locator('.inventory-pack > *')).toHaveCount(source.pack_columns * source.pack_rows)
  const slot = (await page.locator('[data-stock="mine"]').boundingBox())!
  expect([slot.width, slot.height]).toEqual(source.pack_slot)
  await page.locator('[data-stock="mine"]').click(); await expect(page.locator('.inventory-inspection')).toContainText('Мина')
  expect(mutations).toEqual([])
  await page.evaluate(() => document.fonts.ready)
  await page.screenshot({ path:info.outputPath('inventory-desktop.png'), fullPage:true })
  await page.getByRole('tab', { name:'Инвентарь', exact:true }).focus(); await page.keyboard.press('ArrowLeft')
  await expect(page.getByRole('tab', { name:'Магазин', exact:true })).toBeFocused()
  await expect(page.getByRole('tab', { name:'Магазин', exact:true })).toHaveAttribute('aria-selected', 'true')
  await selectShopItem(page, 'dynamite')
  const offer = page.locator('[data-offer="dynamite"]')
  await expect(offer.getByRole('button')).toBeDisabled(); await expect(offer).toContainText('Не хватает золота')
  const tile = (await page.locator('[data-shop-item="dynamite"]').boundingBox())!
  expect([tile.width,tile.height]).toEqual(source.market_slot)
  await expect.poll(async () => page.locator('.market-grid .item-icon img').evaluateAll(nodes => nodes.length === 6 && nodes.every(node => (node as HTMLImageElement).complete && (node as HTMLImageElement).naturalWidth > 0))).toBe(true)
  const icons = await page.locator('.market-grid .item-icon').evaluateAll(nodes => nodes.map(node => node.getAttribute('data-item-icon')))
  expect(new Set(icons).size).toBe(6)
  await expect(page.locator('.market-grid .item-icon img').first()).toHaveCSS('image-rendering', 'auto')
  await page.screenshot({ path:info.outputPath('shop-desktop.png'), fullPage:true })
  await page.locator('.resource-offers summary').click(); await page.locator('[data-offer="small-gold"] button').click()
  await expect(page.locator('.content-heading')).toContainText('100 золота')
  await offer.getByRole('button').click(); await expect(offer).toContainText('1/5 применений')
  await expect(offer.getByRole('button')).toHaveText('+1 · 500 золота')
  await page.getByRole('tab', { name:'Инвентарь', exact:true }).click()
  await expect(page.locator('[data-stock="dynamite"] b')).toHaveText('1')
  const state = (await roomAPI(page, '/api/state')).body
  expect(state.profile.owned_items.find((item: { code:string }) => item.code === 'dynamite').uses).toBe(1)
  await openShop(page, 'Бомбастеры')
  const heroCard = (await page.locator('.character-card').first().boundingBox())!
  expect([heroCard.width, heroCard.height]).toEqual(source.market_character)
  const beforePreview = mutations.length
  await page.getByRole('button', { name:'Осмотреть героя: Зомби', exact:true }).click()
  await expect(page.getByRole('region', { name:'Выбранный бомбастер' })).toContainText('Нужен уровень 3')
  await expect(page.getByRole('region', { name:'Выбранный бомбастер' }).getByRole('button')).toBeDisabled()
  expect(mutations).toHaveLength(beforePreview)
  await page.locator('.character-card').filter({ hasText:'R2-D3' }).getByRole('button', { name:'Выбрать', exact:true }).click()
  await expect(page.locator('.character-card.chosen')).toContainText('R2-D3')
  await page.screenshot({ path:info.outputPath('heroes-desktop.png'), fullPage:true })
  for (const [width,height] of [[390,844],[320,800],[844,390]]) {
    await page.setViewportSize({ width,height })
    await page.getByRole('tab', { name:'Инвентарь', exact:true }).click()
    await expect(page.locator('.gear-current-hero')).toContainText('R2-D3')
    expect(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
    const button = page.getByRole('button', { name:'Закрыть окно', exact:true })
    const r = (await button.boundingBox())!; expect(r.width).toBeGreaterThanOrEqual(44); expect(r.height).toBeGreaterThanOrEqual(44)
    expect(r.x+r.width).toBeLessThanOrEqual(width); expect(r.y+r.height).toBeLessThanOrEqual(height)
    if (width <= 680) {
      const tab = (await page.getByRole('tab', { name:'Инвентарь', exact:true }).boundingBox())!
      expect(tab.x + tab.width).toBeLessThanOrEqual(r.x)
    }
    await page.screenshot({ path:info.outputPath(`inventory-${width}.png`), fullPage:true })
    await selectShopItem(page, 'medium-medkit')
    expect(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
    await page.screenshot({ path:info.outputPath(`shop-${width}.png`), fullPage:true })
  }
  await page.keyboard.press('Escape'); await expect(dialog).not.toBeVisible()
  await expect(page.getByRole('button', { name:'Рюкзак: комплект и покупки', exact:true })).toBeFocused()
  expect(errors).toEqual([]); expect(broken).toEqual([])
})
