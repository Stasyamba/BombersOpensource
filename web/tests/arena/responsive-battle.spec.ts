import { expect, test, type Locator, type Page } from '@playwright/test'
import { arenaFixture } from './fixture'

const windows = [
  { width: 1440, height: 900, field: 1230, columns: 1 },
  { width: 1366, height: 768, field: 1106, columns: 1 },
  { width: 800, height: 600, field: 695, columns: 4 },
  { width: 600, height: 700, field: 584, columns: 4 },
  { width: 390, height: 844, field: 374, columns: 2 },
  { width: 320, height: 650, field: 304, columns: 2 },
  { width: 844, height: 390, field: 519, columns: 1 },
]

async function bounds(locator: Locator) {
  await expect(locator).toBeVisible()
  const rect = (await locator.boundingBox())!
  return { ...rect, right: rect.x + rect.width, bottom: rect.y + rect.height }
}

async function openBattle(page: Page, kind: 'quick' | 'friend' = 'quick') {
  const fixture = await arenaFixture(page)
  await page.goto('/')
  await expect(page.locator('.quick-hero-art img[data-art-mode="hd"]').first()).toBeVisible()
  fixture.play(kind)
  await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  await expect(page.locator('.arena')).toHaveAttribute('data-art-mode', 'hd')
  return fixture
}

test('keyboard battle fits responsive windows using the same authoritative arena and HUD', async ({ page }, info) => {
  const fixture = await openBattle(page)
  try {
    const frame = page.locator('.arena')
    const toolbar = page.locator('.battle-toolbar')
    const roster = page.locator('.classic-player')
    const meter = page.locator('.battle-metrics')
    const timer = page.locator('[data-battle-spiral]')
    const music = page.getByRole('button', { name: 'Музыка', exact: true })
    const effects = page.getByRole('button', { name: 'Эффекты', exact: true })
    const leave = page.getByRole('button', { name: 'Выйти', exact: true })
    await expect(music).toHaveCount(0)
    await page.evaluate(() => document.fonts.ready)

    for (const viewport of windows) {
      await page.setViewportSize(viewport)
      expect(await page.evaluate(() => matchMedia('(any-pointer: coarse)').matches)).toBe(false)
      await expect(frame.locator('.tile')).toHaveCount(187)
      await expect(frame.locator('.fire')).toHaveCount(6)
      await expect(frame.locator('.bomb')).toHaveCount(2)
      await expect(roster).toHaveCount(4)
      const arena = await bounds(frame)
      const controls = await bounds(toolbar)
      expect(Math.abs(arena.width - viewport.field)).toBeLessThan(2)
      expect(Math.abs(arena.width / 17 - arena.height / 11)).toBeLessThan(.02)
      expect(await frame.locator('.fire').first().evaluate(el => {
        const effect = el.getBoundingClientRect()
        const tile = el.parentElement!.querySelectorAll('.tile')[5 * 17 + 2]!.getBoundingClientRect()
        return Math.max(Math.abs(effect.x - tile.x), Math.abs(effect.y - tile.y), Math.abs(effect.width - tile.width), Math.abs(effect.height - tile.height))
      })).toBeLessThan(.3)
      expect(controls.x).toBeCloseTo(arena.x, 1)
      expect(controls.width).toBeCloseTo(arena.width, 1)
      expect(controls.y).toBeGreaterThan(arena.bottom)

      const players = await Promise.all((await roster.all()).map(bounds))
      if (viewport.columns === 1) {
        expect(players[0]!.x).toBeGreaterThan(arena.right)
        expect(new Set(players.map(player => player.x)).size).toBe(1)
        expect(players[3]!.y).toBeGreaterThan(players[2]!.y)
      } else {
        expect(players[0]!.y).toBeGreaterThan(controls.bottom)
        expect(players[0]!.x).toBeCloseTo(arena.x, 1)
        expect(new Set(players.map(player => player.x)).size).toBe(viewport.columns)
        expect(new Set(players.map(player => player.y)).size).toBe(4 / viewport.columns)
      }

      for (const target of [frame, toolbar, meter, timer, effects, leave, ...await roster.all()]) {
        const rect = await bounds(target)
        expect(rect.x).toBeGreaterThanOrEqual(0)
        expect(rect.y).toBeGreaterThanOrEqual(0)
        expect(rect.right).toBeLessThanOrEqual(viewport.width)
        expect(rect.bottom).toBeLessThanOrEqual(viewport.height)
      }
      expect((await bounds(effects)).right).toBeLessThanOrEqual((await bounds(leave)).x)
      await expect(toolbar).toContainText('WASD')
      await expect(toolbar.locator('[data-hud="bombs"] b')).toContainText('1/2')
      await expect(toolbar.locator('.battle-item small')).toContainText('1/2')
      await expect(toolbar.locator('.battle-item kbd')).toHaveText('X')
      await expect(roster.first().locator('.roster-own')).toHaveText('Ты')
      await expect(roster.first().locator('.arena-roster-health')).toHaveText('10/15')
      await expect(meter.locator('[data-hud="power"] b')).toHaveText('2')
      await expect(meter.locator('[data-hud="loot"] b')).toHaveText('4')
      await expect(page.locator('.arena-direction-left, .arena-touch-actions, .battle-console > .touch').first()).toBeHidden()
      const scroll = await page.evaluate(() => {
        const { clientWidth, scrollWidth, scrollHeight } = document.documentElement
        const overhanging = scrollWidth > innerWidth
          ? Array.from(document.querySelectorAll('main .arena-battle-layout *')).flatMap(el => {
              const { right } = el.getBoundingClientRect()
              return right > clientWidth + 1 ? [{ tag: el.tagName, class: el.getAttribute('class'), right: Math.round(right) }] : []
            }).slice(0, 12)
          : []
        return { width: scrollWidth, height: scrollHeight, overhanging }
      })
      expect(scroll).toEqual({ width: viewport.width, height: viewport.height, overhanging: [] })
      await page.screenshot({ path: info.outputPath(`responsive-battle-${viewport.width}x${viewport.height}.png`) })
    }
  } finally {
    await fixture.close()
  }
})

test('desktop keyboard, geometry changes, focus, sound and exit use existing battle actions', async ({ page }) => {
  const fixture = await openBattle(page)
  const moves = () => fixture.commands.filter(command => command.type === 'move')
  const actions = (type: string) => fixture.commands.filter(command => command.type === type)
  try {
    await page.keyboard.down('w')
    await expect.poll(() => moves().at(-1)).toMatchObject({ direction: 'up', pressed: true })
    await page.setViewportSize({ width: 390, height: 844 })
    await expect.poll(() => moves().at(-1)).toMatchObject({ direction: 'up', pressed: false })
    await page.keyboard.up('w')
    await page.keyboard.press('ArrowLeft')
    await expect.poll(() => moves().slice(-2).map(c => [c.direction, c.pressed])).toEqual([['left', true], ['left', false]])
    await page.keyboard.press('Space')
    await page.keyboard.press('x')
    const bomb = page.getByRole('button', { name: 'Бомба', exact: true })
    const item = page.getByRole('button', { name: 'Применить предмет', exact: true })
    await bomb.focus()
    await page.keyboard.down('Enter')
    await page.keyboard.down('Enter')
    await page.keyboard.up('Enter')
    await item.focus()
    await page.keyboard.press('Space')
    await expect.poll(() => actions('bomb').length).toBe(2)
    await expect.poll(() => actions('use_item').length).toBe(2)
    await item.click()
    await expect.poll(() => actions('use_item').length).toBe(3)

    const own = page.getByRole('button', { name: /^1\. Искра, ты/ })
    const leave = page.getByRole('button', { name: 'Выйти', exact: true })
    await page.keyboard.down('d')
    await expect.poll(() => moves().at(-1)).toMatchObject({ direction: 'right', pressed: true })
    await own.click()
    await expect.poll(() => moves().at(-1)).toMatchObject({ direction: 'right', pressed: false })
    await page.keyboard.up('d')
    const dialog = page.getByRole('dialog')
    await expect(dialog).toContainText('Искра · Ты')
    await dialog.getByRole('button', { name: 'Профиль', exact: true }).click()
    await expect(dialog).toContainText('2214 золота')
    await page.keyboard.press('Escape')
    await expect(own).toBeFocused()

    const music = page.getByRole('button', { name: 'Музыка', exact: true })
    const effects = page.getByRole('button', { name: 'Эффекты', exact: true })
    await expect(music).toHaveCount(0)
    await expect(effects).toHaveAttribute('aria-pressed', 'false')
    await effects.focus()
    await page.keyboard.press('Space')
    await expect(effects).toHaveAttribute('aria-pressed', 'true')
    await effects.click()
    await expect(effects).toHaveAttribute('aria-pressed', 'false')
    await expect.poll(() => actions('bomb').length).toBe(2)

    await leave.focus()
    await page.keyboard.press('Space')
    await expect(dialog).toHaveAccessibleName('Выйти из боя?')
    await expect(dialog).toContainText('Опыт за матч — 0')
    await dialog.getByRole('button', { name: 'Остаться' }).click()
    await expect(leave).toBeFocused()
    expect(fixture.calls.filter(call => call.path === '/api/rooms/leave')).toHaveLength(0)
    await leave.click()
    await dialog.getByRole('button', { name: 'Выйти', exact: true }).click()
    await expect.poll(() => fixture.calls.filter(call => call.path === '/api/rooms/leave').map(call => call.body)).toEqual([
      expect.objectContaining({ forfeit: true, match_id: '86b820ac-c7ca-43e8-8ba4-168a7388317d' }),
    ])
  } finally {
    await fixture.close()
  }
})

for (const kind of ['quick', 'friend'] as const) {
  test(`desktop ${kind} spectator retains named roster, actual loot and uses, and the appropriate exit`, async ({ page }, info) => {
    await page.setViewportSize({ width: 390, height: 844 })
    const fixture = await openBattle(page, kind)
    try {
      const spectatorWindows = [
        { width: 650, height: 345 }, { width: 390, height: 844 },
        { width: 800, height: 600 }, { width: 844, height: 390 },
      ]
      const intact = []
      for (const viewport of spectatorWindows) {
        await page.setViewportSize(viewport)
        intact.push(await bounds(page.locator('.arena')))
      }
      const longName = 'Длинное имя соперника для проверки'
      fixture.updatePlayer(1, { name: longName, bot_type: 'a' })
      fixture.updatePlayer(0, { alive: false, health: 0 })
      fixture.scene({ equipment: { selected: 'small-medkit', items: [{ code: 'small-medkit', uses: 0, total: 2 }], action: { cursor: 0 } } })
      const layout = page.locator('.arena-battle-layout')
      await expect(layout).toHaveAttribute('data-spectating', 'true')
      const status = layout.getByRole('status', { name: 'Наблюдение' })
      await expect(status.getByText('В игре 3/4', { exact: true })).toBeVisible()
      fixture.updatePlayer(3, { alive: false, health: 0 })
      const remaining = status.getByText('В игре 2/4', { exact: true })
      await expect(remaining).toBeVisible()
      await expect(status.locator('.battle-sr')).toHaveText('В игре 2 из 4')
      await expect(layout.locator('.classic-player-own .arena-roster-health')).toHaveText('0/15')
      await expect(layout.locator('[data-hud="loot"] b')).toHaveText('4')
      await expect(layout.locator('.battle-item small').first()).toHaveText('0/2 применений')
      await expect(layout.locator('.battle-item .battle-unavailable-key')).toHaveText('X')
      await expect(layout.locator('.battle-item button')).toHaveCount(0)
      const other = layout.getByRole('button', { name: new RegExp(longName) })
      await expect(other).toHaveAccessibleName(new RegExp(`\\[a\\]`, 'i'))
      expect(await other.locator('.roster-name').evaluate(el => el.scrollWidth > el.clientWidth)).toBe(true)

      const requeue = page.getByRole('button', { name: /Новый матч/ })
      for (const [index, viewport] of spectatorWindows.entries()) {
        await page.setViewportSize(viewport)
        const field = await bounds(layout.locator('.arena'))
        const notice = await bounds(layout.locator('.battle-requeue-slot'))
        expect(field).toEqual(intact[index])
        expect(notice.y).toBeGreaterThanOrEqual(field.bottom)
        const label = await remaining.evaluate(el => {
          const range = document.createRange()
          range.selectNodeContents(el)
          const text = range.getBoundingClientRect()
          const column = el.closest('p')!.getBoundingClientRect()
          return { lines: range.getClientRects().length, bottom: text.bottom, fits: text.left >= column.left && text.right <= column.right }
        })
        expect(label.lines).toBe(1)
        expect(label.fits).toBe(true)
        expect(label.bottom).toBeLessThanOrEqual(viewport.height)
        if (viewport.height === 345) continue
        const exit = await bounds(page.getByRole('button', { name: 'В меню', exact: true }))
        expect(exit.bottom).toBeLessThanOrEqual(viewport.height)
        if (viewport.width === 844) {
          expect(notice.bottom).toBeLessThanOrEqual(viewport.height)
          expect((await bounds(layout.locator('.battle-metrics'))).bottom).toBeLessThanOrEqual(exit.y)
          const labelLines = await layout.evaluate(el => {
            const exit = el.querySelector('.arena-console-leave')!
            const energy = Array.from(el.querySelector('.energy-balance')?.childNodes ?? [])
              .find(node => node.nodeType === Node.TEXT_NODE && node.textContent?.includes('энергии'))
            return (energy ? [exit, energy] : [exit]).map(node => {
              const range = document.createRange()
              range.selectNodeContents(node)
              return range.getClientRects().length
            })
          })
          expect(labelLines).toEqual(kind === 'quick' ? [1, 1] : [1])
        }
        if (kind === 'quick') {
          await expect(requeue).toBeEnabled()
          await expect(requeue).toHaveText(/3 энергии/)
          await expect(layout.locator('.energy-balance')).toContainText('34 / 40')
          const stock = await bounds(layout.locator('.energy-info summary'))
          expect(stock.bottom).toBeLessThanOrEqual(viewport.height)
          expect(stock.right).toBeLessThanOrEqual(notice.right)
          expect((await bounds(requeue)).bottom).toBeLessThanOrEqual(viewport.height)
          expect((await bounds(layout.getByText('Итоговые награды начисляются после завершения боя.'))).bottom).toBeLessThanOrEqual(viewport.height)
        } else {
          await expect(requeue).toHaveCount(0)
          expect((await bounds(layout.locator('.arena-friend-spectator'))).bottom).toBeLessThanOrEqual(viewport.height)
        }
        await page.screenshot({ path: info.outputPath(`responsive-battle-spectator-${kind}-${viewport.width}x${viewport.height}.png`) })
      }
      await expect(page.getByRole('button', { name: 'Музыка', exact: true })).toHaveCount(0)
      await expect(page.getByRole('button', { name: 'Эффекты', exact: true })).toBeVisible()
      if (kind === 'quick') {
        const stockInfo = layout.locator('.energy-info summary')
        await stockInfo.click()
        const note = layout.getByRole('note')
        await expect(note).toContainText('Вход в матч стоит 3 энергии.')
        expect(await note.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
        await page.keyboard.press('Escape')
        await expect(note).toBeHidden()
        await expect(stockInfo).toBeFocused()
      }
      fixture.scene({ equipment: { selected: 'small-medkit', items: [], action: { cursor: 0, error: 'Предмет недоступен' } } })
      const alert = await bounds(layout.getByRole('alert').filter({ hasText: 'Предмет недоступен' }))
      const field = await bounds(layout.locator('.arena'))
      expect(alert.x).toBeGreaterThanOrEqual(field.x)
      expect(alert.right).toBeLessThanOrEqual(field.right)
      expect(alert.y).toBeGreaterThanOrEqual(field.y)
      expect(alert.bottom).toBeLessThanOrEqual(field.bottom)
      expect(alert.bottom).toBeLessThan((await bounds(layout.locator('.battle-requeue-slot'))).y)
      const exit = page.getByRole('button', { name: 'В меню', exact: true })
      await exit.click()
      await expect(page.getByRole('dialog')).toBeHidden()
      const releasePath = kind === 'quick' ? '/api/rooms/quick/release' : '/api/rooms/leave'
      await expect.poll(() => fixture.calls.filter(call => call.path === releasePath).map(call => call.body)).toEqual([
        expect.objectContaining({ match_id: '86b820ac-c7ca-43e8-8ba4-168a7388317d', ...(kind === 'quick' ? { release_id: expect.any(String) } : { forfeit: true }) }),
      ])
    } finally {
      await fixture.close()
    }
  })
}

test('legacy artwork keeps the compact field and the quick requeue releases before starting search', async ({ page }) => {
  await page.setViewportSize({ width: 800, height: 600 })
  await page.route('**/generated/art/hd-v1/hero/*.png', route => route.abort())
  const fixture = await arenaFixture(page)
  try {
    await page.goto('/')
    await expect(page.locator('.quick-home')).toBeVisible()
    fixture.play()
    await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
    const arena = page.locator('.arena')
    await expect(arena).toHaveAttribute('data-art-mode', 'legacy')
    await expect(arena.locator('.hero img[data-art-mode="legacy"]').first()).toBeVisible()
    const playing = await bounds(arena)
    expect(Math.abs(playing.width - 695)).toBeLessThan(2)

    fixture.updatePlayer(0, { alive: false, health: 0 })
    await expect(page.locator('.arena-battle-layout')).toHaveAttribute('data-spectating', 'true')
    expect(await bounds(arena)).toEqual(playing)
    const requeue = page.getByRole('button', { name: 'Новый матч · 3 энергии', exact: true })
    await requeue.click()
    const writes = () => fixture.calls.filter(call => call.method === 'POST' && call.path.startsWith('/api/rooms/quick'))
    await expect.poll(() => writes()).toEqual([
      expect.objectContaining({ path: '/api/rooms/quick/release', body: expect.objectContaining({ match_id: '86b820ac-c7ca-43e8-8ba4-168a7388317d', release_id: expect.any(String) }) }),
      expect.objectContaining({ path: '/api/rooms/quick', body: expect.objectContaining({ search_id: expect.any(String) }) }),
    ])
  } finally {
    await fixture.close()
  }
})
