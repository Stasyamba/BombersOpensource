package main

import (
	"testing"

	telemetryarchive "github.com/Stasyamba/BombersOpensource/server/internal/telemetry"
)

func TestTelemetryActorMetricsSurviveActorRemoval(t *testing.T) {
	metrics := &telemetryarchive.ActorMetrics{}
	metrics.ObserveStep(100, 200, 0, 25_000)
	app := &telemetryRuntime{telemetryProcessMetrics: metrics}
	first := app.telemetryActorMetrics()[0]
	second := app.telemetryActorMetrics()[0]
	if first.Steps != 1 || second.Steps != 1 || first.StepBuckets[0] != 1 || second.StepBuckets[0] != 1 {
		t.Fatalf("first=%+v second=%+v", first, second)
	}
}
