//go:build botresearch

package botclient

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

func NewUtilityResearchOffline(profileID, matchID, nickname string, descriptor botbehavior.PreviewDescriptor, table botbehavior.UtilityResearchTable, name, id string, definition botbehavior.UtilityDefinition) (*OfflineController, error) {
	if profileID == "" || matchID == "" || nickname == "" {
		return nil, ErrOfflineFrame
	}
	facts, err := botbehavior.UtilityResearchFacts(descriptor, table, name, id, definition)
	if err != nil {
		return nil, err
	}
	control := newPlayControl(botcontrol.Assignment{ProfileID: profileID, MatchID: matchID, Behavior: definition.PolicyID})
	control.previewFacts = &facts
	control.resetForConnection()
	return &OfflineController{control: control, self: nickname}, nil
}
