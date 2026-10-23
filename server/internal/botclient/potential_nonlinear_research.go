//go:build botresearch

package botclient

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

func NewPotentialNonlinearResearchOffline(profileID, matchID, nickname string, descriptor botbehavior.PreviewDescriptor, d botbehavior.PotentialNonlinearDefinition, id string) (*OfflineController, error) {
	if profileID == "" || matchID == "" || nickname == "" {
		return nil, ErrOfflineFrame
	}
	facts, err := botbehavior.PotentialNonlinearResearchFacts(descriptor, d, id)
	if err != nil {
		return nil, err
	}
	control := newPlayControl(botcontrol.Assignment{ProfileID: profileID, MatchID: matchID, Behavior: botbehavior.StandardV2Preview})
	control.previewFacts = &facts
	control.resetForConnection()
	return &OfflineController{control: control, self: nickname}, nil
}
