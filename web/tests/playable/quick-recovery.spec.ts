import { execFileSync, spawn, type ChildProcess } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import { expect, test, type Page } from '@playwright/test'
import { roomAPI, roomState } from './rooms-helpers'

function counts() {
  const url = new URL(process.env.PLAYABLE_SQL_URL ?? '')
  if (!/^\/bombers_smoke_\d+_\d+$/.test(url.pathname) || url.hostname !== '127.0.0.1') throw new Error('Requires the owned smoke database')
  return JSON.parse(execFileSync(process.env.PLAYABLE_PSQL_BIN!, ['-X', '-t', '-A', '-v', 'ON_ERROR_STOP=1', '-c',
    "SELECT json_build_object('profiles',(SELECT count(*) FROM profiles),'bot',(SELECT id FROM profiles WHERE is_bot),'reserved',(SELECT coalesce(sum(reserved_units),0) FROM profile_energy))"], {
    encoding: 'utf8', timeout: 5000, env: { PGHOST: url.hostname, PGPORT: url.port, PGUSER: decodeURIComponent(url.username), PGPASSWORD: decodeURIComponent(url.password),
      PGDATABASE: url.pathname.slice(1), PGSSLMODE: 'disable', PGOPTIONS: '-c default_transaction_read_only=on -c statement_timeout=3000' },
  }).trim()) as { profiles: number; bot: string; reserved: number }
}
async function stop(child?: ChildProcess) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return
  const exited = new Promise(resolve => child.once('exit', resolve))
  child.kill('SIGTERM')
  const timer = setTimeout(() => child.kill('SIGKILL'), 5000)
  try { await exited } finally { clearTimeout(timer) }
}
async function login(page: Page, name: string) {
  await expect(page.getByLabel('Имя игрока', { exact: true })).toBeVisible({ timeout: 20_000 })
  await page.getByLabel('Имя игрока', { exact: true }).fill(name)
  await page.getByRole('button', { name: 'Войти', exact: true }).click()
  await expect(page.locator('.quick-header')).toContainText(name)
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
    BOMBERS_BOTS_URL: `http://${process.env.PLAYABLE_BOTS_ADDR}`, BOMBERS_BOT_POOL_SIZE: '1',
    BOMBERS_QUICK_FIRST_BOT_DELAY: '2s', BOMBERS_QUICK_NEXT_BOT_INTERVAL: '5s', BOMBERS_QUICK_FALLBACK_WAIT: '20s' }
  try {
    await page.goto('/'); await login(page, 'QuickOwnerRestart')
    const before = counts()
    expect(before.profiles).toBe(2)
    await page.getByRole('button', { name: 'Играть · 3 энергии', exact: true }).click()
  const hint = page.getByRole('button', { name: 'Понятно, играть', exact: true }); if (await hint.isVisible()) await hint.click()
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
    await expect(page.locator('.game')).toHaveAttribute('data-phase', 'playing', { timeout: 35_000 })
    await expect(page.locator('.hero')).toHaveCount(2)
    expect(counts().bot).toBe(before.bot)

    // Keep the replacement executor alive while the authoritative game changes owner.
    process.kill(gamePID, 'SIGKILL')
    game = track(spawn(gameBinary, [], { cwd: fileURLToPath(new URL('../../../server', import.meta.url)), env: gameEnv, stdio: ['ignore', 'pipe', 'pipe'] }))
    await expect.poll(async () => {
      try { return (await fetch(`${process.env.PLAYABLE_GAME_ORIGIN}/healthz`, { signal: AbortSignal.timeout(1000) })).status }
      catch { return 0 }
    }, { timeout: 25_000 }).toBe(200)
    process.kill(bots.pid!, 0)
    await page.reload(); await login(page, 'QuickOwnerRestart')
    const search = page.getByRole('dialog', { name: 'Поиск игры', exact: true })
    if ((await roomState(page)).quick_search) {
      await expect(search.getByRole('button', { name: 'Закрыть', exact: true })).toBeVisible()
      await search.getByRole('button', { name: 'Закрыть', exact: true }).click()
    }
    if (await page.getByRole('button', { name: 'На главную', exact: true }).isVisible()) await page.getByRole('button', { name: 'На главную', exact: true }).click()
    expect((await roomAPI(page, '/api/rooms/quick', { search_id: firstSearchID })).status).toBe(409)
    await page.getByRole('button', { name: /^(Играть|Ещё матч) · 3 энергии$/ }).click()
    await expect(page.locator('.game')).toHaveAttribute('data-phase', 'playing', { timeout: 40_000 })
    await expect(page.locator('.hero')).toHaveCount(2)
    expect(counts()).toMatchObject({ profiles: before.profiles, bot: before.bot })
    await info.attach('sole-bot-recovery', { contentType: 'application/json', body: JSON.stringify({ before, after: counts(), oldGamePID: gamePID, newGamePID: game.pid, oldBotsPID: botsPID, newBotsPID: bots.pid, firstSearchID }) })
    expect((await roomAPI(page, '/api/rooms/leave', { forfeit: true })).status).toBe(200)
  } finally {
    await stop(bots); await stop(game)
    let text = Buffer.concat(logs).toString()
    for (const secret of [process.env.PLAYABLE_SQL_URL, ...Object.values(tokens)]) if (secret) text = text.replaceAll(secret, '<redacted>')
    await info.attach('recovery-processes.log', { contentType: 'text/plain', body: text })
  }
})
