import { fundTestProfile } from './economy-fixtures'
import { execFile } from 'node:child_process'
import { monitorEventLoopDelay } from 'node:perf_hooks'
import { promisify } from 'node:util'
import { expect, test, type BrowserContext, type Page, type WebSocketRoute } from '@playwright/test'
import { battle, closePanels, confirmForfeit, createRoom, equipShopItem, groupRoom, openGear, openRooms, roomAPI, roomState, selectShopItem } from './rooms-helpers'
import { expectLoggedIn, login, submitNickname } from './ui-helpers'

async function purchaseAndEquip(page: Page, nickname: string, code: 'smoke' | 'dynamite') {
  fundTestProfile(nickname, { crystals: 1 })
  await openGear(page)
  await page.locator('.shop-exchange summary').click()
  await page.locator('[data-offer="small-gold"]').getByRole('button').click()
  await expect(page.locator('.shop-balance')).toContainText('100 золота')
  await selectShopItem(page, code)
  await page.locator(`[data-offer="${code}"]`).getByRole('button', { name: 'Купить', exact: true }).click()
  await expect(page.locator(`[data-offer="${code}"]`)).toContainText('1 применение за матч')
  await equipShopItem(page, code)
  await closePanels(page)
}

const result = (page: Page) => page.getByRole('region', { name: 'Итоги матча', exact: true })

type Frame = { type: string; match_id: string; sequence: number; phase: string; players: { name: string; x: number; y: number; health: number; alive: boolean; held: string[] }[]; equipment: { items: { code: string; uses: number }[] } }
async function transport(context: BrowserContext) {
  let disconnected = false
  let latest: Frame | undefined
  const sent: { type: string }[] = []
  const pairs = new Set<{ page: WebSocketRoute; server: WebSocketRoute }>()
  await context.routeWebSocket(url => url.pathname.endsWith('/ws'), page => {
    if (disconnected) { void page.close({ code: 1001 }); return }
    const server = page.connectToServer()
    const pair = { page, server }; pairs.add(pair)
    page.onMessage(message => { sent.push(JSON.parse(message.toString())); server.send(message) })
    server.onMessage(message => {
      const value = JSON.parse(message.toString()) as Frame
      if (value.type === 'snapshot') latest = value
      page.send(message)
    })
    page.onClose((code, reason) => { pairs.delete(pair); void server.close({ code, reason }) })
    server.onClose((code, reason) => { pairs.delete(pair); void page.close({ code, reason }) })
  })
  return {
    frame: () => latest,
    sent,
    async disconnect() {
      disconnected = true
      await context.setOffline(true)
      for (const pair of pairs) {
        await pair.page.close({ code: 1001, reason: 'test connection loss' })
        await pair.server.close({ code: 1001, reason: 'test connection loss' })
      }
      pairs.clear()
    },
    async reconnect() { disconnected = false; await context.setOffline(false) },
  }
}

const execFileAsync = promisify(execFile)

async function stored(name: string) {
  const url = new URL(process.env.PLAYABLE_SQL_URL ?? '')
  if (!/^\/bombers_smoke_\d+_\d+$/.test(url.pathname) || !['127.0.0.1', 'localhost'].includes(url.hostname) || !/^Recovery[A-Za-z]+$/.test(name)) throw new Error('Recovery SQL requires this run’s isolated fixture')
  const query = `SELECT json_build_object('energy',e.units,'reserved',e.reserved_units,'crystals',w.balance,'experience',p.experience,'active_sessions',(SELECT count(*) FROM sessions s WHERE s.profile_id=p.id AND ended_at IS NULL)) FROM profiles p JOIN profile_energy e ON e.profile_id=p.id JOIN wallets w ON w.profile_id=p.id AND w.currency='crystal' WHERE p.nickname_display='${name}'`
  const { stdout } = await execFileAsync(process.env.PLAYABLE_PSQL_BIN ?? 'psql', ['-X', '-q', '-t', '-A', '-v', 'ON_ERROR_STOP=1', '-c', query], {
    encoding: 'utf8', env: { ...process.env, PGHOST: url.hostname, PGPORT: url.port, PGUSER: decodeURIComponent(url.username), PGPASSWORD: decodeURIComponent(url.password), PGDATABASE: url.pathname.slice(1), PGSSLMODE: url.searchParams.get('sslmode') ?? 'prefer', PGOPTIONS: '-c default_transaction_read_only=on' },
  })
  return JSON.parse(stdout.trim()) as { energy: number; reserved: number; crystals: number; experience: number; active_sessions: number }
}

test('temporary HTTP failure retains the profile and catalog retries after its first failure', async ({ page }) => {
  let catalogRequests = 0
  await page.route('**/api/catalog', async route => {
    if (++catalogRequests === 1) await route.fulfill({ status: 503, contentType: 'text/html', body: 'temporarily unavailable' })
    else await route.continue()
  })
  await login(page, 'RecoveryCatalog')
  await openGear(page)
  await expect(page.getByRole('region', { name: 'Магазин', exact: true })).toBeVisible()
  expect(catalogRequests).toBe(2)
  await closePanels(page)
  let failures = 0
  await page.route('**/api/state', async route => {
    if (++failures <= 2) await route.fulfill({ status: 503, contentType: 'application/json', body: JSON.stringify({ error: 'Временный сбой хранилища.', code: 'session_unavailable' }) })
    else await route.continue()
  })
  const outage = page.getByRole('alert').filter({ hasText: 'Временный сбой хранилища.' })
  await expect(outage).toBeVisible()
  await expectLoggedIn(page, 'RecoveryCatalog')
  await expect(page.locator('#nick')).toHaveCount(0)
  await expect(outage).toHaveCount(0)
  failures = 0
  const relogins: string[] = []
  page.on('request', request => { if (request.url().endsWith('/api/login')) relogins.push(request.url()) })
  await page.reload()
  await expect(page.getByRole('status', { name: 'Состояние соединения' })).toContainText('Сервер временно недоступен')
  await expectLoggedIn(page, 'RecoveryCatalog')
  expect(relogins).toEqual([])
  await expect(page.locator('#nick')).toHaveCount(0)
  expect(await stored('RecoveryCatalog')).toMatchObject({ crystals: 0, active_sessions: 1 })
})

test('short disconnect preserves the live match, damage and spent item; reload and duplicate tab preserve one controller', async ({ browser, baseURL }, info) => {
  const firstContext = await browser.newContext({ baseURL }), secondContext = await browser.newContext({ baseURL })
  try {
    const link = await transport(firstContext)
    const first = await firstContext.newPage(), second = await secondContext.newPage()
    await login(first, 'RecoveryAlpha'); await login(second, 'RecoveryBravo')
    await purchaseAndEquip(first, 'RecoveryAlpha', 'smoke')
    await groupRoom([first, second])
    for (const page of [first, second]) await page.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(first, 2); await battle(second, 2)
    const kit = first.locator('.battle-item')
    await expect(kit).toHaveAttribute('data-item-state', 'ready')
    await expect(kit).toContainText('Дым')
    await first.getByRole('button', { name: 'Применить предмет', exact: true }).click()
    await expect(kit).toHaveAttribute('data-item-state', 'exhausted')
    await expect(kit).toContainText('0/1')
    await first.bringToFront(); await first.keyboard.press('Space')
    await expect(first.locator('[data-hud="health"]')).toContainText('10/15', { timeout: 5000 })
    const matchID = link.frame()!.match_id
    const before = await stored('RecoveryAlpha')
    const direction = link.frame()!.players.find(player => player.name === 'RecoveryAlpha')!.x > 8 ? 'left' : 'right'
    const key = direction === 'left' ? 'ArrowLeft' : 'ArrowRight'
    await first.keyboard.down(key)
    try { await expect.poll(() => link.frame()?.players.find(player => player.name === 'RecoveryAlpha')?.held).toContain(direction) }
    catch (error) { await info.attach('movement-trace', { body: JSON.stringify({ sent: link.sent, frame: link.frame() }), contentType: 'application/json' }); throw error }
    await link.disconnect()
    await expect(first.locator('.game')).toHaveAttribute('data-connection', 'offline')
    await expect(first.getByRole('status', { name: 'Состояние соединения' })).toContainText('Отключение не ставит матч на паузу')
    await expect(first.getByRole('button', { name: 'Бомба', exact: true })).toBeDisabled()
    await expect(kit.getByRole('button', { name: 'Применить предмет', exact: true })).toHaveCount(0)
    const bombsSent = link.sent.filter(value => value.type === 'bomb').length
    await first.keyboard.up(key); await first.keyboard.press('Space'); await first.keyboard.press('KeyX')
    await first.screenshot({ path: info.outputPath('offline-last-state.png'), fullPage: true })
    await second.waitForTimeout(1200)
    await link.reconnect()
    await expect(first.locator('.game')).toHaveAttribute('data-connection', 'connected')
    await expect.poll(() => link.frame()?.players.find(player => player.name === 'RecoveryAlpha')?.held).toEqual([])
    expect(link.frame()?.match_id).toBe(matchID)
    expect(link.sent.filter(value => value.type === 'bomb').length).toBe(bombsSent)
    await expect(first.locator('[data-hud="health"]')).toContainText('10/15')
    await expect(kit).toHaveAttribute('data-item-state', 'exhausted')
    await expect(kit).toContainText('0/1')
    expect(await stored('RecoveryAlpha')).toEqual(before)
    await first.reload()
    await expect(first.locator('.game')).toHaveAttribute('data-connection', 'connected')
    expect(link.frame()?.match_id).toBe(matchID)
    await expect(first.locator('[data-hud="health"]')).toContainText('10/15')
    const tabID = await first.evaluate(() => sessionStorage.getItem('bombers-playable-tab-context'))
    const duplicate = await firstContext.newPage()
    await duplicate.addInitScript(value => sessionStorage.setItem('bombers-playable-tab-context', value!), tabID)
    await duplicate.goto('/')
    await expect(duplicate.locator('.game')).toHaveAttribute('data-connection', 'conflict')
    await expect(duplicate.getByRole('button', { name: 'Выйти', exact: true })).toBeDisabled()
    await expect(first.locator('.game')).toHaveAttribute('data-connection', 'connected')
    await duplicate.screenshot({ path: info.outputPath('duplicate-controller.png'), fullPage: true })
    await first.close()
    await duplicate.getByRole('button', { name: 'Подключиться здесь', exact: true }).click()
    await expect(duplicate.locator('.game')).toHaveAttribute('data-connection', 'connected')
    expect(link.frame()?.match_id).toBe(matchID)
    await expect(duplicate.locator('[data-hud="health"]')).toContainText('10/15')
    expect(await stored('RecoveryAlpha')).toEqual(before)

    const blocked = await firstContext.newPage()
    await blocked.addInitScript(value => sessionStorage.setItem('bombers-playable-tab-context', value!), tabID)
    await blocked.goto('/')
    await expect(blocked.locator('.game')).toHaveAttribute('data-connection', 'conflict')
    await expect(duplicate.locator('.game')).toHaveAttribute('data-connection', 'connected')
    await confirmForfeit(second)
    await expect(result(blocked).getByRole('heading', { name: 'Победа', exact: true })).toBeVisible({ timeout: 8_000 })
    await expect(blocked.locator('[data-result-match]')).toHaveAttribute('data-result-match', matchID)
    await result(blocked).getByRole('button', { name: 'В комнату', exact: true }).click()
    const [ready] = await Promise.all([
      blocked.waitForResponse(response => response.url().endsWith('/api/ready') && response.request().method() === 'POST'),
      blocked.getByRole('button', { name: 'Готов', exact: true }).click(),
    ])
    expect(ready.status()).toBe(200)
    await expect(blocked.getByRole('button', { name: 'Готовность принята', exact: true })).toBeVisible()
  } finally { await firstContext.close(); await secondContext.close() }
})

test('death during a short disconnect returns as a spectator without revival or item refill', async ({ browser, baseURL }, info) => {
  const contexts = await Promise.all([0, 1, 2].map(() => browser.newContext({ baseURL })))
  try {
    const link = await transport(contexts[0])
    const pages = await Promise.all(contexts.map(context => context.newPage()))
    const [dead, survivor] = pages
    for (const [index, page] of pages.entries()) await login(page, ['RecoveryDead', 'RecoveryAlive', 'RecoveryThird'][index])
    await purchaseAndEquip(dead, 'RecoveryDead', 'dynamite')
    await groupRoom(pages)
    for (const page of pages) await page.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(dead, 3)
    const kit = dead.locator('.battle-item')
    await expect(kit).toHaveAttribute('data-item-state', 'ready')
    await expect(kit).toContainText('Динамит')
    await dead.getByRole('button', { name: 'Применить предмет', exact: true }).click()
    await expect(dead.locator('.dynamite')).toBeVisible()
    const match = link.frame()!.match_id
    await link.disconnect()
    await expect(survivor.locator('.hero-dead', { hasText: 'RecoveryDead' })).toBeVisible({ timeout: 6000 })
    await link.reconnect()
    await expect(dead.locator('.game')).toHaveAttribute('data-connection', 'connected')
    await expect(dead.getByRole('status', { name: 'Наблюдение', exact: true })).toContainText('Вы выбыли')
    await expect(kit.getByRole('button', { name: 'Применить предмет', exact: true })).toHaveCount(0)
    expect(link.frame()?.match_id).toBe(match)
    expect(link.frame()?.players.find(player => player.name === 'RecoveryDead')?.alive).toBe(false)
    await expect(kit).toHaveAttribute('data-item-state', 'exhausted')
    await expect(kit).toContainText('0/1')
    await dead.screenshot({ path: info.outputPath('reconnected-spectator.png'), fullPage: true })
  } finally { for (const context of contexts) await context.close() }
})

test('over 30 seconds without HTTP or WS expires the session: prestart refund and live technical defeat stay distinct', async ({ browser, baseURL }, info) => {
  const contexts = await Promise.all([0, 1, 2].map(() => browser.newContext({ baseURL })))
  const timeline: object[] = []
  const record = (value: object) => { timeline.push({ at: Date.now(), ...value }); if (timeline.length > 256) timeline.shift() }
  const nodeDelay = monitorEventLoopDelay({ resolution: 20 })
  nodeDelay.enable()
  let timingPage: Page | undefined
  try {
    await contexts[2]!.addInitScript(() => {
      const limit = 96
      const timing = {
        timeOriginMS: performance.timeOrigin,
        longTaskSupported: PerformanceObserver.supportedEntryTypes.includes('longtask'),
        longTaskCount: 0, longestTaskMS: 0, longTasks: [] as { startMS: number; durationMS: number }[],
        stateFetchCount: 0, stateFetchFailures: 0,
        stateFetches: [] as { startMS: number; settledMS: number; status?: number; error?: string }[],
      }
      ;(window as unknown as { __recoveryTiming: typeof timing }).__recoveryTiming = timing
      if (timing.longTaskSupported) {
        const observer = new PerformanceObserver(list => {
          for (const entry of list.getEntries()) {
            timing.longTaskCount++
            timing.longestTaskMS = Math.max(timing.longestTaskMS, entry.duration)
            timing.longTasks.push({ startMS: entry.startTime, durationMS: entry.duration })
            if (timing.longTasks.length > limit) timing.longTasks.shift()
          }
        })
        observer.observe({ type: 'longtask', buffered: true })
      }
      const originalFetch = window.fetch
      window.fetch = function (this: Window, ...args: Parameters<typeof fetch>): ReturnType<typeof fetch> {
        const startMS = performance.now()
        const response = Reflect.apply(originalFetch, this, args) as ReturnType<typeof fetch>
        let url: string
        try {
          const input = args[0]
          url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, location.href).pathname
        } catch { return response }
        if (!url.endsWith('/api/state')) return response
        timing.stateFetchCount++
        void response.then(value => {
          timing.stateFetches.push({ startMS, settledMS: performance.now(), status: value.status })
          if (timing.stateFetches.length > limit) timing.stateFetches.shift()
        }, error => {
          timing.stateFetchFailures++
          timing.stateFetches.push({ startMS, settledMS: performance.now(), error: error instanceof Error ? error.name : 'unknown' })
          if (timing.stateFetches.length > limit) timing.stateFetches.shift()
        })
        return response
      }
    })
    const prestart = await transport(contexts[0]), live = await transport(contexts[1])
    const [waiting, lost, winner] = await Promise.all(contexts.map(context => context.newPage()))
    timingPage = winner
    let latestWinnerFrame: unknown, lastFrameAt = 0
    winner.on('pageerror', error => record({ type: 'pageerror', message: error.message }))
    winner.on('console', message => { if (message.type() === 'error') record({ type: 'consoleerror', message: message.text() }) })
    winner.on('websocket', socket => socket.on('framereceived', event => {
      try {
        const frame = JSON.parse(event.payload.toString())
        if (frame.type !== 'snapshot') return
        latestWinnerFrame = { match_id: frame.match_id, server_epoch_id: frame.server_epoch_id, sequence: frame.sequence, at_us: frame.at_us, produced_at_ms: frame.produced_at_ms, phase: frame.phase,
          players: frame.players.map((player: { name: string; alive: boolean; health: number }) => ({ name: player.name, alive: player.alive, health: player.health })) }
        if (Date.now() - lastFrameAt >= 1000 || frame.phase !== 'playing') { record({ type: 'ws', frame: latestWinnerFrame }); lastFrameAt = Date.now() }
      } catch { /* Preserve the original assertion if a socket ends during capture. */ }
    }))
    winner.on('response', async response => {
      if (!response.url().endsWith('/api/state')) return
      try {
        const body = await response.json()
        record({ type: 'http', status: response.status(), phase: body.phase, ready: body.profile?.ready, experience: body.profile?.experience,
          auto: body.auto_ready_remaining_ms, room: body.room?.id, last_result: body.last_result?.match_id })
      } catch { /* The test may already be closing the page. */ }
    })
    await login(waiting, 'RecoveryWaiting'); await login(lost, 'RecoveryExpired'); await login(winner, 'RecoveryWinner')
    await createRoom(waiting)
    await waiting.getByRole('button', { name: 'Готов', exact: true }).click()
    await expect.poll(async () => (await stored('RecoveryWaiting')).reserved).toBe(3)
    await groupRoom([lost, winner])
    for (const page of [lost, winner]) await page.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(lost, 2)
    await expect.poll(() => live.frame()?.match_id).toBeTruthy()
    const matchID = live.frame()!.match_id
    record({ type: 'disconnect' })
    await prestart.disconnect(); await live.disconnect()
    await expect.poll(async () => (await stored('RecoveryWaiting')).active_sessions, { timeout: 36_000, intervals: [1000] }).toBe(0)
    await expect.poll(async () => (await stored('RecoveryExpired')).active_sessions, { timeout: 5000 }).toBe(0)
    expect(await stored('RecoveryWaiting')).toMatchObject({ energy: 40, reserved: 0, crystals: 0, experience: 0 })
    expect(await stored('RecoveryExpired')).toMatchObject({ energy: 37, reserved: 0, crystals: 0, experience: 0 })
    record({ type: 'expiry-observed', lost: await stored('RecoveryExpired') })
    try {
      await expect(result(winner).getByRole('heading', { name: 'Победа', exact: true })).toBeVisible({ timeout: 8000 })
      const saved = await roomAPI(winner, `/api/results/${matchID}`)
      expect(saved.status).toBe(200)
      expect(saved.body.participants).toEqual(expect.arrayContaining([expect.objectContaining({ nickname: 'RecoveryExpired', outcome: 'technical_defeat', xp: 0 })]))
      record({ type: 'results-visible', matchID })
    } catch (error) {
      record({ type: 'assertion-failed', frame: latestWinnerFrame, state: await roomAPI(winner, '/api/state'),
        dom: await winner.evaluate(() => ({ phase: document.querySelector('.game')?.getAttribute('data-phase'), connection: document.querySelector('.game')?.getAttribute('data-connection'),
          visibility: document.visibilityState, resultMatch: document.querySelector('[data-result-match]')?.getAttribute('data-result-match'), now: Date.now() })) })
      throw error
    }
    await prestart.reconnect(); await live.reconnect()
    for (const page of [waiting, lost]) {
      await expect(page.locator('#nick')).toBeVisible()
      await expect(page.getByRole('status')).toContainText('Сессия завершена')
    }
    await lost.screenshot({ path: info.outputPath('expired-session.png'), fullPage: true })
    expect(await submitNickname(lost, 'RecoveryExpired')).toBe(200)
    await expect(result(lost).getByRole('heading', { name: 'Техническое поражение', exact: true })).toBeVisible()
    expect((await roomState(lost)).last_result).toMatchObject({ match_id: matchID, outcome: 'technical_defeat', xp: 0 })
    expect(await stored('RecoveryExpired')).toMatchObject({ crystals: 0, experience: 0, active_sessions: 1 })
    await login(waiting, 'RecoveryWaiting')
    await openRooms(waiting)
    await expect(waiting.getByRole('region', { name: 'Список комнат', exact: true })).toBeVisible()
    expect((await roomAPI(waiting, '/api/state')).body.last_result).toBeFalsy()
    expect(await stored('RecoveryWaiting')).toMatchObject({ energy: 40, reserved: 0, crystals: 0, active_sessions: 1 })
  } finally {
    nodeDelay.disable()
    const ms = (nanoseconds: number) => Number.isFinite(nanoseconds) ? Math.round(nanoseconds / 1_000) / 1_000 : null
    const browserTiming = timingPage && !timingPage.isClosed()
      ? await Promise.race([
        timingPage.evaluate(() => (window as unknown as { __recoveryTiming?: object }).__recoveryTiming ?? { unavailable: 'not initialized' })
          .catch(error => ({ unavailable: String(error) })),
        new Promise<object>(resolve => setTimeout(() => resolve({ unavailable: 'capture timed out' }), 2_000)),
      ])
      : { unavailable: 'page closed before capture' }
    await info.attach('expiry-runtime-timing', { contentType: 'application/json', body: JSON.stringify({
      nodeEventLoopDelay: { samples: nodeDelay.count, resolutionMS: 20, minMS: nodeDelay.count ? ms(nodeDelay.min) : null,
        meanMS: nodeDelay.count ? ms(nodeDelay.mean) : null, p95MS: nodeDelay.count ? ms(nodeDelay.percentile(95)) : null,
        p99MS: nodeDelay.count ? ms(nodeDelay.percentile(99)) : null, maxMS: nodeDelay.count ? ms(nodeDelay.max) : null },
      browser: browserTiming,
    }, null, 2) })
    await info.attach('expiry-to-results-timeline', { contentType: 'application/json', body: JSON.stringify(timeline, null, 2) })
    for (const context of contexts) await context.close()
  }
})

test('state polling makes progress when each real HTTP response takes longer than the polling interval', async ({ page }) => {
  await login(page, 'RecoverySlowHTTP')
  await page.route('**/api/state', async route => {
    const response = await route.fetch()
    await new Promise(resolve => setTimeout(resolve, 1100))
    await route.fulfill({ response })
  })
  expect((await roomAPI(page, '/api/rooms/create', { title: 'Медленная связь', location_code: 'fields', capacity: 4 })).status).toBe(200)
  await expect(page.getByRole('region', { name: 'Подготовка матча' })).toBeVisible({ timeout: 5000 })
  await expect(page.getByRole('heading', { name: 'Медленная связь', exact: true })).toBeVisible()
})
