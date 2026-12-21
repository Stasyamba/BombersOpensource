/** All Go/TypeScript JSON integers use canonical base-10 strings. */
export type DecimalString = string
export type Direction = 'up' | 'down' | 'left' | 'right'
export type InputPolicy = 'receive-time-experiment' | 'interval-cursor-experiment'
export type ScenarioID = 'baseline' | 'constant-rtt' | 'faulted'

export type TraceIdentity = {
  map_id: string
  input_trace_id: string
  network_trace_id: string
}

export type ExperimentVariant = {
  id: string
  label: string
  input_policy: InputPolicy
  simulation_hz: DecimalString
  snapshot_hz: DecimalString
  opponent_buffer_us: DecimalString
  max_extrapolation_us: DecimalString
}

export type WireInterval = {
  id: string
  input_epoch?: string
  cursor: DecimalString
  duration_us: DecimalString
  held: readonly Direction[]
}

export type DeliveryKind = 'constant-rtt' | 'delay' | 'batch' | 'jitter' | 'repeat' | 'drop' | 'disconnect' | 'reconnect' | 'late' | 'normal'
export type DeliveryInstruction = {
  id: string
  kind: DeliveryKind
  release_after_ms: DecimalString
  input_epoch: string
  interval_id?: string
  batch_id?: string
  logical_at_ms?: DecimalString
  base_after_ms?: DecimalString
  jitter_ms?: DecimalString
}

export type ExperimentInput = {
  version: string
  identity: TraceIdentity
  map: {
    coordinate_units_per_cell: DecimalString
    origin_col: DecimalString
    origin_row: DecimalString
    width_cells: DecimalString
    height_cells: DecimalString
    passable: readonly boolean[]
    blocker_ids: readonly string[]
  }
  movement: {
    speed_units_per_second: DecimalString
    server_time_limit_us: DecimalString
    malicious_client_timestamp_us: DecimalString
  }
  temporal_policy: {
    id: string
    server_step_us: DecimalString
    horizon_us: DecimalString
    holdback_us: DecimalString
    receive_apply_at: 'next-full-server-step'
    interval_cursor: {
      segment_quantum_us: DecimalString
      max_pending_remaining_us: DecimalString
      empty_head_policy: 'discard-step-budget-no-inferred-held'
      gap_policy: 'wait-without-banking'
      duplicate_policy: 'idempotent-exact-no-requeue'
      conflict_policy: 'same-cursor-content-conflict'
      disconnect_policy: 'cancel-observed-old-epoch-and-clear-held'
      horizon_policy: 'finalize-at-explicit-horizon'
    }
  }
  variants: readonly ExperimentVariant[]
  baseline: {
    scenario_id: 'baseline'
    actor_id: string
    input_epoch: string
    intervals: readonly WireInterval[]
  }
  constant_rtt: {
    scenario_id: 'constant-rtt'
    profile_id: string
    label: string
    actor_id: string
    input_epoch: string
    one_way_delay_ms: DecimalString
    rtt_tolerance_ms: DecimalString
    input_event_tolerance_ms: DecimalString
    settle_after_ms: DecimalString
    delivery: readonly DeliveryInstruction[]
  }
  faulted: {
    scenario_id: 'faulted'
    actor_id: string
    input_epochs: readonly string[]
    settle_after_ms: DecimalString
    intervals: readonly WireInterval[]
    delivery: readonly DeliveryInstruction[]
  }
}

export type WireIdentity = {
  run_id: string
  variant_id: string
  trace: TraceIdentity
}

export type WirePoint = { x: DecimalString; y: DecimalString }
export type WirePathSegment = {
  from_us: DecimalString
  to_us: DecimalString
  from: WirePoint
  to: WirePoint
}
export type WireMovementState = {
  position: WirePoint
  carry: DecimalString
  held: readonly Direction[]
  escape_cells: readonly { col: DecimalString; row: DecimalString }[]
}
export type WireOwnState = {
  actor_id: string
  input_epoch: string
  cursor: DecimalString
  at_us: DecimalString
  world_revision: DecimalString
  state: WireMovementState
}
export type WireOpponentSnapshot = {
  sequence: DecimalString
  at_us: DecimalString
  position: WirePoint
  path: readonly WirePathSegment[]
}

export type AuthoritativeSample = {
  scenario_id: ScenarioID
  reference_id: string
  at_us: DecimalString
  position: WirePoint
  input_epoch: string
  cursor: DecimalString
  held: readonly Direction[]
  contacts: readonly string[]
  delivery_id?: string
  connection_epoch?: string
}

export type AuthoritativeTrack = {
  scenario_id: ScenarioID
  samples: readonly AuthoritativeSample[]
  contacts: readonly string[]
  endpoint: WirePoint
}

export type ReceiveTimeAcknowledgement = {
  policy: 'receive-time-experiment'
  scenario_id: 'constant-rtt' | 'faulted'
  delivery_id: string
  interval_id: string
  input_epoch: string
  connection_epoch: string
  effect: 'applied' | 'duplicate_ignored' | 'stale_epoch_ignored' | 'cancelled_on_disconnect' | 'window_expired' | 'cursor_conflict'
  final: true
  received_at_us: DecimalString
  decided_at_us: DecimalString
  server_step: DecimalString
  applied_from_us: DecimalString
  applied_to_us: DecimalString
  applied_duration_us: DecimalString
}

export type ProcessedCursor = {
  input_epoch: string
  cursor: DecimalString
  interval_id: string
  segment_id: string
  applied_duration_us: DecimalString
  complete: boolean
}

export type IntervalCursorAcknowledgement = {
  policy: 'interval-cursor-experiment'
  scenario_id: 'constant-rtt' | 'faulted'
  delivery_id: string
  interval_id: string
  input_epoch: string
  connection_epoch: string
  effect: 'applied' | 'duplicate_ignored' | 'stale_epoch_ignored' | 'cancelled_on_disconnect' | 'window_expired' | 'cursor_conflict'
  final: true
  received_at_us: DecimalString
  decided_at_us: DecimalString
  processed_segments: readonly ProcessedCursor[]
  applied_duration_us: DecimalString
}

export type Acknowledgement = ReceiveTimeAcknowledgement | IntervalCursorAcknowledgement

export type TransportAcknowledgement = {
  scenario_id: 'constant-rtt' | 'faulted'
  delivery_id: string
  interval_id: string
  input_epoch: string
  connection_epoch: string
  effect: Acknowledgement['effect']
  final: true
  received_at_us: DecimalString
  decided_at_us: DecimalString
}

export type ScenarioBudget = {
  scenario_id: 'constant-rtt' | 'faulted'
  started_at_us: DecimalString
  ended_at_us: DecimalString
  server_elapsed_us: DecimalString
  applied_input_us: DecimalString
}

export type ExperimentReceipt = WireIdentity & {
  variant: ExperimentVariant
  connections: DecimalString
  snapshots: DecimalString
  server_elapsed_us: DecimalString
  applied_input_us: DecimalString
  finalized_at_us: DecimalString
  authoritative_samples: {
    baseline: AuthoritativeTrack
    constant_rtt: AuthoritativeTrack
    faulted: AuthoritativeTrack
  }
  scenario_budgets: readonly ScenarioBudget[]
  acknowledgements: readonly Acknowledgement[]
  received_delivery_ids: readonly string[]
  processed_delivery_ids: readonly string[]
  server_connections: readonly {
    actor_id: string
    connection_epoch: string
    kind: 'open' | 'close'
    at_us: DecimalString
  }[]
}

export type LabJoin = WireIdentity & {
  type: 'lab.join'
  actor_id: string
  client_connection_id: string
}

export type LabStart = WireIdentity & {
  type: 'lab.run.start'
  actor_id: string
}

export type LabScenarioStart = WireIdentity & {
  type: 'lab.scenario.start'
  actor_id: string
  scenario_id: 'constant-rtt' | 'faulted'
  profile_id?: string
}

export type LabIntervalMessage = WireIdentity & {
  type: 'lab.input.interval'
  actor_id: string
  scenario_id: 'constant-rtt' | 'faulted'
  delivery_id: string
  input_epoch: string
  interval: WireInterval
  client_timestamp_us: DecimalString
}

export type LabInitMessage = {
  type: 'lab.init'
  actor_id: string
  run_id: string
  variant_id: string
  trace: TraceIdentity
  scenario_id: 'constant-rtt' | 'faulted'
  connection_epoch: string
  grid: {
    origin: { col: DecimalString; row: DecimalString }
    width_cells: DecimalString
    height_cells: DecimalString
    passable: readonly boolean[]
  }
  own: WireOwnState
}

export type LabSnapshotMessage = {
  type: 'lab.snapshot'
  actor_id: string
  run_id: string
  variant_id: string
  trace: TraceIdentity
  scenario_id: 'constant-rtt' | 'faulted'
  connection_epoch: string
  revision: DecimalString
  own: WireOwnState
  opponent: WireOpponentSnapshot
  logical_reference?: {
    profile_id: string
    reference_id: string
    delivery_id: string
    interval_id: string
    input_epoch: string
    cursor: DecimalString
    at_us: DecimalString
  }
}

export type LabAckMessage = {
  type: 'lab.ack'
  actor_id: string
  run_id: string
  variant_id: string
  trace: TraceIdentity
  connection_epoch: string
  acknowledgement: TransportAcknowledgement
}

export type LabDeliveryObservedMessage = WireIdentity & {
  type: 'lab.delivery.observed'
  actor_id: string
  scenario_id: 'constant-rtt' | 'faulted'
  delivery_id: string
  input_epoch: string
  cursor: DecimalString
  connection_epoch: string
  received_at_us: DecimalString
}

export type LabReceiptMessage = { type: 'lab.receipt'; receipt: ExperimentReceipt }
export type ServerMessage = LabInitMessage | LabSnapshotMessage | LabAckMessage | LabDeliveryObservedMessage | LabReceiptMessage

export type BrowserConnectionEvent = {
  kind: 'open' | 'close'
  client_connection_id: string
  server_epoch?: string
  at_ms: number
}

export type BrowserDeliveryObservation = {
  scenario_id: 'constant-rtt' | 'faulted'
  delivery_id: string
  kind: DeliveryKind
  interval_id?: string
  input_epoch: string
  input_event_id?: string
  scheduled_after_ms: number
  queued_at_ms: number
  requested_at_ms: number
  sent_at_ms?: number
  socket_epoch?: string
  dropped: boolean
}

export type BrowserMessageObservation = {
  type: ServerMessage['type']
  connection_epoch?: string
  run_id?: string
  variant_id?: string
  trace?: TraceIdentity
  actor_id?: string
  scenario_id?: 'constant-rtt' | 'faulted'
  delivery_id?: string
  interval_id?: string
  input_epoch?: string
  cursor?: DecimalString
  server_received_at_us?: DecimalString
  acknowledgement?: TransportAcknowledgement
  logical_reference?: NonNullable<LabSnapshotMessage['logical_reference']>
  snapshot?: {
    own: WireOwnState
    opponent: WireOpponentSnapshot
  }
  received_at_ms: number
  handled_at_ms: number
}

export type WireLocalInput = {
  cursor: DecimalString
  at_us: DecimalString
  direction: Direction
  pressed: boolean
}

export type InputReactionObservation = {
  source: { kind: 'initial' } | { kind: 'render'; update_id: string }
  from_at_us: DecimalString
  target_at_us: DecimalString
  before: WireMovementState
  actions: readonly WireLocalInput[]
  after: WireMovementState
  render_update_id: string
}

export type BrowserInputObservation = {
  run_id: string
  input_event_id: string
  scenario_id: 'constant-rtt'
  profile_id: string
  reference_id: string
  delivery_id: string
  interval_id: string
  input_epoch: string
  cursor: DecimalString
  logical_at_ms: DecimalString
  input_at_ms: number
  handler_started_ms: number
  raf_frame_timestamp_ms: number
  animation_timeline_ms: number
  raf_callback_started_ms: number
  first_raf_handoff_ms: number
  rendered_position: WirePoint
  reaction: InputReactionObservation
}

export type BrowserRenderObservation = {
  update_id: string
  kind: 'own' | 'opponent'
  mode: 'prediction' | 'reconcile' | 'correction' | 'interpolate' | 'extrapolate' | 'hold' | 'recovery'
  rendered_at_ms: number
  raf_frame_timestamp_ms: number
  animation_timeline_ms: number
  raf_callback_started_ms: number
  from: WirePoint
  to: WirePoint
}

export type TurnComparisonObservation = {
  run_id: string
  scenario_id: 'constant-rtt'
  profile_id: string
  reference_id: string
  input_event_id: string
  delivery_id: string
  interval_id: string
  input_epoch: string
  cursor: DecimalString
  local_prediction_cursor: DecimalString
  input_logical_at_us: DecimalString
  predicted_reference: { at_us: DecimalString; cursor: DecimalString }
  authoritative_reference: { at_us: DecimalString; cursor: DecimalString }
  raw_error: WirePoint
  correction_cells: number
  requested_at_ms: number
  sent_at_ms: number
  ack_received_at_ms: number
  ack_handled_at_ms: number
  rtt_ms: number
  rebase: {
    target_at_us: DecimalString
    before: WireMovementState
    authoritative: WireMovementState
    authoritative_world_revision: DecimalString
    after: WireMovementState
    replay: {
      from_us: DecimalString
      to_us: DecimalString
      input_cursors: readonly DecimalString[]
      inputs: readonly WireLocalInput[]
    }
    render_update_id: string
  }
}

export type BrowserEvidence = {
  connections: readonly BrowserConnectionEvent[]
  deliveries: readonly BrowserDeliveryObservation[]
  messages: readonly BrowserMessageObservation[]
  inputs: readonly BrowserInputObservation[]
  renders: readonly BrowserRenderObservation[]
  turn_comparisons: readonly TurnComparisonObservation[]
  scene?: {
    source_module: '/src/lab/movement/scene.ts'
    create_called: true
    mounted: true
    actor_role: 'controller' | 'observer'
    frames: readonly {
      update_id: string
      actor_role: 'controller' | 'observer'
      own_predicted: WirePoint
      opponent_interpolated: WirePoint
      rendered_own: WirePoint
      rendered_opponent: WirePoint
    }[]
  }
}

export type MovementMetricsSnapshot = {
  histograms: readonly { name: string; unit: string; count: number; sum: number; max: number }[]
  counters: readonly { name: string; value: number }[]
  classifications: readonly unknown[]
  incidents: readonly unknown[]
  renderCorrections: readonly unknown[]
}

export type ClientEvidence = {
  actor_id: string
  browser: BrowserEvidence
  metrics: MovementMetricsSnapshot
}

export type ClientResult = {
  server?: ExperimentReceipt
  client: ClientEvidence
}

export type RunEvidence = {
  server: ExperimentReceipt
  clients: readonly ClientEvidence[]
}
