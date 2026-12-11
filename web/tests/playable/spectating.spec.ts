import { test, expect, type Page } from '@playwright/test'
import { artFixture } from './hd-art.helpers'
import type { SavedResult } from '../../src/PlayableResults'

const match = 'art-recovery-1'
const nextMatch = 'second-quick-match'
const requeue = (page: Page) => page.getByRole('button', { name: 'Новый матч · 3 энергии' })
const finalResult: SavedResult = {
  match_id: match, state: 'finished', outcome: 'ordinary',
  place_from: 3, place_to: 3, xp: 4, gold: 1,
  participants: [{ nickname: 'ArtQA', own: true, outcome: 'ordinary', place_from: 3, place_to: 3, xp: 4, gold: 1 }],
}
const keyCommands = new Set(['move', 'bomb', 'use_item'])
const battleGeometry = (page: Page) => page.locator('.battle-field,.battle-roster').evaluateAll(elements =>
  elements.map(element => {
    const { x,y,width,height } = element.getBoundingClientRect()
    return { x:x+scrollX,y:y+scrollY,width,height }
  }))

test('death releases battle input while other players finish and only the confirmed result takes over', async ({ page }) => {
  await page.setViewportSize({width:1280,height:800})
  const fixture = await artFixture(page)
  await page.goto('/')
  await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  const geometry = await battleGeometry(page)
  await page.keyboard.down('ArrowRight')
  await expect.poll(() => fixture.commands.some(command => command.type === 'move')).toBe(true)
  fixture.states({ alive: false })
  await expect(page.getByRole('heading', {name: 'Вы выбыли'})).toBeVisible()
  await expect(page.getByRole('status', {name:'Наблюдение'}).getByText('В игре 2/3', {exact:true})).toBeVisible()
  await expect(page.getByRole('button',{name:/ArtQA.*Здоровье 0\/15.*Выбыли/})).toBeVisible()
  await expect(page.getByRole('heading',{name:'Поражение',exact:true})).toHaveCount(0)
  await expect(requeue(page)).toBeEnabled()
  await expect(page.locator('.arena-keyboard-hint')).toBeHidden()
  await expect(page.locator('.battle-bomb')).toBeDisabled()
  await expect(page.locator('.hero-dead[aria-label="ArtQA, здоровье 0"]')).toBeVisible()
  expect(await battleGeometry(page)).toEqual(geometry)
  const commands = fixture.commands.filter(command => keyCommands.has(command.type)).length
  await page.keyboard.up('ArrowRight')
  for (const key of ['ArrowLeft','KeyW','Space','KeyX']) await page.keyboard.press(key)
  await page.waitForTimeout(280)
  expect(await page.evaluate(() => scrollY)).toBe(0)
  expect(fixture.commands.filter(command => keyCommands.has(command.type))).toHaveLength(commands)
  expect(await battleGeometry(page)).toEqual(geometry)
  await page.getByRole('button', {name:'Профиль',exact:true}).click()
  await expect(page.getByRole('dialog',{name:'Профиль'})).toBeVisible()
  await page.keyboard.press('Space')
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).not.toBeVisible()
  expect(await page.evaluate(() => scrollY)).toBe(0)
  await page.evaluate(() => document.activeElement instanceof HTMLElement && document.activeElement.blur())

  fixture.scene({ phase:'result', winner:'Robo' })
  await expect(page.locator('.arena .result')).toBeVisible()
  await expect(requeue(page)).toHaveCount(0)
  await page.keyboard.press('Enter')
  expect(fixture.calls.filter(call => call.startsWith('POST /api/rooms/quick'))).toHaveLength(0)
  fixture.publishResult(finalResult)
  fixture.home()
  await expect(page.getByRole('heading', { name:'Поражение',exact:true })).toBeVisible()
  await expect(page.locator('.quick-results')).toHaveAttribute('data-result-match',match)
})

test('the low-energy spectator stays in the match when Enter cannot fund a new game', async ({ page }) => {
  const fixture = await artFixture(page)
  fixture.energy(2)
  fixture.states({ alive:false })
  await page.goto('/')
  await expect(page.getByRole('heading',{name:'Вы выбыли'})).toBeVisible()
  await expect(requeue(page)).toBeDisabled()
  await expect(page.getByText(/Не хватает 1 энергии/)).toHaveCount(1)
  await expect(page.getByText('Enter — начать новый матч.')).toHaveCount(0)
  await page.keyboard.press('Enter')
  await expect(page.locator('.game')).toHaveAttribute('data-phase','playing')
  expect(fixture.calls.filter(call => call.startsWith('POST /api/rooms/quick'))).toHaveLength(0)
})

test('Enter releases one quick match and a late result leaves the next game in place', async ({ page }) => {
  const fixture = await artFixture(page)
  fixture.states({ alive:false })
  let releases = 0, searches = 0
  await page.route('**/api/rooms/quick/release', async route => {
    releases++
    expect(route.request().postDataJSON()).toMatchObject({match_id:match,room_id:'quick-art'})
    fixture.home()
    await route.fulfill({json:{}})
  })
  await page.route('**/api/rooms/quick', async route => {
    searches++
    fixture.publishResult(finalResult)
    fixture.states({ alive:true })
    fixture.play(nextMatch)
    await route.fulfill({json:{}})
  })
  await page.goto('/')
  await expect(requeue(page)).toBeEnabled()
  await page.keyboard.press('Enter')
  await expect.poll(() => searches).toBe(1)
  expect(releases).toBe(1)
  await expect(page.locator('.game')).toHaveAttribute('data-connection','connected')
  await expect(page.getByRole('heading',{name:'Вы выбыли'})).toHaveCount(0)
  await expect(page.locator('.quick-results')).toHaveCount(0)
  expect(releases).toBe(1)
})

test('a friend spectator can return to the menu and a late result keeps them there', async ({ page }) => {
  const fixture = await artFixture(page)
  fixture.play(match,'friend')
  fixture.states({ alive:false })
  let leaves = 0
  await page.route('**/api/rooms/leave', async route => {
    leaves++
    expect(route.request().postDataJSON()).toMatchObject({match_id:match,room_id:'friend-art'})
    fixture.home()
    await route.fulfill({json:{}})
  })
  await page.goto('/')
  await expect(page.getByRole('heading',{name:'Вы выбыли'})).toBeVisible()
  await expect(page.getByText('Можно досмотреть матч или вернуться в меню.')).toBeVisible()
  await expect(requeue(page)).toHaveCount(0)
  await page.keyboard.press('Enter')
  expect(leaves).toBe(0)
  await page.getByRole('button',{name:'В меню',exact:true}).click()
  await expect(page.locator('.quick-home')).toBeVisible()
  fixture.publishResult(finalResult)
  const received = page.waitForResponse(response => response.url().endsWith('/api/state'))
  await received
  await expect(page.locator('.quick-home')).toBeVisible()
  await expect(page.locator('.quick-results')).toHaveCount(0)
  expect(leaves).toBe(1)
})
