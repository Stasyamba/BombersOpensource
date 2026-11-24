import { test, expect } from '@playwright/test'
import { artFixture } from './hd-art.helpers'
import { readFileSync } from 'node:fs'
import type SelectedManifest from '../../../audio/local-selected.json'
const selected: typeof SelectedManifest = JSON.parse(readFileSync('../audio/local-selected.json', 'utf8'))
function selectedPath(kind: string): string {
  return '/sfx/local-selected/' + selected.assets.find(asset => asset.kind === kind)!.output
}
const ordinary = { kind: 'ordinary', owner: 'ArtQA', x: 4, y: 5 }, dynamite = { ...ordinary, kind: 'dynamite', x: 6 }
const paths = ['/sfx/local-selected/bomb-v01.mp3', '/sfx/local-selected/dynamite-v02.mp3']
type Probe = Window & { audioCalls: string[]; audioMedia: HTMLMediaElement[]; audioOutcomes: { path: string; outcome: string }[] }
async function probe(page: import('@playwright/test').Page, real = false, rejectSelected = false) {
  const observed = { calls: [] as string[], outcomes: [] as { path: string; outcome: string }[] }
  await page.exposeFunction('__audioProbe', (path: string, outcome?: string) => { if (outcome) observed.outcomes.push({ path, outcome }); else observed.calls.push(path) })
  await page.addInitScript(({ real, rejectSelected }) => {
    const w = window as unknown as Probe; w.audioCalls = []; w.audioMedia = []; w.audioOutcomes = []
    const report = (path: string, outcome?: string) => { void (window as unknown as { __audioProbe: (path:string,outcome?:string)=>Promise<void> }).__audioProbe(path, outcome) }
    const original = HTMLMediaElement.prototype.play
    HTMLMediaElement.prototype.play = function () {
      w.audioCalls.push(new URL(this.src).pathname); report(new URL(this.src).pathname); if (!w.audioMedia.includes(this)) w.audioMedia.push(this)
      if (rejectSelected && this.src.includes('/sfx/local-selected/')) {
        w.audioOutcomes.push({ path: new URL(this.src).pathname, outcome: 'NotAllowedError' }); report(new URL(this.src).pathname, 'NotAllowedError')
        return Promise.reject(new DOMException('Injected autoplay refusal', 'NotAllowedError'))
      }
      if (!real) return Promise.resolve()
      return original.call(this).then(() => { w.audioOutcomes.push({ path: new URL(this.src).pathname, outcome: 'playing' }); report(new URL(this.src).pathname, 'playing') }, error => { w.audioOutcomes.push({ path: new URL(this.src).pathname, outcome: error.name }); report(new URL(this.src).pathname, error.name); throw error })
    }
  }, { real, rejectSelected })
  return observed
}
async function calls(page: import('@playwright/test').Page) { return page.evaluate(() => (window as unknown as Probe).audioCalls.filter(path => path.includes('local-selected'))) }
async function release(page: import('@playwright/test').Page) { await page.evaluate(() => { for (const audio of (window as unknown as Probe).audioMedia) { Object.defineProperty(audio, 'ended', { configurable: true, value: true }); audio.dispatchEvent(new Event('ended')); Object.defineProperty(audio, 'ended', { configurable: true, value: false }) } }) }
test('selected bundle routes accepted observed bombs; recovery/history/mute never replay', async ({ page }, info) => {
  await probe(page); const fixture = await artFixture(page)
  await page.goto('/'); await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  expect(await calls(page)).toEqual([])
  // Equal-count replacement must preserve the ordinary cue; fire cells are unrelated.
  fixture.scene({ bombs: [dynamite] }); await expect.poll(() => calls(page)).toEqual([paths[0]])
  fixture.scene({ bombs: [] }); await expect.poll(() => calls(page)).toEqual(paths)
  await release(page)
  fixture.scene({ bombs: [ordinary, dynamite] }); await page.waitForTimeout(150)
  fixture.scene({ bombs: [] }); await expect.poll(() => calls(page)).toHaveLength(4)
  const count = (await calls(page)).length
  fixture.emit({ sequence: 0, bombs: [ordinary] }); fixture.emit({ sequence: 0, bombs: [] }); await page.waitForTimeout(120)
  expect(await calls(page)).toHaveLength(count)
  fixture.scene({ bombs: [ordinary] }); await page.waitForTimeout(120)
  fixture.scene({ bombs: [], server_epoch_id: 'new' }); await page.waitForTimeout(120)
  expect(await calls(page)).toHaveLength(count)
  fixture.scene({ bombs: [ordinary], server_epoch_id: 'new' }); await page.waitForTimeout(120)
  fixture.scene({ bombs: [], server_epoch_id: 'new' }); fixture.reconnect(); await page.waitForTimeout(500)
  expect(await calls(page)).toHaveLength(count)
  fixture.scene({ bombs: [ordinary], server_epoch_id: 'new' }); await page.waitForTimeout(120)
  fixture.scene({ bombs: [], server_epoch_id: 'new' }); await expect.poll(() => calls(page)).toHaveLength(count + 1)
  const resumedCount = count + 1
  fixture.play('audio-next-match'); await page.waitForTimeout(900)
  expect(await calls(page)).toHaveLength(resumedCount)
  await page.evaluate(() => { localStorage.setItem('bombers-sound-enabled', 'false'); window.dispatchEvent(new StorageEvent('storage', { key: 'bombers-sound-enabled' })) })
  fixture.scene({ bombs: [ordinary, dynamite] }); await page.waitForTimeout(120)
  fixture.scene({ bombs: [] }); await page.waitForTimeout(120)
  expect(await calls(page)).toHaveLength(resumedCount)
  await page.reload(); await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  fixture.scene({ bombs: [ordinary] }); await page.waitForTimeout(120); fixture.scene({ bombs: [] }); await page.waitForTimeout(120)
  expect(await calls(page)).toEqual([])
  await info.attach('routing', { contentType: 'application/json', body: JSON.stringify({ count, boundary: 'Actual selected bundle; mocked play proves routing only' }) })
})

test('exact MP3 HTTP bytes decode in Chrome and ordinary gesture permits real playback', async ({ page }, info) => {
  await probe(page, true); const fixture = await artFixture(page)
  await page.goto('/'); await expect(page.locator('.arena')).toBeVisible()
  const decoded = await page.evaluate(async paths => {
    const context = new AudioContext()
    try { return await Promise.all(paths.map(async path => {
      const response = await fetch(path), bytes = await response.arrayBuffer()
      const sha256 = Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', bytes))).map(x => x.toString(16).padStart(2,'0')).join('')
      const audio = await context.decodeAudioData(bytes)
      return { path, status: response.status, sha256, duration: audio.duration, channels: audio.numberOfChannels, sampleRate: audio.sampleRate }
    })) } finally { await context.close() }
  }, paths)
  expect(decoded.map(x => x.sha256)).toEqual(['d4d6fc880f5b934bdee65b3ed9af7427eb428152364c82750a45fd4d45acead2','7935c00d7b117786082cc79973ec5583b1f7fa90c9a30a1c44ee312ce4b72ad4'])
  expect(decoded[0]!.duration).toBeCloseTo(2, 2); expect(decoded[1]!.duration).toBeCloseTo(4, 2)
  expect(decoded.every(value => value.status === 200 && value.channels === 2)).toBe(true)
  await page.locator('.arena').click({ position: { x: 50, y: 50 } })
  fixture.scene({ bombs: [dynamite] }); await expect.poll(() => calls(page)).toContain(paths[0])
  fixture.scene({ bombs: [] }); await expect.poll(() => calls(page)).toContain(paths[1])
  for (const path of paths) await expect.poll(() => page.evaluate(path => (window as unknown as Probe).audioOutcomes.some(x => x.path === path && x.outcome === 'playing'), path)).toBe(true)
  await info.attach('real-decode', { contentType: 'application/json', body: JSON.stringify({ decoded, physicalListening: false }) })
})

for (const failure of ['delayed', 'missing', 'autoplay'] as const) test(`${failure === 'autoplay' ? 'injected autoplay rejection' : failure} audio never delays input or frames during burst`, async ({ page }, info) => {
  const errors: string[] = []; page.on('pageerror', error => errors.push(error.message))
  let requests = 0; let unblock!: () => void; const block = new Promise<void>(resolve => { unblock = resolve })
  if (failure !== 'autoplay') await page.route('**/sfx/local-selected/*.mp3', async route => { requests++; if (failure === 'delayed') { await block; await route.continue().catch(() => {}) } else await route.fulfill({ status: 404, body: 'absent' }) })
  const observed = await probe(page, true, failure === 'autoplay'); const fixture = await artFixture(page)
  try {
    await page.goto('/', { waitUntil: 'domcontentloaded' })
    if (failure === 'autoplay') {
      // Explicit failure injection: automation may activate Chrome itself.
      // This proves graceful refusal handling, not native autoplay-policy enforcement.
      await expect.poll(() => fixture.connected()).toBe(1); await page.waitForTimeout(150)
      fixture.scene({ bombs: [dynamite] }); await expect.poll(() => observed.calls).toContain(paths[0])
      fixture.scene({ bombs: [] }); await expect.poll(() => observed.calls).toContain(paths[1])
      for (const path of paths) await expect.poll(() => observed.outcomes.some(x => x.path === path && x.outcome === 'NotAllowedError')).toBe(true)
    }
    await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
    const performance = page.evaluate(() => new Promise<{ frames: number; maxGap: number }>(resolve => { let frames=0, maxGap=0, last=window.performance.now(), end=last+1500; const tick=(now:number)=>{ frames++; maxGap=Math.max(maxGap,now-last);last=now;if(now<end)requestAnimationFrame(tick);else resolve({frames,maxGap}) };requestAnimationFrame(tick) }))
    await page.keyboard.down('ArrowRight'); await expect.poll(() => fixture.commands.some(c => c.type === 'move')).toBe(true); await page.keyboard.up('ArrowRight')
    for (let i=0; i<8; i++) { fixture.scene({ bombs: [ordinary,dynamite] }); await page.waitForTimeout(60); fixture.scene({ bombs: [] }); await page.waitForTimeout(60) }
    const frames = await performance; expect(frames.frames).toBeGreaterThan(20); expect(frames.maxGap).toBeLessThan(500)
    expect(errors).toEqual([])
    if (failure !== 'autoplay') expect(requests).toBeLessThanOrEqual(32)
    const outcomes = await page.evaluate(() => (window as unknown as Probe).audioOutcomes)
    await info.attach('nonblocking', { contentType: 'application/json', body: JSON.stringify({ failure, requests, frames, commands: fixture.commands.length, errors, outcomes, refusal: failure === 'autoplay' ? 'injected NotAllowedError; not a native-policy claim' : undefined }) })
  } finally { unblock() }
})

test('four own accepted uses and the private mine contact receipt reach their exact MP3 routes', async ({ page }) => {
  await probe(page); const fixture = await artFixture(page)
  await page.goto('/'); await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
  const codes = ['smoke','chameleon','small-medkit','medium-medkit']
  const stocks = codes.map(code => ({ code, uses:3,total:3 }))
  const equipment = () => ({ selected:'smoke',items:stocks.map(item => ({...item})),action:{cursor:1},mine_triggers:0 })
  fixture.scene({ equipment:equipment() }); await page.waitForTimeout(150)
  for (const stock of stocks) {
    stock.uses--; fixture.scene({ equipment:equipment() })
    await expect.poll(() => calls(page)).toContain(`/sfx/local-selected/${stock.code === 'smoke' ? 'smoke-v02' : stock.code + '-v01'}.mp3`)
  }
  fixture.scene({ equipment:{ ...equipment(),mine_triggers:1 } })
  await expect.poll(() => calls(page)).toContain('/sfx/local-selected/mine-trigger-v01.mp3')
  const count=(await calls(page)).length
  fixture.emit({ sequence:0,equipment:{...equipment(),mine_triggers:2} })
  fixture.reconnect(); await page.waitForTimeout(600)
  expect(await calls(page)).toHaveLength(count)
})

test('all sixteen hash-pinned clips are served and decode in Chrome', async ({ page }) => {
  const manifest = selected
  await artFixture(page);await page.goto('/');await expect(page.locator('.arena')).toBeVisible()
  const actual = await page.evaluate(async assets => {
    const context=new AudioContext()
    try {
      return await Promise.all(assets.map(async asset => {
        const response=await fetch('/sfx/local-selected/'+asset.output), bytes=await response.arrayBuffer()
        const hash=Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',bytes))).map(x=>x.toString(16).padStart(2,'0')).join('')
        const decoded=await context.decodeAudioData(bytes)
        return {hash,status:response.status,duration:decoded.duration,channels:decoded.numberOfChannels}
      }))
    } finally {await context.close()}
  },manifest.assets)
  expect(actual).toHaveLength(16)
  expect(actual.map(value=>value.hash)).toEqual(manifest.assets.map(asset=>asset.sha256))
  expect(actual.every(value=>value.status===200&&value.duration>0&&value.channels===2)).toBe(true)
})

test('personal consumed pickup frames route five kinds to three exact families; recovery, unrelated state and mute do not replay', async ({page})=>{
  await probe(page);const fixture=await artFixture(page)
  await page.goto('/');await expect(page.locator('.game')).toHaveAttribute('data-connection','connected')
  const collected={capacity:0,range:0,speed:0,health:0,gold:0}
  const personal=()=>({capacity:0,power_cells:0,speed_milli_cells_per_second:0,healed_health:0,gold:0,collected:{...collected}})
  const pickupCalls=async()=> (await calls(page)).filter(path=>path.includes('/pickup-'))
  fixture.scene({pickup_totals:personal()});await page.waitForTimeout(120)
  for(const kind of ['capacity','range','speed','health','gold'] as const){
    collected[kind]++;fixture.scene({pickup_totals:personal()})
    const expected=kind==='health'?'heal':kind==='gold'?'gold':'upgrade'
    await expect.poll(()=>pickupCalls()).toContain(selectedPath('pickup-' + expected))
    await page.waitForTimeout(100);await release(page)
  }
  expect(await pickupCalls()).toHaveLength(5)
  fixture.emit({sequence:0,pickup_totals:{...personal(),collected:{...collected,gold:999}}})
  fixture.scene({mines:[],smoke:[],pickup_totals:personal()});await page.waitForTimeout(150)
  expect(await pickupCalls()).toHaveLength(5)
  collected.gold++;fixture.scene({pickup_totals:personal()});await expect.poll(()=>pickupCalls()).toHaveLength(6);await release(page)
  fixture.reconnect();await page.waitForTimeout(600)
  expect(await pickupCalls()).toHaveLength(6)
  await page.evaluate(()=>{localStorage.setItem('bombers-sound-enabled','false');window.dispatchEvent(new StorageEvent('storage',{key:'bombers-sound-enabled'}))})
  collected.health++;fixture.scene({pickup_totals:personal()});await page.waitForTimeout(150)
  await page.evaluate(()=>{localStorage.setItem('bombers-sound-enabled','true');window.dispatchEvent(new StorageEvent('storage',{key:'bombers-sound-enabled'}))})
  fixture.scene({pickup_totals:personal()});await page.waitForTimeout(150)
  expect(await pickupCalls()).toHaveLength(6)
  collected.health++;fixture.scene({pickup_totals:personal()});await expect.poll(()=>pickupCalls()).toHaveLength(7)
})


for (const [outcome, winner] of [['victory', 'ArtQA'], ['defeat', 'Robo']] as const) {
  test(`confirmed ${outcome} plays the selected musical cue exactly once`, async ({ page }) => {
    await probe(page, true)
    const fixture = await artFixture(page)
    await page.goto('/')
    await expect(page.locator('.game')).toHaveAttribute('data-connection', 'connected')
    await page.locator('.arena').click({ position: { x: 30, y: 30 } })
    await page.waitForTimeout(160)
    expect((await calls(page)).filter(path => path === selectedPath(outcome))).toEqual([])
    fixture.scene({ phase: 'result', winner, bombs: [] })
    await expect.poll(() => page.evaluate(path => (window as unknown as Probe).audioOutcomes.filter(cue => cue.path === path && cue.outcome === 'playing').length, selectedPath(outcome))).toBe(1)
    await page.waitForTimeout(160)
    const routes = (await calls(page)).filter(path => path === selectedPath('victory') || path === selectedPath('defeat'))
    expect(routes).toEqual([selectedPath(outcome)])
  })
}
