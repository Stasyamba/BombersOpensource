import { describe, expect, it } from 'vitest'
import { createMovementMetrics, type RenderObservation } from '../../../src/telemetry/movement/movementMetrics'

function render(expected: bigint, model: bigint, actual: bigint): RenderObservation {
  const point = (x: bigint) => ({ x, y: 0n })
  const context = { cameraWorldAnchor: point(0n), scale: 1, viewportPixels: { width: 680, height: 440 }, visibility: 'visible' as const }
  return { kind: 'render-update', actorId: 'own', updateId: 'one', renderTimeUS: 1000n,
    expectedPathPosition: point(expected), expectedTransformPosition: point(model), rendererBefore: point(model), rendererAfter: point(actual),
    allowedPath: [{ from: point(model), to: point(actual) }], topology: { cellUnits: 40_000n, cells: [{ col: 0, row: 0, passable: true }] },
    contextBefore: context, contextAfter: context, authoritativeCorrectionApplied: false }
}
function metrics() { return createMovementMetrics({ coordinateUnitsPerCell: 40_000n, visibleJumpThresholdCells: .05,
  frameBudgetMS: 1000 / 60, detailPolicy: { maxDetailsPerWindow: 2, sampleEvery: 1 }, maxRetainedSummaries: 2 }) }

describe('model discontinuity and applied renderer residual', () => {
  it('does not label a correctly applied model correction as a renderer error', () => {
    const m = metrics(); m.observe(render(0n, 8000n, 8000n))
    const data = m.snapshot()
    expect(data.histograms.find(value => value.name === 'render_discontinuity_cells')?.max).toBe(.2)
    expect(data.histograms.find(value => value.name === 'render_residual_cells')?.max).toBe(0)
    expect(data.counters.find(value => value.name === 'visible_jump_total')?.value).toBe(1)
  })
  it('detects a bad DOM transform even when the model is continuous', () => {
    const m = metrics(); m.observe(render(0n, 0n, 8000n))
    const data = m.snapshot()
    expect(data.histograms.find(value => value.name === 'render_discontinuity_cells')?.max).toBe(0)
    expect(data.histograms.find(value => value.name === 'render_residual_cells')?.max).toBe(.2)
  })
  it('retains zero samples in both distributions', () => {
    const m = metrics(); m.observe(render(0n, 0n, 0n))
    expect(m.snapshot().histograms.filter(value => value.name.startsWith('render_')).map(value => [value.count, value.sum])).toEqual([[1, 0], [1, 0]])
  })
})
