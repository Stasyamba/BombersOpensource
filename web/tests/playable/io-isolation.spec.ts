import { execFileSync, spawn, type ChildProcessWithoutNullStreams } from 'node:child_process'
import { expect, test, type BrowserContext } from '@playwright/test'
import { battle, groupRoom } from './rooms-helpers'

type Player = { name: string; x: number; y: number; cursor: number; alive: boolean }
type Frame = { type: string; match_id: string; phase: string; sequence: number; at_us: number; players: Player[]; tiles: { x: number; y: number; kind: string }[] }
type BlockedRead = { pid: number; started: string }

function database() {
  const url = new URL(process.env.PLAYABLE_SQL_URL ?? '')
  if (!/^\/bombers_smoke_\d+_\d+$/.test(url.pathname) || !['127.0.0.1', 'localhost'].includes(url.hostname)) {
    throw new Error('SQL lock requires this test runner’s isolated local database')
  }
  const env = { ...process.env, PGHOST: url.hostname, PGPORT: url.port,
    PGUSER: decodeURIComponent(url.username), PGPASSWORD: decodeURIComponent(url.password),
    PGDATABASE: url.pathname.slice(1), PGSSLMODE: url.searchParams.get('sslmode') ?? 'prefer',
    PGOPTIONS: '-c statement_timeout=10000 -c idle_in_transaction_session_timeout=15000',
    PGAPPNAME: 'bombers-io-isolation-test' }
  const binary = process.env.PLAYABLE_PSQL_BIN ?? 'psql'
  const flags = ['-X', '-q', '-t', '-A', '-v', 'ON_ERROR_STOP=1']
  const waiting = (): BlockedRead[] => JSON.parse(execFileSync(binary, [...flags, '-c',
    "SELECT coalesce(json_agg(q),'[]'::json) FROM (SELECT pid,query_start::text AS started FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid() AND wait_event_type='Lock' AND query ILIKE '%profiles%' ORDER BY query_start) q"], { env, encoding: 'utf8', timeout: 3000 }).trim())
  return { binary, flags, env, waiting }
}

async function observe(context: BrowserContext) {
  let latest: Frame | undefined
  const moves: { cursor: number; pressed: boolean }[] = []
  await context.routeWebSocket(url => url.pathname.endsWith('/ws'), page => {
    const server = page.connectToServer()
    page.onMessage(message => {
      const value = JSON.parse(message.toString())
      if (value.type === 'move') moves.push(value)
      server.send(message)
    })
    server.onMessage(message => {
      const value = JSON.parse(message.toString()) as Frame
      if (value.type === 'snapshot') latest = value
      page.send(message)
    })
    page.onClose((code, reason) => { void server.close({ code, reason }) })
    server.onClose((code, reason) => { void page.close({ code, reason }) })
  })
  return { frame: () => latest, moves }
}

test('profile SQL remains blocked while authoritative movement and world snapshots advance', async ({ browser, baseURL }, info) => {
  const db = database()
  const firstContext = await browser.newContext({ baseURL }), secondContext = await browser.newContext({ baseURL })
  let locker: ChildProcessWithoutNullStreams | undefined
  let lockerClosed: Promise<number | null> | undefined
  let lockOutput = '', lockError = ''
  try {
    const link = await observe(firstContext)
    const first = await firstContext.newPage(), second = await secondContext.newPage()
    for (const [page, nickname] of [[first, 'IOAlpha'], [second, 'IOBravo']] as const) {
      await page.goto('/')
      await page.getByLabel('Имя игрока', { exact: true }).fill(nickname)
      await page.getByRole('button', { name: 'Войти', exact: true }).click()
      await expect(page.locator('.profile')).toContainText(nickname)
    }
    await groupRoom([first, second])
    for (const page of [first, second]) await page.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(first, 2); await battle(second, 2)
    await expect.poll(() => link.frame()?.phase).toBe('playing')
    await first.evaluate(() => (document.activeElement as HTMLElement | null)?.blur())

    locker = spawn(db.binary, db.flags, { env: db.env, stdio: 'pipe' })
    lockerClosed = new Promise((resolve, reject) => { locker!.once('exit', resolve); locker!.once('error', reject) })
    locker.stdout.on('data', chunk => { lockOutput += chunk.toString() })
    locker.stderr.on('data', chunk => { lockError += chunk.toString() })
    locker.stdin.write("BEGIN;\nLOCK TABLE profiles IN ACCESS EXCLUSIVE MODE;\n\\echo PROFILE_LOCKED\n")
    await expect.poll(() => lockOutput, { timeout: 5000 }).toContain('PROFILE_LOCKED')
    let blocked: BlockedRead[] = []
    await expect.poll(() => { blocked = db.waiting(); return blocked.length }, { timeout: 4000 }).toBeGreaterThan(0)
    const originalRead = blocked[0]
    const before = link.frame()!
    const own = before.players.find(player => player.name === 'IOAlpha')!
    const direction = ([['ArrowRight', 1, 0], ['ArrowLeft', -1, 0], ['ArrowDown', 0, 1], ['ArrowUp', 0, -1]] as const)
      .find(([, dx, dy]) => before.tiles.some(tile => tile.x === Math.round(own.x) + dx && tile.y === Math.round(own.y) + dy && ['floor', 'visible_bonus'].includes(tile.kind)))
    expect(direction).toBeDefined()
    await first.keyboard.down(direction![0])
    try {
      await expect.poll(() => link.moves.findLast(move => move.pressed)?.cursor).toBeDefined()
      const cursor = link.moves.findLast(move => move.pressed)!.cursor
      await expect.poll(() => {
        const frame = link.frame(), player = frame?.players.find(value => value.name === 'IOAlpha')
        return !!frame && frame.match_id === before.match_id && frame.sequence > before.sequence && frame.at_us > before.at_us &&
          !!player && player.cursor >= cursor && (player.x !== own.x || player.y !== own.y)
      }, { timeout: 4000, intervals: [20, 50, 100] }).toBe(true)
      // The identical SQL statement must STILL be waiting. Merely getting an
      // ACK after a SQL timeout would let the old shared-mutex bug pass.
      const after = link.frame()!
      const stillWaiting = db.waiting()
      expect(stillWaiting).toContainEqual(originalRead)
      expect(locker.exitCode).toBeNull()
      expect(lockError).toBe('')
      await info.attach('authoritative-progress-during-profile-lock', { contentType: 'application/json', body: JSON.stringify({ originalRead, stillWaiting, cursor,
        before: { sequence: before.sequence, at_us: before.at_us, player: own },
        after: { sequence: after.sequence, at_us: after.at_us, player: after.players.find(value => value.name === 'IOAlpha') } }, null, 2) })
      await first.screenshot({ path: info.outputPath('battle-during-profile-lock.png') })
    } finally {
      await first.keyboard.up(direction![0])
    }
  } finally {
    if (locker && locker.exitCode === null) {
      locker.stdin.end('ROLLBACK;\n\\q\n')
      const timer = setTimeout(() => { locker?.kill('SIGTERM') }, 2000)
      try { await lockerClosed } finally { clearTimeout(timer) }
    }
    await Promise.all([firstContext.close(), secondContext.close()])
  }
})

test('confirmed battle leave reaches the world while profile SQL remains blocked', async ({ browser, baseURL }, info) => {
  const db = database()
  const firstContext = await browser.newContext({ baseURL }), secondContext = await browser.newContext({ baseURL })
  let locker: ChildProcessWithoutNullStreams | undefined
  let lockerClosed: Promise<number | null> | undefined
  let lockOutput = '', lockError = ''
  let heldRead: Promise<number> | undefined
  let heldReadDone = false, heldReadError: string | undefined
  try {
    const link = await observe(firstContext)
    const first = await firstContext.newPage(), second = await secondContext.newPage()
    for (const [page, nickname] of [[first, 'LeaveAlpha'], [second, 'LeaveBravo']] as const) {
      await page.goto('/')
      await page.getByLabel('Имя игрока', { exact: true }).fill(nickname)
      await page.getByRole('button', { name: 'Войти', exact: true }).click()
      await expect(page.locator('.profile')).toContainText(nickname)
    }
    await groupRoom([first, second])
    for (const page of [first, second]) await page.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(first, 2); await battle(second, 2)
    await expect.poll(() => link.frame()?.players.find(player => player.name === 'LeaveAlpha')?.alive).toBe(true)

    locker = spawn(db.binary, db.flags, { env: db.env, stdio: 'pipe' })
    lockerClosed = new Promise((resolve, reject) => { locker!.once('exit', resolve); locker!.once('error', reject) })
    locker.stdout.on('data', chunk => { lockOutput += chunk.toString() })
    locker.stderr.on('data', chunk => { lockError += chunk.toString() })
    locker.stdin.write("BEGIN;\nLOCK TABLE profiles IN ACCESS EXCLUSIVE MODE;\n\\echo PROFILE_LOCKED\n")
    await expect.poll(() => lockOutput, { timeout: 5000 }).toContain('PROFILE_LOCKED')
    let blocked: BlockedRead[] = []
    await expect.poll(() => { blocked = db.waiting(); return blocked.length }, { timeout: 4000 }).toBeGreaterThan(0)
    const initialReads = blocked
    const context = await first.evaluate(() => sessionStorage.getItem('bombers-playable-tab-context'))
    expect(context).toBeTruthy()
    // UI refresh after a successful leave cancels its preceding state fetch.
    // Keep a separate authenticated HTTP read alive to prove the server still
    // has the same blocked profile operation after the combat event.
    heldRead = firstContext.request.get(`/c/${context}/api/state`, { timeout: 10000 }).then(
      response => { heldReadDone = true; return response.status() },
      error => { heldReadDone = true; heldReadError = String(error); return 0 },
    )
    let originalReads: BlockedRead[] = []
    await expect.poll(() => {
      originalReads = db.waiting()
      return originalReads.filter(value => !initialReads.some(initial => initial.pid === value.pid && initial.started === value.started)).length
    }, { timeout: 1500, intervals: [20, 50, 100] }).toBeGreaterThan(0)
    expect(heldReadDone).toBe(false)
    const before = link.frame()!
    first.once('dialog', dialog => dialog.accept())
    const [request] = await Promise.all([
      first.waitForRequest(value => value.method() === 'POST' && value.url().endsWith('/api/rooms/leave')),
      first.getByRole('button', { name: 'Выйти', exact: true }).click(),
    ])
    expect(request.postDataJSON()).toEqual({ forfeit: true })
    await expect.poll(() => {
      const frame = link.frame(), player = frame?.players.find(value => value.name === 'LeaveAlpha')
      return !!frame && frame.match_id === before.match_id && frame.sequence > before.sequence &&
        frame.at_us > before.at_us && player?.alive === false
    }, { timeout: 4000, intervals: [20, 50, 100] }).toBe(true)
    const after = link.frame()!, stillWaiting = db.waiting()
    const originalRead = originalReads.find(value => stillWaiting.some(after => after.pid === value.pid && after.started === value.started))
    expect(originalRead).toBeDefined()
    expect(heldReadDone).toBe(false)
    expect(heldReadError).toBeUndefined()
    expect(locker.exitCode).toBeNull()
    expect(lockError).toBe('')
    await info.attach('authoritative-forfeit-during-profile-lock', { contentType: 'application/json', body: JSON.stringify({ originalRead, stillWaiting,
      before: { sequence: before.sequence, at_us: before.at_us, player: before.players.find(value => value.name === 'LeaveAlpha') },
      after: { sequence: after.sequence, at_us: after.at_us, phase: after.phase, player: after.players.find(value => value.name === 'LeaveAlpha') } }, null, 2) })
    await second.screenshot({ path: info.outputPath('forfeit-during-profile-lock.png') })
  } finally {
    if (locker && locker.exitCode === null) {
      locker.stdin.end('ROLLBACK;\n\\q\n')
      const timer = setTimeout(() => { locker?.kill('SIGTERM') }, 2000)
      try { await lockerClosed } finally { clearTimeout(timer) }
    }
    await heldRead
    await Promise.all([firstContext.close(), secondContext.close()])
  }
})
