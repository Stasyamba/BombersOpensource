package app

import (
	"context"
	"errors"
)

var ErrStateUnavailable = errors.New("app: lobby state unavailable")

// State is the transport-neutral read model for the lobby and match preview.
type State interface {
	LobbyState(context.Context, []byte) (LobbySnapshot, error)
}

type LobbySnapshot struct {
	MatchID              string
	Profile              ProfileResult
	ProfileReady         bool
	EntryEnergy          int
	LastResult           *LastResult
	Room                 *Room
	RoomInviteToken      string
	Rooms                []Room
	Players              []LobbyPlayer
	Phase                string
	Message              string
	AutoReadyRemainingMS *int64
	CountdownRemainingMS *int64
	Preview              *MatchView
	ArenaCode            string
	ArenaLocked          bool
	QuickSearch          *QuickSearchState
}

type QuickSearchState struct {
	SearchID     string
	LocationCode string
	Status       string
	StartedAt    string
	ElapsedMS    int64
	Error        *string
}

type LobbyPlayer struct {
	BotType       string
	Nickname      string
	Ready         bool
	CharacterCode string
	Level         int16
	ColorIndex    int
	ColorCode     string
}

type LastResult struct {
	MatchID               string
	State                 string
	Outcome               string
	PlaceFrom             int
	PlaceTo               int
	XP                    int64
	Gold                  int64
	GoldLoot              int64
	GoldSurvival          int64
	SurvivalCarryUSBefore int64
	SurvivalCarryUSAfter  int64
	GoldTotal             int64
	AliveCombatUS         int64
	MilestoneCrystals     int16
	EntryEnergy           int
	EnergyRefunded        *int64
	EndedAt               string
	ArenaCode             *string
	Participants          []LastResultParticipant
	LevelAwards           []LastResultLevelAward
}

type LastResultParticipant struct {
	BotType               string
	Nickname              string
	CharacterCode         *string
	ColorCode             string
	Own                   bool
	Outcome               *string
	PlaceFrom             *int
	PlaceTo               *int
	XP                    int64
	Gold                  int64
	GoldLoot              int64
	GoldSurvival          int64
	SurvivalCarryUSBefore int64
	SurvivalCarryUSAfter  int64
	GoldTotal             int64
	AliveCombatUS         int64
	MilestoneCrystals     int16
	Resources             []LastResultResource
}

type LastResultResource struct {
	Kind   string
	Amount int64
}
type LastResultLevelAward struct {
	Level         int
	Gold          *int64
	MinimumEnergy *int64
}
