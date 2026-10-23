//go:build botresearch

package botclient

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

// NewJointResearchOffline is only reachable in a tagged research tool through
// a compiled exact allowlist. Public/native canonical factories remain strict.
func NewJointResearchOffline(profileID, matchID, nickname, name string, descriptor botbehavior.PreviewDescriptor, definition botbehavior.UtilityDefinition, id string, allowBoundary bool) (*OfflineController, error) {
	if profileID == "" || matchID == "" || nickname == "" {
		return nil, ErrOfflineFrame
	}
	facts, err := botbehavior.JointResearchFacts(descriptor, descriptor.ServerBuild, name, definition, id, allowBoundary)
	if err != nil {
		return nil, err
	}
	control := newPlayControl(botcontrol.Assignment{ProfileID: profileID, MatchID: matchID, Behavior: definition.PolicyID})
	control.previewFacts = &facts
	control.resetForConnection()
	return &OfflineController{control: control, self: nickname}, nil
}
