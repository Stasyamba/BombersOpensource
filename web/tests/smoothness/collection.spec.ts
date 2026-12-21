import { expect, test, type Page, type BrowserContext } from '@playwright/test'
import { execFile } from 'node:child_process'
import { promisify } from 'node:util'
import { gunzipSync } from 'node:zlib'
import { groupRoom, battle } from '../playable/rooms-helpers'
import type { AggregateWindow } from '../../src/telemetry/playable/types'
const exec = promisify(execFile)

async function duel(context: BrowserContext, prefix: string) {
  const names = [`${prefix}A${Date.now()}`, `${prefix}B${Date.now()}`]
  const pages = [await context.newPage(), await context.newPage()]
  for (let i = 0; i < pages.length; i++) {
    await pages[i]!.goto('/')
    await pages[i]!.locator('#nick').fill(names[i]!)
    await pages[i]!.getByRole('button', { name: 'Войти', exact: true }).click()
    await expect(pages[i]!.getByRole('button', { name: 'Быстрая игра · 3 энергии', exact:true })).toBeVisible()
    const enabled = await pages[i]!.evaluate(async () => {
      const scope = sessionStorage.getItem('bombers-playable-tab-context')
      const response = await fetch(`/c/${scope}/api/telemetry/v1/config`)
      return { status: response.status, body: await response.json() }
    })
    expect(enabled.status).toBe(200)
    expect(enabled.body.enabled).toBe(true)
  }
  await groupRoom(pages)
  for (const page of pages) await page.getByRole('button', { name: 'Готов', exact: true }).click()
  await battle(pages[0]!, 2)
  await pages[0]!.bringToFront()
  return { pages, names }
}
function observe(page: Page) {
  const windows: AggregateWindow[] = []
  const statuses: number[] = []
  const capabilities: { url: string; body: { client_run_id: string; batch_seq: number } }[] = []
  const errors: string[] = []
  const traceResponses: { status: number; body: string }[] = []
  const tracePayloads: unknown[] = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('request', request => {
    if (request.method() === 'PUT' && request.url().includes('/api/telemetry/v1/trace/')) {
      const bytes = request.postDataBuffer()
      if (bytes) try { tracePayloads.push(JSON.parse((request.headers()['content-encoding'] === 'gzip' ? gunzipSync(bytes) : bytes).toString())) }
      catch (error) { errors.push(`trace decode: ${String(error)}`) }
    }
    if (request.url().endsWith('/api/telemetry/v1/aggregate')) windows.push(request.postDataJSON() as AggregateWindow)
    if (request.url().endsWith('/api/telemetry/v1/trace-capability')) capabilities.push({ url: request.url(), body: request.postDataJSON() })
  })
  page.on('response', async response => {
    if (response.url().endsWith('/api/telemetry/v1/aggregate')) statuses.push(response.status())
    if (response.url().includes('/api/telemetry/v1/trace')) traceResponses.push({ status: response.status(), body: response.url().endsWith('trace-capability') ? '<capability response omitted>' : await response.text() })
  })
  return { windows, statuses, capabilities, errors, traceResponses, tracePayloads }
}
function total(windows: AggregateWindow[], key: string) { return windows.reduce((sum, window) => sum + (window.aggregate.counters[key] ?? 0), 0) }
async function position(page: Page, name: string) { return page.locator('.hero', { hasText: name }).evaluate(element => parseFloat((element as HTMLElement).style.left)) }

async function stored(page: Page, aggregateURL: string, run: string, seq: number, kind = 'aggregate') {
  const prefix = aggregateURL.slice(0, aggregateURL.indexOf('/api/telemetry/v1/'))
  await expect.poll(async () => {
    const result = await page.request.get(`${prefix}/api/telemetry/v1/receipt/${run}/${seq}?kind=${kind}`)
    return result.ok() ? (await result.json()).state : `http-${result.status()}`
  }, { timeout: 15_000 }).toBe('stored')
}

test('real render produces durable quality windows and a bounded incident trace', async ({ browser }, info) => {
  const context = await browser.newContext()
  try {
    const { pages, names } = await duel(context, 'Qc')
    const page = pages[0]!
    const data = observe(page)
    const otherData = observe(pages[1]!)
    await page.evaluate(() => {
      const target = window as unknown as { telemetryHealth: unknown[] }
      target.telemetryHealth = []
      window.addEventListener('bombers:telemetry-status', event => target.telemetryHealth.push((event as CustomEvent).detail))
    })
    const direction = await position(page, names[0]!) < 50 ? 'ArrowRight' : 'ArrowLeft'
    const otherBefore = await position(pages[1]!, names[0]!)
    const sign = direction === 'ArrowRight' ? 1 : -1
    await page.keyboard.down(direction); await page.waitForTimeout(120); await page.keyboard.up(direction)
    await expect.poll(async () => sign * (await position(pages[1]!, names[0]!) - otherBefore), { timeout: 1500 }).toBeGreaterThan(0)
    expect(otherData.errors).toEqual([])
    await page.waitForTimeout(100)
    await page.evaluate(() => { const until = performance.now() + 120; while (performance.now() < until) { /* MET-04 deliberate main-thread pause */ } })
    await page.evaluate(() => window.dispatchEvent(new Event('bombers:trace')))
    await expect.poll(() => data.windows.length, { timeout: 18_000 }).toBeGreaterThan(0).catch(async error => {
      const health = await page.evaluate(() => (window as unknown as { telemetryHealth: unknown[] }).telemetryHealth)
      await info.attach('collector-health', { body: Buffer.from(JSON.stringify({ health, errors: data.errors, statuses: data.statuses, capabilities: data.capabilities })), contentType: 'application/json' })
      throw new Error(`${error.message}\nCollector health: ${JSON.stringify(health)}`)
    })
    await expect.poll(() => data.statuses.length, { timeout: 5000 }).toBeGreaterThan(0)
    expect(data.statuses.every(value => value === 202)).toBe(true)
    const window = data.windows[0]!
    expect(window.aggregate.quality.eligible_ms).toBeGreaterThan(1000)
    expect(window.aggregate.quality.bad_ms).toBeGreaterThan(0)
    expect(window.aggregate.quality.reason_counts.frame_gap).toBeGreaterThan(0)
    expect(total(data.windows, 'client.collector_errors_total')).toBe(0)
    expect(total(data.windows, 'client.frames_committed_total')).toBeGreaterThan(50)
    expect(total(data.windows, 'own.inputs_started_total')).toBe(2)
    expect(total(data.windows, 'own.inputs_rendered_total')).toBeGreaterThan(0)
    expect(window.aggregate.histograms.some(value => value.name === 'render_residual_cells' && value.count > 0)).toBe(true)
    await expect.poll(() => data.capabilities.length, { timeout: 10_000 }).toBeGreaterThan(0)
    const trace = data.capabilities[0]!
    await stored(page, trace.url, window.client_run_id, window.batch_seq)
    await stored(page, trace.url, trace.body.client_run_id, trace.body.batch_seq, 'trace').catch(async error => {
      await info.attach('trace-delivery', { body: Buffer.from(JSON.stringify({ responses: data.traceResponses, payloads: data.tracePayloads, errors: data.errors })), contentType: 'application/json' })
      throw new Error(`${error.message}\nTrace responses: ${JSON.stringify(data.traceResponses)}; decoding errors: ${JSON.stringify(data.errors)}`)
    })
    const serialized = JSON.stringify(data.windows)
    expect(serialized).not.toContain(names[0])
    expect(serialized).not.toContain(names[1])
    expect(data.errors).toEqual([])
    expect(otherData.errors).toEqual([])
    await info.attach('quality-windows', { body: Buffer.from(JSON.stringify(data.windows, null, 2)), contentType: 'application/json' })
  } finally { await context.close() }
})

test('2.2 second world pause preserves release and records the degraded seconds', async ({ browser }, info) => {
  const container = process.env.SMOOTHNESS_APP_CONTAINER
  if (!container) throw new Error('SMOOTHNESS_APP_CONTAINER is required; this test must not silently skip the real world pause')
  const context = await browser.newContext()
  let paused = false
  try {
    const { pages, names } = await duel(context, 'Gap')
    const page = pages[0]!
    const data = observe(page)
    const otherData = observe(pages[1]!)
    await page.evaluate(() => {
      const target = window as unknown as { telemetryHealth: unknown[] }
      target.telemetryHealth = []
      window.addEventListener('bombers:telemetry-status', event => target.telemetryHealth.push((event as CustomEvent).detail))
    })
    const direction = await position(page, names[0]!) < 50 ? 'ArrowRight' : 'ArrowLeft'
    const sign = direction === 'ArrowRight' ? 1 : -1
    await page.keyboard.down(direction); await page.waitForTimeout(100)
    await exec('docker', ['pause', container]); paused = true
    await page.waitForTimeout(500)
    await page.keyboard.up(direction)
    const held = await position(page, names[0]!)
    await page.waitForTimeout(1650)
    expect(await position(page, names[0]!)).toBe(held)
    await exec('docker', ['unpause', container]); paused = false
    await page.waitForTimeout(500)
    const stopped = await position(page, names[0]!)
    await page.waitForTimeout(200)
    expect(await position(page, names[0]!)).toBe(stopped)
    await page.keyboard.down(direction)
    await expect.poll(async () => sign * (await position(page, names[0]!) - stopped), { timeout: 1000 }).toBeGreaterThan(0)
    await page.keyboard.up(direction)
    await expect.poll(() => data.windows.length, { timeout: 18_000 }).toBeGreaterThan(0).catch(async error => {
      const health = await page.evaluate(() => (window as unknown as { telemetryHealth: unknown[] }).telemetryHealth)
      await info.attach('collector-health', { body: Buffer.from(JSON.stringify({ health, errors: data.errors, statuses: data.statuses, capabilities: data.capabilities })), contentType: 'application/json' })
      throw new Error(`${error.message}\nCollector health: ${JSON.stringify(health)}`)
    })
    expect(data.statuses.every(value => value === 202)).toBe(true)
    expect(data.windows.reduce((sum, value) => sum + value.aggregate.quality.bad_ms, 0)).toBeGreaterThanOrEqual(2000)
    expect(data.windows.reduce((sum, value) => sum + value.aggregate.quality.reason_counts.stale_world, 0)).toBeGreaterThan(0)
    expect(total(data.windows, 'client.clock_reanchors_total')).toBeGreaterThan(0)
    expect(total(data.windows, 'client.collector_errors_total')).toBe(0)
    expect(data.errors).toEqual([])
    expect(otherData.errors).toEqual([])
    await info.attach('pause-quality-windows', { body: Buffer.from(JSON.stringify(data.windows, null, 2)), contentType: 'application/json' })
  } finally {
    if (paused) await exec('docker', ['unpause', container])
    await context.close()
  }
})
