import { test, expect, type Page } from '@playwright/test'
import { readFileSync } from 'node:fs'
import type MusicManifest from '../../../audio/battle-music.json'
const manifest: typeof MusicManifest = JSON.parse(readFileSync('../audio/battle-music.json', 'utf8'))
import { artFixture } from './hd-art.helpers'

const effectsPath = '/sfx/local-selected/bomb-v01.mp3'
const volumes = (page: Page) => ({
  music: page.getByRole('slider', { name: 'Громкость музыки' }),
  effects: page.getByRole('slider', { name: 'Громкость эффектов' }),
})
const plays = (page: Page) => ({
  music: page.getByRole('button', { name: 'Музыка', exact: true }),
  effects: page.getByRole('button', { name: 'Эффекты', exact: true }),
})

type Play = { track: string; time: number; offset: number; duration: number }
type NativeProbe = {
  music: Play[]
  effects: { path: string; volume: number }[]
  stereo: number[][]
  hidden: (value: boolean) => void
  meter: () => number
}

async function spyOnAudio(page: Page, shorten = false) {
  await page.addInitScript(({ shorten, tracks }) => {
    const names = new WeakMap<AudioBuffer, string>()
    const analyses: AnalyserNode[] = []
    const probe: NativeProbe = {
      music: [], effects: [], stereo: [],
      hidden(value) {
        Object.defineProperty(document, 'hidden', { configurable: true, get: () => value })
        document.dispatchEvent(new Event('visibilitychange'))
      },
      meter() {
        return Math.max(0, ...analyses.map(analyser => {
          const values = new Float32Array(analyser.fftSize)
          analyser.getFloatTimeDomainData(values)
          return Math.sqrt(values.reduce((sum, sample) => sum + sample * sample, 0) / values.length)
        }))
      },
    }
    Object.assign(window, { nativeAudio: probe })

    const originalDecode = BaseAudioContext.prototype.decodeAudioData
    BaseAudioContext.prototype.decodeAudioData = async function (bytes: ArrayBuffer) {
      const track = tracks.find(value => value.bytes === bytes.byteLength)
      // The duplicate sizes in v09 and v12 require lookup from the intercepted response.
      const output = track ? (urls.get(bytes) ?? track.output) : undefined
      const audio = await originalDecode.call(this, bytes)
      if (!output) return audio
      probe.stereo.push([audio.numberOfChannels, audio.sampleRate])
      const length = output.includes('v07') ? 9 : 5
      const shortened = shorten ? this.createBuffer(audio.numberOfChannels, length * audio.sampleRate, audio.sampleRate) : audio
      if (shorten) for (let channel = 0; channel < audio.numberOfChannels; channel++) {
        shortened.copyToChannel(audio.getChannelData(channel).slice(0, length * audio.sampleRate), channel)
      }
      names.set(shortened, output)
      return shortened
    }
    const urls = new WeakMap<ArrayBuffer, string>()
    const bytes = Response.prototype.arrayBuffer
    Response.prototype.arrayBuffer = async function () {
      const data = await bytes.call(this)
      if (this.url.includes('/music/battle/')) urls.set(data, new URL(this.url).pathname.split('/').at(-1)!)
      return data
    }
    const start = AudioBufferSourceNode.prototype.start
    AudioBufferSourceNode.prototype.start = function (time = 0, offset = 0, duration?: number) {
      const track = this.buffer && names.get(this.buffer)
      if (track) probe.music.push({ track, time, offset, duration: duration ?? this.buffer!.duration })
      return duration === undefined ? start.call(this, time, offset) : start.call(this, time, offset, duration)
    }
    const connect = AudioNode.prototype.connect
    AudioNode.prototype.connect = function (target: AudioNode | AudioParam, output = 0, input = 0) {
      if (this instanceof GainNode && target instanceof AudioDestinationNode) {
        const analyser = this.context.createAnalyser()
        analyser.fftSize = 1024
        connect.call(this, analyser, 0, 0)
        analyses.push(analyser)
      }
      if (target instanceof AudioNode) return connect.call(this, target, output, input)
      return connect.call(this, target as unknown as AudioNode, output)
    }
    const mediaPlay = HTMLMediaElement.prototype.play
    HTMLMediaElement.prototype.play = async function () {
      await mediaPlay.call(this)
      probe.effects.push({ path: new URL(this.src).pathname, volume: this.volume })
    }
  }, { shorten, tracks: manifest.tracks })
}
function sample(page: Page) {
  return page.evaluate(() => {
    const probe = (window as Window & { nativeAudio: NativeProbe }).nativeAudio
    return { meter: probe.meter(), music: probe.music, effects: probe.effects, stereo: probe.stereo }
  })
}

test('main sliders commit a drag to zero, restore the previous level and persist independently', async ({ page }, info) => {
  await artFixture(page, 'home')
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.goto('/')
  const { music, effects } = volumes(page)
  await expect(music).toHaveValue('60')
  await expect(effects).toHaveValue('80')
  const volumeGroup = page.getByRole('group', { name: 'Звук' })
  const desktop = await volumeGroup.boundingBox()
  expect(desktop?.width).toBe(624)
  const box = await music.boundingBox()
  expect(box?.height).toBeGreaterThanOrEqual(44)
  if (!box) throw new Error('Missing music slider')
  await page.mouse.move(box.x + box.width * 0.6, box.y + box.height / 2)
  await page.mouse.down()
  await page.mouse.move(box.x + 1, box.y + box.height / 2, { steps: 10 })
  await page.mouse.up()
  await expect(music).toHaveValue('0')
  await expect(plays(page).music).toHaveAttribute('aria-pressed', 'true')
  await expect(effects).toHaveValue('80')
  await plays(page).music.click()
  await expect(music).toHaveValue('60')
  await effects.focus()
  await effects.press('ArrowLeft')
  await effects.press('ArrowLeft')
  await expect(effects).toHaveValue('78')
  await page.reload()
  await expect(volumes(page).effects).toHaveValue('78')
  await page.setViewportSize({ width: 390, height: 844 })
  await volumes(page).effects.press('ArrowRight')
  await volumes(page).effects.press('ArrowRight')
  await page.evaluate(() => {
    (document.activeElement as HTMLElement).blur()
    window.scrollTo(0, 0)
  })
  for (const control of [page.getByRole('button', { name: /^Играть/ }), volumes(page).music, volumes(page).effects])
    await expect(control).toBeInViewport({ ratio: 1 })
  const footer = page.getByRole('navigation', { name: 'Другие возможности' })
  for (const control of await footer.getByRole('button').all()) await expect(control).toBeInViewport({ ratio: 0.5 })
  expect(await page.evaluate(() => window.scrollY)).toBe(0)
  await page.screenshot({ path: info.outputPath('music-menu-mobile.png') })
  await page.setViewportSize({ width: 1280, height: 900 })
  await volumeGroup.scrollIntoViewIfNeeded()
  await page.screenshot({ path: info.outputPath('music-menu-desktop.png'), fullPage: true })
})

test('legacy mute migrates before an actual compact touch toggle', async ({ browser }, info) => {
  const context = await browser.newContext({ viewport: { width: 667, height: 375 }, hasTouch: true, isMobile: true })
  try {
    const page = await context.newPage()
    await page.addInitScript(() => { localStorage.setItem('bombers-sound-enabled', 'false') })
    const fixture = await artFixture(page)
    fixture.scene({ equipment: { selected: 'dynamite', items: [{ code: 'dynamite', uses: 1, total: 1 }], action: { cursor: 0 } } })
    await page.goto('/')
    await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
    const { music, effects } = plays(page)
    await expect(music).toHaveAttribute('aria-pressed', 'true')
    await expect(effects).toHaveAttribute('aria-pressed', 'true')
    await expect(page.getByRole('group', { name: 'Звук' }).getByRole('button')).toHaveCount(2)
    await expect(volumes(page).music).toHaveCount(0)
    const field = await page.locator('.battle-field').boundingBox()
    const profile = page.getByRole('button', { name: 'Профиль', exact: true })
    const leave = page.getByRole('button', { name: 'Выйти', exact: true })
    const profileBefore = await profile.boundingBox()
    const leaveBefore = await leave.boundingBox()
    for (const viewport of [{ width: 667, height: 375 }, { width: 736, height: 414 }, { width: 844, height: 390 }]) {
      await page.setViewportSize(viewport)
      const buttons = await page.getByRole('group', { name: 'Звук' }).getByRole('button').all()
      const markers = await page.locator('.battle-feedback > span:visible').all()
      expect(markers.length).toBeGreaterThanOrEqual(4)
      for (const button of buttons) {
        const soundRect = (await button.boundingBox())!
        for (const marker of markers) {
          const textRect = (await marker.boundingBox())!
          const overlaps = soundRect.x < textRect.x + textRect.width && textRect.x < soundRect.x + soundRect.width &&
            soundRect.y < textRect.y + textRect.height && textRect.y < soundRect.y + soundRect.height
          expect(overlaps, await marker.textContent()).toBe(false)
        }
      }
    }
    await page.setViewportSize({ width: 667, height: 375 })
    const totals = { capacity: 0, power_cells: 0, speed_milli_cells_per_second: 0, healed_health: 0, gold: 0 }
    fixture.scene({ equipment: { selected: 'dynamite', items: [{ code: 'dynamite', uses: 1, total: 1 }], action: { cursor: 0 } }, pickup_totals: totals })
    await expect(page.locator('[data-hud=loot]')).toHaveText('Добыча 0')
    await page.waitForTimeout(120)
    fixture.scene({ equipment: { selected: 'dynamite', items: [{ code: 'dynamite', uses: 1, total: 1 }], action: { cursor: 0 } },
      pickup_totals: { capacity: 1, power_cells: 2, speed_milli_cells_per_second: 125, healed_health: 4, gold: 5 } })
    const pickup = page.locator('.pickup-feedback')
    await expect(pickup).toHaveAttribute('title', /Вместимость.*Мощность.*Скорость.*Здоровье.*Золото/)
    const scrollable = await pickup.evaluate(element => {
      element.scrollTop = element.scrollHeight
      return { scrolled: element.scrollTop, visibleBottom: element.scrollTop + element.clientHeight, total: element.scrollHeight }
    })
    expect(scrollable.scrolled).toBeGreaterThan(0)
    expect(scrollable.visibleBottom).toBe(scrollable.total)
    const pickupRect = (await pickup.boundingBox())!
    expect(pickupRect.x + pickupRect.width).toBeLessThan((await music.boundingBox())!.x)
    for (const button of [music, effects]) {
      const bounds = await button.boundingBox()
      expect(bounds?.width).toBeGreaterThanOrEqual(44)
      expect(bounds?.height).toBeGreaterThanOrEqual(44)
      expect(bounds!.y + bounds!.height).toBeLessThanOrEqual(leaveBefore!.y)
    }
    await music.tap()
    await expect(music).toHaveAttribute('aria-pressed', 'false')
    await expect(effects).toHaveAttribute('aria-pressed', 'true')
    await effects.tap()
    await expect(effects).toHaveAttribute('aria-pressed', 'false')
    expect(await page.locator('.battle-field').boundingBox()).toEqual(field)
    for (const button of await page.locator('.arena-touch-actions button:visible, .arena-direction-left button:visible').all()) {
      await expect(button).toBeInViewport({ ratio: 1 })
      const bounds = (await button.boundingBox())!
      const reachable = await button.evaluate((element, [x, y]) => element.contains(document.elementFromPoint(x, y)), [bounds.x + bounds.width / 2, bounds.y + bounds.height / 2])
      expect(reachable).toBe(true)
    }
    expect(await profile.boundingBox()).toEqual(profileBefore)
    expect(await leave.boundingBox()).toEqual(leaveBefore)
    await page.screenshot({ path: info.outputPath('music-battle-compact.png') })
    await profile.tap()
    await expect(page.getByRole('dialog')).toBeVisible()
    await page.getByRole('button', { name: 'Закрыть окно' }).tap()
    await leave.tap()
    await expect(page.getByRole('heading', { name: 'Выйти из боя?' })).toBeVisible()
  } finally { await context.close() }
})

test('native stereo soundtrack and an ordinary explosion honor independent toggles and battle visibility', async ({ page }, info) => {
  await spyOnAudio(page)
  const fixture = await artFixture(page)
  fixture.countdown()
  await page.goto('/')
  await expect(page.locator('.game')).toHaveAttribute('data-phase', 'countdown')
  await page.locator('.battle-field').click()
  expect((await sample(page)).music).toEqual([])
  fixture.play()
  await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  await expect.poll(async () => (await sample(page)).meter).toBeGreaterThan(0.0001)
  expect((await sample(page)).stereo[0]?.[0]).toBe(2)
  expect(manifest.tracks.map(track => track.output)).toContain((await sample(page)).music[0]?.track)

  await plays(page).effects.click()
  expect((await sample(page)).meter).toBeGreaterThan(0.0001)
  fixture.scene({ bombs: [] })
  await page.waitForTimeout(100)
  expect((await sample(page)).effects.some(value => value.path === effectsPath)).toBe(false)

  await plays(page).music.click()
  await expect.poll(async () => (await sample(page)).meter).toBe(0)
  await plays(page).effects.click()
  fixture.scene({ bombs: [{ kind:'ordinary', owner:'ArtQA', x: 4, y: 5 }] })
  await page.waitForTimeout(150)
  fixture.scene({ bombs: [] })
  await expect.poll(async () => (await sample(page)).effects).toContainEqual({ path: effectsPath, volume: 0.35 })

  await plays(page).music.click()
  await expect.poll(async () => (await sample(page)).meter).toBeGreaterThan(0.0001)
  fixture.states({ alive: false })
  await expect(page.getByRole('heading',{name:'Вы выбыли'})).toBeVisible()
  expect((await sample(page)).meter).toBeGreaterThan(0.0001)
  await page.evaluate(() => (window as Window & { nativeAudio: NativeProbe }).nativeAudio.hidden(true))
  await expect.poll(async () => (await sample(page)).meter).toBe(0)
  await page.evaluate(() => (window as Window & { nativeAudio: NativeProbe }).nativeAudio.hidden(false))
  await expect.poll(async () => (await sample(page)).meter).toBeGreaterThan(0.0001)
  fixture.scene({ phase: 'result', bombs: [] })
  await expect.poll(async () => (await sample(page)).meter).toBe(0)
  const observation = await sample(page)
  expect(observation.music.at(-1)!.offset).toBeGreaterThan(0)
  await info.attach('native-audio', { body: JSON.stringify(observation), contentType: 'application/json' })
})

test('all four shuffled native MP3s play without duplicates before wrapping', async ({ page }, info) => {
  await spyOnAudio(page, true)
  await artFixture(page)
  const errors: string[] = []
  page.on('pageerror', error => errors.push(error.message))
  await page.goto('/')
  await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  await page.locator('.battle-field').click()
  await expect.poll(async () => (await sample(page)).music.length, { timeout: 33_000 }).toBeGreaterThanOrEqual(5)
  const observation = await sample(page)
  const sources = observation.music.slice(0, 5)
  expect(sources.slice(0, 4).map(value => value.track).sort()).toEqual(manifest.tracks.map(track => track.output).sort())
  expect(sources[4].track).toBe(sources[0].track)
  expect(sources[0].offset).toBe(0)
  expect(observation.stereo.every(([channels]) => channels === 2)).toBe(true)
  for (const [index, previous] of sources.slice(0, -1).entries()) {
    const overlap = previous.time + previous.duration - sources[index + 1].time
    expect(overlap).toBeGreaterThan(0.5)
    expect(overlap).toBeLessThanOrEqual(sources[index + 1].track === 'battle-v07.mp3' ? 7.301 : 1.501)
  }
  expect(errors).toEqual([])
  await info.attach('native-crossfades', { body: JSON.stringify({ ...observation, shortenForTest: true }), contentType: 'application/json' })
})


test('read-only media-volume path uses the exact native effects gain without changing music', async ({ page }, info) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'vendor', { get: () => 'Apple Computer, Inc.' })
    const buses: { gain: GainNode; meter: AnalyserNode }[] = []
    Object.assign(window, { audioBuses: buses })
    const original = AudioNode.prototype.connect
    AudioNode.prototype.connect = function (destination: AudioNode, output = 0, input = 0) {
      if (this instanceof GainNode && destination instanceof AudioDestinationNode) {
        const meter = this.context.createAnalyser()
        original.call(this, meter, 0, 0)
        buses.push({ gain: this, meter })
      }
      return original.call(this, destination, output, input)
    }
  })
  const fixture = await artFixture(page)
  await page.goto('/')
  await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  await page.locator('.battle-field').click()
  async function meters() {
    return page.evaluate(() => (window as Window & { audioBuses: { gain: GainNode; meter: AnalyserNode }[] }).audioBuses.map(({ gain, meter }) => {
      const samples = new Float32Array(meter.fftSize)
      meter.getFloatTimeDomainData(samples)
      return { gain: gain.gain.value, rms: Math.sqrt(samples.reduce((sum, sample) => sum + sample ** 2, 0) / samples.length) }
    }))
  }
  await expect.poll(async () => (await meters())[0]?.rms).toBeGreaterThan(0.0001)
  const dynamite = { kind: 'dynamite' as const, owner: 'ArtQA', x: 5, y: 5 }
  fixture.scene({ bombs: [dynamite] })
  await expect.poll(async () => (await meters())[1]?.rms).toBeGreaterThan(0.001)
  expect((await meters())[1]?.gain).toBeCloseTo(0.35, 6)
  const atDefault = await meters()
  await page.evaluate(() => {
    const key = 'bombers-audio-preferences'
    localStorage.setItem(key, JSON.stringify({ music: { level: 60, lastAudible: 60 }, effects: { level: 40, lastAudible: 40 } }))
    window.dispatchEvent(new StorageEvent('storage', { key }))
  })
  fixture.scene({ bombs: [] })
  await expect.poll(async () => (await meters())[1]?.gain).toBeCloseTo(0.175, 6)
  await expect.poll(async () => (await meters())[1]?.rms).toBeGreaterThan(0.001)
  const atHalf = await meters()
  await plays(page).effects.click()
  await expect.poll(async () => (await meters())[1]?.rms).toBe(0)
  const muted = await meters()
  expect(muted[0]?.rms).toBeGreaterThan(0.0001)
  await info.attach('web-audio-effects', { body: JSON.stringify({ atDefault, atHalf, muted, appleVendorSimulatedInChrome: true }), contentType: 'application/json' })
})


test('Space and Enter operate the battle audio toggles without placing a bomb', async ({ page }) => {
  const fixture = await artFixture(page)
  await page.goto('/')
  await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  const { music, effects } = plays(page)
  await music.focus()
  await page.keyboard.press('Space')
  await expect(music).toHaveAttribute('aria-pressed', 'true')
  await effects.focus()
  await page.keyboard.press('Enter')
  await expect(effects).toHaveAttribute('aria-pressed', 'true')
  expect(fixture.commands.some(command => command.type === 'bomb')).toBe(false)
  const bombCount = () => fixture.commands.filter(command => command.type === 'bomb').length
  await page.locator('.arena').click()
  await page.keyboard.down('Space')
  await expect.poll(bombCount).toBe(1)
  await music.focus()
  await page.keyboard.up('Space')
  await page.locator('.arena').click()
  await page.keyboard.press('Space')
  await expect.poll(bombCount).toBe(2)
})


test('audio retains the armed playlist on reconnect and starts a fresh one from zero for a new match', async ({ page }) => {
  await spyOnAudio(page)
  const fixture = await artFixture(page)
  await page.goto('/')
  await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  await page.locator('.battle-field').click()
  await expect.poll(async () => (await sample(page)).music.length).toBe(1)
  const first = (await sample(page)).music[0]
  await expect.poll(async () => (await sample(page)).meter).toBeGreaterThan(0.0001)
  const connected = fixture.totalConnections()
  fixture.reconnect()
  await expect.poll(() => fixture.totalConnections()).toBeGreaterThan(connected)
  await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  expect((await sample(page)).music).toEqual([first])
  fixture.play('new-audio-playlist-identity')
  await expect.poll(async () => (await sample(page)).music.length, { timeout: 10_000 }).toBeGreaterThanOrEqual(2)
  const next = (await sample(page)).music.at(-1)!
  expect(next.track).not.toBe(first.track)
  expect(next.offset).toBe(0)
})

test('desktop battle groups service controls together beside a full-size field', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await artFixture(page)
  await page.goto('/')
  await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  const field = (await page.locator('.battle-field').boundingBox())!
  const panel = (await page.locator('.battle-console').boundingBox())!
  const controls = (await page.locator('.battle-console-actions').boundingBox())!
  const leave = page.getByRole('button', { name: 'Выйти', exact: true })
  expect(field.width).toBe(1032)
  expect(panel.y).toBeLessThan(field.y)
  expect((await page.locator('.battle-feedback').boundingBox())!.y).toBe(field.y)
  expect(panel.height).toBeLessThan(260)
  expect(controls.y).toBe((await leave.boundingBox())!.y)
  await expect(leave).toBeInViewport({ ratio: 1 })
  await expect(page.locator('.battle-console .arena-mobile-spiral')).toBeHidden()
  await expect(page.locator('.battle-toolbar [data-hud=spiral]')).toBeVisible()
})
