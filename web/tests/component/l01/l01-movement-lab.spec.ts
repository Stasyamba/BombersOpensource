import { expect, test, type Page, type TestInfo } from '@playwright/test'
import { execFileSync, spawn, type ChildProcess } from 'node:child_process'
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'

import { l01Expected, l01Input } from '../../../../tests/fixtures/L01/movement-lab.trace'
import { frameClockExceedsUncertainty, validateABComparison, validateRenderTiming, validateRunEvidence } from './evidence'
import type { BrowserEvidence, ClientResult, RunEvidence } from './protocol'

type HarnessWindow = Window & {
  __l01Harness: {
    inputCount(): number
    startExperimentSchedule(): Promise<number>
    finishExperimentSchedule(): void
    result(): ClientResult | undefined
    error(): string | undefined
    scene(): BrowserEvidence['scene']
    sceneError(): string | undefined
  }
}

const serverDirectory = resolve(import.meta.dirname, '../../../../server')
const inputPath = resolve(import.meta.dirname, '../../../../tests/fixtures/L01/movement-lab.input.json')
const endpoint = 'ws://127.0.0.1:18101/l01/ws'
const harnessPath = '/tests/component/l01/l01-harness.html'
let lab: ChildProcess | undefined
let labDirectory: string | undefined
let labOutput = ''

test.beforeAll(async () => { await startLab() })
test.afterAll(async () => {
  if (lab && lab.exitCode === null && lab.signalCode === null) {
    const running = lab
    await new Promise<void>((done) => {
      const timer = setTimeout(() => running.kill('SIGKILL'), 3_000)
      running.once('exit', () => { clearTimeout(timer); done() })
      running.kill('SIGTERM')
    })
  }
  if (labDirectory) await rm(labDirectory, { recursive: true, force: true })
})

test('L01-K01/K02/SMT-02: real sockets, local prediction, interpolation, and semantic A/B evidence', async ({ browser }, testInfo) => {
  const runs: RunEvidence[] = []
  for (const variant of l01Input.variants) {
    for (let repeat = 0; repeat < 2; repeat += 1) {
      const controllerContext = await browser.newContext()
      const observerContext = await browser.newContext()
      try {
        const controller = await controllerContext.newPage()
        const observer = await observerContext.newPage()
        const runID = `${variant.id}-repeat-${repeat}`
        const query = `endpoint=${encodeURIComponent(endpoint)}&variant=${variant.id}&run=${runID}`
        await Promise.all([
          controller.goto(`${harnessPath}?actor=hero-a&${query}`),
          observer.goto(`${harnessPath}?actor=hero-b&${query}`),
        ])
        await Promise.all([expectConnected(controller), expectConnected(observer)])
        await Promise.all([expectMountedScene(controller, 'controller'), expectMountedScene(observer, 'observer')])
        await controller.bringToFront()

        await driveConstantRTTThroughNativeKeyboard(controller)
        await controller.evaluate(() => (window as unknown as HarnessWindow).__l01Harness.finishExperimentSchedule())
        await Promise.all([expectComplete(controller), expectComplete(observer)])

        const controllerResult = await result(controller)
        const observerResult = await result(observer)
        expect(controllerResult.server, 'controller must receive the Go receipt').toBeDefined()
        expect(observerResult.server, 'observer must receive the Go receipt').toBeDefined()
        expect(observerResult.server).toEqual(controllerResult.server)
        expect(await controller.locator('[data-testid="own-predicted"]').textContent()).not.toBe('')
        expect(await observer.locator('[data-testid="opponent-interpolated"]').textContent()).not.toBe('')

        const evidence: RunEvidence = {
          server: controllerResult.server!,
          clients: [controllerResult.client, observerResult.client],
        }
        const validationErrors = validateRunEvidence(evidence, l01Input, l01Expected, { runID, variantID: variant.id })
        const evidencePath = testInfo.outputPath(`l01-run-evidence-${runID}.json`)
        await writeFile(evidencePath, JSON.stringify({ evidence, validation_errors: validationErrors }, null, 2))
        await testInfo.attach(`l01-run-evidence-${runID}`, {
          path: evidencePath,
          contentType: 'application/json',
        })
        annotateValidation(testInfo, validationErrors, controllerResult.client.browser)
        annotateFrameClocks(testInfo, validationErrors, evidence.clients)
        expect(validationErrors).toEqual([])
        await Promise.all([
          expectProductionScene(controller, 'controller'),
          expectProductionScene(observer, 'observer'),
        ])
        runs.push(evidence)
      } finally {
        await controllerContext.close()
        await observerContext.close()
      }
    }
  }

  const ab = validateABComparison(runs, l01Input)
  for (const code of ab.errors) testInfo.annotations.push({ type: 'l01-check', description: code })
  expect(ab.errors).toEqual([])
  expect(ab.comparison.receiveTimeCorrectionCells).toHaveLength(2)
  expect(ab.comparison.intervalCursorCorrectionCells).toHaveLength(2)
  expect(ab.comparison.receiveTimeFaultedEndpoints).toHaveLength(2)
  expect(ab.comparison.intervalCursorFaultedEndpoints).toHaveLength(2)
  expect(ab.comparison.constantRTTRuns).toHaveLength(4)
  expect(ab.comparison.constantRTTByTurn).toHaveLength(5)
  expect(new Set(ab.comparison.constantRTTRuns.map(({ run_id: runID }) => runID)).size).toBe(4)
  for (const run of ab.comparison.constantRTTRuns) {
    const evidence = runs.find(({ server }) => server.run_id === run.run_id)!
    const appliedSamples = evidence.server.authoritative_samples.constant_rtt.samples
      .filter(({ delivery_id: deliveryID, reference_id: referenceID }) => deliveryID && referenceID !== 'constant-final')
    expect(run.turns).toHaveLength(appliedSamples.length)
  }
  await testInfo.attach('l01-ab-measured-comparison', {
    body: Buffer.from(JSON.stringify(ab.comparison, null, 2)),
    contentType: 'application/json',
  })
})

test('L01-K02 qualitative: production lab scene paints both actors on the controlled trace', async ({ browser }, testInfo) => {
  const controllerContext = await browser.newContext()
  const observerContext = await browser.newContext()
  try {
    const controller = await controllerContext.newPage()
    const observer = await observerContext.newPage()
    const runID = 'qualitative-receive-time'
    const variantID = 'a-receive-time-40-20'
    const query = `endpoint=${encodeURIComponent(endpoint)}&variant=${variantID}&run=${runID}`
    await Promise.all([
      controller.goto(`${harnessPath}?actor=hero-a&${query}`),
      observer.goto(`${harnessPath}?actor=hero-b&${query}`),
    ])
    await Promise.all([expectConnected(controller), expectConnected(observer)])
    const [controllerBefore, observerBefore] = await Promise.all([
      expectMountedScene(controller, 'controller'),
      expectMountedScene(observer, 'observer'),
    ])

    await controller.bringToFront()
    await driveConstantRTTThroughNativeKeyboard(controller)
    await controller.evaluate(() => (window as unknown as HarnessWindow).__l01Harness.finishExperimentSchedule())
    await Promise.all([expectComplete(controller), expectComplete(observer)])

    await Promise.all([
      expectProductionScene(controller, 'controller', controllerBefore.canvasSignature),
      expectProductionScene(observer, 'observer', observerBefore.canvasSignature),
    ])

    for (const [name, page] of [['controller', controller], ['observer', observer]] as const) {
      const canvas = page.locator('[data-testid="l01-movement-scene"]')
      const pixels = await canvas.evaluate((element: HTMLCanvasElement) => {
        const context = element.getContext('2d')
        if (!context) return { painted: 0, colors: 0 }
        const data = context.getImageData(0, 0, element.width, element.height).data
        const colors = new Set<string>()
        let painted = 0
        for (let index = 0; index < data.length; index += 4) {
          if (data[index + 3] === 0) continue
          painted += 1
          colors.add(`${data[index]},${data[index + 1]},${data[index + 2]},${data[index + 3]}`)
        }
        return { painted, colors: colors.size }
      })
      expect(pixels.painted, `${name} scene must contain actual nontransparent pixels`).toBeGreaterThan(100)
      expect(pixels.colors, `${name} scene must distinguish map and actors`).toBeGreaterThanOrEqual(3)
      const screenshotPath = testInfo.outputPath(`l01-${name}-qualitative.png`)
      await canvas.screenshot({ path: screenshotPath })
      await testInfo.attach(`l01-${name}-qualitative`, { path: screenshotPath, contentType: 'image/png' })
    }
  } finally {
    await controllerContext.close()
    await observerContext.close()
  }
})

async function startLab(): Promise<void> {
  labDirectory = await mkdtemp(join(tmpdir(), 'bombers-l01-'))
  const executable = join(labDirectory, 'l01-lab')
  const environment = { ...process.env, GOTOOLCHAIN: 'local' }
  // Own the real server process: terminating `go run` leaves its child
  // listening, so a later suite can accidentally reuse an old experiment.
  execFileSync(process.env.GO_BIN ?? 'go', ['build', '-mod=readonly', '-o', executable, './internal/lab/movement/testdata/cmd/l01-lab'], {
    cwd: serverDirectory, env: environment, timeout: 60_000,
  })
  lab = spawn(executable, [
    '--address=127.0.0.1:18101', `--input=${inputPath}`,
  ], {
    cwd: serverDirectory,
    env: environment,
  })
  lab.stdout?.on('data', (data) => { labOutput += String(data) })
  lab.stderr?.on('data', (data) => { labOutput += String(data) })
  await new Promise<void>((resolveReady, rejectReady) => {
    const timer = setTimeout(() => rejectReady(new Error(`L01 lab did not accept WebSocket clients: ${labOutput}`)), 10_000)
    lab!.once('exit', (code) => {
      clearTimeout(timer)
      rejectReady(new Error(`L01 behavioural implementation is absent (exit ${code}): ${labOutput}`))
    })
    const wait = () => {
      const socket = new WebSocket(endpoint)
      socket.onopen = () => {
        socket.close()
        clearTimeout(timer)
        resolveReady()
      }
      socket.onerror = () => setTimeout(wait, 50)
    }
    wait()
  })
}

async function expectConnected(page: Page): Promise<void> {
  await expect(page.locator('#l01-harness')).toHaveAttribute('data-l01-status', 'connected')
  expect(await page.evaluate(() => (window as unknown as HarnessWindow).__l01Harness.error())).toBeUndefined()
}

async function expectMountedScene(page: Page, actorRole: 'controller' | 'observer') {
  const canvas = page.locator('[data-testid="movement-scene-host"] > canvas[data-testid="l01-movement-scene"]')
  await expect(canvas).toBeVisible()
  const size = await canvas.evaluate((element: HTMLCanvasElement) => ({ width: element.width, height: element.height }))
  expect(size.width).toBeGreaterThanOrEqual(160)
  expect(size.height).toBeGreaterThanOrEqual(120)
  await expect.poll(() => page.evaluate(() => ({
    error: (window as unknown as HarnessWindow).__l01Harness.sceneError(),
    scene: (window as unknown as HarnessWindow).__l01Harness.scene(),
  }))).toMatchObject({ error: undefined, scene: { create_called: true, mounted: true, actor_role: actorRole } })
  return {
    canvasSignature: await canvas.evaluate((element: HTMLCanvasElement) => element.toDataURL()),
  }
}

async function expectProductionScene(
  page: Page,
  actorRole: 'controller' | 'observer',
  initialCanvasSignature?: string,
): Promise<void> {
  await expectMountedScene(page, actorRole)
  const actual = await page.evaluate(() => {
    const harness = (window as unknown as HarnessWindow).__l01Harness
    const scene = harness.scene()
    const canvas = document.querySelector<HTMLCanvasElement>('[data-testid="l01-movement-scene"]')!
    const own = JSON.parse(document.querySelector<HTMLOutputElement>('[data-testid="own-predicted"]')!.value) as { x: string; y: string }
    const opponent = JSON.parse(document.querySelector<HTMLOutputElement>('[data-testid="opponent-interpolated"]')!.value) as { x: string; y: string }
    return { error: harness.sceneError(), scene, canvasSignature: canvas.toDataURL(), own, opponent }
  })
  expect(actual.error).toBeUndefined()
  expect(actual.scene).toBeDefined()
  const scene = actual.scene!
  expect(scene.source_module).toBe('/src/lab/movement/scene.ts')
  expect(scene.actor_role).toBe(actorRole)
  expect(scene.frames.length).toBeGreaterThan(2)
  expect(scene.frames.every((frame) => frame.actor_role === actorRole
    && samePoint(frame.own_predicted, frame.rendered_own)
    && samePoint(frame.opponent_interpolated, frame.rendered_opponent))).toBe(true)
  expect(scene.frames.some(({ update_id: updateID }) => updateID.startsWith('opponent-'))).toBe(true)
  if (actorRole === 'controller') {
    expect(scene.frames.some(({ update_id: updateID }) => updateID.startsWith('local-input-'))).toBe(true)
  }
  const first = scene.frames[0]!
  const last = scene.frames.at(-1)!
  expect(samePoint(first.rendered_own, last.rendered_own)
    && samePoint(first.rendered_opponent, last.rendered_opponent), 'scene must repaint a changed trace').toBe(false)
  expect(last.rendered_own).toEqual(actual.own)
  expect(last.rendered_opponent).toEqual(actual.opponent)
  if (initialCanvasSignature !== undefined) {
    expect(actual.canvasSignature, 'a static three-color canvas must fail the controlled before/after trace').not.toBe(initialCanvasSignature)
  }
}

function samePoint(left: { x: string; y: string }, right: { x: string; y: string }): boolean {
  return left.x === right.x && left.y === right.y
}

async function expectComplete(page: Page): Promise<void> {
  await expect(page.locator('#l01-harness')).toHaveAttribute('data-l01-status', 'complete', { timeout: 15_000 })
  expect(await page.evaluate(() => (window as unknown as HarnessWindow).__l01Harness.error())).toBeUndefined()
}

async function result(page: Page): Promise<ClientResult> {
  const value = await page.evaluate(() => (window as unknown as HarnessWindow).__l01Harness.result())
  expect(value).toBeDefined()
  return value!
}

function annotateValidation(testInfo: TestInfo, codes: readonly string[], browser: BrowserEvidence): void {
  const timingCode = 'constant-rtt-native-causality:'
  for (const code of codes) {
    testInfo.annotations.push({ type: 'l01-check', description: code })
    if (!code.startsWith(timingCode)) continue
    const deliveryID = code.slice(timingCode.length)
    const input = browser.inputs.find(({ delivery_id }) => delivery_id === deliveryID)
    const delivery = browser.deliveries.find(({ delivery_id }) => delivery_id === deliveryID)
    if (!input || !delivery) continue
    const offsetMS = input.input_at_ms - delivery.queued_at_ms - Number(input.logical_at_ms)
    if (Number.isFinite(offsetMS)) testInfo.annotations.push({ type: 'l01-native-offset', description: `${deliveryID} ${offsetMS.toFixed(2)}` })
  }
}

function annotateFrameClocks(testInfo: TestInfo, codes: readonly string[], clients: RunEvidence['clients']): void {
  for (const { actor_id, browser } of clients) {
    const annotate = (mode: string, comparison: string, deltaMS?: number) => {
      const detail = deltaMS === undefined ? 'invalid-clock' : String(Math.round(deltaMS * 1000))
      testInfo.annotations.push({ type: 'l01-frame-clock', description: `${actor_id} ${mode} ${comparison} ${detail}` })
    }
    if (codes.includes('render-frame-clock')) {
      const render = browser.renders.find((sample) => validateRenderTiming(sample).length)
      if (render) {
        const errors = validateRenderTiming(render)
        if (errors.includes('raf-timeline-mismatch')) {
          annotate(render.mode, 'timeline-mismatch', Math.abs(render.raf_frame_timestamp_ms - render.animation_timeline_ms))
        } else if (errors.includes('raf-render-before-callback')) {
          annotate(render.mode, 'render-before-callback', render.raf_callback_started_ms - render.rendered_at_ms)
        } else annotate(render.mode, 'timeline-mismatch')
      }
    }
    if (codes.includes('render-frame-cadence')) {
      const index = browser.renders.findIndex((render, index, renders) => index > 0
        && frameClockExceedsUncertainty(renders[index - 1]!.raf_frame_timestamp_ms, render.raf_frame_timestamp_ms))
      if (index > 0) {
        const render = browser.renders[index]!
        annotate(render.mode, 'frame-reversal', browser.renders[index - 1]!.raf_frame_timestamp_ms - render.raf_frame_timestamp_ms)
      }
    }
    if (codes.includes('render-callback-order')) {
      const index = browser.renders.findIndex((render, index, renders) => index > 0
        && renders[index - 1]!.rendered_at_ms > render.raf_callback_started_ms)
      if (index > 0) {
        const render = browser.renders[index]!
        annotate(render.mode, 'callback-order', browser.renders[index - 1]!.rendered_at_ms - render.raf_callback_started_ms)
      }
    }
  }
}

async function driveConstantRTTThroughNativeKeyboard(page: Page): Promise<void> {
  const actions: Readonly<Record<string, () => Promise<void>>> = {
    'b-right-main': async () => { await page.keyboard.down('ArrowRight') },
    'b-reverse-left': async () => { await page.keyboard.down('ArrowLeft'); await page.keyboard.up('ArrowRight') },
    'b-turn-down': async () => { await page.keyboard.down('ArrowDown'); await page.keyboard.up('ArrowLeft') },
    'b-turn-right': async () => { await page.keyboard.down('ArrowRight'); await page.keyboard.up('ArrowDown') },
    'b-stop': async () => { await page.keyboard.up('ArrowRight') },
  }
  const clockReadStartedAtMS = performance.now()
  const pageClockMS = await page.evaluate(() => performance.now())
  const clockReadEndedAtMS = performance.now()
  if (clockReadEndedAtMS - clockReadStartedAtMS > Number(l01Input.constant_rtt.input_event_tolerance_ms)) {
    throw new Error('native input clock calibration exceeded the fixed budget')
  }
  const pageToDriverOffsetMS = (clockReadStartedAtMS + clockReadEndedAtMS) / 2 - pageClockMS
  const startedAtMS = await page.evaluate(() => (window as unknown as HarnessWindow).__l01Harness.startExperimentSchedule())
  // The trace is prepared before time zero. Send native keys at their deadlines without polling the page between inputs.
  for (const instruction of l01Input.constant_rtt.delivery) {
    const driverDeadlineMS = startedAtMS + pageToDriverOffsetMS + Number(instruction.logical_at_ms)
    const delayMS = driverDeadlineMS - performance.now()
    if (delayMS > 0) await new Promise<void>((resolve) => setTimeout(resolve, delayMS))
    const action = instruction.interval_id && actions[instruction.interval_id]
    if (!action) throw new Error(`no native keyboard action for ${instruction.interval_id}`)
    await action()
  }
  await page.waitForFunction(count => (window as unknown as HarnessWindow).__l01Harness.inputCount() === count,
    l01Input.constant_rtt.delivery.length)
}
