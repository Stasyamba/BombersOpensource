import { groupRoom, battle } from './rooms-helpers'
import { execFileSync } from 'node:child_process'
import { expect, test, type Page } from '@playwright/test'

type Profile = { id: string; units: number; reserved: number; gold: number; experience: number }
type Frame = { players: { name: string; health: number }[]; bombs: { x: number; y: number }[] }

function sql<T>(query: string): T {
  const url = new URL(process.env.PLAYABLE_SQL_URL ?? '')
  if (!/^\/bombers_smoke_\d+_\d+$/.test(url.pathname) || !['127.0.0.1', 'localhost'].includes(url.hostname)) throw new Error('SQL requires the generated local smoke database')
  const result = execFileSync(process.env.PLAYABLE_PSQL_BIN ?? 'psql', ['-X', '-t', '-A', '-v', 'ON_ERROR_STOP=1', '-c', query], {
    encoding: 'utf8', env: { ...process.env, PGHOST: url.hostname, PGPORT: url.port || '5432', PGUSER: decodeURIComponent(url.username),
      PGPASSWORD: decodeURIComponent(url.password), PGDATABASE: url.pathname.slice(1), PGSSLMODE: url.searchParams.get('sslmode') ?? 'prefer', PGOPTIONS: '-c default_transaction_read_only=on' },
  })
  return JSON.parse(result.trim()) as T
}
function quoted(nickname: string): string {
  if (!/^Smoke[A-Za-z0-9]+$/.test(nickname)) throw new Error('Unexpected smoke nickname')
  return `'${nickname}'`
}
function profile(nickname: string): Profile {
  return sql(`SELECT row_to_json(p) FROM (SELECT p.id,e.units,e.reserved_units AS reserved,w.balance AS gold,p.experience
    FROM profiles p JOIN profile_energy e ON e.profile_id=p.id JOIN wallets w ON w.profile_id=p.id AND w.currency='gold'
    WHERE p.nickname_display=${quoted(nickname)}) p`)
}
function matches(nickname: string): string[] {
  return sql(`SELECT COALESCE(json_agg(m.state),'[]'::json) FROM matches m JOIN match_participants mp ON mp.match_id=m.id
    JOIN profiles p ON p.id=mp.profile_id WHERE p.nickname_display=${quoted(nickname)}`)
}
function generation(): number { return sql('SELECT to_json(generation) FROM runtime_control WHERE id=1') }
function observe(page: Page): () => Frame | undefined {
  let latest: Frame | undefined
  page.on('websocket', socket => {
    if (!new URL(socket.url()).pathname.endsWith('/ws')) return
    socket.on('framereceived', event => {
      const frame = JSON.parse(event.payload.toString())
      if (frame.type === 'snapshot') latest = frame
    })
  })
  return () => latest
}
async function login(page: Page, nickname: string) {
  await page.goto('/')
  await page.locator('#nick').fill(nickname)
  const response = page.waitForResponse(r => r.url().endsWith('/api/login') && r.request().method() === 'POST')
  await page.getByRole('button', { name: 'Войти', exact: true }).click()
  expect((await response).status()).toBe(200)
  await expect(page.locator('.profile')).toContainText(nickname)
}
async function move(page: Page, direction: string, durationMS: number) {
  await page.bringToFront()
  await page.keyboard.down(direction)
  try { await page.waitForTimeout(durationMS) } finally { await page.keyboard.up(direction) }
  await page.waitForTimeout(100)
}
async function explode(page: Page) {
  const charges = (await page.locator('[data-hud="bombs"]').innerText()).match(/(\d+)\/(\d+)/)!
  await page.keyboard.press('Space')
  await expect(page.locator('.bomb')).toHaveCount(1)
  await expect(page.locator('[data-hud="bombs"]')).toContainText(`${Number(charges[1]) - 1}/${charges[2]}`)
  await expect(page.locator('.fire').first()).toBeVisible({ timeout: 5_000 })
  await expect(page.locator('.fire[data-sprite="cross"]')).toHaveCount(1)
  const parts = await page.locator('.fire').evaluateAll(fires => fires.map(fire => fire.getAttribute('data-sprite')))
  expect(parts.every(part => ['cross', 'horizontal', 'vertical', 'left', 'right', 'up', 'down'].includes(part ?? ''))).toBe(true)
  expect(parts.some(part => ['left', 'right', 'up', 'down'].includes(part ?? ''))).toBe(true)
  await expect(page.locator('.fire')).toHaveCount(0, { timeout: 4_000 })
  await expect(page.locator('[data-hud="bombs"]')).toContainText(`${charges[1]}/${charges[2]}`)
}
async function recover(page: Page) {
  const pid = Number(process.env.PLAYABLE_GO_PID)
  if (!Number.isInteger(pid) || pid < 2) throw new Error('Missing owned smoke process PID')
  const before = generation()
  process.kill(pid, 'SIGSTOP')
  try { await page.waitForTimeout(6500) } finally { process.kill(pid, 'SIGCONT') }
  await expect.poll(generation, { timeout: 12_000 }).toBeGreaterThan(before)
  await expect(page.locator('#nick')).toBeVisible({ timeout: 12_000 })
}

test.describe.configure({ mode: 'serial' })

test('two ordinary tabs: assets, movement, gold pickup, normal result and saved profile', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ baseURL })
  try {
    const first = await context.newPage(), second = await context.newPage(), duplicate = await context.newPage()
    await first.addInitScript(() => {
      const play = HTMLMediaElement.prototype.play
      const state = window as unknown as { resultAudioCount: number }
      state.resultAudioCount = 0
      HTMLMediaElement.prototype.play = function () {
        if (/\/(victory|defeat)\.wav$/.test(this.src)) state.resultAudioCount++
        return play.call(this)
      }
    })
    const frame = observe(first)
    await login(first, 'SmokeAlpha'); await login(second, 'SmokeBravo')
    const initial = profile('SmokeAlpha')
    await duplicate.goto('/'); await duplicate.locator('#nick').fill('SmokeAlpha')
    const refusal = duplicate.waitForResponse(r => r.url().endsWith('/api/login'))
    await duplicate.getByRole('button', { name: 'Войти', exact: true }).click()
    expect((await refusal).status()).toBe(409)
    await expect(duplicate.getByRole('alert')).toContainText('используется в другой сессии')
    const images = ['/common/do/ordinary-bomb.png', ...['cross', 'horizontal', 'vertical', 'left', 'right', 'up', 'down'].map(name => `/common/explosions/${name}.png`),
      ...['101', '102', '103', '104', '106.1'].map(name => `/common/bonuses/${name}.png`), '/fields/background.jpg']
    for (const path of images) {
      const response = await first.request.get(path)
      expect(response.status()).toBe(200)
      expect(response.headers()['content-type']).toMatch(/^image\//)
      const size = await first.evaluate(async source => { const image = new Image(); image.src = source; await image.decode(); return [image.naturalWidth, image.naturalHeight] }, path)
      expect(size).toEqual(path.endsWith('.jpg') ? [700, 453] : [40, 40])
    }
    const duration = await first.evaluate(async () => {
      const context = new AudioContext()
      try {
        const response = await fetch('/sfx/explosion.wav')
        if (!response.ok) throw new Error('Missing explosion audio')
        return (await context.decodeAudioData(await response.arrayBuffer())).duration
      } finally { await context.close() }
    })
    expect(duration).toBeGreaterThan(0)
    await groupRoom([first, second])
    await first.getByRole('button', { name: 'Готов', exact: true }).click()
    await expect(first.locator('.arena')).toHaveCount(0)
    await expect.poll(() => profile('SmokeAlpha').reserved).toBe(3)
    await second.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(first, 2)
    const own = first.locator('.hero', { hasText: 'SmokeAlpha' })
    const before = await own.getAttribute('style')
    await move(first, 'ArrowLeft', 150)
    expect(await own.getAttribute('style')).not.toBe(before)
    const stopped = await own.getAttribute('style'); await first.waitForTimeout(300)
    expect(await own.getAttribute('style')).toBe(stopped)
    await move(first, 'ArrowLeft', 650)
    await explode(first)
    await expect.poll(() => frame()?.players.find(p => p.name === 'SmokeAlpha')?.health).toBe(10)
    await move(first, 'ArrowLeft', 1100)
    await explode(first)
    const bonus = first.locator('.tile-visible_bonus img')
    await expect(bonus).toHaveCount(1)
    await expect(bonus).toHaveAttribute('src', '/common/bonuses/106.1.png')
    expect(await bonus.evaluate((image: HTMLImageElement) => image.complete && image.naturalWidth === 40)).toBe(true)
    await move(first, 'ArrowUp', 450)
    await expect(bonus).toHaveCount(0)
    await expect.poll(() => profile('SmokeAlpha').gold).toBe(initial.gold + 1)
    await expect(first.locator('.pickup-feedback')).toContainText('Золото +1')
    await expect(first.locator('.battle-readable-hud')).toContainText('1 золота')
    const loot = sql<{ count: number; amount: number }>(`SELECT json_build_object('count',COUNT(*),'amount',SUM(amount)) FROM loot_claims
      WHERE profile_id='${initial.id}' AND kind='resource.gold'`)
    expect(loot).toEqual({ count: 1, amount: 1 })
    await first.keyboard.press('Space')
    await expect.poll(() => frame()?.bombs.some(b => b.x === 13 && b.y === 9)).toBe(true)
    await expect(first.locator('.result')).toContainText('SmokeBravo', { timeout: 6_000 })
    await expect(first.locator('.lobby')).toBeVisible({ timeout: 8_000 })
    expect(matches('SmokeAlpha')).toEqual(['finished'])
    expect(profile('SmokeAlpha').experience).toBeGreaterThan(initial.experience)
    await expect(first.locator('.last-result')).toContainText('Поражение')
    await expect(first.locator('.last-result')).toContainText(`Опыт: +${profile('SmokeAlpha').experience - initial.experience}`)
    await expect(first.locator('.last-result')).toContainText('Подобрано золота: 1')
    expect(await first.evaluate(() => (window as unknown as { resultAudioCount: number }).resultAudioCount)).toBe(1)
    await first.reload()
    await expect(first.locator('.profile')).toContainText('SmokeAlpha')
    expect(profile('SmokeAlpha').id).toBe(initial.id)
    await first.getByRole('button', { name: 'К подготовке', exact: true }).click()
    await expect(first.getByRole('button', { name: 'Готов', exact: true })).toBeEnabled()
  } finally { await context.close() }
})

test('three and four players: admission, owner loss and durable recovery', async ({ browser, baseURL }) => {
  for (const count of [3, 4]) {
    const context = await browser.newContext({ baseURL })
    try {
      const names = Array.from({ length: count }, (_, index) => `SmokeGroup${count}P${index}`)
      const pages = await Promise.all(names.map(async name => { const page = await context.newPage(); await login(page, name); return page }))
      await groupRoom(pages)
      const initial = names.map(profile)
      await Promise.all(pages.map(page => page.getByRole('button', { name: 'Готов', exact: true }).click()))
      await battle(pages[0], count)
      expect(names.map(name => profile(name).units)).toEqual(initial.map(p => p.units - 3))
      await recover(pages[0])
      for (let index = 0; index < count; index++) {
        await login(pages[index], names[index])
        const restored = profile(names[index])
        expect(restored).toMatchObject({ id: initial[index].id, units: initial[index].units, reserved: 0, gold: initial[index].gold, experience: initial[index].experience })
        expect(matches(names[index])).toEqual(['canceled'])
        await expect(pages[index].locator('.last-result')).toContainText('Матч отменён')
        await expect(pages[index].locator('.last-result')).toContainText('Опыт: +0')
        await expect(pages[index].getByRole('table', { name: 'Участники матча' })).toBeVisible()
        await expect(pages[index].locator('[data-result-player]')).toHaveCount(count)
        expect(await pages[index].locator('.result-place').allTextContents()).toEqual(Array(count).fill('—'))
        await pages[index].getByRole('button', { name: 'Выбрать комнату', exact: true }).click()
        await expect(pages[index].locator('.hero')).toHaveCount(0)
        await expect(pages[index].getByRole('button', { name: 'Быстрая игра', exact: true })).toBeEnabled()
      }
    } finally { await context.close() }
  }
})
