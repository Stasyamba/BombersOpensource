package game

import (
	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
)

func validateRequest(request Request) error {
	if request.UntilUS < request.State.NowUS || request.State.NowUS < 0 {
		return ErrInvalidStep
	}
	if err := validateState(request.State); err != nil {
		return err
	}
	seenCommands := make(map[string]struct{}, len(request.Commands))
	for _, command := range request.Commands {
		if command.ID == "" || command.PlayerID == "" || command.AtUS < 0 || command.AtUS > request.UntilUS {
			return ErrInvalidStep
		}
		if _, exists := seenCommands[command.ID]; exists {
			return ErrInvalidStep
		}
		seenCommands[command.ID] = struct{}{}
		variants := 0
		if command.Move != nil {
			variants++
		}
		if command.PlaceBomb != nil {
			variants++
		}
		if command.Use != nil {
			variants++
		}
		if command.Select != nil {
			variants++
		}
		if variants != 1 || playerIndex(request.State.Players, command.PlayerID) < 0 {
			return ErrInvalidStep
		}
		if command.Use != nil && (string(command.Use.OwnerID) != command.PlayerID || command.Use.AtUS != command.AtUS || string(command.Use.MatchID) != request.State.Scope.MatchID) {
			return ErrInvalidStep
		}
		if command.Select != nil && (string(command.Select.OwnerID) != command.PlayerID || string(command.Select.MatchID) != request.State.Scope.MatchID) {
			return ErrInvalidStep
		}
	}
	seenTies := make(map[string]struct{}, len(request.TieDraws))
	for _, tie := range request.TieDraws {
		if tie.SubjectID == "" {
			return ErrInvalidStep
		}
		if _, exists := seenTies[tie.SubjectID]; exists {
			return ErrInvalidStep
		}
		seenTies[tie.SubjectID] = struct{}{}
	}
	for _, timeout := range request.External.SessionTimeouts {
		if timeout.PlayerID == "" || timeout.AtUS < request.State.NowUS || timeout.AtUS > request.UntilUS || playerIndex(request.State.Players, timeout.PlayerID) < 0 {
			return ErrInvalidStep
		}
	}
	for _, leave := range request.External.VoluntaryLeaves {
		if leave.PlayerID == "" || leave.AtUS < request.State.NowUS || leave.AtUS > request.UntilUS || playerIndex(request.State.Players, leave.PlayerID) < 0 {
			return ErrInvalidStep
		}
	}
	return nil
}

func validateState(state World) error {
	if state.Scope.MatchID == "" || state.Scope.RoundID == "" || state.Map == nil || state.NowUS < 0 || len(state.Players) < 2 || len(state.Players) > 4 {
		return ErrInvalidStep
	}
	if !state.Bombs.Active || !state.Pickups.Active {
		return ErrInvalidStep
	}
	if state.Round.Result.Status == "" || len(state.Round.Participants) != len(state.Players) {
		return ErrInvalidStep
	}
	for index, player := range state.Players {
		item := player.Equipment
		if player.ID == "" || string(item.MatchID) != state.Scope.MatchID || string(item.OwnerID) != player.ID {
			return ErrInvalidStep
		}
		if state.Round.Participants[index].ID != player.ID {
			return ErrInvalidStep
		}
	}
	public := state.Map.PublicSnapshot()
	for _, fire := range state.Fires {
		if fire.ID == "" || fire.SourceID == "" || fire.Damage <= 0 || fire.ExpiresAtUS <= state.NowUS || (fire.Kind != string(blast.SourceOrdinaryBomb) && fire.Kind != string(blast.SourceDynamite)) {
			return ErrInvalidStep
		}
		if fire.Kind == string(blast.SourceOrdinaryBomb) && (fire.Damage != 5 || fire.ExpiresAtUS < blast.OrdinaryFireDurationUS || (fire.ExpiresAtUS-blast.OrdinaryFireDurationUS)%bomb.PulseIntervalUS != 0) {
			return ErrInvalidStep
		}
		// Dynamite expires relative to its exact placement time, independently
		// of ordinary-bomb pulses or the actor's 25ms input tick.
		if fire.Kind == string(blast.SourceDynamite) && (fire.Damage != 15 || fire.ExpiresAtUS < blast.DynamiteFireDurationUS) {
			return ErrInvalidStep
		}
		found := false
		for _, effect := range public.Effects {
			if effect.ID == fire.ID && effect.Kind == mapstate.EffectFire && sameCells(effect.Cells, fire.Cells) {
				found = true
				break
			}
		}
		if !found {
			return ErrInvalidStep
		}
	}
	return nil
}

func staleCommandIsReplay(state World, command Command) bool {
	index := playerIndex(state.Players, command.PlayerID)
	if index < 0 {
		return false
	}
	switch {
	case command.Move != nil:
		next, err := movement.ApplyInput(state.Players[index].Movement, command.Move.Action)
		return err == nil && sameMovement(next, state.Players[index].Movement)
	case command.PlaceBomb != nil:
		for _, placed := range state.Bombs.Bombs {
			if placed.ID == command.PlaceBomb.BombID {
				return true
			}
		}
		return false
	case command.Use != nil:
		for _, receipt := range state.Players[index].Equipment.Actions {
			if receipt.ActionID == command.Use.ActionID && receipt.AtUS == command.Use.AtUS && !receipt.Select {
				return true
			}
		}
		return false
	case command.Select != nil:
		for _, receipt := range state.Players[index].Equipment.Actions {
			if receipt.ActionID == command.Select.ActionID && receipt.Select {
				return true
			}
		}
		return false
	}
	return false
}
