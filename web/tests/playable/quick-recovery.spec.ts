import { execFileSync, spawn, type ChildProcess } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import { expect, test } from '@playwright/test'
import { roomAPI, roomState } from './rooms-helpers'
import { expectLoggedIn, login, submitNickname } from './ui-helpers'

function smokeSQL<T>(query: string, fixtureWrite = false): T {
  const url = new URL(process.env.PLAYABLE_SQL_URL ?? '')
  if (!/^\/bombers_smoke_\d+_\d+$/.test(url.pathname) || url.hostname !== '127.0.0.1') throw new Error('Requires the owned smoke database')
  return JSON.parse(execFileSync(process.env.PLAYABLE_PSQL_BIN!, ['-X', '-t', '-A', '-v', 'ON_ERROR_STOP=1', '-c',
    query], {
    encoding: 'utf8', timeout: 5000, env: { PGHOST: url.hostname, PGPORT: url.port, PGUSER: decodeURIComponent(url.username), PGPASSWORD: decodeURIComponent(url.password),
      PGDATABASE: url.pathname.slice(1), PGSSLMODE: 'disable', PGOPTIONS: `-c default_transaction_read_only=${fixtureWrite ? 'off' : 'on'} -c statement_timeout=3000` },
  }).trim()) as T
}
function counts() {
  return smokeSQL<{ profiles: number; namedBots: number; eligibleBots: number; bot: string; reserved: number }>(
    `SELECT json_build_object('profiles',(SELECT count(*) FROM profiles),
      'namedBots',(SELECT count(*) FROM profiles WHERE is_bot AND bot_slot IS NOT NULL),
      'eligibleBots',(SELECT count(*) FROM profiles p JOIN profile_energy e ON e.profile_id=p.id
                      WHERE p.is_bot AND p.bot_slot IS NOT NULL AND e.units-e.reserved_units>=3),
      'bot',(SELECT id FROM profiles WHERE is_bot AND bot_slot=1),
      'reserved',(SELECT coalesce(sum(reserved_units),0) FROM profile_energy))`)
}
function matchBots(matchID: string) {
  expect(matchID).toMatch(/^[a-f0-9-]{36}$/i)
  return smokeSQL<string[]>(`SELECT coalesce(json_agg(p.id ORDER BY p.id),'[]'::json)
    FROM match_participants mp JOIN profiles p ON p.id=mp.profile_id
    WHERE mp.match_id='${matchID}' AND p.is_bot`)
}
function leaveOnlySlotOneEligible() {
  const changed = smokeSQL<number>(`WITH updated AS (
      UPDATE profile_energy e SET units=0,regen_anchor_at=clock_timestamp()
      FROM profiles p WHERE p.id=e.profile_id AND p.is_bot AND p.bot_slot>1 AND e.reserved_units=0
      RETURNING e.profile_id
    ) SELECT to_json(count(*)) FROM updated`, true)
  expect(changed).toBe(305)
}
async function stop(child?: ChildProcess) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return
  const exited = new Promise(resolve => child.once('exit', resolve))
  child.kill('SIGTERM')
  const timer = setTimeout(() => child.kill('SIGKILL'), 5000)
  try { await exited } finally { clearTimeout(timer) }
}
test('graceful executor restart and game-owner restart recover the sole persistent bot', async ({ page }, info) => {
  test.setTimeout(150_000)
  const gamePID = Number(process.env.PLAYABLE_GO_PID), botsPID = Number(process.env.PLAYABLE_BOTS_PID)
  const gameBinary = process.env.PLAYABLE_GO_BINARY!, botsBinary = process.env.PLAYABLE_BOTS_BINARY!
  if (![gamePID, botsPID].every(pid => Number.isInteger(pid) && pid > 2) || ![gameBinary, botsBinary].every(path => path?.includes('bombers-playable-smoke.'))) throw new Error('Missing owned processes')
  let game: ChildProcess | undefined, bots: ChildProcess | undefined
  const logs: Buffer[] = []
  const track = (child: ChildProcess) => {
    child.stdout!.on('data', data => logs.push(Buffer.from(data)))
    child.stderr!.on('data', data => logs.push(Buffer.from(data)))
    return child
  }
  const tokens = { BOMBERS_BOTS_CONTROL_TOKEN: process.env.PLAYABLE_BOTS_CONTROL_TOKEN, BOMBERS_BOTS_GAME_TOKEN: process.env.PLAYABLE_BOTS_GAME_TOKEN }
  const botEnv = { ...tokens, BOMBERS_BOTS_LISTEN_ADDR: process.env.PLAYABLE_BOTS_ADDR, BOMBERS_GAME_BASE_URL: process.env.PLAYABLE_GAME_ORIGIN, BOMBERS_BOTS_CAPACITY: '1' }
  const gameEnv = { ...tokens, DATABASE_URL: process.env.PLAYABLE_SQL_URL, BOMBERS_PLAYABLE_ADDR: new URL(process.env.PLAYABLE_GAME_ORIGIN!).host,
    BOMBERS_CONTENT_ROOT: fileURLToPath(new URL('../../../', import.meta.url)), BOMBERS_WEB_ROOT: process.env.PLAYABLE_BUNDLED_WEB_ROOT, BOMBERS_TEST_WORLD_SEED: '1',
    BOMBERS_BOTS_URL: `http://${process.env.PLAYABLE_BOTS_ADDR}`,
    BOMBERS_QUICK_FIRST_BOT_DELAY: '2s', BOMBERS_QUICK_NEXT_BOT_INTERVAL: '5s', BOMBERS_QUICK_FALLBACK_WAIT: '20s' }
  try {
    await login(page, 'QuickOwnerRestart')
    // Exercise the original one-opponent fallback against the complete
    // persistent reserve. Only slot 1 has enough energy for this scenario.
    leaveOnlySlotOneEligible()
    const before = counts()
    expect(before).toMatchObject({ profiles: 307, namedBots: 306, eligibleBots: 1, reserved: 0 })
    expect(before.bot).toMatch(/^[a-f0-9-]{36}$/i)
    await page.getByRole('button', { name: 'Быстрая игра · 3 энергии', exact: true }).click()
    await page.getByRole('button', { name: 'Понятно, играть', exact: true }).click()
    await expect.poll(async () => (await roomState(page)).players.length, { timeout: 7000, intervals: [100] }).toBe(2)
    const firstSearchID = (await roomState(page)).quick_search!.search_id
    // The sole bot is already a viable opponent. Failed attempts to fill the
    // other two seats must not cancel this pair before its configured fallback.
    await expect.poll(async () => {
      const state = await roomState(page)
      return state.players.length === 2 && state.quick_search?.status === 'searching' && state.quick_search.elapsed_ms >= 18_000
    }, { timeout: 22_000, intervals: [250] }).toBe(true)

    process.kill(botsPID, 'SIGTERM')
    await expect.poll(async () => {
      try { return (await fetch(`http://${process.env.PLAYABLE_BOTS_ADDR}/healthz`, { signal: AbortSignal.timeout(500) })).ok }
      catch { return false }
    }).toBe(false)
    bots = track(spawn(botsBinary, [], { env: botEnv, stdio: ['ignore', 'pipe', 'pipe'] }))
    const battle = page.locator('.game')
    await expect(battle).toHaveAttribute('data-phase', 'playing', { timeout: 35_000 })
    await expect(battle).toHaveAttribute('data-connection', 'connected')
    await expect(page.locator('.hero')).toHaveCount(2)
    const started = await roomState(page)
    expect(started).toMatchObject({ phase: 'playing', quick_search: { search_id: firstSearchID, status: 'playing' } })
    const firstMatchID = started.match_id!
    expect(matchBots(firstMatchID)).toEqual([before.bot])

    // Keep the replacement executor alive while the authoritative game changes owner.
    process.kill(gamePID, 'SIGKILL')
    game = track(spawn(gameBinary, [], { cwd: fileURLToPath(new URL('../../../server', import.meta.url)), env: gameEnv, stdio: ['ignore', 'pipe', 'pipe'] }))
    await expect.poll(async () => {
      try { return (await fetch(`${process.env.PLAYABLE_GAME_ORIGIN}/healthz`, { signal: AbortSignal.timeout(1000) })).status }
      catch { return 0 }
    }, { timeout: 25_000 }).toBe(200)
    process.kill(bots.pid!, 0)
    await page.reload()
    const [loginStatus] = await Promise.all([
      submitNickname(page, 'QuickOwnerRestart'),
      page.waitForResponse(response => response.url().endsWith('/api/state') && response.status() === 200),
    ])
    expect(loginStatus).toBe(200)
    const recovered = await roomState(page)
    expect(recovered).toMatchObject({ phase: 'rooms', room: null })
    const search = page.getByRole('dialog', { name: 'Поиск игры', exact: true })
    if (recovered.quick_search) {
      expect(recovered.quick_search).toMatchObject({ search_id: firstSearchID, status: 'failed' })
      const [canceled] = await Promise.all([
        page.waitForResponse(response => response.url().endsWith('/api/rooms/quick/cancel') && response.request().method() === 'POST', { timeout: 8000 }),
        search.getByRole('button', { name: 'Закрыть', exact: true }).click({ timeout: 8000 }),
      ])
      expect(canceled.status()).toBe(200)
      expect(canceled.request().postDataJSON()).toEqual({ search_id: firstSearchID })
    }
    await expect(search).toHaveCount(0)
    expect((await roomState(page)).quick_search).toBeFalsy()

    const saved = await roomAPI(page, `/api/results/${firstMatchID}`)
    expect(saved.status).toBe(200)
    expect(saved.body).toMatchObject({ match_id: firstMatchID, entry_energy: 3 })
    expect(['canceled', 'finished']).toContain(saved.body.state)
    expect(recovered.last_result).toMatchObject({ match_id: firstMatchID, state: saved.body.state })
    const result = page.locator(`[data-result-match="${firstMatchID}"]`)
    const heading = result.getByRole('heading', { level: 1 })
    await expect(heading).toBeVisible()
    if (saved.body.state === 'canceled') {
      expect(saved.body.energy_refunded).toBe(3)
      await expect(heading).toHaveText('Матч отменён')
    }
    await result.getByRole('button', { name: 'В меню', exact: true }).click({ timeout: 8000 })
    await expect(result).toHaveCount(0)
    await expectLoggedIn(page, 'QuickOwnerRestart')

    const play = page.getByRole('button', { name: 'Быстрая игра · 3 энергии', exact: true })
    expect((await roomAPI(page, '/api/rooms/quick', { search_id: firstSearchID, location_code: 'fields' })).status).toBe(409)
    await expect(play).toBeEnabled()
    const [replay] = await Promise.all([
      page.waitForResponse(response => response.url().endsWith('/api/rooms/quick') && response.request().method() === 'POST', { timeout: 8000 }),
      play.click({ timeout: 8000 }),
    ])
    expect(replay.status()).toBe(200)
    const nextSearchID = replay.request().postDataJSON().search_id
    expect(nextSearchID).toMatch(/^[a-f0-9-]{36}$/i)
    expect(nextSearchID).not.toBe(firstSearchID)
    await expect(battle).toHaveAttribute('data-phase', 'playing', { timeout: 40_000 })
    await expect(battle).toHaveAttribute('data-connection', 'connected')
    await expect(page.locator('.hero')).toHaveCount(2)
    const next = await roomState(page)
    expect(next).toMatchObject({ phase: 'playing', quick_search: { search_id: nextSearchID, status: 'playing' } })
    expect(next.match_id).not.toBe(firstMatchID)
    expect(matchBots(next.match_id!)).toEqual([before.bot])
    expect(counts()).toMatchObject({ profiles: before.profiles, namedBots: before.namedBots,
      eligibleBots: 1, bot: before.bot })
    await info.attach('sole-bot-recovery', { contentType: 'application/json', body: JSON.stringify({
      before, after: counts(), oldGamePID: gamePID, newGamePID: game.pid, oldBotsPID: botsPID, newBotsPID: bots.pid,
      firstSearchID, firstMatchID, firstResultState: saved.body.state, nextSearchID, nextMatchID: next.match_id,
    }) })
    expect((await roomAPI(page, '/api/rooms/leave', { forfeit: true })).status).toBe(200)
  } finally {
    await stop(bots); await stop(game)
    let text = Buffer.concat(logs).toString()
    for (const secret of [process.env.PLAYABLE_SQL_URL, ...Object.values(tokens)]) if (secret) text = text.replaceAll(secret, '<redacted>')
    await info.attach('recovery-processes.log', { contentType: 'text/plain', body: text })
  }
})
