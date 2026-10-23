//go:build integration

package room

import (
	"context"
	"errors"
	"testing"
	"time"

	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/matchmaking"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/google/uuid"
)

func TestIntegrationGlobalQuickLevelFourFallsBackToFieldsWithLevelOneBot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	bots, err := app.sessions.ProvisionBots(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 8)}
	app.mu.Lock()
	app.botProfiles = bots
	app.bots = dispatch
	app.quickPolicy = matchmaking.Config{FirstBotDelay: 100 * time.Millisecond, NextBotInterval: 100 * time.Millisecond, FallbackWait: time.Second, MaximumLevelGap: 3}
	app.mu.Unlock()
	human, err := app.sessions.Login(ctx, session.LoginRequest{Nickname: "Global Castle Eligible"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET level=4,experience=300 WHERE id=$1", human.Profile.ID); err != nil {
		t.Fatal(err)
	}
	searchID := uuid.NewString()
	if err := app.StartQuick(ctx, human.Token, application.QuickCommand{SearchID: searchID}); err != nil {
		t.Fatal(err)
	}
	room, ok := app.rooms.Current(human.Profile.ID)
	if !ok || room.LocationCode != "fields" {
		t.Fatalf("solo level-4 room=%+v/%v", room, ok)
	}
	app.mu.Lock()
	arenaCode := app.attempts[room.ID].arenaCode
	backup := app.quickRooms[room.ID].backupProfileID
	app.mu.Unlock()
	if arenaCode != "fields-1" && arenaCode != "fields-2" || backup == "" {
		t.Fatalf("fallback arena/bot=%s/%s", arenaCode, backup)
	}
	state, err := app.LobbyState(ctx, human.Token)
	if err != nil || state.QuickSearch == nil || state.QuickSearch.LocationCode != "fields" {
		t.Fatalf("quick state=%+v/%v", state.QuickSearch, err)
	}
	var assignment botcontrol.Assignment
	select {
	case assignment = <-dispatch.assignments:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if assignment.ProfileID != backup || assignment.RoomID != room.ID {
		t.Fatalf("assignment=%+v backup=%s", assignment, backup)
	}
	if _, err := app.AdmitBot(ctx, assignment.ID, assignment.Ticket); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		var count int
		var mapCode string
		err := db.conn.QueryRow(ctx, "SELECT map_code FROM matches WHERE room_id=$1 AND state='running' ORDER BY started_at DESC LIMIT 1", room.ID).Scan(&mapCode)
		if err == nil {
			count = 1
		}
		if count == 1 {
			if mapCode != arenaCode {
				t.Fatalf("running map=%s selected=%s", mapCode, arenaCode)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("human and eligible bot did not start Fields quick match")
}

func TestIntegrationCastleQuickUsesHumanCandidateAndRejectsLevelOneBot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	first, err := app.sessions.Login(ctx, session.LoginRequest{Nickname: "Castle Human One"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := app.sessions.Login(ctx, session.LoginRequest{Nickname: "Castle Human Two"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first.Profile.ID, second.Profile.ID} {
		if _, err := db.conn.Exec(ctx, "UPDATE profiles SET level=4,experience=300 WHERE id=$1", id); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.StartQuick(ctx, first.Token, application.QuickCommand{LocationCode: "castle", SearchID: uuid.NewString()}); err != nil {
		t.Fatal(err)
	}
	room, ok := app.rooms.Current(first.Profile.ID)
	if !ok || room.LocationCode != "castle" {
		t.Fatalf("castle candidate=%+v/%v", room, ok)
	}
	bots, err := app.sessions.ProvisionBots(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	app.mu.Lock()
	app.botProfiles = bots
	app.bots = captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 8)}
	app.mu.Unlock()
	if err := app.StartQuick(ctx, second.Token, application.QuickCommand{SearchID: uuid.NewString()}); err != nil {
		t.Fatal(err)
	}
	joined, ok := app.rooms.Current(second.Profile.ID)
	if !ok || joined.ID != room.ID {
		t.Fatalf("global quick ignored ready castle room: %+v/%v", joined, ok)
	}
	app.mu.Lock()
	_, _, selectionErr := app.availableBotLocked(ctx, matchmaking.Strength{}, "castle")
	assignmentID := uuid.NewString()
	now := time.Now()
	app.botAssignments[assignmentID] = &botAssignment{value: botcontrol.Assignment{ID: assignmentID, ProfileID: bots[0].ID, RoomID: room.ID, Generation: app.owner.Snapshot().Generation, Ticket: "level-gate", NotBefore: now.Add(-time.Second), Deadline: now.Add(10 * time.Second), LeaseUntil: now.Add(10 * time.Second)}}
	app.mu.Unlock()
	if !errors.Is(selectionErr, application.ErrRoomUnavailable) {
		t.Fatalf("level-1 bot selected for castle: %v", selectionErr)
	}
	if _, err := app.AdmitBot(ctx, assignmentID, "level-gate"); !errors.Is(err, application.ErrRoomUnavailable) {
		t.Fatalf("level-1 bot admitted: %v", err)
	}
	if _, present := app.rooms.Current(bots[0].ID); present {
		t.Fatal("denied bot occupied castle room")
	}
}
