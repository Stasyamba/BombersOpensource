/** Shared HTTP/archive contract. All times are milliseconds unless named otherwise. */
export const SCHEMA_ID = 'bombers.smoothness.v1' as const
export const POLICY_ID = 'smoothness-candidate-v1' as const
export const CLIENT_VERSION = import.meta.env.VITE_BUILD_VERSION || 'development'

export const QUALITY_REASONS = ['frame_gap', 'visible_jump', 'render_hold', 'input_late', 'stale_world', 'path_violation'] as const
export type QualityReason = typeof QUALITY_REASONS[number]
export type Ownership = 'own' | 'opponent' | 'client'
export type Histogram = {
  name: string
  ownership: Ownership
  unit: 'cells' | 'milliseconds' | 'bytes'
  bounds: number[]
  bucket_counts: number[]
  count: number
  sum: number
  max: number
}
export type QualityTotals = {
  good_ms: number
  bad_ms: number
  unknown_ms: number
  eligible_ms: number
  hidden_ms: number
  reason_counts: Record<QualityReason, number>
}
export type AggregateWindow = {
  schema_id: typeof SCHEMA_ID
  policy_id: typeof POLICY_ID
  client_run_id: string
  batch_seq: number
  match_id: string
  server_epoch_id: string
  observed_start_ms: number
  observed_end_ms: number
  labels: {
    client_version: string
    server_version: string
    device_class: 'desktop' | 'touch' | 'unknown'
    input_kind: 'keyboard' | 'touch' | 'pointer' | 'mixed' | 'none'
    network_class: 'unknown' | 'local' | 'normal' | 'slow'
    frame_mode: '60'
    role: 'player' | 'spectator'
  }
  aggregate: {
    quality_start_ms: number
    quality_end_ms: number
    quality: QualityTotals
    histograms: Histogram[]
    counters: Record<string, number>
    own_movement_ms: number
    opponent_movement_ms: number
  }
}
export type TelemetryConfig = {
  enabled: boolean
  schema_id: typeof SCHEMA_ID
  policy_id: typeof POLICY_ID
  server_version: string
  server_epoch_id: string
  server_now_ms: number
  aggregate_interval_ms: number
  max_aggregate_bytes: number
  max_trace_bytes: number
  max_trace_decoded_bytes: number
  trace_interval_ms: number
}
export type Receipt = { state: 'queued' | 'stored' | 'duplicate' | 'suppressed' | 'unknown'; receipt_id?: string; retry_after_ms?: number }
export type TraceEncoding = 'gzip' | 'identity'
export type TraceCapability = { capability: string; expires_in_ms: number; max_bytes: number }
export type TraceEvent = { at_ms: number; kind: 'snapshot' | 'input' | 'render' | 'incident' | 'lifecycle' | 'checkpoint'; data: unknown }
export type IncidentTrace = {
  schema_id: typeof SCHEMA_ID
  policy_id: typeof POLICY_ID
  client_run_id: string
  batch_seq: number
  match_id: string
  server_epoch_id: string
  client_version: string
  server_version: string
  incident: { at_ms: number; reasons: string[] }
  start_ms: number
  end_ms: number
  dropped_events: number
  replayable: boolean
  partial: boolean
  events: TraceEvent[]
}
