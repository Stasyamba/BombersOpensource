import { expect, type Page } from '@playwright/test'

export { expectLoggedIn } from './ui-helpers'

export async function closePanels(page: Page) {
  const dialog=page.locator('.original-dialog[open]')
  if (await dialog.isVisible()) await dialog.getByRole('button', { name: /^Закрыть (окно|уведомления)$/ }).click()
}
export async function openRooms(page: Page) {
  await expect(page.locator('.original-home')).toBeVisible()
  await closePanels(page)
  const list = page.getByRole('region', { name: 'Список комнат', exact: true })
  const preparation = page.getByRole('region', { name: 'Подготовка матча', exact: true })
  if (!await list.or(preparation).isVisible()) {
    await page.getByRole('button', { name: 'Играть с друзьями', exact: true }).click()
  }
  await expect(list.or(preparation)).toBeVisible()
}
export async function openGear(page: Page) {
  const home = page.locator('.quick-home')
  const shop = page.getByRole('region', { name: 'Магазин', exact: true })
  await expect(home).toBeVisible()
  // Pending purchases restore the dialog before the catalog makes its contents visible.
  if (!await home.locator('.shop-dialog').count()) {
    await closePanels(page)
    const sections = page.getByRole('navigation', { name: 'Разделы игры', exact: true })
    await sections.getByRole('button', { name: 'Магазин', exact: true }).click()
  }
  await expect(shop).toBeVisible()
}

export async function openShop(page: Page, category: 'Предметы' | 'Герои' | 'Расцветки' = 'Предметы') {
  await openGear(page)
  const shop = page.getByRole('region', { name: 'Магазин', exact: true })
  await shop.getByRole('tab', { name: category, exact: true }).click()
}
export async function selectShopItem(page: Page, code: string) {
  await openShop(page)
  await page.locator(`[data-shop-item="${code}"]`).click()
  await expect(page.locator(`[data-offer="${code}"]`)).toBeVisible()
}

export async function equipShopItem(page: Page, code: string) {
  await selectShopItem(page, code)
  const offer = page.locator(`[data-offer="${code}"]`)
  await offer.getByRole('button', { name: 'Взять в матч', exact: true }).click()
  await expect(offer.getByRole('button', { name: 'Выбран', exact: true })).toBeDisabled()
}

export async function openForfeitConfirmation(page: Page) {
  await page.getByRole('button', { name: 'Выйти', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Выйти из боя?', exact: true })
  await expect(dialog).toContainText('Герой погибнет')
  return dialog
}

export async function confirmForfeit(page: Page) {
  const dialog = await openForfeitConfirmation(page)
  const response = page.waitForResponse(value => value.url().endsWith('/api/rooms/leave') && value.request().method() === 'POST')
  await dialog.getByRole('button', { name: 'Выйти', exact: true }).click()
  expect((await response).status()).toBe(200)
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
  phase: string; match_id?: string; arena_code: string; profile: { nickname: string; energy: number; ready: boolean; gold: number; experience: number; level: number };
  room: { id: string; kind?: 'quick' | 'friend'; short_code: string; member_count: number; location_code: string } | null;
  quick_search?: { search_id: string; status: string; error: string | null; elapsed_ms: number } | null;
  players: { nickname: string; ready: boolean }[]; auto_ready_remaining_ms: number | null;
  countdown_remaining_ms: number | null; last_result: { match_id: string; state: string; xp: number; outcome: string; arena_code: string } | null;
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
