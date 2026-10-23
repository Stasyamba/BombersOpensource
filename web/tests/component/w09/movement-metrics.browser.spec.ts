import { expect, test } from '@playwright/test'

function counter(snapshot: { counters: Array<{ name: string; value: number }> }, name: string) {
  return snapshot.counters.find((item) => item.name === name)?.value ?? 0
}

function histogram(snapshot: { histograms: Array<{ name: string; count: number; sum: number; max: number }> }, name: string) {
  return snapshot.histograms.find((item) => item.name === name) ?? { count: 0, sum: 0, max: 0 }
}

test('W09 browser setup loads an executable collector API without treating unimplemented behavior as success', async ({ page }) => {
  const pageErrors: Error[] = []
  page.on('pageerror', (error) => pageErrors.push(error))

  await page.goto('/tests/component/w09/metrics-harness.html')

  await expect(page.locator('#w09-harness')).toHaveAttribute('data-w09-api', 'ready')
  expect(pageErrors).toEqual([])
})

test('W09 browser MET-04 behavior feeds actual rAF/input samples to the collector and asserts its output and measured collector overhead', async ({ page }) => {
  await page.goto('/tests/component/w09/metrics-harness.html')

  const result = await page.evaluate(() => window.__w09Harness?.runIntentionalStall())
  expect(result).toMatchObject({
    provenance: 'programmatic-input-to-rAF-proxy',
    intentionalStallMS: 100,
    longAnimationFrameSupported: expect.any(Boolean),
  })
  expect(result?.actualStallMS).toBeGreaterThanOrEqual(100)
  expect(result?.frameGapMS).toBeGreaterThanOrEqual(90)
  const frame = histogram(result!.snapshot, 'frame_interval_ms')
  const handler = histogram(result!.snapshot, 'input_handler_delay_ms')
  const inputToRender = histogram(result!.snapshot, 'input_to_render_ms')
  const handlerDelayMS = result!.timestamps.handlerStartedMS - result!.timestamps.inputAtMS
  const inputToRenderMS = result!.timestamps.firstRafHandOffMS - result!.timestamps.inputAtMS
  for (const [aggregate, actual] of [[frame, result!.frameGapMS], [handler, handlerDelayMS], [inputToRender, inputToRenderMS]] as const) {
    expect(aggregate.count).toBe(1)
    expect(aggregate.sum).toBeCloseTo(actual)
    expect(aggregate.max).toBeCloseTo(actual)
  }
  expect(counter(result!.snapshot, 'frame_over_budget_total')).toBe(1)
  expect(result?.overhead.sampleCount).toBe(20)
  expect(result?.overhead.baselineMS).toBeGreaterThanOrEqual(0)
  expect(result?.overhead.collectorMS).toBeGreaterThanOrEqual(0)
})
