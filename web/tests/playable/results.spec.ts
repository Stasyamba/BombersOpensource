import { createHash, randomUUID } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { expect, test, type Page } from '@playwright/test'
import { economySQL, fundTestProfile, sqlLiteral } from './economy-fixtures'
import { battle, equipShopItem, groupRoom, openGear, roomAPI, selectShopItem } from './rooms-helpers'
import { login } from './ui-helpers'
import type { SavedResult } from '../../src/PlayableResults'

function quoteName(name: string): string {
  if (!/^Results[A-Za-z0-9]+$/.test(name) || name.length > 24) throw new Error('Unexpected results fixture nickname')
  return `'${name}'`
}
async function current(page: Page) { return (await roomAPI(page, '/api/state')).body }
function durable(name: string) {
  return economySQL<{ experience: number; level: number; gold: number; energy: number; reserved: number; awards: number }>(`SELECT json_build_object('experience',p.experience,'level',p.level,'gold',w.balance,'energy',e.units,'reserved',e.reserved_units,'awards',(SELECT count(*) FROM level_awards WHERE profile_id=p.id)) FROM profiles p JOIN wallets w ON w.profile_id=p.id AND w.currency='gold' JOIN profile_energy e ON e.profile_id=p.id WHERE p.nickname_display=${quoteName(name)}`)
}

async function resultByID(page: Page, match: string): Promise<SavedResult> {
  const response = await roomAPI(page, `/api/results/${match}`)
  expect(response.status).toBe(200)
  return response.body
}

const resultScreen = (page: Page) => page.getByRole('region', { name: 'Итоги матча', exact: true })

test('current friend result shows the place and level award, persists through reload and returns for a rematch', async ({ browser, baseURL }, info) => {
  const context = await browser.newContext({ baseURL })
  try {
    const winner = await context.newPage(), loser = await context.newPage()
    let resultAt = 0
    winner.on('websocket', socket => socket.on('framereceived', event => {
      const frame = JSON.parse(event.payload.toString())
      if (frame.phase === 'result' && !resultAt) resultAt = Date.now()
    }))
    await login(winner, 'ResultsWinner')
    await login(loser, 'ResultsLoser')
    economySQL(`WITH changed AS (UPDATE profiles SET experience=10,version=version+1 WHERE nickname_display='ResultsWinner' RETURNING experience) SELECT row_to_json(changed) FROM changed`, true)
    await expect.poll(async () => (await current(winner)).profile.experience).toBe(10)
    await winner.getByRole('button', { name: 'Открыть профиль', exact: true }).click()
    await expect(winner.getByRole('region', { name: 'Прогресс профиля' })).toContainText('До уровня 2: 20 опыта')

    fundTestProfile('ResultsLoser', { crystals: 1 })
    await openGear(loser)
    await loser.locator('.shop-exchange summary').click()
    await loser.locator('[data-offer="small-gold"] button').click()
    await expect(loser.locator('.shop-balance')).toContainText('100 золота')
    await selectShopItem(loser, 'dynamite')
    const offer = loser.locator('[data-offer="dynamite"]')
    await offer.getByRole('button', { name: 'Купить', exact: true }).click()
    await expect(offer).toContainText('1 применение за матч')
    await equipShopItem(loser, 'dynamite')
    const room = await groupRoom([winner, loser])
    await Promise.all([winner, loser].map(page => page.getByRole('button', { name: 'Готов', exact: true }).click()))
    await battle(winner, 2)
    await battle(loser, 2)
    await expect(loser.locator('.battle-item')).toContainText('1/1')
    await expect(loser.locator('.hero', { hasText: 'ResultsLoser' })).toHaveAttribute('data-invulnerable', 'false')
    await loser.getByRole('button', { name: 'Применить предмет', exact: true }).click()
    await expect(loser.locator('.dynamite')).toBeVisible()
    await expect(winner.locator('.result')).toContainText('ResultsWinner', { timeout: 8000 })
    await expect(resultScreen(winner)).toHaveCount(0)
    expect(resultAt).toBeGreaterThan(0)
    await expect(resultScreen(winner)).toBeVisible({ timeout: 10_000 })
    expect(Date.now() - resultAt).toBeGreaterThanOrEqual(2500)
    await expect(resultScreen(winner).getByRole('heading', { name: 'Победа', exact: true })).toBeFocused()
    await expect(resultScreen(winner)).toContainText('1-е место')
    await expect(resultScreen(winner)).toContainText('+20')
    await expect(resultScreen(winner)).toContainText('Уровень 2 · +25 золота')
    await expect(resultScreen(loser)).toContainText('2-е место')
    await expect(resultScreen(loser)).toContainText('+10')
    await expect(winner.getByRole('table', { name: 'Участники матча' })).toHaveCount(0)
    await expect(winner.getByRole('button', { name: /^Ещё матч/ })).toHaveCount(0)
    const before = durable('ResultsWinner')
    expect(before).toEqual({ experience: 30, level: 2, gold: 25, energy: 40, reserved: 0, awards: 1 })
    const saved = (await current(winner)).last_result
    const addressed = await resultByID(winner, saved.match_id)
    expect(addressed.participants).toEqual(expect.arrayContaining([
      expect.objectContaining({ nickname: 'ResultsWinner', outcome: 'ordinary', place_from: 1, xp: 20, gold: 0, own: true }),
      expect.objectContaining({ nickname: 'ResultsLoser', outcome: 'ordinary', place_from: 2, xp: 10, own: false }),
    ]))
    await winner.screenshot({ path: info.outputPath('current-result-level-up.png'), fullPage: true })
    await winner.reload()
    await expect(resultScreen(winner)).toContainText('Уровень 2 · +25 золота')
    expect(await resultByID(winner, saved.match_id)).toEqual(addressed)
    expect(durable('ResultsWinner')).toEqual(before)
    for (const page of [winner, loser]) await page.getByRole('button', { name: 'В комнату', exact: true }).click()
    const preparation = winner.getByRole('region', { name: 'Подготовка матча', exact: true })
    await expect(preparation).toBeVisible()
    await winner.reload()
    await expect(preparation).toBeVisible()
    await expect(resultScreen(winner)).toHaveCount(0)
    expect((await current(winner)).room.id).toBe(room)
    expect(durable('ResultsWinner')).toEqual(before)

    economySQL(`WITH changed AS (UPDATE profile_energy SET units=2,regen_anchor_at=CURRENT_TIMESTAMP WHERE profile_id=(SELECT id FROM profiles WHERE nickname_display='ResultsWinner') RETURNING units) SELECT row_to_json(changed) FROM changed`, true)
    const ready = preparation.getByRole('button', { name: 'Готов', exact: true })
    await expect(ready).toBeDisabled()
    await expect(preparation).toContainText('Не хватает 1 энергии')
    expect(durable('ResultsWinner').reserved).toBe(0)
    economySQL(`WITH changed AS (UPDATE profile_energy SET units=40,regen_anchor_at=NULL WHERE profile_id=(SELECT id FROM profiles WHERE nickname_display='ResultsWinner') RETURNING units) SELECT row_to_json(changed) FROM changed`, true)
    await expect(ready).toBeEnabled()
    expect(durable('ResultsWinner')).toEqual(before)
    await ready.click()
    await expect.poll(() => durable('ResultsWinner').reserved).toBe(3)
    await loser.getByRole('button', { name: 'Готов', exact: true }).click()
    await battle(winner, 2)
    await battle(loser, 2)
    expect(durable('ResultsWinner').energy).toBe(37)
    expect(durable('ResultsWinner').awards).toBe(1)
    await expect(loser.locator('.battle-item')).toContainText('1/1')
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
  economySQL(`BEGIN; ${statements.join(';')}; COMMIT; SELECT to_json(true)`, true)
  return match
}

test('historical four-player results preserve shared places and outcomes without reopening in the menu', async ({ browser, baseURL }, info) => {
  const context = await browser.newContext({ baseURL, viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true })
  try {
    const names = ['ResultsSharedOne', 'ResultsSharedTwo', 'ResultsSharedThree', 'ResultsSharedFour']
    const pages = await Promise.all(names.map(() => context.newPage()))
    for (const [index, page] of pages.entries()) await login(page, names[index])
    const outsider = await context.newPage()
    await login(outsider, 'ResultsOutsider')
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
      // Addressed historical results remain readable by their participants.
      const id = storedMatch(variant.rows.map((row, i) => ({ ...row, name: names[i] })), variant.canceled, index)
      await expect.poll(async () => (await current(viewer)).last_result?.match_id).toBe(id)
      const stored = await resultByID(viewer, id)
      expect(stored.state).toBe(variant.canceled ? 'canceled' : 'finished')
      expect(stored.participants).toHaveLength(4)
      for (const [i, row] of variant.rows.entries()) {
        expect(stored.participants?.find(player => player.nickname === names[i])).toMatchObject({
          own: i === 0, place_from: row.from, place_to: row.to, outcome: row.outcome, xp: row.xp,
        })
      }
      if (variant.canceled) expect(stored.energy_refunded).toBe(3)
      else expect(stored.participants?.find(player => player.own)?.character_code).toBe('r2-d3')
      expect((await roomAPI(outsider, `/api/results/${id}`)).status).toBe(404)
      expect((await current(outsider)).last_result).toBeNull()
      const before = durable(names[0])
      await viewer.reload()
      await expect(viewer.locator('.quick-home')).toBeVisible()
      await expect(resultScreen(viewer)).toHaveCount(0)
      expect(await resultByID(viewer, id)).toEqual(stored)
      expect(durable(names[0])).toEqual(before)
      await viewer.setViewportSize({ width: variant.width, height: variant.height })
      expect(await viewer.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
      await viewer.screenshot({ path: info.outputPath(`no-archived-result-${variant.label}.png`), fullPage: true })
    }
    economySQL(`WITH changed AS (UPDATE profiles SET experience=3200,level=10,version=version+1 WHERE nickname_display='ResultsSharedOne' RETURNING experience) SELECT row_to_json(changed) FROM changed`, true)
    await viewer.getByRole('button', { name: 'Открыть профиль', exact: true }).click()
    const progress = viewer.getByRole('region', { name: 'Прогресс профиля' })
    await expect(progress).toContainText('3200 опыта')
    await expect(progress).toContainText('Опыт продолжает накапливаться')
    await expect(progress.locator('.next-level-reward')).toHaveCount(0)
  } finally { await context.close() }
})
