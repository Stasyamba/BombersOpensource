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
	app.mu.Unlock()
	if arenaCode != "fields-1" && arenaCode != "fields-2" {
		t.Fatalf("fallback arena = %s, want Fields", arenaCode)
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
	if assignment.ProfileID != bots[0].ID && assignment.ProfileID != bots[1].ID || assignment.RoomID != room.ID {
		t.Fatalf("assignment = %+v, want a provisioned bot in %s", assignment, room.ID)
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
	if !errors.Is(selectionErr, errNoQuickBot) {
		t.Fatalf("level-1 bot selected for castle: %v", selectionErr)
	}
	if _, err := app.AdmitBot(ctx, assignmentID, "level-gate"); !errors.Is(err, application.ErrRoomUnavailable) {
		t.Fatalf("level-1 bot admitted: %v", err)
	}
	if _, present := app.rooms.Current(bots[0].ID); present {
		t.Fatal("denied bot occupied castle room")
	}
}

func TestIntegrationCastleQuickWaitsForBotRecoveryAndCanCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	now := time.Now().UTC().Truncate(time.Microsecond).Add(-2 * time.Second)
	clock := &httpActivityClock{now: now}
	runtime, err := newRuntimeFixtureWith(ctx, db.url, "../../../..", clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	bots, err := runtime.sessions.ProvisionBots(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Waiting Castle Human"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET level=4,experience=300,version=version+1 WHERE id IN ($1,$2)",
		human.Profile.ID, bots[0].ID); err != nil {
		t.Fatal(err)
	}
	// The coordinator sees 2 energy at 8:59 and 3 at 9:00. Start the
	// durable fixture sufficiently behind wall time for the transaction too.
	if _, err := db.conn.Exec(ctx, `UPDATE profile_energy SET units=0,regen_anchor_at=$2 WHERE profile_id=$1`,
		bots[0].ID, now.Add(-8*time.Minute-59*time.Second)); err != nil {
		t.Fatal(err)
	}
	dispatch := captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 8)}
	runtime.mu.Lock()
	runtime.botProfiles, runtime.bots = bots, dispatch
	runtime.quickPolicy.FirstBotDelay = time.Hour
	runtime.quickPolicy.NextBotInterval = time.Second
	runtime.mu.Unlock()

	command := application.QuickCommand{LocationCode: "castle", SearchID: uuid.NewString()}
	if err := runtime.StartQuick(ctx, human.Token, command); err != nil {
		t.Fatal(err)
	}
	room, present := runtime.rooms.Current(human.Profile.ID)
	if !present || room.LocationCode != "castle" {
		t.Fatalf("explicit Castle search room = %+v, %v", room, present)
	}
	runtime.mu.Lock()
	runtime.quickRooms[room.ID].nextBotAt = now
	runtime.mu.Unlock()
	runtime.advanceQuick()
	if got := runtime.QuickBotShortfalls(); got != 1 {
		t.Fatalf("shortfall count = %d, want 1 at 8:59", got)
	}
	if err := runtime.CancelQuick(ctx, human.Token, command.SearchID); err != nil {
		t.Fatal(err)
	}
	var reserved int
	if err := db.conn.QueryRow(ctx, "SELECT reserved_units FROM profile_energy WHERE profile_id=$1", human.Profile.ID).Scan(&reserved); err != nil || reserved != 0 {
		t.Fatalf("human reservation after cancelling shortage = %d, %v", reserved, err)
	}

	reordered := application.QuickCommand{LocationCode: "castle", SearchID: uuid.NewString()}
	if err := runtime.CancelQuick(ctx, human.Token, reordered.SearchID); err != nil {
		t.Fatal(err)
	}
	if err := runtime.StartQuick(ctx, human.Token, reordered); !errors.Is(err, application.ErrQuickStale) {
		t.Fatalf("start after earlier cancellation = %v, want stale", err)
	}

	clock.Set(now.Add(time.Second))
	second := application.QuickCommand{LocationCode: "castle", SearchID: uuid.NewString()}
	if err := runtime.StartQuick(ctx, human.Token, second); err != nil {
		t.Fatal(err)
	}
	if err := runtime.StartQuick(ctx, human.Token, second); err != nil {
		t.Fatalf("active quick replay = %v", err)
	}
	if err := runtime.StartQuick(ctx, human.Token, command); !errors.Is(err, application.ErrQuickStale) {
		t.Fatalf("replayed cancelled quick = %v, want stale", err)
	}
	room, present = runtime.rooms.Current(human.Profile.ID)
	if !present || room.LocationCode != "castle" {
		t.Fatalf("new Castle search room = %+v, %v", room, present)
	}
	runtime.mu.Lock()
	runtime.quickRooms[room.ID].nextBotAt = clock.Now()
	runtime.mu.Unlock()
	runtime.advanceQuick()
	select {
	case assignment := <-dispatch.assignments:
		if assignment.ProfileID != bots[0].ID || assignment.RoomID != room.ID {
			t.Fatalf("9:00 assignment = %+v", assignment)
		}
		if _, err := runtime.AdmitBot(ctx, assignment.ID, assignment.Ticket); err != nil {
			t.Fatalf("recovered bot admission = %v", err)
		}
	case <-ctx.Done():
		t.Fatal("recovered bot was not dispatched")
	}
	if err := runtime.CancelQuick(ctx, human.Token, second.SearchID); err != nil {
		t.Fatal(err)
	}
}
