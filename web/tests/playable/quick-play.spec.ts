import { execFileSync, spawn, type ChildProcess } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { expect, test, type Page } from '@playwright/test'
import { confirmForfeit, createRoom, roomAPI, roomState } from './rooms-helpers'
import { login } from './ui-helpers'
import type { Snapshot } from '../../src/network/playableTransport'

const spiralTiming = JSON.parse(readFileSync(new URL('../../../tests/fixtures/G11/spiral-v1.json', import.meta.url), 'utf8')) as {
  start_delay_us: number; interval_us: number
}

function sql<T>(query: string, fixtureWrite = false): T {
  const url = new URL(process.env.PLAYABLE_SQL_URL ?? '')
  if (!/^\/bombers_smoke_\d+_\d+$/.test(url.pathname) || !['127.0.0.1', 'localhost'].includes(url.hostname)) throw new Error('Quick-play SQL requires the isolated smoke database')
  const output = execFileSync(process.env.PLAYABLE_PSQL_BIN ?? 'psql', ['-X', '-t', '-A', '-v', 'ON_ERROR_STOP=1', '-c', query], {
    encoding: 'utf8', timeout: 5000, env: { ...process.env, PGHOST: url.hostname, PGPORT: url.port, PGUSER: decodeURIComponent(url.username),
      PGPASSWORD: decodeURIComponent(url.password), PGDATABASE: url.pathname.slice(1), PGSSLMODE: 'disable', PGOPTIONS: `-c default_transaction_read_only=${fixtureWrite ? 'off' : 'on'} -c statement_timeout=3000` },
  })
  return JSON.parse(output.trim()) as T
}
const modal = (page: Page) => page.getByRole('dialog', { name: 'Поиск игры', exact: true })
async function start(page: Page) {
  await page.getByRole('button', { name: 'Быстрая игра · 3 энергии', exact: true }).click()
  const hint = page.getByRole('button', { name: 'Понятно, играть', exact: true })
  await expect(modal(page).or(hint).first()).toBeVisible()
  if (await hint.isVisible()) await hint.click()
  await expect(modal(page)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Готов', exact: true })).toHaveCount(0)
}
function observe(page: Page) {
  let latest: Snapshot | undefined
  const origins = new Map<string, { x: number; y: number }>(), moved = new Set<string>(), bombOwners = new Set<string>()
  page.on('websocket', socket => socket.on('framereceived', event => {
    const frame = JSON.parse(event.payload.toString()) as Snapshot
    if (frame.type !== 'snapshot') return
    latest = frame
    for (const player of frame.players) {
      const origin = origins.get(player.name)
      if (!origin) origins.set(player.name, { x: player.x, y: player.y })
      else if (Math.abs(player.x - origin.x) + Math.abs(player.y - origin.y) > .5) moved.add(player.name)
    }
    for (const bomb of frame.bombs) bombOwners.add(bomb.owner)
  }))
  return { latest: () => latest, moved, bombOwners }
}
async function playing(page: Page, count: number) {
  await expect(page.locator('.game')).toHaveAttribute('data-phase', 'playing', { timeout: 30_000 })
  await expect(page.locator('.hero')).toHaveCount(count)
  await expect(modal(page)).toHaveCount(0)
}

test('one click with no other humans starts four-player combat with external greedy bots and saves results', async ({ page }, info) => {
  // A survivor can outlast three minutes: the accepted spiral needs up to
  // 90 + (17 * 11 - 1) * 1.25 = 322.5 seconds to claim the whole arena.
  test.setTimeout(420_000)
  const name = 'QuickSolo', link = observe(page)
  const readyRequests: string[] = []
  page.on('request', request => { if (request.url().endsWith('/api/ready')) readyRequests.push(request.url()) })
  await login(page, name)
  const catalog = await roomAPI(page, '/api/catalog')
  const medkitPrice = Number(catalog.body.items.find((item: { code: string }) => item.code === 'small-medkit').price_gold)
  expect(Number.isSafeInteger(medkitPrice) && medkitPrice > 0).toBe(true)
  // Explicit test balance fixture only. Admission, combat, result and purchase
  // are performed by the real game and external client over ordinary APIs.
  const fundedBot = sql<string>(`WITH seeded AS (UPDATE profiles SET version=version+1 WHERE is_bot AND bot_slot=1 RETURNING id),
    funded AS (UPDATE wallets w SET balance=${medkitPrice} FROM seeded s WHERE w.profile_id=s.id AND currency='gold' RETURNING w.profile_id)
    SELECT to_json(profile_id) FROM funded`, true)
  expect(fundedBot).toMatch(/^[a-f\d-]{36}$/i)
  const before = await roomState(page)
  await start(page)
  await page.screenshot({ path: info.outputPath('search-desktop.png') })
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(modal(page)).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: info.outputPath('search-phone.png') })
  await playing(page, 4)
  expect((await roomState(page)).room?.kind).toBe('quick')
  await expect.poll(() => [...link.moved].filter(value => value !== name).length, { timeout: 15_000 }).toBe(3)
  await expect.poll(() => [...link.bombOwners].filter(value => value !== name).length, { timeout: 30_000 }).toBeGreaterThan(0)
  await page.screenshot({ path: info.outputPath('solo-bot-combat.png') })
  const observed = link.latest()!
  const lastSpiralCellUS = spiralTiming.start_delay_us + (observed.tiles.length - 1) * spiralTiming.interval_us
  const finishWaitMS = Math.max(0, Math.ceil((lastSpiralCellUS - observed.at_us) / 1000)) + 15_000
  await info.attach('match-finish-deadline', { contentType: 'application/json', body: JSON.stringify({
    observed_at_us: observed.at_us, arena_cells: observed.tiles.length, last_spiral_cell_us: lastSpiralCellUS, finish_wait_ms: finishWaitMS,
  }) })
  await expect(page.getByRole('region', { name: 'Итоги матча' })).toBeVisible({ timeout: finishWaitMS })
  const result = (await roomState(page)).last_result
  expect(result?.state).toBe('finished')
  expect(result?.match_id).toMatch(/^[a-f\d-]{36}$/i)
  const saved = sql<{ bot: boolean; reserved: number; experience: number }[]>(`SELECT json_agg(t) FROM (
    SELECT p.is_bot AS bot, e.reserved_units AS reserved, p.experience FROM match_participants mp
    JOIN profiles p ON p.id=mp.profile_id JOIN profile_energy e ON e.profile_id=p.id WHERE mp.match_id='${result!.match_id}' ORDER BY p.id) t`)
  expect(saved).toHaveLength(4)
  expect(saved.filter(value => value.bot)).toHaveLength(3)
  expect(saved.every(value => value.reserved === 0 && value.experience >= 0)).toBe(true)
  const assignments = () => sql<{ id: string; profile_id: string; behavior: string; policy_version: string; reason: string; status: string }[]>(
    `SELECT coalesce(json_agg(t),'[]'::json) FROM (SELECT id,profile_id,behavior,policy_version,reason,status FROM bot_assignments WHERE match_id='${result!.match_id}' ORDER BY not_before) t`)
  await expect.poll(() => assignments().filter(value => value.status === 'finished').length).toBe(3)
  expect(assignments().every(value => value.behavior === 'greedy-v1' && value.policy_version === 'quick-v1')).toBe(true)
  expect(assignments().some(value => value.profile_id === fundedBot)).toBe(true)
  const boughtUses = () => sql<number>(`SELECT to_json(coalesce((SELECT owned_uses FROM profile_items WHERE profile_id='${fundedBot}' AND item_code='small-medkit'),0))`)
  await expect.poll(boughtUses, { timeout: 20_000 }).toBe(1)
  const purchaseEntries = sql<{ delta: number; reason: string }[]>(`SELECT json_agg(t) FROM (SELECT delta,reason FROM wallet_entries WHERE profile_id='${fundedBot}' AND reason='catalog_item_purchase') t`)
  expect(purchaseEntries).toEqual([{ delta: -medkitPrice, reason: 'catalog_item_purchase' }])
  expect((await roomState(page)).profile.energy).toBeLessThanOrEqual(before.profile.energy)
  expect(readyRequests).toHaveLength(0)
  await page.reload()
  await expect(page.getByRole('region', { name: 'Итоги матча' })).toBeVisible()
  expect((await roomState(page)).last_result?.match_id).toBe(result!.match_id)
  await page.getByRole('button', { name: 'Ещё матч · 3 энергии', exact: true }).click()
  await expect(modal(page)).toBeVisible()
  await modal(page).getByRole('button', { name: 'Отменить поиск' }).click()
  await expect(modal(page)).toHaveCount(0)
  expect(readyRequests).toHaveLength(0)
  expect((await roomState(page)).last_result?.match_id).toBe(result!.match_id)
  await info.attach('external-bots-result', { contentType: 'application/json', body: JSON.stringify({ gamePID: Number(process.env.PLAYABLE_GO_PID), botsPID: Number(process.env.PLAYABLE_BOTS_PID),
    match: result, moved: [...link.moved], bombOwners: [...link.bombOwners], saved, assignments: assignments(),
    purchase: { profileID: fundedBot, fixtureGold: medkitPrice, ownedUses: boughtUses(), entries: purchaseEntries } }) })
})

test('four suitable humans start together before bot admission without manual readiness', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL })
  try {
    const pages = await Promise.all(Array.from({ length: 4 }, async (_, index) => {
      const page = await context.newPage(); await login(page, `QuickHuman${index}`); return page
    }))
    const requests: string[] = []
    for (const page of pages) page.on('request', request => { if (request.url().endsWith('/api/ready')) requests.push(request.url()) })
    await Promise.all(pages.map(start))
    await Promise.all(pages.map(page => playing(page, 4)))
    const states = await Promise.all(pages.map(roomState))
    expect(new Set(states.map(state => state.room?.id)).size).toBe(1)
    expect(states[0].players.map(player => player.nickname).sort()).toEqual(['QuickHuman0', 'QuickHuman1', 'QuickHuman2', 'QuickHuman3'])
    expect(requests).toHaveLength(0)
    for (const page of pages) expect((await roomAPI(page, '/api/rooms/leave', { forfeit: true })).status).toBe(200)
  } finally { await context.close() }
})

test('cancel refunds exactly once and stale start or cancel cannot affect the next search', async ({ page }) => {
  await login(page, 'QuickCancel')
  let holdRefresh = false
  let releaseRefresh: () => void = () => {}
  let markHeld: () => void = () => {}
  const refreshGate = new Promise<void>(resolve => { releaseRefresh = resolve })
  const refreshHeld = new Promise<void>(resolve => { markHeld = resolve })
  await page.route('**/api/state', async route => {
    if (!holdRefresh) { await route.continue(); return }
    const response = await route.fetch()
    markHeld(); await refreshGate
    await route.fulfill({ response })
  })
  const before = await roomState(page)
  await start(page)
  await expect.poll(async () => (await roomState(page)).quick_search?.search_id).toBeTruthy()
  const first = (await roomState(page)).quick_search!.search_id
  const close = modal(page).getByRole('button', { name: 'Закрыть поиск', exact: true })
  await expect(close).toBeEnabled()
  await expect(modal(page).getByRole('heading')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(close).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(modal(page).getByRole('button', { name: 'Отменить поиск', exact: true })).toBeFocused()
  holdRefresh = true
  const canceled = page.waitForResponse(response => response.url().endsWith('/api/rooms/quick/cancel') && response.request().method() === 'POST')
  try {
    await page.keyboard.press('Escape')
    expect((await canceled).status()).toBe(200)
    await refreshHeld
    await expect(modal(page)).toBeVisible()
    await expect(modal(page).getByRole('status')).toContainText('Отменяем поиск')
  } finally { holdRefresh = false; releaseRefresh() }
  await expect(modal(page)).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Быстрая игра · 3 энергии', exact: true })).toBeFocused()
  expect((await roomState(page)).profile.energy).toBe(before.profile.energy)
  expect((await roomAPI(page, '/api/rooms/quick', { search_id: first, location_code: 'fields' })).status).toBe(409)
  await start(page)
  await expect.poll(async () => {
    const searchID = (await roomState(page)).quick_search?.search_id
    return !!searchID && searchID !== first
  }).toBe(true)
  const current = await roomState(page)
  expect((await roomAPI(page, '/api/rooms/quick', { location_code: 'fields', search_id: current.quick_search!.search_id })).status).toBe(200)
  expect((await roomAPI(page, '/api/rooms/quick', { search_id: current.quick_search!.search_id })).status).toBe(409)
  expect((await roomAPI(page, '/api/rooms/quick/cancel', { search_id: first })).status).toBe(200)
  expect((await roomState(page)).quick_search?.search_id).toBe(current.quick_search!.search_id)
  expect((await roomState(page)).profile.energy).toBe(current.profile.energy)
  await modal(page).getByRole('button', { name: 'Отменить поиск' }).click()
  await expect(modal(page)).toHaveCount(0)
  expect((await roomState(page)).profile.energy).toBe(before.profile.energy)
})

test('two humans receive only two staggered bots and cancellation releases an admitted bot reservation', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL })
  try {
    const first = await context.newPage(), second = await context.newPage()
    await login(first, 'QuickPairA'); await login(second, 'QuickPairB')
    await Promise.all([start(first), start(second)])
    await expect.poll(async () => (await roomState(first)).players.length, { intervals: [100] }).toBe(2)
    const early = await roomState(first)
    expect(early.players.map(player => player.nickname).sort()).toEqual(['QuickPairA', 'QuickPairB'])
    await playing(first, 4)
    const complete = await roomState(second)
    expect(complete.room?.id).toBe(early.room?.id)
    expect(complete.players.filter(player => !player.nickname.startsWith('QuickPair'))).toHaveLength(2)
    const roomID = complete.room!.id
    expect(roomID).toMatch(/^[a-f0-9-]{36}$/i)
    const botIssueTimes = () => sql<number[]>(`SELECT coalesce(json_agg(
      extract(epoch FROM (not_before - (SELECT min(started_at) FROM quick_search_attempts WHERE room_id='${roomID}'))) * 1000
      ORDER BY not_before),'[]'::json) FROM bot_assignments WHERE room_id='${roomID}' AND status IN ('admitted','playing','postmatch','finished')`)
    await expect.poll(() => botIssueTimes().length).toBe(2)
    const assignments = botIssueTimes()
    expect(assignments[0]).toBeGreaterThanOrEqual(4500)
    expect(assignments[1] - assignments[0]).toBeGreaterThanOrEqual(4000)
    for (const page of [first, second]) expect((await roomAPI(page, '/api/rooms/leave', { forfeit: true })).status).toBe(200)

    const cancel = await context.newPage()
    await login(cancel, 'QuickCancelBot')
    const before = await roomState(cancel)
    await start(cancel)
    await expect.poll(async () => (await roomState(cancel)).players.length, { timeout: 9000, intervals: [100] }).toBe(2)
    const botName = (await roomState(cancel)).players.find(player => player.nickname !== 'QuickCancelBot')!.nickname
    // A read-only query verifies real bot accounting; it never prepares gameplay.
    const escapedName = botName.replaceAll("'", "''")
    const reserved = () => sql<number>(`SELECT to_json(e.reserved_units) FROM profile_energy e JOIN profiles p ON p.id=e.profile_id WHERE p.nickname_display='${escapedName}' AND p.is_bot`)
    await expect.poll(reserved).toBe(3)
    await modal(cancel).getByRole('button', { name: 'Отменить поиск' }).click()
    await expect(modal(cancel)).toHaveCount(0)
    expect((await roomState(cancel)).profile.energy).toBe(before.profile.energy)
    await expect.poll(reserved, { timeout: 5000 }).toBe(0)
  } finally { await context.close() }
})

test('after all quick participants forfeit a new search preserves the played entry cost', async ({ browser, baseURL }, info) => {
  const context = await browser.newContext({ baseURL })
  try {
    const pages = await Promise.all(Array.from({ length: 4 }, async (_, i) => {
      const page = await context.newPage(); await login(page, `QuickForfeit${i}`); return page
    }))
    const page = pages[0], link = observe(page), before = await roomState(page)
    await Promise.all(pages.map(start))
    await Promise.all(pages.map(value => playing(value, 4)))
    const played = await roomState(page), matchID = link.latest()!.match_id
    const priorID = played.quick_search!.search_id
    await confirmForfeit(page)
    for (const other of pages.slice(1)) expect((await roomAPI(other, '/api/rooms/leave', { forfeit: true })).status).toBe(200)
    await expect.poll(() => sql<string>(`SELECT to_json(state) FROM matches WHERE id='${matchID}'`)).toBe('finished')
    await expect.poll(async () => {
      const state = await roomState(page)
      return { room: state.room, search: state.quick_search }
    }).toEqual({ room: null, search: null })
    expect((await roomState(page)).profile.energy).toBe(before.profile.energy - 3)
    const result = page.getByRole('region', { name: 'Итоги матча', exact: true })
    await expect(result.getByRole('heading', { name: 'Добровольный выход', exact: true })).toBeVisible()
    await expect(page.locator('[data-result-match]')).toHaveAttribute('data-result-match', matchID)
    await result.getByRole('button', { name: 'Ещё матч · 3 энергии', exact: true }).click()
    await expect(modal(page)).toBeVisible()
    await expect.poll(async () => (await roomState(page)).quick_search?.status).toBe('searching')
    const nextID = (await roomState(page)).quick_search!.search_id
    expect(nextID).not.toBe(priorID)
    expect((await roomAPI(page, '/api/rooms/quick', { search_id: priorID, location_code: 'fields' })).status).toBe(409)
    await modal(page).getByRole('button', { name: 'Отменить поиск' }).click()
    await expect(modal(page)).toHaveCount(0)
    expect((await roomState(page)).profile.energy).toBe(before.profile.energy - 3)
    await info.attach('forfeit-then-search', { contentType: 'application/json', body: JSON.stringify({ matchID, priorID, nextID, energyBefore: before.profile.energy, energyAfter: (await roomState(page)).profile.energy }) })
  } finally { await context.close() }
})

test('lost start response and page reload recover the same search and energy reservation', async ({ page }) => {
  await page.addInitScript(() => Object.defineProperty(crypto, 'randomUUID', { value: undefined, configurable: true }))
  await login(page, 'QuickReload')
  let requestID = ''
  await page.route('**/api/rooms/quick', async route => {
    requestID = (route.request().postDataJSON() as { search_id: string }).search_id
    const response = await route.fetch()
    expect(response.status()).toBe(200)
    await route.abort('connectionreset')
  }, { times: 1 })
  await start(page)
  await expect.poll(async () => (await roomState(page)).quick_search?.search_id).toBeTruthy()
  const accepted = await roomState(page)
  expect(accepted.quick_search?.search_id).toBe(requestID)
  expect(requestID).toMatch(/^[a-f\d]{8}-[a-f\d]{4}-4[a-f\d]{3}-[89ab][a-f\d]{3}-[a-f\d]{12}$/i)
  await page.reload()
  await expect(modal(page)).toBeVisible()
  expect((await roomState(page)).quick_search?.search_id).toBe(requestID)
  expect((await roomState(page)).profile.energy).toBe(accepted.profile.energy)
  await modal(page).getByRole('button', { name: 'Отменить поиск' }).click()
  await expect(modal(page)).toHaveCount(0)
  expect((await roomState(page)).room).toBeNull()
})

test('friends remain isolated while quick play fills and bot profiles reject public login', async ({ browser, baseURL, playwright }) => {
  const context = await browser.newContext({ baseURL })
  const outsider = await playwright.request.newContext({ baseURL })
  try {
    const friend = await context.newPage(), quick = await context.newPage()
    await login(friend, 'QuickFriend'); await login(quick, 'QuickIsolated')
    const roomID = await createRoom(friend, 'Только друзья', 'friends')
    await start(quick)
    await playing(quick, 4)
    expect((await roomState(friend)).room?.id).toBe(roomID)
    expect((await roomState(friend)).players.map(value => value.nickname)).toEqual(['QuickFriend'])
    const quickID = (await roomState(quick)).room!.id
    const rooms = await roomAPI(friend, '/api/rooms')
    expect(rooms.body.rooms.some((room: { id: string }) => room.id === quickID)).toBe(false)
    const bot = sql<string>(`SELECT to_json(p.nickname_display) FROM profiles p WHERE p.is_bot
      AND NOT EXISTS (SELECT 1 FROM bot_assignments a WHERE a.profile_id=p.id) ORDER BY p.id LIMIT 1`)
    expect((await outsider.post('/api/login', { data: { nickname: bot } })).status()).toBe(403)
    expect((await outsider.post('/api/login', { data: { nickname: bot, is_bot: true } })).status()).toBeGreaterThanOrEqual(400)
    expect(JSON.stringify(await roomState(quick))).not.toMatch(/is_bot|bot_profile|assignment_id|ticket/)
    expect((await roomAPI(quick, '/api/rooms/leave', { forfeit: true })).status).toBe(200)
    expect((await roomAPI(friend, '/api/rooms/leave', {})).status).toBe(200)
  } finally { await outsider.dispose(); await context.close() }
})

test('unavailable bot process ends search with a refund and recovery permits a new battle', async ({ page }) => {
  test.setTimeout(120_000)
  const pid = Number(process.env.PLAYABLE_BOTS_PID)
  if (!Number.isInteger(pid) || pid < 2) throw new Error('Missing owned bot service PID')
  await login(page, 'QuickRecovery')
  const before = await roomState(page)
  process.kill(pid, 'SIGSTOP')
  try {
    await start(page)
    await expect(modal(page).getByRole('button', { name: 'Искать снова' })).toBeVisible({ timeout: 60_000 })
    await expect(modal(page).getByRole('alert')).not.toBeEmpty()
    expect((await roomState(page)).profile.energy).toBe(before.profile.energy)
    expect((await roomState(page)).profile.ready).toBe(false)
  } finally { process.kill(pid, 'SIGCONT') }
  await modal(page).getByRole('button', { name: 'Искать снова' }).click()
  // Older assignments may still be reconciling after the executor resumes.
  // The accepted deadline permits a real 2–3-player fallback here; nominal
  // four-player admission is asserted by the separate solo/pair/human cases.
  await expect(page.locator('.game')).toHaveAttribute('data-phase', 'playing', { timeout: 30_000 })
  await expect.poll(() => page.locator('.hero').count()).toBeGreaterThanOrEqual(2)
  expect(await page.locator('.hero').count()).toBeLessThanOrEqual(4)
  await expect(modal(page)).toHaveCount(0)
  expect((await roomAPI(page, '/api/rooms/leave', { forfeit: true })).status).toBe(200)
})

// This last case replaces only the runner-owned bot process. The replacement
// gets service credentials and the game URL, never the test database DSN.
test('bot process restart recovers admitted accounts and their real battle commands', async ({ page }, info) => {
  const oldPID = Number(process.env.PLAYABLE_BOTS_PID), binary = process.env.PLAYABLE_BOTS_BINARY
  if (!Number.isInteger(oldPID) || oldPID < 2 || !binary?.includes('bombers-playable-smoke.')) throw new Error('Missing owned bot process')
  let child: ChildProcess | undefined
  const output: Buffer[] = []
  const replacementPIDs: number[] = []
  const launch = () => {
    const launched = spawn(binary, [], { env: {
      BOMBERS_BOTS_LISTEN_ADDR: process.env.PLAYABLE_BOTS_ADDR,
      BOMBERS_GAME_BASE_URL: process.env.PLAYABLE_GAME_ORIGIN,
      BOMBERS_BOTS_CONTROL_TOKEN: process.env.PLAYABLE_BOTS_CONTROL_TOKEN,
      BOMBERS_BOTS_GAME_TOKEN: process.env.PLAYABLE_BOTS_GAME_TOKEN,
    }, stdio: ['ignore', 'pipe', 'pipe'] })
    launched.stdout!.on('data', chunk => output.push(Buffer.from(chunk)))
    launched.stderr!.on('data', chunk => output.push(Buffer.from(chunk)))
    if (launched.pid) replacementPIDs.push(launched.pid)
    return launched
  }
  const link = observe(page)
  await login(page, 'QuickRestart')
  const count = sql<number>('SELECT to_json(count(*)) FROM profiles WHERE is_bot')
  await start(page)
  await expect.poll(async () => (await roomState(page)).players.length, { timeout: 9000, intervals: [100] }).toBe(2)
  const initial = await roomState(page)
  const admitted = initial.players.find(player => player.nickname !== 'QuickRestart')!.nickname
  try {
    process.kill(oldPID, 'SIGKILL')
    child = launch()
    await playing(page, 4)
    expect((await roomState(page)).room?.id).toBe(initial.room!.id)
    await expect.poll(() => link.moved.has(admitted), { timeout: 15_000 }).toBe(true)
    const beforeRestart = link.latest()!
    const runningBots = beforeRestart.players.filter(player => player.name !== 'QuickRestart' && player.alive)
    expect(runningBots.length).toBeGreaterThan(0)
    const killed = new Promise(resolve => child!.once('exit', resolve))
    child.kill('SIGKILL'); await killed
    child = launch()
    // Cursor must advance beyond the pre-crash value: old held movement alone
    // would not prove that the new external process regained actual control.
    await expect.poll(() => link.latest()?.players.some(player => runningBots.some(previous =>
      previous.name === player.name && player.cursor > previous.cursor + 4 &&
      Math.abs(player.x - previous.x) + Math.abs(player.y - previous.y) > .25)), { timeout: 15_000 }).toBe(true)
    expect(sql<number>('SELECT to_json(count(*)) FROM profiles WHERE is_bot')).toBe(count)
    expect((await roomAPI(page, '/api/rooms/leave', { forfeit: true })).status).toBe(200)
    await info.attach('restart-evidence', { contentType: 'application/json', body: JSON.stringify({ oldPID, replacementPIDs, roomID: initial.room!.id, admitted, moved: [...link.moved], profiles: count,
      beforeRestart: runningBots.map(({ name, cursor, x, y }) => ({ name, cursor, x, y })),
      afterRestart: link.latest()?.players.map(({ name, cursor, x, y }) => ({ name, cursor, x, y })) }) })
  } finally {
    if (child && child.exitCode === null && child.signalCode === null) {
      const exited = new Promise(resolve => child!.once('exit', resolve))
      child.kill('SIGTERM')
      const limit = setTimeout(() => child?.kill('SIGKILL'), 5000)
      try { await exited } finally { clearTimeout(limit) }
    }
    await info.attach('restarted-bot-service.log', { contentType: 'text/plain', body: Buffer.concat(output) })
  }
})
