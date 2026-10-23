//go:build integration

package botclient

import (
	"encoding/json"
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"time"
)

type IntegrationPinnedController struct {
	*OfflineController
	pin            *botbehavior.IntegrationGoalPin
	epoch, matchID string
	sequence       uint64
	atUS           int64
	seen           bool
}

func NewIntegrationOfflinePinnedUtility(profileID, matchID, nickname string, descriptor botbehavior.PreviewDescriptor, utility botbehavior.UtilityProfile, target botbehavior.Cell) (*IntegrationPinnedController, error) {
	controller, err := NewOfflineUtility(profileID, matchID, nickname, descriptor, utility)
	if err != nil {
		return nil, err
	}
	pin := botbehavior.NewIntegrationGoalPin(target)
	controller.control.adaptiveDecisionHook = func(frame botbehavior.AdaptiveFrame, memory botbehavior.AdaptiveMemory) botbehavior.AdaptiveResult {
		return frame.IntegrationDecidePinned(memory, pin)
	}
	return &IntegrationPinnedController{OfflineController: controller, pin: pin, matchID: matchID}, nil
}
func (controller *IntegrationPinnedController) PinSnapshot() botbehavior.IntegrationPinSnapshot {
	return controller.pin.Snapshot()
}
func (controller *IntegrationPinnedController) Observe(raw []byte, receivedAt time.Time) (PlannedFrame, error) {
	var snapshot wireSnapshot
	if json.Unmarshal(raw, &snapshot) != nil {
		return PlannedFrame{}, ErrOfflineFrame
	}
	if controller.seen && (snapshot.ServerEpochID != controller.epoch || snapshot.MatchID != controller.matchID || snapshot.Sequence <= controller.sequence || snapshot.AtUS < controller.atUS) {
		controller.pin.Invalidate("epoch_reconnect_or_stale_input", snapshot.AtUS, controller.IntegrationAdaptiveMemory())
	}
	controller.seen = true
	controller.epoch, controller.sequence, controller.atUS = snapshot.ServerEpochID, snapshot.Sequence, snapshot.AtUS
	return controller.OfflineController.Observe(raw, receivedAt)
}
