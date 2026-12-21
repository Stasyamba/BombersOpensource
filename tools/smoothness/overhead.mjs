#!/usr/bin/env node
// Paired local experiment, not a hardware-independent performance gate.
import fs from 'node:fs/promises'
import { execFileSync } from 'node:child_process'
import { chromium, expect } from '../../web/node_modules/@playwright/test/index.mjs'

const option = name => { const index = process.argv.indexOf(name); return index < 0 ? undefined : process.argv[index + 1] }
const baseURL = option('--base-url'), output = option('--output')
if (!baseURL || !output) throw new Error('usage: overhead.mjs --base-url <owned-QA-url> --output <new.json>')
const seconds = Number(option('--seconds') ?? 15)
if (!Number.isFinite(seconds) || seconds < 12 || seconds > 60) throw new Error('duration must be 12..60 seconds')
const runs = []
const percentile = (values, p) => [...values].sort((a, b) => a-b)[Math.min(values.length-1, Math.ceil(values.length*p)-1)] ?? null
for (const [index, enabled] of [false, true, true, false, false, true].entries()) {
  const browser = await chromium.launch({ channel: 'chrome', headless: true })
  try {
    const context = await browser.newContext({ baseURL })
    if (!enabled) await context.route('**/api/telemetry/v1/config', route => route.fulfill({ json: { enabled: false } }))
    const pages = [await context.newPage(), await context.newPage()]
    const errors = [], windows = [], health = [], names = []
    for (const [n, page] of pages.entries()) {
      page.on('pageerror', error => errors.push(error.message))
      page.on('request', request => { if (request.url().endsWith('/api/telemetry/v1/aggregate')) windows.push(request.postDataJSON()) })
      await page.goto('/')
      const name = `Cost${index}${n}${Date.now()}`; names.push(name)
      await page.locator('#nick').fill(name)
      await page.getByRole('button', { name: 'Войти', exact: true }).click()
      await expect(page.getByRole('button', { name: 'Быстрая игра · 3 энергии', exact:true })).toBeVisible()
      await page.evaluate(() => { window.costHealth = []; window.addEventListener('bombers:telemetry-status', e => window.costHealth.push(e.detail)) })
    }
    await pages[0].getByRole('button', { name: 'Играть с друзьями', exact:true }).click()
    await pages[0].getByRole('button', { name: 'Создать комнату', exact: true }).click()
    await pages[0].getByLabel('Название комнаты', { exact: true }).fill(`Cost ${index}`)
    await pages[0].getByRole('button', { name: 'Создать и войти', exact: true }).click()
    await expect(pages[0].getByRole('region', { name: 'Подготовка матча' })).toBeVisible()
    const roomID = await pages[0].evaluate(async () => (await (await fetch(`/c/${sessionStorage.getItem('bombers-playable-tab-context')}/api/state`)).json()).room.id)
    const roomsButton = pages[1].getByRole('button', { name: 'Играть с друзьями', exact: true })
    if (await roomsButton.isVisible()) await roomsButton.click()
    await pages[1].locator(`[data-room-id="${roomID}"]`).getByRole('button').click()
    await expect(pages[1].getByRole('region', { name: 'Подготовка матча' })).toBeVisible()
    for (const page of pages) await page.getByRole('button', { name: 'Готов', exact: true }).click()
    for (const page of pages) await expect(page.locator('.game')).toHaveAttribute('data-phase', 'playing', { timeout: 12_000 })
    await pages[0].bringToFront()
    await pages[0].waitForTimeout(2000)
    const cdp = await Promise.all(pages.map(page => context.newCDPSession(page)))
    for (const session of cdp) await session.send('Performance.enable', { timeDomain: 'threadTicks' })
    const root = await browser.newBrowserCDPSession()
    const processBefore = (await root.send('SystemInfo.getProcessInfo')).processInfo
    const before = await Promise.all(cdp.map(session => session.send('Performance.getMetrics')))
    for (const page of pages) await page.evaluate(() => {
      window.costSamples = []; window.costSampling = true
      let previous
      const tick = now => { if (!window.costSampling) return; if (previous !== undefined) window.costSamples.push(now-previous); previous = now; requestAnimationFrame(tick) }
      requestAnimationFrame(tick)
    })
    const firstDirection = await pages[0].locator('.hero', { hasText: names[0] }).evaluate(el => parseFloat(el.style.left) < 50 ? 'ArrowRight' : 'ArrowLeft')
    const reverse = firstDirection === 'ArrowRight' ? 'ArrowLeft' : 'ArrowRight'
    const start = performance.now()
    let turns = 0
    while (performance.now()-start < seconds*1000) {
      const key = turns++ % 2 === 0 ? firstDirection : reverse
      await pages[0].keyboard.down(key); await pages[0].waitForTimeout(150); await pages[0].keyboard.up(key); await pages[0].waitForTimeout(100)
    }
    const elapsedMS = performance.now()-start
    const after = await Promise.all(cdp.map(session => session.send('Performance.getMetrics')))
    const processAfter = (await root.send('SystemInfo.getProcessInfo')).processInfo
    const samples = await Promise.all(pages.map(page => page.evaluate(() => { window.costSampling = false; return window.costSamples })))
    for (const page of pages) health.push(...await page.evaluate(() => window.costHealth))
    const metric = (set, key) => set.metrics.find(item => item.name === key)?.value ?? 0
    const mainCPUSeconds = after.reduce((sum, set, n) => sum + metric(set, 'TaskDuration') - metric(before[n], 'TaskDuration'), 0)
    const old = new Map(processBefore.map(item => [item.id, item]))
    const newProcesses = processAfter.filter(item => !old.has(item.id))
    const totalCPUSeconds = processAfter.reduce((sum, item) => sum + Math.max(0, item.cpuTime-(old.get(item.id)?.cpuTime ?? 0)), 0)
    const run = { enabled, index, browser: browser.version(), elapsed_ms: elapsedMS, turns, windows: windows.length,
      main_thread_cpu_seconds: mainCPUSeconds, browser_all_threads_cpu_seconds: totalCPUSeconds,
      main_thread_ms_per_frame: mainCPUSeconds*1000/samples.reduce((sum, values) => sum+values.length, 0),
      all_threads_ms_per_client_second: totalCPUSeconds*1e6/(elapsedMS*2), new_processes_during_measurement: newProcesses.length,
      frames: samples.map(values => ({ count: values.length, p50_ms: percentile(values, .5), p95_ms: percentile(values, .95), p99_ms: percentile(values, .99), max_ms: Math.max(...values), over_50_ms: values.filter(x => x > 50).length })),
      collector_histograms: windows.flatMap(value => value.aggregate.histograms.filter(h => h.name === 'collector_work_ms')),
      collector_errors: windows.reduce((sum, value) => sum+(value.aggregate.counters['client.collector_errors_total'] ?? 0), 0), health, errors }
    if (errors.length || run.collector_errors || (enabled && !windows.length) || (!enabled && windows.length) || samples.some(values => values.length < seconds*30)) throw new Error(`invalid trial: ${JSON.stringify(run)}`)
    runs.push(run)
    process.stdout.write(JSON.stringify({ trial: index, enabled, windows: windows.length, cpu_ms_frame: run.main_thread_ms_per_frame, frame_p95: run.frames.map(x => x.p95_ms) })+'\n')
  } finally { await browser.close() }
}
const pairs = [0, 2, 4].map(index => {
  const on = runs.slice(index, index+2).find(run => run.enabled), off = runs.slice(index, index+2).find(run => !run.enabled)
  return { on_trial: on.index, off_trial: off.index, main_thread_ms_per_frame_delta: on.main_thread_ms_per_frame-off.main_thread_ms_per_frame,
    all_threads_ms_per_client_second_delta: on.all_threads_ms_per_client_second-off.all_threads_ms_per_client_second }
})
await fs.writeFile(output, JSON.stringify({ schema_version: 1, source_revision: execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim(), base_url: baseURL,
  experiment: 'AB BA AB, two visible Chrome pages, alternating movement, same compiled client; OFF disables telemetry config and diagnostic render calculations', runs, pairs,
  limitations: ['Local short-run evidence, not physical display FPS or a production SLO.', 'CDP TaskDuration is per-target main thread CPU; SystemInfo CPU includes all threads in this owned browser and may include process startup.', 'Server collection is enabled in both conditions; this isolates client collection overhead.', 'The same lightweight observer hooks remain installed in OFF; timer noise and background host load remain.'] }, null, 2)+'\n', { flag: 'wx' })
