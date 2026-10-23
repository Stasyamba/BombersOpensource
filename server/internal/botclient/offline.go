package botclient

import (
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

var ErrOfflineFrame = errors.New("bot client: invalid offline public frame")

// Command is the same ordinary action emitted by the live WebSocket controller.
// The offline runner applies it on its next virtual 25 ms world tick.
type Command struct {
	Kind, Direction, Item string
	Pressed               bool
	Cursor                uint64
}

// Wire is the ordinary live command encoder, shared by the synthetic-human QA client.
func (command Command) Wire() map[string]any {
	return (botCommand{kind: command.Kind, direction: command.Direction, item: command.Item,
		pressed: command.Pressed, cursor: command.Cursor}).wire()
}

type PlannedFrame struct {
	Commands         []Command
	Decided          bool
	Urgent           bool
	TacticCandidates int
	TacticLimited    bool
	TacticReason     string
	PlanEvent        string
	Plan             botbehavior.TacticalPlan
	BonusOfferGoal   botbehavior.Cell
	BonusOfferValid  bool
	Adaptive         botbehavior.AdaptiveDiagnostics
}

// OfflineController has no game.World access. It accepts only the JSON
// produced by the public match encoder and runs the live decision controller.
type OfflineController struct {
	control *playControl
	self    string
}

// SetContextCounters enables bounded exposure diagnostics on the same controller.
func (controller *OfflineController) SetContextCounters(enabled bool) {
	if controller.control.previewFacts != nil {
		facts := controller.control.previewFacts.WithContextCounters(enabled)
		controller.control.previewFacts = &facts
	}
}

func NewOfflineController(profileID, matchID, behavior, nickname string) (*OfflineController, error) {
	if profileID == "" || matchID == "" || nickname == "" || !botcontrol.SupportedBehavior(behavior) || botcontrol.PreviewBehavior(behavior) || behavior == botcontrol.BehaviorCatalog {
		return nil, ErrOfflineFrame
	}
	control := newPlayControl(botcontrol.Assignment{ProfileID: profileID, MatchID: matchID, Behavior: behavior})
	control.resetForConnection()
	return &OfflineController{control: control, self: nickname}, nil
}

// NewOfflinePreview binds explicitly admitted public facts to the same
// dispatcher used by live clients. Native fixtures own their engine provenance.
func NewOfflinePreview(profileID, matchID, nickname string, descriptor botbehavior.PreviewDescriptor) (*OfflineController, error) {
	if descriptor.Policy != botbehavior.BasicV2Preview {
		return nil, ErrOfflineFrame
	}
	utility, err := botbehavior.NewUtilityProfile(botbehavior.BasicUtilityDefinition())
	if err != nil {
		return nil, err
	}
	return NewOfflineUtility(profileID, matchID, nickname, descriptor, utility)
}

// NewOfflineUtility selects an admitted immutable profile in the shared
// decoder/dispatcher. Native admission must explicitly advertise that policy.
func NewOfflineUtility(profileID, matchID, nickname string, descriptor botbehavior.PreviewDescriptor, utility botbehavior.UtilityProfile) (*OfflineController, error) {
	if !utility.Valid() || descriptor.Policy != utility.PolicyID() || profileID == "" || matchID == "" || nickname == "" {
		return nil, ErrOfflineFrame
	}
	var facts botbehavior.PreviewFacts
	var err error
	if utility.PolicyID() == botbehavior.BasicV2Preview {
		facts, err = botbehavior.NewPreviewFacts(descriptor, descriptor.ServerBuild)
		if err == nil {
			facts, err = facts.WithUtilityProfile(utility)
		}
	} else {
		// A native Standard must be explicitly advertised in the same exact
		// registry as live admission. Changing the label alone is insufficient.
		descriptor.Policy = botbehavior.BasicV2Preview
		var registry botbehavior.PreviewRegistry
		registry, err = botbehavior.NewPreviewRegistry(descriptor, descriptor.ServerBuild)
		if err == nil {
			facts, err = registry.Resolve(utility.PolicyID(), utility.Definition().Version, utility.ID())
		}
	}
	if err != nil {
		return nil, err
	}
	control := newPlayControl(botcontrol.Assignment{ProfileID: profileID, MatchID: matchID, Behavior: utility.PolicyID()})
	control.previewFacts = &facts
	control.resetForConnection()
	return &OfflineController{control: control, self: nickname}, nil
}

func (controller *OfflineController) Observe(raw []byte, receivedAt time.Time) (PlannedFrame, error) {
	snapshot, err := DecodePublicFrame(raw)
	if err != nil {
		return PlannedFrame{}, err
	}
	return controller.ObserveFrame(snapshot, receivedAt)
}

// DecodePublicFrame remains the JSON reference for the typed in-process bridge.
func DecodePublicFrame(raw []byte) (PublicFrame, error) {
	var snapshot PublicFrame
	if json.Unmarshal(raw, &snapshot) != nil || snapshot.Type != "snapshot" || snapshot.Phase != "playing" {
		return PublicFrame{}, ErrOfflineFrame
	}
	return snapshot, nil
}

// ObserveFrame uses the very same freshness/cursor/cadence/decision dispatcher as
// Observe. Fast callers supply decoded public fields, never private World state.
// receivedAt is the caller decision clock: virtual in screen; processing time in runtime.
func (controller *OfflineController) ObserveFrame(snapshot PublicFrame, receivedAt time.Time) (PlannedFrame, error) {
	if snapshot.Type != "snapshot" || snapshot.Phase != "playing" {
		return PlannedFrame{}, ErrOfflineFrame
	}
	// JSON cannot encode these values. Reject before changing freshness/memory,
	// so a typed caller cannot introduce inputs unavailable to the wire decoder.
	for _, player := range snapshot.Players {
		if math.IsNaN(player.X) || math.IsNaN(player.Y) || math.IsInf(player.X, 0) || math.IsInf(player.Y, 0) {
			return PlannedFrame{}, ErrOfflineFrame
		}
	}
	for _, mine := range snapshot.Mines {
		if math.IsNaN(mine.Opacity) || math.IsInf(mine.Opacity, 0) {
			return PlannedFrame{}, ErrOfflineFrame
		}
	}
	commands, decided, urgent := controller.control.onSnapshot(snapshot, receivedAt, controller.self)
	if controller.control.compatibilityError != nil {
		return PlannedFrame{}, controller.control.compatibilityError
	}
	out := PlannedFrame{Commands: make([]Command, len(commands)), Decided: decided, Urgent: urgent,
		TacticCandidates: controller.control.memory.TacticCandidates,
		TacticLimited:    controller.control.memory.TacticLimited, TacticReason: controller.control.memory.TacticReason}
	out.PlanEvent = controller.control.memory.PlanEvent
	out.Plan = controller.control.memory.Plan
	out.BonusOfferGoal = controller.control.memory.BonusOfferGoal
	out.BonusOfferValid = controller.control.memory.BonusOfferValid
	out.Adaptive = controller.control.adaptiveDiagnostics
	for index, command := range commands {
		out.Commands[index] = Command{Kind: command.kind, Direction: command.direction, Item: command.item,
			Pressed: command.pressed, Cursor: command.cursor}
	}
	return out, nil
}

// ResetConnection preserves strategy RNG while clearing connection-local held/freshness state.
func (controller *OfflineController) ResetConnection() { controller.control.resetForConnection() }

// NonlinearIdentity reads the actual immutable facts installed in this actor.
func (controller *OfflineController) NonlinearIdentity() (model, id string, neutral bool) {
	if controller.control.previewFacts == nil {
		return "", "", false
	}
	return controller.control.previewFacts.NonlinearIdentity()
}
