import { fundTestProfile, sqlLiteral } from './economy-fixtures'
import { selectShopItem } from './rooms-helpers'
import { selectBattleItem } from './rooms-helpers'
import { openGear } from './rooms-helpers'
import { execFileSync } from 'node:child_process'
import { createHash, randomUUID } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { expect, test, type Page } from '@playwright/test'
import { battle, groupRoom, roomAPI } from './rooms-helpers'

function sql<T>(query: string, fixtureWrite = false): T {
  const url = new URL(process.env.PLAYABLE_SQL_URL ?? '')
  if (!/^\/bombers_smoke_\d+_\d+$/.test(url.pathname) || !['127.0.0.1', 'localhost'].includes(url.hostname)) throw new Error('Results SQL requires this run’s isolated smoke database')
  const output = execFileSync(process.env.PLAYABLE_PSQL_BIN ?? 'psql', ['-X', '-q', '-t', '-A', '-v', 'ON_ERROR_STOP=1', '-c', query], {
    encoding: 'utf8', env: { ...process.env, PGHOST: url.hostname, PGPORT: url.port || '5432', PGUSER: decodeURIComponent(url.username), PGPASSWORD: decodeURIComponent(url.password), PGDATABASE: url.pathname.slice(1), PGSSLMODE: url.searchParams.get('sslmode') ?? 'prefer', PGOPTIONS: `-c default_transaction_read_only=${fixtureWrite ? 'off' : 'on'}` },
  })
  return JSON.parse(output.trim()) as T
}
function quoteName(name: string): string {
  if (!/^Results[A-Za-z0-9]+$/.test(name) || name.length > 24) throw new Error('Unexpected results fixture nickname')
  return `'${name}'`
}
async function login(page: Page, name: string) {
  await page.goto('/'); await page.getByLabel('Имя игрока', { exact: true }).fill(name)
  await page.getByRole('button', { name: 'Войти', exact: true }).click()
  await expect(page.locator('.profile')).toContainText(name)
}
async function current(page: Page) { return (await roomAPI(page, '/api/state')).body }
function durable(name: string) {
  return sql<{ experience: number; level: number; gold: number; energy: number; reserved: number; awards: number }>(`SELECT json_build_object('experience',p.experience,'level',p.level,'gold',w.balance,'energy',e.units,'reserved',e.reserved_units,'awards',(SELECT count(*) FROM level_awards WHERE profile_id=p.id)) FROM profiles p JOIN wallets w ON w.profile_id=p.id AND w.currency='gold' JOIN profile_energy e ON e.profile_id=p.id WHERE p.nickname_display=${quoteName(name)}`)
}

test('normal match shows every result, actual level award and stable progress through reload and replay', async ({ browser, baseURL }, info) => {
  const context = await browser.newContext({ baseURL })
  try {
    const winner = await context.newPage(), loser = await context.newPage()
    let resultAt = 0
    winner.on('websocket', socket => socket.on('framereceived', event => {
      const frame = JSON.parse(event.payload.toString())
      if (frame.phase === 'result' && !resultAt) resultAt = Date.now()
    }))
    await login(winner, 'ResultsWinner'); await login(loser, 'ResultsLoser')
    // Fixture places this profile exactly one real victory below level 2.
    sql(`WITH changed AS (UPDATE profiles SET experience=10 WHERE nickname_display='ResultsWinner' RETURNING experience) SELECT row_to_json(changed) FROM changed`, true)
    await expect.poll(async () => (await current(winner)).profile.experience).toBe(10)
    await winner.getByRole('button', { name: 'Открыть профиль', exact: true }).click()
    await expect(winner.getByRole('region', { name: 'Прогресс профиля' })).toContainText('До уровня 2: 20 опыта')
    fundTestProfile('ResultsLoser',{crystals:1})
    await openGear(loser)
    await loser.locator('.resource-offers summary').click()
    await loser.locator('[data-offer="small-gold"] button').click()
    await expect(loser.locator('.content-heading')).toContainText('100 золота')
    await selectShopItem(loser, 'dynamite')
    await loser.locator('[data-offer="dynamite"] button').click()
    await expect(loser.locator('[data-offer="dynamite"]')).toContainText('1/5 применений')
    await groupRoom([winner, loser])
    await winner.getByRole('button', { name: 'Готов', exact: true }).click()
    await loser.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(winner, 2); await battle(loser, 2)
    await selectBattleItem(loser, 'dynamite')
    await expect(loser.locator('[data-item="dynamite"]')).toHaveAttribute('aria-pressed', 'true')
    await loser.getByRole('button', { name: 'Применить предмет', exact: true }).click()
    await expect(loser.locator('.dynamite')).toBeVisible()
    await expect(winner.locator('.result')).toContainText('ResultsWinner', { timeout: 6000 })
    expect(await winner.locator('.results-page').count()).toBe(0)
    expect(resultAt).toBeGreaterThan(0)
    await expect(winner.getByRole('table', { name: 'Участники матча' })).toBeVisible({ timeout: 8000 })
    expect(Date.now() - resultAt).toBeGreaterThanOrEqual(2500)
    await expect(winner.getByRole('heading', { name: 'Победа', exact: true })).toBeFocused()
    expect((await winner.locator('.results-full').boundingBox())!.width).toBe(486)
    await expect(winner.locator('.result-close')).toHaveCSS('background-image', /closeButton/)
    await expect(winner.locator('[data-result-player]')).toHaveCount(2)
    await expect(winner.locator('[data-result-player="ResultsWinner"] [data-result-xp]')).toHaveText('+20')
    await expect(winner.locator('[data-result-player="ResultsLoser"] [data-result-xp]')).toHaveText('+10')
    await expect(loser.locator('[data-result-player="ResultsWinner"]')).toContainText('Победа')
    await expect(loser.locator('[data-result-player="ResultsLoser"]')).toContainText('Поражение')
    await expect(winner.getByRole('region', { name: 'Награды за уровни' })).toContainText('Уровень 2')
    await expect(winner.getByRole('region', { name: 'Награды за уровни' })).toContainText('+25 золота')
    await expect(winner.getByRole('region', { name: 'Прогресс профиля' })).toContainText('До уровня 3: 30 опыта')
    await expect(winner.locator('[data-result-player="ResultsWinner"] [data-result-gold]')).toHaveText('0')
    const before = durable('ResultsWinner')
    expect(before).toEqual({ experience: 30, level: 2, gold: 25, energy: 40, reserved: 0, awards: 1 })
    const saved = (await current(winner)).last_result
    await winner.screenshot({ path: info.outputPath('results-level-up.png'), fullPage: true })
    await winner.reload()
    await expect(winner.getByRole('table', { name: 'Участники матча' })).toBeVisible()
    expect((await current(winner)).last_result).toEqual(saved)
    expect(durable('ResultsWinner')).toEqual(before)
    await winner.getByRole('button', { name: 'Закрыть итоги', exact: true }).click()
    await expect(winner.getByRole('button', { name: 'Готов', exact: true })).toBeVisible()
    expect(durable('ResultsWinner')).toEqual(before)
    await winner.getByRole('button', { name: 'Все итоги матча', exact: true }).click()
    await winner.reload()
    await expect(winner.getByRole('table', { name: 'Участники матча' })).toBeVisible()
    expect(durable('ResultsWinner')).toEqual(before)
    sql(`WITH changed AS (UPDATE profile_energy SET units=2,regen_anchor_at=CURRENT_TIMESTAMP WHERE profile_id=(SELECT id FROM profiles WHERE nickname_display='ResultsWinner') RETURNING units) SELECT row_to_json(changed) FROM changed`, true)
    await expect(winner.getByRole('button', { name: 'Ещё матч · 3 энергии', exact: true })).toBeDisabled()
    await expect(winner.getByRole('navigation', { name: 'После матча' })).toContainText('Для нового матча нужно 3 энергии. Сейчас 2.')
    await expect(winner.getByRole('button', { name: 'К подготовке', exact: true })).toBeEnabled()
    expect(durable('ResultsWinner').reserved).toBe(0)
    sql(`WITH changed AS (UPDATE profile_energy SET units=40,regen_anchor_at=NULL WHERE profile_id=(SELECT id FROM profiles WHERE nickname_display='ResultsWinner') RETURNING units) SELECT row_to_json(changed) FROM changed`, true)
    await expect(winner.getByRole('button', { name: 'Ещё матч · 3 энергии', exact: true })).toBeEnabled()
    expect(durable('ResultsWinner')).toEqual(before)
    await winner.getByRole('button', { name: 'Ещё матч · 3 энергии', exact: true }).click()
    await expect.poll(() => durable('ResultsWinner').reserved).toBe(3)
    await expect(winner.locator('.results-page')).toHaveCount(0)
    await loser.getByRole('button', { name: 'Ещё матч · 3 энергии', exact: true }).click()
    await battle(winner, 2)
    expect(durable('ResultsWinner').energy).toBe(37)
    expect(durable('ResultsWinner').awards).toBe(1)
    await expect(loser.locator('[data-item="dynamite"] b')).toHaveText('1/1')
  } finally { await context.close() }
})

type StoredPlayer = { name: string; from: number | null; to: number | null; outcome: string | null; xp: number }
function storedMatch(players: StoredPlayer[], canceled: boolean, sequence: number): string {
  const match = randomUUID(), room = randomUUID(), operation = randomUUID()
  const ended = new Date(Date.now() + sequence * 1000).toISOString()
  // These are historical result fixtures. A fresh smoke DB seeds only the
  // current release, so explicitly retain the real archived catalog they use.
  const archived = readFileSync(new URL('../../../content/releases/content-02.json', import.meta.url), 'utf8')
  const archivedID = JSON.parse(archived).id as string
  const archivedHash = createHash('sha256').update(archived).digest('hex')
  const statements = [
    `INSERT INTO content_releases(id,manifest,sha256,created_at) VALUES(${sqlLiteral(archivedID)},${sqlLiteral(archived)}::jsonb,decode('${archivedHash}','hex'),'${ended}') ON CONFLICT(id) DO NOTHING`,
    `INSERT INTO operations(id,operation_key,kind,request_hash,result,created_at) VALUES('${operation}','results-fixture:${operation}','match.result',decode(repeat('00',32),'hex'),'{}','${ended}')`,
    `INSERT INTO matches(id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,ended_at,finish_reason,terminal_operation_id) VALUES('${match}','${room}',1,${sqlLiteral(archivedID)},${canceled ? 'NULL' : "'fields-2'"},decode(repeat('00',32),'hex'),'${canceled ? 'canceled' : 'finished'}',${canceled ? 'NULL' : `'${ended}'::timestamptz-interval '1 minute'`},'${ended}','browser-fixture','${operation}')`,
    ...players.map((p, slot) => `INSERT INTO match_participants(match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,outcome,place_from,place_to,awarded_xp) SELECT '${match}',id,${slot},'done',1,'${slot === 0 ? 'r2-d3' : 'joe'}','{}',3,${p.outcome == null ? 'NULL' : `'${p.outcome}'`},${p.from ?? 'NULL'},${p.to ?? 'NULL'},${p.xp} FROM profiles WHERE nickname_display=${quoteName(p.name)}`),
    ...players.map(p => `UPDATE profiles SET experience=experience+${p.xp} WHERE nickname_display=${quoteName(p.name)}`),
    ...(canceled ? players.map(p => `INSERT INTO energy_entries(operation_id,profile_id,units_delta,reserved_delta,units_after,reserved_after,reason,created_at) SELECT '${operation}',id,3,0,40,0,'energy.refunded','${ended}' FROM profiles WHERE nickname_display=${quoteName(p.name)}`) : []),
  ]
  sql(`BEGIN; ${statements.join(';')}; COMMIT; SELECT to_json(true)`, true)
  return match
}

test('persisted four-player tables display shared places and every outcome without re-awarding', async ({ browser, baseURL }, info) => {
  const context = await browser.newContext({ baseURL, viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true })
  try {
    const names = ['ResultsSharedOne', 'ResultsSharedTwo', 'ResultsSharedThree', 'ResultsSharedFour']
    const pages: Page[] = []
    for (const name of names) { const page = await context.newPage(); await login(page, name); pages.push(page) }
    const outsider = await context.newPage(); await login(outsider, 'ResultsOutsider')
    const viewer = pages[0]
    const variants: { label: string; canceled: boolean; rows: Omit<StoredPlayer, 'name'>[]; width: number; height: number }[] = [
      { label: 'shared-third-fourth', canceled: false, width: 390, height: 844, rows: [
        { from: 1, to: 1, outcome: 'ordinary', xp: 20 }, { from: 2, to: 2, outcome: 'technical_defeat', xp: 0 }, { from: 3, to: 4, outcome: 'ordinary', xp: 0 }, { from: 3, to: 4, outcome: 'ordinary', xp: 0 },
      ] },
      { label: 'simultaneous-final', canceled: false, width: 844, height: 390, rows: [
        { from: 1, to: 2, outcome: 'simultaneous_final_defeat', xp: 0 }, { from: 1, to: 2, outcome: 'simultaneous_final_defeat', xp: 0 }, { from: 3, to: 3, outcome: 'voluntary_leave', xp: 0 }, { from: 4, to: 4, outcome: 'ordinary', xp: 0 },
      ] },
      { label: 'canceled', canceled: true, width: 320, height: 800, rows: names.map(() => ({ from: null, to: null, outcome: null, xp: 0 })) },
    ]
    for (const [index, variant] of variants.entries()) {
      // This fixture proves the durable HTTP-to-screen projection. The first
      // scenario above separately proves a real game’s result and level award.
      const id = storedMatch(variant.rows.map((row, i) => ({ ...row, name: names[i] })), variant.canceled, index)
      await expect.poll(async () => (await current(viewer)).last_result?.match_id).toBe(id)
      await expect(viewer.getByRole('table', { name: 'Участники матча' })).toBeVisible()
      await expect(viewer.locator('[data-result-player]')).toHaveCount(4)
      for (const [i, row] of variant.rows.entries()) {
        const result = viewer.locator(`[data-result-player="${names[i]}"]`)
        await expect(result.locator('.result-place')).toHaveText(row.from == null ? '—' : row.from === row.to ? String(row.from) : `${row.from}–${row.to}`)
        await expect(result.locator('[data-result-xp]')).toHaveText(`+${row.xp}`)
      }
      if (variant.label === 'shared-third-fourth') await expect(viewer.locator('[data-result-player="ResultsSharedTwo"]')).toContainText('Техническое поражение')
      if (variant.label === 'simultaneous-final') {
        await expect(viewer.getByRole('heading', { name: 'Никто не выжил', exact: true })).toBeVisible()
        await expect(viewer.locator('[data-result-player="ResultsSharedThree"]')).toContainText('Добровольный выход')
      }
      if (variant.canceled) await expect(viewer.locator('.own-result')).toContainText('Энергия возвращена. +3.')
      await expect(viewer.locator(`[data-result-player="${names[0]}"] img`).first()).toHaveAttribute('src', '/sprites/r2-d3-base-down.png')
      expect((await current(outsider)).last_result).toBeNull()
      const before = durable(names[0]); await viewer.reload()
      await expect(viewer.getByRole('table', { name: 'Участники матча' })).toBeVisible()
      expect(durable(names[0])).toEqual(before)
      await viewer.setViewportSize({ width: variant.width, height: variant.height })
      expect(await viewer.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
      await viewer.screenshot({ path: info.outputPath(`results-${variant.label}.png`), fullPage: true })
    }
    sql(`WITH changed AS (UPDATE profiles SET experience=3200,level=10 WHERE nickname_display='ResultsSharedOne' RETURNING experience) SELECT row_to_json(changed) FROM changed`, true)
    await expect(viewer.getByRole('region', { name: 'Прогресс профиля' })).toContainText('3200 опыта')
    await expect(viewer.getByRole('region', { name: 'Прогресс профиля' })).toContainText('Опыт продолжает накапливаться')
    await expect(viewer.getByRole('region', { name: 'Награды за уровни' })).toHaveCount(0)
    await viewer.getByRole('button', { name: 'Выбрать комнату', exact: true }).click()
    await expect(viewer.getByRole('heading', { name: 'Игровые комнаты', exact: true })).toBeFocused()
    await expect(viewer.getByRole('region', { name: 'Список комнат', exact: true })).toBeVisible()
    await expect(viewer.locator('.original-world')).not.toBeVisible()
  } finally { await context.close() }
})
