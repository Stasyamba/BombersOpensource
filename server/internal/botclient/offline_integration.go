//go:build integration

package botclient

import (
	"encoding/json"

	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
)

// IntegrationObservation uses the live wire decoder for fixture prerequisites.
func IntegrationObservation(raw []byte, nickname, profileID string) (botbehavior.Observation, error) {
	var snapshot wireSnapshot
	if json.Unmarshal(raw, &snapshot) != nil || snapshot.Type != "snapshot" || snapshot.Phase != "playing" {
		return botbehavior.Observation{}, ErrOfflineFrame
	}
	return observationFromSnapshot(snapshot, nickname, profileID), nil
}

// IntegrationMemory returns only controller-derived claims for diagnostics.
func (controller *OfflineController) IntegrationMemory() botbehavior.Memory {
	return controller.control.memory
}

// IntegrationSelectedDirection is the actual last decision direction retained
// by the production dispatcher, including deliberate unchanged held movement.
func (controller *OfflineController) IntegrationSelectedDirection() string {
	return controller.control.previousDirection
}

// NewIntegrationOfflineController fixes a test-only causal factor at creation.
// The ordinary controller still receives and dispatches complete public frames;
// commands are never filtered and shared/global planner settings do not exist.
func NewIntegrationOfflineController(profileID, matchID, behavior, nickname string, factors botbehavior.IntegrationFactors) (*OfflineController, error) {
	controller, err := NewOfflineController(profileID, matchID, behavior, nickname)
	if err != nil {
		return nil, err
	}
	controller.control.decide = func(o botbehavior.Observation, m botbehavior.Memory, p botbehavior.Profile) (botbehavior.Intent, botbehavior.Memory) {
		return botbehavior.IntegrationDecideProfile(o, m, p, factors)
	}
	return controller, nil
}

// IntegrationAdaptiveMemory copies the ACTUAL shared dispatcher's state.
// No inspector recomputes a decision and no diagnostic input reaches AI.
func (controller *OfflineController) IntegrationAdaptiveMemory() botbehavior.AdaptiveMemory {
	return controller.control.adaptiveMemory
}

// IntegrationCapturePrepared is opt-in; nil/default callers do no capture copy.
// Callback receives only an already prepared public board, never game.World.
func (controller *OfflineController) IntegrationCapturePrepared(capture func(botbehavior.AdaptiveFrame)) {
	controller.control.preparedTrace = capture
}
