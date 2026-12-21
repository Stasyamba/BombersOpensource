package room

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
)

var _ app.State = (*Coordinator)(nil)

func (a *Coordinator) LobbyState(ctx context.Context, token []byte) (app.LobbySnapshot, error) {
	login, err := a.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return app.LobbySnapshot{}, app.SessionFailure(err)
	}
	listed, err := a.rooms.List(ctx, login.Token)
	if err != nil {
		return app.LobbySnapshot{}, app.RoomFailure(err)
	}
	last, err := a.lastResult(ctx, login.Profile.ID)
	if err != nil {
		return app.LobbySnapshot{}, fmt.Errorf("%w: %w", app.ErrStateUnavailable, err)
	}
	var durableQuick *app.QuickSearchState
	if a.quickAttempts != nil {
		record, found, readErr := a.quickAttempts.Latest(ctx, login.Profile.ID)
		if readErr != nil {
			return app.LobbySnapshot{}, fmt.Errorf("%w: %w", app.ErrStateUnavailable, readErr)
		}
		if found && record.Status == "failed" {
			message := record.Failure
			durableQuick = &app.QuickSearchState{SearchID: record.SearchID, Status: "failed", StartedAt: record.StartedAt.UTC().Format(time.RFC3339Nano), ElapsedMS: maxMillis(a.clock.Now().Sub(record.StartedAt)), Error: &message}
		}
	}
	if !a.LockLobby(ctx) {
		return app.LobbySnapshot{}, app.ErrBusy
	}
	defer a.mu.Unlock()

	rooms := make([]app.Room, 0, len(listed))
	for _, value := range listed {
		rooms = append(rooms, a.roomPublicProjection(value, a.attemptLocked(value.ID).arenaCode))
	}
	current, present := a.rooms.Current(login.Profile.ID)
	currentProfiles := map[string]domainprofile.Snapshot{}
	if present {
		for _, member := range current.Members {
			if snapshot, readErr := a.readProfile(ctx, member.ProfileID); readErr == nil {
				currentProfiles[member.ProfileID] = snapshot
			}
		}
	}
	result := app.LobbySnapshot{Profile: app.ProfileResult{Snapshot: login.Profile, Levels: a.release.Manifest().Levels, At: a.clock.Now()}, EntryEnergy: preparation.EntryEnergy, LastResult: last, Rooms: rooms, Phase: "rooms", Message: "Выберите комнату.", ArenaCode: "fields-1", QuickSearch: durableQuick}
	if q := a.quickByProfile[login.Profile.ID]; q != nil {
		status := q.status
		if present {
			if attempt := a.attempts[current.ID]; attempt != nil && (attempt.phase == "gathering" || attempt.phase == "countdown") {
				status = "starting"
			}
		}
		var failure *string
		if q.failure != "" {
			v := q.failure
			failure = &v
		}
		result.QuickSearch = &app.QuickSearchState{SearchID: q.id, LocationCode: q.locationCode, Status: status, StartedAt: q.startedAt.UTC().Format(time.RFC3339Nano), ElapsedMS: maxMillis(a.clock.Now().Sub(q.startedAt)), Error: failure}
	}
	if !present {
		return result, nil
	}
	attempt := a.attemptLocked(current.ID)
	result.MatchID = attempt.matchID
	room := a.roomPublicProjection(current, attempt.arenaCode)
	result.Room, result.ArenaCode, result.Phase = &room, attempt.arenaCode, attempt.phase
	result.RoomInviteToken = a.rooms.InvitationForMember(login.Profile.ID)
	switch result.Phase {
	case "lobby":
		result.Message = "Нужен ещё один готовый игрок."
	case "gathering":
		result.Message = "Собираем готовую группу."
	case "countdown":
		result.Message = "Матч начнётся через 3 секунды."
	case "playing":
		result.Message = "Матч идёт."
	}
	players := make([]app.LobbyPlayer, 0, len(current.Members))
	for index, member := range current.Members {
		entry, ready := attempt.ready[member.ProfileID]
		character := ""
		level := int16(0)
		color := "default"
		if ready {
			character, level = entry.profile.SelectedCharacterCode, entry.profile.Level
			color = entry.profile.ColorFor(character)
		} else if snapshot, found := currentProfiles[member.ProfileID]; found {
			character, level = snapshot.SelectedCharacterCode, snapshot.Level
			color = snapshot.ColorFor(character)
		}
		botType := ""
		if ready {
			botType = entry.botType
		} else if profile, ok := currentProfiles[member.ProfileID]; ok {
			botType = a.assignedBotTypeLocked(profile, current.ID, attempt.matchID)
		}
		players = append(players, app.LobbyPlayer{Nickname: member.Nickname, BotType: botType, Ready: ready, CharacterCode: character, Level: level, ColorIndex: index, ColorCode: color})
		if member.ProfileID == login.Profile.ID {
			result.ProfileReady = ready
		}
	}
	sort.Slice(players, func(i, j int) bool { return players[i].Nickname < players[j].Nickname })
	result.Players = players
	if at, ok := attempt.autoReadyAt[login.Profile.ID]; ok {
		remaining := maxMillis(time.Until(at))
		result.AutoReadyRemainingMS = &remaining
	}
	if attempt.phase == "gathering" {
		remaining := maxMillis(time.Until(attempt.gatherAt))
		result.CountdownRemainingMS = &remaining
	}
	if attempt.phase == "countdown" {
		remaining := maxMillis(time.Until(attempt.countdownAt))
		result.CountdownRemainingMS = &remaining
		if attempt.preview != nil {
			preview := *attempt.preview
			result.Preview = &preview
		}
	}
	result.ArenaLocked = len(attempt.ready) != 0
	return result, nil
}
