import { expect, type Page } from '@playwright/test'

export async function closePanels(page: Page) {
  const dialog=page.locator('.original-dialog[open]')
  if (await dialog.isVisible()) await dialog.getByRole('button', { name: /^Закрыть (окно|уведомления)$/ }).click()
}
export async function openRooms(page: Page) {
  await expect(page.locator('.original-home')).toBeVisible()
  await closePanels(page)
  if (!await page.getByRole('region', { name: 'Список комнат', exact: true }).isVisible()) {
    await page.getByRole('button', { name: 'С друзьями', exact: true }).click()
  }
}
export async function openGear(page: Page) {
  await expect(page.locator('.original-home')).toBeVisible()
  if (await page.locator('.content-panel').isVisible()) return
  await closePanels(page)
  const backpack = page.getByRole('button', { name: 'Рюкзак: комплект и покупки', exact: true })
  if (await backpack.isVisible()) await backpack.click()
  else await page.getByRole('button', { name: 'Снаряжение и магазин', exact: true }).click()
  await expect(page.locator('.content-panel')).toBeVisible()
}

export async function selectBattleItem(page: Page, code: string) {
  await page.locator('.classic-bag').click()
  await expect(page.getByRole('dialog')).toBeVisible()
  await page.locator(`[data-item="${code}"]`).click()
  await expect(page.getByRole('dialog')).not.toBeVisible()
  await expect(page.locator(`[data-item="${code}"]`)).toHaveAttribute('aria-pressed', 'true')
}

export async function openShop(page: Page, category: 'Оружие' | 'Бомбастеры' | 'Расцветки' = 'Оружие') {
  await openGear(page)
  await page.getByRole('tab', { name: 'Магазин', exact: true }).click()
  await page.getByRole('tab', { name: category, exact: true }).click()
}
export async function selectShopItem(page: Page, code: string) {
  await openShop(page)
  await page.locator(`[data-shop-item="${code}"]`).click()
  await expect(page.locator(`[data-offer="${code}"]`)).toBeVisible()
}

export async function createRoom(page: Page, title = 'Проверка комнаты', password?: string): Promise<string> {
  await openRooms(page)
  await page.getByRole('button', { name: 'Создать комнату', exact: true }).click()
  await page.getByLabel('Название комнаты', { exact: true }).fill(title)
  if (password !== undefined) {
    await page.getByLabel('Вход по паролю', { exact: true }).check()
    await page.getByLabel('Пароль комнаты', { exact: true }).fill(password)
  }
  const response = page.waitForResponse(value => value.url().endsWith('/api/rooms/create'))
  await page.getByRole('button', { name: 'Создать и войти', exact: true }).click()
  expect((await response).status()).toBe(200)
  await expect(page.getByRole('region', { name: 'Подготовка матча' })).toBeVisible()
  const state = await roomState(page)
  if (!state.room) throw new Error('created room missing from state')
  return state.room.id
}

export async function joinRoom(page: Page, roomID: string, password?: string) {
  await openRooms(page)
  await page.locator(`[data-room-id="${roomID}"]`).getByRole('button').click()
  if (password !== undefined) {
    await page.getByLabel('Пароль для входа', { exact: true }).fill(password)
    await page.getByRole('button', { name: 'Войти в комнату', exact: true }).click()
  }
  await expect(page.getByRole('region', { name: 'Подготовка матча' })).toBeVisible()
  expect((await roomState(page)).room?.id).toBe(roomID)
}

export async function groupRoom(pages: Page[]) {
  const id = await createRoom(pages[0])
  for (const page of pages.slice(1)) await joinRoom(page, id)
  return id
}

export async function battle(page: Page, count: number) {
  await expect(page.locator('.game')).toHaveAttribute('data-phase', 'playing', { timeout: 12_000 })
  await expect(page.locator('.hero')).toHaveCount(count)
}

export type RoomState = {
  phase: string; arena_code: string; profile: { nickname: string; energy: number; ready: boolean };
  room: { id: string; kind?: 'quick' | 'friend'; short_code: string; member_count: number } | null;
  quick_search?: { search_id: string; status: string; error: string | null; elapsed_ms: number } | null;
  players: { nickname: string; ready: boolean }[]; auto_ready_remaining_ms: number | null;
  countdown_remaining_ms: number | null; last_result: { match_id: string; state: string } | null;
  preview: { match_id: string; at_us: number; bombs: unknown[]; players: { name: string; x: number; y: number }[]; tiles: unknown[] } | null;
}
export async function roomAPI(page: Page, path: string, body?: object) {
  return page.evaluate(async ({ path, body }) => {
    const context = sessionStorage.getItem('bombers-playable-tab-context')
    if (!context) throw new Error('missing tab context')
    const response = await fetch(`/c/${context}${path}`, { credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, ...(body === undefined ? {} : { method: 'POST', body: JSON.stringify(body) }) })
    return { status: response.status, body: await response.json() }
  }, { path, body })
}
export async function roomState(page: Page): Promise<RoomState> {
  const result = await roomAPI(page, '/api/state')
  expect(result.status).toBe(200)
  return result.body as RoomState
}
