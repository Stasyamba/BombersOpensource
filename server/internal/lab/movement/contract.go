// Package movement runs isolated movement experiments using the same movement,
// map-state and WebSocket implementations as the server.
package movement

import (
	"context"
	"encoding/json"
)

// Decimal is the single JSON representation for cursors, coordinates, times,
// counts, and experiment rates. Implementations validate canonical base-10
// syntax before converting it to an internal integer.
type Decimal string

type InputPolicy string

type AcknowledgementEffect string

const (
	InputPolicyReceiveTime    InputPolicy = "receive-time-experiment"
	InputPolicyIntervalCursor InputPolicy = "interval-cursor-experiment"

	AcknowledgementApplied               AcknowledgementEffect = "applied"
	AcknowledgementDuplicateIgnored      AcknowledgementEffect = "duplicate_ignored"
	AcknowledgementStaleEpochIgnored     AcknowledgementEffect = "stale_epoch_ignored"
	AcknowledgementCancelledOnDisconnect AcknowledgementEffect = "cancelled_on_disconnect"
	AcknowledgementWindowExpired         AcknowledgementEffect = "window_expired"
	AcknowledgementCursorConflict        AcknowledgementEffect = "cursor_conflict"
)

type TraceIdentity struct {
	MapID          string `json:"map_id"`
	InputTraceID   string `json:"input_trace_id"`
	NetworkTraceID string `json:"network_trace_id"`
}

type ExperimentVariant struct {
	ID                 string      `json:"id"`
	Label              string      `json:"label"`
	InputPolicy        InputPolicy `json:"input_policy"`
	SimulationHz       Decimal     `json:"simulation_hz"`
	SnapshotHz         Decimal     `json:"snapshot_hz"`
	OpponentBufferUS   Decimal     `json:"opponent_buffer_us"`
	MaxExtrapolationUS Decimal     `json:"max_extrapolation_us"`
}

type WireIdentity struct {
	RunID     string        `json:"run_id"`
	VariantID string        `json:"variant_id"`
	Trace     TraceIdentity `json:"trace"`
}

// InputInterval always has explicit identity, cursor, and duration. InputEpoch
// resets after reconnect; a cursor from an earlier epoch is never replayed.
type InputInterval struct {
	ID         string   `json:"id"`
	InputEpoch string   `json:"input_epoch,omitempty"`
	Cursor     Decimal  `json:"cursor"`
	DurationUS Decimal  `json:"duration_us"`
	Held       []string `json:"held"`
}

type MapConfig struct {
	CoordinateUnitsPerCell Decimal  `json:"coordinate_units_per_cell"`
	OriginCol              Decimal  `json:"origin_col"`
	OriginRow              Decimal  `json:"origin_row"`
	WidthCells             Decimal  `json:"width_cells"`
	HeightCells            Decimal  `json:"height_cells"`
	Passable               []bool   `json:"passable"`
	BlockerIDs             []string `json:"blocker_ids"`
}

type MovementConfig struct {
	SpeedUnitsPerSecond      Decimal `json:"speed_units_per_second"`
	ServerTimeLimitUS        Decimal `json:"server_time_limit_us"`
	MaliciousClientTimestamp Decimal `json:"malicious_client_timestamp_us"`
}

type BaselineConfig struct {
	ScenarioID string          `json:"scenario_id"`
	ActorID    string          `json:"actor_id"`
	InputEpoch string          `json:"input_epoch"`
	Intervals  []InputInterval `json:"intervals"`
}

type DeliveryInstruction struct {
	ID             string  `json:"id"`
	Kind           string  `json:"kind"`
	IntervalID     string  `json:"interval_id,omitempty"`
	BatchID        string  `json:"batch_id,omitempty"`
	LogicalAtMS    Decimal `json:"logical_at_ms,omitempty"`
	ReleaseAfterMS Decimal `json:"release_after_ms"`
	BaseAfterMS    Decimal `json:"base_after_ms,omitempty"`
	JitterMS       Decimal `json:"jitter_ms,omitempty"`
	InputEpoch     string  `json:"input_epoch"`
}

type ConstantRTTConfig struct {
	ScenarioID            string                `json:"scenario_id"`
	ProfileID             string                `json:"profile_id"`
	Label                 string                `json:"label"`
	ActorID               string                `json:"actor_id"`
	InputEpoch            string                `json:"input_epoch"`
	OneWayDelayMS         Decimal               `json:"one_way_delay_ms"`
	RTTToleranceMS        Decimal               `json:"rtt_tolerance_ms"`
	InputEventToleranceMS Decimal               `json:"input_event_tolerance_ms"`
	SettleAfterMS         Decimal               `json:"settle_after_ms"`
	Delivery              []DeliveryInstruction `json:"delivery"`
}

type FaultedConfig struct {
	ScenarioID    string                `json:"scenario_id"`
	ActorID       string                `json:"actor_id"`
	InputEpochs   []string              `json:"input_epochs"`
	SettleAfterMS Decimal               `json:"settle_after_ms"`
	Intervals     []InputInterval       `json:"intervals"`
	Delivery      []DeliveryInstruction `json:"delivery"`
}

type IntervalCursorExperimentPolicy struct {
	SegmentQuantumUS      Decimal `json:"segment_quantum_us"`
	MaxPendingRemainingUS Decimal `json:"max_pending_remaining_us"`
	EmptyHeadPolicy       string  `json:"empty_head_policy"`
	GapPolicy             string  `json:"gap_policy"`
	DuplicatePolicy       string  `json:"duplicate_policy"`
	ConflictPolicy        string  `json:"conflict_policy"`
	DisconnectPolicy      string  `json:"disconnect_policy"`
	HorizonPolicy         string  `json:"horizon_policy"`
}

type TemporalExperimentPolicy struct {
	ID             string                         `json:"id"`
	ServerStepUS   Decimal                        `json:"server_step_us"`
	HorizonUS      Decimal                        `json:"horizon_us"`
	HoldbackUS     Decimal                        `json:"holdback_us"`
	ReceiveApplyAt string                         `json:"receive_apply_at"`
	IntervalCursor IntervalCursorExperimentPolicy `json:"interval_cursor"`
}

// ExperimentInput is the expectation-free JSON document shared by Go and
// TypeScript. It contains only map, policy, trace, and scheduling inputs.
type ExperimentInput struct {
	Version        string                   `json:"version"`
	Identity       TraceIdentity            `json:"identity"`
	Map            MapConfig                `json:"map"`
	Movement       MovementConfig           `json:"movement"`
	Variants       []ExperimentVariant      `json:"variants"`
	Baseline       BaselineConfig           `json:"baseline"`
	ConstantRTT    ConstantRTTConfig        `json:"constant_rtt"`
	Faulted        FaultedConfig            `json:"faulted"`
	TemporalPolicy TemporalExperimentPolicy `json:"temporal_policy"`
}

type Point struct {
	X Decimal `json:"x"`
	Y Decimal `json:"y"`
}

type PathSegment struct {
	FromUS Decimal `json:"from_us"`
	ToUS   Decimal `json:"to_us"`
	From   Point   `json:"from"`
	To     Point   `json:"to"`
}

type MovementState struct {
	Position    Point    `json:"position"`
	Carry       Decimal  `json:"carry"`
	Held        []string `json:"held"`
	EscapeCells []Cell   `json:"escape_cells"`
}

type Cell struct {
	Col Decimal `json:"col"`
	Row Decimal `json:"row"`
}

type OwnState struct {
	ActorID       string        `json:"actor_id"`
	InputEpoch    string        `json:"input_epoch"`
	Cursor        Decimal       `json:"cursor"`
	AtUS          Decimal       `json:"at_us"`
	WorldRevision Decimal       `json:"world_revision"`
	State         MovementState `json:"state"`
}

type OpponentSnapshot struct {
	Sequence Decimal       `json:"sequence"`
	AtUS     Decimal       `json:"at_us"`
	Position Point         `json:"position"`
	Path     []PathSegment `json:"path"`
}

// AuthoritativeSample is actual output produced by the accepted Go movement
// implementation. Expected samples live only in the TypeScript test module.
type AuthoritativeSample struct {
	ScenarioID      string   `json:"scenario_id"`
	ReferenceID     string   `json:"reference_id"`
	AtUS            Decimal  `json:"at_us"`
	Position        Point    `json:"position"`
	InputEpoch      string   `json:"input_epoch"`
	Cursor          Decimal  `json:"cursor"`
	Held            []string `json:"held"`
	Contacts        []string `json:"contacts"`
	DeliveryID      string   `json:"delivery_id,omitempty"`
	ConnectionEpoch string   `json:"connection_epoch,omitempty"`
}

type AuthoritativeTrack struct {
	ScenarioID string                `json:"scenario_id"`
	Samples    []AuthoritativeSample `json:"samples"`
	Contacts   []string              `json:"contacts"`
	Endpoint   Point                 `json:"endpoint"`
}

type AuthoritativeSamples struct {
	Baseline    AuthoritativeTrack `json:"baseline"`
	ConstantRTT AuthoritativeTrack `json:"constant_rtt"`
	Faulted     AuthoritativeTrack `json:"faulted"`
}

// ProcessedCursor identifies the exact interval segment partially or fully
// integrated by candidate B.
type ProcessedCursor struct {
	InputEpoch        string  `json:"input_epoch"`
	Cursor            Decimal `json:"cursor"`
	IntervalID        string  `json:"interval_id"`
	SegmentID         string  `json:"segment_id"`
	AppliedDurationUS Decimal `json:"applied_duration_us"`
	Complete          bool    `json:"complete"`
}

type Acknowledgement struct {
	Policy            InputPolicy           `json:"policy"`
	ScenarioID        string                `json:"scenario_id"`
	DeliveryID        string                `json:"delivery_id"`
	IntervalID        string                `json:"interval_id"`
	InputEpoch        string                `json:"input_epoch"`
	ConnectionEpoch   string                `json:"connection_epoch"`
	Effect            AcknowledgementEffect `json:"effect"`
	Final             bool                  `json:"final"`
	ReceivedAtUS      Decimal               `json:"received_at_us"`
	DecidedAtUS       Decimal               `json:"decided_at_us"`
	ServerStep        Decimal               `json:"server_step,omitempty"`
	AppliedFromUS     Decimal               `json:"applied_from_us,omitempty"`
	AppliedToUS       Decimal               `json:"applied_to_us,omitempty"`
	AppliedDurationUS Decimal               `json:"applied_duration_us"`
	ProcessedSegments []ProcessedCursor     `json:"processed_segments,omitempty"`
}

// MarshalJSON keeps the receive-time wire shape unchanged while making the
// interval-cursor cursor ledger explicit even when no segment was applied.
func (value Acknowledgement) MarshalJSON() ([]byte, error) {
	if value.Policy != InputPolicyIntervalCursor {
		type plain Acknowledgement
		return json.Marshal(plain(value))
	}
	segments := value.ProcessedSegments
	if segments == nil {
		segments = []ProcessedCursor{}
	}
	return json.Marshal(struct {
		Policy            InputPolicy           `json:"policy"`
		ScenarioID        string                `json:"scenario_id"`
		DeliveryID        string                `json:"delivery_id"`
		IntervalID        string                `json:"interval_id"`
		InputEpoch        string                `json:"input_epoch"`
		ConnectionEpoch   string                `json:"connection_epoch"`
		Effect            AcknowledgementEffect `json:"effect"`
		Final             bool                  `json:"final"`
		ReceivedAtUS      Decimal               `json:"received_at_us"`
		DecidedAtUS       Decimal               `json:"decided_at_us"`
		ServerStep        Decimal               `json:"server_step,omitempty"`
		AppliedFromUS     Decimal               `json:"applied_from_us,omitempty"`
		AppliedToUS       Decimal               `json:"applied_to_us,omitempty"`
		AppliedDurationUS Decimal               `json:"applied_duration_us"`
		ProcessedSegments []ProcessedCursor     `json:"processed_segments"`
	}{
		Policy: value.Policy, ScenarioID: value.ScenarioID, DeliveryID: value.DeliveryID,
		IntervalID: value.IntervalID, InputEpoch: value.InputEpoch, ConnectionEpoch: value.ConnectionEpoch,
		Effect: value.Effect, Final: value.Final, ReceivedAtUS: value.ReceivedAtUS, DecidedAtUS: value.DecidedAtUS,
		ServerStep: value.ServerStep, AppliedFromUS: value.AppliedFromUS,
		AppliedToUS: value.AppliedToUS, AppliedDurationUS: value.AppliedDurationUS, ProcessedSegments: segments,
	})
}

type TransportAcknowledgement struct {
	ScenarioID      string                `json:"scenario_id"`
	DeliveryID      string                `json:"delivery_id"`
	IntervalID      string                `json:"interval_id"`
	InputEpoch      string                `json:"input_epoch"`
	ConnectionEpoch string                `json:"connection_epoch"`
	Effect          AcknowledgementEffect `json:"effect"`
	Final           bool                  `json:"final"`
	ReceivedAtUS    Decimal               `json:"received_at_us"`
	DecidedAtUS     Decimal               `json:"decided_at_us"`
}

type DeliveryObserved struct {
	Type            string        `json:"type"`
	ActorID         string        `json:"actor_id"`
	RunID           string        `json:"run_id"`
	VariantID       string        `json:"variant_id"`
	Trace           TraceIdentity `json:"trace"`
	ScenarioID      string        `json:"scenario_id"`
	DeliveryID      string        `json:"delivery_id"`
	InputEpoch      string        `json:"input_epoch"`
	Cursor          Decimal       `json:"cursor"`
	ConnectionEpoch string        `json:"connection_epoch"`
	ReceivedAtUS    Decimal       `json:"received_at_us"`
}

type BarrierObserved struct {
	Type               string        `json:"type"`
	ActorID            string        `json:"actor_id"`
	RunID              string        `json:"run_id"`
	VariantID          string        `json:"variant_id"`
	Trace              TraceIdentity `json:"trace"`
	BarrierID          string        `json:"barrier_id"`
	ConnectionEpoch    string        `json:"connection_epoch"`
	ObservedAtUS       Decimal       `json:"observed_at_us"`
	ObservedCloseEpoch string        `json:"observed_close_epoch,omitempty"`
}

type LogicalReference struct {
	ProfileID   string  `json:"profile_id"`
	ReferenceID string  `json:"reference_id"`
	DeliveryID  string  `json:"delivery_id"`
	IntervalID  string  `json:"interval_id"`
	InputEpoch  string  `json:"input_epoch"`
	Cursor      Decimal `json:"cursor"`
	AtUS        Decimal `json:"at_us"`
}

type ScenarioBudget struct {
	ScenarioID      string  `json:"scenario_id"`
	StartedAtUS     Decimal `json:"started_at_us"`
	EndedAtUS       Decimal `json:"ended_at_us"`
	ServerElapsedUS Decimal `json:"server_elapsed_us"`
	AppliedInputUS  Decimal `json:"applied_input_us"`
}

type ServerConnectionObservation struct {
	ActorID         string  `json:"actor_id"`
	ConnectionEpoch string  `json:"connection_epoch"`
	Kind            string  `json:"kind"`
	AtUS            Decimal `json:"at_us"`
}

// ExperimentReceipt contains server observations only. Browser performance,
// socket, handler, rAF, and rendering evidence are added by the test harness.
type ExperimentReceipt struct {
	WireIdentity
	Variant              ExperimentVariant             `json:"variant"`
	Connections          Decimal                       `json:"connections"`
	Snapshots            Decimal                       `json:"snapshots"`
	ServerElapsedUS      Decimal                       `json:"server_elapsed_us"`
	AppliedInputUS       Decimal                       `json:"applied_input_us"`
	FinalizedAtUS        Decimal                       `json:"finalized_at_us"`
	AuthoritativeSamples AuthoritativeSamples          `json:"authoritative_samples"`
	ScenarioBudgets      []ScenarioBudget              `json:"scenario_budgets"`
	Acknowledgements     []Acknowledgement             `json:"acknowledgements"`
	ReceivedDeliveryIDs  []string                      `json:"received_delivery_ids"`
	ProcessedDeliveryIDs []string                      `json:"processed_delivery_ids"`
	ServerConnections    []ServerConnectionObservation `json:"server_connections"`
}

// ExperimentConfig points only to the expectation-free JSON input. It cannot
// expose movement-lab.trace.ts or any expected sample to the implementation.
type ExperimentConfig struct {
	Address   string         `json:"address"`
	Endpoint  string         `json:"endpoint"`
	InputPath string         `json:"input_path"`
	Clock     MonotonicClock `json:"-"`
}

// MonotonicClock supplies elapsed server time to the isolated experiment.
// Production uses a real monotonic source; contract tests supply controlled
// time. Client timestamps never implement this interface.
type MonotonicClock interface {
	NowUS() int64
}

func ServeExperiment(ctx context.Context, config ExperimentConfig) error {
	return serveExperiment(ctx, config)
}
