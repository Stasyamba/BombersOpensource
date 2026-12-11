package transport

import (
	"errors"
	"net/http"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
)

type StateHandler struct{ service app.State }

func NewStateHandler(service app.State) http.HandlerFunc {
	return StateHandler{service: service}.ServeHTTP
}

func (h StateHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, err := credential(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	state, err := h.service.LobbyState(r.Context(), token)
	if err != nil {
		h.stateError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonOut(w, http.StatusOK, lobbyStateResponseFromApp(state))
}

func (h StateHandler) stateError(w http.ResponseWriter, err error) {
	switch {
	case isSessionFailure(err):
		sessionError(w, err)
	case errors.Is(err, app.ErrBusy):
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusServiceUnavailable, "Сервер занят, повторите запрос.")
	case errors.Is(err, app.ErrStateUnavailable):
		fail(w, http.StatusServiceUnavailable, "Не удалось прочитать итог матча.")
	default:
		(RoomHandlers{}).roomError(w, err)
	}
}

type lobbyStateResponse struct {
	MatchID              string                `json:"match_id"`
	ProtocolVersion      int                   `json:"protocol_version"`
	Profile              profile               `json:"profile"`
	Price                int                   `json:"price"`
	LastResult           *lastResultResponse   `json:"last_result"`
	Room                 *roomResponse         `json:"room"`
	RoomInviteToken      string                `json:"room_invite_token,omitempty"`
	Rooms                []roomResponse        `json:"rooms"`
	Players              []lobbyPlayerResponse `json:"players"`
	Phase                string                `json:"phase"`
	Message              string                `json:"message"`
	AutoReadyRemainingMS *int64                `json:"auto_ready_remaining_ms"`
	CountdownRemainingMS *int64                `json:"countdown_remaining_ms"`
	Preview              *matchResponse        `json:"preview"`
	ArenaCode            string                `json:"arena_code"`
	ArenaLocked          bool                  `json:"arena_locked"`
	QuickSearch          *quickSearchResponse  `json:"quick_search"`
}

type quickSearchResponse struct {
	SearchID     string  `json:"search_id"`
	LocationCode string  `json:"location_code,omitempty"`
	Status       string  `json:"status"`
	StartedAt    string  `json:"started_at"`
	ElapsedMS    int64   `json:"elapsed_ms"`
	Error        *string `json:"error"`
}

type lobbyPlayerResponse struct {
	BotType       string `json:"bot_type,omitempty"`
	Nickname      string `json:"nickname"`
	Ready         bool   `json:"ready"`
	CharacterCode string `json:"character_code"`
	Level         int16  `json:"level"`
	Color         string `json:"color"`
	ColorCode     string `json:"color_code"`
}

type lastResultResponse struct {
	MatchID               string                  `json:"match_id"`
	State                 string                  `json:"state"`
	Outcome               string                  `json:"outcome"`
	PlaceFrom             int                     `json:"place_from"`
	PlaceTo               int                     `json:"place_to"`
	XP                    int64                   `json:"xp"`
	Gold                  int64                   `json:"gold"`
	GoldLoot              int64                   `json:"gold_loot"`
	GoldSurvival          int64                   `json:"gold_survival"`
	SurvivalCarryUSBefore int64                   `json:"survival_carry_us_before"`
	SurvivalCarryUSAfter  int64                   `json:"survival_carry_us_after"`
	GoldTotal             int64                   `json:"gold_total"`
	AliveCombatUS         int64                   `json:"alive_combat_us"`
	MilestoneCrystals     int16                   `json:"milestone_crystals"`
	EntryEnergy           int                     `json:"entry_energy"`
	EnergyRefunded        *int64                  `json:"energy_refunded,omitempty"`
	EndedAt               string                  `json:"ended_at"`
	ArenaCode             *string                 `json:"arena_code,omitempty"`
	Participants          []lastResultParticipant `json:"participants"`
	LevelAwards           []lastResultLevelAward  `json:"level_awards"`
}

type lastResultParticipant struct {
	BotType               string               `json:"bot_type,omitempty"`
	Nickname              string               `json:"nickname"`
	CharacterCode         *string              `json:"character_code,omitempty"`
	ColorCode             string               `json:"color_code"`
	Own                   bool                 `json:"own"`
	Outcome               *string              `json:"outcome"`
	PlaceFrom             *int                 `json:"place_from"`
	PlaceTo               *int                 `json:"place_to"`
	XP                    int64                `json:"xp"`
	Gold                  int64                `json:"gold"`
	GoldLoot              int64                `json:"gold_loot"`
	GoldSurvival          int64                `json:"gold_survival"`
	SurvivalCarryUSBefore int64                `json:"survival_carry_us_before"`
	SurvivalCarryUSAfter  int64                `json:"survival_carry_us_after"`
	GoldTotal             int64                `json:"gold_total"`
	AliveCombatUS         int64                `json:"alive_combat_us"`
	MilestoneCrystals     int16                `json:"milestone_crystals"`
	Resources             []lastResultResource `json:"resources"`
}

type lastResultResource struct {
	Kind   string `json:"kind"`
	Amount int64  `json:"amount"`
}
type lastResultLevelAward struct {
	Level         int    `json:"level"`
	Gold          *int64 `json:"gold,omitempty"`
	MinimumEnergy *int64 `json:"minimum_energy,omitempty"`
}

func lobbyStateResponseFromApp(value app.LobbySnapshot) lobbyStateResponse {
	viewer := profileFromSnapshotAt(value.Profile.Snapshot, value.Profile.Levels, value.Profile.At)
	viewer.Ready = value.ProfileReady
	var players []lobbyPlayerResponse
	if value.Players != nil {
		players = make([]lobbyPlayerResponse, len(value.Players))
		for index, player := range value.Players {
			players[index] = lobbyPlayerResponse{Nickname: player.Nickname, BotType: botcontrol.PublicBotType(player.BotType), Ready: player.Ready, CharacterCode: player.CharacterCode, Level: player.Level, Color: playerColor(player.ColorIndex), ColorCode: player.ColorCode}
		}
	}
	rooms := roomResponses(value.Rooms)
	var room *roomResponse
	if value.Room != nil {
		result := roomResponseFromApp(*value.Room)
		room = &result
	}
	var preview *matchResponse
	if value.Preview != nil {
		result := matchResponseFromApp(*value.Preview)
		preview = &result
	}
	var quick *quickSearchResponse
	if value.QuickSearch != nil {
		v := value.QuickSearch
		quick = &quickSearchResponse{SearchID: v.SearchID, LocationCode: v.LocationCode, Status: v.Status, StartedAt: v.StartedAt, ElapsedMS: v.ElapsedMS, Error: v.Error}
	}
	return lobbyStateResponse{MatchID: value.MatchID, ProtocolVersion: 1, Profile: viewer, Price: value.EntryEnergy, LastResult: lastResultResponseFromApp(value.LastResult), Room: room, RoomInviteToken: value.RoomInviteToken, Rooms: rooms, Players: players, Phase: value.Phase, Message: value.Message, AutoReadyRemainingMS: value.AutoReadyRemainingMS, CountdownRemainingMS: value.CountdownRemainingMS, Preview: preview, ArenaCode: value.ArenaCode, ArenaLocked: value.ArenaLocked, QuickSearch: quick}
}

func lastResultResponseFromApp(value *app.LastResult) *lastResultResponse {
	if value == nil {
		return nil
	}
	result := &lastResultResponse{MatchID: value.MatchID, State: value.State, Outcome: value.Outcome, PlaceFrom: value.PlaceFrom, PlaceTo: value.PlaceTo, XP: value.XP, Gold: value.Gold, GoldLoot: value.GoldLoot, GoldSurvival: value.GoldSurvival, SurvivalCarryUSBefore: value.SurvivalCarryUSBefore, SurvivalCarryUSAfter: value.SurvivalCarryUSAfter, GoldTotal: value.GoldTotal, AliveCombatUS: value.AliveCombatUS, MilestoneCrystals: value.MilestoneCrystals, EntryEnergy: value.EntryEnergy, EnergyRefunded: value.EnergyRefunded, EndedAt: value.EndedAt, ArenaCode: value.ArenaCode}
	if value.Participants != nil {
		result.Participants = make([]lastResultParticipant, len(value.Participants))
		for index, participant := range value.Participants {
			var resources []lastResultResource
			if participant.Resources != nil {
				resources = make([]lastResultResource, len(participant.Resources))
				for resourceIndex, resource := range participant.Resources {
					resources[resourceIndex] = lastResultResource{Kind: resource.Kind, Amount: resource.Amount}
				}
			}
			result.Participants[index] = lastResultParticipant{Nickname: participant.Nickname, BotType: botcontrol.PublicBotType(participant.BotType), CharacterCode: participant.CharacterCode, ColorCode: participant.ColorCode, Own: participant.Own, Outcome: participant.Outcome, PlaceFrom: participant.PlaceFrom, PlaceTo: participant.PlaceTo, XP: participant.XP, Gold: participant.Gold, GoldLoot: participant.GoldLoot, GoldSurvival: participant.GoldSurvival, SurvivalCarryUSBefore: participant.SurvivalCarryUSBefore, SurvivalCarryUSAfter: participant.SurvivalCarryUSAfter, GoldTotal: participant.GoldTotal, AliveCombatUS: participant.AliveCombatUS, MilestoneCrystals: participant.MilestoneCrystals, Resources: resources}
		}
	}
	if value.LevelAwards != nil {
		result.LevelAwards = make([]lastResultLevelAward, len(value.LevelAwards))
		for index, award := range value.LevelAwards {
			result.LevelAwards[index] = lastResultLevelAward{Level: award.Level, Gold: award.Gold, MinimumEnergy: award.MinimumEnergy}
		}
	}
	return result
}
