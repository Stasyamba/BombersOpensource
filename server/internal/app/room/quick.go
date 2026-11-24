package room

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/matchmaking"
	lobbyroom "github.com/Stasyamba/BombersOpensource/server/internal/app/room/registry"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/google/uuid"
)

type quickSearch struct {
	protected                   bool
	id, roomID, status, failure string
	locationCode                string
	requestedLocationCode       string
	startedAt                   time.Time
	strength                    matchmaking.Strength
	linkPending                 bool
	linkFailures                int
	terminalPending             string
}

type quickRoom struct {
	protected       bool
	openedAt        time.Time
	nextBotAt       time.Time
	backupProfileID string
	assigned        int
	failures        int
	target          matchmaking.Strength
	reason          string
	failureMessage  string
	botsUnavailable bool
	readyFailures   int
}

type quickArenaChoice struct {
	arena      catalog.Arena
	botID      string
	qualityGap bool
}

func quickArenaIndex(searchID string, count int) int {
	hash := sha256.Sum256([]byte("quick-arena:" + searchID))
	return int(binary.BigEndian.Uint64(hash[:8]) % uint64(count))
}

func (a *Coordinator) quickLocations(profile domainprofile.Snapshot, requested string) ([]catalog.Location, error) {
	if requested != "" {
		location, ok := a.release.Location(requested)
		if !ok {
			return nil, app.RoomFailure(lobbyroom.ErrLocationLocked)
		}
		if int(profile.Level) < location.RequiredLevel {
			return nil, app.RoomFailure(lobbyroom.ErrLocationLocked)
		}
		return []catalog.Location{location}, nil
	}
	available := make([]catalog.Location, 0, len(a.release.Locations()))
	for _, location := range a.release.Locations() {
		if int(profile.Level) >= location.RequiredLevel {
			available = append(available, location)
		}
	}
	if len(available) == 0 {
		return nil, app.ErrRoomUnavailable
	}
	return available, nil
}

type botAssignment struct {
	value          botcontrol.Assignment
	admitted       bool
	renewAt        time.Time
	postMatch      bool
	finishBy       time.Time
	pendingReadyAt time.Time
	sessionID      string
}

func (a *Coordinator) QuickRoom(ctx context.Context, token []byte, locationCode string) error {
	return a.StartQuick(ctx, token, app.QuickCommand{LocationCode: locationCode})
}

func (a *Coordinator) StartQuick(ctx context.Context, token []byte, command app.QuickCommand) (outErr error) {
	login, err := a.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return app.SessionFailure(err)
	}
	if login.Profile.IsBot {
		return app.ErrRoomKind
	}
	locations, err := a.quickLocations(login.Profile, command.LocationCode)
	if err != nil {
		return err
	}
	entrant, err := a.profileStrength(ctx, login.Profile)
	if err != nil {
		return app.ErrRoomUnavailable
	}
	protected := false
	if a.botCatalog != nil {
		history, ok := a.profileReader.(interface {
			QuickStarts(context.Context, string) (int, bool, error)
		})
		if !ok {
			return app.ErrRoomUnavailable
		}
		historyCtx, historyCancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		count, known, historyErr := history.QuickStarts(historyCtx, login.Profile.ID)
		historyCancel()
		if historyErr != nil {
			return app.ErrRoomUnavailable
		}
		protected = known && count < 5
	}
	if command.SearchID == "" {
		command.SearchID = uuid.NewString()
	}
	if uuid.Validate(command.SearchID) != nil {
		return app.ErrRoomInvalid
	}
	if !a.LockLobby(ctx) {
		return app.ErrBusy
	}
	defer a.mu.Unlock()
	if _, used := a.quickUsed[login.Profile.ID][command.SearchID]; used {
		return app.ErrQuickStale
	}
	if active := a.quickByProfile[login.Profile.ID]; active != nil {
		if active.terminalPending != "" {
			return app.ErrBusy
		}
		if active.id == command.SearchID {
			if active.requestedLocationCode != command.LocationCode {
				return app.ErrQuickStale
			}
			if active.status == "failed" {
				return app.ErrQuickStale
			}
			return nil
		}
		if active.status != "failed" {
			return app.ErrRoomSessionActive
		}
		a.rememberQuickIDLocked(login.Profile.ID, active.id)
		delete(a.quickByProfile, login.Profile.ID)
	}
	if _, occupied := a.rooms.Current(login.Profile.ID); occupied {
		return app.ErrRoomSessionActive
	}
	durableOwned := false
	if a.quickAttempts != nil {
		created, err := a.quickAttempts.Reserve(ctx, login.Profile.ID, command.SearchID, a.owner.Snapshot().Generation, a.clock.Now().UTC())
		if err != nil {
			return app.ErrRoomUnavailable
		}
		if !created {
			return app.ErrQuickStale
		}
		defer func() {
			if outErr != nil && !durableOwned {
				finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				defer cancel()
				_ = a.quickAttempts.Finish(finishCtx, login.Profile.ID, command.SearchID, "failed", quickFailureReason(outErr), a.clock.Now().UTC())
			}
		}()
	}

	var candidates []matchmaking.Candidate
	for _, location := range locations {
		for _, v := range a.rooms.QuickRooms(location.Code) {
			if qr := a.quickRooms[v.ID]; qr == nil || qr.protected != protected {
				continue
			}
			attempt := a.attemptLocked(v.ID)
			low, high, readyCount := int(login.Profile.Level), int(login.Profile.Level), 0
			for _, member := range v.Members {
				if ready, ok := attempt.ready[member.ProfileID]; ok {
					readyCount++
					level := int(ready.profile.Level)
					if level < low {
						low = level
					}
					if level > high {
						high = level
					}
				}
			}
			openedAt := time.Time{}
			if qr := a.quickRooms[v.ID]; qr != nil {
				openedAt = qr.openedAt
			}
			strengths := make([]matchmaking.Strength, 0, len(v.Members))
			for _, member := range v.Members {
				if ready, ok := attempt.ready[member.ProfileID]; ok {
					if q := a.quickByProfile[member.ProfileID]; q != nil {
						strengths = append(strengths, q.strength)
					} else {
						strengths = append(strengths, matchmaking.Estimate(ready.profile, matchmaking.Record{}, a.release.Manifest()))
					}
				}
			}
			candidates = append(candidates, matchmaking.Candidate{ID: v.ID, ReadyParticipants: readyCount, Members: len(v.Members), Capacity: v.Capacity, LowestLevel: low, HighestLevel: high, Waiting: attempt.phase == "lobby" || attempt.phase == "gathering", OpenedAt: openedAt, Strengths: strengths})
		}
	}
	roomID, found := matchmaking.ChooseSuitable(candidates, entrant)
	var roomView lobbyroom.RoomView
	var preselectedBot string
	var preselectedGap bool
	if found {
		roomView, err = a.rooms.JoinQuick(ctx, login.Token, roomID)
	} else {
		if a.bots == nil && command.LocationCode == "" {
			return app.ErrRoomUnavailable
		}
		choices := make([]quickArenaChoice, 0, len(a.release.Maps()))
		var selectionErr error
		for _, location := range locations {
			botID, gap := "", false
			if a.bots != nil {
				botID, gap, err = a.availableBotLocked(ctx, entrant, location.Code)
				if err != nil {
					selectionErr = errors.Join(selectionErr, err)
					continue
				}
			}
			for _, arena := range a.release.MapsForLocation(location.Code) {
				choices = append(choices, quickArenaChoice{arena: arena, botID: botID, qualityGap: gap})
			}
		}
		if len(choices) == 0 {
			if selectionErr != nil {
				return selectionErr
			}
			return app.ErrRoomUnavailable
		}
		choice := choices[quickArenaIndex(command.SearchID, len(choices))]
		roomView, err = a.rooms.Create(ctx, login.Token, lobbyroom.CreateRequest{LocationCode: choice.arena.LocationCode, Capacity: 4, Kind: "quick"})
		roomID = roomView.ID
		if err == nil {
			a.attemptLocked(roomID).arenaCode = choice.arena.Code
			preselectedBot, preselectedGap = choice.botID, choice.qualityGap
		}
	}
	if err != nil {
		return app.RoomFailure(err)
	}
	qr := a.quickRooms[roomID]
	if qr == nil {
		openedAt := a.clock.Now()
		qr = &quickRoom{protected: protected, openedAt: openedAt, nextBotAt: openedAt.Add(a.quickPolicy.FirstBotDelay), target: entrant, reason: "staggered_shortfall"}
		a.quickRooms[roomID] = qr
	}
	if preselectedBot != "" && len(roomView.Members) == 1 {
		qr.backupProfileID = preselectedBot
		a.botHeld[preselectedBot] = roomID
		if preselectedGap {
			qr.reason = "fallback_quality_gap"
		}
	}
	// Keep one feasible bot account for a room that may have only one human.
	if a.bots != nil && qr.backupProfileID == "" && qr.assigned == 0 && len(roomView.Members) == 1 {
		backup, qualityGap, backupErr := a.availableBotLocked(ctx, qr.target, roomView.LocationCode)
		if backupErr != nil {
			a.rooms.LeaveProfile(login.Profile.ID)
			if len(roomView.Members) == 1 {
				delete(a.quickRooms, roomID)
			}
			return backupErr
		}
		qr.backupProfileID = backup
		if qualityGap {
			qr.reason = "fallback_quality_gap"
		}
		a.botHeld[backup] = roomID
	}
	a.membershipChangedLocked(roomID)
	profile, err := a.readProfile(ctx, login.Profile.ID)
	if err == nil {
		err = a.readyProfileLocked(ctx, a.attemptLocked(roomID), profile)
	}
	_, readyPending := a.attemptLocked(roomID).pendingReady[login.Profile.ID]
	if err != nil && !readyPending {
		a.rooms.LeaveProfile(login.Profile.ID)
		a.membershipChangedLocked(roomID)
		if view, ok := a.rooms.Room(roomID); !ok || len(view.Members) == 0 {
			if qr.backupProfileID != "" {
				delete(a.botHeld, qr.backupProfileID)
			}
			delete(a.quickRooms, roomID)
		}
		return app.ReadyFailure(err)
	}
	q := &quickSearch{protected: protected, id: command.SearchID, roomID: roomID, locationCode: roomView.LocationCode, requestedLocationCode: command.LocationCode, status: "searching", startedAt: a.clock.Now(), strength: entrant}
	a.quickByProfile[login.Profile.ID] = q
	durableOwned = true
	if a.quickAttempts != nil {
		if err := a.quickAttempts.Link(ctx, login.Profile.ID, command.SearchID, roomID, a.attemptLocked(roomID).matchID, a.clock.Now().UTC()); err != nil {
			q.linkPending = true
			return app.ErrBusy
		}
	}
	if qr.backupProfileID != "" && len(roomView.Members) >= 2 {
		delete(a.botHeld, qr.backupProfileID)
		qr.backupProfileID = ""
	}
	if readyPending {
		return app.ErrBusy
	}
	return nil
}

func (a *Coordinator) profileStrength(ctx context.Context, p domainprofile.Snapshot) (matchmaking.Strength, error) {
	record := matchmaking.Record{}
	if reader, ok := a.profileReader.(interface {
		CompetitiveRecord(context.Context, string) (int, int, error)
	}); ok {
		played, wins, err := reader.CompetitiveRecord(ctx, p.ID)
		if err != nil {
			return matchmaking.Strength{}, err
		}
		record = matchmaking.Record{Played: played, Wins: wins}
	}
	return matchmaking.Estimate(p, record, a.release.Manifest()), nil
}

func (a *Coordinator) availableBotLocked(ctx context.Context, target matchmaking.Strength, locationCode string) (string, bool, error) {
	location, available := a.release.Location(locationCode)
	if !available {
		return "", false, app.ErrRoomUnavailable
	}
	if reader, ok := a.profileReader.(interface {
		QuickCandidates(context.Context, []string) ([]domainprofile.QuickCandidate, error)
	}); ok {
		ids := make([]string, 0, len(a.botProfiles))
		for _, p := range a.botProfiles {
			if a.botHeld[p.ID] != "" || a.botQuarantine[p.ID] != "" {
				continue
			}
			if _, inRoom := a.rooms.Current(p.ID); !inRoom {
				ids = append(ids, p.ID)
			}
		}
		candidates, err := reader.QuickCandidates(ctx, ids)
		if err != nil {
			return "", false, fmt.Errorf("%w: %w", app.ErrRoomUnavailable, err)
		}
		// Recheck only a selected account through the complete ordinary reader.
		// A concurrent durable eligibility change may invalidate a candidate;
		// bounded retries avoid turning that race back into an unbounded scan.
		for retry := 0; retry < 3; retry++ {
			index, fits := quickCandidateIndex(target, candidates, location.RequiredLevel, a.release.Manifest())
			if index < 0 {
				return "", false, app.ErrRoomUnavailable
			}
			fresh, err := a.readProfile(ctx, candidates[index].Profile.ID)
			if err != nil {
				return "", false, fmt.Errorf("%w: %w", app.ErrRoomUnavailable, err)
			}
			if quickBotEligible(fresh, location.RequiredLevel) {
				return fresh.ID, !fits, nil
			}
			candidates = append(candidates[:index], candidates[index+1:]...)
		}
		return "", false, app.ErrBusy
	}
	bestID := ""
	bestDistance := math.MaxFloat64
	bestFits := false
	for _, p := range a.botProfiles {
		if a.botHeld[p.ID] != "" || a.botQuarantine[p.ID] != "" {
			continue
		}
		if _, inRoom := a.rooms.Current(p.ID); inRoom {
			continue
		}
		fresh, err := a.readProfile(ctx, p.ID)
		if err != nil {
			return "", false, app.ErrRoomUnavailable
		}
		if fresh.IsBot && int(fresh.Level) >= location.RequiredLevel && fresh.Energy.Units-int64(fresh.Energy.ReservedUses) >= 3 {
			strength, err := a.profileStrength(ctx, fresh)
			if err != nil {
				return "", false, app.ErrRoomUnavailable
			}
			fits := matchmaking.Compatible(target, strength)
			distance := matchmaking.Distance(target, strength)
			if bestID == "" || fits && !bestFits || fits == bestFits && distance < bestDistance {
				bestID = p.ID
				bestFits = fits
				bestDistance = distance
			}
			if fits && distance < 0.25 {
				break
			}
		}
	}
	if bestID == "" {
		return "", false, app.ErrRoomUnavailable
	}
	return bestID, !bestFits, nil
}

func quickBotEligible(profile domainprofile.Snapshot, requiredLevel int) bool {
	return profile.IsBot && int(profile.Level) >= requiredLevel && profile.Energy.Units-int64(profile.Energy.ReservedUses) >= 3
}

func quickCandidateIndex(target matchmaking.Strength, candidates []domainprofile.QuickCandidate, requiredLevel int, manifest catalog.Manifest) (int, bool) {
	best, distance, fits := -1, math.MaxFloat64, false
	for index, candidate := range candidates {
		if !quickBotEligible(candidate.Profile, requiredLevel) {
			continue
		}
		strength := matchmaking.Estimate(candidate.Profile, matchmaking.Record{Played: candidate.Played, Wins: candidate.Wins}, manifest)
		compatible := matchmaking.Compatible(target, strength)
		d := matchmaking.Distance(target, strength)
		if best < 0 || compatible && !fits || compatible == fits && d < distance {
			best, distance, fits = index, d, compatible
		}
		if compatible && d < 0.25 {
			break
		}
	}
	return best, fits
}

// Persist only stable user-facing classifications, never raw database errors.
func quickFailureReason(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "Подбор не успел завершиться. Повтори поиск."
	case errors.Is(err, app.ErrInsufficientEnergy):
		return "Недостаточно энергии для начала матча."
	case errors.Is(err, app.ErrRoomSessionActive):
		return "Сначала выйди из текущей комнаты или матча."
	case errors.Is(err, app.ErrReadyRefused), errors.Is(err, app.ErrPreparationChanged), errors.Is(err, app.ErrReadyConflict):
		return "Не удалось подтвердить готовность. Обнови состояние и повтори поиск."
	case errors.Is(err, app.ErrBusy):
		return "Сервер занят. Повтори поиск."
	default:
		return "Комната временно недоступна. Повтори поиск."
	}
}

func (a *Coordinator) retireBotAssignmentLocked(id string, assigned *botAssignment, status string) {
	if assigned == nil {
		return
	}
	if assigned.sessionID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		err := a.sessions.EndBot(ctx, assigned.value.ProfileID, assigned.sessionID)
		cancel()
		if err != nil {
			a.botQuarantine[assigned.value.ProfileID] = assigned.sessionID
		} else {
			delete(a.botQuarantine, assigned.value.ProfileID)
		}
	}
	delete(a.botAssignments, id)
	delete(a.botHeld, assigned.value.ProfileID)
	a.recordAssignmentStatus(id, status)
}

func (a *Coordinator) rememberQuickIDLocked(profileID, id string) {
	if id == "" {
		return
	}
	ids := a.quickUsed[profileID]
	if ids == nil {
		ids = map[string]struct{}{}
		a.quickUsed[profileID] = ids
	}
	ids[id] = struct{}{}
}

// terminalQuickProfileLocked fences the old search independently of registry
// membership. A failed durable write retains ownership for lifecycle retry.
func (a *Coordinator) terminalQuickProfileLocked(profileID, status string) {
	q := a.quickByProfile[profileID]
	if q == nil {
		return
	}
	if a.quickAttempts != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := a.quickAttempts.Finish(ctx, profileID, q.id, status, "", a.clock.Now().UTC())
		cancel()
		if err != nil {
			q.terminalPending = status
			q.roomID = ""
			q.status = "failed"
			q.failure = "Завершаем предыдущий поиск."
			return
		}
	}
	a.rememberQuickIDLocked(profileID, q.id)
	delete(a.quickByProfile, profileID)
}

func (a *Coordinator) CancelQuick(ctx context.Context, token []byte, searchID string) error {
	login, err := a.sessions.ResumeActivity(ctx, token)
	if err != nil {
		return app.SessionFailure(err)
	}
	if !a.LockLobby(ctx) {
		return app.ErrBusy
	}
	q := a.quickByProfile[login.Profile.ID]
	if q == nil {
		if searchID != "" && a.quickAttempts != nil {
			if err := a.quickAttempts.Cancel(ctx, login.Profile.ID, searchID, a.owner.Snapshot().Generation, a.clock.Now().UTC()); err != nil {
				a.mu.Unlock()
				return app.ErrRoomUnavailable
			}
		}
		if searchID != "" {
			a.rememberQuickIDLocked(login.Profile.ID, searchID)
		}
		a.mu.Unlock()
		return nil
	}
	if searchID != "" && q.id != searchID {
		if a.quickAttempts != nil {
			if err := a.quickAttempts.Cancel(ctx, login.Profile.ID, searchID, a.owner.Snapshot().Generation, a.clock.Now().UTC()); err != nil {
				a.mu.Unlock()
				return app.ErrRoomUnavailable
			}
		}
		a.rememberQuickIDLocked(login.Profile.ID, searchID)
		a.mu.Unlock()
		return nil
	}
	if q.terminalPending != "" {
		a.terminalQuickProfileLocked(login.Profile.ID, q.terminalPending)
		pending := a.quickByProfile[login.Profile.ID] != nil
		a.mu.Unlock()
		if pending {
			return app.ErrBusy
		}
		return nil
	}
	if q.status == "playing" {
		a.mu.Unlock()
		return app.ErrForfeitRequired
	}
	if a.quickAttempts != nil {
		if err := a.quickAttempts.Cancel(ctx, login.Profile.ID, q.id, a.owner.Snapshot().Generation, a.clock.Now().UTC()); err != nil {
			a.mu.Unlock()
			return app.ErrRoomUnavailable
		}
	}
	if q.roomID != "" {
		if err := a.releaseBeforeLeaveLocked(ctx, q.roomID, login.Profile.ID); err != nil {
			a.mu.Unlock()
			return app.ReadyFailure(err)
		}
		a.rooms.LeaveProfile(login.Profile.ID)
		a.membershipChangedLocked(q.roomID)
		a.dropEmptyQuickRoomLocked(q.roomID)
	}
	a.rememberQuickIDLocked(login.Profile.ID, q.id)
	delete(a.quickByProfile, login.Profile.ID)
	a.mu.Unlock()
	return nil
}

func (a *Coordinator) dropEmptyQuickRoomLocked(roomID string) {
	v, ok := a.rooms.Room(roomID)
	if ok {
		for _, m := range v.Members {
			if !a.isBotProfile(m.ProfileID) {
				return
			}
		}
		// Bot preparation is an ordinary energy reservation. Release it before
		// removing the last membership: once the registry drops the room, the
		// preparation lineage can no longer be reconstructed for a refund.
		for _, m := range v.Members {
			if err := a.releaseBeforeLeaveLocked(context.Background(), roomID, m.ProfileID); err != nil {
				return
			}
		}
	}
	for id, assignment := range a.botAssignments {
		if assignment.value.RoomID != roomID {
			continue
		}
		a.retireBotAssignmentLocked(id, assignment, "cancelled")
		// Cancellation is performed by the independent control worker; a stale
		// admission cannot pass the now-removed assignment check.
		a.startLifecycleLocked(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = a.bots.Cancel(ctx, id)
		})
	}
	if qr := a.quickRooms[roomID]; qr != nil {
		if qr.backupProfileID != "" {
			delete(a.botHeld, qr.backupProfileID)
		}
		delete(a.quickRooms, roomID)
	}
	if ok {
		for _, m := range v.Members {
			a.rooms.LeaveProfile(m.ProfileID)
		}
		a.membershipChangedLocked(roomID)
	}
}

func (a *Coordinator) isBotProfile(id string) bool {
	for _, p := range a.botProfiles {
		if p.ID == id {
			return true
		}
	}
	return false
}

// AdmitBot is the service-only HTTP admission. The ticket is never accepted
// from a normal room, quick-search, or nickname route.
func (a *Coordinator) AdmitBot(ctx context.Context, assignmentID, ticket string) ([]byte, error) {
	return a.AdmitBotCatalog(ctx, assignmentID, ticket, nil)
}
func (a *Coordinator) AdmitBotCatalog(ctx context.Context, assignmentID, ticket string, observed *botcontrol.CatalogBinding) ([]byte, error) {
	if !a.LockLobby(ctx) {
		return nil, app.ErrBusy
	}
	defer a.mu.Unlock()
	assigned := a.botAssignments[assignmentID]
	if assigned == nil || assigned.value.Generation != a.owner.Snapshot().Generation || a.clock.Now().Before(assigned.value.NotBefore) || !a.clock.Now().Before(assigned.value.Deadline) || !a.clock.Now().Before(assigned.value.LeaseUntil) || subtle.ConstantTimeCompare([]byte(ticket), []byte(assigned.value.Ticket)) != 1 {
		return nil, app.ErrRoomKind
	}
	if (assigned.value.Catalog == nil) != (observed == nil) || observed != nil && *assigned.value.Catalog != *observed {
		return nil, app.ErrRoomKind
	}
	if assigned.postMatch {
		login, err := a.sessions.LoginBot(ctx, assigned.value.ProfileID)
		if err != nil {
			return nil, app.SessionFailure(err)
		}
		assigned.sessionID = login.SessionID
		return login.Token, nil
	}
	v, ok := a.rooms.Room(assigned.value.RoomID)
	if !ok || v.Kind != "quick" || a.quickRooms[v.ID] == nil {
		return nil, app.ErrRoomKind
	}
	if assigned.admitted {
		member, found := a.rooms.Current(assigned.value.ProfileID)
		if !found || member.ID != v.ID {
			return nil, app.ErrRoomKind
		}
		login, err := a.sessions.LoginBot(ctx, assigned.value.ProfileID)
		if err != nil {
			return nil, app.SessionFailure(err)
		}
		assigned.sessionID = login.SessionID
		return login.Token, nil
	}
	if member, found := a.rooms.Current(assigned.value.ProfileID); found {
		if member.ID != v.ID {
			return nil, app.ErrRoomKind
		}
		login, err := a.sessions.LoginBot(ctx, assigned.value.ProfileID)
		if err != nil {
			return nil, app.SessionFailure(err)
		}
		assigned.sessionID = login.SessionID
		if _, pending := a.attemptLocked(v.ID).pendingReady[assigned.value.ProfileID]; pending {
			if err := a.resolvePendingReadyLocked(ctx, a.attemptLocked(v.ID), assigned.value.ProfileID); err != nil {
				if errors.Is(err, errReadyNotCommitted) {
					a.rooms.LeaveProfile(assigned.value.ProfileID)
					a.membershipChangedLocked(v.ID)
					a.retireBotAssignmentLocked(assignmentID, assigned, "failed")
					if qr := a.quickRooms[v.ID]; qr != nil {
						if qr.assigned > 0 {
							qr.assigned--
						}
						qr.nextBotAt = a.clock.Now()
					}
					return nil, app.ErrRoomUnavailable
				}
				return nil, app.ErrBusy
			}
		}
		if _, ready := a.attemptLocked(v.ID).ready[assigned.value.ProfileID]; !ready {
			return nil, app.ErrRoomUnavailable
		}
		assigned.admitted = true
		assigned.pendingReadyAt = time.Time{}
		a.recordAssignmentStatus(assignmentID, "admitted")
		assigned.sessionID = login.SessionID
		return login.Token, nil
	}
	if v.Started || len(v.Members) >= v.Capacity {
		return nil, app.ErrRoomKind
	}
	profile, err := a.readProfile(ctx, assigned.value.ProfileID)
	location, available := a.release.Location(v.LocationCode)
	if err != nil || !available || !profile.IsBot || int(profile.Level) < location.RequiredLevel || profile.Energy.Units-int64(profile.Energy.ReservedUses) < 3 {
		return nil, app.ErrRoomUnavailable
	}
	login, err := a.sessions.LoginBot(ctx, profile.ID)
	if err != nil {
		return nil, app.SessionFailure(err)
	}
	assigned.sessionID = login.SessionID
	if _, err = a.rooms.JoinQuick(ctx, login.Token, v.ID); err != nil {
		return nil, app.RoomFailure(err)
	}
	a.membershipChangedLocked(v.ID)
	if err = a.readyProfileLocked(ctx, a.attemptLocked(v.ID), profile); err != nil {
		if _, pending := a.attemptLocked(v.ID).pendingReady[profile.ID]; pending {
			assigned.pendingReadyAt = a.clock.Now()
			return nil, app.ErrBusy
		}
		a.rooms.LeaveProfile(profile.ID)
		a.membershipChangedLocked(v.ID)
		return nil, app.ReadyFailure(err)
	}
	assigned.admitted = true
	assigned.sessionID = login.SessionID
	a.recordAssignmentStatus(assignmentID, "admitted")
	return login.Token, nil
}

// CompleteBot acknowledges a post-result ordinary purchase. A cancelled or
// superseded assignment cannot complete, and result persistence has already
// happened before postMatch becomes true.
func (a *Coordinator) CompleteBot(ctx context.Context, assignmentID, ticket string) error {
	if !a.LockLobby(ctx) {
		return app.ErrBusy
	}
	assigned := a.botAssignments[assignmentID]
	if assigned == nil || !assigned.postMatch || subtle.ConstantTimeCompare([]byte(ticket), []byte(assigned.value.Ticket)) != 1 {
		a.mu.Unlock()
		return app.ErrRoomKind
	}
	a.retireBotAssignmentLocked(assignmentID, assigned, "finished")
	a.mu.Unlock()
	return nil
}

func (a *Coordinator) recordAssignmentStatus(id, status string) {
	if a.assignmentStore == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = a.assignmentStore.Status(ctx, id, status, a.clock.Now().UTC())
}

func newBotTicket() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func (a *Coordinator) quickLoop() {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-a.done:
			return
		case <-ticker.C:
			a.advanceQuick()
		}
	}
}

func (a *Coordinator) advanceQuick() {
	a.mu.Lock()
	if a.stopping {
		a.mu.Unlock()
		return
	}
	now := a.clock.Now()
	for profileID, q := range a.quickByProfile {
		if q.terminalPending != "" {
			a.terminalQuickProfileLocked(profileID, q.terminalPending)
		}
	}
	for profileID, sessionID := range a.botQuarantine {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		err := a.sessions.EndBot(ctx, profileID, sessionID)
		cancel()
		if err == nil {
			delete(a.botQuarantine, profileID)
		}
	}
	var dispatch []botcontrol.Assignment
	var cancelIDs []string
	for id, assignment := range a.botAssignments {
		if assignment.postMatch && !now.Before(assignment.finishBy) {
			a.retireBotAssignmentLocked(id, assignment, "timed_out")
			cancelIDs = append(cancelIDs, id)
			continue
		}
		if assignment.admitted && !assignment.postMatch {
			attempt := a.attempts[assignment.value.RoomID]
			if attempt == nil || attempt.phase != "playing" {
				member, present := a.rooms.Current(assignment.value.ProfileID)
				if !present || member.ID != assignment.value.RoomID {
					a.retireBotAssignmentLocked(id, assignment, "cancelled")
					cancelIDs = append(cancelIDs, id)
					if qr := a.quickRooms[assignment.value.RoomID]; qr != nil {
						if qr.assigned > 0 {
							qr.assigned--
						}
						qr.botsUnavailable = false
						qr.nextBotAt = now
					}
					continue
				}
			}
		}
		if assignment.admitted {
			if !now.Before(assignment.renewAt) {
				assignment.value.Deadline = now.Add(8 * time.Second)
				assignment.value.LeaseUntil = now.Add(10 * time.Second)
				assignment.renewAt = now.Add(3 * time.Second)
				dispatch = append(dispatch, assignment.value)
			}
			continue
		}
		if !assignment.pendingReadyAt.IsZero() {
			if !now.Before(assignment.pendingReadyAt.Add(15 * time.Second)) {
				if qr := a.quickRooms[assignment.value.RoomID]; qr != nil {
					qr.failureMessage = "Не удалось подтвердить подготовку соперника."
				}
				continue
			}
			if !now.Before(assignment.renewAt) {
				assignment.value.Deadline = now.Add(8 * time.Second)
				assignment.value.LeaseUntil = now.Add(10 * time.Second)
				assignment.renewAt = now.Add(3 * time.Second)
				dispatch = append(dispatch, assignment.value)
			}
			continue
		}
		if now.Before(assignment.value.Deadline) {
			continue
		}
		a.retireBotAssignmentLocked(id, assignment, "timed_out")
		cancelIDs = append(cancelIDs, id)
		if qr := a.quickRooms[assignment.value.RoomID]; qr != nil {
			qr.assigned--
			qr.failures++
			a.handleBotFailureLocked(assignment.value.RoomID)
		}
	}
	for roomID, qr := range a.quickRooms {
		if attempt := a.attempts[roomID]; attempt != nil && attempt.phase == "playing" {
			continue
		}
		v, ok := a.rooms.Room(roomID)
		if !ok {
			a.dropEmptyQuickRoomLocked(roomID)
			continue
		}
		hasHuman := false
		for _, member := range v.Members {
			if !a.isBotProfile(member.ProfileID) {
				hasHuman = true
				break
			}
		}
		if !hasHuman {
			a.dropEmptyQuickRoomLocked(roomID)
			continue
		}
		if len(v.Members) == 1 && !now.Before(qr.openedAt.Add(a.quickPolicy.FallbackWait+10*time.Second)) {
			qr.failureMessage = "Не удалось найти доступного соперника."
		}
		if qr.failureMessage != "" {
			a.failQuickRoomLocked(roomID, qr.failureMessage)
			continue
		}
		attempt := a.attemptLocked(roomID)
		linkPending := false
		for _, member := range v.Members {
			if q := a.quickByProfile[member.ProfileID]; q != nil && q.status == "searching" {
				if q.linkPending && a.quickAttempts != nil {
					linkCtx, linkCancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
					linkErr := a.quickAttempts.Link(linkCtx, member.ProfileID, q.id, roomID, attempt.matchID, a.clock.Now().UTC())
					linkCancel()
					if linkErr == nil {
						q.linkPending = false
						q.linkFailures = 0
					} else {
						q.linkFailures++
						if q.linkFailures >= 3 {
							qr.failureMessage = "Не удалось сохранить поиск игры."
						}
					}
				}
				if q.linkPending {
					linkPending = true
				}
				if _, ready := attempt.ready[member.ProfileID]; !ready {
					readyCtx, readyCancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
					profile, err := a.readProfile(readyCtx, member.ProfileID)
					if err == nil {
						err = a.readyProfileLocked(readyCtx, attempt, profile)
					}
					readyCancel()
					if err != nil && !errors.Is(err, operation.ErrOutcomeUnknown) {
						qr.readyFailures++
					} else if err == nil {
						qr.readyFailures = 0
					}
					if qr.readyFailures >= 3 {
						qr.failureMessage = "Не удалось восстановить подготовку к быстрому матчу."
					}
				}
			}
		}
		if qr.failureMessage != "" {
			a.failQuickRoomLocked(roomID, qr.failureMessage)
			continue
		}
		if attempt.phase == "playing" {
			continue
		}
		if matchmaking.MayStart(now, qr.openedAt, len(v.Members), a.quickPolicy) {
			a.maybeGatherLocked(attempt, v)
		}
		if a.bots == nil || qr.botsUnavailable || linkPending || len(attempt.pendingReady) > 0 || len(attempt.ready) == 0 || attempt.phase != "lobby" || matchmaking.DueBots(now, qr.nextBotAt, qr.assigned, len(v.Members)) == 0 {
			continue
		}
		profileID := qr.backupProfileID
		if profileID == "" {
			var err error
			var gap bool
			selectCtx, selectCancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			profileID, gap, err = a.availableBotLocked(selectCtx, qr.target, v.LocationCode)
			selectCancel()
			if err != nil {
				qr.failures++
				qr.nextBotAt = now.Add(a.quickPolicy.NextBotInterval)
				a.handleBotFailureLocked(roomID)
				continue
			}
			if gap {
				qr.reason = "fallback_quality_gap"
			}
			a.botHeld[profileID] = roomID
		} else {
			qr.backupProfileID = ""
		}
		ticket, err := newBotTicket()
		if err != nil {
			continue
		}
		id := uuid.NewString()
		searchID := ""
		for _, m := range v.Members {
			if q := a.quickByProfile[m.ProfileID]; q != nil {
				searchID = q.id
				break
			}
		}
		value := botcontrol.Assignment{ID: id, Generation: a.owner.Snapshot().Generation, ProfileID: profileID, RoomID: roomID, SearchID: searchID, MatchID: attempt.matchID, NotBefore: now, Deadline: now.Add(8 * time.Second), LeaseUntil: now.Add(10 * time.Second), Behavior: botcontrol.BehaviorGreedyV1, Ticket: ticket, Reason: qr.reason}
		if a.botCatalog != nil {
			slot := 0
			for _, profile := range a.botProfiles {
				if profile.ID == profileID && profile.BotSlot != nil {
					slot = int(*profile.BotSlot)
					break
				}
			}
			binding, bindingErr := a.botCatalog.Binding(slot, qr.protected)
			if bindingErr != nil {
				delete(a.botHeld, profileID)
				qr.failures++
				qr.nextBotAt = now.Add(a.quickPolicy.NextBotInterval)
				a.handleBotFailureLocked(roomID)
				continue
			}
			value.Behavior = botcontrol.BehaviorCatalog
			value.Catalog = &binding
		}
		value.PostMatchPurchase = a.botPostMatchPurchase(profileID, id)
		a.botAssignments[id] = &botAssignment{value: value, renewAt: now.Add(3 * time.Second)}
		qr.assigned++
		qr.nextBotAt = now.Add(a.quickPolicy.NextBotInterval)
		dispatch = append(dispatch, value)
	}
	a.mu.Unlock()
	for _, id := range cancelIDs {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = a.bots.Cancel(ctx, id)
		cancel()
	}
	for _, value := range dispatch {
		assignment := value
		a.mu.Lock()
		a.startLifecycleLocked(func() { a.dispatchBot(assignment) })
		a.mu.Unlock()
	}
}

// The game, not the executor, selects a bounded ordinary API purchase for a
// future match. No currency is granted and the current frozen loadout is not
// altered. One operation ID stays stable across assignment delivery retries.
func (a *Coordinator) botPostMatchPurchase(profileID, assignmentID string) *botcontrol.Purchase {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	profile, err := a.readProfile(ctx, profileID)
	if err != nil || !profile.IsBot {
		return nil
	}
	for _, owned := range profile.OwnedItems {
		if owned.Code == "small-medkit" && owned.OwnedUses > 0 {
			return nil
		}
	}
	for _, item := range a.release.Manifest().Items {
		price, valid := catalog.ItemPriceGold(item, 0)
		if item.Code == "small-medkit" && valid && price > 0 && profile.Wallets.Gold >= price {
			return &botcontrol.Purchase{OperationID: uuid.NewSHA1(uuid.NameSpaceOID, []byte("bot-purchase:"+assignmentID)).String(), Kind: "item", Code: item.Code, ExpectedPriceGold: price}
		}
	}
	return nil
}

func (a *Coordinator) dispatchBot(value botcontrol.Assignment) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var err error
	if a.assignmentStore != nil {
		matchID := ""
		a.mu.Lock()
		if attempt := a.attempts[value.RoomID]; attempt != nil {
			matchID = attempt.matchID
		}
		a.mu.Unlock()
		err = a.assignmentStore.Issue(ctx, value, matchID, a.clock.Now().UTC())
	}
	if err == nil {
		err = a.bots.Assign(ctx, value)
	}
	if err == nil {
		a.recordAssignmentStatus(value.ID, "accepted")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	current := a.botAssignments[value.ID]
	if current == nil || current.value.Ticket != value.Ticket {
		return
	} else if current.admitted || !current.pendingReadyAt.IsZero() {
		current.renewAt = a.clock.Now().Add(time.Second)
		return
	}
	a.retireBotAssignmentLocked(value.ID, current, "failed")
	qr := a.quickRooms[value.RoomID]
	if qr == nil {
		return
	}
	qr.assigned--
	qr.failures++
	a.handleBotFailureLocked(value.RoomID)
}

func (a *Coordinator) handleBotFailureLocked(roomID string) {
	qr := a.quickRooms[roomID]
	if qr == nil || qr.failures < 3 {
		return
	}
	v, ok := a.rooms.Room(roomID)
	if !ok {
		return
	}
	humans := 0
	for _, m := range v.Members {
		if !a.isBotProfile(m.ProfileID) {
			humans++
		}
	}
	readyMinimum := false
	if attempt := a.attempts[roomID]; attempt != nil {
		readyMinimum = len(attempt.ready) >= 2 && humans >= 1
	}
	if readyMinimum {
		qr.botsUnavailable = true
		return
	}
	qr.failureMessage = "Сервис соперников временно недоступен."
	a.failQuickRoomLocked(roomID, qr.failureMessage)
}

func (a *Coordinator) failQuickRoomLocked(roomID, message string) bool {
	v, ok := a.rooms.Room(roomID)
	if !ok {
		return true
	}
	for _, m := range v.Members {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := a.releaseBeforeLeaveLocked(ctx, roomID, m.ProfileID)
		cancel()
		if err != nil {
			return false
		}
	}
	for _, m := range v.Members {
		if q := a.quickByProfile[m.ProfileID]; q != nil {
			if a.quickAttempts != nil {
				finishCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				err := a.quickAttempts.Finish(finishCtx, m.ProfileID, q.id, "failed", message, a.clock.Now().UTC())
				cancel()
				if err != nil {
					return false
				}
			}
		}
	}
	for _, m := range v.Members {
		if q := a.quickByProfile[m.ProfileID]; q != nil {
			q.status = "failed"
			q.failure = message
			q.roomID = ""
		}
		a.rooms.LeaveProfile(m.ProfileID)
	}
	a.membershipChangedLocked(roomID)
	a.dropEmptyQuickRoomLocked(roomID)
	return true
}
