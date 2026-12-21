package main

import (
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	telemetryarchive "github.com/Stasyamba/BombersOpensource/server/internal/telemetry"
	"github.com/Stasyamba/BombersOpensource/server/internal/transport"
	"github.com/google/uuid"
)

type telemetryRuntime struct {
	telemetryReceiver       *telemetryarchive.Receiver
	telemetryArchive        *telemetryarchive.Archive
	telemetryReporter       *telemetryarchive.ServerTimingReporter
	telemetryClock          telemetryarchive.Clock
	telemetryProcessMetrics *telemetryarchive.ActorMetrics
}

func (a *telemetryRuntime) close() {
	if a.telemetryArchive != nil {
		if a.telemetryReporter != nil {
			a.telemetryReporter.Close()
		}
		_ = a.telemetryArchive.Close()
	}
}

// TelemetryOptions contains candidate defaults for the local diagnostic
// archive. Empty Directory keeps telemetry disabled without changing gameplay.
type TelemetryOptions struct {
	Directory        string
	DiagnosticsToken string
	ServerVersion    string
}

func newTelemetryClock() telemetryarchive.Clock {
	return telemetryarchive.Clock{Origin: time.Now(), Epoch: uuid.NewString()}
}

func (a *telemetryRuntime) enable(
	options TelemetryOptions, authorize app.TelemetryAuthorizer, quickBotShortfalls func() uint64,
) error {
	if options.Directory == "" {
		return nil
	}
	clock := newTelemetryClock()
	archive, err := telemetryarchive.Open(telemetryarchive.Config{
		Root: options.Directory, QueueCapacity: 128, MaxAggregateBytes: 8 << 10, MaxTraceBytes: 64 << 10,
		AggregateQuotaBytes: 64 << 20, TraceQuotaBytes: 64 << 20,
		AggregateRetention: 30 * 24 * time.Hour, TraceRetention: 7 * 24 * time.Hour,
	})
	if err != nil {
		return err
	}
	counterNames, histogramNames := telemetryWhitelist()
	receiver, err := telemetryarchive.NewHTTP(telemetryarchive.HTTPConfig{
		Archive:          archive,
		AggregateLimiter: telemetryarchive.NewLimiter(telemetryarchive.LimitConfig{ClientBytesSecond: 16 << 10, GlobalBytesSecond: 1 << 20, BurstBytes: 32 << 10, MaxClients: 2048}),
		TraceLimiter:     telemetryarchive.NewLimiter(telemetryarchive.LimitConfig{ClientBytesSecond: 2 << 10, GlobalBytesSecond: 128 << 10, BurstBytes: 64 << 10, MaxClients: 2048}),
		Authorize:        transport.NewTelemetryAuthorizer(authorize),
		ServerConfig: func() telemetryarchive.ServerConfig {
			return telemetryarchive.ServerConfig{Enabled: true, SchemaID: telemetryarchive.SchemaID, PolicyID: telemetryarchive.PolicyID, ServerVersion: options.ServerVersion, ServerEpochID: clock.Epoch, ServerNowMS: clock.NowMS(), AggregateIntervalMS: 10_000, MaxAggregateBytes: 8 << 10, MaxTraceBytes: 64 << 10, MaxTraceDecodedBytes: 256 << 10, TraceIntervalMS: 60_000}
		},
		Validation:    telemetryarchive.ValidationConfig{CounterNames: counterNames, HistogramNames: histogramNames},
		CapabilityTTL: time.Minute, MaxCapabilities: 2048, MaxCapabilityRequest: 2048,
		ActorMetrics: a.telemetryActorMetrics, QuickBotShortfalls: quickBotShortfalls,
		ServerTimingStats: func() telemetryarchive.ServerTimingSnapshot {
			if a.telemetryReporter == nil {
				return telemetryarchive.ServerTimingSnapshot{}
			}
			return a.telemetryReporter.Snapshot()
		},
	})
	if err != nil {
		_ = archive.Close()
		return err
	}
	reporter, err := telemetryarchive.NewServerTimingReporter(telemetryarchive.ServerTimingConfig{Archive: archive, Metrics: a.telemetryProcessMetrics, EpochID: clock.Epoch, ServerVersion: options.ServerVersion, NowMS: clock.NowMS, Interval: 10 * time.Second})
	if err != nil {
		_ = archive.Close()
		return err
	}
	a.telemetryReceiver, a.telemetryArchive, a.telemetryReporter = receiver, archive, reporter
	a.telemetryClock = clock
	return nil
}

func (a *telemetryRuntime) telemetryActorMetrics() []telemetryarchive.ActorSnapshot {
	if a.telemetryProcessMetrics == nil {
		return nil
	}
	return []telemetryarchive.ActorSnapshot{a.telemetryProcessMetrics.Snapshot()}
}

func telemetryWhitelist() (map[string]struct{}, map[string]struct{}) {
	metrics := []string{"prediction_error_cells", "prediction_rebase_cells", "render_correction_cells", "render_discontinuity_cells", "render_residual_cells", "frame_interval_ms", "long_animation_frame_ms", "input_handler_delay_ms", "input_to_render_ms", "input_ack_ms", "input_pending_ms", "rtt_ms", "snapshot_interval_ms", "snapshot_age_ms", "snapshot_age_uncertainty_ms", "ws_buffered_bytes", "interp_underrun_ms", "extrapolation_ms", "render_hold_ms", "extrapolation_recovery_cells"}
	counters := []string{"prediction_comparison_unknown_total", "render_correction_total", "visible_jump_total", "render_path_violation_total", "frame_over_budget_total", "long_animation_frame_total", "interpolation_underflow_total", "interpolation_recovery_total", "snapshot_epoch_unknown_total", "telemetry_dropped_details_total", "inputs_started_total", "inputs_rendered_total", "inputs_coalesced_total", "inputs_canceled_total", "inputs_unresolved_total", "inputs_rejected_total", "input_time_unknown_total", "frames_committed_total", "render_reference_unknown_total", "prediction_reference_unknown_total", "render_path_unknown_total", "clock_unknown_total", "clock_epoch_mismatch_total", "collector_errors_total", "telemetry_windows_dropped_total", "telemetry_windows_stored_total", "telemetry_windows_unknown_total", "telemetry_retries_total", "telemetry_rejected_total", "trace_eligible_total", "trace_selected_total", "trace_suppressed_total", "trace_dropped_total", "trace_stored_total", "trace_events_dropped_total", "snapshot_sequence_gaps_total", "snapshot_world_regression_total", "snapshot_duplicate_total", "clock_reanchors_total", "prediction_rejected_total", "render_commits_skipped_total", "late_observations_total"}
	histograms, allowedCounters := map[string]struct{}{}, map[string]struct{}{}
	for _, owner := range []string{"own", "opponent", "client"} {
		for _, name := range metrics {
			histograms[owner+"."+name] = struct{}{}
		}
		for _, name := range counters {
			allowedCounters[owner+"."+name] = struct{}{}
		}
	}
	histograms["client.collector_work_ms"] = struct{}{}
	histograms["client.render_commit_delay_ms"] = struct{}{}
	return allowedCounters, histograms
}
