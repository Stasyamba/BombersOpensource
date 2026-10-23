package room

import (
	"context"
	resultstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/result"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

type savedResult = app.LastResult

func (a *Coordinator) lastResult(ctx context.Context, profileID string) (*savedResult, error) {
	value, err := a.resultReader.Read(ctx, profileID)
	if err != nil || value == nil {
		return nil, err
	}
	return savedResultProjection(value), nil
}

func (a *Coordinator) ReadResult(ctx context.Context, token []byte, matchID string) (*app.LastResult, error) {
	identity, err := a.sessions.ResumeIdentity(ctx, token)
	if err != nil {
		return nil, app.SessionFailure(err)
	}
	value, err := a.resultReader.ReadMatch(ctx, identity.ProfileID, matchID)
	if err != nil || value == nil {
		return nil, err
	}
	return savedResultProjection(value), nil
}

func savedResultProjection(value *resultstore.Snapshot) *app.LastResult {
	result := &app.LastResult{MatchID: value.MatchID, State: value.State, Outcome: value.Outcome, PlaceFrom: value.PlaceFrom, PlaceTo: value.PlaceTo, XP: value.XP, Gold: value.Gold, GoldLoot: value.GoldLoot, GoldSurvival: value.GoldSurvival, SurvivalCarryUSBefore: value.SurvivalCarryUSBefore, SurvivalCarryUSAfter: value.SurvivalCarryUSAfter, GoldTotal: value.GoldTotal, AliveCombatUS: value.AliveCombatUS, MilestoneCrystals: value.MilestoneCrystals, EntryEnergy: value.EntryEnergy, EnergyRefunded: value.EnergyRefunded, EndedAt: value.EndedAt, ArenaCode: value.ArenaCode, Participants: make([]app.LastResultParticipant, len(value.Participants)), LevelAwards: make([]app.LastResultLevelAward, len(value.LevelAwards))}
	for i, participant := range value.Participants {
		resources := make([]app.LastResultResource, len(participant.Resources))
		for j, resource := range participant.Resources {
			resources[j] = app.LastResultResource{Kind: resource.Kind, Amount: resource.Amount}
		}
		result.Participants[i] = app.LastResultParticipant{Nickname: participant.Nickname, BotType: participant.BotType, CharacterCode: participant.CharacterCode, ColorCode: participant.ColorCode, Own: participant.Own, Outcome: participant.Outcome, PlaceFrom: participant.PlaceFrom, PlaceTo: participant.PlaceTo, XP: participant.XP, Gold: participant.Gold, GoldLoot: participant.GoldLoot, GoldSurvival: participant.GoldSurvival, SurvivalCarryUSBefore: participant.SurvivalCarryUSBefore, SurvivalCarryUSAfter: participant.SurvivalCarryUSAfter, GoldTotal: participant.GoldTotal, AliveCombatUS: participant.AliveCombatUS, MilestoneCrystals: participant.MilestoneCrystals, Resources: resources}
	}
	for i, award := range value.LevelAwards {
		result.LevelAwards[i] = app.LastResultLevelAward{Level: award.Level, Gold: award.Gold, MinimumEnergy: award.MinimumEnergy}
	}
	return result
}
