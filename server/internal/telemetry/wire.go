package telemetry

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
)

const (
	SchemaID = "bombers.smoothness.v1"
	PolicyID = "smoothness-candidate-v1"
)

var ErrInvalidWire = errors.New("telemetry wire payload is invalid")

var qualityReasons = map[string]struct{}{
	"frame_gap": {}, "visible_jump": {}, "render_hold": {}, "input_late": {}, "stale_world": {}, "path_violation": {},
}
var incidentReasons = map[string]struct{}{
	"frame_gap": {}, "visible_jump": {}, "render_hold": {}, "input_late": {}, "stale_world": {}, "path_violation": {}, "prediction_error": {}, "manual": {},
}

type AggregateWindow struct {
	SchemaID        string    `json:"schema_id"`
	PolicyID        string    `json:"policy_id"`
	ClientRunID     string    `json:"client_run_id"`
	BatchSeq        uint64    `json:"batch_seq"`
	MatchID         string    `json:"match_id"`
	ServerEpochID   string    `json:"server_epoch_id"`
	ObservedStartMS float64   `json:"observed_start_ms"`
	ObservedEndMS   float64   `json:"observed_end_ms"`
	Labels          Labels    `json:"labels"`
	Aggregate       Aggregate `json:"aggregate"`
}

type Labels struct {
	ClientVersion string `json:"client_version"`
	ServerVersion string `json:"server_version"`
	DeviceClass   string `json:"device_class"`
	InputKind     string `json:"input_kind"`
	NetworkClass  string `json:"network_class"`
	FrameMode     string `json:"frame_mode"`
	Role          string `json:"role"`
}

type Aggregate struct {
	QualityStartMS     float64           `json:"quality_start_ms"`
	QualityEndMS       float64           `json:"quality_end_ms"`
	Quality            QualityTotals     `json:"quality"`
	Histograms         []Histogram       `json:"histograms"`
	Counters           map[string]uint64 `json:"counters"`
	OwnMovementMS      float64           `json:"own_movement_ms"`
	OpponentMovementMS float64           `json:"opponent_movement_ms"`
}

type QualityTotals struct {
	GoodMS       float64           `json:"good_ms"`
	BadMS        float64           `json:"bad_ms"`
	UnknownMS    float64           `json:"unknown_ms"`
	EligibleMS   float64           `json:"eligible_ms"`
	HiddenMS     float64           `json:"hidden_ms"`
	ReasonCounts map[string]uint64 `json:"reason_counts"`
}

type Histogram struct {
	Name         string    `json:"name"`
	Ownership    string    `json:"ownership"`
	Unit         string    `json:"unit"`
	Bounds       []float64 `json:"bounds"`
	BucketCounts []uint64  `json:"bucket_counts"`
	Count        uint64    `json:"count"`
	Sum          float64   `json:"sum"`
	Max          float64   `json:"max"`
}

type IncidentTrace struct {
	SchemaID      string       `json:"schema_id"`
	PolicyID      string       `json:"policy_id"`
	ClientRunID   string       `json:"client_run_id"`
	BatchSeq      uint64       `json:"batch_seq"`
	MatchID       string       `json:"match_id"`
	ServerEpochID string       `json:"server_epoch_id"`
	ClientVersion string       `json:"client_version"`
	ServerVersion string       `json:"server_version"`
	Incident      Incident     `json:"incident"`
	StartMS       float64      `json:"start_ms"`
	EndMS         float64      `json:"end_ms"`
	DroppedEvents uint64       `json:"dropped_events"`
	Replayable    bool         `json:"replayable"`
	Partial       bool         `json:"partial"`
	Events        []TraceEvent `json:"events"`
}

type Incident struct {
	AtMS    float64  `json:"at_ms"`
	Reasons []string `json:"reasons"`
}

type TraceEvent struct {
	AtMS float64         `json:"at_ms"`
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}

type ValidationConfig struct {
	CounterNames   map[string]struct{}
	HistogramNames map[string]struct{}
}

func DecodeAggregate(body []byte, config ValidationConfig) (AggregateWindow, error) {
	var window AggregateWindow
	if err := decodeExact(body, &window); err != nil {
		return AggregateWindow{}, err
	}
	if err := ValidateAggregate(window, config); err != nil {
		return AggregateWindow{}, err
	}
	return window, nil
}

func ValidateAggregate(window AggregateWindow, config ValidationConfig) error {
	if window.SchemaID != SchemaID || window.PolicyID != PolicyID || !validPart(window.ClientRunID) || !validPart(window.ServerEpochID) || !finiteNonnegative(window.ObservedStartMS) || !finiteNonnegative(window.ObservedEndMS) || window.ObservedEndMS <= window.ObservedStartMS || !validLabels(window.Labels) {
		return ErrInvalidWire
	}
	a := window.Aggregate
	if !finiteNonnegative(a.QualityStartMS) || !finiteNonnegative(a.QualityEndMS) || a.QualityStartMS < window.ObservedStartMS-1_000 || a.QualityEndMS > window.ObservedEndMS || a.QualityEndMS < a.QualityStartMS || !finiteNonnegative(a.OwnMovementMS) || !finiteNonnegative(a.OpponentMovementMS) {
		return ErrInvalidWire
	}
	q := a.Quality
	if !finiteNonnegative(q.GoodMS) || !finiteNonnegative(q.BadMS) || !finiteNonnegative(q.UnknownMS) || !finiteNonnegative(q.EligibleMS) || !finiteNonnegative(q.HiddenMS) || !near(q.GoodMS+q.BadMS+q.UnknownMS, q.EligibleMS) || q.EligibleMS+q.HiddenMS > a.QualityEndMS-a.QualityStartMS+1e-6 || !validReasons(q.ReasonCounts) {
		return ErrInvalidWire
	}
	for name := range a.Counters {
		if _, allowed := config.CounterNames[name]; !allowed {
			return ErrInvalidWire
		}
	}
	for _, histogram := range a.Histograms {
		if _, allowed := config.HistogramNames[histogram.Ownership+"."+histogram.Name]; !allowed || !validHistogram(histogram) {
			return ErrInvalidWire
		}
	}
	return nil
}

func DecodeTrace(body []byte, encoding string, maxDecoded int) (IncidentTrace, []byte, error) {
	decoded, err := decodePayload(body, encoding, maxDecoded)
	if err != nil {
		return IncidentTrace{}, nil, err
	}
	var trace IncidentTrace
	if err := decodeExact(decoded, &trace); err != nil {
		return IncidentTrace{}, nil, err
	}
	if err := ValidateTrace(trace); err != nil {
		return IncidentTrace{}, nil, err
	}
	return trace, decoded, nil
}

func ValidateTrace(trace IncidentTrace) error {
	if trace.SchemaID != SchemaID || trace.PolicyID != PolicyID || !validPart(trace.ClientRunID) || !validPart(trace.ServerEpochID) || !finiteNonnegative(trace.StartMS) || !finiteNonnegative(trace.EndMS) || trace.EndMS < trace.StartMS || !finiteNonnegative(trace.Incident.AtMS) || trace.Incident.AtMS < trace.StartMS || trace.Incident.AtMS > trace.EndMS || len(trace.Events) > 4096 || len(trace.Incident.Reasons) == 0 || len(trace.Incident.Reasons) > len(incidentReasons) {
		return ErrInvalidWire
	}
	for _, reason := range trace.Incident.Reasons {
		if _, allowed := incidentReasons[reason]; !allowed {
			return ErrInvalidWire
		}
	}
	previous := trace.StartMS
	for _, event := range trace.Events {
		if !finiteNonnegative(event.AtMS) || event.AtMS < previous || event.AtMS > trace.EndMS || !validTraceKind(event.Kind) || len(event.Data) == 0 || len(event.Data) > maxTraceEventData(event.Kind) || !json.Valid(event.Data) {
			return ErrInvalidWire
		}
		previous = event.AtMS
	}
	return nil
}

func decodeExact(body []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidWire, err)
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return ErrInvalidWire
	}
	return nil
}

func decodePayload(body []byte, encoding string, maximum int) ([]byte, error) {
	if maximum < 1 || (encoding != "identity" && encoding != "gzip") {
		return nil, ErrInvalidWire
	}
	if encoding == "identity" {
		if len(body) > maximum {
			return nil, ErrInvalidWire
		}
		return append([]byte(nil), body...), nil
	}
	reader, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, ErrInvalidWire
	}
	defer func() { _ = reader.Close() }()
	decoded, err := io.ReadAll(io.LimitReader(reader, int64(maximum)+1))
	if err != nil || len(decoded) > maximum {
		return nil, ErrInvalidWire
	}
	return decoded, nil
}

func validLabels(labels Labels) bool {
	return limited(labels.ClientVersion, 96) && limited(labels.ServerVersion, 96) && oneOf(labels.DeviceClass, "desktop", "touch", "unknown") && oneOf(labels.InputKind, "keyboard", "pointer", "touch", "mixed", "none") && oneOf(labels.NetworkClass, "unknown", "local", "normal", "slow") && labels.FrameMode == "60" && oneOf(labels.Role, "player", "spectator")
}

func finiteNonnegative(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0
}
func near(left, right float64) bool { return math.Abs(left-right) <= 1e-6 }

func validReasons(values map[string]uint64) bool {
	if len(values) != len(qualityReasons) {
		return false
	}
	for reason := range qualityReasons {
		if _, present := values[reason]; !present {
			return false
		}
	}
	return true
}

func validHistogram(value Histogram) bool {
	if !oneOf(value.Ownership, "own", "opponent", "client") || !oneOf(value.Unit, "cells", "milliseconds", "bytes") || len(value.BucketCounts) != len(value.Bounds)+1 || math.IsNaN(value.Sum) || math.IsNaN(value.Max) || math.IsInf(value.Sum, 0) || math.IsInf(value.Max, 0) || value.Sum < 0 || value.Max < 0 {
		return false
	}
	var total uint64
	for index, bound := range value.Bounds {
		if math.IsNaN(bound) || math.IsInf(bound, 0) || bound < 0 || index > 0 && bound <= value.Bounds[index-1] {
			return false
		}
	}
	for _, count := range value.BucketCounts {
		total += count
	}
	return total == value.Count
}

func validTraceKind(kind string) bool {
	return oneOf(kind, "snapshot", "input", "render", "incident", "lifecycle", "checkpoint")
}
func maxTraceEventData(kind string) int {
	if kind == "checkpoint" {
		return 128 << 10
	}
	return 16 << 10
}
func oneOf(value string, values ...string) bool {
	for _, candidate := range values {
		if value == candidate {
			return true
		}
	}
	return false
}
func limited(value string, maximum int) bool { return len(value) > 0 && len(value) <= maximum }

func SortedReasons() []string {
	values := make([]string, 0, len(qualityReasons))
	for value := range qualityReasons {
		values = append(values, value)
	}
	sort.Strings(values)
	return values
}
