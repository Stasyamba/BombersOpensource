import type { RenderCorrection } from '../../../web/src/telemetry/movement/movementMetrics'

export const jumpHistogramDefinitions = [
  { name: 'render_correction_cells', unit: 'cells', bounds: [0.1, 0.2, 0.3] },
  { name: 'render_discontinuity_cells', unit: 'cells', bounds: [0.1, 0.2, 0.3] },
  { name: 'render_residual_cells', unit: 'cells', bounds: [0.1, 0.2, 0.3] },
] as const

export const batchConfig = {
  coordinateUnitsPerCell: 40_000n,
  visibleJumpThresholdCells: 0.05,
  frameBudgetMS: 16.7,
  detailPolicy: { maxDetailsPerWindow: 1, sampleEvery: 1 },
  maxRetainedSummaries: 2,
  histogramDefinitions: jumpHistogramDefinitions,
} as const

export const resetConfig = {
  ...batchConfig,
  detailPolicy: { maxDetailsPerWindow: 1, sampleEvery: 2 },
  maxRetainedSummaries: 3,
} as const

export const renderCorrectionCases = [
  {
    actorId: 'hero-own',
    updateId: 'own-smooth',
    correction: { from: { x: 0n, y: 0n }, to: { x: 4_000n, y: 0n }, mode: 'smooth', ownership: 'own' },
    expected: { name: 'render_correction_cells', unit: 'cells', ownership: 'own', mode: 'smooth', bounds: [0.1, 0.2, 0.3], bucketCounts: [1, 0, 0, 0], count: 1, sum: 0.1, max: 0.1 },
  },
  {
    actorId: 'hero-own',
    updateId: 'own-snap',
    correction: { from: { x: 0n, y: 0n }, to: { x: 8_000n, y: 0n }, mode: 'snap', ownership: 'own' },
    expected: { name: 'render_correction_cells', unit: 'cells', ownership: 'own', mode: 'snap', bounds: [0.1, 0.2, 0.3], bucketCounts: [0, 1, 0, 0], count: 1, sum: 0.2, max: 0.2 },
  },
  {
    actorId: 'hero-opponent',
    updateId: 'opponent-smooth',
    correction: { from: { x: 0n, y: 0n }, to: { x: 12_000n, y: 0n }, mode: 'smooth', ownership: 'opponent' },
    expected: { name: 'render_correction_cells', unit: 'cells', ownership: 'opponent', mode: 'smooth', bounds: [0.1, 0.2, 0.3], bucketCounts: [0, 0, 1, 0], count: 1, sum: 0.3, max: 0.3 },
  },
  {
    actorId: 'hero-opponent',
    updateId: 'opponent-snap',
    correction: { from: { x: 0n, y: 0n }, to: { x: 16_000n, y: 0n }, mode: 'snap', ownership: 'opponent' },
    expected: { name: 'render_correction_cells', unit: 'cells', ownership: 'opponent', mode: 'snap', bounds: [0.1, 0.2, 0.3], bucketCounts: [0, 0, 0, 1], count: 1, sum: 0.4, max: 0.4 },
  },
] as const satisfies readonly {
  actorId: string
  updateId: string
  correction: RenderCorrection
  expected: {
    name: 'render_correction_cells'
    unit: 'cells'
    ownership: RenderCorrection['ownership']
    mode: RenderCorrection['mode']
    bounds: readonly number[]
    bucketCounts: readonly number[]
    count: number
    sum: number
    max: number
  }
}[]

export const mixedCorrectionExpected = {
  total: {
    name: 'render_correction_cells', unit: 'cells', bounds: [0.1, 0.2, 0.3],
    bucketCounts: [0, 1, 0, 1], count: 2, sum: 0.6, max: 0.4,
  },
  groups: [
    {
      name: 'render_correction_cells', unit: 'cells', ownership: 'own', mode: 'smooth',
      bounds: [0.1, 0.2, 0.3], bucketCounts: [0, 1, 0, 0], count: 1, sum: 0.2, max: 0.2,
    },
    {
      name: 'render_correction_cells', unit: 'cells', ownership: 'opponent', mode: 'snap',
      bounds: [0.1, 0.2, 0.3], bucketCounts: [0, 0, 0, 1], count: 1, sum: 0.4, max: 0.4,
    },
  ],
} as const

export const expectedRetention = {
  retained: 2,
  first: {
    maxRetainedSummaries: 2,
    retainedIncidents: 2,
    retainedClassifications: 2,
    evictedIncidents: 998,
    evictedClassifications: 998,
    evictedSummaries: 1_996,
    storedDetails: 1,
    sampledOutDetails: 0,
    capacityDroppedDetails: 999,
    windowSequence: 0,
  },
  second: {
    maxRetainedSummaries: 2,
    retainedIncidents: 2,
    retainedClassifications: 2,
    evictedIncidents: 1_998,
    evictedClassifications: 1_998,
    evictedSummaries: 3_996,
    storedDetails: 1,
    sampledOutDetails: 0,
    capacityDroppedDetails: 1_999,
    windowSequence: 0,
  },
  correctionAt1000: {
    name: 'render_correction_cells', unit: 'cells', bounds: [0.1, 0.2, 0.3],
    bucketCounts: [0, 1_000, 0, 0], count: 1_000, sum: 200, max: 0.2,
  },
  correctionAt2000: {
    name: 'render_correction_cells', unit: 'cells', bounds: [0.1, 0.2, 0.3],
    bucketCounts: [0, 2_000, 0, 0], count: 2_000, sum: 400, max: 0.2,
  },
  discontinuityAt1000: {
    name: 'render_discontinuity_cells', unit: 'cells', bounds: [0.1, 0.2, 0.3],
    bucketCounts: [0, 1_000, 0, 0], count: 1_000, sum: 200, max: 0.2,
  },
  discontinuityAt2000: {
    name: 'render_discontinuity_cells', unit: 'cells', bounds: [0.1, 0.2, 0.3],
    bucketCounts: [0, 2_000, 0, 0], count: 2_000, sum: 400, max: 0.2,
  },
  residualAt1000: {
    name: 'render_residual_cells', unit: 'cells', bounds: [0.1, 0.2, 0.3],
    bucketCounts: [0, 1_000, 0, 0], count: 1_000, sum: 200, max: 0.2,
  },
  residualAt2000: {
    name: 'render_residual_cells', unit: 'cells', bounds: [0.1, 0.2, 0.3],
    bucketCounts: [0, 2_000, 0, 0], count: 2_000, sum: 400, max: 0.2,
  },
} as const
