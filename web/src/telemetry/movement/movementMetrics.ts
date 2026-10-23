export type MetricName =
  | 'prediction_error_cells'
  | 'prediction_rebase_cells'
  | 'render_correction_cells'
  | 'render_discontinuity_cells'
  | 'render_residual_cells'
  | 'frame_interval_ms'
  | 'long_animation_frame_ms'
  | 'input_handler_delay_ms'
  | 'input_to_render_ms'
  | 'input_ack_ms'
  | 'input_pending_ms'
  | 'rtt_ms'
  | 'snapshot_interval_ms'
  | 'snapshot_age_ms'
  | 'snapshot_age_uncertainty_ms'
  | 'ws_buffered_bytes'
  | 'interp_underrun_ms'
  | 'extrapolation_ms'
  | 'render_hold_ms'
  | 'extrapolation_recovery_cells'

export type CounterName =
  | 'prediction_comparison_unknown_total'
  | 'render_correction_total'
  | 'visible_jump_total'
  | 'render_path_violation_total'
  | 'frame_over_budget_total'
  | 'long_animation_frame_total'
  | 'interpolation_underflow_total'
  | 'interpolation_recovery_total'
  | 'snapshot_epoch_unknown_total'
  | 'telemetry_dropped_details_total'

export type WorldPoint = { x: bigint; y: bigint }
export type ComparisonReference = { atUS: bigint; inputCursor: bigint }
export type WorldPathSegment = { from: WorldPoint; to: WorldPoint }
export type TopologyCell = { col: number; row: number; passable: boolean }
export type WorldTopology = { cellUnits: bigint; cells: readonly TopologyCell[] }
export type RenderContext = {
  cameraWorldAnchor: WorldPoint
  scale: number
  viewportPixels: { width: number; height: number }
  visibility: 'visible' | 'hidden'
}

export type MovementMetricConfig = {
  coordinateUnitsPerCell: bigint
  visibleJumpThresholdCells: number
  frameBudgetMS: number
  detailPolicy: { maxDetailsPerWindow: number; sampleEvery: number }
  histogramDefinitions?: readonly HistogramDefinition[]
  maxRetainedSummaries: number
}
export type RenderCorrection = { from: WorldPoint; to: WorldPoint; mode: 'smooth' | 'snap'; ownership: 'own' | 'opponent' }
export type MovementBatch = { actorId: string; updateId: string; observations: readonly MovementObservation[] }

export type PredictionComparisonObservation = {
  kind: 'prediction-comparison'
  actorId: string
  updateId: string
  predictedReference: ComparisonReference
  authoritativeReference: ComparisonReference
  predicted: WorldPoint
  authoritative: WorldPoint
  correction?: { mode: 'smooth' | 'snap'; from: WorldPoint; to: WorldPoint }
}

export type PredictionRebaseObservation = {
  kind: 'prediction-rebase'
  actorId: string
  updateId: string
  targetReference: ComparisonReference
  beforeCurrent: WorldPoint
  afterCurrent: WorldPoint
}

export type RenderObservation = {
  kind: 'render-update'
  actorId: string
  updateId: string
  renderTimeUS: bigint
  expectedPathPosition: WorldPoint
  /** Current model transform, separate from the same-time pre-update continuation. */
  expectedTransformPosition?: WorldPoint
  rendererBefore: WorldPoint
  rendererAfter: WorldPoint
  allowedPath: readonly WorldPathSegment[]
  topology: WorldTopology
  contextBefore: RenderContext
  contextAfter: RenderContext
  authoritativeCorrectionApplied: boolean
  renderCorrection?: RenderCorrection
}

export type InterpolationObservation = {
  kind: 'interpolation-state'
  actorId: string
  updateId: string
  renderTimeUS: bigint
  underflowMS: number
  extrapolationMS: number
  holdMS: number
  recoveryFrom: WorldPoint
  recoveryTo: WorldPoint
}

export type FrameObservation = {
  kind: 'frame'
  actorId: string
  updateId: string
  previousRafMS: number
  rafMS: number
  longAnimationFrameMS?: number
}

export type InputRenderObservation = {
  kind: 'input-render'
  actorId: string
  updateId: string
  inputAtMS: number
  handlerStartedMS: number
  firstRafHandOffMS: number
}

export type NetworkObservation = {
  kind: 'network'
  actorId: string
  updateId: string
  observedAtMS: number
  connectionEpoch: string
  inputSentMS?: number
  acknowledgementReceivedMS?: number
  inputCursor?: bigint
  pendingInputSinceMS?: number
  pendingInputCursor?: bigint
  rttMS?: number
  previousSnapshotReceivedMS?: number
  previousSnapshotEpoch?: string
  snapshotReceivedMS?: number
  snapshotEpoch?: string
  snapshotAgeEstimateMS?: number
  snapshotAgeUncertaintyMS?: number
  wsBufferedBytes?: number
}

export type MovementObservation =
  | PredictionComparisonObservation
  | PredictionRebaseObservation
  | RenderObservation
  | InterpolationObservation
  | FrameObservation
  | InputRenderObservation
  | NetworkObservation

export type CellMetricName = Extract<MetricName, `${string}_cells`>
export type MillisecondMetricName = Exclude<MetricName, CellMetricName | 'ws_buffered_bytes'>
export type HistogramDefinition =
  | { name: CellMetricName; unit: 'cells'; bounds: readonly number[] }
  | { name: MillisecondMetricName; unit: 'milliseconds'; bounds: readonly number[] }
  | { name: 'ws_buffered_bytes'; unit: 'bytes'; bounds: readonly number[] }
export type MetricAggregate = {
  name: MetricName
  unit: HistogramDefinition['unit']
  bounds: readonly number[]
  bucketCounts: readonly number[]
  count: number
  sum: number
  max: number
}
export type RenderCorrectionAggregate = Omit<MetricAggregate, 'name' | 'unit'> & {
  name: 'render_correction_cells'
  unit: 'cells'
  ownership: RenderCorrection['ownership']
  mode: RenderCorrection['mode']
}
export type MetricCounter = { name: CounterName; value: number }
export type ComparisonClassification = {
  actorId: string
  updateId: string
  state: 'comparable' | 'unknown'
  reason?: 'reference_time_or_cursor_mismatch'
}
export type NetworkEpochClassification = {
  actorId: string
  updateId: string
  state: 'unknown'
  reason: 'connection_epoch_mismatch'
}
export type MovementClassification = ComparisonClassification | NetworkEpochClassification
export type MovementIncident = { id: string; actorId: string; updateId: string; detectors: readonly string[]; detailStored: boolean }
export type MovementMetricSnapshot = {
  histograms: readonly MetricAggregate[]
  counters: readonly MetricCounter[]
  classifications: readonly MovementClassification[]
  incidents: readonly MovementIncident[]
  renderCorrections: readonly RenderCorrectionAggregate[]
}
export type RetentionMetadata = {
  maxRetainedSummaries: number
  retainedIncidents: number
  retainedClassifications: number
  evictedIncidents: number
  evictedClassifications: number
  evictedSummaries: number
  storedDetails: number
  sampledOutDetails: number
  capacityDroppedDetails: number
  windowSequence: number
}
export type WindowMetricSnapshot = MovementMetricSnapshot & { retention: RetentionMetadata }
export type MovementMetrics = { observe(observation: MovementObservation): void; observeBatch(batch: MovementBatch): void; snapshot(): MovementMetricSnapshot & { retention?: RetentionMetadata }; takeWindow(): WindowMetricSnapshot }
export type MovementMetricErrorCode = 'movement_metrics_unavailable' | 'invalid_config' | 'invalid_observation'

export class MovementMetricsError extends Error {
  constructor(readonly code: MovementMetricErrorCode, readonly field: string) {
    super(`movement metrics ${code} at ${field}`)
    this.name = 'MovementMetricsError'
  }
}

const metricUnits: Record<MetricName, HistogramDefinition['unit']> = {
  prediction_error_cells: 'cells',
  prediction_rebase_cells: 'cells',
  render_correction_cells: 'cells',
  render_discontinuity_cells: 'cells',
  render_residual_cells: 'cells',
  frame_interval_ms: 'milliseconds',
  long_animation_frame_ms: 'milliseconds',
  input_handler_delay_ms: 'milliseconds',
  input_to_render_ms: 'milliseconds',
  input_ack_ms: 'milliseconds',
  input_pending_ms: 'milliseconds',
  rtt_ms: 'milliseconds',
  snapshot_interval_ms: 'milliseconds',
  snapshot_age_ms: 'milliseconds',
  snapshot_age_uncertainty_ms: 'milliseconds',
  ws_buffered_bytes: 'bytes',
  interp_underrun_ms: 'milliseconds',
  extrapolation_ms: 'milliseconds',
  render_hold_ms: 'milliseconds',
  extrapolation_recovery_cells: 'cells',
}

const counterNames: readonly CounterName[] = [
  'prediction_comparison_unknown_total',
  'render_correction_total',
  'visible_jump_total',
  'render_path_violation_total',
  'frame_over_budget_total',
  'long_animation_frame_total',
  'interpolation_underflow_total',
  'interpolation_recovery_total',
  'snapshot_epoch_unknown_total',
  'telemetry_dropped_details_total',
]

type StoredHistogram = {
  name: MetricName
  unit: HistogramDefinition['unit']
  bounds: readonly number[]
  bucketCounts: number[]
  count: number
  sum: number
  max: number
}

type ValidatedConfig = {
  coordinateUnitsPerCell: bigint
  visibleJumpThresholdCells: number
  frameBudgetMS: number
  detailPolicy: { maxDetailsPerWindow: number; sampleEvery: number }
  maxRetainedSummaries: number
  definitions: Map<MetricName, HistogramDefinition>
}

type CorrectionKey = 'own:smooth' | 'own:snap' | 'opponent:smooth' | 'opponent:snap'

const correctionKeys: readonly CorrectionKey[] = ['own:smooth', 'own:snap', 'opponent:smooth', 'opponent:snap']

/**
 * Aggregates caller-provided observations. It deliberately has no browser
 * listeners, renderer transforms, transport, or production policy defaults.
 */
export function createMovementMetrics(config: MovementMetricConfig): MovementMetrics {
  const options = validateConfig(config)
  const histograms = new Map<MetricName, StoredHistogram>()
  const counters = new Map<CounterName, number>(counterNames.map((name) => [name, 0]))
  const classifications: MovementClassification[] = []
  const incidents: MovementIncident[] = []
  const correctionAggregates: Partial<Record<CorrectionKey, StoredHistogram>> = {}
  let storedDetails = 0
  let incidentSequence = 0
  let sampledOutDetails = 0
  let capacityDroppedDetails = 0
  let evictedIncidents = 0
  let evictedClassifications = 0
  let windowSequence = 0

  function increment(name: CounterName): void {
    counters.set(name, (counters.get(name) ?? 0) + 1)
  }

  function record(name: MetricName, value: number): void {
    let aggregate = histograms.get(name)
    if (!aggregate) {
      aggregate = createAggregate(name, options.definitions.get(name)?.bounds ?? [])
      histograms.set(name, aggregate)
    }
    addValue(aggregate, value)
  }

  function appendClassification(item: MovementClassification): void {
    if (options.maxRetainedSummaries > 0 && classifications.length === options.maxRetainedSummaries) {
      classifications.shift()
      evictedClassifications += 1
    }
    if (options.maxRetainedSummaries > 0) classifications.push(item)
    else evictedClassifications += 1
  }

  function appendIncident(actorId: string, updateId: string, detectors: ReadonlySet<string>): void {
    if (detectors.size === 0) return
    const sampled = incidentSequence % options.detailPolicy.sampleEvery === 0
    incidentSequence += 1
    const detailStored = sampled && storedDetails < options.detailPolicy.maxDetailsPerWindow
    if (detailStored) storedDetails += 1
    else {
      increment('telemetry_dropped_details_total')
      if (sampled) capacityDroppedDetails += 1
      else sampledOutDetails += 1
    }
    if (options.maxRetainedSummaries > 0 && incidents.length === options.maxRetainedSummaries) {
      incidents.shift()
      evictedIncidents += 1
    }
    if (options.maxRetainedSummaries > 0) {
      incidents.push({ id: `${actorId}:${updateId}`, actorId, updateId, detectors: [...detectors], detailStored })
    } else {
      evictedIncidents += 1
    }
  }

  function recordCorrection(value: number, correction?: RenderCorrection): void {
    increment('render_correction_total')
    record('render_correction_cells', value)
    if (!correction) return
    const key: CorrectionKey = `${correction.ownership}:${correction.mode}`
    let aggregate = correctionAggregates[key]
    if (!aggregate) {
      aggregate = createAggregate('render_correction_cells', options.definitions.get('render_correction_cells')?.bounds ?? [])
      correctionAggregates[key] = aggregate
    }
    addValue(aggregate, value)
  }

  function reducePredictionComparison(observation: PredictionComparisonObservation): void {
    const comparable = observation.predictedReference.atUS === observation.authoritativeReference.atUS
      && observation.predictedReference.inputCursor === observation.authoritativeReference.inputCursor
    if (!comparable) {
      increment('prediction_comparison_unknown_total')
      appendClassification({ actorId: observation.actorId, updateId: observation.updateId, state: 'unknown', reason: 'reference_time_or_cursor_mismatch' })
      return
    }
    appendClassification({ actorId: observation.actorId, updateId: observation.updateId, state: 'comparable' })
    record('prediction_error_cells', distanceCells(observation.predicted, observation.authoritative, options.coordinateUnitsPerCell))
    if (observation.correction) {
      recordCorrection(
        distanceCells(observation.correction.from, observation.correction.to, options.coordinateUnitsPerCell),
        { ...observation.correction, ownership: 'own' },
      )
    }
  }

  function reduceRender(observation: RenderObservation, detectors: Set<string>): void {
    const pathViolation = crossesBlockedCell(observation.rendererBefore, observation.rendererAfter, observation.topology)
      || !followsAllowedPath(observation.rendererBefore, observation.rendererAfter, observation.allowedPath)
    const expectedTransform = observation.expectedTransformPosition ?? observation.rendererAfter
    const discontinuity = distanceCells(expectedTransform, observation.expectedPathPosition, options.coordinateUnitsPerCell)
    const residual = distanceCells(observation.rendererAfter, observation.expectedTransformPosition ?? observation.expectedPathPosition, options.coordinateUnitsPerCell)
    const visibleChange = distanceCells(observation.rendererAfter, observation.expectedPathPosition, options.coordinateUnitsPerCell)
    if (discontinuity > 0 || observation.expectedTransformPosition !== undefined) {
      record('render_discontinuity_cells', discontinuity)
      if (discontinuity > 0) detectors.add('render_discontinuity')
    }
    if (pathViolation) {
      increment('render_path_violation_total')
      detectors.add('render_path_violation')
    }
    if (observation.expectedTransformPosition !== undefined || (!pathViolation && residual > 0)) {
      record('render_residual_cells', residual)
      if (residual > 0) detectors.add('render_residual')
    }
    if (visibleChange > options.visibleJumpThresholdCells) {
      increment('visible_jump_total')
      detectors.add('visible_jump')
    }
    if (observation.renderCorrection) {
      recordCorrection(distanceCells(observation.renderCorrection.from, observation.renderCorrection.to, options.coordinateUnitsPerCell), observation.renderCorrection)
    }
  }

  function reduceInterpolation(observation: InterpolationObservation, detectors: Set<string>): void {
    record('interp_underrun_ms', observation.underflowMS)
    record('extrapolation_ms', observation.extrapolationMS)
    record('render_hold_ms', observation.holdMS)
    if (observation.underflowMS > 0) increment('interpolation_underflow_total')
    const recovery = distanceCells(observation.recoveryFrom, observation.recoveryTo, options.coordinateUnitsPerCell)
    if (recovery > 0) {
      record('extrapolation_recovery_cells', recovery)
      increment('interpolation_recovery_total')
      detectors.add('interpolation_recovery')
    }
  }

  function reduceFrame(observation: FrameObservation): void {
    const interval = observation.rafMS - observation.previousRafMS
    record('frame_interval_ms', interval)
    if (interval > options.frameBudgetMS) increment('frame_over_budget_total')
    if (observation.longAnimationFrameMS !== undefined) {
      if (observation.longAnimationFrameMS > 0) {
        record('long_animation_frame_ms', observation.longAnimationFrameMS)
        increment('long_animation_frame_total')
      }
    }
  }

  function reduceInputRender(observation: InputRenderObservation): void {
    record('input_handler_delay_ms', observation.handlerStartedMS - observation.inputAtMS)
    record('input_to_render_ms', observation.firstRafHandOffMS - observation.inputAtMS)
  }

  function reduceNetwork(observation: NetworkObservation): void {
    if (observation.inputSentMS !== undefined || observation.acknowledgementReceivedMS !== undefined) {
      record('input_ack_ms', observation.acknowledgementReceivedMS! - observation.inputSentMS!)
    }
    if (observation.pendingInputSinceMS !== undefined) {
      record('input_pending_ms', observation.observedAtMS - observation.pendingInputSinceMS)
    }
    if (observation.rttMS !== undefined) {
      record('rtt_ms', observation.rttMS)
    }
    if (observation.wsBufferedBytes !== undefined) {
      record('ws_buffered_bytes', observation.wsBufferedBytes)
    }

    const hasSnapshot = observation.snapshotReceivedMS !== undefined || observation.snapshotEpoch !== undefined
    const hasPrevious = observation.previousSnapshotReceivedMS !== undefined || observation.previousSnapshotEpoch !== undefined
    if (!hasSnapshot && !hasPrevious) return
    const currentEpochMatches = observation.snapshotEpoch === observation.connectionEpoch
    const previousComplete = observation.previousSnapshotReceivedMS !== undefined && observation.previousSnapshotEpoch !== undefined
    const previousEpochMatches = !hasPrevious || (previousComplete && observation.previousSnapshotEpoch === observation.connectionEpoch)
    if (!currentEpochMatches || !previousEpochMatches) {
      increment('snapshot_epoch_unknown_total')
      appendClassification({ actorId: observation.actorId, updateId: observation.updateId, state: 'unknown', reason: 'connection_epoch_mismatch' })
      return
    }
    if (previousComplete) {
      record('snapshot_interval_ms', observation.snapshotReceivedMS! - observation.previousSnapshotReceivedMS!)
    }
    if (observation.snapshotAgeEstimateMS !== undefined) {
      record('snapshot_age_ms', observation.snapshotAgeEstimateMS)
    }
    if (observation.snapshotAgeUncertaintyMS !== undefined) {
      record('snapshot_age_uncertainty_ms', observation.snapshotAgeUncertaintyMS)
    }
  }

  function observeBatch(batch: MovementBatch): void {
    validateBatch(batch, options.coordinateUnitsPerCell)
    const detectors = new Set<string>()
    for (const observation of batch.observations) {
      switch (observation.kind) {
        case 'prediction-comparison': reducePredictionComparison(observation); break
        case 'prediction-rebase': record('prediction_rebase_cells', distanceCells(observation.beforeCurrent, observation.afterCurrent, options.coordinateUnitsPerCell)); break
        case 'render-update': reduceRender(observation, detectors); break
        case 'interpolation-state': reduceInterpolation(observation, detectors); break
        case 'frame': reduceFrame(observation); break
        case 'input-render': reduceInputRender(observation); break
        case 'network': reduceNetwork(observation); break
      }
    }
    appendIncident(batch.actorId, batch.updateId, detectors)
  }

  return {
    observe(observation: MovementObservation): void {
      observeBatch({ actorId: observation.actorId, updateId: observation.updateId, observations: [observation] })
    },
    observeBatch,
    snapshot(): WindowMetricSnapshot {
      return snapshot()
    },
    takeWindow(): WindowMetricSnapshot {
      const result = snapshot()
      histograms.clear()
      for (const name of counterNames) counters.set(name, 0)
      for (const key of correctionKeys) delete correctionAggregates[key]
      classifications.splice(0)
      incidents.splice(0)
      storedDetails = 0
      incidentSequence = 0
      sampledOutDetails = 0
      capacityDroppedDetails = 0
      evictedIncidents = 0
      evictedClassifications = 0
      windowSequence += 1
      return result
    },
  }

  function snapshot(): WindowMetricSnapshot {
    return {
        histograms: [...histograms.values()].map(cloneHistogram),
        counters: counterNames.map((name) => ({ name, value: counters.get(name) ?? 0 })),
        classifications: classifications.map((item) => ({ ...item })),
        incidents: incidents.map((item) => ({ ...item, detectors: [...item.detectors] })),
        renderCorrections: correctionKeys.flatMap((key) => {
          const aggregate = correctionAggregates[key]
          if (!aggregate) return []
          const [ownership, mode] = key.split(':') as [RenderCorrection['ownership'], RenderCorrection['mode']]
          return [cloneCorrectionAggregate(aggregate, ownership, mode)]
        }),
        retention: {
          maxRetainedSummaries: options.maxRetainedSummaries,
          retainedIncidents: incidents.length,
          retainedClassifications: classifications.length,
          evictedIncidents,
          evictedClassifications,
          evictedSummaries: evictedIncidents + evictedClassifications,
          storedDetails,
          sampledOutDetails,
          capacityDroppedDetails,
          windowSequence,
        },
      }
  }
}

function createAggregate(name: MetricName, bounds: readonly number[]): StoredHistogram {
  return { name, unit: metricUnits[name], bounds: [...bounds], bucketCounts: Array.from({ length: bounds.length + 1 }, () => 0), count: 0, sum: 0, max: 0 }
}

function addValue(aggregate: StoredHistogram, value: number): void {
  aggregate.count += 1
  aggregate.sum = Number((aggregate.sum + value).toPrecision(15))
  aggregate.max = Math.max(aggregate.max, value)
  const bucket = aggregate.bounds.findIndex((bound) => value <= bound)
  aggregate.bucketCounts[bucket === -1 ? aggregate.bucketCounts.length - 1 : bucket]! += 1
}

function cloneCorrectionAggregate(aggregate: StoredHistogram, ownership: RenderCorrection['ownership'], mode: RenderCorrection['mode']): RenderCorrectionAggregate {
  return { ...cloneHistogram(aggregate), name: 'render_correction_cells', unit: 'cells', ownership, mode }
}

function validateConfig(config: MovementMetricConfig): ValidatedConfig {
  if (!config || typeof config.coordinateUnitsPerCell !== 'bigint' || config.coordinateUnitsPerCell <= 0n || !Number.isFinite(Number(config.coordinateUnitsPerCell))) throw configError('coordinateUnitsPerCell')
  validateFiniteNonNegative(config.visibleJumpThresholdCells, 'visibleJumpThresholdCells', 'invalid_config')
  validateFiniteNonNegative(config.frameBudgetMS, 'frameBudgetMS', 'invalid_config')
  if (!config.detailPolicy || !Number.isInteger(config.detailPolicy.maxDetailsPerWindow) || config.detailPolicy.maxDetailsPerWindow < 0) throw configError('detailPolicy.maxDetailsPerWindow')
  if (!config.detailPolicy || !Number.isInteger(config.detailPolicy.sampleEvery) || config.detailPolicy.sampleEvery < 1) throw configError('detailPolicy.sampleEvery')
  if (!Number.isInteger(config.maxRetainedSummaries) || config.maxRetainedSummaries < 0) throw configError('maxRetainedSummaries')
  const definitions = new Map<MetricName, HistogramDefinition>()
  if (config.histogramDefinitions !== undefined && !Array.isArray(config.histogramDefinitions)) throw configError('histogramDefinitions')
  for (const definition of config.histogramDefinitions ?? []) {
    const name: unknown = definition?.name
    const unit: unknown = definition?.unit
    const bounds: unknown = definition?.bounds
    if (!definition || !isMetricName(name) || metricUnits[name] !== unit || !Array.isArray(bounds) || definitions.has(name)) throw configError('histogramDefinitions')
    let previous = Number.NEGATIVE_INFINITY
    for (const bound of bounds) {
      if (!Number.isFinite(bound) || bound <= previous) throw configError('histogramDefinitions')
      previous = bound
    }
    definitions.set(name, { name, unit: metricUnits[name], bounds: bounds.slice() } as HistogramDefinition)
  }
  return {
    coordinateUnitsPerCell: config.coordinateUnitsPerCell,
    visibleJumpThresholdCells: config.visibleJumpThresholdCells,
    frameBudgetMS: config.frameBudgetMS,
    detailPolicy: { ...config.detailPolicy },
    maxRetainedSummaries: config.maxRetainedSummaries,
    definitions,
  }
}

function validateBatch(batch: MovementBatch, coordinateUnitsPerCell: bigint): void {
  if (!batch || typeof batch.actorId !== 'string' || !batch.actorId || typeof batch.updateId !== 'string' || !batch.updateId || !Array.isArray(batch.observations)) {
    throw observationError('batch')
  }
  const kinds = new Set<string>()
  for (const observation of batch.observations) {
    if (!observation || observation.actorId !== batch.actorId || observation.updateId !== batch.updateId) throw observationError('batch.observations.identity')
    if (!isObservationKind(observation.kind) || kinds.has(observation.kind)) throw observationError('batch.observations.kind')
    kinds.add(observation.kind)
  }
  for (const observation of batch.observations) validateObservation(observation, coordinateUnitsPerCell)
}

function isObservationKind(value: unknown): value is MovementObservation['kind'] {
  return value === 'prediction-comparison' || value === 'prediction-rebase' || value === 'render-update'
    || value === 'interpolation-state' || value === 'frame' || value === 'input-render' || value === 'network'
}

function validateObservation(observation: MovementObservation, coordinateUnitsPerCell: bigint): void {
  switch (observation.kind) {
    case 'prediction-comparison':
      validateReference(observation.predictedReference, 'predictedReference')
      validateReference(observation.authoritativeReference, 'authoritativeReference')
      validatePoint(observation.predicted, 'predicted')
      validatePoint(observation.authoritative, 'authoritative')
      validateDistance(observation.predicted, observation.authoritative, coordinateUnitsPerCell, 'prediction_error_cells')
      if (observation.correction !== undefined) {
        if (observation.correction.mode !== 'smooth' && observation.correction.mode !== 'snap') throw observationError('correction.mode')
        validatePoint(observation.correction.from, 'correction.from')
        validatePoint(observation.correction.to, 'correction.to')
        validateDistance(observation.correction.from, observation.correction.to, coordinateUnitsPerCell, 'render_correction_cells')
      }
      return
    case 'prediction-rebase':
      validateReference(observation.targetReference, 'targetReference')
      validatePoint(observation.beforeCurrent, 'beforeCurrent')
      validatePoint(observation.afterCurrent, 'afterCurrent')
      validateDistance(observation.beforeCurrent, observation.afterCurrent, coordinateUnitsPerCell, 'prediction_rebase_cells')
      return
    case 'render-update':
      validateLogicalTime(observation.renderTimeUS, 'renderTimeUS')
      validatePoint(observation.expectedPathPosition, 'expectedPathPosition')
      if (observation.expectedTransformPosition !== undefined) {
        validatePoint(observation.expectedTransformPosition, 'expectedTransformPosition')
        validateDistance(observation.rendererAfter, observation.expectedTransformPosition, coordinateUnitsPerCell, 'render_residual_cells')
        validateDistance(observation.expectedTransformPosition, observation.expectedPathPosition, coordinateUnitsPerCell, 'render_discontinuity_cells')
      }
      validatePoint(observation.rendererBefore, 'rendererBefore')
      validatePoint(observation.rendererAfter, 'rendererAfter')
      validateDistance(observation.rendererAfter, observation.expectedPathPosition, coordinateUnitsPerCell, 'render_discontinuity_cells')
      validateTopology(observation.topology)
      validateContext(observation.contextBefore, 'contextBefore')
      validateContext(observation.contextAfter, 'contextAfter')
      if (typeof observation.authoritativeCorrectionApplied !== 'boolean') throw observationError('authoritativeCorrectionApplied')
      if (!Array.isArray(observation.allowedPath)) throw observationError('allowedPath')
      for (const segment of observation.allowedPath) {
        validatePoint(segment.from, 'allowedPath.from')
        validatePoint(segment.to, 'allowedPath.to')
      }
      if (observation.authoritativeCorrectionApplied && observation.renderCorrection === undefined) throw observationError('renderCorrection')
      if (observation.renderCorrection !== undefined) {
        validateRenderCorrection(observation.renderCorrection)
        validateDistance(observation.renderCorrection.from, observation.renderCorrection.to, coordinateUnitsPerCell, 'render_correction_cells')
      }
      return
    case 'interpolation-state':
      validateLogicalTime(observation.renderTimeUS, 'renderTimeUS')
      validateNonNegative(observation.underflowMS, 'underflowMS')
      validateNonNegative(observation.extrapolationMS, 'extrapolationMS')
      validateNonNegative(observation.holdMS, 'holdMS')
      validatePoint(observation.recoveryFrom, 'recoveryFrom')
      validatePoint(observation.recoveryTo, 'recoveryTo')
      validateDistance(observation.recoveryFrom, observation.recoveryTo, coordinateUnitsPerCell, 'extrapolation_recovery_cells')
      return
    case 'frame':
      validateNonNegative(observation.previousRafMS, 'previousRafMS')
      validateNonNegative(observation.rafMS, 'rafMS')
      if (observation.rafMS < observation.previousRafMS) throw observationError('rafMS')
      if (observation.longAnimationFrameMS !== undefined) validateNonNegative(observation.longAnimationFrameMS, 'longAnimationFrameMS')
      return
    case 'input-render':
      validateNonNegative(observation.inputAtMS, 'inputAtMS')
      validateNonNegative(observation.handlerStartedMS, 'handlerStartedMS')
      validateNonNegative(observation.firstRafHandOffMS, 'firstRafHandOffMS')
      if (observation.handlerStartedMS < observation.inputAtMS || observation.firstRafHandOffMS < observation.inputAtMS) throw observationError('input-render.timestamps')
      return
    case 'network':
      validateNetwork(observation)
      return
  }
}

function validateRenderCorrection(correction: RenderCorrection): void {
  validatePoint(correction.from, 'renderCorrection.from')
  validatePoint(correction.to, 'renderCorrection.to')
  if ((correction.mode !== 'smooth' && correction.mode !== 'snap') || (correction.ownership !== 'own' && correction.ownership !== 'opponent')) {
    throw observationError('renderCorrection')
  }
}

function validateNetwork(observation: NetworkObservation): void {
  validateNonNegative(observation.observedAtMS, 'observedAtMS')
  if (!observation.connectionEpoch) throw observationError('connectionEpoch')
  if (observation.inputSentMS !== undefined || observation.acknowledgementReceivedMS !== undefined) {
    if (observation.inputSentMS === undefined || observation.acknowledgementReceivedMS === undefined) throw observationError('acknowledgement')
    validateNonNegative(observation.inputSentMS, 'inputSentMS')
    validateNonNegative(observation.acknowledgementReceivedMS, 'acknowledgementReceivedMS')
    if (observation.acknowledgementReceivedMS < observation.inputSentMS) throw observationError('acknowledgementReceivedMS')
  }
  if (observation.inputCursor !== undefined && (typeof observation.inputCursor !== 'bigint' || observation.inputCursor < 0n)) throw observationError('inputCursor')
  if (observation.pendingInputSinceMS !== undefined) {
    validateNonNegative(observation.pendingInputSinceMS, 'pendingInputSinceMS')
    if (observation.observedAtMS < observation.pendingInputSinceMS) throw observationError('pendingInputSinceMS')
  }
  if (observation.pendingInputCursor !== undefined && (typeof observation.pendingInputCursor !== 'bigint' || observation.pendingInputCursor < 0n)) throw observationError('pendingInputCursor')
  if (observation.inputCursor !== undefined && observation.pendingInputCursor !== undefined && observation.inputCursor === observation.pendingInputCursor) throw observationError('pendingInputCursor')
  if (observation.rttMS !== undefined) validateNonNegative(observation.rttMS, 'rttMS')
  if (observation.wsBufferedBytes !== undefined) validateNonNegative(observation.wsBufferedBytes, 'wsBufferedBytes')
  const hasSnapshot = observation.snapshotReceivedMS !== undefined || observation.snapshotEpoch !== undefined
  const hasPrevious = observation.previousSnapshotReceivedMS !== undefined || observation.previousSnapshotEpoch !== undefined
  if (!hasSnapshot && !hasPrevious) return
  if (observation.snapshotReceivedMS === undefined || !observation.snapshotEpoch) throw observationError('snapshot')
  validateNonNegative(observation.snapshotReceivedMS, 'snapshotReceivedMS')
  if (hasPrevious && (observation.previousSnapshotReceivedMS === undefined || !observation.previousSnapshotEpoch)) throw observationError('previousSnapshot')
  if (observation.previousSnapshotReceivedMS !== undefined) {
    validateNonNegative(observation.previousSnapshotReceivedMS, 'previousSnapshotReceivedMS')
    if (observation.snapshotReceivedMS < observation.previousSnapshotReceivedMS) throw observationError('snapshotReceivedMS')
  }
  if (observation.snapshotAgeEstimateMS !== undefined) validateNonNegative(observation.snapshotAgeEstimateMS, 'snapshotAgeEstimateMS')
  if (observation.snapshotAgeUncertaintyMS !== undefined) validateNonNegative(observation.snapshotAgeUncertaintyMS, 'snapshotAgeUncertaintyMS')
}

function followsAllowedPath(from: WorldPoint, to: WorldPoint, path: readonly WorldPathSegment[]): boolean {
  if (samePoint(from, to)) return path.some((segment) => pointOnSegment(from, segment))
  const direction = { x: to.x - from.x, y: to.y - from.y }
  const total = dot(direction, direction)
  let covered = from

  // Advance only through segments on the chord's supporting line. This admits
  // a connected straight run but cannot turn an L-shaped polyline into a
  // legal diagonal shortcut, and stops at an uncovered collinear gap.
  for (let step = 0; step <= path.length; step += 1) {
    if (samePoint(covered, to)) return true
    let next: WorldPoint | undefined
    let nextProgress = -1n
    const coveredProgress = progressAlong(covered, from, direction)
    for (const segment of path) {
      if (!onLine(segment.from, from, direction) || !onLine(segment.to, from, direction) || !pointOnSegment(covered, segment)) continue
      if (pointOnSegment(to, segment)) return true
      for (const endpoint of [segment.from, segment.to]) {
        const progress = progressAlong(endpoint, from, direction)
        if (progress > coveredProgress && progress <= total && progress > nextProgress) {
          next = endpoint
          nextProgress = progress
        }
      }
    }
    if (!next) return false
    covered = next
  }
  return false
}

function samePoint(a: WorldPoint, b: WorldPoint): boolean { return a.x === b.x && a.y === b.y }
function dot(a: WorldPoint, b: WorldPoint): bigint { return a.x * b.x + a.y * b.y }
function progressAlong(point: WorldPoint, origin: WorldPoint, direction: WorldPoint): bigint {
  return dot({ x: point.x - origin.x, y: point.y - origin.y }, direction)
}
function onLine(point: WorldPoint, origin: WorldPoint, direction: WorldPoint): boolean {
  return direction.x * (point.y - origin.y) === direction.y * (point.x - origin.x)
}

function pointOnSegment(point: WorldPoint, segment: WorldPathSegment): boolean {
  const dx = segment.to.x - segment.from.x
  const dy = segment.to.y - segment.from.y
  const px = point.x - segment.from.x
  const py = point.y - segment.from.y
  if (dx * py !== dy * px) return false
  return point.x >= minBigInt(segment.from.x, segment.to.x)
    && point.x <= maxBigInt(segment.from.x, segment.to.x)
    && point.y >= minBigInt(segment.from.y, segment.to.y)
    && point.y <= maxBigInt(segment.from.y, segment.to.y)
}

function minBigInt(a: bigint, b: bigint): bigint { return a < b ? a : b }
function maxBigInt(a: bigint, b: bigint): bigint { return a > b ? a : b }

function crossesBlockedCell(from: WorldPoint, to: WorldPoint, topology: WorldTopology): boolean {
  const blocked = new Set(topology.cells.filter((cell) => !cell.passable).map((cell) => `${cell.col},${cell.row}`))
  if (!blocked.size) return false
  const scale = Number(topology.cellUnits)
  const x0 = Number(from.x) / scale
  const y0 = Number(from.y) / scale
  const x1 = Number(to.x) / scale
  const y1 = Number(to.y) / scale
  if (![x0, y0, x1, y1].every(Number.isFinite)) return false
  let col = Math.floor(x0)
  let row = Math.floor(y0)
  const endCol = Math.floor(x1)
  const endRow = Math.floor(y1)
  if (blocked.has(`${col},${row}`)) return true
  const deltaX = x1 - x0
  const deltaY = y1 - y0
  const stepX = Math.sign(deltaX)
  const stepY = Math.sign(deltaY)
  const tDeltaX = stepX === 0 ? Number.POSITIVE_INFINITY : Math.abs(1 / deltaX)
  const tDeltaY = stepY === 0 ? Number.POSITIVE_INFINITY : Math.abs(1 / deltaY)
  let tMaxX = stepX > 0 ? (Math.floor(x0) + 1 - x0) / deltaX : stepX < 0 ? (x0 - Math.floor(x0)) / -deltaX : Number.POSITIVE_INFINITY
  let tMaxY = stepY > 0 ? (Math.floor(y0) + 1 - y0) / deltaY : stepY < 0 ? (y0 - Math.floor(y0)) / -deltaY : Number.POSITIVE_INFINITY
  while (col !== endCol || row !== endRow) {
    if (tMaxX === tMaxY) {
      if (blocked.has(`${col + stepX},${row}`) || blocked.has(`${col},${row + stepY}`)) return true
      col += stepX
      row += stepY
      tMaxX += tDeltaX
      tMaxY += tDeltaY
    } else if (tMaxX < tMaxY) {
      col += stepX
      tMaxX += tDeltaX
    } else {
      row += stepY
      tMaxY += tDeltaY
    }
    if (blocked.has(`${col},${row}`)) return true
  }
  return false
}

function distanceCells(a: WorldPoint, b: WorldPoint, unitsPerCell: bigint): number {
  const dx = Number(a.x - b.x) / Number(unitsPerCell)
  const dy = Number(a.y - b.y) / Number(unitsPerCell)
  return Math.hypot(dx, dy)
}

function validateDistance(a: WorldPoint, b: WorldPoint, unitsPerCell: bigint, field: string): void {
  if (!Number.isFinite(distanceCells(a, b, unitsPerCell))) throw observationError(field)
}

function validateObservationIdentity(observation: MovementObservation): void {
  if (!observation || !observation.actorId || !observation.updateId) throw observationError('actorId/updateId')
}
function isMetricName(value: unknown): value is MetricName { return typeof value === 'string' && value in metricUnits }
function validateReference(reference: ComparisonReference, field: string): void {
  if (!reference || typeof reference.atUS !== 'bigint' || reference.atUS < 0n || typeof reference.inputCursor !== 'bigint' || reference.inputCursor < 0n) throw observationError(field)
}
function validateLogicalTime(value: bigint, field: string): void { if (typeof value !== 'bigint' || value < 0n) throw observationError(field) }
function validatePoint(point: WorldPoint, field: string): void { if (!point || typeof point.x !== 'bigint' || typeof point.y !== 'bigint') throw observationError(field) }
function validateTopology(topology: WorldTopology): void {
  if (!topology || typeof topology.cellUnits !== 'bigint' || topology.cellUnits <= 0n || !Array.isArray(topology.cells)) throw observationError('topology')
  for (const cell of topology.cells) if (!Number.isInteger(cell.col) || !Number.isInteger(cell.row) || typeof cell.passable !== 'boolean') throw observationError('topology.cells')
}
function validateContext(context: RenderContext, field: string): void {
  if (!context || (context.visibility !== 'visible' && context.visibility !== 'hidden') || !Number.isFinite(context.scale) || context.scale <= 0 || !Number.isFinite(context.viewportPixels?.width) || !Number.isFinite(context.viewportPixels?.height)) throw observationError(field)
  validatePoint(context.cameraWorldAnchor, `${field}.cameraWorldAnchor`)
}
function validateNonNegative(value: number, field: string): void { validateFiniteNonNegative(value, field, 'invalid_observation') }
function validateFiniteNonNegative(value: number, field: string, code: MovementMetricErrorCode): void { if (!Number.isFinite(value) || value < 0) throw new MovementMetricsError(code, field) }
function cloneHistogram(item: StoredHistogram): MetricAggregate { return { ...item, bounds: [...item.bounds], bucketCounts: [...item.bucketCounts] } }
function configError(field: string): MovementMetricsError { return new MovementMetricsError('invalid_config', field) }
function observationError(field: string): MovementMetricsError { return new MovementMetricsError('invalid_observation', field) }
