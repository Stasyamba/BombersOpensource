import { createMovementMetrics, type CounterName, type HistogramDefinition, type MetricName, type MovementMetrics, type MovementObservation } from '../movement/movementMetrics'
import { policy } from './policy'
import type { Histogram, Ownership } from './types'

export const METRIC_NAMES: readonly MetricName[] = [
  'prediction_error_cells', 'prediction_rebase_cells', 'render_correction_cells',
  'render_discontinuity_cells', 'render_residual_cells', 'frame_interval_ms',
  'long_animation_frame_ms', 'input_handler_delay_ms', 'input_to_render_ms',
  'input_ack_ms', 'input_pending_ms', 'rtt_ms', 'snapshot_interval_ms',
  'snapshot_age_ms', 'snapshot_age_uncertainty_ms', 'ws_buffered_bytes',
  'interp_underrun_ms', 'extrapolation_ms', 'render_hold_ms', 'extrapolation_recovery_cells',
]
export const W09_COUNTER_NAMES: readonly CounterName[] = [
  'prediction_comparison_unknown_total', 'render_correction_total', 'visible_jump_total',
  'render_path_violation_total', 'frame_over_budget_total', 'long_animation_frame_total',
  'interpolation_underflow_total', 'interpolation_recovery_total', 'snapshot_epoch_unknown_total',
  'telemetry_dropped_details_total',
]
export const COUNTER_NAMES = [...W09_COUNTER_NAMES,
  'inputs_started_total', 'inputs_rendered_total', 'inputs_coalesced_total',
  'inputs_canceled_total', 'inputs_unresolved_total', 'inputs_rejected_total',
  'input_time_unknown_total', 'frames_committed_total', 'render_reference_unknown_total',
  'prediction_reference_unknown_total', 'render_path_unknown_total', 'clock_unknown_total',
  'clock_epoch_mismatch_total', 'collector_errors_total', 'telemetry_windows_dropped_total',
  'telemetry_windows_stored_total', 'telemetry_windows_unknown_total', 'telemetry_retries_total',
  'telemetry_rejected_total', 'trace_eligible_total', 'trace_selected_total',
  'trace_suppressed_total', 'trace_dropped_total', 'trace_stored_total',
  'trace_events_dropped_total', 'snapshot_sequence_gaps_total', 'snapshot_world_regression_total',
  'snapshot_duplicate_total', 'clock_reanchors_total', 'prediction_rejected_total',
  'render_commits_skipped_total', 'late_observations_total',
] as const
export type RuntimeCounter = typeof COUNTER_NAMES[number]
export type RuntimeMetric = MetricName | 'collector_work_ms' | 'render_commit_delay_ms'
const owners: readonly Ownership[] = ['own', 'opponent', 'client']

function definition(name: MetricName): HistogramDefinition {
  if (name.endsWith('_cells')) return { name: name as Extract<MetricName, `${string}_cells`>, unit: 'cells', bounds: [0, .01, .05, .1, .25, 1] }
  if (name === 'ws_buffered_bytes') return { name, unit: 'bytes', bounds: [0, 1024, 8192, 65536] }
  return { name: name as Exclude<MetricName, `${string}_cells` | 'ws_buffered_bytes'>, unit: 'milliseconds', bounds: [0, 16.7, 33.4, 50, 66.7, 100, 250, 1000] }
}
export class MetricBook {
  private readonly measures = new Map<Ownership, MovementMetrics>(owners.map(owner => [owner, createMovementMetrics({
    coordinateUnitsPerCell: 40_000n,
    visibleJumpThresholdCells: policy.visibleJumpCells,
    frameBudgetMS: policy.frameBudgetMS,
    detailPolicy: { sampleEvery: 1, maxDetailsPerWindow: 0 },
    maxRetainedSummaries: 0,
    histogramDefinitions: METRIC_NAMES.map(definition),
  })]))
  private custom = new Map<string, Histogram>()
  private counters: Record<string, number> = {}

  observe(ownership: Ownership, observation: MovementObservation): void {
    this.measures.get(ownership)!.observe(observation)
  }
  count(ownership: Ownership, name: RuntimeCounter, amount = 1): void {
    const key = `${ownership}.${name}`
    this.counters[key] = (this.counters[key] ?? 0) + amount
  }
  record(ownership: Ownership, name: RuntimeMetric, value: number): void {
    if (!Number.isFinite(value) || value < 0) { this.count('client', 'collector_errors_total'); return }
    const key = `${ownership}.${name}`
    let histogram = this.custom.get(key)
    if (!histogram) {
      const { bounds, unit } = name === 'collector_work_ms' || name === 'render_commit_delay_ms'
        ? { bounds: [0, .1, .25, .5, 1, 2, 5, 16.7], unit: 'milliseconds' as const } : definition(name)
      histogram = { name, ownership, unit, bounds: [...bounds], bucket_counts: Array(bounds.length + 1).fill(0), count: 0, sum: 0, max: 0 }
      this.custom.set(key, histogram)
    }
    const index = histogram.bounds.findIndex(bound => value <= bound)
    histogram.bucket_counts[index < 0 ? histogram.bounds.length : index]++
    histogram.count++
    histogram.sum += value
    histogram.max = Math.max(histogram.max, value)
  }
  take(): { histograms: Histogram[]; counters: Record<string, number> } {
    const merged = this.custom
    for (const [ownership, metrics] of this.measures) {
      const snapshot = metrics.takeWindow()
      for (const item of snapshot.histograms) {
        const key = `${ownership}.${item.name}`
        const previous = merged.get(key)
        if (previous) {
          previous.bucket_counts = previous.bucket_counts.map((count, index) => count + item.bucketCounts[index]!)
          previous.count += item.count; previous.sum += item.sum; previous.max = Math.max(previous.max, item.max)
        } else merged.set(key, { name: item.name, ownership, unit: item.unit, bounds: [...item.bounds], bucket_counts: [...item.bucketCounts], count: item.count, sum: item.sum, max: item.max })
      }
      for (const item of snapshot.counters) {
        // W09 details are intentionally disabled; our bounded trigger buffer owns them.
        if (item.value && item.name !== 'telemetry_dropped_details_total') this.count(ownership, item.name, item.value)
      }
    }
    const result = { histograms: [...merged.values()], counters: this.counters }
    this.custom = new Map(); this.counters = {}
    return result
  }
}
