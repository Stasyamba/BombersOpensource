package room

import (
	"encoding/json"

	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func (a *Coordinator) assignedBotTypeLocked(profile domainprofile.Snapshot, roomID, matchID string) string {
	if !profile.IsBot || a.botCatalog == nil {
		return ""
	}
	for _, assignment := range a.botAssignments {
		v := assignment.value
		if v.ProfileID != profile.ID || v.RoomID != roomID || v.MatchID != matchID || v.Catalog == nil || assignment.postMatch {
			continue
		}
		if _, err := a.botCatalog.Resolve(*v.Catalog); err == nil {
			return botcontrol.PublicBotType(v.Catalog.Variant)
		}
	}
	return ""
}

func frozenBotType(profile domainprofile.Snapshot, snapshot json.RawMessage) string {
	if !profile.IsBot {
		return ""
	}
	var metadata struct {
		BotType string `json:"bot_type"`
	}
	if err := json.Unmarshal(snapshot, &metadata); err != nil {
		return ""
	}
	return botcontrol.PublicBotType(metadata.BotType)
}
